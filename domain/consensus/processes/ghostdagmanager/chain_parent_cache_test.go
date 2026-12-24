package ghostdagmanager

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// TestChooseSelectedParentCached checks that a kept chain-parent choice equals a fresh one, that it is answered for the
// same blocks in any order, and that ClearPersistentLCACache drops it with the common ancestors.
func TestChooseSelectedParentCached(t *testing.T) {
	d := newGDTestDAG(1, 18)
	d.gm.committedChainParentCache = newCommittedChainParentCache(2)
	a := d.addBlock(t, d.genesis)
	b := d.addBlock(t, d.genesis)
	c := d.addBlock(t, a)
	e := d.addBlock(t, b)
	f := d.addBlock(t, c)

	want, err := d.gm.ChooseSelectedParent(nil, e, f)
	if err != nil {
		t.Fatal(err)
	}
	for _, blocks := range [][]*externalapi.DomainHash{{e, f}, {f, e}} {
		got, err := d.gm.ChooseSelectedParentCached(nil, blocks...)
		if err != nil {
			t.Fatal(err)
		}
		if !got.Equal(want) {
			t.Fatalf("cached choice is %s, want %s", got, want)
		}
	}
	if count := len(d.gm.committedChainParentCache.choices); count != 1 {
		t.Fatalf("the cache holds %d choices for one set of blocks", count)
	}

	for _, blocks := range [][]*externalapi.DomainHash{{a, b}, {c, e}, {b, c}} {
		if _, err := d.gm.ChooseSelectedParentCached(nil, blocks...); err != nil {
			t.Fatal(err)
		}
	}
	if count := len(d.gm.committedChainParentCache.choices); count != 2 {
		t.Fatalf("the cache holds %d choices, its capacity is 2", count)
	}
	if _, ok := d.gm.committedChainParentCache.get(newChainParentMemoKey([]*externalapi.DomainHash{e, f})); ok {
		t.Fatal("the oldest choice was not evicted")
	}

	d.gm.ClearPersistentLCACache()
	if count := len(d.gm.committedChainParentCache.choices); count != 0 {
		t.Fatalf("the cache holds %d choices after it was cleared", count)
	}
}
