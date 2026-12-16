// Copyright (c) 2015-2016 The btcsuite developers
// Use of this source code is governed by an ISC
// license that can be found in the LICENSE file.

package txscript

import (
	"crypto/rand"
	"encoding/binary"
	"sync"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/secp256k1"
)

func sigCacheEntryCount(sigCache *SigCache) int {
	count := 0
	for i := range sigCache.shards {
		shard := &sigCache.shards[i]
		shard.lock.RLock()
		count += len(shard.validSigs)
		shard.lock.RUnlock()
	}
	return count
}

func sigCacheHash(id uint64) secp256k1.Hash {
	var hash secp256k1.Hash
	binary.LittleEndian.PutUint64(hash[:8], id)
	return hash
}

// genRandomSig returns a random message, a signature of the message under the
// public key and the public key. This function is used to generate randomized
// test data.
func genRandomSig() (*secp256k1.Hash, *secp256k1.SchnorrSignature, *secp256k1.SchnorrPublicKey, error) {
	privKey, err := secp256k1.GenerateSchnorrKeyPair()
	if err != nil {
		return nil, nil, nil, err
	}

	msgHash := &secp256k1.Hash{}
	if _, err := rand.Read(msgHash[:]); err != nil {
		return nil, nil, nil, err
	}

	sig, err := privKey.SchnorrSign(msgHash)
	if err != nil {
		return nil, nil, nil, err
	}

	pubkey, err := privKey.SchnorrPublicKey()
	if err != nil {
		return nil, nil, nil, err
	}

	return msgHash, sig, pubkey, nil
}

// TestSigCacheAddExists tests the ability to add, and later check the
// existence of a signature triplet in the signature cache.
func TestSigCacheAddExists(t *testing.T) {
	sigCache := NewSigCache(200)

	// Generate a random sigCache entry triplet.
	msg1, sig1, key1, err := genRandomSig()
	if err != nil {
		t.Fatalf("unable to generate random signature test data")
	}

	// Add the triplet to the signature cache.
	sigCache.Add(*msg1, sig1, key1)

	// The previously added triplet should now be found within the sigcache.
	sig1Copy := secp256k1.DeserializeSchnorrSignature(sig1.Serialize())
	key1Serialized, _ := key1.Serialize()
	key1Copy, _ := secp256k1.DeserializeSchnorrPubKey(key1Serialized[:])
	if !sigCache.Exists(*msg1, sig1Copy, key1Copy) {
		t.Errorf("previously added item not found in signature cache")
	}
}

// TestSigCacheAddEvictEntry tests the eviction case where a new signature
// triplet is added to a full signature cache which should trigger randomized
// eviction, followed by adding the new element to the cache.
func TestSigCacheAddEvictEntry(t *testing.T) {
	// Create a sigcache that can hold up to 100 entries.
	sigCacheSize := uint(100)
	sigCache := NewSigCache(sigCacheSize)

	// Fill the sigcache up with some random sig triplets.
	for range sigCacheSize {
		msg, sig, key, err := genRandomSig()
		if err != nil {
			t.Fatalf("unable to generate random signature test data")
		}

		sigCache.Add(*msg, sig, key)

		sigCopy := secp256k1.DeserializeSchnorrSignature(sig.Serialize())
		keySerialized, _ := key.Serialize()
		keyCopy, _ := secp256k1.DeserializeSchnorrPubKey(keySerialized[:])
		if !sigCache.Exists(*msg, sigCopy, keyCopy) {
			t.Errorf("previously added item not found in signature" +
				"cache")
		}
	}

	// The sigcache should now have sigCacheSize entries within it.
	if uint(sigCacheEntryCount(sigCache)) != sigCacheSize {
		t.Fatalf("sigcache should now have %v entries, instead it has %v",
			sigCacheSize, sigCacheEntryCount(sigCache))
	}

	// Add a new entry, this should cause eviction of a randomly chosen
	// previous entry.
	msgNew, sigNew, keyNew, err := genRandomSig()
	if err != nil {
		t.Fatalf("unable to generate random signature test data")
	}
	sigCache.Add(*msgNew, sigNew, keyNew)

	// The sigcache should still have sigCache entries.
	if uint(sigCacheEntryCount(sigCache)) != sigCacheSize {
		t.Fatalf("sigcache should now have %v entries, instead it has %v",
			sigCacheSize, sigCacheEntryCount(sigCache))
	}

	// The entry added above should be found within the sigcache.
	sigNewCopy := secp256k1.DeserializeSchnorrSignature(sigNew.Serialize())
	keyNewSerialized, _ := keyNew.Serialize()
	keyNewCopy, _ := secp256k1.DeserializeSchnorrPubKey(keyNewSerialized[:])
	if !sigCache.Exists(*msgNew, sigNewCopy, keyNewCopy) {
		t.Fatalf("previously added item not found in signature cache")
	}
}

