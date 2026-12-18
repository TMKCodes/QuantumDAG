package transactionvalidator

import (
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/cloudflare/circl/sign/mldsa/mldsa44"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util"
)

// newScriptValidatingValidator builds a transactionValidator wired with all
// caches and an engine pool, ready to run validateTransactionScripts.
func newScriptValidatingValidator(t *testing.T) *transactionValidator {
	t.Helper()
	params := dagconfig.MainnetParams
	return &transactionValidator{
		dagParams:             &params,
		sigCache:              txscript.NewSigCache(sigCacheSize),
		sigCacheECDSA:         txscript.NewSigCacheECDSA(sigCacheSize),
		mldsa44Cache:          txscript.NewMLDSA44Cache(1000, 100),
		scriptCache:           NewScriptCache(scriptCacheSize),
		enginePool:            &sync.Pool{New: func() any { return &txscript.Engine{} }},
		blockCoinbaseMaturity: 1000,
	}
}

// mldsa44Key derives a deterministic ML-DSA-44 key pair from a single seed byte.
func mldsa44Key(t testing.TB, seedByte byte) (*mldsa44.PublicKey, *mldsa44.PrivateKey) {
	t.Helper()
	var seed [mldsa44.SeedSize]byte
	seed[0] = seedByte
	pub, priv := mldsa44.NewKeyFromSeed(&seed)
	return pub, priv
}

// spkFromPub builds the pay-to-pubkey-hash (ML-DSA-44) script public key for a pub key.
func spkFromPub(t testing.TB, pub *mldsa44.PublicKey) *externalapi.ScriptPublicKey {
	t.Helper()
	addr, err := util.NewAddressPublicKeyHashMLDSA44(pub.Bytes(), util.Bech32PrefixQuantumDAG)
	if err != nil {
		t.Fatal(err)
	}
	spk, err := txscript.PayToAddrScript(addr)
	if err != nil {
		t.Fatal(err)
	}
	return spk
}

// newValidMLDSA44Tx builds a transaction whose every input carries a valid
// ML-DSA-44 signature under the key derived from seedByte. It returns the
// transaction and the matching script public key.
func newValidMLDSA44Tx(t testing.TB, numInputs int, seedByte byte) (*externalapi.DomainTransaction, *externalapi.ScriptPublicKey) {
	t.Helper()
	pub, priv := mldsa44Key(t, seedByte)
	spk := spkFromPub(t, pub)

	inputs := make([]*externalapi.DomainTransactionInput, numInputs)
	for i := 0; i < numInputs; i++ {
		inputs[i] = &externalapi.DomainTransactionInput{
			PreviousOutpoint: externalapi.DomainOutpoint{Index: uint32(i)},
			Sequence:         ^uint64(0),
			SigOpCount:       1,
			UTXOEntry:        utxo.NewUTXOEntry(1000, spk, false, 1),
		}
	}
	tx := &externalapi.DomainTransaction{
		Inputs:  inputs,
		Outputs: []*externalapi.DomainTransactionOutput{{Value: 500, ScriptPublicKey: spk}},
	}
	for i := 0; i < numInputs; i++ {
		sig, err := txscript.SignatureScriptMLDSA44(tx, i, consensushashing.SigHashAll, priv, &consensushashing.SighashReusedValues{})
		if err != nil {
			t.Fatalf("sign input %d: %v", i, err)
		}
		tx.Inputs[i].SignatureScript = sig
	}
	return tx, spk
}

// TestValidateTransactionScriptsCacheHit validates twice; the second call is a
// cache hit and must still return nil (no engine re-run needed for correctness).
func TestValidateTransactionScriptsCacheHit(t *testing.T) {
	v := newScriptValidatingValidator(t)
	tx, _ := newValidMLDSA44Tx(t, 1, 1)
	flags := txscript.ScriptEnableMLDSA44

	if err := v.validateTransactionScripts(tx, flags); err != nil {
		t.Fatalf("first validation rejected valid input: %v", err)
	}
	if err := v.validateTransactionScripts(tx, flags); err != nil {
		t.Fatalf("second validation (cache hit) rejected valid input: %v", err)
	}
}

// TestValidateTransactionScriptsInvalidNotCached pins that invalid results are
// never cached, so a failing input is re-run (and fails again) on every call.
func TestValidateTransactionScriptsInvalidNotCached(t *testing.T) {
	v := newScriptValidatingValidator(t)
	tx, _ := newValidMLDSA44Tx(t, 1, 1)
	flags := txscript.ScriptEnableMLDSA44

	// Corrupt the signature: same txid (sigs are excluded from the txid) but a
	// different signatureScript hash => must miss and fail, not hit.
	corrupted := tx.Clone()
	corrupted.Inputs[0].SignatureScript[len(corrupted.Inputs[0].SignatureScript)/2] ^= 0xff

	if err := v.validateTransactionScripts(corrupted, flags); err == nil {
		t.Fatal("expected corrupted signature to be rejected")
	}
	if err := v.validateTransactionScripts(corrupted, flags); err == nil {
		t.Fatal("expected corrupted signature to be rejected on re-run (not cached)")
	}
}

