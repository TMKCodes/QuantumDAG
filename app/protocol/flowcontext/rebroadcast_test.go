package flowcontext

import (
	"testing"
	"time"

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

func newRebroadcastTestFlowContext() (*FlowContext, *blockingRevalidation) {
	revalidation := &blockingRevalidation{started: make(chan struct{}, 10), finish: make(chan struct{})}
	f := newPropagationTestFlowContext()
	f.domain = &miningManagerDomain{miningManager: revalidation}
	f.lastRebroadcastTime = time.Now().Add(-time.Hour)
	return f, revalidation
}

// addBlock runs the rebroadcast part of adding a block, and fails if it waits for a revalidation.
func addBlock(t *testing.T, f *FlowContext) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f.broadcastTransactionsAfterBlockAdded(nil, nil) }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("broadcastTransactionsAfterBlockAdded: %+v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the block waits for the revalidation")
	}
}

// TestBlocksDoNotWaitForRebroadcast pins that neither the block that starts a revalidation of the transactions to
// rebroadcast nor one added while it runs waits for it, and that only one runs at a time.
func TestBlocksDoNotWaitForRebroadcast(t *testing.T) {
	f, revalidation := newRebroadcastTestFlowContext()

	addBlock(t, f)
	<-revalidation.started
	addBlock(t, f)

	close(revalidation.finish)
	f.rebroadcasts.Wait()
	addBlock(t, f) // One has just finished, so none is due.
	f.rebroadcasts.Wait()
	if len(revalidation.started) != 0 {
		t.Fatalf("%d more revalidations were started", len(revalidation.started))
	}
}

// TestRebroadcastRunsAgain pins that a finished rebroadcast does not keep the next one from starting.
func TestRebroadcastRunsAgain(t *testing.T) {
	f, revalidation := newRebroadcastTestFlowContext()
	close(revalidation.finish)
	for range 2 {
		addBlock(t, f)
		f.rebroadcasts.Wait()
		<-revalidation.started
		f.lastRebroadcastTime = time.Now().Add(-time.Hour)
	}
}

// TestCloseWaitsForRebroadcast pins that Close returns only once a running revalidation has, and that none starts
// afterwards: the database is closed next.
func TestCloseWaitsForRebroadcast(t *testing.T) {
	f, revalidation := newRebroadcastTestFlowContext()
	addBlock(t, f)
	<-revalidation.started

	closed := make(chan struct{})
	go func() {
		f.Close()
		close(closed)
	}()
	select {
	case <-closed:
		t.Fatal("Close did not wait for the revalidation")
	case <-time.After(100 * time.Millisecond):
	}
	close(revalidation.finish)
	<-closed

	f.lastRebroadcastTime = time.Now().Add(-time.Hour)
	addBlock(t, f)
	f.rebroadcasts.Wait()
	if len(revalidation.started) != 0 {
		t.Fatal("a revalidation was started after Close")
	}
}
