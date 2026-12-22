package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"common/chain"
	"common/queryapi"
	"common/queryapi/docs"
	"edge-api/internal/server"
	"edge-api/observability"
)

const (
	defaultPort     = 18080
	envPort         = "EDGE_API_PORT"
	envChainGRPCURL = "CHAIN_GRPC_URL"
	envChainRPCURL  = "CHAIN_RPC_URL"

	envDrainAnnounce  = "EDGE_API_DRAIN_ANNOUNCE"
	envShutdownBudget = "EDGE_API_SHUTDOWN_BUDGET"
	envCommitSource   = "EDGE_API_COMMIT_SOURCE"
	envReaddURL       = "READD_URL"
	envShadowRate     = "EDGE_API_SHADOW_RATE"

	// commitSourceNone keeps every route reading the chain per request.
	commitSourceNone = "none"
	// defaultCommitSource follows the node's websocket, which every stock node serves.
	defaultCommitSource = docs.SourceNameCometWebsocket

	// minDrainAnnounce is the health-check observation contract for a balancer.
	// The deployment that enables a balancer verifies its concrete check window
	// against this value. Zero explicitly means no readiness-aware balancer.
	minDrainAnnounce = 5 * time.Second
	// The default is the minimum supported readiness announcement window.
	defaultDrainAnnounce = 5 * time.Second
	// defaultShutdownBudget bounds how long accepted requests may drain.
	defaultShutdownBudget = 2 * time.Minute
	// observabilityShutdownTimeout flushes traces after serving has stopped.
	observabilityShutdownTimeout = 10 * time.Second
)

func main() {
	if exitCode := run(); exitCode != 0 {
		os.Exit(exitCode)
	}
}

