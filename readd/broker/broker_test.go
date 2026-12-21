package broker_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/stretchr/testify/require"

	"github.com/productscience/inference/stream/streamv1"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"readd/broker"
	"readd/internal/testframes"
	"readd/store"
)

func hold(t *testing.T, heldStore *store.Store, hub *broker.Broker, height int64, txEvents [][]abci.Event, writes ...*streamv1.StoreWrite) {
	t.Helper()
	block, commit := testframes.Block(height, txEvents, writes...)
	require.NoError(t, heldStore.WriteBlock(block, commit))
	hub.Publish(store.Entry{Block: block, Commit: commit})
}

// collect subscribes and returns every event up to and including the first one at stopHeight.
func collect(t *testing.T, hub *broker.Broker, request *streamv1.SubscribeRequest, stopHeight int64) []*streamv1.StreamEvent {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var events []*streamv1.StreamEvent
	err := hub.Subscribe(ctx, request, testframes.Each(func(event *streamv1.StreamEvent) error {
		events = append(events, event)
		if event.Height >= stopHeight {
			cancel()
		}
		return nil
	}))
	require.ErrorIs(t, err, context.Canceled)
	return events
}

func epochWrite(index byte) *streamv1.StoreWrite {
	return &streamv1.StoreWrite{Store: inferencetypes.StoreKey, Key: inferencetypes.EffectiveEpochIndexPrefix.Bytes(), Value: []byte{0, 0, 0, 0, 0, 0, 0, index}}
}

// Test flow:
// 1. Hold three heights: an escrow created at 1, an epoch and params write at 2, an escrow settled and a unit write at 3, and a closing height 4 with a created event.
// 2. Subscribe from 1 with EVENTS and event_types of created: only the created events at heights 1 and 4 arrive.
// 3. Subscribe with EPOCH and PARAMS: the epoch index and the params bytes of height 2 arrive and nothing else.
// 4. Subscribe with UNITS for one prefix: only the write under that prefix arrives; HEIGHTS carries the transaction count and the written units.
func TestSubscriptionsReceiveOnlyTheRequestedBodies(t *testing.T) {
	heldStore := testframes.OpenStore(t, 100, 100)
	hub := broker.New(heldStore)
	paramsWrite := &streamv1.StoreWrite{Store: inferencetypes.StoreKey, Key: inferencetypes.ParamsKey, Value: []byte("params")}
	unitWrite := &streamv1.StoreWrite{Store: "bank", Key: []byte{0x02, 0x01}, Value: []byte("balance")}
	hold(t, heldStore, hub, 1, [][]abci.Event{{testframes.EscrowCreated(1, "100")}})
	hold(t, heldStore, hub, 2, nil, epochWrite(9), paramsWrite)
	hold(t, heldStore, hub, 3, [][]abci.Event{{testframes.EscrowSettled(1)}}, unitWrite)
	hold(t, heldStore, hub, 4, [][]abci.Event{{testframes.EscrowCreated(2, "200")}})

	created := collect(t, hub, &streamv1.SubscribeRequest{FromHeight: 1, Topics: []streamv1.Topic{streamv1.Topic_EVENTS}, EventTypes: []string{"devshard_escrow_created"}}, 4)
	require.Len(t, created, 2)
	require.Equal(t, int64(1), created[0].Height)
	require.Equal(t, "devshard_escrow_created", created[0].GetEvent().Type)
	require.Equal(t, "escrow_id", created[0].GetEvent().Attributes[0].Key)
	require.Equal(t, int64(4), created[1].Height)

	epochAndParams := collect(t, hub, &streamv1.SubscribeRequest{FromHeight: 1, Topics: []streamv1.Topic{streamv1.Topic_EPOCH, streamv1.Topic_PARAMS}}, 2)
	require.Len(t, epochAndParams, 2)
	require.Equal(t, uint64(9), epochAndParams[0].GetEpoch().Index)
	require.Equal(t, []byte("params"), epochAndParams[1].GetParams().Params)

	unitRequest := &streamv1.SubscribeRequest{FromHeight: 1, Topics: []streamv1.Topic{streamv1.Topic_UNITS}, Units: []*streamv1.StoreUnit{{Store: "bank", Prefix: []byte{0x02}}}}
	units := collect(t, hub, unitRequest, 3)
	require.Len(t, units, 1)
	require.Equal(t, []byte("balance"), units[0].GetUnit().Writes[0].Value)

	heights := collect(t, hub, &streamv1.SubscribeRequest{FromHeight: 3, Topics: []streamv1.Topic{streamv1.Topic_HEIGHTS}}, 4)
	require.Len(t, heights, 2)
	require.Equal(t, int64(1), heights[0].GetHeightBody().NumTxs)
	require.Equal(t, []*streamv1.StoreUnit{{Store: "bank", Prefix: []byte{0x02}}}, heights[0].GetHeightBody().WrittenUnits)
}

