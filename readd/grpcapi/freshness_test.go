package grpcapi_test

import (
	"context"
	"errors"
	"testing"

	"github.com/cockroachdb/pebble/vfs"
	"github.com/cosmos/cosmos-sdk/x/feegrant"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"

	"github.com/productscience/inference/stream/streamv1"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"readd/index"
	"readd/internal/testmonitor"
	"readd/store"
)

// Test flow:
// 1. Serve both indexes complete at height 10 with a limit of 3 and a node at height 13.
// 2. Move the node to 14, commit block 11, fail the node reads, then move the node past the limit and fail again.
// 3. Expect both queries to answer within the limit, Unavailable naming both heights beyond it for any requested height, answers again after the catch-up and the last read height kept while reads fail.
func TestIndexQueriesAreUnavailableBeyondTheLagLimit(t *testing.T) {
	held, err := store.Open("db", store.Options{FS: vfs.NewMem(), Indexes: []index.Definition{index.Feegrant, index.EpochSummaries}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, held.Close()) })
	for _, definition := range []index.Definition{index.Feegrant, index.EpochSummaries} {
		require.NoError(t, held.ResetIndex(definition))
		require.NoError(t, held.CompleteIndex(definition, 10, store.DialectCollections))
	}
	node := testmonitor.Start(t, held, 3, 13, nil)
	connection := serveQueries(t, held, node.Monitor)
	grants := feegrant.NewQueryClient(connection)
	summaries := inferencetypes.NewQueryClient(connection)
	address, err := index.Addresses.BytesToString(make([]byte, 20))
	require.NoError(t, err)
	granter := &feegrant.QueryAllowancesByGranterRequest{Granter: address}
	epoch := &inferencetypes.QueryEpochPerformanceSummaryByEpochRequest{EpochIndex: 1}
	query := func(ctx context.Context, options ...grpc.CallOption) []error {
		_, grantsErr := grants.AllowancesByGranter(ctx, granter, options...)
		_, summariesErr := summaries.EpochPerformanceSummary(ctx, epoch, options...)
		return []error{grantsErr, summariesErr}
	}
	requireServed := func(height string) {
		t.Helper()
		var header metadata.MD
		for _, err := range query(t.Context(), grpc.Header(&header)) {
			require.NoError(t, err)
			require.Equal(t, []string{height}, header.Get("x-cosmos-block-height"))
		}
	}
	requireUnavailable := func(ctx context.Context, parts ...string) {
		t.Helper()
		for _, err := range query(ctx) {
			require.Equal(t, codes.Unavailable, status.Code(err), "%v", err)
			for _, part := range parts {
				require.ErrorContains(t, err, part)
			}
		}
	}

	requireServed("10")

	node.Read(14, nil)
	requireUnavailable(t.Context(), "index at height 10", "4 heights behind node height 14", "the limit is 3")
	requireUnavailable(metadata.AppendToOutgoingContext(t.Context(), "x-cosmos-block-height", "9"), "node height 14")

	require.NoError(t, held.WriteBlock(&streamv1.BlockFrame{Height: 11}, &streamv1.CommitFrame{Height: 11}))
	requireServed("11")

	node.Read(0, errors.New("node is down"))
	requireServed("11")
	node.Read(20, nil)
	node.Read(0, errors.New("node is down"))
	requireUnavailable(t.Context(), "node height 20")
	node.Read(0, nil)
	requireUnavailable(t.Context(), "node height 20")
}

// Test flow:
// 1. Serve a complete index while every node read fails from the start.
// 2. Query it, then let one read succeed and query again.
// 3. Expect Unavailable saying the node height is not known, then the answer.
func TestIndexQueriesAreUnavailableUntilTheNodeHeightIsRead(t *testing.T) {
	held, err := store.Open("db", store.Options{FS: vfs.NewMem(), Indexes: []index.Definition{index.EpochSummaries}})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, held.Close()) })
	require.NoError(t, held.ResetIndex(index.EpochSummaries))
	require.NoError(t, held.CompleteIndex(index.EpochSummaries, 10, store.DialectCollections))
	node := testmonitor.Start(t, held, 3, 0, errors.New("node is down"))
	client := inferencetypes.NewQueryClient(serveQueries(t, held, node.Monitor))
	request := &inferencetypes.QueryEpochPerformanceSummaryByEpochRequest{EpochIndex: 1}

	_, err = client.EpochPerformanceSummary(t.Context(), request)
	require.Equal(t, codes.Unavailable, status.Code(err), "%v", err)
	require.ErrorContains(t, err, "node height is not known")

	node.Read(10, nil)
	_, err = client.EpochPerformanceSummary(t.Context(), request)
	require.NoError(t, err)
}
