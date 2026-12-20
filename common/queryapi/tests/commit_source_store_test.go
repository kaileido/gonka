package queryapitest

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	grpctypes "github.com/cosmos/cosmos-sdk/types/grpc"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"

	"common/queryapi"
	"common/queryapi/docs"
	"common/queryapi/gen"
)

const (
	storeFirstHeight  = int64(1000)
	storeSecondHeight = storeFirstHeight + 1
	// storePastEpoch is below goldenCurrentEpoch, so its participants no longer change.
	storePastEpoch = goldenCurrentEpoch - 1
	// storeLifetimePast moves the injected clock beyond the shortest kept scan.
	storeLifetimePast = 2 * time.Second
	// storeSilencePast moves the injected clock beyond the time a committed height is trusted without a newer one.
	storeSilencePast = 2 * time.Minute

	methodEpochInfo           = "EpochInfo"
	methodParticipantsScan    = "ParticipantsWithBalances"
	methodExcluded            = "ExcludedParticipants"
	methodABCIQuery           = "ABCIQuery"
	methodCurrentEpoch        = "GetCurrentEpoch"
	methodBlockByHeight       = "GetBlockByHeight"
	headerBlockHeight         = docs.HeaderBlockHeight
	headerETag                = "ETag"
	headerIfNoneMatch         = "If-None-Match"
	goldenEpochParticipantURL = "/v1/epochs/%s/participants"
)

type storeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *storeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *storeClock) advance(duration time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(duration)
}

type recordedCall struct {
	method       string
	pinnedHeight string
	request      any
}

// recordingConn counts the calls that reach the fake node and keeps the height each was pinned to.
type recordingConn struct {
	grpc.ClientConnInterface
	// beforeInvoke, when set, runs on every call before it reaches the fake node.
	beforeInvoke func(method string)
	mu           sync.Mutex
	calls        []recordedCall
}

func (r *recordingConn) Invoke(ctx context.Context, method string, args, reply any, opts ...grpc.CallOption) error {
	pinned := metadata.ValueFromOutgoingContext(ctx, grpctypes.GRPCBlockHeightHeader)
	call := recordedCall{method: method[strings.LastIndex(method, "/")+1:], request: args}
	if len(pinned) > 0 {
		call.pinnedHeight = pinned[0]
	}
	r.mu.Lock()
	r.calls = append(r.calls, call)
	r.mu.Unlock()
	if r.beforeInvoke != nil {
		r.beforeInvoke(call.method)
	}
	return r.ClientConnInterface.Invoke(ctx, method, args, reply, opts...)
}

func (r *recordingConn) callsTo(method string) []recordedCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	var matching []recordedCall
	for _, call := range r.calls {
		if call.method == method {
			matching = append(matching, call)
		}
	}
	return matching
}

func (r *recordingConn) count(method string) int { return len(r.callsTo(method)) }

// storeFixture is document handlers over fake node data, mounted the way edge-api mounts them.
type storeFixture struct {
	handlers *queryapi.DocumentHandlers
	node     *recordingConn
	clock    *storeClock
	router   *echo.Echo
}

func newStoreFixture(t *testing.T, backends goldenBackends) *storeFixture {
	t.Helper()
	node := &recordingConn{ClientConnInterface: goldenConnection(t, backends)}
	clock := &storeClock{now: time.Date(2026, time.December, 20, 0, 0, 0, 0, time.UTC)}
	handlers := queryapi.NewDocumentHandlers(goldenChain(node), func(height int64) queryapi.ChainClient {
		return docs.NewChainAt(node, height)
	}, clock.Now)
	router := echo.New()
	gen.RegisterHandlers(router, handlers)
	return &storeFixture{handlers: handlers, node: node, clock: clock, router: router}
}

func (f *storeFixture) commit(height int64) { f.handlers.MarkDirty(docs.CommitEvent{Height: height}) }

func (f *storeFixture) get(target string, headers ...string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(http.MethodGet, target, nil)
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	recorder := httptest.NewRecorder()
	f.router.ServeHTTP(recorder, request)
	return recorder
}

