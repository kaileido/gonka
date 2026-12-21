package app

import (
	"errors"
	"fmt"

	"cosmossdk.io/log/v2"
	"github.com/cosmos/cosmos-sdk/client"
	"github.com/cosmos/cosmos-sdk/client/flags"
	serverconfig "github.com/cosmos/cosmos-sdk/server/config"
	servertypes "github.com/cosmos/cosmos-sdk/server/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	"github.com/cosmos/cosmos-sdk/version"
	"github.com/spf13/cast"

	"github.com/productscience/inference/stream"
)

// registerStreamPublisher adds the stream listener to the streaming manager when [stream] enabled is true; the socket server starts in RegisterNodeService, which the SDK calls only when the REST API or gRPC is enabled, so that configuration is refused.
// See stream/README.md.
func (app *App) registerStreamPublisher(logger log.Logger, appOpts servertypes.AppOptions) error {
	config, err := stream.ConfigFromOptions(appOpts)
	if err != nil {
		return err
	}
	if !config.Enabled {
		return nil
	}
	home := cast.ToString(appOpts.Get(flags.FlagHome))
	if home == "" {
		return errors.New("[stream] enabled needs the home directory option for the socket path")
	}
	if err := checkStreamStarts(appOpts); err != nil {
		return err
	}
	ring, err := stream.NewRing(config.RingBlocks)
	if err != nil {
		return err
	}
	app.streamRing = ring
	app.streamServer = stream.NewServer(app.streamRing, stream.SocketPath(home), logger)
	manager := app.StreamingManager()
	manager.ABCIListeners = append(manager.ABCIListeners, stream.NewListener(app.streamRing, version.Version))
	app.SetStreamingManager(manager)
	app.CommitMultiStore().AddListeners(app.persistentStoreKeys())
	return nil
}

const (
	appOptionAPIEnable  = "api.enable"
	appOptionGRPCEnable = "grpc.enable"
)

// checkStreamStarts refuses [stream] enabled when neither the REST API nor gRPC is enabled: the SDK registers the node service, which starts the socket, only when one of them is.
func checkStreamStarts(appOpts servertypes.AppOptions) error {
	defaults := serverconfig.DefaultConfig()
	apiEnabled, grpcEnabled := defaults.API.Enable, defaults.GRPC.Enable
	if value := appOpts.Get(appOptionAPIEnable); value != nil {
		apiEnabled = cast.ToBool(value)
	}
	if value := appOpts.Get(appOptionGRPCEnable); value != nil {
		grpcEnabled = cast.ToBool(value)
	}
	if !apiEnabled && !grpcEnabled {
		return fmt.Errorf("[stream] enabled needs %s or %s to be true: the node starts the stream socket only with one of them", appOptionAPIEnable, appOptionGRPCEnable)
	}
	return nil
}

// persistentStoreKeys lists the keys of the stores whose writes are committed state; a store without a listener reports no writes.
func (app *App) persistentStoreKeys() []storetypes.StoreKey {
	var keys []storetypes.StoreKey
	for _, key := range app.GetStoreKeys() {
		if _, persistent := key.(*storetypes.KVStoreKey); persistent {
			keys = append(keys, key)
		}
	}
	return keys
}

// StreamRing returns the ring the stream listener fills, or nil when the stream publisher is not enabled.
func (app *App) StreamRing() *stream.Ring {
	return app.streamRing
}

// RegisterNodeService starts the stream socket after the node services; a socket that cannot start is logged and the node runs without the stream.
func (app *App) RegisterNodeService(clientCtx client.Context, cfg serverconfig.Config) {
	app.App.RegisterNodeService(clientCtx, cfg)
	if app.streamServer == nil {
		return
	}
	if err := app.streamServer.Start(); err != nil {
		app.Logger().Error("stream socket did not start, the node runs without the stream", "err", err)
	}
}

// Close stops the stream socket and then the app.
func (app *App) Close() error {
	if app.streamServer != nil {
		app.streamServer.Close()
	}
	return app.App.Close()
}
