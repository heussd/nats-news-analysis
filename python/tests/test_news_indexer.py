import asyncio
import importlib
import json
import re
from types import SimpleNamespace

import pytest

import qdrant
import tracing
from conftest import span_exporter

news_indexer = importlib.import_module("news-indexer")

TRACE_ID = "4bf92f3577b34da6a3ce929d0e0e4736"
# Same pattern as the Loki "TraceID" derived field in compose.obs.yml.
LOKI_TRACE_ID = re.compile(r'"trace_id": ?"([0-9a-f]{32})"')


class FakeMsg:
    def __init__(
        self,
        data: bytes,
        headers: dict[str, str] | None = None,
    ):
        self.subject = "news.example"
        self.data = data
        self.headers = headers
        self.outcome = None
        self.metadata = SimpleNamespace(num_delivered=1)

    async def ack(self):
        self.outcome = "ack"

    async def nak(self, delay: int):
        self.outcome = f"retry in {delay}s"

    async def term(self):
        self.outcome = "term"


def news_message(**headers: str) -> FakeMsg:
    # JSON as published by golang/internal/model.News.
    news = {
        "title": "Gopher news",
        "description": "Short description",
        "contentRawText": "Full text",
        "published": "2026-09-01T00:00:00Z",
        "url": "https://golang.example/news/1",
        "wordCount": 2,
    }
    return FakeMsg(json.dumps(news).encode(), headers)


def test_indexes_go_news_message_and_acks():
    msg = news_message()

    asyncio.run(news_indexer.process(msg))

    [document], _ = qdrant.client.scroll(qdrant.COLLECTION_NAME)
    assert document.payload["excerpt"] == "Short description"
    assert document.payload["content"] == "Full text"
    assert document.payload["date"] == "2026-09-01T00:00:00Z"
    assert msg.outcome == "ack"


def test_continues_publisher_trace_from_go_headers():
    msg = news_message(Traceparent=f"00-{TRACE_ID}-00f067aa0ba902b7-01")

    asyncio.run(news_indexer.process(msg))

    process_span = next(
        span for span in span_exporter.get_finished_spans()
        if span.name == "process news.example"
    )
    assert format(process_span.context.trace_id, "032x") == TRACE_ID


def test_log_line_links_to_publisher_trace(caplog):
    tracing.init_logging()
    msg = FakeMsg(
        b"not json",
        {"Traceparent": f"00-{TRACE_ID}-00f067aa0ba902b7-01"},
    )

    asyncio.run(news_indexer.process(msg))

    line = tracing.LOG_FORMATTER.format(caplog.records[-1])
    assert LOKI_TRACE_ID.search(line).group(1) == TRACE_ID


def test_terminates_undecodable_message():
    msg = FakeMsg(b"not json")

    asyncio.run(news_indexer.process(msg))

    assert msg.outcome == "term"


@pytest.mark.parametrize(
    "attempt, outcome",
    [
        (1, "retry in 30s"),
        (2, "retry in 30s"),
        (3, "term"),
    ],
)
def test_retries_failed_indexing_then_gives_up(
    monkeypatch,
    attempt,
    outcome,
):
    def failing_index(docs):
        raise RuntimeError("qdrant is down")

    monkeypatch.setattr(qdrant, "index", failing_index)
    msg = news_message()
    msg.metadata.num_delivered = attempt

    asyncio.run(news_indexer.process(msg))

    assert msg.outcome == outcome
