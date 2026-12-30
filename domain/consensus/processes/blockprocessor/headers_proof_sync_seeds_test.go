package blockprocessor_test

import (
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
)

// waitForPruningPointCommitment returns once the headers selected tip is the pruning depth above the pruning point, and
// mines blocks on all tips until then. The pruning point moves as soon as a tip is deep enough, but virtual can then
// change to a tip with a lower DAA score. No header commits to the new pruning point until the chain has grown again,
// and only in that state may the node's own list fail the check that an importing node runs.
func waitForPruningPointCommitment(t *testing.T, tc testapi.TestConsensus, pruningDepth uint64) {
	for range 100 {
		// The pruning point moves one finality interval per virtual update, so it can still be behind.
		if err := tc.UpdatePruningPointByVirtual(); err != nil {
			t.Fatalf("UpdatePruningPointByVirtual: %+v", err)
		}
		pruningPoint, err := tc.PruningPoint()
		if err != nil {
			t.Fatalf("PruningPoint: %+v", err)
		}
		tip, err := tc.GetHeadersSelectedTip()
		if err != nil {
			t.Fatalf("GetHeadersSelectedTip: %+v", err)
		}
		pruningPointHeader, err := tc.GetBlockHeader(pruningPoint)
		if err != nil {
			t.Fatalf("GetBlockHeader: %+v", err)
		}
		tipHeader, err := tc.GetBlockHeader(tip)
		if err != nil {
			t.Fatalf("GetBlockHeader: %+v", err)
		}
		isDeepEnough := tipHeader.DAAScore() >= pruningPointHeader.DAAScore()+pruningDepth
		valid, err := tc.PruningManager().ArePruningPointsInValidChain(model.NewStagingArea())
		if err != nil {
			t.Fatalf("ArePruningPointsInValidChain: %+v", err)
		}
		if valid != isDeepEnough {
			t.Fatalf("the syncer's own pruning point list: valid %t, but the tip has DAA score %d and the pruning point %d",
				valid, tipHeader.DAAScore(), pruningPointHeader.DAAScore())
		}
		if isDeepEnough {
			return
		}
		t.Logf("the tip is %d blocks short of the pruning depth", pruningPointHeader.DAAScore()+pruningDepth-tipHeader.DAAScore())
		tips, err := tc.Tips()
		if err != nil {
			t.Fatalf("Tips: %+v", err)
		}
		if _, _, err := tc.AddBlock(tips, nil, nil); err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}
	}
	t.Fatal("100 blocks did not bring the tip to the pruning depth")
}

