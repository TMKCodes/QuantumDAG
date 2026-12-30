package blockprocessor_test

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/testutils"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
)

// QDAG-196: a node that syncs through the pruning point proof rebuilds GHOSTDAG for every header above
// the imported pruning point. That rebuild used to disagree with the syncer's own GHOSTDAG, because
// header-only proof blocks were treated as pruned (the imported pruning point lost its selected
// parent and merge set) and because the pruning point anticone could arrive out of topological
// order. The syncee then colored some blocks blue that the network colored red, its blue work above
// the pruning point came out higher, selected parents flipped, and sometimes the tip's selected chain
// missed the pruning point entirely ("only share virtual genesis"). On mainnet the same thing showed
// up as a group of miners whose headers claimed blue scores exactly 5 higher than everyone else's.

// headersProofTestConfig is mainnet with depths small enough to prune quickly, and with the launch phase of the
// test networks. The seeds of these tests were chosen for the DAGs they give, those depend on block hashes, and
// each block's hash depends on its reward.
func headersProofTestConfig(cfg *consensus.Config) {
	cfg.DeflationaryPhaseDaaScore = dagconfig.TestnetParams.DeflationaryPhaseDaaScore
	cfg.PreDeflationaryPhaseBaseSubsidy = dagconfig.TestnetParams.PreDeflationaryPhaseBaseSubsidy
	const finalityDepth = 15
	cfg.FinalityDuration = time.Duration(finalityDepth) * cfg.TargetTimePerBlock
	cfg.K = 6
	cfg.MergeSetSizeLimit = 10
}

// buildWideDAG mines rounds of up to width parallel blocks on random subsets of the tips until the
// pruning point has moved for 40 rounds.
func buildWideDAG(t *testing.T, tc testapi.TestConsensus, genesis *externalapi.DomainHash, seed int64, width int) {
	rng := rand.New(rand.NewSource(seed))
	movedRounds := 0
	for round := 0; movedRounds < 40; round++ {
		if round > 3000 {
			t.Fatalf("seed %d: the pruning point never moved", seed)
		}
		tips, err := tc.Tips()
		if err != nil {
			t.Fatalf("Tips: %+v", err)
		}
		blocks := 1 + rng.Intn(width)
		for i := 0; i < blocks; i++ {
			perm := rng.Perm(len(tips))
			parents := make([]*externalapi.DomainHash, 0, width)
			for _, index := range perm[:1+rng.Intn(min(width, len(tips)))] {
				parents = append(parents, tips[index])
			}
			block, _, err := tc.BuildBlockWithParents(parents, nil, nil)
			if err != nil {
				t.Fatalf("BuildBlockWithParents: %+v", err)
			}
			err = tc.ValidateAndInsertBlock(block, true, true)
			// A random subset of the tips is not a valid parent set when its merge set, measured from the
			// parent DAGKnight selects, is over the limit. A miner's template never is; skip such a block.
			if errors.Is(err, ruleerrors.ErrViolatingMergeLimit) {
				continue
			}
			if err != nil {
				t.Fatalf("ValidateAndInsertBlock: %+v", err)
			}
		}
		err = tc.ResolveVirtual(nil)
		if err != nil {
			t.Fatalf("ResolveVirtual: %+v", err)
		}
		pruningPoint, err := tc.PruningPoint()
		if err != nil {
			t.Fatalf("PruningPoint: %+v", err)
		}
		if !pruningPoint.Equal(genesis) {
			movedRounds++
		}
	}
}

func trustedBlock(t *testing.T, syncer testapi.TestConsensus, blockHash *externalapi.DomainHash) *externalapi.BlockWithTrustedData {
	block, _, err := syncer.GetBlock(blockHash)
	if err != nil {
		t.Fatalf("GetBlock: %+v", err)
	}
	daaWindowHashes, err := syncer.BlockDAAWindowHashes(blockHash)
	if err != nil {
		t.Fatalf("BlockDAAWindowHashes: %+v", err)
	}
	ghostdagDataHashes, err := syncer.TrustedBlockAssociatedGHOSTDAGDataBlockHashes(blockHash)
	if err != nil {
		t.Fatalf("TrustedBlockAssociatedGHOSTDAGDataBlockHashes: %+v", err)
	}
	blockWithTrustedData := &externalapi.BlockWithTrustedData{Block: block}
	for i, daaBlockHash := range daaWindowHashes {
		header, err := syncer.TrustedDataDataDAAHeader(blockHash, daaBlockHash, uint64(uint(i)))
		if err != nil {
			t.Fatalf("TrustedDataDataDAAHeader: %+v", err)
		}
		blockWithTrustedData.DAAWindow = append(blockWithTrustedData.DAAWindow, header)
	}
	for _, ghostdagDataHash := range ghostdagDataHashes {
		data, err := syncer.TrustedGHOSTDAGData(ghostdagDataHash)
		if err != nil {
			t.Fatalf("TrustedGHOSTDAGData: %+v", err)
		}
		blockWithTrustedData.GHOSTDAGData = append(blockWithTrustedData.GHOSTDAGData,
			&externalapi.BlockGHOSTDAGDataHashPair{Hash: ghostdagDataHash, GHOSTDAGData: data})
	}
	return blockWithTrustedData
}

