package consensusstatemanager_test

import (
	"fmt"
	"math/rand"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database/serialization"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
)

// TestStaleVirtualSelectedParentLeavesVerdictsUnchanged gives a peer, again and again, virtual's
// GHOSTDAG data as it was before the last block moved virtual's selected parent, in its cache, and
// requires it to reach the miner's verdict on every block and the miner's virtual UTXO set.
//
// That record is what an unlocked GetVirtualInfo could leave in the cache: read from the database just
// before a commit, added to the cache just after. resolveSingleBlockStatus used virtual's selected
// parent as the root of the UTXO diff chain, so with the previous selected tip it wired the next block's
// diff to a block that was no longer the root and left a second root that was never rebased. The peer
// then disqualified 86 to 138 of the 150 blocks the miner accepted. The lock is back on the readers;
// this pins that the diff chain no longer depends on virtual's record being current at all, since the
// root is found by following diff children (utxoDiffRoot).
func TestStaleVirtualSelectedParentLeavesVerdictsUnchanged(t *testing.T) {
	// Small caches, so filling the GHOSTDAG cache to evict virtual's entry is cheap.
	t.Setenv("QDAG_LARGE_CACHE_DIVISOR", "100000")
	for dagSeed := int64(1); dagSeed <= 3; dagSeed++ {
		t.Run(fmt.Sprintf("dag-seed-%d", dagSeed), func(t *testing.T) {
			miner, teardownMiner := newArrivalOrderConsensus(t, fmt.Sprintf("stale_miner_%d", dagSeed))
			defer teardownMiner(false)
			blocks := buildArrivalOrderDAG(t, miner, rand.New(rand.NewSource(dagSeed)), 150, 8, 25, 10, 0.2)
			minerVerdicts := resolvedVerdicts(t, miner, blocks)

			peer, teardownPeer := newArrivalOrderConsensus(t, fmt.Sprintf("stale_peer_%d", dagSeed))
			defer teardownPeer(false)
			rng := rand.New(rand.NewSource(dagSeed * 77))
			staleRecords := 0
			for i, block := range blocks {
				var before *externalapi.BlockGHOSTDAGData
				if i > 0 {
					var err error
					before, err = peer.GHOSTDAGDataStore().Get(peer.DatabaseContext(), model.NewStagingArea(),
						model.VirtualBlockHash, false)
					if err != nil {
						t.Fatalf("virtual's GHOSTDAG data: %+v", err)
					}
				}
				if err := peer.ValidateAndInsertBlock(block.Clone(), true, true); err != nil {
					t.Fatalf("inserting block %d: %+v", i, err)
				}
				if before == nil {
					continue
				}
				after, err := peer.GHOSTDAGDataStore().Get(peer.DatabaseContext(), model.NewStagingArea(),
					model.VirtualBlockHash, false)
				if err != nil {
					t.Fatalf("virtual's GHOSTDAG data: %+v", err)
				}
				if !after.SelectedParent().Equal(before.SelectedParent()) && rng.Intn(2) == 0 {
					cacheStaleVirtualGHOSTDAGData(t, peer.GHOSTDAGDataStore(), before, rng)
					staleRecords++
				}
			}
			if staleRecords == 0 {
				t.Fatalf("virtual's selected parent never moved, so nothing was tested")
			}

			peerVerdicts := resolvedVerdicts(t, peer, blocks)
			stored := storedStatuses(t, peer, blocks)
			for _, block := range blocks {
				hash := *consensushashing.BlockHash(block)
				if peerVerdicts[hash] != minerVerdicts[hash] {
					t.Fatalf("after %d stale records, block %s is %s on the miner but %s on the peer",
						staleRecords, &hash, minerVerdicts[hash], peerVerdicts[hash])
				}
				if status, ok := stored[hash]; ok && status != minerVerdicts[hash] {
					t.Fatalf("after %d stale records, block %s is %s on the miner but the peer stored %s",
						staleRecords, &hash, minerVerdicts[hash], status)
				}
			}
			if peerUTXOSet, minerUTXOSet := virtualUTXOSetHash(t, peer), virtualUTXOSetHash(t, miner); !peerUTXOSet.Equal(minerUTXOSet) {
				t.Fatalf("after %d stale records, the peer's virtual UTXO set hashes to %s, the miner's to %s",
					staleRecords, peerUTXOSet, minerUTXOSet)
			}
		})
	}
}

// cacheStaleVirtualGHOSTDAGData leaves stale in store's cache as virtual's GHOSTDAG data. It fills the
// cache with unrelated entries until virtual's is evicted, then answers virtual's next read, a cache
// miss, with stale - the read an unlocked caller made before a commit and cached after it.
func cacheStaleVirtualGHOSTDAGData(t *testing.T, store model.GHOSTDAGDataStore, stale *externalapi.BlockGHOSTDAGData,
	rng *rand.Rand,
) {
	t.Helper()
	serialized, err := serialization.BlockGHOSTDAGDataToDBBlockGHOSTDAGData(stale).MarshalVT()
	if err != nil {
		t.Fatalf("MarshalVT: %+v", err)
	}
	filler := &constantReader{value: serialized}
	for batch := 1024; batch <= 1<<22; batch *= 2 {
		for range batch {
			var hash [externalapi.DomainHashSize]byte
			rng.Read(hash[:])
			if _, err := store.Get(filler, model.NewStagingArea(), externalapi.NewDomainHashFromByteArray(&hash), false); err != nil {
				t.Fatalf("filling the cache: %+v", err)
			}
		}
		virtualRead := &constantReader{value: serialized}
		if _, err := store.Get(virtualRead, model.NewStagingArea(), model.VirtualBlockHash, false); err != nil {
			t.Fatalf("reading virtual's GHOSTDAG data: %+v", err)
		}
		if virtualRead.reads > 0 {
			return
		}
	}
	t.Fatalf("virtual's GHOSTDAG data never left the cache")
}

// constantReader answers every Get with the same value.
type constantReader struct {
	value []byte
	reads int
}

func (r *constantReader) Get(model.DBKey) ([]byte, error) {
	r.reads++
	return r.value, nil
}

func (r *constantReader) Has(model.DBKey) (bool, error) { return true, nil }

func (r *constantReader) Cursor(model.DBBucket) (model.DBCursor, error) {
	return nil, fmt.Errorf("constantReader has no cursor")
}
