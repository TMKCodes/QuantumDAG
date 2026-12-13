package model

import (
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// TransactionsByScriptPublicKey lists the pending transactions that spend from one script public key
// and those that pay to it. Each transaction is listed once in each list however many of its inputs or
// outputs use the script.
type TransactionsByScriptPublicKey struct {
	Sending   []*externalapi.DomainTransaction
	Receiving []*externalapi.DomainTransaction
}
