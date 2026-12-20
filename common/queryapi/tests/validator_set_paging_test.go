package queryapitest

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/cometbft/cometbft/crypto/ed25519"
	cometproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	codectypes "github.com/cosmos/cosmos-sdk/codec/types"
	cosmosed25519 "github.com/cosmos/cosmos-sdk/crypto/keys/ed25519"
	"github.com/cosmos/cosmos-sdk/types/query"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type pagedValidatorsComet struct {
	*stubEpochParticipantsComet
	size int

	mu      sync.Mutex
	offsets []uint64
}

func newPagedValidatorsComet(size int) *pagedValidatorsComet {
	return &pagedValidatorsComet{stubEpochParticipantsComet: &stubEpochParticipantsComet{withValidators: true}, size: size}
}

func (s *pagedValidatorsComet) GetValidatorSetByHeight(_ context.Context, req *cmtservice.GetValidatorSetByHeightRequest) (*cmtservice.GetValidatorSetByHeightResponse, error) {
	offset, limit := uint64(0), uint64(100)
	if req.Pagination != nil {
		offset = req.Pagination.Offset
		if req.Pagination.Limit > 0 && req.Pagination.Limit < limit {
			limit = req.Pagination.Limit
		}
	}
	s.mu.Lock()
	s.offsets = append(s.offsets, offset)
	s.mu.Unlock()
	if offset > uint64(s.size) || (offset == uint64(s.size) && s.size > 0) {
		return nil, fmt.Errorf("page %d is past the end of %d validators", offset/limit+1, s.size)
	}

	end := min(offset+limit, uint64(s.size))
	validators := make([]*cmtservice.Validator, 0, end-offset)
	for i := offset; i < end; i++ {
		key := make([]byte, 32)
		copy(key, fmt.Sprintf("validator-key-%d", i))
		anyKey, err := codectypes.NewAnyWithValue(&cosmosed25519.PubKey{Key: key})
		if err != nil {
			return nil, err
		}
		validators = append(validators, &cmtservice.Validator{PubKey: anyKey, VotingPower: 1})
	}
	return &cmtservice.GetValidatorSetByHeightResponse{
		Validators: validators,
		Pagination: &query.PageResponse{Total: uint64(s.size)},
	}, nil
}

func (s *pagedValidatorsComet) GetBlockByHeight(_ context.Context, req *cmtservice.GetBlockByHeightRequest) (*cmtservice.GetBlockByHeightResponse, error) {
	return &cmtservice.GetBlockByHeightResponse{
		SdkBlock: &cmtservice.Block{
			Header:     cmtservice.Header{ChainID: "gonka-1", Height: req.Height},
			LastCommit: &cometproto.Commit{},
		},
	}, nil
}

func (s *pagedValidatorsComet) requestedOffsets() []uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]uint64(nil), s.offsets...)
}

// Test flow:
//  1. Serve 150 validators in SDK-style pages of 100.
//  2. Ask for the epoch participants.
//  3. Expect all 150 validators in the body, read with offsets 0 and 100.
func TestGetEpochParticipants_ReadsEveryValidatorPage(t *testing.T) {
	comet := newPagedValidatorsComet(150)
	h := handlersWithInferenceAndComet(t, &stubEpochParticipantsInference{}, comet)

	ctx, rec := echoContext(t, http.MethodGet, "/v1/epochs/1/participants")
	require.NoError(t, h.GetEpochParticipants(ctx, "1"))
	require.Equal(t, http.StatusOK, rec.Code)

	var body struct {
		Validators []json.RawMessage `json:"validators"`
	}
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &body))
	assert.Len(t, body.Validators, 150)
	assert.Equal(t, []uint64{0, 100}, comet.requestedOffsets())
}

