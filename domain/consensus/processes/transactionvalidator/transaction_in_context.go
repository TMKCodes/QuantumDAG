package transactionvalidator

import (
	"golang.org/x/crypto/blake2b"
	"math"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/transactionhelper"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/pkg/errors"
)

// IsFinalizedTransaction determines whether or not a transaction is finalized.
func (v *transactionValidator) IsFinalizedTransaction(tx *externalapi.DomainTransaction, blockDAAScore uint64, blockTime int64) bool {
	// Lock time of zero means the transaction is finalized.
	lockTime := tx.LockTime
	if lockTime == 0 {
		return true
	}

	// The lock time field of a transaction is either a block DAA score at
	// which the transaction is finalized or a timestamp depending on if the
	// value is before the constants.LockTimeThreshold. When it is under the
	// threshold it is a DAA score.
	blockTimeOrBlueScore := uint64(0)
	if lockTime < constants.LockTimeThreshold {
		blockTimeOrBlueScore = blockDAAScore
	} else {
		if blockTime < 0 {
			return false
		}
		blockTimeOrBlueScore = uint64(blockTime)
	}
	if lockTime < blockTimeOrBlueScore {
		return true
	}

	// At this point, the transaction's lock time hasn't occurred yet, but
	// the transaction might still be finalized if the sequence number
	// for all transaction inputs is maxed out.
	for i := 0; i < len(tx.Inputs); i++ {
		if tx.Inputs[i].Sequence != math.MaxUint64 {
			return false
		}
	}
	return true
}

// ValidateTransactionInContextIgnoringUTXO validates the transaction with consensus context but ignoring UTXO
func (v *transactionValidator) ValidateTransactionInContextIgnoringUTXO(_ *model.StagingArea, tx *externalapi.DomainTransaction,
	_ *externalapi.DomainHash, povBlockPastMedianTime int64, povDAAScore uint64,
) error {
	if isFinalized := v.IsFinalizedTransaction(tx, povDAAScore, povBlockPastMedianTime); !isFinalized {
		return errors.Wrapf(ruleerrors.ErrUnfinalizedTx, "unfinalized transaction %v", tx)
	}

	return nil
}

// ValidateTransactionInContextAndPopulateFee validates the transaction against its referenced UTXO, and
// populates its fee field.
//
// Note: if the function fails, there's no guarantee that the transaction fee field will remain unaffected.
func (v *transactionValidator) ValidateTransactionInContextAndPopulateFee(
	stagingArea *model.StagingArea,
	tx *externalapi.DomainTransaction,
	povBlockHash *externalapi.DomainHash,
	povDAAScore uint64,
) error {
	// 1. Compute the fee – this as it is always needed
	totalSompiIn, err := v.checkTransactionInputAmounts(tx)
	if err != nil {
		return err
	}
	totalSompiOut, err := v.checkTransactionOutputAmounts(tx, totalSompiIn)
	if err != nil {
		return err
	}
	tx.StoreFee(totalSompiIn - totalSompiOut)

	scriptFlags := v.scriptFlagsForDAAScore(povDAAScore)

	// 2. The remaining checks, in order, cheapest first. They used to run in four goroutines joined by
	// a channel, for every transaction validated: at admission, in template building, in block
	// validation and in every merge-set acceptance pass. Three of them take microseconds, and the
	// script check is a cache hit for every validation after the first, so starting and waking the
	// goroutines cost about as much as the work; callers that validate many transactions already do so
	// in parallel. Running them in order also makes the error deterministic when several checks fail:
	// it used to be whichever goroutine finished first.
	err = v.checkTransactionCoinbaseMaturity(stagingArea, povBlockHash, tx, povDAAScore)
	if err != nil {
		return err
	}
	err = v.checkTransactionSequenceLock(stagingArea, povBlockHash, tx, povDAAScore)
	if err != nil {
		return err
	}
	err = v.validateTransactionSigOpCounts(tx, scriptFlags)
	if err != nil {
		return err
	}
	return v.validateTransactionScripts(tx, scriptFlags)
}

