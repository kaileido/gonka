package docs

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	fixtureDirectory = "testdata/readd"
	frameSeparator   = "\n\n"
	readdTestURL     = "http://readd.test"
)

var errReaddDown = errors.New("readd down")

// fixtureFrames returns the frames of the recorded stream, each ending with its blank line.
func fixtureFrames(t *testing.T) []string {
	t.Helper()
	recorded, err := os.ReadFile(filepath.Join(fixtureDirectory, "stream.sse"))
	require.NoError(t, err)
	var frames []string
	for _, frame := range strings.Split(strings.TrimSuffix(string(recorded), frameSeparator), frameSeparator) {
		frames = append(frames, frame+frameSeparator)
	}
	return frames
}

// readdAnswer is what the fake readd gives one request: an error, a status with a body, or a stream the test writes to.
type readdAnswer struct {
	err    error
	status int
	body   string
}

type readdRequest struct {
	query       string
	lastEventID string
}

// fakeReaddTransport answers each request with the next scripted answer and keeps the pipe of every stream it opened.
type fakeReaddTransport struct {
	mu       sync.Mutex
	script   []readdAnswer
	requests []readdRequest
	streams  []*io.PipeWriter
}

func (f *fakeReaddTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.requests = append(f.requests, readdRequest{query: request.URL.RawQuery, lastEventID: request.Header.Get(lastEventIDHeader)})
	if len(f.script) == 0 {
		return nil, errReaddDown
	}
	answer := f.script[0]
	f.script = f.script[1:]
	if answer.err != nil {
		return nil, answer.err
	}
	if answer.status != http.StatusOK {
		return &http.Response{StatusCode: answer.status, Body: io.NopCloser(strings.NewReader(answer.body)), Request: request}, nil
	}
	reader, writer := io.Pipe()
	f.streams = append(f.streams, writer)
	go func() {
		<-request.Context().Done()
		_ = reader.CloseWithError(request.Context().Err())
	}()
	return &http.Response{StatusCode: http.StatusOK, Body: reader, Request: request}, nil
}

func (f *fakeReaddTransport) requestCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.requests)
}

func (f *fakeReaddTransport) request(index int) readdRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requests[index]
}

func (f *fakeReaddTransport) stream(index int) *io.PipeWriter {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.streams[index]
}

// push writes text to the stream and lets the source read it.
func push(t *testing.T, writer *io.PipeWriter, text string) {
	t.Helper()
	_, err := writer.Write([]byte(text))
	require.NoError(t, err)
	synctest.Wait()
}

func startReadd(t *testing.T, from int64, script ...readdAnswer) (*fakeReaddTransport, *manualClock, <-chan CommitEvent, context.CancelFunc) {
	t.Helper()
	transport := &fakeReaddTransport{script: script}
	clock := &manualClock{}
	source, err := NewReaddSource(readdTestURL, &http.Client{Transport: transport}, clock)
	require.NoError(t, err)
	ctx, cancel := context.WithCancel(context.Background())
	events, err := source.Subscribe(ctx, from)
	require.NoError(t, err)
	synctest.Wait()
	return transport, clock, events, cancel
}

func streamAnswer() readdAnswer { return readdAnswer{status: http.StatusOK} }

// Test flow:
//  1. Start from the tip over a stream that delivers heights 1 and 2 and then ends.
//  2. The first request asks for the heights topic from the tip without Last-Event-ID, and both heights arrive without a resync.
//  3. After the backoff the source reconnects with Last-Event-ID 2; the stream replays height 2 and goes on to 3 and the replay is dropped.
func TestReaddSource_ResumesAfterTheLastHeightAndDropsReplays(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		frames := fixtureFrames(t)
		transport, clock, events, cancel := startReadd(t, 0, streamAnswer(), streamAnswer())
		defer cancel()

		require.Equal(t, readdRequest{query: "topics=heights&from=0"}, transport.request(0))
		push(t, transport.stream(0), frames[0]+frames[1])
		got := received(events)
		require.Equal(t, []int64{1, 2}, heights(got))
		assert.False(t, got[0].Resync || got[1].Resync)
		require.NoError(t, transport.stream(0).Close())
		synctest.Wait()

		clock.advance(readdBackoffInitial)
		synctest.Wait()
		require.Equal(t, readdRequest{query: "topics=heights", lastEventID: "2"}, transport.request(1))
		push(t, transport.stream(1), frames[1]+frames[2])
		got = received(events)
		require.Equal(t, []int64{3}, heights(got))
		assert.False(t, got[0].Resync)
	})
}

// Test flow:
//  1. Start after height 5 over a readd that answers 410 Gone to the resume.
//  2. The next request, after the backoff, asks from the tip without Last-Event-ID.
//  3. The first event of that stream, height 7, carries a resync.
func TestReaddSource_ResyncsFromTheTipWhenTheResumeHeightIsGone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		frames := fixtureFrames(t)
		gone := readdAnswer{status: http.StatusGone, body: `{"oldest_height":6}`}
		transport, clock, events, cancel := startReadd(t, 5, gone, streamAnswer())
		defer cancel()

		require.Equal(t, readdRequest{query: "topics=heights", lastEventID: "5"}, transport.request(0))
		clock.advance(readdBackoffInitial)
		synctest.Wait()
		require.Equal(t, readdRequest{query: "topics=heights&from=0"}, transport.request(1))
		push(t, transport.stream(0), frames[5])
		got := received(events)
		require.Equal(t, []int64{7}, heights(got))
		assert.True(t, got[0].Resync)
	})
}

