import json
from .database import Database


class ReportService:
    def __init__(self, database: Database):
        self.database = database

    def get_report(self, run_id) -> dict:
        with self.database.connect() as connection:
            run = connection.execute(
                """SELECT rr.id,rr.batch_id,rr.cutoff_date,rr.status,rr.started_at,rr.completed_at,rr.summary,
                          sb.file_name,sb.file_sha256
                   FROM reconciliation_runs rr JOIN settlement_batches sb ON sb.id=rr.batch_id WHERE rr.id=%s""",
                (run_id,),
            ).fetchone()
            if not run:
                raise ValueError("reconciliation run not found")
            discrepancies = connection.execute(
                """SELECT classification,transaction_id,internal_amount_minor,settlement_amount_minor,
                          internal_currency,settlement_currency,discrepancy_minor,details
                   FROM reconciliation_results WHERE run_id=%s AND classification <> 'MATCHED'
                   ORDER BY classification,transaction_id NULLS LAST,id""", (run_id,)
            ).fetchall()
        return {
            "run_id": str(run["id"]), "batch_id": str(run["batch_id"]),
            "file_name": run["file_name"], "file_sha256": run["file_sha256"],
            "cutoff_date": run["cutoff_date"].isoformat(), "status": run["status"],
            "started_at": run["started_at"].isoformat(),
            "completed_at": run["completed_at"].isoformat() if run["completed_at"] else None,
            "summary": run["summary"],
            "discrepancies": [self._jsonable(dict(row)) for row in discrepancies],
        }

    @staticmethod
    def _jsonable(value: dict) -> dict:
        return {key: (str(item) if key == "transaction_id" and item else item) for key, item in value.items()}

    @staticmethod
    def to_json(report: dict) -> str:
        return json.dumps(report, indent=2, sort_keys=True)

    @staticmethod
    def to_text(report: dict) -> str:
        summary = report["summary"]
        lines = [
            f"Reconciliation run: {report['run_id']}",
            f"Batch: {report['batch_id']} ({report['file_name']})",
            f"Cutoff: {report['cutoff_date']}",
            f"Records: {summary['total_records']}",
            f"Reconciled value (minor): {summary['total_reconciled_value_minor']}",
            f"Discrepancy value (minor): {summary['total_discrepancy_value_minor']}",
            "Classifications:",
        ]
        lines.extend(f"  {name}: {count}" for name, count in sorted(summary["counts"].items()))
        return "\n".join(lines)