func run() int {
	observability.InstallLogger(os.Getenv("LOG_FORMAT"))
	cfg, err := loadConfig()
	if err != nil {
		slog.Error("config", "error", err)
		return 1
	}
	if cfg.ChainRPCDerived {
		slog.Warn("chain rpc endpoint derived from gRPC host; set it explicitly to override",
			"env", envChainRPCURL, "chain_rpc", cfg.ChainRPCURL)
	}
	slog.Info("edge-api starting",
		"port", cfg.Port,
		"chain_grpc", cfg.ChainGRPCURL,
		"chain_rpc", cfg.ChainRPCURL,
		"drain_announce", cfg.DrainAnnounce,
		"shutdown_budget", cfg.ShutdownBudget,
		"commit_source", cfg.CommitSource,
	)

	// Init degrades in-process on exporter/resource failure (Ready=false);
	// never couple edge-api availability to OTel config.
	shutdownObs, err := observability.Init(context.Background(), observability.Config{
		ServiceName: observability.ServiceName,
	})
	if err != nil {
		slog.Error("otel init", "error", err)
	}
	defer func() {
		if shutdownObs == nil {
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), observabilityShutdownTimeout)
		defer cancel()
		_ = shutdownObs(ctx)
	}()

	chainClient, err := chain.NewWithQueryFallback(cfg.ChainGRPCURL, cfg.ChainRPCURL)
	if err != nil {
		slog.Error("chain client", "error", err)
		return 1
	}

	sourceCtx, stopSource := context.WithCancel(context.Background())
	defer stopSource()
	commits, err := startCommitEvents(sourceCtx, cfg)
	if err != nil {
		slog.Error("commit source", "error", err)
		return 1
	}

	var serverOptions []server.Option
	if cfg.CommitSource == docs.SourceNameReadd {
		serverOptions = append(serverOptions, server.WithStreamSource(queryapi.StreamOptions{ShadowRate: cfg.ShadowRate}))
	}
	srv := server.New(chainClient, commits, serverOptions...)
	addr := fmt.Sprintf(":%d", cfg.Port)

	errCh := make(chan error, 1)
	go func() {
		if err := srv.Start(addr); err != nil && err != http.ErrServerClosed {
			errCh <- err
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(stop)

	select {
	case err := <-errCh:
		slog.Error("server", "error", err)
		return 1
	case sig := <-stop:
		slog.Info("shutdown", "signal", sig.String())
	}

	if err := drainAndShutdown(srv, cfg, stop); err != nil {
		slog.Error("graceful shutdown did not finish; closed remaining connections",
			"error", err, "budget", cfg.ShutdownBudget)
		return 1
	}
	return 0
}

// startCommitEvents returns the heights the chain commits, or nil when the commit source is none.
func startCommitEvents(ctx context.Context, cfg config) (<-chan docs.CommitEvent, error) {
	if cfg.CommitSource == commitSourceNone {
		return nil, nil
	}
	if cfg.CommitSource == docs.SourceNameReadd {
		source, err := docs.NewReaddSource(cfg.ReaddURL, nil, docs.SystemClock{})
		if err != nil {
			return nil, err
		}
		return source.Subscribe(ctx, 0)
	}
	feed, err := docs.NewCometFeed(cfg.ChainRPCURL)
	if err != nil {
		return nil, err
	}
	return docs.NewHeaderSource(feed, docs.SystemClock{}).Subscribe(ctx, 0)
}

// drainableServer is the part of the server the shutdown sequence needs.
type drainableServer interface {
	BeginDrain()
	Shutdown(ctx context.Context) error
	ForceClose() error
}

// drainAndShutdown is the whole shutdown sequence, and the order is the point:
// report unready first so the balancer stops routing here, keep serving for the
// announce window so it has time to notice, and only then wait for the requests
// already accepted. It returns nil when every one of them finished.
func drainAndShutdown(srv drainableServer, cfg config, force <-chan os.Signal) error {
	srv.BeginDrain()
	if sig := awaitDrainAnnouncement(cfg.DrainAnnounce, force); sig != nil {
		return closeRemainingConnections(srv,
			fmt.Errorf("operator sent %s during drain announcement", sig))
	}
	return gracefulShutdown(srv, cfg.ShutdownBudget, force)
}

// gracefulShutdown waits for accepted requests, but never becomes something an
// operator cannot interrupt: signal.Notify took SIGTERM away from the runtime,
// so a further signal has to be handled here or the only way out of a stuck
// drain would be SIGKILL. Either that signal or the budget expiring closes the
// remaining connections instead of leaving them to be cut mid-write.
//
// The budget is watched directly rather than only through the error Shutdown
// returns, so it holds even if Shutdown never gets as far as looking at its
// context — blocking on a lock, say. A ceiling that depends on the cooperation
// of the thing it is bounding is not a ceiling.
func gracefulShutdown(srv drainableServer, budget time.Duration, force <-chan os.Signal) error {
	ctx, cancel := context.WithTimeout(context.Background(), budget)
	defer cancel()

	done := make(chan error, 1)
	go func() { done <- srv.Shutdown(ctx) }()

	var reason error
	select {
	case err := <-done:
		if err == nil {
			return nil
		}
		reason = shutdownFailure(budget, err)
	case <-ctx.Done():
		if err, completed := completedShutdown(done); completed {
			if err == nil {
				return nil
			}
			reason = shutdownFailure(budget, err)
		} else {
			reason = fmt.Errorf("shutdown budget %s expired", budget)
		}
	case sig := <-force:
		if err, completed := completedShutdown(done); completed {
			if err == nil {
				return nil
			}
			reason = shutdownFailure(budget, err)
		} else {
			reason = fmt.Errorf("operator sent %s during shutdown", sig)
			// Stop the still-running Shutdown from holding the budget open.
			cancel()
		}
	}
	return closeRemainingConnections(srv, reason)
}

func closeRemainingConnections(srv drainableServer, reason error) error {
	slog.Warn("closing remaining connections", "reason", reason)
	if err := srv.ForceClose(); err != nil {
		return errors.Join(reason, err)
	}
	return reason
}

// completedShutdown resolves the select race where Shutdown and an escalation
// become ready together. Once Shutdown has produced its result, a queued signal
// or deadline must not turn a clean process exit into a forced failure.
func completedShutdown(done <-chan error) (error, bool) {
	select {
	case err := <-done:
		return err, true
	default:
		return nil, false
	}
}

// shutdownFailure keeps the real cause: Shutdown reports a closed listener the
// same way it reports a deadline, and calling a broken listener a timeout would
// send the next operator looking at the wrong setting.
func shutdownFailure(budget time.Duration, err error) error {
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("shutdown budget %s expired: %w", budget, err)
	}
	return fmt.Errorf("shutdown failed: %w", err)
}

// awaitDrainAnnouncement keeps serving for the announce window so the balancer
// can observe the failing readiness check. A second signal is returned to the
// caller as an escalation; consuming it here must not make it disappear before
// the force-close phase.
func awaitDrainAnnouncement(window time.Duration, force <-chan os.Signal) os.Signal {
	if window <= 0 {
		return nil
	}
	timer := time.NewTimer(window)
	defer timer.Stop()
	slog.Info("announcing drain; still serving accepted traffic", "window", window)
	select {
	case sig := <-force:
		slog.Info("drain announcement cut short", "signal", sig.String())
		return sig
	case <-timer.C:
		return nil
	}
}

// defaultShadowRate is the share of stream-served documents rebuilt and compared; a full window of rebuilds follows a start or an upgrade regardless.
const defaultShadowRate = 0.01

type config struct {
	Port         int
	ChainGRPCURL string
	ChainRPCURL  string
	// DrainAnnounce is how long the process keeps serving after /readyz starts
	// failing; ShutdownBudget is how long it then waits for accepted requests.
	DrainAnnounce  time.Duration
	ShutdownBudget time.Duration
	// ChainRPCDerived records that ChainRPCURL was guessed from the gRPC host
	// rather than configured, so main can say so once at startup.
	ChainRPCDerived bool
	CommitSource    string
	ReaddURL        string
	ShadowRate      float64
}

