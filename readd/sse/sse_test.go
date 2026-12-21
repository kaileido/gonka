package sse_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/stretchr/testify/require"

	"readd/broker"
	"readd/internal/testframes"
	"readd/sse"
)

type cancelingWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
	stopAt string
}

func (writer *cancelingWriter) Write(data []byte) (int, error) {
	written, err := writer.ResponseRecorder.Write(data)
	if writer.stopAt != "" && strings.Contains(writer.Body.String(), writer.stopAt) {
		writer.cancel()
	}
	return written, err
}

func holdHeights(t *testing.T, retention int64, to int64) *broker.Broker {
	t.Helper()
	heldStore := testframes.OpenStore(t, retention, retention)
	for height := int64(1); height <= to; height++ {
		block, commit := testframes.Block(height, nil)
		require.NoError(t, heldStore.WriteBlock(block, commit))
	}
	return broker.New(heldStore)
}

func serve(t *testing.T, hub *broker.Broker, target string, headers map[string]string, stopAt string) *cancelingWriter {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	request := httptest.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	writer := &cancelingWriter{ResponseRecorder: httptest.NewRecorder(), cancel: cancel, stopAt: stopAt}
	(&sse.Handler{Broker: hub}).ServeHTTP(writer, request)
	return writer
}

// Test flow:
// 1. Hold heights 1 to 4 and request the HEIGHTS topic from height 1 with a Last-Event-ID of 2.
// 2. The stream starts at height 3: the ids are 3 and 4, each frame carries the JSON body of its height, and heights 1 and 2 are absent.
func TestLastEventIDResumesAfterTheLastReceivedHeight(t *testing.T) {
	hub := holdHeights(t, 100, 4)

	writer := serve(t, hub, sse.Path+"?from=1&topics=heights", map[string]string{"Last-Event-ID": "2"}, "id: 4\n")

	body := writer.Body.String()
	require.Equal(t, "text/event-stream", writer.Header().Get("Content-Type"))
	require.Equal(t, 2, strings.Count(body, "id: "))
	require.True(t, strings.HasPrefix(body, "id: 3\nevent: stream\ndata: "))
	require.Contains(t, body, `"height_body":{"num_txs":"0"`)
}

// Test flow:
// 1. Hold ten heights in a store that keeps five.
// 2. A request from height 2 gets 410 Gone with a JSON body that names 6 as the oldest held height.
// 3. A request from height 6 starts the stream.
func TestHistoryNoLongerHeldGets410NamingTheOldestHeight(t *testing.T) {
	hub := holdHeights(t, 5, 10)

	gone := serve(t, hub, sse.Path+"?from=2", nil, "")
	require.Equal(t, http.StatusGone, gone.Code)
	var body sse.GoneBody
	require.NoError(t, json.NewDecoder(bytes.NewReader(gone.Body.Bytes())).Decode(&body))
	require.Equal(t, int64(6), body.OldestHeight)

	held := serve(t, hub, sse.Path+"?from=6&topics=heights", nil, "id: 7\n")
	require.Equal(t, http.StatusOK, held.Code)
	require.True(t, strings.HasPrefix(held.Body.String(), "id: 6\n"))
}

// Test flow:
// 1. Hold heights 1 and 2 that each carry an escrow event and request HEIGHTS and EVENTS from height 1.
// 2. Each height sends three events (the height body, the transaction event and the block event) and only the last of them carries an id, so a client that resumes with Last-Event-ID has received the whole height.
func TestOnlyTheLastEventOfAHeightCarriesTheResumeID(t *testing.T) {
	heldStore := testframes.OpenStore(t, 100, 100)
	for height := int64(1); height <= 2; height++ {
		block, commit := testframes.Block(height, [][]abci.Event{{testframes.EscrowCreated(uint64(height), "100")}})
		require.NoError(t, heldStore.WriteBlock(block, commit))
	}

	writer := serve(t, broker.New(heldStore), sse.Path+"?from=1&topics=heights,events", nil, "id: 2\n")

	body := writer.Body.String()
	require.Equal(t, 2, strings.Count(body, "id: "))
	require.Equal(t, 6, strings.Count(body, "event: stream"))
	require.True(t, strings.HasPrefix(body, "event: stream\ndata: {\"height\":\"1\""))
	require.Contains(t, body, "id: 1\nevent: stream\ndata: {\"height\":\"1\"")
}

// Test flow:
// 1. Hold heights 1 to 4 and request from height -5: 400, because the history is not replayed from an invalid height.
// 2. With MaxSubscribers subscriptions running, one more request gets 503 before any event is sent.
func TestInvalidAndOverLimitRequestsAreRefused(t *testing.T) {
	hub := holdHeights(t, 100, 4)

	require.Equal(t, http.StatusBadRequest, serve(t, hub, sse.Path+"?from=-5", nil, "").Code)

	testframes.HoldSubscribers(t, hub, 1)
	refused := serve(t, hub, sse.Path+"?from=1&topics=heights", nil, "")
	require.Equal(t, http.StatusServiceUnavailable, refused.Code)
	require.NotContains(t, refused.Body.String(), "event: stream")
}
