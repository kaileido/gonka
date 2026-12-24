# stream

The stream publisher of `inferenced`: an ABCI listener that copies each committed block into frames and a unix socket server that hands the frames to one reader process. It is for the operator who turns it on and for the developer of a reader, such as the read-node `readd` service. It observes the chain and never changes it: it writes no state, changes no gas and never blocks or fails baseapp.

## What it publishes

The messages are in `proto/gonka/stream/v1/frames.proto` (package `gonka.stream.v1`, Go package `stream/streamv1`). For each committed block the reader receives two frames, `BlockFrame` and `CommitFrame`:

- `BlockFrame`: `height`, `block_hash`, `time`, the `app_hash` the block produced, `finalize_response` (the whole `ResponseFinalizeBlock`, marshalled), `tx_hashes` (the CometBFT hash of each transaction), `txs` (the raw transactions, so a reader can rebuild the event CometBFT publishes for a transaction) and `app_version` (the version the binary was built with).
- `CommitFrame`: `height` and `writes`, one `StoreWrite` (`store`, `key`, `value`, `delete`) for every key written or deleted since the previous commit, grouped by store name and in write order within a store. The first block after `InitChain` therefore also carries the genesis writes.
- `GapFrame`: `from_height`, `to_height` (both included) and `reason`, for heights the reader will not receive.

## The socket

`<home>/data/stream.sock`, mode `0600`, started with the node services and closed with the app. The server serves one reader at a time. Every message in both directions is a 4-byte big-endian length followed by a `Frame` (server to reader) or a `ResumeRequest` (reader to server). `WriteFrame`, `ReadFrame`, `WriteResumeRequest` and `ReadResumeRequest` implement the framing for both sides.

1. The reader connects and sends a `ResumeRequest{from_height}`; `from_height = 0` (`ResumeFromOldest`) means the oldest height the ring holds.
2. The server sends the frames of every height from `from_height` on, then waits for the next block. If the reader asks for a height that the ring no longer holds, the first frame is a `GapFrame` that covers the dropped heights (`ReasonNotHeld`) and the blocks follow from the oldest held height.
3. The reader sends nothing else. A connection that does not send its request within `ResumeRequestTimeout` (5 s), or that stalls a write for `WriteTimeout` (10 s), is closed; the reader reconnects and resumes from the last height it processed.

## Configuration

The `[stream]` section of `app.toml`; it is written into a new home with the defaults below and the `read-node` profile turns it on ([`profiles/README.md`](../profiles/README.md)).

| Key | Default | Meaning |
| --- | --- | --- |
| `enabled` | `false` | Register the listener and start the socket. The node starts the socket only when `api.enable` or `grpc.enable` is true (gRPC is on by default); with both off the node refuses to start. |
| `ring-blocks` | `64` (`DefaultRingBlocks`) | Number of committed blocks kept in memory. It must be at least 1. |

The section is `[stream]` and not `[streaming]`: the SDK treats every key under `[streaming]` as a go-plugin service and replaces the whole streaming manager when it finds one.

## Failure behaviour

- The listener always returns nil and does no I/O: it copies into frames and pushes them into the ring under a mutex that is held only for the push of one entry. Neither a slow reader, an absent reader nor a full ring can delay `Commit`.
- The ring holds the newest `ring-blocks` blocks. A block that arrives when it is full evicts the oldest; a reader that needs an evicted height receives a `GapFrame` instead and must read that state again from the node.
- If `FinalizeBlock` produced no block frame for a committed height, the listener records `GapFrame{height, height, ReasonBlockNotCaptured}` and drops that block's writes.
- If the socket cannot start (the path exists and is not a socket, the directory is missing), the node logs an error and runs without the stream. A socket file left by an earlier run is replaced.
- Memory is bounded by `ring-blocks` blocks, not by bytes: the ring holds the frames of the largest blocks of the last `ring-blocks` heights, raw transactions included.

## Measuring the cost

`go test -bench . -run '^$' ./stream` reports `p99-ns` of `ListenFinalizeBlock` and `ListenCommit` on a block of 2,000 writes of 128 bytes and 50 transactions. `go test -bench CommitStreamOnOff -benchtime=40x -run '^$' ./gonkaapp` in `replayd/` runs the real app with the stream off and on. The gate that the stream adds at most 1 ms to the p99 of Commit is measured on a node, not by these.
