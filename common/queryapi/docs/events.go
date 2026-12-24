package docs

import (
	"encoding/json"
	"errors"
	"sync"
	"sync/atomic"
	"time"
)

// EventReplayHeights is the least number of committed heights a resuming client can be replayed; the ring holds this many times the most events one height publishes.
const EventReplayHeights = 1024

// maxEventsPerHeight is the most events one height publishes: its documents and the height itself.
const maxEventsPerHeight = 4

// MaxEventSubscribers bounds the open streams; one more is refused.
const MaxEventSubscribers = 64

// EventSubscriberBuffer is how many events a stream may fall behind by before it is dropped.
const EventSubscriberBuffer = 256

// EventHeartbeatInterval is how long an idle stream waits before it sends a comment, so a proxy keeps the connection open.
const EventHeartbeatInterval = 15 * time.Second

// EventWriteTimeout bounds one write to a stream; a client that does not read is dropped.
const EventWriteTimeout = 10 * time.Second

// The names of the events a stream carries: a committed height, a document whose content changed, and the order to fetch everything again.
const (
	EventHeight   = "height"
	EventDocument = "doc"
	EventResync   = "resync"
)

// The reasons a resync event gives.
const (
	resyncReasonOutsideReplay = "last event is outside the replay window"
	ResyncReasonSourceGap     = "source gap"
	ResyncReasonNoStream      = "documents were not built while no stream was open"
)

// ErrTooManySubscribers is returned by Subscribe when MaxEventSubscribers streams are open.
var ErrTooManySubscribers = errors.New("too many event subscribers")

// ErrEventHubClosed is returned by Subscribe after Close.
var ErrEventHubClosed = errors.New("event hub closed")

// Event is one server-sent event; Height is the height it belongs to, or 0 for an event kept for no replay.
// Only a height event is written with an id, so Last-Event-ID names a height whose events were all delivered.
type Event struct {
	Height int64
	Name   string
	Data   []byte
}

// NewResyncEvent returns the event that says events may be missing from next on; it is kept for replay at next, so a client that resumes from before it learns of the gap too.
func NewResyncEvent(next int64, reason string) Event {
	event := resyncEvent(next, reason)
	event.Height = next
	return event
}

func resyncEvent(next int64, reason string) Event {
	data, _ := json.Marshal(struct {
		From   int64  `json:"from"`
		Reason string `json:"reason"`
	}{next, reason})
	return Event{Name: EventResync, Data: data}
}

// EventHub keeps the last EventReplayHeights heights of events and hands each new event to every subscriber without ever blocking the publisher.
type EventHub struct {
	mu          sync.Mutex
	ring        []Event
	start       int
	count       int
	newest      int64
	subscribers map[*Subscription]struct{}
	closed      bool
	dropped     atomic.Int64
}

// NewEventHub returns an empty hub.
func NewEventHub() *EventHub {
	return &EventHub{
		ring:        make([]Event, EventReplayHeights*maxEventsPerHeight),
		subscribers: make(map[*Subscription]struct{}),
	}
}

// Subscription is one open stream: the events to replay first, then the live ones.
type Subscription struct {
	Replay []Event
	Events chan Event
	done   chan struct{}
	hub    *EventHub
	once   sync.Once
}

// Done is closed when the hub dropped the subscription or closed.
func (s *Subscription) Done() <-chan struct{} { return s.done }

// Close removes the subscription from the hub.
func (s *Subscription) Close() {
	s.hub.mu.Lock()
	delete(s.hub.subscribers, s)
	s.hub.mu.Unlock()
}

func (s *Subscription) finish() { s.once.Do(func() { close(s.done) }) }

// Publish stores events and delivers them to every subscriber; one whose buffer is full is dropped and counted.
// An event with a Height is kept for replay, one without is delivered live only.
func (h *EventHub) Publish(events ...Event) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, event := range events {
		if event.Height != 0 {
			h.store(event)
		}
		for subscription := range h.subscribers {
			select {
			case subscription.Events <- event:
			default:
				delete(h.subscribers, subscription)
				subscription.finish()
				h.dropped.Add(1)
			}
		}
	}
}

func (h *EventHub) store(event Event) {
	if h.count == len(h.ring) {
		h.start = (h.start + 1) % len(h.ring)
		h.count--
	}
	h.ring[(h.start+h.count)%len(h.ring)] = event
	h.count++
	h.newest = event.Height
}

// Subscribe registers a stream. With resume, the events after lastID are replayed, or a resync event when lastID is not inside the window.
// The replay and the registration happen under one lock, so no event is repeated or lost between them.
func (h *EventHub) Subscribe(resume bool, lastID int64) (*Subscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closed {
		return nil, ErrEventHubClosed
	}
	if len(h.subscribers) >= MaxEventSubscribers {
		return nil, ErrTooManySubscribers
	}
	subscription := &Subscription{
		Events: make(chan Event, EventSubscriberBuffer),
		done:   make(chan struct{}),
		hub:    h,
	}
	if resume {
		subscription.Replay = h.replayAfter(lastID)
	}
	h.subscribers[subscription] = struct{}{}
	return subscription, nil
}

// replayAfter returns the kept events after lastID with one resync at most: the client refetches once it has read the replay, which covers every height in it.
func (h *EventHub) replayAfter(lastID int64) []Event {
	if h.count == 0 || lastID < h.ring[h.start].Height || lastID > h.newest {
		return []Event{resyncEvent(h.newest+1, resyncReasonOutsideReplay)}
	}
	var replay []Event
	resynced := false
	for offset := 0; offset < h.count; offset++ {
		event := h.ring[(h.start+offset)%len(h.ring)]
		if event.Height <= lastID || (event.Name == EventResync && resynced) {
			continue
		}
		resynced = resynced || event.Name == EventResync
		replay = append(replay, event)
	}
	return replay
}

// Subscribers is the number of open streams.
func (h *EventHub) Subscribers() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.subscribers)
}

// Dropped is how many streams were dropped for falling behind.
func (h *EventHub) Dropped() int64 { return h.dropped.Load() }

// Close ends every stream and refuses new ones.
func (h *EventHub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.closed = true
	for subscription := range h.subscribers {
		subscription.finish()
		delete(h.subscribers, subscription)
	}
}
