package model

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// BlockCandidate describes a mempool transaction offered for a block template: what transaction
// selection weighs, without the transaction itself. Mempool.TransactionsForBlockTemplate returns the
// transactions selection picked.
type BlockCandidate struct {
	TransactionID externalapi.DomainTransactionID
	Fee           uint64
	Mass          uint64
	SubnetworkID  externalapi.DomainSubnetworkID
	Gas           uint64
}