// syncThroughHeadersProof does what a headers-proof IBD does up to the UTXO set: apply the proof,
// import the pruning points, insert the pruning point and its anticone in the order the syncer
// serves them, then insert every header from the pruning point to the syncer's headers selected tip.
func syncThroughHeadersProof(t *testing.T, factory consensus.Factory, cfg *consensus.Config, syncer testapi.TestConsensus,
	name string,
) (testapi.TestConsensus, func(bool)) {
	proof, err := syncer.BuildPruningPointProof()
	if err != nil {
		t.Fatalf("BuildPruningPointProof: %+v", err)
	}
	stagingConfig := *cfg
	stagingConfig.SkipAddingGenesis = true
	syncee, teardown, err := factory.NewTestConsensus(&stagingConfig, name)
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}

	err = syncee.ApplyPruningPointProof(proof)
	if err != nil {
		t.Fatalf("ApplyPruningPointProof: %+v", err)
	}
	pruningPointHeaders, err := syncer.PruningPointHeaders()
	if err != nil {
		t.Fatalf("PruningPointHeaders: %+v", err)
	}
	err = syncee.ImportPruningPoints(pruningPointHeaders)
	if err != nil {
		t.Fatalf("ImportPruningPoints: %+v", err)
	}
	pruningPointAndItsAnticone, err := syncer.PruningPointAndItsAnticone()
	if err != nil {
		t.Fatalf("PruningPointAndItsAnticone: %+v", err)
	}
	for _, blockHash := range pruningPointAndItsAnticone {
		err = syncee.ValidateAndInsertBlockWithTrustedData(trustedBlock(t, syncer, blockHash), false)
		if err != nil {
			t.Fatalf("ValidateAndInsertBlockWithTrustedData: %+v", err)
		}
	}

	pruningPoint, err := syncer.PruningPoint()
	if err != nil {
		t.Fatalf("PruningPoint: %+v", err)
	}
	headersSelectedTip, err := syncer.GetHeadersSelectedTip()
	if err != nil {
		t.Fatalf("GetHeadersSelectedTip: %+v", err)
	}
	hashes, _, err := syncer.GetHashesBetween(pruningPoint, headersSelectedTip, math.MaxUint64, false)
	if err != nil {
		t.Fatalf("GetHashesBetween: %+v", err)
	}
	for _, blockHash := range hashes {
		info, err := syncee.GetBlockInfo(blockHash)
		if err != nil {
			t.Fatalf("GetBlockInfo: %+v", err)
		}
		if info.Exists {
			continue
		}
		header, err := syncer.GetBlockHeader(blockHash)
		if err != nil {
			t.Fatalf("GetBlockHeader: %+v", err)
		}
		err = syncee.ValidateAndInsertBlock(&externalapi.DomainBlock{Header: header}, false, true)
		if err != nil {
			t.Fatalf("ValidateAndInsertBlock header %s: %+v", blockHash, err)
		}
	}
	return syncee, teardown
}

