package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"common/chain"
	"common/queryapi/docs"
	"common/queryapi/v2api"
)

// shutdownBound is how long the test waits for Shutdown before it calls the stream a hang.
const shutdownBound = 5 * time.Second

// Test flow:
//  1. Build the server with no commit channel, as EDGE_API_COMMIT_SOURCE=none does.
//  2. Ask for a /v2 document and for the event stream.
//  3. Expect 503 problem+json with the not_ready code from both, and the /v1 routes untouched.
func TestNew_WithoutACommitSourceV2AnswersNotReady(t *testing.T) {
	srv := newServer(chain.NewFromConn(&epochInfoConn{}), nil, time.Now)

	for _, path := range []string{"/v2/models", "/v2/events"} {
		recorder := serve(srv, http.MethodGet, path, "")

		assert.Equal(t, http.StatusServiceUnavailable, recorder.Code, path)
		assert.Equal(t, "application/problem+json", recorder.Header().Get(echo.HeaderContentType), path)
		var problem map[string]any
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem), path)
		assert.Equal(t, "about:blank", problem["type"], path)
		assert.Equal(t, "not_ready", problem["code"], path)
	}
	assert.Equal(t, http.StatusOK, serve(srv, http.MethodGet, "/v1/status", "").Code)
}

// Test flow:
//  1. Run a handler behind the deadline middleware once on the event stream's path and once on a /v1 path.
//  2. Read the deadline each handler's request context carries.
//  3. Expect none on the stream, which lives as long as the client stays, and one on the /v1 request.
func TestHandlerDeadline_SkipsTheEventStream(t *testing.T) {
	deadlineOf := func(path string) bool {
		var hasDeadline bool
		handler := handlerDeadlineMiddleware(time.Now)(func(c echo.Context) error {
			_, hasDeadline = c.Request().Context().Deadline()
			return nil
		})
		ctx := echo.New().NewContext(httptest.NewRequest(http.MethodGet, path, nil), httptest.NewRecorder())
		require.NoError(t, handler(ctx))
		return hasDeadline
	}

	assert.False(t, deadlineOf(v2api.EventsPath))
	assert.True(t, deadlineOf("/v1/status"))
}

// Test flow:
//  1. Serve the server on a loopback listener and open an event stream, which stays open.
//  2. Shut the server down with a bounded context.
//  3. Expect Shutdown to return without error, because the hub ends the stream, and the event metrics to be exported.
func TestShutdown_ReturnsWhileAnEventStreamIsOpen(t *testing.T) {
	commits := make(chan docs.CommitEvent)
	t.Cleanup(func() { close(commits) })
	srv := newServer(chain.NewFromConn(&epochInfoConn{}), commits, time.Now)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	srv.Server.Handler = srv.Echo
	go func() { _ = srv.Server.Serve(listener) }()
	response, err := http.Get("http://" + listener.Addr().String() + "/v2/events")
	require.NoError(t, err)
	t.Cleanup(func() { _ = response.Body.Close() })
	require.Equal(t, http.StatusOK, response.StatusCode)
	metrics := serve(srv, http.MethodGet, "/metrics", "").Body.String()
	assert.Contains(t, metrics, "edgeapi_events_subscribers 1")
	assert.Contains(t, metrics, "edgeapi_events_dropped_total 0")

	shutdownContext, cancel := context.WithTimeout(context.Background(), shutdownBound)
	defer cancel()

	require.NoError(t, srv.Shutdown(shutdownContext), "Shutdown waited for the open event stream")
}
