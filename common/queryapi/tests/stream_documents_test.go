package queryapitest

import (
	"context"
	"net/http"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	inferencetypes "github.com/productscience/inference/x/inference/types"

	"common/queryapi"
	"common/queryapi/docs"
)

const (
	governanceModelsURL   = "/v1/governance/models"
	governanceModelsV2URL = "/v2/governance/models"
	pricingURL            = "/v1/pricing"
	epochLatestURL        = "/v1/epochs/latest"
	bankStore             = "bank"
)

// neverSample is a Random that no rate below 1 accepts.
func neverSample() float64 { return 1 }

// alwaysSample is a Random that every rate above 0 accepts.
func alwaysSample() float64 { return 0 }

func inferenceWrite(prefix byte) docs.Dep {
	return docs.Dep{Store: inferencetypes.StoreKey, Prefix: []byte{prefix}}
}

func bankWrite() docs.Dep { return docs.Dep{Store: bankStore, Prefix: []byte{0x02}} }

// changingModels answers ModelsAll with models the test replaces between requests.
type changingModels struct {
	*goldenInference
	mu     sync.Mutex
	models []inferencetypes.Model
}

func newChangingModels() *changingModels {
	inference := goldenModelsInference()
	return &changingModels{goldenInference: inference, models: inference.models}
}

func (s *changingModels) ModelsAll(context.Context, *inferencetypes.QueryModelsAllRequest) (*inferencetypes.QueryModelsAllResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &inferencetypes.QueryModelsAllResponse{Model: s.models}, nil
}

func (s *changingModels) replace(models []inferencetypes.Model) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.models = models
}

// shadowRecorder collects the outcome of each shadow check.
type shadowRecorder struct{ outcomes chan bool }

func newShadowRecorder() *shadowRecorder { return &shadowRecorder{outcomes: make(chan bool, 8)} }

func (r *shadowRecorder) ShadowChecked(mismatched bool) { r.outcomes <- mismatched }

func (r *shadowRecorder) next(t *testing.T) bool {
	t.Helper()
	select {
	case mismatched := <-r.outcomes:
		return mismatched
	case <-time.After(v2WaitBound):
		t.Fatal("no shadow check finished")
		return false
	}
}

func (f *storeFixture) commitWriting(height int64, written ...docs.Dep) {
	if written == nil {
		written = []docs.Dep{}
	}
	f.handlers.MarkDirty(docs.CommitEvent{Height: height, Written: written})
}

// Test flow:
//  1. Commit the first height of a stream and read the governance models through /v1: one ModelsAll read, X-Block-Height 1000.
//  2. Commit a height that wrote only bank: /v1 and /v2 serve the same document with no new read and X-Block-Height still 1000.
//  3. Commit a height that wrote the models prefix of the inference store: the next read of either route rebuilds at that height.
//  4. Commit a height that wrote another inference prefix: no new read.
//  5. Commit a height that wrote the effective epoch index, which /v2 reads for the epoch of the envelope: the next read rebuilds.
func TestStreamDocuments_GovernanceModelsRebuildOnlyWhenTheirPrefixIsWritten(t *testing.T) {
	fixture := newV2Fixture(t, goldenBackends{inference: newChangingModels()})
	fixture.handlers.EnableStream(queryapi.StreamOptions{ShadowRate: 0, Random: neverSample})
	first := fixture.storeFixture

	first.commitWriting(storeFirstHeight)
	recorder := first.get(governanceModelsURL)
	require.Equal(t, http.StatusOK, recorder.Code)
	assert.Equal(t, "1000", recorder.Header().Get(headerBlockHeight))
	assert.Equal(t, 1, first.node.count(methodModelsAll))
	body := recorder.Body.String()

	first.commitWriting(storeFirstHeight+1, bankWrite())
	recorder = first.get(governanceModelsURL)
	assert.Equal(t, body, recorder.Body.String())
	assert.Equal(t, "1000", recorder.Header().Get(headerBlockHeight))
	v2Recorder := fixture.serve(newV2Request(t, governanceModelsV2URL))
	require.Equal(t, http.StatusOK, v2Recorder.Code, v2Recorder.Body.String())
	assert.Equal(t, 1, first.node.count(methodModelsAll), "a height that wrote only bank must not read the models")

	first.commitWriting(storeFirstHeight+2, inferenceWrite(inferencetypes.ModelsPrefix.Bytes()[0]))
	recorder = first.get(governanceModelsURL)
	assert.Equal(t, "1002", recorder.Header().Get(headerBlockHeight))
	require.Equal(t, 2, first.node.count(methodModelsAll))
	fixture.serve(newV2Request(t, governanceModelsV2URL))
	assert.Equal(t, 2, first.node.count(methodModelsAll), "/v2 serves the document /v1 just built")

	first.commitWriting(storeFirstHeight+3, inferenceWrite(inferencetypes.ParticipantsPrefix.Bytes()[0]))
	first.get(governanceModelsURL)
	assert.Equal(t, 2, first.node.count(methodModelsAll))

	first.commitWriting(storeFirstHeight+4, inferenceWrite(inferencetypes.EffectiveEpochIndexPrefix.Bytes()[0]))
	first.get(governanceModelsURL)
	assert.Equal(t, 3, first.node.count(methodModelsAll))
}

