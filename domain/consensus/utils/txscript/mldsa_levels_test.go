package txscript

import (
	"bytes"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/util"
)

func mldsaLevelKey(t testing.TB, level mldsa.Level, seedByte byte) ([]byte, mldsa.PrivateKey) {
	t.Helper()
	seed := [mldsa.SeedSize]byte{seedByte}
	publicKey, privateKey, err := mldsa.NewKeyFromSeed(level, &seed)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := publicKey.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	return encoded, privateKey
}

func mldsaLevelAddress(t testing.TB, level mldsa.Level, publicKey []byte) util.Address {
	t.Helper()
	var address util.Address
	var err error
	switch level {
	case mldsa.Level44:
		address, err = util.NewAddressPublicKeyHashMLDSA44(publicKey, util.Bech32PrefixQuantumDAG)
	case mldsa.Level65:
		address, err = util.NewAddressPublicKeyHashMLDSA65(publicKey, util.Bech32PrefixQuantumDAG)
	case mldsa.Level87:
		address, err = util.NewAddressPublicKeyHashMLDSA87(publicKey, util.Bech32PrefixQuantumDAG)
	}
	if err != nil {
		t.Fatal(err)
	}
	return address
}

func mldsaSpendOf(scriptPubKey *externalapi.ScriptPublicKey) *externalapi.DomainTransaction {
	tx := newMinimalTestTxWith(nil, 0, 0)
	tx.Inputs[0].UTXOEntry = utxo.NewUTXOEntry(500, scriptPubKey, false, 100)
	tx.Outputs[0].ScriptPublicKey = scriptPubKey
	return tx
}

func TestMLDSALevelSpends(t *testing.T) {
	classes := map[mldsa.Level]ScriptClass{
		mldsa.Level44: PubKeyHashMLDSA44Ty, mldsa.Level65: PubKeyHashMLDSA65Ty, mldsa.Level87: PubKeyHashMLDSA87Ty,
	}
	sigScriptSizes := map[mldsa.Level]int{mldsa.Level44: 3739, mldsa.Level65: 5268, mldsa.Level87: 7226}
	for _, level := range mldsa.Levels {
		t.Run(level.String(), func(t *testing.T) {
			publicKey, privateKey := mldsaLevelKey(t, level, 1)
			address := mldsaLevelAddress(t, level, publicKey)
			decoded, err := util.DecodeAddress(address.String(), util.Bech32PrefixQuantumDAG)
			if err != nil || decoded.String() != address.String() {
				t.Fatalf("address %s decodes to %v, %v", address, decoded, err)
			}
			scriptPubKey, err := PayToAddrScript(decoded)
			if err != nil {
				t.Fatal(err)
			}
			class, extracted, err := ExtractScriptPubKeyAddress(scriptPubKey, &dagconfig.MainnetParams)
			if err != nil || class != classes[level] || extracted.String() != address.String() {
				t.Fatalf("extracted %s %v, %v", class, extracted, err)
			}
			if got, ok := class.MLDSALevel(); !ok || got != level {
				t.Fatalf("class level: %s %t", got, ok)
			}

			tx := mldsaSpendOf(scriptPubKey)
			sigScript, err := SignatureScriptMLDSA(tx, 0, consensushashing.SigHashAll, privateKey, &consensushashing.SighashReusedValues{})
			if err != nil {
				t.Fatal(err)
			}
			if len(sigScript) != sigScriptSizes[level] {
				t.Fatalf("signature script is %d bytes, want %d", len(sigScript), sigScriptSizes[level])
			}
			tx.Inputs[0].SignatureScript = sigScript
			if err := executeMLDSA44(tx, scriptPubKey, ScriptEnableMLDSA); err != nil {
				t.Fatalf("a valid spend failed: %v", err)
			}
			if got := GetPreciseSigOpCountWithFlags(sigScript, scriptPubKey, ScriptEnableMLDSA); got != 1 {
				t.Fatalf("sigops: %d", got)
			}
			// Only the level's own flag enables it.
			if err := executeMLDSA44(tx, scriptPubKey, mldsaFlag(level)); err != nil {
				t.Fatalf("a valid spend failed under its own flag: %v", err)
			}
			without := ScriptEnableMLDSA &^ mldsaFlag(level)
			if err := executeMLDSA44(tx, scriptPubKey, without); err == nil {
				t.Fatal("a spend succeeded without its flag")
			}
			if got := GetPreciseSigOpCountWithFlags(sigScript, scriptPubKey, without); got != 0 {
				t.Fatalf("sigops without the flag: %d", got)
			}

			tx.Outputs[0].Value++
			if err := executeMLDSA44(tx, scriptPubKey, ScriptEnableMLDSA); !IsErrorCode(err, ErrNullFail) {
				t.Fatalf("a signature of another transaction: want ErrNullFail, got %v", err)
			}
		})
	}
}

