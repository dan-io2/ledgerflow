import json
from contextlib import contextmanager
from typing import Iterator

import psycopg
from psycopg.rows import dict_row

from .models import IngestionError, SettlementRecord


class Database:
    def __init__(self, dsn: str):
        self.dsn = dsn

    @contextmanager
    def connect(self) -> Iterator[psycopg.Connection]:
        with psycopg.connect(self.dsn, row_factory=dict_row, connect_timeout=10) as connection:
            yield connection

    @staticmethod
    def configure_transaction(connection: psycopg.Connection) -> None:
        connection.execute("SET LOCAL statement_timeout = '30s'")
        connection.execute("SET LOCAL lock_timeout = '10s'")

    def insert_record(self, connection: psycopg.Connection, batch_id, record: SettlementRecord) -> None:
        connection.execute(
            """INSERT INTO settlement_records
               (batch_id, row_number, settlement_id, transaction_id, transaction_type,
                amount_minor, currency, settlement_date, provider_reference, is_duplicate, raw_data)
               VALUES (%s,%s,%s,%s,%s,%s,%s,%s,%s,%s,%s)""",
            (batch_id, record.row_number, record.settlement_id, record.transaction_id,
             record.transaction_type, record.amount_minor, record.currency,
             record.settlement_date, record.provider_reference, record.is_duplicate,
             json.dumps(record.raw_data)),
        )

    def insert_error(self, connection: psycopg.Connection, batch_id, error: IngestionError) -> None:
        connection.execute(
            """INSERT INTO settlement_ingestion_errors
               (batch_id, row_number, error_code, field_name, message, raw_data)
               VALUES (%s,%s,%s,%s,%s,%s)""",
            (batch_id, error.row_number, error.error_code, error.field_name,
             error.message, json.dumps(error.raw_data)),
        )
