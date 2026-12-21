# queryapi/docs

This package holds the stored documents of edge-api's public read API: the types of a document, the commit source that says when the chain moved, chain clients pinned to one height, and the HTTP serving of stored bytes. It is for whoever runs edge-api or changes how a `/v1` route is built.

## What it is for

Without it every request to a `/v1` route that reads the chain reads the node again, five to eight queries each for the epoch routes and the participants list, although the answer only changes with a block. With it the answer is built once per committed height and later requests are a lookup.

## Data flow

1. A `CommitSource` reports each committed height. `HeaderSource` (`EDGE_API_COMMIT_SOURCE=comet-ws`) follows CometBFT's `tm.event='NewBlockHeader'` websocket subscription; while the socket is down, or no header has come for 10 seconds, it polls `/abci_info`, the height the app has committed, every 10 seconds, and a socket silent for 30 seconds is closed and opened again. It sends heights in order, and marks the first event after a lost socket or a skipped height with `Resync`. `ReaddSource` (`EDGE_API_COMMIT_SOURCE=readd`) follows `GET /stream/v1?topics=heights` of the readd service: it resumes with `Last-Event-ID` after the last height it sent, resyncs from the tip when readd answers 410 Gone because that height is no longer held, and reconnects after 1 second, doubling to 30 seconds, with a reopen after 30 seconds without an event. Each event carries the store prefixes the height wrote, one key byte each, which `Dependencies` matches against what each document kind reads.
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

`EDGE_API_COMMIT_SOURCE` selects the source: `comet-ws` (default), `readd` or `none`. `none` serves every route by reading the chain per request, exactly as before this package existed, and is the rollback switch. Any other value stops edge-api at start. The `comet-ws` source follows `CHAIN_RPC_URL` while the reads go to `CHAIN_GRPC_URL`, so both must point at the same node, and the `readd` source follows `READD_URL`, whose node must not be ahead of the `CHAIN_GRPC_URL` node; a height the reading node has not reached yet is refused. The variable is listed beside the other edge-api variables in `deploy/join/config.env.template`.

`READD_URL` is required when the source is `readd` and ignored otherwise. `EDGE_API_SHADOW_RATE` (default `0.01`, from 0 to 1) is the share of stream-served documents that are rebuilt and compared, and only the `readd` source uses it.

## Stream invalidation and the shadow check

With the `readd` source a document of a kind that declares store prefixes is kept across the heights that did not write them. The declared kinds are `governance.models` and `governance.models-legacy` (inference `Models`), `pricing` (inference `EffectiveEpochIndex` and `EpochGroupData`), `bridge.addresses` (inference `BridgeContractAddresses`) and `bls.epoch` (bls `epoch_bls_data`, and the dealer part, verification submission and dealer complaint entries its keeper query reads), listed in `queryapi/documents_stream.go` with the keeper query each one reads. Every other kind is rebuilt at each height: `models.active` carries its build time, the restrictions answers are computed from the block height, the PoC batches query also reads account public keys from the auth store, and the epoch and participants documents have their own lifetimes.

A kept document answers with the `X-Block-Height` it was built at, because the state it describes did not change after that. The source `none` and `comet-ws` report no written prefixes, so every kind is rebuilt at each height there.

The shadow check takes a sampled share of the requests served from a kept document built before the committed height, rebuilds it at the committed height without the cache and compares the bytes. A mismatch increments `edgeapi_shadow_mismatches_total`, logs `shadow check: stream-served document differs from a rebuild` once per kind and turns the stream off for that kind until restart. Every document is checked for 100 heights after the start; a write to the `upgrade` store, which is how an app version change shows in the stream, rebuilds every kind at each height for the next 100 heights and checks every document for the 100 after. The metrics are in `docs/observability/observability-overview.md`.

The decoder is held to `testdata/readd/stream.sse` and `gone.json`: the SSE output and the 410 body of readd's own handler, recorded from its test store with heights 1 to 4 (the last ones writing inference, bank, bls and upgrade keys), a gap over heights 5 and 6, and height 7.

## Limits

- At most four heights of `epoch.latest`, the singleton route documents and the current-epoch number are held, 64 arguments of `bridge.addresses` and `bls.epoch`, 8 of `poc.batches` (its body is large), 32 participants documents and 8 epoch cores, one `participants.all`. A document of about 1 MB is held twice, as JSON and as gzip.
- Documents are kept for a minute after their height, and a past epoch's for an hour.
- Each kind of the routes above has reads of its own, two loads at once for a route without an argument and four for the keyed kinds (16 more may wait for a slot), so a few arguments in use rebuild together at a new height and a run over many arguments is answered 503 instead of reaching the node.
- The current epoch's documents have their own reads, one at a time, so a run over many epoch numbers cannot take the slot they need.
- A build is pinned to one height, so the node must keep recent heights, as its default pruning does. A node that prunes every height at commit fails the participants scan, which takes seconds.

## /v2 and events

