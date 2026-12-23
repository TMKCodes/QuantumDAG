package config

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
)

// TestDefaultUTXOCommitmentMismatch pins that one mined block with a wrong UTXO commitment does not stop
// mainnet nodes by default, while the test networks still halt on it.
func TestDefaultUTXOCommitmentMismatch(t *testing.T) {
	for _, test := range []struct {
		params   dagconfig.Params
		expected string
	}{
		{dagconfig.MainnetParams, UTXOCommitmentMismatchDisqualify},
		{dagconfig.TestnetParams, UTXOCommitmentMismatchHalt},
		{dagconfig.TestnetParamsB5, UTXOCommitmentMismatchHalt},
		{dagconfig.TestnetParamsB10, UTXOCommitmentMismatchHalt},
		{dagconfig.SimnetParams, UTXOCommitmentMismatchHalt},
		{dagconfig.DevnetParams, UTXOCommitmentMismatchHalt},
	} {
		if got := DefaultUTXOCommitmentMismatch(&test.params); got != test.expected {
			t.Errorf("%s: expected %s, got %s", test.params.Name, test.expected, got)
		}
	}
}
