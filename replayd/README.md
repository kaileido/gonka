# replayd

`replayd` checks that the gonka app linked into it reproduces the recorded chain height by height, and compares two copies of that app. It links the app of `inference-chain` as a library, feeds it recorded blocks in-process (no p2p, no CometBFT node) and compares what the app produces. Both copies run the code of the one binary, so a code change shows up as a `ChainMismatchError` against the recorded chain, which writes no divergence bundle; the pairwise comparison reports differences between the two homes, such as a different restored state or a non-deterministic result. The reasoning behind the design is in [`proposals/replayd/README.md`](../proposals/replayd/README.md).

Readers: engineers who change `inference-chain` and need to show that a refactor does not change state.

## What one run does

1. Two homes, one for the reference and one for the candidate, are restored from the same local state-sync snapshot (`--snapshots`, `--snapshot-height`). The run stops before replaying if the two homes are not at the same height and app hash.
2. For each height `h` the driver builds the `RequestFinalizeBlock` as `BlockExecutor.applyBlock` does and gives each app its own copy. The reference runs `FinalizeBlock`, the result is checked against the chain (step 3), the candidate runs `FinalizeBlock`, and then both apps `Commit`. The store writes of each commit are captured through a native `ABCIListener`.
3. The reference is checked against the chain before anything is committed: its app hash must equal `AppHash` of block `h+1`, the hash of its tx results must equal `LastResultsHash` of block `h+1`, and its tx results (code, codespace, gas, data, log, info), events, validator updates and consensus param updates must equal the recorded `/block_results`. The validator set that signs the last commit of the first replayed block must match the `ValidatorsHash` of the block before it, and each replayed header must match the tracked `ValidatorsHash` and `NextValidatorsHash`. A mismatch is a `ChainMismatchError`: the reference replay itself is wrong, not the candidate.
4. One JSON line per height goes to `<out>/lines.jsonl`: `height`, `app_hash_reference`, `app_hash_candidate`, `txs` (`code`, `codespace`, `gas_wanted`, `gas_used`, `data_sha256`, `log_sha256`, `info_sha256`), `events_sha256`, `changeset_sha256`, `validator_updates_sha256`, `consensus_param_updates_sha256`. The `txs` and the hashes come from the reference; a candidate that differs in any of them is a divergence.
5. On the first divergence the run stops and writes `<out>/divergence/<h>/` with `reference_changeset.jsonl`, `candidate_changeset.jsonl`, `reference_finalize.json`, `candidate_finalize.json` and `report.json`. The report and the error message name the first differing store and key (hex), found by walking both changesets in emitted order.
6. `<out>/msgindex.json` holds `indexed_through` (the last height covered) and `type_urls`, which maps each message type URL to the heights where it appears, so you can pick heights that exercise a package. Only top-level messages of a transaction are indexed; messages wrapped in `MsgExec` are not unwrapped. Transactions the decoder rejects are listed under `<undecodable>`. The file is written when the run ends, also on an error or a divergence; a run that is killed does not write it.

## Block sources

- `--rpc <url>` reads `/block` and `/block_results` of a CometBFT RPC server; no other endpoint is called. The recorded results are the RPC's JSON form of the response, and `rpc_test.go` checks that this form keeps the fields the chain check compares, with every consensus param set.
- `--blockstore <data dir>` opens `blockstore.db` and `state.db` read-only. Open a copy of an archive, because the databases are locked while a node runs on them.

## Usage

```
replayd --reference-home H1 --candidate-home H2 --snapshots SNAPSHOTS_DIR --snapshot-height 500 \
  --chain-id ID --count 2000 --out OUT --blockstore CHAIN_DATA_DIR
```

Flags (all in `cmd/replayd/main.go`): `--reference-home`, `--candidate-home` (required, created if missing), `--snapshots` (snapshots directory copied into each fresh home through a `.partial` sibling, so a copy that stopped halfway is redone), `--snapshot-height`, `--snapshot-format` (default 3), `--chain-id` (required), `--initial-height` (default 1), `--count` (required, positive), `--out` (required), and exactly one of `--rpc` and `--blockstore`.

