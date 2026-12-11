# DAGKnight in QDAG: faithfulness to the paper

This note compares the DAGKnight code in this package with the paper it implements, and lists every place
where the code deliberately differs:

> Michael Sutton, Yonatan Sompolinsky.
> "The DAG KNIGHT Protocol: A Parameterless Generalization of Nakamoto Consensus."
> Cryptology ePrint Archive, Report 2022/1494. https://eprint.iacr.org/2022/1494

Algorithm and definition numbers below are the paper's. The note describes the code as it is. Change it in
the same commit as any change to `dagknight.go`, `ghostdag.go`, `compare.go` or `mergeset.go`.

## How each decision is made

The paper's output is a selected tip and an ordering (Algorithm 2). It has no per-block blue/red coloring
and no per-block K. QDAG splits the work like this:

| Decision | Rule | Code |
|---|---|---|
| A block's selected (chain) parent | DAGKnight, Algorithm 2 lines 6-14 over the block's parents | `dagKnightChainParent`, called by `GHOSTDAG` and `ChooseSelectedParent` |
| Virtual's selected parent | the same DAGKnight choice over virtual's candidate tips | `consensusstatemanager`: `selectVirtualSelectedParent`, `visitTipsInDAGKnightOrder`, `dropParentsThatOutrankSelectedParent` |
| Order of a merge set | Algorithm 2 line 15: hash-based bottom-up topological order | `topoSortByHash`, used by `mergeSetWithoutSelectedParent` and `GetSortedMergeSet` |
| Blue/red coloring, blue score, blue work | GHOSTDAG's k-cluster rule with the configured K (80 at 10 BPS) | `checkBlueCandidate`, `blueAnticoneSize` |
| Conflicts too deep for the rank window | GHOSTDAG's rule: most blue work, ties to the larger hash | `dagKnightChainParent` → `mostBlueWork` |
| Pruning-proof comparison, IBD trigger | blue work | `pruningproofmanager`, `app/protocol/flows/v11/blockrelay` |

A block's `DynamicK` field stores the DAGKnight rank of the conflict that chose its chain parent. It is 0
when the parents do not conflict, and 255 (saturated) when the conflict was too deep for the window. Despite
its name, it is not a K: nothing colors with it.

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
   GHOSTDAG's most-blue-work rule does. A truncated window would compare equal-sized slices of the
   competing sides and hand the choice to the hash. Within the window the computation is the paper's.
2. **rank_G(C) in Algorithm 5 line 9.** Definition 5 asks for the rank of C's parents' conflict at G's own
   genesis. The code reads the rank stored when C was colored, which is the rank of C's deepest parent
   conflict. The two coincide when G's genesis is that conflict's latest common chain ancestor. The stored
   rank is saturated at 255. Line 9 compares it with k ≤ |window| < 255, so saturation changes no comparison.
3. **Tie-breaking direction.** The paper says "according to hash" without a direction. Algorithm 5 line 12
   and Algorithm 4 break ties toward the larger hash. Topological orders place the smallest hash first.
4. **Virtual resolution bounds.** When virtual has many candidate tips, DAGKnight is shown the 24
   (`constants.MaxDAGKnightTips`) with the most blue work. After 24 picks the remaining tips are ordered by
   blue work. Virtual's parent set is trimmed so that DAGKnight over it still picks the UTXO-valid selected
   parent, which is what GHOSTDAG recolors virtual with.
5. **Coloring.** The paper does not color blocks. QDAG keeps GHOSTDAG's k-cluster coloring with the
   configured K, because blue score, blue work, the DAA, merge depth, finality and pruning are defined
   over it.
6. **Block weight.** DAGKnight counts blocks. The paper (section 5.2) relies on the difficulty adjustment
   to keep blocks comparable, and notes that variable difficulty would need explicit weights. QDAG
   validates every header's difficulty against the DAA from genesis, but a private chain whose own DAA
   window has adapted to a smaller hashrate produces blocks at the full rate. Within the rank window
   DAGKnight weighs those blocks equally with honest ones. This has not been analyzed.
7. **Two notions of "heavier" remain.** Pruning proofs and the headers-proof IBD trigger compare blue
   work, while the chain inside the rank window follows DAGKnight. The two can disagree on a fork both
   shallow enough for DAGKnight and deep enough for a proof.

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
- ResolveVirtual accepted a pending tip only if it beat virtual's selected parent in a pairwise DAGKnight
  comparison. Pairwise choices are not transitive: three tips can each beat another, and the resolve cycled
  forever. It now verifies the first usable tip in a DAGKnight total order over the tips.

## Tests

`ghostdag_kcluster_test.go` (production GHOSTDAG against brute-force oracles), `dagknight_equivalence_test.go`
(LCA, partitions, tie-breaking, UMC voting against the paper's recursion), `ghostdag_test.go` (fixtures), and
`consensusstatemanager/virtual_selected_parent_dagknight_test.go` (virtual's selected parent is UTXO-valid
and is DAGKnight's choice among its parents), and
`TestVirtualSelectedParentIsDAGKnightsValidChoiceOnRandomDAGs` (on random DAGs with invalid blocks, deferred
virtual updates and chunked resolves, every completed update ends on DAGKnight's choice among all blocks that
are not disqualified, and that choice is UTXO-valid). Pending blocks are candidates in that reference.
DAGKnight counts them as votes, and adding one can change which of two valid blocks it prefers.
