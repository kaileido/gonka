package event_listener

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"math/rand"
	"net/http"
	"sync"
	"testing"
	"time"

	"common/queryapi/docs"
	"decentralized-api/apiconfig"
	"decentralized-api/chainphase"
	"decentralized-api/internal/chainstream"
	"decentralized-api/internal/event_listener/chainevents"

	abci "github.com/cometbft/cometbft/abci/types"
	rpchttp "github.com/cometbft/cometbft/rpc/client/http"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	rpctypes "github.com/cometbft/cometbft/rpc/jsonrpc/types"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/require"
)

type sourceFixture struct {
	*blockSource
	node  *mockTmHTTPClient
	readd *fakeReadd
	clock *graceClock
	out   chan *chainevents.JSONRPCResponse
}

func newSourceFixture(t *testing.T) *sourceFixture {
	t.Helper()
	readd := startFakeReadd(t)
	clock := &graceClock{now: time.Unix(1_700_000_000, 0)}
	follower, err := chainstream.New(readd.url, clock)
	require.NoError(t, err)
	fixture := &sourceFixture{node: newMockTmHTTPClient(0), readd: readd, clock: clock, out: make(chan *chainevents.JSONRPCResponse, 100)}
	fixture.blockSource = newBlockSource(fixture.node, follower, clock)
	fixture.queue = fixture.out
	return fixture
}

func testHash(height int64) []byte { return []byte{0xb0, byte(height >> 8), byte(height)} }

func streamedBlock(height int64) docs.CommitEvent {
	return docs.CommitEvent{Height: height, BlockHash: testHash(height), Time: time.Unix(height, 0).UTC(), Written: []docs.Dep{}}
}

func (f *sourceFixture) stream(event docs.CommitEvent) {
	f.follower.Apply(event)
	f.fromStream(context.Background(), event)
}

func (f *sourceFixture) websocket(height int64) {
	f.fromNode(context.Background(), websocketBlock(height, hex.EncodeToString(testHash(height))))
}

func (f *sourceFixture) startAt(height int64) {
	f.websocket(height)
	f.stream(streamedBlock(height))
}

func (f *sourceFixture) takeHeights(t *testing.T) []int64 {
	t.Helper()
	heights := []int64{}
	for len(f.out) > 0 {
		block, err := parseNewBlockInfo(<-f.out)
		require.NoError(t, err)
		heights = append(heights, block.Height)
	}
	return heights
}

func heightRange(from, to int64) []int64 {
	heights := []int64{}
	for height := from; height <= to; height++ {
		heights = append(heights, height)
	}
	return heights
}

