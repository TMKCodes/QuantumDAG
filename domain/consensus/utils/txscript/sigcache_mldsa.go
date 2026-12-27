package txscript

import (
	"sync"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/mldsa"
	"golang.org/x/crypto/blake2b"
)

// MLDSACache is SigCache for the ML-DSA opcodes, plus a cache of parsed public keys.
//
// A transaction's signatures are verified more than once: at mempool admission, when its block is
// validated against its own past UTXO set, and again when a chain block merges it. SigCache makes
// the repeats free for Schnorr and ECDSA; without this, every repeat of an ML-DSA check paid for
// the whole verification. Parsing a public key is most of that cost - it expands the key's matrix
// from its seed and allocates about 20 KB for ML-DSA-44 and three times that for ML-DSA-87 - so keys are cached too, which makes the first check of
// a signature cheaper whenever its key has been seen before.
//
// Neither cache can change a verdict. A signature entry is keyed by a hash committing to the exact
// signature hash, level, public key and signature that verified, and only verified triples are recorded,
// so a hit is a fact this node already established. A parsed key is keyed by a hash of its full
// encoding, and is only stored once a signature under it has verified, so keys that never sign
// anything valid cannot push out the ones that do. Eviction is random, as in SigCache.
type MLDSACache struct {
	lock          sync.RWMutex
	validSigs     map[[blake2b.Size256]byte]struct{}
	maxValidSigs  uint
	publicKeys    map[[blake2b.Size256]byte]mldsa.PublicKey
	maxPublicKeys uint
}

// NewMLDSACache creates an MLDSACache holding at most maxValidSigs verified signatures and
// maxPublicKeys parsed public keys. A parsed key takes 20 to 60 KB, so maxPublicKeys should stay
// small; a verified signature takes well under 100 bytes.
func NewMLDSACache(maxValidSigs, maxPublicKeys uint) *MLDSACache {
	return &MLDSACache{
		// Both maps grow on demand, as in SigCache.
		validSigs:     make(map[[blake2b.Size256]byte]struct{}),
		maxValidSigs:  maxValidSigs,
		publicKeys:    make(map[[blake2b.Size256]byte]mldsa.PublicKey),
		maxPublicKeys: maxPublicKeys,
	}
}

// verify reports whether sigBytes is a valid signature of the given level by pkBytes over sigHash, with an
// empty context string. parsed is false when pkBytes is not a valid public key encoding, which the
// opcode treats differently from a signature that does not verify.
//
// The caller has already checked that pkBytes and sigBytes have the sizes
// of level, so the three fields hashed for the signature key have fixed lengths
// and their concatenation is unambiguous.
//
// It is safe for concurrent use, and a nil cache verifies without caching.
func (c *MLDSACache) verify(level mldsa.Level, sigHash *externalapi.DomainHash, pkBytes, sigBytes []byte) (valid, parsed bool) {
	if c == nil {
		publicKey, err := mldsa.ParsePublicKey(level, pkBytes)
		if err != nil {
			return false, false
		}
		return mldsa.Verify(publicKey, sigHash.ByteSlice(), sigBytes), true
	}

	sigKey := mldsaSigCacheKey(level, sigHash, pkBytes, sigBytes)
	// The levels have different key sizes, so keys of two levels never share an encoding.
	publicKeyKey := blake2b.Sum256(pkBytes)

	c.lock.RLock()
	_, isKnownValid := c.validSigs[sigKey]
	publicKey := c.publicKeys[publicKeyKey]
	c.lock.RUnlock()
	if isKnownValid {
		return true, true
	}

	publicKeyIsCached := publicKey != nil
	if !publicKeyIsCached {
		var err error
		publicKey, err = mldsa.ParsePublicKey(level, pkBytes)
		if err != nil {
			return false, false
		}
	}

	// Verify only reads the key, so a cached key is shared between concurrent verifications.
	if !mldsa.Verify(publicKey, sigHash.ByteSlice(), sigBytes) {
		return false, true
	}

	c.lock.Lock()
	defer c.lock.Unlock()
	addWithRandomEviction(c.validSigs, c.maxValidSigs, sigKey, struct{}{})
	if !publicKeyIsCached {
		addWithRandomEviction(c.publicKeys, c.maxPublicKeys, publicKeyKey, publicKey)
	}
	return true, true
}

// mldsaSigCacheKey commits to everything a verification depends on: the level, the message (the
// signature hash), the public key and the signature. The context string is always empty.
func mldsaSigCacheKey(level mldsa.Level, sigHash *externalapi.DomainHash, pkBytes, sigBytes []byte) [blake2b.Size256]byte {
	hasher, err := blake2b.New256(nil)
	if err != nil {
		// Only a key longer than 64 bytes fails, and this hasher has no key.
		panic(err)
	}
	hasher.Write([]byte{byte(level)})
	hasher.Write(sigHash.ByteSlice())
	hasher.Write(pkBytes)
	hasher.Write(sigBytes)
	var key [blake2b.Size256]byte
	hasher.Sum(key[:0])
	return key
}

// addWithRandomEviction adds key to entries, first evicting an arbitrary entry when entries is
// full - the same policy SigCache uses, relying on Go's randomized map iteration. The caller holds
// the write lock.
func addWithRandomEviction[V any](entries map[[blake2b.Size256]byte]V, maxEntries uint,
	key [blake2b.Size256]byte, value V,
) {
	if maxEntries == 0 {
		return
	}
	if _, exists := entries[key]; !exists && uint(len(entries)) >= maxEntries {
		for evicted := range entries {
			delete(entries, evicted)
			break
		}
	}
	entries[key] = value
}
