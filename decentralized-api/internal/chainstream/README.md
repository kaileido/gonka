# chainstream

dapi can follow `readd`, a service that reads the node's commit stream, to send fewer requests to the node. `DAPI_CHAIN_NODE__READD_URL` turns it on. Empty is the default and leaves it off. readd must read the same node as `DAPI_CHAIN_NODE__URL`.

## Data flow

1. `Follower.Follow` reads readd's `heights` topic. Each event gives a height, its block hash and the keys the block wrote.
2. The query connection in `cosmosclient` asks `Follower.Lookup` before it asks the node, and gives every new answer to `Follower.Keep`.
3. The node's websocket stays connected. The event listener reports its blocks with `Follower.NodeBlock`, and the height of the 5 second status loop with `Follower.NoteHeight`.

readd is used for nothing until the stream and the websocket gave the same hash for the same height. Two different hashes for one height turn it off until dapi restarts.

## Queries answered from memory

| Query | Keys it reads |
|---|---|
| `EpochInfo` | epochs, effective epoch index, active confirmation PoC event, params |
| `Params` | params |
| `DevshardApprovedVersions` | approved versions |
| `OpenPoCChallenges`, only an empty answer | PoC challenges |
| `PreservedNodesSnapshot` | preserved nodes snapshot |
| `PartialUpgradeAll` | partial upgrades |
| `EpochGroupData`, also "not found" | epoch group data |
| upgrade `CurrentPlan` | the whole `upgrade` store |

An answer is reused only if all of these hold:

- the stream has reached every block the websocket or the status loop reported, and its last event is at most 30 seconds old;
- none of the keys was written since the answer was read;
- the answer is less than 100 blocks old;
- the `upgrade` store was not written in the last 100 blocks.

A query pinned to a height always goes to the node. When a new answer differs from the kept one although no key was written, the table is wrong: dapi logs an error and stops reusing that query until it restarts. `TestPrefixTableCoversEachQuery` compares the table with the keys the keepers read; run it whenever the chain modules change.

## Failures

When readd is down, late, silent or skips heights, queries go to the node as they do without readd.