// Test flow:
//  1. Publish a block with BLS events and one without attributes on CometBFT's event bus and encode it as the websocket does.
//  2. Build the message of the same block from a stream event and its block results.
//  3. Expect equal block info, event types and event maps.
func TestStreamNewBlockEqualsWebsocketNewBlock(t *testing.T) {
	events := []abci.Event{
		{Type: blsKeyGenerationInitiatedEvent, Attributes: []abci.EventAttribute{{Key: "epoch_id", Value: `"7"`}, {Key: "mode", Value: "EndBlock"}}},
		{Type: blsKeyGenerationInitiatedEvent, Attributes: []abci.EventAttribute{{Key: "epoch_id", Value: `"8"`}}},
		{Type: "empty"},
	}
	header := cmttypes.Header{ChainID: "gonka-test", Height: 42, Time: time.Date(2026, 1, 2, 3, 4, 5, 60_700, time.UTC)}
	hash := []byte{0xab, 0xcd, 0x01}

	bus := cmttypes.NewEventBus()
	require.NoError(t, bus.Start())
	t.Cleanup(func() { _ = bus.Stop() })
	subscription, err := bus.Subscribe(t.Context(), "test", cmttypes.EventQueryNewBlock)
	require.NoError(t, err)
	require.NoError(t, bus.PublishEventNewBlock(cmttypes.EventDataNewBlock{
		Block: &cmttypes.Block{Header: header}, BlockID: cmttypes.BlockID{Hash: hash}, ResultFinalizeBlock: abci.ResponseFinalizeBlock{Events: events},
	}))
	published := <-subscription.Out()
	encoded, err := json.Marshal(rpctypes.NewRPCSuccessResponse(rpctypes.JSONRPCStringID("1"), &coretypes.ResultEvent{
		Query: cmttypes.EventQueryNewBlock.String(), Data: published.Data(), Events: published.Events(),
	}))
	require.NoError(t, err)
	var fromWebsocket chainevents.JSONRPCResponse
	require.NoError(t, json.Unmarshal(encoded, &fromWebsocket))

	fromStream := newBlockMessage(docs.CommitEvent{Height: header.Height, BlockHash: hash, Time: header.Time}, header.ChainID, events)

	wantInfo, err := parseNewBlockInfo(&fromWebsocket)
	require.NoError(t, err)
	gotInfo, err := parseNewBlockInfo(fromStream)
	require.NoError(t, err)
	require.Equal(t, wantInfo, gotInfo)
	require.Equal(t, "ABCD01", gotInfo.Hash)
	require.Equal(t, fromWebsocket.Result.Data.Type, fromStream.Result.Data.Type)
	require.Equal(t, fromWebsocket.Result.Query, fromStream.Result.Query)
	require.Equal(t, fromWebsocket.Result.Events, fromStream.Result.Events)
}

// Test flow:
//  1. Deliver blocks 1 to 50 from both feeds, interleaved at random from 20 fixed seeds.
//  2. Deliver them again from two goroutines.
//  3. Expect 1 to 50 once and in order each time.
func TestEachHeightAdmittedOnce(t *testing.T) {
	const last = 50
	for seed := int64(0); seed < 20; seed++ {
		random := rand.New(rand.NewSource(seed))
		fixture := newSourceFixture(t)
		for streamed, announced := int64(0), int64(0); streamed < last || announced < last; {
			if announced == last || (streamed < last && random.Intn(2) == 0) {
				streamed++
				fixture.stream(streamedBlock(streamed))
			} else {
				announced++
				fixture.websocket(announced)
			}
		}
		require.Equal(t, heightRange(1, last), fixture.takeHeights(t), "seed %d", seed)
	}

	fixture := newSourceFixture(t)
	var feeds sync.WaitGroup
	for _, deliver := range []func(int64){fixture.websocket, func(height int64) { fixture.stream(streamedBlock(height)) }} {
		feeds.Go(func() {
			for height := int64(1); height <= last; height++ {
				deliver(height)
			}
		})
	}
	feeds.Wait()
	require.Equal(t, heightRange(1, last), fixture.takeHeights(t))
}

// Test flow:
//  1. After block 6 came from both feeds, only the websocket brings 7: expect nothing in the queue until the 1 second timer fires, then 7.
//  2. The websocket brings 8: expect it at once, without a timer.
//  3. The stream brings 7 and 8 within 1 second of the websocket and then 9: expect 9 from the stream, and the next websocket block to wait again.
func TestWebsocketTakesOverAfterGrace(t *testing.T) {
	fixture := newSourceFixture(t)
	fixture.startAt(6)
	require.Equal(t, []int64{6}, fixture.takeHeights(t))

	fixture.clock.manual = make(chan chan time.Time, 1)
	deliver := func(height int64) chan struct{} {
		delivered := make(chan struct{})
		go func() {
			defer close(delivered)
			fixture.websocket(height)
		}()
		return delivered
	}
	delivered := deliver(7)
	var timer chan time.Time
	select {
	case timer = <-fixture.clock.manual:
	case <-delivered:
		t.Fatal("websocket block 7 did not wait for the stream")
	}
	require.Empty(t, fixture.out)
	timer <- time.Time{}
	<-delivered
	require.Equal(t, []int64{7}, fixture.takeHeights(t))

	select {
	case <-deliver(8):
	case <-fixture.clock.manual:
		t.Fatal("websocket block 8 waited for the stream")
	}
	require.Equal(t, []int64{8}, fixture.takeHeights(t))

	for height := int64(7); height <= 9; height++ {
		fixture.stream(streamedBlock(height))
	}
	require.Equal(t, []int64{9}, fixture.takeHeights(t))
	fixture.clock.manual = nil
	fixture.websocket(10)
	require.Equal(t, 1, fixture.clock.waited())
}