// TestMLDSALevelsAreSeparate pins that a level's signature, key and signature hash mean nothing to the
// opcode of another level.
func TestMLDSALevelsAreSeparate(t *testing.T) {
	hashes := map[externalapi.DomainHash]mldsa.Level{}
	for _, signed := range mldsa.Levels {
		publicKey, privateKey := mldsaLevelKey(t, signed, 1)
		for _, opcode := range mldsa.Levels {
			script, err := payToPubKeyHashScriptMLDSA(opcode, util.HashBlake2b(publicKey))
			if err != nil {
				t.Fatal(err)
			}
			scriptPubKey := &externalapi.ScriptPublicKey{Script: script}
			tx := mldsaSpendOf(scriptPubKey)
			tx.Inputs[0].SignatureScript, err = SignatureScriptMLDSA(tx, 0, consensushashing.SigHashAll, privateKey, &consensushashing.SighashReusedValues{})
			if err != nil {
				t.Fatal(err)
			}
			err = executeMLDSA44(tx, scriptPubKey, ScriptEnableMLDSA)
			if (signed == opcode) != (err == nil) {
				t.Fatalf("%s spend of a %s output: %v", signed, opcode, err)
			}
		}
		fixed := mldsaSpendOf(&externalapi.ScriptPublicKey{Script: []byte{OpTrue}})
		hash, err := consensushashing.CalculateSignatureHashMLDSA(signed, fixed, 0, consensushashing.SigHashAll, &consensushashing.SighashReusedValues{})
		if err != nil {
			t.Fatal(err)
		}
		if other, ok := hashes[*hash]; ok {
			t.Fatalf("%s and %s share a signature hash", signed, other)
		}
		hashes[*hash] = signed
	}
}

