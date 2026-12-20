package consensusstatemanager

import (
	"slices"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/muhashjournal"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxosurvey"
)

// A block whose parents are exactly virtual's parents has virtual's past: the same selected parent,
// the same merge set, the same DAA score, and so the same accepted transactions, UTXO set and
// multiset. Miners build on their own virtual, so a block arriving at a node that saw the same tips
// usually is such a block, and resolving it computed again, transaction by transaction, the state the
// last virtual update had just computed and stored. pastUTXOFromVirtualState hands that state over
// instead: an empty diff from virtual's UTXO set, and virtual's acceptance data and multiset.
//
// The stores alone do not say the three belong together. After a pruning-point UTXO import, virtual's
// acceptance data and multiset include the pruning point's own transactions while its UTXO set does
// not. So the reuse is gated on a record that only updateVirtualWithParents stages, in the same
// staging area as the three pieces it vouches for, naming the parents, selected parent and DAA score
// they were computed for. Anything else that rewrites virtual's state clears the record.
//
// A reused state still goes through verifyUTXO against the block's own header, and if verification
// fails the block is resolved again the long way: reuse can save work but never decide a verdict.

// virtualStateRecord describes the state updateVirtualWithParents last stored for virtual, and keeps
// that state's acceptance data and multiset. The store holds acceptance data serialized, with every
// accepted transaction in full, and decoding it again cost more than half of computing it.
//
// acceptanceData is handed to every block that takes the state over without a copy: it is complete
// when recorded and nothing writes to acceptance data once applyMergeSetBlocks has built it. Staging
// keeps it without a copy too, so the record and the acceptance data store share it. The multiset is
// copied for each.
type virtualStateRecord struct {
	parents        []externalapi.DomainHash // sorted
	selectedParent externalapi.DomainHash
	daaScore       uint64
	acceptanceData externalapi.AcceptanceData
	multiset       model.Multiset
}

// newVirtualStateRecord takes ownership of acceptanceData and multiset.
func newVirtualStateRecord(parents []*externalapi.DomainHash, selectedParent *externalapi.DomainHash,
	daaScore uint64, acceptanceData externalapi.AcceptanceData, multiset model.Multiset,
) *virtualStateRecord {
	record := &virtualStateRecord{
		parents:        make([]externalapi.DomainHash, len(parents)),
		selectedParent: *selectedParent,
		daaScore:       daaScore,
		acceptanceData: acceptanceData,
		multiset:       multiset,
	}
	for i, parent := range parents {
		record.parents[i] = *parent
	}
	slices.SortFunc(record.parents, compareDomainHashes)
	return record
}

func compareDomainHashes(a, b externalapi.DomainHash) int {
	if a.Less(&b) {
		return -1
	}
	if b.Less(&a) {
		return 1
	}
	return 0
}

func (r *virtualStateRecord) hasParents(parents []*externalapi.DomainHash) bool {
	if len(parents) != len(r.parents) {
		return false
	}
	sorted := make([]externalapi.DomainHash, len(parents))
	for i, parent := range parents {
		sorted[i] = *parent
	}
	slices.SortFunc(sorted, compareDomainHashes)
	return slices.Equal(sorted, r.parents)
}

// virtualStateShard stages a change to the record; Commit publishes it with the state it describes.
type virtualStateShard struct {
	csm    *consensusStateManager
	mutex  sync.Mutex
	staged bool
	record *virtualStateRecord
}

func (s *virtualStateShard) Commit(model.DBTransaction) error {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.staged {
		s.csm.committedVirtualState.Store(s.record)
	}
	return nil
}

func (csm *consensusStateManager) virtualStateShard(stagingArea *model.StagingArea) *virtualStateShard {
	return stagingArea.GetOrCreateShard(csm.virtualStateShardID, func() model.StagingShard {
		return &virtualStateShard{csm: csm}
	}).(*virtualStateShard)
}

// stageVirtualState records, in stagingArea, the state virtual's acceptance data, multiset and UTXO
// set describe; nil says they describe no state this record can vouch for.
func (csm *consensusStateManager) stageVirtualState(stagingArea *model.StagingArea, record *virtualStateRecord) {
	shard := csm.virtualStateShard(stagingArea)
	shard.mutex.Lock()
	defer shard.mutex.Unlock()
	shard.staged = true
	shard.record = record
}

func (csm *consensusStateManager) virtualState(stagingArea *model.StagingArea) *virtualStateRecord {
	shard := csm.virtualStateShard(stagingArea)
	shard.mutex.Lock()
	defer shard.mutex.Unlock()
	if shard.staged {
		return shard.record
	}
	return csm.committedVirtualState.Load()
}

// pastUTXOFromVirtualState returns virtual's stored state as blockHash's past UTXO (a diff from
// virtual's UTXO set), acceptance data and multiset when blockHash has virtual's past, and ok=false
// otherwise.
func (csm *consensusStateManager) pastUTXOFromVirtualState(stagingArea *model.StagingArea,
	blockHash *externalapi.DomainHash, blockGHOSTDAGData *externalapi.BlockGHOSTDAGData,
) (pastUTXO externalapi.UTXODiff, acceptanceData externalapi.AcceptanceData, multiset model.Multiset, ok bool,
	err error,
) {
	// The MuHash journal and the UTXO survey exist to record what resolving a block computes, block by
	// block; a node running either does the computation.
	if csm.virtualStateReuseDisabled || muhashjournal.Enabled() || utxosurvey.Enabled() {
		return nil, nil, nil, false, nil
	}
	record := csm.virtualState(stagingArea)
	if record == nil || blockGHOSTDAGData.SelectedParent() == nil ||
		!blockGHOSTDAGData.SelectedParent().Equal(&record.selectedParent) {
		return nil, nil, nil, false, nil
	}
	parents, err := csm.dagTopologyManager.Parents(stagingArea, blockHash)
	if err != nil {
		return nil, nil, nil, false, err
	}
	if !record.hasParents(parents) {
		return nil, nil, nil, false, nil
	}
	// The DAA score stamps every UTXO entry the merge set creates. It follows from the parents, and the
	// header's is checked against them, but the stamp is what the reused state was built with, so it is
	// compared as well.
	header, err := csm.blockHeaderStore.BlockHeader(csm.databaseContext, stagingArea, blockHash)
	if err != nil {
		if database.IsNotFoundError(err) {
			return nil, nil, nil, false, nil
		}
		return nil, nil, nil, false, err
	}
	if header.DAAScore() != record.daaScore {
		return nil, nil, nil, false, nil
	}
	if record.acceptanceData == nil || record.multiset == nil {
		return nil, nil, nil, false, nil
	}
	csm.virtualStateReuses.Add(1)
	return utxo.NewUTXODiff(), record.acceptanceData, record.multiset.Clone(), true, nil
}
