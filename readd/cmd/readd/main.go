// Command readd is the read service of a gonka read node: it ingests the node's stream socket and serves subscriptions and the immutable block cache.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/cosmos/cosmos-sdk/x/feegrant"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/productscience/inference/stream"
	inferencetypes "github.com/productscience/inference/x/inference/types"

	"readd/bootstrap"
	"readd/broker"
	"readd/freshness"
	"readd/grpcapi"
	"readd/index"
	"readd/ingest"
	"readd/nodeclient"
	"readd/rpccompat"
	"readd/shadow"
	"readd/sse"
	"readd/store"
)

const (
	defaultHTTPListen = "127.0.0.1:26680"
	defaultGRPCListen = "127.0.0.1:26690"
	defaultNodeRPC    = "http://127.0.0.1:26657"
	storeDirName      = "readd"
	metricsPath       = "/metrics"
	shutdownTimeout   = 5 * time.Second
	headerTimeout     = 10 * time.Second
	usageExitCode     = 2
	serverCount       = 3
)

type config struct {
	home                      string
	socket                    string
	dataDir                   string
	httpListen                string
	grpcListen                string
	nodeRPC                   string
	retentionHeights          int64
	changesetRetentionHeights int64
	websocketEventTypes       string
	websocketEnabled          bool
	shadowSampleRate          float64
	indexMaxLag               int64
}

func parseFlags(arguments []string) (config, error) {
	var cfg config
	flags := flag.NewFlagSet("readd", flag.ContinueOnError)
	flags.StringVar(&cfg.home, "home", "", "node home; the stream socket is <home>/data/stream.sock and the store is <home>/data/readd")
	flags.StringVar(&cfg.socket, "socket", "", "stream socket path; overrides the one derived from --home")
	flags.StringVar(&cfg.dataDir, "data-dir", "", "readd store directory; overrides the one derived from --home")
	flags.StringVar(&cfg.httpListen, "http-listen", defaultHTTPListen, "address of the SSE, /websocket and block cache HTTP server")
	flags.StringVar(&cfg.grpcListen, "grpc-listen", defaultGRPCListen, "address of the gRPC Stream and Query server")
	flags.StringVar(&cfg.nodeRPC, "node-rpc", defaultNodeRPC, "CometBFT RPC the cache forwards everything it does not hold to and the indexes are bootstrapped from")
	flags.Int64Var(&cfg.retentionHeights, "retention-heights", store.DefaultRetentionHeights, "heights that keep their header and finalize record")
	flags.Int64Var(&cfg.changesetRetentionHeights, "changeset-retention-heights", store.DefaultChangesetRetentionHeights, "heights that keep their store writes")
	flags.StringVar(&cfg.websocketEventTypes, "websocket-event-types", strings.Join(rpccompat.DefaultEventTypes, ","), "event types the /websocket subscription serves, comma separated")
	flags.BoolVar(&cfg.websocketEnabled, "websocket-enabled", true, "serve the CometBFT-compatible /websocket subscription")
	flags.Float64Var(&cfg.shadowSampleRate, "shadow-sample-rate", 0, "fraction of index answers, from 0 to 1, also asked of the node and compared")
	flags.Int64Var(&cfg.indexMaxLag, "index-max-lag-heights", freshness.DefaultMaxLag, "heights an index may be behind the node and still answer; 0 refuses whenever a block is still on its way")
	if err := flags.Parse(arguments); err != nil {
		return cfg, err
	}
	if cfg.home == "" && (cfg.socket == "" || cfg.dataDir == "") {
		return cfg, errors.New("set --home, or both --socket and --data-dir")
	}
	if !(cfg.shadowSampleRate >= 0 && cfg.shadowSampleRate <= 1) {
		return cfg, fmt.Errorf("--shadow-sample-rate must be from 0 to 1, got %v", cfg.shadowSampleRate)
	}
	if cfg.indexMaxLag < 0 {
		return cfg, fmt.Errorf("--index-max-lag-heights must not be negative, got %d", cfg.indexMaxLag)
	}
	if cfg.socket == "" {
		cfg.socket = stream.SocketPath(cfg.home)
	}
	if cfg.dataDir == "" {
		cfg.dataDir = filepath.Join(filepath.Dir(stream.SocketPath(cfg.home)), storeDirName)
	}
	return cfg, nil
}

type realClock struct{}

func (realClock) After(delay time.Duration) <-chan time.Time { return time.After(delay) }

