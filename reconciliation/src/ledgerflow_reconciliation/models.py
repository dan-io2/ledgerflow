from dataclasses import dataclass, field
from datetime import date
from enum import StrEnum
from typing import Any
from uuid import UUID


class Classification(StrEnum):
    MATCHED = "MATCHED"
    MISSING_INTERNAL = "MISSING_INTERNAL"
    MISSING_SETTLEMENT = "MISSING_SETTLEMENT"
    AMOUNT_MISMATCH = "AMOUNT_MISMATCH"
    CURRENCY_MISMATCH = "CURRENCY_MISMATCH"
    DUPLICATE_SETTLEMENT = "DUPLICATE_SETTLEMENT"
    INVALID_RECORD = "INVALID_RECORD"
    REFUND_MISMATCH = "REFUND_MISMATCH"


@dataclass(frozen=True)
class SettlementRecord:
    row_number: int
    settlement_id: str
    transaction_id: UUID
    transaction_type: str
    amount_minor: int
    currency: str
    settlement_date: date
    provider_reference: str
    is_duplicate: bool = False
    raw_data: dict[str, str] = field(default_factory=dict)


@dataclass(frozen=True)
class IngestionError:
    row_number: int | None
    error_code: str
    message: str
    field_name: str | None = None
    raw_data: dict[str, str] = field(default_factory=dict)


@dataclass(frozen=True)
class ParsedSettlement:
    sha256: str
    size_bytes: int
    records: list[SettlementRecord]
    errors: list[IngestionError]


@dataclass(frozen=True)
class BatchResult:
    batch_id: UUID
    status: str
    record_count: int
    error_count: int
    duplicate_file: bool = False


@dataclass(frozen=True)
class RunResult:
    run_id: UUID
    summary: dict[str, Any]
