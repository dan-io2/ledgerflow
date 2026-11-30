import json
from uuid import UUID

from ledgerflow_reconciliation.generator import generate_rows, write_csv
from ledgerflow_reconciliation.logging_config import JsonFormatter
from ledgerflow_reconciliation.reporting import ReportService


TX = {"id": UUID("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa"), "type": "game_purchase", "amount_minor": 5999, "currency": "USD", "settlement_date": "2026-10-28"}


def test_generator_is_deterministic_and_supports_scenarios(tmp_path):
    assert generate_rows([TX], 7, "matching") == generate_rows([TX], 7, "matching")
    assert generate_rows([TX], 7, "amount_mismatch")[0]["amount_minor"] == "6000"
    assert generate_rows([TX], 7, "currency_mismatch")[0]["currency"] == "EUR"
    assert len(generate_rows([TX], 7, "duplicate")) == 2
    assert generate_rows([TX], 7, "missing_internal")[0]["transaction_id"] != str(TX["id"])
    assert generate_rows([TX], 7, "invalid")[0]["amount_minor"] == "not-an-integer"
    output = tmp_path / "generated.csv"
    write_csv(output, generate_rows([TX], 7))
    assert output.read_text().startswith("settlement_id,transaction_id")


def test_text_and_json_reports_are_stable():
    report = {"run_id": "r", "batch_id": "b", "file_name": "x.csv", "cutoff_date": "2026-10-28",
              "summary": {"total_records": 1, "total_reconciled_value_minor": 5999,
                          "total_discrepancy_value_minor": 0, "counts": {"MATCHED": 1}}}
    assert "MATCHED: 1" in ReportService.to_text(report)
    assert json.loads(ReportService.to_json(report))["run_id"] == "r"
    assert ReportService._jsonable({"transaction_id": UUID("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa")})["transaction_id"].startswith("aaaaaaaa")


def test_json_log_formatter():
    import logging
    record = logging.LogRecord("test", logging.INFO, __file__, 1, "safe %s", ("message",), None)
    assert json.loads(JsonFormatter().format(record))["message"] == "safe message"
