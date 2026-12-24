package queryapitest

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"testing"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const methodAccountByAddress = "AccountByAddress"

const headerXEpochName = "X-Epoch"

type v2Body struct {
	Height int64           `json:"height"`
	Epoch  uint64          `json:"epoch"`
	Data   json.RawMessage `json:"data"`
}

func decodeV2Body(t *testing.T, body []byte) v2Body {
	t.Helper()
	var decoded v2Body
	require.NoError(t, json.Unmarshal(body, &decoded), string(body))
	return decoded
}

// Test flow:
//  1. Commit a height and request /v1/models, then /v2/models.
//  2. Compare the node calls the second request caused and its data with the /v1 body.
//  3. Expect no read beyond the current epoch's number, the envelope's height and epoch, and data equal to the /v1 body.
func TestV2ServesTheDocumentV1ServedWithoutAnotherRead(t *testing.T) {
	fixture := newV2Fixture(t, inferenceBackends(goldenModelsInference)(t))
	fixture.commit(storeFirstHeight)
	v1 := fixture.get("/v1/models")
	require.Equal(t, http.StatusOK, v1.Code)
	callsAfterV1 := len(fixture.node.calls)

	v2 := fixture.serve(newV2Request(t, "/v2/models"))

	require.Equal(t, http.StatusOK, v2.Code)
	for _, call := range fixture.node.calls[callsAfterV1:] {
		assert.Equal(t, methodCurrentEpoch, call.method, "/v2 read the node beyond the epoch number")
	}
	envelope := decodeV2Body(t, v2.Body.Bytes())
	assert.Equal(t, storeFirstHeight, envelope.Height)
	assert.Equal(t, goldenCurrentEpoch, envelope.Epoch)
	assert.JSONEq(t, v1.Body.String(), string(envelope.Data))
	assert.Equal(t, strconv.FormatUint(goldenCurrentEpoch, 10), v2.Header().Get(headerXEpochName))
}

// Test flow:
//  1. Request an epoch's participants from /v1, then from /v2 without and with proof.
//  2. Decode the data of both /v2 answers.
//  3. Expect no read beyond /v1's, no proof members without proof, and with proof the proof, the validators and a signed header that holds the header and commit of the block /v1 returns whole.
func TestV2EpochParticipantsCarryTheProofAndASignedHeaderOnlyWhenAsked(t *testing.T) {
	fixture := newV2Fixture(t, signedEpochParticipantsBackends(t))
	fixture.commit(storeFirstHeight)
	v1 := fixture.get("/v1/epochs/7/participants")
	require.Equal(t, http.StatusOK, v1.Code)
	callsAfterV1 := len(fixture.node.calls)

	plain := fixture.serve(newV2Request(t, "/v2/epochs/7/participants"))
	withProof := fixture.serve(newV2Request(t, "/v2/epochs/7/participants?proof=true"))

	require.Equal(t, http.StatusOK, plain.Code)
	require.Equal(t, http.StatusOK, withProof.Code)
	assert.Len(t, fixture.node.calls, callsAfterV1, "/v2 read the node again")
	assert.Less(t, plain.Body.Len(), v1.Body.Len())

	var plainData map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(decodeV2Body(t, plain.Body.Bytes()).Data, &plainData))
	for _, member := range []string{"proof_ops", "validators", "signed_header", "block"} {
		assert.NotContains(t, plainData, member)
	}

	var v1Data struct {
		Block struct {
			Header     json.RawMessage `json:"header"`
			LastCommit json.RawMessage `json:"last_commit"`
		} `json:"block"`
	}
	require.NoError(t, json.Unmarshal(v1.Body.Bytes(), &v1Data))
	var proofData struct {
		ProofOps     json.RawMessage `json:"proof_ops"`
		Validators   []any           `json:"validators"`
		Block        json.RawMessage `json:"block"`
		SignedHeader struct {
			Header json.RawMessage `json:"header"`
			Commit json.RawMessage `json:"commit"`
		} `json:"signed_header"`
	}
	require.NoError(t, json.Unmarshal(decodeV2Body(t, withProof.Body.Bytes()).Data, &proofData))
	assert.NotEmpty(t, proofData.ProofOps)
	assert.NotEmpty(t, proofData.Validators)
	assert.Nil(t, proofData.Block)
	assert.JSONEq(t, string(v1Data.Block.Header), string(proofData.SignedHeader.Header))
	assert.JSONEq(t, string(v1Data.Block.LastCommit), string(proofData.SignedHeader.Commit))
	assert.NotEqual(t, plain.Header().Get(headerETag), withProof.Header().Get(headerETag))
}

