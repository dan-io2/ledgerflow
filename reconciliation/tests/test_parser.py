import csv
from pathlib import Path
from uuid import uuid4

import pytest

from ledgerflow_reconciliation.parser import FileValidationError, HEADERS, parse_file


def write_rows(path: Path, rows):
    with path.open("w", newline="") as output:
        writer = csv.DictWriter(output, fieldnames=HEADERS)
        writer.writeheader()
        writer.writerows(rows)


def valid_row(**changes):
    row = {"settlement_id": "s-1", "transaction_id": str(uuid4()), "transaction_type": "game_purchase",
           "amount_minor": "5999", "currency": "USD", "settlement_date": "2026-10-28", "provider_reference": "p-1"}
    row.update(changes)
    return row


def test_valid_and_duplicate_rows(tmp_path):
    path = tmp_path / "valid.csv"
    row = valid_row()
    write_rows(path, [row, row])
    parsed = parse_file(path)
    assert len(parsed.records) == 2
    assert parsed.records[0].amount_minor == 5999
    assert parsed.records[1].is_duplicate
    assert not parsed.errors
    assert len(parsed.sha256) == 64


@pytest.mark.parametrize(("change", "code"), [
    ({"amount_minor": "0"}, "INVALID_AMOUNT"),
    ({"amount_minor": "1.25"}, "INVALID_AMOUNT"),
    ({"currency": "ZZZ"}, "INVALID_CURRENCY"),
    ({"transaction_id": "bad"}, "INVALID_UUID"),
    ({"settlement_date": "10/28/26"}, "INVALID_DATE"),
    ({"transaction_type": "charge"}, "INVALID_TRANSACTION_TYPE"),
    ({"settlement_id": ""}, "MISSING_FIELD"),
])
def test_invalid_rows_are_quarantined(tmp_path, change, code):
    path = tmp_path / f"{code}.csv"
    write_rows(path, [valid_row(**change)])
    parsed = parse_file(path)
    assert not parsed.records
    assert code in {error.error_code for error in parsed.errors}


def test_structural_validation(tmp_path):
    empty = tmp_path / "empty.csv"
    empty.write_bytes(b"")
    with pytest.raises(FileValidationError, match="empty"):
        parse_file(empty)
    bad_header = tmp_path / "header.csv"
    bad_header.write_text("wrong\nvalue\n")
    with pytest.raises(FileValidationError, match="header"):
        parse_file(bad_header)
    header_only = tmp_path / "header-only.csv"
    header_only.write_text(",".join(HEADERS) + "\n")
    with pytest.raises(FileValidationError, match="no data"):
        parse_file(header_only)


def test_file_size_and_encoding_limits(tmp_path):
    large = tmp_path / "large.csv"
    large.write_bytes(b"x" * 11)
    with pytest.raises(FileValidationError, match="exceeds"):
        parse_file(large, max_bytes=10)
    invalid = tmp_path / "invalid.csv"
    invalid.write_bytes(b"\xff")
    with pytest.raises(FileValidationError, match="UTF-8"):
        parse_file(invalid)


def test_large_valid_file(tmp_path):
    path = tmp_path / "large-valid.csv"
    rows = [valid_row(settlement_id=f"s-{index}", provider_reference=f"p-{index}") for index in range(5_000)]
    write_rows(path, rows)
    parsed = parse_file(path)
    assert len(parsed.records) == 5_000
    assert not parsed.errors
