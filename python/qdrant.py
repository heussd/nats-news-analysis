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

# "text" (title, excerpt and content) only exists for BM25 scoring; results leave it out.
RESULT_PAYLOAD = models.PayloadSelectorExclude(exclude=["text"])

client = QdrantClient(url=QDRANT_SERVER)
tracer = trace.get_tracer(__name__)


def base_url_filter(base_url: str | None) -> models.Filter | None:
    if not base_url:
        return None

    # Accepts both "https://github.com" (baseUrl) and "github.com" (host).
    return models.Filter(
        should=[
            models.FieldCondition(
                key="baseUrl",
                match=models.MatchValue(value=base_url),
            ),
            models.FieldCondition(
                key="host",
                match=models.MatchValue(value=base_url),
            ),
        ],
    )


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


def search(
    text: str,
    limit: int = 10,
    base_url: str | None = None,
) -> list[models.ScoredPoint]:
    with start_span(
        "qdrant search",
        {
            "qdrant.base_url": base_url or "",
            "qdrant.limit": limit,
        },
    ) as span:
        query_filter = base_url_filter(base_url)

        response = client.query_points(
            collection_name=COLLECTION_NAME,
            prefetch=[
                models.Prefetch(
                    query=embed(
                        text,
                        is_query=True,
                    ),
                    using="dense",
                    filter=query_filter,
                    limit=limit * 2,
                ),
                models.Prefetch(
                    query=models.TextQuery(text=text),
                    using="text",
                    filter=query_filter,
                    limit=limit * 2,
                ),
            ],
            query=models.FusionQuery(fusion=models.Fusion.RRF),
            limit=limit,
            with_payload=RESULT_PAYLOAD,
        )
        span.set_attribute("qdrant.result_count", len(response.points))
        return response.points


def query_by_base_url(
    base_url: str,
    limit: int = 10,
) -> list[models.ScoredPoint]:
    with start_span(
        "qdrant query_by_base_url",
        {
            "qdrant.base_url": base_url,
            "qdrant.limit": limit,
        },
    ) as span:
        response = client.query_points(
            collection_name=COLLECTION_NAME,
            query=models.OrderByQuery(
                order_by=models.OrderBy(
                    key="date",
                    direction=models.Direction.DESC,
                ),
            ),
            query_filter=base_url_filter(base_url),
            limit=limit,
            with_payload=RESULT_PAYLOAD,
        )
        span.set_attribute("qdrant.result_count", len(response.points))
        return response.points
