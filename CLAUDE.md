# CLAUDE.md

First of all. Don't trust any information in code before 6b423e4514bb95ac944fbcc403e4193a69ac3d7f commit

QDAG is the QuantumDAG full node, written in Go (module `github.com/QuantumDAG/QDAG`). It is a fork of kaspad, which descends from btcd. It is a GHOSTDAG BlockDAG with Hoohash proof-of-work. Many identifiers, comments and patterns still follow kaspad upstream, so kaspad knowledge usually applies.

## Build, lint, test

```sh
go build -o qdag .                          # the node (main.go -> app.StartAppWithConfig)
go build -o /tmp/x ./cmd/<tool>             # a single tool
go install . ./cmd/...                      # everything
./build_and_test.sh                         # the CI gate: gofmt, staticcheck subset, build, go test -p 4 ./...
go test ./domain/consensus/processes/pruningmanager/ -run TestName -v
go test -tags=ci ./...                      # what CI runs; skips tests guarded by ci.SkipLongTest
```

- **Go version:** the CI workflows install the version that `go.mod` names.
- **Repository:** `github.com/TMKCodes/QuantumDAG`. The Go module path, `github.com/QuantumDAG/QDAG`, is not a repository. Releases and issue reports use `autoupdate.RepositoryOwner` and `RepositoryName`.
- **Release and Docker builds** set `GOEXPERIMENT=simd,jsonv2`. Docker also uses `CGO_ENABLED=1 -tags "deadlock pebblegozstd"`. A plain `go build` works without any of these.
- **Formatting and lint:** code must be `gofmt`-clean. `.hooks/pre-commit`, wired up through `lefthook.yml`, runs gofmt and staticcheck on staged packages. `build_and_test.sh` runs staticcheck with an explicit list of checks; `.golangci.yml` exists but CI doesn't use it.
- **Long tests:** call `ci.SkipLongTest(t, reason)` from `internal/ci`. It only skips when the `ci` build tag is set.
- **Race job:** `.github/workflows/race.yaml` runs nightly with `-race -p 2` on master and on the newest `vX.Y.Z-dev` branch. Race binaries use roughly 10x the memory, so keep package parallelism low.
- **Test output:** `NewTestConsensus` creates its data dirs under `./.tmp/` inside the package being tested. These are gitignored and can be deleted.
- **Stability tests** live in `stability-tests/`. They are separate binaries driven by `install_and_test.sh` (`SLOW=1` runs everything, which takes hours), or run a single one with `<test>/run/run.sh`. CI sets `SKIP_LONG_STABILITY_TESTS=1`, which leaves the four short ones.
- **Integration tests** in `testing/integration` start real in-process nodes.
- **Protobuf:** `go generate` inside a `pb`/`protowire`/`serialization` package runs `protoc` with `--go_out` and `--go-vtproto_out`. `*.pb.go` files are generated; don't hand-edit them.

## Layout

