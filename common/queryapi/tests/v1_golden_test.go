package queryapitest

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"testing"

	comettypes "github.com/cometbft/cometbft/types"
	"github.com/labstack/echo/v4"
	blstypes "github.com/productscience/inference/x/bls/types"
	inferencetypes "github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"common/queryapi/gen"
)

var updateV1Goldens = flag.Bool("update", false, "rewrite the testdata/v1 golden files from the current handler output")

const (
	v1GoldenDirectory  = "v1"
	v1GoldenRegenerate = "go test ./queryapi/tests -run TestV1ResponseGoldens -update"

	jsonContent = echo.MIMEApplicationJSON
	textContent = echo.MIMETextPlainCharsetUTF8
	noContent   = ""
)

// v1GoldenCase is one request to a /v1 route and the response it must keep returning.
type v1GoldenCase struct {
	// goldenName is the file name of the recorded body, without the extension.
	goldenName string
	// route is the method and the pattern the router registers, as Echo lists it.
	route           string
	target          string
	requestBody     func(t *testing.T) string
	wantStatus      int
	wantContentType string
	backends        func(t *testing.T) goldenBackends
	// pinned lists the response fields that hold the wall clock and are replaced before comparing.
	pinned []pinnedField
}

// pinnedField replaces a field that holds the wall clock with a fixed placeholder.
type pinnedField struct {
	name        string
	expression  *regexp.Regexp
	placeholder string
}

// The handlers read time.Now() for these two fields and take no clock, so only these fields are replaced.
var (
	modelsCreatedField     = pinnedField{name: "created", expression: regexp.MustCompile(`"created":[0-9]+`), placeholder: `"created":0`}
	versionsTimestampField = pinnedField{name: "timestamp", expression: regexp.MustCompile(`"timestamp":"[^"]*"`), placeholder: `"timestamp":"pinned"`}
)

func (c v1GoldenCase) method() string { return strings.SplitN(c.route, " ", 2)[0] }

func (c v1GoldenCase) fileName() string {
	if c.wantContentType == jsonContent {
		return c.goldenName + ".json"
	}
	return c.goldenName + ".txt"
}

func (c v1GoldenCase) pin(t *testing.T, body []byte) []byte {
	t.Helper()
	for _, field := range c.pinned {
		require.Truef(t, field.expression.Match(body), "pinned field %q not found in the response of %s", field.name, c.goldenName)
		body = field.expression.ReplaceAll(body, []byte(field.placeholder))
	}
	return body
}

func v1GoldenPath(t *testing.T, name string) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	return filepath.Join(filepath.Dir(file), "testdata", v1GoldenDirectory, name)
}

