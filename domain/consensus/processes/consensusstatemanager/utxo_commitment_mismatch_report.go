package consensusstatemanager

import (
	"fmt"
	"strings"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
)

// maxReportedMultisetElements caps the element listing in a UTXO commitment mismatch report. A coinbase-only
// block has a handful of elements; a full block can have thousands, and the first ones are rarely the ones
// that differ, so the cap is generous.
const maxReportedMultisetElements = 4096

// utxoCommitmentMismatchDebugReport is the part of a halt report that lets someone find which element of the
// block's multiset differs from what its miner hashed, without access to this node's datadir:
//
//   - the selected parent's stored multiset, which the replay starts from, and its own header commitment;
//   - every element the replay removed and added, with the exact fields SerializeUTXO hashes;
//   - the same replay run again, and the replay under the other DAA-stamp rule (each output stamped with
//     the DAA score of the merge-set block that carries it), each compared with the header;
//   - where this node's virtual was, since a computation that depends on virtual is what a divergence
//     between two nodes with the same past would point to;
//   - the selected parent's past and this block's past as restored from virtual's UTXO table and the diff
//     chain, hashed element by element. A stored multiset only says the selected parent was right when it
//     was verified; this says whether the set the merge set was applied to is still that set, which is
//     what separates damage to this node's state from a miner whose state differs;
//   - every merge-set transaction this node did not accept, and why, input by input, and where each
//     input of the block's own transactions that is missing from its past came from. When the miner's
//     coinbase is short or long by whole transaction fees, these are the transactions in question.
//
// selectedParentPast and past are diffs relative to virtual's UTXO set, as resolveSingleBlockStatus holds
// them.
func (csm *consensusStateManager) utxoCommitmentMismatchDebugReport(stagingArea *model.StagingArea,
	block *externalapi.DomainBlock, blockHash, selectedParentHash *externalapi.DomainHash,
	selectedParentPast, past externalapi.UTXODiff, acceptanceData externalapi.AcceptanceData, computed model.Multiset,
) string {
	var b strings.Builder
	line := func(format string, args ...any) {
		fmt.Fprintf(&b, "\n  "+format, args...)
	}
	header := block.Header
	headerCommitment := header.UTXOCommitment()

	line("--- UTXO commitment mismatch debug ---")
	if virtualSelectedParent, err := csm.virtualSelectedParent(stagingArea); err == nil {
		line("virtual: selected parent %s", csm.describeChainBlock(stagingArea, virtualSelectedParent))
	} else {
		line("virtual: selected parent unreadable: %s", err)
	}
	if virtualDAAScore, err := csm.daaBlocksStore.DAAScore(csm.databaseContext, stagingArea, model.VirtualBlockHash); err == nil {
		line("virtual: DAA score %d", virtualDAAScore)
	}
	if tips, err := csm.consensusStateStore.Tips(stagingArea, csm.databaseContext); err == nil {
		line("virtual: %d tips", len(tips))
	}

	parentMultiset, err := csm.multisetStore.Get(csm.databaseContext, stagingArea, selectedParentHash)
	if err != nil {
		line("selected parent multiset: unreadable: %s", err)
	} else {
		parentCommitment := "unreadable"
		if parentHeader, err := csm.blockHeaderStore.BlockHeader(csm.databaseContext, stagingArea, selectedParentHash); err == nil {
			parentCommitment = parentHeader.UTXOCommitment().String()
		}
		line("selected parent multiset: stored %s, its header commitment %s", parentMultiset.Hash(), parentCommitment)
		line("selected parent multiset serialized: %x", parentMultiset.Serialize())
	}
	line("this block: header commitment %s, computed %s, block DAA score %d", headerCommitment, computed.Hash(),
		header.DAAScore())

	csm.reportMultisetElements(stagingArea, line, acceptanceData, header.DAAScore())

	if parentMultiset != nil {
		replayed := parentMultiset.Clone()
		if err := utxo.ApplyAcceptanceDataToMultiset(replayed, acceptanceData, header.DAAScore()); err != nil {
			line("replay again: failed: %s", err)
		} else {
			line("replay again (outputs stamped with this block's DAA score): %s, equals computed %t, matches header %t",
				replayed.Hash(), replayed.Hash().Equal(computed.Hash()), replayed.Hash().Equal(headerCommitment))
		}
		alternative, err := csm.replayStampedWithMergeSetBlockDAAScores(stagingArea, parentMultiset.Clone(), acceptanceData)
		if err != nil {
			line("replay with each merge-set block's own DAA score: failed: %s", err)
		} else {
			line("replay with each merge-set block's own DAA score: %s, matches header %t", alternative.Hash(),
				alternative.Hash().Equal(headerCommitment))
		}
	}

	csm.reportRestoredPasts(stagingArea, line, selectedParentHash, parentMultiset, selectedParentPast, past,
		headerCommitment, computed)
	csm.reportUnacceptedTransactions(stagingArea, line, blockHash, acceptanceData, selectedParentPast,
		header.DAAScore())
	csm.reportBlockInputsMissingFromPast(stagingArea, line, block, acceptanceData, past)
	return b.String()
}