// storeRoutes are the routes DocumentHandlers serves from stored documents once a height is committed.
var storeRoutes = map[string]bool{
	"GET /v1/epochs/:epoch":              true,
	"GET /v1/epochs/:epoch/participants": true,
	"GET /v1/participants":               true,

	"GET /v1/models":                   true,
	"GET /v1/pricing":                  true,
	"GET /v1/governance/models":        true,
	"GET /v1/governance/models-legacy": true,
	"GET /v1/restrictions/status":      true,
	"GET /v1/restrictions/exemptions":  true,
	"GET /v1/bridge/addresses":         true,
	"GET /v1/bls/epoch/:id":            true,
	"GET /v1/bls/epochs/:id":           true,
	"GET /v1/poc-batches/:epoch":       true,
}

// Test flow:
//  1. For each case, build document handlers over the same fake chain data as the request-time test and report a committed height.
//  2. Serve the request through the router that mounts the handlers the way edge-api does.
//  3. Compare the status, Content-Type and body byte for byte with the golden file the request-time mode is held to; the file is never written here.
func TestV1ResponseGoldensWithCommitSource(t *testing.T) {
	for _, c := range v1GoldenCases() {
		t.Run(c.goldenName, func(t *testing.T) {
			fixture := newStoreFixture(t, c.backends(t))
			fixture.commit(storeFirstHeight)

			body := strings.NewReader("")
			if c.requestBody != nil {
				body = strings.NewReader(c.requestBody(t))
			}
			request := httptest.NewRequest(c.method(), c.target, body)
			if c.requestBody != nil {
				request.Header.Set(echo.HeaderContentType, echo.MIMEApplicationJSON)
			}
			recorder := httptest.NewRecorder()
			fixture.router.ServeHTTP(recorder, request)

			assert.Equal(t, c.wantStatus, recorder.Code, "status code, body=%s", recorder.Body.String())
			assert.Equal(t, c.wantContentType, recorder.Header().Get(echo.HeaderContentType), "Content-Type")
			if storeRoutes[c.route] && c.wantStatus == http.StatusOK {
				assert.Equal(t, strconv.FormatInt(storeFirstHeight, 10), recorder.Header().Get(headerBlockHeight), "the route must be served from the store")
			}
			got := c.pin(t, recorder.Body.Bytes())
			want, err := os.ReadFile(v1GoldenPath(t, c.fileName()))
			require.NoError(t, err)
			require.Equal(t, string(want), string(got), "body differs from %s", c.fileName())
		})
	}
}

// Test flow:
//  1. Commit a height and ask for /v1/epochs/latest twice.
//  2. Expect one EpochInfo read pinned to that height, the same body, ETag and X-Block-Height both times, and a 304 with no body for the ETag.
//  3. Commit the next height and expect exactly one more read, a new X-Block-Height, and the same ETag because the bytes did not change.
func TestDocumentHandlers_EpochLatestIsBuiltOncePerCommittedHeight(t *testing.T) {
	fixture := newStoreFixture(t, goldenBackends{inference: goldenEpochInference()})
	fixture.commit(storeFirstHeight)

	first := fixture.get("/v1/epochs/latest")
	second := fixture.get("/v1/epochs/latest")

	require.Equal(t, http.StatusOK, first.Code)
	assert.Equal(t, first.Body.String(), second.Body.String())
	assert.Equal(t, 1, fixture.node.count(methodEpochInfo), "the second request at the same height must not read the node")
	assert.Equal(t, strconv.FormatInt(storeFirstHeight, 10), fixture.node.callsTo(methodEpochInfo)[0].pinnedHeight)
	assert.Equal(t, strconv.FormatInt(storeFirstHeight, 10), second.Header().Get(headerBlockHeight))
	etag := first.Header().Get(headerETag)
	require.NotEmpty(t, etag)
	assert.Equal(t, etag, second.Header().Get(headerETag))

	notModified := fixture.get("/v1/epochs/latest", headerIfNoneMatch, etag)
	assert.Equal(t, http.StatusNotModified, notModified.Code)
	assert.Empty(t, notModified.Body.Bytes())
	assert.Equal(t, 1, fixture.node.count(methodEpochInfo))

	fixture.commit(storeSecondHeight)
	third := fixture.get("/v1/epochs/latest")

	assert.Equal(t, 2, fixture.node.count(methodEpochInfo), "a new height must invalidate the document")
	assert.Equal(t, strconv.FormatInt(storeSecondHeight, 10), fixture.node.callsTo(methodEpochInfo)[1].pinnedHeight)
	assert.Equal(t, strconv.FormatInt(storeSecondHeight, 10), third.Header().Get(headerBlockHeight))
	assert.Equal(t, etag, third.Header().Get(headerETag), "the ETag follows the bytes, not the height")
}

