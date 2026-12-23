// Package nats provides abstractions for interacting with NATS messaging service.
package nats

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/heussd/nats-news-analysis/internal/tracing"
	"github.com/heussd/nats-news-analysis/pkg/utils"
	"github.com/nats-io/nats.go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
)

var tracer = otel.Tracer("github.com/heussd/nats-news-analysis/internal/nats")

var (
	nc *nats.Conn
	js nats.JetStreamContext
	kv nats.KeyValue
)

var (
	NatsServer                      = utils.GetEnv("NATS_URL", nats.DefaultURL)
	NatsPullConsumerBatchSize       = utils.GetEnv("NATS_CONSUMER_BATCH_SIZE", "5")
	NatsPullConsumerBatchSizeInt, _ = strconv.Atoi(NatsPullConsumerBatchSize)
	NatsKeyValueBucket              = utils.GetEnv("NATS_KV_BUCKET", "article-urls-proposed")
)

func init() {
	for nc == nil {
		var err error
		nc, err = nats.Connect(NatsServer)
		if err != nil {
			slog.Warn("Could not connect to NATS server", "server", NatsServer, "error", err)
			time.Sleep(5 * time.Second)
		}
	}

	var err error
	if js, err = nc.JetStream(nats.PublishAsyncMaxPending(256)); err != nil {
		panic(err)
	}

	if kv, err = js.KeyValue(NatsKeyValueBucket); err != nil {
		if kv, err = js.CreateKeyValue(&nats.KeyValueConfig{
			Bucket: NatsKeyValueBucket,
			TTL:    time.Hour * 24 * 365,
		}); err != nil {
			panic(err)
		}
	}

	for key, value := range StreamConfigs {
		slog.Info("Init stream", "stream", key, "config", value)
		if _, err := addStream(value); err != nil {
			panic(err)
		}
	}
}

const (
	fetchWait = 60 * time.Second
	// messageTimeout bounds the processing of one message, incl. retries of
	// downstream calls (e.g. defuddle: 3 × 90s + backoff).
	messageTimeout = 5 * time.Minute
	// inProgressInterval must stay below the consumer's AckWait (default 30s).
	inProgressInterval = 10 * time.Second
)

// Subscribe calls f for each message until ctx is cancelled.
//
// A message is acked after f returns, or nak'ed for immediate redelivery if
// ctx got cancelled meanwhile. Errors inside f are f's to handle; the message
// is acked anyway, so it is not retried forever.
func Subscribe[T model.PayloadTypes](
	ctx context.Context,
	f func(ctx context.Context, m *T),
	opts ...func(*NatsSubscribeOpts),
) error {
	return consume[T](
		ctx,
		func(msgs []*nats.Msg, consumer string) {
			processEach(ctx, msgs, consumer, f)
		},
		opts...,
	)
}

// consume sets up the consumer of T and passes each fetched batch to handleBatch.
func consume[T model.PayloadTypes](
	ctx context.Context,
	handleBatch func(msgs []*nats.Msg, consumer string),
	opts ...func(*NatsSubscribeOpts),
) (err error) {
	props := GetDefaultStreamConfig[T]()
	for _, opt := range opts {
		opt(props)
	}

	if strings.TrimSpace(props.StreamName) == "" {
		return fmt.Errorf("configuration error: empty stream name in %+v", props)
	}

	slog.Info("Setting up NATS consumer", "config", props)

	if _, err = addConsumer(*props); err != nil {
		return fmt.Errorf("failed to add consumer: %w", err)
	}

	var sub *nats.Subscription
	if sub, err = js.PullSubscribe(props.SubjectName, props.ConsumerName); err != nil {
		return fmt.Errorf("failed to pull subscribe: %w", err)
	}

	for ctx.Err() == nil {
		fetchCtx, cancel := context.WithTimeout(ctx, fetchWait)
		msgs, err := sub.Fetch(NatsPullConsumerBatchSizeInt, nats.Context(fetchCtx))
		cancel()
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			continue // nothing to fetch, or shutdown
		}
		if err != nil {
			return fmt.Errorf("fetch failed: %w", err)
		}

		// Messages may wait for their predecessors in the batch longer than AckWait.
		stop := keepInProgress(msgs)
		handleBatch(msgs, props.ConsumerName)
		stop()

		if props.TerminateAfterOneMessage {
			break
		}
	}

	// Acks are sent asynchronously; push them out before the process exits.
	return nc.Flush()
}

// keepInProgress resets the AckWait of msgs until stop is called.
// Messages that are acked meanwhile are skipped by nats.
func keepInProgress(msgs []*nats.Msg) (stop func()) {
	ticker := time.NewTicker(inProgressInterval)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				for _, msg := range msgs {
					msg.InProgress()
				}
			}
		}
	}()
	return func() {
		ticker.Stop()
		close(done)
	}
}

func processEach[T model.PayloadTypes](
	ctx context.Context,
	msgs []*nats.Msg,
	consumer string,
	f func(ctx context.Context, m *T),
) {
	for _, msg := range msgs {
		if ctx.Err() != nil {
			msg.Nak() // shutdown: hand the rest of the batch back
			continue
		}
		process(ctx, msg, consumer, f)
	}
}