The first replayed height is `snapshot-height + 1`. The source must hold blocks `snapshot-height` through `snapshot-height + count + 1`: the block before the first one carries the validator set that signs its last commit, and the block after the last one carries the expected hashes. The snapshot height and the height before it must not have returned validator updates, because the tracker starts from the validator set in the app state; otherwise the run stops with a validators hash mismatch. The same holds for a resumed run, where the height of the homes plays the role of the snapshot height. Exit status 1 means a divergence, a chain mismatch or an error; the rate in heights per second is printed at the end.

## Resuming

A home that already holds committed state is not restored again, and `lines.jsonl` and `msgindex.json` in `--out` are continued, not replaced. A run continues only when the last line of `lines.jsonl` and `indexed_through` in `msgindex.json` are the height both homes are at, and when `<out>/divergence/` is empty or missing; otherwise it stops and says so. A run that was killed before it wrote `msgindex.json` cannot be continued; use a new `--out` and restore both homes.

- After a chain mismatch, or an error in a `FinalizeBlock` of either app, both homes are at the previous height and the run can be started again with the same flags.
- If a `Commit` of the candidate fails after the reference committed, the error says the reference is already at that height. The homes are one height apart, so restore both homes from the snapshot and use a new `--out`.
- After a divergence the candidate home holds the diverging state. Fix the candidate, restore both homes from the snapshot and use a new `--out`.

## What a green run does not prove

A run with zero divergences and no chain mismatch shows that, for the replayed heights, both builds produced the same app hash, tx results, events, validator updates, consensus param updates and store writes, and that the reference matched the chain. It does not show:

- **Proposal handling and the mempool.** `PrepareProposal`, `ProcessProposal` and `CheckTx` are not driven, only `FinalizeBlock` and `Commit`. Gonka has a custom `PrepareProposal` (`inference-chain/app/group_gas_proposal.go`), so a change there, or to ante handlers that only run in `CheckTx`, is invisible. Vote extensions are not driven either; no extension handler is registered in `inference-chain/app` today.
- **Node configuration.** `app.toml` and `config.toml` are not read. The app is built with the node's base-app options (`server.DefaultBaseappOptions`) from a fixed option set: the home, the chain ID, the default pruning strategy, the no-op mempool, the IAVL fast node and cache size settings, and `[stream] enabled`. A setting that only a node's configuration file changes is not exercised.
- **Snapshot restore.** Both homes restore the same snapshot with the same code, so a restore bug that both share shows up only as a chain mismatch.
- **Other machines.** Both apps run in one process on one machine with one Go toolchain. A difference between architectures, between toolchains, or between this build and the deployed binary is not seen, and the two apps share process-wide state such as the SDK config and the denom registry.
- **Heights and messages that were not replayed.** Only the messages that occur in the replayed heights are exercised; use `msgindex.json` to choose heights. Messages inside `MsgExec` are not indexed.
- **Anything outside the compared outputs.** Queries, gRPC and REST responses, logs of the app, and state that the app keeps only in memory are not compared.
- **Events and logs beyond what the source returns.** They are compared as the block source returns them; the RPC source returns the JSON decoding of `/block_results`.

## Smoke on a local chain

A single-validator chain from this checkout is enough to exercise the harness without any mainnet data:

1. Build `inferenced` from `inference-chain/cmd/inferenced` and create a home with `init`, `genesis add-genesis-account`, `genesis gentx`, `genesis collect-gentxs` and `genesis patch-genesis`, following `inference-chain/scripts/init-docker-genesis.sh`. The participant URL in the gentx must not point to localhost.
2. Set `app.state-sync.snapshot-interval` (for example 500) and a short `consensus.timeout_commit`, and set `app_state.inference.params.epoch_params.epoch_length` in the genesis to a value larger than the run: a chain without ML nodes halts at the first epoch transition with "no eligible participants".
3. Start the chain without `IS_TEST_NET`, send bank transfers, and copy the `data/snapshots` directory once the chain is past the heights to replay.
4. Run `replayd` with `--rpc` on the running chain (or `--blockstore` on a copy of its `data/blockstore.db` and `data/state.db`), `--snapshots` on the copy and `--snapshot-height` on one of its snapshots.

