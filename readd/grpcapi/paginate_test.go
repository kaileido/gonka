package grpcapi

import (
	"context"
	"errors"
	"math/rand/v2"
	"slices"
	"testing"

	"github.com/cockroachdb/pebble/vfs"
	"github.com/stretchr/testify/require"

	"cosmossdk.io/collections/colltest"
	coreaddress "cosmossdk.io/core/address"

	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	"github.com/cosmos/cosmos-sdk/store/v2/prefix"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/address"
	sdkquery "github.com/cosmos/cosmos-sdk/types/query"
	"github.com/cosmos/cosmos-sdk/x/feegrant"
	feegrantkeeper "github.com/cosmos/cosmos-sdk/x/feegrant/keeper"

	"github.com/productscience/inference/stream/streamv1"

	"readd/index"
	"readd/internal/nodefixtures"
	"readd/store"
)

type addressOnlyKeeper struct{ feegrant.AccountKeeper }

func (addressOnlyKeeper) AddressCodec() coreaddress.Codec { return index.Addresses }

// nodeSide answers AllowancesByGranter the way the two node versions do, over the same writes the index gets.
type nodeSide struct {
	keeper   feegrantkeeper.Keeper
	ctx      context.Context
	filtered func(request *feegrant.QueryAllowancesByGranterRequest) (*feegrant.QueryAllowancesByGranterResponse, error)
}

func newNodeSide(t *testing.T, writes []*streamv1.StoreWrite) nodeSide {
	t.Helper()
	registry := codectypes.NewInterfaceRegistry()
	feegrant.RegisterInterfaces(registry)
	cdc := codec.NewProtoCodec(registry)
	service, ctx := colltest.MockStore()
	for _, write := range writes {
		require.NoError(t, service.OpenKVStore(ctx).Set(write.Key, write.Value))
	}
	filtered := func(request *feegrant.QueryAllowancesByGranterRequest) (response *feegrant.QueryAllowancesByGranterResponse, err error) {
		defer func() {
			if recovered := recover(); recovered != nil {
				err = errors.New("the node panicked")
			}
		}()
		granter, err := index.Addresses.StringToBytes(request.Granter)
		if err != nil {
			return nil, err
		}
		held := prefix.NewStore(runtime.KVStoreAdapter(service.OpenKVStore(ctx)), feegrant.FeeAllowanceKeyPrefix.Bytes())
		grants, page, err := sdkquery.GenericFilteredPaginate(cdc, held, request.Pagination, func(_ []byte, grant *feegrant.Grant) (*feegrant.Grant, error) {
			found, err := index.Addresses.StringToBytes(grant.Granter)
			if err != nil || !slices.Equal(found, granter) {
				return nil, err
			}
			return grant, nil
		}, func() *feegrant.Grant { return &feegrant.Grant{} })
		if err != nil {
			return nil, err
		}
		return &feegrant.QueryAllowancesByGranterResponse{Allowances: grants, Pagination: page}, nil
	}
	keeper := feegrantkeeper.NewKeeper(cdc, service, addressOnlyKeeper{})
	return nodeSide{keeper: keeper, ctx: ctx, filtered: filtered}
}

func (node nodeSide) answer(dialect store.Dialect, request *feegrant.QueryAllowancesByGranterRequest) (*feegrant.QueryAllowancesByGranterResponse, error) {
	if dialect == store.DialectFiltered {
		return node.filtered(request)
	}
	return node.keeper.AllowancesByGranter(node.ctx, request)
}

func randomAddress(random *rand.Rand, length int) sdk.AccAddress {
	out := make(sdk.AccAddress, length)
	for position := range out {
		out[position] = byte(random.IntN(256))
	}
	return out
}

// grantWrites makes one stored write per pair from a sampled grant, under the node's key.
func grantWrites(t *testing.T, pairs [][2]sdk.AccAddress) []*streamv1.StoreWrite {
	t.Helper()
	var sample feegrant.Grant
	require.NoError(t, sample.Unmarshal(nodefixtures.Feegrants(t)[0].Value))
	writes := make([]*streamv1.StoreWrite, 0, len(pairs))
	for _, pair := range pairs {
		grant := sample
		var err error
		grant.Grantee, err = index.Addresses.BytesToString(pair[0])
		require.NoError(t, err)
		grant.Granter, err = index.Addresses.BytesToString(pair[1])
		require.NoError(t, err)
		value, err := grant.Marshal()
		require.NoError(t, err)
		key := slices.Concat(feegrant.FeeAllowanceKeyPrefix.Bytes(), address.MustLengthPrefix(pair[0]), address.MustLengthPrefix(pair[1]))
		writes = append(writes, &streamv1.StoreWrite{Store: feegrant.StoreKey, Key: key, Value: value})
	}
	return writes
}