func (v *transactionValidator) checkTransactionCoinbaseMaturity(_ *model.StagingArea,
	_ *externalapi.DomainHash, tx *externalapi.DomainTransaction, povDAAScore uint64,
) error {
	numInputs := len(tx.Inputs)
	if numInputs == 0 {
		return nil
	}

	// Fast path: avoid goroutine overhead for small input counts.
	if numInputs < 16 {
		var missingOutpoints []*externalapi.DomainOutpoint
		for i := range tx.Inputs {
			utxoEntry := tx.Inputs[i].UTXOEntry
			if utxoEntry == nil {
				missingOutpoints = append(missingOutpoints, &tx.Inputs[i].PreviousOutpoint)
			} else if utxoEntry.IsCoinbase() {
				originDAAScore := utxoEntry.BlockDAAScore()
				if originDAAScore+v.blockCoinbaseMaturity > povDAAScore {
					return errors.Wrapf(ruleerrors.ErrImmatureSpend, "tried to spend coinbase "+
						"transaction output %s from DAA score %d "+
						"to DAA score %d before required maturity "+
						"of %d", tx.Inputs[i].PreviousOutpoint,
						originDAAScore, povDAAScore,
						v.blockCoinbaseMaturity)
				}
			}
		}
		if len(missingOutpoints) > 0 {
			return ruleerrors.NewErrMissingTxOut(missingOutpoints)
		}

		return nil
	}

	errs := make([]error, numInputs)
	var wg sync.WaitGroup
	wg.Add(numInputs)

	for i := range tx.Inputs {
		go func(idx int) {
			defer wg.Done()
			utxoEntry := tx.Inputs[idx].UTXOEntry
			if utxoEntry == nil || !utxoEntry.IsCoinbase() {
				return
			}
			originDAAScore := utxoEntry.BlockDAAScore()
			maturityDeadline := originDAAScore + v.blockCoinbaseMaturity
			if maturityDeadline < originDAAScore || maturityDeadline > povDAAScore {
				errs[idx] = errors.Wrapf(ruleerrors.ErrImmatureSpend, "tried to spend coinbase "+
					"transaction output %s from DAA score %d "+
					"to DAA score %d before required maturity "+
					"of %d", tx.Inputs[idx].PreviousOutpoint,
					originDAAScore, povDAAScore,
					v.blockCoinbaseMaturity)
			}
		}(i)
	}
	wg.Wait()

	// Return errors in input index order for deterministic failure behavior.
	for _, err := range errs {
		if err != nil {
			return err
		}
	}

	var missingOutpoints []*externalapi.DomainOutpoint
	for i := range tx.Inputs {
		if tx.Inputs[i].UTXOEntry == nil {
			missingOutpoints = append(missingOutpoints, &tx.Inputs[i].PreviousOutpoint)
		}
	}
	if len(missingOutpoints) > 0 {
		return ruleerrors.NewErrMissingTxOut(missingOutpoints)
	}

	return nil
}

