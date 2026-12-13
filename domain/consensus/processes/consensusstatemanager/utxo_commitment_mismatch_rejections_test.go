package consensusstatemanager

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/ruleerrors"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/pkg/errors"
)

// rejectingTransactionValidator fails the transactions it lists and passes every other one.
type rejectingTransactionValidator struct {
	model.TransactionValidator
	reject map[externalapi.DomainTransactionID]error
}

func (v rejectingTransactionValidator) ValidateTransactionInContextAndPopulateFee(
	_ *model.StagingArea, tx *externalapi.DomainTransaction, _ *externalapi.DomainHash, _ uint64,
) error {
	return v.reject[*consensushashing.TransactionID(tx)]
}

// TestUnacceptedTransactionsReportExplainsEachRejection pins the part of a halt report that answers the question a
// coinbase short by whole fees asks: which merge-set transactions did this node not accept, and why. It covers each
// way the pass rejects one - an input spent earlier in the pass, a coin absent from the selected parent's past
// (one virtual holds, and one only an unaccepted transaction would have created), and a rule failure with every
// input resolved - and the coin a block's own transaction spends that nothing accepted created.
func TestUnacceptedTransactionsReportExplainsEachRejection(t *testing.T) {
	script := &externalapi.ScriptPublicKey{Script: []byte{0x51}, Version: 0}
	spend := func(value uint64, spends ...externalapi.DomainOutpoint) *externalapi.DomainTransaction {
		inputs := make([]*externalapi.DomainTransactionInput, len(spends))
		for i, outpoint := range spends {
			inputs[i] = &externalapi.DomainTransactionInput{PreviousOutpoint: outpoint}
		}
		return &externalapi.DomainTransaction{Inputs: inputs, Outputs: []*externalapi.DomainTransactionOutput{
			{Value: value, ScriptPublicKey: script}, {Value: value, ScriptPublicKey: script},
		}}
	}
	coinbase := func(value uint64) *externalapi.DomainTransaction {
		return &externalapi.DomainTransaction{SubnetworkID: subnetworks.SubnetworkIDCoinbase,
			Outputs: []*externalapi.DomainTransactionOutput{{Value: value, ScriptPublicKey: script}}}
	}
	id := func(tx *externalapi.DomainTransaction) *externalapi.DomainTransactionID {
		return consensushashing.TransactionID(tx)
	}
	out := func(tx *externalapi.DomainTransaction, index uint32) externalapi.DomainOutpoint {
		return externalapi.DomainOutpoint{TransactionID: *id(tx), Index: index}
	}
	blockHash := func(marker byte) *externalapi.DomainHash {
		return externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{marker})
	}

	coinP := *outpoint(1, 0) // in the selected parent's past and virtual; spent by tx1, then by tx2
	coinQ := *outpoint(2, 0) // virtual holds it, the selected parent's past does not
	coinR := *outpoint(3, 0) // in the past; tx5 spends it and fails a rule
	virtual := map[externalapi.DomainOutpoint]externalapi.UTXOEntry{
		coinP: utxo.NewUTXOEntry(100, script, false, 5),
		coinQ: utxo.NewUTXOEntry(50, script, false, 9),
		coinR: utxo.NewUTXOEntry(70, script, true, 11),
	}
	selectedParentPast, err := utxo.NewUTXODiffFromCollections(utxo.NewUTXOCollection(nil),
		utxo.NewUTXOCollection(map[externalapi.DomainOutpoint]externalapi.UTXOEntry{coinQ: virtual[coinQ]}))
	if err != nil {
		t.Fatalf("diff: %v", err)
	}

	tx1 := spend(40, coinP)
	tx2 := spend(41, coinP)
	tx3 := spend(20, coinQ)
	tx4 := spend(10, out(tx3, 0))
	tx5 := spend(30, coinR)
	tx6 := spend(15, out(tx1, 0))
	immature := errors.Wrap(ruleerrors.ErrImmatureSpend, "tried to spend coinbase output too early")

	sp, x, y, z := blockHash(1), blockHash(2), blockHash(3), blockHash(4)
	block := func(hash *externalapi.DomainHash, transactions []*externalapi.DomainTransaction, accepted ...bool) *externalapi.BlockAcceptanceData {
		data := &externalapi.BlockAcceptanceData{BlockHash: hash}
		for i, transaction := range transactions {
			data.TransactionAcceptanceData = append(data.TransactionAcceptanceData,
				&externalapi.TransactionAcceptanceData{Transaction: transaction, IsAccepted: accepted[i]})
		}
		return data
	}
	acceptanceData := externalapi.AcceptanceData{
		block(sp, []*externalapi.DomainTransaction{coinbase(1), tx1}, true, true),
		block(x, []*externalapi.DomainTransaction{coinbase(2), tx1.Clone()}, false, false),
		block(y, []*externalapi.DomainTransaction{coinbase(3), tx2}, false, false),
		block(z, []*externalapi.DomainTransaction{coinbase(4), tx3, tx4, tx5, tx6}, false, false, false, false, false),
	}

	csm := &consensusStateManager{
		consensusStateStore:  virtualCoins{coins: virtual},
		transactionValidator: rejectingTransactionValidator{reject: map[externalapi.DomainTransactionID]error{*id(tx5): immature}},
	}
	var report strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&report, "\n  "+format, args...) }
	csm.reportUnacceptedTransactions(model.NewStagingArea(), line, blockHash(9), acceptanceData, selectedParentPast, 100)

	// The block's own past holds tx1's outputs; tx3 was never accepted, so its outputs are nowhere.
	blockPast, err := utxo.NewUTXODiffFromCollections(
		utxo.NewUTXOCollection(map[externalapi.DomainOutpoint]externalapi.UTXOEntry{
			out(tx1, 1): utxo.NewUTXOEntry(40, script, false, 100)}),
		utxo.NewUTXOCollection(nil))
	if err != nil {
		t.Fatalf("diff: %v", err)
	}
	ownTransaction := spend(5, out(tx1, 1), out(tx3, 1))
	csm.reportBlockInputsMissingFromPast(model.NewStagingArea(), line,
		&externalapi.DomainBlock{Transactions: []*externalapi.DomainTransaction{coinbase(9), ownTransaction}},
		acceptanceData, blockPast)

	got := report.String()
	tx1Record := fmt.Sprintf("tx %s (position 1 of merge-set block %s)", id(tx1), sp)
	tx3Record := fmt.Sprintf("tx %s (position 1 of merge-set block %s)", id(tx3), z)
	for _, want := range []string{
		fmt.Sprintf("tx %s (position 1 of merge-set block %s), 1 inputs, 2 outputs: not accepted - an input is spent or absent", id(tx2), y),
		fmt.Sprintf("input 0 %s: spent earlier in this pass by %s", coinP, tx1Record),
		fmt.Sprintf("input 0 %s: absent from the selected parent's past, virtual holds it (amount 50, coinbase false, DAA stamp 9); no merge-set transaction creates it", coinQ),
		fmt.Sprintf("absent from the selected parent's past, and virtual does not hold it; created by %s, not accepted, earlier in the pass", tx3Record),
		fmt.Sprintf("tx %s (position 3 of merge-set block %s), 1 inputs, 2 outputs: not accepted - every input resolves, and validating it against them fails: FAIL: %s", id(tx5), z, immature),
		fmt.Sprintf("input 0 %s: in the selected parent's past: amount 70, coinbase true, DAA stamp 11", coinR),
		fmt.Sprintf("tx %s (position 4 of merge-set block %s), 1 inputs, 2 outputs: not accepted - every input resolves, and it validates against them", id(tx6), z),
		fmt.Sprintf("created earlier in this pass by %s: amount 40, coinbase false, DAA stamp 100", tx1Record),
		"9 merge-set transactions not accepted: 3 coinbases off the selected chain, 1 copies of a transaction accepted earlier in the pass, 5 listed above",
		fmt.Sprintf("input 1 %s: absent from this block's past, and virtual does not hold it; created by %s, not accepted", out(tx3, 1), tx3Record),
		"1 inputs of this block's own transactions are absent from its past",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("expected the report to contain %q, got:%s", want, got)
		}
	}
	if strings.Contains(got, fmt.Sprintf("input 0 %s: absent from this block's past", out(tx1, 1))) {
		t.Errorf("an input the block's past holds must not be reported: %s", got)
	}
	// Reading acceptance data must leave the pass's own transactions as it found them.
	if tx2.Inputs[0].UTXOEntry != nil || tx5.Inputs[0].UTXOEntry != nil {
		t.Error("the report populated a merge-set transaction's UTXO entries")
	}
}
