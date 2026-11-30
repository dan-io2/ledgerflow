from fastapi.testclient import TestClient

from ledgerflow_reconciliation.service import create_app


def test_internal_service_requires_token():
    client = TestClient(create_app(database=object(), service_token="secret-token"))
    response = client.post("/internal/v1/settlements", content=b"data", headers={"X-Filename": "batch.csv"})
    assert response.status_code == 401


def test_internal_service_rejects_format_and_oversize_before_database():
    client = TestClient(create_app(database=object(), service_token="secret-token"))
    headers = {"X-Service-Token": "secret-token", "X-Filename": "batch.txt"}
    assert client.post("/internal/v1/settlements", content=b"data", headers=headers).status_code == 415
    headers["X-Filename"] = "batch.csv"
    headers["Content-Length"] = str(10 * 1024 * 1024 + 1)
    assert client.post("/internal/v1/settlements", content=b"data", headers=headers).status_code == 413