func indexedView(t *testing.T, writes []*streamv1.StoreWrite, dialect store.Dialect) *store.View {
	t.Helper()
	held, err := store.Open("db", store.Options{FS: vfs.NewMem(), Indexes: []index.Definition{index.Feegrant}})
	require.NoError(t, err)
	require.NoError(t, held.ResetIndex(index.Feegrant))
	ops, err := index.Feegrant.Apply(&streamv1.CommitFrame{Writes: writes})
	require.NoError(t, err)
	require.NoError(t, held.SeedIndex(ops))
	require.NoError(t, held.CompleteIndex(index.Feegrant, 1, dialect))
	view, err := held.View(index.Feegrant.Name)
	require.NoError(t, err)
	t.Cleanup(func() {
		require.NoError(t, view.Close())
		require.NoError(t, held.Close())
	})
	return view
}

// requireSameAnswer compares the marshalled response of the index with the node's, or that both fail.
func requireSameAnswer(t *testing.T, node nodeSide, view *store.View, granter sdk.AccAddress, page *sdkquery.PageRequest) {
	t.Helper()
	text, err := index.Addresses.BytesToString(granter)
	require.NoError(t, err)
	want, wantErr := node.answer(view.Dialect, &feegrant.QueryAllowancesByGranterRequest{Granter: text, Pagination: page})
	grants, pageResponse, err := paginateGrants(view, granter, page)
	if wantErr != nil {
		require.Error(t, err, "page %v", page)
		return
	}
	require.NoError(t, err, "page %v", page)
	wantBytes, err := want.Marshal()
	require.NoError(t, err)
	got, err := (&feegrant.QueryAllowancesByGranterResponse{Allowances: grants, Pagination: pageResponse}).Marshal()
	require.NoError(t, err)
	require.Equal(t, wantBytes, got, "granter %x page %+v: node %+v, index %+v", granter, page, want.Pagination, pageResponse)
}

// Test flow:
// 1. Put the same random grants, of granters with 20 and 32 byte addresses and one ending in 0xff, into an SDK store and into the index.
// 2. Send a thousand random page requests to each dialect, with stored, truncated, extended and arbitrary keys, offsets, limits, totals and both directions.
// 3. Expect the marshalled response of each dialect to equal the SDK paginator's, and an error where the SDK fails.
func TestPaginationMatchesTheSDKPaginators(t *testing.T) {
	random := rand.New(rand.NewPCG(1, 2)) //nolint:gosec // a reproducible test
	granters := []sdk.AccAddress{randomAddress(random, 20), append(randomAddress(random, 19), 0xff), randomAddress(random, 32), randomAddress(random, 20)}
	absent := randomAddress(random, 20)
	var pairs [][2]sdk.AccAddress
	for range 30 {
		length := 20
		if random.IntN(3) == 0 {
			length = 32
		}
		grantee := randomAddress(random, length)
		for _, granter := range granters {
			if random.IntN(3) == 0 {
				pairs = append(pairs, [2]sdk.AccAddress{grantee, granter})
			}
		}
	}
	writes := grantWrites(t, pairs)
	node := newNodeSide(t, writes)
	for name, dialect := range map[string]store.Dialect{"collections": store.DialectCollections, "filtered": store.DialectFiltered} {
		t.Run(name, func(t *testing.T) {
			view := indexedView(t, writes, dialect)
			for range 1000 {
				var key []byte
				stored := writes[random.IntN(len(writes))].Key[1:]
				switch random.IntN(8) {
				case 0:
					key = stored
				case 1:
					key = stored[:1+random.IntN(len(stored))]
				case 2:
					key = append(slices.Clone(stored), byte(random.IntN(256)))
				case 3:
					key = randomAddress(random, 1+random.IntN(3))
				case 4:
					key = []byte{0xff, 0xff}
				}
				page := &sdkquery.PageRequest{Key: key, Limit: uint64(random.IntN(9)), CountTotal: random.IntN(2) == 0, Reverse: random.IntN(2) == 0} //nolint:gosec // small
				if len(key) == 0 || random.IntN(20) == 0 {
					page.Offset = uint64(random.IntN(12)) //nolint:gosec // small
				}
				granter := absent
				if random.IntN(8) != 0 {
					granter = granters[random.IntN(len(granters))]
				}
				requireSameAnswer(t, node, view, granter, page)
			}
			for _, granter := range granters {
				requireSameAnswer(t, node, view, granter, nil)
			}
		})
	}
}

// Test flow:
// 1. Index no grants at all.
// 2. Ask with no pagination and in reverse.
// 3. Expect the node's empty response, which still carries an empty pagination.
func TestPaginationOfAnEmptyStore(t *testing.T) {
	node := newNodeSide(t, nil)
	for _, dialect := range []store.Dialect{store.DialectCollections, store.DialectFiltered} {
		view := indexedView(t, nil, dialect)
		granter := sdk.AccAddress(slices.Repeat([]byte{7}, 20))
		requireSameAnswer(t, node, view, granter, nil)
		requireSameAnswer(t, node, view, granter, &sdkquery.PageRequest{Reverse: true, Limit: 1})
	}
}
