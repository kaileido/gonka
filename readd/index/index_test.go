package index_test

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/require"

	sdk "github.com/cosmos/cosmos-sdk/types"
	"github.com/cosmos/cosmos-sdk/types/address"
	"github.com/cosmos/cosmos-sdk/x/feegrant"

	"github.com/productscience/inference/stream/streamv1"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"readd/index"
	"readd/internal/nodefixtures"
)

// Test flow:
// 1. Turn each fee allowance write sampled from a node into index operations.
// 2. Decode its stored value to learn the grantee and granter the node recorded.
// 3. Expect one primary entry with no value and one granter entry holding the stored bytes, both under those addresses.
func TestFeegrantWritesBecomeBothEntries(t *testing.T) {
	writes := nodefixtures.Feegrants(t)
	require.Len(t, writes, 9)
	for _, write := range writes {
		var grant feegrant.Grant
		require.NoError(t, grant.Unmarshal(write.Value))
		grantee, err := index.Addresses.StringToBytes(grant.Grantee)
		require.NoError(t, err)
		granter, err := index.Addresses.StringToBytes(grant.Granter)
		require.NoError(t, err)

		ops, err := index.Feegrant.Ops(write)

		require.NoError(t, err)
		require.Equal(t, []index.Op{
			{Key: slices.Concat(index.FeegrantPrimaryPrefix, address.MustLengthPrefix(grantee), address.MustLengthPrefix(granter))},
			{Key: slices.Concat(index.FeegrantByGranter(granter), address.MustLengthPrefix(grantee)), Value: write.Value},
		}, ops)
	}
}

// Test flow:
// 1. Take a sampled allowance write and derive a delete of the same key, an expiry queue write and a write of another store.
// 2. Apply them as one commit.
// 3. Expect the two delete operations only.
func TestFeegrantDeletesAndIgnoredWrites(t *testing.T) {
	sample := nodefixtures.Feegrants(t)[0]
	queue := &streamv1.StoreWrite{Store: feegrant.StoreKey, Key: append([]byte{1}, sample.Key[1:]...), Value: []byte{1}}
	other := &streamv1.StoreWrite{Store: "bank", Key: sample.Key, Value: sample.Value}
	remove := &streamv1.StoreWrite{Store: feegrant.StoreKey, Key: sample.Key, Delete: true}

	ops, err := index.Feegrant.Apply(&streamv1.CommitFrame{Height: 1, Writes: []*streamv1.StoreWrite{queue, other, remove}})

	require.NoError(t, err)
	require.Len(t, ops, 2)
	require.True(t, ops[0].Delete && ops[1].Delete)
}

// Test flow:
// 1. Encode entries for a 32-byte grantee, as contract addresses are, and a 20-byte granter.
// 2. Build the node's store key for the same pair and decode it back through the index.
// 3. Expect the same operations, and an error for a key with trailing bytes.
func TestFeegrantLongAddressesAndBadKeys(t *testing.T) {
	grantee, granter := sdk.AccAddress(slices.Repeat([]byte{0xff}, 32)), sdk.AccAddress(slices.Repeat([]byte{0x02}, 20))
	key := slices.Concat([]byte{0}, address.MustLengthPrefix(grantee), address.MustLengthPrefix(granter))
	want, err := index.FeegrantEntries(grantee, granter, []byte("grant"), false)
	require.NoError(t, err)

	ops, err := index.Feegrant.Ops(&streamv1.StoreWrite{Store: feegrant.StoreKey, Key: key, Value: []byte("grant")})
	require.NoError(t, err)
	require.Equal(t, want, ops)

	_, err = index.Feegrant.Ops(&streamv1.StoreWrite{Store: feegrant.StoreKey, Key: append(key, 0)})
	require.Error(t, err)
}

// Test flow:
// 1. Turn each epoch performance summary write sampled from a node, and a delete of it, into index operations.
// 2. Decode the stored value to learn the participant and epoch the node recorded.
// 3. Expect one entry under that epoch and participant holding the stored bytes, a delete of the same key, and nothing for another prefix.
func TestEpochSummaryWritesBecomeOneEntry(t *testing.T) {
	writes := nodefixtures.EpochSummaries(t)
	require.Len(t, writes, 8)
	for _, write := range writes {
		var summary inferencetypes.EpochPerformanceSummary
		require.NoError(t, summary.Unmarshal(write.Value))
		participant, err := index.Addresses.StringToBytes(summary.ParticipantId)
		require.NoError(t, err)
		key := append(index.EpochSummariesOf(summary.EpochIndex), byte(len(participant)))
		key = append(key, participant...)

		ops, err := index.EpochSummaries.Ops(write)
		require.NoError(t, err)
		require.Equal(t, []index.Op{{Key: key, Value: write.Value}}, ops)

		ops, err = index.EpochSummaries.Ops(&streamv1.StoreWrite{Store: write.Store, Key: write.Key, Delete: true})
		require.NoError(t, err)
		require.Equal(t, []index.Op{{Key: key, Delete: true}}, ops)

		moved := slices.Clone(write.Key)
		moved[len(moved)-1]++
		_, err = index.EpochSummaries.Ops(&streamv1.StoreWrite{Store: write.Store, Key: moved, Value: write.Value})
		require.ErrorContains(t, err, "names epoch")

		other := &streamv1.StoreWrite{Store: write.Store, Key: append([]byte{19}, write.Key[1:]...), Value: write.Value}
		ops, err = index.EpochSummaries.Ops(other)
		require.NoError(t, err)
		require.Empty(t, ops)
	}
}
