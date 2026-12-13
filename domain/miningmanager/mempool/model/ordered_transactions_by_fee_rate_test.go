package model

import (
	"errors"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// feeRateTestTransaction builds a MempoolTransaction with a distinct ID (via its payload) and a fee
// and mass populated, since Push refuses to order a transaction that lacks either.
func feeRateTestTransaction(t *testing.T, payloadByte byte, fee, mass uint64) *MempoolTransaction {
	t.Helper()
	tx := &externalapi.DomainTransaction{Payload: []byte{payloadByte}}
	tx.StoreFee(fee)
	tx.StoreMass(mass)
	return NewMempoolTransaction(tx, IDToTransactionMap{}, false, 0)
}

func everyTransaction(*MempoolTransaction) bool { return true }

// TestLowestFeeRateOrder pins that LowestFeeRate walks the set lowest fee rate first, ties broken by
// ascending transaction ID, skips what include rejects, and stops at count.
func TestLowestFeeRateOrder(t *testing.T) {
	var tobf TransactionsOrderedByFeeRate
	if got := tobf.LowestFeeRate(5, everyTransaction); len(got) != 0 {
		t.Fatalf("LowestFeeRate on an empty set returned %d transactions", len(got))
	}

	high := feeRateTestTransaction(t, 1, 300, 10)
	low := feeRateTestTransaction(t, 2, 100, 10)
	tieA := feeRateTestTransaction(t, 3, 200, 10)
	tieB := feeRateTestTransaction(t, 4, 400, 20) // same rate as tieA
	for _, transaction := range []*MempoolTransaction{high, low, tieA, tieB} {
		if err := tobf.Push(transaction); err != nil {
			t.Fatalf("Push: %+v", err)
		}
	}
	firstTie, secondTie := tieA, tieB
	if tieB.TransactionID().Less(tieA.TransactionID()) {
		firstTie, secondTie = tieB, tieA
	}

	assertOrder := func(name string, got []*MempoolTransaction, want ...*MempoolTransaction) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: got %d transactions, want %d", name, len(got), len(want))
		}
		for i := range want {
			if got[i] != want[i] {
				t.Fatalf("%s: position %d holds %s, want %s", name, i, got[i].TransactionID(), want[i].TransactionID())
			}
		}
	}
	assertOrder("all", tobf.LowestFeeRate(10, everyTransaction), low, firstTie, secondTie, high)
	assertOrder("first two", tobf.LowestFeeRate(2, everyTransaction), low, firstTie)
	assertOrder("without the lowest", tobf.LowestFeeRate(10, func(transaction *MempoolTransaction) bool {
		return transaction != low
	}), firstTie, secondTie, high)
	if tobf.Len() != 4 {
		t.Fatalf("Len is %d, want 4", tobf.Len())
	}
}

// TestRemove pins that Remove takes a transaction out, reports one that is not there, and finds a
// transaction whose fee field changed after it was pushed - the sorted slice this replaced recomputed
// the rate to locate it, and missed it.
func TestRemove(t *testing.T) {
	var tobf TransactionsOrderedByFeeRate
	a := feeRateTestTransaction(t, 1, 100, 10)
	b := feeRateTestTransaction(t, 2, 200, 10)
	if err := tobf.Remove(a); !errors.Is(err, ErrTransactionNotFound) {
		t.Fatalf("Remove from an empty set returned %v, want ErrTransactionNotFound", err)
	}
	for _, transaction := range []*MempoolTransaction{a, b} {
		if err := tobf.Push(transaction); err != nil {
			t.Fatalf("Push: %+v", err)
		}
	}

	a.Transaction().StoreFee(5000)
	if err := tobf.Remove(a); err != nil {
		t.Fatalf("Remove after the fee changed: %+v", err)
	}
	if err := tobf.Remove(a); !errors.Is(err, ErrTransactionNotFound) {
		t.Fatalf("second Remove returned %v, want ErrTransactionNotFound", err)
	}
	if got := tobf.LowestFeeRate(10, everyTransaction); len(got) != 1 || got[0] != b {
		t.Fatalf("after removing one of two, LowestFeeRate returned %d transactions", len(got))
	}
}

// TestPushRefusesUnpopulatedFeeOrMass pins that Push refuses a transaction it cannot order.
func TestPushRefusesUnpopulatedFeeOrMass(t *testing.T) {
	var tobf TransactionsOrderedByFeeRate
	if err := tobf.Push(feeRateTestTransaction(t, 1, 0, 10)); err == nil {
		t.Fatal("Push accepted a transaction without a fee")
	}
	if err := tobf.Push(feeRateTestTransaction(t, 2, 100, 0)); err == nil {
		t.Fatal("Push accepted a transaction without a mass")
	}
	if tobf.Len() != 0 {
		t.Fatalf("Len is %d after refused pushes, want 0", tobf.Len())
	}
}