| Path | What lives there |
|---|---|
| `main.go` | Loads config, raises rlimit, sets up panic auto-report and optional pprof (`QDAG_PROFILER` → 127.0.0.1:6060, or the `--profile` address when given), then calls `app.StartAppWithConfig`. |
| `app/` | `app.go` opens the DB (pebble by default, `--dbtype=leveldb` optional). `component_manager.go` wires domain, netadapter, addressmanager, connmanager, protocol, rpc, utxoindex and autoupdate. |
| `app/appmessage/` | Transport-agnostic message types for P2P (`p2p_*`) and RPC (`rpc_*`), plus domain converters. |
| `app/protocol/` | P2P flows. The current protocol version is `flows/v11`; `register.go` maps message commands to flow funcs. Also contains handshake, IBD and block/tx relay. |
| `app/rpc/` | `rpc.go` has the `handlers` map from command to `rpchandlers.HandleX`. Handlers take `(*rpccontext.Context, *router.Router, appmessage.Message)`. |
| `domain/domain.go` | Wraps consensus, the staging consensus used for pruning-point IBD (swapped in atomically by `CommitStagingConsensus`), and the mining manager. |
| `domain/consensus/` | The consensus engine. See the next section. |
| `domain/dagconfig/` | Network `Params` (mainnet `quantumdag-mainnet` P2P 44411 / RPC 44410; testnets use 44413 / 44412) and genesis blocks. The block-rate parameters (K, target time, finality, pruning, DAA window, mass, parents, merge depth) are single values: 10 blocks per second from genesis. |
| `domain/miningmanager/` | Mempool, including QuantumDAG additions: compound-tx rate limiting and priority. Also the block template builder. |
| `domain/utxoindex/` | Optional (`--utxoindex`) address→UTXO index. It's secondary state; RPC filters its results against virtual's UTXO set. |
| `domain/prefixmanager/` | DB key prefixes that separate the active consensus from the staging one. |
| `infrastructure/config/` | All CLI flags (`go-flags` struct tags) and defaults. `sample-qdag.conf`. |
| `infrastructure/db/database/{pebble,ldb}` | Key-value backends behind the `database.Database` interface. |
| `infrastructure/network/` | netadapter (gRPC server and router), connmanager, addressmanager, dnsseed, rpcclient. `netadapter/server/grpcserver/protowire` holds the `.proto` files and appmessage↔protowire converters. |
| `infrastructure/logger/` | Subsystem loggers. Each package has a `log.go` with `log = logger.RegisterSubSystem("XXXX")` and `spawn = panics.GoroutineWrapperFunc(log)`. Start goroutines with `spawn`, not a bare `go`. |
| `infrastructure/autoupdate/` | GitHub release auto-updater and panic issue reporting. |
| `util/` | Addresses (bech32 `quantumdag:` / `quantumdagtest:`), amounts, difficulty, `mstime`, `txmass`, `staging.CommitAllChanges`. |
| `cmd/` | `qdagctl` (RPC CLI), `qdagwallet` (wallet plus gRPC daemon), `qdagminer` (CPU miner), `qdagstratum` (stratum bridge for GPU/ASIC miners; solo, pays each miner's own address; protocol logic in `cmd/qdagstratum/bridge`), `qdagseeder` (crawls the P2P network and serves the nodes that answer over DNS and gRPC, for `infrastructure/network/dnsseed`; logic in `cmd/qdagseeder/seeder`), `qdagexplorer` (block explorer; logic in `cmd/qdagexplorer/explorer`: `indexer.go` follows the selected chain through the `GetChainUpdates` and `GetPruningPointUtxos` RPCs into its own pebble index, `writer.go` applies and undoes a chain block in one batch, `signatures.go` leaves signature scripts that are only signatures out of the index and converts older ones, `scripts.go` runs scripts step by step for the script analyzer, `endpoints.go` lists the REST API, which keeps the paths and JSON of the Python `htn-rest-server`; the website in `cmd/qdagexplorer/site`, the only one, is a Node.js React app made with Hoosat Create, `npm run local` there starts it with the backend; `cmd/qdagexplorer/forks` packages forks of QuantumDAG when `--fork-binaries` is set: prebuilt programs plus a `qdag-network.json`, with the package files in its `templates` and the pages in `cmd/qdagexplorer/site/src/client/fork`; an index format change must raise `schemaVersion`), `rothschild` (transaction generator for network stress tests; spends one address of a qdagwallet keys file with Schnorr, ECDSA or ML-DSA of any level; honors the mempool's input min age, spam-output and compound rules), `genkeypair`, `ldbtool`, `utxoforensics` (offline datadir forensics), `muhashjournal` (analyzes MuHash journals). |
| `tools/` | `pruningproof-harness`. (`pebble-tool` was removed in QDAG-177 — an ELF with no source; see `tools/pebble-tool/README.md`.) |
| `docs/` | `whitepaper.md` (the design as implemented; keep it current, see below), `script-engine.md` (txscript VM), `design/` (design notes). |

Untracked or ignored local artifacts: `c5-runs/` (survey/forensics run outputs with copied datadirs), `utxoforensics`, and `cmd/qdagctl/qdagctl` binaries.

## Consensus architecture (`domain/consensus`)

