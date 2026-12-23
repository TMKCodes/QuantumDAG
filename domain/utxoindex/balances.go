package utxoindex

import (
	"cmp"
	"slices"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/database/serialization"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
	"github.com/pkg/errors"
)

// ScriptBalance is what one script holds
type ScriptBalance struct {
	ScriptPublicKey *externalapi.ScriptPublicKey
	Balance         uint64
	UTXOCount       uint64
}

// ErrBalancesAborted is returned by Balances when isAborted said so
var ErrBalancesAborted = errors.New("adding up the balances was aborted")

// Balances adds up the coins of every script in the index and returns them with the highest balance first. It reads
// the whole index, which takes seconds on a large network, and calls isAborted now and then to know whether to go on.
//
// The index is locked only while the cursor is opened. A cursor reads the database as it was at that moment, so
// updates go on meanwhile and do not mix into the balances.
func (ui *UTXOIndex) Balances(isAborted func() bool) ([]*ScriptBalance, error) {
	onEnd := logger.LogAndMeasureExecutionTime(log, "UTXOIndex.Balances")
	defer onEnd()

	unlock, err := ui.readLockOrSyncingError()
	if err != nil {
		return nil, err
	}
	cursor, err := ui.store.database.Cursor(utxoIndexBucket)
	unlock()
	if err != nil {
		return nil, err
	}
	defer cursor.Close()

	const entriesBetweenAbortChecks = 10_000
	balances := make(map[scriptKey]*ScriptBalance)
	var last *ScriptBalance
	for i := 0; cursor.Next(); i++ {
		if i%entriesBetweenAbortChecks == 0 && isAborted() {
			return nil, ErrBalancesAborted
		}
		serializedUTXOEntry, err := cursor.Value()
		if err != nil {
			return nil, err
		}
		// Unsafe decoding aliases the cursor's value, so whatever outlives this turn is copied.
		var entry serialization.DbUtxoEntry
		if err := entry.UnmarshalVTUnsafe(serializedUTXOEntry); err != nil {
			return nil, errors.WithStack(err)
		}
		if entry.ScriptPublicKey == nil {
			return nil, errors.New("utxo entry is missing its script public key")
		}
		version, script := uint16(entry.ScriptPublicKey.Version), entry.ScriptPublicKey.Script

		// The coins of a script lie next to each other, so the map is rarely needed.
		if last == nil || last.ScriptPublicKey.Version != version || string(last.ScriptPublicKey.Script) != string(script) {
			key := scriptKey{version: version, script: string(script)}
			last = balances[key]
			if last == nil {
				last = &ScriptBalance{ScriptPublicKey: &externalapi.ScriptPublicKey{Version: version, Script: slices.Clone(script)}}
				balances[key] = last
			}
		}
		last.Balance += entry.Amount
		last.UTXOCount++
	}

	sorted := make([]*ScriptBalance, 0, len(balances))
	for _, balance := range balances {
		sorted = append(sorted, balance)
	}
	slices.SortFunc(sorted, func(a, b *ScriptBalance) int {
		return cmp.Or(cmp.Compare(b.Balance, a.Balance), slices.Compare(a.ScriptPublicKey.Script, b.ScriptPublicKey.Script),
			cmp.Compare(a.ScriptPublicKey.Version, b.ScriptPublicKey.Version))
	})
	return sorted, nil
}

type scriptKey struct {
	version uint16
	script  string
}