// Test flow:
//  1. Serve exactly 100 validators, where the SDK rejects a second page.
//  2. Ask for the epoch participants.
//  3. Expect 200 and one validator request, because Total says the set is complete.
func TestGetEpochParticipants_ExactlyOnePageIsOneRequest(t *testing.T) {
	comet := newPagedValidatorsComet(100)
	h := handlersWithInferenceAndComet(t, &stubEpochParticipantsInference{}, comet)

	ctx, rec := echoContext(t, http.MethodGet, "/v1/epochs/1/participants")
	require.NoError(t, h.GetEpochParticipants(ctx, "1"))
	require.Equal(t, http.StatusOK, rec.Code)
	assert.Equal(t, []uint64{0}, comet.requestedOffsets())
}

// Test flow:
//  1. Serve 1001 validators, one above the cap.
//  2. Ask for the epoch participants.
//  3. Expect an error and no further page requests once Total exceeds the cap.
func TestGetEpochParticipants_ValidatorSetAboveCapIsAnError(t *testing.T) {
	comet := newPagedValidatorsComet(1001)
	h := handlersWithInferenceAndComet(t, &stubEpochParticipantsInference{}, comet)

	ctx, _ := echoContext(t, http.MethodGet, "/v1/epochs/1/participants")
	err := h.GetEpochParticipants(ctx, "1")

	require.Error(t, err)
	assert.Contains(t, err.Error(), "exceeds 1000 validators")
	assert.Equal(t, []uint64{0}, comet.requestedOffsets())
}

// Test flow:
//  1. Serve 150 validators and a block whose empty commit fails verification.
//  2. Call the debug verification route.
//  3. Expect 400 from the failed verification, reached only after both validator pages were read.
func TestDebugVerifyBlockSignatures_ReadsEveryValidatorPage(t *testing.T) {
	comet := newPagedValidatorsComet(150)
	h := handlersWithComet(t, comet)

	ctx, _ := echoContext(t, http.MethodGet, "/v1/debug/verify/100")
	err := h.DebugVerifyBlockSignatures(ctx, 100)

	var httpErr *echo.HTTPError
	require.ErrorAs(t, err, &httpErr)
	assert.Equal(t, http.StatusBadRequest, httpErr.Code)
	assert.Equal(t, []uint64{0, 100}, comet.requestedOffsets())
}

const emptyCommitBlock = `{"header":{"chain_id":"gonka-1","height":2},"last_commit":{"height":1}}`

func verifyBlockContext(t *testing.T, block string, validators []map[string]any) echo.Context {
	t.Helper()
	body, err := json.Marshal(map[string]any{"validators": validators})
	require.NoError(t, err)
	payload := strings.Replace(string(body), "{", `{"block":`+block+",", 1)
	req := httptest.NewRequest(http.MethodPost, "/v1/verify-block", strings.NewReader(payload))
	req.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	return echo.New().NewContext(req, httptest.NewRecorder())
}

func validatorEntry(key []byte) map[string]any {
	return map[string]any{"pub_key": base64.StdEncoding.EncodeToString(key), "voting_power": 1}
}

func distinctValidatorEntries(count int) []map[string]any {
	entries := make([]map[string]any, count)
	for i := range entries {
		key := make([]byte, ed25519.PubKeySize)
		binary.BigEndian.PutUint32(key, uint32(i))
		entries[i] = validatorEntry(key)
	}
	return entries
}

// Test flow:
//  1. Serve 150 ground-truth validators and post a block with no validators of its own.
//  2. Call verify-block.
//  3. Expect 400 from the failed commit check, reached only after both ground-truth pages were read.
func TestPostVerifyBlock_ReadsEveryGroundTruthPage(t *testing.T) {
	comet := newPagedValidatorsComet(150)
	h := handlersWithComet(t, comet)

	err := h.PostVerifyBlock(verifyBlockContext(t, emptyCommitBlock, nil))

	var httpErr *echo.HTTPError
	require.ErrorAs(t, err, &httpErr)
	assert.Equal(t, http.StatusBadRequest, httpErr.Code)
	assert.Contains(t, httpErr.Message, "ground truth block verification failed")
	assert.Equal(t, []uint64{0, 100}, comet.requestedOffsets())
}

