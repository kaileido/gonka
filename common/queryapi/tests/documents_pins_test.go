package queryapitest

import (
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

const (
	// storeBlockPast moves the injected clock beyond the time one block keeps an answer.
	storeBlockPast = 7 * time.Second
	// storeUnboundedChain is a bridge chain name that the document store must not keep a document for.
	storeUnboundedChain = "Not_A_Chain_Name"
	modelsURL           = "/v1/models"
)

// chainNotFound is the answer of a node that holds no data for the request.
func chainNotFound() error { return status.Error(codes.NotFound, "no data found") }

// Test flow:
//  1. Commit a height and read the participants list.
//  2. Expect every page of the scan to carry the committed height as its pin.
func TestDocumentHandlers_ParticipantsScanIsPinnedToTheCommittedHeight(t *testing.T) {
	fixture := newStoreFixture(t, goldenBackends{inference: goldenParticipantsInference()})
	fixture.commit(storeFirstHeight)

	response := fixture.get("/v1/participants")

	require.Equal(t, http.StatusOK, response.Code)
	scans := fixture.node.callsTo(methodParticipantsScan)
	require.NotEmpty(t, scans)
	for _, scan := range scans {
		assert.Equal(t, strconv.FormatInt(storeFirstHeight, 10), scan.pinnedHeight)
	}
}

// Test flow:
//  1. Commit a height and read the current epoch's participants.
//  2. Expect the current epoch number and the excluded list, which the document is built from, to carry the committed height as their pin.
func TestDocumentHandlers_EpochParticipantsAreBuiltAtTheCommittedHeight(t *testing.T) {
	fixture := newStoreFixture(t, epochParticipantsBackends(false)(t))
	fixture.commit(storeFirstHeight)

	response := fixture.get(epochParticipantsURL("current"))

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	pinned := strconv.FormatInt(storeFirstHeight, 10)
	for _, method := range []string{methodCurrentEpoch, methodExcluded} {
		calls := fixture.node.callsTo(method)
		require.NotEmpty(t, calls, method)
		for _, call := range calls {
			assert.Equal(t, pinned, call.pinnedHeight, method)
		}
	}
}

// Test flow:
//  1. Commit a height and read the models list.
//  2. Expect each model's created time to be the injected clock's time, not the wall clock.
func TestDocumentHandlers_ModelsCreatedFollowsTheInjectedClock(t *testing.T) {
	fixture := newStoreFixture(t, goldenBackends{inference: goldenModelsInference()})
	fixture.commit(storeFirstHeight)

	response := fixture.get(modelsURL)

	require.Equal(t, http.StatusOK, response.Code)
	var body struct {
		Data []struct {
			Created int64 `json:"created"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &body))
	require.NotEmpty(t, body.Data)
	for _, model := range body.Data {
		assert.Equal(t, fixture.clock.Now().Unix(), model.Created)
	}
}

// Test flow:
//  1. Commit a height, read the current epoch's participants, move the clock past one block and commit the next height.
//  2. Read again and expect the stored participants and their proof to be read a second time, because the current epoch's data can be rewritten by an upgrade.
func TestDocumentHandlers_CurrentEpochCoreIsKeptForOneBlock(t *testing.T) {
	fixture := newStoreFixture(t, epochParticipantsBackends(false)(t))
	fixture.commit(storeFirstHeight)
	fixture.get(epochParticipantsURL("current"))
	require.Equal(t, 2, fixture.node.count(methodABCIQuery))

	fixture.clock.advance(storeBlockPast)
	fixture.commit(storeSecondHeight)
	response := fixture.get(epochParticipantsURL("current"))

	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	assert.Equal(t, 4, fixture.node.count(methodABCIQuery))
}

// Test flow:
//  1. Commit a height and ask for bridge addresses twice with a chain name outside the accepted pattern.
//  2. Expect both answers to come from the node, so no document is stored for a name the client chose.
//  3. Ask twice with a valid name and expect one node read.
func TestDocumentHandlers_BridgeChainOutsideThePatternIsNotStored(t *testing.T) {
	fixture := newStoreFixture(t, goldenBackends{inference: goldenBridgeInference()})
	fixture.commit(storeFirstHeight)

	fixture.get("/v1/bridge/addresses?chain=" + storeUnboundedChain)
	fixture.get("/v1/bridge/addresses?chain=" + storeUnboundedChain)
	assert.Equal(t, 2, fixture.node.count(methodBridgeAddresses))

	fixture.get("/v1/bridge/addresses?chain=ethereum")
	fixture.get("/v1/bridge/addresses?chain=ethereum")
	assert.Equal(t, 3, fixture.node.count(methodBridgeAddresses))
}
