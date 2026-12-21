package queryapitest

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"common/queryapi"
	"common/queryapi/docs"
)

// readdHeightFrame is what readd sends for a height that wrote nothing.
const readdHeightFrame = "id: %[1]d\nevent: stream\ndata: {\"height\":\"%[1]d\",\"block_hash\":\"sAE=\",\"app_hash\":\"oAE=\",\"time\":\"2026-12-20T00:00:00Z\",\"height_body\":{\"num_txs\":\"0\",\"written_units\":[]}}\n\n"

// newFakeReadd serves one height of the stream and then holds the connection open until the client leaves.
func newFakeReadd(t *testing.T, height int64) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set(echo.HeaderContentType, "text/event-stream")
		writer.WriteHeader(http.StatusOK)
		_, _ = fmt.Fprintf(writer, readdHeightFrame, height)
		writer.(http.Flusher).Flush()
		<-request.Context().Done()
	}))
	t.Cleanup(server.Close)
	return server
}

// Test flow:
//  1. For each case, build document handlers with stream invalidation over the same fake chain data as the request-time test.
//  2. Take the first height from a ReaddSource that follows a fake SSE server and report it to the handlers.
//  3. Compare the status, Content-Type and body byte for byte with the golden file the request-time mode is held to; the file is never written here.
func TestV1ResponseGoldensWithReaddSource(t *testing.T) {
	for _, c := range v1GoldenCases() {
		t.Run(c.goldenName, func(t *testing.T) {
			fixture := newStoreFixture(t, c.backends(t))
			fixture.handlers.EnableStream(queryapi.StreamOptions{ShadowRate: 1})
			readd := newFakeReadd(t, storeFirstHeight)
			source, err := docs.NewReaddSource(readd.URL, readd.Client(), docs.SystemClock{})
			require.NoError(t, err)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			events, err := source.Subscribe(ctx, 0)
			require.NoError(t, err)
			select {
			case event := <-events:
				fixture.handlers.MarkDirty(event)
			case <-time.After(v2WaitBound):
				t.Fatal("the fake readd delivered no height")
			}

			body := strings.NewReader("")
			if c.requestBody != nil {
				body = strings.NewReader(c.requestBody(t))
			}
			request := httptest.NewRequest(c.method(), c.target, body)
			if c.requestBody != nil {
				request.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
			}
			recorder := httptest.NewRecorder()
			fixture.router.ServeHTTP(recorder, request)

			assert.Equal(t, c.wantStatus, recorder.Code, "status code, body=%s", recorder.Body.String())
			assert.Equal(t, c.wantContentType, recorder.Header().Get(echo.HeaderContentType), "Content-Type")
			if storeRoutes[c.route] && c.wantStatus == http.StatusOK {
				assert.Equal(t, strconv.FormatInt(storeFirstHeight, 10), recorder.Header().Get(headerBlockHeight), "the route must be served from the store")
			}
			got := c.pin(t, recorder.Body.Bytes())
			want, err := os.ReadFile(v1GoldenPath(t, c.fileName()))
			require.NoError(t, err)
			require.Equal(t, string(want), string(got), "body differs from %s", c.fileName())
		})
	}
}
