package utxo

import (
	"math"
	"runtime"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionhelper"
	"github.com/pkg/errors"
)

// MultisetWriter is the part of a multiset that applying acceptance data needs. It is declared here,
// rather than taking model.Multiset, only so that this package - which owns UTXO serialization -
// stays free of any dependency on the consensus model package.
type MultisetWriter interface {
	Add(data []byte)
	Remove(data []byte)
}

// AcceptedUTXOBlockDAAScore returns the DAA score that must be stamped into every UTXOEntry created
// by applying a block's acceptance data.
//
// THE RULE, stated once for the whole codebase: a UTXO is stamped with the DAA score of the block
// that ADDED IT TO THE UTXO SET - the merging block, i.e. the block whose past UTXO set is being
// resolved - and NOT with the DAA score of the merge-set block whose body happens to contain the
// transaction. A transaction only enters the UTXO set when a chain block merges and accepts it, so
// the merging block is the block that created the coin as far as the UTXO set is concerned.
//
// This is a consensus rule, not an implementation detail: BlockDAAScore is serialized into the
// multiset preimage by SerializeUTXO, so it is committed to by every block header's
// UTXOCommitment, and it is the value coinbase maturity is measured from. Every block on mainnet
// was mined under this rule (see TestUTXOCommitmentDAAStampRule, which pins it), so stamping a
// merge-set block's own DAA score instead makes this node compute a different commitment than the
// one in the header for essentially every block that exists, i.e. ErrBadUTXOCommitment on the
// entire chain.
//
// The rule is unambiguous and consistent by construction: along any given selected chain each
// merge-set block is merged by exactly one chain block, so each coin is stamped exactly once, and
// resolving any later block's past UTXO never re-stamps it - later blocks inherit it through the
// accumulated UTXO diffs.
//
// It exists as a named function taking the merging block's score so that every site that replays
// acceptance data names the rule instead of re-deriving it.
func AcceptedUTXOBlockDAAScore(mergingBlockDAAScore uint64) uint64 {
	return mergingBlockDAAScore
}

// ApplyAcceptanceDataToMultiset applies every accepted transaction in acceptanceData to ms - removing
// each spent input's UTXO and adding each created output's UTXO - stamping created entries per
// AcceptedUTXOBlockDAAScore. mergingBlockDAAScore is the DAA score of the block that acceptanceData
// belongs to.
//
// It is a plain replay, as in kaspad: no output is looked up before it is added. The result depends
// only on the starting multiset and the acceptance data, so every node computes the same multiset for
// a block whatever its virtual is doing. An accepted output can never already be in the set: only the
// selected parent's coinbase is accepted, a coinbase payload carries the block's blue score, which
// rises along the selected chain, and its entropy, so no two accepted coinbases are byte-identical,
// and a non-coinbase transaction cannot be accepted twice on one chain.
func ApplyAcceptanceDataToMultiset(ms MultisetWriter, acceptanceData externalapi.AcceptanceData,
	mergingBlockDAAScore uint64) error {
	return forEachAcceptedTransaction(acceptanceData, func(transaction *externalapi.DomainTransaction, isCoinbase bool) error {
		return applyTransactionToMultiset(ms, transaction, mergingBlockDAAScore, isCoinbase, false)
	})
}

// parallelMultisetMinElementsPerWorker is the fewest multiset elements (spent inputs plus created
// outputs) worth handing to a goroutine of their own on ordinary-sized hosts. An element costs a few
// microseconds - BLAKE2b, a ChaCha20 expansion to 384 bytes and a 3072-bit modular multiplication.
const parallelMultisetMinElementsPerWorker = 128

// Large hosts can profitably split the same block over more workers. Keep each worker large enough
// to amortize startup and combine costs while avoiding the fixed 128-element cap on core usage.
const (
	parallelMultisetHighParallelismThreshold = 16
	parallelMultisetHighParallelismMinimum   = 32
)