// Test flow:
//  1. Read every participant in one request, then walk the list one participant per page.
//  2. Compare the ids and count the node reads of the scan.
//  3. Commit a later height after the scan's lifetime and request a page with the old cursor, then expect the same ids in order, one scan, and 400 for the old cursor.
func TestV2ParticipantsPagesShareOneHeightAndAStaleCursorIsRefused(t *testing.T) {
	fixture := newV2Fixture(t, inferenceBackends(goldenParticipantsInference)(t))
	fixture.commit(storeFirstHeight)
	type page struct {
		Participants []struct {
			ID string `json:"id"`
		} `json:"participants"`
		NextCursor string `json:"next_cursor"`
	}
	read := func(target string) (page, v2Body, int) {
		recorder := fixture.serve(newV2Request(t, target))
		envelope := decodeV2Body(t, recorder.Body.Bytes())
		var decoded page
		if recorder.Code == http.StatusOK {
			require.NoError(t, json.Unmarshal(envelope.Data, &decoded))
		}
		return decoded, envelope, recorder.Code
	}
	all, _, _ := read("/v2/participants")
	require.GreaterOrEqual(t, len(all.Participants), 2)
	assert.Empty(t, all.NextCursor)
	readsPerScan := fixture.node.count(methodParticipantsScan)

	var walked []string
	var oldCursor string
	for target := "/v2/participants?limit=1"; ; {
		current, envelope, code := read(target)
		require.Equal(t, http.StatusOK, code)
		assert.Equal(t, storeFirstHeight, envelope.Height)
		require.Len(t, current.Participants, 1)
		walked = append(walked, current.Participants[0].ID)
		if current.NextCursor == "" {
			break
		}
		oldCursor = current.NextCursor
		target = "/v2/participants?limit=1&cursor=" + current.NextCursor
	}
	var allIDs []string
	for _, participant := range all.Participants {
		allIDs = append(allIDs, participant.ID)
	}
	assert.Equal(t, allIDs, walked)
	assert.Equal(t, readsPerScan, fixture.node.count(methodParticipantsScan), "a page walk scanned again")

	fixture.commit(storeSecondHeight)
	fixture.clock.advance(storeLifetimePast)
	_, _, code := read("/v2/participants?limit=1&cursor=" + oldCursor)
	assert.Equal(t, http.StatusBadRequest, code)
	assert.Equal(t, 2*readsPerScan, fixture.node.count(methodParticipantsScan))
}

// Test flow:
//  1. Request the current epoch's participants, with and without gzip, and note the ETag.
//  2. Commit the next height, whose document has the same content, and request again with If-None-Match.
//  3. Expect gzip bytes that decode to the plain body, and 304 with the new height in X-Block-Height and no body.
func TestV2ConditionalRequestsAnswer304AtANewHeightAndGzipMatchesThePlainBody(t *testing.T) {
	fixture, _ := epochFixture(t)
	fixture.commit(storeFirstHeight)
	plain := fixture.serve(newV2Request(t, "/v2/epochs/current/participants?proof=true"))
	zipped := fixture.serve(newV2Request(t, "/v2/epochs/current/participants?proof=true", echo.HeaderAcceptEncoding, "gzip"))
	require.Equal(t, http.StatusOK, plain.Code)
	require.Equal(t, "gzip", zipped.Header().Get(echo.HeaderContentEncoding))
	reader, err := gzip.NewReader(bytes.NewReader(zipped.Body.Bytes()))
	require.NoError(t, err)
	decoded, err := io.ReadAll(reader)
	require.NoError(t, err)
	assert.Equal(t, plain.Body.Bytes(), decoded)
	etag := plain.Header().Get(headerETag)
	assert.Contains(t, etag, "W/")

	fixture.commit(storeSecondHeight)
	conditional := fixture.serve(newV2Request(t, "/v2/epochs/current/participants?proof=true", headerIfNoneMatch, etag))

	assert.Equal(t, http.StatusNotModified, conditional.Code)
	assert.Equal(t, strconv.FormatInt(storeSecondHeight, 10), conditional.Header().Get(headerBlockHeight))
	assert.Empty(t, conditional.Body.Bytes())
}

// Test flow:
//  1. Commit a height and request an account through /v2.
//  2. Read the heights the node calls were pinned to.
//  3. Expect every read of the account pinned to the committed height, so the envelope height is the height of the data.
func TestV2KeyedRoutesReadTheNodeAtTheCommittedHeight(t *testing.T) {
	fixture := newV2Fixture(t, inferenceBackends(goldenAccountsInference)(t))
	fixture.commit(storeFirstHeight)

	recorder := fixture.serve(newV2Request(t, "/v2/participants/gonka1participantone"))

	require.Equal(t, http.StatusOK, recorder.Code)
	calls := fixture.node.callsTo(methodAccountByAddress)
	require.Len(t, calls, 1)
	assert.Equal(t, strconv.FormatInt(storeFirstHeight, 10), calls[0].pinnedHeight)
	assert.Equal(t, storeFirstHeight, decodeV2Body(t, recorder.Body.Bytes()).Height)
}
