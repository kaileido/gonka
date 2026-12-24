// Package capture records the store writes of each committed block through the native ABCI listener hook.
package capture

import (
	"context"
	"errors"

	abci "github.com/cometbft/cometbft/abci/types"
	storetypes "github.com/cosmos/cosmos-sdk/store/v2/types"

	"replayd/changeset"
)

// ErrNoCommit is returned by Take when the app committed nothing since the last call.
var ErrNoCommit = errors.New("no commit changeset recorded since the last Take")

// Listener implements storetypes.ABCIListener and keeps the changeset of the latest commit.
type Listener struct {
	changes   []changeset.Change
	committed bool
}

var _ storetypes.ABCIListener = (*Listener)(nil)

// ListenFinalizeBlock ignores the request; the driver already holds both messages.
func (listener *Listener) ListenFinalizeBlock(context.Context, abci.RequestFinalizeBlock, abci.ResponseFinalizeBlock) error {
	return nil
}

// ListenCommit copies the changeset, because the app may reuse the slice and the pairs.
func (listener *Listener) ListenCommit(_ context.Context, _ abci.ResponseCommit, pairs []*storetypes.StoreKVPair) error {
	listener.changes = make([]changeset.Change, 0, len(pairs))
	for _, pair := range pairs {
		listener.changes = append(listener.changes, changeset.Change{
			Store:  pair.StoreKey,
			Key:    append([]byte(nil), pair.Key...),
			Value:  append([]byte(nil), pair.Value...),
			Delete: pair.Delete,
		})
	}
	listener.committed = true
	return nil
}

// Take returns the recorded changeset and clears it. The app only logs a listener error, so the driver reads ErrNoCommit instead.
func (listener *Listener) Take() ([]changeset.Change, error) {
	if !listener.committed {
		return nil, ErrNoCommit
	}
	changes := listener.changes
	listener.changes, listener.committed = nil, false
	return changes, nil
}
