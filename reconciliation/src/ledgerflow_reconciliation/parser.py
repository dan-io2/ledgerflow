import csv
import hashlib
import io
from datetime import date
from pathlib import Path
from uuid import UUID

from .models import IngestionError, ParsedSettlement, SettlementRecord

HEADERS = (
    "settlement_id", "transaction_id", "transaction_type", "amount_minor",
    "currency", "settlement_date", "provider_reference",
)
TRANSACTION_TYPES = {"game_purchase", "subscription_purchase", "subscription_renewal", "refund"}
SUPPORTED_CURRENCIES = {"USD", "EUR", "GBP", "JPY", "CAD", "AUD"}


class FileValidationError(ValueError):
    def __init__(self, code: str, message: str):
        super().__init__(message)
        self.code = code


def _read_bounded(path: Path, max_bytes: int) -> bytes:
    with path.open("rb") as source:
        data = source.read(max_bytes + 1)
    if len(data) > max_bytes:
        raise FileValidationError("FILE_TOO_LARGE", f"file exceeds {max_bytes} bytes")
    if not data:
        raise FileValidationError("EMPTY_FILE", "settlement file is empty")
    return data


def parse_file(path: str | Path, max_bytes: int = 10 * 1024 * 1024) -> ParsedSettlement:
    path = Path(path)
    data = _read_bounded(path, max_bytes)
    digest = hashlib.sha256(data).hexdigest()
    try:
        text = data.decode("utf-8-sig")
    except UnicodeDecodeError as exc:
        raise FileValidationError("INVALID_ENCODING", "file must be UTF-8") from exc

    reader = csv.DictReader(io.StringIO(text, newline=""))
    if tuple(reader.fieldnames or ()) != HEADERS:
        raise FileValidationError("INVALID_HEADER", f"expected CSV header: {','.join(HEADERS)}")

    records: list[SettlementRecord] = []
    errors: list[IngestionError] = []
    seen_ids: set[str] = set()
    seen_refs: set[str] = set()
    row_count = 0
    for row_number, row in enumerate(reader, start=2):
        row_count += 1
        cleaned = {key: (value or "").strip() for key, value in row.items() if key is not None}
        row_errors: list[IngestionError] = []
        for field in HEADERS:
            if not cleaned.get(field):
                row_errors.append(IngestionError(row_number, "MISSING_FIELD", f"{field} is required", field, cleaned))
        transaction_id = None
        amount = None
        settlement_date = None
        if cleaned.get("transaction_id"):
            try:
                transaction_id = UUID(cleaned["transaction_id"])
            except ValueError:
                row_errors.append(IngestionError(row_number, "INVALID_UUID", "transaction_id must be a UUID", "transaction_id", cleaned))
        if cleaned.get("transaction_type") and cleaned["transaction_type"] not in TRANSACTION_TYPES:
            row_errors.append(IngestionError(row_number, "INVALID_TRANSACTION_TYPE", "unsupported transaction_type", "transaction_type", cleaned))
        if cleaned.get("amount_minor"):
            try:
                amount = int(cleaned["amount_minor"])
                if amount <= 0:
                    raise ValueError
            except ValueError:
                row_errors.append(IngestionError(row_number, "INVALID_AMOUNT", "amount_minor must be a positive integer", "amount_minor", cleaned))
        if cleaned.get("currency") and cleaned["currency"] not in SUPPORTED_CURRENCIES:
            row_errors.append(IngestionError(row_number, "INVALID_CURRENCY", "currency is not supported", "currency", cleaned))
        if cleaned.get("settlement_date"):
            try:
                settlement_date = date.fromisoformat(cleaned["settlement_date"])
            except ValueError:
                row_errors.append(IngestionError(row_number, "INVALID_DATE", "settlement_date must be YYYY-MM-DD", "settlement_date", cleaned))
        if row_errors:
            errors.extend(row_errors)
            continue

        duplicate = cleaned["settlement_id"] in seen_ids or cleaned["provider_reference"] in seen_refs
        seen_ids.add(cleaned["settlement_id"])
        seen_refs.add(cleaned["provider_reference"])
        records.append(SettlementRecord(
            row_number=row_number,
            settlement_id=cleaned["settlement_id"],
            transaction_id=transaction_id,
            transaction_type=cleaned["transaction_type"],
            amount_minor=amount,
            currency=cleaned["currency"],
            settlement_date=settlement_date,
            provider_reference=cleaned["provider_reference"],
            is_duplicate=duplicate,
            raw_data=cleaned,
        ))
    if row_count == 0:
        raise FileValidationError("NO_RECORDS", "settlement file has no data rows")
    return ParsedSettlement(digest, len(data), records, errors)
