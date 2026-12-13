package consensusstatemanager

import (
	"fmt"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionhelper"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
)

// maxReportedUnacceptedTransactions caps how many unaccepted merge-set transactions a halt report spells out.
// Copies of a transaction the pass already accepted and coinbases off the selected chain are only counted, so
// what is left is the handful that decides a fee or an output the miner saw differently.
const maxReportedUnacceptedTransactions = 512

// passTransaction is one merge-set transaction's place in the acceptance pass.
type passTransaction struct {
	id       *externalapi.DomainTransactionID
	block    *externalapi.DomainHash
	position int
	sequence int
	accepted bool
}

func (p passTransaction) String() string {
	return fmt.Sprintf("tx %s (position %d of merge-set block %s)", p.id, p.position, p.block)
}

// restoredPastLookup is one outpoint as a past restored relative to virtual holds it. entry is the past's own
// entry and is nil when the past does not hold the coin; virtualEntry is then virtual's entry, if virtual has one.
type restoredPastLookup struct {
	entry        externalapi.UTXOEntry
	virtualEntry externalapi.UTXOEntry
}

// lookupInRestoredPast resolves outpoint against past, a diff relative to virtual's UTXO set, by the rules
// populateTransactionWithUTXOEntriesFromVirtualOrDiff applies: the diff's additions, then its removals, then
// virtual's table.
func (csm *consensusStateManager) lookupInRestoredPast(stagingArea *model.StagingArea, past externalapi.UTXODiff,
	outpoint *externalapi.DomainOutpoint,
) (restoredPastLookup, error) {
	if entry, ok := past.ToAdd().Get(outpoint); ok {
		return restoredPastLookup{entry: entry}, nil
	}
	virtualEntry, inVirtual, err := csm.consensusStateStore.LookupUTXOByOutpoint(csm.databaseContext, stagingArea, outpoint)
	if err != nil {
		return restoredPastLookup{}, err
	}
	if !inVirtual {
		return restoredPastLookup{}, nil
	}
	if past.ToRemove().Contains(outpoint) {
		return restoredPastLookup{virtualEntry: virtualEntry}, nil
	}
	return restoredPastLookup{entry: virtualEntry}, nil
}

func describeUTXOEntry(entry externalapi.UTXOEntry) string {
	return fmt.Sprintf("amount %d, coinbase %t, DAA stamp %d", entry.Amount(), entry.IsCoinbase(), entry.BlockDAAScore())
}

// mergeSetOutputCreators maps every output any merge-set transaction creates, accepted or not, to the transaction
// that creates it. A transaction carried by several merge-set blocks is credited to the copy that was accepted, or
// to the first copy when none was.
func mergeSetOutputCreators(acceptanceData externalapi.AcceptanceData) map[externalapi.DomainOutpoint]passTransaction {
	creators := make(map[externalapi.DomainOutpoint]passTransaction)
	sequence := 0
	for _, blockAcceptance := range acceptanceData {
		for position, transactionAcceptance := range blockAcceptance.TransactionAcceptanceData {
			transaction := transactionAcceptance.Transaction
			record := passTransaction{
				id:       consensushashing.TransactionID(transaction),
				block:    blockAcceptance.BlockHash,
				position: position,
				sequence: sequence,
				accepted: transactionAcceptance.IsAccepted,
			}
			sequence++
			for index := range transaction.Outputs {
				outpoint := externalapi.DomainOutpoint{TransactionID: *record.id, Index: uint32(index)}
				if existing, ok := creators[outpoint]; ok && (existing.accepted || !record.accepted) {
					continue
				}
				creators[outpoint] = record
			}
		}
	}
	return creators
}

// describeAbsentCoin says what is known about a coin the view did not hold: whether virtual holds it, and which
// merge-set transaction, if any, creates it. sequence is the position in the pass of the transaction asking, or -1
// when the question is asked after the pass.
func describeAbsentCoin(lookup restoredPastLookup, creators map[externalapi.DomainOutpoint]passTransaction,
	outpoint externalapi.DomainOutpoint, sequence int,
) string {
	description := "and virtual does not hold it"
	if lookup.virtualEntry != nil {
		description = "virtual holds it (" + describeUTXOEntry(lookup.virtualEntry) + ")"
	}
	creator, ok := creators[outpoint]
	if !ok {
		return description + "; no merge-set transaction creates it"
	}
	verdict := "not accepted"
	if creator.accepted {
		verdict = "accepted"
	}
	when := ""
	if sequence >= 0 {
		when = ", earlier in the pass"
		if creator.sequence > sequence {
			when = ", later in the pass"
		}
	}
	return fmt.Sprintf("%s; created by %s, %s%s", description, creator, verdict, when)
}

