package server

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/dagconfig"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool"
	"github.com/QuantumDAG/QDAG/v2/util/txmass"
)

// TestCoinsPerPayment pins how many coins one payment can spend with each signature type. The numbers are
// documented in README.md, cmd/qdagwallet/README.md, section 7.4 of the whitepaper and the explorer's wiki
// (coinsPerPayment in site/src/client/routes/Wiki.tsx): change them together.
func TestCoinsPerPayment(t *testing.T) {
	params := &dagconfig.MainnetParams
	calculator := txmass.NewCalculator(params.MassPerTxByte, params.MassPerScriptPubKeyByte, params.MassPerSigOp)
	mostCoins := func(signatureScriptSize, outputScriptSize, outputCount int) int {
		transaction := &externalapi.DomainTransaction{SubnetworkID: subnetworks.SubnetworkIDNative}
		for range outputCount {
			transaction.Outputs = append(transaction.Outputs, &externalapi.DomainTransactionOutput{
				Value: 1, ScriptPublicKey: &externalapi.ScriptPublicKey{Script: make([]byte, outputScriptSize)},
			})
		}
		for {
			transaction.Inputs = append(transaction.Inputs, &externalapi.DomainTransactionInput{
				SignatureScript: make([]byte, signatureScriptSize), SigOpCount: 1,
			})
			if calculator.CalculateTransactionMass(transaction) > mempool.MaximumStandardTransactionMass {
				return len(transaction.Inputs) - 1
			}
		}
	}

	// An ML-DSA signature script pushes the signature with its type byte, and the public key.
	const push = 3
	for _, test := range []struct {
		name                                  string
		signatureScriptSize, outputScriptSize int
		withChange, withoutChange             int
	}{
		{"Schnorr", 1 + 64 + 1, 34, 88, 88},
		{"ECDSA", 1 + 64 + 1, 35, 88, 88},
		{"ML-DSA-44", push + 2420 + 1 + push + 1312, 37, 20, 20},
		{"ML-DSA-65", push + 3309 + 1 + push + 1952, 37, 15, 15},
		{"ML-DSA-87", push + 4627 + 1 + push + 2592, 37, 11, 12},
	} {
		if got := mostCoins(test.signatureScriptSize, test.outputScriptSize, 2); got != test.withChange {
			t.Errorf("%s: a payment with change can spend %d coins, documented as %d", test.name, got, test.withChange)
		}
		if got := mostCoins(test.signatureScriptSize, test.outputScriptSize, 1); got != test.withoutChange {
			t.Errorf("%s: a payment without change can spend %d coins, documented as %d", test.name, got, test.withoutChange)
		}
	}
}
