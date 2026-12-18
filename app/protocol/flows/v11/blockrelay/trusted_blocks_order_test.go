package blockrelay

import (
	"math/big"
	"os"
	"runtime"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/util/memory"
)

func trustedBlockWithParents(nonce uint64, blueWork int64, parents ...*externalapi.DomainHash) (
	*appmessage.MsgBlockWithTrustedDataV4, *externalapi.DomainHash,
) {
	header := blockheader.NewImmutableBlockHeader(10, []externalapi.BlockLevelParents{parents},
		&externalapi.DomainHash{}, &externalapi.DomainHash{}, &externalapi.DomainHash{}, 0, 0, nonce, 0, 0,
		big.NewInt(blueWork), &externalapi.DomainHash{})
	return &appmessage.MsgBlockWithTrustedDataV4{
		Block: &appmessage.MsgBlock{Header: *appmessage.DomainBlockHeaderToBlockHeader(header)},
	}, consensushashing.HeaderHash(header)
}

func headerHashOf(block *appmessage.MsgBlockWithTrustedDataV4) *externalapi.DomainHash {
	return consensushashing.HeaderHash(appmessage.BlockHeaderToDomainBlockHeader(&block.Block.Header))
}

// TestOrderBlocksWithTrustedDataTopologically pins the syncee half of the QDAG-196 anticone order fix:
// whatever order a peer sends the pruning point anticone in, the syncee inserts every block after
// its parents, and an order that is already valid is kept as sent.
func TestOrderBlocksWithTrustedDataTopologically(t *testing.T) {
	outside := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{0xff})

	// a <- b <- c, with c also merging a, and d beside them. The blue work written in the headers
	// runs backwards, the way a peer ordering by unvalidated header claims would get it wrong.
	a, aHash := trustedBlockWithParents(1, 40, outside)
	b, bHash := trustedBlockWithParents(2, 30, aHash)
	c, _ := trustedBlockWithParents(3, 20, bHash, aHash)
	d, _ := trustedBlockWithParents(4, 10, outside)

	assertTopological := func(ordered []*appmessage.MsgBlockWithTrustedDataV4) {
		position := map[externalapi.DomainHash]int{}
		for i, block := range ordered {
			position[*headerHashOf(block)] = i
		}
		if len(position) != 4 {
			t.Fatalf("expected the 4 blocks back, got %d distinct", len(position))
		}
		for i, block := range ordered {
			for _, parent := range appmessage.BlockHeaderToDomainBlockHeader(&block.Block.Header).DirectParents() {
				if parentPosition, isInSet := position[*parent]; isInSet && parentPosition > i {
					t.Fatalf("block %s is placed before its parent %s", headerHashOf(block), parent)
				}
			}
		}
	}

	byClaimedBlueWork := []*appmessage.MsgBlockWithTrustedDataV4{d, c, b, a}
	ordered, err := orderBlocksWithTrustedDataTopologically(byClaimedBlueWork)
	if err != nil {
		t.Fatalf("orderBlocksWithTrustedDataTopologically: %v", err)
	}
	assertTopological(ordered)

	alreadyOrdered := []*appmessage.MsgBlockWithTrustedDataV4{d, a, b, c}
	ordered, err = orderBlocksWithTrustedDataTopologically(alreadyOrdered)
	if err != nil {
		t.Fatalf("orderBlocksWithTrustedDataTopologically: %v", err)
	}
	for i, block := range ordered {
		if block != alreadyOrdered[i] {
			t.Fatalf("an order that was already topological was changed at position %d", i)
		}
	}
}

// TestOrderBlocksWithTrustedDataTopologicallySurviveGC verifies that the off-heap
// hash buffer used by the ordering function remains valid across many GC cycles.
func TestOrderBlocksWithTrustedDataTopologicallySurviveGC(t *testing.T) {
	outside := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{0xff})

	// Build a larger DAG: a chain of 20 blocks plus a few independent ones.
	var blocks []*appmessage.MsgBlockWithTrustedDataV4
	var prevHash *externalapi.DomainHash = outside
	for i := 0; i < 20; i++ {
		blk, h := trustedBlockWithParents(uint64(i+1), int64(100-i), prevHash)
		blocks = append(blocks, blk)
		prevHash = h
	}
	// Add a few independent blocks.
	for i := 0; i < 5; i++ {
		blk, _ := trustedBlockWithParents(uint64(100+i), 50, outside)
		blocks = append(blocks, blk)
	}

	// Run the ordering while hammering GC.
	for range 200 {
		runtime.GC()
		ordered, err := orderBlocksWithTrustedDataTopologically(blocks)
		if err != nil {
			t.Fatalf("orderBlocksWithTrustedDataTopologically: %v", err)
		}
		if len(ordered) != len(blocks) {
			t.Fatalf("ordering returned %d blocks, want %d", len(ordered), len(blocks))
		}
		// Verify topological property each iteration.
		position := map[externalapi.DomainHash]int{}
		for i, block := range ordered {
			position[*headerHashOf(block)] = i
		}
		for i, block := range ordered {
			for _, parent := range appmessage.BlockHeaderToDomainBlockHeader(&block.Block.Header).DirectParents() {
				if parentPosition, isInSet := position[*parent]; isInSet && parentPosition > i {
					t.Fatalf("block %s placed before parent %s after GC", headerHashOf(block), parent)
				}
			}
		}
	}
}

// TestOrderBlocksWithTrustedDataTopologicallyNoLeak checks that the off-heap
// allocation is released when the function returns (defer Free).
func TestOrderBlocksWithTrustedDataTopologicallyNoLeak(t *testing.T) {
	if os.Getenv("MEMORY_ALLOCATIONS") == "" {
		t.Skip("MEMORY_ALLOCATIONS not set, skipping leak check")
	}
	t.Setenv("MEMORY_ALLOCATIONS", "1")

	outside := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{0xff})
	blk, _ := trustedBlockWithParents(1, 10, outside)
	blocks := []*appmessage.MsgBlockWithTrustedDataV4{blk}

	before := memory.LogLeaks()
	_, err := orderBlocksWithTrustedDataTopologically(blocks)
	if err != nil {
		t.Fatalf("orderBlocksWithTrustedDataTopologically: %v", err)
	}
	after := memory.LogLeaks()
	if after != before {
		t.Fatalf("memory leak detected: before=%d after=%d", before, after)
	}
}
