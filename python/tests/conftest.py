import sys
import types

import pytest
from opentelemetry import trace
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import SimpleSpanProcessor
from opentelemetry.sdk.trace.export.in_memory_span_exporter import InMemorySpanExporter
from qdrant_client import QdrantClient

GITHUB = "https://github.com"

span_exporter = InMemorySpanExporter()
tracer_provider = TracerProvider()
tracer_provider.add_span_processor(SimpleSpanProcessor(span_exporter))
trace.set_tracer_provider(tracer_provider)

def embed_stub(text: str) -> list[float]:
    return [1.0, 0.0, 0.0]


# Replaces the real embedding module so tests don't download or load models.
embedding_stub = types.ModuleType("embedding")
embedding_stub.embed = embed_stub
sys.modules["embedding"] = embedding_stub

import qdrant  # noqa: E402  (must import after the embedding stub)


@pytest.fixture(autouse=True)
def collection(monkeypatch):
    monkeypatch.setattr(qdrant, "client", QdrantClient(":memory:"))
    span_exporter.clear()