// Test flow:
//  1. Commit the first height and read the pricing, then commit a height that wrote bank: no new read.
//  2. Commit a height that wrote the epoch group data prefix: the next read rebuilds.
func TestStreamDocuments_PricingFollowsTheEpochGroupDataPrefix(t *testing.T) {
	fixture := newStoreFixture(t, goldenBackends{inference: goldenModelsInference()})
	fixture.handlers.EnableStream(queryapi.StreamOptions{Random: neverSample})

	fixture.commitWriting(storeFirstHeight)
	require.Equal(t, http.StatusOK, fixture.get(pricingURL).Code)
	reads := fixture.node.count(methodCurrentEpochGroup)
	require.Positive(t, reads)

	fixture.commitWriting(storeFirstHeight+1, bankWrite())
	fixture.get(pricingURL)
	assert.Equal(t, reads, fixture.node.count(methodCurrentEpochGroup))

	fixture.commitWriting(storeFirstHeight+2, inferenceWrite(inferencetypes.EpochGroupDataPrefix.Bytes()[0]))
	fixture.get(pricingURL)
	assert.Greater(t, fixture.node.count(methodCurrentEpochGroup), reads)
}

// Test flow:
//  1. Commit the first height and read /v1/epochs/latest, which declares no prefixes.
//  2. Commit a height that wrote only bank and read again.
//  3. The route reads the node once per committed height, as without a stream.
func TestStreamDocuments_EpochLatestStillReadsOncePerHeight(t *testing.T) {
	fixture := newStoreFixture(t, goldenBackends{inference: goldenEpochInference()})
	fixture.handlers.EnableStream(queryapi.StreamOptions{Random: neverSample})

	fixture.commitWriting(storeFirstHeight)
	require.Equal(t, http.StatusOK, fixture.get(epochLatestURL).Code)
	fixture.commitWriting(storeFirstHeight+1, bankWrite())
	recorder := fixture.get(epochLatestURL)
	assert.Equal(t, "1001", recorder.Header().Get(headerBlockHeight))
	assert.Equal(t, 2, fixture.node.count(methodEpochInfo))
}

// Test flow:
//  1. Serve the models at the first height, then change the models on the node without any write the stream reports and commit a bank height.
//  2. The next read is stream-served from the old document; the shadow check rebuilds, finds different bytes and reports a mismatch.
//  3. The kind counts as disabled, and the next read is built at the committed height and shows the new models.
func TestStreamDocuments_ShadowMismatchReturnsTheKindToARebuildAtEveryHeight(t *testing.T) {
	backend := newChangingModels()
	fixture := newStoreFixture(t, goldenBackends{inference: backend})
	recorder := newShadowRecorder()
	fixture.handlers.EnableStream(queryapi.StreamOptions{ShadowRate: 1, Random: alwaysSample, Observer: recorder})

	fixture.commitWriting(storeFirstHeight)
	before := fixture.get(governanceModelsURL).Body.String()
	backend.replace([]inferencetypes.Model{{Id: "changed-model"}})
	fixture.commitWriting(storeFirstHeight+1, bankWrite())
	assert.Equal(t, before, fixture.get(governanceModelsURL).Body.String())

	assert.True(t, recorder.next(t), "the rebuild must differ from the served bytes")
	assert.Equal(t, 1, fixture.handlers.DisabledKinds())
	after := fixture.get(governanceModelsURL)
	assert.NotEqual(t, before, after.Body.String())
	assert.Equal(t, "1001", after.Header().Get(headerBlockHeight))
}

// Test flow:
//  1. Serve the models at the first height, commit a bank height and read again with every read sampled.
//  2. The rebuild matches the served bytes, so the shadow check reports no mismatch and no kind is disabled.
//  3. Only the read of the document built before the committed height was checked: one build and one rebuild reached the node.
func TestStreamDocuments_ShadowMatchKeepsTheStream(t *testing.T) {
	fixture := newStoreFixture(t, goldenBackends{inference: newChangingModels()})
	recorder := newShadowRecorder()
	fixture.handlers.EnableStream(queryapi.StreamOptions{ShadowRate: 1, Random: alwaysSample, Observer: recorder})

	fixture.commitWriting(storeFirstHeight)
	fixture.get(governanceModelsURL)

	fixture.commitWriting(storeFirstHeight+1, bankWrite())
	fixture.get(governanceModelsURL)
	assert.False(t, recorder.next(t))
	assert.Zero(t, fixture.handlers.DisabledKinds())
	assert.Equal(t, 2, fixture.node.count(methodModelsAll), "one build and one shadow rebuild")
}
