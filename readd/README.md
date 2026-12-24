# readd

`readd` is the read service of a gonka read node. It is the one reader of the unix socket that `inferenced` publishes with `[stream] enabled = true` ([`inference-chain/stream/README.md`](../inference-chain/stream/README.md)), keeps what it reads in its own Pebble database and serves it to the processes that today poll the node: a gRPC and an SSE subscription, a CometBFT-compatible `/websocket` for the devshard escrow events, an immutable cache of `block_results` and secondary indexes that answer two queries the node can only answer by scanning a whole store. It is for operators who run a read node and for developers of its consumers. It never writes to the node and never answers from data it does not hold.

## Data flow

1. The ingest reader dials `<home>/data/stream.sock` and sends `ResumeRequest{from_height}` with the last height it stored plus one (0 for an empty store, which means the oldest height the node ring holds). A `BlockFrame` and the `CommitFrame` of the same height are stored together in one batch; a `GapFrame` is stored as it is. A dropped connection is dialled again after `DefaultReconnectDelay` (2 s). If the node ring no longer holds the resume height, the node sends a gap first and the gap is stored, so a subscriber sees the hole.
2. The store keeps `h/<height>` (the block frame without the finalize response and the transactions), `fb/<height>` (the finalize response and the raw transactions), `cs/<height>` (the store writes) and `gp/<from height>` (gaps), all keyed with the height as 8 big-endian bytes. Retention is `--retention-heights` for `h/`, `fb/` and `gp/` (default 200,000) and `--changeset-retention-heights` for `cs/` (default 20,000); older keys are removed in the batch that stores a new height.
3. After a height is stored it goes to the broker. A subscriber replays history from the store without a queue until it is within `LiveCatchUpHeights` (32) of the tip, then registers its own bounded live queue (`SubscriberBufferEntries`, 256) and replays the last stretch, dropping duplicates by height. A subscriber that does not keep up is closed with `ErrSlowSubscriber` and resubscribes from the last height it received; the ingest reader never waits for a subscriber.
4. The batch that stores a height also applies its writes to the secondary indexes under `ix/` and moves each index marker `ix/meta/<name>`, so after a crash an index is at exactly the height the store holds. `ix/feegrant/granter/` holds each fee allowance by granter and `ix/feegrant/primary/` the node's own key order, which its `next_key` can name; `ix/eps/<epoch>` holds the epoch performance summaries by epoch. A skipped height, a gap above the marker or a write that does not decode removes the marker: the index is stale and is bootstrapped again.
5. An index with no marker is bootstrapped from `--node-rpc` with read-only `abci_query` calls at one height H, one at a time: every page of `auth.v1beta1.Query/Accounts`, then every page of `feegrant.v1beta1.Query/Allowances` for each account (1.17 million accounts took 15 minutes against a mainnet node on the same, loaded host). The changesets stored above H are then replayed and the marker is set. The summaries come from every page of `inference.Query/EpochPerformanceSummaryAll` at H. A changeset above H that is not held, or H pruned on the node, fails the attempt, and the wait before the next one doubles from 1 minute up to 1 hour. A gap starts the rebuild 1 minute later, so a flapping stream does not start a crawl per gap, and a node that does not answer its height is asked again after 1 minute without doubling that wait.

## Run

```
readd --home $HOME_DIR --node-rpc http://127.0.0.1:26657
```

