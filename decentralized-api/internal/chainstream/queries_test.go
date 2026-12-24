package chainstream

import (
	"testing"

	"common/queryapi/docs"

	"github.com/cosmos/cosmos-sdk/codec"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	"github.com/cosmos/cosmos-sdk/runtime"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/testutil"
	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/query"
	upgradekeeper "github.com/cosmos/cosmos-sdk/x/upgrade/keeper"
	upgradetypes "github.com/cosmos/cosmos-sdk/x/upgrade/types"
	keepertest "github.com/productscience/inference/testutil/keeper"
	"github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

type storeRead struct {
	store string
	first byte
}

type recordingMultiStore struct {
	storetypes.MultiStore
	reads map[storeRead]struct{}
}

func (m recordingMultiStore) GetKVStore(key storetypes.StoreKey) storetypes.KVStore {
	return recordingStore{KVStore: m.MultiStore.GetKVStore(key), name: key.Name(), reads: m.reads}
}

type recordingStore struct {
	storetypes.KVStore
	name  string
	reads map[storeRead]struct{}
}

func (s recordingStore) note(key []byte) { s.reads[storeRead{s.name, key[0]}] = struct{}{} }

func (s recordingStore) Get(key []byte) []byte {
	s.note(key)
	return s.KVStore.Get(key)
}

func (s recordingStore) Has(key []byte) bool {
	s.note(key)
	return s.KVStore.Has(key)
}

func (s recordingStore) Iterator(start, end []byte) storetypes.Iterator {
	s.note(start)
	return s.KVStore.Iterator(start, end)
}

func (s recordingStore) ReverseIterator(start, end []byte) storetypes.Iterator {
	s.note(start)
	return s.KVStore.ReverseIterator(start, end)
}

func recordReads(ctx sdk.Context, run func(ctx sdk.Context)) map[storeRead]struct{} {
	reads := make(map[storeRead]struct{})
	run(ctx.WithMultiStore(recordingMultiStore{MultiStore: ctx.MultiStore(), reads: reads}))
	return reads
}

// Test flow:
//  1. Run the keeper query behind each reusable method, with an upcoming epoch and without one, over a store that records the first byte of every key it reads.
//  2. Expect exactly the prefixes of the table, and a case for every method of the table.
//  3. Run the upgrade module's query: expect reads of its store only.
func TestPrefixTableCoversEachQuery(t *testing.T) {
	keeper, ctx, _ := keepertest.InferenceKeeperReturningMocks(t)
	require.NoError(t, keeper.SetEffectiveEpochIndex(ctx, 3))
	require.NoError(t, keeper.SetEpoch(ctx, &types.Epoch{Index: 3, PocStartBlockHeight: 30}))
	firstPage := &query.PageRequest{Limit: 1000}

	queries := map[docs.DocKind]func(t *testing.T, ctx sdk.Context){
		methodEpochInfo: func(t *testing.T, ctx sdk.Context) {
			_, err := keeper.EpochInfo(ctx, &types.QueryEpochInfoRequest{})
			require.NoError(t, err)
		},
		methodParams: func(t *testing.T, ctx sdk.Context) {
			_, err := keeper.Params(ctx, &types.QueryParamsRequest{})
			require.NoError(t, err)
		},
		methodApprovedVersions: func(t *testing.T, ctx sdk.Context) {
			_, err := keeper.DevshardApprovedVersions(ctx, &types.QueryDevshardApprovedVersionsRequest{})
			require.NoError(t, err)
		},
		methodOpenChallenges: func(t *testing.T, ctx sdk.Context) {
			answer, err := keeper.OpenPoCChallenges(ctx, &types.QueryOpenPoCChallengesRequest{})
			require.NoError(t, err)
			require.Empty(t, answer.Challenges)
		},
		methodPreservedNodesSnapshot: func(t *testing.T, ctx sdk.Context) {
			_, err := keeper.PreservedNodesSnapshot(ctx, &types.QueryPreservedNodesSnapshotRequest{})
			require.NoError(t, err)
		},
		methodPartialUpgrades: func(t *testing.T, ctx sdk.Context) {
			_, err := keeper.PartialUpgradeAll(ctx, &types.QueryAllPartialUpgradeRequest{Pagination: firstPage})
			require.NoError(t, err)
		},
		methodEpochGroupData: func(t *testing.T, ctx sdk.Context) {
			_, err := keeper.EpochGroupData(ctx, &types.QueryGetEpochGroupDataRequest{EpochIndex: 4})
			require.Equal(t, codes.NotFound, status.Code(err))
		},
	}
	require.Len(t, queries, len(queryPrefixes)-1)

	compareAll := func(t *testing.T) {
		for method, run := range queries {
			t.Run(string(method), func(t *testing.T) {
				want := make(map[storeRead]struct{})
				for _, dep := range queryPrefixes[method] {
					want[storeRead{dep.Store, dep.Prefix[0]}] = struct{}{}
				}
				require.Equal(t, want, recordReads(ctx, func(ctx sdk.Context) { run(t, ctx) }))
			})
		}
	}
	t.Run("no upcoming epoch", compareAll)
	require.NoError(t, keeper.SetEpoch(ctx, &types.Epoch{Index: 4, PocStartBlockHeight: 40}))
	t.Run("upcoming epoch", compareAll)

	upgradeKey := storetypes.NewKVStoreKey(upgradetypes.StoreKey)
	upgradeCtx := testutil.DefaultContextWithDB(t, upgradeKey, storetypes.NewTransientStoreKey("transient")).Ctx
	upgrades := upgradekeeper.NewKeeper(nil, runtime.NewKVStoreService(upgradeKey), codec.NewProtoCodec(codectypes.NewInterfaceRegistry()), t.TempDir(), nil, "")
	reads := recordReads(upgradeCtx, func(ctx sdk.Context) {
		_, err := upgrades.CurrentPlan(ctx, &upgradetypes.QueryCurrentPlanRequest{})
		require.NoError(t, err)
	})
	require.NotEmpty(t, reads)
	for read := range reads {
		require.Equal(t, docs.UpgradeStore, read.store)
	}
	require.Equal(t, []docs.Dep{{Store: docs.UpgradeStore}}, queryPrefixes[methodCurrentPlan])
}