func (v *transactionValidator) checkTransactionInputAmounts(tx *externalapi.DomainTransaction) (totalSompiIn uint64, err error) {
	numInputs := len(tx.Inputs)
	if numInputs == 0 {
		return 0, nil
	}

	// Fast path: avoid goroutine overhead for small input counts.
	if numInputs < 16 {
		var missingOutpoints []*externalapi.DomainOutpoint
		for i := range tx.Inputs {
			utxoEntry := tx.Inputs[i].UTXOEntry
			if utxoEntry == nil {
				missingOutpoints = append(missingOutpoints, &tx.Inputs[i].PreviousOutpoint)
				continue
			}

			totalSompiIn, err = v.checkEntryAmounts(utxoEntry, totalSompiIn)
			if err != nil {
				return 0, err
			}
		}

		if len(missingOutpoints) > 0 {
			return 0, ruleerrors.NewErrMissingTxOut(missingOutpoints)
		}

		return totalSompiIn, nil
	}

	amounts := make([]uint64, numInputs)
	errs := make([]error, numInputs)

	var wg sync.WaitGroup
	wg.Add(numInputs)
	for i := range tx.Inputs {
		go func(idx int) {
			defer wg.Done()
			utxoEntry := tx.Inputs[idx].UTXOEntry
			if utxoEntry == nil {
				return
			}
			amt := utxoEntry.Amount()
			if amt > constants.MaxSompi {
				errs[idx] = errors.Wrapf(ruleerrors.ErrBadTxOutValue, "total value of all transaction "+
					"inputs is %d which is higher than max "+
					"allowed value of %d", totalSompiIn,
					constants.MaxSompi)
				return
			}
			amounts[idx] = amt
		}(i)
	}
	wg.Wait()

	for _, e := range errs {
		if e != nil {
			return 0, e
		}
	}

	var missingOutpoints []*externalapi.DomainOutpoint
	for i := range tx.Inputs {
		if tx.Inputs[i].UTXOEntry == nil {
			missingOutpoints = append(missingOutpoints, &tx.Inputs[i].PreviousOutpoint)
			continue
		}

		prevTotal := totalSompiIn
		totalSompiIn += amounts[i]
		if totalSompiIn < prevTotal || totalSompiIn > constants.MaxSompi {
			return 0, errors.Wrapf(ruleerrors.ErrBadTxOutValue, "total value of all transaction "+
				"inputs is %d which is higher than max "+
				"allowed value of %d", prevTotal,
				constants.MaxSompi)
		}
	}

	if len(missingOutpoints) > 0 {
		return 0, ruleerrors.NewErrMissingTxOut(missingOutpoints)
	}

	return totalSompiIn, nil
}

func (v *transactionValidator) checkEntryAmounts(entry externalapi.UTXOEntry, totalSompiInBefore uint64) (totalSompiInAfter uint64, err error) {
	// The total of all outputs must not be more than the max
	// allowed per transaction. Also, we could potentially overflow
	// the accumulator so check for overflow.

	originTxSompi := entry.Amount()
	totalSompiInAfter = totalSompiInBefore + originTxSompi
	if totalSompiInAfter < totalSompiInBefore ||
		totalSompiInAfter > constants.MaxSompi {
		return 0, errors.Wrapf(ruleerrors.ErrBadTxOutValue, "total value of all transaction "+
			"inputs is %d which is higher than max "+
			"allowed value of %d", totalSompiInBefore,
			constants.MaxSompi)
	}
	return totalSompiInAfter, nil
}

func (v *transactionValidator) checkTransactionOutputAmounts(tx *externalapi.DomainTransaction, totalSompiIn uint64) (uint64, error) {
	totalSompiOut := uint64(0)
	// Calculate the total output amount for this transaction. It is safe
	// to ignore overflow and out of range errors here because those error
	// conditions would have already been caught by checkTransactionAmountRanges.
	for i := 0; i < len(tx.Outputs); i++ {
		totalSompiOut += tx.Outputs[i].Value
	}

	// Ensure the transaction does not spend more than its inputs.
	if totalSompiIn < totalSompiOut {
		return 0, errors.Wrapf(ruleerrors.ErrSpendTooHigh, "total value of all transaction inputs for "+
			"the transaction is %d which is less than the amount "+
			"spent of %d", totalSompiIn, totalSompiOut)
	}
	return totalSompiOut, nil
}

func (v *transactionValidator) checkTransactionSequenceLock(stagingArea *model.StagingArea,
	povBlockHash *externalapi.DomainHash, tx *externalapi.DomainTransaction, povDAAScore uint64,
) error {
	// A transaction can only be included within a block
	// once the sequence locks of *all* its inputs are
	// active.
	sequenceLock, err := v.calcTxSequenceLockFromReferencedUTXOEntries(stagingArea, povBlockHash, tx)
	if err != nil {
		return err
	}

	if !v.sequenceLockActive(sequenceLock, povDAAScore) {
		return errors.Wrapf(ruleerrors.ErrUnfinalizedTx, "block contains "+
			"transaction whose input sequence "+
			"locks are not met")
	}

	return nil
}

