# qdagexplorer

A block explorer for QuantumDAG and every fork of it: a website with a live view of the DAG, and a REST API.

It has two parts:

| Part | What it does | Address |
|---|---|---|
| `qdagexplorer` | The backend, one Go program. Follows a node into its own index and serves the API. | `127.0.0.1:8093` |
| [`site/`](site/) | The website: a server-rendered React app made with [Hoosat Create](https://create.hoosat.fi). Forwards `/api/` to the backend. | `127.0.0.1:8092` |

The backend does the work of the three Python programs of the Hoosat explorer (`htn-db-filler`, `htn-rest-server` and
`htn-socket-server`) and of their PostgreSQL database. There is no database server to set up.

## Run

You need Go, [Node.js](https://nodejs.org) 22, 24 or 26, and a synced node **built from this version of the
repository**: the explorer uses two RPC calls that older nodes do not have. The node needs no `--utxoindex`.

In `cmd/qdagexplorer/site`:

```bash
npm ci
npm run local
```

Then open <http://127.0.0.1:8092>. Ctrl+C stops both parts.

For a test network or a fork, start the parts one by one, because the backend has to know the network:

```bash
go build -o qdagexplorer ./cmd/qdagexplorer      # in the root of this repository
./qdagexplorer --testnet                         # or --network-file=qdag-network.json
```

```bash
npm run build && npm start                       # in cmd/qdagexplorer/site
```

A `qdag-network.json` next to `qdagexplorer` is used without a flag, like by all programs. The website takes the
network's name, ticker and address prefix from the backend.

On a new network with one node, that node says it is not synced. Start the backend with `--allow-unsynced-node` then.

## Options

| Flag | Default | Meaning |
|---|---|---|
| `--rpcserver`, `-s` | `127.0.0.1` | The node, as host or host:port |
| `--listen`, `-l` | `127.0.0.1:8093` | Address to serve the API on |
| `--appdir`, `-b` | the system's place for program data | Directory of the index and the logs, with a subdirectory for each network |
| `--cache` | `512` | Megabytes of memory for the often read parts of the index |
| `--node-connections` | `4` | How many requests to the node run at the same time |
| `--tags` | none | CSV file with `address,name` lines. The names are shown in place of the addresses |
| `--price-url`, `--price-field` | none, `price` | URL of JSON with the coin's price in dollars, and where it is in there, such as `data.usd` |
| `--reindex` | | Delete the index and make it again. Loses the history the node has pruned |
| `--allow-unsynced-node` | | Follow a node that says it is not synced |

The website's settings are environment variables: `PORT` (`8092`), `HOST` (`127.0.0.1`) and `BACKEND`
(`http://127.0.0.1:8093`).

## Put it online

Both parts speak plain HTTP and listen on the local machine only. Put a web server with HTTPS in front. With
[Caddy](https://caddyserver.com):

```
explorer.example.com {
    reverse_proxy 127.0.0.1:8092
}
api.explorer.example.com {
    reverse_proxy 127.0.0.1:8093
}
```

The website works without the second address, which is for other programs. The backend has no limit on requests per
visitor, so set one in the web server if the API is public.

## The API

`/docs` on the backend (`/api/docs` on the website) lists every endpoint, and `/openapi.json` describes them for
programs. The paths, parameters and field names are those of `htn-rest-server`, so its clients can be pointed here.
Differences:

- `/info/coinsupply`, balances and the rich lists come from the explorer's own index. They are one chain block behind
  the node, a fraction of a second.
- `/info/blockreward` has a `devreward` of 0, because QuantumDAG has no development fee.
- `/info/price` and `/info/marketcap` answer 404 without a price source. There is no `/info/market-data`.
- Blocks and transactions have more fields, such as the fee, the confirmations and what spent an output.

New blocks come over server-sent events at `/live`, or Socket.IO at `/ws/socket.io` with the rooms and events of
`htn-socket-server`.

## How it works

The explorer asks the node how the selected chain went on after the last chain block it knows (`GetChainUpdates`).
The answer has the blocks that left the chain, and the new chain blocks with every block they merge, its transactions
and which of them were accepted. Each step is one atomic write, so the index is never half updated and a crash loses
nothing. In a reorganization, the blocks that left are undone one by one from what the index stored about them.

Nodes keep blocks for about 2.7 hours. An index that starts later than the network therefore begins with every coin
that existed at the node's pruning point (`GetPruningPointUtxos`). **Balances are complete from the start, history
begins there.** The same happens when the explorer was off for longer than the node keeps blocks: the balances are read
again and the history has a gap, which `/info/overview` names. To have the whole history of a new network, start its
explorer in the first hours.

Expect about 400 bytes of disk for a transaction with Schnorr or ECDSA signatures, and 3.8 KB more for each input that is
signed with ML-DSA-44: the public key and the signature are that long and cannot be compressed. Two million transactions
of the latter kind took 9 GB. The index is a [Pebble](https://github.com/cockroachdb/pebble) database in
`<appdir>/<network>/index`. To copy it, stop the program first.

## What a node answers without the explorer

A wallet or a small website may not need an index. These commands give what the Python REST and socket servers offered,
straight from a node, over gRPC or with `qdagctl`:

| Command | What it returns | In the Python servers |
|---|---|---|
| `GetBlockReward` | What a block pays now, and when that changes | `/info/blockreward`, `/info/halving` |
| `GetLatestBlocks` | The newest blocks, merged or not | `last-blocks` |
| `GetBlocksByBlueScore` | The blocks of a range of blue scores | `/blocks-from-bluescore`, `/blocks-range` |
| `GetTransactions` | Accepted transactions by ID, by address or all, newest first, with the coins they spent | `/transactions/{id}`, `/transactions/search`, `/addresses/{address}/full-transactions` |
| `GetAddressBalances` | All addresses by balance, and their number by type. Needs `--utxoindex` | `/addresses/balances/...`, `/addresses/types/summary` |
| `NotifyDagInfoChanged` | The DAG's info and the supply, once a second at most | the `blockdag` and `coinsupply` rooms |

A node only has the blocks above its pruning point, about 2.7 hours, and searches them one by one: `GetTransactions`
answers after a second at most and says where to go on. The history from before that, daily balances, statistics and
quick answers for busy addresses need the explorer. The coin's price is not something a node knows.

## Work on it

`npm run dev` in `site/` rebuilds the website when you save; `npm run backend -- --testnet` starts the backend from
source. Tests:

```bash
go test ./cmd/qdagexplorer/...
go test ./testing/integration -run TestExplorer   # against real nodes, with a reorganization and pruning
npm test && npm run typecheck                     # in cmd/qdagexplorer/site
```