// Test flow:
//  1. Serve the epoch handlers before any height is committed.
//  2. Expect the request-time behaviour: a read per request and no X-Block-Height or ETag header.
func TestDocumentHandlers_ServeLikeHandlersBeforeTheFirstCommit(t *testing.T) {
	fixture := newStoreFixture(t, goldenBackends{inference: goldenEpochInference()})

	response := fixture.get("/v1/epochs/latest")

	require.Equal(t, http.StatusOK, response.Code)
	assert.Empty(t, response.Header().Get(headerBlockHeight))
	assert.Empty(t, response.Header().Get(headerETag))
	assert.Empty(t, fixture.node.callsTo(methodEpochInfo)[0].pinnedHeight)
}

// Test flow:
//  1. Commit a height and ask for /v1/epochs/latest, then let the injected clock pass the silence limit with no newer height.
//  2. Expect the next request to read the chain as the request-time handlers do: no X-Block-Height header and no pinned height.
//  3. Commit a newer height and expect the store to serve again.
func TestDocumentHandlers_FallBackToRequestTimeWhenTheSourceGoesSilent(t *testing.T) {
	fixture := newStoreFixture(t, goldenBackends{inference: goldenEpochInference()})
	fixture.commit(storeFirstHeight)
	require.Equal(t, strconv.FormatInt(storeFirstHeight, 10), fixture.get("/v1/epochs/latest").Header().Get(headerBlockHeight))

	fixture.clock.advance(storeSilencePast)
	silent := fixture.get("/v1/epochs/latest")

	require.Equal(t, http.StatusOK, silent.Code)
	assert.Empty(t, silent.Header().Get(headerBlockHeight))
	assert.Empty(t, fixture.node.callsTo(methodEpochInfo)[1].pinnedHeight)

	fixture.commit(storeSecondHeight)
	resumed := fixture.get("/v1/epochs/latest")

	assert.Equal(t, strconv.FormatInt(storeSecondHeight, 10), resumed.Header().Get(headerBlockHeight))
}

// Test flow:
//  1. Commit a height and ask for the current epoch's participants, then the same epoch by number.
//  2. Expect the stored participants and proof to be read once, pinned to the height, and the second request to read nothing.
//  3. Commit the next height and expect the excluded list and the current epoch number to be read again, the stored participants not, and the same ETag.
func TestDocumentHandlers_EpochParticipantsReadTheCoreOnceAndExclusionsPerHeight(t *testing.T) {
	fixture := newStoreFixture(t, epochParticipantsBackends(false)(t))
	fixture.commit(storeFirstHeight)

	current := fixture.get(epochParticipantsURL("current"))
	numbered := fixture.get(epochParticipantsURL(strconv.FormatUint(goldenCurrentEpoch, 10)))

	require.Equal(t, http.StatusOK, current.Code, current.Body.String())
	assert.Equal(t, current.Body.String(), numbered.Body.String(), "current resolves to the numbered epoch's document")
	assert.Equal(t, 2, fixture.node.count(methodABCIQuery), "one read of the value and one with proof")
	valueQuery := fixture.node.callsTo(methodABCIQuery)[0].request.(*cmtservice.ABCIQueryRequest)
	assert.Equal(t, storeFirstHeight, valueQuery.Height, "the value is read at the committed height")
	assert.Equal(t, 1, fixture.node.count(methodExcluded))
	assert.Equal(t, 1, fixture.node.count(methodCurrentEpoch))
	etag := current.Header().Get(headerETag)

	fixture.commit(storeSecondHeight)
	next := fixture.get(epochParticipantsURL("current"))

	require.Equal(t, http.StatusOK, next.Code)
	assert.Equal(t, 2, fixture.node.count(methodABCIQuery), "the stored participants are not read again")
	assert.Equal(t, 1, fixture.node.count(methodBlockByHeight))
	assert.Equal(t, 2, fixture.node.count(methodExcluded), "the excluded list is read once per height")
	assert.Equal(t, 2, fixture.node.count(methodCurrentEpoch))
	assert.Equal(t, etag, next.Header().Get(headerETag))
	assert.Equal(t, strconv.FormatInt(storeSecondHeight, 10), next.Header().Get(headerBlockHeight))
}

