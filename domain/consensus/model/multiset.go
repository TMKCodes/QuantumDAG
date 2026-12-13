package model

import "github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"

// Multiset represents a secp256k1 multiset
type Multiset interface {
	Add(data []byte)
	Remove(data []byte)
	Hash() *externalapi.DomainHash
	Serialize() []byte
	Clone() Multiset
	// Combine adds every element of other to this multiset, as if each had been added here.
	// other must have been made by the same implementation.
	Combine(other Multiset)
}
