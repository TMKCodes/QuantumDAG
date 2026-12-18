package hashes

import (
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"lukechampine.com/blake3"
)

// A blake3 hasher is about 18 KiB on amd64: a 64-entry subtree stack and a buffer of MaxSIMD (16)
// 1 KiB chunks. Transactions are hashed again on every validation pass (mempool admission, block
// validation, virtual's merge set, template building), each signature hash makes up to six hashers,
// and every header hash and proof-of-work evaluation makes one to three more, so allocating a fresh
// one per hash made hashers the largest source of allocation under load. A pool hands them out again.
//
// Reset clears a blake3 hasher completely: rootNode reads only buf[:buflen], zero-padded, and only
// the stack heights whose counter bit is set, so a reused hasher hashes exactly like a new one. The
// key, flags and size are never changed after construction, and each pool only ever holds hashers
// that its domain's constructor made, so a hasher cannot change domain.

// blake3HasherPool lends out blake3 hashers for one hashing domain.
type blake3HasherPool struct {
	pool sync.Pool
}

func newBlake3HasherPool(newWriter func() HashWriter) *blake3HasherPool {
	return &blake3HasherPool{pool: sync.Pool{New: func() any {
		return newWriter().Hash.(*blake3.Hasher)
	}}}
}

// hash runs write against a pooled writer and returns the finalized hash. The writer goes back to the
// pool afterwards, so write must not keep it.
func (p *blake3HasherPool) hash(write func(HashWriter)) *externalapi.DomainHash {
	hasher := p.pool.Get().(*blake3.Hasher)
	hasher.Reset()
	writer := HashWriter{hasher}
	write(writer)
	hash := writer.Finalize()
	p.pool.Put(hasher)
	return hash
}

var (
	transactionHashHasherPool        = newBlake3HasherPool(NewTransactionHashWriter)
	transactionIDHasherPool          = newBlake3HasherPool(NewTransactionIDWriter)
	transactionSigningHashHasherPool = newBlake3HasherPool(NewTransactionSigningHashWriter)
	merkleBranchHasherPool           = newBlake3HasherPool(NewMerkleBranchHashWriter)
	blockHashHasherPool              = newBlake3HasherPool(NewBlockHashWriter)
	coinbaseEntropyHasherPool        = newBlake3HasherPool(NewCoinbaseEntropyHashWriter)
	unkeyedBlake3HasherPool          = newBlake3HasherPool(Blake3HashWriter)
)

// WithTransactionHashWriter runs write against a pooled transaction hash writer and returns the hash,
// exactly as NewTransactionHashWriter, write and Finalize would. write must not keep the writer.
func WithTransactionHashWriter(write func(HashWriter)) *externalapi.DomainHash {
	return transactionHashHasherPool.hash(write)
}

// WithTransactionIDWriter runs write against a pooled transaction ID writer and returns the hash,
// exactly as NewTransactionIDWriter, write and Finalize would. write must not keep the writer.
func WithTransactionIDWriter(write func(HashWriter)) *externalapi.DomainHash {
	return transactionIDHasherPool.hash(write)
}

// WithTransactionSigningHashWriter runs write against a pooled transaction signing hash writer and
// returns the hash, exactly as NewTransactionSigningHashWriter, write and Finalize would. write must
// not keep the writer.
func WithTransactionSigningHashWriter(write func(HashWriter)) *externalapi.DomainHash {
	return transactionSigningHashHasherPool.hash(write)
}

// WithMerkleBranchHashWriter runs write against a pooled merkle branch writer and returns the hash,
// exactly as NewMerkleBranchHashWriter, write and Finalize would. write must not keep the writer.
func WithMerkleBranchHashWriter(write func(HashWriter)) *externalapi.DomainHash {
	return merkleBranchHasherPool.hash(write)
}

// WithBlockHashWriter runs write against a pooled block hash writer and returns the hash, exactly as
// NewBlockHashWriter, write and Finalize would. write must not keep the writer.
func WithBlockHashWriter(write func(HashWriter)) *externalapi.DomainHash {
	return blockHashHasherPool.hash(write)
}

// WithCoinbaseEntropyHashWriter runs write against a pooled coinbase entropy writer and returns the
// hash, exactly as NewCoinbaseEntropyHashWriter, write and Finalize would. write must not keep the
// writer.
func WithCoinbaseEntropyHashWriter(write func(HashWriter)) *externalapi.DomainHash {
	return coinbaseEntropyHasherPool.hash(write)
}

// WithBlake3HashWriter runs write against a pooled unkeyed blake3 writer and returns the hash,
// exactly as Blake3HashWriter, write and Finalize would. write must not keep the writer.
func WithBlake3HashWriter(write func(HashWriter)) *externalapi.DomainHash {
	return unkeyedBlake3HasherPool.hash(write)
}
