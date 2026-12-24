package chainstream

import (
	"encoding/hex"
	"testing"
	"time"

	"common/queryapi/docs"

	abci "github.com/cometbft/cometbft/abci/types"
	sdkerrors "github.com/cosmos/cosmos-sdk/types/errors"
	"github.com/productscience/inference/x/inference/types"
	"github.com/stretchr/testify/require"
)

const testReaddURL = "http://readd.test"

type fixedClock struct{ now time.Time }

func (c *fixedClock) Now() time.Time                       { return c.now }
func (c *fixedClock) After(time.Duration) <-chan time.Time { return nil }

func blockHash(height int64) []byte { return []byte{0xb0, byte(height >> 8), byte(height)} }

func wrote(prefixes ...byte) []docs.Dep {
	written := []docs.Dep{}
	for _, prefix := range prefixes {
		written = append(written, docs.Dep{Store: types.StoreKey, Prefix: []byte{prefix}})
	}
	return written
}

func commit(height int64, prefixes ...byte) docs.CommitEvent {
	return docs.CommitEvent{Height: height, BlockHash: blockHash(height), Written: wrote(prefixes...)}
}

func trustedAt(t *testing.T, height int64) (*Follower, *fixedClock) {
	t.Helper()
	clock := &fixedClock{now: time.Unix(1_700_000_000, 0)}
	follower, err := New(testReaddURL, clock)
	require.NoError(t, err)
	follower.Apply(commit(height))
	follower.NodeBlock(height, hex.EncodeToString(blockHash(height)))
	require.True(t, follower.Covers(height))
	return follower, clock
}

func answerAt(height int64, value string) abci.ResponseQuery {
	return abci.ResponseQuery{Height: height, Value: []byte(value)}
}

func isHit(follower *Follower, method string) bool {
	_, _, hit := follower.Lookup(method, nil)
	return hit
}

// Test flow:
//  1. Build a follower from an empty setting, a URL without a scheme and an http URL.
//  2. Expect no follower, an error and a follower.
func TestNew_EmptySettingBuildsNothing(t *testing.T) {
	follower, err := New("", docs.SystemClock{})
	require.NoError(t, err)
	require.Nil(t, follower)

	_, err = New("readd:26680", docs.SystemClock{})
	require.Error(t, err)

	follower, err = New(testReaddURL, docs.SystemClock{})
	require.NoError(t, err)
	require.NotNil(t, follower)
}

// Test flow:
//  1. Keep a Params answer at 10; blocks 11 and 12 write other keys.
//  2. Expect a hit that names height 12, and no hit for another request.
//  3. Block 13 writes the params key: expect a miss.
func TestLookupHitUntilDependencyWritten(t *testing.T) {
	follower, _ := trustedAt(t, 10)
	follower.Keep(methodParams, nil, answerAt(10, "params"), 10)
	follower.Apply(commit(11, types.EpochsPrefix.Bytes()...))
	follower.Apply(commit(12, types.PartialUpgradePrefix.Bytes()...))

	answer, asOf, hit := follower.Lookup(methodParams, nil)
	require.True(t, hit)
	require.Equal(t, int64(12), asOf)
	require.Equal(t, answerAt(12, "params"), answer)
	_, _, hit = follower.Lookup(methodParams, []byte("other"))
	require.False(t, hit)

	follower.Apply(commit(13, types.ParamsKey[0]))
	require.False(t, isHit(follower, methodParams))
}

// Test flow:
//  1. Look up an unlisted query, then a listed one before any block came from both sides.
//  2. Expect asOf 0 for both, so neither answer is kept.
func TestLookupOffersNothingToKeepWithoutTrust(t *testing.T) {
	follower, _ := trustedAt(t, 10)
	_, asOf, _ := follower.Lookup("/inference.inference.Query/DevshardEscrow", nil)
	require.Zero(t, asOf)

	untrusted, err := New(testReaddURL, &fixedClock{})
	require.NoError(t, err)
	untrusted.Apply(commit(10))
	_, asOf, _ = untrusted.Lookup(methodParams, nil)
	require.Zero(t, asOf)
	untrusted.Keep(methodParams, nil, answerAt(10, "params"), asOf)
	require.Empty(t, untrusted.entries)
}

// Test flow:
//  1. Keep an answer at 10, then learn of block 11 from the node.
//  2. Expect a miss until the stream delivers block 11.
func TestLookupMissesWhenStreamBehindAnnouncedBlock(t *testing.T) {
	follower, _ := trustedAt(t, 10)
	follower.Keep(methodParams, nil, answerAt(10, "params"), 10)
	require.True(t, isHit(follower, methodParams))

	follower.NoteHeight(11)
	require.False(t, isHit(follower, methodParams))
	follower.Apply(commit(11))
	require.True(t, isHit(follower, methodParams))
}

