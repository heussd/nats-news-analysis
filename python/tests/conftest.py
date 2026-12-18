import sys
import types
from urllib.parse import urlparse

import pytest
from opentelemetry import trace
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter
from qdrant_client import QdrantClient
from qdrant_client import models

GITHUB = "https://github.com"
EXAMPLE = "https://example.com"

span_exporter = InMemorySpanExporter()
tracer_provider = TracerProvider()
tracer_provider.add_span_processor(SimpleSpanProcessor(span_exporter))
trace.set_tracer_provider(tracer_provider)

QUERY_DENSE = [1.0, 0.0, 0.0]


def embed_stub(
    text: str,
    is_query: bool = False,
) -> list[float]:
    return QUERY_DENSE


# Replaces the real embedding module so tests don't download or load models.
embedding_stub = types.ModuleType("embedding")
embedding_stub.embed = embed_stub
sys.modules["embedding"] = embedding_stub

import qdrant  # noqa: E402  (must import after the embedding stub)


def point(
    point_id: int,
    dense: list[float],
    base_url: str,
    date: str,
    text: str = "",
) -> models.PointStruct:
    return models.PointStruct(
        id=point_id,
        vector={"dense": dense},
        payload={
            "baseUrl": base_url,
            "host": urlparse(base_url).netloc,
            "date": date,
            "text": text,
        },
    )


@pytest.fixture(autouse=True)
def collection(monkeypatch):
    client = QdrantClient(":memory:")
    client.create_collection(
        qdrant.COLLECTION_NAME,
        vectors_config={
            "dense": models.VectorParams(
                size=3,
                distance=models.Distance.COSINE,
            ),
        },
    )
    client.create_payload_index(
        qdrant.COLLECTION_NAME,
        "text",
        models.TextIndexParams(
            type=models.TextIndexType.TEXT,
            scoring=True,
        ),
    )
    client.upsert(
        qdrant.COLLECTION_NAME,
        [
            point(1, [0.0, 1.0, 0.0], GITHUB, "2026-01-01T00:00:00Z", "gopher conference"),
            point(2, [1.0, 0.1, 0.0], GITHUB, "2026-06-01T00:00:00Z"),
            point(3, [1.0, 0.0, 0.0], EXAMPLE, "2026-03-01T00:00:00Z"),
        ],
    )
    monkeypatch.setattr(qdrant, "client", client)
    span_exporter.clear()
