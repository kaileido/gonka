# Node configuration profiles

Two `patch-toml` overlays for a chain node's `app.toml` and `config.toml`: `validator/` for a node that signs blocks and `read-node/` for a node that only serves reads (API node, indexer). They are for operators of `inferenced` and for the storage gate in [`replayd/README.md`](../../replayd/README.md), "Storage settings".

Apply an overlay to the files of an existing home with the node stopped: `inferenced patch-toml $HOME_DIR/config/app.toml profiles/read-node/app.toml` and the same for `config.toml`. A new home already gets the storage defaults of the binary (`app/node_defaults.go`: Pebble, IAVL fast node on, IAVL cache 100,000, query gas limit 10,000,000) and the explicit RPC limits (`cmd/inferenced/cmd/config.go`); the profiles repeat those storage values and add the binds and limits that depend on the role.

- Both profiles bind the REST API, gRPC and RPC to `127.0.0.1`; put a proxy in front of whatever must be public.
- `read-node` sets `mempool.type = "nop"` and raises `max_concurrent_heavy_requests` to 16 and `heavy_request_timeout` to 15s, start values that the storage gate tunes.
- `read-node` sets `[stream] enabled = true` with `ring-blocks = 64`: the node publishes every committed block on the unix socket `data/stream.sock` for a reader process, and `validator` sets `enabled = false`. The keys and the failure behaviour are in [`stream/README.md`](../stream/README.md). The SDK `[streaming]` plugin section stays unused.
- Applying a profile to an existing home turns the IAVL fast node on, and the node builds its index at the next start. `init-docker.sh` keeps it off with the comment "cause failed state sync", so apply a profile only to a home that has finished state sync.
- A node with `mempool.type = "nop"` rejects `broadcast_tx`: no API node may broadcast through a read node.
- The storage backend is not in the profiles. It is fixed when `data/` is created, and starting Pebble on a goleveldb data directory (or the reverse) does not read the old state. A home that must change backend is restored from a state-sync snapshot into a new home. The same holds when `config/` is deleted and `inferenced init` writes new defaults over an old `data/`.
- `deploy/join` and the Docker scripts keep their own settings: `inference-chain/scripts/init-docker.sh` forces `iavl-disable-fastnode` to true on every start, and `inference-chain/app_overrides.toml` binds REST and gRPC to `0.0.0.0` so that sibling containers can reach them when `REST_API_ACTIVE` is true. A Docker deploy does not take the loopback binds of these profiles.
- `inferenced init` in `inference-chain/scripts/init-docker-genesis.sh` also gets the new defaults, so a local test net starts on Pebble.