// scriptFlagsForDAAScore returns the script flags that apply to a transaction validated at
// povDAAScore. ML-DSA-44 signatures are enabled from genesis.
func (v *transactionValidator) scriptFlagsForDAAScore(povDAAScore uint64) txscript.ScriptFlags {
	return txscript.ScriptEnableMLDSA44
}

func (v *transactionValidator) validateTransactionScripts(tx *externalapi.DomainTransaction, flags txscript.ScriptFlags) error {
	var missingOutpoints []*externalapi.DomainOutpoint
	for i := range tx.Inputs {
		if tx.Inputs[i].UTXOEntry == nil {
			missingOutpoints = append(missingOutpoints, &tx.Inputs[i].PreviousOutpoint)
		}
	}
	if len(missingOutpoints) > 0 {
		return ruleerrors.NewErrMissingTxOut(missingOutpoints)
	}

	numInputs := len(tx.Inputs)
	if numInputs == 0 {
		return nil
	}
	// Compute the transaction id once, before any goroutine starts. Computing
	// it inside the goroutines would race with vm.Init's plain copy of tx
	// (engine.go:598) because TransactionID may store a cached id on tx.
	txid := *consensushashing.TransactionID(tx)
	if numInputs == 1 {
		return v.validateInputScriptCached(tx, 0, flags, txid)
	}

	errs := make([]error, numInputs)
	var wg sync.WaitGroup
	wg.Add(numInputs)

	for i := range tx.Inputs {
		go func(idx int) {
			defer wg.Done()
			errs[idx] = v.validateInputScriptCached(tx, idx, flags, txid)
		}(i)
	}

	wg.Wait()

	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

// validateInputScriptCached checks the per-input script cache before running
// the engine. Only nil (valid) results are recorded, so error wrapping,
// messages, and input-index ordering remain identical to uncached execution.
// A cache hit skips vm.Init/ParseScript/vm.Execute entirely; a miss runs the
// engine and stores the result only when validation passes.
//
// txid must be precomputed by the caller (see validateTransactionScripts and
// validateFoundInputsScripts) so that TransactionID is not invoked
// concurrently with the engine's plain copy of tx.
func (v *transactionValidator) validateInputScriptCached(
	tx *externalapi.DomainTransaction,
	inputIndex int,
	flags txscript.ScriptFlags,
	txid externalapi.DomainTransactionID,
) error {
	input := tx.Inputs[inputIndex]
	scriptPubKey := input.UTXOEntry.ScriptPublicKey()

	key := scriptCacheKey{
		txid:            txid,
		inputIndex:      inputIndex,
		signatureScript: blake2b.Sum256(input.SignatureScript),
		scriptPubKey:    blake2b.Sum256(scriptPubKey.Script),
		scriptVersion:   scriptPubKey.Version,
		flags:           flags,
	}
	if v.scriptCache.Exists(key) {
		return nil
	}

	err := v.validateInputScript(tx, inputIndex, flags, &consensushashing.SighashReusedValues{})
	if err == nil {
		v.scriptCache.Add(key)
	}
	return err
}

func (v *transactionValidator) validateInputScript(
	tx *externalapi.DomainTransaction,
	inputIndex int,
	flags txscript.ScriptFlags,
	sighashReusedValues *consensushashing.SighashReusedValues,
) error {
	input := tx.Inputs[inputIndex]
	sigScript := input.SignatureScript
	scriptPubKey := input.UTXOEntry.ScriptPublicKey()

	vm := v.enginePool.Get().(*txscript.Engine)
	defer func() {
		vm.Reset()
		v.enginePool.Put(vm)
	}()

	if err := vm.Init(scriptPubKey, tx, inputIndex, flags, v.sigCache, v.sigCacheECDSA, v.mldsa44Cache, sighashReusedValues); err != nil {
		return errors.Wrapf(ruleerrors.ErrScriptMalformed, "failed to parse input "+
			"%d which references output %s - "+
			"%s (input script bytes %x, prev "+
			"output script bytes %x)",
			inputIndex,
			input.PreviousOutpoint, err, sigScript, scriptPubKey)
	}

	if err := vm.Execute(); err != nil {
		return errors.Wrapf(ruleerrors.ErrScriptValidation, "failed to validate input "+
			"%d which references output %s - "+
			"%s (input script bytes %x, prev output "+
			"script bytes %x)",
			inputIndex,
			input.PreviousOutpoint, err, sigScript, scriptPubKey)
	}

	return nil
}

func (v *transactionValidator) calcTxSequenceLockFromReferencedUTXOEntries(_ *model.StagingArea,
	_ *externalapi.DomainHash, tx *externalapi.DomainTransaction,
) (*sequenceLock, error) {
	// A value of -1 represents a relative timelock value that will allow a transaction to be
	// included in a block at any given DAA score.
	sequenceLock := &sequenceLock{BlockDAAScore: -1}

	// Sequence locks don't apply to coinbase transactions Therefore, we
	// return sequence lock values of -1 indicating that this transaction
	// can be included within a block at any given DAA score.
	if transactionhelper.IsCoinBase(tx) {
		return sequenceLock, nil
	}

	numInputs := len(tx.Inputs)
	if numInputs == 0 {
		return sequenceLock, nil
	}

	// Fast path: avoid goroutine overhead for small input counts.
	if numInputs < 16 {
		var missingOutpoints []*externalapi.DomainOutpoint
		for i := 0; i < numInputs; i++ {
			utxoEntry := tx.Inputs[i].UTXOEntry
			if utxoEntry == nil {
				missingOutpoints = append(missingOutpoints, &tx.Inputs[i].PreviousOutpoint)
				continue
			}

			inputDAAScore := utxoEntry.BlockDAAScore()

			// Given a sequence number, we apply the relative time lock
			// mask in order to obtain the time lock delta required before
			// this input can be spent.
			sequenceNum := tx.Inputs[i].Sequence
			relativeLockUnsigned := sequenceNum & constants.SequenceLockTimeMask
			if relativeLockUnsigned > math.MaxInt64 {
				return nil, errors.Errorf("relative lock %d exceeds int64", relativeLockUnsigned)
			}
			relativeLock := int64(relativeLockUnsigned)

			// Relative time locks are disabled for this input, so we can
			// skip any further calculation.
			if sequenceNum&constants.SequenceLockTimeDisabled == constants.SequenceLockTimeDisabled {
				continue
			}
			if inputDAAScore == constants.UnacceptedDAAScore {
				continue
			}
			// The relative lock-time for this input is expressed
			// in blocks so we calculate the relative offset from
			// the input's DAA score as its converted absolute
			// lock-time. We subtract one from the relative lock in
			// order to maintain the original lockTime semantics.
			if inputDAAScore > math.MaxInt64 {
				return nil, errors.Errorf("input DAA score %d exceeds int64", inputDAAScore)
			}
			blockDAAScore := int64(inputDAAScore) + relativeLock - 1
			if blockDAAScore > sequenceLock.BlockDAAScore {
				sequenceLock.BlockDAAScore = blockDAAScore
			}
		}
		if len(missingOutpoints) > 0 {
			return nil, ruleerrors.NewErrMissingTxOut(missingOutpoints)
		}

		return sequenceLock, nil
	}

	candidateScores := make([]int64, numInputs)
	hasCandidate := make([]bool, numInputs)
	errs := make([]error, numInputs)

	var wg sync.WaitGroup
	wg.Add(numInputs)

	for i := range tx.Inputs {
		go func(idx int) {
			defer wg.Done()
			utxoEntry := tx.Inputs[idx].UTXOEntry
			if utxoEntry == nil {
				return
			}

			inputDAAScore := utxoEntry.BlockDAAScore()
			sequenceNum := tx.Inputs[idx].Sequence
			relativeLockUnsigned := sequenceNum & constants.SequenceLockTimeMask
			if relativeLockUnsigned > math.MaxInt64 {
				errs[idx] = errors.Errorf("relative lock %d exceeds int64", relativeLockUnsigned)
				return
			}
			relativeLock := int64(relativeLockUnsigned)

			if sequenceNum&constants.SequenceLockTimeDisabled == constants.SequenceLockTimeDisabled {
				return
			}
			if inputDAAScore == constants.UnacceptedDAAScore {
				return
			}
			if inputDAAScore > math.MaxInt64 {
				errs[idx] = errors.Errorf("input DAA score %d exceeds int64", inputDAAScore)
				return
			}

			candidateScores[idx] = int64(inputDAAScore) + relativeLock - 1
			hasCandidate[idx] = true
		}(i)
	}
	wg.Wait()

	// Return errors in input index order for deterministic failure behavior.
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}

	var missingOutpoints []*externalapi.DomainOutpoint
	for i := range tx.Inputs {
		if tx.Inputs[i].UTXOEntry == nil {
			missingOutpoints = append(missingOutpoints, &tx.Inputs[i].PreviousOutpoint)
			continue
		}
		if hasCandidate[i] && candidateScores[i] > sequenceLock.BlockDAAScore {
			sequenceLock.BlockDAAScore = candidateScores[i]
		}
	}

	if len(missingOutpoints) > 0 {
		return nil, ruleerrors.NewErrMissingTxOut(missingOutpoints)
	}

	return sequenceLock, nil
}

