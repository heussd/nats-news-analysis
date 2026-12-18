import os
from dotenv import load_dotenv

load_dotenv()

NATS_URL = os.getenv("NATS_URL", "nats://localhost:4222")
NATS_STREAM_NAME = os.getenv("NATS_STREAM_NAME", "news")
NATS_CONSUMER_NAME = os.getenv("NATS_CONSUMER_NAME", "indexer")
