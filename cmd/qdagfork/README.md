# qdagfork

`qdagfork` makes the packages for the **Create a fork** pages of the [explorer's website](../qdagexplorer/README.md).
The visitor answers questions about the name, coins and network, and downloads a zip with everything to run it:

- the node, wallet, miner, stratum bridge, DNS seeder and command-line tool, named after the fork,
- `qdag-network.json`, which defines the network,
- scripts to start the first node, join the network, open the wallet and mine,
- `START-HERE.txt`, a guide with the fork's own names and ports.

Packages are for Windows, Linux (x86-64 and ARM) and macOS (Apple silicon). Nobody has to compile anything.

## Run

In `cmd/qdagexplorer/site`, `npm ci && npm run local` starts the website with everything behind it, this program
included. Then open <http://127.0.0.1:8092/create>. The first start takes some minutes, because it builds the programs
for all systems. The fork pages also work while the explorer's backend has no node.

The parts can be started one by one too. In the root of this repository:

```bash
go build -o qdagfork ./cmd/qdagfork
./qdagfork --build=.
```

Leave `--build=.` out on later starts, and use it again after updating the source. The website expects the program at
`http://127.0.0.1:8091`; its environment variable `PACKAGER` changes that.

| Flag | Default | Meaning |
|---|---|---|
| `--listen`, `-l` | `127.0.0.1:8091` | Address to serve the website's requests on |
| `--binaries` | `fork-binaries` | Directory with the built programs |
| `--build` | none | Build the programs from the source in this directory first |

## Put it online

Only the website has to be reachable, see [its guide](../qdagexplorer/README.md#put-it-online). A server without Go works
too: copy `qdagfork` and `fork-binaries/` to it. The packager needs about 200 MB of memory. A package is about 50 MB, and
at most 64 are sent at the same time.

Nothing is stored about the forks. The address of a finished fork holds its whole network file after the `#`, which
browsers do not send, so its founder can share the link and everyone gets packages for the same network.

Visitors run the programs you serve, so build them from source you trust and keep the server secure.

## How a fork works

The programs in a package are the ordinary ones. A program that finds `qdag-network.json` next to it runs that
network instead of QuantumDAG; `--network-file=<path>` does the same for a file elsewhere. The format is
`NetworkDefinition` in [`domain/dagconfig/network_definition.go`](../../domain/dagconfig/network_definition.go).

- **Own ledger:** a fork starts from its own genesis block, with no coins. Balances are not copied.
- **Own identity:** the genesis block commits to the name, prefix, start time, message and rewards. Part of its
  hash is in the network's name, and nodes only connect to nodes with the same name. Two forks that differ in any
  rule therefore stay apart, even with the same name. Ticker, ports, seeds and website can change later.
- **Same rules:** block rate, block size, finality, proof of work and signatures are those of QuantumDAG's mainnet.
- **Start time:** nodes refuse blocks from before it (give or take 13 seconds), so a fork can be handed out ahead of
  a common start.
- **No updates from QuantumDAG:** `--autoupdate` and `--autoreport-issues` are refused on a fork. To update one, make
  a new package from the same `qdag-network.json` on a site with newer programs.
