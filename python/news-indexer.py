import asyncio
import logging

import nats
from nats.aio.msg import Msg
from nats.errors import TimeoutError as FetchTimeoutError
from nats.js.api import ConsumerConfig
from nats.js.api import DeliverPolicy
from nats.js.client import JetStreamContext
from opentelemetry import propagate
from opentelemetry import trace
from pydantic import ValidationError

import config
import qdrant
import tracing
from model import SearchDoc

SUBJECT = "news.*"
FETCH_TIMEOUT_SECONDS = 60
MAX_DELIVERIES = 3
RETRY_DELAY_SECONDS = 30

logger = logging.getLogger(__name__)
tracer = trace.get_tracer(__name__)


def extract_trace_context(msg: Msg):
    # Go writes canonical header names ("Traceparent"); the propagator looks up lowercase.
    headers = {key.lower(): value for key, value in (msg.headers or {}).items()}
    return propagate.extract(headers)


async def retry_or_give_up(
    msg: Msg,
    url: str | None,
    error: Exception,
) -> None:
    attempt = msg.metadata.num_delivered
    if attempt < MAX_DELIVERIES:
        logger.warning(
            "Failed to index %s, attempt %d of %d: %s",
            url,
            attempt,
            MAX_DELIVERIES,
            error,
        )
        await msg.nak(delay=RETRY_DELAY_SECONDS)
        return

    logger.error(
        "Giving up on indexing %s after %d attempts: %s",
        url,
        attempt,
        error,
    )
    await msg.term()


async def process(msg: Msg) -> None:
    with tracer.start_as_current_span(
        f"process {msg.subject}",
        context=extract_trace_context(msg),
        kind=trace.SpanKind.CONSUMER,
        attributes={
            "messaging.system": "nats",
            "messaging.operation.type": "process",
            "messaging.destination.name": msg.subject,
            "messaging.consumer.group.name": config.NATS_CONSUMER_NAME,
        },
    ) as span:
        try:
            doc = SearchDoc.model_validate_json(msg.data)
        except ValidationError as exc:
            span.record_exception(exc)
            span.set_status(trace.StatusCode.ERROR, "undecodable message")
            logger.warning(
                "Dropping undecodable message on %s: %s",
                msg.subject,
                exc,
            )
            await msg.term()
            return

        span.set_attribute("url", doc.url or "")
        try:
            await asyncio.to_thread(qdrant.index, [doc])
        except Exception as exc:
            span.record_exception(exc)
            span.set_status(trace.StatusCode.ERROR, "indexing failed")
            await retry_or_give_up(
                msg,
                doc.url,
                exc,
            )
            return

        await msg.ack()


async def process_next(subscription: JetStreamContext.PullSubscription) -> None:
    # One message at a time, so none waits longer than AckWait while others are embedded.
    try:
        msgs = await subscription.fetch(1, timeout=FETCH_TIMEOUT_SECONDS)
    except FetchTimeoutError:
        return

    for msg in msgs:
        await process(msg)


async def run() -> None:
    nc = await nats.connect(config.NATS_URL)
    subscription = await nc.jetstream().pull_subscribe(
        SUBJECT,
        stream=config.NATS_STREAM_NAME,
        durable=config.NATS_CONSUMER_NAME,
        config=ConsumerConfig(deliver_policy=DeliverPolicy.ALL),
    )
    logger.info(
        "Indexing %s from %s into Qdrant",
        SUBJECT,
        config.NATS_URL,
    )

    while True:
        await process_next(subscription)


if __name__ == "__main__":
    tracing.init("news-indexer")
    asyncio.run(run())