// ApplyAcceptanceDataToMultisetInParallel does what ApplyAcceptanceDataToMultiset does to ms, on up to
// GOMAXPROCS goroutines. newPartial returns an empty multiset of ms's kind, and combine multiplies one
// such partial multiset into ms.
//
// The accepted transactions are cut into contiguous runs of about the same number of elements, each
// run is applied to its own empty multiset, and the partial multisets are combined into ms. The result
// is the same multiset: MuHash is a product of one factor per added element over one factor per
// removed element in the multiplicative group modulo a prime, and that group is commutative, so the
// grouping and order of the factors cannot change the value. Serialize and Hash fully reduce the value
// before writing it, so equal values give equal bytes.
//
// Errors are reported as the serial replay reports them: every run stops at its first error, and the
// error returned is the one from the earliest run that failed, which is the first error the serial
// replay would have reached. On error nothing is combined into ms; the serial replay leaves ms
// partly updated instead, and every caller discards ms on error.
func ApplyAcceptanceDataToMultisetInParallel(ms MultisetWriter, acceptanceData externalapi.AcceptanceData,
	mergingBlockDAAScore uint64, newPartial func() MultisetWriter, combine func(partial MultisetWriter)) error {

	type acceptedTransaction struct {
		transaction *externalapi.DomainTransaction
		isCoinbase  bool
	}
	var accepted []acceptedTransaction
	elements := 0
	_ = forEachAcceptedTransaction(acceptanceData, func(transaction *externalapi.DomainTransaction, isCoinbase bool) error {
		accepted = append(accepted, acceptedTransaction{transaction: transaction, isCoinbase: isCoinbase})
		elements += len(transaction.Inputs) + len(transaction.Outputs)
		return nil
	})

	maxWorkers := runtime.GOMAXPROCS(0)
	minElementsPerWorker := parallelMultisetMinElementsPerWorker
	if maxWorkers > parallelMultisetHighParallelismThreshold {
		minElementsPerWorker = parallelMultisetHighParallelismMinimum
	}
	workers := min(maxWorkers, elements/minElementsPerWorker, len(accepted))
	if workers < 2 {
		for _, a := range accepted {
			err := applyTransactionToMultiset(ms, a.transaction, mergingBlockDAAScore, a.isCoinbase, false)
			if err != nil {
				return err
			}
		}
		return nil
	}

	// Cut the transactions into runs of about elements/workers elements each.
	runStarts := make([]int, 0, workers+1)
	runStarts = append(runStarts, 0)
	perWorker := (elements + workers - 1) / workers
	inRun := 0
	for i, a := range accepted {
		if inRun >= perWorker && len(runStarts) < workers {
			runStarts = append(runStarts, i)
			inRun = 0
		}
		inRun += len(a.transaction.Inputs) + len(a.transaction.Outputs)
	}
	runStarts = append(runStarts, len(accepted))
	runs := len(runStarts) - 1

	partials := make([]MultisetWriter, runs)
	errs := make([]error, runs)
	var wg sync.WaitGroup
	for run := range runs {
		partial := newPartial()
		partials[run] = partial
		wg.Go(func() {
			for _, a := range accepted[runStarts[run]:runStarts[run+1]] {
				err := applyTransactionToMultiset(partial, a.transaction, mergingBlockDAAScore, a.isCoinbase, false)
				if err != nil {
					errs[run] = err
					return
				}
			}
		})
	}
	wg.Wait()

	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	for _, partial := range partials {
		combine(partial)
	}
	return nil
}

