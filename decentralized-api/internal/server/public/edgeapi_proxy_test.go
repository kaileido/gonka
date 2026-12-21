package public

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"common/queryapi"
	"common/queryapi/v2api"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"
)

const (
	goldenEpochParticipantsPath = "../../../../common/queryapi/tests/testdata/v1/epoch-participants.json"
	goldenEpochParticipantsURL  = "/v1/epochs/7/participants"
	edgeAPIStreamReadBound      = 5 * time.Second
	edgeAPIEventOne             = "id: 1\nevent: height\ndata: {\"height\":1}\n\n"
	edgeAPIEventTwo             = "id: 2\nevent: height\ndata: {\"height\":2}\n\n"
)

// expiredClock is far enough in the past that every deadline built from it has already passed.
func expiredClock() time.Time { return time.Unix(0, 0) }

// newEdgeAPIProxiedServer starts dapi's public server with api.edge_api_url pointing at the fake edge-api.
func newEdgeAPIProxiedServer(t *testing.T, fakeEdgeAPI http.Handler, options ...ServerOption) (*Server, *httptest.Server) {
	t.Helper()
	edgeAPI := httptest.NewServer(fakeEdgeAPI)
	t.Cleanup(edgeAPI.Close)
	t.Setenv("DAPI_API__EDGE_API_URL", edgeAPI.URL)
	server := NewServer(nil, newTestConfigManager(t), nil, &BridgeQueue{}, nil, nil, options...)
	return server, edgeAPI
}

func serveRecorded(server *Server, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	server.e.ServeHTTP(recorder, request)
	return recorder
}

// Test flow:
//  1. Start a fake edge-api that answers the epoch participants route with the /v1 golden bytes and its own ETag, X-Block-Height and Cache-Control.
//  2. Request the same route from dapi with api.edge_api_url set.
//  3. Expect the golden bytes and edge-api's headers unchanged, plus the Deprecation and Link headers dapi adds.
func TestEdgeAPIProxyServesEdgeAPIBytesForGoldenRoute(t *testing.T) {
	golden, err := os.ReadFile(filepath.FromSlash(goldenEpochParticipantsPath))
	require.NoError(t, err)
	edgeHeaders := map[string]string{
		"Content-Type":   "application/json",
		"ETag":           `W/"epoch.participants:v1:abc"`,
		"X-Block-Height": "42",
		"Cache-Control":  "max-age=0, must-revalidate",
	}
	var requestedPath string
	server, _ := newEdgeAPIProxiedServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestedPath = request.URL.Path
		for name, value := range edgeHeaders {
			writer.Header().Set(name, value)
		}
		_, _ = writer.Write(golden)
	}))

	recorder := serveRecorded(server, httptest.NewRequest(http.MethodGet, goldenEpochParticipantsURL, nil))

	require.Equal(t, http.StatusOK, recorder.Code)
	require.Equal(t, goldenEpochParticipantsURL, requestedPath)
	require.Equal(t, golden, recorder.Body.Bytes())
	for name, value := range edgeHeaders {
		require.Equal(t, value, recorder.Header().Get(name), name)
	}
	require.Equal(t, "true", recorder.Header().Get("Deprecation"))
	require.Contains(t, recorder.Header().Get("Link"), "edge-api")
}

// Test flow:
//  1. Start a fake edge-api that records the request it receives.
//  2. Send dapi a POST with a body, a query, the forwarded headers and a credential header.
//  3. Expect edge-api to see the method, path, query, body and the forwarded headers, and not the credential.
func TestEdgeAPIProxyForwardsMethodPathQueryAndAllowedHeaders(t *testing.T) {
	var received *http.Request
	var receivedBody []byte
	server, _ := newEdgeAPIProxiedServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		received = request
		receivedBody, _ = io.ReadAll(request.Body)
		writer.WriteHeader(http.StatusNoContent)
	}))
	request := httptest.NewRequest(http.MethodPost, "/v1/verify-block?pretty=true", strings.NewReader(`{"height":9}`))
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("If-None-Match", `W/"tag"`)
	request.Header.Set("Accept-Encoding", "gzip")
	request.Header.Set("Authorization", "Bearer secret")

	recorder := serveRecorded(server, request)

	require.Equal(t, http.StatusNoContent, recorder.Code)
	require.Equal(t, http.MethodPost, received.Method)
	require.Equal(t, "/v1/verify-block", received.URL.Path)
	require.Equal(t, "pretty=true", received.URL.RawQuery)
	require.JSONEq(t, `{"height":9}`, string(receivedBody))
	require.Equal(t, "application/json", received.Header.Get("Content-Type"))
	require.Equal(t, `W/"tag"`, received.Header.Get("If-None-Match"))
	require.Equal(t, "gzip", received.Header.Get("Accept-Encoding"))
	require.Empty(t, received.Header.Get("Authorization"))
}

