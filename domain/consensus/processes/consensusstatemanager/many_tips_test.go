package consensusstatemanager_test

import (
	"fmt"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
)

// TestVirtualWithMoreTipsThanOneDAGKnightChoice grows a chain beside more stale tips than one DAGKnight choice takes, so
// that virtual's selected parent comes from the tournament. Choices kept from earlier blocks must not hold virtual
// back: it has to follow every block of the chain once that wins, and dropping the kept choices must not change it.
func TestVirtualWithMoreTipsThanOneDAGKnightChoice(t *testing.T) {
	tc, teardown := newInsertThroughputConsensus(t, "node")
	defer teardown(false)
	setup, _ := mineInsertThroughputBlocks(t, 1, 1, 1)
	for _, block := range setup {
		if err := tc.ValidateAndInsertBlock(block.Clone(), true, true); err != nil {
			t.Fatalf("setup block: %+v", err)
		}
	}
	forkPoint, err := tc.GetVirtualSelectedParent()
	if err != nil {
		t.Fatalf("GetVirtualSelectedParent: %+v", err)
	}
	add := func(name string, parent *externalapi.DomainHash) *externalapi.DomainHash {
		hash, _, err := tc.AddBlock([]*externalapi.DomainHash{parent}, &externalapi.DomainCoinbaseData{
			ScriptPublicKey: setup[0].Transactions[0].Outputs[0].ScriptPublicKey, ExtraData: []byte(name),
		}, nil)
		if err != nil {
			t.Fatalf("AddBlock %s: %+v", name, err)
		}
		return hash
	}
	const staleTips = 3 * constants.MaxDAGKnightTips
	for i := range staleTips {
		add(fmt.Sprintf("stale-%d", i), forkPoint)
	}
	const chainLength = 20
	tip := forkPoint
	for i := range chainLength {
		tip = add(fmt.Sprintf("chain-%d", i), tip)
		selectedParent, err := tc.GetVirtualSelectedParent()
		if err != nil {
			t.Fatalf("GetVirtualSelectedParent: %+v", err)
		}
		if i >= chainLength/2 && !selectedParent.Equal(tip) {
			t.Fatalf("virtual's selected parent is %s after block %d of the chain, want its tip %s", selectedParent, i, tip)
		}
	}
	tips, err := tc.Tips()
	if err != nil {
		t.Fatalf("Tips: %+v", err)
	}
	if len(tips) != staleTips+1 {
		t.Fatalf("the DAG has %d tips, want %d", len(tips), staleTips+1)
	}

	tc.GHOSTDAGManager().ClearPersistentLCACache()
	if err := tc.ConsensusStateManager().RecomputeVirtual(); err != nil {
		t.Fatalf("RecomputeVirtual: %+v", err)
	}
	virtualGHOSTDAGData, err := tc.GHOSTDAGDataStore().Get(tc.DatabaseContext(), model.NewStagingArea(),
		model.VirtualBlockHash, false)
	if err != nil {
		t.Fatalf("virtual GHOSTDAG data: %+v", err)
	}
	if !virtualGHOSTDAGData.SelectedParent().Equal(tip) {
		t.Fatalf("virtual's selected parent is %s without the kept choices, want %s", virtualGHOSTDAGData.SelectedParent(), tip)
	}
}
