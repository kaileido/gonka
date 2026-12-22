package e2e_test

import (
	"context"
	"net"
	"testing"

	"github.com/cockroachdb/pebble/vfs"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/x/feegrant"

	"readd/broker"
	"readd/freshness"
	"readd/grpcapi"
	"readd/index"
	"readd/internal/nodefixtures"
	"readd/internal/testframes"
	"readd/internal/testmonitor"
	"readd/store"
)

func feegrantClient(t *testing.T, heldStore *store.Store) feegrant.QueryClient {
	t.Helper()
	listener := bufconn.Listen(bufferBytes)
	server := grpcapi.NewServer(&grpcapi.Service{Broker: broker.New(heldStore)})
	feegrant.RegisterQueryServer(server, &grpcapi.FeegrantQuery{Store: heldStore, Freshness: testmonitor.Start(t, heldStore, freshness.DefaultMaxLag, 1, nil).Monitor})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	connection, err := grpc.NewClient("passthrough:///bufnet", grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.ForceCodecV2(grpcapi.Codec())))
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	return feegrant.NewQueryClient(connection)
}

// Test flow:
// 1. readd holds an empty feegrant index at height 0 and reads from the real node side.
// 2. The node commits a height that writes a sampled grant, then a height that deletes it; the gRPC answer for its granter follows.
// 3. The reader stops while the ring drops heights, and after it resumes the query is Unavailable.
func TestQueryFollowsFramesOfTheRealStreamServer(t *testing.T) {
	node := testframes.StartNode(t)
	heldStore, err := store.Open("db", store.Options{FS: vfs.NewMem(), Indexes: []index.Definition{index.Feegrant}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, heldStore.Close()) })
	require.NoError(t, heldStore.ResetIndex(index.Feegrant))
	require.NoError(t, heldStore.CompleteIndex(index.Feegrant, 0, store.DialectCollections))
	client := feegrantClient(t, heldStore)

	sample := nodefixtures.Feegrants(t)[0]
	var grant feegrant.Grant
	require.NoError(t, grant.Unmarshal(sample.Value))
	request := &feegrant.QueryAllowancesByGranterRequest{Granter: grant.Granter}

	running := startReader(t, node, heldStore, broker.New(heldStore))
	require.NoError(t, node.Commit(1, nil, &storetypes.StoreKVPair{StoreKey: sample.Store, Key: sample.Key, Value: sample.Value}))
	running.waitFor(1)
	response, err := client.AllowancesByGranter(t.Context(), request)
	require.NoError(t, err)
	require.Len(t, response.Allowances, 1)

	require.NoError(t, node.Commit(2, nil, &storetypes.StoreKVPair{StoreKey: sample.Store, Key: sample.Key, Delete: true}))
	running.waitFor(2)
	response, err = client.AllowancesByGranter(t.Context(), request)
	require.NoError(t, err)
	require.Empty(t, response.Allowances)

	running.stop()
	require.ErrorIs(t, <-running.done, context.Canceled)
	commit(t, node, 3, lastHeight)
	resumed := startReader(t, node, heldStore, broker.New(heldStore))
	resumed.waitFor(lastHeight)
	_, err = client.AllowancesByGranter(t.Context(), request)
	require.Equal(t, codes.Unavailable, status.Code(err))
}
