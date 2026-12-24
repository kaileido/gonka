package queryapitest

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/getkin/kin-openapi/openapi3filter"
	"github.com/getkin/kin-openapi/routers"
	"github.com/getkin/kin-openapi/routers/legacy"
	"github.com/labstack/echo/v4"
	inferencetypes "github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"common/queryapi"
	"common/queryapi/docs"
)

func loadV2Spec(t *testing.T) (*openapi3.T, routers.Router) {
	t.Helper()
	spec, err := openapi3.NewLoader().LoadFromFile(v2SpecPath)
	require.NoError(t, err)
	require.NoError(t, spec.Validate(context.Background()))
	router, err := legacy.NewRouter(spec)
	require.NoError(t, err)
	return spec, router
}

func requireConformsToSpec(t *testing.T, router routers.Router, request *http.Request, status int, header http.Header, body []byte) {
	t.Helper()
	route, pathParams, err := router.FindRoute(request)
	require.NoError(t, err, "the spec has no operation for %s", request.URL.Path)
	input := &openapi3filter.ResponseValidationInput{
		RequestValidationInput: &openapi3filter.RequestValidationInput{Request: request, PathParams: pathParams, Route: route},
		Status:                 status,
		Header:                 header,
		Body:                   io.NopCloser(bytes.NewReader(body)),
		Options:                &openapi3filter.Options{IncludeResponseStatus: true},
	}
	require.NoError(t, openapi3filter.ValidateResponse(context.Background(), input), "body: %s", body)
}

type v2Case struct {
	name        string
	target      string
	backends    func(*testing.T) goldenBackends
	wantStatus  int
	wantProblem string
}

