package rpccontext

import (
	"runtime"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/utxoindex"
	"github.com/QuantumDAG/QDAG/v2/util/memory"
)

// freshVirtual answers with a newly allocated entry for every outpoint, as consensus does when it
// decodes virtual's own copy, and counts the entries the collector reclaims.
type freshVirtual struct {
	finalized *atomic.Int32
}

func (v freshVirtual) GetVirtualUTXOEntries(outpoints []*externalapi.DomainOutpoint, _ time.Duration) (
	[]externalapi.UTXOEntry, []*externalapi.DomainHash, bool, error,
) {
	entries := make([]externalapi.UTXOEntry, len(outpoints))
	for i := range outpoints {
		entry := utxo.NewUTXOEntry(uint64(i+1), &externalapi.ScriptPublicKey{Script: []byte{0x51}}, false, 1)
		runtime.SetFinalizer(entry, func(externalapi.UTXOEntry) { v.finalized.Add(1) })
		entries[i] = entry
	}
	return entries, nil, true, nil
}

// TestFilterRetainsVirtualEntriesInOffHeapBuffer pins that the entries the filter writes into pairs
// stay alive while pairs lives in an off-heap block. The block is invisible to the collector, so when
// it held the only reference to consensus's entries they were freed while the RPC still read them.
// Finalizers detect the reclaim directly: reading freed memory back can succeed by luck.
func TestFilterRetainsVirtualEntriesInOffHeapBuffer(t *testing.T) {
	const count = 64
	var finalized atomic.Int32

	buffer, err := memory.Malloc[utxoindex.UTXOPair](count)
	if err != nil {
		t.Fatalf("Malloc: %+v", err)
	}
	defer memory.Free(buffer)
	script := &externalapi.ScriptPublicKey{Script: []byte{0x51}}
	pairs := buffer.Slice()[:0]
	for i := range count {
		pairs = append(pairs, utxoindex.UTXOPair{Outpoint: testOutpoint(byte(i)), Entry: utxo.NewUTXOEntry(0, script, false, 0)})
		buffer.Retain(pairs[i].Entry)
	}

	kept, withheld, _, err := FilterUTXOPairsAgainstVirtual(freshVirtual{finalized: &finalized}, pairs, nil, buffer)
	if err != nil {
		t.Fatalf("FilterUTXOPairsAgainstVirtual: %+v", err)
	}
	if withheld != 0 || len(kept) != count {
		t.Fatalf("kept %d and withheld %d, want all %d kept", len(kept), withheld, count)
	}

	for range 3 {
		runtime.GC()
	}
	if n := finalized.Load(); n != 0 {
		t.Fatalf("the collector reclaimed %d of the %d entries the off-heap buffer still holds", n, count)
	}
	for i, pair := range kept {
		if pair.Entry.Amount() != uint64(i+1) {
			t.Fatalf("pair %d carries amount %d, want %d", i, pair.Entry.Amount(), i+1)
		}
	}
	runtime.KeepAlive(buffer)
}
