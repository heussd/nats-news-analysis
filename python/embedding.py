from sentence_transformers import SentenceTransformer

dense_model = SentenceTransformer("google/embeddinggemma-2")
# The default 2048 tokens makes CPU embedding of full articles take minutes.
dense_model.max_seq_length = 512


def embed(
    text: str,
    is_query: bool = False,
) -> list[float]:
    prompt_name = "SearchQuery" if is_query else "Document"
    return dense_model.encode(text, prompt_name=prompt_name).tolist()


if __name__ == "__main__":
    dense = embed(
        "What causes the northern lights?",
        is_query=True,
    )
    print(len(dense))
