import json
from collections import Counter
from datetime import date

from .database import Database
from .models import Classification, RunResult


class ReconciliationEngine:
    def __init__(self, database: Database):
        self.database = database

    def reconcile(self, batch_id, cutoff_date: date) -> RunResult:
        with self.database.connect() as connection:
            try:
                with connection.transaction():
                    self.database.configure_transaction(connection)
                    batch = connection.execute(
                        "SELECT id,status FROM settlement_batches WHERE id=%s FOR SHARE", (batch_id,)
                    ).fetchone()
                    if not batch:
                        raise ValueError("settlement batch not found")
                    if batch["status"] not in ("completed", "completed_with_errors"):
                        raise ValueError(f"batch status {batch['status']} cannot be reconciled")
                    run = connection.execute(
                        """INSERT INTO reconciliation_runs(batch_id,cutoff_date,status)
                           VALUES (%s,%s,'running') RETURNING id""", (batch_id, cutoff_date)
                    ).fetchone()
                    run_id = run["id"]
                    classifications: Counter[str] = Counter()
                    represented: set = set()

                    records = connection.execute(
                        """SELECT sr.*, t.id AS internal_id, t.type::text AS internal_type,
                                  t.amount_minor AS internal_amount, t.currency AS internal_currency,
                                  t.status::text AS internal_status, lp.id AS posting_id
                           FROM settlement_records sr
                           LEFT JOIN transactions t ON t.id=sr.transaction_id
                           LEFT JOIN ledger_postings lp ON lp.transaction_id=t.id
                           WHERE sr.batch_id=%s AND sr.settlement_date <= %s
                           ORDER BY sr.row_number""", (batch_id, cutoff_date)
                    ).fetchall()
                    for record in records:
                        classification, discrepancy, details = self._classify(record)
                        if record["internal_id"] and classification != Classification.DUPLICATE_SETTLEMENT:
                            represented.add(record["internal_id"])
                        connection.execute(
                            """INSERT INTO reconciliation_results
                               (run_id,settlement_record_id,transaction_id,classification,
                                internal_amount_minor,settlement_amount_minor,internal_currency,
                                settlement_currency,discrepancy_minor,details)
                               VALUES (%s,%s,%s,%s,%s,%s,%s,%s,%s,%s)""",
                            (run_id, record["id"], record["internal_id"], classification,
                             record["internal_amount"], record["amount_minor"], record["internal_currency"],
                             record["currency"], discrepancy, json.dumps(details)),
                        )
                        classifications[str(classification)] += 1

                    errors = connection.execute(
                        "SELECT * FROM settlement_ingestion_errors WHERE batch_id=%s ORDER BY row_number NULLS FIRST,id", (batch_id,)
                    ).fetchall()
                    for error in errors:
                        connection.execute(
                            """INSERT INTO reconciliation_results
                               (run_id,ingestion_error_id,classification,details)
                               VALUES (%s,%s,'INVALID_RECORD',%s)""",
                            (run_id, error["id"], json.dumps({
                                "error_code": error["error_code"], "row_number": error["row_number"]
                            })),
                        )
                        classifications[Classification.INVALID_RECORD.value] += 1

                    eligible = connection.execute(
                        """SELECT t.id,t.amount_minor,t.currency,t.type::text
                           FROM transactions t JOIN ledger_postings lp ON lp.transaction_id=t.id
                           WHERE t.status='completed' AND lp.posted_at::date <= %s ORDER BY t.id""", (cutoff_date,)
                    ).fetchall()
                    for transaction in eligible:
                        if transaction["id"] in represented:
                            continue
                        connection.execute(
                            """INSERT INTO reconciliation_results
                               (run_id,transaction_id,classification,internal_amount_minor,internal_currency,
                                discrepancy_minor,details)
                               VALUES (%s,%s,'MISSING_SETTLEMENT',%s,%s,%s,%s)""",
                            (run_id, transaction["id"], transaction["amount_minor"], transaction["currency"],
                             transaction["amount_minor"], json.dumps({"transaction_type": transaction["type"]})),
                        )
                        classifications[Classification.MISSING_SETTLEMENT.value] += 1

                    totals = connection.execute(
                        """SELECT COALESCE(sum(settlement_amount_minor) FILTER (WHERE classification='MATCHED'),0) matched_value,
                                  COALESCE(sum(discrepancy_minor),0) discrepancy_value,
                                  count(*) total
                           FROM reconciliation_results WHERE run_id=%s""", (run_id,)
                    ).fetchone()
                    summary = {
                        "total_records": totals["total"],
                        "total_reconciled_value_minor": int(totals["matched_value"]),
                        "total_discrepancy_value_minor": int(totals["discrepancy_value"]),
                        "counts": {name.value: classifications.get(name.value, 0) for name in Classification},
                    }
                    connection.execute(
                        "UPDATE reconciliation_runs SET status='completed',completed_at=now(),summary=%s WHERE id=%s",
                        (json.dumps(summary), run_id),
                    )
                    return RunResult(run_id, summary)
            except Exception:
                # The transaction rolls back completely, so no misleading partial run remains.
                raise

    @staticmethod
    def _classify(record):
        if record["is_duplicate"]:
            return Classification.DUPLICATE_SETTLEMENT, record["amount_minor"], {"reason": "duplicate settlement_id or provider_reference"}
        if not record["internal_id"] or record["internal_status"] != "completed" or not record["posting_id"]:
            return Classification.MISSING_INTERNAL, record["amount_minor"], {"reason": "no eligible completed and posted transaction"}
        if record["transaction_type"] == "refund" or record["internal_type"] == "refund":
            if record["transaction_type"] != record["internal_type"] or record["amount_minor"] != record["internal_amount"]:
                return Classification.REFUND_MISMATCH, abs(record["amount_minor"] - record["internal_amount"]), {"reason": "refund type or amount differs"}
        elif record["transaction_type"] != record["internal_type"]:
            return Classification.AMOUNT_MISMATCH, abs(record["amount_minor"] - record["internal_amount"]), {"reason": "transaction type differs"}
        if record["currency"] != record["internal_currency"]:
            return Classification.CURRENCY_MISMATCH, record["amount_minor"], {"reason": "currency differs"}
        if record["amount_minor"] != record["internal_amount"]:
            return Classification.AMOUNT_MISMATCH, abs(record["amount_minor"] - record["internal_amount"]), {"reason": "amount differs"}
        return Classification.MATCHED, 0, {}
