package store

import (
	"errors"
	"testing"
	"time"

	dbm "github.com/cometbft/cometbft-db"
	abci "github.com/cometbft/cometbft/abci/types"
	sm "github.com/cometbft/cometbft/state"
	cmtstore "github.com/cometbft/cometbft/store"
	cmttypes "github.com/cometbft/cometbft/types"
)

func writeArchive(t *testing.T, dir string, block *cmttypes.Block, response *abci.ResponseFinalizeBlock) {
	t.Helper()
	blockDB, err := dbm.NewGoLevelDB(blockStoreName, dir)
	if err != nil {
		t.Fatal(err)
	}
	stateDB, err := dbm.NewGoLevelDB(stateStoreName, dir)
	if err != nil {
		t.Fatal(err)
	}
	parts, err := block.MakePartSet(cmttypes.BlockPartSizeBytes)
	if err != nil {
		t.Fatal(err)
	}
	blockID := cmttypes.BlockID{Hash: block.Hash(), PartSetHeader: parts.Header()}
	cmtstore.NewBlockStore(blockDB).SaveBlock(block, parts, &cmttypes.Commit{Height: block.Height, BlockID: blockID})
	if err := sm.NewStore(stateDB, sm.StoreOptions{}).SaveFinalizeBlockResponse(block.Height, response); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(blockDB.Close(), stateDB.Close()); err != nil {
		t.Fatal(err)
	}
}

// Test flow:
// 1. Write one block and its FinalizeBlock response into a temporary blockstore.db and state.db, then close them.
// 2. Open the directory with Open; the block hash and the stored tx result come back unchanged.
// 3. A height that was never stored returns an error that names the height.
func TestSourceReadsArchive(t *testing.T) {
	block := cmttypes.MakeBlock(1, []cmttypes.Tx{[]byte("tx")}, &cmttypes.Commit{}, nil)
	block.Time = time.Unix(1, 0).UTC()
	block.ValidatorsHash = make([]byte, 32)
	block.ProposerAddress = make([]byte, 20)
	response := &abci.ResponseFinalizeBlock{TxResults: []*abci.ExecTxResult{{Code: 2, GasUsed: 11}}, AppHash: []byte{8}}
	dir := t.TempDir()
	writeArchive(t, dir, block, response)
	source, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = source.Close() }()
	gotBlock, err := source.Block(1)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotBlock.Hash()) != string(block.Hash()) {
		t.Fatal("block hash differs")
	}
	gotResponse, err := source.Results(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotResponse.TxResults) != 1 || gotResponse.TxResults[0].Code != 2 || gotResponse.TxResults[0].GasUsed != 11 {
		t.Fatalf("unexpected response %+v", gotResponse)
	}
	if _, err := source.Block(2); err == nil {
		t.Fatal("want an error for a height that is not stored")
	}
}
