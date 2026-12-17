package transactionvalidator

import (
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

// TestMissingInputPathUsesActivatedScriptFlags: the missing-input path must count sigops and run
// scripts with the flags the normal validator derives (scriptFlagsForDAAScore), which enable ML-DSA-44
// from genesis. It used ScriptNoFlags, so a correctly signed ML-DSA-44 found input failed with
// ErrWrongSigOpCount there. The test calls only scriptFlagsForDAAScore and the missing-input validator;
// it does not run the full in-context validator. The control pins that an ML-DSA-44 signature is really
// checked (a corrupted one fails).
func TestMissingInputPathUsesActivatedScriptFlags(t *testing.T) {
	var seed [mldsa44.SeedSize]byte
	pub, priv := mldsa44.NewKeyFromSeed(&seed)
	addr, err := util.NewAddressPublicKeyHashMLDSA44(pub.Bytes(), util.Bech32PrefixQuantumDAG)
	if err != nil {
		t.Fatal(err)
	}
	spk, err := txscript.PayToAddrScript(addr)
	if err != nil {
		t.Fatal(err)
	}
	tx := &externalapi.DomainTransaction{
		Inputs: []*externalapi.DomainTransactionInput{
			{PreviousOutpoint: externalapi.DomainOutpoint{Index: 0}, Sequence: ^uint64(0), SigOpCount: 1,
				UTXOEntry: utxo.NewUTXOEntry(1000, spk, false, 1)},
			{PreviousOutpoint: externalapi.DomainOutpoint{Index: 1}, Sequence: ^uint64(0), SigOpCount: 1}, // missing
		},
		Outputs: []*externalapi.DomainTransactionOutput{{Value: 500, ScriptPublicKey: spk}},
	}
	sig, err := txscript.SignatureScriptMLDSA44(tx, 0, consensushashing.SigHashAll, priv, &consensushashing.SighashReusedValues{})
	if err != nil {
		t.Fatal(err)
	}
	tx.Inputs[0].SignatureScript = sig

	params := dagconfig.MainnetParams
	v := transactionValidator{dagParams: &params,
		sigCache:                  txscript.NewSigCache(sigCacheSize),
		sigCacheECDSA:             txscript.NewSigCacheECDSA(sigCacheSize),
		mldsa44Cache:              txscript.NewMLDSA44Cache(10, 10),
		scriptCache:               NewScriptCache(sigCacheSize),
		enginePool:                &sync.Pool{New: func() any { return &txscript.Engine{} }},
		blockCoinbaseMaturity:     1000,
	}

	for _, daaScore := range []uint64{0, 1000} {
		if flags := v.scriptFlagsForDAAScore(daaScore); flags&txscript.ScriptEnableMLDSA44 == 0 {
			t.Fatalf("precondition: ML-DSA-44 should be active at DAA %d", daaScore)
		}
	}
	if err := v.ValidateTransactionWithMissingInputsAndPopulateFee(nil, tx, nil, 1000); err != nil {
		t.Fatalf("missing-input path rejects a valid ML-DSA-44 input: %v", err)
	}

	// Control: a corrupted signature is rejected.
	corrupted := tx.Clone()
	corrupted.Inputs[0].SignatureScript[len(corrupted.Inputs[0].SignatureScript)/2] ^= 0xff
	if err := v.ValidateTransactionWithMissingInputsAndPopulateFee(nil, corrupted, nil, 1000); err == nil {
		t.Fatal("missing-input path accepted a corrupted ML-DSA-44 signature")
	}
}