// Test flow:
// 1. Hold heights 1 to 3, subscribe from 2, and publish height 3 a second time and height 4 live.
// 2. The subscriber receives heights 2, 3 and 4 once each, in order.
func TestReplayThenLiveDeliversEachHeightOnce(t *testing.T) {
	heldStore := testframes.OpenStore(t, 100, 100)
	hub := broker.New(heldStore)
	for height := int64(1); height <= 3; height++ {
		hold(t, heldStore, hub, height, nil)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	replayed := make(chan struct{})
	var heights []int64
	done := make(chan error, 1)
	go func() {
		done <- hub.Subscribe(ctx, &streamv1.SubscribeRequest{FromHeight: 2, Topics: []streamv1.Topic{streamv1.Topic_HEIGHTS}}, testframes.Each(func(event *streamv1.StreamEvent) error {
			heights = append(heights, event.Height)
			if event.Height == 3 {
				close(replayed)
			}
			if event.Height == 4 {
				cancel()
			}
			return nil
		}))
	}()
	<-replayed
	block, commit := testframes.Block(3, nil)
	hub.Publish(store.Entry{Block: block, Commit: commit})
	hold(t, heldStore, hub, 4, nil)

	require.ErrorIs(t, <-done, context.Canceled)
	require.Equal(t, []int64{2, 3, 4}, heights)
}

// Test flow:
// 1. Hold ten heights in a store that keeps five heights and two changesets.
// 2. Subscribing to EVENTS from height 2 returns a NotHeldError that names 6 as the oldest held height.
// 3. Subscribing to UNITS or HEIGHTS from height 7 names 9, the oldest held changeset, because both read the store writes.
func TestSubscribeBelowTheHeldHistoryNamesTheOldestHeight(t *testing.T) {
	heldStore := testframes.OpenStore(t, 5, 2)
	hub := broker.New(heldStore)
	for height := int64(1); height <= 10; height++ {
		hold(t, heldStore, hub, height, nil)
	}
	send := func([]*streamv1.StreamEvent) error { return nil }

	var notHeld *broker.NotHeldError
	err := hub.Subscribe(t.Context(), &streamv1.SubscribeRequest{FromHeight: 2, Topics: []streamv1.Topic{streamv1.Topic_EVENTS}}, send)
	require.ErrorAs(t, err, &notHeld)
	require.Equal(t, int64(6), notHeld.Oldest)

	for _, topic := range []streamv1.Topic{streamv1.Topic_UNITS, streamv1.Topic_HEIGHTS} {
		err = hub.Subscribe(t.Context(), &streamv1.SubscribeRequest{FromHeight: 7, Topics: []streamv1.Topic{topic}}, send)
		require.ErrorAs(t, err, &notHeld, topic.String())
		require.Equal(t, int64(9), notHeld.Oldest, topic.String())
		require.ErrorAs(t, hub.Check(&streamv1.SubscribeRequest{FromHeight: 7, Topics: []streamv1.Topic{topic}}), &notHeld, topic.String())
	}
}

// Test flow:
// 1. Hold heights 1, 2 and 5 to 8 and a gap for 3 and 4.
// 2. Subscribe and Check with a from_height of -5 return ErrNegativeFromHeight and send nothing, instead of replaying from the gap.
func TestNegativeFromHeightIsRefused(t *testing.T) {
	heldStore := testframes.OpenStore(t, 100, 100)
	hub := broker.New(heldStore)
	for _, height := range []int64{1, 2, 5, 6, 7, 8} {
		hold(t, heldStore, hub, height, nil)
	}
	require.NoError(t, heldStore.WriteGap(&streamv1.GapFrame{FromHeight: 3, ToHeight: 4, Reason: "dropped"}))
	request := &streamv1.SubscribeRequest{FromHeight: -5, Topics: []streamv1.Topic{streamv1.Topic_HEIGHTS}}

	sent := 0
	err := hub.Subscribe(t.Context(), request, func([]*streamv1.StreamEvent) error {
		sent++
		return nil
	})
	require.ErrorIs(t, err, broker.ErrNegativeFromHeight)
	require.Zero(t, sent)
	require.ErrorIs(t, hub.Check(request), broker.ErrNegativeFromHeight)
}

// Test flow:
// 1. Start MaxSubscribers subscriptions on a store that holds height 1.
// 2. One more Subscribe and Check return ErrTooManySubscribers.
// 3. After the subscriptions end, Check accepts a request again.
func TestSubscribersOverTheLimitAreRefused(t *testing.T) {
	heldStore := testframes.OpenStore(t, 100, 100)
	hub := broker.New(heldStore)
	hold(t, heldStore, hub, 1, nil)
	release := testframes.HoldSubscribers(t, hub, 1)
	request := &streamv1.SubscribeRequest{FromHeight: 1, Topics: []streamv1.Topic{streamv1.Topic_HEIGHTS}}

	err := hub.Subscribe(t.Context(), request, func([]*streamv1.StreamEvent) error { return nil })
	require.ErrorIs(t, err, broker.ErrTooManySubscribers)
	require.ErrorIs(t, hub.Check(request), broker.ErrTooManySubscribers)

	release()
	require.NoError(t, hub.Check(request))
}

// Test flow:
// 1. Subscribe from height 1 with a send function that blocks after its first event.
// 2. Publish more entries than the subscriber buffer holds.
// 3. Once the send function is released, Subscribe returns ErrSlowSubscriber and the publisher never waited.
func TestSubscriberThatFallsBehindIsClosed(t *testing.T) {
	heldStore := testframes.OpenStore(t, 1000, 1000)
	hub := broker.New(heldStore)
	entered := make(chan struct{})
	release := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- hub.Subscribe(t.Context(), &streamv1.SubscribeRequest{FromHeight: 1, Topics: []streamv1.Topic{streamv1.Topic_HEIGHTS}}, testframes.Each(func(*streamv1.StreamEvent) error {
			select {
			case <-entered:
			default:
				close(entered)
			}
			<-release
			return nil
		}))
	}()
	hold(t, heldStore, hub, 1, nil)
	<-entered
	for height := int64(2); height <= broker.SubscriberBufferEntries+3; height++ {
		hold(t, heldStore, hub, height, nil)
	}
	close(release)

	require.True(t, errors.Is(<-done, broker.ErrSlowSubscriber))
}

