package driver

import (
	"bytes"
	"strings"
	"testing"
	"time"

	abci "github.com/cometbft/cometbft/abci/types"
	cmttypes "github.com/cometbft/cometbft/types"
)

// Test flow:
// 1. Take block 3 of a recorded chain, add one piece of duplicate-vote evidence to it and build the request.
// 2. Hash, Time, ProposerAddress, NextValidatorsHash, Misbehavior, Txs and Height equal the block's values, and the last commit carries both votes.
func TestBuildRequestCarriesTheBlockFields(t *testing.T) {
	chain := buildChain(replayedHeights)
	evidence, err := cmttypes.NewMockDuplicateVoteEvidence(2, time.Unix(2, 0).UTC(), "test-chain")
	if err != nil {
		t.Fatal(err)
	}
	block := cmttypes.MakeBlock(3, chain.blocks[3].Txs, chain.blocks[3].LastCommit, []cmttypes.Evidence{evidence})
	block.Time = chain.blocks[3].Time
	block.ValidatorsHash = chain.blocks[3].ValidatorsHash
	block.NextValidatorsHash = chain.blocks[3].NextValidatorsHash
	block.ProposerAddress = chain.blocks[3].ProposerAddress
	request, err := buildRequest(block, validatorsAt(2), 1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(request.Hash, block.Hash()) || len(request.Hash) == 0 {
		t.Fatalf("hash %X, block %X", request.Hash, block.Hash())
	}
	if !request.Time.Equal(block.Time) {
		t.Fatalf("time %s, block %s", request.Time, block.Time)
	}
	if !bytes.Equal(request.ProposerAddress, block.ProposerAddress) || len(request.ProposerAddress) == 0 {
		t.Fatalf("proposer %X, block %X", request.ProposerAddress, block.ProposerAddress)
	}
	if !bytes.Equal(request.NextValidatorsHash, block.NextValidatorsHash) || len(request.NextValidatorsHash) == 0 {
		t.Fatalf("next validators hash %X, block %X", request.NextValidatorsHash, block.NextValidatorsHash)
	}
	if len(request.Misbehavior) != 1 || request.Misbehavior[0].Type != abci.MisbehaviorType_DUPLICATE_VOTE {
		t.Fatalf("misbehavior %+v", request.Misbehavior)
	}
	if request.Height != 3 || len(request.Txs) != 1 || len(request.DecidedLastCommit.Votes) != 2 {
		t.Fatalf("request %+v", request)
	}
}

// Test flow:
// 1. Remove one signature from the last commit of block 3.
// 2. buildRequest fails because the commit has fewer signatures than the validator set of the previous height has validators.
func TestBuildRequestRejectsLastCommitOfWrongSize(t *testing.T) {
	chain := buildChain(replayedHeights)
	block := chain.blocks[3]
	block.LastCommit.Signatures = block.LastCommit.Signatures[:1]
	_, err := buildRequest(block, validatorsAt(2), 1)
	if err == nil || !strings.Contains(err.Error(), "last commit has 1 signatures") {
		t.Fatalf("unexpected error %v", err)
	}
}

// Test flow:
// 1. Give the reference an app that overwrites the bytes of its request after executing it.
// 2. Replay one height; the candidate still receives the block's transaction, hash and proposer, and the block itself is unchanged.
func TestRunGivesEachAppItsOwnRequest(t *testing.T) {
	chain := buildChain(replayedHeights)
	original := append([]byte(nil), chain.blocks[1].Txs[0]...)
	originalHash := chain.blocks[1].Hash()
	reference, candidate := newFakeApp(), newFakeApp()
	reference.mutateRequest = func(request *abci.RequestFinalizeBlock) {
		request.Txs[0][0] ^= 0xff
		request.Hash[0] ^= 0xff
		request.ProposerAddress[0] ^= 0xff
	}
	config := newConfig(chain, reference, candidate, t.TempDir(), &bytes.Buffer{})
	config.Count = 1
	if _, err := Run(config); err != nil {
		t.Fatal(err)
	}
	received := candidate.requests[0]
	if !bytes.Equal(received.Txs[0], original) || !bytes.Equal(received.Hash, originalHash) || !bytes.Equal(received.ProposerAddress, chain.blocks[1].ProposerAddress) {
		t.Fatalf("the candidate received a request changed by the reference: %+v", received)
	}
	if !bytes.Equal(chain.blocks[1].Txs[0], original) {
		t.Fatal("the block was changed through the request")
	}
}
