// Package secp256k1 is a pure Go replacement for github.com/kaspanet/go-secp256k1 v0.0.7, the cgo
// wrapper around libsecp256k1 that the node used before. It has the same API, so callers only
// change their import, and it lets the node and its tools build with CGO_ENABLED=0.
//
// Signature verification is consensus-critical: a node must accept and reject exactly the same
// signatures, public keys and encodings as libsecp256k1 does, or the network splits. Every
// function here follows the libsecp256k1 call the cgo package made, as the vendored C in
// go-secp256k1@v0.0.7/depend/secp256k1 implements it:
//
//   - DeserializeECDSAPubKey is secp256k1_ec_pubkey_parse on exactly 33 bytes: prefix 0x02 or
//     0x03, x < p, and x on the curve. Uncompressed and hybrid keys are 65 bytes and never get
//     past the length check.
//   - DeserializeECDSASignature is secp256k1_ecdsa_signature_parse_compact: r and s must each be
//     < n. Zero parses; verification rejects it.
//   - ECDSAVerify is secp256k1_ecdsa_verify, which rejects a high S (s > n/2), unlike plain
//     ECDSA.
//   - DeserializeSchnorrPubKey is secp256k1_xonly_pubkey_parse and SchnorrVerify is
//     secp256k1_schnorrsig_verify: BIP340 with 32-byte messages and the tags BIP0340/challenge,
//     BIP0340/aux and BIP0340/nonce.
//   - The tweak and negate methods follow secp256k1_ec_seckey_tweak_add, ec_pubkey_tweak_add,
//     xonly_pubkey_tweak_add, keypair_xonly_tweak_add and the negate calls, including which of
//     them zero the key when they fail.
//
// The arithmetic is ported line by line from that vendored C, as the MuHash code in
// domain/consensus/utils/muhash was: the 5x52 field (field_5x52_impl.h, with the portable int128
// branches), the 4x64 scalar (scalar_4x64_impl.h), safegcd inversion (modinv64_impl.h), the group
// formulas (group_impl.h), Strauss-wNAF multiplication with the GLV endomorphism and a window of
// 15 for G (ecmult_impl.h, ECMULT_WINDOW_SIZE=15 as the cgo package built it), and the blinded
// constant-time comb for signing (ecmult_gen_impl.h, ECMULT_GEN_PREC_BITS=4). Function names in
// the comments are the C ones. There is no third-party crypto dependency.
//
// Where the C library would abort the process (libsecp256k1's illegal-argument callback, reached
// only by using a key that a failed tweak zeroed, or a zero value that skipped every
// constructor), this package returns an error or false instead. No input from the network can
// reach those paths: every key it verifies with comes from a Deserialize function.
//
// cgo_compat_test.go (built with cgo) runs this package and the cgo package side by side.
package secp256k1

import (
	"encoding/hex"

	"github.com/pkg/errors"
)

// errNonInitializedKey is the error returned when using a zeroed key
var errNonInitializedKey = errors.New("the key isn't initialized, you should use the generate/deserialize functions")

// errInvalidKey is returned for a key that a failed tweak zeroed. libsecp256k1 aborts the process
// on such a key; see the package documentation.
var errInvalidKey = errors.New("the key is invalid: a previous operation on it failed and zeroed it")

const (
	// HashSize of array used to store hashes. See Hash.
	HashSize = 32

	// SerializedPrivateKeySize defines the length in bytes of SerializedPrivateKey
	SerializedPrivateKeySize = 32
)

// Hash is a type encapsulating the result of hashing some unknown sized data.
// it typically represents Sha256 / Double Sha256.
type Hash [HashSize]byte

// IsEqual returns true if target is the same as hash.
func (hash *Hash) IsEqual(target *Hash) bool {
	if hash == nil && target == nil {
		return true
	}
	if hash == nil || target == nil {
		return false
	}
	return *hash == *target
}

// SetBytes sets the bytes which represent the hash. An error is returned if
// the number of bytes passed in is not HashSize.
func (hash *Hash) SetBytes(newHash []byte) error {
	if len(newHash) != HashSize {
		return errors.Errorf("invalid hash length got %d, expected %d", len(newHash),
			HashSize)
	}
	copy(hash[:], newHash)
	return nil
}

// String returns the Hash as the hexadecimal string
func (hash *Hash) String() string {
	return hex.EncodeToString(hash[:])
}
