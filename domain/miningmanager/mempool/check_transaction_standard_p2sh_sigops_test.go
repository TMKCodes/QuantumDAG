package mempool

import (
	"strings"
	"testing"

	"github.com/HoosatNetwork/HTND/v2/domain/consensus/model/externalapi"
	"github.com/HoosatNetwork/HTND/v2/domain/consensus/utils/txscript"
	"github.com/HoosatNetwork/HTND/v2/domain/consensus/utils/utxo"
)

// p2shSpendWithSigOps returns a transaction spending a P2SH output whose redeem script holds
// sigOps copies of opcode, with a fee well above the minimum so only sigop standardness is judged.
func p2shSpendWithSigOps(t *testing.T, opcode byte, sigOps int) *externalapi.DomainTransaction {
	t.Helper()
	redeemScript := make([]byte, sigOps)
	for i := range redeemScript {
		redeemScript[i] = opcode
	}
	scriptPubKey, err := txscript.PayToScriptHashScript(redeemScript)
	if err != nil {
		t.Fatalf("PayToScriptHashScript: %+v", err)
	}
	signatureScript, err := txscript.NewScriptBuilder().AddData(redeemScript).Script()
	if err != nil {
		t.Fatalf("Script: %+v", err)
	}
	tx := transactionSpending(utxo.NewUTXOEntry(1_000_000, &externalapi.ScriptPublicKey{Script: scriptPubKey}, false, 0))
	tx.Inputs[0].SignatureScript = signatureScript
	tx.StoreFee(1_000_000)
	return tx
}

// TestCheckTransactionStandardP2SHSigOpsMLDSA44 pins the 15/16 boundary of maxStandardP2SHSigOps.
// ML-DSA-44 is active from genesis, so OP_CHECKSIGMLDSA44 counts like OP_CHECKSIG does.
func TestCheckTransactionStandardP2SHSigOpsMLDSA44(t *testing.T) {
	tests := []struct {
		name    string
		virtual uint64
		opcode  byte
		sigOps  int
		wantErr bool
	}{
		{"checksig 15", 0, txscript.OpCheckSig, 15, false},
		{"checksig 16", 0, txscript.OpCheckSig, 16, true},
		{"mldsa 15", 0, txscript.OpCheckSigMLDSA44, 15, false},
		{"mldsa 16 is counted", 0, txscript.OpCheckSigMLDSA44, 16, true},
		{"mldsa 16 is counted, well past genesis", 1_000_000, txscript.OpCheckSigMLDSA44, 16, true},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			mp := newMempoolAtVirtualDAAScore(test.virtual)
			err := mp.checkTransactionStandardInContext(p2shSpendWithSigOps(t, test.opcode, test.sigOps))
			if !test.wantErr {
				if err != nil {
					t.Fatalf("expected the transaction to be standard, got: %+v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), "signature operations") {
				t.Fatalf("expected a sigop standardness rejection, got: %+v", err)
			}
			if code, found := extractRejectCode(err); !found || code != RejectNonstandard {
				t.Fatalf("expected RejectNonstandard, got %v (found %t)", code, found)
			}
		})
	}
}
