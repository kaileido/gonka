package ingest_test

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/stretchr/testify/require"

	"github.com/productscience/inference/stream/streamv1"

	"readd/broker"
	"readd/ingest"
	"readd/internal/testframes"
	"readd/store"
)

type fakeClock struct {
	waits chan time.Duration
	fire  chan time.Time
}

func newFakeClock() *fakeClock {
	return &fakeClock{waits: make(chan time.Duration, 1), fire: make(chan time.Time)}
}

func (clock *fakeClock) After(delay time.Duration) <-chan time.Time {
	clock.waits <- delay
	return clock.fire
}

type runningReader struct {
	cancel    context.CancelFunc
	done      chan error
	published chan store.Entry
	stopped   sync.Once
}

func startReader(t *testing.T, heldStore *store.Store, dial ingest.Dialer, clock ingest.Clock) *runningReader {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	running := &runningReader{cancel: cancel, done: make(chan error, 1), published: make(chan store.Entry, 64)}
	reader := &ingest.Reader{Store: heldStore, Dial: dial, Clock: clock, ReconnectDelay: ingest.DefaultReconnectDelay, Publish: func(entry store.Entry) { running.published <- entry }, Logger: slog.New(slog.DiscardHandler)}
	go func() { running.done <- reader.Run(ctx) }()
	t.Cleanup(func() { running.stop(t) })
	return running
}

func (running *runningReader) stop(t *testing.T) {
	t.Helper()
	running.stopped.Do(func() {
		running.cancel()
		require.ErrorIs(t, <-running.done, context.Canceled)
	})
}

func (running *runningReader) waitFor(t *testing.T, height int64) {
	t.Helper()
	for entry := range running.published {
		if entry.Block != nil && entry.Block.Height == height {
			return
		}
	}
}

func commitHeights(t *testing.T, node *testframes.NodeSide, from, to int64) {
	t.Helper()
	for height := from; height <= to; height++ {
		require.NoError(t, node.Commit(height, [][]abci.Event{{testframes.EscrowCreated(uint64(height), "100")}}))
	}
}

// Test flow:
// 1. Commit heights 1 to 3 through the real listener and read them with one reader, then stop it.
// 2. Commit heights 4 and 5 and start a second reader on the same store.
// 3. The second reader publishes exactly heights 4 and 5, and the store holds blocks 1 to 5 with their transactions.
func TestRestartResumesAtTheHeldHeightWithoutDuplicates(t *testing.T) {
	node := testframes.StartNode(t)
	heldStore := testframes.OpenStore(t, 100, 100)
	commitHeights(t, node, 1, 3)
	first := startReader(t, heldStore, ingest.UnixDialer(node.Path), newFakeClock())
	first.waitFor(t, 3)
	first.stop(t)

	commitHeights(t, node, 4, 5)
	second := startReader(t, heldStore, ingest.UnixDialer(node.Path), newFakeClock())
	var heights []int64
	for len(heights) < 2 {
		entry := <-second.published
		heights = append(heights, entry.Block.Height)
	}

	require.Equal(t, []int64{4, 5}, heights)
	entry, err := heldStore.Read(5)
	require.NoError(t, err)
	require.Equal(t, [][]byte{[]byte("tx-5-0")}, entry.Block.Txs)
	require.NotNil(t, entry.Commit)
}

// Test flow:
// 1. Read heights 1 and 2 with one reader and stop it; the node ring holds three blocks.
// 2. Commit heights 3 to 8, so heights 3 to 5 leave the ring, and start a second reader.
// 3. The store records a gap for heights 3 to 5 and then holds blocks 6 to 8.
// 4. A subscriber from height 2 receives block 2, a gap body 3-5 and then block 6.
func TestRestartAtADroppedHeightSurfacesAGapToSubscribers(t *testing.T) {
	node := testframes.StartNode(t)
	heldStore := testframes.OpenStore(t, 100, 100)
	commitHeights(t, node, 1, 2)
	first := startReader(t, heldStore, ingest.UnixDialer(node.Path), newFakeClock())
	first.waitFor(t, 2)
	first.stop(t)
	commitHeights(t, node, 3, 8)
	second := startReader(t, heldStore, ingest.UnixDialer(node.Path), newFakeClock())
	second.waitFor(t, 8)

	cursor, err := heldStore.Cursor()
	require.NoError(t, err)
	require.Equal(t, int64(8), cursor)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var events []*streamv1.StreamEvent
	hub := broker.New(heldStore)
	err = hub.Subscribe(ctx, &streamv1.SubscribeRequest{FromHeight: 2, Topics: []streamv1.Topic{streamv1.Topic_HEIGHTS}}, testframes.Each(func(event *streamv1.StreamEvent) error {
		events = append(events, event)
		if event.Height == 6 {
			cancel()
		}
		return nil
	}))
	require.ErrorIs(t, err, context.Canceled)
	require.Len(t, events, 3)
	require.Equal(t, int64(2), events[0].Height)
	require.Equal(t, int64(3), events[1].GetGap().FromHeight)
	require.Equal(t, int64(5), events[1].GetGap().ToHeight)
	require.Equal(t, int64(6), events[2].Height)
}

// Test flow:
// 1. Start a reader whose first dial fails.
// 2. The reader waits for the reconnect delay on the injected clock and does not dial again before the clock fires.
// 3. After the clock fires the second dial succeeds and the reader publishes a committed block.
func TestReconnectWaitsOnTheInjectedClock(t *testing.T) {
	node := testframes.StartNode(t)
	heldStore := testframes.OpenStore(t, 100, 100)
	commitHeights(t, node, 1, 1)
	clock := newFakeClock()
	dials := make(chan struct{}, 2)
	unix := ingest.UnixDialer(node.Path)
	dial := func(ctx context.Context) (net.Conn, error) {
		dials <- struct{}{}
		if len(dials) == 1 {
			return nil, errors.New("socket is not there yet")
		}
		return unix(ctx)
	}
	running := startReader(t, heldStore, dial, clock)

	require.Equal(t, ingest.DefaultReconnectDelay, <-clock.waits)
	require.Len(t, dials, 1)
	clock.fire <- time.Time{}
	running.waitFor(t, 1)
	require.Len(t, dials, 2)
}