// TestMLDSALevelMultiSig spends small and the largest multisigs of every level.
func TestMLDSALevelMultiSig(t *testing.T) {
	largest := map[mldsa.Level]int{mldsa.Level44: 41628, mldsa.Level65: 58447, mldsa.Level87: 79985}
	for _, level := range mldsa.Levels {
		for _, size := range []struct{ required, keys int }{{1, 2}, {2, 3}, {3, 5}, {11, 11}} {
			publicKeys, privateKeys := make([][]byte, size.keys), make([]mldsa.PrivateKey, size.keys)
			hashes := make([][]byte, size.keys)
			for i := range publicKeys {
				publicKeys[i], privateKeys[i] = mldsaLevelKey(t, level, byte(i+1))
				hashes[i] = util.HashBlake2b(publicKeys[i])
			}
			redeemScript, err := MultiSigMLDSARedeemScript(level, hashes, size.required)
			if err != nil {
				t.Fatal(err)
			}
			gotLevel, required, gotHashes, err := ExtractMultiSigMLDSARedeemScript(redeemScript)
			if err != nil || gotLevel != level || required != size.required || len(gotHashes) != size.keys {
				t.Fatalf("extracted %s %d-of-%d, %v", gotLevel, required, len(gotHashes), err)
			}
			tx, scriptPubKey := newMLDSA44MultiSigSpendTx(t, redeemScript)
			signatures := make([][]byte, size.keys)
			for i := size.keys - size.required; i < size.keys; i++ {
				signatures[i], err = RawTxInSignatureMLDSA(tx, 0, consensushashing.SigHashAll, privateKeys[i], &consensushashing.SighashReusedValues{})
				if err != nil {
					t.Fatal(err)
				}
			}
			sigScript, err := MultiSigMLDSASignatureScript(redeemScript, signatures, publicKeys)
			if err != nil {
				t.Fatal(err)
			}
			if size.required == MaxMLDSAMultiSigSignatures && len(sigScript) != largest[level] {
				t.Fatalf("%s: the largest signature script is %d bytes, want %d", level, len(sigScript), largest[level])
			}
			tx.Inputs[0].SignatureScript = sigScript
			if err := executeMLDSA44(tx, scriptPubKey, ScriptEnableMLDSA); err != nil {
				t.Fatalf("%s %d-of-%d: %v", level, size.required, size.keys, err)
			}
			if got := GetPreciseSigOpCountWithFlags(sigScript, scriptPubKey, ScriptEnableMLDSA); got != size.keys {
				t.Fatalf("sigops: %d", got)
			}
			tx.Outputs[0].Value++
			if err := executeMLDSA44(tx, scriptPubKey, ScriptEnableMLDSA); !IsErrorCode(err, ErrNullFail) {
				t.Fatalf("want ErrNullFail, got %v", err)
			}
		}
	}

	// The opcodes of two levels do not mix.
	_, hashes := mldsa44TestSigners(t, 2)
	mixed, err := MultiSigMLDSARedeemScript(mldsa.Level44, hashes, 1)
	if err != nil {
		t.Fatal(err)
	}
	mixed[bytes.LastIndexByte(mixed, OpCheckSigMLDSA44)] = OpCheckSigMLDSA65
	if IsMultiSigMLDSARedeemScript(mixed) {
		t.Fatal("a redeem script of two levels was recognised")
	}
}

// TestScriptSizeLimits pins that only signature scripts, and only with ML-DSA enabled, may pass
// MaxScriptSize.
func TestScriptSizeLimits(t *testing.T) {
	pushes := func(size int) []byte { return bytes.Repeat([]byte{Op1}, size) }
	for _, test := range []struct {
		name              string
		signature, output int
		flags             ScriptFlags
		isTooBig          bool
	}{
		{"signature at the old limit without flags", MaxScriptSize, 1, ScriptNoFlags, false},
		{"signature over the old limit without flags", MaxScriptSize + 1, 1, ScriptNoFlags, true},
		{"signature at the new limit", MaxSignatureScriptSize, 1, ScriptEnableMLDSA, false},
		{"signature over the new limit", MaxSignatureScriptSize + 1, 1, ScriptEnableMLDSA, true},
		{"output over the limit", 1, MaxScriptSize + 1, ScriptEnableMLDSA, true},
	} {
		scriptPubKey := &externalapi.ScriptPublicKey{Script: pushes(test.output)}
		tx := mldsaSpendOf(scriptPubKey)
		tx.Inputs[0].SignatureScript = pushes(test.signature)
		_, err := NewEngine(scriptPubKey, tx, 0, test.flags, nil, nil, nil, &consensushashing.SighashReusedValues{})
		if IsErrorCode(err, ErrScriptTooBig) != test.isTooBig {
			t.Errorf("%s: %v", test.name, err)
		}
	}
}

func BenchmarkMLDSAVerify(b *testing.B) {
	for _, level := range mldsa.Levels {
		publicKey, privateKey := mldsaLevelKey(b, level, 1)
		message := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{1})
		signature, err := mldsa.Sign(privateKey, message.ByteSlice())
		if err != nil {
			b.Fatal(err)
		}
		b.Run(level.String(), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if valid, _ := (*MLDSACache)(nil).verify(level, message, publicKey, signature); !valid {
					b.Fatal("invalid")
				}
			}
		})
	}
}
