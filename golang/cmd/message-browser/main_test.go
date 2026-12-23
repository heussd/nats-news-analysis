package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// longEnough pads a summary to the length of a usable analysis.
var longEnough = strings.Repeat(" word", 30)

type fakeStore struct {
	missing  bool
	first    uint64
	last     uint64
	payloads map[uint64]string
}

func (s fakeStore) StreamInfo(
	stream string,
	opts ...nats.JSOpt,
) (*nats.StreamInfo, error) {
	if s.missing {
		return nil, nats.ErrStreamNotFound
	}
	return &nats.StreamInfo{
		State: nats.StreamState{
			FirstSeq: s.first,
			LastSeq:  s.last,
		},
	}, nil
}

func (s fakeStore) GetMsg(
	name string,
	seq uint64,
	opts ...nats.JSOpt,
) (*nats.RawStreamMsg, error) {
	payload, found := s.payloads[seq]
	if !found {
		return nil, nats.ErrMsgNotFound
	}
	return &nats.RawStreamMsg{
		Sequence: seq,
		Time:     time.Date(2026, 12, 22, 9, 30, 0, 0, time.UTC),
		Data:     []byte(payload),
	}, nil
}

func storeWith(
	first uint64,
	last uint64,
) fakeStore {
	store := fakeStore{
		first:    first,
		last:     last,
		payloads: map[uint64]string{},
	}
	for seq := first; seq <= last; seq++ {
		store.payloads[seq] = `{"title":"headline"}`
	}
	return store
}

func sequences(data pageData) []uint64 {
	var result []uint64
	for _, article := range data.Articles {
		result = append(result, article.Seq)
	}
	return result
}

func descending(
	high uint64,
	low uint64,
) []uint64 {
	var result []uint64
	for seq := high; seq >= low; seq-- {
		result = append(result, seq)
	}
	return result
}

func TestPagesRunFromLatestToOldest(t *testing.T) {
	store := storeWith(1, 120)

	cases := []struct {
		before     uint64
		expected   []uint64
		nextBefore uint64
	}{
		{before: 0, expected: descending(120, 71), nextBefore: 71},
		{before: 71, expected: descending(70, 21), nextBefore: 21},
		{before: 21, expected: descending(20, 1), nextBefore: 0},
		{before: 1, expected: nil, nextBefore: 0},
		{before: 9999, expected: descending(120, 71), nextBefore: 71},
	}

	for _, c := range cases {
		data, err := readPage(t.Context(), store, newsFeed, c.before)
		require.NoError(t, err)
		assert.Equal(t, c.expected, sequences(data), "before=%d", c.before)
		assert.Equal(t, c.nextBefore, data.Before, "before=%d", c.before)
	}
}

func TestDeletedMessagesDoNotShortenThePage(t *testing.T) {
	store := storeWith(1, 200)
	for seq := uint64(91); seq <= 180; seq++ {
		delete(store.payloads, seq)
	}

	data, err := readPage(t.Context(), store, newsFeed, 0)

	require.NoError(t, err)
	expected := append(descending(200, 181), descending(90, 61)...)
	assert.Equal(t, expected, sequences(data))
	assert.Equal(t, uint64(61), data.Before)
}

func TestEmptyStreams(t *testing.T) {
	neverUsed := fakeStore{first: 0, last: 0}
	purged := fakeStore{first: 8, last: 7}

	for _, store := range []fakeStore{neverUsed, purged} {
		data, err := readPage(t.Context(), store, newsFeed, 0)

		require.NoError(t, err)
		assert.Empty(t, data.Articles)
		assert.Zero(t, data.Before)
	}
}

func get(
	store messageStore,
	target string,
) *httptest.ResponseRecorder {
	response := httptest.NewRecorder()
	routes(store).ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
	return response
}

func TestPageShowsNewsFieldsEscaped(t *testing.T) {
	store := storeWith(1, 1)
	store.payloads[1] = `{
		"title": "<script>alert(1)</script>",
		"description": "Teaser",
		"site": "Example",
		"domain": "example.com",
		"language": "en",
		"published": "2026-12-21T16:26:21+00:00",
		"author": "Jane Doe",
		"wordCount": 42,
		"url": "javascript:alert(2)"
	}`

	body := get(store, "/").Body.String()

	assert.NotContains(t, body, "<script>alert")
	assert.NotContains(t, body, `href="javascript:`)
	for _, expected := range []string{
		"&lt;script&gt;",
		"Teaser",
		"Example · en",
		"published 21 Dec 2026",
		"queued 22 Dec 2026, 09:30 UTC",
		"Read on example.com",
		"Jane Doe",
		"42 words",
	} {
		assert.Contains(t, body, expected)
	}
}

