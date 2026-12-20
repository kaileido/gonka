package driver

import (
	"bytes"
	"fmt"

	abci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/types"
)

// validatorTracker follows the CometBFT validator sets around the replayed height.
// Block h is signed by the set of h-1 (last), carries the hash of the set of h (current) and of h+1 (next).
// Updates returned at h apply to the set of h+2.
type validatorTracker struct {
	last    *cmttypes.ValidatorSet
	current *cmttypes.ValidatorSet
	next    *cmttypes.ValidatorSet
}

// newValidatorTracker starts from the reference app's own validator set. It assumes the set did not change in the two heights before the first replayed height; checkStart and checkHeader prove that against the headers.
func newValidatorTracker(app App) (*validatorTracker, error) {
	validators, err := app.Validators()
	if err != nil {
		return nil, fmt.Errorf("read the validator set from the app state: %w", err)
	}
	set := cmttypes.NewValidatorSet(validators)
	return &validatorTracker{last: set, current: set.Copy(), next: set.Copy()}, nil
}

// checkHeader compares the tracked sets with the hashes in the block header.
func (tracker *validatorTracker) checkHeader(block *cmttypes.Block) error {
	if !bytes.Equal(tracker.current.Hash(), block.ValidatorsHash) {
		return &ChainMismatchError{Height: block.Height, Check: CheckValidatorsHash, Want: fmt.Sprintf("%X", block.ValidatorsHash), Got: fmt.Sprintf("%X", tracker.current.Hash())}
	}
	if !bytes.Equal(tracker.next.Hash(), block.NextValidatorsHash) {
		return &ChainMismatchError{Height: block.Height, Check: CheckNextValidatorsHash, Want: fmt.Sprintf("%X", block.NextValidatorsHash), Got: fmt.Sprintf("%X", tracker.next.Hash())}
	}
	return nil
}

// checkStart proves the start set, which signs the first replayed last commit, against the header of the height before the first replayed one.
func (tracker *validatorTracker) checkStart(previous *cmttypes.Block) error {
	if !bytes.Equal(tracker.last.Hash(), previous.ValidatorsHash) {
		return &ChainMismatchError{Height: previous.Height, Check: CheckPreviousValidatorsHash, Want: fmt.Sprintf("%X", previous.ValidatorsHash), Got: fmt.Sprintf("%X", tracker.last.Hash())}
	}
	return nil
}

// advance moves to the next height and applies the updates of the finished one to the set two heights ahead.
func (tracker *validatorTracker) advance(updates []abci.ValidatorUpdate) error {
	changes, err := cmttypes.PB2TM.ValidatorUpdates(updates)
	if err != nil {
		return fmt.Errorf("convert validator updates: %w", err)
	}
	following := tracker.next.Copy()
	if len(changes) > 0 {
		if err := following.UpdateWithChangeSet(changes); err != nil {
			return fmt.Errorf("apply validator updates: %w", err)
		}
	}
	tracker.last, tracker.current, tracker.next = tracker.current, tracker.next, following
	return nil
}
