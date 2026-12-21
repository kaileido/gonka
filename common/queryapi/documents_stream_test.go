package queryapi

import (
	"context"
	"testing"

	blstypes "github.com/productscience/inference/x/bls/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"common/queryapi/docs"
)

const (
	streamFirstHeight  = int64(100)
	streamSecondHeight = streamFirstHeight + 1
)

// Test flow:
//  1. Apply a first event and then events that write each sub-key prefix the BLS epoch query reads: dealer parts, verification submissions and dealer complaints.
//  2. After each write expect the BLS epoch document to be keyed by that height.
//  3. Expect a write of an unrelated BLS prefix to leave the key where it was.
func TestKindDependencies_BLSEpochFollowsTheSubKeysItsQueryReads(t *testing.T) {
	dependencies := docs.NewDependencies(kindDependencies)
	dependencies.Apply(docs.CommitEvent{Height: streamFirstHeight, Written: []docs.Dep{}})

	height := streamFirstHeight
	for _, prefix := range [][]byte{blstypes.DealerPartPrefix, blstypes.VerificationSubmissionPrefix, blstypes.DealerComplaintPrefix} {
		height++
		dependencies.Apply(docs.CommitEvent{Height: height, Written: []docs.Dep{blsDependency(prefix)}})
		key, streamed := dependencies.KeyHeight(docs.KindBLSEpoch, height+1)
		assert.True(t, streamed, string(prefix))
		assert.Equal(t, height, key, string(prefix))
	}

	height++
	dependencies.Apply(docs.CommitEvent{Height: height, Written: []docs.Dep{blsDependency(blstypes.ThresholdPartialSigPrefix)}})
	key, _ := dependencies.KeyHeight(docs.KindBLSEpoch, height)
	assert.Equal(t, height-1, key)
}

// Test flow:
//  1. Build stream state whose context is already cancelled and ask for a shadow check of a document built before the committed height.
//  2. Read the context error the rebuild saw.
//  3. Expect it to be cancelled, and the kind not to be turned off by the failed rebuild.
func TestStreamState_ShadowRebuildEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	state := &streamState{
		dependencies: docs.NewDependencies(kindDependencies),
		options:      StreamOptions{ShadowRate: 1, Random: func() float64 { return 0 }, Context: ctx},
		checking:     make(map[docs.DocKind]bool),
	}
	seen := make(chan error, 1)

	state.checkShadow(docs.KindPricing, &docs.Doc{Height: streamFirstHeight}, streamSecondHeight, func(rebuildCtx context.Context) (*docs.Doc, error) {
		seen <- rebuildCtx.Err()
		return nil, rebuildCtx.Err()
	})

	require.ErrorIs(t, <-seen, context.Canceled)
	assert.Zero(t, state.dependencies.Disabled())
}
