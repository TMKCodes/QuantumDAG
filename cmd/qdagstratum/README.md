# qdagstratum

`qdagstratum` is a stratum bridge for QuantumDAG. It lets stratum miners (GPU, ASIC and CPU
miners) mine on a `qdag` node. It speaks the dialect of the kaspa and Hoosat stratum bridges,
which is what Hoohash miners already implement.

It is a solo mining proxy, not a pool. Each block pays the address its miner authorized with.
The bridge keeps no balances and pays nobody. Any number of rigs and wallets can share one
bridge.

## Build

The bridge is built with the node:

```bash
go install . ./cmd/...            # qdag, qdagwallet, qdagminer, qdagstratum, ...
go build -o qdagstratum ./cmd/qdagstratum
```

## Run

Run it next to a synced node. It connects to the node's RPC port (44410 on mainnet, 44412 on
testnet):

```bash
qdagstratum --listen=:5555
qdagstratum --testnet --rpcserver=localhost --listen=:5555 --metrics-listen=:2114
```

Then point the miners at `stratum+tcp://<bridge-host>:5555`. Use the payout address as the
user and the rig name after a dot. The password is ignored. The network prefix may be left out.

```
quantumdag:qr...xyz.rig1
```

`qdagstratum --help` lists every option. The main ones:

| Flag | Default | Meaning |
|---|---|---|
| `--rpcserver` | `localhost` | The node's RPC address. The network's RPC port is used when none is given. |
| `--listen` | `:5555` | The stratum listen address. |
| `--start-diff` | `0.0001` | The share difficulty a miner starts at. Difficulty 1 is 2^32 hashes per share. Without vardiff it is the fixed difficulty. |
| `--shares-per-minute` | `20` | The share rate vardiff aims for, per miner. |
| `--no-vardiff` | off | Keep every miner at `--start-diff`. |
| `--solo` | off | Give miners the network difficulty, so every share is a block. |
| `--extranonce-size` | `0` | Bytes of extranonce, 0 to 3, sent to each connection with `set_extranonce`. |
| `--big-job-miners` | `.*BzMiner.*` | A regex on the miner name in `mining.subscribe`. Matching miners get the one-hex-string job format. |
| `--metrics-listen` | off | Serves Prometheus metrics at `/metrics` and a readiness check at `/readyz`. |
| `--stats-interval` | `1m` | How often a table of workers and hashrates is logged. |
| `--mine-when-not-synced` | off | Send jobs even while the node reports itself not synced. |

Logs go to `qdagstratum.log` and `qdagstratum_err.log` in the app directory (`--appdir`).

## Found blocks

Every block the node accepted is appended to `<network>_blocks.csv` in the app directory, such as
`quantumdag-mainnet_blocks.csv`. The file is kept across restarts.

| Column | Meaning |
|---|---|
| `time_utc` | When the block was found, in UTC |
| `block_hash` | The hash of the block |
| `daa_score` | The DAA score of the block |
| `wallet` | The address the block pays |
| `worker` | The rig name. A name that starts with `=`, `+`, `-` or `@` gets a leading `'`, so a spreadsheet does not run it as a formula. |
| `subsidy_qdag` | The subsidy of the block in QDAG, without transaction fees |
| `price_usdt` | The price of 1 QDAG in USDT when the block was found. Always `0`, because QuantumDAG is not listed yet. |
| `value_usdt` | `subsidy_qdag` times `price_usdt` |

The row is written when the node accepts the block, before the coins are paid. The reward is paid
when a later block merges this one. If the block ends up red, the miner of the merging block gets
the reward instead, and the row stays in the file.

## How it works

- For each wallet with miners, the bridge fetches a block template that pays that wallet. It
  refetches on every new-block-template notification from the node, and every
  `--poll-interval` (500ms) as a fallback.
- A job is the template's pre-PoW hash, which is the header hash with the timestamp and nonce
  zeroed, plus the header timestamp. While the node is not synced, no jobs are sent.
- A share is checked with the node's own HoohashV2 code. It must meet the difficulty its job
  was sent with. A share that meets the network target is submitted to the node as a block.
- For each wallet, a second block on parents the wallet already mined on is not submitted. It
  could only be a sibling of the wallet's own block, carrying the same transactions. `qdagminer`
  skips these blocks too.
- Vardiff measures each miner's share rate from its last retarget. If the rate is too high, the
  difficulty is raised at once. If it is too low, the difficulty is lowered once the current
  window (1, 3, 10, 30, 60 or 240 minutes) runs out. The band of accepted rates narrows from
  ±100% to ±5% as the windows grow. A new difficulty is sent with the next job.

## Protocol

Messages are newline-delimited JSON-RPC.

| Direction | Message |
|---|---|
| miner → bridge | `mining.subscribe` `["<miner name>"]`, answered with `[true, "EthereumStratum/1.0.0"]` |
| miner → bridge | `mining.authorize` `["<address>.<worker>", "<password>"]`, answered with `true` |
| bridge → miner | `set_extranonce` `["<hex>"]`, only with `--extranonce-size` above 0 |
| bridge → miner | `mining.set_difficulty` `[<difficulty>]`, which applies to the jobs that follow |
| bridge → miner | `mining.notify` `["<job id>", [w0, w1, w2, w3], <timestamp>]`, where `w0..w3` is the pre-PoW hash as four little-endian uint64s and the timestamp is in milliseconds |
| bridge → miner | `mining.notify` `["<job id>", "<80 hex chars>"]` for big-job miners: the 40 bytes `PRE_POW_HASH ‖ TIMESTAMP` (little-endian) |
| miner → bridge | `mining.submit` `["<worker>", "<job id>", "<nonce hex>"]`, optionally with a fourth param, the PoW hash in hex, which must match |

The miner hashes `blake3(PRE_POW_HASH ‖ TIMESTAMP ‖ 32 zero bytes ‖ NONCE)`. Then it runs the
HoohashV2 matrix pass, with the matrix generated from the pre-PoW hash. The PoW value is the
result read as a little-endian number. See `domain/consensus/utils/pow`.

Errors use the codes miners of the kaspa and Hoosat bridges already handle:

| Code | Error |
|---|---|
| 20 | Incorrect data or PoW hash |
| 21 | Job not found (stale) |
| 22 | Duplicate share |
| 23 | Low difficulty share |
| 24 | Unauthorized or invalid address |
| 25 | Not subscribed |

A connection can submit shares for the last 32 jobs it was sent, which is about three seconds
of templates at 10 blocks per second.

## Metrics

With `--metrics-listen` set, the metrics have the labels `wallet` and `worker`:
`qdag_stratum_valid_shares_total`, `qdag_stratum_valid_share_difficulty_total`,
`qdag_stratum_invalid_shares_total` (with a `type` label: stale, duplicate, invalid or weak),
`qdag_stratum_blocks_total`, `qdag_stratum_blocks_rejected_total` and `qdag_stratum_jobs_total`.
The gauges `qdag_stratum_connections`, `qdag_stratum_network_difficulty` and
`qdag_stratum_node_synced` have no labels. Go runtime and process metrics are also served.

A worker's series are removed when its last connection closes. This stops a miner that keeps
changing worker names from growing the metrics without bound.
