package observability

import (
	"slices"
	"strconv"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	commonobservability "common/observability"
)

// unmatchedRoute labels requests no route claimed, so a raw URL never becomes a label value.
const unmatchedRoute = "unmatched"

// eventsRoute is the event stream; its duration is the life of a subscription, not a latency.
const eventsRoute = "/v2/events"

// durationBuckets are the histogram bucket bounds in seconds below the handler deadline, from a cache hit to a slow read.
var durationBuckets = []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1, 2.5, 5, 10}

// Metrics owns the edge-api series on a private registry.
// A private registry keeps them out of dapi, which mounts the same queryapi handlers.
type Metrics struct {
	registry         *prometheus.Registry
	requests         *prometheus.CounterVec
	duration         *prometheus.HistogramVec
	nodeReads        *prometheus.CounterVec
	shadowChecks     prometheus.Counter
	shadowMismatches prometheus.Counter
	now              func() time.Time
}

// NewMetrics registers the series; now times each request.
// The top duration bucket is handlerDeadline, the longest a handler can run.
func NewMetrics(now func() time.Time, handlerDeadline time.Duration) *Metrics {
	m := &Metrics{
		registry: prometheus.NewRegistry(),
		requests: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "edgeapi_http_requests_total",
			Help: "HTTP requests by route pattern and status code.",
		}, []string{"route", "code"}),
		duration: prometheus.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "edgeapi_http_duration_seconds",
			Help:    "HTTP request duration by route pattern.",
			Buckets: bucketsUpTo(handlerDeadline),
		}, []string{"route"}),
		nodeReads: prometheus.NewCounterVec(prometheus.CounterOpts{
			Name: "edgeapi_node_reads_total",
			Help: "Node reads by route pattern and gRPC method, one per attempt. " +
				"A read another request's load already started is credited to the route that started it.",
		}, []string{"route", "method"}),
		shadowChecks: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "edgeapi_shadow_checks_total",
			Help: "Stream-served documents rebuilt and compared with the bytes that were served.",
		}),
		shadowMismatches: prometheus.NewCounter(prometheus.CounterOpts{
			Name: "edgeapi_shadow_mismatches_total",
			Help: "Shadow checks whose rebuild differed from the served document; the first of a kind disables stream invalidation for it.",
		}),
		now: now,
	}
	m.registry.MustRegister(m.requests, m.duration, m.nodeReads, m.shadowChecks, m.shadowMismatches)
	return m
}

// ShadowChecked counts one shadow check and, when the rebuild differed, one mismatch.
func (m *Metrics) ShadowChecked(mismatched bool) {
	m.shadowChecks.Inc()
	if mismatched {
		m.shadowMismatches.Inc()
	}
}

// StreamStats is what the documents report about stream invalidation.
type StreamStats interface {
	DisabledKinds() int
}

// ObserveStreamKinds exports how many document kinds the shadow check returned to a rebuild at every height.
func (m *Metrics) ObserveStreamKinds(stats StreamStats) {
	m.registry.MustRegister(prometheus.NewGaugeFunc(prometheus.GaugeOpts{
		Name: "edgeapi_stream_kinds_disabled",
		Help: "Document kinds whose stream invalidation the shadow check turned off.",
	}, func() float64 { return float64(stats.DisabledKinds()) }))
}

// EventStats is what the event hub reports to the metrics.
type EventStats interface {
	Subscribers() int
	Dropped() int64
}

// ObserveEvents exports the open streams and the streams dropped for falling behind.
func (m *Metrics) ObserveEvents(stats EventStats) {
	m.registry.MustRegister(
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{
			Name: "edgeapi_events_subscribers",
			Help: "Open /v2/events streams.",
		}, func() float64 { return float64(stats.Subscribers()) }),
		prometheus.NewCounterFunc(prometheus.CounterOpts{
			Name: "edgeapi_events_dropped_total",
			Help: "/v2/events streams dropped because the client fell behind.",
		}, func() float64 { return float64(stats.Dropped()) }),
	)
}

// bucketsUpTo returns the bounds of durationBuckets below the deadline, then the deadline itself as the top bound.
func bucketsUpTo(deadline time.Duration) []float64 {
	buckets := slices.DeleteFunc(slices.Clone(durationBuckets), func(bound float64) bool { return bound >= deadline.Seconds() })
	return append(buckets, deadline.Seconds())
}

// Middleware counts and times every request and credits its node reads to the route.
// It must be the outermost middleware so it sees panics turned into 500s and the 4xx or 5xx of returned errors.
func (m *Metrics) Middleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			route := c.Path()
			if route == "" {
				route = unmatchedRoute
			}
			req := c.Request()
			ctx := commonobservability.WithNodeReadCounter(req.Context(), func(method string) {
				m.nodeReads.WithLabelValues(route, method).Inc()
			})
			c.SetRequest(req.WithContext(ctx))

			start := m.now()
			err := next(c)
			if err != nil {
				// A returned error has no status until the error handler writes it.
				c.Error(err)
			}
			if route != eventsRoute {
				m.duration.WithLabelValues(route).Observe(m.now().Sub(start).Seconds())
			}
			m.requests.WithLabelValues(route, strconv.Itoa(c.Response().Status)).Inc()
			return nil
		}
	}
}

// Handler serves the registry in the Prometheus text format.
func (m *Metrics) Handler() echo.HandlerFunc {
	handler := promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{})
	return func(c echo.Context) error {
		handler.ServeHTTP(c.Response(), c.Request())
		return nil
	}
}
