from pathlib import Path

from .database import Database
from .models import BatchResult, IngestionError
from .parser import FileValidationError, parse_file


class SettlementIngester:
    def __init__(self, database: Database, max_file_bytes: int = 10 * 1024 * 1024):
        self.database = database
        self.max_file_bytes = max_file_bytes

    def ingest(self, file_path: str | Path) -> BatchResult:
        file_path = Path(file_path)
        try:
            parsed = parse_file(file_path, self.max_file_bytes)
        except FileValidationError as exc:
            return self._record_structural_failure(file_path, exc)

        with self.database.connect() as connection:
            with connection.transaction():
                self.database.configure_transaction(connection)
                row = connection.execute(
                    """INSERT INTO settlement_batches
                       (file_name, file_sha256, status, file_size_bytes, metadata)
                       VALUES (%s,%s,'processing',%s,jsonb_build_object('ingestion_policy','quarantine_invalid_rows'))
                       ON CONFLICT (file_sha256) DO NOTHING RETURNING id""",
                    (file_path.name, parsed.sha256, parsed.size_bytes),
                ).fetchone()
                if row is None:
                    existing = connection.execute(
                        "SELECT id,status,record_count,error_count FROM settlement_batches WHERE file_sha256=%s",
                        (parsed.sha256,),
                    ).fetchone()
                    return BatchResult(existing["id"], existing["status"], existing["record_count"], existing["error_count"], True)
                batch_id = row["id"]
                for record in parsed.records:
                    self.database.insert_record(connection, batch_id, record)
                for error in parsed.errors:
                    self.database.insert_error(connection, batch_id, error)
                status = "completed_with_errors" if parsed.errors else "completed"
                connection.execute(
                    """UPDATE settlement_batches SET status=%s,record_count=%s,error_count=%s,
                       completed_at=now() WHERE id=%s""",
                    (status, len(parsed.records), len(parsed.errors), batch_id),
                )
                return BatchResult(batch_id, status, len(parsed.records), len(parsed.errors))

    def _record_structural_failure(self, file_path: Path, error: FileValidationError) -> BatchResult:
        import hashlib

        try:
            digest_builder = hashlib.sha256()
            size = 0
            with file_path.open("rb") as source:
                while chunk := source.read(64 * 1024):
                    digest_builder.update(chunk)
                    size += len(chunk)
        except OSError:
            raise
        digest = digest_builder.hexdigest()
        with self.database.connect() as connection:
            with connection.transaction():
                row = connection.execute(
                    """INSERT INTO settlement_batches
                       (file_name,file_sha256,status,file_size_bytes,error_count,completed_at,metadata)
                       VALUES (%s,%s,'failed',%s,1,now(),jsonb_build_object('failure_code',%s))
                       ON CONFLICT (file_sha256) DO NOTHING RETURNING id""",
                    (file_path.name, digest, size, error.code),
                ).fetchone()
                if row is None:
                    existing = connection.execute(
                        "SELECT id,status,record_count,error_count FROM settlement_batches WHERE file_sha256=%s", (digest,)
                    ).fetchone()
                    return BatchResult(existing["id"], existing["status"], existing["record_count"], existing["error_count"], True)
                self.database.insert_error(connection, row["id"], IngestionError(None, error.code, str(error)))
                return BatchResult(row["id"], "failed", 0, 1)
