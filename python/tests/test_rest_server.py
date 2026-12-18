from fastapi.testclient import TestClient
from qdrant_client.http.exceptions import ResponseHandlingException

import qdrant
from conftest import GITHUB
from rest_server import app

client = TestClient(app)


def dates(response) -> list[str]:
    return [document["date"] for document in response.json()["value"]]


def test_search_returns_payload_with_score():
    response = client.get("/search", params={"q": "query", "n": 1})

    assert response.status_code == 200
    [document] = response.json()["value"]
    assert document["baseUrl"] == "https://example.com"
    assert isinstance(document["@search.score"], float)


def test_base_url_returns_newest_from_that_site():
    response = client.post("/search", json={"query": "query", "baseUrl": GITHUB})

    assert dates(response) == [
        "2026-06-01T00:00:00Z",
        "2026-01-01T00:00:00Z",
    ]


def test_backend_error_returns_bad_gateway(monkeypatch):
    def unreachable(*args, **kwargs):
        raise ResponseHandlingException(ConnectionError("qdrant is down"))

    monkeypatch.setattr(qdrant.client, "query_points", unreachable)

    response = client.get("/search", params={"q": "query"})

    assert response.status_code == 502