// Test flow:
//  1. Offer an answer the node gave at 19 to a request sent when the stream was at 20.
//  2. Expect a miss.
func TestKeepRefusesAnswerOlderThanStream(t *testing.T) {
	follower, _ := trustedAt(t, 20)
	follower.Keep(methodParams, nil, answerAt(19, "old"), 20)
	require.False(t, isHit(follower, methodParams))
}

// Test flow:
//  1. Send a request at 20; block 21 writes its key before the answer is kept.
//  2. Expect a miss.
//  3. Keep the answer of a request sent at 21, then a late one from 20: expect the newer answer.
func TestWriteDuringRequestInvalidatesAnswer(t *testing.T) {
	follower, _ := trustedAt(t, 20)
	_, asOf, _ := follower.Lookup(methodParams, nil)
	follower.Apply(commit(21, types.ParamsKey[0]))
	follower.Keep(methodParams, nil, answerAt(20, "before"), asOf)
	require.False(t, isHit(follower, methodParams))

	follower.Keep(methodParams, nil, answerAt(21, "after"), 21)
	follower.Keep(methodParams, nil, answerAt(20, "before"), asOf)
	answer, _, hit := follower.Lookup(methodParams, nil)
	require.True(t, hit)
	require.Equal(t, "after", string(answer.Value))
}

// Test flow:
//  1. Keep an open challenge: expect a miss. Keep the empty list: expect a hit.
//  2. Keep "not found" for epoch group data and for params: expect a hit only for the first.
func TestOpenChallengesKeptOnlyWhenEmpty(t *testing.T) {
	follower, _ := trustedAt(t, 10)
	follower.Keep(methodOpenChallenges, nil, answerAt(10, "challenge"), 10)
	require.False(t, isHit(follower, methodOpenChallenges))
	follower.Keep(methodOpenChallenges, nil, answerAt(10, ""), 10)
	require.True(t, isHit(follower, methodOpenChallenges))

	missing := abci.ResponseQuery{Height: 10, Codespace: sdkerrors.RootCodespace, Code: sdkerrors.ErrKeyNotFound.ABCICode()}
	follower.Keep(methodEpochGroupData, nil, missing, 10)
	require.True(t, isHit(follower, methodEpochGroupData))
	follower.Keep(methodParams, nil, missing, 10)
	require.False(t, isHit(follower, methodParams))
}

// Test flow:
//  1. Keep an answer, then apply a gap: expect a miss.
//  2. Keep it again, then apply the first event after a 410: expect a miss.
//  3. Keep it again, then apply a write to the upgrade store: expect a miss for 100 blocks, also for a new answer.
func TestGapResyncAndUpgradeDropEveryEntry(t *testing.T) {
	follower, _ := trustedAt(t, 10)
	keep := func(height int64) { follower.Keep(methodParams, nil, answerAt(height, "params"), height) }

	keep(10)
	follower.Apply(docs.CommitEvent{Height: 14, Resync: true})
	require.False(t, isHit(follower, methodParams))

	keep(14)
	require.True(t, isHit(follower, methodParams))
	resumed := commit(20)
	resumed.Resync = true
	follower.Apply(resumed)
	require.False(t, isHit(follower, methodParams))

	keep(20)
	require.True(t, isHit(follower, methodParams))
	upgraded := commit(21)
	upgraded.Written = []docs.Dep{{Store: docs.UpgradeStore, Prefix: []byte{1}}}
	follower.Apply(upgraded)
	follower.Apply(commit(21 + docs.WindowBlocks))
	keep(21 + docs.WindowBlocks)
	require.False(t, isHit(follower, methodParams))
	follower.Apply(commit(22 + docs.WindowBlocks))
	require.True(t, isHit(follower, methodParams))
}

// Test flow:
//  1. Keep an answer; 30 seconds after the last event expect a hit.
//  2. One second later expect a miss.
func TestSilentStreamStopsAnswering(t *testing.T) {
	follower, clock := trustedAt(t, 10)
	follower.Keep(methodParams, nil, answerAt(10, "params"), 10)
	clock.now = clock.now.Add(QuietLimit)
	require.True(t, isHit(follower, methodParams))
	clock.now = clock.now.Add(time.Second)
	require.False(t, isHit(follower, methodParams))
}

