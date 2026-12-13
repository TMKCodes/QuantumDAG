package blockbuilder

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/muhashjournal"
)

// virtualPastIfIdentical returns virtual's stored acceptance data and multiset when they are what
// CalculatePastUTXOAndAcceptanceData would compute for the prospective block, so a template does not
// replay a merge set that virtual has already replayed.
//
// CalculatePastUTXOAndAcceptanceData(B) is a function of B's selected parent's past UTXO set, B's
// sorted merge set (whose first element is the selected parent) and B's DAA score: applyMergeSetBlocks
// reads nothing else of B (the past median time and the pov hash it is handed are ignored by
// acceptance), and calculateMultiset adds the acceptance data, stamped with that DAA score, to the
// selected parent's multiset. update_virtual stages virtual's acceptance data and multiset from that
// same call, in the same staging area as virtual's GHOSTDAG data and DAA score. So when the prospective
// block has virtual's sorted merge set and DAA score, virtual's stored values are that block's, entry
// for entry.
//
// Anything that is not plainly that case falls back to the replay: a merge set that differs in any
// member or in order, a different DAA score, a merge set containing a marker hash, stored acceptance
// data whose per-block rows are not the merge set in order (virtual's GHOSTDAG data re-staged without
// its acceptance data, as importing a pruning point does until the acceptance data is recomputed), a
// missing store entry, and an enabled MuHash journal, which records each multiset computation.
func (bb *blockBuilder) virtualPastIfIdentical(stagingArea *model.StagingArea,
	prospectiveBlockHash *externalapi.DomainHash, prospectiveDAAScore uint64,
) (externalapi.AcceptanceData, model.Multiset, bool, error) {
	if muhashjournal.Enabled() {
		return nil, nil, false, nil
	}

	prospectiveMergeSet, err := bb.ghostdagManager.GetSortedMergeSet(stagingArea, prospectiveBlockHash)
	if err != nil {
		return nil, nil, false, err
	}
	if len(prospectiveMergeSet) == 0 {
		return nil, nil, false, nil
	}
	for _, hash := range prospectiveMergeSet {
		if hash.Equal(model.VirtualGenesisBlockHash) || hash.Equal(model.VirtualBlockHash) {
			return nil, nil, false, nil
		}
	}

	virtualDAAScore, err := bb.daaBlocksStore.DAAScore(bb.databaseContext, stagingArea, model.VirtualBlockHash)
	if database.IsNotFoundError(err) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	if virtualDAAScore != prospectiveDAAScore {
		return nil, nil, false, nil
	}

	virtualMergeSet, err := bb.ghostdagManager.GetSortedMergeSet(stagingArea, model.VirtualBlockHash)
	if database.IsNotFoundError(err) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	if !externalapi.HashesEqual(prospectiveMergeSet, virtualMergeSet) {
		return nil, nil, false, nil
	}

	acceptanceData, err := bb.acceptanceDataStore.Get(bb.databaseContext, stagingArea, model.VirtualBlockHash)
	if database.IsNotFoundError(err) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	if len(acceptanceData) != len(prospectiveMergeSet) {
		return nil, nil, false, nil
	}
	for i, blockAcceptanceData := range acceptanceData {
		if blockAcceptanceData == nil || !blockAcceptanceData.BlockHash.Equal(prospectiveMergeSet[i]) {
			return nil, nil, false, nil
		}
	}

	multiset, err := bb.multisetStore.Get(bb.databaseContext, stagingArea, model.VirtualBlockHash)
	if database.IsNotFoundError(err) {
		return nil, nil, false, nil
	}
	if err != nil {
		return nil, nil, false, err
	}
	return acceptanceData, multiset, true, nil
}
