package server

import (
	"context"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"common/chain"
	"common/queryapi"
	"common/queryapi/docs"
	"common/queryapi/gen"
	"common/queryapi/v2api"
	"edge-api/observability"
)

// Server is the Echo instance plus the readiness state shutdown needs to reach.
type Server struct {
	*echo.Echo

	readiness *readiness
}

const (
	// maxRequestBody is 10 MiB in bytes; Echo reads a bare number as bytes.
	maxRequestBody = "10485760"
	// handlerDeadline must exceed queryapi.MaxCallerWait, so a busy read answers 503 before the deadline can turn it into a 500.
	handlerDeadline = 30 * time.Second
	// readHeaderTimeout drops a client that is slow to send headers; a normal request sends them at once.
	readHeaderTimeout = 5 * time.Second
	// readTimeout covers reading the whole request, headers and body.
	readTimeout = 30 * time.Second
	// writeTimeout closes a connection whose response is not written this long after the request headers were read.
	// It is twice handlerDeadline, so a handler that ends at its deadline still has time to send.
	writeTimeout = 2 * handlerDeadline
	// idleTimeout closes a keep-alive connection that has had no request for this long.
	idleTimeout = 120 * time.Second
)

// New creates the Echo instance with Tier A read-only routes mounted:
//   - GET /healthz — liveness, 200 while the process is up
//   - GET /readyz  — readiness for a health-aware balancer
//   - GET /metrics — Prometheus series, kept off the public proxy
//   - /v1/... (queryapi: status, participants, models, epochs, BLS, etc.)
//   - /v2/... (queryapi: the same documents in an envelope, typed by common/queryapi/openapi.v2.yaml, and the /v2/events stream)
//
// commits delivers the heights the chain commits. With it, the /v1 routes that read the node and repeat per height are served from documents built at the committed height, see common/queryapi/docs/README.md; nil keeps every route reading the chain per request.
func New(chainClient *chain.Client, commits <-chan docs.CommitEvent, options ...Option) *Server {
	return newServer(chainClient, commits, time.Now, options...)
}

// Option changes how the server treats the commit events it is given.
type Option func(*settings)

type settings struct {
	sourceName string
	stream     *queryapi.StreamOptions
}

// WithStreamSource names the commit source as readd and turns on stream invalidation and the shadow check: the source reports the store prefixes each height wrote.
func WithStreamSource(stream queryapi.StreamOptions) Option {
	return func(s *settings) {
		s.sourceName = docs.SourceNameReadd
		s.stream = &stream
	}
}

func newServer(chainClient *chain.Client, commits <-chan docs.CommitEvent, now func() time.Time, options ...Option) *Server {
	chosen := settings{sourceName: docs.SourceNameCometWebsocket}
	for _, option := range options {
		option(&chosen)
	}
	e := echo.New()
	e.HideBanner = true
	e.HidePort = true
	e.Server.ReadHeaderTimeout = readHeaderTimeout
	e.Server.ReadTimeout = readTimeout
	e.Server.WriteTimeout = writeTimeout
	e.Server.IdleTimeout = idleTimeout

	metrics := observability.NewMetrics(now, handlerDeadline)
	e.Use(metrics.Middleware())
	e.Use(middleware.Recover())
	e.Use(observability.EchoMiddleware())
	e.Use(middleware.BodyLimit(maxRequestBody))
	e.Use(handlerDeadlineMiddleware(now))

	ready := newReadiness(chainClient, now)

	e.GET("/healthz", func(c echo.Context) error { return c.String(http.StatusOK, "ok") })
	e.GET("/readyz", ready.handler)
	e.GET("/metrics", metrics.Handler())

	e.HTTPErrorHandler = v2api.ErrorHandler(e.DefaultHTTPErrorHandler)

	var handlers gen.ServerInterface = queryapi.NewHandlers(chainClient)
	var documents *queryapi.DocumentHandlers
	sourceName := queryapi.SourceNameNone
	if commits != nil {
		documents = queryapi.NewDocumentHandlers(chainClient, func(height int64) queryapi.ChainClient {
			return docs.NewChainAt(chainClient.QueryConn(), height)
		}, now)
		sourceName = chosen.sourceName
		handlers = documents
		if chosen.stream != nil {
			stream := *chosen.stream
			stream.Observer = metrics
			shadowContext, stopShadow := context.WithCancel(context.Background())
			stream.Context = shadowContext
			e.Server.RegisterOnShutdown(stopShadow)
			documents.EnableStream(stream)
			metrics.ObserveStreamKinds(documents)
		}
	}
	gen.RegisterHandlers(e, handlers)

	v2 := queryapi.NewV2Handlers(documents, sourceName, docs.SystemClock{})
	v2.Register(e)
	if documents != nil {
		eventsContext, stopEvents := context.WithCancel(context.Background())
		metrics.ObserveEvents(v2.Events())
		e.Server.RegisterOnShutdown(func() {
			stopEvents()
			v2.Events().Close()
		})
		go func() {
			followCommits(commits, documents)
			stopEvents()
			v2.Events().Close()
		}()
		go v2.RunEvents(eventsContext)
	}

	return &Server{Echo: e, readiness: ready}
}

// followCommits tells the documents each committed height until the source closes its channel.
func followCommits(commits <-chan docs.CommitEvent, documents *queryapi.DocumentHandlers) {
	for event := range commits {
		documents.MarkDirty(event)
	}
}

// eventsPath is the one route that is a stream: it has no handler deadline, and its writes carry their own deadlines.
const eventsPath = "/v2/events"

// handlerDeadlineMiddleware bounds the request context that handlers pass to chain reads.
func handlerDeadlineMiddleware(now func() time.Time) echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error {
			req := c.Request()
			if req.URL.Path == eventsPath {
				return next(c)
			}
			ctx, cancel := context.WithDeadline(req.Context(), now().Add(handlerDeadline))
			defer cancel()
			c.SetRequest(req.WithContext(ctx))
			return next(c)
		}
	}
}

// BeginDrain makes /readyz answer 503 while the server keeps accepting and
// serving. Call it before waiting out the announce window, so the balancer stops
// routing here before anything stops being served.
func (s *Server) BeginDrain() { s.readiness.beginDrain() }

// ForceClose cuts remaining connections without waiting for them.
//
// It goes to the http.Server directly rather than through echo.Close, which
// takes the same startupMutex that echo.Shutdown holds for its whole run: an
// escalation through Echo would block until the drain it is meant to interrupt
// has already finished. net/http supports exactly this pairing — Close closes
// live connections while a concurrent Shutdown is still waiting on them.
func (s *Server) ForceClose() error { return s.Server.Close() }