// Test flow:
//  1. Every stream copy comes 1.9 seconds after the websocket copy.
//  2. Expect only the first block to wait for the stream, and every block once.
func TestSlowStreamDelaysOneBlock(t *testing.T) {
	fixture := newSourceFixture(t)
	fixture.startAt(1)
	for height := int64(2); height <= 10; height++ {
		sent := fixture.clock.Now()
		fixture.websocket(height)
		fixture.clock.advance(sent.Add(1900 * time.Millisecond).Sub(fixture.clock.Now()))
		fixture.stream(streamedBlock(height))
	}
	require.Equal(t, 1, fixture.clock.waited())
	require.Equal(t, heightRange(1, 10), fixture.takeHeights(t))
}

// Test flow:
//  1. The websocket brings 4 and 8 and loses 5 to 7, the stream brings 4 to 8.
//  2. Expect 4 to 8 in the queue.
func TestStreamFillsWebsocketLoss(t *testing.T) {
	fixture := newSourceFixture(t)
	fixture.startAt(4)
	for height := int64(5); height <= 8; height++ {
		fixture.stream(streamedBlock(height))
	}
	fixture.websocket(8)
	require.Equal(t, heightRange(4, 8), fixture.takeHeights(t))
}

// Test flow:
//  1. After block 4 the websocket loses 5 and 6 and brings 7 first; while it waits, the stream brings 5 to 7.
//  2. Expect 4 to 7 once and in order.
func TestLateStreamFillsWebsocketLoss(t *testing.T) {
	fixture := newSourceFixture(t)
	fixture.startAt(4)
	fixture.clock.manual = make(chan chan time.Time, 1)
	delivered := make(chan struct{})
	go func() {
		defer close(delivered)
		fixture.websocket(7)
	}()
	select {
	case <-fixture.clock.manual:
	case <-delivered:
		t.Fatal("websocket block 7 did not wait for the stream")
	}
	for height := int64(5); height <= 7; height++ {
		fixture.stream(streamedBlock(height))
	}
	<-delivered
	require.Equal(t, heightRange(4, 7), fixture.takeHeights(t))
}

// Test flow:
//  1. After block 4 the stream reports a gap up to 6 and then brings 7, before the websocket brings 5, 6 and 7.
//  2. Expect 4 to 7 once and in order, without a wait.
func TestStreamGapLeavesHeightsToWebsocket(t *testing.T) {
	fixture := newSourceFixture(t)
	fixture.startAt(4)
	fixture.stream(docs.CommitEvent{Height: 6, Resync: true})
	fixture.stream(streamedBlock(7))
	for height := int64(5); height <= 7; height++ {
		fixture.websocket(height)
	}
	require.Equal(t, heightRange(4, 7), fixture.takeHeights(t))
	require.Zero(t, fixture.clock.waited())
}

