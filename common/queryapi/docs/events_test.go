package docs

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newHeightEvent(height int64) Event {
	return Event{Height: height, Name: EventHeight, Data: []byte(`{"height":` + strconv.FormatInt(height, 10) + `}`)}
}

func eventIDs(events []Event) []int64 {
	result := make([]int64, 0, len(events))
	for _, event := range events {
		result = append(result, event.Height)
	}
	return result
}

// Test flow:
//  1. Subscribe a reading and a silent stream, then publish one more event than the buffer holds.
//  2. Drain the reading stream after every event and leave the silent one alone.
//  3. Expect the silent stream dropped and counted once, its Done closed, and the reading stream still open and complete.
func TestEventHubDropsAStreamThatFallsBehindAndKeepsTheOthers(t *testing.T) {
	hub := NewEventHub()
	reading, err := hub.Subscribe(false, 0)
	require.NoError(t, err)
	silent, err := hub.Subscribe(false, 0)
	require.NoError(t, err)

	var received []int64
	for height := int64(1); height <= EventSubscriberBuffer+1; height++ {
		hub.Publish(newHeightEvent(height))
		received = append(received, (<-reading.Events).Height)
	}

	assert.Equal(t, int64(1), hub.Dropped())
	assert.Equal(t, 1, hub.Subscribers())
	select {
	case <-silent.Done():
	default:
		t.Fatal("the silent stream was not told it was dropped")
	}
	select {
	case <-reading.Done():
		t.Fatal("the reading stream was dropped")
	default:
	}
	assert.Len(t, received, EventSubscriberBuffer+1)
}

// Test flow:
//  1. Fill the hub with the most streams it allows.
//  2. Subscribe once more.
//  3. Expect ErrTooManySubscribers, and a free place again after one stream closes.
func TestEventHubRefusesStreamsBeyondItsLimit(t *testing.T) {
	hub := NewEventHub()
	var open []*Subscription
	for range MaxEventSubscribers {
		subscription, err := hub.Subscribe(false, 0)
		require.NoError(t, err)
		open = append(open, subscription)
	}

	_, err := hub.Subscribe(false, 0)
	require.ErrorIs(t, err, ErrTooManySubscribers)

	open[0].Close()
	_, err = hub.Subscribe(false, 0)
	require.NoError(t, err)
}

// Test flow:
//  1. Publish more heights than the replay window holds.
//  2. Resume from a height inside the window, from the newest height, from one before the window and from one after the newest.
//  3. Expect the events after the given id inside the window, nothing for the newest, and a single resync event outside it.
func TestEventHubReplaysInsideTheWindowAndResyncsOutsideIt(t *testing.T) {
	hub := NewEventHub()
	total := int64(EventReplayHeights*maxEventsPerHeight + 10)
	for height := int64(1); height <= total; height++ {
		hub.Publish(newHeightEvent(height))
	}
	oldest := total - int64(EventReplayHeights*maxEventsPerHeight) + 1

	inside, err := hub.Subscribe(true, total-2)
	require.NoError(t, err)
	assert.Equal(t, []int64{total - 1, total}, eventIDs(inside.Replay))

	atNewest, err := hub.Subscribe(true, total)
	require.NoError(t, err)
	assert.Empty(t, atNewest.Replay)

	for _, lastID := range []int64{oldest - 1, total + 1} {
		outside, err := hub.Subscribe(true, lastID)
		require.NoError(t, err)
		require.Len(t, outside.Replay, 1, "last id %d", lastID)
		assert.Equal(t, EventResync, outside.Replay[0].Name)
		assert.Zero(t, outside.Replay[0].Height)
		assert.JSONEq(t, `{"from":`+strconv.FormatInt(total+1, 10)+`,"reason":"last event is outside the replay window"}`, string(outside.Replay[0].Data))
	}
}

// Test flow:
//  1. Subscribe a stream and publish a height, a resync event for the next height and that height.
//  2. Resume a second stream from the first height, and a third from the second.
//  3. Expect all three events delivered live, the resync and the second height replayed to the second stream and nothing to the third.
func TestEventHubReplaysAResyncPublishedAfterTheLastId(t *testing.T) {
	hub := NewEventHub()
	live, err := hub.Subscribe(false, 0)
	require.NoError(t, err)

	hub.Publish(newHeightEvent(1), NewResyncEvent(2, ResyncReasonSourceGap), newHeightEvent(2))

	assert.Equal(t, []string{EventHeight, EventResync, EventHeight}, []string{(<-live.Events).Name, (<-live.Events).Name, (<-live.Events).Name})
	resumed, err := hub.Subscribe(true, 1)
	require.NoError(t, err)
	assert.Equal(t, []string{EventResync, EventHeight}, []string{resumed.Replay[0].Name, resumed.Replay[1].Name})
	caughtUp, err := hub.Subscribe(true, 2)
	require.NoError(t, err)
	assert.Empty(t, caughtUp.Replay)
}

// Test flow:
//  1. Subscribe a stream and close the hub.
//  2. Check the stream's Done and subscribe again.
//  3. Expect the stream told to end, and a new subscription refused with ErrEventHubClosed.
func TestEventHubCloseEndsEveryStreamAndRefusesNewOnes(t *testing.T) {
	hub := NewEventHub()
	subscription, err := hub.Subscribe(false, 0)
	require.NoError(t, err)

	hub.Close()

	select {
	case <-subscription.Done():
	default:
		t.Fatal("the stream was not told to end")
	}
	_, err = hub.Subscribe(false, 0)
	require.ErrorIs(t, err, ErrEventHubClosed)
	assert.Zero(t, hub.Dropped(), "a closed stream is not a dropped one")
}
