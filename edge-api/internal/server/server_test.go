package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"

	"common/chain"
	commonobservability "common/observability"
	"common/queryapi"
)

type nodeInfoConn struct{}

func (nodeInfoConn) Invoke(ctx context.Context, method string, _ any, reply any, _ ...grpc.CallOption) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if info, ok := reply.(*cmtservice.GetNodeInfoResponse); ok {
		info.ApplicationVersion = &cmtservice.VersionInfo{Name: "gonka", Version: "test"}
	}
	return nil
}

func (nodeInfoConn) NewStream(context.Context, *grpc.StreamDesc, string, ...grpc.CallOption) (grpc.ClientStream, error) {
	return nil, nil
}

func serve(srv *Server, method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
	return rec
}

// Test flow:
//  1. Build the server and read the http.Server it will serve on.
//  2. Expect all four timeouts to be set to the named values.
func TestNew_SetsEveryHTTPServerTimeout(t *testing.T) {
	srv := New(nil, nil)

	assert.Equal(t, readHeaderTimeout, srv.Server.ReadHeaderTimeout)
	assert.Equal(t, readTimeout, srv.Server.ReadTimeout)
	assert.Equal(t, writeTimeout, srv.Server.WriteTimeout)
	assert.Equal(t, idleTimeout, srv.Server.IdleTimeout)
	assert.NotZero(t, srv.Server.ReadHeaderTimeout)
	assert.NotZero(t, srv.Server.ReadTimeout)
	assert.NotZero(t, srv.Server.WriteTimeout)
	assert.NotZero(t, srv.Server.IdleTimeout)
}

// Test flow:
//  1. Post a body one byte over the limit to a POST route, then one at the limit.
//  2. Expect 413 for the first, which never reaches the handler, and not 413 for the second.
func TestBodyLimit_RejectsABodyOverTheLimit(t *testing.T) {
	srv := newServer(nil, nil, time.Now)
	const limitBytes = 10 << 20

	over := serve(srv, http.MethodPost, "/v1/verify-proof", strings.Repeat("a", limitBytes+1))
	atLimit := serve(srv, http.MethodPost, "/v1/verify-proof", strings.Repeat("a", limitBytes))

	assert.Equal(t, http.StatusRequestEntityTooLarge, over.Code)
	assert.NotEqual(t, http.StatusRequestEntityTooLarge, atLimit.Code)
}

// Test flow:
//  1. Mount a route that records its request context, on a server with a fixed fake clock.
//  2. Call it.
//  3. Expect the context deadline to be fake now plus the handler deadline, and not the wall clock.
func TestHandlerDeadline_IsClockPlusTheHandlerBudget(t *testing.T) {
	fakeNow := time.Date(2100, time.January, 1, 0, 0, 0, 0, time.UTC)
	srv := newServer(nil, nil, func() time.Time { return fakeNow })
	var deadline time.Time
	var hasDeadline bool
	srv.GET("/probe", func(c echo.Context) error {
		deadline, hasDeadline = c.Request().Context().Deadline()
		return c.NoContent(http.StatusNoContent)
	})

	require.Equal(t, http.StatusNoContent, serve(srv, http.MethodGet, "/probe", "").Code)

	require.True(t, hasDeadline, "handler contexts must carry a deadline")
	assert.Equal(t, fakeNow.Add(handlerDeadline), deadline)
}

// Test flow:
//  1. Compare the handler deadline with the longest shared-read caller wait.
//  2. Expect the deadline to be longer, so a busy read answers 503 before the deadline can turn it into a 500.
func TestHandlerDeadline_ExceedsTheLongestSharedReadCallerWait(t *testing.T) {
	assert.Greater(t, handlerDeadline, queryapi.MaxCallerWait)
}

// Test flow:
//  1. Serve /v1/status, /v1/versions (one node read through an ObservedConn), an unknown path, a handler error, a panic and a 2 s handler on a hand-driven clock.
//  2. Scrape /metrics.
//  3. Expect each request counted under its route pattern and status, the duration from the fake clock, the node read credited to /v1/versions, and no raw URL as a label.
func TestMetrics_CountsRoutesCodesDurationsAndNodeReads(t *testing.T) {
	clock := newFakeClock(clockInTheFuture)
	conn := commonobservability.NewObservedConn(nodeInfoConn{})
	srv := newServer(chain.NewFromConn(conn), nil, clock.now)
	srv.GET("/slow", func(c echo.Context) error {
		clock.advance(2 * time.Second)
		return c.NoContent(http.StatusNoContent)
	})
	srv.GET("/busy", func(c echo.Context) error { return echo.NewHTTPError(http.StatusServiceUnavailable, "busy") })
	srv.GET("/panics", func(c echo.Context) error { panic("boom") })

	require.Equal(t, http.StatusOK, serve(srv, http.MethodGet, "/v1/status", "").Code)
	require.Equal(t, http.StatusOK, serve(srv, http.MethodGet, "/v1/versions", "").Code)
	require.Equal(t, http.StatusNotFound, serve(srv, http.MethodGet, "/nowhere/secret-token-123", "").Code)
	require.Equal(t, http.StatusServiceUnavailable, serve(srv, http.MethodGet, "/busy", "").Code)
	require.Equal(t, http.StatusInternalServerError, serve(srv, http.MethodGet, "/panics", "").Code)
	require.Equal(t, http.StatusNoContent, serve(srv, http.MethodGet, "/slow", "").Code)

	scrape := serve(srv, http.MethodGet, "/metrics", "")
	require.Equal(t, http.StatusOK, scrape.Code)
	body := scrape.Body.String()
	assert.Contains(t, body, `edgeapi_http_requests_total{code="200",route="/v1/status"} 1`)
	assert.Contains(t, body, `edgeapi_http_requests_total{code="200",route="/v1/versions"} 1`)
	assert.Contains(t, body, `edgeapi_http_requests_total{code="503",route="/busy"} 1`)
	assert.Contains(t, body, `edgeapi_http_requests_total{code="500",route="/panics"} 1`)
	assert.Contains(t, body, `edgeapi_http_duration_seconds_sum{route="/slow"} 2`)
	assert.Contains(t, body, `edgeapi_node_reads_total{method="GetNodeInfo",route="/v1/versions"} 1`)
	assert.NotContains(t, body, "secret-token-123", "a raw URL must never become a label value")
	assert.Contains(t, body, `code="404"`)
}
