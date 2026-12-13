package secp256k1

import (
	"encoding/hex"
	"fmt"

	"github.com/pkg/errors"
)

// SerializedECDSAPublicKeySize defines the length in bytes of a SerializedECDSAPublicKey
const SerializedECDSAPublicKeySize = 33

// ECDSAPublicKey is a PublicKey type used to sign and verify ECDSA signatures.
// The struct itself is an opaque data type that should only be created via the supplied methods.
type ECDSAPublicKey struct {
	// pubkey is a secp256k1_pubkey: the point in storage form, all zero after a failed operation.
	pubkey geStorage
	init   bool
}

// SerializedECDSAPublicKey is a is a byte array representing the storage representation of a compressed ECDSAPublicKey
type SerializedECDSAPublicKey [SerializedECDSAPublicKeySize]byte

// IsEqual returns true if target is the same as key.
func (key *ECDSAPublicKey) IsEqual(target *ECDSAPublicKey) bool {
	if key == nil && target == nil {
		return true
	}
	if key == nil || target == nil {
		return false
	}
	serializedKey, err1 := key.Serialize()
	serializedTarget, err2 := target.Serialize()
	if err1 != nil || err2 != nil {
		// Both unusable (not initialized, or zeroed by a failed operation) counts as equal, as two
		// zeroed keys do in the cgo package.
		return err1 != nil && err2 != nil
	}
	return *serializedKey == *serializedTarget
}

// String returns the SerializedECDSAPublicKey as a hexadecimal string
func (serialized SerializedECDSAPublicKey) String() string {
	return hex.EncodeToString(serialized[:])
}

// String returns the ECDSAPublicKey as the hexadecimal string
func (key ECDSAPublicKey) String() string {
	serialized, err := key.Serialize()
	if err != nil { // This can only happen if the user calls this function skipping a constructor. i.e. `ECDSAPublicKey{}.String()`
		return "<Invalid ECDSAPublicKey>"
	}
	return serialized.String()
}

// ECDSAVerify verifies a ECDSA signature using the public key and the input hashed message.
// Notice: the [32] byte array *MUST* be a hash of a message you hashed yourself.
//
// As secp256k1_ecdsa_verify does, it rejects a signature whose s is above half the group order.
func (key *ECDSAPublicKey) ECDSAVerify(hash *Hash, signature *ECDSASignature) bool {
	return ecdsaVerify(&key.pubkey, hash[:], &signature.r, &signature.s)
}

// DeserializeECDSAPubKey deserializes a serialized ECDSA public key, verifying it's valid.
// it supports only compressed(33 bytes) public keys.
// it does not support uncompressed(65 bytes) or hybrid(65 bytes) keys.
//
// This is secp256k1_ec_pubkey_parse on 33 bytes: the first byte must be 0x02 (even y) or 0x03
// (odd y), the x coordinate must be below the field prime and must be on the curve.
func DeserializeECDSAPubKey(serializedPubKey []byte) (*ECDSAPublicKey, error) {
	if len(serializedPubKey) != SerializedECDSAPublicKeySize {
		return nil, errors.New(fmt.Sprintf("serializedPubKey has to be %d bytes, instead got :%d", SerializedECDSAPublicKeySize, len(serializedPubKey)))
	}
	var q ge
	if !eckeyPubkeyParse(&q, serializedPubKey) {
		return nil, errors.New("failed parsing the public key")
	}
	// secp256k1_ge_is_in_correct_subgroup always holds on secp256k1, whose cofactor is 1.
	key := ECDSAPublicKey{init: true}
	pubkeySave(&key.pubkey, &q)
	return &key, nil
}

// Serialize serializes a ECDSA public key
func (key *ECDSAPublicKey) Serialize() (*SerializedECDSAPublicKey, error) {
	if !key.init {
		return nil, errors.WithStack(errNonInitializedKey)
	}
	var q ge
	serialized := SerializedECDSAPublicKey{}
	if !pubkeyLoad(&q, &key.pubkey) || !eckeyPubkeySerializeCompressed(&q, (*[33]byte)(&serialized)) {
		return nil, errors.WithStack(errInvalidKey)
	}
	return &serialized, nil
}

// Add a tweak to the public key by doing `key + tweak*Generator`. this adds it in place.
// This is meant for creating BIP-32(HD) wallets
//
// As secp256k1_ec_pubkey_tweak_add does, it fails when the tweak is not below the group order or
// the result is the point at infinity, and a failure zeroes the key.
func (key *ECDSAPublicKey) Add(tweak [32]byte) error {
	if !key.init {
		return errors.WithStack(errNonInitializedKey)
	}
	var p ge
	ok := pubkeyLoad(&p, &key.pubkey)
	key.pubkey = geStorage{}
	ok = ok && pubkeyTweakAddHelper(&p, tweak[:])
	if !ok {
		return errors.New("failed adding to the public key. Tweak is bigger than the order or the complement of the private key")
	}
	pubkeySave(&key.pubkey, &p)
	return nil
}

// Negate a public key in place.
// Equivalent to negating the private key and then generating the public key.
func (key *ECDSAPublicKey) Negate() error {
	if !key.init {
		return errors.WithStack(errNonInitializedKey)
	}
	// secp256k1_ec_pubkey_negate: a key that does not load is left zeroed, and the cgo package
	// panicked on that failure.
	var p ge
	ok := pubkeyLoad(&p, &key.pubkey)
	key.pubkey = geStorage{}
	if !ok {
		panic("failed Negating the public key. Should never happen")
	}
	p.neg(&p)
	pubkeySave(&key.pubkey, &p)
	return nil
}

// ToSchnorr converts an ECDSA public key to a schnorr public key
// Note: You shouldn't sign with the same key in ECDSA and Schnorr signatures.
// this function is for convenience when using BIP-32
func (key *ECDSAPublicKey) ToSchnorr() (*SchnorrPublicKey, error) {
	if !key.init {
		return nil, errors.WithStack(errNonInitializedKey)
	}
	// secp256k1_xonly_pubkey_from_pubkey.
	var pk ge
	if !pubkeyLoad(&pk, &key.pubkey) {
		return nil, errors.WithStack(errInvalidKey)
	}
	geEvenY(&pk)
	schnorrPubKey := SchnorrPublicKey{init: true}
	pubkeySave(&schnorrPubKey.pubkey, &pk)
	return &schnorrPubKey, nil
}