// TestValidateTransactionScriptsScriptPubKeyChangeMisses pins that the same
// txid with a different UTXO scriptPublicKey misses and re-validates. The
// clone preserves every txid-relevant field (txid excludes UTXO entries and
// signature scripts) but references a different script public key.
func TestValidateTransactionScriptsScriptPubKeyChangeMisses(t *testing.T) {
	v := newScriptValidatingValidator(t)
	tx, _ := newValidMLDSA44Tx(t, 1, 1)
	pubB, _ := mldsa44Key(t, 2)
	spkB := spkFromPub(t, pubB)
	flags := txscript.ScriptEnableMLDSA44

	if err := v.validateTransactionScripts(tx, flags); err != nil {
		t.Fatalf("first validation rejected valid input: %v", err)
	}

	// Same txid, different UTXO scriptPublicKey: must miss the cache and the
	// signature (made for seed-1's key) must fail against spkB.
	clone := tx.Clone()
	clone.Inputs[0].UTXOEntry = utxo.NewUTXOEntry(1000, spkB, false, 1)
	if err := v.validateTransactionScripts(clone, flags); err == nil {
		t.Fatal("expected validation against a different scriptPubKey to fail (cache miss)")
	}
}

// TestValidateTransactionScriptsFlagsChangeMisses pins that a flags change
// misses even for an identical transaction.
func TestValidateTransactionScriptsFlagsChangeMisses(t *testing.T) {
	v := newScriptValidatingValidator(t)
	tx, _ := newValidMLDSA44Tx(t, 1, 1)
	txid := *consensushashing.TransactionID(tx)

	if err := v.validateInputScriptCached(tx, 0, txscript.ScriptEnableMLDSA44, txid); err != nil {
		t.Fatalf("MLDSA44 validation rejected valid input: %v", err)
	}
	// ScriptNoFlags makes OP_CHECKSIGMLDSA44 a reserved opcode => miss and fail.
	if err := v.validateInputScriptCached(tx, 0, txscript.ScriptNoFlags, txid); err == nil {
		t.Fatal("expected ScriptNoFlags validation to fail (cache miss)")
	}
}

// TestValidateTransactionScriptsPartialCacheErrorOrdering pins that with a
// partially-populated cache, the first error in input index order is still
// returned and cached-valid inputs are skipped without re-running.
func TestValidateTransactionScriptsPartialCacheErrorOrdering(t *testing.T) {
	v := newScriptValidatingValidator(t)
	tx, _ := newValidMLDSA44Tx(t, 2, 1)
	flags := txscript.ScriptEnableMLDSA44

	// Both inputs valid => both cached.
	if err := v.validateTransactionScripts(tx, flags); err != nil {
		t.Fatalf("initial validation rejected valid inputs: %v", err)
	}

	// Corrupt input 1 only: input 0 is a cache hit (skipped), input 1 misses
	// and fails. The returned error must reference input 1.
	corruptInput1 := tx.Clone()
	corruptInput1.Inputs[1].SignatureScript[len(corruptInput1.Inputs[1].SignatureScript)/2] ^= 0xff
	err := v.validateTransactionScripts(corruptInput1, flags)
	if err == nil {
		t.Fatal("expected input 1 corruption to be rejected")
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("input %d ", 1)) {
		t.Fatalf("expected error to reference input 1, got: %v", err)
	}

	// Corrupt input 0 only: input 0 misses and fails immediately, before input
	// 1 (which is cached-valid) is even considered.
	corruptInput0 := tx.Clone()
	corruptInput0.Inputs[0].SignatureScript[len(corruptInput0.Inputs[0].SignatureScript)/2] ^= 0xff
	err = v.validateTransactionScripts(corruptInput0, flags)
	if err == nil {
		t.Fatal("expected input 0 corruption to be rejected")
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("input %d ", 0)) {
		t.Fatalf("expected error to reference input 0, got: %v", err)
	}
}

// TestValidateTransactionScriptsConcurrent pins that concurrent validation is
// race-free and consistent under -race. Each goroutine validates its own clone
// of the transaction (production validates distinct transaction objects), so
// there is no same-tx TransactionID/vm.Init race.
func TestValidateTransactionScriptsConcurrent(t *testing.T) {
	v := newScriptValidatingValidator(t)
	tx, _ := newValidMLDSA44Tx(t, 2, 1)
	flags := txscript.ScriptEnableMLDSA44

	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			clone := tx.Clone()
			if err := v.validateTransactionScripts(clone, flags); err != nil {
				mu.Lock()
				if firstErr == nil {
					firstErr = err
				}
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("concurrent validation failed: %v", firstErr)
	}
}

