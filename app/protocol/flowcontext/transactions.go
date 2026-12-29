package flowcontext

import (
	"time"

	"github.com/QuantumDAG/QDAG/v2/app/appmessage"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
)

// TransactionIDPropagationInterval is the interval between transaction IDs propagations
const TransactionIDPropagationInterval = 100 * time.Millisecond

// AddTransaction adds transaction to the mempool and propagates it.
func (f *FlowContext) AddTransaction(tx *externalapi.DomainTransaction, allowOrphan bool) error {
	return f.AddTransactionWithPriority(tx, allowOrphan, true)
}

// AddTransactionWithPriority adds transaction to the mempool and propagates it.
func (f *FlowContext) AddTransactionWithPriority(tx *externalapi.DomainTransaction, allowOrphan bool, isHighPriority bool) error {
	// AddTransaction* is the local submission path (RPC); relayed transactions go straight to
	// MiningManager().ValidateAndInsertTransaction from the relay flow with isLocalSubmission=false.
	acceptedTransactions, err := f.Domain().MiningManager().ValidateAndInsertTransaction(tx, isHighPriority, allowOrphan, true)
	if err != nil {
		return err
	}

	acceptedTransactionIDs := consensushashing.TransactionIDs(acceptedTransactions)
	return f.EnqueueTransactionIDsForPropagation(acceptedTransactionIDs)
}

// AddTransactionReplacementWithPriority adds transaction to the mempool as a replacement (RBF) and propagates it.
//
// Note: replacement submission does not allow orphans.
func (f *FlowContext) AddTransactionReplacementWithPriority(tx *externalapi.DomainTransaction, isHighPriority bool) (*externalapi.DomainTransaction, error) {
	acceptedTransactions, replacedTransaction, err := f.Domain().MiningManager().ValidateAndInsertTransactionReplacement(tx, isHighPriority)
	if err != nil {
		return nil, err
	}

	acceptedTransactionIDs := consensushashing.TransactionIDs(acceptedTransactions)
	err = f.EnqueueTransactionIDsForPropagation(acceptedTransactionIDs)
	if err != nil {
		return nil, err
	}

	return replacedTransaction, nil
}

// rebroadcastInterval is the time from the end of one rebroadcast to the start of the next.
const rebroadcastInterval = 30 * time.Second

// startRebroadcastIfDue starts revalidating and rebroadcasting locally submitted transactions that are still in the
// mempool, unless that is already running or the last time is too recent. It does not wait for it.
//
// This is called for every added block. The block that started the revalidation used to wait for it, and with it the
// SubmitBlock request that brought the block. A client's requests are handled one at a time, so a miner could not
// submit its next block either: with about 250,000 transactions waiting, a testnet node added no block for 7 seconds,
// twice a minute.
func (f *FlowContext) startRebroadcastIfDue() {
	f.rebroadcastLock.Lock()
	defer f.rebroadcastLock.Unlock()

	if f.isRebroadcastStopped || f.isRebroadcasting || time.Since(f.lastRebroadcastTime) <= rebroadcastInterval {
		return
	}
	f.isRebroadcasting = true
	f.rebroadcasts.Add(1)
	spawn("FlowContext.rebroadcastTransactions", func() {
		defer f.rebroadcasts.Done()

		err := f.rebroadcastTransactions()
		if err != nil {
			log.Errorf("Rebroadcasting the locally submitted transactions failed: %+v", err)
		}

		f.rebroadcastLock.Lock()
		defer f.rebroadcastLock.Unlock()
		f.isRebroadcasting = false
		f.lastRebroadcastTime = time.Now()
	})
}

func (f *FlowContext) rebroadcastTransactions() error {
	transactions, err := f.Domain().MiningManager().RevalidateHighPriorityTransactions()
	if err != nil {
		return err
	}
	return f.EnqueueTransactionIDsForPropagation(consensushashing.TransactionIDs(transactions))
}

// stopRebroadcasts keeps new rebroadcasts from starting and waits for a running one, which reads the database.
func (f *FlowContext) stopRebroadcasts() {
	f.rebroadcastLock.Lock()
	f.isRebroadcastStopped = true
	f.rebroadcastLock.Unlock()

	f.rebroadcasts.Wait()
}

// SharedRequestedTransactions returns a *transactionrelay.SharedRequestedTransactions for sharing
// data about requested transactions between different peers.
func (f *FlowContext) SharedRequestedTransactions() *SharedRequestedTransactions {
	return f.sharedRequestedTransactions
}

// OnTransactionAddedToMempool notifies the handler function that a transaction
// has been added to the mempool
func (f *FlowContext) OnTransactionAddedToMempool() {
	if f.onTransactionAddedToMempoolHandler != nil {
		f.onTransactionAddedToMempoolHandler()
	}
}

// EnqueueTransactionIDsForPropagation add the given transactions IDs to a set of IDs to
// propagate. The IDs will be broadcast to all peers within a single transaction Inv message.
// The broadcast itself may happen only during a subsequent call to this method
func (f *FlowContext) EnqueueTransactionIDsForPropagation(transactionIDs []*externalapi.DomainTransactionID) error {
	f.transactionIDPropagationLock.Lock()
	defer f.transactionIDPropagationLock.Unlock()

	f.transactionIDsToPropagate = append(f.transactionIDsToPropagate, transactionIDs...)

	return f.maybePropagateTransactions()
}

func (f *FlowContext) maybePropagateTransactions() error {
	// Nothing sent is not a propagation, so it must not restart the interval. Every new block calls this,
	// and restarting it there would hold back the next transaction for up to a block.
	if len(f.transactionIDsToPropagate) == 0 {
		return nil
	}
	if time.Since(f.lastTransactionIDPropagationTime) < TransactionIDPropagationInterval &&
		len(f.transactionIDsToPropagate) < appmessage.MaxInvPerTxInvMsg {
		return nil
	}

	for len(f.transactionIDsToPropagate) > 0 {
		transactionIDsToBroadcast := f.transactionIDsToPropagate
		if len(transactionIDsToBroadcast) > appmessage.MaxInvPerTxInvMsg {
			transactionIDsToBroadcast = f.transactionIDsToPropagate[:appmessage.MaxInvPerTxInvMsg]
		}
		log.Debugf("Transaction propagation: broadcasting %d transactions", len(transactionIDsToBroadcast))

		inv := appmessage.NewMsgInvTransaction(transactionIDsToBroadcast)
		err := f.Broadcast(inv)
		if err != nil {
			return err
		}

		f.transactionIDsToPropagate = f.transactionIDsToPropagate[len(transactionIDsToBroadcast):]
	}

	f.lastTransactionIDPropagationTime = time.Now()

	return nil
}
