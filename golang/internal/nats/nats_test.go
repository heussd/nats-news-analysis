package nats

import (
	"context"
	"fmt"
	"math/rand"
	"testing"

	"github.com/dlclark/regexp2"
	"github.com/heussd/nats-news-analysis/internal/model"
	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/assert"
)

var testStreamOpts = &NatsStreamOpts{
	StreamName:  "test-stream1",
	SubjectName: "test.*",
}

var testSubscribeOpts = &NatsSubscribeOpts{
	NatsStreamOpts:           *testStreamOpts,
	ConsumerName:             "default",
	TerminateAfterOneMessage: true,
}

func TestPushAndPull(t *testing.T) {
	props := testStreamOpts
	consumer := testSubscribeOpts

	_ = js.DeleteStream(props.StreamName)
	defer func() {
		// Clean up the test stream after the test
		_ = js.DeleteStream(props.StreamName)
	}()

	_, err := addStream(*props)

	assert.NoError(t, err)
	_, err = addConsumer(*consumer)
	assert.NoError(t, err)

	url := "https://www.tagesschau.de/"
	_, err = Publish(
		context.Background(),
		model.Match{
			Url: url,
			Keywords: []model.Keyword{
				{
					Text:   fmt.Sprintf("Test-%d", rand.Intn(1000)), // Avoid deduplication with random
					Regexp: *regexp2.MustCompile("(?i)^(?=.*(king|queen))(?=.*long).*", 0),
				},
			},
		},
		PublishSubject("test.subject"),
	)
	assert.NoError(t, err)
	err = Subscribe(
		context.Background(),
		func(_ context.Context, m *model.Match) {
			fmt.Printf("%+v\n", m)
			assert.Equal(t, url, m.Url)
		},
		SubscribeStream(testStreamOpts.StreamName),
		SubscribeSubject(testStreamOpts.SubjectName),
		DeliverAll(),
		StopAfterOneMessage(),
	)
	assert.NoError(t, err)
}

func TestAddStream(t *testing.T) {
	opts := testStreamOpts
	opts.StreamName = "test-stream"

	defer func() {
		// Clean up the test stream after the test
		if err := js.DeleteStream(opts.StreamName); err != nil && err != nats.ErrStreamNotFound {
			t.Fatalf("Failed to delete test stream: %v", err)
		}
	}()

	s, err := addStream(*opts)
	assert.NoError(t, err)
	assert.NotNil(t, s)
	assert.Equal(t, opts.StreamName, s.Config.Name)

	s, err = addStream(*opts)
	assert.NoError(t, err)
	assert.NotNil(t, s)
	assert.Equal(t, opts.StreamName, s.Config.Name)
}

func TestGenerateMessageId(t *testing.T) {
	match := model.Match{
		Url: "https://example.com",
		Keywords: []model.Keyword{
			{
				Text:   "Test Keyword",
				Regexp: *regexp2.MustCompile("(?i)^(?=.*(king|queen))(?=.*long).*", 0),
			},
		},
	}

	id := generateMessageId("test-prefix", match)
	assert.NotEmpty(t, id)

	id4 := generateMessageId("test-prefix", match)
	assert.Equal(t, id, id4, "Message IDs should be the same for the same match")

	match2 := match
	match2.Keywords[0].Text = "Something else"
	id2 := generateMessageId("test-prefix", match2)
	assert.NotEqual(t, id, id2, "Message IDs should be different for different keyword texts")

	match3 := match
	match3.Url = "https://another-example.com"
	id3 := generateMessageId("test-prefix", match3)
	assert.NotEqual(t, id, id3, "Message IDs should be different for different URLs")
}

func TestWaiting(t *testing.T) {
	WaitFor("news.*")
}
