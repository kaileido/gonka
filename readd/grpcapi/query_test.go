package grpcapi_test

import (
	"bytes"
	"context"
	"net"
	"slices"
	"testing"

	"github.com/cockroachdb/pebble/vfs"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/cosmos/cosmos-sdk/x/feegrant"

	"github.com/productscience/inference/stream/streamv1"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"readd/broker"
	"readd/freshness"
	"readd/grpcapi"
	"readd/index"
	"readd/internal/nodefixtures"
	"readd/internal/testmonitor"
	"readd/store"
)

func serveQueries(t *testing.T, held *store.Store, monitor *freshness.Monitor) *grpc.ClientConn {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpcapi.NewServer(&grpcapi.Service{Broker: broker.New(held)})
	feegrant.RegisterQueryServer(server, &grpcapi.FeegrantQuery{Store: held, Freshness: monitor})
	inferencetypes.RegisterQueryServer(server, &grpcapi.InferenceQuery{Store: held, Freshness: monitor})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	connection, err := grpc.NewClient("passthrough:///bufnet", grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithDefaultCallOptions(grpc.ForceCodecV2(grpcapi.Codec())))
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	return connection
}

// Test flow:
// 1. Serve a store whose feegrant index is not ready, then complete it at height 10 with one sampled grant.
// 2. Call AllowancesByGranter over gRPC with no height, the marker height, another height and a bad address.
// 3. Expect Unavailable before, the grant and the height header after, OutOfRange naming the marker, the node's Unknown for the address and Unimplemented for another method.
func TestAllowancesByGranterOverGRPC(t *testing.T) {
	held, err := store.Open("db", store.Options{FS: vfs.NewMem(), Indexes: []index.Definition{index.Feegrant}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, held.Close()) })
	client := feegrant.NewQueryClient(serveQueries(t, held, testmonitor.Start(t, held, freshness.DefaultMaxLag, 10, nil).Monitor))
	sample := nodefixtures.Feegrants(t)[0]
	var grant feegrant.Grant
	require.NoError(t, grant.Unmarshal(sample.Value))
	request := &feegrant.QueryAllowancesByGranterRequest{Granter: grant.Granter}

	_, err = client.AllowancesByGranter(t.Context(), request)
	require.Equal(t, codes.Unavailable, status.Code(err))

	ops, err := index.Feegrant.Apply(&streamv1.CommitFrame{Writes: []*streamv1.StoreWrite{sample}})
	require.NoError(t, err)
	require.NoError(t, held.ResetIndex(index.Feegrant))
	require.NoError(t, held.SeedIndex(ops))
	require.NoError(t, held.CompleteIndex(index.Feegrant, 10, store.DialectCollections))

	at := func(height string) context.Context {
		return metadata.AppendToOutgoingContext(t.Context(), "x-cosmos-block-height", height)
	}
	for _, ctx := range []context.Context{t.Context(), at("10"), at("0")} {
		var header metadata.MD
		response, err := client.AllowancesByGranter(ctx, request, grpc.Header(&header))
		require.NoError(t, err)
		require.Len(t, response.Allowances, 1)
		require.EqualValues(t, 1, response.Pagination.Total)
		require.Equal(t, []string{"10"}, header.Get("x-cosmos-block-height"))
	}
	_, err = client.AllowancesByGranter(at("9"), request)
	require.Equal(t, codes.OutOfRange, status.Code(err))
	require.ErrorContains(t, err, "at 10")
	_, err = client.AllowancesByGranter(t.Context(), &feegrant.QueryAllowancesByGranterRequest{Granter: "cosmos1qqqsyqcyq5rqwzqfpg9scrgwpugpzysnrk363e"})
	require.Equal(t, codes.Unknown, status.Code(err))
	_, err = client.Allowances(t.Context(), &feegrant.QueryAllowancesRequest{Grantee: grant.Grantee})
	require.Equal(t, codes.Unimplemented, status.Code(err))
	_, err = client.Allowance(t.Context(), &feegrant.QueryAllowanceRequest{Granter: grant.Granter, Grantee: grant.Grantee})
	require.Equal(t, codes.Unimplemented, status.Code(err))
}

// Test flow:
// 1. Index the sampled epoch performance summaries of two epochs, then overwrite one and delete another.
// 2. Ask for each epoch and for one with no summaries.
// 3. Expect the marshalled bytes of what the node answers: the values of that epoch in the node's key order.
func TestEpochPerformanceSummaryOverGRPC(t *testing.T) {
	held, err := store.Open("db", store.Options{FS: vfs.NewMem(), Indexes: []index.Definition{index.EpochSummaries}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, held.Close()) })
	require.NoError(t, held.ResetIndex(index.EpochSummaries))
	require.NoError(t, held.CompleteIndex(index.EpochSummaries, 10, store.DialectCollections))
	client := inferencetypes.NewQueryClient(serveQueries(t, held, testmonitor.Start(t, held, freshness.DefaultMaxLag, 10, nil).Monitor))
	sample := nodefixtures.EpochSummaries(t)

	var changed inferencetypes.EpochPerformanceSummary
	require.NoError(t, changed.Unmarshal(sample[5].Value))
	changed.MissedRequests += 7
	value, err := changed.Marshal()
	require.NoError(t, err)
	overwrite := &streamv1.StoreWrite{Store: sample[5].Store, Key: sample[5].Key, Value: value}
	remove := &streamv1.StoreWrite{Store: sample[1].Store, Key: sample[1].Key, Delete: true}
	writes := append(slices.Clone(sample), overwrite, remove)
	require.NoError(t, held.WriteBlock(&streamv1.BlockFrame{Height: 11}, &streamv1.CommitFrame{Height: 11, Writes: writes}))

	kept := slices.Clone(sample)
	kept[5] = overwrite
	kept = slices.Delete(kept, 1, 2)
	slices.SortFunc(kept, func(a, b *streamv1.StoreWrite) int { return bytes.Compare(a.Key, b.Key) })
	for _, epoch := range []uint64{494, 495, 496} {
		want := &inferencetypes.QueryEpochPerformanceSummaryByEpochResponse{}
		for _, write := range kept {
			var summary inferencetypes.EpochPerformanceSummary
			require.NoError(t, summary.Unmarshal(write.Value))
			if summary.EpochIndex == epoch {
				want.EpochPerformanceSummary = append(want.EpochPerformanceSummary, summary)
			}
		}

		got, err := client.EpochPerformanceSummary(t.Context(), &inferencetypes.QueryEpochPerformanceSummaryByEpochRequest{EpochIndex: epoch})

		require.NoError(t, err)
		wantBytes, err := want.Marshal()
		require.NoError(t, err)
		gotBytes, err := got.Marshal()
		require.NoError(t, err)
		require.Equal(t, wantBytes, gotBytes, "epoch %d", epoch)
	}
	_, err = client.EpochPerformanceSummaryAll(t.Context(), &inferencetypes.QueryAllEpochPerformanceSummaryRequest{})
	require.Equal(t, codes.Unimplemented, status.Code(err))
}
