package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"common/chain"
	commonobservability "common/observability"
)

// Test flow:
//  1. Drain a readiness built over a nil chain client, so any chain call panics.
//  2. Serve /readyz.
//  3. Expect 503 with reason draining and no-store caching, without a probe.
func TestReadyz_ReportsDrainingWithoutProbingTheChain(t *testing.T) {
	r := newReadiness(nil, time.Now)
	r.beginDrain()

	rec := serveReadyz(t, r)

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), `"reason":"draining"`)
	assert.Equal(t, "no-store", rec.Header().Get("Cache-Control"))
}

// Test flow:
//  1. Drain a readiness.
//  2. Serve /readyz three times.
//  3. Expect 503 every time.
func TestReadyz_DrainingLatches(t *testing.T) {
	r := newReadiness(nil, time.Now)
	r.beginDrain()

	for i := 0; i < 3; i++ {
		require.Equal(t, http.StatusServiceUnavailable, serveReadyz(t, r).Code)
	}
}

// Test flow:
//  1. Call BeginDrain on a server.
//  2. Serve /readyz through the server.
//  3. Expect 503 with reason draining.
func TestBeginDrain_FlipsReadinessOnTheServer(t *testing.T) {
	srv := New(nil, nil)
	srv.BeginDrain()

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/readyz", nil))

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Contains(t, rec.Body.String(), `"reason":"draining"`)
}

// Test flow:
//  1. Start a /readyz whose chain probe blocks.
//  2. Drain, then release the probe, which succeeds.
//  3. Expect 503 with reason draining, because the drain latch wins over the older probe.
func TestReadyz_DrainWinsAgainstConcurrentChainProbe(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		probeStarted := make(chan struct{})
		releaseProbe := make(chan struct{})
		r := &readiness{now: time.Now, probe: func(context.Context) error {
			close(probeStarted)
			<-releaseProbe
			return nil
		}}
		recorder := httptest.NewRecorder()
		handlerErr := make(chan error, 1)
		go func() {
			ctx := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/readyz", nil), recorder)
			handlerErr <- r.handler(ctx)
		}()

		<-probeStarted
		r.beginDrain()
		close(releaseProbe)

		require.NoError(t, <-handlerErr)
		assert.Equal(t, http.StatusServiceUnavailable, recorder.Code)
		assert.Contains(t, recorder.Body.String(), `"reason":"draining"`)
	})
}

func serveReadyz(t *testing.T, r *readiness) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	c := echo.New().NewContext(httptest.NewRequest(http.MethodGet, "/readyz", nil), rec)
	require.NoError(t, r.handler(c))
	return rec
}

type fakeClock struct {
	mu      sync.Mutex
	current time.Time
}

func newFakeClock(start time.Time) *fakeClock {
	return &fakeClock{current: start}
}

var (
	clockInThePast   = time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)
	clockInTheFuture = time.Date(2100, time.January, 1, 0, 0, 0, 0, time.UTC)
)

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.current
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.current = c.current.Add(d)
}

// Test flow:
//  1. Start one check over an empty cache; its probe blocks.
//  2. Start 7 more checks and wait until each has consulted the clock for the cache age, so each is past its first cache lookup.
//  3. Release the probe.
//  4. Expect one probe and a nil answer for every caller.
func TestCheck_ConcurrentCallersShareOneProbe(t *testing.T) {
	const followers = 7
	synctest.Test(t, func(t *testing.T) {
		var probes atomic.Int32
		probeStarted := make(chan struct{})
		release := make(chan struct{})
		clockReads := make(chan struct{}, 4*followers)
		r := &readiness{
			now: func() time.Time {
				select {
				case clockReads <- struct{}{}:
				default:
				}
				return time.Now()
			},
			probe: func(ctx context.Context) error {
				if probes.Add(1) == 1 {
					close(probeStarted)
				}
				select {
				case <-release:
					return nil
				case <-ctx.Done():
					return ctx.Err()
				}
			},
		}

		var wg sync.WaitGroup
		results := make([]error, followers+1)
		check := func(i int) {
			defer wg.Done()
			results[i] = r.check(context.Background())
		}
		wg.Add(1)
		go check(0)
		<-probeStarted
		for len(clockReads) > 0 {
			<-clockReads
		}
		for i := 1; i <= followers; i++ {
			wg.Add(1)
			go check(i)
		}
		for range followers {
			select {
			case <-clockReads:
			case <-time.After(time.Second):
				t.Fatal("timed out waiting for every follower to read the clock for its first cache lookup")
			}
		}
		close(release)
		wg.Wait()

		require.EqualValues(t, 1, probes.Load(),
			"concurrent checks over one expired cache must share one probe")
		for i, err := range results {
			require.NoError(t, err, "caller %d must ride on the shared probe's answer", i)
		}
	})
}

// Test flow:
//  1. Run a probe that waits for its context, on a fake clock in the past so the deadline is already due.
//  2. Check: expect DeadlineExceeded and a probe deadline of fake now plus the readiness budget.
//  3. Check again at once: expect the cached error and no second probe.
//  4. Advance past the cache TTL and check: expect a second probe.
func TestCheck_ProbeIsBoundedByItsOwnBudget(t *testing.T) {
	clock := newFakeClock(clockInThePast)
	start := clock.now()
	var probes int
	var deadline time.Time
	r := &readiness{now: clock.now, probe: func(ctx context.Context) error {
		probes++
		deadline, _ = ctx.Deadline()
		<-ctx.Done()
		return ctx.Err()
	}}

	require.ErrorIs(t, r.check(context.Background()), context.DeadlineExceeded)
	require.Equal(t, start.Add(readinessTimeout), deadline,
		"the probe must be cut at its own budget")

	require.ErrorIs(t, r.check(context.Background()), context.DeadlineExceeded)
	require.Equal(t, 1, probes, "the verdict is cached: no second probe inside the TTL")

	clock.advance(readinessCacheTTL)
	require.ErrorIs(t, r.check(context.Background()), context.DeadlineExceeded)
	require.Equal(t, 2, probes, "an expired verdict is probed again")
}

// Test flow:
//  1. Serve /readyz on a server whose chain connection counts reads, with the request already cancelled.
//  2. Scrape /metrics.
//  3. Expect the probe's GetNodeInfo read counted under /readyz, and the probe not cancelled by the request.
func TestReadyz_ProbeReadsAreCountedUnderTheRoute(t *testing.T) {
	conn := commonobservability.NewObservedConn(nodeInfoConn{})
	srv := newServer(chain.NewFromConn(conn), nil, time.Now)
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil).WithContext(cancelled)
	rec := httptest.NewRecorder()

	srv.ServeHTTP(rec, req)

	assert.Equal(t, http.StatusOK, rec.Code)
	body := serve(srv, http.MethodGet, "/metrics", "").Body.String()
	assert.Contains(t, body, `edgeapi_node_reads_total{method="GetNodeInfo",route="/readyz"} 1`)
}
