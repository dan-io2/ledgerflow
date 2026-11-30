from ledgerflow_reconciliation.engine import ReconciliationEngine
from ledgerflow_reconciliation.models import Classification


def record(**changes):
    value = {"is_duplicate": False, "amount_minor": 5999, "internal_amount": 5999,
             "currency": "USD", "internal_currency": "USD", "transaction_type": "game_purchase",
             "internal_type": "game_purchase", "internal_id": "id", "internal_status": "completed", "posting_id": "posting"}
    value.update(changes)
    return value


def test_all_record_classifications():
    classify = ReconciliationEngine._classify
    assert classify(record())[0] == Classification.MATCHED
    assert classify(record(is_duplicate=True))[0] == Classification.DUPLICATE_SETTLEMENT
    assert classify(record(internal_id=None))[0] == Classification.MISSING_INTERNAL
    assert classify(record(internal_status="pending"))[0] == Classification.MISSING_INTERNAL
    assert classify(record(currency="EUR"))[0] == Classification.CURRENCY_MISMATCH
    assert classify(record(amount_minor=6000))[0] == Classification.AMOUNT_MISMATCH
    assert classify(record(transaction_type="refund"))[0] == Classification.REFUND_MISMATCH
    assert classify(record(transaction_type="refund", internal_type="refund", amount_minor=100))[0] == Classification.REFUND_MISMATCH