| Flag | Default | Meaning |
| --- | --- | --- |
| `--home` | none | Node home. The socket is `<home>/data/stream.sock` and the store is `<home>/data/readd`. |
| `--socket`, `--data-dir` | derived from `--home` | Override the socket path and the store directory. Without `--home` both are required. |
| `--http-listen` | `127.0.0.1:26680` | SSE, `/websocket` and the block cache. |
| `--grpc-listen` | `127.0.0.1:26690` | gRPC `gonka.stream.v1.Stream`. |
| `--node-rpc` | `http://127.0.0.1:26657` | CometBFT RPC that everything readd does not hold is forwarded to and that the indexes are bootstrapped from. |
| `--retention-heights` | `200000` | Heights that keep their header and finalize record. |
| `--changeset-retention-heights` | `20000` | Heights that keep their store writes. |
| `--websocket-enabled` | `true` | Serve `/websocket`. |
| `--websocket-event-types` | `devshard_escrow_created,devshard_escrow_settled` | Event types `/websocket` serves. |
| `--shadow-sample-rate` | `0` | Fraction of index answers, from 0 to 1, also asked of the node at the same height and compared byte for byte. |
| `--index-max-lag-heights` | `5` | Heights an index may be behind the node's latest height and still answer; a larger lag is `Unavailable`. 0 refuses whenever a block is still on its way. |

The raw transactions of the stored heights are part of `fb/`, so the store holds them for `--retention-heights` heights.

## gRPC

`gonka.stream.v1.Stream/Subscribe(SubscribeRequest) returns (stream StreamEvent)`, defined in [`inference-chain/proto/gonka/stream/v1/subscribe.proto`](../inference-chain/proto/gonka/stream/v1/subscribe.proto). The stream messages carry gogoproto time fields, so a client must force the codec `grpcapi.Codec()` (`grpc.ForceCodecV2`), as the cosmos-sdk clients do with their own.

- `from_height = 0` starts after the tip and a negative `from_height` is refused (`InvalidArgument`, HTTP 400). At most `MaxSubscribers` (100, the client limit of the `/websocket` shim) gRPC and SSE subscriptions run at once; one more is refused with `ResourceExhausted` or HTTP 503. A height below the oldest held height fails with `OutOfRange` and a message that names the oldest held height. A request for `HEIGHTS`, `UNITS`, `EPOCH` or `PARAMS` below the oldest held changeset fails the same way, so `written_units` is never silently empty for a held height.
- `topics` empty means every topic. `HEIGHTS` sends `num_txs` and the written units (store and first key byte) of each block. `EVENTS` sends each ABCI event of the transactions (`tx_index` is the position in the block, `tx_hash` its CometBFT hash) and of the block itself (`tx_index = -1`), filtered by `event_types`; the attribute keys and values are the strings the chain emitted. `UNITS` sends the writes whose store and key prefix match one of `units`. `EPOCH` sends the effective epoch index when a block writes it, `PARAMS` the stored inference params bytes when a block writes them.
- A gap body (`GapBody`, heights `from_height` to `to_height`) is sent whatever the topics, at the first height it covers, whenever the stream passes heights readd did not receive. The epoch phase is not part of `EpochBody` yet.

`cosmos.feegrant.v1beta1.Query/AllowancesByGranter` is served under the node's method name with the node's request and response messages, and its bytes are those of the node at the index height, pagination included. The paginator is chosen at bootstrap from the node's Cosmos SDK version, because v0.53 and later versions name `next_key` differently. The answer carries the height in `x-cosmos-block-height`; a request that asks for another height than 0 or that one is `OutOfRange`, and an index is `Unavailable` while it is not ready or lags the node, as below. `inference.inference.Query/EpochPerformanceSummary` (all summaries of one epoch) is served the same way from its own index. Every other method of these two services is `Unimplemented`.

An index answers only while it is at most `--index-max-lag-heights` behind the node, so without a stream it stops answering once the node moves past that limit, and answers again when ingest catches up. readd reads the node height from `--node-rpc` once a second, never on the query path, and each read gives up after 2 s. A failed read keeps the last height, and until the first successful read every index query is `Unavailable`. The `Unavailable` message names the index height and the node height, and `/metrics` has `readd_index_lag_heights{index="feegrant"}` and `{index="eps"}`; a missing series means the index is not ready or the node height is not known yet, so an alert needs `absent()` too.