- **`model/`** holds interfaces only: `interface_datastructures_*.go` (stores) and `interface_processes_*.go` (managers). `model/externalapi` is the public `Consensus` interface and domain types (`DomainHash`, `DomainBlock`, `UTXOEntry`, …). `model/testapi` holds `TestConsensus` and the test-only extensions.
- **`datastructures/<x>store`** implements stores backed by `database/` with `serialization/dbobjects.proto`, usually with an LRU cache in front.
- **`processes/<x>manager`** implements the logic: ghostdag, reachability, dagtraversal, difficulty, pastmediantime, blockvalidator, consensusstatemanager (virtual resolution and UTXO verification), pruningmanager, pruningproofmanager, finalitymanager, mergedepth, syncmanager, transactionvalidator, blockbuilder, coinbasemanager.
- **`factory.go`** builds every store and process and wires them into `consensus.go`, which serializes public calls under one lock.
- **Writes** go through a `model.StagingArea`. Stores `Stage*` changes into per-store shards, and `staging.CommitAllChanges` commits all shards in one DB transaction. Reads pass the same `stagingArea` so they see the staged data.
- **`ruleerrors/`** holds typed consensus rule violations. Compare them with `errors.Is`.
- **`utils/`** contains `txscript` (script VM), `mldsa` (the three ML-DSA levels behind one API), `utxo` (UTXO collections and diffs), `multiset` (UTXO commitment) over `muhash` (pure Go MuHash, ported from the cgo `kaspanet/go-muhash`, which `cgo_compat_test.go` still compares it against), `consensushashing`, `pow` (HoohashV2, the only proof of work, from genesis; pure Go, with `float64()` around every product that feeds an add so no platform fuses it into an FMA, checked by `TestHoohashV2NoFMA`; vectors in `testdata/` come from the C reference), `constants`, `testutils`, and `utxosurvey`.

### One block version, every rule from genesis

Every non-genesis block has version `constants.BlockVersion` (1) and genesis has version 0. There are no activation scores and no hard-fork gates: the strict UTXO and coinbase checks, the computed header field checks, the IBD pruning-point checks and ML-DSA-44, ML-DSA-65 and ML-DSA-87 signatures all apply from genesis. Two things still differ from upstream kaspad:

- **DAGKnight:** DAGKnight chooses every block's selected parent and virtual's (`dagKnightChainParent` in `ghostdagmanager/dagknight.go`, reached through `ChooseSelectedParent`), and orders merge sets topologically by hash. Each block is colored under GHOSTDAG's anticone rule with its own rank as k: `DynamicK` holds the DAGKnight rank of its chain-parent choice and is the k it is colored with (configured `K` only when the rank saturated at 255; an inherited blue already at k makes a candidate red). Rank replaces blue work for chain parents, virtual's selected parent and tip order. Blue work remains only for conflicts larger than the 100-block rank window (`deepConflictChainParent`), pruning-proof comparison and the headers-proof IBD trigger. The DAA score is |past(B)|; the DAA window is the top N of past(B) by DAA score; finality, merge depth and pruning depths are DAA-score differences (`utils/daascore`). Blue work and blue score are not topological orders: sort header batches with a real topological sort. See `ghostdagmanager/dagknight-faithfulness.md`.
- **Genesis coinbase:** genesis coinbases predate the 8-byte entropy field, so their payload is parsed with the shorter legacy prefix (`genesisPrefixLength` in `coinbasemanager/payload.go`) and the coinbase blue-score check skips genesis.

## Testing conventions

```go
testutils.ForAllNets(t, true /*skipPow*/, func(t *testing.T, cfg *consensus.Config) {
    tc, teardown, err := consensus.NewFactory().NewTestConsensus(cfg, "TestName")
    if err != nil { t.Fatalf("%+v", err) }
    defer teardown(false)
    // tc.AddBlock / BuildBlockWithParents / ValidateAndInsertBlock ...
})
```

