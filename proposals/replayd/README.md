# replayd: replaying recorded blocks into two builds of the app

`replayd` is a tool that runs the same recorded blocks through a reference build and a candidate build of the gonka app and compares what they produce, height by height. This document is for engineers who change `inference-chain` and want to know why the tool is built the way it is and what a green run does and does not show. How to run it, the flags and the output files are in [`replayd/README.md`](../../replayd/README.md), which also owns the list of what a green run does not prove.

## Problem

A refactor of `inference-chain` is safe only if it does not change state: for every block the chain has already produced, the new build must compute the same app hash, the same tx results and the same events. Unit tests of one module do not show that. Replaying the real chain does, but a full node needs a CometBFT home, a p2p stack and a database per build, and it cannot run two builds against one block at the same time.

## Approach

The tool links the app of `inference-chain` as a library and drives it in-process through the ABCI calls `FinalizeBlock` and `Commit`. It takes blocks and the recorded `/block_results` from a block source, builds the `RequestFinalizeBlock` itself, and feeds one copy to each of two apps that were restored from the same state-sync snapshot.

### Driver, source and app

- The driver owns the block-to-request step instead of the block source. `source.BlockSource` stays at two methods, `Block` and `Results`, so an RPC source and a blockstore source are interchangeable.
- The app is behind a small `driver.App` interface. `gonkaapp` adapts `app.New` of this checkout. A candidate built from another package path implements the same interface; a self-check runs the same adapter on both sides.
- `app.New` is built with the node's own base-app options (`server.DefaultBaseappOptions`), so the app is wired as in a node, from a fixed option set (home, chain ID, default pruning, no-op mempool); `app.toml` is not read. `Open` refuses to run when `IS_TEST_NET` or `INFERENCE_EXIT_AFTER_ONE_BLOCK` is set, because both change what the app computes or stop the process.
- `replayd/go.mod` copies `godebug cryptocustomrand=1` and the `replace` block of `inference-chain/go.mod`. `godebug` only applies from the main module, so without it a replay would diverge on the deterministic DKG encryption.
- Replaying through CometBFT's own replay mode against a stored block store was rejected: it needs a CometBFT home per side and cannot run two apps against one block.

### The request and the validator set

The request mirrors `BlockExecutor.applyBlock`: `Hash`, `NextValidatorsHash`, `ProposerAddress`, `Height`, `Time`, `DecidedLastCommit`, `Misbehavior` and `Txs`. The reference and the candidate each receive their own copy, made by encoding and decoding the request, so that an app that changes its request, or the byte slices that it shares with the block, cannot change what the other app sees.

`DecidedLastCommit` needs the validator set that signed the previous block. The tracker derives that set from the reference app's staking state at the start height and then applies the `ValidatorUpdates` of each response, which take effect two heights later. The tracker assumes the validator set did not change in the two heights before the first replayed height. Three checks turn a wrong assumption into an immediate error: the tracked set must hash to the `ValidatorsHash` of the block before the first replayed one, each replayed header must match the tracked `ValidatorsHash` and `NextValidatorsHash`, and every last-commit signature address must belong to the tracked validator at that index.

### Order of work at one height

1. The reference runs `FinalizeBlock`.
2. The reference's response is checked against the chain: the app hash and the results hash against the next header, and the tx results, events, validator updates and consensus param updates against the recorded `/block_results`.
3. The candidate runs `FinalizeBlock`.
4. The reference commits, then the candidate commits, and each commit is checked against the app hash of its response.
5. The two summaries are compared and one line is written.

Nothing is committed before step 4, so an error in steps 1 to 3 leaves both homes at the previous height and the run can resume. Checking the reference against the chain before the candidate runs makes a failure of the reference a chain mismatch and never a divergence: a divergence always means the candidate differs from a reference that matches the chain.

### What is compared

The summary of a height holds the app hash, each tx result (code, codespace, gas wanted, gas used, and hashes of the data, the log and the info), a hash over all block and tx events with the size of each group, a hash over the validator updates, a hash over the consensus param updates (a marker for none), and a hash of the changeset. The log and the info are compared although they are not part of `LastResultsHash`, because clients read the codespace and the error text.

The changeset hash is sha256 over the length-prefixed `(store, key, value, delete)` tuples in emitted order. The order is deterministic in the app and part of the contract, so a reordering is reported as a divergence. The changeset is captured through the native `ABCIListener` of the base app, which sees the writes of every persistent store at commit time.

### Resume

`lines.jsonl` and `msgindex.json` are continued when the run is started again with the same `--out`. The run appends only when the last line of `lines.jsonl` and the `indexed_through` height of `msgindex.json` both equal the height of both homes, so a gap cannot be written silently; a run that was killed before it wrote the index cannot be continued. A run refuses an output directory that holds a divergence, because both homes committed the divergent height. After a divergence or a failed candidate commit the homes are not at one height or the candidate holds the wrong state, so both homes are restored and a new `--out` is used.

### Block sources

The RPC source reads `/block` and `/block_results`. The blockstore source opens `blockstore.db` and `state.db` read-only with goleveldb, which takes a lock on the directory, so it is used on a copy of an archive. A source that exports the recorded blocks and results to files would fit behind the same interface; it was not built, because the RPC source covers the same data.

## Alternatives considered

- **A tracker for `ConsensusHash` beside the validator tracker.** It needs the starting consensus params and the same delay bookkeeping. The recorded `/block_results` already carries the updates, so one check against it covers the param updates, the events and the rest without a second tracker.

## Testing

The unit tests use a fake key-value app behind `driver.App` and a recorded fake chain, so every chain check can be broken one field at a time. One test opens the real app on two temporary homes, runs block 1 through `gonkaapp` and checks that the commit, the captured changes, the validators and the summaries behave as the driver expects. The gates and the CI jobs are listed in `replayd/README.md`.
