package e2e_test

import (
	"context"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	"github.com/productscience/inference/stream/streamv1"

	"readd/broker"
	"readd/grpcapi"
	"readd/ingest"
	"readd/internal/testframes"
	"readd/sse"
	"readd/store"
)

const (
	bufferBytes    = 1 << 20
	firstRead      = 2
	lastHeight     = 8
	gapFirstHeight = 3
	gapLastHeight  = 5
	subscribeFrom  = 2
	publishedSlots = 64
	expectedBlocks = 4
)

type neverClock struct{}

func (neverClock) After(time.Duration) <-chan time.Time { return nil }

type reader struct {
	stop      context.CancelFunc
	done      chan error
	published chan int64
}

func startReader(t *testing.T, node *testframes.NodeSide, heldStore *store.Store, hub *broker.Broker) *reader {
	t.Helper()
	ctx, cancel := context.WithCancel(t.Context())
	running := &reader{stop: cancel, done: make(chan error, 1), published: make(chan int64, publishedSlots)}
	source := &ingest.Reader{Store: heldStore, Dial: ingest.UnixDialer(node.Path), Clock: neverClock{}, ReconnectDelay: ingest.DefaultReconnectDelay, Logger: slog.New(slog.DiscardHandler), Publish: func(entry store.Entry) {
		hub.Publish(entry)
		if entry.Block != nil {
			running.published <- entry.Block.Height
		}
	}}
	go func() { running.done <- source.Run(ctx) }()
	return running
}

func (running *reader) waitFor(height int64) {
	for published := range running.published {
		if published == height {
			return
		}
	}
}

func commit(t *testing.T, node *testframes.NodeSide, from, to int64) {
	t.Helper()
	for height := from; height <= to; height++ {
		require.NoError(t, node.Commit(height, [][]abci.Event{{testframes.EscrowCreated(uint64(height), "100")}}))
	}
}

type sseWriter struct {
	*httptest.ResponseRecorder
	cancel context.CancelFunc
}

func (writer *sseWriter) Write(data []byte) (int, error) {
	written, err := writer.ResponseRecorder.Write(data)
	if strings.Contains(writer.Body.String(), "id: 8\n") {
		writer.cancel()
	}
	return written, err
}

// Test flow:
// 1. The real node side (listener, ring, socket server) commits heights 1 and 2, and readd reads them; then readd stops.
// 2. The node commits heights 3 to 8, so the ring of three blocks drops heights 3 to 5, and a restarted readd resumes and reads on.
// 3. A gRPC subscriber from height 2 with HEIGHTS and EVENTS receives height 2, a gap body for heights 3 to 5, and heights 6 to 8, each with its escrow event.
// 4. An SSE subscriber with the same request receives the same ids, the gap included.
func TestSubscribersSeeBlocksEventsAndGapsFromTheRealStreamServer(t *testing.T) {
	node := testframes.StartNode(t)
	heldStore := testframes.OpenStore(t, 100, 100)
	hub := broker.New(heldStore)
	commit(t, node, 1, firstRead)
	first := startReader(t, node, heldStore, hub)
	first.waitFor(firstRead)
	first.stop()
	require.ErrorIs(t, <-first.done, context.Canceled)
	commit(t, node, firstRead+1, lastHeight)
	second := startReader(t, node, heldStore, hub)
	second.waitFor(lastHeight)
	t.Cleanup(second.stop)

	listener := bufconn.Listen(bufferBytes)
	server := grpcapi.NewServer(&grpcapi.Service{Broker: hub})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	connection, err := grpc.NewClient("passthrough:///readd", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.ForceCodecV2(grpcapi.Codec())),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream, err := streamv1.NewStreamClient(connection).Subscribe(ctx, &streamv1.SubscribeRequest{FromHeight: subscribeFrom, Topics: []streamv1.Topic{streamv1.Topic_HEIGHTS, streamv1.Topic_EVENTS}})
	require.NoError(t, err)

	var heights, eventHeights []int64
	var gap *streamv1.GapBody
	for len(eventHeights) < expectedBlocks {
		event, err := stream.Recv()
		require.NoError(t, err)
		switch {
		case event.GetGap() != nil:
			gap = event.GetGap()
		case event.GetHeightBody() != nil:
			heights = append(heights, event.Height)
		case event.GetEvent() != nil:
			require.Equal(t, "devshard_escrow_created", event.GetEvent().Type)
			eventHeights = append(eventHeights, event.Height)
		}
	}
	require.Equal(t, []int64{2, 6, 7, 8}, heights)
	require.Equal(t, []int64{2, 6, 7, 8}, eventHeights)
	require.Equal(t, int64(gapFirstHeight), gap.FromHeight)
	require.Equal(t, int64(gapLastHeight), gap.ToHeight)

	sseContext, sseCancel := context.WithCancel(t.Context())
	defer sseCancel()
	writer := &sseWriter{ResponseRecorder: httptest.NewRecorder(), cancel: sseCancel}
	request := httptest.NewRequestWithContext(sseContext, http.MethodGet, sse.Path+"?from=2&topics=heights,events", nil)
	(&sse.Handler{Broker: hub}).ServeHTTP(writer, request)
	body := writer.Body.String()
	require.Contains(t, body, "id: 5\nevent: stream\ndata: {\"height\":\"3\"")
	require.Contains(t, body, `"gap":{"from_height":"3","to_height":"5"`)
	require.Contains(t, body, `"type":"devshard_escrow_created"`)
}
