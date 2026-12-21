package grpcapi_test

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/productscience/inference/stream/streamv1"

	"readd/broker"
	"readd/grpcapi"
	"readd/internal/testframes"
	"readd/store"
)

const bufferBytes = 1 << 20

func subscribeCode(t *testing.T, hub *broker.Broker, request *streamv1.SubscribeRequest) codes.Code {
	t.Helper()
	listener := bufconn.Listen(bufferBytes)
	server := grpcapi.NewServer(&grpcapi.Service{Broker: hub})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	connection, err := grpc.NewClient("passthrough:///readd", grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.ForceCodecV2(grpcapi.Codec())),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }))
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	stream, err := streamv1.NewStreamClient(connection).Subscribe(t.Context(), request)
	require.NoError(t, err)
	_, err = stream.Recv()
	return status.Code(err)
}

func holdHeights(t *testing.T, changesetRetention, to int64) *broker.Broker {
	t.Helper()
	heldStore := testframes.OpenStore(t, 100, changesetRetention)
	hub := broker.New(heldStore)
	for height := int64(1); height <= to; height++ {
		block, commit := testframes.Block(height, nil)
		require.NoError(t, heldStore.WriteBlock(block, commit))
		hub.Publish(store.Entry{Block: block, Commit: commit})
	}
	return hub
}

// Test flow:
// 1. Hold ten heights with changesets for the last two only.
// 2. A HEIGHTS request from height 3, whose changeset is pruned, is OutOfRange; a negative from_height is InvalidArgument.
// 3. With MaxSubscribers subscriptions running, one more is ResourceExhausted.
func TestSubscribeRefusalsMapToTheirStatusCodes(t *testing.T) {
	hub := holdHeights(t, 2, 10)
	heights := []streamv1.Topic{streamv1.Topic_HEIGHTS}

	require.Equal(t, codes.OutOfRange, subscribeCode(t, hub, &streamv1.SubscribeRequest{FromHeight: 3, Topics: heights}))
	require.Equal(t, codes.InvalidArgument, subscribeCode(t, hub, &streamv1.SubscribeRequest{FromHeight: -5, Topics: heights}))

	testframes.HoldSubscribers(t, hub, 9)
	require.Equal(t, codes.ResourceExhausted, subscribeCode(t, hub, &streamv1.SubscribeRequest{FromHeight: 9, Topics: heights}))
}