func v2Cases() []v2Case {
	models := inferenceBackends(goldenModelsInference)
	epochs := inferenceBackends(goldenEpochInference)
	accounts := inferenceBackends(goldenAccountsInference)
	bridge := inferenceBackends(goldenBridgeInference)
	poc := inferenceBackends(goldenPocInference)
	participants := inferenceBackends(goldenParticipantsInference)
	return []v2Case{
		{name: "status", target: "/v2/status", backends: models, wantStatus: http.StatusOK},
		{name: "versions", target: "/v2/versions", backends: func(*testing.T) goldenBackends { return goldenBackends{comet: &goldenNodeComet{}} }, wantStatus: http.StatusOK},
		{name: "versions-node-unavailable", target: "/v2/versions", backends: func(*testing.T) goldenBackends {
			return goldenBackends{comet: &goldenNodeComet{failure: unavailable()}}
		}, wantStatus: http.StatusServiceUnavailable, wantProblem: "upstream_unavailable"},
		{name: "epoch", target: "/v2/epochs/current", backends: epochs, wantStatus: http.StatusOK},
		{name: "epoch-confirmation-poc-active", target: "/v2/epochs/current", backends: inferenceBackends(goldenConfirmationEpochInference), wantStatus: http.StatusOK},
		{name: "epoch-participants", target: "/v2/epochs/7/participants", backends: epochParticipantsBackends(false), wantStatus: http.StatusOK},
		{name: "epoch-participants-current", target: "/v2/epochs/current/participants", backends: epochParticipantsBackends(false), wantStatus: http.StatusOK},
		{name: "epoch-participants-with-proof", target: "/v2/epochs/7/participants?proof=true", backends: epochParticipantsBackends(false), wantStatus: http.StatusOK},
		{name: "epoch-participants-with-signed-header", target: "/v2/epochs/7/participants?proof=true", backends: signedEpochParticipantsBackends, wantStatus: http.StatusOK},
		{name: "epoch-participants-not-found", target: "/v2/epochs/7/participants", backends: epochParticipantsBackends(true), wantStatus: http.StatusNotFound, wantProblem: "not_found"},
		{name: "epoch-participants-invalid-epoch", target: "/v2/epochs/abc/participants", backends: epochParticipantsBackends(false), wantStatus: http.StatusBadRequest, wantProblem: "invalid_argument"},
		{name: "epoch-participants-invalid-proof", target: "/v2/epochs/7/participants?proof=maybe", backends: epochParticipantsBackends(false), wantStatus: http.StatusBadRequest, wantProblem: "invalid_argument"},
		{name: "participants", target: "/v2/participants", backends: participants, wantStatus: http.StatusOK},
		{name: "participants-first-page", target: "/v2/participants?limit=1", backends: participants, wantStatus: http.StatusOK},
		{name: "participants-limit-too-large", target: "/v2/participants?limit=501", backends: participants, wantStatus: http.StatusBadRequest, wantProblem: "invalid_argument"},
		{name: "participants-bad-cursor", target: "/v2/participants?cursor=!", backends: participants, wantStatus: http.StatusBadRequest, wantProblem: "invalid_argument"},
		{name: "participant", target: "/v2/participants/gonka1participantone", backends: accounts, wantStatus: http.StatusOK},
		{name: "participant-not-found", target: "/v2/participants/gonka1unknown", backends: accounts, wantStatus: http.StatusNotFound, wantProblem: "not_found"},
		{name: "models", target: "/v2/models", backends: models, wantStatus: http.StatusOK},
		{name: "models-chain-unavailable", target: "/v2/models", backends: inferenceBackends(failingInference), wantStatus: http.StatusServiceUnavailable, wantProblem: "upstream_unavailable"},
		{name: "pricing", target: "/v2/pricing", backends: models, wantStatus: http.StatusOK},
		{name: "governance-models", target: "/v2/governance/models", backends: models, wantStatus: http.StatusOK},
		{name: "restrictions", target: "/v2/restrictions", backends: restrictionsBackends(nil), wantStatus: http.StatusOK},
		{name: "restrictions-exemptions", target: "/v2/restrictions/exemptions", backends: restrictionsBackends(nil), wantStatus: http.StatusOK},
		{name: "restrictions-exemption-usage", target: "/v2/restrictions/exemptions/exemption-one/usage/gonka1from", backends: restrictionsBackends(nil), wantStatus: http.StatusOK},
		{name: "bridge-addresses", target: "/v2/bridge/addresses?chain=ethereum", backends: bridge, wantStatus: http.StatusOK},
		{name: "bridge-addresses-empty", target: "/v2/bridge/addresses?chain=ethereum", backends: inferenceBackends(func() *goldenInference { return &goldenInference{} }), wantStatus: http.StatusOK},
		{name: "bridge-addresses-bad-chain", target: "/v2/bridge/addresses?chain=Bad_Chain", backends: bridge, wantStatus: http.StatusBadRequest, wantProblem: "invalid_argument"},
		{name: "bls-epoch", target: "/v2/bls/epochs/7", backends: blsBackends(nil), wantStatus: http.StatusOK},
		{name: "bls-epoch-chain-unavailable", target: "/v2/bls/epochs/7", backends: blsBackends(unavailable()), wantStatus: http.StatusServiceUnavailable, wantProblem: "upstream_unavailable"},
		{name: "bls-epoch-unknown", target: "/v2/bls/epochs/7", backends: blsBackends(chainNotFound()), wantStatus: http.StatusNotFound, wantProblem: "not_found"},
		{name: "bls-epoch-zero", target: "/v2/bls/epochs/0", backends: blsBackends(nil), wantStatus: http.StatusBadRequest, wantProblem: "invalid_argument"},
		{name: "bls-signature-completed", target: "/v2/bls/signatures/0a0b0c", backends: blsBackends(nil), wantStatus: http.StatusOK},
		{name: "bls-signature-pending", target: "/v2/bls/signatures/0d0e0f", backends: blsBackends(nil), wantStatus: http.StatusOK},
		{name: "bls-signature-not-found", target: "/v2/bls/signatures/ffffff", backends: blsBackends(nil), wantStatus: http.StatusOK},
		{name: "bls-signature-invalid-id", target: "/v2/bls/signatures/not-hex", backends: blsBackends(nil), wantStatus: http.StatusBadRequest, wantProblem: "invalid_argument"},
		{name: "poc-batches", target: "/v2/poc/batches?height=1000", backends: poc, wantStatus: http.StatusOK},
		{name: "poc-batches-not-found", target: "/v2/poc/batches?height=2000", backends: poc, wantStatus: http.StatusNotFound, wantProblem: "not_found"},
		{name: "poc-batches-invalid-height", target: "/v2/poc/batches?height=abc", backends: poc, wantStatus: http.StatusBadRequest, wantProblem: "invalid_argument"},
	}
}