// serveV1 sends the request through a router that mounts the handlers the way edge-api does, with Echo's default error handler.
func serveV1(t *testing.T, c v1GoldenCase) *httptest.ResponseRecorder {
	t.Helper()
	router := echo.New()
	gen.RegisterHandlers(router, goldenHandlers(t, c.backends(t)))

	var requestBody *strings.Reader
	if c.requestBody != nil {
		requestBody = strings.NewReader(c.requestBody(t))
	} else {
		requestBody = strings.NewReader("")
	}
	request := httptest.NewRequest(c.method(), c.target, requestBody)
	if c.requestBody != nil {
		request.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
	}
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func noBackends(*testing.T) goldenBackends { return goldenBackends{} }

func inferenceBackends(build func() *goldenInference) func(*testing.T) goldenBackends {
	return func(*testing.T) goldenBackends { return goldenBackends{inference: build()} }
}

func unavailable() error { return status.Error(codes.Unavailable, goldenUnavailableError) }

func failingInference() *goldenInference { return &goldenInference{failure: unavailable()} }

// Test flow:
//  1. For each case, build fresh Handlers over fixed fake chain data and serve the request through the router.
//  2. Check the status code and the Content-Type header.
//  3. Compare the body byte for byte with its golden file, or rewrite the file when -update is set.
func TestV1ResponseGoldens(t *testing.T) {
	for _, c := range v1GoldenCases() {
		t.Run(c.goldenName, func(t *testing.T) {
			recorder := serveV1(t, c)

			assert.Equal(t, c.wantStatus, recorder.Code, "status code, body=%s", recorder.Body.String())
			assert.Equal(t, c.wantContentType, recorder.Header().Get(echo.HeaderContentType), "Content-Type")
			got := c.pin(t, recorder.Body.Bytes())

			path := v1GoldenPath(t, c.fileName())
			if *updateV1Goldens {
				require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
				require.NoError(t, os.WriteFile(path, got, 0o644))
				return
			}
			want, err := os.ReadFile(path)
			require.NoErrorf(t, err, "golden file %s cannot be read; create it with: %s", path, v1GoldenRegenerate)
			if !bytes.Equal(want, got) {
				t.Fatalf("body differs from %s\nwant: %q\ngot:  %q\nrewrite it with: %s", path, want, got, v1GoldenRegenerate)
			}
		})
	}
}

// Test flow:
//  1. List every route the generated router registers and every route and golden file the cases name.
//  2. Expect each registered route to have a case, each case to name a registered route, and the golden directory to hold exactly the case files.
func TestV1GoldenCasesCoverEveryRoute(t *testing.T) {
	router := echo.New()
	gen.RegisterHandlers(router, newHandlers(&fakeChain{}))
	registered := map[string]bool{}
	for _, route := range router.Routes() {
		registered[route.Method+" "+route.Path] = true
	}

	covered := map[string]bool{}
	files := map[string]bool{}
	for _, c := range v1GoldenCases() {
		covered[c.route] = true
		require.Falsef(t, files[c.fileName()], "two cases write %s", c.fileName())
		files[c.fileName()] = true
	}
	assert.Equal(t, sortedKeys(registered), sortedKeys(covered), "registered routes against routes with a golden case")

	entries, err := os.ReadDir(v1GoldenPath(t, ""))
	require.NoErrorf(t, err, "golden directory cannot be read; create it with: %s", v1GoldenRegenerate)
	onDisk := map[string]bool{}
	for _, entry := range entries {
		onDisk[entry.Name()] = true
	}
	assert.Equal(t, sortedKeys(files), sortedKeys(onDisk), "golden files named by the cases against files on disk")
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func v1GoldenCases() []v1GoldenCase {
	cases := []v1GoldenCase{
		{goldenName: "status", route: "GET /v1/status", target: "/v1/status", wantStatus: http.StatusOK, wantContentType: jsonContent, backends: noBackends},

		{goldenName: "versions", route: "GET /v1/versions", target: "/v1/versions", wantStatus: http.StatusOK, wantContentType: jsonContent, pinned: []pinnedField{versionsTimestampField},
			backends: func(*testing.T) goldenBackends { return goldenBackends{comet: &goldenNodeComet{}} }},
		{goldenName: "versions-node-unavailable", route: "GET /v1/versions", target: "/v1/versions", wantStatus: http.StatusInternalServerError, wantContentType: jsonContent,
			backends: func(*testing.T) goldenBackends {
				return goldenBackends{comet: &goldenNodeComet{failure: unavailable()}}
			}},

		{goldenName: "models", route: "GET /v1/models", target: "/v1/models", wantStatus: http.StatusOK, wantContentType: jsonContent, pinned: []pinnedField{modelsCreatedField},
			backends: inferenceBackends(goldenModelsInference)},
		{goldenName: "models-chain-unavailable", route: "GET /v1/models", target: "/v1/models", wantStatus: http.StatusServiceUnavailable, wantContentType: jsonContent,
			backends: inferenceBackends(failingInference)},
		{goldenName: "governance-models", route: "GET /v1/governance/models", target: "/v1/governance/models", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: inferenceBackends(goldenModelsInference)},
		{goldenName: "governance-models-chain-unavailable", route: "GET /v1/governance/models", target: "/v1/governance/models", wantStatus: http.StatusServiceUnavailable, wantContentType: jsonContent,
			backends: inferenceBackends(failingInference)},
		{goldenName: "governance-models-legacy", route: "GET /v1/governance/models-legacy", target: "/v1/governance/models-legacy", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: inferenceBackends(goldenModelsInference)},
		{goldenName: "governance-models-legacy-chain-unavailable", route: "GET /v1/governance/models-legacy", target: "/v1/governance/models-legacy", wantStatus: http.StatusServiceUnavailable, wantContentType: jsonContent,
			backends: inferenceBackends(failingInference)},
		{goldenName: "pricing", route: "GET /v1/pricing", target: "/v1/pricing", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: inferenceBackends(goldenModelsInference)},
		{goldenName: "pricing-chain-unavailable", route: "GET /v1/pricing", target: "/v1/pricing", wantStatus: http.StatusServiceUnavailable, wantContentType: jsonContent,
			backends: inferenceBackends(failingInference)},

		{goldenName: "participants", route: "GET /v1/participants", target: "/v1/participants", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: inferenceBackends(goldenParticipantsInference)},
		{goldenName: "participants-chain-unavailable", route: "GET /v1/participants", target: "/v1/participants", wantStatus: http.StatusServiceUnavailable, wantContentType: jsonContent,
			backends: inferenceBackends(failingInference)},
		{goldenName: "participant", route: "GET /v1/participants/:address", target: "/v1/participants/gonka1participantone", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: inferenceBackends(goldenAccountsInference)},
		{goldenName: "participant-not-found", route: "GET /v1/participants/:address", target: "/v1/participants/gonka1unknown", wantStatus: http.StatusNotFound, wantContentType: jsonContent,
			backends: inferenceBackends(goldenAccountsInference)},

		{goldenName: "epoch", route: "GET /v1/epochs/:epoch", target: "/v1/epochs/latest", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: inferenceBackends(goldenEpochInference)},
		{goldenName: "epoch-confirmation-poc-active", route: "GET /v1/epochs/:epoch", target: "/v1/epochs/latest", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: inferenceBackends(goldenConfirmationEpochInference)},
		{goldenName: "epoch-unsupported-id", route: "GET /v1/epochs/:epoch", target: "/v1/epochs/7", wantStatus: http.StatusBadRequest, wantContentType: jsonContent,
			backends: inferenceBackends(goldenEpochInference)},
		{goldenName: "epoch-params-missing", route: "GET /v1/epochs/:epoch", target: "/v1/epochs/latest", wantStatus: http.StatusInternalServerError, wantContentType: jsonContent,
			backends: inferenceBackends(func() *goldenInference {
				inference := goldenEpochInference()
				inference.epochInfo.Params.EpochParams = nil
				return inference
			})},

		{goldenName: "epoch-participants", route: "GET /v1/epochs/:epoch/participants", target: "/v1/epochs/7/participants", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: epochParticipantsBackends(false)},
		{goldenName: "epoch-participants-current", route: "GET /v1/epochs/:epoch/participants", target: "/v1/epochs/current/participants", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: epochParticipantsBackends(false)},
		{goldenName: "epoch-participants-not-found", route: "GET /v1/epochs/:epoch/participants", target: "/v1/epochs/7/participants", wantStatus: http.StatusNotFound, wantContentType: jsonContent,
			backends: epochParticipantsBackends(true)},
		{goldenName: "epoch-participants-invalid-epoch", route: "GET /v1/epochs/:epoch/participants", target: "/v1/epochs/abc/participants", wantStatus: http.StatusBadRequest, wantContentType: jsonContent,
			backends: epochParticipantsBackends(false)},
		{goldenName: "epoch-participants-epoch-zero", route: "GET /v1/epochs/:epoch/participants", target: "/v1/epochs/0/participants", wantStatus: http.StatusBadRequest, wantContentType: jsonContent,
			backends: epochParticipantsBackends(false)},

		{goldenName: "poc-batches", route: "GET /v1/poc-batches/:epoch", target: "/v1/poc-batches/1000", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: inferenceBackends(goldenPocInference)},
		{goldenName: "poc-batches-not-found", route: "GET /v1/poc-batches/:epoch", target: "/v1/poc-batches/2000", wantStatus: http.StatusNotFound, wantContentType: jsonContent,
			backends: inferenceBackends(goldenPocInference)},
		{goldenName: "poc-batches-chain-unavailable", route: "GET /v1/poc-batches/:epoch", target: "/v1/poc-batches/1000", wantStatus: http.StatusInternalServerError, wantContentType: jsonContent,
			backends: inferenceBackends(failingInference)},

		{goldenName: "restrictions-status", route: "GET /v1/restrictions/status", target: "/v1/restrictions/status", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: restrictionsBackends(nil)},
		{goldenName: "restrictions-status-chain-unavailable", route: "GET /v1/restrictions/status", target: "/v1/restrictions/status", wantStatus: http.StatusServiceUnavailable, wantContentType: jsonContent,
			backends: restrictionsBackends(unavailable())},
		{goldenName: "restrictions-exemptions", route: "GET /v1/restrictions/exemptions", target: "/v1/restrictions/exemptions", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: restrictionsBackends(nil)},
		{goldenName: "restrictions-exemption-usage", route: "GET /v1/restrictions/exemptions/:id/usage/:account", target: "/v1/restrictions/exemptions/exemption-one/usage/gonka1from", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: restrictionsBackends(nil)},

		{goldenName: "bls-epoch", route: "GET /v1/bls/epoch/:id", target: "/v1/bls/epoch/7", wantStatus: http.StatusOK, wantContentType: jsonContent, backends: blsBackends(nil)},
		{goldenName: "bls-epoch-chain-unavailable", route: "GET /v1/bls/epoch/:id", target: "/v1/bls/epoch/7", wantStatus: http.StatusInternalServerError, wantContentType: jsonContent, backends: blsBackends(unavailable())},
		{goldenName: "bls-epochs", route: "GET /v1/bls/epochs/:id", target: "/v1/bls/epochs/7", wantStatus: http.StatusOK, wantContentType: jsonContent, backends: blsBackends(nil)},
		{goldenName: "bls-signature-completed", route: "GET /v1/bls/signatures/:request_id", target: "/v1/bls/signatures/0a0b0c", wantStatus: http.StatusOK, wantContentType: jsonContent, backends: blsBackends(nil)},
		{goldenName: "bls-signature-pending", route: "GET /v1/bls/signatures/:request_id", target: "/v1/bls/signatures/0d0e0f", wantStatus: http.StatusOK, wantContentType: jsonContent, backends: blsBackends(nil)},
		{goldenName: "bls-signature-not-found", route: "GET /v1/bls/signatures/:request_id", target: "/v1/bls/signatures/ffffff", wantStatus: http.StatusOK, wantContentType: jsonContent, backends: blsBackends(nil)},
		{goldenName: "bls-signature-invalid-id", route: "GET /v1/bls/signatures/:request_id", target: "/v1/bls/signatures/not-hex", wantStatus: http.StatusBadRequest, wantContentType: jsonContent, backends: blsBackends(nil)},
		{goldenName: "bls-signature-chain-unavailable", route: "GET /v1/bls/signatures/:request_id", target: "/v1/bls/signatures/0a0b0c", wantStatus: http.StatusInternalServerError, wantContentType: jsonContent, backends: blsBackends(unavailable())},

		{goldenName: "bridge-addresses", route: "GET /v1/bridge/addresses", target: "/v1/bridge/addresses?chain=ethereum", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: inferenceBackends(goldenBridgeInference)},
		{goldenName: "bridge-addresses-empty", route: "GET /v1/bridge/addresses", target: "/v1/bridge/addresses?chain=ethereum", wantStatus: http.StatusOK, wantContentType: jsonContent,
			backends: inferenceBackends(func() *goldenInference { return &goldenInference{} })},
		{goldenName: "bridge-addresses-missing-chain", route: "GET /v1/bridge/addresses", target: "/v1/bridge/addresses", wantStatus: http.StatusBadRequest, wantContentType: jsonContent,
			backends: inferenceBackends(goldenBridgeInference)},
		{goldenName: "bridge-addresses-chain-unavailable", route: "GET /v1/bridge/addresses", target: "/v1/bridge/addresses?chain=ethereum", wantStatus: http.StatusInternalServerError, wantContentType: jsonContent,
			backends: inferenceBackends(failingInference)},

		{goldenName: "debug-pubkey-to-addr", route: "GET /v1/debug/pubkey-to-addr/:pubkey", target: "/v1/debug/pubkey-to-addr/Au5ZQav3E36PZpGta2xUa8r9xEEo9Biph3fG5i3qaeSG", wantStatus: http.StatusOK, wantContentType: textContent, backends: noBackends},
		{goldenName: "debug-pubkey-to-addr-invalid", route: "GET /v1/debug/pubkey-to-addr/:pubkey", target: "/v1/debug/pubkey-to-addr/notvalid!!!", wantStatus: http.StatusBadRequest, wantContentType: jsonContent, backends: noBackends},
	}
	return append(cases, verificationGoldenCases()...)
}

var goldenProofValue = []byte("golden active participants")

func goldenAccountsInference() *goldenInference {
	return &goldenInference{accounts: map[string]*inferencetypes.QueryAccountByAddressResponse{
		"gonka1participantone": {Pubkey: "Au5ZQav3E36PZpGta2xUa8r9xEEo9Biph3fG5i3qaeSG", Balance: 5000, Denom: "ngonka"},
	}}
}

func goldenConfirmationEpochInference() *goldenInference {
	inference := goldenEpochInference()
	inference.epochInfo.IsConfirmationPocActive = true
	inference.epochInfo.ActiveConfirmationPocEvent = &inferencetypes.ConfirmationPoCEvent{
		EpochIndex:            goldenCurrentEpoch,
		EventSequence:         2,
		TriggerHeight:         1120,
		GenerationStartHeight: 1125,
		Phase:                 inferencetypes.ConfirmationPoCPhase_CONFIRMATION_POC_GENERATION,
		PocSeedBlockHash:      "00ff",
	}
	return inference
}

func goldenPocInference() *goldenInference {
	return &goldenInference{pocBatches: map[int64]*inferencetypes.QueryPocBatchesForStageResponse{
		1000: {PocBatch: []inferencetypes.PoCBatchesWithParticipants{{
			Participant: "gonka1participantone",
			PubKey:      "Au5ZQav3E36PZpGta2xUa8r9xEEo9Biph3fG5i3qaeSG",
			HexPubKey:   "02ee5941abf7137e8f669a46b6b6c546bcafdc4412f418a98777c6e62dea69e486",
			PocBatch: []inferencetypes.PoCBatch{{
				ParticipantAddress: "gonka1participantone", PocStageStartBlockHeight: 1000, ReceivedAtBlockHeight: 1004,
				Nonces: []int64{1, 2, 3}, Dist: []float64{0.5, 1.25, 2}, BatchId: "batch-one", NodeId: "node-one",
			}},
		}}},
	}}
}

func goldenBridgeInference() *goldenInference {
	return &goldenInference{bridgeAddresses: []inferencetypes.BridgeContractAddress{
		{Id: "bridge-one", ChainId: "ethereum", Address: "0x0000000000000000000000000000000000000001"},
		{Id: "bridge-two", ChainId: "ethereum", Address: "0x0000000000000000000000000000000000000002"},
	}}
}

func epochParticipantsBackends(missing bool) func(*testing.T) goldenBackends {
	return func(t *testing.T) goldenBackends {
		return goldenBackends{inference: goldenEpochInference(), comet: newGoldenEpochComet(t, missing)}
	}
}

func restrictionsBackends(failure error) func(*testing.T) goldenBackends {
	return func(*testing.T) goldenBackends {
		return goldenBackends{restrictions: &goldenRestrictions{failure: failure}}
	}
}

func blsBackends(failure error) func(*testing.T) goldenBackends {
	return func(*testing.T) goldenBackends {
		server := newGoldenBLS(failure)
		server.signingRequests = map[string]*blstypes.ThresholdSigningRequest{
			string([]byte{0x0a, 0x0b, 0x0c}): {
				RequestId: []byte{0x0a, 0x0b, 0x0c}, CurrentEpochId: goldenCurrentEpoch, ChainId: []byte(goldenChainID),
				Data: [][]byte{{0x01}}, MessageHash: []byte{0x02}, Status: blstypes.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_COMPLETED,
				FinalSignature: server.finalSignature, CreatedBlockHeight: 1100, DeadlineBlockHeight: 1200,
			},
			string([]byte{0x0d, 0x0e, 0x0f}): {
				RequestId: []byte{0x0d, 0x0e, 0x0f}, CurrentEpochId: goldenCurrentEpoch, ChainId: []byte(goldenChainID),
				Status: blstypes.ThresholdSigningStatus_THRESHOLD_SIGNING_STATUS_PENDING_SIGNING, CreatedBlockHeight: 1101, DeadlineBlockHeight: 1201,
			},
		}
		return goldenBackends{bls: server}
	}
}

// verificationGoldenCases covers the verify-proof, verify-block and debug/verify routes, whose success needs a validly signed commit.
func verificationGoldenCases() []v1GoldenCase {
	const verifiedHeight = int64(50)
	signer := newGoldenSigner("golden-validator-one")
	stranger := newGoldenSigner("golden-validator-two")
	commitBackends := func(commitSigner, validator goldenSigner) func(*testing.T) goldenBackends {
		return func(t *testing.T) goldenBackends {
			return goldenBackends{comet: newGoldenCommitComet(t, commitSigner, validator, verifiedHeight)}
		}
	}
	verifyBlockBody := func(commitSigner goldenSigner, validators ...goldenSigner) func(*testing.T) string {
		return func(t *testing.T) string {
			block := &comettypes.Block{Header: comettypes.Header{ChainID: goldenChainID, Height: verifiedHeight}, LastCommit: commitSigner.commitFor(t, verifiedHeight)}
			return verifyBlockRequest(t, block, validators)
		}
	}
	return []v1GoldenCase{
		{goldenName: "debug-verify", route: "GET /v1/debug/verify/:height", target: "/v1/debug/verify/50", wantStatus: http.StatusOK, wantContentType: textContent, backends: commitBackends(signer, signer)},
		{goldenName: "debug-verify-invalid-signatures", route: "GET /v1/debug/verify/:height", target: "/v1/debug/verify/50", wantStatus: http.StatusBadRequest, wantContentType: jsonContent, backends: commitBackends(stranger, signer)},
		{goldenName: "debug-verify-block-not-found", route: "GET /v1/debug/verify/:height", target: "/v1/debug/verify/50", wantStatus: http.StatusNotFound, wantContentType: jsonContent,
			backends: func(t *testing.T) goldenBackends {
				comet := newGoldenCommitComet(t, signer, signer, verifiedHeight)
				comet.blockFailed = status.Error(codes.NotFound, "block not found")
				return goldenBackends{comet: comet}
			}},

		{goldenName: "verify-block", route: "POST /v1/verify-block", target: "/v1/verify-block", wantStatus: http.StatusOK, wantContentType: noContent,
			requestBody: verifyBlockBody(signer, signer), backends: commitBackends(signer, signer)},
		{goldenName: "verify-block-supplied-validators-mismatch", route: "POST /v1/verify-block", target: "/v1/verify-block", wantStatus: http.StatusBadRequest, wantContentType: jsonContent,
			requestBody: verifyBlockBody(signer, stranger), backends: commitBackends(signer, signer)},
		{goldenName: "verify-block-ground-truth-mismatch", route: "POST /v1/verify-block", target: "/v1/verify-block", wantStatus: http.StatusBadRequest, wantContentType: jsonContent,
			requestBody: verifyBlockBody(signer, signer), backends: commitBackends(signer, stranger)},
		{goldenName: "verify-block-without-last-commit", route: "POST /v1/verify-block", target: "/v1/verify-block", wantStatus: http.StatusBadRequest, wantContentType: jsonContent,
			requestBody: func(t *testing.T) string {
				return verifyBlockRequest(t, &comettypes.Block{Header: comettypes.Header{ChainID: goldenChainID, Height: verifiedHeight}}, []goldenSigner{signer})
			}, backends: commitBackends(signer, signer)},

		{goldenName: "verify-proof", route: "POST /v1/verify-proof", target: "/v1/verify-proof", wantStatus: http.StatusOK, wantContentType: noContent,
			requestBody: func(t *testing.T) string {
				proof := newGoldenProof(t, goldenCurrentEpoch, goldenProofValue)
				return proof.request(goldenCurrentEpoch, proof.value)
			}, backends: noBackends},
		{goldenName: "verify-proof-rejected", route: "POST /v1/verify-proof", target: "/v1/verify-proof", wantStatus: http.StatusBadRequest, wantContentType: jsonContent,
			requestBody: func(*testing.T) string {
				return `{"epoch":7,"value":"0a0b","app_hash":"0c0d","proof_ops":{"ops":[{"type":"ics23:iavl","key":"a2V5","data":"ZGF0YQ=="}]}}`
			}, backends: noBackends},
		{goldenName: "verify-proof-invalid-app-hash", route: "POST /v1/verify-proof", target: "/v1/verify-proof", wantStatus: http.StatusBadRequest, wantContentType: jsonContent,
			requestBody: func(*testing.T) string {
				return `{"epoch":7,"value":"0a0b","app_hash":"not hex","proof_ops":{"ops":[]}}`
			}, backends: noBackends},
	}
}

// verifyBlockRequest builds the body of POST /v1/verify-block: the block and the validators the caller claims signed it.
func verifyBlockRequest(t *testing.T, block *comettypes.Block, validators []goldenSigner) string {
	t.Helper()
	blockJSON, err := json.Marshal(block)
	require.NoError(t, err)
	entries := make([]map[string]any, len(validators))
	for i, validator := range validators {
		entries[i] = map[string]any{"pub_key": base64.StdEncoding.EncodeToString(validator.publicKey()), "voting_power": 10}
	}
	validatorsJSON, err := json.Marshal(entries)
	require.NoError(t, err)
	return fmt.Sprintf(`{"block":%s,"validators":%s}`, blockJSON, validatorsJSON)
}
