# DAGKnight in QDAG: faithfulness to the paper

This note compares the DAGKnight code in this package with the paper it implements, and lists every place
where the code deliberately differs:

> Michael Sutton, Yonatan Sompolinsky.
> "The DAG KNIGHT Protocol: A Parameterless Generalization of Nakamoto Consensus."
> Cryptology ePrint Archive, Report 2022/1494. https://eprint.iacr.org/2022/1494

Algorithm and definition numbers below are the paper's. The note describes the code as it is. Change it in
the same commit as any change to `dagknight.go`, `ghostdag.go`, `compare.go` or `mergeset.go`.

In short: this is DAGKnight on top of GHOSTDAG, taken as far as the paper's rules reach. The project considers
it satisfactory for the mainnet launch. See
[How far DAGKnight goes on top of GHOSTDAG](#how-far-dagknight-goes-on-top-of-ghostdag).

## How each decision is made

The paper's output is a selected tip and an ordering (Algorithm 2). It has no per-block blue/red coloring
and no per-block K. **DAGKnight's rank fully replaces blue work for chain-parent selection, virtual's
selected parent and tip ordering.** Blue work survives only as the measure for conflicts DAGKnight cannot
rank: forks deeper than the rank window, pruning-proof comparison and the headers-proof IBD trigger. Blue
score is a header field validated against the coloring; it decides nothing. Depths and the difficulty
adjustment use the DAA score, the block count of a block's past, which no coloring affects. QDAG splits the
work like this:

| Decision | Rule | Code |
|---|---|---|
| A block's selected (chain) parent | DAGKnight, Algorithm 2 lines 6-14 over the block's parents | `dagKnightChainParent`, called by `GHOSTDAG` and `ChooseSelectedParent` |
| Virtual's selected parent | the same DAGKnight choice over virtual's candidate tips; above 24 tips a tournament of groups by hash prefix, at most 24 each | `consensusstatemanager`: `selectVirtualSelectedParent`, `chooseAmongVirtualCandidates`, `visitTipsInDAGKnightOrder`, `dropParentsThatOutrankSelectedParent` |
| Virtual's parents after 24 DAGKnight picks | hash order | `resolve.go` |
| Order of a merge set | Algorithm 2 line 15: hash-based bottom-up topological order | `topoSortByHash`, used by `mergeSetWithoutSelectedParent` and `GetSortedMergeSet` |
| Blue/red coloring, blue score, blue work | GHOSTDAG's anticone rule with k = the block's own rank (`DynamicK`); configured K only when the rank saturated | `ghostdag`, `checkBlueCandidate`, `blueAnticoneSize` |
| Conflicts too deep for the rank window | last resort: most blue work, ties to the larger hash | `dagKnightChainParent` → `deepConflictChainParent` |
| Pruning-proof comparison, IBD trigger | blue work (the forks are far deeper than the window) | `pruningproofmanager`, `app/protocol/flows/v11/blockrelay` |
| DAA score | \|past(B)\| = DAA(selected parent) + \|merge set\| | `difficultymanager.calculateDaaScoreAndAddedBlocks` |
| DAA window | the N blocks of past(B) with the highest DAA score, ties to the larger hash | `dagtraversalmanager` (`daaWindowHeap`), `difficultymanager.daaWindowLess` |
| Finality, merge depth, pruning depth | DAA-score differences; virtual's score derived from its GHOSTDAG data | `utils/daascore`, `finalitymanager`, `mergedepthmanager`, `pruningmanager` |
| Header batch and anticone ordering | real topological sort, ties by DAA score then hash | `syncmanager/antipast.go`, `blockrelay/handle_request_anticone.go` |

A block's `DynamicK` field stores the DAGKnight rank of the conflict that chose its chain parent. It is 0
when the parents do not conflict, and 255 (saturated) when the conflict was too deep for the window. It is
also the k the block is colored with: at most `DynamicK + 1` merge-set blocks are blue.

### Why rank colouring needs the "≥ k is red" rule

GHOSTDAG assumes one k for every block. With per-block k, a block inherits its selected parent's blue set,
built with other ranks, so a blue block in a candidate's anticone can already have k or more blues in its
own anticone. Plain GHOSTDAG treats more than k as an impossible state and errors; that error fired on
ordinary DAGs and is the likely cause of a testnet stall. The code makes such a candidate red: adding it
would put the inherited blue over this block's k. The result is a well-defined, deterministic coloring, but
not a k-cluster for any single k. `referenceColoring` in `ghostdag_kcluster_test.go` checks the production
code against a brute-force implementation of exactly this rule.

### Why DAA score and not blue score

Blue score counts the blocks the rank coloring makes blue. On an honest network ranks are small, so many
honest blocks are red and blue score grows more slowly than time. A private linear chain has rank 0 at
every block and all its blocks are blue. Measured in blue score, an attacker's chain would gain depth
faster than the honest network. The DAA score counts every block in the past, the proxy for time the paper
itself names (section 5.2), and grows strictly along every edge.

The DAA window ranks by DAA score rather than by position in DAGKnight's order. A withheld block saw
little of the DAG, so its DAA score is low and it stays out of the windows of the blocks that merge it;
its old timestamp therefore cannot stretch the window's time span and lower the difficulty. A window of
"the last N blocks in DAGKnight order" would include it.

## Mapping

| Paper | Code | Notes |
|---|---|---|
| g(k) = ⌊√k⌋ | `umcDeficit` | exact |
| Definition 3, agreement | `agreesOver` | the latest common chain ancestor of the two blocks is a chain descendant of g, strictly above it |
| Definition 4, reps_G(X) | `representatives` | inclusive pasts (footnote 3); falls back to X when empty |
| Algorithm 2, Order-DAG | `OrderDAG`, `orderDAG`, `selectTip` | lines 4-5 recurse on past(tip); lines 6-14 are `selectTip`; line 13 continues inside the winning partition; line 15 is `topoSortByHash` |
| Algorithm 2 lines 6-14 for one block | `dagKnightChainParent` | the candidates are the tips of past(B); the window is past[tips] ∩ future(g) |
| Algorithm 3, Calculate-Rank | `calculateRank` | k = 0, 1, 2, … without truncation (see below) |
| Algorithm 4, Tie-Breaking | `tieBreaking` | F with g(k) and free search; chain_i,k′ conditioned on virtual(G) agreeing with Pi |
| Algorithm 5, K-Colouring | `kColouring`, `kColouringStep`, `kColouringOfVirtual` | line 9 `free_search OR k > rank_G(C)`; line 12 ties to the larger hash; line 14 hash-based topological order; line 15 both guards |
| Algorithm 6, UMC-Voting | `umcVote`, `umcVoteOver` | bottom-up evaluation of the recursion, each sub-vote once; checked against the literal recursion by `TestUMCVotingMatchesPaperRecursion` |

### Calculate-Rank past k = |G|

For k ≥ |G| the k-colouring no longer changes, because no guard of Algorithm 5 can bind. The vote then
depends on k only through its deficit e = ⌊√k⌋, and it is monotone in e. `calculateRank` tries every
k < |G|, then binary-searches the least winning e and returns max(|G|, e²). That is the paper's unbounded
loop exactly (`TestCalculateRankMatchesUnboundedLoop` checks it). It matters: the blocks of G \ future(r)
outside past(r) always vote against r, so a tip facing a large anticone needs k well beyond |G|. A loop
truncated at |G| tied such a tip with genuine winners and left the choice to the hash.

## Deviations

1. **Bounded rank window.** `dagKnightChainParent` ranks over past[tips] ∩ future(g), built in layers by
   longest path from the tips. Each layer is whole, so the window stays convex. It holds at most
   `constants.MaxKColouringSize` (100) blocks. If the conflict does not fit, DAGKnight does not decide it:
   `deepConflictChainParent` picks the most blue work, as a documented last resort. A truncated window
   would compare equal-sized slices of the competing sides and hand the choice to the hash. A larger
   window is not a fix: one choice costs about the cube of the window (3 ms at 25 blocks, 190 ms at 100,
   1.4 s at 200, 2.8 s at 250, uncapped, on a 60/40 partition), any block can force that work on every
   node, the memo mask caps the window at 256 blocks and `KType` at 255, and forks at pruning depth are
   hundreds of thousands of blocks deep anyway. Within the window the computation is the paper's.
2. **rank_G(C) in Algorithm 5 line 9.** Definition 5 asks for the rank of C's parents' conflict at G's own
   genesis. The code reads the rank stored when C was colored, which is the rank of C's deepest parent
   conflict. The two coincide when G's genesis is that conflict's latest common chain ancestor. The stored
   rank is saturated at 255. Line 9 compares it with k ≤ |window| < 255, so saturation changes no comparison.
3. **Tie-breaking direction.** The paper says "according to hash" without a direction. Algorithm 5 line 12
   and Algorithm 4 break ties toward the larger hash. Topological orders place the smallest hash first.
4. **Virtual resolution bounds.** When virtual has more than 24 (`constants.MaxDAGKnightTips`) candidate
   tips, they are split into groups of at most 24 by the leading digits of their hash; DAGKnight chooses in
   each group, and the winners compete the same way. This is not the paper's single choice over all tips, but no blue work
   enters it. After 24 picks the remaining tips follow in hash order. Virtual's parent set is trimmed so
   that DAGKnight over it still picks the UTXO-valid selected parent, which is what GHOSTDAG recolors
   virtual with.
5. **Coloring.** The paper does not store a per-block coloring. QDAG colors each block with its own rank
   as k (see above). The coloring feeds blue score and blue work (header fields, the coinbase payload's
   blue score and the deep-conflict fallback), the merge-depth rule, under which a red block from outside
   the merge-depth root's future must be kosherized by a blue one, and the rewards: a blue block's goes to
   its own miner, a red block's to the miner who merges it. The DAA and the depths of finality, merge depth
   and pruning do not depend on it.
6. **Block weight.** DAGKnight counts blocks. The paper (section 5.2) relies on the difficulty adjustment
   to keep blocks comparable, and notes that variable difficulty would need explicit weights. QDAG
   validates every header's difficulty against the DAA from genesis, but a private chain whose own DAA
   window has adapted to a smaller hashrate produces blocks at the full rate. Within the rank window
   DAGKnight weighs those blocks equally with honest ones. This has not been analyzed.
7. **Two notions of "heavier" remain.** Deep conflicts, pruning proofs and the headers-proof IBD trigger
   compare blue work, while the chain inside the rank window follows DAGKnight. The two can disagree on a
   fork both shallow enough for DAGKnight and deep enough for a proof. Total past work would be a worse
   deep-conflict measure: an attacker's tip can merge every honest block and so has at least as much.
   `checkBlueWork` validates every header's blue work against the node's own coloring, so the IBD
   trigger compares validated values.

## Bugs fixed in the 2026-12 revision

- GHOSTDAG colored every block with `CalculateRank(parents, parents)`. The parents are an antichain, so
  that rank always equals the parent count, a number the miner picks.
- The k-cluster check walked from the selected parent instead of the new block, and `blueAnticoneSize`
  gave up after `4*byte(k)` steps, which wraps for k ≥ 64 and returned 0. Coloring disagreed with the
  k-cluster rule within about 24 blocks of an honest network.
- Calculate-Rank stopped at k = |G| (see above).
- g(k) was k; reps_G was not computed; Algorithm 5 line 9 and the line 15 guards were incomplete; agreement
  compared selected parents; the anticone order was by hash string, not topological.
- Chain parents were chosen by blue work while the ordering used DAGKnight. Virtual's selected parent came
  from a blue-work heap, ResolveVirtual's tip order from a separate OrderDAG window, and virtual's GHOSTDAG
  from DAGKnight. The three could disagree and put an unverified block on virtual's chain.
- Header batches (syncmanager, anticone requests) were sorted by blue work as if it were topological. It no
  longer is once DAGKnight chooses chain parents.
- Coloring with the rank made GHOSTDAG fail with "blue anticone size … larger than k" on ordinary DAGs,
  because the inherited blue set was built with other ranks. A candidate whose inherited blue neighbors
  are at or over k is now red.
- The DAA score excluded merged blocks outside the DAA window, and the window was ordered by blue work,
  which is not monotone along edges once DAGKnight picks chain parents by rank. Finality, merge depth and
  pruning measured depth in blue score, which a rank-0 private chain inflates.
- With more than 24 tips, virtual showed DAGKnight the 24 with the most blue work.
- AddBlock verified a new block only if it beat virtual's selected parent pairwise. The block can lose that
  pair and still be DAGKnight's choice among all the tips, which is the choice the virtual update then makes;
  left unverified it was skipped as pending. The same happened to a pending tip on another branch, inserted
  without a virtual update. AddBlock now verifies DAGKnight's choice among the tips for as long as that choice
  is pending, whichever block it is (`resolvePendingDAGKnightChoice`).
- ResolveVirtual accepted a pending tip only if it beat virtual's selected parent in a pairwise DAGKnight
  comparison. Pairwise choices are not transitive: three tips can each beat another, and the resolve cycled
  forever. It now verifies the first usable tip in a DAGKnight total order over the tips.
- `planHistoryDeletion` deleted pruned history in blue-work order, on the assumption that it rises from parent
  to child. A non-selected parent can have more. It now uses the DAA score, which rises along every edge.

## How far DAGKnight goes on top of GHOSTDAG

Status as of 2026-12-30. The goal before mainnet was to let DAGKnight decide everything the paper gives a rule
for. The project considers that reached, and the implementation satisfactory for the mainnet launch. What is
left on GHOSTDAG is left because the paper has no practical rule for it. Replacing it would mean inventing new
consensus rules, with a security analysis of their own, not implementing more of DAGKnight.

**DAGKnight or block count decides:**

- Rank alone chooses every block's chain parent, virtual's selected parent and the tip order, for every conflict
  that fits the rank window, with a tournament above 24 tips.
- Merge sets follow the paper's hash-based topological order.
- Every block is colored with its own rank as k.
- The DAA score is the past size, and the DAA window is the top N of the past by DAA score. Finality, merge depth
  and pruning measure depth in DAA score.

**GHOSTDAG still decides:**

| What | Why it stays | What replacing it would take |
|---|---|---|
| Conflicts deeper than the 100-block rank window, by blue work (`deepConflictChainParent`, deviation 1) | The paper ranks the whole DAG. That costs about the cube of the conflict's size, and any block could force it on every node | A much cheaper rank computation, or a new rule for deep conflicts |
| Pruning-proof comparison and the headers-proof IBD trigger, by blue work (deviation 7) | The paper does not define pruning proofs, and a syncing node does not hold the blocks a rank needs | A new proof system based on rank |
| The merge-depth rule for red blocks, by coloring (`mergedepthmanager`, and `boundedMergeBreakingParents` in `consensusstatemanager/pick_virtual_parents.go`) | It is a rule of the pruning design inherited from kaspad. The paper has neither the rule nor a stored coloring | A new merge rule that does not use coloring |
| Who gets a block's reward, by coloring (`coinbasemanager`): its own miner if blue, the merging miner if red | It is kaspad's rule. The paper has no rewards | A reward rule that does not use coloring, such as paying every block's own miner |

The header's blue score and blue work, and the blue score in the coinbase payload, stay because of these uses.
They are checked against the node's own coloring.

**Blue score used without deciding consensus.** The block locator steps along the selected chain by blue
score, which still rises strictly there because the selected parent is always blue. Blue score is also used
in reachability heuristics, pruning-proof levels, traversal heaps and RPC output. The pruning-depth formula
still uses the configured K.

**Known limits.** Being satisfactory for launch does not mean proven: deviations 4, 6 and 7, and the boundary
between rank and blue work, have not been analyzed formally.

## Tests

`dagknight_rank_test.go` (`TestLowerRankWinsOverMoreBlueWork`: the lower-rank parent wins against more
blue work, `DynamicK` equals the deciding rank and caps the blues; `TestDynamicKIsTheDecidingRankOnRandomDAGs`),
`dynamic_k_test.go` (`TestVirtualColorsLikeABlockOnTheSameParents`: after each update a block mined on
virtual's parents gets virtual's selected parent, rank, blue score and blues, so virtual is colored with a
freshly computed rank rather than a stored one),
`difficultymanager_test.go` (`TestDAAScore`: DAA score is the past size; a withheld block stays out of the
window), `dagtraversalmanager/window_test.go` (`TestBlockWindow` against a top-N-by-DAA-score oracle),
`ghostdag_kcluster_test.go` (production GHOSTDAG against brute-force oracles), `dagknight_equivalence_test.go`
(LCA, partitions, tie-breaking, UMC voting against the paper's recursion), `ghostdag_test.go` (fixtures), and
`consensusstatemanager/virtual_selected_parent_dagknight_test.go` (virtual's selected parent is UTXO-valid
and is DAGKnight's choice among its parents), and
`TestVirtualSelectedParentIsDAGKnightsValidChoiceOnRandomDAGs` (on random DAGs with invalid blocks, deferred
virtual updates and chunked resolves, every completed update ends on DAGKnight's choice among all blocks that
are not disqualified, and that choice is UTXO-valid). Pending blocks are candidates in that reference.
DAGKnight counts them as votes, and adding one can change which of two valid blocks it prefers.
