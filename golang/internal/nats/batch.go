package nats

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/nats-io/nats.go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

const (
	maxDeliveries = 3
	retryDelay    = 30 * time.Second
)

// delivery is a decoded message of a batch, with the span of its processing.
type delivery[T model.PayloadTypes] struct {
	msg     *nats.Msg
	ctx     context.Context
	span    trace.Span
	payload *T
}

// SubscribeBatch calls f with up to NATS_CONSUMER_BATCH_SIZE messages at once until
// ctx is cancelled.
//
// Messages are acked if f succeeds. A failed batch is repeated message by message, so
// one bad message does not fail the others. A message failing on its own is
// redelivered after retryDelay, and dropped after maxDeliveries.
func SubscribeBatch[T model.PayloadTypes](
	ctx context.Context,
	f func(ctx context.Context, batch []*T) error,
	opts ...func(*NatsSubscribeOpts),
) error {
	return consume[T](
		ctx,
		func(msgs []*nats.Msg, consumer string) {
			processBatch(ctx, msgs, consumer, f)
		},
		opts...,
	)
}

func processBatch[T model.PayloadTypes](
	ctx context.Context,
	msgs []*nats.Msg,
	consumer string,
	f func(ctx context.Context, batch []*T) error,
) {
	deliveries := make([]delivery[T], 0, len(msgs))
	for _, msg := range msgs {
		decoded, ok := decode[T](ctx, msg, consumer)
		if ok {
			deliveries = append(deliveries, decoded)
		}
	}
	if len(deliveries) == 0 {
		return
	}

	handle(ctx, deliveries, f)
	for _, delivery := range deliveries {
		delivery.span.End()
	}
}

// decode starts the processing span of msg. An undecodable message is terminated.
func decode[T model.PayloadTypes](
	ctx context.Context,
	msg *nats.Msg,
	consumer string,
) (delivery[T], bool) {
	msgCtx, span := startProcessSpan(ctx, msg, consumer)

	var payload *T
	err := json.Unmarshal(msg.Data, &payload)
	if err == nil && payload == nil {
		err = errors.New("message is null")
	}
	if err != nil {
		tracing.Error(msgCtx, fmt.Errorf("failed to unmarshal: %w", err))
		slog.ErrorContext(msgCtx, "Dropping undecodable message", "subject", msg.Subject, "error", err)
		msg.Term() // redelivery cannot fix it
		span.End()
		return delivery[T]{}, false
	}

	return delivery[T]{
		msg:     msg,
		ctx:     tracing.WithURL(msgCtx, (*payload).GetUrl()),
		span:    span,
		payload: payload,
	}, true
}

// startProcessSpan continues the trace of the publisher (if any) via the message headers.
func startProcessSpan(
	ctx context.Context,
	msg *nats.Msg,
	consumer string,
) (context.Context, trace.Span) {
	ctx = otel.GetTextMapPropagator().Extract(ctx, propagation.HeaderCarrier(msg.Header))
	return tracer.Start(ctx, "process "+msg.Subject,
		trace.WithSpanKind(trace.SpanKindConsumer),
		trace.WithAttributes(
			attribute.String("messaging.system", "nats"),
			attribute.String("messaging.operation.type", "process"),
			attribute.String("messaging.destination.name", msg.Subject),
			attribute.String("messaging.consumer.group.name", consumer),
		))
}

// handle runs f on the deliveries and acks, naks or terminates them accordingly.
func handle[T model.PayloadTypes](
	ctx context.Context,
	deliveries []delivery[T],
	f func(ctx context.Context, batch []*T) error,
) {
	err := run(ctx, deliveries, f)
	if ctx.Err() != nil {
		nakAll(deliveries) // interrupted by shutdown
		return
	}
	if err == nil {
		ackAll(deliveries)
		return
	}
	if len(deliveries) == 1 {
		retryOrGiveUp(deliveries[0], err)
		return
	}

	slog.WarnContext(ctx, "Batch failed, processing its messages one by one", "size", len(deliveries), "error", err)
	for i := range deliveries {
		handle(ctx, deliveries[i:i+1], f)
	}
}

// run calls f within a span linked to the spans of all its messages.
func run[T model.PayloadTypes](
	ctx context.Context,
	deliveries []delivery[T],
	f func(ctx context.Context, batch []*T) error,
) error {
	batch := make([]*T, 0, len(deliveries))
	links := make([]trace.Link, 0, len(deliveries))
	for _, delivery := range deliveries {
		batch = append(batch, delivery.payload)
		links = append(links, trace.LinkFromContext(delivery.ctx))
	}

	ctx, cancel := context.WithTimeout(ctx, messageTimeout)
	defer cancel()
	ctx, span := tracer.Start(ctx, "process batch",
		trace.WithLinks(links...),
		trace.WithAttributes(attribute.Int("messaging.batch.message_count", len(batch))),
	)
	defer span.End()

	err := f(ctx, batch)
	if err != nil {
		tracing.Error(ctx, err)
	}
	return err
}

func ackAll[T model.PayloadTypes](deliveries []delivery[T]) {
	for _, delivery := range deliveries {
		delivery.msg.Ack()
	}
}

func nakAll[T model.PayloadTypes](deliveries []delivery[T]) {
	for _, delivery := range deliveries {
		delivery.msg.Nak()
	}
}

func retryOrGiveUp[T model.PayloadTypes](
	failed delivery[T],
	cause error,
) {
	tracing.Error(failed.ctx, cause)
	url := (*failed.payload).GetUrl()

	metadata, err := failed.msg.Metadata()
	if err == nil && metadata.NumDelivered < maxDeliveries {
		slog.WarnContext(failed.ctx, "Failed to process, retrying", "url", url, "attempt", metadata.NumDelivered, "error", cause)
		failed.msg.NakWithDelay(retryDelay)
		return
	}

	slog.ErrorContext(failed.ctx, "Giving up on message", "url", url, "error", cause)
	failed.msg.Term()
}
