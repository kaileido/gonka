package docs

import (
	"context"
	"strconv"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	grpctypes "github.com/cosmos/cosmos-sdk/types/grpc"
	blstypes "github.com/productscience/inference/x/bls/types"
	inferencetypes "github.com/productscience/inference/x/inference/types"
	restrictionstypes "github.com/productscience/inference/x/restrictions/types"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"common/chain"
)

// ChainAt is the chain query clients with every call pinned to one block height, so all reads of one document see the same state.
// It has the methods of queryapi.ChainClient, which it satisfies.
// ABCIQuery does not read the height from call metadata: a caller sets the request's Height from Height().
type ChainAt struct {
	pinned pinnedConn
}

// NewChainAt pins the calls made over connection to height.
func NewChainAt(connection grpc.ClientConnInterface, height int64) *ChainAt {
	return &ChainAt{pinned: pinnedConn{connection: connection, height: height}}
}

// Height is the block the calls are pinned to.
func (c *ChainAt) Height() int64 { return c.pinned.height }

func (c *ChainAt) InferenceQueryClient() chain.InferenceClient {
	return inferencetypes.NewQueryClient(c.pinned)
}

func (c *ChainAt) BLSQueryClient() blstypes.QueryClient {
	return blstypes.NewQueryClient(c.pinned)
}

func (c *ChainAt) RestrictionsQueryClient() restrictionstypes.QueryClient {
	return restrictionstypes.NewQueryClient(c.pinned)
}

func (c *ChainAt) CometServiceClient() cmtservice.ServiceClient {
	return cmtservice.NewServiceClient(c.pinned)
}

// pinnedConn adds the SDK's block height header to every call.
type pinnedConn struct {
	connection grpc.ClientConnInterface
	height     int64
}

func (p pinnedConn) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	return p.connection.Invoke(p.withHeight(ctx), method, args, reply, opts...)
}

func (p pinnedConn) NewStream(ctx context.Context, desc *grpc.StreamDesc, method string, opts ...grpc.CallOption) (grpc.ClientStream, error) {
	return p.connection.NewStream(p.withHeight(ctx), desc, method, opts...)
}

func (p pinnedConn) withHeight(ctx context.Context) context.Context {
	return metadata.AppendToOutgoingContext(ctx, grpctypes.GRPCBlockHeightHeader, strconv.FormatInt(p.height, 10))
}