// Test flow:
//  1. The websocket stops after block 1 and the stream has a gap at 3: expect 1 and 2, and nothing from 4 while the websocket was heard within the quiet limit.
//  2. Pass the limit: expect 5 to 7 from the stream.
//  3. The websocket returns with 6 and then brings 8: expect only 8.
//  4. The websocket is silent past the limit again and the stream brings 8 and 9: expect only 9.
func TestStreamGoesOnAfterGapWithoutWebsocket(t *testing.T) {
	fixture := newSourceFixture(t)
	fixture.startAt(1)
	fixture.stream(streamedBlock(2))
	fixture.stream(docs.CommitEvent{Height: 3, Resync: true})
	fixture.clock.advance(chainstream.QuietLimit)
	fixture.stream(streamedBlock(4))
	require.Equal(t, []int64{1, 2}, fixture.takeHeights(t))

	fixture.clock.advance(time.Second)
	for height := int64(5); height <= 7; height++ {
		fixture.stream(streamedBlock(height))
	}
	require.Equal(t, heightRange(5, 7), fixture.takeHeights(t))

	fixture.websocket(6)
	fixture.websocket(8)
	require.Equal(t, []int64{8}, fixture.takeHeights(t))

	fixture.clock.advance(chainstream.QuietLimit + time.Second)
	fixture.stream(streamedBlock(8))
	fixture.stream(streamedBlock(9))
	require.Equal(t, []int64{9}, fixture.takeHeights(t))
}

// Test flow:
//  1. After block 4 came first from the stream and then from the websocket, the stream brings 5.
//  2. The websocket brings 6 before the stream: expect it to wait for the stream.
func TestStreamAheadMakesWebsocketWait(t *testing.T) {
	fixture := newSourceFixture(t)
	fixture.stream(streamedBlock(4))
	fixture.websocket(4)
	fixture.stream(streamedBlock(5))
	require.Zero(t, fixture.clock.waited())
	fixture.websocket(6)
	require.Equal(t, 1, fixture.clock.waited())
	require.Equal(t, heightRange(4, 6), fixture.takeHeights(t))
}

// Test flow:
//  1. The stream follows a chain with other hashes and is far ahead of the node.
//  2. Expect only the websocket's blocks, and block results from the node.
//  3. Both feeds bring one height with two hashes: expect readd to stay off for later blocks.
func TestHashMismatchDisablesStream(t *testing.T) {
	fixture := newSourceFixture(t)
	fixture.stream(streamedBlock(900))
	fixture.websocket(5)
	fixture.stream(streamedBlock(901))
	fixture.websocket(6)
	require.Equal(t, []int64{5, 6}, fixture.takeHeights(t))
	height := int64(6)
	_, err := fixture.BlockResults(t.Context(), &height)
	require.NoError(t, err)
	require.Zero(t, fixture.readd.takeAsked())
	require.Equal(t, []int64{6}, fixture.node.calls)

	split := newSourceFixture(t)
	split.startAt(5)
	other := streamedBlock(6)
	other.BlockHash = []byte{1}
	split.stream(other)
	split.websocket(6)
	split.stream(streamedBlock(7))
	split.websocket(7)
	require.Equal(t, []int64{5, 6, 7}, split.takeHeights(t))
	require.False(t, split.follower.Covers(7))
}

// Test flow:
//  1. Walk blocks 5 to 8; readd answers 502 for 5, another height for 6, correctly for 7, and has not streamed 8.
//  2. Expect the node to be asked for 5, 6 and 8, readd for 5, 6 and 7, and every block to be processed.
func TestBlockResultsFallBackToNode(t *testing.T) {
	fixture := newSourceFixture(t)
	fixture.websocket(7)
	fixture.follower.Apply(streamedBlock(7))
	observer := NewBlockObserverWithClient(&apiconfig.ConfigManager{}, fixture.blockSource)
	t.Cleanup(observer.Queue.Close)

	fixture.readd.answerWith(http.StatusBadGateway, 0)
	require.True(t, observer.processBlock(t.Context(), 5))
	fixture.readd.answerWith(http.StatusOK, 1)
	require.True(t, observer.processBlock(t.Context(), 6))
	fixture.readd.answerWith(http.StatusOK, 0)
	require.True(t, observer.processBlock(t.Context(), 7))
	require.True(t, observer.processBlock(t.Context(), 8))
	require.Equal(t, []int64{5, 6, 8}, fixture.node.calls)
	require.Equal(t, 3, fixture.readd.takeAsked())
}

