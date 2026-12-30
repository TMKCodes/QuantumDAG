package testutils

import (
	"slices"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig/dagtest"
)

func cloneParams(params dagconfig.Params) dagconfig.Params {
	cloned := params
	cloned.DNSSeeds = slices.Clone(params.DNSSeeds)
	return cloned
}

// ForAllNets runs the passed testFunc with all available networks
// if setDifficultyToMinumum = true - will modify the net params to have minimal difficulty, like in SimNet
func ForAllNets(t *testing.T, skipPow bool, testFunc func(*testing.T, *consensus.Config)) {
	allParams := []dagconfig.Params{
		dagtest.MainnetParams(),
		dagconfig.TestnetParams,
	}

	for _, params := range allParams {
		consensusConfig := consensus.Config{Params: cloneParams(params)}
		t.Run(consensusConfig.Name, func(t *testing.T) {
			consensusConfig.SkipProofOfWork = skipPow
			t.Logf("Running test for %s", consensusConfig.Name)
			testFunc(t, &consensusConfig)
		})
	}
}
