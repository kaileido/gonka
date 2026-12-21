package queryapitest

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"
	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/require"

	"common/queryapi"
	"common/queryapi/docs"
	"common/queryapi/v2api"
)

const (
	v2Origin        = "http://localhost:18080"
	v2SpecPath      = "../openapi.v2.yaml"
	v2WaitBound     = 5 * time.Second
	problemContent  = v2api.MIMEProblem
	problemTypeBase = v2api.ProblemTypePrefix
)

// v2Fixture is the /v2 routes over the same fake chain and document handlers the /v1 store tests use.
type v2Fixture struct {
	*storeFixture
	v2         *queryapi.V2Handlers
	eventClock *fakeEventClock
}

func newV2Fixture(t *testing.T, backends goldenBackends) *v2Fixture {
	t.Helper()
	fixture := newStoreFixture(t, withCurrentEpoch(backends))
	clock := newFakeEventClock()
	v2 := queryapi.NewV2Handlers(fixture.handlers, docs.SourceNameCometWebsocket, clock)
	fixture.router.HTTPErrorHandler = v2api.ErrorHandler(fixture.router.DefaultHTTPErrorHandler)
	v2.Register(fixture.router)
	return &v2Fixture{storeFixture: fixture, v2: v2, eventClock: clock}
}

// signedBlockComet answers the block after the epoch's creation height with a commit, as a real node does.
type signedBlockComet struct{ *goldenEpochComet }

func (c signedBlockComet) GetBlockByHeight(ctx context.Context, request *cmtservice.GetBlockByHeightRequest) (*cmtservice.GetBlockByHeightResponse, error) {
	response, err := c.goldenEpochComet.GetBlockByHeight(ctx, request)
	if err != nil {
		return nil, err
	}
	blockID := cmtproto.BlockID{Hash: bytes.Repeat([]byte{0xab}, 32), PartSetHeader: cmtproto.PartSetHeader{Total: 1, Hash: bytes.Repeat([]byte{0xcd}, 32)}}
	response.Block.LastCommit = &cmtproto.Commit{ //nolint:staticcheck // the deprecated Block is the one the epoch builder converts
		Height:  request.Height - 1,
		BlockID: blockID,
		Signatures: []cmtproto.CommitSig{{
			BlockIdFlag:      cmtproto.BlockIDFlagCommit,
			ValidatorAddress: bytes.Repeat([]byte{0x01}, 20),
			Timestamp:        time.Date(2026, time.December, 20, 0, 0, 0, 0, time.UTC),
			Signature:        bytes.Repeat([]byte{0x02}, 64),
		}},
	}
	return response, nil
}

// signedEpochParticipantsBackends is epochParticipantsBackends with a commit on the block that carries the app hash.
func signedEpochParticipantsBackends(t *testing.T) goldenBackends {
	t.Helper()
	return goldenBackends{inference: goldenEpochInference(), comet: signedBlockComet{newGoldenEpochComet(t, false)}}
}

// withCurrentEpoch adds the inference service that answers the current epoch, which every envelope needs, when the case brings none.
func withCurrentEpoch(backends goldenBackends) goldenBackends {
	if backends.inference == nil {
		backends.inference = goldenModelsInference()
	}
	return backends
}

func (f *v2Fixture) serve(request *http.Request) *httptest.ResponseRecorder {
	return httptestServe(f.router, request)
}

func httptestServe(router *echo.Echo, request *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, request)
	return recorder
}

func newV2Request(t *testing.T, target string, headers ...string) *http.Request {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, v2Origin+target, nil)
	require.NoError(t, err)
	for i := 0; i+1 < len(headers); i += 2 {
		request.Header.Set(headers[i], headers[i+1])
	}
	return request
}

// fakeEventClock is the heartbeat clock of a stream: After hands out a channel that fires only when the test fires the clock.
type fakeEventClock struct {
	mu         sync.Mutex
	waiting    []chan time.Time
	registered chan struct{}
}

func newFakeEventClock() *fakeEventClock {
	return &fakeEventClock{registered: make(chan struct{}, 64)}
}

func (c *fakeEventClock) After(time.Duration) <-chan time.Time {
	timer := make(chan time.Time, 1)
	c.mu.Lock()
	c.waiting = append(c.waiting, timer)
	c.mu.Unlock()
	select {
	case c.registered <- struct{}{}:
	default:
	}
	return timer
}

// waitForTimer blocks until a stream asked for a heartbeat timer.
func (c *fakeEventClock) waitForTimer(t *testing.T) {
	t.Helper()
	select {
	case <-c.registered:
	case <-time.After(v2WaitBound):
		t.Fatal("the stream did not ask for a heartbeat timer")
	}
}

// fire makes every timer handed out so far fire once.
func (c *fakeEventClock) fire() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, timer := range c.waiting {
		timer <- time.Time{}
	}
	c.waiting = nil
}