// BenchmarkValidateTransactionScriptsCacheWarm benchmarks repeated validation
// of the same transaction with a warm per-input cache (hits after the first).
func BenchmarkValidateTransactionScriptsCacheWarm(b *testing.B) {
	params := dagconfig.MainnetParams
	v := &transactionValidator{
		dagParams:             &params,
		sigCache:              txscript.NewSigCache(sigCacheSize),
		sigCacheECDSA:         txscript.NewSigCacheECDSA(sigCacheSize),
		mldsa44Cache:          txscript.NewMLDSA44Cache(1000, 100),
		scriptCache:           NewScriptCache(scriptCacheSize),
		enginePool:            &sync.Pool{New: func() any { return &txscript.Engine{} }},
		blockCoinbaseMaturity: 1000,
	}
	tx, _ := newValidMLDSA44Tx(b, 2, 1)
	flags := txscript.ScriptEnableMLDSA44

	if err := v.validateTransactionScripts(tx, flags); err != nil {
		b.Fatalf("warmup: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := v.validateTransactionScripts(tx, flags); err != nil {
			b.Fatalf("iteration %d: %v", i, err)
		}
	}
}

// BenchmarkValidateTransactionScriptsEngineDirect benchmarks the raw engine
// path (validateInputScript) with no cache, for comparison.
func BenchmarkValidateTransactionScriptsEngineDirect(b *testing.B) {
	params := dagconfig.MainnetParams
	v := &transactionValidator{
		dagParams:             &params,
		sigCache:              txscript.NewSigCache(sigCacheSize),
		sigCacheECDSA:         txscript.NewSigCacheECDSA(sigCacheSize),
		mldsa44Cache:          txscript.NewMLDSA44Cache(1000, 100),
		enginePool:            &sync.Pool{New: func() any { return &txscript.Engine{} }},
		blockCoinbaseMaturity: 1000,
	}
	tx, _ := newValidMLDSA44Tx(b, 2, 1)
	flags := txscript.ScriptEnableMLDSA44

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		for idx := 0; idx < len(tx.Inputs); idx++ {
			if err := v.validateInputScript(tx, idx, flags, &consensushashing.SighashReusedValues{}); err != nil {
				b.Fatalf("input %d: %v", idx, err)
			}
		}
	}
}

// BenchmarkValidateTransactionInContextAndPopulateFeeWarm benchmarks the full
// in-context validation (fee, maturity, sequence lock, sigops, scripts) with a warm
// per-input script cache: scripts hit after the first iteration.
func BenchmarkValidateTransactionInContextAndPopulateFeeWarm(b *testing.B) {
	params := dagconfig.MainnetParams
	v := &transactionValidator{
		dagParams:             &params,
		sigCache:              txscript.NewSigCache(sigCacheSize),
		sigCacheECDSA:         txscript.NewSigCacheECDSA(sigCacheSize),
		mldsa44Cache:          txscript.NewMLDSA44Cache(1000, 100),
		scriptCache:           NewScriptCache(scriptCacheSize),
		enginePool:            &sync.Pool{New: func() any { return &txscript.Engine{} }},
		blockCoinbaseMaturity: 1000,
	}
	tx, _ := newValidMLDSA44Tx(b, 2, 1)

	if err := v.ValidateTransactionInContextAndPopulateFee(nil, tx, nil, 1000); err != nil {
		b.Fatalf("warmup: %v", err)
	}

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := v.ValidateTransactionInContextAndPopulateFee(nil, tx, nil, 1000); err != nil {
			b.Fatalf("iteration %d: %v", i, err)
		}
	}
}

// BenchmarkValidateTransactionInContextAndPopulateFeeCold benchmarks the full
// validation with the per-input script cache effectively disabled (a zero-capacity
// cache: Add is a no-op and Exists is always false), so the engine runs for every
// input. This is the uncached "before" path. The validator, engines and signature
// caches are reused for the whole loop; only the script cache has no entries.
func BenchmarkValidateTransactionInContextAndPopulateFeeCold(b *testing.B) {
	params := dagconfig.MainnetParams
	v := &transactionValidator{
		dagParams:             &params,
		sigCache:              txscript.NewSigCache(sigCacheSize),
		sigCacheECDSA:         txscript.NewSigCacheECDSA(sigCacheSize),
		mldsa44Cache:          txscript.NewMLDSA44Cache(1000, 100),
		scriptCache:           NewScriptCache(0),
		enginePool:            &sync.Pool{New: func() any { return &txscript.Engine{} }},
		blockCoinbaseMaturity: 1000,
	}
	tx, _ := newValidMLDSA44Tx(b, 2, 1)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := v.ValidateTransactionInContextAndPopulateFee(nil, tx, nil, 1000); err != nil {
			b.Fatalf("iteration %d: %v", i, err)
		}
	}
}
