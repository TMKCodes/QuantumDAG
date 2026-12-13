package utxo

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/multiset"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
)

func coinbaseTransaction(value uint64) *externalapi.DomainTransaction {
	return &externalapi.DomainTransaction{
		SubnetworkID: subnetworks.SubnetworkIDCoinbase,
		Outputs: []*externalapi.DomainTransactionOutput{{
			Value:           value,
			ScriptPublicKey: &externalapi.ScriptPublicKey{Script: []byte{0x51}, Version: 0},
		}},
	}
}

func acceptanceOf(transactions ...*externalapi.DomainTransaction) externalapi.AcceptanceData {
	data := make([]*externalapi.TransactionAcceptanceData, 0, len(transactions))
	for _, transaction := range transactions {
		data = append(data, &externalapi.TransactionAcceptanceData{Transaction: transaction, IsAccepted: true})
	}
	return externalapi.AcceptanceData{{
		BlockHash:                 externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{7}),
		TransactionAcceptanceData: data,
	}}
}

// TestMultisetIsAPlainReplay pins that ApplyAcceptanceDataToMultiset is a plain replay, as kaspad's
// calculateMultiset is: every spent input is removed and every created output is added, stamped with the
// merging block's DAA score, and nothing is looked up first. A multiset that already holds an output gets
// it a second time - the replay does not ask, so its result cannot depend on anything but the starting
// multiset and the acceptance data. An accepted output is never already held in QDAG: only the selected
// parent's coinbase is accepted, and coinbases carry the blue score and entropy.
func TestMultisetIsAPlainReplay(t *testing.T) {
	const daaScore = 500
	coinbase := coinbaseTransaction(100)
	outpoint := &externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(coinbase), Index: 0}
	entry := NewUTXOEntry(100, coinbase.Outputs[0].ScriptPublicKey, true, daaScore)

	start := multiset.New()
	start.Add(mustSerialize(t, entry, outpoint))

	got := start.Clone()
	if err := ApplyAcceptanceDataToMultiset(got, acceptanceOf(coinbase), daaScore); err != nil {
		t.Fatalf("ApplyAcceptanceDataToMultiset: %+v", err)
	}
	want := start.Clone()
	want.Add(mustSerialize(t, entry, outpoint))
	if !got.Hash().Equal(want.Hash()) {
		t.Errorf("an output the starting multiset already holds must be added again: got %s, want %s",
			got.Hash(), want.Hash())
	}

	twice := multiset.New()
	if err := ApplyAcceptanceDataToMultiset(twice, acceptanceOf(coinbase, coinbase), daaScore); err != nil {
		t.Fatalf("ApplyAcceptanceDataToMultiset: %+v", err)
	}
	wantTwice := multiset.New()
	wantTwice.Add(mustSerialize(t, entry, outpoint))
	wantTwice.Add(mustSerialize(t, entry, outpoint))
	if !twice.Hash().Equal(wantTwice.Hash()) {
		t.Errorf("an output created twice in one acceptance data must be added twice: got %s, want %s",
			twice.Hash(), wantTwice.Hash())
	}
}

// A coin created and spent inside the same acceptance data is absent from the diff for a completely
// different reason - it nets to nothing - and must still be added and removed, or the multiset loses
// a removal it owes.
func TestMultisetStillAppliesACoinCreatedAndSpentInTheSameBlock(t *testing.T) {
	const daaScore = 500
	creator := coinbaseTransaction(100)
	created := &externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(creator), Index: 0}
	spender := &externalapi.DomainTransaction{
		SubnetworkID: subnetworks.SubnetworkIDNative,
		Inputs: []*externalapi.DomainTransactionInput{{
			PreviousOutpoint: *created,
			UTXOEntry:        NewUTXOEntry(100, creator.Outputs[0].ScriptPublicKey, true, daaScore),
		}},
	}

	netted := multiset.New()
	if err := ApplyAcceptanceDataToMultiset(netted, acceptanceOf(creator, spender), daaScore); err != nil {
		t.Fatalf("ApplyAcceptanceDataToMultiset: %+v", err)
	}
	if !netted.Hash().Equal(multiset.New().Hash()) {
		t.Error("a coin created and spent in the same acceptance data must net to nothing")
	}
}

func mustSerialize(t *testing.T, entry externalapi.UTXOEntry, outpoint *externalapi.DomainOutpoint) []byte {
	t.Helper()
	b, err := SerializeUTXO(entry, outpoint)
	if err != nil {
		t.Fatalf("SerializeUTXO: %+v", err)
	}
	return b
}
