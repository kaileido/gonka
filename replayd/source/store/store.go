// Package store is a BlockSource that reads a CometBFT blockstore.db and state.db opened read-only.
package store

import (
	"errors"
	"fmt"
	"path/filepath"

	dbm "github.com/cometbft/cometbft-db"
	abci "github.com/cometbft/cometbft/abci/types"
	sm "github.com/cometbft/cometbft/state"
	cmtstore "github.com/cometbft/cometbft/store"
	cmttypes "github.com/cometbft/cometbft/types"
	"github.com/syndtr/goleveldb/leveldb/opt"
)

const (
	blockStoreName = "blockstore"
	stateStoreName = "state"
)

// Source reads blocks and results from a data directory holding blockstore.db and state.db.
type Source struct {
	blocks     *cmtstore.BlockStore
	states     sm.Store
	blockDB    dbm.DB
	stateDB    dbm.DB
	firstBlock int64
}

// Open opens dataDir/blockstore.db and dataDir/state.db read-only.
func Open(dataDir string) (*Source, error) {
	absolute, err := filepath.Abs(dataDir)
	if err != nil {
		return nil, fmt.Errorf("resolve %s: %w", dataDir, err)
	}
	readOnly := &opt.Options{ReadOnly: true}
	blockDB, err := dbm.NewGoLevelDBWithOpts(blockStoreName, absolute, readOnly)
	if err != nil {
		return nil, fmt.Errorf("open blockstore in %s: %w", absolute, err)
	}
	stateDB, err := dbm.NewGoLevelDBWithOpts(stateStoreName, absolute, readOnly)
	if err != nil {
		_ = blockDB.Close()
		return nil, fmt.Errorf("open state in %s: %w", absolute, err)
	}
	blocks := cmtstore.NewBlockStore(blockDB)
	return &Source{
		blocks:     blocks,
		states:     sm.NewStore(stateDB, sm.StoreOptions{DiscardABCIResponses: false}),
		blockDB:    blockDB,
		stateDB:    stateDB,
		firstBlock: blocks.Base(),
	}, nil
}

// Close closes both databases.
func (source *Source) Close() error {
	return errors.Join(source.blockDB.Close(), source.stateDB.Close())
}

// Block returns the block at height.
func (source *Source) Block(height int64) (*cmttypes.Block, error) {
	block := source.blocks.LoadBlock(height)
	if block == nil {
		return nil, fmt.Errorf("blockstore has no block at height %d (base %d, height %d)", height, source.firstBlock, source.blocks.Height())
	}
	return block, nil
}

// Results returns the FinalizeBlock response stored for height.
func (source *Source) Results(height int64) (*abci.ResponseFinalizeBlock, error) {
	response, err := source.states.LoadFinalizeBlockResponse(height)
	if err != nil {
		return nil, fmt.Errorf("state store results at height %d: %w", height, err)
	}
	return response, nil
}
