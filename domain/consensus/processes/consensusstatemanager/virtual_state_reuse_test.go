package consensusstatemanager_test

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/testapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
)

// TestVirtualStateReuseMatchesFullResolution inserts the same blocks into a node that resolves a block
// with virtual's past by taking over virtual's stored state and into one that calculates every block's
// past UTXO, and checks that the two store exactly the same thing: every block's status, acceptance
// data, multiset and UTXO diff, and virtual's UTXO set. The rounds of sibling blocks give both cases:
// the first block of a round has virtual's parents, its siblings do not.
func TestVirtualStateReuseMatchesFullResolution(t *testing.T) {
	setup, timed := mineInsertThroughputBlocks(t, 40, 12, 3)
	blocks := append(append([]*externalapi.DomainBlock(nil), setup...), timed...)

	reusing, teardownReusing := newInsertThroughputConsensus(t, "reusing")
	defer teardownReusing(false)
	calculating, teardownCalculating := newInsertThroughputConsensus(t, "calculating")
	defer teardownCalculating(false)
	calculating.ConsensusStateManager().SetVirtualStateReuse(false)

	for i, block := range blocks {
		for _, tc := range []testapi.TestConsensus{reusing, calculating} {
			if err := tc.ValidateAndInsertBlock(block.Clone(), true, true); err != nil {
				t.Fatalf("inserting block %d: %+v", i, err)
			}
		}
	}
	if reused := reusing.ConsensusStateManager().VirtualStateReuses(); reused == 0 {
		t.Fatalf("no block was resolved from virtual's state")
	} else {
		t.Logf("%d of %d blocks resolved from virtual's state", reused, len(blocks))
	}
	if reused := calculating.ConsensusStateManager().VirtualStateReuses(); reused != 0 {
		t.Fatalf("%d blocks were resolved from virtual's state with the reuse turned off", reused)
	}

	stagingArea := model.NewStagingArea()
	for _, block := range blocks {
		hash := consensushashing.BlockHash(block)
		reusingStatus, err := reusing.BlockStatusStore().Get(reusing.DatabaseContext(), stagingArea, hash)
		if err != nil {
			t.Fatalf("status of %s: %+v", hash, err)
		}
		calculatingStatus, err := calculating.BlockStatusStore().Get(calculating.DatabaseContext(), stagingArea, hash)
		if err != nil {
			t.Fatalf("status of %s: %+v", hash, err)
		}
		if reusingStatus != calculatingStatus {
			t.Fatalf("block %s: status %s with the reuse, %s without", hash, reusingStatus, calculatingStatus)
		}
		if reusingStatus != externalapi.StatusUTXOValid {
			continue
		}

		reusingAcceptance, err := reusing.AcceptanceDataStore().Get(reusing.DatabaseContext(), stagingArea, hash)
		if err != nil {
			t.Fatalf("acceptance data of %s: %+v", hash, err)
		}
		calculatingAcceptance, err := calculating.AcceptanceDataStore().Get(calculating.DatabaseContext(), stagingArea, hash)
		if err != nil {
			t.Fatalf("acceptance data of %s: %+v", hash, err)
		}
		if !reusingAcceptance.Equal(calculatingAcceptance) {
			t.Fatalf("block %s: acceptance data differs", hash)
		}

		reusingMultiset, err := reusing.MultisetStore().Get(reusing.DatabaseContext(), stagingArea, hash)
		if err != nil {
			t.Fatalf("multiset of %s: %+v", hash, err)
		}
		calculatingMultiset, err := calculating.MultisetStore().Get(calculating.DatabaseContext(), stagingArea, hash)
		if err != nil {
			t.Fatalf("multiset of %s: %+v", hash, err)
		}
		if !reusingMultiset.Hash().Equal(calculatingMultiset.Hash()) {
			t.Fatalf("block %s: multiset %s with the reuse, %s without", hash, reusingMultiset.Hash(),
				calculatingMultiset.Hash())
		}

		reusingDiff, err := reusing.UTXODiffStore().UTXODiff(reusing.DatabaseContext(), stagingArea, hash)
		if err != nil {
			t.Fatalf("UTXO diff of %s: %+v", hash, err)
		}
		calculatingDiff, err := calculating.UTXODiffStore().UTXODiff(calculating.DatabaseContext(), stagingArea, hash)
		if err != nil {
			t.Fatalf("UTXO diff of %s: %+v", hash, err)
		}
		if !reusingDiff.Equal(calculatingDiff) {
			t.Fatalf("block %s: UTXO diff differs", hash)
		}
		reusingChild, err := reusing.UTXODiffStore().UTXODiffChild(reusing.DatabaseContext(), stagingArea, hash)
		if err != nil {
			t.Fatalf("UTXO diff child of %s: %+v", hash, err)
		}
		calculatingChild, err := calculating.UTXODiffStore().UTXODiffChild(calculating.DatabaseContext(), stagingArea, hash)
		if err != nil {
			t.Fatalf("UTXO diff child of %s: %+v", hash, err)
		}
		if (reusingChild == nil) != (calculatingChild == nil) ||
			(reusingChild != nil && !reusingChild.Equal(calculatingChild)) {
			t.Fatalf("block %s: UTXO diff child %v with the reuse, %v without", hash, reusingChild, calculatingChild)
		}
	}

	reusingVirtual := virtualUTXOSet(t, reusing)
	calculatingVirtual := virtualUTXOSet(t, calculating)
	if len(reusingVirtual) != len(calculatingVirtual) {
		t.Fatalf("virtual's UTXO set has %d entries with the reuse, %d without", len(reusingVirtual),
			len(calculatingVirtual))
	}
	for outpoint, entry := range reusingVirtual {
		other, ok := calculatingVirtual[outpoint]
		if !ok || !entry.Equal(other) {
			t.Fatalf("virtual's UTXO set differs at %s", outpoint)
		}
	}
}