func main() {
	cfg, err := parseFlags(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(usageExitCode)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, slog.Default()); err != nil && !errors.Is(err, context.Canceled) {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(parent context.Context, cfg config, logger *slog.Logger) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	upstream, err := url.Parse(cfg.nodeRPC)
	if err != nil {
		return fmt.Errorf("parse --node-rpc: %w", err)
	}
	node, err := nodeclient.New(cfg.nodeRPC)
	if err != nil {
		return err
	}
	indexSources := []bootstrap.Source{bootstrap.Feegrant, bootstrap.EpochSummaries}
	heldStore, err := store.Open(cfg.dataDir, store.Options{RetentionHeights: cfg.retentionHeights, ChangesetRetentionHeights: cfg.changesetRetentionHeights, Indexes: indexDefinitions(indexSources), Logger: logger})
	if err != nil {
		return err
	}
	defer func() { _ = heldStore.Close() }()
	hub := broker.New(heldStore)
	publish := hub.Publish
	mux := http.NewServeMux()
	if cfg.websocketEnabled {
		bridge, err := rpccompat.NewBridge(strings.Split(cfg.websocketEventTypes, ","))
		if err != nil {
			return err
		}
		defer func() { _ = bridge.Close() }()
		mux.Handle(rpccompat.WebsocketPath, bridge.Handler())
		publish = func(entry store.Entry) {
			hub.Publish(entry)
			if entry.Block != nil {
				if err := bridge.Publish(entry.Block); err != nil {
					logger.Error("publish websocket events", "err", err)
				}
			}
		}
	}
	mux.Handle(sse.Path, &sse.Handler{Broker: hub})
	metrics := prometheus.NewRegistry()
	mux.Handle(metricsPath, promhttp.HandlerFor(metrics, promhttp.HandlerOpts{}))
	shadowed := shadow.New(node, cfg.shadowSampleRate, metrics, logger)
	monitor := &freshness.Monitor{Node: node, Clock: realClock{}, Store: heldStore, Indexes: indexNames(indexSources), MaxLag: cfg.indexMaxLag, Logger: logger}
	metrics.MustRegister(monitor)
	mux.Handle("/", rpccompat.NewCache(heldStore, upstream))

	grpcListener, err := net.Listen("tcp", cfg.grpcListen)
	if err != nil {
		return fmt.Errorf("listen for gRPC: %w", err)
	}
	grpcServer := grpcapi.NewServer(&grpcapi.Service{Broker: hub})
	feegrant.RegisterQueryServer(grpcServer, &grpcapi.FeegrantQuery{Store: heldStore, Freshness: monitor, Shadow: shadowed})
	inferencetypes.RegisterQueryServer(grpcServer, &grpcapi.InferenceQuery{Store: heldStore, Freshness: monitor, Shadow: shadowed})
	bootstrapper := &bootstrap.Bootstrapper{Store: heldStore, Node: node, Clock: realClock{}, Sources: indexSources, RetryDelay: bootstrap.DefaultRetryDelay, Logger: logger}
	httpServer := &http.Server{Addr: cfg.httpListen, Handler: mux, ReadHeaderTimeout: headerTimeout, BaseContext: func(net.Listener) context.Context { return ctx }}
	errs := make(chan error, serverCount)
	monitorDone := make(chan struct{})
	go func() {
		monitor.Run(ctx)
		close(monitorDone)
	}()
	readerDone := make(chan struct{})
	go func() { errs <- grpcServer.Serve(grpcListener) }()
	go func() { errs <- httpServer.ListenAndServe() }()
	reader := &ingest.Reader{Store: heldStore, Dial: ingest.UnixDialer(cfg.socket), Clock: realClock{}, ReconnectDelay: ingest.DefaultReconnectDelay, Publish: publish, Logger: logger}
	go func() {
		errs <- reader.Run(ctx)
		close(readerDone)
	}()

	bootstrapDone := make(chan struct{})
	go func() {
		_ = bootstrapper.Run(ctx) // returns only when ctx ends
		close(bootstrapDone)
	}()

	shadowDone := make(chan struct{})
	go func() {
		shadowed.Run(ctx)
		close(shadowDone)
	}()

	err = <-errs
	cancel()
	grpcServer.Stop()
	shutdownContext, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()
	_ = httpServer.Shutdown(shutdownContext)
	<-readerDone
	<-bootstrapDone
	<-shadowDone
	<-monitorDone
	return err
}

func indexNames(sources []bootstrap.Source) []string {
	names := make([]string, 0, len(sources))
	for _, source := range sources {
		names = append(names, source.Definition.Name)
	}
	return names
}

func indexDefinitions(sources []bootstrap.Source) []index.Definition {
	definitions := make([]index.Definition, 0, len(sources))
	for _, source := range sources {
		definitions = append(definitions, source.Definition)
	}
	return definitions
}