// TestHeadersProofSyncOfSeeds syncs a node from a random wide DAG for each seed and checks both nodes' pruning point
// lists. Of the default seeds 8, 19, 30 and 46 failed in a k0 variant before offChainPruningPoint, and 32 (k6) and 34
// (k0) end while no header commits to the pruning point yet (waitForPruningPointCommitment). A change to the blocks,
// such as to the coinbase, gives every seed another DAG. QDAG_SYNC_SEEDS, a comma-separated list, replaces the seeds:
//
//	QDAG_SYNC_SEEDS=41,42,43 go test ./domain/consensus/processes/blockprocessor -run TestHeadersProofSyncOfSeeds -v
//
// About 1 in 100 k0 cases fails for reasons that come from these tiny depths. k0 with seed 69 reorganizes deeper than
// the pruning depth of 32, where a node declines to pick a pruning point. In k0 with seed 64 one block adds enough to
// the DAA score to pass two pruning points 8 apart, so no header commits to the first. On mainnet they are about 36,000
// apart and a block adds at most 161.
func TestHeadersProofSyncOfSeeds(t *testing.T) {
	seeds := os.Getenv("QDAG_SYNC_SEEDS")
	if seeds == "" {
		seeds = "8,19,30,32,34,46"
	}
	for _, variant := range []struct {
		name          string
		k0            bool
		noLaunchPhase bool
	}{{name: "k6"}, {name: "k0", k0: true}, {name: "k0-no-launch-phase", k0: true, noLaunchPhase: true}} {
		for field := range strings.SplitSeq(seeds, ",") {
			seed, err := strconv.ParseInt(strings.TrimSpace(field), 10, 64)
			if err != nil {
				t.Fatalf("QDAG_SYNC_SEEDS: %+v", err)
			}
			t.Run(fmt.Sprintf("%s/%d", variant.name, seed), func(t *testing.T) {
				cfg := &consensus.Config{Params: dagtest.MainnetParams()}
				cfg.SkipProofOfWork = true
				headersProofTestConfig(cfg)
				width := 5
				if variant.k0 {
					cfg.K, cfg.MergeSetSizeLimit, width = 0, 30, 7
				}
				if variant.noLaunchPhase {
					cfg.DeflationaryPhaseDaaScore, cfg.PreDeflationaryPhaseBaseSubsidy = 0, 0
				}
				factory := consensus.NewFactory()
				syncer, teardownSyncer, err := factory.NewTestConsensus(cfg, "SyncSeedsSyncer")
				if err != nil {
					t.Fatalf("NewTestConsensus: %+v", err)
				}
				defer teardownSyncer(false)
				buildWideDAG(t, syncer, cfg.GenesisHash, seed, width)
				waitForPruningPointCommitment(t, syncer, cfg.PruningDepth())

				syncee, teardownSyncee := syncThroughHeadersProof(t, factory, cfg, syncer, "SyncSeedsSyncee")
				defer teardownSyncee(false)
				assertSynceeMatchesSyncer(t, seed, syncer, syncee)
				valid, err := syncee.PruningManager().ArePruningPointsInValidChain(model.NewStagingArea())
				if err != nil || !valid {
					t.Errorf("the syncee's pruning point list: valid %t, error %+v", valid, err)
				}
			})
		}
	}
}

// TestPruningPointListHasEveryInterval pins that a node which resolves many blocks at once stores every pruning point
// on the way. With only the last one stored, it refused valid headers that commit to one it left out, and sent the
// incomplete list to syncing nodes.
func TestPruningPointListHasEveryInterval(t *testing.T) {
	cfg := &consensus.Config{Params: dagtest.MainnetParams()}
	cfg.SkipProofOfWork = true
	headersProofTestConfig(cfg)
	cfg.K = 0
	factory := consensus.NewFactory()
	miner, teardownMiner, err := factory.NewTestConsensus(cfg, "EveryIntervalMiner")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardownMiner(false)
	node, teardownNode, err := factory.NewTestConsensus(cfg, "EveryIntervalNode")
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardownNode(false)

	const catchUpBlocks, relayedBlocks = 150, 20
	tip := cfg.GenesisHash
	for i := range catchUpBlocks + relayedBlocks {
		hash, _, err := miner.AddBlock([]*externalapi.DomainHash{tip}, nil, nil)
		if err != nil {
			t.Fatalf("AddBlock: %+v", err)
		}
		block, _, err := miner.GetBlock(hash)
		if err != nil {
			t.Fatalf("GetBlock: %+v", err)
		}
		err = node.ValidateAndInsertBlock(block, i >= catchUpBlocks, true)
		if err != nil {
			t.Fatalf("ValidateAndInsertBlock %d: %+v", i, err)
		}
		if i == catchUpBlocks-1 {
			if err := node.ResolveVirtual(nil); err != nil {
				t.Fatalf("ResolveVirtual: %+v", err)
			}
		}
		tip = hash
	}

	want, err := miner.PruningPointHeaders()
	if err != nil {
		t.Fatalf("PruningPointHeaders: %+v", err)
	}
	got, err := node.PruningPointHeaders()
	if err != nil {
		t.Fatalf("PruningPointHeaders: %+v", err)
	}
	daaScores := func(headers []externalapi.BlockHeader) []uint64 {
		scores := make([]uint64, len(headers))
		for i, header := range headers {
			scores[i] = header.DAAScore()
		}
		return scores
	}
	if !slices.Equal(daaScores(got), daaScores(want)) {
		t.Fatalf("the pruning points of the node that caught up have DAA scores %v, those of the miner %v",
			daaScores(got), daaScores(want))
	}
	if len(want) < 5 {
		t.Fatalf("the pruning point moved only %d times", len(want)-1)
	}
}