// assertSynceeMatchesSyncer checks that the syncee colored every header above the pruning point
// exactly as the syncer did, and that the pruning point is on the syncer tip's selected chain.
func assertSynceeMatchesSyncer(t *testing.T, seed int64, syncer, syncee testapi.TestConsensus) {
	pruningPoint, err := syncer.PruningPoint()
	if err != nil {
		t.Fatalf("PruningPoint: %+v", err)
	}
	headersSelectedTip, err := syncer.GetHeadersSelectedTip()
	if err != nil {
		t.Fatalf("GetHeadersSelectedTip: %+v", err)
	}
	pruningPointAndItsAnticone, err := syncer.PruningPointAndItsAnticone()
	if err != nil {
		t.Fatalf("PruningPointAndItsAnticone: %+v", err)
	}
	trusted := make(map[externalapi.DomainHash]struct{}, len(pruningPointAndItsAnticone))
	for _, blockHash := range pruningPointAndItsAnticone {
		trusted[*blockHash] = struct{}{}
	}
	hashes, _, err := syncer.GetHashesBetween(pruningPoint, headersSelectedTip, math.MaxUint64, false)
	if err != nil {
		t.Fatalf("GetHashesBetween: %+v", err)
	}

	syncerStagingArea, synceeStagingArea := model.NewStagingArea(), model.NewStagingArea()
	mismatches := 0
	for _, blockHash := range hashes {
		if _, isTrusted := trusted[*blockHash]; isTrusted {
			continue
		}
		expected, err := syncer.GHOSTDAGDataStore().Get(syncer.DatabaseContext(), syncerStagingArea, blockHash, false)
		if err != nil {
			t.Fatalf("syncer GHOSTDAG data of %s: %+v", blockHash, err)
		}
		actual, err := syncee.GHOSTDAGDataStore().Get(syncee.DatabaseContext(), synceeStagingArea, blockHash, false)
		if err != nil {
			t.Fatalf("syncee GHOSTDAG data of %s: %+v", blockHash, err)
		}
		if expected.BlueWork().Cmp(actual.BlueWork()) == 0 && expected.BlueScore() == actual.BlueScore() &&
			expected.SelectedParent().Equal(actual.SelectedParent()) {
			continue
		}
		mismatches++
		if mismatches == 1 {
			t.Errorf("seed %d: the syncee colored %s differently from the syncer: syncer blue score %d with %d "+
				"blues and %d reds, syncee blue score %d with %d blues and %d reds (selected parent %s vs %s)",
				seed, blockHash, expected.BlueScore(), len(expected.MergeSetBlues()), len(expected.MergeSetReds()),
				actual.BlueScore(), len(actual.MergeSetBlues()), len(actual.MergeSetReds()),
				expected.SelectedParent(), actual.SelectedParent())
		}
	}
	if mismatches > 0 {
		t.Errorf("seed %d: %d of %d headers above the pruning point have different GHOSTDAG data on the syncee",
			seed, mismatches, len(hashes))
	}

	isOnChain, err := syncee.IsInSelectedParentChainOf(pruningPoint, headersSelectedTip)
	if err != nil {
		t.Fatalf("IsInSelectedParentChainOf: %+v", err)
	}
	if !isOnChain {
		t.Errorf("seed %d: on the syncee the pruning point %s is not on the selected parent chain of the syncer's "+
			"headers selected tip %s", seed, pruningPoint, headersSelectedTip)
	}
}

// TestHeadersProofSyncReproducesSyncerGHOSTDAG pins the first half of QDAG-196: with the proof headers
// no longer counted as pruned, the syncee's GHOSTDAG above the imported pruning point equals the
// syncer's. Each seed here produced a different coloring before the fix.
func TestHeadersProofSyncReproducesSyncerGHOSTDAG(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, cfg *consensus.Config) {
		if cfg.Name != dagconfig.MainnetParams.Name {
			return
		}
		headersProofTestConfig(cfg)
		factory := consensus.NewFactory()
		for _, seed := range []int64{2, 3, 4, 6} {
			syncer, teardownSyncer, err := factory.NewTestConsensus(cfg, fmt.Sprintf("HeadersProofExactSyncer%d", seed))
			if err != nil {
				t.Fatalf("NewTestConsensus: %+v", err)
			}
			buildWideDAG(t, syncer, cfg.GenesisHash, seed, 5)
			syncee, teardownSyncee := syncThroughHeadersProof(t, factory, cfg, syncer, fmt.Sprintf("HeadersProofExactSyncee%d", seed))
			assertSynceeMatchesSyncer(t, seed, syncer, syncee)
			teardownSyncee(false)
			teardownSyncer(false)
		}
	})
}

// TestHeadersProofSyncReproducesSyncerGHOSTDAGWithSmallK pins that the syncer serves GHOSTDAG data as
// deep as DAGKnight's rank window, not just K+1 chain blocks. With K below the depth of the conflicts
// around the pruning point, serving K+1 left the syncee with proof-derived data for the rest, and it
// colored blocks differently from the syncer. Each case here did before the fix.
func TestHeadersProofSyncReproducesSyncerGHOSTDAGWithSmallK(t *testing.T) {
	for _, test := range []struct {
		finalityDepth int
		seed          int64
	}{{15, 1}, {120, 5}} {
		t.Run(fmt.Sprintf("finality%d_seed%d", test.finalityDepth, test.seed), func(t *testing.T) {
			cfg := &consensus.Config{Params: dagtest.MainnetParams()}
			cfg.SkipProofOfWork = true
			headersProofTestConfig(cfg)
			cfg.FinalityDuration = time.Duration(test.finalityDepth) * cfg.TargetTimePerBlock
			cfg.K = 0
			cfg.MergeSetSizeLimit = 30
			factory := consensus.NewFactory()
			syncer, teardownSyncer, err := factory.NewTestConsensus(cfg, fmt.Sprintf("SmallKSyncer%d", test.seed))
			if err != nil {
				t.Fatalf("NewTestConsensus: %+v", err)
			}
			defer teardownSyncer(false)
			buildWideDAG(t, syncer, cfg.GenesisHash, test.seed, 7)
			syncee, teardownSyncee := syncThroughHeadersProof(t, factory, cfg, syncer,
				fmt.Sprintf("SmallKSyncee%d", test.seed))
			defer teardownSyncee(false)
			assertSynceeMatchesSyncer(t, test.seed, syncer, syncee)
		})
	}
}

