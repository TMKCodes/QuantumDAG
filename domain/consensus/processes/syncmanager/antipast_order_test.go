package syncmanager

import (
	"math/big"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/processes/ghostdagmanager"
)

// fakeGHOSTDAGDataStore serves canned GHOSTDAG data so a specific blue-work/blue-score arrangement
// can be constructed directly, without needing a DAG whose difficulty actually varies.
type fakeGHOSTDAGDataStore struct {
	data map[externalapi.DomainHash]*externalapi.BlockGHOSTDAGData
}

func (f *fakeGHOSTDAGDataStore) GetWithoutCaching(_ model.DBReader, blockHash *externalapi.DomainHash,
	isTrustedData bool,
) (*externalapi.BlockGHOSTDAGData, error) {
	return f.Get(nil, nil, blockHash, isTrustedData)
}

func (f *fakeGHOSTDAGDataStore) Get(_ model.DBReader, _ *model.StagingArea,
	blockHash *externalapi.DomainHash, _ bool,
) (*externalapi.BlockGHOSTDAGData, error) {
	return f.data[*blockHash], nil
}

func (f *fakeGHOSTDAGDataStore) Stage(*model.StagingArea, *externalapi.DomainHash, *externalapi.BlockGHOSTDAGData, bool) {
}
func (f *fakeGHOSTDAGDataStore) IsStaged(*model.StagingArea) bool { return false }
func (f *fakeGHOSTDAGDataStore) UnstageAll(*model.StagingArea)    {}
func (f *fakeGHOSTDAGDataStore) CacheLen() int                    { return len(f.data) }

// fakeDAGTopology serves canned parents.
type fakeDAGTopology struct {
	model.DAGTopologyManager
	parents map[externalapi.DomainHash][]*externalapi.DomainHash
}

func (f *fakeDAGTopology) Parents(_ *model.StagingArea, blockHash *externalapi.DomainHash) ([]*externalapi.DomainHash, error) {
	return f.parents[*blockHash], nil
}

// TestSortInTopologicalOrderFollowsParentEdges pins that the header batch order follows parent edges,
// not a per-block key.
//
// Neither blue score nor blue work is topological. Blue score counts blue blocks, so a parent off a
// long low-difficulty branch can out-score the child that merges it. Blue work was monotone only while
// the selected parent was the maximum-blue-work parent; DAGKnight picks the chain parent by rank, so a
// child can carry less blue work than a parent it merges. Ordering a batch child-first makes the
// syncing peer reject the child with ErrMissingParents and abort the IBD.
//
// Here the merged parent beats the child on both keys, and a grandchild hangs off a block outside the
// batch, so the order must come from the edges.
func TestSortInTopologicalOrderFollowsParentEdges(t *testing.T) {
	h := func(b byte) *externalapi.DomainHash {
		return externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{b})
	}
	outside, selectedParent, parent, child, grandchild, other := h(0x10), h(0x01), h(0x02), h(0x03), h(0x04), h(0x05)

	ghostdagData := func(blueScore uint64, blueWork int64) *externalapi.BlockGHOSTDAGData {
		return externalapi.NewBlockGHOSTDAGData(blueScore, big.NewInt(blueWork), nil, nil, nil, nil, 0)
	}
	store := &fakeGHOSTDAGDataStore{data: map[externalapi.DomainHash]*externalapi.BlockGHOSTDAGData{
		*selectedParent: ghostdagData(10, 100),
		*parent:         ghostdagData(50, 500),
		*child:          ghostdagData(12, 150),
		*grandchild:     ghostdagData(13, 160),
		*other:          ghostdagData(1, 1),
	}}
	topology := &fakeDAGTopology{parents: map[externalapi.DomainHash][]*externalapi.DomainHash{
		*selectedParent: {outside},
		*parent:         {outside},
		*child:          {selectedParent, parent},
		*grandchild:     {child},
		*other:          {outside},
	}}
	sm := &syncManager{
		ghostdagDataStore:  store,
		dagTopologyManager: topology,
		ghostdagManager:    ghostdagmanager.New(nil, nil, nil, nil, nil, nil, 0, nil),
	}

	for _, start := range [][]*externalapi.DomainHash{
		{grandchild, child, parent, selectedParent, other},
		{other, child, grandchild, selectedParent, parent},
		{parent, grandchild, other, child, selectedParent},
	} {
		hashes := append([]*externalapi.DomainHash(nil), start...)
		if err := sm.sortInTopologicalOrder(model.NewStagingArea(), hashes); err != nil {
			t.Fatalf("sortInTopologicalOrder failed: %v", err)
		}
		positionOf := make(map[externalapi.DomainHash]int, len(hashes))
		for i, hash := range hashes {
			positionOf[*hash] = i
		}
		for block, parents := range topology.parents {
			for _, p := range parents {
				if pos, inBatch := positionOf[*p]; inBatch && pos > positionOf[block] {
					t.Fatalf("%s (index %d) sorted before its parent %s (index %d) - a syncing peer would "+
						"reject it with ErrMissingParents", block, positionOf[block], p, pos)
				}
			}
		}
		want := []*externalapi.DomainHash{other, selectedParent, parent, child, grandchild}
		for i := range want {
			if !hashes[i].Equal(want[i]) {
				t.Fatalf("order from %v is %v, want %v: the order must not depend on the input order", start, hashes, want)
			}
		}
	}
}
