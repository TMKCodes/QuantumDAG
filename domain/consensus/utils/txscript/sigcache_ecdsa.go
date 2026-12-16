// Copyright (c) 2015-2016 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package txscript

import (
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/secp256k1"
	"github.com/QuantumDAG/QDAG/v2/infrastructure/logger"
)

// sigCacheEntryECDSA represents an entry in the SigCache. Entries within the
// SigCache are keyed according to the sigHash of the signature. In the
// scenario of a cache-hit (according to the sigHash), an additional comparison
// of the signature, and public key will be executed in order to ensure a complete
// match. In the occasion that two sigHashes collide, the newer sigHash will
// simply overwrite the existing entry.
type sigCacheEntryECDSA struct {
	sig    [secp256k1.SerializedECDSASignatureSize]byte
	pubKey [secp256k1.SerializedECDSAPublicKeySize]byte
}

// SigCacheECDSA implements an ECDSA signature verification cache with a randomized
// entry eviction policy. Only valid signatures will be added to the cache. The
// benefits of SigCache are two fold. Firstly, usage of SigCache mitigates a DoS
// attack wherein an attack causes a victim's client to hang due to worst-case
// behavior triggered while processing attacker crafted invalid transactions. A
// detailed description of the mitigated DoS attack can be found here:
// https://bitslog.wordpress.com/2013/01/23/fixed-bitcoin-vulnerability-explanation-why-the-signature-cache-is-a-dos-protection/.
// Secondly, usage of the SigCache introduces a signature verification
// optimization which speeds up the validation of transactions within a block,
// if they've already been seen and verified within the mempool.
type SigCacheECDSA struct {
	lock       *sync.RWMutex
	validSigs  map[secp256k1.Hash]sigCacheEntryECDSA
	maxEntries uint
}

// NewSigCacheECDSA creates and initializes a new instance of SigCache. Its sole
// parameter 'maxEntries' represents the maximum number of entries allowed to
// exist in the SigCache at any particular moment. Random entries are evicted
// to make room for new entries that would cause the number of entries in the
// cache to exceed the max.
func NewSigCacheECDSA(maxEntries uint) *SigCacheECDSA {
	return &SigCacheECDSA{
		lock:       &sync.RWMutex{},
		validSigs:  make(map[secp256k1.Hash]sigCacheEntryECDSA, maxEntries),
		maxEntries: maxEntries,
	}
}

// ExistsRaw reports whether the serialized signature sig over sigHash, under the serialized public
// key pubKey, was added to the cache. It compares bytes, so a caller can ask before parsing either:
// an entry is only ever added for bytes that parsed and verified, so a hit means these exact bytes
// would parse and verify again, and a miss is answered by parsing and verifying as before. Parsing a
// public key costs a square root mod p, and on the cache-hit path - every validation of a transaction after
// the first - it was the largest cost left.
//
// NOTE: This function is safe for concurrent access. Readers won't be blocked
// unless there exists a writer, adding an entry to the cache.
func (s *SigCacheECDSA) ExistsRaw(sigHash secp256k1.Hash, sig []byte, pubKey []byte) bool {
	if len(sig) != secp256k1.SerializedECDSASignatureSize || len(pubKey) != secp256k1.SerializedECDSAPublicKeySize {
		return false
	}
	s.lock.RLock()
	_lockTiming1 := logger.LogAndMeasureExecutionTime(log, "sigcache_ecdsa.ExistsRaw.s.lock.RLock")
	entry, ok := s.validSigs[sigHash]
	s.lock.RUnlock()
	_lockTiming1()

	return ok && string(entry.sig[:]) == string(sig) && string(entry.pubKey[:]) == string(pubKey)
}

// AddRaw adds an entry for the serialized signature sig over sigHash under the serialized public key
// pubKey, which the caller has parsed and verified. In the event that the cache is 'full', an existing
// entry is randomly chosen to be evicted in order to make space for the new entry. Entries hold no
// pointers, so the garbage collector does not scan them.
//
// NOTE: This function is safe for concurrent access. Writers will block
// simultaneous readers until function execution has concluded.
func (s *SigCacheECDSA) AddRaw(sigHash secp256k1.Hash, sig []byte, pubKey []byte) {
	if s.maxEntries == 0 || len(sig) != secp256k1.SerializedECDSASignatureSize || len(pubKey) != secp256k1.SerializedECDSAPublicKeySize {
		return
	}
	var entry sigCacheEntryECDSA
	copy(entry.sig[:], sig)
	copy(entry.pubKey[:], pubKey)

	s.lock.Lock()
	_lockTiming2 := logger.LogAndMeasureExecutionTime(log, "sigcache_ecdsa.AddRaw.s.lock.Lock")
	defer _lockTiming2()
	defer s.lock.Unlock()
	if _, exists := s.validSigs[sigHash]; !exists && uint(len(s.validSigs)) >= s.maxEntries {
		// Remove a random entry from the map. Relying on the random
		// starting point of Go's map iteration. It's worth noting that
		// the random iteration starting point is not 100% guaranteed
		// by the spec, however most Go compilers support it.
		// Ultimately, the iteration order isn't important here because
		// in order to manipulate which items are evicted, an adversary
		// would need to be able to execute preimage attacks on the
		// hashing function in order to start eviction at a specific
		// entry.
		for sigEntry := range s.validSigs {
			delete(s.validSigs, sigEntry)
			break
		}
	}
	s.validSigs[sigHash] = entry
}

// Exists is ExistsRaw for a parsed signature and public key.
func (s *SigCacheECDSA) Exists(sigHash secp256k1.Hash, sig *secp256k1.ECDSASignature, pubKey *secp256k1.ECDSAPublicKey) bool {
	serializedPubKey, err := pubKey.Serialize()
	if err != nil {
		return false
	}
	return s.ExistsRaw(sigHash, sig.Serialize()[:], serializedPubKey[:])
}

// Add is AddRaw for a parsed signature and public key.
func (s *SigCacheECDSA) Add(sigHash secp256k1.Hash, sig *secp256k1.ECDSASignature, pubKey *secp256k1.ECDSAPublicKey) {
	serializedPubKey, err := pubKey.Serialize()
	if err != nil {
		return
	}
	s.AddRaw(sigHash, sig.Serialize()[:], serializedPubKey[:])
}
