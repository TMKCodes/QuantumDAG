# QuantumDAG (QDAG)

[![ISC License](http://img.shields.io/badge/license-ISC-blue.svg)](https://choosealicense.com/licenses/isc/)
[![GoDoc](https://img.shields.io/badge/godoc-reference-blue.svg)](http://godoc.org/github.com/QuantumDAG/GDAG/v2)

QuantumDAG (QDAG) is a research project on quantum safety in proof-of-work BlockDAG
networks. It studies what a cryptocurrency needs to stay secure once large-scale quantum
computers exist, and it tests the answers on a running full node and a public testnet.

The code base is GDAG, a full node written in Go. It is a fork of Kaspa (kaspad)
and, further back, btcd. The binaries are `gdag`, `gdagwallet`, `gdagminer` and
`gdagctl`, and addresses use the `quantumdag:` prefix (`quantumdagtest:` on testnet).

> **Research software.** QDAG is experimental. Consensus rules, data formats and
> network parameters can change without notice. Don't use it to hold value you can't
> afford to lose.

## Research areas

- **Post-quantum signatures.** Shor's algorithm breaks the Schnorr and ECDSA signatures
  that protect most coins today. QDAG implements ML-DSA-44 (FIPS 204) in the script
  engine through `OP_CHECKSIGMLDSA44`, including ML-DSA-44 pay-to-public-key-hash and
  multisig scripts. The wallet can generate ML-DSA-44 addresses and move funds from
  classical addresses to them (`gdagwallet protect`). Open questions include
  signature size, transaction mass and fee policy, and migration of funds whose
  public keys are already exposed.
- **Quantum-resistant proof of work.** Grover's algorithm gives a quadratic speedup
  on nonce search. QDAG studies the HoohashV2 proof of work and countermeasures
  against nonce-guessing attacks, and how they hold up against quantum adversaries.
- **Consensus under fast block rates.** The node runs GHOSTDAG with DAGKnight tip
  ordering ([DAGKnight paper](https://eprint.iacr.org/2022/1494.pdf)) at sub-second
  block times. Research covers how post-quantum data sizes affect block propagation,
  pruning and sync.
- **Migration.** How a live network moves from classical to post-quantum
  cryptography: activation, address migration, and what to do with coins that never
  move.

Design notes, investigations and runbooks are in [docs/](docs/).

## Requirements

Go 1.27.1 or later.

## Installation

### Build from source (Linux)

1. Install Go by following the [official instructions](https://go.dev/doc/install).
2. Check that Go is installed and is a supported version:

   ```bash
   go version
   ```

3. Clone the repository and install the node and its tools:

   ```bash
   git clone https://github.com/QuantumDAG/GDAG
   cd GDAG
   go install -ldflags="-s -w" --tags="pebblegozstd" . ./cmd/...
   ```

The node and the tools are installed in `$(go env GOPATH)/bin`. Add that directory to
your `PATH` if you haven't already.

### Build from source (Windows)

1. Install Go from [go.dev/dl](https://go.dev/dl/).
2. Install [TDM-GCC](https://jmeubank.github.io/tdm-gcc/download/).
3. Check that Go is installed and is a supported version:

   ```bash
   go version
   ```

4. Clone the repository and install the node and its tools:

   ```bash
   git clone https://github.com/QuantumDAG/GDAG
   cd GDAG
   go install -ldflags="-s -w" --tags="deadlock pebblegozstd" . ./cmd/...
   ```

The binaries are installed in `$(go env GOPATH)/bin`. Add that directory to your
`PATH` if you haven't already.

## Getting started

The node has many configuration options, but the basic operations work with no
configuration:

```bash
gdag
```

Run `gdag --help` for the full list of options. A commented example configuration is
in [infrastructure/config/sample-gdag.conf](infrastructure/config/sample-gdag.conf).

## Taking part in the testnet

The testnet is where QDAG research is tried out on a live network. Testnet coins have
no value, so you can experiment freely: run a node, mine, and send post-quantum
transactions.

| | Mainnet | Testnet |
|---|---|---|
| P2P port | 42421 | 42423 |
| RPC port | 42420 | 42422 |
| Address prefix | `quantumdag:` | `quantumdagtest:` |

### 1. Run a testnet node

```bash
gdag --testnet --utxoindex
```

`--utxoindex` is needed by the wallet. The testnet has no DNS seeders yet, so tell the
node about at least one peer. Ask the maintainers for a current peer address by opening
an issue, then add it:

```bash
gdag --testnet --utxoindex --addpeer=<testnet-peer-host>:42423
```

If you run the node on a public server, open TCP port 42423 so other participants can
connect to you. Keep the RPC port (42422) on localhost: RPC has no authentication.

Wait until the node has synced. You can check progress with:

```bash
gdagctl --testnet GetBlockDagInfo
```

### 2. Create a wallet with a post-quantum address

```bash
gdagwallet create --testnet
gdagwallet start-daemon --testnet
```

In a second terminal, create ML-DSA-44 keys and a post-quantum address:

```bash
gdagwallet generate-mldsa44-keys --testnet
gdagwallet new-address --testnet --address-type=mldsa44
```

Other address types are `p2pkh`, `p2pk`, `p2sh` and `mldsa44-p2sh`. Run
`gdagwallet <command> --help` for each command's options.

### 3. Get testnet coins by mining

There is no faucet. Mine testnet coins to your address with the CPU miner:

```bash
gdagminer --testnet --miningaddr=<your-quantumdagtest-address>
```

Check your balance with `gdagwallet balance --testnet`.

### 4. Experiment and report

Things that help the research:

- Send transactions between classical and ML-DSA-44 addresses, and move funds with
  `gdagwallet protect --testnet`.
- Try ML-DSA-44 multisig (`export-mldsa44-keys` and `import-mldsa44-keys`).
- Keep a node running for a long time and watch its sync, pruning and memory use.
- Restart nodes, resync from scratch, and try odd network conditions.

Report anything unexpected as a [GitHub issue](https://github.com/QuantumDAG/GDAG/issues).
Include the node version (`gdag --version`), the operating system, the command you ran,
and the relevant log lines. Logs are in the `logs` folder of the node's data
directory.

## Contributing

Contributions of code, tests, analysis and testnet reports are welcome. See also
[CONTRIBUTING.md](CONTRIBUTING.md) and the [Code of Conduct](CODE_OF_CONDUCT.md).

### Before you start

- Look for an existing [issue](https://github.com/QuantumDAG/GDAG/issues), or open
  one. For larger changes, and for anything that touches consensus, describe the idea
  in an issue first so it can be discussed before you write the code.
- Consensus changes can split the network. Measure and log first, and explain the
  reasoning in the pull request.

### Making a change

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

### Commit messages

Use the form `action(area): message`, in lower case and imperative mood, with no
trailing period. For example:

```
fix(p2p): disconnect a silent outbound peer without waiting for it to send
```

- **Actions:** `fix`, `feat`, `perf`, `test`, `refactor`, `docs`, `chore`.
- **Areas:** for example `consensus`, `p2p`, `rpc`, `db`, `mempool`, `mining`,
  `pruning`, `ibd`, `utxoindex`, `config`, `gdagwallet`, `gdagctl`.

In the body, explain the cause of the problem, why you chose this fix, and what you
deliberately left alone. Wrap lines at about 80 columns.

### Reporting issues

If you find a problem but don't plan to fix it yourself, open a
[GitHub issue](https://github.com/QuantumDAG/GDAG/issues) with steps to reproduce it.
Report security vulnerabilities privately to the maintainers rather than in a public
issue.

## Documentation

- [docs/](docs/) holds design notes, investigations and runbooks, including the
  [script engine](docs/script-engine.md) and
  [running a node on Ubuntu](docs/running-a-node-in-ubuntu.md).
- The [QuantumDAG documentation](https://github.com/QuantumDAG-Oy/docs) covers the upstream
  network.

## License

QDAG is licensed under the copyfree [ISC License](https://choosealicense.com/licenses/isc/).