// TestPruningPointAnticoneIsServedInTopologicalOrder pins the second half: the syncer serves the
// pruning point anticone parents before children, and a syncee that inserts it in the served order ends
// up with the syncer's coloring.
func TestPruningPointAnticoneIsServedInTopologicalOrder(t *testing.T) {
	testutils.ForAllNets(t, true, func(t *testing.T, cfg *consensus.Config) {
		if cfg.Name != dagconfig.MainnetParams.Name {
			return
		}
		headersProofTestConfig(cfg)
		factory := consensus.NewFactory()

		checkedPairs := 0
		for _, seed := range []int64{2, 3, 4, 6, 8} {
			syncer, teardownSyncer, err := factory.NewTestConsensus(cfg, fmt.Sprintf("AnticoneOrderSyncer%d", seed))
			if err != nil {
				t.Fatalf("NewTestConsensus: %+v", err)
			}
			buildWideDAG(t, syncer, cfg.GenesisHash, seed, 5)

			pruningPointAndItsAnticone, err := syncer.PruningPointAndItsAnticone()
			if err != nil {
				t.Fatalf("PruningPointAndItsAnticone: %+v", err)
			}
			position := make(map[externalapi.DomainHash]int, len(pruningPointAndItsAnticone))
			for i, blockHash := range pruningPointAndItsAnticone {
				position[*blockHash] = i
			}
			for i, blockHash := range pruningPointAndItsAnticone {
				header, err := syncer.GetBlockHeader(blockHash)
				if err != nil {
					t.Fatalf("GetBlockHeader: %+v", err)
				}
				for _, parent := range header.DirectParents() {
					parentPosition, isInSet := position[*parent]
					if !isInSet {
						continue
					}
					checkedPairs++
					if parentPosition > i {
						t.Errorf("seed %d: the syncer serves %s before its parent %s", seed,
							consensushashing.BlockHash(&externalapi.DomainBlock{Header: header}), parent)
					}
				}
			}

			syncee, teardownSyncee := syncThroughHeadersProof(t, factory, cfg, syncer, fmt.Sprintf("AnticoneOrderSyncee%d", seed))
			assertSynceeMatchesSyncer(t, seed, syncer, syncee)
			teardownSyncee(false)
			teardownSyncer(false)
		}
		if checkedPairs == 0 {
			t.Fatalf("no seed put a parent and its child in the pruning point anticone, so the order was never tested")
		}
	})
}

// TestSyncedNodeServesTheProofItSyncedFrom pins that a node which holds only the headers of a pruning proof below
// its pruning point can build a proof from them that other nodes accept. The levels of a proof reach back to
// blocks of the level above, so the headers a node got have to be enough to link them again.
func TestSyncedNodeServesTheProofItSyncedFrom(t *testing.T) {
	cfg := &consensus.Config{Params: dagtest.MainnetParams()}
	cfg.SkipProofOfWork = true
	headersProofTestConfig(cfg)
	cfg.PruningProofM = 10
	cfg.MaxBlockLevel = 255 // test blocks have random proof of work values, which spread over the levels here
	factory := consensus.NewFactory()
	syncer, teardownSyncer, err := factory.NewTestConsensus(cfg, "ServesProofSyncer")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardownSyncer(false)
	buildWideDAG(t, syncer, cfg.GenesisHash, 2, 3)
	syncee, teardownSyncee := syncThroughHeadersProof(t, factory, cfg, syncer, "ServesProofSyncee")
	defer teardownSyncee(false)
	fresh, teardownFresh, err := factory.NewTestConsensus(cfg, "ServesProofFresh")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardownFresh(false)

	proof, err := syncee.BuildPruningPointProof()
	if err != nil {
		t.Fatalf("BuildPruningPointProof: %+v", err)
	}
	if len(proof.Headers) == 0 || len(proof.Headers[0]) == 0 {
		t.Fatalf("the synced node built an empty proof")
	}
	if err := fresh.ValidatePruningPointProof(proof); err != nil {
		t.Errorf("a fresh node refused the proof of a synced node: %+v", err)
	}
}
