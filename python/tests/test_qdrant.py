from opentelemetry import trace
from qdrant_client import models

import qdrant
from model import SearchDoc
from conftest import GITHUB
from conftest import span_exporter


def ids(points: list[models.ScoredPoint]) -> list[int]:
    return [point.id for point in points]


def test_search_ranks_closest_match_first():
    assert ids(qdrant.search("query"))[0] == 3


def test_search_only_returns_given_base_url():
    assert ids(qdrant.search("query", base_url=GITHUB)) == [2, 1]


def test_query_by_base_url_returns_newest_first():
    assert ids(qdrant.query_by_base_url(GITHUB)) == [2, 1]


def test_query_by_base_url_records_client_span():
    qdrant.query_by_base_url(GITHUB)

    [span] = span_exporter.get_finished_spans()
    assert span.name == "qdrant query_by_base_url"
    assert span.kind == trace.SpanKind.CLIENT
    assert span.attributes["peer.service"] == "qdrant"
    assert span.attributes["qdrant.base_url"] == GITHUB
    assert span.attributes["qdrant.result_count"] == 2


def test_index_creates_collection_and_makes_documents_searchable(monkeypatch):
    monkeypatch.setattr(qdrant, "COLLECTION_NAME", "fresh")

    qdrant.index([
        SearchDoc(url="https://news.example/a", title="A", date="2026-02-01T00:00:00Z"),
        SearchDoc(url=None, title="skipped without url"),
    ])

    [document] = qdrant.query_by_base_url("https://news.example")
    assert document.payload["title"] == "A"


def test_index_overwrites_document_with_same_url():
    doc = SearchDoc(url=f"{GITHUB}/repo", title="old")
    qdrant.index([doc])
    qdrant.index([doc.model_copy(update={"title": "new"})])

    titles = [point.payload.get("title") for point in qdrant.search("query", base_url=GITHUB)]
    assert titles.count("new") == 1
    assert "old" not in titles


def test_query_by_base_url_accepts_bare_host():
    assert ids(qdrant.query_by_base_url("github.com")) == [2, 1]


def test_search_boosts_keyword_match_over_closer_vector():
    assert ids(qdrant.search("gopher"))[0] == 1


def test_results_leave_out_bm25_text():
    [document] = qdrant.search("gopher", limit=1)

    assert "text" not in document.payload