// reportRestoredPasts hashes the selected parent's past and this block's past as this node restores them - virtual's
// UTXO table plus a diff - and compares them with what they should be. The selected parent's stored multiset was
// right when the selected parent was verified; whether the set the merge set was just applied to is still that set
// is a different question, and only a full rebuild answers it.
func (csm *consensusStateManager) reportRestoredPasts(stagingArea *model.StagingArea, line func(string, ...any),
	selectedParentHash *externalapi.DomainHash, storedParentMultiset model.Multiset,
	selectedParentPast, past externalapi.UTXODiff, headerCommitment *externalapi.DomainHash, computed model.Multiset,
) {
	if selectedParentPast == nil {
		line("selected parent's past restored from virtual's UTXO set: not available")
	} else if restored, entries, err := csm.multisetOfUTXOSet(stagingArea, selectedParentPast); err != nil {
		line("selected parent's past restored from virtual's UTXO set: %s", err)
	} else {
		matchesHeader := "unknown (header unreadable)"
		if parentHeader, err := csm.blockHeaderStore.BlockHeader(csm.databaseContext, stagingArea, selectedParentHash); err == nil {
			matchesHeader = fmt.Sprintf("%t", restored.Hash().Equal(parentHeader.UTXOCommitment()))
		}
		matchesStored := "unknown (stored multiset unreadable)"
		if storedParentMultiset != nil {
			matchesStored = fmt.Sprintf("%t", restored.Hash().Equal(storedParentMultiset.Hash()))
		}
		line("selected parent's past restored from virtual's UTXO set and the diff chain: %d entries, multiset %s, "+
			"matches its header %s, matches its stored multiset %s", entries, restored.Hash(), matchesHeader, matchesStored)
		if matchesHeader == "false" {
			line("  -> this node's restored past of the selected parent is not that block's past: the merge set was " +
				"applied to a damaged set, so this node's state, not the miner's, is the first suspect")
		}
	}

	if past == nil {
		return
	}
	restored, entries, err := csm.multisetOfUTXOSet(stagingArea, past)
	if err != nil {
		line("this block's past restored from virtual's UTXO set: %s", err)
		return
	}
	line("this block's past restored from virtual's UTXO set: %d entries, multiset %s, equals computed %t, "+
		"matches header %t", entries, restored.Hash(), restored.Hash().Equal(computed.Hash()),
		restored.Hash().Equal(headerCommitment))
}