// Test flow:
//  1. Start a fake edge-api that answers 304 to a matching If-None-Match and otherwise sends gzip bytes with Content-Encoding.
//  2. Request through dapi with a matching tag, then with Accept-Encoding gzip.
//  3. Expect the 304 with the ETag, and the gzip bytes with Content-Encoding exactly as edge-api sent them.
func TestEdgeAPIProxyPassesNotModifiedAndEncodedBodiesThrough(t *testing.T) {
	var compressed bytes.Buffer
	gzipWriter := gzip.NewWriter(&compressed)
	_, err := gzipWriter.Write([]byte(`{"status":"ok"}`))
	require.NoError(t, err)
	require.NoError(t, gzipWriter.Close())
	const entityTag = `W/"status:v1:1"`
	server, _ := newEdgeAPIProxiedServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("ETag", entityTag)
		writer.Header().Set("X-Block-Height", "7")
		if request.Header.Get("If-None-Match") == entityTag {
			writer.WriteHeader(http.StatusNotModified)
			return
		}
		writer.Header().Set("Content-Encoding", "gzip")
		_, _ = writer.Write(compressed.Bytes())
	}))

	conditional := httptest.NewRequest(http.MethodGet, "/v1/status", nil)
	conditional.Header.Set("If-None-Match", entityTag)
	notModified := serveRecorded(server, conditional)
	encodedRequest := httptest.NewRequest(http.MethodGet, "/v1/status", nil)
	encodedRequest.Header.Set("Accept-Encoding", "gzip")
	encoded := serveRecorded(server, encodedRequest)

	require.Equal(t, http.StatusNotModified, notModified.Code)
	require.Equal(t, entityTag, notModified.Header().Get("ETag"))
	require.Equal(t, "7", notModified.Header().Get("X-Block-Height"))
	require.Empty(t, notModified.Body.Bytes())
	require.Equal(t, http.StatusOK, encoded.Code)
	require.Equal(t, "gzip", encoded.Header().Get("Content-Encoding"))
	require.Equal(t, compressed.Bytes(), encoded.Body.Bytes())
}

// Test flow:
//  1. Start a fake edge-api whose event stream sends event one, waits for the test to release it, then sends event two.
//  2. Serve dapi on a real listener whose write timeout has already expired, with a clock that makes every request deadline expired.
//  3. Read /v2/events through dapi: event one must arrive while edge-api is still holding the stream open, and event two after the release.
//  4. Request /v1/status in the same setup and expect 504, which shows the clock bounds every route but the stream.
func TestEdgeAPIProxyFlushesEachEventAndIgnoresDeadlines(t *testing.T) {
	release := make(chan struct{})
	server, _ := newEdgeAPIProxiedServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != edgeAPIEventsPath {
			<-request.Context().Done()
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(writer, edgeAPIEventOne)
		writer.(http.Flusher).Flush()
		select {
		case <-release:
			_, _ = io.WriteString(writer, edgeAPIEventTwo)
		case <-request.Context().Done():
		}
	}), WithEdgeAPIClock(expiredClock))
	dapi := httptest.NewUnstartedServer(server.e)
	dapi.Config.WriteTimeout = time.Nanosecond
	dapi.Start()
	t.Cleanup(dapi.Close)
	ctx, cancel := context.WithTimeout(context.Background(), edgeAPIStreamReadBound)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, dapi.URL+edgeAPIEventsPath, nil)
	require.NoError(t, err)

	response, err := http.DefaultClient.Do(request)
	require.NoError(t, err, "dapi did not pass the event stream headers on")
	t.Cleanup(func() { _ = response.Body.Close() })
	reader := bufio.NewReader(response.Body)
	firstEvent := readEvent(t, reader)
	close(release)
	secondEvent := readEvent(t, reader)
	status := serveRecorded(server, httptest.NewRequest(http.MethodGet, "/v1/status", nil))

	require.Equal(t, "text/event-stream", response.Header.Get("Content-Type"))
	require.Equal(t, edgeAPIEventOne, firstEvent)
	require.Equal(t, edgeAPIEventTwo, secondEvent)
	require.Equal(t, http.StatusGatewayTimeout, status.Code)
	require.Contains(t, status.Body.String(), edgeAPITimeoutMessage)
}

func readEvent(t *testing.T, reader *bufio.Reader) string {
	t.Helper()
	var event strings.Builder
	for {
		line, err := reader.ReadString('\n')
		require.NoError(t, err, "event stream ended or stalled before a full event arrived")
		event.WriteString(line)
		if line == "\n" {
			return event.String()
		}
	}
}