`/v2` is the typed read API of edge-api over the same documents, described by `common/queryapi/openapi.v2.yaml`. `queryapi.V2Handlers` reads the document `/v1` reads, so a height has one build whichever version asks, and `queryapi/v2api` writes the answer: the envelope `{height, epoch, data}`, the headers and the errors. `epoch` is 0 for an answer that belongs to no epoch (`/v2/status`, `/v2/versions`). A document's `data` is the value its builder returns; `GET /v2/epochs/{epoch}/participants` replaces the whole block by `signed_header`, the header and the commit of that block, and adds `proof_ops`, `validators` and `signed_header` only for `?proof=true`. `GET /v2/participants` pages the participants document with `limit` (1 to 500, default 100) and the `next_cursor` of the page; a cursor names the height of the list it came from and is refused with 400 once the list was rebuilt. Participant by address, BLS signature and exemption usage are read per request at the committed height and are not stored. Protobuf bytes stay base64, as in `/v1`.

The ETag is weak, `W/"<kind>:v2:<hash>"`, from the document, the epoch and the representation, not the height; a 304 reports the new height in `X-Block-Height`. `Cache-Control` is `max-age=0, must-revalidate`, and `public, max-age=31536000, immutable` for a settled past epoch.

Errors are `application/problem+json` with `type` `about:blank`, `title` the HTTP status phrase and a `code` member, one of `not_found`, `invalid_argument`, `not_ready` (no committed height yet, the source has been silent for a minute, or commit source `none`), `upstream_unavailable` (the node could not answer; the cause is logged, never sent), `busy` (a read or the event hub is full, with `Retry-After`) and `too_large`. With `EDGE_API_COMMIT_SOURCE=none` every `/v2` route but `/v2/status` answers 503 `not_ready`; `/v1` keeps serving per request.

`GET /v2/events` is a server-sent event stream driven by the commit source. For each committed height it sends, in this order, a `doc` event for each changed document of the eager list, which is `epoch.participants` of the current epoch with the ETag of its representation without proof, and a `height` event; the SSE id is the height. A `resync` event, with no id, says events may have been missed: the source resynced, a height was committed while no stream was open and its document was not built, the worker fell 256 heights behind and heights were dropped, or `Last-Event-ID` is not inside the replay window. `Last-Event-ID` replays the events after it from a ring of at least the last 1,024 heights (4,096 events). Only a height event carries an id, so the id a client resumes with is a height whose events it all received; a resync event is kept in the ring too. The eager document is built only while at least one stream is open, at about two node reads per height; a height committed with no stream open is kept in the ring with a resync event, so a client that resumes across it refetches.

Bounds, all named in `docs/events.go`: 64 streams (the 65th gets 503 `busy`; edge-api sees one proxy address, so the per-client share is `EDGE_API_EVENTS_CONN_LIMIT` in the proxy, see `proxy/README.md`), 256 events of buffer per stream (a stream that fills it is closed and counted in `edgeapi_events_dropped_total`), a 10 second deadline on every write, and a heartbeat comment every 15 seconds on an idle stream. Shutdown closes every stream. The route has no handler deadline and its duration is not in the request histogram.

## dapi proxy

`api.edge_api_url` of decentralized-api (environment `DAPI_API__EDGE_API_URL`, which `deploy/join/docker-compose.yml` fills from `EDGE_API_URL`) is empty by default or an http or https base URL with a host and no path, query or fragment; any other value stops dapi at start. Empty keeps dapi serving the deprecated `/v1` query routes in-process from `common/queryapi` behind its chain gate. A URL makes dapi forward the 21 generated `/v1` routes other than `/v1/versions` to edge-api, each answer marked with `Deprecation: true` and a `Link` to edge-api, without the chain gate because edge-api, not dapi, reads the node for them.

dapi also publishes the 14 `/v2` routes of `EDGE_API_V2_ROUTE_PATHS_DEFAULT` in `proxy/entrypoint.sh` and `GET /v2/events`, without deprecation headers. Routes dapi keeps for itself are served in-process whatever the URL: `/v1/versions`, `/v1/bridge/block/latest`, `/v1/supply/total`, `POST /v1/participants`, `/v2/participants/{address}` and `/v2/accounts/{address}`; `/v2/poc/batches` is not published.

The request goes on with its method, path, query and body and only the headers `Accept`, `Accept-Encoding`, `Content-Type`, `If-None-Match` and `Last-Event-ID`. The status, headers (`ETag`, `X-Block-Height`, `Cache-Control`, `Content-Encoding`) and body of edge-api come back unchanged, and dapi never decompresses. A request has 60 seconds (`edgeAPIRequestTimeout`) and ends in 504 when edge-api is slower and in 502 when it cannot be reached, each with `{"error": ...}`, or on a `/v2` path with a problem+json body whose `code` is `upstream_unavailable`. `/v2/events` has no deadline, is flushed on every write and has its write deadline cleared.
