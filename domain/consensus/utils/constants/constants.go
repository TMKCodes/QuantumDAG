package constants

import (
	"math"
)

// BlockVersion is the version of every block header except the genesis blocks', which are 0. There
// is a single block version: every consensus rule applies from genesis, so no rule is selected by a
// version and there is no version schedule.
const BlockVersion uint16 = 1

const DomainHashSize = 32

var BannedAddresses = []string{
	"",
}

const (
	// MaxTransactionVersion is the current latest supported transaction version.
	MaxTransactionVersion uint16 = 0

	// MaxScriptPublicKeyVersion is the current latest supported public key script version.
	MaxScriptPublicKeyVersion uint16 = 0

	// SompiPerQuantumDAG is the number of sompi in one quantumdag (1 GDAG).
	SompiPerQuantumDAG = 100_000_000

	// MaxSompi is the maximum transaction amount allowed in sompi.
	MaxSompi = uint64(17_100_000_000 * SompiPerQuantumDAG)

	// MaxTxInSequenceNum is the maximum sequence number the sequence field
	// of a transaction input can be.
	MaxTxInSequenceNum uint64 = math.MaxUint64

	// SequenceLockTimeDisabled is a flag that if set on a transaction
	// input's sequence number, the sequence number will not be interpreted
	// as a relative locktime.
	SequenceLockTimeDisabled uint64 = 1 << 63

	// SequenceLockTimeMask is a mask that extracts the relative locktime
	// when masked against the transaction input sequence number.
	SequenceLockTimeMask uint64 = 0x00000000ffffffff

	// LockTimeThreshold is the number below which a lock time is
	// interpreted to be a DAA score.
	LockTimeThreshold = 5e11 // Tue Nov 5 00:53:20 1985 UTC

	// UnacceptedDAAScore is used to for UTXOEntries that were created by transactions in the mempool, or otherwise
	// not-yet-accepted transactions.
	UnacceptedDAAScore = math.MaxUint64

	// MaxDAGKnightTips is the maximum number of tips to pass to DAGKnight OrderDAG.
	// With O(n^2) complexity, keeping this under ~200 ensures reasonable performance.
	// 200 tips = ~20K pairwise comparisons, 500 tips = ~125K, 1000 tips = ~500K.
	MaxDAGKnightTips = 24

	// MaxOrderDAGSize is the absolute maximum number of blocks that OrderDAG will process.
	// If the input exceeds this, it will be limited by taking top blocks by blue score.
	// This prevents pathological cases where deep recursion with large sets causes slowdowns.
	MaxOrderDAGSize = 200

	// MaxKColouringSize is the maximum number of blocks for KColouring computation.
	// KColouring is recursive and expensive, so limiting its input size is critical.
	MaxKColouringSize = 100
)
