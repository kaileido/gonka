package cosmosclient

import (
	"context"
	"testing"
	"time"

	"common/queryapi/docs"
	"decentralized-api/internal/chainstream"

	abci "github.com/cometbft/cometbft/abci/types"
	cmtbytes "github.com/cometbft/cometbft/libs/bytes"
	rpcclient "github.com/cometbft/cometbft/rpc/client"
	coretypes "github.com/cometbft/cometbft/rpc/core/types"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/codec"
	cdctypes "github.com/cosmos/cosmos-sdk/codec/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	grpctypes "github.com/cosmos/cosmos-sdk/types/grpc"
	"github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type fixedClock struct{}

func (fixedClock) Now() time.Time                       { return time.Unix(1_700_000_000, 0) }
func (fixedClock) After(time.Duration) <-chan time.Time { return nil }

type queryNode struct {
	client.CometRPC
	height int64
	asked  []int64
}

func (n *queryNode) ABCIQueryWithOptions(_ context.Context, path string, _ cmtbytes.HexBytes, opts rpcclient.ABCIQueryOptions) (*coretypes.ResultABCIQuery, error) {
	n.asked = append(n.asked, opts.Height)
	height := n.height
	if opts.Height != 0 {
		height = opts.Height
	}
	if path == "/inference.inference.Query/EpochGroupData" {
		return &coretypes.ResultABCIQuery{Response: abci.ResponseQuery{Height: height, Codespace: sdkerrors.RootCodespace, Code: sdkerrors.ErrKeyNotFound.ABCICode()}}, nil
	}
	info := types.QueryEpochInfoResponse{BlockHeight: height, LatestEpoch: types.Epoch{Index: 7}}
	value, err := info.Marshal()
	return &coretypes.ResultABCIQuery{Response: abci.ResponseQuery{Height: height, Value: value}}, err
}

func queryClientAt(t *testing.T, height int64, readdURL string) (types.QueryClient, *queryNode, *chainstream.Follower) {
	t.Helper()
	follower, err := chainstream.New(readdURL, fixedClock{})
	require.NoError(t, err)
	if follower != nil {
		follower.Apply(docs.CommitEvent{Height: height, BlockHash: []byte{1}, Written: []docs.Dep{}})
		follower.NodeBlock(height, "01")
	}
	node := &queryNode{height: height}
	conn := newObservedQueryClientConn(client.Context{}.WithCodec(codec.NewProtoCodec(cdctypes.NewInterfaceRegistry())).WithClient(node))
	conn.follower = follower
	return types.NewQueryClient(conn), node, follower
}

// Test flow:
//  1. Ask for EpochInfo at block 10 and, after block 11 wrote nothing, again: expect one node call and the height 11 in the second answer.
//  2. Ask twice for an epoch that does not exist: expect one node call and NotFound both times.
//  3. Without a follower ask twice: expect two node calls.
func TestFollowerAnswersUnchangedQueries(t *testing.T) {
	queries, node, follower := queryClientAt(t, 10, "http://readd.test")
	_, err := queries.EpochInfo(t.Context(), &types.QueryEpochInfoRequest{})
	require.NoError(t, err)
	follower.Apply(docs.CommitEvent{Height: 11, BlockHash: []byte{2}, Written: []docs.Dep{}})
	info, err := queries.EpochInfo(t.Context(), &types.QueryEpochInfoRequest{})
	require.NoError(t, err)
	require.Equal(t, int64(11), info.BlockHeight)
	require.Equal(t, uint64(7), info.LatestEpoch.Index)
	require.Len(t, node.asked, 1)

	node.height = 11
	for range 2 {
		_, err = queries.EpochGroupData(t.Context(), &types.QueryGetEpochGroupDataRequest{EpochIndex: 8})
		require.Equal(t, codes.NotFound, status.Code(err))
	}
	require.Len(t, node.asked, 2)

	queries, node, _ = queryClientAt(t, 10, "")
	for range 2 {
		_, err = queries.EpochInfo(t.Context(), &types.QueryEpochInfoRequest{})
		require.NoError(t, err)
	}
	require.Len(t, node.asked, 2)
}

// Test flow:
//  1. Ask for EpochInfo pinned to height 5, then for the latest, then pinned again.
//  2. Expect the node to be asked each time, with the pinned heights.
func TestPinnedHeightQueryBypassesCache(t *testing.T) {
	queries, node, _ := queryClientAt(t, 10, "http://readd.test")
	pinned := metadata.AppendToOutgoingContext(t.Context(), grpctypes.GRPCBlockHeightHeader, "5")
	for _, ctx := range []context.Context{pinned, t.Context(), pinned} {
		_, err := queries.EpochInfo(ctx, &types.QueryEpochInfoRequest{})
		require.NoError(t, err)
	}
	require.Equal(t, []int64{5, 0, 5}, node.asked)
}
