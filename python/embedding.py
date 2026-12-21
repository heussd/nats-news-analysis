from ollama import Client
from opentelemetry import trace

MODEL = "embeddinggemma-2:270m"
# Ollama does not apply the model's prompts; these are the "SearchQuery" and "Document"
# prompts from google/embeddinggemma-2's config_sentence_transformers.json.
QUERY_PROMPT = "task: search result | query: "
DOCUMENT_PROMPT = "title: none | text: "

# Reads the server address from OLLAMA_HOST.
client = Client()
tracer = trace.get_tracer(__name__)


def embed(
    text: str,
    is_query: bool = False,
) -> list[float]:
    prompt = QUERY_PROMPT if is_query else DOCUMENT_PROMPT
    # peer.service makes Ollama its own node in Tempo's service graph.
    with tracer.start_as_current_span(
        "embed",
        kind=trace.SpanKind.CLIENT,
        attributes={
            "peer.service": "ollama",
            "gen_ai.operation.name": "embeddings",
            "gen_ai.request.model": MODEL,
        },
    ):
        response = client.embed(
            model=MODEL,
            input=prompt + text,
        )
    return response.embeddings[0]


if __name__ == "__main__":
    dense = embed(
        "What causes the northern lights?",
        is_query=True,
    )
    print(len(dense))
