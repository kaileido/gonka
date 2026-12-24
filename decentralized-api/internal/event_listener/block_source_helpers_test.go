package event_listener

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	rpctypes "github.com/cometbft/cometbft/rpc/jsonrpc/types"
)

type graceClock struct {
	mu     sync.Mutex
	now    time.Time
	waits  int
	manual chan chan time.Time
}

func (c *graceClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *graceClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

func (c *graceClock) After(d time.Duration) <-chan time.Time {
	timer := make(chan time.Time, 1)
	if c.manual != nil {
		c.manual <- timer
		return timer
	}
	c.advance(d)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.waits++
	timer <- c.now
	return timer
}

func (c *graceClock) waited() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.waits
}

type fakeReadd struct {
	url    string
	frames chan string

	mu           sync.Mutex
	asked        int
	status       int
	heightOffset int64
}

func startFakeReadd(t *testing.T) *fakeReadd {
	t.Helper()
	readd := &fakeReadd{status: http.StatusOK, frames: make(chan string)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/stream/v1" {
			readd.serveStream(w, r)
			return
		}
		readd.mu.Lock()
		defer readd.mu.Unlock()
		readd.asked++
		height, err := strconv.ParseInt(r.URL.Query().Get("height"), 10, 64)
		if err != nil || r.Method != http.MethodGet || r.URL.Path != "/block_results" {
			http.Error(w, "unexpected request", http.StatusBadRequest)
			return
		}
		w.WriteHeader(readd.status)
		_ = json.NewEncoder(w).Encode(rpctypes.NewRPCSuccessResponse(rpctypes.JSONRPCIntID(-1), &coretypes.ResultBlockResults{Height: height + readd.heightOffset}))
	}))
	t.Cleanup(server.Close)
	readd.url = server.URL
	return readd
}

func (r *fakeReadd) serveStream(w http.ResponseWriter, request *http.Request) {
	for {
		w.(http.Flusher).Flush()
		select {
		case frame := <-r.frames:
			_, _ = w.Write([]byte("data: " + frame + "\n\n"))
		case <-request.Context().Done():
			return
		}
	}
}

func (r *fakeReadd) answerWith(status int, heightOffset int64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.status, r.heightOffset = status, heightOffset
}

func (r *fakeReadd) takeAsked() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	asked := r.asked
	r.asked = 0
	return asked
}
