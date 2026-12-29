package pruningmanager

import (
	"math"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/pkg/errors"
)

// addAcceptedOutpoints adds to created every outpoint an accepted transaction in acceptanceData creates.
func addAcceptedOutpoints(created map[externalapi.DomainOutpoint]struct{}, acceptanceData externalapi.AcceptanceData) error {
	for _, blockAcceptanceData := range acceptanceData {
		for _, transactionAcceptanceData := range blockAcceptanceData.TransactionAcceptanceData {
			if !transactionAcceptanceData.IsAccepted {
				continue
			}
			transaction := transactionAcceptanceData.Transaction
			transactionID := consensushashing.TransactionID(transaction)
			for i := range transaction.Outputs {
				if i > math.MaxUint32 {
					return errors.Errorf("output index %d cannot be represented as uint32", i)
				}
				created[externalapi.DomainOutpoint{TransactionID: *transactionID, Index: uint32(i)}] = struct{}{}
			}
		}
	}
	return nil
}

// reconcileReplayWithPreviousSet turns a diff built by replaying acceptance data from an empty diff into the diff
// from the previous pruning point's UTXO set, which is what calculateDiffBetweenPreviousAndCurrentPruningPoints
// derives from the stored UTXO diffs.
//
// A replay that starts from nothing cannot see the coins the previous set already holds. That matters only for an
// outpoint the replay creates while the previous set holds it - a byte-identical coinbase accepted again after the
// previous pruning point, which restamps the coin with the new merging block's DAA score:
//
//   - still held at the current pruning point: the replay has toAdd(new) and no removal of the old entry. The bucket
//     happens to end up right, because the put overwrites, but the old entry never leaves the multiset.
//   - spent later in the range: the spend cancels the replay's toAdd(new), so the replay records nothing, and the
//     spent coin stays in the served set.
//
// Both need toRemove(previous entry), which is what the diff-chain walk produces. An outpoint the replay already
// removed was spent from the previous set before it was created again, so the replay has it right.
//
// heldBefore holds the outpoints the replay creates that the previous set holds, with the previous set's entries.
func reconcileReplayWithPreviousSet(replay externalapi.UTXODiff,
	heldBefore map[externalapi.DomainOutpoint]externalapi.UTXOEntry,
) (externalapi.UTXODiff, error) {
	toAdd, err := collectionToMap(replay.ToAdd())
	if err != nil {
		return nil, err
	}
	toRemove, err := collectionToMap(replay.ToRemove())
	if err != nil {
		return nil, err
	}

	for outpoint, previousEntry := range heldBefore {
		if _, removed := toRemove[outpoint]; removed {
			continue
		}
		if added, ok := toAdd[outpoint]; ok && added.Equal(previousEntry) {
			// Created again exactly as it was: no change at all.
			delete(toAdd, outpoint)
			continue
		}
		toRemove[outpoint] = previousEntry
	}

	return utxo.NewUTXODiffFromCollections(utxo.NewUTXOCollection(toAdd), utxo.NewUTXOCollection(toRemove))
}

func collectionToMap(collection externalapi.UTXOCollection) (map[externalapi.DomainOutpoint]externalapi.UTXOEntry, error) {
	result := make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry, collection.Len())
	iterator := collection.Iterator()
	defer iterator.Close()
	for ok := iterator.First(); ok; ok = iterator.Next() {
		outpoint, entry, err := iterator.Get()
		if err != nil {
			return nil, err
		}
		result[*outpoint] = entry
	}
	return result, nil
}

// takeHeldInPastUTXO returns which of outpoints blockHash's past UTXO set holds, with their entries there. It empties
// outpoints as it finds the answers, so that the two never hold the same millions of outpoints at once.
//
// It sees the set the way consensus restores it (restorePastUTXO), and so the way the diff-chain walk does: virtual's
// UTXO set with the UTXO diffs on the way back along UTXODiffChild applied, blockHash's own last. The last diff that
// mentions an outpoint decides it, and that is the first one met when walking from blockHash to virtual. So each diff
// is needed only while it is looked at. All of them used to be loaded, to be accumulated from virtual's end: on a
// testnet with full blocks that is over a hundred thousand diffs, which took 17 GB and ended in the node running out
// of memory.
func (pm *pruningManager) takeHeldInPastUTXO(stagingArea *model.StagingArea, blockHash *externalapi.DomainHash,
	outpoints map[externalapi.DomainOutpoint]struct{},
) (map[externalapi.DomainOutpoint]externalapi.UTXOEntry, error) {
	held := make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry)
	for current := blockHash; len(outpoints) > 0; {
		diff, err := pm.utxoDiffStore.UTXODiff(pm.databaseContext, stagingArea, current)
		if err != nil {
			return nil, err
		}
		err = takeMentioned(outpoints, diff, held)
		if err != nil {
			return nil, err
		}
		hasChild, err := pm.utxoDiffStore.HasUTXODiffChild(pm.databaseContext, stagingArea, current)
		if err != nil {
			return nil, err
		}
		if !hasChild {
			break
		}
		current, err = pm.utxoDiffStore.UTXODiffChild(pm.databaseContext, stagingArea, current)
		if err != nil {
			return nil, err
		}
	}

	// No diff mentions the rest, so they are as virtual has them.
	for outpoint := range outpoints {
		entry, ok, err := pm.consensusStateStore.LookupUTXOByOutpointWithoutPopulatingCache(
			pm.databaseContext, stagingArea, &outpoint)
		if err != nil {
			return nil, err
		}
		if ok {
			held[outpoint] = entry
		}
		delete(outpoints, outpoint)
	}
	return held, nil
}

// takeMentioned removes the outpoints that diff mentions from outpoints, and adds those it adds to held.
func takeMentioned(outpoints map[externalapi.DomainOutpoint]struct{}, diff externalapi.UTXODiff,
	held map[externalapi.DomainOutpoint]externalapi.UTXOEntry,
) error {
	// toAdd first: a restamped coin is in both, and the set holds the toAdd entry.
	toAdd := diff.ToAdd().Iterator()
	defer toAdd.Close()
	for ok := toAdd.First(); ok; ok = toAdd.Next() {
		outpoint, entry, err := toAdd.Get()
		if err != nil {
			return err
		}
		if _, ok := outpoints[*outpoint]; ok {
			held[*outpoint] = entry
			delete(outpoints, *outpoint)
		}
	}
	toRemove := diff.ToRemove().Iterator()
	defer toRemove.Close()
	for ok := toRemove.First(); ok; ok = toRemove.Next() {
		outpoint, _, err := toRemove.Get()
		if err != nil {
			return err
		}
		delete(outpoints, *outpoint)
	}
	return nil
}
