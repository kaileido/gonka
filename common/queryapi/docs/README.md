# queryapi/docs

This package holds the stored documents of edge-api's public read API: the types of a document, the commit source that says when the chain moved, chain clients pinned to one height, and the HTTP serving of stored bytes. It is for whoever runs edge-api or changes how a `/v1` route is built.

## What it is for

Without it every request to a `/v1` route that reads the chain reads the node again, five to eight queries each for the epoch routes and the participants list, although the answer only changes with a block. With it the answer is built once per committed height and later requests are a lookup.

## Data flow

1. A `CommitSource` reports each committed height. `HeaderSource` (`EDGE_API_COMMIT_SOURCE=comet-ws`) follows CometBFT's `tm.event='NewBlockHeader'` websocket subscription; while the socket is down, or no header has come for 10 seconds, it polls `/abci_info`, the height the app has committed, every 10 seconds, and a socket silent for 30 seconds is closed and opened again. It sends heights in order, and marks the first event after a lost socket or a skipped height with `Resync`.
2. `queryapi.DocumentHandlers.MarkDirty` stores the highest committed height. Until the first one arrives, and again when no newer height has come for a minute (a stalled source or a halted chain), the routes read the chain per request, as before.
3. A request finds the document for the committed height. A miss builds it once through `queryapi`'s `sharedRead`, so concurrent requests wait for one build, the number of builds and kept documents is bounded, and a slow node answers 503 with `Retry-After`.
4. A build reads the node through `ChainAt`, which sends `x-cosmos-block-height` with every call, so one document is a function of one height. ABCI queries take the height from their request, which the builders set.
5. `Serve` writes the stored bytes with `ETag` and `X-Block-Height`. It answers 304 for a matching `If-None-Match`, sends the stored gzip bytes when `Accept-Encoding` allows them, and re-indents the bytes for `?pretty` or a server in debug mode.

Every `/v1` body, stored or written per request, is encoded by `queryapi/v1compat`: `Encode` for a stored document, `Write` for a request-time answer, and the converters for protobuf payloads, validators, the comet block and proof ops.

## Documents

| Kind | Route | Rebuilt |
| --- | --- | --- |
| `epoch.latest` | `GET /v1/epochs/latest` | on the first request at each new height |
| `epoch.participants` | `GET /v1/epochs/{n or current}/participants` | the unchanging part (stored participants, proof, block, validators) once per epoch; the excluded list at each new height; a past epoch's document once an hour at most |
| `participants.all` | `GET /v1/participants` | after 30 times the time the last scan took, between 1 second and 5 minutes, because a scan costs several seconds on a large chain |
| `models.active` | `GET /v1/models` | on the first request at each new height; `created` is the time of the build |
| `pricing` | `GET /v1/pricing` | on the first request at each new height |
| `governance.models`, `governance.models-legacy` | `GET /v1/governance/models`, `GET /v1/governance/models-legacy` | on the first request at each new height |
| `restrictions.status`, `restrictions.exemptions` | `GET /v1/restrictions/status`, `GET /v1/restrictions/exemptions` | on the first request at each new height |
| `bridge.addresses` | `GET /v1/bridge/addresses?chain=` | per chain name, on the first request at each new height |
| `bls.epoch` | `GET /v1/bls/epoch/{id}` and `GET /v1/bls/epochs/{id}` | per epoch id, on the first request at each new height; the two paths share one document |
| `poc.batches` | `GET /v1/poc-batches/{height}` | per stage height, on the first request at each new height |

An argument's document is keyed by the argument and the height, so the next height never reads it, and each kind holds a fixed number of keys. A chain error is answered as the route answers it without the store, except that a read the node is too slow for is a 503 with `Retry-After`.

These routes read the chain per request even with a commit source: `/v1/status` (no read), `/v1/versions` (its timestamp changes on every request), `/v1/debug/*` and the block verification (computed from the request, not stored), and the routes whose argument is an address or a request id with almost no repeats per height: `/v1/participants/{address}`, `/v1/bls/signatures/{request_id}` and `/v1/restrictions/exemptions/{id}/usage/{account}`. A held slot per such key would turn a scan over addresses into 503s for real users.

The ETag is `"<kind>:<first 16 hex of sha256 of the body>"`. It does not contain the height, so a client polling every block gets 304 while the bytes are unchanged; `X-Block-Height` says which height the body was read at.

## Configuration

`EDGE_API_COMMIT_SOURCE` selects the source: `comet-ws` (default) or `none`. `none` serves every route by reading the chain per request, exactly as before this package existed, and is the rollback switch. Any other value stops edge-api at start. The source follows `CHAIN_RPC_URL` while the reads go to `CHAIN_GRPC_URL`, so both must point at the same node; a height the reading node has not reached yet is refused. The variable is listed beside the other edge-api variables in `deploy/join/config.env.template`.

## Limits

- At most four heights of `epoch.latest`, the singleton route documents and the current-epoch number are held, 64 arguments of `bridge.addresses` and `bls.epoch`, 8 of `poc.batches` (its body is large), 32 participants documents and 8 epoch cores, one `participants.all`. A document of about 1 MB is held twice, as JSON and as gzip.
- Documents are kept for a minute after their height, and a past epoch's for an hour.
- Each kind of the routes above has reads of its own, two loads at once for a route without an argument and four for the keyed kinds (16 more may wait for a slot), so a few arguments in use rebuild together at a new height and a run over many arguments is answered 503 instead of reaching the node.
- The current epoch's documents have their own reads, one at a time, so a run over many epoch numbers cannot take the slot they need.
- A build is pinned to one height, so the node must keep recent heights, as its default pruning does. A node that prunes every height at commit fails the participants scan, which takes seconds.
