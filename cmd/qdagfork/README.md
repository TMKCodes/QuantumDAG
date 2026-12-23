# qdagfork

`qdagfork` serves a website where anyone can make a fork of QuantumDAG. The visitor presses **Create a fork**,
answers questions about the name, coins and network, and downloads a zip with everything to run it:

- the node, wallet, miner, stratum bridge, DNS seeder and command-line tool, named after the fork,
- `qdag-network.json`, which defines the network,
- scripts to start the first node, join the network, open the wallet and mine,
- `START-HERE.txt`, a guide with the fork's own names and ports.

Packages are for Windows, Linux (x86-64 and ARM) and macOS (Apple silicon). Nobody has to compile anything.

## Run

You need Go and [Node.js](https://nodejs.org) 22, 24 or 26. In `cmd/qdagfork/site`:

```bash
npm ci
npm run local
```

Then open <http://127.0.0.1:8090>. The first start takes some minutes, because it builds the programs for all systems.
Ctrl+C stops it.

It has two parts:

| Part | What it does | Address |
|---|---|---|
| [`site/`](site/) | The website: a server-rendered React app made with [Hoosat Create](https://create.hoosat.fi). Forwards `/api/` and `/download` to the packager. | `127.0.0.1:8090` |
| `qdagfork` | The packager, in Go: checks the answers and makes the packages, with the same code the nodes use. | `127.0.0.1:8091` |

To work on the website, run `npm run packager` in one terminal and `npm run dev` in another. The page is rebuilt when
you save. `npm test` and `npm run typecheck` check it.

The packager's options:

| Flag | Default | Meaning |
|---|---|---|
| `--listen`, `-l` | `127.0.0.1:8091` | Address to serve the website's requests on |
| `--binaries` | `fork-binaries` | Directory with the built programs |
| `--build` | none | Build the programs from the source in this directory first |

The website's settings are environment variables: `PORT` (`8090`), `HOST` (`127.0.0.1`) and `PACKAGER`
(`http://127.0.0.1:8091`).

## Put it online

1. In the root of this repository, build the packager and the programs, and leave it running:

   ```bash
   go build -o qdagfork ./cmd/qdagfork
   ./qdagfork --build=.
   ```

   Leave `--build=.` out on later starts, and use it again after updating the source.
2. In `cmd/qdagfork/site`, build the website and leave it running:

   ```bash
   npm ci
   npm run build
   npm start
   ```
3. Both speak plain HTTP and listen on the local machine only. Put a web server with HTTPS in front of the website.
   With [Caddy](https://caddyserver.com) the whole configuration is:

   ```
   fork.example.com {
       reverse_proxy 127.0.0.1:8090
   }
   ```

A server without Go works too: copy `qdagfork` and `fork-binaries/` to it, and `package.json` and `build/` of the
website. The packager needs about 200 MB of memory. A package is about 50 MB, and at most 64 are sent at the same time.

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