// Test flow:
//  1. Build the listener with a nil follower: expect no block source and the node's own client in the observer.
//  2. Build it with readd and process one block from both feeds.
//  3. Process 20 blocks that write no key of the cached queries, then 20 that write the epoch group data, with the stream first and one status request of the timer loop per block.
//  4. Expect three node requests per quiet block, four per block of the second kind, and one readd request per block.
func TestRequestsPerBlockWithReadd(t *testing.T) {
	node := startCountedNode(t)
	off := listenerFor(t, node, recorderFor(t, node), WithFollower(nil))
	require.Nil(t, off.blocks)
	require.IsType(t, &rpchttp.HTTP{}, off.blockObserver.tmClient)

	readd := startFakeReadd(t)
	follower, err := chainstream.New(readd.url, docs.SystemClock{})
	require.NoError(t, err)
	recorder := recorderFor(t, node)
	recorder.UseFollower(follower)
	listener := listenerFor(t, node, recorder, WithFollower(follower))
	queue := make(chan *chainevents.JSONRPCResponse, 1)
	listener.blocks.queue = queue
	stream := func(event docs.CommitEvent) {
		follower.Apply(event)
		listener.blocks.fromStream(t.Context(), event)
	}
	websocket := func(height int64) {
		listener.blocks.fromNode(t.Context(), websocketBlock(height, hex.EncodeToString(testHash(height))))
	}

	node.commit(warmHeight)
	websocket(warmHeight)
	stream(streamedBlock(warmHeight))
	consumeBlock(t, listener, <-queue, warmHeight)
	node.takeAsked()
	readd.takeAsked()

	run := func(from int64, written []docs.Dep, want []string) {
		for height := from; height < from+quietBlocks; height++ {
			node.commit(height)
			event := streamedBlock(height)
			event.Written = written
			stream(event)
			websocket(height)
			consumeBlock(t, listener, <-queue, height)
			askStatus(t, node)
			require.Equal(t, want, node.takeAsked(), "height %d", height)
			require.Equal(t, 1, readd.takeAsked(), "height %d", height)
			require.Empty(t, queue)
		}
	}
	run(warmHeight+1, []docs.Dep{}, []string{"status", "header", "status"})
	groupData := []docs.Dep{{Store: types.StoreKey, Prefix: types.EpochGroupDataPrefix.Bytes()}}
	run(warmHeight+1+quietBlocks, groupData, []string{"status", "header", "EpochGroupData", "status"})
}

// Test flow:
//  1. Start the listener over a websocket and a readd stream on loopback, with a node that is catching up; both bring block 10, then only the stream brings 11.
//  2. Expect the listener to process 10 and 11.
//  3. Cancel the listener: expect Start to return after the follower ended.
func TestStartFollowsStreamAndStops(t *testing.T) {
	node := startCountedNode(t)
	node.commit(warmHeight)
	node.catchingUp = true
	readd := startFakeReadd(t)
	follower, err := chainstream.New(readd.url, docs.SystemClock{})
	require.NoError(t, err)
	recorder := recorderFor(t, node)
	recorder.UseFollower(follower)
	processed := make(chan int64, 10)
	listener := listenerFor(t, node, recorder, WithFollower(follower), WithOnNewBlockHeader(func(block chainphase.BlockInfo) { processed <- block.Height }))
	listener.updateNodeSyncStatus(false)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		listener.Start(ctx)
	}()
	frame := func(height string) string {
		return `{"height":"` + height + `","block_hash":"qg==","time":"2026-01-02T03:04:05Z","height_body":{"written_units":[]}}`
	}
	node.websocket <- websocketBlock(10, "AA")
	require.Equal(t, int64(10), <-processed)
	readd.frames <- frame("10")
	readd.frames <- frame("11")
	require.Equal(t, int64(11), <-processed)

	cancel()
	node.websocket <- websocketBlock(12, "AA")
	<-stopped
}
