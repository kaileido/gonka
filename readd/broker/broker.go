// Package broker fans stored entries out to subscribers: history from the store first, then the live entries.
package broker

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/productscience/inference/stream/streamv1"

	"readd/derive"
	"readd/store"
)

// SubscriberBufferEntries bounds the live entries queued for one subscriber; one that falls further behind is closed.
const SubscriberBufferEntries = 256

// MaxSubscribers bounds the subscriptions served at once; it is the client limit of the /websocket shim, so both streams of readd carry the same bound.
const MaxSubscribers = 100

// ErrTooManySubscribers is returned when MaxSubscribers subscriptions are already served.
var ErrTooManySubscribers = errors.New("the subscriber limit is reached; retry later")

// ErrNegativeFromHeight is returned for a request whose from_height is below zero.
var ErrNegativeFromHeight = errors.New("from_height must not be negative")

// ErrSlowSubscriber is returned to a subscriber that did not keep up with the live entries.
var ErrSlowSubscriber = errors.New("subscriber fell behind the live entries; resubscribe from the last height received")

// NotHeldError says the requested history starts below what the store holds.
type NotHeldError struct {
	Oldest int64
}

// Error implements error.
func (err *NotHeldError) Error() string {
	return fmt.Sprintf("the requested height is not held; the oldest held height is %d", err.Oldest)
}

// Broker connects the ingest loop to the subscribers.
type Broker struct {
	store       *store.Store
	mutex       sync.Mutex
	subscribers map[chan store.Entry]struct{}
	active      int
}

// New returns a broker that replays history from historyStore.
func New(historyStore *store.Store) *Broker {
	return &Broker{store: historyStore, subscribers: map[chan store.Entry]struct{}{}}
}

// Publish hands an entry that is already in the store to every subscriber without waiting for any of them.
func (broker *Broker) Publish(entry store.Entry) {
	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	for subscriber := range broker.subscribers {
		select {
		case subscriber <- entry:
		default:
			delete(broker.subscribers, subscriber)
			close(subscriber)
		}
	}
}

func (broker *Broker) acquire() error {
	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	if broker.active >= MaxSubscribers {
		return ErrTooManySubscribers
	}
	broker.active++
	return nil
}

func (broker *Broker) release() {
	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	broker.active--
}

func (broker *Broker) register() (chan store.Entry, int64, error) {
	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	cursor, err := broker.store.Cursor()
	if err != nil {
		return nil, 0, err
	}
	subscriber := make(chan store.Entry, SubscriberBufferEntries)
	broker.subscribers[subscriber] = struct{}{}
	return subscriber, cursor, nil
}

func (broker *Broker) unregister(subscriber chan store.Entry) {
	broker.mutex.Lock()
	defer broker.mutex.Unlock()
	delete(broker.subscribers, subscriber)
}

// LiveCatchUpHeights is how close to the tip a replay must be before the subscriber registers for live entries, so a long replay never overflows the live queue.
const LiveCatchUpHeights = 32

// Subscribe calls send with the events one stored entry produced, from request.FromHeight on and then live, until ctx ends, send fails or the subscriber falls behind.
func (broker *Broker) Subscribe(ctx context.Context, request *streamv1.SubscribeRequest, send func([]*streamv1.StreamEvent) error) error {
	if err := validate(request); err != nil {
		return err
	}
	if err := broker.acquire(); err != nil {
		return err
	}
	defer broker.release()
	filter := derive.NewFilter(request)
	cursor, err := broker.store.Cursor()
	if err != nil {
		return err
	}
	from := startHeight(request, cursor)
	if err := broker.checkHeld(from, cursor, filter); err != nil {
		return err
	}
	last := from - 1
	for cursor-last > LiveCatchUpHeights {
		if last, err = broker.replay(ctx, last+1, cursor, filter, send); err != nil {
			return err
		}
		if cursor, err = broker.store.Cursor(); err != nil {
			return err
		}
	}
	subscriber, cursor, err := broker.register()
	if err != nil {
		return err
	}
	defer broker.unregister(subscriber)
	if last, err = broker.replay(ctx, last+1, cursor, filter, send); err != nil {
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case entry, open := <-subscriber:
			if !open {
				return ErrSlowSubscriber
			}
			if lastHeight(entry) <= last {
				continue
			}
			if err := deliver(entry, filter, send); err != nil {
				return err
			}
			last = lastHeight(entry)
		}
	}
}

func deliver(entry store.Entry, filter derive.Filter, send func([]*streamv1.StreamEvent) error) error {
	events, err := derive.Events(entry, filter)
	if err != nil || len(events) == 0 {
		return err
	}
	return send(events)
}

// replay delivers the heights from first to last and returns the last height it covered.
func (broker *Broker) replay(ctx context.Context, first, last int64, filter derive.Filter, send func([]*streamv1.StreamEvent) error) (int64, error) {
	covered := first - 1
	for height := first; height <= last; {
		if err := ctx.Err(); err != nil {
			return covered, err
		}
		entry, err := broker.store.Read(height)
		if errors.Is(err, store.ErrNotHeld) || (err == nil && filter.NeedsChangeset() && entry.Block != nil && entry.Commit == nil) {
			return covered, broker.notHeld(last, filter)
		}
		if err != nil {
			return covered, fmt.Errorf("replay height %d: %w", height, err)
		}
		if err := deliver(entry, filter, send); err != nil {
			return covered, err
		}
		covered = lastHeight(entry)
		height = covered + 1
	}
	return covered, nil
}

// Check reports whether Subscribe would accept the request now: the request is valid, a subscriber slot is free and the history it starts from is still held, with a NotHeldError that names the oldest held height when it is not.
func (broker *Broker) Check(request *streamv1.SubscribeRequest) error {
	if err := validate(request); err != nil {
		return err
	}
	broker.mutex.Lock()
	full := broker.active >= MaxSubscribers
	broker.mutex.Unlock()
	if full {
		return ErrTooManySubscribers
	}
	cursor, err := broker.store.Cursor()
	if err != nil {
		return err
	}
	return broker.checkHeld(startHeight(request, cursor), cursor, derive.NewFilter(request))
}

func validate(request *streamv1.SubscribeRequest) error {
	if request.FromHeight < 0 {
		return ErrNegativeFromHeight
	}
	return nil
}

func startHeight(request *streamv1.SubscribeRequest, cursor int64) int64 {
	if request.FromHeight == 0 {
		return cursor + 1
	}
	return request.FromHeight
}

func (broker *Broker) checkHeld(from, cursor int64, filter derive.Filter) error {
	if from > cursor {
		return nil
	}
	entry, err := broker.store.Read(from)
	if errors.Is(err, store.ErrNotHeld) || (err == nil && filter.NeedsChangeset() && entry.Block != nil && entry.Commit == nil) {
		return broker.notHeld(cursor, filter)
	}
	return err
}

// notHeld builds the error that names the oldest height a subscriber with this filter can still start from.
func (broker *Broker) notHeld(cursor int64, filter derive.Filter) error {
	oldest, found, err := broker.store.Oldest()
	if filter.NeedsChangeset() {
		oldest, found, err = broker.store.OldestChangeset()
	}
	if err != nil {
		return err
	}
	if !found {
		oldest = cursor + 1
	}
	return &NotHeldError{Oldest: oldest}
}

func lastHeight(entry store.Entry) int64 {
	if entry.Gap != nil {
		return entry.Gap.ToHeight
	}
	return entry.Block.Height
}
