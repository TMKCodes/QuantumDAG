package consensus_test

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/pkg/errors"
)

// laggingProofConfig is mainnet with depths small enough to prune quickly. Test blocks have random proof of work
// values instead of ones below a target, so blocks spread over the levels at MaxBlockLevel 255.
func laggingProofConfig() *consensus.Config {
	cfg := &consensus.Config{Params: dagconfig.MainnetParams}
	cfg.SkipProofOfWork = true
	cfg.FinalityDuration = 60 * cfg.TargetTimePerBlock
	cfg.MergeDepth = 60
	cfg.K = 3
	cfg.MergeSetSizeLimit = 12
	cfg.PruningProofM = 10
	cfg.MaxBlockLevel = 255
	return cfg
}

func newLaggingProofConsensus(t *testing.T, cfg *consensus.Config, name string) testapi.TestConsensus {
	t.Helper()
	tc, teardown, err := consensus.NewFactory().NewTestConsensus(cfg, name)
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	t.Cleanup(func() { teardown(false) })
	return tc
}

// mineRounds mines rounds of 1 to width parallel blocks on all tips and returns the blocks in order.
func mineRounds(t *testing.T, tc testapi.TestConsensus, random *rand.Rand, rounds, width int) []*externalapi.DomainBlock {
	t.Helper()
	var blocks []*externalapi.DomainBlock
	for range rounds {
		tips, err := tc.Tips()
		if err != nil {
			t.Fatalf("Tips: %+v", err)
		}
		for range 1 + random.Intn(width) {
			hash, _, err := tc.AddBlock(tips[:min(len(tips), 10)], nil, nil)
			if err != nil {
				t.Fatalf("AddBlock: %+v", err)
			}
			block, _, err := tc.GetBlock(hash)
			if err != nil {
				t.Fatalf("GetBlock: %+v", err)
			}
			blocks = append(blocks, block)
		}
	}
	return blocks
}

func movedPruningPoint(t *testing.T, tc testapi.TestConsensus) *externalapi.DomainHash {
	t.Helper()
	pruningPoint, err := tc.PruningPoint()
	if err != nil {
		t.Fatalf("PruningPoint: %+v", err)
	}
	if pruningPoint.Equal(dagconfig.MainnetParams.GenesisHash) {
		t.Fatalf("the pruning point did not move")
	}
	return pruningPoint
}

// TestLaggingNodeAcceptsProofOfItsOwnChain pins that a node whose pruning point has moved, and which then stopped
// for longer than the pruning depth, accepts a proof of the chain it was on. Proof levels used to cover only
// their last 2m blocks. When nearly every block was level 0, the proof shared nothing with such a node's DAG,
// and it could never sync again. MaxBlockLevel 225 is that case here: about no test block is above level 0.
func TestLaggingNodeAcceptsProofOfItsOwnChain(t *testing.T) {
	for _, test := range []struct{ width, maxBlockLevel int }{{1, 255}, {3, 255}, {1, 225}, {3, 225}} {
		width := test.width
		t.Run(fmt.Sprintf("width %d, max level %d", width, test.maxBlockLevel), func(t *testing.T) {
			t.Parallel()
			cfg := laggingProofConfig()
			cfg.MaxBlockLevel = test.maxBlockLevel
			syncer := newLaggingProofConsensus(t, cfg, fmt.Sprintf("LaggingSyncer%d_%d", width, test.maxBlockLevel))
			blocks := mineRounds(t, syncer, rand.New(rand.NewSource(int64(width))), 2400/(1+width), width)
			proof, err := syncer.BuildPruningPointProof()
			if err != nil {
				t.Fatalf("BuildPruningPointProof: %+v", err)
			}
			syncerPruningPoint := movedPruningPoint(t, syncer)

			lagging := newLaggingProofConsensus(t, cfg, fmt.Sprintf("Lagging%d_%d", width, test.maxBlockLevel))
			inserted := 0
			for _, percent := range []int{40, 60, 75} {
				for ; inserted < len(blocks)*percent/100; inserted++ {
					if err := lagging.ValidateAndInsertBlock(blocks[inserted], true, true); err != nil {
						t.Fatalf("ValidateAndInsertBlock: %+v", err)
					}
				}
				if movedPruningPoint(t, lagging).Equal(syncerPruningPoint) {
					t.Fatalf("the node with %d%% of the blocks does not lag", percent)
				}
				if err := lagging.ValidatePruningPointProof(proof); err != nil {
					t.Errorf("a node with %d%% of the blocks refused the proof of its own chain: %v", percent, err)
				}
			}

			// The other way round the proof is of an older state and must not replace the newer one.
			oldProof, err := lagging.BuildPruningPointProof()
			if err != nil {
				t.Fatalf("BuildPruningPointProof: %+v", err)
			}
			if err := syncer.ValidatePruningPointProof(oldProof); !errors.Is(err, ruleerrors.ErrPruningProofInsufficientBlueWork) {
				t.Errorf("a proof of an older pruning point: expected ErrPruningProofInsufficientBlueWork, got %v", err)
			}
		})
	}
}

