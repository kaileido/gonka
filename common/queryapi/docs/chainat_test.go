package docs_test

import (
	"context"
	"testing"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	grpctypes "github.com/cosmos/cosmos-sdk/types/grpc"
	inferencetypes "github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"common/queryapi/docs"
)

const (
	pinnedHeight = int64(77)
	otherKey     = "x-request-source"
	otherValue   = "test"
)

// metadataConn keeps the outgoing metadata of the last call.
type metadataConn struct {
	grpc.ClientConnInterface
	outgoing metadata.MD
}

func (c *metadataConn) Invoke(ctx context.Context, _ string, _, _ any, _ ...grpc.CallOption) error {
	c.outgoing, _ = metadata.FromOutgoingContext(ctx)
	return nil
}

// Test flow:
//  1. Call the inference and the CometBFT clients of a ChainAt pinned to a height, one with metadata of its own already on the context.
//  2. Expect each call to carry the SDK's block height header with that height, and the caller's metadata to stay.
func TestChainAt_PinsEveryCallToItsHeight(t *testing.T) {
	connection := &metadataConn{}
	chainAt := docs.NewChainAt(connection, pinnedHeight)

	_, err := chainAt.InferenceQueryClient().EpochInfo(context.Background(), &inferencetypes.QueryEpochInfoRequest{})
	require.NoError(t, err)
	assert.Equal(t, []string{"77"}, connection.outgoing.Get(grpctypes.GRPCBlockHeightHeader))

	connection.outgoing = nil
	ctx := metadata.AppendToOutgoingContext(context.Background(), otherKey, otherValue)
	_, err = chainAt.CometServiceClient().GetBlockByHeight(ctx, &cmtservice.GetBlockByHeightRequest{Height: 1})
	require.NoError(t, err)
	assert.Equal(t, []string{"77"}, connection.outgoing.Get(grpctypes.GRPCBlockHeightHeader))
	assert.Equal(t, []string{otherValue}, connection.outgoing.Get(otherKey))
	assert.Equal(t, pinnedHeight, chainAt.Height())
}
