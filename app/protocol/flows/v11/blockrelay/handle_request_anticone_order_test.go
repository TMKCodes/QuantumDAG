package blockrelay

import (
	"math/big"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
)

// TestSortHeadersTopologicallyFollowsParents pins that the anticone headers sent to a peer follow
// parent edges rather than a header field: under DAGKnight a merged parent can carry a higher DAA score
// (or blue work) than its child, and a child sent first is rejected for missing parents.
func TestSortHeadersTopologicallyFollowsParents(t *testing.T) {
	h := func(b byte) *externalapi.DomainHash {
		return externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{b})
	}
	header := func(daaScore uint64, parents ...*externalapi.DomainHash) externalapi.BlockHeader {
		return blockheader.NewImmutableBlockHeader(1, []externalapi.BlockLevelParents{parents}, &externalapi.DomainHash{},
			&externalapi.DomainHash{}, &externalapi.DomainHash{}, 0, 0, 0, daaScore, 0, big.NewInt(0), &externalapi.DomainHash{})
	}
	outside, chainParent, mergedParent, child := h(9), h(1), h(2), h(3)
	byHash := map[externalapi.DomainHash]externalapi.BlockHeader{
		*chainParent:  header(100, outside),
		*mergedParent: header(500, outside),
		*child:        header(150, chainParent, mergedParent),
	}
	for _, order := range [][]*externalapi.DomainHash{
		{child, mergedParent, chainParent},
		{mergedParent, child, chainParent},
	} {
		headers := make([]externalapi.BlockHeader, len(order))
		for i, hash := range order {
			headers[i] = byHash[*hash]
		}
		sorted := sortHeadersTopologically(order, headers)
		if len(sorted) != 3 || sorted[2] != byHash[*child] {
			t.Fatalf("from %v the child is not last", order)
		}
		if sorted[0] != byHash[*chainParent] || sorted[1] != byHash[*mergedParent] {
			t.Fatalf("from %v the parents are not in DAA score order", order)
		}
	}
}
