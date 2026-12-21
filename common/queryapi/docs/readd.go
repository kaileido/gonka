package docs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// SourceNameReadd names the source that follows the SSE stream of the readd service.
const SourceNameReadd = "readd"

// The request: readd's SSE route, the topic that gives one event per height with the store prefixes it wrote, and from=0, which readd reads as the heights after the tip.
const (
	readdStreamPath   = "/stream/v1"
	readdStreamQuery  = "topics=heights"
	readdTipQuery     = "from=0"
	lastEventIDHeader = "Last-Event-ID"
	acceptHeader      = "Accept"
	eventStreamType   = "text/event-stream"
	schemeHTTP        = "http"
	schemeHTTPS       = "https"
)

// The SSE wire format: a data line carries the JSON of one event, a line that starts with a colon is a comment, and a blank line ends the frame.
const (
	sseDataField     = "data:"
	sseCommentPrefix = ':'
	sseValuePadding  = " "
	sseLineBreak     = "\n"
)

// Reconnects wait readdBackoffInitial and double up to readdBackoffMax; a connection that delivered an event starts over.
// readdQuietTimeout is how long the stream may deliver nothing before it is reopened: readd sends no keepalive, so it is several block times.
const (
	readdBackoffInitial = time.Second
	readdBackoffMax     = 30 * time.Second
	readdQuietTimeout   = 30 * time.Second
	readdConnectTimeout = 10 * time.Second
)

// Bounds on what readd sends: one frame and one line may not exceed readdMaxLineBytes, and a 410 body is read up to readdGoneBodyLimit.
const (
	readdMaxLineBytes    = 1 << 20
	readdLineBufferBytes = 64 << 10
	readdGoneBodyLimit   = 4 << 10
)

var errReaddFrameTooLong = errors.New("readd frame exceeds the line limit")

// ReaddSource is a CommitSource that follows readd's SSE stream: it resumes with Last-Event-ID after the last height it sent, and a 410 answer means that height is no longer held, so it resyncs from the tip.
type ReaddSource struct {
	endpoint string
	client   *http.Client
	clock    Clock
}

var _ CommitSource = (*ReaddSource)(nil)

// NewReaddSource follows the readd service at baseURL; a nil client gets one with a bounded wait for response headers.
func NewReaddSource(baseURL string, client *http.Client, clock Clock) (*ReaddSource, error) {
	parsed, err := url.Parse(baseURL)
	if err != nil || (parsed.Scheme != schemeHTTP && parsed.Scheme != schemeHTTPS) || parsed.Host == "" {
		return nil, fmt.Errorf("readd URL %q must be an http or https URL with a host", baseURL)
	}
	if client == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		transport.ResponseHeaderTimeout = readdConnectTimeout
		client = &http.Client{Transport: transport}
	}
	return &ReaddSource{endpoint: parsed.JoinPath(readdStreamPath).String(), client: client, clock: clock}, nil
}

func (s *ReaddSource) Name() string { return SourceNameReadd }

// Subscribe starts following readd. It does not fail: an unreachable readd is retried with a capped backoff.
func (s *ReaddSource) Subscribe(ctx context.Context, from int64) (<-chan CommitEvent, error) {
	events := make(chan CommitEvent, eventBuffer)
	go s.run(ctx, &emitter{events: events, last: from})
	return events, nil
}

// readdOutcome is what one connection achieved.
// skipAhead means the resume height cannot be served again, because readd no longer holds it or its frame is over the limit: the next connection starts at the tip and its first event carries a Resync.
type readdOutcome struct {
	delivered bool
	skipAhead bool
}

func (s *ReaddSource) run(ctx context.Context, out *emitter) {
	defer close(out.events)
	backoff := readdBackoffInitial
	resumeFromTip := false
	for ctx.Err() == nil {
		after := out.last
		if resumeFromTip {
			after = 0
		}
		outcome := s.connect(ctx, out, after)
		if ctx.Err() != nil {
			return
		}
		if outcome.skipAhead {
			out.resync = true
		}
		resumeFromTip = outcome.skipAhead || (resumeFromTip && !outcome.delivered)
		if outcome.delivered {
			backoff = readdBackoffInitial
		}
		select {
		case <-ctx.Done():
			return
		case <-s.clock.After(backoff):
		}
		backoff = min(backoff*2, readdBackoffMax)
	}
}

