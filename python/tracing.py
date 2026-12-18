import logging
import os

from opentelemetry import trace
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.instrumentation.logging import LoggingInstrumentor
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import BatchSpanProcessor
from pythonjsonlogger.core import RESERVED_ATTRS
from pythonjsonlogger.json import JsonFormatter

# Mirrors golang/internal/tracing: export is only enabled when an OTLP endpoint is set.
OTLP_ENDPOINT_VARIABLES = [
    "OTEL_EXPORTER_OTLP_ENDPOINT",
    "OTEL_EXPORTER_OTLP_TRACES_ENDPOINT",
]

# Same field names as the Go services' zerolog output; Grafana links "trace_id" in Loki to Tempo.
LOG_FORMATTER = JsonFormatter(
    [
        "asctime",
        "levelname",
        "message",
        "otelTraceID",
    ],
    rename_fields={
        "asctime": "time",
        "levelname": "level",
        "otelTraceID": "trace_id",
    },
    reserved_attrs=[
        *RESERVED_ATTRS,
        "color_message",
        "otelServiceName",
        "otelSpanID",
        "otelTraceSampled",
    ],
)

logger = logging.getLogger(__name__)


def init(service_name: str) -> None:
    init_logging()
    init_tracing(service_name)


def init_logging() -> None:
    LoggingInstrumentor().instrument(inject_trace_context=True)
    handler = logging.StreamHandler()
    handler.setFormatter(LOG_FORMATTER)
    logging.basicConfig(
        level=logging.INFO,
        handlers=[handler],
    )


def init_tracing(service_name: str) -> None:
    if not any(os.getenv(variable) for variable in OTLP_ENDPOINT_VARIABLES):
        return

    resource = Resource.create(
        {"service.name": os.getenv("OTEL_SERVICE_NAME", service_name)},
    )
    provider = TracerProvider(resource=resource)
    provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter()))
    trace.set_tracer_provider(provider)
    logger.info(
        "Tracing enabled for %s",
        service_name,
    )