func process[T model.PayloadTypes](ctx context.Context, msg *nats.Msg, consumer string, f func(ctx context.Context, m *T)) {
	msgCtx, cancel := context.WithTimeout(ctx, messageTimeout)
	defer cancel()

	msgCtx, span := startProcessSpan(msgCtx, msg, consumer)
	defer span.End()

	var obj *T
	if err := json.Unmarshal(msg.Data, &obj); err != nil {
		tracing.Error(msgCtx, fmt.Errorf("failed to unmarshal: %w", err))
		slog.ErrorContext(msgCtx, "Dropping undecodable message", "subject", msg.Subject, "error", err)
		msg.Term() // redelivery cannot fix it
		return
	}
	if obj != nil {
		// Tag this span and everything below it with the URL being processed.
		msgCtx = tracing.WithURL(msgCtx, (*obj).GetUrl())
	}

	f(msgCtx, obj)

	if ctx.Err() != nil {
		msg.Nak() // interrupted by shutdown
		return
	}
	msg.Ack()
}

func Publish[T model.PayloadTypes](
	ctx context.Context,
	message T,
	opts ...func(*NatsPublishOpts),
) (*nats.PubAck, error) {
	// Copy, so options don't leak into the defaults of subsequent calls.
	props := *defaultNatsPublishOpts
	for _, opt := range opts {
		opt(&props)
	}

	// Workaround for https://github.com/nats-io/nats-server/issues/3272
	// Use KV storage for remembering what we already put on the queue.
	if props.PersistDeduplication && hasKV(message.GetUrl()) {
		return nil, nil // nothing sent, so no span either
	}

	spanOpts := []trace.SpanStartOption{
		trace.WithSpanKind(trace.SpanKindProducer),
		trace.WithAttributes(
			attribute.String("messaging.system", "nats"),
			attribute.String("messaging.operation.type", "send"),
			attribute.String("messaging.destination.name", props.Subject),
			attribute.String("messaging.message.id", props.NatsMessageID),
			// Overrides a URL inherited from ctx: this span is about the message sent.
			attribute.String(tracing.URLAttribute, message.GetUrl()),
		),
	}
	if props.NewTrace {
		// Start a new trace for this message, linked to the current span.
		spanOpts = append(spanOpts,
			trace.WithNewRoot(),
			trace.WithLinks(trace.LinkFromContext(ctx)))
	}
	ctx, span := tracer.Start(ctx, "publish "+props.Subject, spanOpts...)
	defer span.End()

	headers := nats.Header{}
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(headers))

	if props.NatsMessageID != "" {
		headers.Add(nats.MsgIdHdr, props.NatsMessageID)
	}

	var data []byte
	var err error
	if data, err = json.Marshal(message); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "cannot marshal")
		return nil, fmt.Errorf("cannot marshal: %w", err)
	}

	msg := &nats.Msg{
		Header:  headers,
		Subject: props.Subject,
		Data:    data,
	}

	var pubAck *nats.PubAck
	if pubAck, err = js.PublishMsg(msg); err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, "publish failed")
		return nil, fmt.Errorf("publish failed: %w", err)
	}
	span.SetAttributes(attribute.Bool("messaging.nats.duplicate", pubAck.Duplicate))

	if props.PersistDeduplication {
		putKV(message.GetUrl())
	}

	return pubAck, nil
}

func addStream(props NatsStreamOpts) (str *nats.StreamInfo, err error) {
	cfg := &nats.StreamConfig{
		Name:       props.StreamName,
		Subjects:   []string{props.SubjectName},
		Retention:  nats.LimitsPolicy,
		MaxAge:     time.Hour * 24 * 90,
		Duplicates: props.DupeWindow,
	}
	if str, err = js.AddStream(cfg); err != nil {
		if err == nats.ErrStreamNameAlreadyInUse {
			slog.Info("Stream already exists with different config, reconfiguring", "stream", props.StreamName)
			if str, err = js.UpdateStream(cfg); err != nil {
				slog.Error("Stream reconfiguration failed", "stream", props.StreamName, "error", err)
				return nil, err
			}
			return str, nil
		}
		return nil, err
	}
	slog.Info("Stream configured", "stream", props.StreamName)
	return str, nil
}

func addConsumer(props NatsSubscribeOpts) (consumer *nats.ConsumerInfo, err error) {
	if consumer, err = js.AddConsumer(
		props.StreamName,
		&nats.ConsumerConfig{
			Durable:       props.ConsumerName,
			DeliverPolicy: props.DeliverPolicy,
			AckPolicy:     nats.AckExplicitPolicy,
			FilterSubject: props.FilterSubject,
		}); err != nil {
		if err == nats.ErrConsumerNameAlreadyInUse {
			slog.Warn("Consumer already exists with different config", "consumer", props.ConsumerName)
			return nil, err
		}
		return nil, err
	}
	slog.Info("Consumer configured", "consumer", props.ConsumerName, "stream", props.StreamName)

	return consumer, nil
}

func generateMessageId(prefix string, match model.Match) string {
	hash := sha1.New()
	_, _ = io.WriteString(hash, match.Url)

	for _, entry := range match.Keywords {
		_, _ = io.WriteString(hash, entry.Text)
	}
	hexHash := hex.EncodeToString(hash.Sum(nil))

	return fmt.Sprintf("%s-%s", prefix, hexHash)
}

func workaroundNatsGoKVClientKeyBug(key string) string {
	hash := sha1.New()
	_, _ = io.WriteString(hash, key)

	return hex.EncodeToString(hash.Sum(nil))
}

func putKV(key string) {
	kv.Put(workaroundNatsGoKVClientKeyBug(key), []byte("1"))
}

func hasKV(key string) bool {
	if v, err := kv.Get(workaroundNatsGoKVClientKeyBug(key)); err == nil {
		value := string(v.Value())
		if value == "1" {
			return true
		}
	}
	return false
}

func WaitFor(subject string) {
	var s string
	for {
		if s, _ = js.StreamNameBySubject(subject); s != "" {
			break
		}
		slog.Info("Waiting for a stream to accept subject", "subject", subject)
		time.Sleep(time.Second * 2)
	}
}
