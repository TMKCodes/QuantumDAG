package utxo

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/pkg/errors"
)

// TakeOverRecordingChanges returns a mutable diff with diff's contents, like CloneMutable, but without
// copying them: it takes over diff's collections. diff, and every other immutable reference to the
// same contents, is invalidated, so reading it from then on panics instead of reading the new diff's
// contents. The new diff records the state each outpoint had in diff before it first mutates it, so
// the parts of diff that matter can still be had: DiffFromTakenOverBase and DiffToTakenOverBase
// compare the two at the changed outpoints alone, and TakenOverBase rebuilds diff in full.
//
// It is for a caller that derives one diff from the next and needs each one only until the next is
// made. Resolving a chain of blocks does this: each block's past is its selected parent's past with
// the block's merge set applied, and both are diffs from virtual, which does not move until the
// chain is resolved. Cloning the selected parent's past for every block copied every change of every
// block resolved before it, so resolving n blocks cost O(n²) in their transactions.
//
// diff must not be shared with anything that reads it later, such as a store or its cache.
func TakeOverRecordingChanges(diff externalapi.UTXODiff) (externalapi.MutableUTXODiff, error) {
	immutable, ok := diff.(*immutableUTXODiff)
	if !ok {
		return nil, errors.New("diff is not of type *immutableUTXODiff")
	}
	if immutable.isInvalidated {
		return nil, errors.New("attempt to take over an invalidated UTXODiff")
	}
	base := immutable.mutableUTXODiff
	takenOver := &mutableUTXODiff{
		toAdd:          base.toAdd,
		toRemove:       base.toRemove,
		takenOverState: make(map[externalapi.DomainOutpoint]utxoDiffUndoEntry),
	}
	base.invalidateImmutableReferences()
	base.toAdd = nil
	base.toRemove = nil
	return takenOver, nil
}

// takenOverMutable returns diff's mutable diff if TakeOverRecordingChanges made it.
func takenOverMutable(diff externalapi.UTXODiff) (*mutableUTXODiff, bool, error) {
	immutable, ok := diff.(*immutableUTXODiff)
	if !ok {
		return nil, false, errors.New("diff is not of type *immutableUTXODiff")
	}
	if immutable.isInvalidated {
		return nil, false, errors.New("attempt to read from an invalidated UTXODiff")
	}
	if immutable.mutableUTXODiff.takenOverState == nil {
		return nil, false, nil
	}
	return immutable.mutableUTXODiff, true, nil
}

// IsTakenOver reports whether TakeOverRecordingChanges made diff.
func IsTakenOver(diff externalapi.UTXODiff) bool {
	_, ok, _ := takenOverMutable(diff)
	return ok
}

// restrictToChanged returns the base's and diff's entries at the outpoints diff has changed since it
// took the base over.
func (mud *mutableUTXODiff) restrictToChanged() (base, current *mutableUTXODiff) {
	size := len(mud.takenOverState)
	base = &mutableUTXODiff{toAdd: make(utxoCollection, size), toRemove: make(utxoCollection, size)}
	current = &mutableUTXODiff{toAdd: make(utxoCollection, size), toRemove: make(utxoCollection, size)}
	for outpoint, state := range mud.takenOverState {
		if state.hadToAdd {
			base.toAdd.add(&outpoint, state.toAddEntry)
		}
		if state.hadToRemove {
			base.toRemove.add(&outpoint, state.toRemoveEntry)
		}
		if entry, ok := mud.toAdd.Get(&outpoint); ok {
			current.toAdd.add(&outpoint, entry)
		}
		if entry, ok := mud.toRemove.Get(&outpoint); ok {
			current.toRemove.add(&outpoint, entry)
		}
	}
	return base, current
}

// DiffFromTakenOverBase returns base.DiffFrom(diff), where base is the diff TakeOverRecordingChanges
// took over to make diff, computed over the outpoints diff has changed since. That is the whole
// result: diffFrom decides each outpoint from its entries in the two diffs alone, and an outpoint
// whose entries are the same in both contributes nothing (see DiffFromChanged). ok is false, and
// nothing is computed, when TakeOverRecordingChanges did not make diff.
func DiffFromTakenOverBase(diff externalapi.UTXODiff) (result externalapi.UTXODiff, ok bool, err error) {
	mud, ok, err := takenOverMutable(diff)
	if !ok || err != nil {
		return nil, false, err
	}
	base, current := mud.restrictToChanged()
	resultMutable, err := diffFrom(base, current)
	if err != nil {
		return nil, true, err
	}
	return resultMutable.ToImmutable(), true, nil
}

// DiffToTakenOverBase returns diff.DiffFrom(base), the reverse of DiffFromTakenOverBase.
func DiffToTakenOverBase(diff externalapi.UTXODiff) (result externalapi.UTXODiff, ok bool, err error) {
	mud, ok, err := takenOverMutable(diff)
	if !ok || err != nil {
		return nil, false, err
	}
	base, current := mud.restrictToChanged()
	resultMutable, err := diffFrom(current, base)
	if err != nil {
		return nil, true, err
	}
	return resultMutable.ToImmutable(), true, nil
}

// TakenOverBase rebuilds, as a new diff, the diff TakeOverRecordingChanges took over to make diff. It
// copies diff, so it costs what the clone TakeOverRecordingChanges saved; it is for diagnostics and
// other paths off the common one.
func TakenOverBase(diff externalapi.UTXODiff) (externalapi.UTXODiff, error) {
	mud, ok, err := takenOverMutable(diff)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, errors.New("diff was not made by TakeOverRecordingChanges")
	}
	base := mud.clone()
	for _, state := range mud.takenOverState {
		base.restore(&state)
	}
	return base.ToImmutable(), nil
}
