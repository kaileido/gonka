package params

import (
	"context"

	"cosmossdk.io/core/store"
	"github.com/cosmos/cosmos-sdk/codec"
	"github.com/productscience/inference/x/inference/types"
)

// Host is what the params unit needs from the inference keeper that owns the epoch state and the logger.
type Host interface {
	GetEffectiveEpochIndex(ctx context.Context) (uint64, bool)
	GetPocV2EnabledEpoch(ctx context.Context) (uint64, bool)
	SetPocV2EnabledEpoch(ctx context.Context, epoch uint64) error
	LogError(msg string, subSystem types.SubSystem, keyvals ...interface{})
}

// Keeper reads and writes the module params in the inference store; it does not own the store.
type Keeper struct {
	Host
	storeService store.KVStoreService
	cdc          codec.BinaryCodec
}

// New returns a params unit over the inference keeper's store service and codec.
func New(storeService store.KVStoreService, cdc codec.BinaryCodec, host Host) Keeper {
	return Keeper{Host: host, storeService: storeService, cdc: cdc}
}