// reportMultisetElements lists every element the replay of acceptanceData removes from and adds to a multiset,
// in the order the replay applies them, with the fields SerializeUTXO hashes.
func (csm *consensusStateManager) reportMultisetElements(stagingArea *model.StagingArea, line func(string, ...any),
	acceptanceData externalapi.AcceptanceData, daaScore uint64,
) {
	elements := 0
	for _, blockAcceptance := range acceptanceData {
		var mergedDAAScore uint64
		if mergedHeader, err := csm.blockHeaderStore.BlockHeader(csm.databaseContext, stagingArea, blockAcceptance.BlockHash); err == nil {
			mergedDAAScore = mergedHeader.DAAScore()
		}
		for position, transactionAcceptance := range blockAcceptance.TransactionAcceptanceData {
			if !transactionAcceptance.IsAccepted {
				continue
			}
			transaction := transactionAcceptance.Transaction
			transactionID := consensushashing.TransactionID(transaction)
			isCoinbase := utxo.IsAcceptedCoinbase(transaction, position)
			line("tx %s (position %d of merge-set block %s, DAA %d), coinbase %t: %d inputs, %d outputs",
				transactionID, position, blockAcceptance.BlockHash, mergedDAAScore, isCoinbase,
				len(transaction.Inputs), len(transaction.Outputs))
			for _, input := range transaction.Inputs {
				if elements == maxReportedMultisetElements {
					line("... further elements not listed (cap %d)", maxReportedMultisetElements)
					return
				}
				elements++
				entry := input.UTXOEntry
				if entry == nil {
					line("  - %s: no UTXO entry, not removed", input.PreviousOutpoint)
					continue
				}
				line("  - %s: amount %d, coinbase %t, DAA stamp %d, script %d:%x", input.PreviousOutpoint,
					entry.Amount(), entry.IsCoinbase(), entry.BlockDAAScore(), entry.ScriptPublicKey().Version,
					entry.ScriptPublicKey().Script)
			}
			for index, output := range transaction.Outputs {
				if elements == maxReportedMultisetElements {
					line("... further elements not listed (cap %d)", maxReportedMultisetElements)
					return
				}
				elements++
				line("  + %s:%d: amount %d, coinbase %t, DAA stamp %d, script %d:%x", transactionID, index,
					output.Value, isCoinbase, utxo.AcceptedUTXOBlockDAAScore(daaScore), output.ScriptPublicKey.Version,
					output.ScriptPublicKey.Script)
			}
		}
	}
	line("%d multiset elements in all", elements)
}

// replayStampedWithMergeSetBlockDAAScores replays acceptanceData onto ms with every created output stamped with the
// DAA score of the merge-set block that carries it, not the merging block's. It is not a rule; it is the one
// alternative stamping that has produced real commitment mismatches, and a match tells at once that the block's
// miner stamped that way.
func (csm *consensusStateManager) replayStampedWithMergeSetBlockDAAScores(stagingArea *model.StagingArea,
	ms model.Multiset, acceptanceData externalapi.AcceptanceData,
) (model.Multiset, error) {
	for _, blockAcceptance := range acceptanceData {
		mergedHeader, err := csm.blockHeaderStore.BlockHeader(csm.databaseContext, stagingArea, blockAcceptance.BlockHash)
		if err != nil {
			return nil, err
		}
		err = utxo.ApplyAcceptanceDataToMultiset(ms, externalapi.AcceptanceData{blockAcceptance}, mergedHeader.DAAScore())
		if err != nil {
			return nil, err
		}
	}
	return ms, nil
}
