package docs

import (
	"context"
	"errors"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	startHeight = int64(10)
	farHeight   = startHeight + 3
)

var errNodeDown = errors.New("node down")

// manualClock fires After channels only when the test advances it.
type manualClock struct {
	mu      sync.Mutex
	now     time.Duration
	waiting []clockWaiter
}

type clockWaiter struct {
	due  time.Duration
	fire chan time.Time
}

func (c *manualClock) After(duration time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	fire := make(chan time.Time, 1)
	c.waiting = append(c.waiting, clockWaiter{due: c.now + duration, fire: fire})
	return fire
}

func (c *manualClock) advance(duration time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now += duration
	for _, waiter := range c.waiting {
		if waiter.due <= c.now {
			select {
			case waiter.fire <- time.Time{}:
			default:
			}
		}
	}
}

// fakeFeed hands the test every subscription it opens and answers LatestHeader from a field.
type fakeFeed struct {
	mu            sync.Mutex
	subscriptions []chan Header
	subscribeErr  error
	latest        Header
	latestErr     error
}

func (f *fakeFeed) SubscribeHeaders(context.Context) (<-chan Header, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.subscribeErr != nil {
		return nil, f.subscribeErr
	}
	subscription := make(chan Header, eventBuffer)
	f.subscriptions = append(f.subscriptions, subscription)
	return subscription, nil
}

func (f *fakeFeed) LatestHeader(context.Context) (Header, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.latest, f.latestErr
}

func (f *fakeFeed) subscription(index int) chan Header {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.subscriptions[index]
}

func (f *fakeFeed) setLatest(height int64, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.latest, f.latestErr = Header{Height: height}, err
}

// received lets the source goroutine run until it blocks, then takes the events it has produced.
func received(events <-chan CommitEvent) []CommitEvent {
	synctest.Wait()
	var taken []CommitEvent
	for {
		select {
		case event, open := <-events:
			if !open {
				return taken
			}
			taken = append(taken, event)
		default:
			return taken
		}
	}
}

func heights(events []CommitEvent) []int64 {
	var out []int64
	for _, event := range events {
		out = append(out, event.Height)
	}
	return out
}

func startSource(t *testing.T, feed *fakeFeed) (*manualClock, <-chan CommitEvent, context.CancelFunc) {
	t.Helper()
	clock := &manualClock{}
	ctx, cancel := context.WithCancel(context.Background())
	events, err := NewHeaderSource(feed, clock).Subscribe(ctx, startHeight)
	require.NoError(t, err)
	synctest.Wait()
	return clock, events, cancel
}

// Test flow:
//  1. Start a source after height 10 over a feed that pushes headers.
//  2. Push 11, 12, a repeat of 12 and an older 9, then 13.
//  3. Expect events 11, 12, 13 in order, none marked for resync, and the repeat and the older height dropped.
func TestHeaderSource_DeliversPushedHeightsInOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		feed := &fakeFeed{}
		_, events, cancel := startSource(t, feed)
		defer cancel()

		for _, height := range []int64{11, 12, 12, 9, 13} {
			feed.subscription(0) <- Header{Height: height}
		}
		got := received(events)

		assert.Equal(t, []int64{11, 12, 13}, heights(got))
		for _, event := range got {
			assert.False(t, event.Resync, "height %d", event.Height)
		}
	})
}

// Test flow:
//  1. Push 11, then 14 over the feed.
//  2. Expect 14 to carry Resync because 12 and 13 were never seen, and 11 not to.
func TestHeaderSource_MarksAGapForResync(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		feed := &fakeFeed{}
		_, events, cancel := startSource(t, feed)
		defer cancel()

		feed.subscription(0) <- Header{Height: 11}
		feed.subscription(0) <- Header{Height: farHeight + 1}
		got := received(events)

		require.Len(t, got, 2)
		assert.False(t, got[0].Resync)
		assert.True(t, got[1].Resync)
	})
}

// Test flow:
//  1. Push 11, then close the feed as a lost connection while the node reports 13.
//  2. Expect the source to poll at once and send 13 with Resync, and to open no new subscription before the poll interval.
//  3. Advance the clock by the poll interval and expect a new subscription, whose next header 14 carries no Resync.
func TestHeaderSource_PollsWhenTheFeedDropsAndResubscribesAfterTheInterval(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		feed := &fakeFeed{}
		feed.setLatest(farHeight, nil)
		clock, events, cancel := startSource(t, feed)
		defer cancel()

		feed.subscription(0) <- Header{Height: 11}
		close(feed.subscription(0))
		got := received(events)

		assert.Equal(t, []int64{11, farHeight}, heights(got))
		assert.True(t, got[1].Resync)
		assert.Len(t, feed.subscriptions, 1)

		clock.advance(pollInterval)
		received(events)
		require.Len(t, feed.subscriptions, 2)
		feed.subscription(1) <- Header{Height: farHeight + 1}
		got = received(events)

		assert.Equal(t, []int64{farHeight + 1}, heights(got))
		assert.False(t, got[0].Resync)
	})
}

// Test flow:
//  1. Keep the feed open but silent while the node reports 12, then 13.
//  2. Advance the clock by one poll interval at a time.
//  3. Expect each poll to send the node's height, the first with Resync because 11 was skipped, without leaving the feed.
//  4. After the quiet timeout of silence expect a second subscription, and Resync on the first event that follows.
func TestHeaderSource_PollsWhileTheFeedIsSilentThenReopensIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		feed := &fakeFeed{}
		feed.setLatest(12, nil)
		clock, events, cancel := startSource(t, feed)
		defer cancel()
		assert.Empty(t, received(events))

		clock.advance(pollInterval)
		got := received(events)
		require.Len(t, got, 1)
		assert.Equal(t, int64(12), got[0].Height)
		assert.True(t, got[0].Resync)
		assert.Len(t, feed.subscriptions, 1)

		feed.setLatest(13, nil)
		clock.advance(pollInterval)
		got = received(events)
		require.Len(t, got, 1)
		assert.Equal(t, int64(13), got[0].Height)
		assert.False(t, got[0].Resync)

		clock.advance(pollInterval)
		received(events)
		clock.advance(pollInterval)
		received(events)
		require.Len(t, feed.subscriptions, 2, "the silent feed is reopened")
		feed.subscription(1) <- Header{Height: 14}
		got = received(events)
		require.Len(t, got, 1)
		assert.True(t, got[0].Resync, "heights may have been missed while the feed was down")
	})
}

// Test flow:
//  1. Make every subscription fail and let the node's latest height grow between polls.
//  2. Expect a height from each poll, one per poll interval, and a failed poll to send nothing.
func TestHeaderSource_PollsOncePerIntervalWhileSubscribingFails(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		feed := &fakeFeed{subscribeErr: errNodeDown}
		feed.setLatest(11, nil)
		clock, events, cancel := startSource(t, feed)
		defer cancel()
		assert.Equal(t, []int64{11}, heights(received(events)))

		feed.setLatest(0, errNodeDown)
		clock.advance(pollInterval)
		assert.Empty(t, received(events))

		feed.setLatest(12, nil)
		clock.advance(pollInterval)
		assert.Equal(t, []int64{12}, heights(received(events)))
	})
}

// Test flow:
//  1. Start a source and cancel its context.
//  2. Expect the event channel to close.
func TestHeaderSource_ClosesItsChannelWhenTheContextEnds(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		feed := &fakeFeed{}
		_, events, cancel := startSource(t, feed)

		cancel()
		synctest.Wait()

		_, open := <-events
		assert.False(t, open)
	})
}
