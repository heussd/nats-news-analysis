import logging
import os

from opentelemetry import trace
from opentelemetry._logs import set_logger_provider
from opentelemetry.exporter.otlp.proto.http._log_exporter import OTLPLogExporter
from opentelemetry.exporter.otlp.proto.http.trace_exporter import OTLPSpanExporter
from opentelemetry.instrumentation.logging import LoggingInstrumentor
from opentelemetry.sdk._logs import LoggerProvider
from opentelemetry.sdk._logs.export import BatchLogRecordProcessor
from opentelemetry.sdk.resources import Resource
from opentelemetry.sdk.trace import TracerProvider
from opentelemetry.sdk.trace.export import BatchSpanProcessor
from pythonjsonlogger.core import RESERVED_ATTRS
from pythonjsonlogger.json import JsonFormatter

# Grafana links "trace_id" in Loki to Tempo.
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
    init_log_export(service_name)
    init_tracing(service_name)


# Mirrors golang/internal/tracing: export is only enabled when an OTLP endpoint is set.
def is_export_enabled(signal_endpoint_variable: str) -> bool:
    return bool(
        os.getenv("OTEL_EXPORTER_OTLP_ENDPOINT")
        or os.getenv(signal_endpoint_variable),
    )


def service_resource(service_name: str) -> Resource:
    return Resource.create(
        {"service.name": os.getenv("OTEL_SERVICE_NAME", service_name)},
    )


def init_logging() -> None:
    LoggingInstrumentor().instrument(inject_trace_context=True)
    handler = logging.StreamHandler()
    handler.setFormatter(LOG_FORMATTER)
    logging.basicConfig(
        level=logging.INFO,
        handlers=[handler],
    )


def init_log_export(service_name: str) -> None:
    if not is_export_enabled("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT"):
        return

    # LoggingInstrumentor already added the handler; it only lacks a provider.
    provider = LoggerProvider(resource=service_resource(service_name))
    provider.add_log_record_processor(BatchLogRecordProcessor(OTLPLogExporter()))
    set_logger_provider(provider)


def init_tracing(service_name: str) -> None:
    if not is_export_enabled("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT"):
        return

    provider = TracerProvider(resource=service_resource(service_name))
    provider.add_span_processor(BatchSpanProcessor(OTLPSpanExporter()))
    trace.set_tracer_provider(provider)
    logger.info(
        "Tracing enabled for %s",
        service_name,
    )