// connect reads one connection until it fails, goes quiet or ctx ends; after is the last height already sent, 0 for the tip.
func (s *ReaddSource) connect(ctx context.Context, out *emitter, after int64) readdOutcome {
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()

	response, err := s.open(connCtx, after)
	if err != nil {
		slog.Warn("commit source: readd connection failed", "source", SourceNameReadd, "error", err)
		return readdOutcome{}
	}
	defer func() { _ = response.Body.Close() }()
	switch response.StatusCode {
	case http.StatusOK:
	case http.StatusGone:
		var gone readdGone
		_ = json.NewDecoder(io.LimitReader(response.Body, readdGoneBodyLimit)).Decode(&gone)
		slog.Warn("commit source: readd no longer holds the resume height, resyncing from the tip", "source", SourceNameReadd, "after", after, "oldest_height", gone.OldestHeight)
		return readdOutcome{skipAhead: true}
	default:
		slog.Warn("commit source: readd refused the stream", "source", SourceNameReadd, "status", response.StatusCode)
		return readdOutcome{}
	}

	frames := make(chan []byte)
	readerDone := make(chan struct{})
	var readErr error
	go func() {
		defer close(readerDone)
		defer close(frames)
		readErr = readFrames(connCtx, response.Body, frames)
	}()
	defer func() {
		cancel()
		<-readerDone
	}()

	var outcome readdOutcome
	quiet := s.clock.After(readdQuietTimeout)
	for {
		select {
		case <-ctx.Done():
			return outcome
		case data, open := <-frames:
			if !open {
				<-readerDone
				slog.Warn("commit source: readd stream ended", "source", SourceNameReadd, "error", readErr)
				outcome.skipAhead = errors.Is(readErr, errReaddFrameTooLong) || errors.Is(readErr, bufio.ErrTooLong)
				return outcome
			}
			quiet = s.clock.After(readdQuietTimeout)
			event, ok, err := decodeReaddEvent(data)
			if err != nil {
				slog.Warn("commit source: skipped an undecodable readd event", "source", SourceNameReadd, "error", err)
				continue
			}
			if !ok {
				continue
			}
			before := out.last
			if !out.send(ctx, event) {
				return outcome
			}
			outcome.delivered = outcome.delivered || out.last != before
		case <-quiet:
			slog.Warn("commit source: readd stream is silent, reconnecting", "source", SourceNameReadd, "quiet", readdQuietTimeout)
			return outcome
		}
	}
}

func (s *ReaddSource) open(ctx context.Context, after int64) (*http.Response, error) {
	target := s.endpoint + "?" + readdStreamQuery
	if after == 0 {
		target += "&" + readdTipQuery
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	request.Header.Set(acceptHeader, eventStreamType)
	if after > 0 {
		request.Header.Set(lastEventIDHeader, strconv.FormatInt(after, 10))
	}
	return s.client.Do(request)
}

// readFrames sends the data of each SSE frame on frames until the body ends, a frame exceeds readdMaxLineBytes or ctx ends.
func readFrames(ctx context.Context, body io.Reader, frames chan<- []byte) error {
	scanner := bufio.NewScanner(body)
	scanner.Buffer(make([]byte, 0, readdLineBufferBytes), readdMaxLineBytes)
	var data []byte
	for scanner.Scan() {
		line := scanner.Bytes()
		switch {
		case len(line) == 0:
			if len(data) == 0 {
				continue
			}
			select {
			case frames <- data:
			case <-ctx.Done():
				return ctx.Err()
			}
			data = nil
		case line[0] == sseCommentPrefix:
		case bytes.HasPrefix(line, []byte(sseDataField)):
			value := bytes.TrimPrefix(bytes.TrimPrefix(line, []byte(sseDataField)), []byte(sseValuePadding))
			if len(data)+len(value) > readdMaxLineBytes {
				return errReaddFrameTooLong
			}
			if len(data) > 0 {
				data = append(data, sseLineBreak...)
			}
			data = append(data, value...)
		}
	}
	return scanner.Err()
}
