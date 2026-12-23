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


