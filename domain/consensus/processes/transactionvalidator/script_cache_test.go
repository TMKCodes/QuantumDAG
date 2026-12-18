package transactionvalidator

import (
	"crypto/rand"
	"fmt"
	"golang.org/x/crypto/blake2b"
	"sync"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/txscript"
)

func testScriptCacheKey(txid externalapi.DomainTransactionID, inputIndex int, sigScript []byte, scriptVersion uint16, flags txscript.ScriptFlags) scriptCacheKey {
	var sigHash [blake2b.Size256]byte
	copy(sigHash[:], sigScript)
	if len(sigScript) == 0 {
		if _, err := rand.Read(sigHash[:]); err != nil {
			panic(err)
		}
	}
	var spkHash [blake2b.Size256]byte
	if _, err := rand.Read(spkHash[:]); err != nil {
		panic(err)
	}
	return scriptCacheKey{
		txid:            txid,
		inputIndex:      inputIndex,
		signatureScript: sigHash,
		scriptPubKey:    spkHash,
		scriptVersion:   scriptVersion,
		flags:           flags,
	}
}

func testTxID(b byte) externalapi.DomainTransactionID {
	var arr [externalapi.DomainHashSize]byte
	arr[0] = b
	return *externalapi.NewDomainTransactionIDFromByteArray(&arr)
}

// TestScriptCacheAddExists pins that added keys are found and missing keys are not.
func TestScriptCacheAddExists(t *testing.T) {
	cache := NewScriptCache(100)

	key1 := testScriptCacheKey(testTxID(1), 0, nil, 0, txscript.ScriptEnableMLDSA44)
	key2 := testScriptCacheKey(testTxID(1), 1, nil, 0, txscript.ScriptEnableMLDSA44)

	if cache.Exists(key1) {
		t.Fatalf("Expects key1 to be absent before add")
	}
	if cache.Exists(key2) {
		t.Fatalf("Expects key2 to be absent before add")
	}

	cache.Add(key1)

	if !cache.Exists(key1) {
		t.Fatalf("Expects key1 to be present after add")
	}
	if cache.Exists(key2) {
		t.Fatalf("Expects key2 to be absent after adding only key1")
	}
}

// TestScriptCacheKeyVariation pins that any field change misses naturally.
func TestScriptCacheKeyVariation(t *testing.T) {
	cache := NewScriptCache(100)

	base := testScriptCacheKey(testTxID(1), 0, nil, 0, txscript.ScriptEnableMLDSA44)
	cache.Add(base)

	variants := []scriptCacheKey{
		// different input index
		{txid: base.txid, inputIndex: 1, signatureScript: base.signatureScript, scriptPubKey: base.scriptPubKey, scriptVersion: base.scriptVersion, flags: base.flags},
		// different signature script
		{txid: base.txid, inputIndex: 0, signatureScript: [blake2b.Size256]byte{1}, scriptPubKey: base.scriptPubKey, scriptVersion: base.scriptVersion, flags: base.flags},
		// different scriptPubKey hash
		{txid: base.txid, inputIndex: 0, signatureScript: base.signatureScript, scriptPubKey: [blake2b.Size256]byte{1}, scriptVersion: base.scriptVersion, flags: base.flags},
		// different script version
		{txid: base.txid, inputIndex: 0, signatureScript: base.signatureScript, scriptPubKey: base.scriptPubKey, scriptVersion: 1, flags: base.flags},
		// different flags
		{txid: base.txid, inputIndex: 0, signatureScript: base.signatureScript, scriptPubKey: base.scriptPubKey, scriptVersion: base.scriptVersion, flags: txscript.ScriptNoFlags},
		// different txid
		{txid: testTxID(2), inputIndex: 0, signatureScript: base.signatureScript, scriptPubKey: base.scriptPubKey, scriptVersion: base.scriptVersion, flags: base.flags},
	}
	for i, variant := range variants {
		if cache.Exists(variant) {
			t.Fatalf("variant %d should miss but was a hit", i)
		}
	}
}

// TestScriptCacheEvictionBounded pins that adding beyond capacity never grows
// past maxEntries and does not panic (random eviction).
func TestScriptCacheEvictionBounded(t *testing.T) {
	cache := NewScriptCache(10)
	for i := 0; i < 1000; i++ {
		cache.Add(testScriptCacheKey(testTxID(byte(i%256)), i, nil, 0, txscript.ScriptEnableMLDSA44))
	}
	count := 0
	for i := range cache.shards {
		cache.shards[i].lock.RLock()
		count += len(cache.shards[i].entries)
		cache.shards[i].lock.RUnlock()
	}
	if count > 10 {
		t.Fatalf("cache grew to %d entries, want at most 10", count)
	}
}

// TestScriptCacheConcurrent pins that concurrent Add/Exists is race-free. The cache is
// sized above the insert count (8 workers x 500 keys) so no eviction occurs and every
// just-added key is observable; the bounded/eviction behaviour is covered separately by
// TestScriptCacheEvictionBounded, so this test isolates thread safety rather than eviction.
func TestScriptCacheConcurrent(t *testing.T) {
	cache := NewScriptCache(8000)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for w := 0; w < 8; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := 0; i < 500; i++ {
				key := testScriptCacheKey(testTxID(byte(worker)), i, nil, 0, txscript.ScriptEnableMLDSA44)
				cache.Add(key)
				if !cache.Exists(key) {
					mu.Lock()
					if firstErr == nil {
						firstErr = fmt.Errorf("worker %d: just-added key missing", worker)
					}
					mu.Unlock()
					return
				}
			}
		}(w)
	}
	wg.Wait()
	if firstErr != nil {
		t.Fatalf("concurrent cache test failed: %v", firstErr)
	}
}