// Test flow:
//  1. Point api.edge_api_url at a server that is already closed.
//  2. Request a proxied /v1 route.
//  3. Expect 502 with a JSON error and the Deprecation header, and no panic.
func TestEdgeAPIProxyAnswersBadGatewayWhenEdgeAPIIsDown(t *testing.T) {
	edgeAPI := httptest.NewServer(http.NotFoundHandler())
	edgeAPI.Close()
	t.Setenv("DAPI_API__EDGE_API_URL", edgeAPI.URL)
	server := NewServer(nil, newTestConfigManager(t), nil, nil, nil, nil)

	recorder := serveRecorded(server, httptest.NewRequest(http.MethodGet, "/v1/status", nil))

	require.Equal(t, http.StatusBadGateway, recorder.Code)
	require.JSONEq(t, `{"error":"`+edgeAPIUnavailableMessage+`"}`, recorder.Body.String())
	require.Equal(t, "true", recorder.Header().Get("Deprecation"))
}

// Test flow:
//  1. Point api.edge_api_url at a server that is already closed.
//  2. Request a proxied /v2 route and a proxied /v1 route.
//  3. Expect the /v2 route to answer 502 problem+json with type about:blank and code upstream_unavailable, and the /v1 route to keep its plain JSON error.
func TestEdgeAPIProxyAnswersV2GatewayErrorsAsProblemJSON(t *testing.T) {
	edgeAPI := httptest.NewServer(http.NotFoundHandler())
	edgeAPI.Close()
	t.Setenv("DAPI_API__EDGE_API_URL", edgeAPI.URL)
	server := NewServer(nil, newTestConfigManager(t), nil, nil, nil, nil)

	v2 := serveRecorded(server, httptest.NewRequest(http.MethodGet, "/v2/status", nil))
	v1 := serveRecorded(server, httptest.NewRequest(http.MethodGet, "/v1/status", nil))

	require.Equal(t, http.StatusBadGateway, v2.Code)
	require.Equal(t, v2api.MIMEProblem, v2.Header().Get(echo.HeaderContentType))
	require.JSONEq(t, `{"type":"about:blank","title":"Bad Gateway","status":502,"code":"upstream_unavailable","detail":"`+edgeAPIUnavailableMessage+`"}`, v2.Body.String())
	require.Equal(t, echo.MIMEApplicationJSON, v1.Header().Get(echo.HeaderContentType))
	require.JSONEq(t, `{"error":"`+edgeAPIUnavailableMessage+`"}`, v1.Body.String())
}

// Test flow:
//  1. Start dapi with api.edge_api_url set and a fake edge-api that counts requests.
//  2. Request the routes dapi answers itself: bridge block latest and versions.
//  3. Expect they are served in-process, so edge-api sees no request.
//  4. Check that every other route dapi owns, and every edge route, is registered with the handler that belongs to it.
func TestEdgeAPIProxyKeepsDapiOnlyRoutesInProcess(t *testing.T) {
	requestCount := 0
	server, _ := newEdgeAPIProxiedServer(t, http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		requestCount++
	}))
	server.versionsCache.response = &versionsResponse{Timestamp: "2026-01-01T00:00:00Z"}
	server.versionsCache.expiresAt = time.Now().Add(time.Hour)

	bridgeLatest := serveRecorded(server, httptest.NewRequest(http.MethodGet, "/v1/bridge/block/latest?chain=ethereum", nil))
	versions := serveRecorded(server, httptest.NewRequest(http.MethodGet, "/v1/versions", nil))

	require.Equal(t, http.StatusOK, bridgeLatest.Code)
	require.Equal(t, http.StatusOK, versions.Code)
	require.Zero(t, requestCount, "dapi-only routes must not reach edge-api")
	handlerByRoute := map[string]string{}
	for _, route := range server.e.Routes() {
		handlerByRoute[route.Method+" "+route.Path] = route.Name
	}
	for route, handler := range map[string]string{
		"POST /v1/participants":              "submitNewParticipantHandler",
		"GET /v1/supply/total":               "deprecatedHandler",
		"GET /v1/versions":                   "getVersions",
		"GET /v2/participants/:address":      "getParticipantByAddress",
		"GET /v2/accounts/:address":          "getAccountByAddress",
		"GET /v2/events":                     "forward",
		"GET /v2/epochs/:epoch/participants": "forward",
	} {
		require.Contains(t, handlerByRoute[route], handler, route)
	}
}

// Test flow:
//  1. Register the /v2 routes edge-api serves, from the handler that edge-api runs.
//  2. Compare them with the /v2 paths dapi publishes for edge-api.
//  3. Expect exactly the edge-api routes minus the two dapi keeps for itself: participants by address and PoC batches.
func TestEdgeAPIV2PathsAreEdgeAPIRoutesWithoutTheKeptBack(t *testing.T) {
	edge := echo.New()
	queryapi.NewV2Handlers(nil, "", nil).Register(edge)
	var want []string
	for _, route := range edge.Routes() {
		if route.Path != "/v2/participants/:address" && route.Path != "/v2/poc/batches" {
			want = append(want, route.Path)
		}
	}
	got := append([]string(nil), edgeAPIV2Paths...)
	sort.Strings(want)
	sort.Strings(got)

	require.Equal(t, want, got)
}
