package queryapitest

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	methodCurrentEpochGroup   = "CurrentEpochGroupData"
	methodModelsAll           = "ModelsAll"
	methodRestrictionStatus   = "TransferRestrictionStatus"
	methodRestrictionExempted = "TransferExemptions"
	methodBridgeAddresses     = "BridgeAddressesByChain"
	methodBLSEpoch            = "EpochBLSData"
	methodPoCBatches          = "PocBatchesForStage"

	bridgeURL = "/v1/bridge/addresses?chain="

	// concurrentBuilds is how many builds of one keyed route must be able to run at once, so a few arguments in use rebuild together at a new height.
	concurrentBuilds = 4
	// buildWaitLimit only turns a hang into a failure.
	buildWaitLimit = 10 * time.Second
)

// storedRouteCases are the routes served from stored documents whose answer depends on nothing but the height, with the node method each one reads first.
func storedRouteCases() []struct {
	name     string
	target   string
	method   string
	backends func(*testing.T) goldenBackends
} {
	return []struct {
		name     string
		target   string
		method   string
		backends func(*testing.T) goldenBackends
	}{
		{"models", "/v1/models", methodCurrentEpochGroup, inferenceBackends(goldenModelsInference)},
		{"pricing", "/v1/pricing", methodCurrentEpochGroup, inferenceBackends(goldenModelsInference)},
		{"governance models", "/v1/governance/models", methodModelsAll, inferenceBackends(goldenModelsInference)},
		{"governance models legacy", "/v1/governance/models-legacy", methodModelsAll, inferenceBackends(goldenModelsInference)},
		{"restrictions status", "/v1/restrictions/status", methodRestrictionStatus, restrictionsBackends(nil)},
		{"restrictions exemptions", "/v1/restrictions/exemptions", methodRestrictionExempted, restrictionsBackends(nil)},
		{"bridge addresses", bridgeURL + "ethereum", methodBridgeAddresses, inferenceBackends(goldenBridgeInference)},
		{"bls epoch", "/v1/bls/epoch/7", methodBLSEpoch, blsBackends(nil)},
		{"bls epochs alias", "/v1/bls/epochs/7", methodBLSEpoch, blsBackends(nil)},
		{"poc batches", "/v1/poc-batches/1000", methodPoCBatches, inferenceBackends(goldenPocInference)},
	}
}

// Test flow:
//  1. For each stored route, commit a height and send the same request twice.
//  2. Expect one node read of the route's method pinned to that height, the same body, ETag and X-Block-Height both times, and a 304 for the ETag with no read.
//  3. Commit the next height and expect exactly one more read, pinned to the new height, and the new X-Block-Height.
func TestDocumentHandlers_StoredRoutesAreBuiltOncePerCommittedHeight(t *testing.T) {
	for _, route := range storedRouteCases() {
		t.Run(route.name, func(t *testing.T) {
			fixture := newStoreFixture(t, route.backends(t))
			fixture.commit(storeFirstHeight)

			first := fixture.get(route.target)
			second := fixture.get(route.target)

			require.Equal(t, http.StatusOK, first.Code, first.Body.String())
			assert.Equal(t, first.Body.String(), second.Body.String())
			assert.Equal(t, 1, fixture.node.count(route.method), "the second request at the same height must not read the node")
			assert.Equal(t, strconv.FormatInt(storeFirstHeight, 10), fixture.node.callsTo(route.method)[0].pinnedHeight)
			assert.Equal(t, strconv.FormatInt(storeFirstHeight, 10), second.Header().Get(headerBlockHeight))
			etag := first.Header().Get(headerETag)
			require.NotEmpty(t, etag)
			assert.Equal(t, etag, second.Header().Get(headerETag))

			notModified := fixture.get(route.target, headerIfNoneMatch, etag)
			assert.Equal(t, http.StatusNotModified, notModified.Code)
			assert.Empty(t, notModified.Body.Bytes())
			assert.Equal(t, 1, fixture.node.count(route.method))

			fixture.commit(storeSecondHeight)
			third := fixture.get(route.target)

			require.Equal(t, http.StatusOK, third.Code, third.Body.String())
			assert.Equal(t, 2, fixture.node.count(route.method), "a new height must invalidate the document")
			assert.Equal(t, strconv.FormatInt(storeSecondHeight, 10), fixture.node.callsTo(route.method)[1].pinnedHeight)
			assert.Equal(t, strconv.FormatInt(storeSecondHeight, 10), third.Header().Get(headerBlockHeight))
		})
	}
}