// Test flow:
//  1. Keep an answer at 10 and advance 100 blocks without a write: expect a miss.
//  2. Keep an equal answer: expect hits again. Advance 100 blocks more and keep a different answer.
//  3. Expect the query to stay off, also for later answers.
func TestSelfCheckDisablesMethodOnMismatch(t *testing.T) {
	follower, _ := trustedAt(t, 10)
	follower.Keep(methodParams, nil, answerAt(10, "params"), 10)
	follower.Apply(commit(109))
	require.True(t, isHit(follower, methodParams))
	follower.Apply(commit(110))
	require.False(t, isHit(follower, methodParams))
	follower.Keep(methodParams, nil, answerAt(110, "params"), 110)
	require.True(t, isHit(follower, methodParams))

	follower.Apply(commit(210))
	follower.Keep(methodParams, nil, answerAt(210, "changed"), 210)
	require.False(t, isHit(follower, methodParams))
	follower.Keep(methodParams, nil, answerAt(210, "changed"), 210)
	require.False(t, isHit(follower, methodParams))
}

// Test flow:
//  1. Two requests are sent at 10; the node commits block 11, which writes the key, between their answers.
//  2. Keep the answer from 11 first, then the different one from 10.
//  3. Expect the query to stay on.
func TestSelfCheckIgnoresAnswerFromLaterBlock(t *testing.T) {
	follower, _ := trustedAt(t, 10)
	follower.Keep(methodParams, nil, answerAt(11, "after"), 10)
	follower.Keep(methodParams, nil, answerAt(10, "before"), 10)
	follower.Apply(commit(11, types.ParamsKey[0]))
	follower.Keep(methodParams, nil, answerAt(11, "after"), 11)
	require.True(t, isHit(follower, methodParams))
}

// Test flow:
//  1. Keep an EpochInfo answer given at 10; after block 11 expect a hit whose body names 11.
//  2. Advance to 110 and keep the same state answered at 110: expect the query to stay on.
func TestEpochInfoNamesTheCurrentHeight(t *testing.T) {
	follower, _ := trustedAt(t, 10)
	infoAt := func(height int64) abci.ResponseQuery {
		info := types.QueryEpochInfoResponse{BlockHeight: height, LatestEpoch: types.Epoch{Index: 7}}
		value, err := info.Marshal()
		require.NoError(t, err)
		return abci.ResponseQuery{Height: height, Value: value}
	}
	follower.Keep(methodEpochInfo, nil, infoAt(10), 10)
	follower.Apply(commit(11))
	answer, _, hit := follower.Lookup(methodEpochInfo, nil)
	require.True(t, hit)
	require.Equal(t, infoAt(11), answer)

	follower.Apply(commit(110))
	require.False(t, isHit(follower, methodEpochInfo))
	follower.Keep(methodEpochInfo, nil, infoAt(110), 110)
	require.True(t, isHit(follower, methodEpochInfo))
}

// Test flow:
//  1. The stream and the node give different hashes for height 11: expect the follower to cover nothing.
//  2. Both give the same hash for height 12: expect it to stay off.
//  3. On a fresh follower a gap ends at the node's height: expect it to stay trusted.
func TestHashMismatchTurnsFollowerOff(t *testing.T) {
	follower, _ := trustedAt(t, 10)
	follower.Keep(methodParams, nil, answerAt(10, "params"), 10)
	follower.Apply(commit(11))
	follower.NodeBlock(11, "FF")
	require.False(t, follower.Covers(10))
	require.False(t, isHit(follower, methodParams))
	follower.Apply(commit(12))
	follower.NodeBlock(12, hex.EncodeToString(blockHash(12)))
	require.False(t, follower.Covers(12))

	resumed, _ := trustedAt(t, 10)
	resumed.NodeBlock(14, "AA")
	resumed.Apply(docs.CommitEvent{Height: 14, Resync: true})
	require.True(t, resumed.Covers(14))
}

// Test flow:
//  1. Keep an answer for one request, then answers for another request 200 blocks later.
//  2. Expect only the second entry to be held.
func TestOldEntriesAreRemoved(t *testing.T) {
	follower, _ := trustedAt(t, 10)
	follower.Keep(methodEpochGroupData, []byte("1"), answerAt(10, "one"), 10)
	follower.Apply(commit(10 + sweepBlocks))
	follower.Keep(methodEpochGroupData, []byte("2"), answerAt(10+sweepBlocks, "two"), 10+sweepBlocks)
	require.Len(t, follower.entries, 1)
	_, _, hit := follower.Lookup(methodEpochGroupData, []byte("2"))
	require.True(t, hit)
}