// Test flow:
// 1. Hold 100 heights and subscribe from height 1; while the first height is delivered, 300 more heights are stored, more than the live queue holds.
// 2. The subscriber still receives heights 1 to 400 once each and in order, because a replay far from the tip does not hold a live queue.
func TestLongReplayDoesNotOverflowTheLiveQueue(t *testing.T) {
	const firstBatch, secondBatch = 100, 300
	heldStore := testframes.OpenStore(t, 1000, 1000)
	hub := broker.New(heldStore)
	for height := int64(1); height <= firstBatch; height++ {
		hold(t, heldStore, hub, height, nil)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var heights []int64
	err := hub.Subscribe(ctx, &streamv1.SubscribeRequest{FromHeight: 1, Topics: []streamv1.Topic{streamv1.Topic_HEIGHTS}}, testframes.Each(func(event *streamv1.StreamEvent) error {
		heights = append(heights, event.Height)
		if event.Height == 1 {
			for height := int64(firstBatch + 1); height <= firstBatch+secondBatch; height++ {
				hold(t, heldStore, hub, height, nil)
			}
		}
		if event.Height == firstBatch+secondBatch {
			cancel()
		}
		return nil
	}))

	require.ErrorIs(t, err, context.Canceled)
	require.Len(t, heights, firstBatch+secondBatch)
	require.True(t, slices.IsSorted(heights))
}

// Test flow:
// 1. Hold heights 1 to 10 in a store that keeps five and subscribe from height 6.
// 2. While height 6 is delivered, heights 11 and 12 are stored and prune heights 6 and 7.
// 3. The replay stops with a NotHeldError that names 8, not with a generic error.
func TestHeightPrunedDuringReplayIsNotHeldWithTheOldestHeight(t *testing.T) {
	heldStore := testframes.OpenStore(t, 5, 5)
	hub := broker.New(heldStore)
	for height := int64(1); height <= 10; height++ {
		hold(t, heldStore, hub, height, nil)
	}

	err := hub.Subscribe(t.Context(), &streamv1.SubscribeRequest{FromHeight: 6, Topics: []streamv1.Topic{streamv1.Topic_HEIGHTS}}, testframes.Each(func(event *streamv1.StreamEvent) error {
		if event.Height == 6 {
			hold(t, heldStore, hub, 11, nil)
			hold(t, heldStore, hub, 12, nil)
		}
		return nil
	}))

	var notHeld *broker.NotHeldError
	require.ErrorAs(t, err, &notHeld)
	require.Equal(t, int64(8), notHeld.Oldest)
}
