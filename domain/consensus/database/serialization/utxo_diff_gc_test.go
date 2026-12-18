package serialization

import (
	"runtime"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/util/memory"
)

// TestUTXODiffItemsInOffHeapBuffersSurviveGC checks that a diff converted into off-heap buffers - the
// way utxoDiffStore serializes every diff it writes - still marshals to its own contents after the
// collector has run. The buffers hold the only references to the items, and the collector does not
// see them, so items that were not retained were freed and reused: MarshalVT then crashed, or wrote
// another object's bytes into the database.
func TestUTXODiffItemsInOffHeapBuffersSurviveGC(t *testing.T) {
	const count = 300
	toAdd := make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry, count)
	toRemove := make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry, count)
	for i := range count {
		var id externalapi.DomainTransactionID
		toAdd[externalapi.DomainOutpoint{TransactionID: id, Index: uint32(i)}] = utxo.NewUTXOEntry(uint64(i+1),
			&externalapi.ScriptPublicKey{Script: []byte{0x51, byte(i)}, Version: 0}, false, uint64(i+100))
		toRemove[externalapi.DomainOutpoint{TransactionID: id, Index: uint32(count + i)}] = utxo.NewUTXOEntry(
			uint64(count+i+1), &externalapi.ScriptPublicKey{Script: []byte{0x52, byte(i)}, Version: 0}, true,
			uint64(count+i+100))
	}
	diff, err := utxo.NewUTXODiffFromCollections(utxo.NewUTXOCollection(toAdd), utxo.NewUTXOCollection(toRemove))
	if err != nil {
		t.Fatal(err)
	}

	toAddBuffer, err := memory.Malloc[*DbUtxoCollectionItem](1)
	if err != nil {
		t.Fatal(err)
	}
	toRemoveBuffer, err := memory.Malloc[*DbUtxoCollectionItem](1)
	if err != nil {
		t.Fatal(err)
	}
	dbDiff, toAddBuffer, toRemoveBuffer, err := UTXODiffToDBUTXODiff(diff, toAddBuffer, toRemoveBuffer)
	defer memory.Free(toAddBuffer)
	defer memory.Free(toRemoveBuffer)
	if err != nil {
		t.Fatal(err)
	}

	collectAndReuseFreedMemory()

	serialized, err := dbDiff.MarshalVT()
	if err != nil {
		t.Fatal(err)
	}
	decoded := &DbUtxoDiff{}
	err = decoded.UnmarshalVT(serialized)
	if err != nil {
		t.Fatal(err)
	}
	roundTripped, err := DBUTXODiffToUTXODiff(decoded)
	if err != nil {
		t.Fatal(err)
	}
	requireSameCollection(t, "toAdd", roundTripped.ToAdd(), toAdd)
	requireSameCollection(t, "toRemove", roundTripped.ToRemove(), toRemove)
}

func requireSameCollection(t *testing.T, name string, got externalapi.UTXOCollection,
	want map[externalapi.DomainOutpoint]externalapi.UTXOEntry,
) {
	t.Helper()
	if got.Len() != len(want) {
		t.Fatalf("%s has %d entries after GC, want %d", name, got.Len(), len(want))
	}
	for outpoint, wantEntry := range want {
		gotEntry, ok := got.Get(&outpoint)
		if !ok || !gotEntry.Equal(wantEntry) {
			t.Fatalf("%s entry for %s is wrong after GC", name, outpoint)
		}
	}
}

// collectAndReuseFreedMemory runs the collector and then allocates over what it freed. Freed memory keeps
// its old contents until something reuses it, so without the second step a pointer the collector could
// not see still read back correctly.
func collectAndReuseFreedMemory() {
	runtime.GC()
	runtime.GC()
	garbage := make([][]byte, 0, 1<<15)
	for range cap(garbage) {
		chunk := make([]byte, 48)
		for i := range chunk {
			chunk[i] = 0xa5
		}
		garbage = append(garbage, chunk)
	}
	runtime.KeepAlive(garbage)
}