// TestShorterRivalProofIsRefused pins that a proof of a chain that leaves this node's chain at genesis and has
// less work does not replace it.
func TestShorterRivalProofIsRefused(t *testing.T) {
	cfg := laggingProofConfig()
	node := newLaggingProofConsensus(t, cfg, "RivalNode")
	mineRounds(t, node, rand.New(rand.NewSource(1)), 900, 1)
	movedPruningPoint(t, node)

	rival := newLaggingProofConsensus(t, cfg, "RivalChain")
	// A width of 2 makes its blocks differ from the node's.
	mineRounds(t, rival, rand.New(rand.NewSource(2)), 350, 2)
	movedPruningPoint(t, rival)
	proof, err := rival.BuildPruningPointProof()
	if err != nil {
		t.Fatalf("BuildPruningPointProof: %+v", err)
	}
	if err := node.ValidatePruningPointProof(proof); !errors.Is(err, ruleerrors.ErrPruningProofInsufficientBlueWork) {
		t.Errorf("expected ErrPruningProofInsufficientBlueWork, got %v", err)
	}
}

// TestProofLevelsMustBeLinked pins that a level without the block at depth m of the level above is refused. The
// validator used to look for that block in the level above itself, where it always is.
func TestProofLevelsMustBeLinked(t *testing.T) {
	cfg := laggingProofConfig()
	syncer := newLaggingProofConsensus(t, cfg, "LinkedSyncer")
	mineRounds(t, syncer, rand.New(rand.NewSource(1)), 900, 1)
	fresh := newLaggingProofConsensus(t, cfg, "LinkedFresh")
	proof, err := syncer.BuildPruningPointProof()
	if err != nil {
		t.Fatalf("BuildPruningPointProof: %+v", err)
	}
	if err := fresh.ValidatePruningPointProof(proof); err != nil {
		t.Fatalf("a fresh node refused an honest proof: %+v", err)
	}

	const enoughForTheLevelAlone = 25 // over 2m
	level0 := proof.Headers[0]
	if len(level0) <= enoughForTheLevelAlone {
		t.Fatalf("level 0 has only %d headers", len(level0))
	}
	cut := &externalapi.PruningPointProof{Headers: append([][]externalapi.BlockHeader{}, proof.Headers...)}
	cut.Headers[0] = level0[len(level0)-enoughForTheLevelAlone:]
	if err := fresh.ValidatePruningPointProof(cut); !errors.Is(err, ruleerrors.ErrPruningProofMissingBlockAtDepthMFromNextLevel) {
		t.Errorf("expected ErrPruningProofMissingBlockAtDepthMFromNextLevel, got %v", err)
	}
}