// Test flow:
//  1. Commit a height and ask for the bridge addresses of two chains, then of the first chain again.
//  2. Expect one node read per chain: an argument has a document of its own and a repeat is served from it.
func TestDocumentHandlers_ArgumentsHaveDocumentsOfTheirOwn(t *testing.T) {
	fixture := newStoreFixture(t, inferenceBackends(goldenBridgeInference)(t))
	fixture.commit(storeFirstHeight)

	ethereum := fixture.get(bridgeURL + "ethereum")
	other := fixture.get(bridgeURL + "other")
	again := fixture.get(bridgeURL + "ethereum")

	require.Equal(t, http.StatusOK, ethereum.Code, ethereum.Body.String())
	require.Equal(t, http.StatusOK, other.Code, other.Body.String())
	assert.Equal(t, 2, fixture.node.count(methodBridgeAddresses))
	assert.Equal(t, ethereum.Body.String(), again.Body.String())
	assert.Contains(t, other.Body.String(), `"chain_id":"other"`)
}

// Test flow:
//  1. Commit a height and ask for /v1/bls/epoch/7, then /v1/bls/epochs/7.
//  2. Expect the alias to be served from the same stored document: one node read and the same ETag.
func TestDocumentHandlers_BLSEpochsAliasSharesTheDocument(t *testing.T) {
	fixture := newStoreFixture(t, blsBackends(nil)(t))
	fixture.commit(storeFirstHeight)

	epoch := fixture.get("/v1/bls/epoch/7")
	alias := fixture.get("/v1/bls/epochs/7")

	require.Equal(t, http.StatusOK, alias.Code, alias.Body.String())
	assert.Equal(t, 1, fixture.node.count(methodBLSEpoch))
	assert.Equal(t, epoch.Header().Get(headerETag), alias.Header().Get(headerETag))
	assert.Equal(t, strconv.FormatInt(storeFirstHeight, 10), alias.Header().Get(headerBlockHeight))
}

// Test flow:
//  1. Commit a height and ask for the bridge addresses without the required chain parameter.
//  2. Expect 400 and no read of the node.
func TestDocumentHandlers_RefuseMissingBridgeChainBeforeAnyRead(t *testing.T) {
	fixture := newStoreFixture(t, inferenceBackends(goldenBridgeInference)(t))
	fixture.commit(storeFirstHeight)

	assert.Equal(t, http.StatusBadRequest, fixture.get("/v1/bridge/addresses").Code)
	assert.Empty(t, fixture.node.calls)
}

// Test flow:
//  1. Commit a height and ask for the bridge addresses of one more chain than the route builds at once, holding every node read at a gate.
//  2. Expect the node to be reading for concurrentBuilds chains at the same time, then release the gate.
//  3. Expect every request to answer 200, none refused as busy.
func TestDocumentHandlers_KeyedRoutesBuildSeveralArgumentsAtOnce(t *testing.T) {
	fixture := newStoreFixture(t, inferenceBackends(goldenBridgeInference)(t))
	entered := make(chan struct{}, concurrentBuilds+1)
	gate := make(chan struct{})
	fixture.node.beforeInvoke = func(method string) {
		if method == methodBridgeAddresses {
			entered <- struct{}{}
			<-gate
		}
	}
	fixture.commit(storeFirstHeight)

	responses := make([]*httptest.ResponseRecorder, concurrentBuilds+1)
	var requests sync.WaitGroup
	for index := range responses {
		requests.Add(1)
		go func() {
			defer requests.Done()
			responses[index] = fixture.get(bridgeURL + "chain" + strconv.Itoa(index))
		}()
	}
	for running := 0; running < concurrentBuilds; running++ {
		select {
		case <-entered:
		case <-time.After(buildWaitLimit):
			close(gate)
			require.FailNowf(t, "builds did not run at once", "%d of %d builds were reading the node", running, concurrentBuilds)
		}
	}
	close(gate)
	requests.Wait()

	for index, response := range responses {
		assert.Equal(t, http.StatusOK, response.Code, "chain%d: %s", index, response.Body.String())
	}
}
