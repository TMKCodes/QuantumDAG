package secp256k1

import (
	"crypto/hmac"
	"crypto/sha256"
)

// This file holds the hash constructions of libsecp256k1 (hash_impl.h and the BIP340 tags of
// schnorrsig/main_impl.h), built on crypto/sha256 and crypto/hmac.

// taggedHash is a BIP340 tagged hash: SHA256(SHA256(tag) || SHA256(tag) || data).
type taggedHash struct {
	prefix [64]byte
}

func newTaggedHash(tag string) *taggedHash {
	tagHash := sha256.Sum256([]byte(tag))
	t := &taggedHash{}
	copy(t.prefix[:32], tagHash[:])
	copy(t.prefix[32:], tagHash[:])
	return t
}

func (t *taggedHash) sum(a, b, c []byte) [32]byte {
	h := sha256.New()
	h.Write(t.prefix[:])
	h.Write(a)
	h.Write(b)
	h.Write(c)
	var out [32]byte
	h.Sum(out[:0])
	return out
}

// The BIP340 tags. schnorrsig/main_impl.h hardcodes the SHA256 midstates of these tags; the tests
// check that they are the same tags.
var (
	tagChallenge = newTaggedHash("BIP0340/challenge")
	tagAux       = newTaggedHash("BIP0340/aux")
	tagNonce     = newTaggedHash("BIP0340/nonce")
)

// rfc6979 is libsecp256k1's secp256k1_rfc6979_hmac_sha256: the HMAC-SHA256 DRBG of RFC 6979
// section 3.2, seeded with the whole key material at once.
type rfc6979 struct {
	k, v  [32]byte
	retry bool
}

func hmacSHA256(key []byte, parts ...[]byte) [32]byte {
	mac := hmac.New(sha256.New, key)
	for _, part := range parts {
		mac.Write(part)
	}
	var out [32]byte
	mac.Sum(out[:0])
	return out
}

func newRFC6979(seed []byte) *rfc6979 {
	r := &rfc6979{}
	for i := range r.v {
		r.v[i] = 0x01
	}
	r.k = hmacSHA256(r.k[:], r.v[:], []byte{0x00}, seed)
	r.v = hmacSHA256(r.k[:], r.v[:])
	r.k = hmacSHA256(r.k[:], r.v[:], []byte{0x01}, seed)
	r.v = hmacSHA256(r.k[:], r.v[:])
	return r
}

func (r *rfc6979) generate() [32]byte {
	if r.retry {
		r.k = hmacSHA256(r.k[:], r.v[:], []byte{0x00})
		r.v = hmacSHA256(r.k[:], r.v[:])
	}
	r.v = hmacSHA256(r.k[:], r.v[:])
	r.retry = true
	return r.v
}
