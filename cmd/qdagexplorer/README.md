# qdagexplorer

A block explorer for QuantumDAG and every fork of it: a website with a live view of the DAG and a wiki, and a REST API.
The same website has the pages on which anyone can make a fork.

It has two parts:

| Part | What it does | Address |
|---|---|---|
| `qdagexplorer` | The backend, one Go program. Follows a node into its own index and serves the API, and makes the [packages for forks](forks/README.md). | `127.0.0.1:8093` |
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

Then open <http://127.0.0.1:8092>. Ctrl+C stops both parts. The programs that go in the packages for forks are built
in the background, which takes some minutes the first time. Until then **Create a fork** has no downloads.

For a test network or a fork, start the parts one by one, because the backend has to know the network:

```bash
go build -o qdagexplorer ./cmd/qdagexplorer      # in the root of this repository
./qdagexplorer --testnet                         # or --network-file=qdag-network.json
```

```bash
npm run build && npm start                       # in cmd/qdagexplorer/site
```

Started like this it is only an explorer. For the pages of **Create a fork**, start the backend with
`--fork-binaries=fork-binaries --build-forks=.` too, see [their guide](forks/README.md).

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
| `--keep-signatures` | | Also store the signatures of ordinary payments, see [How it works](#how-it-works) |
| `--allow-unsynced-node` | | Follow a node that says it is not synced |
| `--fork-binaries` | none | Directory with the programs for the packages of forks. Without it the website makes no forks |
| `--build-forks` | none | First build those programs from the source in this directory |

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
- The signature script of an input that spends from an ordinary address is empty, unless the backend runs with
  `--keep-signatures`. A transaction's `hash` and `mass` are those of the whole transaction all the same.
- Blocks and transactions have more fields, such as the fee, the confirmations and what spent an output.

`/transactions/{id}/inputs/{index}/script` and `/scripts/analyze` run scripts in the engine that the nodes use, and tell
what each instruction does to the stack. The first runs those of a payment, the second any that you send. The website
shows both: **Script** at a transaction's inputs and outputs, and the page **Scripts**. For an ordinary payment the
signature comes from the node, so without `--keep-signatures` it can be run for as long as the node keeps its block. A
run is told up to 1000 steps or 256 KB of data; its result counts what comes after too. An output script alone that needs
something from the spender has the status `output` and no steps: it is a condition that nobody has met yet, not a mistake.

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

The signatures of payments from ordinary addresses are not stored. The node has checked them, the transaction ID does not
cover them, and an ML-DSA signature with its public key is 3.7 to 7.2 KB, ten to twenty times the rest of a transaction. The signature
scripts that say more are always stored: those that spend from a script hash, a multisig hash or a script of no known
kind. So are those of transactions that no chain block has accepted; one that was accepted and lost that in a
reorganization stays without. `--keep-signatures` stores all of them, from then on: what an index left out before does
not come back.

Expect about 1.2 KB of disk for each block with its payments: 370,000 blocks with 250,000 payments took 440 MB. That is
1 GB a day at 10 blocks per second. With `--keep-signatures` add up to 3.8 KB for each input that is signed with
ML-DSA-44, 5.3 KB with ML-DSA-65 and 7.3 KB with ML-DSA-87.

An index made before signatures were left out is converted when the new program first opens it, which takes some seconds
for each GB. **This deletes the ordinary signatures it has**, unless the program runs with `--keep-signatures`. The
program of before cannot read the index afterwards.

The index is a [Pebble](https://github.com/cockroachdb/pebble) database in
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

`npm run dev` in `site/` rebuilds the website when you save; `npm run backend -- --testnet` starts
the backend from source. Tests:

```bash
go test ./cmd/qdagexplorer/...
go test ./testing/integration -run TestExplorer   # against real nodes, with a reorganization and pruning
npm test && npm run typecheck                     # in cmd/qdagexplorer/site
```
