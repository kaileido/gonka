package docs

import (
	"context"
	"log/slog"
	"time"
)

const (
	// pollInterval is how often the source asks the node for its latest height while the push feed is down or silent; it is above a block time, so a healthy feed is never polled.
	pollInterval = 10 * time.Second
	// quietTimeout is how long a push feed may deliver nothing before it is treated as dead and reopened.
	quietTimeout = 3 * pollInterval
	// eventBuffer is how many events wait for a slow consumer before the source blocks.
	eventBuffer = 16
	// SourceNameCometWebsocket names the source that follows CometBFT's NewBlockHeader subscription.
	SourceNameCometWebsocket = "comet-ws"
)

// CommitSource tells a store when the chain committed a new height.
type CommitSource interface {
	// Subscribe delivers committed heights in increasing order, starting after from (0 means any), until ctx ends, then closes the channel.
	// When heights may have been missed the next event has Resync set.
	Subscribe(ctx context.Context, from int64) (<-chan CommitEvent, error)
	Name() string
}

// Header is the part of a committed block header a source needs.
type Header struct {
	Height int64
	Time   time.Time
}

// HeaderFeed is the node connection under HeaderSource.
type HeaderFeed interface {
	// SubscribeHeaders delivers each new committed header until ctx ends or the connection fails, which closes the channel.
	SubscribeHeaders(ctx context.Context) (<-chan Header, error)
	// LatestHeader reads the app's latest committed height; Time may be zero.
	LatestHeader(ctx context.Context) (Header, error)
}

// Clock is the time a commit source waits on; tests drive it by hand.
type Clock interface {
	After(duration time.Duration) <-chan time.Time
}

// SystemClock is the Clock of a running process.
type SystemClock struct{}

func (SystemClock) After(duration time.Duration) <-chan time.Time { return time.After(duration) }
func (SystemClock) Now() time.Time                                { return time.Now() }

// HeaderSource is a CommitSource that works on a stock node: it follows the header subscription, and while that is down or silent it polls the latest height.
type HeaderSource struct {
	feed  HeaderFeed
	clock Clock
}

var _ CommitSource = (*HeaderSource)(nil)

func NewHeaderSource(feed HeaderFeed, clock Clock) *HeaderSource {
	return &HeaderSource{feed: feed, clock: clock}
}

func (s *HeaderSource) Name() string { return SourceNameCometWebsocket }

// Subscribe starts following the node. It does not fail: a node that is unreachable is retried on the poll interval.
func (s *HeaderSource) Subscribe(ctx context.Context, from int64) (<-chan CommitEvent, error) {
	events := make(chan CommitEvent, eventBuffer)
	go s.run(ctx, &emitter{events: events, last: from})
	return events, nil
}

func (s *HeaderSource) run(ctx context.Context, out *emitter) {
	defer close(out.events)
	for ctx.Err() == nil {
		feedCtx, stopFeed := context.WithCancel(ctx)
		headers, err := s.feed.SubscribeHeaders(feedCtx)
		if err != nil {
			slog.Warn("commit source: header subscription failed, polling", "source", SourceNameCometWebsocket, "error", err)
		} else if s.follow(ctx, headers, out) {
			out.resync = true
		}
		stopFeed()

		if ctx.Err() != nil {
			return
		}
		s.poll(ctx, out)
		select {
		case <-ctx.Done():
			return
		case <-s.clock.After(pollInterval):
		}
	}
}

// follow forwards headers until the feed closes or stays quiet for quietTimeout; it reports whether it ended for either reason.
// While the feed is silent it polls every pollInterval, so a feed that stays connected but sends nothing does not hold the height back.
func (s *HeaderSource) follow(ctx context.Context, headers <-chan Header, out *emitter) (feedLost bool) {
	var silent time.Duration
	for {
		select {
		case <-ctx.Done():
			return false
		case header, open := <-headers:
			if !open {
				return true
			}
			silent = 0
			if !out.emit(ctx, header) {
				return false
			}
		case <-s.clock.After(pollInterval):
			silent += pollInterval
			if silent >= quietTimeout {
				return true
			}
			s.poll(ctx, out)
		}
	}
}

// poll reads the latest committed height once; a failed read leaves the next poll to catch up.
func (s *HeaderSource) poll(ctx context.Context, out *emitter) {
	header, err := s.feed.LatestHeader(ctx)
	if err != nil {
		slog.Warn("commit source: latest header read failed", "source", SourceNameCometWebsocket, "error", err)
		return
	}
	out.emit(ctx, header)
}

// emitter turns headers into ordered events and marks the ones that follow a gap.
type emitter struct {
	events chan<- CommitEvent
	// last is the highest height sent; 0 before the first.
	last int64
	// resync is set when the feed was lost and the next event cannot be trusted to follow its predecessor.
	resync bool
}

// emit sends header unless it is not newer than the last one; it reports false when ctx ended first.
func (e *emitter) emit(ctx context.Context, header Header) bool {
	return e.send(ctx, CommitEvent{Height: header.Height, Time: header.Time})
}

// send is emit for a source that fills more of the event than the header; a Resync already set on event is kept.
func (e *emitter) send(ctx context.Context, event CommitEvent) bool {
	if event.Height <= e.last {
		return true
	}
	event.Resync = event.Resync || e.resync || (e.last != 0 && event.Height > e.last+1)
	select {
	case e.events <- event:
		e.last, e.resync = event.Height, false
		return true
	case <-ctx.Done():
		return false
	}
}
