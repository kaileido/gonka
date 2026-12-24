// Package gonkaapp adapts the gonka app of the inference-chain module to the driver's App interface.
package gonkaapp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"cosmossdk.io/log/v2"
	abci "github.com/cometbft/cometbft/abci/types"
	cmtcfg "github.com/cometbft/cometbft/config"
	cmtcrypto "github.com/cometbft/cometbft/crypto/encoding"
	cmtproto "github.com/cometbft/cometbft/proto/tendermint/types"
	cmttypes "github.com/cometbft/cometbft/types"
	dbm "github.com/cosmos/cosmos-db"
	"github.com/cosmos/cosmos-sdk/client/flags"
	"github.com/cosmos/cosmos-sdk/server"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
	sdk "github.com/cosmos/cosmos-sdk/types"

	inferenceapp "github.com/productscience/inference/app"
	"github.com/productscience/inference/stream"

	"replayd/capture"
	"replayd/changeset"
	"replayd/layout"
	"replayd/msgindex"
)

// envTestNet is the environment switch that changes what the app computes; a replay must run without it.
// pruningStrategy is the node default; noMempool selects the no-op mempool, which a replay never fills.
// streamEnabledOption is the app.toml key [stream] enabled.
const (
	appDBName           = "application"
	snapshotsDirName    = "snapshots"
	envTestNet          = "IS_TEST_NET"
	pruningStrategy     = "default"
	noMempool           = -1
	streamEnabledOption = "stream.enabled"
)

// Options selects the home directory, chain ID and storage settings of one app instance; the zero storage settings are goleveldb, fast node on and no IAVL node cache.
// StreamEnabled switches on the stream publisher of the app, as [stream] enabled does in app.toml; its socket is never started.
// ExtraListeners run after the stream listener and before the capture listener.
type Options struct {
	Home                string
	ChainID             string
	DBBackend           dbm.BackendType
	IAVLDisableFastNode bool
	IAVLCacheSize       int
	StreamEnabled       bool
	ExtraListeners      []storetypes.ABCIListener
}

// App is one in-process gonka app with a changeset listener attached.
type App struct {
	app      *inferenceapp.App
	db       dbm.DB
	listener *capture.Listener
	chainID  string
}

type appOptions map[string]any

func (options appOptions) Get(key string) any { return options[key] }

// Open builds the app on Home/data/application.db, loading the latest committed version.
func Open(options Options) (*App, error) {
	inferenceapp.ConfigureSDK()
	if os.Getenv(envTestNet) != "" {
		return nil, fmt.Errorf("%s is set; it changes consensus behaviour, unset it for a replay", envTestNet)
	}
	dataDir := filepath.Join(options.Home, cmtcfg.DefaultDataDir)
	if err := os.MkdirAll(dataDir, layout.DirPerm); err != nil {
		return nil, fmt.Errorf("create %s: %w", dataDir, err)
	}
	backend := options.DBBackend
	if backend == "" {
		backend = dbm.GoLevelDBBackend
	}
	db, err := dbm.NewDB(appDBName, backend, dataDir)
	if err != nil {
		return nil, fmt.Errorf("open application db in %s: %w", dataDir, err)
	}
	listener := &capture.Listener{}
	appOpts := appOptions{
		flags.FlagHome:           options.Home,
		flags.FlagChainID:        options.ChainID,
		server.FlagPruning:       pruningStrategy,
		server.FlagMempoolMaxTxs: noMempool,
		// The backend stays out of these options because it would also pick the backend of the snapshot metadata database that a node's snapshots bring.
		server.FlagDisableIAVLFastNode: options.IAVLDisableFastNode,
		server.FlagIAVLCacheSize:       options.IAVLCacheSize,
		streamEnabledOption:            options.StreamEnabled,
	}
	built, err := inferenceapp.New(log.NewNopLogger(), db, true, appOpts, nil, server.DefaultBaseappOptions(appOpts)...)
	if err != nil {
		return nil, errors.Join(fmt.Errorf("build app: %w", err), db.Close())
	}
	manager := built.StreamingManager()
	manager.ABCIListeners = append(manager.ABCIListeners, options.ExtraListeners...)
	manager.ABCIListeners = append(manager.ABCIListeners, listener)
	built.SetStreamingManager(manager)
	built.CommitMultiStore().AddListeners(built.PersistentStoreKeys())
	return &App{app: built, db: db, listener: listener, chainID: options.ChainID}, nil
}

