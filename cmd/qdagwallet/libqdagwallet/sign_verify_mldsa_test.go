package libqdagwallet

import (
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/mldsa"
	"github.com/QuantumDAG/QDAG/domain/consensus/utils/utxo"
)

// TestSignAndVerifyMLDSADiscardsBadSignature signs with a key other than the one the output is locked to,
// which gives what a fault in the signer gives: a signature that does not verify.
func TestSignAndVerifyMLDSADiscardsBadSignature(t *testing.T) {
	tx := &externalapi.DomainTransaction{Inputs: []*externalapi.DomainTransactionInput{{
		UTXOEntry: utxo.NewUTXOEntry(1, &externalapi.ScriptPublicKey{Script: []byte{0x51}}, false, 0),
	}}}
	for _, level := range mldsa.Levels {
		publicKey, privateKey, err := mldsa.NewKeyFromSeed(level, &[mldsa.SeedSize]byte{1})
		if err != nil {
			t.Fatal(err)
		}
		_, otherPrivateKey, err := mldsa.NewKeyFromSeed(level, &[mldsa.SeedSize]byte{2})
		if err != nil {
			t.Fatal(err)
		}

		signature, err := signAndVerifyMLDSA(tx, 0, level, publicKey.Bytes(), privateKey, &consensushashing.SighashReusedValues{})
		if err != nil || len(signature) != level.SignatureSize()+1 {
			t.Errorf("%s: good signature: %d bytes, %v", level, len(signature), err)
		}
		signature, err = signAndVerifyMLDSA(tx, 0, level, publicKey.Bytes(), otherPrivateKey, &consensushashing.SighashReusedValues{})
		if err == nil || !strings.Contains(err.Error(), "does not verify") || signature != nil {
			t.Errorf("%s: bad signature: %d bytes, %v", level, len(signature), err)
		}
	}
}
