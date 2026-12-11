package syncmanager

import (
	"math/big"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
)

// fakeBlockHeaderStore serves canned headers so a specific DAA score arrangement can be constructed
// directly, without needing a DAG whose merge sets actually produce it.
type fakeBlockHeaderStore struct {
	model.BlockHeaderStore
	headers map[externalapi.DomainHash]externalapi.BlockHeader
}

func (f *fakeBlockHeaderStore) BlockHeader(_ model.DBReader, _ *model.StagingArea,
	blockHash *externalapi.DomainHash,
) (externalapi.BlockHeader, error) {
	return f.headers[*blockHash], nil
}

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
// No header field is topological under DAGKnight. A child's chain parent is chosen by rank, so the
// child can carry less blue work, blue score or DAA score than a parent it merges: DAA score counts the
// past along the child's own chain, and a merged parent off a busier branch can have seen more. Ordering
// a batch child-first makes the syncing peer reject the child with ErrMissingParents and abort the IBD.
//
// Here the merged parent beats the child on DAA score, and a grandchild hangs off a block outside the
// batch, so the order must come from the edges; DAA score, then hash, only breaks ties among ready blocks.
func TestSortInTopologicalOrderFollowsParentEdges(t *testing.T) {
	h := func(b byte) *externalapi.DomainHash {
		return externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{b})
	}
	outside, selectedParent, parent, child, grandchild, other := h(0x10), h(0x01), h(0x02), h(0x03), h(0x04), h(0x05)

	header := func(daaScore uint64) externalapi.BlockHeader {
		return blockheader.NewImmutableBlockHeader(1, nil, &externalapi.DomainHash{}, &externalapi.DomainHash{},
			&externalapi.DomainHash{}, 0, 0, 0, daaScore, 0, big.NewInt(0), &externalapi.DomainHash{})
	}
	headers := &fakeBlockHeaderStore{headers: map[externalapi.DomainHash]externalapi.BlockHeader{
		*selectedParent: header(10),
		*parent:         header(50),
		*child:          header(12),
		*grandchild:     header(13),
		*other:          header(1),
	}}
	topology := &fakeDAGTopology{parents: map[externalapi.DomainHash][]*externalapi.DomainHash{
		*selectedParent: {outside},
		*parent:         {outside},
		*child:          {selectedParent, parent},
		*grandchild:     {child},
		*other:          {outside},
	}}
	sm := &syncManager{
		blockHeaderStore:   headers,
		dagTopologyManager: topology,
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