func TestPageOmitsMissingFieldsAndKeepsUnknownDates(t *testing.T) {
	store := storeWith(1, 3)
	store.payloads[1] = `{"url":"https://example.com/untitled"}`
	store.payloads[2] = `{"title":"dated","published":"Dec 21, 2026"}`
	store.payloads[3] = `not json`

	body := get(store, "/").Body.String()

	assert.Contains(t, body, ">https://example.com/untitled</a>")
	assert.Contains(t, body, "published Dec 21, 2026")
	assert.Contains(t, body, "<pre>not json</pre>")
	assert.NotContains(t, body, `class="summary"`)
	assert.NotContains(t, body, "words</li>")
	assert.NotContains(t, body, "Older")
}

func TestBookmarksShowAnalysisKeywordsAndRaindropLink(t *testing.T) {
	store := storeWith(1, 60)
	store.payloads[60] = `{
		"url": "https://example.com/saved",
		"keywords": [{"Text": "golang"}],
		"news": {"title": "Saved story", "description": "Teaser", "domain": "example.com"},
		"ai": [{
			"model_identifier": "some-model",
			"verdict": "Act",
			"evidence": "Opinion",
			"headline": "A **bold** claim",
			"summary": "Short summary <script>alert(1)</script> [bad](javascript:alert(2))` + longEnough + `",
			"takeaways": ["First **takeaway**", "Second", "Third"],
			"assessment": "Sceptical view",
			"suggested_prompt": "Check the <config>"
		}],
		"raindrop_id": 4711
	}`
	store.payloads[59] = `{"url":"https://example.com/plain","news":{"description":"Own teaser"}}`

	body := get(store, "/bookmarks").Body.String()

	for _, expected := range []string{
		"Act · Opinion · example.com",
		"A <strong>bold</strong> claim</a></h2>",
		"Short summary",
		"<li>First <strong>takeaway</strong></li>",
		"Sceptical view",
		"<pre>Check the &lt;config&gt;</pre>",
		"Own teaser",
		"golang",
		"some-model",
		`href="https://example.com/saved"`,
		`href="https://app.raindrop.io/my/0/item/4711/edit"`,
		`data-id="raindrop:4711"`,
		`href="/bookmarks?before=11"`,
	} {
		assert.Contains(t, body, expected)
	}
	assert.NotContains(t, body, ">Teaser<")
	assert.NotContains(t, body, "item/0/edit")
	assert.NotContains(t, body, "<script>alert")
	assert.NotContains(t, body, `href="javascript:`)
	// Only the analysed bookmark has side boxes.
	assert.Equal(t, 1, strings.Count(body, "<aside"))
	// One analysis leaves nothing to switch between.
	assert.NotContains(t, body, `class="models"`)
}

func TestBookmarksOfferOneViewPerModel(t *testing.T) {
	store := storeWith(1, 1)
	store.payloads[1] = `{
		"url": "https://example.com/saved",
		"news": {"title": "Saved story", "domain": "example.com"},
		"ai": [
			{"model_identifier": "first-model", "verdict": "Act", "evidence": "Opinion", "summary": "First view` + longEnough + `"},
			{"model_identifier": "second-model", "verdict": "Skip", "evidence": "News report", "summary": "Second view` + longEnough + `"}
		]
	}`

	body := get(store, "/bookmarks").Body.String()

	for _, expected := range []string{
		`value="0" checked autocomplete="off">first-model</label>`,
		`value="1" autocomplete="off">second-model</label>`,
		`<div data-analysis="0">`,
		`<div data-analysis="1" hidden>`,
		`<aside data-analysis="0">`,
		`<aside data-analysis="1" hidden>`,
		"Act · Opinion · example.com",
		"Skip · News report · example.com",
		"First view",
		"Second view",
	} {
		assert.Contains(t, body, expected)
	}
	// The buttons name the models, so the footer does not repeat them.
	assert.NotContains(t, body, `<li title="first-model">`)
}

func TestBookmarksWithoutUsableAnalysisShowTheNews(t *testing.T) {
	store := storeWith(1, 2)
	store.payloads[1] = `{
		"url": "https://example.com/unanalysed",
		"news": {"title": "Unanalysed story", "description": "Own teaser"},
		"ai": null
	}`
	store.payloads[2] = `{
		"url": "https://example.com/filler",
		"news": {"title": "Filler story", "description": "Other teaser"},
		"ai": [{"model_identifier": "some-model", "headline": "Skip", "summary": "Skip"}]
	}`

	body := get(store, "/bookmarks").Body.String()

	for _, expected := range []string{
		"Unanalysed story</a></h2>",
		"Own teaser",
		"Filler story</a></h2>",
		"Other teaser",
	} {
		assert.Contains(t, body, expected)
	}
	assert.NotContains(t, body, "some-model")
	assert.NotContains(t, body, "<aside")
}

func TestMissingStreamShowsAnEmptyPage(t *testing.T) {
	response := get(fakeStore{missing: true}, "/bookmarks")

	assert.Equal(t, http.StatusOK, response.Code)
	assert.Contains(t, response.Body.String(), "No messages.")
}

func TestRejectsInvalidCursor(t *testing.T) {
	response := get(storeWith(1, 1), "/?before=abc")

	assert.Equal(t, http.StatusBadRequest, response.Code)
}
