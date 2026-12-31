package difficultymanager_test

import (
	"math/big"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
	"github.com/QuantumDAG/QDAG/v2/util/difficulty"
)

// TestCompressedTimestampsRaiseDifficultyAtMostFourTimes fills the first difficulty window, whose blocks all
// have genesis's difficulty, with blocks that carry the lowest timestamps the rules allow. The blocks after it
// have to be harder, but at most four times harder than the average of their window. Without the lower limit on
// the window's time span one such window made the next block thousands of times harder.
func TestCompressedTimestampsRaiseDifficultyAtMostFourTimes(t *testing.T) {
	const windowSize = 600
	consensusConfig := &consensus.Config{Params: dagtest.MainnetParams()}
	consensusConfig.SkipProofOfWork = true
	consensusConfig.DifficultyAdjustmentWindowSize = windowSize
	tc, teardown, err := consensus.NewFactory().NewTestConsensus(consensusConfig, t.Name())
	if err != nil {
		t.Fatalf("NewTestConsensus: %+v", err)
	}
	defer teardown(false)

	genesisBits := consensusConfig.GenesisBlock.Header.Bits()
	genesisTarget := difficulty.CompactToBig(genesisBits)
	tip := consensusConfig.GenesisHash
	addBlock := func() externalapi.BlockHeader {
		// BuildBlockWithParents gives a block the lowest valid timestamp.
		block, _, err := tc.BuildBlockWithParents([]*externalapi.DomainHash{tip}, nil, nil)
		if err != nil {
			t.Fatalf("BuildBlockWithParents: %+v", err)
		}
		if err := tc.ValidateAndInsertBlock(block, true, true); err != nil {
			t.Fatalf("ValidateAndInsertBlock: %+v", err)
		}
		tip = consensushashing.BlockHash(block)
		return block.Header
	}

	// Genesis is not in the window, so the first windowSize blocks all have its difficulty.
	for i := 1; i <= windowSize; i++ {
		if bits := addBlock().Bits(); bits != genesisBits {
			t.Fatalf("block %d has bits %08x before the window is full, want genesis's %08x", i, bits, genesisBits)
		}
	}

	hardestAllowed := new(big.Int).Div(genesisTarget, big.NewInt(4))
	first := addBlock().Bits()
	if want := difficulty.BigToCompact(hardestAllowed); first != want {
		t.Fatalf("the first adjusted block has bits %08x, want %08x: four times harder than genesis", first, want)
	}

	// The blocks after it keep the bound, although their timestamps stay compressed: the average of a window
	// moves only as fast as harder blocks fill it.
	for i := 0; i < windowSize/10; i++ {
		target := difficulty.CompactToBig(addBlock().Bits())
		if lowest := new(big.Int).Div(genesisTarget, big.NewInt(5)); target.Cmp(lowest) < 0 {
			t.Fatalf("adjusted block %d is more than five times harder than genesis: target %x, genesis %x",
				i+2, target, genesisTarget)
		}
	}
}
