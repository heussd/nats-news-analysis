from pydantic import BaseModel
from pydantic import ConfigDict
from pydantic import Field


class SearchDoc(BaseModel):
    # Aliases are the JSON names of golang/internal/model.News, as published on NATS.
    model_config = ConfigDict(
        validate_by_alias=True,
        validate_by_name=True,
    )

    title: str = ""
    excerpt: str = Field(default="", validation_alias="description")
    author: str = ""
    language: str = ""
    url: str | None = None
    content: str = Field(default="", validation_alias="contentRawText")
    date: str | None = Field(default=None, validation_alias="published")


class SearchRequest(BaseModel):
    query: str = Field(
        min_length=1,
        description="The search query. Can be in any language. Search is keyword- and embedding-based.",
    )
    top: int = Field(
        default=10,
        ge=1,
        le=200,
        description="The number of results to return.",
    )
    baseUrl: str | None = Field(
        default=None,
        description=(
            "Optional site, such as github.com or https://github.com. "
            "If set, returns the latest news from that site and ignores the query."
        ),
    )


class SearchResult(SearchDoc):
    baseUrl: str | None = None
    host: str | None = None
    score: float = Field(serialization_alias="@search.score")


class SearchResponse(BaseModel):
    value: list[SearchResult]