// Test flow:
//  1. Commit a height and ask for a past epoch's participants.
//  2. Commit the next height and ask again.
//  3. Expect no read for the second request, because a past epoch's document no longer depends on the height.
func TestDocumentHandlers_PastEpochParticipantsAreSharedByEveryHeight(t *testing.T) {
	fixture := newStoreFixture(t, epochParticipantsBackends(false)(t))
	fixture.commit(storeFirstHeight)
	first := fixture.get(epochParticipantsURL(strconv.FormatUint(storePastEpoch, 10)))
	require.Equal(t, http.StatusOK, first.Code, first.Body.String())
	readsAfterFirst := len(fixture.node.calls)

	fixture.commit(storeSecondHeight)
	second := fixture.get(epochParticipantsURL(strconv.FormatUint(storePastEpoch, 10)))

	assert.Equal(t, first.Body.String(), second.Body.String())
	assert.Equal(t, readsAfterFirst+1, len(fixture.node.calls), "only the current epoch number is read at the new height")
	assert.Equal(t, 1, fixture.node.count(methodExcluded))
}

// Test flow:
//  1. Commit a height and ask for /v1/participants twice, then commit the next height and ask again.
//  2. Expect one scan of two pages: the list keeps its scan-cost lifetime across heights.
//  3. Move the injected clock past that lifetime and expect a second scan pinned to the latest height.
func TestDocumentHandlers_ParticipantsKeepTheirScanLifetimeAcrossHeights(t *testing.T) {
	fixture := newStoreFixture(t, goldenBackends{inference: goldenParticipantsInference()})
	fixture.commit(storeFirstHeight)

	first := fixture.get("/v1/participants")
	fixture.get("/v1/participants")
	fixture.commit(storeSecondHeight)
	fixture.get("/v1/participants")

	require.Equal(t, http.StatusOK, first.Code)
	assert.Equal(t, 2, fixture.node.count(methodParticipantsScan))
	assert.Equal(t, strconv.FormatInt(storeFirstHeight, 10), first.Header().Get(headerBlockHeight))

	fixture.clock.advance(storeLifetimePast)
	refreshed := fixture.get("/v1/participants")

	assert.Equal(t, 4, fixture.node.count(methodParticipantsScan))
	assert.Equal(t, strconv.FormatInt(storeSecondHeight, 10), refreshed.Header().Get(headerBlockHeight))
}

// Test flow:
//  1. Commit a height and ask for an epoch with an id that is not a number, and for epoch zero.
//  2. Expect 400 for both and no read of the node.
func TestDocumentHandlers_RefuseBadEpochIdsBeforeAnyRead(t *testing.T) {
	fixture := newStoreFixture(t, epochParticipantsBackends(false)(t))
	fixture.commit(storeFirstHeight)

	assert.Equal(t, http.StatusBadRequest, fixture.get(epochParticipantsURL("abc")).Code)
	assert.Equal(t, http.StatusBadRequest, fixture.get(epochParticipantsURL("0")).Code)
	assert.Empty(t, fixture.node.calls)
}

func epochParticipantsURL(epoch string) string {
	return strings.Replace(goldenEpochParticipantURL, "%s", epoch, 1)
}
