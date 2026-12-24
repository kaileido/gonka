# x/inference

The inference module is split into units, each a Go package with its own state and Msg bodies. This file says what each unit owns and which way the imports run; the protocol itself is in `docs/gonka_poc.md` and `docs/specs/`.

| Package | Owns | Imports from `x/inference` |
| --- | --- | --- |
| `module` | the `AppModule`, genesis, autocli, staking and BLS hooks; hands BeginBlock and EndBlock to `epoch` | `epoch`, `keeper`, `epochgroup`, `simulation` |
| `epoch` | the epoch stage machine run from EndBlock, weight computation, validator-set changes, epoch groups, confirmation PoC, challenge segment decisions, the delegation pipeline, model assignment, inference expiry | `keeper`, `epochgroup`, `calculations`, `coefficients` |
| `keeper` | the store, the Msg server and query server, permission checks, funded work coins, the warm-key log, and the thin delegates to the units below | `bridge`, `devshard`, `ops`, `params`, `poc`, `settle`, `epochgroup`, `calculations` |
| `poc` | PoC v1 and v2 batches, store commits, validations, challenge state, creation and payout, delegation Msg handlers, confirmation PoC events | `settle` |
| `settle` | claim rewards, account settlement, Bitcoin-style rewards, dynamic pricing, developer stats, devshard pruning | `epochgroup`, `calculations` |
| `devshard` | devshard escrow create and settle, approved versions and their pass-count policies, host stats, the settlement quorum rule | `epochgroup`, `calculations` |
| `bridge` | bridge, wrapped tokens, liquidity pool, refunds and recheck | `epochgroup` |
| `ops` | maintenance windows, participants, the allow list, hardware nodes, partial upgrades | none |
| `params` | parameter reads, including the per-block cache used in EndBlock | none |
| `epochgroup`, `calculations`, `coefficients`, `utils`, `types` | shared groups, pure calculations, constants, helpers and the generated types | none of the units |

Imports run one way: `module` to `epoch` to `keeper` to the units. A unit reaches back into the keeper only through its own `Host` interface, which the keeper satisfies, so the units never import `keeper` or `epoch`. A Msg handler lives in `keeper/msg_server_*.go`, checks its permission first and then calls the unit, so no unit runs a Msg body for a caller that skipped the check.

The confirmation PoC, the challenge segment decisions, the delegation pipeline and model assignment sit in `epoch`, not in `poc`. The stage machine drives them, and they use its helpers and the concrete keeper, so in `poc` they would make `poc` import `epoch`, while `epoch` imports `keeper` and `keeper` imports `poc`: an import cycle.