// loadConfig requires CHAIN_GRPC_URL explicitly: defaulting it to localhost used
// to hide misconfiguration behind connection errors at query time. The CometBFT
// RPC endpoint is derived from that host when unset, so adding the query
// fallback does not break a deployment that only sets the gRPC endpoint.
func loadConfig() (config, error) {
	port := defaultPort
	if v := os.Getenv(envPort); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil {
			return config{}, fmt.Errorf("%s=%q: %w", envPort, v, err)
		}
		port = p
	}

	grpcURL := strings.TrimSpace(os.Getenv(envChainGRPCURL))
	if grpcURL == "" {
		return config{}, fmt.Errorf("%s is required (example: node:9090)", envChainGRPCURL)
	}

	rpcURL := strings.TrimSpace(os.Getenv(envChainRPCURL))
	derived := false
	if rpcURL == "" {
		rpcURL = chain.RPCURLFromGRPCURL(grpcURL)
		if rpcURL == "" {
			return config{}, fmt.Errorf("%s is unset and cannot be derived from %s=%q",
				envChainRPCURL, envChainGRPCURL, grpcURL)
		}
		derived = true
	}

	drainAnnounce, err := durationFromEnv(envDrainAnnounce, defaultDrainAnnounce)
	if err != nil {
		return config{}, err
	}
	if err := validateDrainAnnounce(drainAnnounce); err != nil {
		return config{}, err
	}
	shutdownBudget, err := durationFromEnv(envShutdownBudget, defaultShutdownBudget)
	if err != nil {
		return config{}, err
	}
	if shutdownBudget <= 0 {
		return config{}, fmt.Errorf("%s must be positive", envShutdownBudget)
	}

	commitSource := strings.TrimSpace(os.Getenv(envCommitSource))
	if commitSource == "" {
		commitSource = defaultCommitSource
	}
	if commitSource != docs.SourceNameCometWebsocket && commitSource != docs.SourceNameReadd && commitSource != commitSourceNone {
		return config{}, fmt.Errorf("%s=%q is not supported: use %q, %q or %q",
			envCommitSource, commitSource, docs.SourceNameCometWebsocket, docs.SourceNameReadd, commitSourceNone)
	}
	readdURL := strings.TrimSpace(os.Getenv(envReaddURL))
	if commitSource == docs.SourceNameReadd && readdURL == "" {
		return config{}, fmt.Errorf("%s is required when %s=%s (example: http://readd:26680)", envReaddURL, envCommitSource, docs.SourceNameReadd)
	}
	shadowRate, err := shadowRateFromEnv()
	if err != nil {
		return config{}, err
	}

	return config{
		Port:            port,
		ChainGRPCURL:    grpcURL,
		ChainRPCURL:     rpcURL,
		ChainRPCDerived: derived,
		DrainAnnounce:   drainAnnounce,
		ShutdownBudget:  shutdownBudget,
		CommitSource:    commitSource,
		ReaddURL:        readdURL,
		ShadowRate:      shadowRate,
	}, nil
}

// shadowRateFromEnv reads the share of stream-served documents to rebuild and compare; it must lie in [0, 1].
func shadowRateFromEnv() (float64, error) {
	raw := strings.TrimSpace(os.Getenv(envShadowRate))
	if raw == "" {
		return defaultShadowRate, nil
	}
	rate, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(rate) || rate < 0 || rate > 1 {
		return 0, fmt.Errorf("%s=%q must be a number from 0 to 1", envShadowRate, raw)
	}
	return rate, nil
}

// validateDrainAnnounce accepts zero as an explicit direct-deployment mode.
// With a balancer, the window must cover a check that may consume its full 3s
// timeout plus the 1s interval before it starts, with one second of margin.
func validateDrainAnnounce(announce time.Duration) error {
	if announce == 0 {
		return nil
	}
	if announce < minDrainAnnounce {
		return fmt.Errorf(
			"%s=%s is below %s: the balancer needs up to ~4s to observe the failing check (inter 1s, timeout check 3s), and a shorter window closes the listener while traffic still arrives; use 0 to declare there is no balancer",
			envDrainAnnounce, announce, minDrainAnnounce)
	}
	return nil
}

// durationFromEnv rejects a malformed value instead of silently falling back:
// a typo in a shutdown budget would otherwise be found only during an outage.
// A zero announce window is legitimate — it means "no balancer in front".
func durationFromEnv(key string, fallback time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback, nil
	}
	value, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s=%q: %w", key, raw, err)
	}
	if value < 0 {
		return 0, fmt.Errorf("%s=%q must not be negative", key, raw)
	}
	return value, nil
}
