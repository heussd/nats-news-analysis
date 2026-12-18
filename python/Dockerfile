# Install uv
FROM python:3.12-slim AS base
COPY --from=ghcr.io/astral-sh/uv:latest /uv /uvx /bin/

# Change the working directory to the `app` directory
WORKDIR /app

# Install dependencies
COPY uv.lock pyproject.toml ./
RUN uv sync --locked --no-install-project --no-editable --compile-bytecode

ENV HF_HOME=/.cache/
ARG HF_HOME=/.cache/

RUN uv run python -c "from sentence_transformers import SentenceTransformer; SentenceTransformer('google/embeddinggemma-2')"

ENV HF_HUB_OFFLINE=1 \
    TRANSFORMERS_OFFLINE=1 \
    F_DATASETS_OFFLINE=1 \
    ONNX_RUNTIME_OFFLINE=1 \
    ORT_DISABLE_ALL_LOGS=1


FROM base AS devcontainer

RUN apt update && apt install -y --no-install-recommends \
    golang \
    git \
    locales \
    make && \
    rm -rf /var/lib/apt/lists/*

RUN echo "en_US.UTF-8 UTF-8" >> /etc/locale.gen && \
    locale-gen

RUN go install github.com/nats-io/natscli/nats@latest

ENV PATH="/root/go/bin:${PATH}"


FROM base AS build

COPY static ./static
COPY *.py ./

# Sync the project
RUN --mount=type=cache,target=/root/.cache/uv \
    uv sync --locked --no-editable --compile-bytecode


ENV PYTHONUNBUFFERED=1 \
    PYTHONDONTWRITEBYTECODE=1


FROM build AS search-mcp-server

# FastMCP's own Rich log handler would bypass the JSON handler from tracing.init.
ENV FASTMCP_LOG_ENABLED=false

CMD ["uv", "run", "mcp-server.py"]


FROM build AS search-rest-server

CMD ["uv", "run", "rest_server.py"]


FROM build AS news-indexer

CMD ["uv", "run", "news-indexer.py"]

