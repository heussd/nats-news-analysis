import asyncio
import importlib

from fastmcp import Client

from conftest import GITHUB

mcp = importlib.import_module("mcp-server").mcp


async def list_tool_names() -> list[str]:
    async with Client(mcp) as client:
        tools = await client.list_tools()
        return [tool.name for tool in tools]


async def call_search(arguments: dict) -> dict:
    async with Client(mcp) as client:
        result = await client.call_tool("search", arguments)
        return result.structured_content


def test_only_search_is_exposed():
    assert asyncio.run(list_tool_names()) == ["search"]


def test_search_tool_uses_rest_server():
    result = asyncio.run(call_search({"query": "query", "baseUrl": GITHUB}))

    assert [document["date"] for document in result["value"]] == [
        "2026-06-01T00:00:00Z",
        "2026-01-01T00:00:00Z",
    ]