// SnapshotsDir returns the directory of the local snapshots of the app at home.
func SnapshotsDir(home string) string {
	return filepath.Join(home, cmtcfg.DefaultDataDir, snapshotsDirName)
}

// RestoreSnapshot restores the local snapshot at height and format from SnapshotsDir(Home) into the empty app.
func (gonka *App) RestoreSnapshot(height uint64, format uint32) error {
	manager := gonka.app.SnapshotManager()
	if manager == nil {
		return errors.New("app has no snapshot manager")
	}
	if err := manager.RestoreLocalSnapshot(height, format); err != nil {
		return fmt.Errorf("restore snapshot %d/%d: %w", height, format, err)
	}
	return nil
}

// StreamRing returns the ring of the stream publisher, or nil when Options.StreamEnabled was false.
func (gonka *App) StreamRing() *stream.Ring {
	return gonka.app.StreamRing()
}

// Close closes the app's stores.
func (gonka *App) Close() error {
	return gonka.app.Close()
}

// FinalizeBlock executes a block.
func (gonka *App) FinalizeBlock(request *abci.RequestFinalizeBlock) (*abci.ResponseFinalizeBlock, error) {
	return gonka.app.FinalizeBlock(request)
}

// Commit persists the executed block.
func (gonka *App) Commit() error {
	_, err := gonka.app.Commit()
	return err
}

// LastCommit returns the latest committed height and app hash.
func (gonka *App) LastCommit() (int64, []byte) {
	commitID := gonka.app.LastCommitID()
	return commitID.Version, commitID.Hash
}

// TakeChanges returns the store writes of the latest commit.
func (gonka *App) TakeChanges() ([]changeset.Change, error) {
	return gonka.listener.Take()
}

// Validators returns the validators of the staking module's last validator set with their powers.
func (gonka *App) Validators() ([]*cmttypes.Validator, error) {
	height, _ := gonka.LastCommit()
	ctx := sdk.NewContext(gonka.app.CommitMultiStore().CacheMultiStore(), cmtproto.Header{ChainID: gonka.chainID, Height: height}, false, log.NewNopLogger())
	keeper := gonka.app.StakingKeeper
	type powered struct {
		operator sdk.ValAddress
		power    int64
	}
	var last []powered
	if err := keeper.IterateLastValidatorPowers(ctx, func(operator sdk.ValAddress, power int64) bool {
		last = append(last, powered{operator: operator, power: power})
		return false
	}); err != nil {
		return nil, fmt.Errorf("iterate last validator powers: %w", err)
	}
	validators := make([]*cmttypes.Validator, 0, len(last))
	for _, entry := range last {
		validator, err := keeper.GetValidator(ctx, entry.operator)
		if err != nil {
			return nil, fmt.Errorf("get validator %s: %w", entry.operator, err)
		}
		protoKey, err := validator.CmtConsPublicKey()
		if err != nil {
			return nil, fmt.Errorf("consensus key of %s: %w", entry.operator, err)
		}
		publicKey, err := cmtcrypto.PubKeyFromProto(protoKey)
		if err != nil {
			return nil, fmt.Errorf("decode consensus key of %s: %w", entry.operator, err)
		}
		validators = append(validators, cmttypes.NewValidator(publicKey, entry.power))
	}
	return validators, nil
}

// TxDecoder returns a msgindex.Decoder backed by the app's transaction codec.
func (gonka *App) TxDecoder() msgindex.Decoder {
	decode := gonka.app.TxConfig().TxDecoder()
	return func(raw []byte) ([]string, error) {
		transaction, err := decode(raw)
		if err != nil {
			return nil, err
		}
		messages := transaction.GetMsgs()
		typeURLs := make([]string, 0, len(messages))
		for _, message := range messages {
			typeURLs = append(typeURLs, sdk.MsgTypeURL(message))
		}
		return typeURLs, nil
	}
}