// reportUnacceptedTransactions replays the acceptance pass from acceptanceData and, for every merge-set transaction
// that was not accepted, says why, input by input, as the pass saw it at that transaction's turn: spent earlier in
// the pass, created earlier in the pass, held by the selected parent's past, or absent from it. A transaction whose
// inputs all resolve is validated again against them, which names the rule it broke.
//
// It reads acceptanceData and never the transactions' own UTXO entries, which the pass leaves half-populated on a
// rejected transaction.
func (csm *consensusStateManager) reportUnacceptedTransactions(stagingArea *model.StagingArea,
	line func(string, ...any), blockHash *externalapi.DomainHash, acceptanceData externalapi.AcceptanceData,
	selectedParentPast externalapi.UTXODiff, daaScore uint64,
) {
	if selectedParentPast == nil {
		line("unaccepted merge-set transactions: selected parent's past not available")
		return
	}
	creators := mergeSetOutputCreators(acceptanceData)

	spentBy := make(map[externalapi.DomainOutpoint]passTransaction)
	created := make(map[externalapi.DomainOutpoint]externalapi.UTXOEntry)
	acceptedIDs := make(map[externalapi.DomainTransactionID]struct{})
	unaccepted, offChainCoinbases, copies, listed := 0, 0, 0, 0

	line("--- unaccepted merge-set transactions, in acceptance order ---")
	sequence := 0
	for _, blockAcceptance := range acceptanceData {
		for position, transactionAcceptance := range blockAcceptance.TransactionAcceptanceData {
			transaction := transactionAcceptance.Transaction
			record := passTransaction{
				id:       consensushashing.TransactionID(transaction),
				block:    blockAcceptance.BlockHash,
				position: position,
				sequence: sequence,
				accepted: transactionAcceptance.IsAccepted,
			}
			sequence++

			if transactionAcceptance.IsAccepted {
				for _, input := range transaction.Inputs {
					spentBy[input.PreviousOutpoint] = record
				}
				isCoinbase := utxo.IsAcceptedCoinbase(transaction, position)
				for index, output := range transaction.Outputs {
					outpoint := externalapi.DomainOutpoint{TransactionID: *record.id, Index: uint32(index)}
					created[outpoint] = utxo.NewUTXOEntry(output.Value, output.ScriptPublicKey, isCoinbase,
						utxo.AcceptedUTXOBlockDAAScore(daaScore))
				}
				acceptedIDs[*record.id] = struct{}{}
				continue
			}

			unaccepted++
			if transactionhelper.IsCoinBase(transaction) {
				offChainCoinbases++
				continue
			}
			if _, ok := acceptedIDs[*record.id]; ok {
				copies++
				continue
			}
			if listed == maxReportedUnacceptedTransactions {
				listed++
				line("... further unaccepted transactions not listed (cap %d)", maxReportedUnacceptedTransactions)
				continue
			}
			if listed > maxReportedUnacceptedTransactions {
				continue
			}
			listed++

			entries := make([]externalapi.UTXOEntry, len(transaction.Inputs))
			descriptions := make([]string, len(transaction.Inputs))
			allResolved := true
			for i, input := range transaction.Inputs {
				outpoint := input.PreviousOutpoint
				if spender, ok := spentBy[outpoint]; ok {
					allResolved = false
					descriptions[i] = "spent earlier in this pass by " + spender.String()
					continue
				}
				if entry, ok := created[outpoint]; ok {
					entries[i] = entry
					descriptions[i] = fmt.Sprintf("created earlier in this pass by %s: %s", creators[outpoint],
						describeUTXOEntry(entry))
					continue
				}
				lookup, err := csm.lookupInRestoredPast(stagingArea, selectedParentPast, &outpoint)
				if err != nil {
					allResolved = false
					descriptions[i] = "lookup failed: " + err.Error()
					continue
				}
				if lookup.entry != nil {
					entries[i] = lookup.entry
					descriptions[i] = "in the selected parent's past: " + describeUTXOEntry(lookup.entry)
					continue
				}
				allResolved = false
				descriptions[i] = "absent from the selected parent's past, " +
					describeAbsentCoin(lookup, creators, outpoint, record.sequence)
			}

			verdict := "an input is spent or absent"
			if allResolved {
				clone := transaction.Clone()
				for i := range clone.Inputs {
					clone.Inputs[i].UTXOEntry = entries[i]
				}
				err := csm.transactionValidator.ValidateTransactionInContextAndPopulateFee(stagingArea, clone, blockHash,
					daaScore)
				verdict = "every input resolves, and validating it against them fails: " + errorOrPass(err)
				if err == nil {
					verdict = "every input resolves, and it validates against them: the pass rejected a transaction " +
						"this replay of it accepts"
				}
			}
			line("%s, %d inputs, %d outputs: not accepted - %s", record, len(transaction.Inputs),
				len(transaction.Outputs), verdict)
			for i, description := range descriptions {
				line("    input %d %s: %s", i, transaction.Inputs[i].PreviousOutpoint, description)
			}
		}
	}
	line("%d merge-set transactions not accepted: %d coinbases off the selected chain, %d copies of a transaction "+
		"accepted earlier in the pass, %d listed above", unaccepted, offChainCoinbases, copies,
		min(listed, maxReportedUnacceptedTransactions))
}

// reportBlockInputsMissingFromPast lists every input of the block's own transactions that its past does not hold,
// and which merge-set transaction, if any, would have created it. A coin the miner spent and this node never
// created is the end of the thread that reportUnacceptedTransactions starts.
func (csm *consensusStateManager) reportBlockInputsMissingFromPast(stagingArea *model.StagingArea,
	line func(string, ...any), block *externalapi.DomainBlock, acceptanceData externalapi.AcceptanceData,
	past externalapi.UTXODiff,
) {
	if past == nil {
		return
	}
	creators := mergeSetOutputCreators(acceptanceData)
	missing := 0
	for position, transaction := range block.Transactions {
		if transactionhelper.IsCoinBase(transaction) {
			continue
		}
		transactionID := consensushashing.TransactionID(transaction)
		for i, input := range transaction.Inputs {
			outpoint := input.PreviousOutpoint
			lookup, err := csm.lookupInRestoredPast(stagingArea, past, &outpoint)
			if err != nil {
				line("block tx %s (position %d) input %d %s: lookup failed: %s", transactionID, position, i, outpoint, err)
				continue
			}
			if lookup.entry != nil {
				continue
			}
			missing++
			line("block tx %s (position %d) input %d %s: absent from this block's past, %s", transactionID, position,
				i, outpoint, describeAbsentCoin(lookup, creators, outpoint, -1))
		}
	}
	line("%d inputs of this block's own transactions are absent from its past", missing)
}