// TestSigCacheAddMaxEntriesZeroOrNegative tests that if a sigCache is created
// with a max size <= 0, then no entries are added to the sigcache at all.
func TestSigCacheAddMaxEntriesZeroOrNegative(t *testing.T) {
	// Create a sigcache that can hold up to 0 entries.
	sigCache := NewSigCache(0)

	// Generate a random sigCache entry triplet.
	msg1, sig1, key1, err := genRandomSig()
	if err != nil {
		t.Fatalf("unable to generate random signature test data")
	}

	// Add the triplet to the signature cache.
	sigCache.Add(*msg1, sig1, key1)

	// The generated triplet should not be found.
	sig1Copy := secp256k1.DeserializeSchnorrSignature(sig1.Serialize())
	key1Serialized, _ := key1.Serialize()
	key1Copy, _ := secp256k1.DeserializeSchnorrPubKey(key1Serialized[:])
	if sigCache.Exists(*msg1, sig1Copy, key1Copy) {
		t.Errorf("previously added signature found in sigcache, but" +
			"shouldn't have been")
	}

	// There shouldn't be any entries in the sigCache.
	if sigCacheEntryCount(sigCache) != 0 {
		t.Errorf("%v items found in sigcache, no items should have"+
			"been added", sigCacheEntryCount(sigCache))
	}
}

func TestSigCacheShardsPreserveConfiguredCapacity(t *testing.T) {
	const maxEntries = uint(4096)
	sigCache := NewSigCache(maxEntries)
	if len(sigCache.shards) < 2 {
		t.Fatal("expected a large cache to use multiple shards")
	}

	var totalCapacity uint
	for i := range sigCache.shards {
		totalCapacity += sigCache.shards[i].maxEntries
	}
	if totalCapacity != maxEntries {
		t.Fatalf("shard capacities total %d, want %d", totalCapacity, maxEntries)
	}

	signature := make([]byte, secp256k1.SerializedSchnorrSignatureSize)
	pubKey := make([]byte, secp256k1.SerializedSchnorrPublicKeySize)
	var nextID uint64
	for i := range sigCache.shards {
		shard := &sigCache.shards[i]
		for uint(len(shard.validSigs)) < shard.maxEntries {
			hash := sigCacheHash(nextID)
			nextID++
			if sigCache.shardFor(hash) != shard {
				continue
			}
			sigCache.AddRaw(hash, signature, pubKey)
		}
	}

	if got := sigCacheEntryCount(sigCache); uint(got) != maxEntries {
		t.Fatalf("filled cache has %d entries, want %d", got, maxEntries)
	}

	for {
		hash := sigCacheHash(nextID)
		nextID++
		if sigCache.shardFor(hash) != &sigCache.shards[0] {
			continue
		}
		sigCache.AddRaw(hash, signature, pubKey)
		if got := sigCacheEntryCount(sigCache); uint(got) != maxEntries {
			t.Fatalf("cache has %d entries after eviction, want %d", got, maxEntries)
		}
		if !sigCache.ExistsRaw(hash, signature, pubKey) {
			t.Fatal("new entry was not retained after eviction")
		}
		break
	}
}

func TestSigCacheConcurrentAccess(t *testing.T) {
	sigCache := NewSigCache(4096)
	signature := make([]byte, secp256k1.SerializedSchnorrSignatureSize)
	pubKey := make([]byte, secp256k1.SerializedSchnorrPublicKeySize)

	const workers = 16
	const entries = 512
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range entries {
				hash := sigCacheHash(uint64(i))
				sigCache.AddRaw(hash, signature, pubKey)
				if !sigCache.ExistsRaw(hash, signature, pubKey) {
					t.Errorf("entry %d missing after concurrent add", i)
					return
				}
			}
		}()
	}
	wg.Wait()
}
