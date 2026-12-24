package docs

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

const (
	kindOnModels    DocKind = "test.models"
	kindOnEpochData DocKind = "test.epoch-data"
	kindOnNothing   DocKind = "test.class"

	inferenceStoreName = "inference"
	blsStoreName       = "bls"
	blsPrefixName      = "epoch_bls_data"
	baseShadowRate     = 0.01
)

func testDependencies() *Dependencies {
	return NewDependencies(map[DocKind][]Dep{
		kindOnModels:    {{Store: inferenceStoreName, Prefix: []byte{0x06}}},
		kindOnEpochData: {{Store: inferenceStoreName, Prefix: []byte{0x0a}}, {Store: blsStoreName, Prefix: []byte(blsPrefixName)}},
		kindOnNothing:   nil,
	})
}

func commitWriting(height int64, written ...Dep) CommitEvent {
	if written == nil {
		written = []Dep{}
	}
	return CommitEvent{Height: height, Written: written}
}

func keyHeightOf(dependencies *Dependencies, kind DocKind, committed int64) (int64, bool) {
	return dependencies.KeyHeight(kind, committed)
}

// Test flow:
//  1. Ask for a key before any event: every kind is keyed by the committed height.
//  2. Apply the first event, then heights that write bank, the models prefix, a one-byte prefix of the BLS store that starts a declared one, and nothing the kinds read.
//  3. Each kind is keyed by the last height that wrote one of its prefixes; a kind with no prefixes is keyed by every committed height.
//  4. An event without written prefixes and a resync change every kind; a height behind the last change is keyed by itself.
func TestDependencies_KeyHeightFollowsTheLastWriteOfAKindsPrefixes(t *testing.T) {
	dependencies := testDependencies()
	height, streamed := dependencies.KeyHeight(kindOnModels, 99)
	assert.Equal(t, int64(99), height)
	assert.False(t, streamed)

	dependencies.Apply(commitWriting(100))
	dependencies.Apply(commitWriting(101, Dep{Store: "bank", Prefix: []byte{0x02}}))
	dependencies.Apply(commitWriting(102, Dep{Store: inferenceStoreName, Prefix: []byte{0x06}}))
	dependencies.Apply(commitWriting(103, Dep{Store: blsStoreName, Prefix: []byte("e")}))
	dependencies.Apply(commitWriting(104, Dep{Store: inferenceStoreName, Prefix: []byte{0x07}}))

	for _, want := range []struct {
		kind     DocKind
		height   int64
		streamed bool
	}{
		{kindOnModels, 102, true},
		{kindOnEpochData, 103, true},
		{kindOnNothing, 104, false},
	} {
		height, streamed := keyHeightOf(dependencies, want.kind, 104)
		assert.Equal(t, want.height, height, want.kind)
		assert.Equal(t, want.streamed, streamed, want.kind)
	}

	height, streamed = keyHeightOf(dependencies, kindOnModels, 101)
	assert.Equal(t, int64(101), height, "a height before the last write is keyed by itself")
	assert.False(t, streamed)

	dependencies.Apply(CommitEvent{Height: 105})
	height, streamed = keyHeightOf(dependencies, kindOnModels, 105)
	assert.Equal(t, int64(105), height, "an event without written prefixes changes every kind")
	assert.True(t, streamed)

	dependencies.Apply(commitWriting(106))
	dependencies.Apply(CommitEvent{Height: 106, Written: []Dep{}, Resync: true})
	height, _ = keyHeightOf(dependencies, kindOnEpochData, 106)
	assert.Equal(t, int64(106), height, "a resync changes every kind")
}

// Test flow:
//  1. Apply the first event and an event that wrote the upgrade store.
//  2. For WindowBlocks heights after the upgrade every kind is keyed by the committed height; after them the kind is streamed again and keyed by the upgrade height.
//  3. Every document is shadow-checked for WindowBlocks heights after the start and for the same number after the class window of an upgrade; after that the base rate applies.
func TestDependencies_AnUpgradeForcesAClassWindowThenFullShadowing(t *testing.T) {
	dependencies := testDependencies()
	dependencies.Apply(commitWriting(100))
	assert.Equal(t, 1.0, dependencies.ShadowRate(100+WindowBlocks, baseShadowRate))
	assert.Equal(t, baseShadowRate, dependencies.ShadowRate(100+WindowBlocks+1, baseShadowRate))

	upgradeHeight := int64(500)
	dependencies.Apply(commitWriting(upgradeHeight, Dep{Store: UpgradeStore, Prefix: []byte{0x01}}))
	height, streamed := keyHeightOf(dependencies, kindOnModels, upgradeHeight+WindowBlocks)
	assert.Equal(t, upgradeHeight+WindowBlocks, height)
	assert.False(t, streamed)

	height, streamed = keyHeightOf(dependencies, kindOnModels, upgradeHeight+WindowBlocks+1)
	assert.Equal(t, upgradeHeight, height)
	assert.True(t, streamed)

	assert.Equal(t, 1.0, dependencies.ShadowRate(upgradeHeight+2*WindowBlocks, baseShadowRate))
	assert.Equal(t, baseShadowRate, dependencies.ShadowRate(upgradeHeight+2*WindowBlocks+1, baseShadowRate))
}

// Test flow:
//  1. Apply the first event and a resync event that carries an upgrade write.
//  2. Expect the class window and the full shadowing that an upgrade opens, as if the event were not a resync.
func TestDependencies_AnUpgradeWrittenOnAResyncEventStillOpensTheWindows(t *testing.T) {
	dependencies := testDependencies()
	dependencies.Apply(commitWriting(100))

	upgradeHeight := int64(500)
	dependencies.Apply(CommitEvent{Height: upgradeHeight, Resync: true, Written: []Dep{{Store: UpgradeStore, Prefix: []byte{0x01}}}})

	height, streamed := keyHeightOf(dependencies, kindOnModels, upgradeHeight+WindowBlocks)
	assert.Equal(t, upgradeHeight+WindowBlocks, height)
	assert.False(t, streamed)
	assert.Equal(t, 1.0, dependencies.ShadowRate(upgradeHeight+2*WindowBlocks, baseShadowRate))
}

// Test flow:
//  1. Disable a kind that declared prefixes, and one that did not.
//  2. The first is reported once, keyed by the committed height from then on, and counted; the second is never counted.
func TestDependencies_DisableReturnsAKindToItsCommittedHeight(t *testing.T) {
	dependencies := testDependencies()
	dependencies.Apply(commitWriting(100))

	assert.True(t, dependencies.Disable(kindOnModels))
	assert.False(t, dependencies.Disable(kindOnModels))
	assert.False(t, dependencies.Disable(kindOnNothing))
	assert.Equal(t, 1, dependencies.Disabled())

	height, streamed := keyHeightOf(dependencies, kindOnModels, 150)
	assert.Equal(t, int64(150), height)
	assert.False(t, streamed)
}
