package consensusstatemanager

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
)

// PopulateTransactionWithUTXOEntriesAtGeneration populates the transaction UTXO entries from virtual's UTXO
// set as of generation, without the consensus lock. It answers exactly as
// PopulateTransactionWithUTXOEntries would have under the lock at that generation: a missing input is the
// same error, with the inputs that do exist populated.
//
// If virtual's UTXO set moved in the meantime it returns false: some coins may be from before the change
// and some from after it, and even an error may only come from the change. The transaction is written to
// only once that is ruled out.
func (csm *consensusStateManager) PopulateTransactionWithUTXOEntriesAtGeneration(
	transaction *externalapi.DomainTransaction, generation uint64,
) (bool, error) {
	type lookupResult struct {
		entry externalapi.UTXOEntry
		found bool
		err   error
	}
	needsLookup := make([]bool, len(transaction.Inputs))
	for i, input := range transaction.Inputs {
		needsLookup[i] = input.UTXOEntry == nil
	}
	results := make([]lookupResult, len(transaction.Inputs))
	lookup := func(i int) {
		results[i].entry, results[i].found, results[i].err = csm.consensusStateStore.LookupUTXOByOutpointAtGeneration(
			csm.databaseContext, &transaction.Inputs[i].PreviousOutpoint, generation)
	}
	if len(transaction.Inputs) < parallelLookupThreshold {
		for i, needed := range needsLookup {
			if needed {
				lookup(i)
			}
		}
	} else {
		lookupInParallel(needsLookup, lookup)
	}

	if csm.consensusStateStore.VirtualUTXOSetGeneration() != generation {
		return false, nil
	}

	var missingOutpoints []*externalapi.DomainOutpoint
	for i, input := range transaction.Inputs {
		if !needsLookup[i] {
			continue
		}
		if results[i].err != nil {
			return true, results[i].err
		}
		if !results[i].found {
			missingOutpoints = append(missingOutpoints, &input.PreviousOutpoint)
			continue
		}
		input.UTXOEntry = results[i].entry
	}
	if len(missingOutpoints) > 0 {
		return true, ruleerrors.NewErrMissingOrSpentTxOutWithoutStack(missingOutpoints, nil)
	}
	return true, nil
}