// Test flow:
//  1. Start over a readd that fails every connection.
//  2. The wait before each new attempt doubles from one second up to thirty seconds and stays there.
//  3. A new attempt happens at the end of the wait and not before.
func TestReaddSource_BacksOffWithADoublingCappedWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		transport, clock, _, cancel := startReadd(t, 0)
		defer cancel()

		attempts := 1
		require.Equal(t, attempts, transport.requestCount())
		for _, wait := range []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, readdBackoffMax, readdBackoffMax} {
			clock.advance(wait - time.Nanosecond)
			synctest.Wait()
			require.Equal(t, attempts, transport.requestCount(), "wait %s", wait)
			clock.advance(time.Nanosecond)
			synctest.Wait()
			attempts++
			require.Equal(t, attempts, transport.requestCount(), "wait %s", wait)
		}
	})
}

// Test flow:
//  1. Open a stream that delivers height 1 and, 29 seconds later, height 2.
//  2. Each frame restarts the quiet timeout, so the stream stays open 58 seconds after the first frame.
//  3. One second later, 30 seconds after the last frame, the source closes the stream and, after the backoff, reconnects after height 2.
func TestReaddSource_ReconnectsThirtySecondsAfterTheLastFrame(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		frames := fixtureFrames(t)
		transport, clock, events, cancel := startReadd(t, 0, streamAnswer(), streamAnswer())
		defer cancel()
		almost := readdQuietTimeout - time.Second

		push(t, transport.stream(0), frames[0])
		require.Equal(t, []int64{1}, heights(received(events)))
		clock.advance(almost)
		synctest.Wait()
		push(t, transport.stream(0), frames[1])
		require.Equal(t, []int64{2}, heights(received(events)))
		clock.advance(almost)
		synctest.Wait()
		require.Equal(t, 1, transport.requestCount(), "a frame restarts the quiet timeout")
		clock.advance(time.Second)
		synctest.Wait()
		clock.advance(readdBackoffInitial)
		synctest.Wait()
		require.Equal(t, 2, transport.requestCount())
		assert.Equal(t, "2", transport.request(1).lastEventID)
	})
}

// Test flow:
//  1. Start after height 2 over a readd that replays height 2 and drops the connection, twice.
//  2. The replayed frames are dropped as old, so the backoff keeps doubling: the third connection comes after two seconds and not after one.
func TestReaddSource_ReplayedHeightsDoNotResetTheBackoff(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		frames := fixtureFrames(t)
		transport, clock, events, cancel := startReadd(t, 2, streamAnswer(), streamAnswer(), streamAnswer())
		defer cancel()

		push(t, transport.stream(0), frames[1])
		require.NoError(t, transport.stream(0).Close())
		synctest.Wait()
		clock.advance(readdBackoffInitial)
		synctest.Wait()
		require.Equal(t, 2, transport.requestCount())
		push(t, transport.stream(1), frames[1])
		require.NoError(t, transport.stream(1).Close())
		synctest.Wait()

		clock.advance(readdBackoffInitial)
		synctest.Wait()
		require.Equal(t, 2, transport.requestCount(), "the wait doubled to two seconds")
		clock.advance(readdBackoffInitial)
		synctest.Wait()
		require.Equal(t, 3, transport.requestCount())
		assert.Empty(t, received(events))
	})
}

// Test flow:
//  1. Open a stream and send a frame whose data is not JSON, then height 1.
//  2. The bad frame is skipped without a reconnect and height 1 arrives.
//  3. A line longer than the limit ends the stream; the next connection starts from the tip and its first event carries a resync.
func TestReaddSource_SkipsABadFrameAndLeavesAnOverlongFrameBehind(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		frames := fixtureFrames(t)
		transport, clock, events, cancel := startReadd(t, 0, streamAnswer(), streamAnswer())
		defer cancel()

		push(t, transport.stream(0), "data: {broken"+frameSeparator+frames[0])
		require.Equal(t, []int64{1}, heights(received(events)))
		require.Equal(t, 1, transport.requestCount())

		go func() {
			_, _ = transport.stream(0).Write([]byte("data: " + strings.Repeat("x", readdMaxLineBytes) + "\n"))
		}()
		synctest.Wait()
		clock.advance(readdBackoffInitial)
		synctest.Wait()
		require.Equal(t, readdRequest{query: "topics=heights&from=0"}, transport.request(1))
		push(t, transport.stream(1), frames[1])
		got := received(events)
		require.Equal(t, []int64{2}, heights(got))
		assert.True(t, got[0].Resync)
	})
}

// Test flow:
//  1. Build a source from a URL without a host and from one with a non-HTTP scheme.
//  2. Both are refused; an HTTP URL with a path prefix is kept and the stream path is appended to it.
func TestNewReaddSource_RefusesAURLWithoutAHTTPHost(t *testing.T) {
	for _, bad := range []string{"", "readd:9000", "ftp://readd", "http://"} {
		_, err := NewReaddSource(bad, nil, SystemClock{})
		assert.Error(t, err, bad)
	}
	source, err := NewReaddSource("http://readd:9000/prefix", nil, SystemClock{})
	require.NoError(t, err)
	assert.Equal(t, "http://readd:9000/prefix/stream/v1", source.endpoint)
}
