package dagtest

import (
	"testing"

	"github.com/QuantumDAG/QDAG/domain/dagconfig"
)

// TestGenesisHashes pins the genesis blocks: another one changes the DAG of every test that uses a fixed seed.
func TestGenesisHashes(t *testing.T) {
	for _, test := range []struct {
		params   dagconfig.Params
		expected string
	}{
		{MainnetParams(), "47cd3d24eddf1add6612083a9d1e8fb0eabd2850efa7741c1c4b180207067d94"},
		{TestnetParams(), "7deeb412be6d47cbde7373019b09c8ef6cea01946c0b2ef21668fa7c65047c0f"},
	} {
		if got := test.params.GenesisHash.String(); got != test.expected {
			t.Errorf("the genesis of %s is %s, want %s", test.params.Name, got, test.expected)
		}
	}
}
