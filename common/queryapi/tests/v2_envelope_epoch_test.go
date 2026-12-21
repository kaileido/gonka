package queryapitest

import (
	"net/http"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Test flow:
//  1. Commit a height and read /v2/participants, which stores the list, then commit the next height and read again.
//  2. Expect the stored list to be served at the height it was built at.
//  3. Expect the epoch of the envelope to be read at the newer committed height, not at the older height of the list, which a pruning node can refuse.
func TestV2EnvelopeEpochIsReadAtTheCommittedHeight(t *testing.T) {
	fixture := newV2Fixture(t, goldenBackends{inference: goldenParticipantsInference()})
	fixture.commit(storeFirstHeight)
	fixture.serve(newV2Request(t, "/v2/participants"))
	fixture.commit(storeSecondHeight)

	recorder := fixture.serve(newV2Request(t, "/v2/participants"))

	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	assert.Equal(t, storeFirstHeight, decodeV2Body(t, recorder.Body.Bytes()).Height)
	calls := fixture.node.callsTo(methodCurrentEpoch)
	require.NotEmpty(t, calls)
	assert.Equal(t, strconv.FormatInt(storeSecondHeight, 10), calls[len(calls)-1].pinnedHeight)
}
