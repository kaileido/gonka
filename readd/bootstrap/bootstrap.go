// Package bootstrap fills an empty or stale index from the node's module queries at one height.
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cosmos/cosmos-sdk/client/grpc/cmtservice"

	"readd/index"
	"readd/store"
)

const (
	// DefaultRetryDelay is the wait before a new attempt; it doubles after a failed one, unless the node did not answer its height.
	DefaultRetryDelay = time.Minute
	maxRetryDelay     = time.Hour
	pageLimit         = 1000
	nodeInfoPath      = "/cosmos.base.tendermint.v1beta1.Service/GetNodeInfo"
)

// errNoNodeHeight marks an attempt that ended before it cost the node anything, so it does not grow the retry delay.
var errNoNodeHeight = errors.New("the node does not answer its height")

// Node is what the bootstrap reads from the node.
type Node interface {
	Height(ctx context.Context) (int64, error)
	Query(ctx context.Context, path string, request []byte, height int64) ([]byte, error)
}

// Clock is the time source of the retry wait.
type Clock interface {
	After(delay time.Duration) <-chan time.Time
}

type message interface {
	Marshal() ([]byte, error)
	Unmarshal([]byte) error
}

// queryFunc runs one module query at the height of the running bootstrap.
type queryFunc func(ctx context.Context, path string, request, response message) error

// Source is one index and the crawl that reads its whole content at one height.
type Source struct {
	Definition index.Definition
	crawl      func(ctx context.Context, query queryFunc, seed func([]index.Op) error) error
}

// Bootstrapper keeps every source's index ready.
type Bootstrapper struct {
	Store      *store.Store
	Node       Node
	Clock      Clock
	Sources    []Source
	RetryDelay time.Duration
	Logger     *slog.Logger
}

// Run bootstraps the indexes that are not ready, then waits until one is invalidated, until ctx ends. An invalidation is acted on one RetryDelay later, so a flapping stream does not start a crawl per gap.
func (bootstrapper *Bootstrapper) Run(ctx context.Context) error {
	delay := bootstrapper.RetryDelay
	for {
		failed, grow := false, false
		wait := bootstrapper.RetryDelay
		for _, source := range bootstrapper.Sources {
			if err := bootstrapper.ensure(ctx, source); err != nil {
				failed = true
				if !errors.Is(err, errNoNodeHeight) {
					grow, wait = true, delay
				}
				bootstrapper.Logger.Warn("index bootstrap failed", "index", source.Definition.Name, "err", err, "retry_in", wait)
			}
		}
		if !failed {
			delay = bootstrapper.RetryDelay
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-bootstrapper.Store.Invalidated():
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-bootstrapper.Clock.After(wait):
		}
		if grow {
			delay = min(2*delay, maxRetryDelay)
		}
	}
}

// ensure bootstraps the source unless its index is ready.
func (bootstrapper *Bootstrapper) ensure(ctx context.Context, source Source) error {
	ready, err := bootstrapper.Store.IndexReady(source.Definition.Name)
	if err != nil || ready {
		return err
	}
	height, err := bootstrapper.Node.Height(ctx)
	if err != nil {
		return fmt.Errorf("%w: %w", errNoNodeHeight, err)
	}
	query := func(ctx context.Context, path string, request, response message) error {
		data, err := request.Marshal()
		if err != nil {
			return fmt.Errorf("marshal the request of %s: %w", path, err)
		}
		value, err := bootstrapper.Node.Query(ctx, path, data, height)
		if err != nil {
			return err
		}
		if err := response.Unmarshal(value); err != nil {
			return fmt.Errorf("unmarshal the response of %s: %w", path, err)
		}
		return nil
	}
	info := &cmtservice.GetNodeInfoResponse{}
	if err := query(ctx, nodeInfoPath, &cmtservice.GetNodeInfoRequest{}, info); err != nil {
		return err
	}
	if info.ApplicationVersion == nil || info.ApplicationVersion.CosmosSdkVersion == "" {
		return fmt.Errorf("the node reports no Cosmos SDK version")
	}
	dialect := dialectOf(info.ApplicationVersion.CosmosSdkVersion)
	bootstrapper.Logger.Info("index bootstrap started", "index", source.Definition.Name, "height", height, "node_sdk", info.ApplicationVersion.CosmosSdkVersion)
	if err := bootstrapper.Store.ResetIndex(source.Definition); err != nil {
		return err
	}
	if err := source.crawl(ctx, query, bootstrapper.Store.SeedIndex); err != nil {
		return err
	}
	if err := bootstrapper.Store.CompleteIndex(source.Definition, height, dialect); err != nil {
		return err
	}
	bootstrapper.Logger.Info("index bootstrap finished", "index", source.Definition.Name, "height", height)
	return nil
}

// dialectOf picks the pagination of the node: SDK v0.53 paginates AllowancesByGranter over the prefix store, later versions over the collection.
func dialectOf(sdkVersion string) store.Dialect {
	if strings.HasPrefix(sdkVersion, "v0.53.") {
		return store.DialectFiltered
	}
	return store.DialectCollections
}
