package capture

import (
	"context"
	"errors"
	"testing"

	abci "github.com/cometbft/cometbft/abci/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"
)

// Test flow:
// 1. Take before any commit; it fails with ErrNoCommit.
// 2. Feed one commit with a pair, take the changes, then change the pair the app still holds.
// 3. The taken changes keep the original key and value, and a second Take fails with ErrNoCommit.
func TestListenerCopiesTheChangesetOfACommit(t *testing.T) {
	listener := &Listener{}
	if _, err := listener.Take(); !errors.Is(err, ErrNoCommit) {
		t.Fatalf("want ErrNoCommit, got %v", err)
	}
	pair := &storetypes.StoreKVPair{StoreKey: "bank", Key: []byte("key"), Value: []byte("value"), Delete: true}
	if err := listener.ListenCommit(context.Background(), abci.ResponseCommit{}, []*storetypes.StoreKVPair{pair}); err != nil {
		t.Fatal(err)
	}
	pair.Key[0], pair.Value[0] = 'X', 'X'
	changes, err := listener.Take()
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Store != "bank" || string(changes[0].Key) != "key" || string(changes[0].Value) != "value" || !changes[0].Delete {
		t.Fatalf("unexpected changes %+v", changes)
	}
	if _, err := listener.Take(); !errors.Is(err, ErrNoCommit) {
		t.Fatalf("want ErrNoCommit after Take, got %v", err)
	}
}