// RemoveAcceptanceDataFromMultiset is the exact inverse of ApplyAcceptanceDataToMultiset: it removes
// the created outputs and re-adds the spent inputs, walking acceptanceData in reverse so the net
// effect is an exact undo.
func RemoveAcceptanceDataFromMultiset(ms MultisetWriter, acceptanceData externalapi.AcceptanceData,
	mergingBlockDAAScore uint64) error {
	for i := len(acceptanceData) - 1; i >= 0; i-- {
		blockAcceptanceData := acceptanceData[i]
		for j := len(blockAcceptanceData.TransactionAcceptanceData) - 1; j >= 0; j-- {
			transactionAcceptanceData := blockAcceptanceData.TransactionAcceptanceData[j]
			if !transactionAcceptanceData.IsAccepted {
				continue
			}
			err := applyTransactionToMultiset(ms, transactionAcceptanceData.Transaction,
				mergingBlockDAAScore, IsAcceptedCoinbase(transactionAcceptanceData.Transaction, j), true)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// ApplyAcceptanceDataToDiff applies every accepted transaction in acceptanceData to diff, stamping
// created entries per AcceptedUTXOBlockDAAScore. It is the UTXODiff counterpart of
// ApplyAcceptanceDataToMultiset and must stay stamped identically to it - the diff and the multiset
// are two representations of the same UTXO set, and a block's own UTXO commitment is only meaningful
// if they agree entry for entry.
//
// An accepted transaction may carry an input with no UTXO entry: it was accepted despite spending a
// coin the set does not hold. That input is skipped here, as it is by the multiset and by the diff
// that accepted it. Every other accepted transaction has all its entries, so for those this is
// exactly AddTransaction.
func ApplyAcceptanceDataToDiff(diff externalapi.MutableUTXODiff, acceptanceData externalapi.AcceptanceData,
	mergingBlockDAAScore uint64) error {
	return forEachAcceptedTransaction(acceptanceData, func(transaction *externalapi.DomainTransaction, _ bool) error {
		return diff.AddOutputsSpendingResolvedInputs(transaction, AcceptedUTXOBlockDAAScore(mergingBlockDAAScore))
	})
}

// IsAcceptedCoinbase reports whether an accepted transaction is a coinbase, for the purpose of the
// isCoinbase flag stamped into the UTXO entries it creates.
//
// There is one definition and both representations of the UTXO set must use it. isCoinbase is
// serialized into the MuHash preimage by SerializeUTXO, so it is part of a coin's committed identity:
// if the diff and the multiset answer this question differently for the same transaction, they
// produce different bytes for the same coin, the block's commitment stops matching its header, and
// nothing about the block itself is wrong. The diff path has always used the transaction's own
// subnetwork ID via AddTransaction; the multiset path used its position in the block's acceptance
// data instead. Consensus puts the coinbase at index 0, so for a valid block the two agree - but they
// are not the same question, and only one of them is about the transaction.
//
// positionInBlock is kept only so a disagreement can be reported rather than silently chosen between.
func IsAcceptedCoinbase(transaction *externalapi.DomainTransaction, positionInBlock int) bool {
	isCoinbase := transactionhelper.IsCoinBase(transaction)
	if isCoinbase != (positionInBlock == 0) {
		// Either a coinbase somewhere other than index 0, or a non-coinbase at index 0. Both are
		// invalid blocks, so this should be unreachable - and if it is ever reached, it is the exact
		// shape of a commitment failure with no other symptom, which is worth a loud line rather than
		// a silent choice.
		log.Warnf("Transaction %s at position %d of its block: subnetwork says coinbase=%t but position "+
			"says coinbase=%t. Stamping the UTXO entries it creates with the subnetwork's answer, which "+
			"is what the UTXO diff uses. If a block's UTXO commitment fails with nothing else wrong, "+
			"this is why.", consensushashing.TransactionID(transaction), positionInBlock, isCoinbase,
			positionInBlock == 0)
	}
	return isCoinbase
}

func forEachAcceptedTransaction(acceptanceData externalapi.AcceptanceData,
	apply func(transaction *externalapi.DomainTransaction, isCoinbase bool) error) error {
	for _, blockAcceptanceData := range acceptanceData {
		for i, transactionAcceptanceData := range blockAcceptanceData.TransactionAcceptanceData {
			if !transactionAcceptanceData.IsAccepted {
				continue
			}
			err := apply(transactionAcceptanceData.Transaction,
				IsAcceptedCoinbase(transactionAcceptanceData.Transaction, i))
			if err != nil {
				return err
			}
		}
	}
	return nil
}

// applyTransactionToMultiset removes the transaction's inputs from ms and adds its outputs, or the
// exact reverse of that when reverse is true.
func applyTransactionToMultiset(ms MultisetWriter, transaction *externalapi.DomainTransaction,
	mergingBlockDAAScore uint64, isCoinbase bool, reverse bool) error {
	transactionID := consensushashing.TransactionID(transaction)

	addUTXO := func(entry externalapi.UTXOEntry, outpoint *externalapi.DomainOutpoint) error {
		serializedUTXO, err := SerializeUTXO(entry, outpoint)
		if err != nil {
			return err
		}
		ms.Add(serializedUTXO)
		return nil
	}
	removeUTXO := func(entry externalapi.UTXOEntry, outpoint *externalapi.DomainOutpoint) error {
		serializedUTXO, err := SerializeUTXO(entry, outpoint)
		if err != nil {
			return err
		}
		ms.Remove(serializedUTXO)
		return nil
	}
	if reverse {
		addUTXO, removeUTXO = removeUTXO, addUTXO
	}

	// Forward order is inputs-then-outputs; reversing an addition means outputs-then-inputs, but the
	// multiset is commutative so only the add/remove direction actually matters here.
	for _, input := range transaction.Inputs {
		// An accepted transaction has an input with no entry only when it was accepted despite
		// spending a coin this set does not hold (see AddOutputsSpendingResolvedInputs). The diff
		// records no spend for such an input, so the multiset must not either: removing a coin that
		// was never added would drift the commitment, and there is no entry to serialize anyway.
		if input.UTXOEntry == nil {
			continue
		}
		err := removeUTXO(input.UTXOEntry, &input.PreviousOutpoint)
		if err != nil {
			return err
		}
	}

	for i, output := range transaction.Outputs {
		if i < 0 || i > math.MaxUint32 {
			return errors.Errorf("output index %d cannot be represented as uint32", i)
		}
		outpoint := &externalapi.DomainOutpoint{
			TransactionID: *transactionID,
			Index:         uint32(i),
		}
		entry := NewUTXOEntry(output.Value, output.ScriptPublicKey,
			isCoinbase, AcceptedUTXOBlockDAAScore(mergingBlockDAAScore))
		err := addUTXO(entry, outpoint)
		if err != nil {
			return err
		}
	}

	return nil
}
