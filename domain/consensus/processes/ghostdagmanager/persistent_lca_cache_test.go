package ghostdagmanager

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// TestPersistentLCACacheFollowsReplacedGHOSTDAGData pins why consensus clears the persistent LCA cache around
// an insertion with trusted data. That insertion replaces the GHOSTDAG data of header-only proof blocks with the
// syncer's, which can change their selected parents; the cache keeps the meeting point it computed from the
// data it replaced until it is cleared, and after the clear it follows the new data.
func TestPersistentLCACacheFollowsReplacedGHOSTDAGData(t *testing.T) {
	d := newGDTestDAG(1, 18)
	a := d.addBlock(t, d.genesis)
	b := d.addBlock(t, d.genesis)
	c := d.addBlock(t, a, b)
	other := b
	if d.gd[*c].SelectedParent().Equal(b) {
		other = a
	}
	tip := d.addBlock(t, other)

	before, err := d.gm.chainMeetingPoint(nil, c, tip, newDAGKnightMemo())
	if err != nil {
		t.Fatal(err)
	}
	if !before.Equal(d.genesis) {
		t.Fatalf("c's chain runs through the parent tip does not build on, so they meet at genesis, got %s", before)
	}

	// Adopting the syncer's GHOSTDAG data moves c's chain onto the parent tip builds on.
	data := d.gd[*c]
	d.gd[*c] = externalapi.NewBlockGHOSTDAGData(data.BlueScore(), data.BlueWork(), other,
		data.MergeSetBlues(), data.MergeSetReds(), data.BluesAnticoneSizes(), data.DynamicK())

	stale, err := d.gm.chainMeetingPoint(nil, c, tip, newDAGKnightMemo())
	if err != nil {
		t.Fatal(err)
	}
	if !stale.Equal(before) {
		t.Fatalf("expected the cache to still hold the meeting point of the replaced data; if it no longer "+
			"does, the clear around trusted-data insertion may be unnecessary (got %s)", stale)
	}

	d.gm.ClearPersistentLCACache()
	after, err := d.gm.chainMeetingPoint(nil, c, tip, newDAGKnightMemo())
	if err != nil {
		t.Fatal(err)
	}
	if !after.Equal(other) {
		t.Fatalf("after the clear, c and tip should meet at %s, the parent both chains now run through, got %s",
			other, after)
	}
}