- A network that is not built in is a `dagconfig.NetworkDefinition` (`--network-file`, or `qdag-network.json` next to the program). Its genesis is derived from the definition, so changing `genesisBlock`, `consensusCommitment` or `customGenesisBits` splits every existing fork; `TestNetworkDefinitionParams` pins the result. A new consensus field must go into the commitment.
- `QDAG_TEST_MODE=true` turns pebble's WAL off, so never set it on a node whose data matters.
- Regenerate the ghostdag fixture data with `UPDATE_GHOSTDAG_FIXTURES=1 go test ./domain/consensus/processes/ghostdagmanager -run TestUpdateGHOSTDAGFixtures -count=1`.
- `TXSCRIPT_TRACE` traces script execution.
- **ML-DSA** (`domain/consensus/utils/mldsa`): the CIRCL version is pinned by `TestCIRCLIsPinned`, and changing it is a consensus change. The `mldsa` job in `tests.yaml` runs the Wycheproof and CCTV vectors on every release platform, with and without assembly. `mldsa-fuzz.yaml` fuzzes CIRCL against `crypto/mldsa` nightly. `QDAG_MLDSA_ACCUMULATED_ITERATIONS=60000000 go test -timeout 0 -run TestAccumulated ./domain/consensus/utils/mldsa` is the long run (hours). Say "implements FIPS 204", never "FIPS validated" or "NIST certified".

## Adding an RPC command

Touch every layer, following an existing command such as `GetBlockCount`:

1. `protowire/rpc.proto` and `messages.proto` (the oneof payload), then regenerate.
2. `protowire/rpc_<name>.go` converters, plus the case in `protowire/wire.go`.
3. `app/appmessage/rpc_<name>.go` and the command constant in `message.go`.
4. `app/rpc/rpchandlers/<name>.go` and the entry in the `app/rpc/rpc.go` handlers map.
5. `infrastructure/network/rpcclient/rpc_<name>.go`, and `cmd/qdagctl/commands.go` if it should be exposed in the CLI.

## Tunables via environment

- **Runtime:** `GOGC`, and `GOMEMLIMIT` (main.go defaults it to 8 GB).
- **Profiling:** `QDAG_PROFILER` turns on block and mutex profiling and serves pprof on 127.0.0.1:6060. `--profile=<port|host:port>` serves pprof on that address instead (a bare port listens on every interface), which a second node on the same machine needs.
- **Pebble tuning:** `QDAG_PEBBLE_CACHE_MB`, `QDAG_MEMTABLE_SIZE_MB`, `QDAG_BASE_FILE_SIZE_MB`, etc.
- **IBD UTXO survey:** `QDAG_UTXO_SURVEY*` (see `domain/consensus/utils/utxosurvey`).
- **MuHash journal:** the hidden `--muhash-journal=<path>` flag records every element added to or removed from each block's UTXO multiset (see `domain/consensus/utils/muhashjournal`); analyze with `cmd/muhashjournal`.

## Commit style

- **Subject:** `action(type): message` — a conventional-commit action, the area in parentheses, then a
  plain-English description of the behavior change. Lower case after the colon, no trailing period,
  imperative mood. Examples from this repo: `fix(consensus): color each block by the GHOSTDAG rules of
  its own block version`, `fix(p2p): disconnect a silent outbound peer without waiting for it to send`,
  `test(db): pin that the pebble engine leaves a LevelDB datadir intact`.
- **Actions:** `fix`, `feat`, `perf`, `test`, `refactor`, `docs`, `chore`.
- **Types (scopes):** the area touched — `consensus`, `p2p`, `rpc`, `rpcclient`, `db`, `mempool`,
  `mining`, `pruning`, `ibd`, `utxoindex`, `addressmanager`, `connmanager`, `autoupdate`, `config`,
  `app`, `main`, `util`, `qdagwallet`, `qdagctl`, `utxoforensics`, `ldbtool`.
- **Body:** explains the defect mechanism, why this fix and not an alternative, what was deliberately left alone, and any remaining tension. Wrap at about 80 columns.

## Whitepaper

`docs/whitepaper.md` describes the code, not a plan. Each section ends with the source files it covers. A change to the
behavior of those files updates the section in the same commit and adds a line to Appendix B. `TestWhitepaperParameters`
(`domain/dagconfig/whitepaper_test.go`) checks the Appendix A table against `MainnetParams`, so a mainnet parameter change
without a table update fails.

## Safety notes

- `utxoforensics` and `ldbtool` open datadirs directly. Pebble replays its WAL on open, so run them on a **copy** of the datadir, never on a live node's directory. Opening a pebble datadir with the leveldb engine destroys it.
- Consensus changes can split the network. Prefer measuring and logging first, and include the reasoning in the commit.
