package flowcontext

import (
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager"
)

type blockingRevalidation struct {
	miningmanager.MiningManager
	started chan struct{}
	finish  chan struct{}
}

type miningManagerDomain struct {
	domain.Domain
	miningManager miningmanager.MiningManager
}

func (d *miningManagerDomain) MiningManager() miningmanager.MiningManager { return d.miningManager }

func (r *blockingRevalidation) RevalidateHighPriorityTransactions() ([]*externalapi.DomainTransaction, error) {
	r.started <- struct{}{}
	<-r.finish
	return nil, nil
}

// TestOneRebroadcastRevalidationAtATime pins that a block added while the transactions to rebroadcast are being
// revalidated neither starts another revalidation nor waits for the running one.
func TestOneRebroadcastRevalidationAtATime(t *testing.T) {
	revalidation := &blockingRevalidation{started: make(chan struct{}, 10), finish: make(chan struct{})}
	f := newPropagationTestFlowContext()
	f.domain = &miningManagerDomain{miningManager: revalidation}
	f.lastRebroadcastTime = f.lastRebroadcastTime.AddDate(-1, 0, 0)

	first := make(chan error, 1)
	go func() { first <- f.broadcastTransactionsAfterBlockAdded(nil, nil) }()
	<-revalidation.started

	if err := f.broadcastTransactionsAfterBlockAdded(nil, nil); err != nil {
		t.Fatalf("broadcastTransactionsAfterBlockAdded during a revalidation: %+v", err)
	}
	close(revalidation.finish)
	if err := <-first; err != nil {
		t.Fatalf("broadcastTransactionsAfterBlockAdded: %+v", err)
	}
	// One has just finished, so none is due.
	if err := f.broadcastTransactionsAfterBlockAdded(nil, nil); err != nil {
		t.Fatalf("broadcastTransactionsAfterBlockAdded after the revalidation: %+v", err)
	}
	if len(revalidation.started) != 0 {
		t.Fatalf("%d more revalidations were started", len(revalidation.started))
	}
}
