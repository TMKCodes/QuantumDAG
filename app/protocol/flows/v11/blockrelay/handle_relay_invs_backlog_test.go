package blockrelay

import (
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

func backlogTestInv(i int, isOrphanRoot bool) invRelayBlock {
	var hash [externalapi.DomainHashSize]byte
	hash[0], hash[1] = byte(i), byte(i>>8)
	return invRelayBlock{Hash: externalapi.NewDomainHashFromByteArray(&hash), IsOrphanRoot: isOrphanRoot}
}

func TestRelayBacklogLimit(t *testing.T) {
	for _, test := range []struct {
		targetTimePerBlock time.Duration
		want               int
	}{
		{100 * time.Millisecond, 300},
		{time.Second, 64},
		{0, 64},
	} {
		if got := relayBacklogLimit(test.targetTimePerBlock); got != test.want {
			t.Errorf("relayBacklogLimit(%s) = %d, want %d", test.targetTimePerBlock, got, test.want)
		}
	}
}

// TestSkipStaleInvsJumpsToTheNewestAnnouncement: a node that processes relay blocks slower than the
// network makes them used to work through its queued invs oldest first. Each of those blocks had its
// parents already, so none was an orphan and IBD, which only the orphan path starts, never ran; the node
// fell further behind for as long as it stayed slow. Past the backlog limit it must keep only the newest
// announcement, keeping the orphan roots it is resolving.
func TestSkipStaleInvsJumpsToTheNewestAnnouncement(t *testing.T) {
	const limit = 10

	t.Run("within the limit", func(t *testing.T) {
		flow := newRelayInvsReaderTestFlow()
		for i := 1; i < limit; i++ {
			flow.invsQueue = append(flow.invsQueue, backlogTestInv(i, false))
		}
		inv := backlogTestInv(0, false)
		if got := flow.skipStaleInvs(inv, limit); !got.Hash.Equal(inv.Hash) {
			t.Fatalf("skipped to %s with %d invs waiting, within the limit of %d", got.Hash, limit, limit)
		}
		if len(flow.invsQueue) != limit-1 {
			t.Fatalf("the queue lost invs: %d left of %d", len(flow.invsQueue), limit-1)
		}
	})

	t.Run("past the limit", func(t *testing.T) {
		flow := newRelayInvsReaderTestFlow()
		rootA, rootB := backlogTestInv(1000, true), backlogTestInv(1001, true)
		flow.invsQueue = append(flow.invsQueue, rootA)
		for i := 1; i <= limit; i++ {
			flow.invsQueue = append(flow.invsQueue, backlogTestInv(i, false))
		}
		flow.invsQueue = append(flow.invsQueue, rootB)
		for i := limit + 1; i <= limit+5; i++ {
			flow.invChan <- backlogTestInv(i, false)
		}
		newest := backlogTestInv(limit+5, false)

		got := flow.skipStaleInvs(backlogTestInv(0, false), limit)
		if !got.Hash.Equal(newest.Hash) || got.IsOrphanRoot {
			t.Fatalf("processing %s next, want the newest announcement %s", got.Hash, newest.Hash)
		}
		if len(flow.invChan) != 0 {
			t.Fatalf("%d stale announcements are still waiting in invChan", len(flow.invChan))
		}
		if len(flow.invsQueue) != 2 || !flow.invsQueue[0].Hash.Equal(rootA.Hash) ||
			!flow.invsQueue[1].Hash.Equal(rootB.Hash) {
			t.Fatalf("queue after skipping is %v, want only the orphan roots %s and %s, in order",
				flow.invsQueue, rootA.Hash, rootB.Hash)
		}
	})

	t.Run("an orphan root in hand", func(t *testing.T) {
		flow := newRelayInvsReaderTestFlow()
		for i := 1; i <= 2*limit; i++ {
			flow.invsQueue = append(flow.invsQueue, backlogTestInv(i, false))
		}
		root := backlogTestInv(1000, true)
		if got := flow.skipStaleInvs(root, limit); !got.Hash.Equal(root.Hash) {
			t.Fatalf("an orphan root was replaced by %s", got.Hash)
		}
		if len(flow.invsQueue) != 2*limit {
			t.Fatalf("resolving an orphan root dropped announcements: %d left of %d", len(flow.invsQueue), 2*limit)
		}
	})
}
