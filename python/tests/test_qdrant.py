import qdrant
from model import SearchDoc
from conftest import GITHUB


def stored_payloads() -> list[dict]:
    points, _ = qdrant.client.scroll(qdrant.COLLECTION_NAME)
    return [point.payload for point in points]


def test_index_creates_collection_and_stores_documents():
    qdrant.index([
        SearchDoc(url="https://news.example/a", title="A", date="2026-02-01T00:00:00Z"),
        SearchDoc(url=None, title="skipped without url"),
    ])

    [payload] = stored_payloads()
    assert payload["title"] == "A"
    assert payload["baseUrl"] == "https://news.example"
    assert payload["host"] == "news.example"


def test_index_overwrites_document_with_same_url():
    doc = SearchDoc(url=f"{GITHUB}/repo", title="old")
    qdrant.index([doc])
    qdrant.index([doc.model_copy(update={"title": "new"})])

    assert [payload["title"] for payload in stored_payloads()] == ["new"]
