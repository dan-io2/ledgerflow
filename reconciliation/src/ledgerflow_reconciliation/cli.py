import argparse
import json
import logging
import os
from datetime import date
from pathlib import Path
from uuid import UUID

from .database import Database
from .engine import ReconciliationEngine
from .generator import generate_rows, write_csv
from .ingestion import SettlementIngester
from .logging_config import configure_logging
from .reporting import ReportService

LOG = logging.getLogger("ledgerflow.reconciliation")


def _database() -> Database:
    dsn = os.environ.get("DATABASE_URL")
    if not dsn:
        raise SystemExit("DATABASE_URL is required")
    return Database(dsn)


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="ledgerflow-reconcile")
    sub = parser.add_subparsers(dest="command", required=True)
    ingest = sub.add_parser("ingest", help="validate and ingest a provider CSV")
    ingest.add_argument("file")
    reconcile = sub.add_parser("reconcile", help="create an immutable reconciliation run")
    reconcile.add_argument("--batch-id", required=True, type=UUID)
    reconcile.add_argument("--cutoff", required=True, type=date.fromisoformat)
    report = sub.add_parser("report", help="render a persisted reconciliation report")
    report.add_argument("--run-id", required=True, type=UUID)
    report.add_argument("--format", choices=("text", "json"), default="text")
    generate = sub.add_parser("generate", help="generate deterministic provider CSV data")
    generate.add_argument("--output", required=True)
    generate.add_argument("--seed", type=int, default=1)
    generate.add_argument("--scenario", choices=("matching", "amount_mismatch", "currency_mismatch", "duplicate", "missing_internal", "invalid", "mixed"), default="matching")
    generate.add_argument("--limit", type=int, default=100)
    generate.add_argument("--transaction-id", action="append", type=UUID)
    return parser


def main(argv: list[str] | None = None) -> int:
    configure_logging()
    args = build_parser().parse_args(argv)
    database = _database()
    if args.command == "ingest":
        result = SettlementIngester(database).ingest(args.file)
        print(json.dumps({**result.__dict__, "batch_id": str(result.batch_id)}, sort_keys=True))
    elif args.command == "reconcile":
        result = ReconciliationEngine(database).reconcile(args.batch_id, args.cutoff)
        print(json.dumps({"run_id": str(result.run_id), "summary": result.summary}, sort_keys=True))
    elif args.command == "report":
        service = ReportService(database)
        value = service.get_report(args.run_id)
        print(service.to_json(value) if args.format == "json" else service.to_text(value))
    elif args.command == "generate":
        if args.limit <= 0:
            raise SystemExit("--limit must be positive")
        with database.connect() as connection:
            if args.transaction_id:
                rows = connection.execute(
                    """SELECT id,type::text,amount_minor,currency,current_date settlement_date
                       FROM transactions WHERE status='completed' AND id = ANY(%s) ORDER BY id LIMIT %s""",
                    (args.transaction_id, args.limit),
                ).fetchall()
            else:
                rows = connection.execute(
                    """SELECT t.id,t.type::text,t.amount_minor,t.currency,lp.posted_at::date settlement_date
                       FROM transactions t JOIN ledger_postings lp ON lp.transaction_id=t.id
                       WHERE t.status='completed' ORDER BY t.id LIMIT %s""", (args.limit,)
                ).fetchall()
        generated = generate_rows([dict(row) for row in rows], args.seed, args.scenario)
        write_csv(Path(args.output), generated)
        LOG.info("generated %d settlement rows at %s", len(generated), Path(args.output).name)
        print(json.dumps({"output": args.output, "rows": len(generated), "seed": args.seed, "scenario": args.scenario}, sort_keys=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
