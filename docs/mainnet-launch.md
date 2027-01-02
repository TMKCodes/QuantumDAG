# Mainnet launch

**Launch: Friday 8 January 2027, 21:27:40 GMT+2 (19:27:40 UTC, `1799436460000` ms).**

This is the plan for the people who run the launch. Times are UTC, with GMT+2 in brackets.

## What makes it fair

- **No premine.** Every block of year one pays 10 coins, from the first one on, and genesis pays nobody
  (`TestMainnetHasNoPremine`).
- **Nobody can start early.** The time of the genesis is the launch. Nodes refuse every block on top of it until the
  clock is within the timestamp tolerance of the block's time, so mining opens **13.2 seconds before** 19:27:40.
- **Nobody can mine in secret beforehand.** The time rule alone does not stop this: whoever knows the genesis can
  mine blocks dated after the launch, keep them, and publish them when it opens. So the final genesis holds the hash
  of a Bitcoin block that does not exist until about twenty minutes before the launch. Until then nobody, including us, can mine on it.

The genesis in the repository now is a stand-in with the right time and an old Bitcoin hash. **It must be replaced
on launch day.** The gap between publishing the final genesis and the launch is the time someone could mine ahead, so we
keep it short, but long enough for miners to download the release.

### Starting difficulty

The first 2,640 blocks all have the genesis difficulty; only then does it adjust. At the right hashrate they take 4.4
minutes. With ten times more they come at 100 blocks a second, which can be more than nodes can process and merge.
With ten times less they take 44 minutes. They pay about 26,400 coins in all. After them, no block is more than four
times harder or easier than the average of the 2,640 blocks before it.

| Bits | Hashrate that gives 10 blocks a second |
|---|---|
| `0x1e7fffff` | 1.3 MH/s, about nine 12-thread desktop processors |
| `0x1e0ccccc` (chosen) | 13 MH/s |
| `0x1e0147ae` | 131 MH/s |
| `0x1d20c49b` | 1.3 GH/s |

Too hard is only slow, while too easy can be more than the nodes keep up with, so the choice is on the hard side. One
GPU at 1.5 MH/s alone takes about 37 minutes for the first 2,640 blocks. The same GPU could mine all of them in secret
in that time, which is why the final genesis has to be published late.

## Schedule

| When | What |
|---|---|
| By 2 January | Merge freeze for consensus code. The problem with pruning point lists is explained and fixed (below) |
| 2 January, 12:00 (14:00) | Testnet restarts with mainnet's launch settings, and runs until the 4th at least: the rehearsal, below |
| 7 January | Final decisions are made and in `params.go` |
| 8 January, 19:00 (21:00) | Final genesis, below |
| By 19:15 (21:15) | Final release is published, with its genesis hash in every channel |
| 19:27:26 (21:27:26) | First block can be found |
| 19:27:40 (21:27:40) | Launch |


## The final genesis

Announce this rule on 6 January and follow it exactly, so that anyone can check it:

> The genesis holds the hash of the first Bitcoin block whose own timestamp is 19:00:00 UTC on 8 January 2027 or later.

Blocks take ten minutes on average, and in about 1 of 20 cases more than half an hour. Wait for one more block on
top of it if there is time; a replaced block would make the rule point at another hash.

1. Take the hash as explorers show it, zeros first, from two explorers.
2. Make the genesis. The part after the hash is the message, "QuantumDAG is there for you, ...":

   ```sh
   HASH=<64 hex digits>
   MSG=$(printf '%s' 'QuantumDAG is there for you, decentralized open low entry crypto in the world, you are there for QuantumDAG.' | xxd -p | tr -d '\n')
   BITS=0x1e0ccccc   # the decided starting difficulty
   printf 'hex:%s%s\n1799436460000\n%s\n100000000\n\n' "$HASH" "$MSG" "$BITS" | go run ./tools/genesisminer -o genesis.txt
   ```

   Consensus does not check the proof of work of genesis. With these bits mining it takes about 20 seconds
   on a processor.
3. In `domain/dagconfig/genesis.go` replace everything from `var genesisTxOuts` up to `var devnetGenesisTxOuts` with
   `genesis.txt`.
4. Check it. The tests cover the hash, the merkle root, the launch time and the rewards:

   ```sh
   go test ./domain/dagconfig/... ./tools/genesisminer ./domain/consensus/processes/coinbasemanager
   ```

   Tests that build a DAG use a genesis of their own (`domain/dagconfig/dagtest`), so the new one does not affect them.
5. Raise the version, commit, push, and publish the release. Publishing it starts the release build. Its duration is not
   known yet: measure it with the candidate.
6. Start a node from the published files, not from your own build, and compare the genesis hash:
   `qdagctl GetBlockDagInfo` shows it as the only tip and the pruning point.
7. Announce the genesis hash, the Bitcoin block and `SHA512SUMS`. The release build uploads that
   list after checking every archive against it. Then it signs the list: check that `SHA512SUMS.sig` is there
   too ([release signing](release-signing.md)). Linux and Windows don't wait for macOS, which GitHub sometimes has no
   machine for. When its archive is ready, the build replaces and signs the list again, with macOS in it.

## Running nodes and miners

- **Start with an empty data directory. --reset-db* One from an older build or the candidate holds another genesis.
- **Nodes compare only the network's name** when they connect, and it is the same in the candidate and in old builds.
  Those cannot follow the final network, but they can take up connections. Ask everyone to stop them before the launch.
- **Set the clock.** A node whose clock is wrong by more than 13 seconds refuses good blocks, or makes bad ones.

## Rehearsal

Testnet is the rehearsal. It restarts on **2 January 2027 at 12:00 UTC (14:00)** with everything mainnet starts with: the
same rules and emission, no launch blocks, starting difficulty `0x1e0ccccc`, a seed node (`hoosat.fi:44413`), and a
genesis that holds a recent Bitcoin block hash and is dated at the start. `TestTestnetStartsLikeMainnet` checks this. Two
things differ: names, ports and addresses, and that a testnet node stops when it finds a wrong UTXO commitment.

Follow "Running nodes and miners" above, with `--testnet`. The new genesis is
`2712254611b78bd3c0c3e14b44a29099beca55ec2aa3be9c753ff4e9c82d1b86`. Every node needs the new version and an empty testnet
data directory. Nodes of the old testnet can still connect, but not follow, so stop them. Watch for:

- the first block about 13 seconds before the start, and none before
- every node on the same tip a minute after the miners stop
- nodes with default settings joining before, at and after the start
- the block rate returning to 10 a second after block 2,640
- a new node joining after the first pruning, about 2.7 hours in, which then syncs through a headers proof

A small one ran on one computer on 29 December 2026: two nodes, two processor miners, 45 seconds. The first block came
within the last 13 seconds before the start, the node with default settings joined, and both ended on the same tip.
It did not cover the last two points, GPUs, or connections over the internet.

## Afterwards

- **First hours:** watch the block rate, the share of red blocks, and that all seed nodes have the same tip.
- **After the first pruning** (about 97,682 blocks, 2.7 hours): sync a new node from nothing.
- **Within days:** release a version with `DisallowDirectBlocksOnTopOfGenesis` on, so that a new node cannot be fed a cheap chain from genesis.