A sampled answer is compared after the reply by one worker over a queue of 64, and counted in `readd_shadow_total{method,result}` with result `match`, `mismatch`, `error` or `dropped`; `GET /metrics` on the HTTP server serves it. Each `AllowancesByGranter` sample costs the node the full feegrant scan the index avoids, so keep the rate low.

## SSE

`GET /stream/v1?from=<height>&topics=heights,events&event=devshard_escrow_created&unit=<store>:<prefix>` sends the same events as JSON (proto field names, `event: stream`) and puts `id: <height>` on the last event of each height (`id: <to_height>` on a gap), so a client that resumes with `Last-Event-ID: <height>` after a broken connection has received the whole height; it resumes after that height and wins over `from`. A request for history that is no longer held gets `410 Gone` with `{"oldest_height":N}`. `unit` may repeat and its prefix is the raw bytes of the string; `event` is a comma separated list.

## /websocket

`/websocket` speaks the CometBFT JSON-RPC subscription (`subscribe`, `unsubscribe`, `unsubscribe_all`, `health`) with CometBFT's own server code and event bus, so the message the devshard events client receives is the one a node sends. After each stored height readd publishes `EventDataTx{Height, Index, Tx, Result}` as `state/execution.go` does, for the transactions that carry one of `--websocket-event-types`. This is why the stream frame carries the raw transactions.

A query is accepted only when it has `tm.event='Tx'` and at least one condition on an allowed event type, such as `tm.event='Tx' AND devshard_escrow_created.escrow_id EXISTS`; every other query, `tm.event='NewBlock'` included, gets a JSON-RPC error. readd holds no block header, so a consumer that also needs `NewBlock` on the same connection, as devshardd does, cannot move to readd until that event is served. The one byte-level difference from a node is the key order of `result.events`, which CometBFT leaves to Go's map iteration; the golden test in `rpccompat/websocket_test.go` sorts only those keys.

## Block cache

Every path other than `/websocket`, `/stream/v1` and `/metrics` goes to the cache in front of `--node-rpc`. `GET /block_results?height=<h>` for a held height is answered from the store with the CometBFT envelope and the headers `X-Readd-Cache: hit` and `X-Readd-Height: <h>`; the node is not called. The same path for a height that is not held is forwarded unchanged with `X-Readd-Cache: miss`; any other request (`/block`, `/validators`, `/tx`, `/status`, a `block_results` without a height) is forwarded unchanged with `X-Readd-Cache: pass`, because readd holds no header, commit, validator set or transaction proof. If the node is unreachable the answer is `502` with `pass`; readd never answers a height it does not hold. REST and gRPC query paths are not proxied, and the indexes answer only over gRPC.

## Failure behaviour

- Node down or restarting: the reader dials again every 2 s and resumes from the stored height; subscribers keep their connections and receive the backlog when it is read. If the node ring had dropped heights, they get a gap body.
- readd down: the node is unaffected (the stream ring overwrites its oldest blocks); on start readd resumes and a gap body covers what the ring no longer held.
- A corrupt or out-of-order frame ends the connection with an error in the log and the reader dials again.

## Not in this version

The other secondary indexes (event, epoch snapshot and params history tables), serving `NewBlock`, proxying REST and gRPC query paths, the epoch phase in `EpochBody`.

## Known limits

- The lag is measured against this node's last read height: while the node RPC is unreadable, or the node itself is behind the chain, an index close to that height keeps answering.
- Nothing compares the chain id or the app hash of the stored heights with the node: if the node's data is reset and `<home>/data/readd` is kept, readd serves the old chain's `block_results` as `hit`; delete the readd store with the node's data.
- The ingest reader has no read deadline on the socket and SSE has no keepalive comment.
- A stored gap is pruned only when a block is stored after it.
- An allowed event type that contains a dot cannot be named in a `/websocket` query.
- A negative `--retention-heights` or `--changeset-retention-heights` is refused; 0 selects the default.