## Storage settings

The storage change of `inference-chain/profiles` changes how a node stores state (Pebble, IAVL fast node on, a smaller IAVL cache, see [`inference-chain/profiles/README.md`](../inference-chain/profiles/README.md)) and must change nothing the chain computes. `gonkaapp.Options` takes `DBBackend`, `IAVLDisableFastNode` and `IAVLCacheSize` so that a test can give the two apps different storage; the zero values keep goleveldb, fast node on and no IAVL node cache, which is what every other test and every run of the command uses.

`TestStorageSettingsLeaveTheAppHashAndWritesUnchanged` starts two apps from one genesis, one on goleveldb with fast node off and the SDK default cache, one on Pebble with fast node on and `DefaultIAVLCacheSize`, and runs signed bank sends through both for four blocks. At each height it compares the app hash, the tx results with their gas, the events and the store writes, and it shows that a flipped value byte in one side's writes is reported. Four small blocks never fill an IAVL cache, so the test shows that the backend and the fast node leave state alone and says nothing about eviction at a cache size.

The storage gate itself runs on a node, not in this test, and the change that adds the profiles does not run it. A read node runs the read-node profile for 7 days with an identical app hash and no halt, because CometBFT stops a node whose app hash differs. Over 24 h side by side with a goleveldb node on the same host, `/metrics` and pprof must show RSS under 2.5 GB and GC under 15% of CPU samples, with p50 and p99 query latency not worse. The cache size that passes replaces `DefaultIAVLCacheSize` in `inference-chain/app/node_defaults.go`.

replayd reads a CometBFT blockstore, a state database and the snapshot metadata database of a source node only as goleveldb. A home created with the new defaults is on Pebble, so before the first start of a local chain for the smoke run above set `db_backend` and `app-db-backend` to `"goleveldb"` in its `config.toml` and `app.toml`. Reading Pebble homes is not built.

## Stream publisher

The stream publisher of `inference-chain/stream` ([`inference-chain/stream/README.md`](../inference-chain/stream/README.md)) must change nothing the chain computes. `gonkaapp.Options` takes `StreamEnabled`, which sets `[stream] enabled`, and `ExtraListeners`, which run after the publisher's listener and before the capture listener. `TestStreamPublisherLeavesTheAppHashGasEventsAndWritesUnchanged` runs one chain with the publisher off and one with it on and compares the app hash, the tx results with their gas, the events and the store writes at every height, and checks that the frames in the ring equal the finalize response and the captured writes. `TestNeutralityCheckFailsWhenAListenerMutatesAWriteOrGas` runs the same comparison with a listener that flips a write value or raises a gas value in place, and it must report both. `go test -bench CommitStreamOnOff -benchtime=40x -run '^$' ./gonkaapp` reports the p99 of `FinalizeBlock` and `Commit` with the publisher off and on; a shared machine is too noisy to resolve 1 ms, so the commit gate runs on a node.

## Gates

Run from `replayd/`: `go build ./...`, `go vet ./...`, `gofmt -l .`, `go test -race ./...`, `golangci-lint run ./...`. CI runs the build and tests in `.github/workflows/verify.yml` and the lint in `.github/workflows/replayd_lint.yml`, which also runs on a change under `inference-chain/` because `replayd` links it through `replace`.

The unit tests use a fake key-value app behind `driver.App`, real `gonkaapp` commits on temporary homes (also the two-storage-settings test above), recorded RPC responses served through an in-memory HTTP transport and a temporary leveldb; none uses a network or a sleep. The injected-byte test is `TestRunDetectsInjectedByte` in `driver/driver_test.go`.
