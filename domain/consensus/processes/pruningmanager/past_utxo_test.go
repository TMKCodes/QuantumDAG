package pruningmanager

import (
	"encoding/binary"
	"math/rand"
	"runtime"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
)

type utxoSet = map[externalapi.DomainOutpoint]externalapi.UTXOEntry

// diffChain is a chain of blocks 0 to length, each the UTXO diff child of the one before. The last one's diff is
// relative to virtual.
type diffChain struct {
	model.UTXODiffStore
	length int
	diff   func(index int) externalapi.UTXODiff
}

func chainBlock(index int) *externalapi.DomainHash {
	var hash [externalapi.DomainHashSize]byte
	binary.LittleEndian.PutUint64(hash[:], uint64(index))
	return externalapi.NewDomainHashFromByteArray(&hash)
}

func chainIndex(blockHash *externalapi.DomainHash) int {
	return int(binary.LittleEndian.Uint64(blockHash.ByteSlice()))
}

func (c *diffChain) UTXODiff(_ model.DBReader, _ *model.StagingArea, blockHash *externalapi.DomainHash) (externalapi.UTXODiff, error) {
	return c.diff(chainIndex(blockHash)), nil
}

func (c *diffChain) HasUTXODiffChild(_ model.DBReader, _ *model.StagingArea, blockHash *externalapi.DomainHash) (bool, error) {
	return chainIndex(blockHash) < c.length, nil
}

func (c *diffChain) UTXODiffChild(_ model.DBReader, _ *model.StagingArea, blockHash *externalapi.DomainHash) (*externalapi.DomainHash, error) {
	return chainBlock(chainIndex(blockHash) + 1), nil
}

type virtualSet struct {
	model.ConsensusStateStore
	set utxoSet
}

func (v *virtualSet) LookupUTXOByOutpointWithoutPopulatingCache(_ model.DBReader, _ *model.StagingArea,
	outpoint *externalapi.DomainOutpoint,
) (externalapi.UTXOEntry, bool, error) {
	entry, ok := v.set[*outpoint]
	return entry, ok, nil
}

func pastUTXOTestOutpoint(i int) externalapi.DomainOutpoint {
	var id [externalapi.DomainHashSize]byte
	binary.LittleEndian.PutUint64(id[:], uint64(i))
	return externalapi.DomainOutpoint{TransactionID: *externalapi.NewDomainTransactionIDFromByteArray(&id)}
}

// TestTakeHeldInPastUTXOMatchesTheSet walks random chains in which coins are created, spent, created again and
// restamped, and compares the answer for every outpoint with the first block's actual set.
func TestTakeHeldInPastUTXOMatchesTheSet(t *testing.T) {
	const outpointCount, chainLength = 60, 12
	for seed := range int64(200) {
		rng := rand.New(rand.NewSource(seed))
		sets := make([]utxoSet, chainLength+2) // The last one is virtual's.
		sets[0] = utxoSet{}
		for i := range outpointCount / 2 {
			sets[0][pastUTXOTestOutpoint(i)] = utxo.NewUTXOEntry(1, diffTestScript, true, 0)
		}
		for i := 1; i < len(sets); i++ {
			sets[i] = utxoSet{}
			for outpoint, entry := range sets[i-1] {
				sets[i][outpoint] = entry
			}
			for range 15 {
				outpoint := pastUTXOTestOutpoint(rng.Intn(outpointCount))
				if rng.Intn(2) == 0 {
					delete(sets[i], outpoint)
				} else {
					sets[i][outpoint] = utxo.NewUTXOEntry(1, diffTestScript, true, uint64(i))
				}
			}
		}
		diffs := make([]externalapi.UTXODiff, chainLength+1)
		for i := range diffs {
			toAdd, toRemove := exactSetDiff(sets[i+1], sets[i])
			diff, err := utxo.NewUTXODiffFromCollections(utxo.NewUTXOCollection(toAdd), utxo.NewUTXOCollection(toRemove))
			if err != nil {
				t.Fatalf("NewUTXODiffFromCollections: %+v", err)
			}
			diffs[i] = diff
		}
		pm := &pruningManager{
			utxoDiffStore:       &diffChain{length: chainLength, diff: func(i int) externalapi.UTXODiff { return diffs[i] }},
			consensusStateStore: &virtualSet{set: sets[len(sets)-1]},
		}

		outpoints := map[externalapi.DomainOutpoint]struct{}{}
		for i := range outpointCount {
			outpoints[pastUTXOTestOutpoint(i)] = struct{}{}
		}
		held, err := pm.takeHeldInPastUTXO(model.NewStagingArea(), chainBlock(0), outpoints)
		if err != nil {
			t.Fatalf("takeHeldInPastUTXO: %+v", err)
		}
		if len(outpoints) != 0 {
			t.Fatalf("seed %d: %d outpoints were not answered", seed, len(outpoints))
		}
		requireSameEntries(t, "held", utxo.NewUTXOCollection(held), sets[0])
	}
}

// TestTakeHeldInPastUTXOKeepsNoDiffs pins that the walk's memory does not grow with the number of diffs. Holding on to
// them ran a testnet node out of memory.
func TestTakeHeldInPastUTXOKeepsNoDiffs(t *testing.T) {
	const chainLength, entriesPerDiff = 1000, 500 // About 120 MB of decoded diffs in total.
	liveHeap := func() uint64 {
		runtime.GC()
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		return stats.HeapAlloc
	}

	before, peak := liveHeap(), uint64(0)
	chain := &diffChain{length: chainLength}
	chain.diff = func(index int) externalapi.UTXODiff {
		if index%100 == 99 {
			peak = max(peak, liveHeap())
		}
		toAdd := make(utxoSet, entriesPerDiff)
		for i := range entriesPerDiff {
			toAdd[pastUTXOTestOutpoint(1+index*entriesPerDiff+i)] = utxo.NewUTXOEntry(1, diffTestScript, false, uint64(index))
		}
		diff, err := utxo.NewUTXODiffFromCollections(utxo.NewUTXOCollection(toAdd), utxo.NewUTXOCollection(utxoSet{}))
		if err != nil {
			t.Fatalf("NewUTXODiffFromCollections: %+v", err)
		}
		return diff
	}
	pm := &pruningManager{utxoDiffStore: chain, consensusStateStore: &virtualSet{}}

	// No diff mentions this outpoint, so the walk goes all the way.
	outpoints := map[externalapi.DomainOutpoint]struct{}{pastUTXOTestOutpoint(0): {}}
	if _, err := pm.takeHeldInPastUTXO(model.NewStagingArea(), chainBlock(0), outpoints); err != nil {
		t.Fatalf("takeHeldInPastUTXO: %+v", err)
	}
	if peak == 0 {
		t.Fatal("the walk did not reach the diffs that measure memory")
	}
	if peak > before+10<<20 {
		t.Fatalf("the live heap grew by %d MB during the walk", (peak-before)>>20)
	}
}
