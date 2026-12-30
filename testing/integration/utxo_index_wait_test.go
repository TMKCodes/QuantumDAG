package integration

import (
	"bytes"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database"
)

// waitForUTXOIndex waits until a node's UTXO index has applied every virtual change so far. The index follows
// consensus through a queue, so right after a block was submitted it can still be a few blocks behind.
func waitForUTXOIndex(t *testing.T, node *appHarness) {
	t.Helper()
	// The index writes the virtual parents it is at together with the coins: their count in 8 bytes, then the hashes.
	virtualParentsKey := database.MakeBucket([]byte("")).Key([]byte("utxo-index-virtual-parents"))
	const countSize = 8
	for deadline := time.Now().Add(defaultTimeout); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		virtual, err := node.app.Domain().Consensus().GetVirtualState()
		if err != nil {
			t.Fatalf("GetVirtualState: %+v", err)
		}
		var expected []byte
		for _, parent := range virtual.ParentHashes {
			expected = append(expected, parent.ByteSlice()...)
		}
		indexed, err := node.database.Get(virtualParentsKey)
		if err != nil && !database.IsNotFoundError(err) {
			t.Fatalf("reading the virtual parents of the UTXO index: %+v", err)
		}
		if len(indexed) > countSize && bytes.Equal(indexed[countSize:], expected) {
			return
		}
	}
	t.Fatalf("the UTXO index did not catch up with consensus")
}
