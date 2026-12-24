package utils_test

import (
	"testing"

	"github.com/cometbft/cometbft/crypto/ed25519"
	comettypes "github.com/cometbft/cometbft/types"
	"github.com/stretchr/testify/require"

	"common/utils"
)

const (
	verifyTestChainID = "verify-test-chain"
	verifyTestHeight  = int64(2)
)

// Test flow:
// 1. Build validator sets whose voting power passes the CometBFT limit, once in a single validator and once only in the sum.
// 2. Call VerifyCommit with each set and an empty commit.
// 3. Expect an error that names the power problem, and no panic.
func TestVerifyCommitRejectsVotingPowerOverLimit(t *testing.T) {
	cases := []struct {
		name          string
		votingPowers  []int64
		expectedError string
	}{
		{
			name:          "single validator over the limit",
			votingPowers:  []int64{comettypes.MaxTotalVotingPower + 1},
			expectedError: "voting power can't be higher than",
		},
		{
			name:          "sum over the limit",
			votingPowers:  []int64{comettypes.MaxTotalVotingPower, comettypes.MaxTotalVotingPower},
			expectedError: comettypes.ErrTotalVotingPowerOverflow.Error(),
		},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			validators := make([]*comettypes.Validator, len(testCase.votingPowers))
			for i, votingPower := range testCase.votingPowers {
				validators[i] = comettypes.NewValidator(ed25519.GenPrivKey().PubKey(), votingPower)
			}

			var err error
			require.NotPanics(t, func() {
				err = utils.VerifyCommit(verifyTestChainID, &comettypes.Commit{}, verifyTestHeight, validators)
			})
			require.ErrorContains(t, err, testCase.expectedError)
		})
	}
}
