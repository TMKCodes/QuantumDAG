package mempool

import (
	"fmt"
	"strconv"
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/constants"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/utxo"
	"github.com/QuantumDAG/QDAG/v2/domain/miningmanager/mempool/model"
)

type mempoolUTXOSet struct {
	rwMutex                       sync.RWMutex
	mempool                       *mempool
	poolUnspentOutputs            model.OutpointToUTXOEntryMap
	transactionByPreviousOutpoint model.OutpointToTransactionMap
}

func checkedOutpointIndex(index int) uint32 {
	if index < 0 {
		panic(fmt.Sprintf("outpoint index %d cannot be negative", index))
	}
	parsedValue, err := strconv.ParseUint(strconv.Itoa(index), 10, 32)
	if err != nil {
		panic(err)
	}
	return uint32(parsedValue)
}

func newMempoolUTXOSet(mp *mempool) *mempoolUTXOSet {
	return &mempoolUTXOSet{
		mempool:                       mp,
		poolUnspentOutputs:            model.OutpointToUTXOEntryMap{},
		transactionByPreviousOutpoint: model.OutpointToTransactionMap{},
	}
}

func (mpus *mempoolUTXOSet) addTransaction(transaction *model.MempoolTransaction) {
	mpus.rwMutex.Lock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "mempool_utxo_set.addTransaction.mpus.rwMutex.Lock")
	defer _lockTiming1()
	defer mpus.rwMutex.Unlock()

	outpoint := &externalapi.DomainOutpoint{TransactionID: *transaction.TransactionID()}

	for i, input := range transaction.Transaction().Inputs {
		outpoint.Index = checkedOutpointIndex(i)

		// Delete the output this input spends, in case it was created by mempool.
		// If the outpoint doesn't exist in mpus.poolUnspentOutputs - this means
		// it was created in the DAG (a.k.a. in consensus).
		delete(mpus.poolUnspentOutputs, *outpoint)

		mpus.transactionByPreviousOutpoint[input.PreviousOutpoint] = transaction
	}

	for i, output := range transaction.Transaction().Outputs {
		outpoint := externalapi.DomainOutpoint{TransactionID: *transaction.TransactionID(), Index: checkedOutpointIndex(i)}

		mpus.poolUnspentOutputs[outpoint] = utxo.NewUTXOEntry(output.Value, output.ScriptPublicKey, false, constants.UnacceptedDAAScore)
	}
}

func (mpus *mempoolUTXOSet) removeTransaction(transaction *model.MempoolTransaction) {
	inputs := transaction.Transaction().Inputs
	restoreUTXO := make([]bool, len(inputs))

	for i, input := range inputs {
		// If the transaction creating the output spent by this input is in the mempool - restore its UTXO.
		// Done outside mpus.rwMutex so we never call into transactionsPool while holding mpus.rwMutex.
		_, restoreUTXO[i] = mpus.mempool.transactionsPool.getTransaction(&input.PreviousOutpoint.TransactionID, false)
	}

	mpus.rwMutex.Lock()
	_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "mempool_utxo_set.removeTransaction.mpus.rwMutex.Lock")
	defer _lockTiming2()
	defer mpus.rwMutex.Unlock()
	for i, input := range inputs {
		if restoreUTXO[i] {
			mpus.poolUnspentOutputs[input.PreviousOutpoint] = input.UTXOEntry
		}
		delete(mpus.transactionByPreviousOutpoint, input.PreviousOutpoint)
	}

	outpoint := externalapi.DomainOutpoint{TransactionID: *transaction.TransactionID()}
	for i := range transaction.Transaction().Outputs {
		outpoint.Index = checkedOutpointIndex(i)

		delete(mpus.poolUnspentOutputs, outpoint)
	}
}

func (mpus *mempoolUTXOSet) checkDoubleSpends(transaction *externalapi.DomainTransaction) error {
	mpus.rwMutex.RLock()
	_lockTiming3 := logger.LogAndMeasureExecutionTime(log, "mempool_utxo_set.checkDoubleSpends.mpus.rwMutex.RLock")
	defer _lockTiming3()
	defer mpus.rwMutex.RUnlock()

	outpoint := externalapi.DomainOutpoint{TransactionID: *consensushashing.TransactionID(transaction)}

	for i, input := range transaction.Inputs {
		outpoint.Index = checkedOutpointIndex(i)

		if existingTransaction, exists := mpus.transactionByPreviousOutpoint[input.PreviousOutpoint]; exists {
			str := fmt.Sprintf("output %s already spent by transaction %s in the memory pool",
				input.PreviousOutpoint, existingTransaction.TransactionID())
			return transactionRuleError(RejectDuplicate, str)
		}
	}

	return nil
}
