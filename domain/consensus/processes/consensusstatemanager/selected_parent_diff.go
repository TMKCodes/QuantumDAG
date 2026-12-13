package consensusstatemanager

import (
	"fmt"
	"os"
	"sync/atomic"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
)

// verifySelectedParentDiff makes diffFromSelectedParentPast check every diff it computes from a
// block's changes against the full DiffFrom it replaces, and use DiffFrom's answer on any
// difference.
//
// The check costs exactly what the computation from changes exists to remove: the full DiffFrom of
// the k-th block of a resolution chunk walks the changes of the k-1 blocks before it. A node that keeps
// up resolves one chain block at a time and barely pays it, but a node that falls a few blocks behind
// resolves chunks, pays chunk length squared times transactions per block, and falls further behind.
// Under 2,500 transactions per second a node that lagged once spent 26 seconds inserting one block
// and never caught up again. So it is off in the node and on in test binaries, where every consensus
// test that resolves blocks with transactions cross-checks the computation and panics on a mismatch.
// QDAG_VERIFY_SELECTED_PARENT_DIFF=1 turns it on in the node, =0 off in tests.
var verifySelectedParentDiff = selectedParentDiffVerification(
	os.Getenv("QDAG_VERIFY_SELECTED_PARENT_DIFF"), testing.Testing())

// selectedParentDiffVerification decides verifySelectedParentDiff from the environment setting and
// whether this is a test binary.
func selectedParentDiffVerification(setting string, inTestBinary bool) bool {
	switch setting {
	case "1":
		return true
	case "0":
		return false
	}
	return inTestBinary
}

var selectedParentDiffStats struct {
	verified   atomic.Uint64
	mismatches atomic.Uint64
}

// selectedParentDiffVerifiedLogInterval is how many verified diffs pass between progress lines.
const selectedParentDiffVerifiedLogInterval = 10_000

// diffFromSelectedParentPast returns selectedParentPastUTXOSet.DiffFrom(pastUTXOSet), the diff staged
// for a chain block that is not the tip of the resolved chain.
//
// pastUTXOSet is the clone of selectedParentPastUTXOSet that applyMergeSetBlocks changed, and both are
// diffs from virtual, which moves only between resolution chunks. The k-th block of a chunk therefore
// diffed two diffs holding the changes of all k-1 blocks before it, so a chunk cost its length squared
// times its transactions per block, which is why blocks full of transactions resolved so slowly. The
// two differ only at the outpoints this block's transactions touched, and utxo.DiffFromChanged
// computes the same diff over those alone.
func (csm *consensusStateManager) diffFromSelectedParentPast(blockHash *externalapi.DomainHash,
	selectedParentPastUTXOSet, pastUTXOSet externalapi.UTXODiff,
) (externalapi.UTXODiff, error) {
	// When pastUTXOSet took selectedParentPastUTXOSet over (see utxo.TakeOverRecordingChanges),
	// selectedParentPastUTXOSet can no longer be read, and pastUTXOSet holds what it had at every
	// outpoint the block changed.
	fullDiffFrom := func() (externalapi.UTXODiff, error) { return selectedParentPastUTXOSet.DiffFrom(pastUTXOSet) }
	changedDiff, ok, changedErr := utxo.DiffFromTakenOverBase(pastUTXOSet)
	if ok {
		fullDiffFrom = func() (externalapi.UTXODiff, error) {
			selectedParentPastUTXOSet, err := utxo.TakenOverBase(pastUTXOSet)
			if err != nil {
				return nil, err
			}
			return selectedParentPastUTXOSet.DiffFrom(pastUTXOSet)
		}
	} else {
		changedDiff, ok, changedErr = utxo.DiffFromChanged(selectedParentPastUTXOSet, pastUTXOSet)
	}
	if !ok {
		if changedErr != nil {
			log.Warnf("Computing the selected parent diff of block %s from its changes failed (%s); "+
				"diffing the full pasts instead", blockHash, changedErr)
		}
		return selectedParentPastUTXOSet.DiffFrom(pastUTXOSet)
	}
	if !verifySelectedParentDiff {
		return changedDiff, changedErr
	}

	fullDiff, fullErr := fullDiffFrom()
	mismatch := (changedErr == nil) != (fullErr == nil) ||
		(fullErr == nil && !changedDiff.Equal(fullDiff))
	if mismatch {
		mismatches := selectedParentDiffStats.mismatches.Add(1)
		log.Errorf("Selected parent diff of block %s computed from its changes disagrees with the full "+
			"DiffFrom (mismatch #%d) - using the full DiffFrom. Please report this.\n"+
			"from changes: diff %s, error %v\nfull:         diff %s, error %v",
			blockHash, mismatches, changedDiff, changedErr, fullDiff, fullErr)
		// In a test binary, fail loudly: every consensus test that resolves blocks with transactions
		// then checks this computation too.
		if testing.Testing() {
			panic(fmt.Sprintf("selected parent diff of block %s computed from its changes disagrees with "+
				"the full DiffFrom", blockHash))
		}
		return fullDiff, fullErr
	}
	if verified := selectedParentDiffStats.verified.Add(1); verified == 1 ||
		verified%selectedParentDiffVerifiedLogInterval == 0 {
		log.Infof("Selected parent diffs computed from block changes: %d verified against the full "+
			"DiffFrom, %d mismatches", verified, selectedParentDiffStats.mismatches.Load())
	}
	return fullDiff, fullErr
}
