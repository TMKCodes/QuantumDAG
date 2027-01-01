<div align="center">

<img src=".github/assets/banner.svg" alt="QuantumDAG: post-quantum research on a proof-of-work BlockDAG" width="100%">

<br>

**A research full node for staying secure after large-scale quantum computers exist.**

[![Tests](https://img.shields.io/github/actions/workflow/status/TMKCodes/QuantumDAG/tests.yaml?branch=master&label=tests&logo=github&style=flat-square)](https://github.com/TMKCodes/QuantumDAG/actions/workflows/tests.yaml)
[![Race](https://img.shields.io/github/actions/workflow/status/TMKCodes/QuantumDAG/race.yaml?branch=master&label=race&logo=github&style=flat-square)](https://github.com/TMKCodes/QuantumDAG/actions/workflows/race.yaml)
[![Release](https://img.shields.io/github/v/release/TMKCodes/QuantumDAG?include_prereleases&sort=semver&style=flat-square&logo=github)](https://github.com/TMKCodes/QuantumDAG/releases)
[![Go](https://img.shields.io/github/go-mod/go-version/TMKCodes/QuantumDAG?style=flat-square&logo=go&logoColor=white)](go.mod)
[![License: ISC](https://img.shields.io/badge/license-ISC-blue?style=flat-square)](LICENSE)
<br>
[![ML-DSA](https://img.shields.io/badge/signatures-ML--DSA%2044%2F65%2F87%20(FIPS%20204)-8b5cf6?style=flat-square)](docs/script-engine.md)
[![PoW](https://img.shields.io/badge/PoW-HoohashV2-0ea5e9?style=flat-square)](domain/consensus/utils/pow)
[![Consensus](https://img.shields.io/badge/consensus-DAGKnight-ec4899?style=flat-square)](https://eprint.iacr.org/2022/1494.pdf)
[![Block rate](https://img.shields.io/badge/block%20rate-10%20BPS-22c55e?style=flat-square)](domain/dagconfig)
[![PRs welcome](https://img.shields.io/badge/PRs-welcome-brightgreen?style=flat-square)](#-contributing)
[![Last commit](https://img.shields.io/github/last-commit/TMKCodes/QuantumDAG?style=flat-square)](https://github.com/TMKCodes/QuantumDAG/commits/master)

[Research](#-research-areas) •
[Quick start](#-quick-start) •
[Testnet](#-taking-part-in-the-testnet) •
[Architecture](#-architecture) •
[Contributing](#-contributing) •
[Docs](#-documentation)

</div>

---

QuantumDAG (QDAG) is a research project on quantum safety in proof-of-work BlockDAG
networks. It studies what a cryptocurrency needs to stay secure once large-scale quantum
computers exist, and it tests the answers on a running full node and a public testnet. 

I believe we have achieved a safe quantum-secure network when it delivers exceptional 
speed without compromising resilience, remaining robust against both classical and quantum 
computational attacks, while incorporating unexpected layers of adaptive encryption and 
dynamic routing that make interception or prediction extraordinarily difficult.

QuantumDAG (QDAG) also has a secondary goal: to take DAGKnight as far as it goes on top of GHOSTDAG before
mainnet launches, while there are no historical blocks that need the old rules.

**Status (2026-12-30): reached.** We consider the DAGKnight implementation satisfactory for the mainnet launch.
Going further would mean inventing new consensus rules that the DAGKnight paper does not define.

- **DAGKnight decides:** its rank chooses every chain parent, virtual's selected parent and the tip order, for
  every conflict that fits its 100-block rank window. Each block is colored with its own rank as k.
- **Block count (DAA score) decides:** difficulty, finality, merge depth and pruning depth.
- **GHOSTDAG remains underneath:** blue work decides forks deeper than the rank window, pruning-proof comparison
  and the headers-proof sync trigger, and the blue/red coloring feeds the merge-depth rule for red blocks
  and decides who gets a block's reward: its own miner if it is blue, the miner who merges it if it is red.

Why each GHOSTDAG part stays, and what replacing it would take, is in
[dagknight-faithfulness.md](domain/consensus/processes/ghostdagmanager/dagknight-faithfulness.md#how-far-dagknight-goes-on-top-of-ghostdag).

The code base is **QDAG**, a full node written in Go. It is a fork of
[Hoosat Network](https://github.com/HoosatNetwork/HTND) (which I founded and implemented partial DAGKnight/GhostDAG and ML-DSA-44 signatures) which is a fork of [Kaspa (kaspad)](https://github.com/kaspanet/kaspad) and, further back,
[btcd](https://github.com/btcsuite/btcd).

> [!WARNING]
> **Research software.** QDAG is experimental. Consensus rules, data formats and
> network parameters can change without notice. Don't use it to hold value you can't
> afford to lose.

## 🔬 Research areas

<table>
<tr>
<td width="50%" valign="top">

### 🔐 Post-quantum signatures

Shor's algorithm breaks the Schnorr and ECDSA signatures that protect most coins
today. QDAG implements **ML-DSA (FIPS 204)** at all three levels, ML-DSA-44,
ML-DSA-65 and ML-DSA-87, in the script engine, with pay-to-public-key-hash and
multisig scripts of up to 11-of-11 keys. The wallet can generate addresses of each.

*Open questions:* signature size, transaction mass and fee policy, and migration of
funds whose public keys are already exposed.

</td>
<td width="50%" valign="top">

### ⛏️ Quantum-resistant proof of work

Grover's algorithm gives a quadratic speedup on nonce search. QDAG studies the
**HoohashV2** proof of work and countermeasures against nonce-guessing attacks, and
how they hold up against quantum adversaries.

</td>
</tr>
<tr>
<td width="50%" valign="top">

### ⚡ Consensus under fast block rates

The node runs **DAGKnight** ([paper](https://eprint.iacr.org/2022/1494.pdf)), the
successor to GHOSTDAG, at 10 blocks per second. Every block takes its chain parent
from DAGKnight's rank and is colored with that rank as its k, pending tips are resolved
in DAGKnight order, and difficulty and depths count blocks (DAA score). GHOSTDAG's blue
work remains only for forks too deep for DAGKnight to rank and for pruning proofs. Research
covers how post-quantum data sizes affect block propagation, pruning and sync.

</td>
<td width="50%" valign="top">

### 🔄 Migration

QDAG does not force coins off classical keys. Schnorr and ECDSA stay valid, but they
should be treated as **insecure fast lanes**: their small signatures keep transaction
mass low, so more transactions fit in a block. They offer no protection against a
quantum attacker. **ML-DSA** is for **secure safekeeping**: its transactions are
larger, but they stay secure.

A transaction can spend coins locked by any of these signature types and pay to any
of them. Coins can move between the fast lanes and safekeeping whenever their owner
chooses, so the chain can carry both kinds of key indefinitely and needs no migration
deadline for Schnorr and ECDSA coins. One wallet can
[safely use both](#using-schnorr-or-ecdsa-and-ml-dsa-in-one-wallet): its Schnorr and
ECDSA keys do not reveal its ML-DSA keys.

*Open questions:* what to do with coins whose public keys are already exposed, and with
coins that never move.

</td>
</tr>
</table>

The whitepaper and design notes are in [docs/](docs/).

## 🚀 Quick start

> [!NOTE]
> Requires **Go 1.27.1** or later.

```bash
git clone https://github.com/TMKCodes/QuantumDAG
cd QuantumDAG
go install -ldflags="-s -w" --tags="pebblegozstd" . ./cmd/...
qdag
```

The node and the tools are installed in `$(go env GOPATH)/bin`. Add that directory to
your `PATH` if you haven't already. Run `qdag --help` for the full list of options. A
commented example configuration is in
[infrastructure/config/sample-qdag.conf](infrastructure/config/sample-qdag.conf).

<details>
<summary><b>🐧 Build from source on Linux</b></summary>

<br>

1. Install Go by following the [official instructions](https://go.dev/doc/install).
2. Check that Go is installed and is a supported version:

   ```bash
   go version
   ```

3. Clone the repository and install the node and its tools:

   ```bash
   git clone https://github.com/TMKCodes/QuantumDAG
   cd QuantumDAG
   go install -ldflags="-s -w" --tags="pebblegozstd" . ./cmd/...
   ```

</details>

<details>
<summary><b>🪟 Build from source on Windows</b></summary>

<br>

1. Install Go from [go.dev/dl](https://go.dev/dl/).
2. Install [TDM-GCC](https://jmeubank.github.io/tdm-gcc/download/).
3. Check that Go is installed and is a supported version:

   ```bash
   go version
   ```

4. Clone the repository and install the node and its tools:

   ```bash
   git clone https://github.com/TMKCodes/QuantumDAG
   cd QuantumDAG
   go install -ldflags="-s -w" --tags="pebblegozstd" . ./cmd/...
   ```

</details>

<details>
<summary><b>🐳 Run with Docker</b></summary>

<br>

```bash
docker build -t qdag .
docker run -d --name qdag -p 44411:44411 -v qdag-data:/nonexistent/.qdag qdag
```

The image runs the node with `--utxoindex --saferpc` and turns automatic updates and
issue reports off.

</details>

<details>
<summary><b>📦 Prebuilt binaries</b></summary>

<br>

Each [release](https://github.com/TMKCodes/QuantumDAG/releases) has zip archives for
Linux (amd64 and arm64), Windows and macOS, each with a `.sha512sum` file. `SHA512SUMS`
lists them all. To check a download in the same folder:

```bash
sha512sum --check --ignore-missing SHA512SUMS
```

On Windows, compare the output of `Get-FileHash -Algorithm SHA512 <file>` with the list. A checksum shows
that the download is intact. It does not prove who made the file: that takes
`SHA512SUMS.sig`, which releases have once the project has a
[release key](docs/release-signing.md).

</details>

## 🧪 Taking part in the testnet

The testnet is where QDAG research is tried out on a live network. Testnet coins have
no value, so you can experiment freely: run a node, mine, and send post-quantum
transactions.

| | Mainnet | Testnet |
|---|---|---|
| P2P port | `44411` | `44413` |
| RPC port | `44410` | `44412` |
| Address prefix | `quantumdag:` | `quantumdagtest:` |
| Block explorer | | [explorer.hoosat.fi](https://explorer.hoosat.fi) |

### 1️⃣ Run a testnet node

```bash
qdag --testnet --utxoindex --addpeer=87.95.242.9:44413
```

`--utxoindex` is needed by the wallet. The testnet has no DNS seeders, so tell the
node about at least one peer. My peer is 87.95.242.9 or hoosat.fi or in future Ask the maintainers for a current peer address by opening
an issue, then add it:

```bash
qdag --testnet --utxoindex --addpeer=87.95.242.9:44413
```

> [!IMPORTANT]
> If you run the node on a public server, open TCP port 44413 so other participants can
> connect to you. Keep the RPC port (44412) on localhost: **RPC has no authentication.**

> [!NOTE]
> The testnet was restarted with a new genesis on 31 December 2026. If you ran a node before that, update it and
> delete its old `quantumdag-testnet` data directory first; a node that finds the old chain does not start. Your
> wallet keys stay valid, but the old testnet coins are gone.

Wait until the node has synced. You can check progress with:

```bash
qdagctl --testnet GetBlockDagInfo
```

### 2️⃣ Create a wallet with a post-quantum address

```bash
qdagwallet create --testnet
qdagwallet start-daemon --testnet
```

In a second terminal, create a post-quantum address:

```bash
qdagwallet new-address --testnet
```

This is an ML-DSA-87 address, the strongest type and the default. Schnorr and ECDSA
addresses are only created when you ask for them, for example with `--address-type=p2pk`.

ML-DSA comes in three levels. A higher one keeps a larger margin against future attacks and
makes larger transactions, so its fees are higher:

| `--address-type` | NIST security category | Mass of a spent coin, about |
|---|---|---|
| `mldsa44` | 2 | 4,800 grams |
| `mldsa65` | 3 | 6,300 grams |
| `mldsa87` (default) | 5 | 8,300 grams |

Other address types are `p2pkh`, `p2pk`, `p2sh`, and `mldsa44-p2sh`, `mldsa65-p2sh` and
`mldsa87-p2sh`. New wallets have keys for all of them. A wallet from an older version needs
`qdagwallet generate-mldsa44-keys`, `generate-mldsa65-keys` or `generate-mldsa87-keys` once,
with the daemon stopped. Older `qdagwallet` versions cannot open a keys file that has
ML-DSA-65 or ML-DSA-87 keys.
Run `qdagwallet <command> --help` for each command's options.

#### How many coins one payment can spend

A node passes on transactions of up to 100,000 grams, and every coin a payment spends needs its
own signature. So the address type limits how many coins fit in one payment:

| Signature | Coins with change | Coins without change | In 10-coin mining rewards, with change |
|---|---|---|---|
| Schnorr (`p2pk`) | 88 | 88 | 880 QDAG |
| ECDSA (`p2pk`) | 88 | 88 | 880 QDAG |
| ML-DSA-44 | 20 | 20 | 200 QDAG |
| ML-DSA-65 | 15 | 15 | 150 QDAG |
| ML-DSA-87 (default) | 11 | 12 | 110 QDAG |

A coin is one amount you received, for example one mining reward. The amounts are before the fee. If
a payment needs more coins, the wallet refuses it. Send a smaller amount, or join the coins first and
wait until the joined coins are 1,000 blocks old, about 100 seconds:

```bash
qdagwallet auto-compound --testnet --to-address=<your-address>
```

#### Using Schnorr or ECDSA and ML-DSA in one wallet

> [!WARNING]
> **Coins on Schnorr and ECDSA addresses are vulnerable to a quantum attacker.** Spending
> from such an address publishes its public key on chain, and a `p2pk` address publishes it
> as soon as it receives coins. A large enough quantum computer can compute the private key
> from it and spend the coins on that address.

The same wallet can still use both kinds of address, because breaking its Schnorr or ECDSA
keys does not reveal its ML-DSA keys. Both come from the wallet's mnemonic, but through
separate one-way hash functions:

```
mnemonic → BIP39 seed ─┬─ HMAC-SHA512 (BIP32) → Schnorr and ECDSA keys
                       └─ keyed BLAKE2b       → ML-DSA keys
```

To get from a broken Schnorr or ECDSA key to the ML-DSA keys, an attacker would have to
reverse HMAC-SHA512 to find the seed, and no known quantum algorithm makes that practical.

- Keep long-term savings on `mldsa44`, `mldsa65` or `mldsa87` addresses. To secure coins
  that are on a Schnorr or ECDSA address, send them to one of those. It can be in the same wallet.
- When you spend only Schnorr or ECDSA coins, the change goes to a Schnorr or ECDSA address
  by default, so it stays vulnerable.
- Keep the mnemonic secret. Anyone who has it has both kinds of key.

### 3️⃣ Get testnet coins by mining

There is no faucet. Mine testnet coins to your address with the CPU miner:

```bash
qdagminer --testnet --miningaddr=<your-quantumdagtest-address>
```

To mine with GPU, ASIC or other stratum miners, run the stratum bridge next to the node. Then
point the miners at `stratum+tcp://<host>:5555`, with `<address>.<rig>` as the user. See
[`cmd/qdagstratum`](cmd/qdagstratum/README.md).

```bash
qdagstratum --testnet --listen=:5555
```

Check your balance with `qdagwallet balance --testnet`, or look up your address in the
[testnet explorer](https://explorer.hoosat.fi).

### 4️⃣ Experiment and report

Things that help the research:

- [ ] Send transactions between classical and ML-DSA addresses.
- [ ] Try ML-DSA multisig (`export-mldsa44-keys` and `import-mldsa44-keys`, or the same
      commands for `mldsa65` and `mldsa87`).
- [ ] Keep a node running for a long time and watch its sync, pruning and memory use.
- [ ] Restart nodes, resync from scratch, and try odd network conditions.

Report anything unexpected with the
[testnet report form](https://github.com/TMKCodes/QuantumDAG/issues/new?template=testnet_report.yml).
Include the node version (`qdag --version`), the operating system, the command you ran,
and the relevant log lines. Logs are in the `logs` folder of the node's data directory.

## 🌱 DNS seeders

A new node does not know any other nodes yet. A DNS seeder solves that: it keeps a list of
nodes that are online, and gives a new node some of their addresses.

The QuantumDAG project does not run DNS seeders. Nodes start from the seed nodes listed for their network in
[`params.go`](domain/dagconfig/params.go), if there are any, or from the peers you give with `--addpeer`.
The seeder below is for others who want to run one, for example for their own network. Check first whether rules
for DNS providers, such as the EU's NIS2, apply to you.

### Use a seeder with your node

Start the node with the seeder's host name:

```bash
qdag --dnsseed=seed.example.com
qdag --testnet --dnsseed=testnet-seed.example.com
```

Replace the example names with a real seeder for the same network. Without `--dnsseed` the node asks
the seeders listed for its network in [`params.go`](domain/dagconfig/params.go). Seeding does
nothing when you use `--connect` or `--nodnsseed`, which also turn the seed nodes off. If no seeder is available, use
`--addpeer=<node address>` instead.

To check that a seeder answers, look up its name with `n.` in front:

```bash
nslookup n.seed.example.com
```

It should list IP addresses of nodes. No addresses means that the seeder has not found any yet.

> [!TIP]
> To have seeders give out your own node, open its P2P port (44411 on mainnet, 44413 on
> testnet) to the internet and keep the default port number.

### Run your own seeder

You need a server with a public IP address, a domain name, and the address of one running node.

1. Add two records at your domain's DNS provider. `203.0.113.5` stands for your server:

   ```
   ns-seed.example.com.   A    203.0.113.5
   seed.example.com.      NS   ns-seed.example.com.
   ```

2. Open port 53 on the server for both UDP and TCP.
3. Build the seeder and start it (port 53 needs extra rights on Linux, see the full guide):

   ```bash
   go build -o qdagseeder ./cmd/qdagseeder
   ./qdagseeder --host=seed.example.com --nameserver=ns-seed.example.com --addpeer=<node address>
   ```

   Add `--testnet` for a testnet seeder.
4. Check it with `nslookup n.seed.example.com`, then start a node with `--dnsseed=seed.example.com`.

The [seeder guide](cmd/qdagseeder/README.md) covers running it as a service, all options and
troubleshooting.

## 🍴 Create your own fork

The website of the [block explorer](#block-explorer) has a button that makes a fork of QuantumDAG. It asks for the name, coins and network
settings, and gives you a package with the node, wallet, miner and start scripts, ready to run on Windows, Linux
or macOS. With Go and Node.js installed, start it from this repository:

```bash
cd cmd/qdagexplorer/site
npm ci
npm run local
```

Then open <http://127.0.0.1:8092/create>. A fork has its own ledger and starts without coins. See the
[fork guide](cmd/qdagexplorer/forks/README.md) for how forks work.

## Block explorer

The public testnet explorer is at <https://explorer.hoosat.fi>.

`qdagexplorer` is a block explorer for QuantumDAG and its forks: a website with a live view of the DAG, and a REST API
from one Go program that follows a node into its own index. With a synced node on the same machine:

```bash
cd cmd/qdagexplorer/site
npm ci
npm run local
```

Then open <http://127.0.0.1:8092>. The [explorer guide](cmd/qdagexplorer/README.md) covers forks, options, the API and
putting it online.

## 🏗️ Architecture

```mermaid
flowchart LR
    subgraph clients["Clients"]
        wallet["qdagwallet<br/><sub>ML-DSA keys</sub>"]
        miner["qdagminer<br/><sub>HoohashV2 CPU miner</sub>"]
        ctl["qdagctl"]
    end

    subgraph node["qdag full node"]
        rpc["RPC server"]
        p2p["P2P protocol<br/><sub>handshake · IBD · relay</sub>"]
        subgraph domain["Domain"]
            mining["Mining manager<br/><sub>mempool · templates</sub>"]
            subgraph consensus["Consensus"]
                ghostdag["DAGKnight<br/><sub>chain selection · k-cluster coloring</sub>"]
                pow["HoohashV2 PoW"]
                script["txscript<br/><sub>OP_CHECKSIGMLDSA44/65/87</sub>"]
                utxo["UTXO set<br/><sub>MuHash commitment</sub>"]
                pruning["Pruning<br/><sub>proofs</sub>"]
            end
        end
        utxoindex["UTXO index"]
        db[("Pebble DB")]
    end

    peers(("Peers"))

    wallet & miner & ctl -->|gRPC| rpc
    peers <-->|gRPC streams| p2p
    rpc --> mining & utxoindex
    p2p --> consensus
    mining --> consensus
    consensus --> db
    utxoindex --> db
```

| Path | What lives there |
|---|---|
| [`app/`](app/) | Node wiring, P2P flows ([`app/protocol`](app/protocol/)) and RPC handlers ([`app/rpc`](app/rpc/)) |
| [`domain/consensus/`](domain/consensus/) | The consensus engine: DAGKnight chain selection, coloring and tip ordering, reachability, difficulty, pruning, UTXO validation, script VM |
| [`domain/miningmanager/`](domain/miningmanager/) | Mempool and block template builder |
| [`domain/dagconfig/`](domain/dagconfig/) | Network parameters and genesis blocks |
| [`infrastructure/`](infrastructure/) | Config, database backends, networking, logging and auto-update |
| [`cmd/`](cmd/) | `qdagctl`, `qdagwallet`, `qdagminer`, `qdagstratum` (stratum bridge), [`qdagseeder`](cmd/qdagseeder/README.md) (DNS and gRPC peer seeder), [`qdagexplorer`](cmd/qdagexplorer/README.md) (block explorer, and [packages for forks](cmd/qdagexplorer/forks/README.md)), `genkeypair` and forensics tools |
| [`stability-tests/`](stability-tests/) | Long-running stability test binaries |

## 🤝 Contributing

Contributions of code, tests, analysis and testnet reports are welcome. Read
[CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md) first.

> [!CAUTION]
> Consensus changes can split the network. For larger changes, and for anything that
> touches consensus, describe the idea in an
> [issue](https://github.com/TMKCodes/QuantumDAG/issues) first. Measure and log before
> changing behavior, and explain the reasoning in the pull request.

<details>
<summary><b>Making a change</b></summary>

<br>

1. Fork the repository and create a branch from `master` (or from the current
   development branch).
2. Keep each pull request to one issue.
3. Make sure the code is `gofmt`-clean. The optional git hooks in `lefthook.yml` run
   gofmt and staticcheck on staged packages.
4. Run the same checks that CI runs before you open the pull request:

   ```bash
   ./build_and_test.sh
   ```

   To run a single package or test:

   ```bash
   go test ./domain/consensus/processes/pruningmanager/ -run TestName -v
   ```

5. Add tests for the behavior you change. Long tests should call
   `ci.SkipLongTest(t, reason)` from `internal/ci`.

</details>

<details>
<summary><b>Commit messages</b></summary>

<br>

Use the form `action(area): message`, in lower case and imperative mood, with no
trailing period. For example:

```
fix(p2p): disconnect a silent outbound peer without waiting for it to send
```

- **Actions:** `fix`, `feat`, `perf`, `test`, `refactor`, `docs`, `chore`.
- **Areas:** for example `consensus`, `p2p`, `rpc`, `db`, `mempool`, `mining`,
  `pruning`, `ibd`, `utxoindex`, `config`, `qdagwallet`, `qdagctl`.

In the body, explain the cause of the problem, why you chose this fix, and what you
deliberately left alone. Wrap lines at about 80 columns.

</details>

### 🐛 Reporting issues

| You found… | Go to |
|---|---|
| A bug in the node or tools | [Bug report](https://github.com/TMKCodes/QuantumDAG/issues/new?template=bug_report.yml) |
| Something odd on the testnet | [Testnet report](https://github.com/TMKCodes/QuantumDAG/issues/new?template=testnet_report.yml) |
| An idea or research question | [Feature request](https://github.com/TMKCodes/QuantumDAG/issues/new?template=feature_request.yml) |
| A security vulnerability | **Privately**, as described in [SECURITY.md](.github/SECURITY.md) |

### ✨ Contributors

<a href="https://github.com/TMKCodes/QuantumDAG/graphs/contributors">
  <img src="https://contrib.rocks/image?repo=TMKCodes/QuantumDAG" alt="Contributors">
</a>

## 📚 Documentation

- The [whitepaper](docs/whitepaper.md) describes the design as implemented: the
  consensus, HoohashV2, ML-DSA, migration, monetary policy and the open research
  questions. It is updated together with the code it describes.
- [docs/](docs/) holds the [script engine](docs/script-engine.md) reference and
  [design notes](docs/design/).
- The [QuantumDAG documentation](https://github.com/QuantumDAG-Oy/docs) covers the
  upstream network.
- To cite QDAG in research, use the **Cite this repository** button on GitHub, which
  reads [CITATION.cff](CITATION.cff).

## ⭐ Star history

<a href="https://star-history.com/#TMKCodes/QuantumDAG&Date">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="https://api.star-history.com/svg?repos=TMKCodes/QuantumDAG&type=Date&theme=dark">
    <img alt="Star history chart" src="https://api.star-history.com/svg?repos=TMKCodes/QuantumDAG&type=Date">
  </picture>
</a>

## Founder's Note

I founded Hoosat Network and later stepped down from leadership when internal issues arose within the core team. After leaving, I continued to follow the project’s development and observed several concerning changes:

- DAGKnight tip selection was disabled and the network was reverted to GHOSTDAG.
- Hoohash V1.1.0 was broken with integer approximations. These changes to miners were publicly described only as a “boost,” while in practice they simplified the algorithm in ways that make GPU optimizations faster and FPGA/ASIC implementation significantly easier.
- When I raised these concerns publicly (including [Issue #149](https://github.com/HoosatNetwork/HTND/issues/149)), the issue was removed from the repository and flagged as abuse. I was also muted on related community channels where HTN core team had power (PepePow & Hoosat).

After these events, and with no meaningful response from the remaining team, I decided the best path forward was to fork the codebase and continue development independently under QuantumDAG (QDAG). Which everyone will be allowed to fork like never before. 

This project exists to restore and properly advance the original research direction, particularly a correct DAGKnight implementation and a transparent approach to the proof-of-work algorithm.

## 📄 License

QDAG is licensed under the copyfree [ISC License](LICENSE).

<div align="center">
<sub>Built on the shoulders of <a href="https://github.com/kaspanet/kaspad">kaspad</a> and <a href="https://github.com/btcsuite/btcd">btcd</a>.</sub>
</div>
