package mempool

import (
	"testing"
	"time"

	"github.com/HoosatNetwork/HTND/v2/domain/dagconfig"
)

// TestExpireIntervalIsAUnitConversion pins that a mempool lifetime expressed in seconds is turned
// into the number of blocks the network actually produces in that time.
//
// The old code divided by the block rate instead of multiplying by it. That is correct at exactly
// one block per second and wrong everywhere else, and it is why compounding transactions were being
// dropped from every mempool on the network within seconds of being submitted.
func TestExpireIntervalIsAUnitConversion(t *testing.T) {
	params := dagconfig.MainnetParams
	config := DefaultConfig(&params)

	tests := []struct {
		name               string
		targetTimePerBlock time.Duration
		wantDAAScore       uint64
	}{
		// Expressed against the constant rather than as bare numbers, so this keeps pinning the
		// conversion - multiply by the block rate, do not divide by it - if the window is retuned.
		// The one block per second case is the only one the old code got right.
		{"1 block per second", time.Second, defaultTransactionExpireIntervalSeconds * 1},
		// Ten blocks per second is what the network runs.
		{"10 blocks per second", 100 * time.Millisecond, defaultTransactionExpireIntervalSeconds * 10},
		{"5 blocks per second", 200 * time.Millisecond, defaultTransactionExpireIntervalSeconds * 5},
		{"2 blocks per second", 500 * time.Millisecond, defaultTransactionExpireIntervalSeconds * 2},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			params.TargetTimePerBlock = test.targetTimePerBlock
			if got := config.transactionExpireIntervalDAAScore(); got != test.wantDAAScore {
				t.Errorf("expire interval = %d DAA score, want %d (%d seconds at %v per block)",
					got, test.wantDAAScore, config.TransactionExpireIntervalSeconds,
					test.targetTimePerBlock)
			}
		})
	}
}

// TestExpireIntervalNeverCollapsesToZero guards the degenerate case: a zero interval expires every
// transaction on the first scan.
func TestExpireIntervalNeverCollapsesToZero(t *testing.T) {
	params := dagconfig.MainnetParams
	config := DefaultConfig(&params)
	if got := config.secondsToDAAScore(0); got == 0 {
		t.Error("a zero interval would expire the whole mempool on the first scan")
	}
}
