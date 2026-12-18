package flowcontext

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
)

// insertingConsensus is knownBlocksConsensus that accepts the blocks inserted into it, recording whether each
// insertion asked to update virtual.
type insertingConsensus struct {
	knownBlocksConsensus
	insertedWithVirtualUpdate map[externalapi.DomainHash]bool
}

func (c insertingConsensus) ValidateAndInsertBlock(block *externalapi.DomainBlock, updateVirtual bool, _ bool) error {
	hash := consensushashing.BlockHash(block)
	c.blocks[*hash] = block
	c.insertedWithVirtualUpdate[*hash] = updateVirtual
	return nil
}

type insertingDomain struct {
	knownBlocksDomain
	consensus insertingConsensus
}

func (d insertingDomain) Consensus() externalapi.Consensus { return d.consensus }

// TestUnorphanBlocksWithKnownParents pins the sweep IBD runs once virtual is resolved. IBD inserts blocks
// without updating virtual and leaves their orphan children waiting, since unorphaning one then made consensus
// resolve everything IBD had inserted so far. The sweep must release every orphan whose parents are now in the
// DAG with their bodies, and the orphans built on those, and keep the ones still missing a parent.
func TestUnorphanBlocksWithKnownParents(t *testing.T) {
	parent := testBlock()
	parentHash := consensushashing.BlockHash(parent)
	child := testBlock(parentHash)
	childHash := consensushashing.BlockHash(child)
	grandchild := testBlock(childHash)
	grandchildHash := consensushashing.BlockHash(grandchild)
	missingHash := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{7})
	stillOrphan := testBlock(missingHash)
	stillOrphanHash := consensushashing.BlockHash(stillOrphan)

	consensus := insertingConsensus{
		knownBlocksConsensus: knownBlocksConsensus{
			blocks:     map[externalapi.DomainHash]*externalapi.DomainBlock{},
			headerOnly: map[externalapi.DomainHash]bool{},
		},
		insertedWithVirtualUpdate: map[externalapi.DomainHash]bool{},
	}
	f := New(nil, insertingDomain{consensus: consensus}, nil, nil, nil)

	// The grandchild is added first, so the sweep meets it before its parent at least some of the time.
	for _, orphan := range []*externalapi.DomainBlock{grandchild, child, stillOrphan} {
		added, err := f.AddOrphan(orphan)
		if err != nil {
			t.Fatalf("AddOrphan: %+v", err)
		}
		if !added {
			t.Fatalf("AddOrphan refused %s", consensushashing.BlockHash(orphan))
		}
	}

	// IBD inserts the parent without updating virtual, and does not unorphan its children.
	consensus.blocks[*parentHash] = parent

	unorphaned, err := f.UnorphanBlocksWithKnownParents()
	if err != nil {
		t.Fatalf("UnorphanBlocksWithKnownParents: %+v", err)
	}
	if len(unorphaned) != 2 {
		t.Fatalf("unorphaned %d blocks, want the child and the grandchild", len(unorphaned))
	}
	for _, hash := range []*externalapi.DomainHash{childHash, grandchildHash} {
		if f.IsOrphan(hash) {
			t.Fatalf("%s is still an orphan", hash)
		}
		if updateVirtual, ok := consensus.insertedWithVirtualUpdate[*hash]; !ok || !updateVirtual {
			t.Fatalf("%s was not inserted with a virtual update (inserted: %t)", hash, ok)
		}
	}
	if !f.IsOrphan(stillOrphanHash) {
		t.Fatalf("the orphan whose parent is still missing was released")
	}
	if _, inserted := consensus.insertedWithVirtualUpdate[*stillOrphanHash]; inserted {
		t.Fatalf("the orphan whose parent is still missing was inserted")
	}
}
