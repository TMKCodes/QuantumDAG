package dagconfig

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/util/difficulty"
)

// TestMaxBlockLevelCoversGenesisDifficulty pins that blocks mined at a network's starting difficulty spread over
// the block levels. MaxBlockLevel was 225 with a genesis target of 242 bits: one block in 200,000 was above level
// 0, pruning proofs covered only minutes of the chain, and a node that fell behind refused all of them.
func TestMaxBlockLevelCoversGenesisDifficulty(t *testing.T) {
	custom, err := testDefinition().Params()
	if err != nil {
		t.Fatalf("Params: %+v", err)
	}
	for _, params := range []*Params{
		&MainnetParams, &TestnetParams, &TestnetParamsB5, &TestnetParamsB10, &SimnetParams, &DevnetParams, custom,
	} {
		bitLen := difficulty.CompactToBig(params.GenesisBlock.Header.Bits()).BitLen()
		if params.MaxBlockLevel < bitLen {
			t.Errorf("%s: MaxBlockLevel is %d, below the %d bits of the genesis target", params.Name, params.MaxBlockLevel, bitLen)
		}
		// The stores of a level are kept under a one-byte prefix.
		if params.MaxBlockLevel > 255 {
			t.Errorf("%s: MaxBlockLevel %d does not fit a byte", params.Name, params.MaxBlockLevel)
		}
	}
}
