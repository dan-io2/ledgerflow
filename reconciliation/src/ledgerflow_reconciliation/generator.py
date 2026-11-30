import csv
import random
from datetime import date
from pathlib import Path
from uuid import NAMESPACE_URL, uuid5

from .parser import HEADERS


def generate_rows(transactions: list[dict], seed: int = 1, scenario: str = "matching") -> list[dict[str, str]]:
    rng = random.Random(seed)
    rows: list[dict[str, str]] = []
    scenarios = ["matching", "amount_mismatch", "currency_mismatch", "duplicate", "missing_internal", "invalid"]
    for index, transaction in enumerate(transactions):
        selected = scenarios[index % len(scenarios)] if scenario == "mixed" else scenario
        transaction_id = str(transaction["id"])
        amount = int(transaction["amount_minor"])
        currency = str(transaction["currency"])
        row = {
            "settlement_id": f"stl-{seed}-{index:06d}",
            "transaction_id": transaction_id,
            "transaction_type": str(transaction["type"]),
            "amount_minor": str(amount),
            "currency": currency,
            "settlement_date": str(transaction.get("settlement_date") or date.today()),
            "provider_reference": f"provider-{seed}-{rng.randrange(10**12):012d}",
        }
        if selected == "amount_mismatch":
            row["amount_minor"] = str(amount + 1)
        elif selected == "currency_mismatch":
            row["currency"] = "EUR" if currency != "EUR" else "USD"
        elif selected == "missing_internal":
            row["transaction_id"] = str(uuid5(NAMESPACE_URL, f"ledgerflow:{seed}:{index}"))
        elif selected == "invalid":
            row["amount_minor"] = "not-an-integer"
        rows.append(row)
        if selected == "duplicate":
            rows.append(dict(row))
    return rows


def write_csv(path: str | Path, rows: list[dict[str, str]]) -> None:
    with Path(path).open("w", newline="", encoding="utf-8") as output:
        writer = csv.DictWriter(output, fieldnames=HEADERS)
        writer.writeheader()
        writer.writerows(rows)