// Test flow:
//  1. For every /v2 case, build the /v2 routes over the fake chain, report a committed height and serve the request.
//  2. Check the status, and for an error the problem type and the problem+json content type.
//  3. Validate the status, the headers and the body against openapi.v2.yaml with kin-openapi.
func TestV2ResponsesConformToTheSpec(t *testing.T) {
	_, router := loadV2Spec(t)
	for _, c := range v2Cases() {
		t.Run(c.name, func(t *testing.T) {
			fixture := newV2Fixture(t, c.backends(t))
			fixture.commit(storeFirstHeight)
			request := newV2Request(t, c.target)
			recorder := fixture.serve(request)
			require.Equal(t, c.wantStatus, recorder.Code, recorder.Body.String())
			if c.wantProblem != "" {
				assert.Equal(t, problemContent, recorder.Header().Get(echo.HeaderContentType))
				var problem map[string]any
				require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
				assert.Equal(t, problemType, problem["type"])
				assert.Equal(t, c.wantProblem, problem["code"])
			} else {
				assert.NotEmpty(t, recorder.Header().Get(headerETag))
				assert.Equal(t, "1000", recorder.Header().Get(headerBlockHeight))
			}
			requireConformsToSpec(t, router, request, recorder.Code, recorder.Header(), recorder.Body.Bytes())
		})
	}
}

