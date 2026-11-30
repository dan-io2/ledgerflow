import csv
import hashlib
import os
from concurrent.futures import ThreadPoolExecutor
from datetime import date, timedelta
from pathlib import Path
from uuid import uuid4

import psycopg
import pytest

from ledgerflow_reconciliation.database import Database
from ledgerflow_reconciliation.engine import ReconciliationEngine
from ledgerflow_reconciliation.ingestion import SettlementIngester
from ledgerflow_reconciliation.parser import HEADERS
from ledgerflow_reconciliation.reporting import ReportService

pytestmark = pytest.mark.integration
DSN = os.environ.get("DATABASE_URL")


@pytest.fixture(scope="module")
def database():
    if not DSN:
        pytest.skip("DATABASE_URL not configured")
    return Database(DSN)


def post_transaction(database, amount=5999, currency="USD", tx_type="game_purchase", original=None):
    transaction_id = uuid4()
    with database.connect() as connection:
        with connection.transaction():
            connection.execute(
                """INSERT INTO transactions
                   (id,idempotency_key,customer_id,type,status,amount_minor,currency,original_transaction_id)
                   VALUES (%s,%s,'00000000-0000-4000-8000-000000000001',%s,'completed',%s,%s,%s)""",
                (transaction_id, f"recon-{transaction_id}", tx_type, amount, currency, original),
            )
            posting = connection.execute(
                """INSERT INTO ledger_postings(transaction_id,description,currency,debit_total_minor,credit_total_minor)
                   VALUES (%s,'reconciliation fixture',%s,%s,%s) RETURNING id""",
                (transaction_id, currency, amount, amount),
            ).fetchone()["id"]
            accounts = connection.execute(
                "SELECT id FROM ledger_accounts WHERE currency=%s ORDER BY code LIMIT 2", (currency,)
            ).fetchall()
            assert len(accounts) == 2
            connection.execute(
                """INSERT INTO ledger_entries(posting_id,account_id,side,amount_minor,currency)
                   VALUES (%s,%s,'debit',%s,%s),(%s,%s,'credit',%s,%s)""",
                (posting, accounts[0]["id"], amount, currency, posting, accounts[1]["id"], amount, currency),
            )
    return transaction_id


def write_csv(path: Path, rows):
    with path.open("w", newline="") as output:
        writer = csv.DictWriter(output, fieldnames=HEADERS)
        writer.writeheader()
        writer.writerows(rows)


def row(transaction_id, index, amount=5999, currency="USD", tx_type="game_purchase"):
    return {"settlement_id": f"s-{index}", "transaction_id": str(transaction_id), "transaction_type": tx_type,
            "amount_minor": str(amount), "currency": currency, "settlement_date": str(date.today()),
            "provider_reference": f"p-{index}"}


def test_ingestion_is_concurrent_idempotent_and_quarantines_rows(database, tmp_path):
    transaction_id = post_transaction(database)
    path = tmp_path / "concurrent.csv"
    write_csv(path, [row(transaction_id, uuid4()), row(transaction_id, uuid4(), amount="bad")])
    with ThreadPoolExecutor(max_workers=2) as pool:
        results = list(pool.map(lambda _: SettlementIngester(database).ingest(path), range(2)))
    assert results[0].batch_id == results[1].batch_id
    assert {result.duplicate_file for result in results} == {False, True}
    assert results[0].record_count == 1
    assert results[0].error_count == 1
    assert results[0].status == "completed_with_errors"


def test_ingestion_rolls_back_on_database_failure(database, tmp_path, monkeypatch):
    transaction_id = post_transaction(database)
    path = tmp_path / "rollback.csv"
    write_csv(path, [row(transaction_id, uuid4())])
    digest = hashlib.sha256(path.read_bytes()).hexdigest()
    def fail(*_args):
        raise psycopg.DatabaseError("injected insert failure")
    monkeypatch.setattr(database, "insert_record", fail)
    with pytest.raises(psycopg.DatabaseError, match="injected"):
        SettlementIngester(database).ingest(path)
    with database.connect() as connection:
        assert connection.execute("SELECT count(*) FROM settlement_batches WHERE file_sha256=%s", (digest,)).fetchone()["count"] == 0


def test_reconciliation_classifications_reruns_reports_and_ledger_immutability(database, tmp_path):
    matched = post_transaction(database)
    amount_mismatch = post_transaction(database)
    currency_mismatch = post_transaction(database)
    missing_settlement = post_transaction(database)
    original = post_transaction(database, amount=5999)
    refund = post_transaction(database, amount=1000, tx_type="refund", original=original)
    unknown = uuid4()
    rows = [
        row(matched, "match"),
        row(amount_mismatch, "amount", amount=6000),
        row(currency_mismatch, "currency", currency="EUR"),
        row(unknown, "unknown"),
        row(refund, "refund", amount=999, tx_type="refund"),
        row(matched, "duplicate"),
        row(matched, "invalid", amount="oops"),
    ]
    rows[5]["settlement_id"] = rows[0]["settlement_id"]
    path = tmp_path / "classifications.csv"
    write_csv(path, rows)
    with database.connect() as connection:
        before = connection.execute("SELECT count(*) count,COALESCE(sum(amount_minor),0) total FROM ledger_entries").fetchone()
    batch = SettlementIngester(database).ingest(path)
    engine = ReconciliationEngine(database)
    first = engine.reconcile(batch.batch_id, date.today())
    second = engine.reconcile(batch.batch_id, date.today())
    assert first.run_id != second.run_id
    for name in ("MATCHED", "AMOUNT_MISMATCH", "CURRENCY_MISMATCH", "MISSING_INTERNAL",
                 "REFUND_MISMATCH", "DUPLICATE_SETTLEMENT", "INVALID_RECORD", "MISSING_SETTLEMENT"):
        assert first.summary["counts"][name] >= 1
    with database.connect() as connection:
        classification = connection.execute(
            "SELECT classification FROM reconciliation_results WHERE run_id=%s AND transaction_id=%s",
            (first.run_id, missing_settlement),
        ).fetchone()
        assert classification["classification"] == "MISSING_SETTLEMENT"
        after = connection.execute("SELECT count(*) count,COALESCE(sum(amount_minor),0) total FROM ledger_entries").fetchone()
    assert before == after
    report = ReportService(database).get_report(first.run_id)
    assert report["summary"] == first.summary
    assert "Discrepancy value" in ReportService.to_text(report)
    assert ReportService.to_json(report).startswith("{")


def test_cutoff_excludes_future_provider_and_internal_records(database, tmp_path):
    transaction_id = post_transaction(database)
    path = tmp_path / "future.csv"
    write_csv(path, [row(transaction_id, "future")])
    batch = SettlementIngester(database).ingest(path)
    run = ReconciliationEngine(database).reconcile(batch.batch_id, date.today() - timedelta(days=1))
    with database.connect() as connection:
        count = connection.execute(
            "SELECT count(*) FROM reconciliation_results WHERE run_id=%s AND transaction_id=%s",
            (run.run_id, transaction_id),
        ).fetchone()["count"]
    assert count == 0
