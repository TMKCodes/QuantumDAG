# QuantumDAG: a proof-of-work BlockDAG for the post-quantum era

**Whitepaper · describes QDAG 1.0.0 on `master` · living document**

> [!NOTE]
> This paper describes the code in this repository, not a plan. Each section names the
> source files that define what it describes. When a change to those files changes the
> behavior described here, the same pull request updates this paper. See
> [Keeping this paper current](#14-keeping-this-paper-current).

> [!WARNING]
> QuantumDAG is research software. Consensus rules, data formats and network parameters
> can change without notice, and have done so: the current rules are a chain restart
> from genesis (section 2). Don't use it to hold value you can't afford to lose.

> [!IMPORTANT]
> This is a technical paper. It is **not** a crypto-asset white paper under the EU's
> Markets in Crypto-Assets Regulation (MiCA), it has not been notified to or approved by
> any authority, and it is not an offer or an invitation to buy anything. See
> [Appendix C](#appendix-c-regulatory-considerations-eu-and-finland).

## Abstract

Most cryptocurrencies rely on elliptic-curve signatures (Schnorr and ECDSA over
secp256k1). Shor's algorithm, run on a large enough quantum computer, recovers the
private key behind any exposed elliptic-curve public key, so these signatures stop
protecting funds. Grover's algorithm also speeds up the brute-force search at the heart
of proof of work, though only quadratically.

QuantumDAG (QDAG) is a research network that studies what a proof-of-work currency needs
to stay secure after large-scale quantum computers exist, and tests the answers on a
running full node and a public testnet. Its full node, QDAG, combines:

- **ML-DSA** (FIPS 204) post-quantum signatures in the transaction script engine, at the
  levels ML-DSA-44, ML-DSA-65 and ML-DSA-87, valid from genesis, with pay-to-public-key-hash, pay-to-script-hash and multisig forms;
- **HoohashV2**, a floating-point matrix proof of work defined to give the same result on
  every platform;
- **DAGKnight** consensus over a BlockDAG at **10 blocks per second**: DAGKnight, the
  successor to GHOSTDAG, chooses every block's chain parent without assuming a delay
  bound, and colors blocks with the k-cluster rule it builds on from GHOSTDAG;
- classical and post-quantum signatures side by side, with no enforced migration: Schnorr
  and ECDSA as fast lanes, ML-DSA for safekeeping, and wallet tooling to **move** coins
  between them.

This paper describes the design as implemented, the reasons behind its choices, and the
questions it leaves open.

## Contents

1. [Motivation: the quantum threat](#1-motivation-the-quantum-threat)
2. [Status, lineage and scope](#2-status-lineage-and-scope)
3. [System overview](#3-system-overview)
4. [Ledger model](#4-ledger-model)
5. [Consensus: DAGKnight](#5-consensus-dagknight)
6. [Proof of work: HoohashV2](#6-proof-of-work-hoohashv2)
7. [Post-quantum signatures: ML-DSA](#7-post-quantum-signatures-ml-dsa)
8. [Migration from classical keys](#8-migration-from-classical-keys)
9. [Monetary policy](#9-monetary-policy)
10. [Synchronization, pruning and recovery](#10-synchronization-pruning-and-recovery)
11. [Node policy outside consensus](#11-node-policy-outside-consensus)
12. [Security analysis](#12-security-analysis)
13. [Open research questions](#13-open-research-questions)
14. [Keeping this paper current](#14-keeping-this-paper-current)
15. [References](#15-references)

Appendix A: [Network parameters](#appendix-a-network-parameters) ·
Appendix B: [Revision history](#appendix-b-revision-history) ·
Appendix C: [Regulatory considerations](#appendix-c-regulatory-considerations-eu-and-finland)

---

## 1. Motivation: the quantum threat

A cryptocurrency depends on two kinds of cryptography, and quantum computers affect them
differently.

**Signatures.** Coins are locked to public keys and spent with signatures. Schnorr and
ECDSA get their security from the discrete-logarithm problem on elliptic curves. Shor's
algorithm solves that problem in polynomial time, so an attacker with a large
fault-tolerant quantum computer can compute the private key for any public key they can
see, and then spend the coins it protects. That is a complete break, not a weakening.

A public key becomes visible in two ways:

- **In the output.** Pay-to-public-key outputs put the key on chain the moment the coins
  are received.
- **When spending.** Pay-to-public-key-hash outputs only show a hash of the key until the
  coins are spent. The key is then revealed in the spending transaction, and an attacker
  who can derive the private key before that transaction is confirmed can try to spend
  the same coins first. Any coins left on a reused address are exposed from then on.

**Proof of work and hashing.** Mining is a search for a nonce whose hash falls below a
target. Grover's algorithm finds such a nonce in roughly the square root of the classical
number of tries. That is a quadratic speedup, not a break: it changes who wins blocks,
not whether the system works, and it is limited by the cost and speed of real quantum
hardware. Hash-based commitments (addresses, Merkle roots, UTXO commitments) keep about
half their bit security against Grover, which for 256-bit hashes leaves 128 bits.

Moving a live network from classical to post-quantum signatures takes years: new
signature schemes, larger transactions, fee and capacity changes, wallet support, and
users actually moving their coins. QuantumDAG exists to do that work in advance, on a
real network, and to measure the costs.

## 2. Status, lineage and scope

**Lineage.** QDAG is a fork of the Hoosat Network node (HTND), which is a fork of Kaspa's
kaspad, which descends from btcd. Much of the code, its structure and its terms still
follow kaspad, and kaspad documentation usually applies.

**One rule set from genesis.** The current rules are a chain restart: no block mined
under the earlier rules is valid under these. The restart also renamed the network, so
network names (`quantumdag-mainnet`, `quantumdag-testnet`), address prefixes and the
mainnet and testnet genesis blocks, whose coinbases carry the network's name, all
differ from HTND's. There are no activation heights, hard-fork gates or per-version parameter tables: every
non-genesis block has block version 1 (genesis has version 0), and every rule in this
paper applies from the first block after genesis. The only genesis-specific rules are
that genesis is colored with the configured K (it has no parents to run DAGKnight over)
and that its coinbase payload is parsed with a shorter legacy layout that predates the
entropy field (section 9.4).

**Scope.** This paper covers the consensus rules, the cryptography, the monetary policy,
and the parts of node policy that affect users. It does not document every RPC command
or configuration flag; see `qdag --help`, [`infrastructure/config/`](../infrastructure/config/)
and the [README](../README.md).

*Source:* [`domain/consensus/utils/constants/`](../domain/consensus/utils/constants/),
[`domain/dagconfig/`](../domain/dagconfig/).

Anyone can run a separate network with the same software from a network definition
(`--network-file`): its own genesis, ledger, address prefix and emission, and mainnet's other
rules. The genesis commits to every field that is consensus, and the network name nodes compare in the
handshake holds part of the genesis hash, so networks with different rules do not connect. A genesis time in
the future is a launch time: no block on top of it is valid before, except that a block's time may be ahead
of the clock by the timestamp tolerance (13.2 seconds).

Mainnet launches the same way, at the time of its genesis: 2027-01-08 19:27:40 UTC. How the final
genesis is made is in [`mainnet-launch.md`](mainnet-launch.md). The network is launched from
Finland; the EU and Finnish rules that matter for that are in
[Appendix C](#appendix-c-regulatory-considerations-eu-and-finland).

*Source:* [`domain/dagconfig/network_definition.go`](../domain/dagconfig/network_definition.go).

## 3. System overview

QDAG is a single Go binary with these parts:

| Part | What it does | Code |
|---|---|---|
| Consensus | Validates blocks and transactions, runs DAGKnight, keeps the UTXO set, prunes old data | [`domain/consensus/`](../domain/consensus/) |
| Mining manager | Mempool and block templates | [`domain/miningmanager/`](../domain/miningmanager/) |
| P2P | gRPC streams between nodes: handshake, block and transaction relay, initial block download (IBD) | [`app/protocol/`](../app/protocol/) |
| RPC | gRPC API for wallets, miners and tools | [`app/rpc/`](../app/rpc/) |
| UTXO index | Optional address-to-UTXO index used by wallets | [`domain/utxoindex/`](../domain/utxoindex/) |
| Storage | Pebble key-value store (LevelDB optional) | [`infrastructure/db/`](../infrastructure/db/) |

The repository also ships a wallet with ML-DSA support (`qdagwallet`), a CPU miner
(`qdagminer`), an RPC client (`qdagctl`) and offline forensics tools.

Inside consensus, all writes for a block go through a staging area and are committed in
one database transaction, so a crash never leaves the state half-updated. Public calls
into consensus are serialized under a single lock. The few that skip it (block, header and
block status reads) read the database without going through the stores' caches: a cached
read fills the cache from the database on a miss, and racing a commit it could put the
record from before the commit back over the new one.

## 4. Ledger model

### 4.1 UTXO set and commitment

The ledger is a set of unspent transaction outputs (UTXOs), as in Bitcoin. Each output
holds an amount in **sompi** (1 coin = 10<sup>8</sup> sompi) and a versioned locking
script (`ScriptPublicKey`). A transaction spends existing outputs, proves it may do so by
satisfying their scripts, and creates new outputs.

Every block header commits to the UTXO set as seen by that block using a **MuHash**
multiset hash. MuHash lets the commitment be updated by adding and removing single
elements, and it lets a node joining the network check a downloaded UTXO set against a
header without replaying history (section 10).

A block's multiset is its selected parent's multiset with the block's accepted
transactions replayed onto it: each spent input is removed, and each created output is
added, stamped with the block's own DAA score. The replay looks nothing up, so the
result depends only on the block's past and not on where the node's virtual happens to
be. No accepted output can already be in the set. Only the selected parent's coinbase is
accepted, and its payload carries the block's blue score, which rises along the selected
chain, and the coinbase entropy (section 9.4), so no two accepted coinbases are
identical.

*Source:* [`domain/consensus/utils/utxo/`](../domain/consensus/utils/utxo/),
[`domain/consensus/utils/multiset/`](../domain/consensus/utils/multiset/),
[`domain/consensus/utils/muhash/`](../domain/consensus/utils/muhash/).

### 4.2 Mass

Block capacity is measured in **mass** (grams) rather than bytes, so that expensive
operations cost more than their size alone suggests:

```
mass(tx) = serialized size × 1
         + Σ output script-public-key bytes (incl. 2-byte version) × 10
         + Σ input signature operations × 1000
```

A block may hold at most 700,000 grams. Coinbase transactions have mass 0. Section 7.4
shows what this means for post-quantum signatures, which are much larger than classical
ones.

*Source:* [`util/txmass/`](../util/txmass/), [`domain/dagconfig/consensus_defaults.go`](../domain/dagconfig/consensus_defaults.go),
[`domain/dagconfig/params.go`](../domain/dagconfig/params.go).

### 4.3 Addresses

Addresses are bech32 strings with a network prefix (`quantumdag:` on mainnet,
`quantumdagtest:` on testnet) and a version byte that selects the locking script:

| Version | Type | Public key visible on chain |
|---|---|---|
| `0x00` | Schnorr pay-to-public-key | From the moment coins arrive |
| `0x01` | ECDSA pay-to-public-key | From the moment coins arrive |
| `0x02` | Schnorr pay-to-public-key-hash | When the coins are spent |
| `0x03` | ECDSA pay-to-public-key-hash | When the coins are spent |
| `0x04` | **ML-DSA-44 pay-to-public-key-hash** | When the coins are spent (post-quantum) |
| `0x05` | **ML-DSA-65 pay-to-public-key-hash** | When the coins are spent (post-quantum) |
| `0x06` | **ML-DSA-87 pay-to-public-key-hash** | When the coins are spent (post-quantum) |
| `0x08` | Pay-to-script-hash | When the coins are spent |
| `0x09` | Bare multisig (the whole script, keys included, is the output) | From the moment coins arrive |

Public-key hashes and script hashes are 32-byte BLAKE2b digests.

*Source:* [`util/address.go`](../util/address.go).

## 5. Consensus: DAGKnight

### 5.1 Why a BlockDAG

At 10 blocks per second, many blocks are mined before the previous ones have reached
every miner. A blockchain would discard all but one of these parallel blocks as orphans,
wasting their work and lowering security. In a BlockDAG each block references every tip
its miner knows about (up to 16 parents), so parallel blocks are kept. Consensus then has
two jobs: order all blocks, and decide which conflicting transactions win.

### 5.2 Blue and red blocks

DAGKnight builds on GHOSTDAG (from the PHANTOM paper), which colors blocks **blue** or
**red**: no blue block may have more than k blue blocks in its anticone (the blocks that
neither precede nor follow it). Blocks withheld by an attacker tend to be red.

For each block QDAG computes:

- its **selected parent**, the parent DAGKnight chooses (section 5.3);
- its **merge set**, the blocks in its past that are not in its selected parent's past,
  split into blues and reds;
- its **DAA score**, the number of blocks in its past (section 6.3), which measures every
  depth: finality, merge depth and pruning (section 5.5);
- its **blue score** and **blue work**, the number of blue blocks and the total
  proof of work of blue blocks in its past. They decide no chain, no depth and no
  difficulty. Blue work is only the measure for forks too deep for DAGKnight to rank
  (section 5.3).

The chain of selected parents from the virtual tip back to genesis is the **selected
chain**. Following it, and taking each chain block's merge set in order, gives a total
order of all blocks. Transactions are accepted in that order, and the first of two
conflicting transactions wins.

### 5.3 Chain parents from DAGKnight

Classic GHOSTDAG takes the parent with the most blue work as the selected parent. That is
a heaviest-chain rule whose security rests on K matching the real network delay.
DAGKnight (Sutton and Sompolinsky, 2022), the successor to GHOSTDAG, chooses between
conflicting chains without assuming a delay bound. For each competing set of tips it finds the smallest k at which
a k-colouring of that set's past wins an "upper majority" vote against the rest of the
DAG (its **rank**), and the set with the lowest rank wins.

QDAG uses DAGKnight for every choice of chain:

1. A block's selected parent is DAGKnight's choice among its parents. The parents are
   the tips of the block's past. DAGKnight compares them over the blocks above their
   latest common chain ancestor *g* and below the parents, the conflict window.
2. If the conflict window holds more than 100 blocks (about ten seconds of blocks),
   DAGKnight does not rank it. Ranking a truncated window would compare equal-sized
   slices of the competing sides, and ranking a larger one costs about the cube of its
   size (190 ms at 100 blocks, 1.4 s at 200), which any block could impose on every node
   by naming deeply conflicting parents. The parent with the most blue work is chosen
   instead. This is the only place blue work decides a chain parent.
3. Virtual's selected parent is chosen the same way among the candidate tips that are
   UTXO-valid. Virtual's other parents are trimmed so that DAGKnight over virtual's
   parents still chooses it.
4. The rank that decided a block's chain parent is stored with its GHOSTDAG data (the
   `DynamicK` field). It is 0 when the parents do not conflict, and 255 when the
   conflict was too deep to rank. DAGKnight's k-colouring reads it back.

Each block is colored with its own rank as k: a merge-set block is blue if fewer than
k + 1 merge-set blocks are blue so far, at most k blues lie in its anticone, and no blue
in its anticone already has k or more. Only when the rank saturated (255) is the
configured K (40) used instead. The blue set a block inherits
along its selected chain was colored with its ancestors' ranks, so the result is not a
k-cluster for any single k. On an honest network ranks are small, so many merged blocks
are red. They are still ordered and counted in the DAA score, but their rewards go to the
miner who merges them (section 9.1). The DAGKnight paper defines no stored per-block
coloring; its k-colouring recolors a whole past with one k, which QDAG does only inside
the rank window. Each merge set is ordered
in DAGKnight's hash-based topological order: every block after its ancestors, smallest
hash first among the blocks that are ready.

DAGKnight counts blocks, not work. The difficulty adjustment keeps blocks comparable,
which is the condition the paper relies on (its section 5.2).

This is as far as DAGKnight goes on top of GHOSTDAG. Four things still rest on GHOSTDAG:
forks deeper than the rank window and the comparison of pruning proofs use blue work, and
the merge-depth rule for red blocks (section 5.5) and the split of mining rewards (section
9.1) use the coloring. The DAGKnight paper has no practical rule for any of them: it ranks
the whole DAG at a cost a node cannot bear, and defines no pruning proofs, no merge-depth
rule and no rewards. Replacing them would
mean inventing new consensus rules. The project considers the present state satisfactory
for the mainnet launch, with the limits in section 12.3. The deviations from the paper,
and what going further would take, are listed in
[`dagknight-faithfulness.md`](../domain/consensus/processes/ghostdagmanager/dagknight-faithfulness.md).

*Source:* [`domain/consensus/processes/ghostdagmanager/ghostdag.go`](../domain/consensus/processes/ghostdagmanager/ghostdag.go),
[`dagknight.go`](../domain/consensus/processes/ghostdagmanager/dagknight.go),
[`compare.go`](../domain/consensus/processes/ghostdagmanager/compare.go),
[`mergeset.go`](../domain/consensus/processes/ghostdagmanager/mergeset.go).

### 5.4 Tip selection

The node keeps a **virtual block** whose parents are the current tips. The virtual
block's selected chain is the node's view of consensus. When new blocks arrive, the node
orders the candidate tips in **DAGKnight order**: the next tip is DAGKnight's choice
among the remaining ones, for up to 24 picks. With more than 24 tips the choice is a
tournament: the tips are split into groups of at most 24 by the leading digits of their
hash, DAGKnight chooses in each group, and the winners compete the same way. A new tip
changes only the groups it falls in; the node remembers the choice in the others. The tips
left after 24 picks follow in hash order. The node verifies the first
usable tip in that order, meaning UTXO-valid or pending and not violating finality. A tip
that resolves to disqualified drops out, and its parents can take its place.

Virtual's selected parent is DAGKnight's choice among the tips that are not
disqualified, pending ones included. A pending block is part of the DAG and DAGKnight
counts it; it just has not been UTXO-verified yet. If that choice is still pending, the
node descends to its parents until it reaches a UTXO-valid block. This is the same
choice DAGKnight makes when it colors virtual, so the chain the node reports and the
chain it validates are the same. When a block arrives with an update of virtual, the node
verifies DAGKnight's choice among the tips whenever it is still pending, whether that is
the new block or a tip that arrived without an update of virtual, and again after each
verification that disqualifies the choice, until the choice is UTXO-valid or violates
finality. That valid choice becomes virtual's selected parent.

The order is a total order, not a series of pairwise comparisons. Pairwise DAGKnight
choices are not transitive, so a resolve that moved to any tip that beats the current
selected parent could cycle forever. Adding a block can also change which of two other
blocks DAGKnight prefers, because the new block counts as a vote.

A block's merge set is measured from the parent DAGKnight selects, and it must stay
within the merge-set limit. The template builder picks parents that keep it there. An
arbitrary subset of the tips may not.

*Source:* [`domain/consensus/processes/consensusstatemanager/resolve.go`](../domain/consensus/processes/consensusstatemanager/resolve.go),
[`pick_virtual_parents.go`](../domain/consensus/processes/consensusstatemanager/pick_virtual_parents.go),
[`add_block_to_virtual.go`](../domain/consensus/processes/consensusstatemanager/add_block_to_virtual.go).

### 5.5 Finality, merge depth and pruning

A BlockDAG node cannot keep or re-examine all history forever. Three depths, all
measured in blocks, bound what the node will reconsider. A block's depth below another
is the difference of their DAA scores, the block counts of their pasts (section 6.3).
DAA score counts every block, so an attacker's private linear chain gains no more depth
per block than the honest network's parallel blocks do; blue score, used before, counts
only the blocks the rank-based coloring makes blue.

| Depth | Value | About | Meaning |
|---|---|---|---|
| Merge depth | 7,200 | 12 min | A block may not merge a red block from outside the future of its merge-depth root (this far below it) unless a blue block in its merge set already has that root in its past ("kosherizes" it). |
| Finality depth | 36,000 | 1 h | The selected chain does not reorganize below the finality point. |
| Pruning depth | 97,682 | 2.7 h | Block bodies and UTXO diffs below the pruning point may be deleted. |

The merge-depth rule applies to every block from genesis. Virtual's parents are picked
to satisfy it: a tip that would break it is left out, and the smaller set is checked
again, since leaving a tip out can change the coloring. A block a miner builds on
virtual therefore never breaks the rule.

The pruning depth follows the formula inherited from kaspad:

```
pruning depth = 2 × finality depth × multiplier + 4 × merge-set limit × K + 2K + 2
              = 2 × 36,000 × 1 + 4 × 160 × 40 + 2 × 40 + 2 = 97,682
```

A block's merge set may hold at most 160 blocks. Blocks may name at most 16 parents.

*Source:* [`domain/dagconfig/params.go`](../domain/dagconfig/params.go),
[`merge_depth_manager.go`](../domain/consensus/processes/mergedepthmanager/merge_depth_manager.go),
[`pick_virtual_parents.go`](../domain/consensus/processes/consensusstatemanager/pick_virtual_parents.go).

### 5.6 Header validation

Besides proof of work (section 6), every header is checked in context: its timestamp
against the median time of its past, its blue score, blue work and DAA score against the
values the node computes itself, its pruning point, its parent count and parent
consistency (no parent may be in another parent's past), and its merge-set size. All of
these apply from genesis. The headers-proof sync trigger (section 12.3) relies on the
blue-work check: it compares the blue work a peer's header claims. The pruning point a header
must name follows from the block's own selected chain, also when that chain does not hold the
pruning point of the node that checks it.

A header whose timestamp is too far ahead of the node's own clock is also refused. Genesis is exempt, so a
network may have a launch time in the future (section 2).

*Source:* [`domain/consensus/processes/blockvalidator/`](../domain/consensus/processes/blockvalidator/).

## 6. Proof of work: HoohashV2

### 6.1 Algorithm

HoohashV2 is the only proof of work, for every block. For a block header:

1. **Pre-PoW hash.** Hash the header with its timestamp and nonce set to zero.
2. **Matrix.** Seed a xoshiro generator with the pre-PoW hash and build a 64×64 matrix of
   floating-point numbers in [0, 10<sup>6</sup>]. The matrix depends on the header, so a
   miner builds it once per template.
3. **First hash.** BLAKE3 over `pre-PoW hash ‖ timestamp ‖ 32 zero bytes ‖ nonce`.
4. **Matrix pass.** Split the 32-byte first hash into 64 four-bit values and multiply
   them through the matrix in 64-bit floating point. Depending on a running value,
   each step either adds a plain scaled product or feeds the product, plus the low byte
   of the nonce, through a non-linear function built from sine, cosine, exponential,
   square root and division.
5. **Fold.** Fold all 64 bits of every pair of products into one byte, XOR the 32 bytes
   with the first hash, and hash the result with BLAKE3.
6. **Check.** Read the final hash as a little-endian 256-bit number. The block is valid
   if that number is at most the target encoded in the header's `Bits`.

Blocks also carry the resulting proof-of-work hash, and validators reject a block whose
stated hash differs from the one they compute.

### 6.2 Determinism across platforms

A floating-point proof of work is only usable if every node computes exactly the same
bits. HoohashV2 makes sure of this in three ways:

- **No library transcendentals.** `sin`, `cos` and `exp` from standard math libraries
  differ by about one unit in the last place between Go on amd64 and arm64, glibc, MSVC
  and CUDA. HoohashV2 uses fixed Taylor polynomials after an exact range reduction,
  built only from operations IEEE 754 rounds exactly.
- **No fused multiply-add.** Go allows the compiler to fuse `x*y + z` into one FMA
  instruction, which skips a rounding step and changes the result. Every product that
  feeds an addition is wrapped in an explicit `float64()` conversion, which forces the
  rounding. A test (`TestHoohashV2NoFMA`) checks the compiled code.
- **Reference vectors.** The test vectors come from the C reference implementation.

HoohashV2 also fixes a weakness of its predecessor, HoohashV1.1.0, which used only the
low byte of each product. A miner could approximate the FP64 arithmetic with cheaper
low-precision fixed-point arithmetic and still find valid hashes. HoohashV2 folds all
64 bits of each product into the hash, so any single-bit difference changes the result.

*Source:* [`domain/consensus/utils/pow/`](../domain/consensus/utils/pow/).

### 6.3 Difficulty adjustment

Difficulty is recalculated for every block from a window of the 2,640 blocks in its past
(about 4.4 minutes at the target rate) with the highest DAA score, ties to the larger
hash:

```
new target = average target of the window × (actual time span / (target block time × window size))
```

The actual time span is clamped to between a quarter and four times the expected span. The
upper limit keeps one long gap (an outage, clock skew) from pushing the target to its
maximum in a single step. The lower one keeps a miner who fills a window with timestamps
milliseconds apart from making the next block thousands of times harder: no block is more
than four times harder than the average of its window, up to rounding, so difficulty beyond
that has to be paid for with work. The
target never exceeds the network's maximum (2<sup>255</sup> − 1). Until the window is
full, blocks use the genesis difficulty.

Each block's **DAA score** is the number of blocks in its past: its selected parent's
DAA score plus its whole merge set, blue and red. It grows strictly along every edge of
the DAG and depends on no coloring. The DAGKnight paper names block count as the proxy
for absolute time (its section 5.2), and DAA scores drive time-based rules such as
coinbase maturity and the emission schedule, as well as every depth (section 5.5).

Ranking the window by DAA score keeps withheld blocks out of it. A block mined in private
and released minutes later saw little of the DAG, so its DAA score is low and it does not
enter the windows of the blocks that merge it. If it did, its old timestamp would stretch
the window's time span and lower the difficulty. It still counts in their DAA scores,
because it is in their past. (kaspad excluded such blocks from the DAA score instead, and
ranked the window by blue work. Blue work stopped being monotone across DAG edges once
DAGKnight chose chain parents by rank.) The network hashrate estimate sums the work of
the window's blocks over its time span.

*Source:* [`domain/consensus/processes/difficultymanager/`](../domain/consensus/processes/difficultymanager/).

### 6.4 Block levels

A block's **level** is derived from how far its proof-of-work value falls below the
maximum: 242 minus the bit length of the value, and at least 0. Each level holds about half
of the blocks of the level below it, and the pruning proof (section 10) uses the higher ones
to prove accumulated work with a small number of headers. 242 is the bit length of the
target custom networks start at, so blocks there spread over the levels from the start.
A header commits to its parents on every level, so this number is a consensus rule.

## 7. Post-quantum signatures: ML-DSA

### 7.1 Choice of scheme

ML-DSA (Module-Lattice Digital Signature Algorithm) is standardized by NIST as FIPS 204.
Its security rests on lattice problems (Module-LWE and Module-SIS) for which no efficient
quantum algorithm is known. QDAG verifies all three of its parameter sets. ML-DSA-44 is
the smallest. ML-DSA-65 and ML-DSA-87 keep a larger margin against better attacks on
lattices, and cost more space for it. The wallet's commands create ML-DSA-87 addresses
unless the user names another type (section 7.5).

| | Schnorr (secp256k1) | ML-DSA-44 | ML-DSA-65 | ML-DSA-87 |
|---|---|---|---|---|
| NIST security category | – | 2 | 3 | 5 |
| Public key | 32 bytes | 1,312 bytes | 1,952 bytes | 2,592 bytes |
| Signature (+ 1-byte sighash type) | 64 (+1) bytes | 2,420 (+1) bytes | 3,309 (+1) bytes | 4,627 (+1) bytes |
| Verification on a desktop amd64 | | about 50 µs | about 90 µs | about 140 µs |
| Secure against Shor's algorithm | No | Yes (as far as known) | Yes (as far as known) | Yes (as far as known) |

QDAG implements FIPS 204 with Cloudflare's CIRCL library. Nodes that disagree about one
signature split the chain, so another CIRCL version is a consensus change, and a test pins
the version in use. Every level is tested against the Wycheproof verification vectors, the
accumulated vectors of CCTV, and Go's standard `crypto/mldsa`, which a nightly fuzz job also
compares it with. CIRCL has separate assembly for amd64 and arm64, so the tests run on every
platform that gets a release, and without the assembly. Passing them is not a FIPS
validation or a NIST certification, and QDAG has neither.

*Source:* [`domain/consensus/utils/mldsa/mldsa.go`](../domain/consensus/utils/mldsa/mldsa.go).

### 7.2 In the script engine

The script engine adds one opcode for each level: `OP_CHECKSIGMLDSA44` (`0xa6`),
`OP_CHECKSIGMLDSA65` (`0xa7`) and `OP_CHECKSIGMLDSA87` (`0xb2`). Each pops a public key and
a signature, checks that they have the exact sizes of its level, computes the signature
hash and verifies it with an empty ML-DSA context string. It counts as one signature
operation.

The signature hash is computed by a domain-separated hasher of the level's own
(`TransactionSigningHashMLDSA44`, `…65`, `…87`), so a signature made for one scheme can
never be replayed as a signature for another.

The script element limit is 520 bytes, as in Bitcoin. Exactly six sizes are exempt: the
public key of each level, and its signature with the sighash type. Every other size keeps
the limit.

An output script can have 10,000 bytes. A signature script can have 80,000, which is room
for the largest multisig spend of the largest level (section 7.3). Output scripts stay in
the UTXO set until they are spent, so their limit is the smaller one. A signature script
is paid for by its mass like all other bytes.

The opcodes are active from genesis.

*Source:* [`domain/consensus/utils/txscript/opcode.go`](../domain/consensus/utils/txscript/opcode.go),
[`domain/consensus/utils/txscript/engine.go`](../domain/consensus/utils/txscript/engine.go),
[`docs/script-engine.md`](script-engine.md).

### 7.3 Script forms

**Pay-to-public-key-hash** (address versions `0x04`, `0x05` and `0x06`):

```
ScriptPublicKey:  OP_DUP OP_BLAKE2B <32-byte key hash> OP_EQUALVERIFY OP_CHECKSIGMLDSA<level>
SignatureScript:  <signature‖sighash type> <public key>
```

The output is the same size as any other P2PKH output; only the spend is large: a
signature script of 3,739 bytes at ML-DSA-44, 5,268 at ML-DSA-65 and 7,226 at ML-DSA-87.
Because the output holds only a hash, the public key is not visible until the coins are
spent.

**Pay-to-script-hash** wraps the same P2PKH script as a redeem script, as the wallet does
for its Schnorr and ECDSA single-signature P2SH addresses.

**Multisig** needs no opcode of its own. The redeem script checks each key in turn with
`OP_IF … OP_CHECKSIGMLDSA<level> … OP_ENDIF`, sums the results and compares the sum with
the threshold *m*. Signers supply a signature and their public key; non-signers supply
`OP_0`, so only signers' keys appear on chain. All keys of one multisig are of the same
level.

The redeem script is a script element, so it has at most 520 bytes, which is room for 11
key hashes. All of them can sign: any *m*-of-*n* up to 11-of-11 works at every level. Each
signer adds 3,740, 5,269 or 7,227 bytes:

| Signature script | ML-DSA-44 | ML-DSA-65 | ML-DSA-87 |
|---|---|---|---|
| 11-of-11 | 41,628 bytes | 58,447 bytes | 79,985 bytes |

The last one is the mempool's limit for a standard signature script. A transaction that
spends one such coin weighs about 91,000 grams, within the standard mass of 100,000.
Transactions above half of the standard mass fall under the compound rate limit (section
11).

*Source:* [`domain/consensus/utils/txscript/mldsa_multisig.go`](../domain/consensus/utils/txscript/mldsa_multisig.go),
[`domain/miningmanager/mempool/check_transaction_standard.go`](../domain/miningmanager/mempool/check_transaction_standard.go).

### 7.4 Cost

With the mass formula of section 4.2, one P2PKH input weighs:

| | Schnorr | ML-DSA-44 | ML-DSA-65 | ML-DSA-87 |
|---|---|---|---|---|
| Mass, about | 1,100 grams | 4,800 grams | 6,300 grams | 8,300 grams |
| Compared with Schnorr | 1 | 4.3 | 5.7 | 7.5 |
| Inputs in a 700,000-gram block, about | 620 | 140 | 110 | 80 |
| Inputs in one relayed payment with change | 88 (pay-to-public-key) | 20 | 15 | 11 |

The last row follows from the largest transaction that nodes accept and relay, 100,000 grams.
This is node policy, not a consensus rule. ECDSA has the same limit as Schnorr. A miner with
many small rewards has to consolidate them before a larger payment.

Mass per byte, per script byte and per signature operation are the same for every scheme;
ML-DSA pays more only because it is larger. Whether this is the right price is an open
question (section 13).

### 7.5 Key derivation in the wallet

`qdagwallet` derives ML-DSA keys from the same BIP39 mnemonic as its classical keys,
but **never through secp256k1**. Deriving an ML-DSA seed from a BIP32 private key would
be simpler, but anyone who can break secp256k1 on a published public key (an extended
public key, or any pay-to-public-key address) could recover that private key and with it
the ML-DSA key. Instead the ML-DSA-44 seed for derivation path `m/<keychain>/<index>` is

```
BLAKE2b-256( key = BIP39 seed,
             data = "QuantumDAGMLDSA44KeySeed" ‖ 0x00 ‖ derivation path )
```

(with `"QuantumDAGMLDSA44MultiSigKeySeed"` for multisig cosigner keys). The other levels
have `65` or `87` in place of `44`, so the keys of one level say nothing about those of
another. The BIP39 seed is a PBKDF2 output of the mnemonic and is not recoverable from any
public key, so the derivation is hash-only from end to end.

The `new-address`, `show-addresses` and `sweep` commands use ML-DSA-87 by default. A Schnorr or
ECDSA address has to be asked for with `--address-type` or `--include-all`, and a wallet without
ML-DSA-87 keys gets an error instead of a weaker address.

A send that spends ML-DSA coins pays its change to the highest level among them, and a
compound leaves out coins that its destination would protect less, unless the user names
their addresses.

The wallet verifies every ML-DSA signature it makes before it uses it. A fault in the
signer's memory or processor can make a wrong signature that leaks the key if it is
published, and the wallet discards it with an error.

*Source:* [`cmd/qdagwallet/libqdagwallet/mldsa.go`](../cmd/qdagwallet/libqdagwallet/mldsa.go),
[`cmd/qdagwallet/libqdagwallet/sign.go`](../cmd/qdagwallet/libqdagwallet/sign.go),
[`cmd/qdagwallet/address_type_flag.go`](../cmd/qdagwallet/address_type_flag.go),
[`cmd/qdagwallet/daemon/server/create_unsigned_transaction.go`](../cmd/qdagwallet/daemon/server/create_unsigned_transaction.go).

## 8. Migration from classical keys

QuantumDAG does not force coins off classical keys. Schnorr and ECDSA remain valid, and
ML-DSA is added alongside them, not in place of them. The two serve different
purposes:

- **Schnorr and ECDSA are insecure fast lanes.** Their small keys and signatures keep
  transaction mass low (about 1,100 grams per Schnorr input, section 7.4), so a block
  carries many more of these transactions. They offer no protection against a quantum
  attacker.
- **ML-DSA is for secure safekeeping.** An input weighs about 4,800 to 8,300 grams, but the
  coins behind it stay secure as far as lattice assumptions hold.

Each input of a transaction is checked by its own script, so one transaction can spend
coins locked by any mix of the schemes and pay to any of them. Coins move between
the fast lanes and safekeeping whenever their owner chooses. Because of this, the chain
can carry both kinds of key indefinitely and needs no deadline by which Schnorr and
ECDSA coins must migrate. An owner who wants a coin protected moves it to an ML-DSA
address before a quantum attacker exists.

`qdagwallet protect` does this for one wallet. It moves every Schnorr and ECDSA coin of
the wallet to one ML-DSA-44 address of the same wallet, and leaves coins on ML-DSA addresses of any
level where they are. Because a mistake here would send
coins somewhere their owner cannot reach, it is deliberately strict:

- It proves the target address belongs to the wallet's mnemonic, by signing and verifying
  a local test message, before it signs anything.
- It checks that the keys file and the wallet daemon belong to the same wallet.
- It signs only plain payments to the target address: no extra outputs, no lock time,
  no inputs outside the planned set, and a fee no higher than the daemon's own fee for
  that transaction.
- It compounds many small coins in rounds, respecting the mempool's compound-transaction
  rate limit (section 11).

Migration on a live network raises questions this tool does not answer: what to do with
coins whose public keys are already exposed, and with coins whose owners never move
them. These are listed in section 13.

*Source:* [`cmd/qdagwallet/protect.go`](../cmd/qdagwallet/protect.go).

## 9. Monetary policy

### 9.1 Who is paid

A block does not pay itself. The coinbase of the block that merges it pays its reward: its
own subsidy plus the fees of its accepted transactions. Who receives it depends on the
color the merging block gives it (section 5.2), as in kaspad:

- **Blue:** the block's own miner, in a separate output for each block, in hash order.
- **Red:** the miner of the **merging** block. The rewards of all red blocks in the merge
  set are added up in one last output.

Every node builds the same coinbase from the merge set. The color changes who is paid, not
how much is issued. A miner whose block ends up red gets nothing for it (section 12.3).

Newly mined coins can be spent after **200 blocks** (coinbase maturity, about 20 seconds).

*Source:* [`domain/consensus/processes/coinbasemanager/coinbasemanager.go`](../domain/consensus/processes/coinbasemanager/coinbasemanager.go).

### 9.2 Emission schedule

The subsidy depends only on a block's DAA score:

- **Genesis** has a subsidy of 1 coin, and genesis has no outputs.
- **Every other block:** from the first one after genesis, emission follows a table of coins
  per **second**, paid at one tenth per block at 10 blocks per second. The table starts at
  100 coins per second and divides by 1.5 every two years:

  ```
  emission per second in year y = 100 / 1.5^(y/2) coins
  ```

  A "year" is counted in DAA score: 315,576,000 units (365.25 days at the target rate).
  The table is precomputed with integer arithmetic so every platform pays exactly the
  same amount. Integer rounding makes the per-block subsidy zero from year 104 on.

| Year | Per second | Per block | Total emitted by year end |
|---|---|---|---|
| 1 | 100.00 | 10.000 | 3.16 billion |
| 2 | 81.65 | 8.165 | 5.73 billion |
| 3 | 66.67 | 6.667 | 7.84 billion |
| 5 | 44.44 | 4.444 | 10.96 billion |
| 10 | 16.13 | 1.613 | 14.93 billion |
| 20 | 2.12 | 0.212 | 16.90 billion |
| 30 | 0.28 | 0.028 | 17.16 billion |
| 104 on | < 0.0000001 | 0 | 17.20 billion |

The schedule emits about **17.2 billion coins** in total. There is no premine and no launch
phase with a higher reward: the first mined block pays the same 10 coins as every other block
of year one. Testnet does the same. (Devnet and simnet still have the launch phase mainnet had
before: 360 blocks of 278,400 coins.) The table assumes the network keeps its target rate of 10 blocks
per second; the actual emission per second tracks the actual block rate.

There is no separate hard-coded supply cap: the supply is whatever the schedule emits.
(`MaxSompi`, 17.1 billion coins, bounds the amount of a single transaction, not the
total supply.) There is no developer fee.

A network that is not built in (section 2) has its own schedule: a reward per block that falls by a fixed share
each year, in integer arithmetic, after an optional number of launch blocks.

*Source:* [`coinbasemanager.go`](../domain/consensus/processes/coinbasemanager/coinbasemanager.go),
[`domain/dagconfig/consensus_defaults.go`](../domain/dagconfig/consensus_defaults.go).

### 9.3 Fees

Transaction fees are the difference between input and output amounts and go to the miner
of the block that contains the transaction (section 9.1). Nodes relay transactions paying
at least 1,000 sompi per 1,000 grams of mass; this is node policy, not consensus.

### 9.4 Coinbase entropy

Two blocks mined on the same tips by the same miner would otherwise produce identical
coinbase transactions, with identical transaction IDs. Each coinbase payload therefore
carries an 8-byte entropy field derived from the block's full merge set, its DAA score
and its timestamp. Genesis coinbases predate this field and are parsed with the shorter
legacy layout.

*Source:* [`domain/consensus/processes/coinbasemanager/payload.go`](../domain/consensus/processes/coinbasemanager/payload.go).

## 10. Synchronization, pruning and recovery

**Initial block download.** A new node does not replay history from genesis. It
downloads a **pruning proof** (a compact set of headers that proves the accumulated proof
of work behind the current pruning point, built from high-level blocks; section 6.4), the
pruning point's UTXO set, and the blocks above it. It checks the UTXO set against the
MuHash commitment in the pruning point's header before using it. Pruning-point checks
during IBD apply from genesis. The peer also sends its whole list of past pruning points,
which must start at genesis and rise in DAA score up to the pruning point it names; the
headers above that pruning point must commit to it, and the pruning point its own header
commits to must be in the list. The list has every pruning point: a node that catches up over
several finality intervals moves its own one interval at a time. If the chain is still too short
for a header to commit to the peer's pruning point, which happens when that has just moved, the
node stops before it downloads the UTXO set and tries again later. At startup a node checks that
its own stored list starts at genesis and rises in DAA score.
Every header of the proof must meet the target of its own difficulty bits, and a proof that
shares no block with the node's DAG is accepted only if one of its levels holds 2*m* blue
blocks. A node builds its proofs a merge-set limit deeper than that, because the blue blocks
parallel to a proof's first block are not part of the proof. Every level must also hold the
block at depth *m* of the level above it. The levels thus reach back into each other, up to
those that start at genesis, and a proof shares blocks with the DAG of a node that was
offline for longer than the pruning depth, which can then compare the two and catch up.
No checkpoint is pinned in the binary: genesis is the anchor. The new state is built in a separate staging consensus and
swapped in atomically when complete, so an interrupted download does not corrupt the
node's existing state.

**A new network.** Until the pruning point first leaves genesis there is no pruning proof to
give, so a new node syncs the whole chain from genesis. Such a node cannot tell a young
network from a cheap chain that somebody made on top of genesis; it leaves that chain through
a pruning proof once it meets one that is heavier and at least a pruning depth longer. A
release made after the network is well past its first pruning can close this by turning on
`DisallowDirectBlocksOnTopOfGenesis`. The node that mines the first blocks needs
`--allow-submit-block-when-not-synced`, since a node that holds only genesis does not
consider itself synced.

**Relay.** A node announces a block by its hash, and a peer that misses the block requests it.
The peer sends the request as soon as the announcement arrives, also while it still waits for
or validates earlier blocks, and processes the blocks in the order they were announced. Up to
32 blocks per peer can be under way at a time, so the round trip delays each block, by about
1.5 round trips, but does not limit how many blocks per second get through.

**Catching up.** A node that is nearly synced (virtual's selected parent is younger than one
DAA window) also downloads missing blocks this way when relay falls behind, headers first.
It inserts the blocks without updating virtual and resolves virtual once per batch of 495
blocks. The node gives out no block templates while it catches up, so mining does not need
virtual sooner; a mined block submitted meanwhile, which the node takes only with
`--allow-submit-block-when-not-synced`, makes it resolve virtual first. A node far behind
resolves virtual once, after the last block. A nearly synced node leaves a peer whose download
makes no progress for 10 minutes; one that keeps delivering has 8 hours, as for a node far
behind. A node can be nearly synced only by blocks it mined apart from the network, and then
has as much to download as any other.

**Pruning.** Once a block is deeper than the pruning depth (section 5.5), its body and UTXO
diffs can be deleted, which keeps disk use bounded at 10 blocks per second.
Deletion runs in batches, in the order of DAA score, so a block never goes before its
parents and a node that stops partway can finish the rest after a restart.

Each transaction is stored once, in the body of the block that carries it. For every chain
block the node also stores acceptance data: which transactions of each merged block it
accepted, their fees and the coins they spent. That refers to the merged blocks' bodies
instead of repeating their transactions, which matters most for ML-DSA spends of
3.7 to 7.2 KB per input.

**UTXO commitment mismatch.** A block whose UTXO set, as this node computes it, does not
hash to the commitment in its header is either wrong or proof that this node's UTXO history
differs from its miner's. A node that disqualifies it keeps running on its own view: it
disqualifies every block built on it, builds templates and relays on the diverged state, and
restarts IBD against peers that disagree. With `--utxo-commitment-mismatch=halt` the node
stops instead. It logs the full report, every element its replay removed from and added
to the selected parent's multiset, the commitment the other DAA-stamp rule would give,
where virtual was, and a backtrace. It commits nothing for the block, so after a restart,
or an upgrade carrying a fix, the block is verified again. Other UTXO failures, such as a
bad coinbase or a missing input, still disqualify the block. The price of halting is that
anyone who mines one block with valid proof of work and a wrong commitment stops every node
that receives it. Mainnet therefore disqualifies by default, and the test networks halt.

**Protocol.** Nodes talk over gRPC streams. The current P2P protocol version is 11, and
a node accepts only that version.

*Source:* [`app/protocol/`](../app/protocol/), [`domain/consensus/processes/pruningproofmanager/`](../domain/consensus/processes/pruningproofmanager/),
[`domain/consensus/processes/pruningmanager/`](../domain/consensus/processes/pruningmanager/),
[`domain/consensus/processes/consensusstatemanager/resolve_block_status.go`](../domain/consensus/processes/consensusstatemanager/resolve_block_status.go),
[`app/disqualification_shutdown.go`](../app/disqualification_shutdown.go).

## 11. Node policy outside consensus

The mempool applies rules of its own. They decide what a node accepts and relays, not
what is valid in a block, so nodes with different settings still agree on consensus.

| Policy | Default | Why |
|---|---|---|
| Minimum relay fee | 1,000 sompi per 1,000 grams | Spam protection |
| Minimum input age | 1,000 DAA score past the output's block (past coinbase maturity for coinbase outputs) | A reorg can erase recent outputs; spending only older ones keeps relayed transactions valid. Added after a two-chain episode where a transaction spent a coinbase that the winning chain did not contain. |
| Extra outputs | Up to 2 more outputs than inputs at the mass fee; beyond that, 1 QDAG per output past the input count (not required when an input is a coinbase output) | Keeps the UTXO set from growing cheaply. Block templates include every transaction the mempool accepted under this rule. |
| Compound-transaction rate limit | 10 per sender address per minute, for transactions with 21+ inputs or unusually high mass | Keeps a single wallet consolidating many coins from crowding out others |
| Transaction expiry | 600 seconds | Long enough for chained compounding transactions |
| Standard signature script size | 79,985 bytes | The largest ML-DSA multisig spend, 11-of-11 ML-DSA-87 |

*Source:* [`domain/miningmanager/mempool/`](../domain/miningmanager/mempool/).

## 12. Security analysis

### 12.1 Assumptions

The consensus inherits DAGKnight's assumptions: honest miners control a majority of the
hash rate, and honest blocks propagate within a delay the network can measure. DAGKnight's
improvement over GHOSTDAG is that this delay need not be known in advance.

### 12.2 Against a quantum attacker

| Asset | Threat | Status |
|---|---|---|
| Coins on ML-DSA addresses | Shor | Protected, as far as lattice assumptions hold |
| Coins on Schnorr/ECDSA pay-to-public-key and bare multisig addresses | Shor | Exposed from the moment they are received. Move them with `protect`. |
| Coins on classical pay-to-public-key-hash addresses never spent from | Shor | Hidden behind a 256-bit hash until spent; exposed in the window between broadcast and confirmation, and permanently if the address is reused |
| Mining | Grover | Quadratic speedup on nonce search. The cost of running HoohashV2's thousands of FP64 operations per hash coherently on a quantum computer is a research question, not a proven defense. |
| Hashes (addresses, Merkle roots, MuHash) | Grover | About 128-bit security for 256-bit digests |
| Peer connections | Shor | The P2P and RPC transports are not post-quantum. RPC also has no authentication and should stay on localhost. |

### 12.3 Known limitations

- Classical signatures remain valid indefinitely, by design: they are the fast lane
  (section 8). Coins left on them are exposed to a quantum attacker, and the network has
  no mechanism to protect coins whose keys are already exposed.
- ML-DSA spends are roughly four to eight times as heavy as Schnorr spends, which lowers
  transaction throughput as users move coins into safekeeping.
- DAGKnight ranks conflicts only within a 100-block window (section 5.3). Deeper
  conflicts fall back to the most blue work, as do pruning-proof comparisons and the
  headers-proof sync trigger, whose forks are hundreds of thousands of blocks deep. The
  DAGKnight paper gives no rule for such forks; it ranks the whole DAG. How the boundary
  between the two rules affects security under adversarial tip sets has not been
  analyzed formally.
- Blue work is computed over the rank-based coloring (section 5.3), which is not a
  k-cluster for any single k. Its strength as a deep-fork measure under that coloring has
  not been analyzed.
- The same coloring decides who gets a block's reward (section 9.1). On an honest network
  ranks are small, so honest blocks are often red, more often than under kaspad's fixed K,
  and their rewards go to the miners who merge them. Slow connections make it more likely.
  A miner chooses the parents of a block, which set its rank and the colors in its merge
  set. Whether choosing parents to turn other blocks red can pay has not been analyzed.
- DAGKnight counts blocks. A private chain whose own difficulty window has adapted to a
  smaller hashrate produces blocks at the full rate, and inside the rank window they
  weigh as much as honest blocks.
- 10 blocks per second leaves little room for propagation. Larger post-quantum
  transactions make blocks bigger and may affect the blue rate.

## 13. Open research questions

1. **Fees and mass for post-quantum data.** Should the larger size of ML-DSA
   signatures be priced as ordinary bytes, as now, or discounted to encourage migration?
2. **Exposed keys.** What should happen to coins whose classical public keys are already
   on chain, once a quantum attacker is close? Options range from doing nothing, to a
   deadline after which classical spends are refused, to commit-reveal schemes that let
   owners prove ownership without exposing a key.
3. **Activation of a classical sunset.** The design needs no sunset (section 8). If one
   is ever wanted, for example to protect exposed keys, how should it be activated and
   announced on a live network?
4. **Signature aggregation and smaller schemes.** Can aggregation, or other post-quantum
   schemes (for example hash-based or Falcon-style signatures), reduce the on-chain cost?
5. **Quantum cost of HoohashV2.** How many logical qubits and gates does a Grover search
   over HoohashV2 need, compared with SHA-256 or BLAKE3?
6. **DAGKnight under load.** How do DAGKnight's ranks and the blue rate under the
   rank-based coloring behave on the live network as block sizes grow with post-quantum
   transactions, and under deliberate attacks? Should blocks be weighted by work in the
   rank vote? Can a cheaper rank computation widen the 100-block window, so that fewer
   forks fall back to blue work? Can new rules replace GHOSTDAG in deep forks, pruning
   proofs and the merge-depth rule? These are research beyond the DAGKnight paper, not
   conditions for the mainnet launch.
7. **Post-quantum transport.** When should P2P and RPC move to post-quantum key exchange?

Contributions, analysis and testnet reports on any of these are welcome; see
[CONTRIBUTING.md](../CONTRIBUTING.md).

## 14. Keeping this paper current

This paper lives next to the code so that it can change with it.

- **The code is the specification.** Where this paper and the code disagree, the code
  is right and the paper has a bug. Report it or fix it.
- **Update it in the same pull request.** Each section ends with the source files it
  describes. A pull request that changes the behavior of those files updates the section,
  adds a line to [Appendix B](#appendix-b-revision-history), and ticks the whitepaper box
  in the pull request template.
- **Parameters are checked by a test.** The table in Appendix A is compared with
  `dagconfig.MainnetParams` by `TestWhitepaperParameters` in
  [`domain/dagconfig/whitepaper_test.go`](../domain/dagconfig/whitepaper_test.go). Changing
  a mainnet parameter without updating the table fails CI.
- **Version line.** The line under the title names the node version the paper was last
  checked against. Update it when a release changes anything described here.

## 15. References

1. Y. Sompolinsky, S. Wyborski, A. Zohar. *PHANTOM and GHOSTDAG: A Scalable Generalization
   of Nakamoto Consensus.* <https://eprint.iacr.org/2018/104.pdf>
2. Y. Sompolinsky, M. Sutton. *The DAG KNIGHT Protocol: A Parameterless Generalization of
   Nakamoto Consensus.* <https://eprint.iacr.org/2022/1494.pdf>
3. NIST. *FIPS 204: Module-Lattice-Based Digital Signature Standard.* 2024.
   <https://csrc.nist.gov/pubs/fips/204/final>
4. P. W. Shor. *Polynomial-Time Algorithms for Prime Factorization and Discrete
   Logarithms on a Quantum Computer.* SIAM Journal on Computing, 1997.
5. L. K. Grover. *A fast quantum mechanical algorithm for database search.* STOC 1996.
6. Kaspa (kaspad). <https://github.com/kaspanet/kaspad>
7. Hoosat Network (HTND). <https://github.com/HoosatNetwork/HTND>
8. Cloudflare CIRCL. <https://github.com/cloudflare/circl>

---

## Appendix A: Network parameters

Mainnet values. Testnet, devnet and simnet use the same consensus values unless noted in
[`domain/dagconfig/params.go`](../domain/dagconfig/params.go) (simnet turns difficulty
adjustment off). The first column is the field of `dagconfig.Params`; the second is
checked against the code by `TestWhitepaperParameters`.

<!-- whitepaper-params:begin -->
| Parameter | Value | Meaning |
|---|---|---|
| `Name` | quantumdag-mainnet | Network name |
| `DefaultPort` | 44411 | P2P port (testnet 44413) |
| `RPCPort` | 44410 | RPC port (testnet 44412) |
| `TargetTimePerBlock` | 100ms | Target time between blocks (10 BPS) |
| `K` | 40 | k-cluster K: colors a block whose DAGKnight rank saturated, feeds the pruning depth |
| `MaxBlockParents` | 16 | Maximum direct parents per block |
| `MergeSetSizeLimit` | 160 | Maximum blocks in a merge set |
| `MergeDepth` | 7200 | Merge depth in blocks |
| `FinalityDuration` | 1h0m0s | Finality window (finality depth 36,000 blocks) |
| `PruningMultiplier` | 1 | Multiplier of the finality share of the pruning depth |
| `DifficultyAdjustmentWindowSize` | 2640 | Blocks in the difficulty window |
| `TimestampDeviationTolerance` | 132 | Timestamp tolerance, in blocks |
| `BlockCoinbaseMaturity` | 200 | Blocks before a coinbase output can be spent |
| `MaxBlockMass` | 700000 | Maximum block mass in grams |
| `MassPerTxByte` | 1 | Grams per transaction byte |
| `MassPerScriptPubKeyByte` | 10 | Grams per output script byte |
| `MassPerSigOp` | 1000 | Grams per signature operation |
| `MaxCoinbasePayloadLength` | 204 | Maximum coinbase payload bytes |
| `PruningProofM` | 1000 | The *m* constant of the pruning proof |
| `MaxBlockLevel` | 242 | Maximum block level |
| `SubsidyGenesisReward` | 100000000 | Genesis subsidy in sompi (1 coin) |
| `PreDeflationaryPhaseBaseSubsidy` | 0 | Launch-phase subsidy per block in sompi (mainnet has no launch phase) |
| `DeflationaryPhaseDaaScore` | 0 | DAA score at which the deflationary phase starts |
| `DeflationaryPhaseBaseSubsidy` | 10000000000 | Year-one emission per second in sompi (100 coins) |
| `DeflationaryPhaseCurveFactor` | 2 | Years per division by 1.5 |
<!-- whitepaper-params:end -->

Derived values: finality depth 36,000 blocks (1 h); pruning depth 97,682 blocks
(about 2.7 h); blocks per emission year 315,576,000.

## Appendix B: Revision history

| Date | Version | Change |
|---|---|---|
| 2026-12-11 | 1.0.0 | First version, written against the chain restart that makes HoohashV2, ML-DSA-44, DAGKnight dynamic K and 10 BPS the rules from genesis. |
| 2026-12-11 | 1.0.0 | The node and its tools are renamed from GDAG to QDAG (`qdag`, `qdagctl`, `qdagwallet`, `qdagminer`, `qdagexodus`); module path, datadir `~/.qdag`, config file, `QDAG_*` variables and protobuf names follow. No consensus rule changes. |
| 2026-12-11 | 1.0.0 | DAGKnight chooses every chain parent (blocks and virtual) and orders merge sets; GHOSTDAG colors every block with the configured K. Conflicts deeper than the 100-block rank window fall back to blue work. The k-cluster check and DAGKnight's rank procedure are corrected. Virtual resolution follows a DAGKnight total order over the tips, and pending blocks count as candidates (sections 5.2-5.4, 12.3, 13). |
| 2026-12-11 | 1.0.0 | The pruning point list is anchored at genesis instead of a pinned checkpoint: IBD and the startup integrity check require it to start at genesis and rise in blue score up to the pruning point. `PruningPointCheckpoint` is removed from the network parameters (section 10). |
| 2026-12-11 | 1.0.0 | The consensus is described as DAGKnight, the successor to GHOSTDAG, rather than a GHOSTDAG–DAGKnight hybrid; section 5 is renamed "Consensus: DAGKnight". Wording only, no rule changes (sections 5.2-5.4, 12.1). |
| 2026-12-11 | 1.0.0 | Blue work and blue score no longer decide consensus except for forks too deep for DAGKnight's rank window. Each block is colored with its own DAGKnight rank (an inherited blue whose anticone already exceeds that rank makes a candidate red instead of failing GHOSTDAG). The DAA score is the block count of a block's past; the DAA window is the 5,280 blocks with the highest DAA score; finality, merge depth and pruning measure depth in DAA score; the pruning point list must rise in DAA score. Virtual resolution with more than 24 tips uses a DAGKnight tournament instead of a blue-work preselection. The header blue-work check is enabled again. Consensus change from genesis (sections 5.2-5.6, 6.3, 10, 12.3, 13). |
| 2026-12-12 | 1.0.0 | Exodus UTXO-set bundles are removed: the `qdagexodus` tool, `domain/exodus`, the hidden automatic export on pruning point moves and the consensus calls that read the UTXO set of a past block. Not consensus (section 10). |
| 2026-12-12 | 1.0.0 | A block whose computed UTXO commitment does not match its header can stop the node instead of being disqualified (`--utxo-commitment-mismatch`, halt by default on every network); nothing is committed for the block, so it is verified again after a restart. Node policy, not a consensus rule change (section 10). |
| 2026-12-13 | 1.0.0 | A block that arrives with an update of virtual and is disqualified no longer leaves virtual off DAGKnight's choice: the node verifies the next choice when it is pending (section 5.4). |
| 2026-12-13 | 1.0.0 | **Consensus change.** A block's UTXO multiset is a plain replay of its accepted transactions onto its selected parent's multiset, as in kaspad. Before, an output the node believed was already held (looked up in virtual's UTXO set through a diff) was skipped or restamped, so the computed commitment could depend on where the node's virtual was (section 4.1). |
| 2026-12-13 | 1.0.0 | A block that arrives with an update of virtual leaves virtual on DAGKnight's choice among the tips even when no block is disqualified: a pending choice, the new block or a tip that arrived without an update of virtual, is verified first (section 5.4). |
| 2026-12-13 | 1.0.0 | Block templates include every mempool transaction with free extra outputs. Before, a transaction with three or more outputs that paid less than 1 QDAG per output past its input count was held to one such transaction per template, although the mempool accepts up to 2 extra outputs at the mass fee, so coin splits piled up in the mempool and drained at about one per block. The extra-output rule is now listed. Node policy, not a consensus rule change (section 11). |
| 2026-12-13 | 1.0.0 | MuHash is computed by a pure Go port (`domain/consensus/utils/muhash`) instead of the cgo package `github.com/kaspanet/go-muhash`. Every serialization and hash is unchanged. Not consensus (section 4.1). |
| 2026-12-14 | 1.0.0 | **Consensus change.** The maximum block mass on mainnet and testnet is 2,000,000 grams instead of 1,000,000, so a block holds on the order of 400 ML-DSA-44 inputs instead of 200. Simnet and devnet keep 1,000,000. Nodes on the old limit reject blocks between the two (sections 4.2, 7.4). |
| 2026-12-15 | 1.0.0 | `GetVirtualInfo`, `GetBlockRelations`, `GetBlockAcceptanceData` and `GetBlocksAcceptanceData` hold the consensus lock again. Without it the relay flow's `GetVirtualInfo` could cache virtual's GHOSTDAG data from before a commit; the node then verified the next block against the previous selected tip, broke its UTXO diff chain, and disqualified blocks every other node accepted. Two LRU caches promoted entries under a read lock, which collapsed their lists. Not consensus: no rule changes (section 3). |
| 2026-12-15 | 1.0.0 | A newly verified block's UTXO diff is wired to the root of the UTXO diff chain, found by following diff children, instead of to virtual's selected parent as stored. When a block arrived with an update of virtual and DAGKnight's pending choice among the tips was resolved after it in the same step, both were wired to virtual's selected parent and the first was left as a second root that was never rebased, so the node restored wrong pasts and disqualified valid blocks. Not consensus: no rule changes (section 10). |
| 2026-12-18 | 1.0.0 | **Consensus change.** The maximum block mass on mainnet, testnet, simnet and devnet is 700,000 grams instead of 2,000,000. At 10 BPS this still carries about 4,300 Schnorr 1-in/1-out transactions per second (1,624 grams each), or on the order of 140 ML-DSA-44 inputs per block. Testnet-b5 and testnet-b10 keep 1,000,000. Nodes on the new limit reject blocks between the two, including any such block already in the chain (sections 4.2, 7.4). |
| 2026-12-19 | 1.0.0 | Migration is described as optional: Schnorr and ECDSA are insecure fast lanes for higher transaction throughput, ML-DSA-44 is for secure safekeeping, and transactions move coins freely between them, so no migration is enforced. Wording only, no rule changes (abstract, sections 8, 12.3, 13). |
| 2026-12-21 | 1.0.0 | **Consensus change.** On mainnet, testnet, simnet and devnet K is 40 instead of 80, the merge-set limit 160 instead of 800 and the finality window 1 hour instead of 3, so the pruning depth is 97,682 blocks (2.7 h) instead of 472,162 (13.1 h) and a node stores fewer full blocks. K colors only blocks whose DAGKnight rank saturated. A syncing node is also sent GHOSTDAG data as deep as the rank window instead of K + 1 chain blocks, so it colors blocks as its peer does. Headers commit to the pruning point, so a chain made under the old values is not valid under the new ones (sections 5.3, 5.5, 10). |
| 2026-12-21 | 1.0.0 | Acceptance data no longer repeats the merged transactions; they are read from the merged blocks' bodies. This nearly halves the disk a node uses for full blocks. Acceptance data written before is still read, but an older node cannot read what this one writes. Not consensus (section 10). |
| 2026-12-21 | 1.0.0 | A nearly synced node that downloads a branch beside virtual's selected parent resolves virtual once per batch instead of after every block, and virtual is colored once per update instead of twice. Not consensus: no rule changes (section 10). |
| 2026-12-23 | 1.0.0 | A pruning proof that shares no block with the node's DAG must hold 2*m* blue blocks on some level on every network, not only mainnet, and every proof header must meet the target of its own bits. Built proofs start a merge-set limit deeper, since an honest proof of a wide DAG could fall short of 2*m* and be refused. No block validity rule changes (section 10). |
| 2026-12-23 | 1.0.0 | New nodes can join a network whose pruning point is still genesis. Not consensus (section 10). |
| 2026-12-23 | 1.0.0 | Mainnet disqualifies a block with a wrong UTXO commitment by default instead of stopping the node; the test networks still halt. Node policy, not a consensus rule change (section 10). |
| 2026-12-23 | 1.0.0 | Networks can be defined in a file, with their own genesis and emission. Genesis is exempt from the check against a timestamp in the future, so that such a network can have a launch time. The built-in networks are unchanged (sections 2, 5.6 and 9.2). |
| 2026-12-24 | 1.0.0 | A nearly synced node that downloads missing blocks resolves virtual once per batch for every block, not only for those on a branch beside virtual's selected parent. Not consensus: no rule changes (section 10). |
| 2026-12-24 | 1.0.0 | The tournament over more than 24 tips groups them by hash prefix and remembers the choice in unchanged groups, so tips that are never merged no longer slow down every block. Node policy, not a consensus rule change (section 5.4). |
| 2026-12-27 | 1.0.0 | **Consensus change.** ML-DSA-65 and ML-DSA-87 signatures are valid beside ML-DSA-44, with opcodes `0xa7` and `0xb2`, address versions `0x05` and `0x06`, and signature hash domains of their own. A signature script can have 80,000 bytes instead of 10,000, so an ML-DSA multisig can require all of its up to 11 keys instead of 2. There is no activation height: every node has to run this version before the first such spend, which older nodes refuse (sections 4, 7, 8 and 11). |
| 2026-12-27 | 1.0.0 | **Consensus change.** The maximum block level is 242 instead of 225 on mainnet, testnet and testnet-b5, and 247 on devnet. At 225 nearly every block was level 0 at the starting difficulty, so a pruning proof covered only the last minutes of the chain, and a node that was offline for longer than the pruning depth refused every proof. Each level of a proof again reaches back to the block at depth *m* of the level above, and a proof without that link is refused. Headers commit to their parents on every level, so a chain made under the old value is not valid under the new one. Network definitions have format version 2, and files of version 1 are refused, because their networks follow the old value (sections 6.4 and 10). |
| 2026-12-29 | 1.0.0 | **Consensus change.** Bounded merge depth is enforced from genesis. Before, a block that broke it was refused only from DAA score 44,334,184, a height left over from the old chain. Nodes without this change accept blocks that nodes with it refuse. Virtual's parents are checked again after one is left out, so a node does not build a block it then refuses. Network definitions have format version 3, and files of version 2 are refused (section 5.5). |
| 2026-12-29 | 1.0.0 | **Consensus change.** Mainnet has no launch phase: its 360 blocks of 278,400 coins (about 100 million) are removed, and the emission table applies from the first block. The mainnet genesis is new, with the launch time 2027-01-08 19:27:40 UTC, so no chain made on the old one is valid. The other networks are unchanged (sections 2 and 9.2). |
| 2026-12-30 | 1.0.0 | The 10-minute limit on the download of a nearly synced node applies to time without progress instead of the whole download. A longer download was cut off every time and, with a pruning proof, started over from nothing. Not consensus (section 10). |
| 2026-12-30 | 1.0.0 | States that DAGKnight is implemented as far as it goes on top of GHOSTDAG, what stays on GHOSTDAG and why, and that the project considers this satisfactory for the mainnet launch. Wording only, no rule changes (sections 5.3 and 13). |
| 2026-12-30 | 1.0.0 | New Appendix C on EU and Finnish rules: MiCA, the Cyber Resilience Act, data protection, money laundering, tax and product liability. States that this paper is not a MiCA white paper. No rule changes. |
| 2026-12-30 | 1.0.0 | Pruned history is deleted in the order of DAA score instead of blue work, so parents go before children. A node that stopped partway through a deletion could keep some old blocks forever. Not consensus: no rule changes (section 10). |
| 2026-12-30 | 1.0.0 | **Consensus change.** The reward of a red block goes to the miner of the block that merges it, as in kaspad. Before, it went to the red block's own miner. The rewards of all red blocks a block merges are in one last coinbase output; blue blocks are still paid to their own miners, and the total issued is the same. Nodes without this change refuse the coinbase of a block that merges red blocks, and nodes with it refuse the old one, so a chain with such blocks is not valid under the new rule. Network definitions have format version 4, and files of version 3 are refused (sections 5.3, 9.1 and 12.3). |
| 2026-12-30 | 1.0.0 | **New testnet genesis**, dated 2026-12-30, with hash `e82eb216860c074824dd3aa100e9305bd4e969190590ed06890306ef9ae0377a`. The old testnet chain holds blocks that pay red rewards under the old rule. Every node has to start with an empty testnet data directory; one that finds the old chain refuses to start. The other testnet parameters and the mainnet genesis are unchanged. |
| 2026-12-30 | 1.0.0 | **Consensus change.** A header's expected pruning point is calculated from the block's own selected chain when that chain misses the node's pruning point or its candidate. Before, a syncing node could refuse a valid header, in side chains of about 25,500 blocks or more. A node that catches up over several finality intervals in one step stores every pruning point instead of the last one. A sync that starts just as the peer's pruning point moves stops before the UTXO set is downloaded and does not ban the peer (sections 5.6 and 10). |
| 2026-12-30 | 1.0.0 | A node requests announced blocks from a peer without waiting for the blocks before them, and answers block requests without a limit per second. Before, relay between two nodes could not exceed one block per round trip, about 19 blocks per second at 50 ms before the time to validate them, or four requests per second for each CPU of the serving node. Not consensus: no rule changes (section 10). |
| 2026-12-31 | 1.0.0 | The wallet's `new-address`, `show-addresses` and `sweep` commands use ML-DSA-87 unless the user names another address type. Before, they used Schnorr or ECDSA pay-to-public-key. Not consensus, and wallet RPC requests without an address type are unchanged (sections 7.1 and 7.5). |
| 2026-12-31 | 1.0.0 | Address freezing is removed from the mempool, with the `--freeze-address` flag. The built-in list was described as empty, but held one address inherited from the old chain, whose transactions every node refused to accept and relay. Node policy, not a consensus rule change (section 11, Appendix C.5). |
| 2026-12-31 | 1.0.0 | States how many coins one payment can spend with each signature type. No rule changes (section 7.4). |
| 2026-12-31 | 1.0.0 | **Consensus change.** The difficulty window has 2,640 blocks (264 seconds) instead of 5,280 on mainnet, testnet, simnet and devnet, so a wrong starting difficulty and a change in hashrate are corrected in half the time. On every network the time span of the window counts as at least a quarter of the expected one, so no block is more than about four times harder than the average of its window. Before, a first window filled with timestamps milliseconds apart made the next block about 11,000 times harder. A node counts as nearly synced while its selected parent is younger than 264 seconds instead of 528. Nodes with and without this change refuse each other's blocks. Network definitions have format version 5, and files of version 4 are refused (sections 6.3 and 10, Appendix A). |
| 2026-12-31 | 1.0.0 | **New testnet genesis**, dated 2026-12-31, with hash `7deeb412be6d47cbde7373019b09c8ef6cea01946c0b2ef21668fa7c65047c0f`, because the blocks of the old testnet chain have the difficulty of the old window. Every node has to start with an empty testnet data directory. The other testnet parameters and the mainnet genesis are unchanged. |
| 2027-01-01 | 1.0.0 | The software is numbered 1.0.0, the first release of QuantumDAG, instead of 2.19.3, a number carried on from the chain its code was forked from. Nothing was released under the old number, so every row of this table has the new one. No rule changes. |
| 2027-01-01 | 1.0.0 | The CIRCL version is pinned, and ML-DSA is tested with Wycheproof and CCTV vectors on every release platform and fuzzed against `crypto/mldsa`. The wallet verifies each ML-DSA signature it makes before using it. No rule changes (sections 7.1, 7.5). |
| 2027-01-01 | 1.0.0 | The release build can sign `SHA512SUMS` with an ed25519 key, in the form that the updater verifies. No key exists yet, so releases stay unsigned until one is made. No rule changes (Appendix C). |
| 2027-01-01 | 1.0.0 | **New testnet genesis**, dated 2027-01-02 12:00 UTC, with hash `06013643f095737ba86fed4218977e1274bbdfb8c97d5f72b053d598ec0343c2`. Testnet restarts as the rehearsal of mainnet's launch: it has no launch phase any more, and mainnet's starting difficulty. Every node has to start with an empty testnet data directory. testnet-b5 and testnet-b10 share the genesis. Mainnet's starting difficulty is `0x1e0ccccc` instead of `0x1e7fffff`, which suits 13 MH/s instead of 1.3, so its genesis, which is still not the final one, is new too (sections 6.4, 9.2). |
| 2027-01-01 | 1.0.0 | The project has a release key. Its public half is built into the node, so the updater accepts only releases signed with it unless the operator sets another key. No rule changes (Appendix C). |
| 2027-01-02 | 1.0.0 | **New testnet genesis** with hash `2712254611b78bd3c0c3e14b44a29099beca55ec2aa3be9c753ff4e9c82d1b86`, which replaces the one of 2027-01-01 before its start. It holds the hash of Bitcoin block 982744, mined on 2027-01-02, so nobody can have mined on it longer in advance. Its start, 2027-01-02 12:00 UTC, and the other parameters are unchanged. Every node needs this version and an empty testnet data directory (section 9.2). |

---

## Appendix C: Regulatory considerations (EU and Finland)

*Checked on 2026-12-30.* QuantumDAG's mainnet is launched from Finland, so EU and Finnish law
is the starting point. This appendix records how the project reads the rules, what the
software already does, and what is still open. **It is not legal advice and no authority has
confirmed it.** Points marked *open* need an answer from a lawyer or the authority named.

The rules attach to people and companies and what they do, not to a protocol. Running a node, mining,
publishing the code, running an exchange and promoting the coin are different activities
with different duties. Everyone who does one of them is responsible for their own.

### C.1 Overview

| Rules | Matter to | Finnish authority | State |
|---|---|---|---|
| MiCA, Regulation (EU) 2023/1114, with Act 402/2024 | Anyone who offers the coin, seeks its admission to trading, or provides services for it | Financial Supervisory Authority (FIN-FSA) | Applies in full since 2024-12-30 |
| Cyber Resilience Act (CRA), Regulation (EU) 2024/2847, with Act 439/2026 | Whoever publishes the software, depending on their role | Traficom (NCSC-FI) | Reporting since 2026-09-11, everything else from 2027-12-11 |
| GDPR, Regulation (EU) 2016/679 | Operators of explorers, seeders, pools and services | Data Protection Ombudsman | Applies |
| Money laundering rules and the transfer of funds rules, Regulation (EU) 2023/1113 | Exchanges, custodians and other crypto-asset service providers | FIN-FSA | Apply; Regulation (EU) 2024/1624 follows on 2027-07-10 |
| Tax and DAC8 reporting | Miners, holders and service providers | Tax Administration | Apply; DAC8 covers 2026 onward |
| Product liability, Directive (EU) 2024/2853 | Whoever supplies software commercially | Courts | For products placed on the market from 2026-12-09 |

### C.2 MiCA

**What the coin is.** The coin gives no claim on anyone, promises no yield and no
redemption, and is not pegged to anything. The project therefore reads it as a
crypto-asset *other than* an asset-referenced token or e-money token (Title II).
*Open:* no authority or lawyer has confirmed that classification, including that the coin is not a financial
instrument.

**Why the launch itself should need no MiCA white paper.** Title II does not apply where
the crypto-asset "is automatically created as a reward for the maintenance of the
distributed ledger or the validation of transactions" (Article 4(3)(b)). Every coin comes into
being that way: there is no premine, no sale, no developer fee, and genesis pays nobody
(section 9).

**What would change that.**

- **Announcing a listing.** The exemption is lost when the offeror, or someone acting for
  them, makes known in any communication an intention to seek admission to trading (Article 4(4)).
  ESMA reads this as trading on a platform run by a provider established in the EU. A
  post or a roadmap line can be enough.
- **Seeking admission to trading.** Only a legal person may do it, after drawing up,
  notifying and publishing a white paper (Article 5(1)). A platform that lists the coin on its own
  initiative carries that duty itself if no white paper has been published (Article 5(2)).
- **Selling coins to the public.** A sale of coins, for example by a founder, is not a
  mining reward. Whether it is an offer to the public, and whether the exemption or the thresholds of
  Article 4(2) cover it, is *open*.
- **Publishing a MiCA white paper voluntarily.** That brings Title II into application
  (Article 4(8)). This paper is not one, and should not be presented as one.

**If a MiCA white paper is needed,** it goes to the FIN-FSA at least 20 working days
before publication (Article 8(5)), with an explanation of why the coin is not excluded from MiCA, an e-money
token or an asset-referenced token. The FIN-FSA does not approve it. The format is machine-readable iXBRL under
Implementing Regulation (EU) 2024/2984. Those who publish it are liable for incomplete, unfair, unclear or
misleading information (Article 15). Only a legal person can file it, or the trading platform.
This paper covers part of the required content:

| Content (Article 6(1)) | Here |
|---|---|
| Offeror, person seeking admission, issuer | Missing: none has been named |
| The project, the crypto-asset, its supply | Sections 2 and 9 |
| Offer or admission to trading | None planned in this paper |
| Rights and obligations | The coin carries none |
| Underlying technology | Sections 3-8 and 10 |
| Risks | Sections 12 and C.8, technical side only |
| Climate and environmental impact of the consensus mechanism | Missing: see below |

**Energy.** QuantumDAG uses proof of work, so its electricity use grows with the hashrate
and the price of the coin. A MiCA white paper must state the principal adverse impacts on
the climate, and service providers must publish them for every coin they serve (Article 66(5)),
with indicators from Delegated Regulation (EU) 2025/422. No figure can be given before
launch. An estimate afterwards needs the network hashrate, which nodes report (section 6.3),
and the measured power per hash of the hardware in use.

**Market abuse.** Title VI applies to anyone, in or outside the EU, once the coin is admitted to trading or
a request for admission has been made (Article 86). It bans insider dealing, unlawful
disclosure of inside information and market manipulation. An unpublished vulnerability or a planned consensus
change can be information of that kind, so people who know of one should not trade on it.

**Services.** Custody, exchange, trading platforms and the other services of MiCA need
an authorisation; Finland's transition period ended on 2025-06-30. The programs here are not
such services by themselves: the wallet keeps keys on the user's own machine, and the stratum
bridge pays each miner's own address directly and holds no coins. Someone who builds a custodial
service on them can need one.

**Forks.** Every network made from a network definition (section 2) has its own operator and
its own coin, and its launch has to be assessed on its own. A definition with a premine or a sale does not
fit the reasoning above.

### C.3 Cyber Resilience Act

The duties depend on who publishes the software and whether they monetise it:

| Role | When | Duties |
|---|---|---|
| Outside the CRA | A natural person publishes free and open-source software without monetising it | None. Donations alone do not change this, if access does not depend on them |
| Open-source software steward | A *legal* person that systematically supports software intended for commercial activities, without being its manufacturer | A documented cybersecurity policy, cooperation with authorities, reporting (Article 24). No administrative fines (Article 64(10)) |
| Manufacturer | Whoever places the software on the market commercially: sells it or its binaries, or uses it to monetise other products or services | All of it: risk assessment, secure design, vulnerability handling, a support period of normally at least five years, CE marking from 2027-12-11, and reporting already now |

QDAG is published by a private person, free of charge, under the ISC license. There is no paid
edition, and the publisher has no income from the software (as of 2026-12-30). The project
therefore reads itself as outside the CRA. Founding a company or association for the
project, selling support or packages, or paid services around the software can change the
role, and this section has to be updated before any of them starts.

**Reporting.** Since 2026-09-11 a manufacturer must report actively exploited
vulnerabilities and severe incidents through ENISA's Single Reporting Platform: an early
warning within 24 hours, a notification within 72 hours, and a final report within 14
days of a fix for a vulnerability, or a month after the notification for an incident. It covers products already on
the market. According to the Commission, the same duty starts for stewards on 2027-12-11.

The project aims at the CRA's practices whichever role applies:

| Practice | State |
|---|---|
| Private channel for vulnerability reports | Done: [`SECURITY.md`](../.github/SECURITY.md) |
| Secure defaults | RPC listens on loopback only; automatic updates and crash reports are off |
| Signed updates | The updater installs only releases signed with the project's release key, whose public half is built into the node, or with another key the operator configures. The release build publishes SHA-512 checksums (`SHA512SUMS`) and signs them (`SHA512SUMS.sig`) ([release signing](release-signing.md)) |
| Dependency updates | Dependabot, monthly. No automatic vulnerability scan |
| Software bill of materials | Missing. `go.mod` lists the Go dependencies |
| Support period | Not stated. Only the latest release and `master` receive fixes |
| Incident plan: who reports, to whom, within 24 hours | Missing |
| Authentication on RPC | None, so it must not be exposed (section 12.2) |

### C.4 Data protection

Public keys and addresses are personal data when a person can be identified from them by
means reasonably likely to be used, according to the European Data Protection Board's
Guidelines 02/2025 (final version, July 2026). The same guidelines
treat erasure from a blockchain as technically difficult, and nodes of public networks as
possible controllers, depending on what they decide.

- The ledger is public and pseudonymous, not anonymous. **Don't put personal data in
  transactions.** Nobody can delete it on request. A data transaction can carry up to
  10,000 bytes of JSON that its sender writes, and the protocol cannot tell what is in it.
- A default node deletes block bodies below the pruning point, after about 2.7 hours (section 5.5).
  That limits what most nodes store, but is not erasure: archival nodes and
  explorers keep history, and unspent outputs stay in every node.
- Nodes, seeders and explorers handle IP addresses. Whoever operates a public one needs a
  legal basis, a retention time and a privacy notice of their own.
- *Open:* who, if anyone, is a controller for the network as a whole.

### C.5 Money laundering and sanctions

Exchanges, custodians and other crypto-asset service providers must identify customers and
pass on information about the sender and recipient of transfers. The protocol does neither. Its
transactions are transparent: amounts and addresses are public, and there is no mixing or
hiding feature. `protect` (section 8) moves coins to ML-DSA keys visibly.

From 2027-07-10 Regulation (EU) 2024/1624 bans providers from keeping anonymous accounts and accounts that
allow anonymity-enhancing coins (Article 79). The project does not regard QDAG as such a coin. Software and hardware
wallets without control over the user's coins are reported to be outside that ban. *Open:* both points should
be checked against the final text.

EU sanctions bind everyone in the EU. The node has no setting to freeze or block addresses.

### C.6 Tax in Finland

The Tax Administration treats income from mining as earned income, valued when the miner
receives the coins. Selling or spending them is a separate taxable event. Miners should
record the time, amount and value of each reward. At 10 blocks per second these can be
many, and a default node prunes the history, so records have to be kept outside the node.

Service providers report their customers' 2026 transactions to the Tax Administration by the end of
January 2027 (DAC8, and a wider national duty). A node, miner or self-custody wallet reports nothing. *Open:*
the value of a coin that has no market price yet.

### C.7 Other rules

- **Product liability.** Software is a product under Directive (EU) 2024/2853. Free and
  open-source software supplied outside a commercial activity is excluded. Finland's bill
  (HE 190/2026) was proposed to apply from 2026-12-09. *Open:* confirm the enacted text in Finlex.
- **Marketing.** Claims about the coin and its security must be accurate, whoever makes them. "Quantum-safe"
  applies to coins on ML-DSA addresses, not to the whole network (section 12.2). There is no
  promise of value, return or listing.
- **Donations.** Asking the public for donations in Finland can need a permit under the
  Money Collection Act (863/2019). *Open*, if the project starts to ask for them.
- **Export control.** Strong cryptography is covered by Regulation (EU) 2021/821. *Open:*
  how its exceptions apply to published source code and to binaries.
- **Network security.** NIS2, Directive (EU) 2022/2555, covers some providers of DNS services. Whether
  a public DNS seeder counts as one is unclear, so the project runs none: new nodes start from the seed
  nodes listed in the software. Someone who runs a `qdagseeder` has to assess this for themselves.
- **Outside the EU.** Other countries have rules of their own. This appendix does not cover them.

### C.8 Risks to users

- The coin can lose all of its value. It may never have a market, and may be impossible to sell or transfer.
- No investor compensation or deposit guarantee scheme covers it.
- Nobody can restore lost keys, reverse a transaction or freeze coins in consensus.
- The software is experimental and comes without warranty. Section 12.3 lists its known
  limitations.
- Rules can change, and can restrict the use of the coin.

### C.9 Before the launch

1. Check that the publisher is still a private person without income from the software (C.3).
2. Have the reading of MiCA in C.2 checked by a lawyer. The FIN-FSA can be asked too.
3. Agree that nobody speaking for the project announces or hints at a listing before the
   Title II duties are settled.
4. Decide who handles a vulnerability or incident report, and practise the 24-hour path.
5. Check that the first release has a valid `SHA512SUMS.sig`, and publish the public key
   ([release signing](release-signing.md)).
6. Put a privacy notice on the public explorer.

### C.10 Sources

- MiCA: [Regulation (EU) 2023/1114](https://eur-lex.europa.eu/eli/reg/2023/1114/oj/eng),
  [ESMA on Article 4](https://www.esma.europa.eu/publications-and-data/interactive-single-rulebook/mica/article-4-offers-public-crypto-assets-other),
  [ESMA Q&A 2671](https://www.esma.europa.eu/publications-data/questions-answers/2671),
  [FIN-FSA](https://www.finanssivalvonta.fi/en/financial-market-participants/capital-markets/crypto-asset-activities/)
- CRA: [Regulation (EU) 2024/2847](https://eur-lex.europa.eu/eli/reg/2024/2847/oj/eng),
  Commission on [reporting](https://digital-strategy.ec.europa.eu/en/policies/cra-reporting) and
  [open source](https://digital-strategy.ec.europa.eu/en/policies/cra-open-source),
  [NCSC-FI](https://www.kyberturvallisuuskeskus.fi/en/cyber-resilience-act-cra/cyber-resilience-act-cra)
- Data protection:
  [EDPB Guidelines 02/2025](https://www.edpb.europa.eu/documents/guidelines/guidelines-022025-on-processing-of-personal-data-through-blockchain_en)
- Money laundering: [Regulation (EU) 2024/1624](https://eur-lex.europa.eu/eli/reg/2024/1624/oj/eng)
- Tax: Tax Administration on
  [crypto-assets](https://www.vero.fi/syventavat-vero-ohjeet/ohje-hakusivu/48411/kryptovarojen-verotus/) and
  [provider reporting](https://www.vero.fi/syventavat-vero-ohjeet/ohje-hakusivu/387630/raportoivan-kryptovarapalvelun-tarjoajan-tiedonantovelvollisuus-carfdac8-ja-ficarf/)
- Product liability: [HE 190/2026](https://www.stuklex.fi/fi/he/2026/20260190)