// Test flow:
//  1. Serve /v2/governance/models over a model with the tape thresholds the chain stores: a zero exponent, which the chain's JSON omits, and a zero rate.
//  2. Validate the answer against openapi.v2.yaml.
//  3. Expect the answer to carry both thresholds and the spec to list them.
func TestV2GovernanceModelsSpecCoversTapeThresholds(t *testing.T) {
	spec, router := loadV2Spec(t)
	fixture := newV2Fixture(t, goldenBackends{inference: &goldenInference{models: []inferencetypes.Model{{
		Id:              "model-with-thresholds",
		TapeFlipRate:    &inferencetypes.Decimal{},
		TapeEndGapLimit: &inferencetypes.Decimal{Value: 10},
	}}}})
	fixture.commit(storeFirstHeight)
	request := newV2Request(t, "/v2/governance/models")
	recorder := fixture.serve(request)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	requireConformsToSpec(t, router, request, recorder.Code, recorder.Header(), recorder.Body.Bytes())

	var answer struct {
		Data struct {
			Models []map[string]any `json:"models"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &answer))
	require.Len(t, answer.Data.Models, 1)
	response := spec.Components.Schemas["GovernanceModelsResponse"].Value.AllOf[1].Value
	listed := response.Properties["data"].Value.Properties["models"].Value.Items.Value.Properties
	for _, field := range []string{"tape_flip_rate", "tape_end_gap_limit"} {
		assert.Contains(t, answer.Data.Models[0], field)
		assert.Contains(t, listed, field)
	}
}

// Test flow:
//  1. Build /v2 handlers that have no committed height yet, and handlers of commit source none.
//  2. Request a /v2 document route from each, and the event stream from the one of commit source none.
//  3. Expect 503 problem+json with the not_ready code and a detail that names the reason, valid against the spec.
func TestV2AnswersNotReadyBeforeTheFirstCommitAndWithoutACommitSource(t *testing.T) {
	_, router := loadV2Spec(t)
	fixture := newV2Fixture(t, inferenceBackends(goldenModelsInference)(t))
	withoutDocuments := echo.New()
	withoutDocuments.HTTPErrorHandler = fixture.router.HTTPErrorHandler
	queryapi.NewV2Handlers(nil, queryapi.SourceNameNone, docs.SystemClock{}).Register(withoutDocuments)

	targets := map[string][]string{"before the first commit": {"/v2/models"}, "commit source none": {"/v2/models", "/v2/events"}}
	for name, served := range map[string]*echo.Echo{"before the first commit": fixture.router, "commit source none": withoutDocuments} {
		for _, target := range targets[name] {
			request := newV2Request(t, target)
			recorder := httptestServe(served, request)
			require.Equal(t, http.StatusServiceUnavailable, recorder.Code, name+" "+target)
			var problem map[string]any
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
			assert.Equal(t, problemType, problem["type"], name+" "+target)
			assert.Equal(t, "not_ready", problem["code"], name+" "+target)
			assert.NotEmpty(t, problem["detail"])
			requireConformsToSpec(t, router, request, recorder.Code, recorder.Header(), recorder.Body.Bytes())
		}
	}
}

// Test flow:
//  1. Request a /v2 document route before any commit.
//  2. Commit a height, then move the clock past the limit on a silent commit source and request it again.
//  3. Expect 503 not_ready both times, with a detail that says which of the two it is.
func TestV2NotReadyDetailTellsNoHeightFromASilentSource(t *testing.T) {
	_, router := loadV2Spec(t)
	fixture := newV2Fixture(t, inferenceBackends(goldenModelsInference)(t))
	requireNotReady := func(detail string) {
		t.Helper()
		request := newV2Request(t, "/v2/models")
		recorder := fixture.serve(request)
		require.Equal(t, http.StatusServiceUnavailable, recorder.Code)
		var problem map[string]any
		require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &problem))
		assert.Equal(t, "not_ready", problem["code"])
		assert.Equal(t, detail, problem["detail"])
		requireConformsToSpec(t, router, request, recorder.Code, recorder.Header(), recorder.Body.Bytes())
	}

	requireNotReady("no committed height is known yet")
	fixture.commit(storeFirstHeight)
	fixture.clock.advance(time.Minute + time.Second)
	requireNotReady("the commit source has reported no new height for over a minute")
}

// Test flow:
//  1. Read the paths and operations the spec lists and the /v2 routes the handlers register.
//  2. Expect them to be the same set, and no alias or operator route that /v2 leaves out.
//  3. Walk every schema of the spec and expect a type or a composition on each, and a property list on each object that is not a chain-owned message.
func TestV2SpecListsEveryRouteAndTypesEverySchema(t *testing.T) {
	spec, _ := loadV2Spec(t)
	registered := echo.New()
	queryapi.NewV2Handlers(nil, queryapi.SourceNameNone, docs.SystemClock{}).Register(registered)
	routes := map[string]bool{}
	for _, route := range registered.Routes() {
		routes[route.Method+" "+strings.NewReplacer(":epoch", "{epoch}", ":address", "{address}", ":id", "{id}", ":account", "{account}").Replace(route.Path)] = true
	}
	listed := map[string]bool{}
	for path, item := range spec.Paths.Map() {
		for method := range item.Operations() {
			listed[method+" "+path] = true
		}
		assert.NotContains(t, path, "legacy")
		assert.NotContains(t, path, "debug")
		assert.NotContains(t, path, "/bls/epoch/")
	}
	assert.Equal(t, sortedKeys(routes), sortedKeys(listed), "registered /v2 routes against operations in openapi.v2.yaml")

	names := make([]string, 0, len(spec.Components.Schemas))
	for name := range spec.Components.Schemas {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		schema := spec.Components.Schemas[name].Value
		typed := schema.Type != nil || len(schema.AllOf) > 0
		assert.Truef(t, typed, "schema %s has no type", name)
		if schema.Type != nil && schema.Type.Is("object") && len(schema.AllOf) == 0 {
			assert.Truef(t, len(schema.Properties) > 0, "object schema %s lists no properties", name)
		}
	}
}