// Test flow:
//  1. Post a block with a 31-byte validator key and one with an empty key.
//  2. Call verify-block against a chain that must not be reached.
//  3. Expect 400 for both and no panic from NewValidator on the short key.
func TestPostVerifyBlock_RejectsMalformedValidatorKeys(t *testing.T) {
	cases := map[string][]map[string]any{
		"31-byte key":      {validatorEntry(make([]byte, 31))},
		"empty public key": {validatorEntry(nil)},
	}

	for name, validators := range cases {
		t.Run(name, func(t *testing.T) {
			comet := newPagedValidatorsComet(1)
			h := handlersWithComet(t, comet)

			err := h.PostVerifyBlock(verifyBlockContext(t, emptyCommitBlock, validators))

			var httpErr *echo.HTTPError
			require.ErrorAs(t, err, &httpErr)
			assert.Equal(t, http.StatusBadRequest, httpErr.Code)
			assert.Empty(t, comet.requestedOffsets(), "validation happens before any chain read")
		})
	}
}

// Test flow:
//  1. Post a block with exactly 1000 distinct validators and one with 1001.
//  2. Call verify-block against a one-validator chain.
//  3. Expect 1000 to pass the cap and read the chain, and 1001 to be a 400 "too many validators" with no chain read.
func TestPostVerifyBlock_ValidatorCapBoundary(t *testing.T) {
	t.Run("1000 validators are accepted", func(t *testing.T) {
		comet := newPagedValidatorsComet(1)
		h := handlersWithComet(t, comet)

		err := h.PostVerifyBlock(verifyBlockContext(t, emptyCommitBlock, distinctValidatorEntries(1000)))

		var httpErr *echo.HTTPError
		require.ErrorAs(t, err, &httpErr)
		assert.NotContains(t, httpErr.Message, "too many validators")
		assert.Equal(t, []uint64{0}, comet.requestedOffsets(), "an accepted list proceeds to the ground-truth read")
	})
	t.Run("1001 validators are rejected", func(t *testing.T) {
		comet := newPagedValidatorsComet(1)
		h := handlersWithComet(t, comet)

		err := h.PostVerifyBlock(verifyBlockContext(t, emptyCommitBlock, distinctValidatorEntries(1001)))

		var httpErr *echo.HTTPError
		require.ErrorAs(t, err, &httpErr)
		assert.Equal(t, http.StatusBadRequest, httpErr.Code)
		assert.Contains(t, httpErr.Message, "too many validators")
		assert.Empty(t, comet.requestedOffsets(), "validation happens before any chain read")
	})
}

// Test flow:
//  1. Post a block that makes cometbft panic: duplicate validator keys, a negative voting power, a zero voting power, or no last_commit.
//  2. Call verify-block against a chain that must not be reached.
//  3. Expect a 400 naming the problem and no panic.
func TestPostVerifyBlock_RejectsInputThatWouldPanic(t *testing.T) {
	key := make([]byte, ed25519.PubKeySize)
	withPower := func(power int) map[string]any {
		entry := validatorEntry(key)
		entry["voting_power"] = power
		return entry
	}
	cases := map[string]struct {
		block      string
		validators []map[string]any
		message    string
	}{
		"duplicate validator keys": {emptyCommitBlock, []map[string]any{validatorEntry(key), validatorEntry(key)}, "duplicate public key"},
		"negative voting power":    {emptyCommitBlock, []map[string]any{withPower(-1)}, "voting power must be positive"},
		"zero voting power":        {emptyCommitBlock, []map[string]any{withPower(0)}, "voting power must be positive"},
		"no last_commit":           {`{"header":{"chain_id":"gonka-1","height":2}}`, nil, "no last_commit"},
	}

	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			comet := newPagedValidatorsComet(1)
			h := handlersWithComet(t, comet)

			err := h.PostVerifyBlock(verifyBlockContext(t, tc.block, tc.validators))

			var httpErr *echo.HTTPError
			require.ErrorAs(t, err, &httpErr)
			assert.Equal(t, http.StatusBadRequest, httpErr.Code)
			assert.Contains(t, httpErr.Message, tc.message)
			assert.Empty(t, comet.requestedOffsets(), "validation happens before any chain read")
		})
	}
}
