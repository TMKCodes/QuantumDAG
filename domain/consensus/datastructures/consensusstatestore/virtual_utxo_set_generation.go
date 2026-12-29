package consensusstatestore

import (
	"sync"
	"sync/atomic"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// virtualUTXOSetGeneration counts the changes of virtual's UTXO set, so that a reader without the
// consensus lock can tell whether everything it read belongs to one committed set.
//
// It moves when a change starts, before the change touches the caches or the database. The caches change
// while the transaction is still being written, so for a moment they are ahead of the database; a reader
// that saw any of that sees the moved generation afterwards.
type virtualUTXOSetGeneration struct {
	value atomic.Uint64
	// cacheFillLock keeps a generation from moving between a lock-free reader's check of it and that
	// reader's addition to the caches. Readers share it.
	cacheFillLock sync.RWMutex
}

// beginVirtualUTXOSetChange must run before anything writes to virtual's UTXO set or its caches.
func (css *consensusStateStore) beginVirtualUTXOSetChange() {
	css.virtualUTXOSetGeneration.cacheFillLock.Lock()
	defer css.virtualUTXOSetGeneration.cacheFillLock.Unlock()
	css.virtualUTXOSetGeneration.value.Add(1)
}

// VirtualUTXOSetGeneration identifies virtual's UTXO set. Read under the consensus lock, it names the
// committed set.
func (css *consensusStateStore) VirtualUTXOSetGeneration() uint64 {
	return css.virtualUTXOSetGeneration.value.Load()
}

// LookupUTXOByOutpointAtGeneration is LookupUTXOByOutpoint without a staging area, for a caller that does
// not hold the consensus lock. Its answer describes the set generation names only if
// VirtualUTXOSetGeneration still returns generation afterwards, which the caller must check once it has
// looked up everything it needs. Until then the answer, an error included, means nothing.
//
// It fills the caches as a lookup under the lock does, so that the block carrying the transaction finds
// its coins there, but only while generation is current: a coin read before a commit and cached after it
// would be served to block validation as unspent.
func (css *consensusStateStore) LookupUTXOByOutpointAtGeneration(dbContext model.DBReader,
	outpoint *externalapi.DomainOutpoint, generation uint64,
) (externalapi.UTXOEntry, bool, error) {
	if entry, found, known := css.cachedUTXO(outpoint); known {
		return entry, found, nil
	}
	entry, found, err := css.readUTXO(dbContext, outpoint)
	if err != nil {
		return nil, false, err
	}

	css.virtualUTXOSetGeneration.cacheFillLock.RLock()
	defer css.virtualUTXOSetGeneration.cacheFillLock.RUnlock()
	if css.VirtualUTXOSetGeneration() == generation {
		css.cacheUTXO(outpoint, entry, found)
	}
	return entry, found, nil
}
