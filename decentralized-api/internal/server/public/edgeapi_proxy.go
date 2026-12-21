package public

import (
	"common/logging"
	"common/queryapi/gen"
	"common/queryapi/v2api"
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/productscience/inference/x/inference/types"
)

const (
	edgeAPIRequestTimeout     = 60 * time.Second
	edgeAPIDialTimeout        = 5 * time.Second
	edgeAPIIdleConnTimeout    = 90 * time.Second
	edgeAPIEventsPath         = "/v2/events"
	edgeAPIUnavailableMessage = "edge-api is unavailable"
	edgeAPITimeoutMessage     = "edge-api did not answer in time"
)

// edgeAPIForwardedRequestHeaders are the only request headers sent on to edge-api; credentials and cookies mean nothing to it.
var edgeAPIForwardedRequestHeaders = []string{"Accept", "Accept-Encoding", "Content-Type", "If-None-Match", "Last-Event-ID"}

// edgeAPIV2Paths are the /v2 routes dapi publishes for edge-api, as echo patterns; /v2/participants/:address stays dapi's own and /v2/poc/batches stays private.
var edgeAPIV2Paths = []string{
	"/v2/status",
	"/v2/versions",
	"/v2/epochs/current",
	"/v2/epochs/:epoch/participants",
	"/v2/participants",
	"/v2/models",
	"/v2/pricing",
	"/v2/governance/models",
	"/v2/restrictions",
	"/v2/restrictions/exemptions",
	"/v2/restrictions/exemptions/:id/usage/:account",
	"/v2/bridge/addresses",
	"/v2/bls/epochs/:id",
	"/v2/bls/signatures/:id",
	edgeAPIEventsPath,
}

// edgeAPIProxy sends a request to edge-api and returns its status, headers and body unchanged.
type edgeAPIProxy struct {
	proxy *httputil.ReverseProxy
	now   func() time.Time
}

// newEdgeAPIProxy builds the proxy for the edge-api base URL, flushing after every write so an event reaches the client when edge-api sends it; now sets the deadline of every route but the event stream.
func newEdgeAPIProxy(baseURL string, now func() time.Time) (*edgeAPIProxy, error) {
	target, err := url.Parse(baseURL)
	if err != nil {
		return nil, err
	}
	transport := &http.Transport{
		DialContext:           (&net.Dialer{Timeout: edgeAPIDialTimeout}).DialContext,
		DisableCompression:    true,
		ResponseHeaderTimeout: edgeAPIRequestTimeout,
		IdleConnTimeout:       edgeAPIIdleConnTimeout,
	}
	return &edgeAPIProxy{
		now: now,
		proxy: &httputil.ReverseProxy{
			Transport:     transport,
			FlushInterval: -1,
			Rewrite: func(request *httputil.ProxyRequest) {
				request.SetURL(target)
				request.Out.Header = http.Header{}
				for _, name := range edgeAPIForwardedRequestHeaders {
					if values := request.In.Header.Values(name); len(values) > 0 {
						request.Out.Header[name] = values
					}
				}
			},
			ErrorHandler: writeEdgeAPIFailure,
		},
	}, nil
}

// forward serves the request from edge-api; the event stream has no deadline and no write timeout.
func (p *edgeAPIProxy) forward(c echo.Context) error {
	request := c.Request()
	if request.URL.Path == edgeAPIEventsPath {
		// An error means the writer has no deadline to clear.
		_ = http.NewResponseController(c.Response()).SetWriteDeadline(time.Time{})
	} else {
		ctx, cancel := context.WithDeadline(request.Context(), p.now().Add(edgeAPIRequestTimeout))
		defer cancel()
		request = request.WithContext(ctx)
	}
	p.proxy.ServeHTTP(c.Response(), request)
	return nil
}

// writeEdgeAPIFailure answers a failed forward: problem+json under /v2 like edge-api itself, a plain JSON error elsewhere.
func writeEdgeAPIFailure(writer http.ResponseWriter, request *http.Request, err error) {
	var timeoutError net.Error
	status, message := http.StatusBadGateway, edgeAPIUnavailableMessage
	if errors.As(err, &timeoutError) && timeoutError.Timeout() {
		status, message = http.StatusGatewayTimeout, edgeAPITimeoutMessage
	}
	if !errors.Is(err, context.Canceled) {
		logging.Warn("edge-api request failed", types.Server, "path", request.URL.Path, "status", status, "error", err)
	}
	contentType, body := echo.MIMEApplicationJSON, any(map[string]string{"error": message})
	if strings.HasPrefix(request.URL.Path, v2api.PathPrefix) {
		contentType = v2api.MIMEProblem
		body = v2api.Problem{Type: v2api.ProblemType, Title: http.StatusText(status), Status: status, Code: v2api.CodeUpstreamUnavailable, Detail: message}
	}
	writer.Header().Set(echo.HeaderContentType, contentType)
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(body)
}

// mountEdgeAPIV2Routes publishes the /v2 routes edge-api serves.
func mountEdgeAPIV2Routes(e *echo.Echo, proxy *edgeAPIProxy) {
	for _, path := range edgeAPIV2Paths {
		e.GET(path, proxy.forward)
	}
}

// edgeAPIForwarder answers every generated /v1 route by forwarding it to edge-api.
type edgeAPIForwarder struct {
	proxy *edgeAPIProxy
}

var _ gen.ServerInterface = edgeAPIForwarder{}

func (f edgeAPIForwarder) GetBLSEpoch(ctx echo.Context, _ gen.Uint64) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetBLSEpochs(ctx echo.Context, _ gen.Uint64) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetBLSSignature(ctx echo.Context, _ string) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetBridgeAddresses(ctx echo.Context, _ gen.GetBridgeAddressesParams) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) DebugPubKeyToAddr(ctx echo.Context, _ string) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) DebugVerifyBlockSignatures(ctx echo.Context, _ gen.Int64) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetEpoch(ctx echo.Context, _ string) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetEpochParticipants(ctx echo.Context, _ string) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetGovernanceModels(ctx echo.Context) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetGovernanceModelsLegacy(ctx echo.Context) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetModels(ctx echo.Context) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetParticipants(ctx echo.Context) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetParticipant(ctx echo.Context, _ string) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetPoCBatches(ctx echo.Context, _ gen.Int64) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetPricing(ctx echo.Context) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetRestrictionsExemptions(ctx echo.Context) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetRestrictionsExemptionUsage(ctx echo.Context, _ string, _ string) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetRestrictionsStatus(ctx echo.Context) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) GetStatus(ctx echo.Context) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) PostVerifyBlock(ctx echo.Context) error {
	return f.proxy.forward(ctx)
}

func (f edgeAPIForwarder) PostVerifyProof(ctx echo.Context) error {
	return f.proxy.forward(ctx)
}

// GetVersions is dapi's own route, never forwarded.
func (f edgeAPIForwarder) GetVersions(echo.Context) error {
	return echo.ErrNotFound
}
