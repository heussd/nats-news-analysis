from fastmcp import FastMCP
from fastmcp.server.providers.openapi import MCPType
from fastmcp.server.providers.openapi import RouteMap

import tracing
from rest_server import app

mcp = FastMCP.from_fastapi(
    app=app,
    name="News Desk",
    route_maps=[
        RouteMap(
            methods=["POST"],
            pattern=r"^/search$",
            mcp_type=MCPType.TOOL,
        ),
        RouteMap(mcp_type=MCPType.EXCLUDE),
    ],
)


if __name__ == "__main__":
    tracing.init("search-mcp-server")
    # log_config=None keeps uvicorn's access and error logs on the JSON handler from tracing.init.
    mcp.run(
        transport="streamable-http",
        host="0.0.0.0",
        uvicorn_config={"log_config": None},
    )
