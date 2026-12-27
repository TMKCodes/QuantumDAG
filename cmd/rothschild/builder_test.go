package main

import (
	"fmt"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/keys"
	"github.com/QuantumDAG/QDAG/v2/cmd/qdagwallet/libqdagwallet"
	"math/rand/v2"
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool"
	"github.com/QuantumDAG/QDAG/v2/util/txmass"
)

const testPassword = "rothschild test"

// testWallet returns a qdagwallet wallet of the given secp256k1 scheme, as qdagwallet create makes it.
func testWallet(t *testing.T, params *dagconfig.Params, ecdsa bool) *keys.File {
	t.Helper()
	mnemonic, err := libqdagwallet.CreateMnemonic()
	if err != nil {
		t.Fatal(err)
	}
	file, err := keys.NewFileFromMnemonic(params, mnemonic, testPassword)
	if err != nil {
		t.Fatal(err)
	}
	file.ECDSA = ecdsa
	return file
}

var allKeyTypes = []keyType{keyTypeSchnorr, keyTypeECDSA, keyTypeMLDSA44, keyTypeMLDSA65, keyTypeMLDSA87}

// testKeys returns the run's keys for kind from a fresh wallet, paying extraSpendAddresses addresses of
// other wallets, or itself when there are none.
func testKeys(t *testing.T, params *dagconfig.Params, kind keyType, extraSpendAddresses int) *runKeys {
	t.Helper()
	k, err := keysFromWallet(params, testWallet(t, params, kind == keyTypeECDSA), testPassword, kind, 0)
	if err != nil {
		t.Fatal(err)
	}
	if k.keyType != kind {
		t.Fatalf("asked for %s keys, got %s", kind, k.keyType)
	}
	var spendAddresses []string
	for i := range extraSpendAddresses {
		other, err := keysFromWallet(params, testWallet(t, params, false), testPassword, allKeyTypes[i%2*2], 0)
		if err != nil {
			t.Fatal(err)
		}
		spendAddresses = append(spendAddresses, other.myAddress.String())
	}
	err = k.setSpendAddresses(params.Prefix, spendAddresses)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// forAllKeyTypes runs test once per signature scheme.
func forAllKeyTypes(t *testing.T, test func(t *testing.T, kind keyType)) {
	for _, kind := range allKeyTypes {
		t.Run(string(kind), func(t *testing.T) {
			t.Parallel()
			test(t, kind)
		})
	}
}

func testConfig() *configFlags {
	return &configFlags{
		FeeRate:       1,
		MinOutput:     10_000,
		MaxPayment:    1_000_000,
		MinSplitValue: 2_000_000,
		SplitOutputs:  3,
		Inputs:        1,
	}
}

func testBuilder(t *testing.T, cfg *configFlags, k *runKeys) *txBuilder {
	t.Helper()
	b, err := newTxBuilder(cfg, k, &dagconfig.MainnetParams)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func testCoins(k *runKeys, amounts ...uint64) []*coin {
	coins := make([]*coin, len(amounts))
	for i, amount := range amounts {
		id := externalapi.DomainTransactionID(*externalapi.NewDomainHashFromByteArray(&[32]byte{byte(i + 1), 7}))
		coins[i] = &coin{
			outpoint: externalapi.DomainOutpoint{TransactionID: id, Index: uint32(i)},
			entry:    utxo.NewUTXOEntry(amount, k.myScript, false, 1000),
		}
	}
	return coins
}

// checkTransaction asserts what the node's mempool and consensus check of a transaction this tool
// builds: every signature verifies, amounts balance, the fee covers the relay minimum for the real
// signed mass, no output is below --min-output, and the shape stays clear of the spam and compound
// rules.
func checkTransaction(t *testing.T, b *txBuilder, tx *externalapi.DomainTransaction, fee uint64) {
	t.Helper()
	reused := &consensushashing.SighashReusedValues{}
	inputTotal := uint64(0)
	for i, input := range tx.Inputs {
		inputTotal += input.UTXOEntry.Amount()
		// Consensus validates every input with ScriptEnableMLDSA, and requires the declared
		// SigOpCount to be the precise count under those flags.
		flags := txscript.ScriptEnableMLDSA
		sigOps := txscript.GetPreciseSigOpCountWithFlags(input.SignatureScript, input.UTXOEntry.ScriptPublicKey(), flags)
		if sigOps != int(input.SigOpCount) {
			t.Fatalf("input %d declares %d sig ops, consensus counts %d", i, input.SigOpCount, sigOps)
		}
		vm, err := txscript.NewEngine(input.UTXOEntry.ScriptPublicKey(), tx, i, flags,
			txscript.NewSigCache(10), txscript.NewSigCacheECDSA(10), txscript.NewMLDSACache(10, 10), reused)
		if err != nil {
			t.Fatalf("input %d: NewEngine: %s", i, err)
		}
		err = vm.Execute()
		if err != nil {
			t.Fatalf("input %d: signature does not verify: %s", i, err)
		}
	}

	outputTotal := uint64(0)
	for i, output := range tx.Outputs {
		if output.Value < b.minOutput {
			t.Fatalf("output %d is %d sompi, below --min-output %d", i, output.Value, b.minOutput)
		}
		outputTotal += output.Value
	}
	if inputTotal != outputTotal+fee {
		t.Fatalf("inputs %d != outputs %d + fee %d", inputTotal, outputTotal, fee)
	}

	params := &dagconfig.MainnetParams
	signedMass := txmass.NewCalculator(params.MassPerTxByte, params.MassPerScriptPubKeyByte, params.MassPerSigOp).
		CalculateTransactionMass(tx)
	if predicted := b.mass(len(tx.Inputs), outputScripts(tx)); predicted != signedMass {
		t.Fatalf("predicted mass %d, signed transaction's mass %d", predicted, signedMass)
	}
	// The mempool's minimum is mass * 1000 sompi/kg / 1000.
	if fee < signedMass {
		t.Fatalf("fee %d is under the relay minimum %d for mass %d", fee, signedMass, signedMass)
	}
	if signedMass > compoundMassLimit {
		t.Fatalf("mass %d would make the mempool rate-limit it as compound (limit %d)", signedMass, compoundMassLimit)
	}
	if extra := len(tx.Outputs) - len(tx.Inputs); extra > 2 && fee < uint64(extra)*constants.SompiPerQuantumDAG {
		t.Fatalf("%d extra outputs with fee %d: the mempool refuses it as spam", extra, fee)
	}
	if signedMass > mempool.MaximumStandardTransactionMass {
		t.Fatalf("mass %d is over the standard limit", signedMass)
	}
}

func outputScripts(tx *externalapi.DomainTransaction) []*externalapi.ScriptPublicKey {
	scripts := make([]*externalapi.ScriptPublicKey, len(tx.Outputs))
	for i, output := range tx.Outputs {
		scripts[i] = output.ScriptPublicKey
	}
	return scripts
}

func TestBuildPayment(t *testing.T) {
	forAllKeyTypes(t, func(t *testing.T, kind keyType) {
		k := testKeys(t, &dagconfig.MainnetParams, kind, 2)
		b := testBuilder(t, testConfig(), k)
		rng := rand.New(rand.NewPCG(1, 2))
		for _, inputs := range []int{1, 2, maxPaymentInputs(t, k)} {
			amounts := make([]uint64, inputs)
			for i := range amounts {
				amounts[i] = 50_000_000
			}
			tx, kind, fee, err := b.build(testCoins(k, amounts...), false, rng)
			if err != nil {
				t.Fatalf("%d inputs: %s", inputs, err)
			}
			if kind != txPayment || len(tx.Outputs) != 2 {
				t.Fatalf("%d inputs: want a payment with change, got kind %d with %d outputs", inputs, kind, len(tx.Outputs))
			}
			if !tx.Outputs[1].ScriptPublicKey.Equal(k.myScript) {
				t.Fatalf("%d inputs: change does not return to the key", inputs)
			}
			checkTransaction(t, b, tx, fee)
		}
	})
}

// maxPaymentInputs is the most inputs a payment of these keys can have and stay clear of the compound
// rule: 20 for secp256k1, fewer for ML-DSA, whose signature scripts are 3.7 to 7.2 KB.
func maxPaymentInputs(t *testing.T, k *runKeys) int {
	t.Helper()
	cfg := testConfig()
	for cfg.Inputs = maxInputsPerTransaction; cfg.Inputs > 0; cfg.Inputs-- {
		if _, err := newTxBuilder(cfg, k, &dagconfig.MainnetParams); err == nil {
			return cfg.Inputs
		}
	}
	t.Fatal("not even one input fits")
	return 0
}

// The builder refuses --inputs that would make every payment a compound transaction, and says how many fit.
func TestInputsCappedByCompoundMass(t *testing.T) {
	forAllKeyTypes(t, func(t *testing.T, kind keyType) {
		k := testKeys(t, &dagconfig.MainnetParams, kind, 0)
		maxInputs := maxPaymentInputs(t, k)
		switch kind {
		case keyTypeMLDSA44, keyTypeMLDSA65, keyTypeMLDSA87:
			// README.md gives these numbers.
			want := map[keyType]int{keyTypeMLDSA44: 10, keyTypeMLDSA65: 7, keyTypeMLDSA87: 5}[kind]
			if maxInputs != want {
				t.Fatalf("%s allowed %d inputs, want %d", kind, maxInputs, want)
			}
			cfg := testConfig()
			cfg.Inputs = maxInputs + 1
			_, err := newTxBuilder(cfg, k, &dagconfig.MainnetParams)
			if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("--inputs %d or fewer", maxInputs)) {
				t.Fatalf("want a refusal naming --inputs %d, got %v", maxInputs, err)
			}
		default:
			if maxInputs != maxInputsPerTransaction {
				t.Fatalf("%s: want all %d inputs allowed, got %d", kind, maxInputsPerTransaction, maxInputs)
			}
		}
	})
}

func TestBuildSingleOutput(t *testing.T) {
	forAllKeyTypes(t, func(t *testing.T, kind keyType) {
		k := testKeys(t, &dagconfig.MainnetParams, kind, 0)
		cfg := testConfig()
		cfg.SingleOutput = true
		b := testBuilder(t, cfg, k)
		tx, _, fee, err := b.build(testCoins(k, 5_000_000), false, rand.New(rand.NewPCG(3, 4)))
		if err != nil {
			t.Fatal(err)
		}
		if len(tx.Outputs) != 1 {
			t.Fatalf("want 1 output, got %d", len(tx.Outputs))
		}
		checkTransaction(t, b, tx, fee)
	})
}

// A coin too small to pay and keep change is sent whole; one too small even for that is refused.
func TestBuildSmallCoins(t *testing.T) {
	forAllKeyTypes(t, func(t *testing.T, kind keyType) {
		k := testKeys(t, &dagconfig.MainnetParams, kind, 0)
		b := testBuilder(t, testConfig(), k)
		rng := rand.New(rand.NewPCG(5, 6))

		tx, _, fee, err := b.build(testCoins(k, b.minUsable()+b.minOutput/2), false, rng)
		if err != nil {
			t.Fatal(err)
		}
		if len(tx.Outputs) != 1 {
			t.Fatalf("want the coin sent whole, got %d outputs", len(tx.Outputs))
		}
		checkTransaction(t, b, tx, fee)

		_, _, _, err = b.build(testCoins(k, b.minUsable()-1), false, rng)
		if err != errCoinsTooSmall {
			t.Fatalf("want errCoinsTooSmall for a coin under minUsable, got %v", err)
		}
		tx, _, fee, err = b.build(testCoins(k, b.minUsable()), false, rng)
		if err != nil {
			t.Fatalf("a coin of exactly minUsable must be spendable: %s", err)
		}
		checkTransaction(t, b, tx, fee)
	})
}

func TestBuildSplit(t *testing.T) {
	forAllKeyTypes(t, func(t *testing.T, kind keyType) {
		k := testKeys(t, &dagconfig.MainnetParams, kind, 1)
		b := testBuilder(t, testConfig(), k)
		rng := rand.New(rand.NewPCG(7, 8))

		tx, txKind, fee, err := b.build(testCoins(k, 100*constants.SompiPerQuantumDAG), true, rng)
		if err != nil {
			t.Fatal(err)
		}
		if txKind != txSplit || len(tx.Outputs) != 3 {
			t.Fatalf("want a 3-way split, got kind %d with %d outputs", txKind, len(tx.Outputs))
		}
		for i, output := range tx.Outputs {
			if !output.ScriptPublicKey.Equal(k.myScript) {
				t.Fatalf("split output %d does not return to the key", i)
			}
		}
		if fee >= constants.SompiPerQuantumDAG {
			t.Fatalf("a 1-in 3-out split must pay only the mass fee, paid %d", fee)
		}
		checkTransaction(t, b, tx, fee)

		// Too small for three outputs of --min-split-value: fewer outputs.
		tx, txKind, fee, err = b.build(testCoins(k, 2*b.minSplitValue+100_000), true, rng)
		if err != nil {
			t.Fatal(err)
		}
		if txKind != txSplit || len(tx.Outputs) != 2 {
			t.Fatalf("want a 2-way split, got kind %d with %d outputs", txKind, len(tx.Outputs))
		}
		checkTransaction(t, b, tx, fee)

		// Too small to split at all: a payment instead.
		_, txKind, _, err = b.build(testCoins(k, b.minSplitValue), true, rng)
		if err != nil {
			t.Fatal(err)
		}
		if txKind != txPayment {
			t.Fatalf("want a payment for a coin too small to split, got kind %d", txKind)
		}
	})
}

// Asked for more outputs than the mempool lets through free, the builder pays the 1 QDAG per extra
// output, and never builds a transaction heavy enough to count as compound.
func TestBuildWideSplit(t *testing.T) {
	forAllKeyTypes(t, func(t *testing.T, kind keyType) {
		k := testKeys(t, &dagconfig.MainnetParams, kind, 0)
		cfg := testConfig()
		cfg.SplitOutputs = 1000
		b := testBuilder(t, cfg, k)
		tx, txKind, fee, err := b.build(testCoins(k, 10_000*constants.SompiPerQuantumDAG), true, rand.New(rand.NewPCG(9, 10)))
		if err != nil {
			t.Fatal(err)
		}
		if txKind != txSplit {
			t.Fatalf("want a split, got kind %d", txKind)
		}
		if len(tx.Outputs) >= 1000 {
			t.Fatalf("a 1000-output split cannot stay under the compound mass limit, got %d outputs", len(tx.Outputs))
		}
		extra := uint64(len(tx.Outputs) - 1)
		if fee < extra*constants.SompiPerQuantumDAG {
			t.Fatalf("fee %d does not cover %d extra outputs", fee, extra)
		}
		checkTransaction(t, b, tx, fee)
	})
}
