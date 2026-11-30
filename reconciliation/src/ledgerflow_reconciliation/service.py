import hmac
import os
import tempfile
from datetime import date
from pathlib import Path
from uuid import UUID

from fastapi import Depends, FastAPI, Header, HTTPException, Request
from pydantic import BaseModel

from .database import Database
from .engine import ReconciliationEngine
from .ingestion import SettlementIngester

MAX_FILE_BYTES = 10 * 1024 * 1024


class ReconcileRequest(BaseModel):
    batch_id: UUID
    cutoff_date: date


def create_app(database: Database | None = None, service_token: str | None = None) -> FastAPI:
    app = FastAPI(title="LedgerFlow Reconciliation", docs_url=None, redoc_url=None)
    db = database or Database(os.environ.get("DATABASE_URL", "postgresql://invalid/ledgerflow"))
    expected_token = service_token if service_token is not None else os.environ.get("RECONCILIATION_SERVICE_TOKEN", "")

    def authorize(x_service_token: str = Header(default="")) -> None:
        if not expected_token or not hmac.compare_digest(x_service_token, expected_token):
            raise HTTPException(status_code=401, detail="invalid service token")

    @app.get("/health")
    def health():
        with db.connect() as connection:
            connection.execute("SELECT 1")
        return {"status": "healthy"}

    @app.post("/internal/v1/settlements", dependencies=[Depends(authorize)])
    async def ingest(request: Request, x_filename: str = Header(default="settlement.csv")):
        if not x_filename.lower().endswith(".csv"):
            raise HTTPException(status_code=415, detail="only CSV settlement files are supported")
        safe_name = Path(x_filename).name
        content_length = int(request.headers.get("content-length", "0") or 0)
        if content_length > MAX_FILE_BYTES:
            raise HTTPException(status_code=413, detail="settlement file exceeds 10 MiB")
        size = 0
        with tempfile.NamedTemporaryFile(prefix="ledgerflow-", suffix=".csv", delete=False) as temporary:
            temp_path = Path(temporary.name)
            try:
                async for chunk in request.stream():
                    size += len(chunk)
                    if size > MAX_FILE_BYTES:
                        raise HTTPException(status_code=413, detail="settlement file exceeds 10 MiB")
                    temporary.write(chunk)
            except Exception:
                temp_path.unlink(missing_ok=True)
                raise
        try:
            result = SettlementIngester(db, MAX_FILE_BYTES).ingest(temp_path)
            if not result.duplicate_file:
                with db.connect() as connection:
                    connection.execute("UPDATE settlement_batches SET file_name=%s WHERE id=%s", (safe_name, result.batch_id))
            return {**result.__dict__, "batch_id": str(result.batch_id)}
        finally:
            temp_path.unlink(missing_ok=True)

    @app.post("/internal/v1/reconciliations", dependencies=[Depends(authorize)])
    def reconcile(payload: ReconcileRequest):
        try:
            result = ReconciliationEngine(db).reconcile(payload.batch_id, payload.cutoff_date)
        except ValueError as exc:
            raise HTTPException(status_code=422, detail=str(exc)) from exc
        return {"run_id": str(result.run_id), "summary": result.summary}

    return app


app = create_app()
