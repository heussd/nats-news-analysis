import os
import uuid
from contextlib import AbstractContextManager
from datetime import datetime
from urllib.parse import urlparse

from opentelemetry import trace
from qdrant_client import QdrantClient
from qdrant_client import models

from embedding import embed
from model import SearchDoc

QDRANT_SERVER = os.getenv("QDRANT_SERVER", "http://localhost:6333")
COLLECTION_NAME = os.getenv("QDRANT_COLLECTION", "news")

client = QdrantClient(url=QDRANT_SERVER)
tracer = trace.get_tracer(__name__)


def start_span(
    name: str,
    attributes: dict[str, str | int],
) -> AbstractContextManager[trace.Span]:
    # peer.service makes Qdrant its own node in Tempo's service graph.
    return tracer.start_as_current_span(
        name,
        kind=trace.SpanKind.CLIENT,
        attributes={
            "peer.service": "qdrant",
            "db.system.name": "qdrant",
            "db.collection.name": COLLECTION_NAME,
            **attributes,
        },
    )


def ensure_collection(dense_size: int) -> None:
    if client.collection_exists(COLLECTION_NAME):
        return

    client.create_collection(
        collection_name=COLLECTION_NAME,
        vectors_config={
            "dense": models.VectorParams(
                size=dense_size,
                distance=models.Distance.COSINE,
            ),
        },
    )
    client.create_payload_index(
        collection_name=COLLECTION_NAME,
        field_name="text",
        field_schema=models.TextIndexParams(
            type=models.TextIndexType.TEXT,
            scoring=True,
        ),
    )
    client.create_payload_index(
        collection_name=COLLECTION_NAME,
        field_name="baseUrl",
        field_schema=models.PayloadSchemaType.KEYWORD,
    )
    client.create_payload_index(
        collection_name=COLLECTION_NAME,
        field_name="host",
        field_schema=models.PayloadSchemaType.KEYWORD,
    )
    client.create_payload_index(
        collection_name=COLLECTION_NAME,
        field_name="date",
        field_schema=models.PayloadSchemaType.DATETIME,
    )


def to_point(doc: SearchDoc) -> models.PointStruct:
    text = f"{doc.title} {doc.excerpt} {doc.content}"

    return models.PointStruct(
        # Derived from the URL so re-indexing a document overwrites it.
        id=str(uuid.uuid5(uuid.NAMESPACE_URL, doc.url)),
        vector={"dense": embed(text)},
        payload={
            "title": doc.title,
            "excerpt": doc.excerpt,
            "author": doc.author,
            "language": doc.language,
            "url": doc.url,
            "baseUrl": "/".join(doc.url.split("/")[:3]),
            "host": urlparse(doc.url).netloc,
            "content": doc.content,
            "text": text,
            "date": doc.date or datetime.now().astimezone().isoformat(),
        },
    )


def index(docs: list[SearchDoc]) -> None:
    with start_span(
        "qdrant index",
        {"qdrant.document_count": len(docs)},
    ) as span:
        points = [to_point(doc) for doc in docs if doc.url]
        span.set_attribute("qdrant.point_count", len(points))
        if not points:
            return

        ensure_collection(len(points[0].vector["dense"]))
        client.upsert(
            collection_name=COLLECTION_NAME,
            points=points,
        )
