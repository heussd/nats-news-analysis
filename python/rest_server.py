from pathlib import Path

from fastapi import FastAPI, HTTPException
from fastapi.responses import HTMLResponse
from opentelemetry.instrumentation.fastapi import FastAPIInstrumentor
import uvicorn

import search_controller
import tracing

app = FastAPI(
    title="News Search REST API",
    description="REST wrapper for hybrid search in Qdrant.",
    version="1.0.0",
)
app.include_router(search_controller.router)
FastAPIInstrumentor.instrument_app(app)

BASE_DIR = Path(__file__).resolve().parent
UI_PATH = BASE_DIR / "static" / "index.html"


@app.get("/health")
def health() -> dict[str, str]:
    return {"status": "ok"}


@app.get("/", response_class=HTMLResponse)
def home() -> str:
    try:
        return UI_PATH.read_text(encoding="utf-8")
    except OSError as exc:
        raise HTTPException(status_code=500, detail=f"Unable to load UI file: {UI_PATH}") from exc


if __name__ == "__main__":
    tracing.init("search-rest-server")
    # log_config=None keeps uvicorn's access and error logs on the JSON handler from tracing.init.
    uvicorn.run(
        app,
        host="0.0.0.0",
        port=8000,
        log_config=None,
    )
