from fastapi import APIRouter, HTTPException, Query
from qdrant_client import models
from qdrant_client.http.exceptions import ApiException

import qdrant
from model import SearchRequest
from model import SearchResponse
from model import SearchResult

router = APIRouter()


def fetch_points(
    query: str,
    top: int,
    base_url: str | None,
) -> list[models.ScoredPoint]:
    if base_url:
        return qdrant.query_by_base_url(
            base_url,
            limit=top,
        )

    return qdrant.search(
        query,
        limit=top,
    )


def find(
    query: str,
    top: int,
    base_url: str | None,
) -> SearchResponse:
    try:
        points = fetch_points(
            query,
            top,
            base_url,
        )
    except ApiException as exc:
        raise HTTPException(status_code=502, detail=f"Search backend error: {exc}") from exc

    results = [SearchResult(**point.payload, score=point.score) for point in points]
    return SearchResponse(value=results)


@router.get("/search")
def search_get(
    q: str = Query(min_length=1),
    n: int = Query(default=10, ge=1, le=200),
    u: str | None = None,
) -> SearchResponse:
    return find(
        query=q,
        top=n,
        base_url=u,
    )


# operation_id and docstring become the MCP tool name and description (see mcp-server.py).
@router.post("/search", operation_id="search")
def search_post(payload: SearchRequest) -> SearchResponse:
    """
    Find related news to a query with a multi-language, hybrid (semantic and keyword) search.
    Do not search for generic terms such as "latest technology trends 2025",
    but for specific technologies, keywords, names, events, etc.
    """
    return find(
        query=payload.query,
        top=payload.top,
        base_url=payload.baseUrl,
    )