// sequenceLock represents the converted relative lock-time in
// absolute block-daa-score for a transaction input's relative lock-times.
// According to sequenceLock, after the referenced input has been confirmed
// within a block, a transaction spending that input can be included into a
// block either after the 'BlockDAAScore' has been reached.
type sequenceLock struct {
	BlockDAAScore int64
}

// sequenceLockActive determines if a transaction's sequence locks have been
// met, meaning that all the inputs of a given transaction have reached a
// DAA score sufficient for their relative lock-time maturity.
func (v *transactionValidator) sequenceLockActive(sequenceLock *sequenceLock, blockDAAScore uint64) bool {
	// If (DAA score) relative-lock time has not yet
	// reached, then the transaction is not yet mature according to its
	// sequence locks.
	if blockDAAScore > math.MaxInt64 {
		return true
	}
	if sequenceLock.BlockDAAScore >= int64(blockDAAScore) {
		return false
	}

	return true
}

func (v *transactionValidator) validateTransactionSigOpCounts(tx *externalapi.DomainTransaction, flags txscript.ScriptFlags) error {
	numInputs := len(tx.Inputs)
	if numInputs == 0 {
		return nil
	}

	// Fast path: avoid goroutine overhead for small input counts.
	if numInputs < 16 {
		for i := 0; i < numInputs; i++ {
			utxoEntry := tx.Inputs[i].UTXOEntry

			// Count the precise number of signature operations in the
			// referenced public key script.
			sigScript := tx.Inputs[i].SignatureScript
			sigOpCount := txscript.GetPreciseSigOpCountWithFlags(sigScript, utxoEntry.ScriptPublicKey(), flags)

			if sigOpCount != int(tx.Inputs[i].SigOpCount) {
				return errors.Wrapf(ruleerrors.ErrWrongSigOpCount,
					"input %d specifies SigOpCount %d while actual SigOpCount is %d",
					i, tx.Inputs[i].SigOpCount, sigOpCount)
			}
		}
		return nil
	}

	errs := make([]error, numInputs)
	var wg sync.WaitGroup
	wg.Add(numInputs)

	for i := range tx.Inputs {
		go func(idx int) {
			defer wg.Done()
			input := tx.Inputs[idx]
			sigOpCount := txscript.GetPreciseSigOpCountWithFlags(
				input.SignatureScript,
				input.UTXOEntry.ScriptPublicKey(),
				flags,
			)
			if sigOpCount != int(input.SigOpCount) {
				errs[idx] = errors.Wrapf(ruleerrors.ErrWrongSigOpCount,
					"input %d specifies SigOpCount %d while actual SigOpCount is %d",
					idx, input.SigOpCount, sigOpCount)
			}
		}(i)
	}
	wg.Wait()

	// Return errors in input index order for deterministic failure behavior.
	for _, err := range errs {
		if err != nil {
			return err
		}
	}

	return nil
}
