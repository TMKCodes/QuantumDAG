package config

import "github.com/QuantumDAG/QDAG/v2/domain/dagconfig"

// The --utxo-commitment-mismatch choices.
const (
	// UTXOCommitmentMismatchHalt stops the node on a block whose computed UTXO commitment does not
	// match its header, without disqualifying the block.
	UTXOCommitmentMismatchHalt = "halt"
	// UTXOCommitmentMismatchDisqualify disqualifies such a block, and every block built on it, and
	// keeps running.
	UTXOCommitmentMismatchDisqualify = "disqualify"
)

// DefaultUTXOCommitmentMismatch is what --utxo-commitment-mismatch means on a network when it is not given.
// A halt contains a UTXO divergence - no disqualified cascade, no templates or relays on a diverged view, no
// IBD loop - and leaves the block to be verified again by a restart or an upgrade. The price is that anyone
// who mines one valid-PoW block with a wrong commitment stops every node that receives it, so only the test
// networks halt by default.
func DefaultUTXOCommitmentMismatch(params *dagconfig.Params) string {
	if params.HaltOnUTXOCommitmentMismatch {
		return UTXOCommitmentMismatchHalt
	}
	return UTXOCommitmentMismatchDisqualify
}
