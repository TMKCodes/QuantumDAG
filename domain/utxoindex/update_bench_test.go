package utxoindex

import (
	"encoding/binary"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database/binaryserialization"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	consensusutxo "github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/db/database/pebble"
)

// loadShapedChangeSets drives an index the way 2,500 tx/s of single-address load does: every change set spends
// spendPerSet coins the index holds and creates twice as many, all on one script. It returns a function that builds
// the next change set.
type loadShapedChangeSets struct {
	script *externalapi.ScriptPublicKey
	live   []externalapi.DomainOutpoint
	next   uint64
	parent uint64
}

func (l *loadShapedChangeSets) newOutpoint() externalapi.DomainOutpoint {
	var id [externalapi.DomainHashSize]byte
	binary.LittleEndian.PutUint64(id[:], l.next)
	binary.LittleEndian.PutUint64(id[8:], l.next*0x9e3779b97f4a7c15)
	l.next++
	return externalapi.DomainOutpoint{TransactionID: *externalapi.NewDomainTransactionIDFromByteArray(&id)}
}

func (l *loadShapedChangeSets) entry(outpoint externalapi.DomainOutpoint) externalapi.UTXOEntry {
	return consensusutxo.NewUTXOEntry(1000+uint64(outpoint.TransactionID.ByteArray()[0]), l.script, false, 100)
}

func (l *loadShapedChangeSets) changeSet(tb testing.TB, spendPerSet int) *externalapi.VirtualChangeSet {
	toRemove := make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry, spendPerSet)
	toAdd := make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry, 2*spendPerSet)
	for range spendPerSet {
		last := len(l.live) - 1
		pick := int(l.next*2654435761) % len(l.live)
		outpoint := l.live[pick]
		l.live[pick] = l.live[last]
		l.live = l.live[:last]
		toRemove[outpoint] = l.entry(outpoint)
	}
	for range 2 * spendPerSet {
		outpoint := l.newOutpoint()
		toAdd[outpoint] = l.entry(outpoint)
		l.live = append(l.live, outpoint)
	}
	diff, err := consensusutxo.NewUTXODiffFromCollections(
		consensusutxo.NewUTXOCollection(toAdd), consensusutxo.NewUTXOCollection(toRemove))
	if err != nil {
		tb.Fatalf("NewUTXODiffFromCollections: %s", err)
	}
	l.parent++
	var parent [externalapi.DomainHashSize]byte
	binary.LittleEndian.PutUint64(parent[:], l.parent)
	return &externalapi.VirtualChangeSet{
		VirtualUTXODiff: diff,
		VirtualParents:  []*externalapi.DomainHash{externalapi.NewDomainHashFromByteArray(&parent)},
	}
}

// newLoadedPebbleIndex opens an index on a pebble database holding preload coins of one script.
func newLoadedPebbleIndex(tb testing.TB, preload int) (*UTXOIndex, *loadShapedChangeSets) {
	tb.Helper()
	db, err := pebble.NewPebbleDB(tb.TempDir(), 256)
	if err != nil {
		tb.Fatalf("NewPebbleDB: %s", err)
	}
	tb.Cleanup(func() { db.Close() })
	if err := db.Put(circulatingSupplyKey, binaryserialization.SerializeUint64(0)); err != nil {
		tb.Fatalf("initializing circulating supply: %s", err)
	}
	index := &UTXOIndex{store: newUTXOIndexStore(db)}
	load := &loadShapedChangeSets{script: testScript()}
	const step = 10_000
	for done := 0; done < preload; done += step {
		pairs := make([]*externalapi.OutpointAndUTXOEntryPair, 0, step)
		for range step {
			outpoint := load.newOutpoint()
			load.live = append(load.live, outpoint)
			pairs = append(pairs, &externalapi.OutpointAndUTXOEntryPair{Outpoint: &outpoint, UTXOEntry: load.entry(outpoint)})
		}
		if err := index.store.addAndCommitOutpoints(pairs); err != nil {
			tb.Fatalf("preloading: %s", err)
		}
	}
	index.fastUpdates.Store(true)
	return index, load
}

// BenchmarkUpdateLoadShaped measures applying one block's worth of 2,500 tx/s single-address load to the index:
// 250 coins spent and 500 created per change set, against an index already holding 200,000 coins of the script.
func BenchmarkUpdateLoadShaped(b *testing.B) {
	index, load := newLoadedPebbleIndex(b, 200_000)
	noListeners := func() bool { return false }
	b.ResetTimer()
	for range b.N {
		b.StopTimer()
		changeSet := load.changeSet(b, 250)
		b.StartTimer()
		if _, err := index.Update(changeSet, noListeners); err != nil {
			b.Fatalf("Update: %s", err)
		}
	}
}
