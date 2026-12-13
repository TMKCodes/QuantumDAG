package secp256k1

import (
	"encoding/hex"
	"fmt"

	"github.com/pkg/errors"
)

// SerializedSchnorrPublicKeySize defines the length in bytes of a SerializedSchnorrPublicKey
const SerializedSchnorrPublicKeySize = 32

// SchnorrPublicKey is a PublicKey type used to sign and verify Schnorr signatures.
// The struct itself is an opaque data type that should only be created via the supplied methods.
type SchnorrPublicKey struct {
	// pubkey is a secp256k1_xonly_pubkey: the point in storage form, always with an even y.
	pubkey geStorage
	init   bool
}

// SerializedSchnorrPublicKey is a is a byte array representing the storage representation of a SchnorrPublicKey
type SerializedSchnorrPublicKey [SerializedSchnorrPublicKeySize]byte

// IsEqual returns true if target is the same as key.
func (key *SchnorrPublicKey) IsEqual(target *SchnorrPublicKey) bool {
	if key == nil && target == nil {
		return true
	}
	if key == nil || target == nil {
		return false
	}
	serializedKey, err1 := key.Serialize()
	serializedTarget, err2 := target.Serialize()
	if err1 != nil || err2 != nil {
		// Both unusable counts as equal, as two zeroed keys do in the cgo package.
		return err1 != nil && err2 != nil
	}
	return *serializedKey == *serializedTarget
}

// String returns the SerializedSchnorrPublicKey as a hexadecimal string
func (serialized SerializedSchnorrPublicKey) String() string {
	return hex.EncodeToString(serialized[:])
}

// String returns the SchnorrPublicKey as the hexadecimal string
func (key SchnorrPublicKey) String() string {
	serialized, err := key.Serialize()
	if err != nil { // This can only happen if the user calls this function skipping a constructor. i.e. `SchnorrPublicKey{}.String()`
		return "<Invalid SchnorrPublicKey>"
	}
	return serialized.String()
}

// SchnorrVerify verifies a schnorr signature using the public key and the input hashed message.
// Notice: the [32] byte array *MUST* be a hash of a message you hashed yourself.
func (key *SchnorrPublicKey) SchnorrVerify(hash *Hash, signature *SchnorrSignature) bool {
	return schnorrVerify(&key.pubkey, hash[:], &signature.signature)
}

// DeserializeSchnorrPubKey deserializes a serialized schnorr public key, verifying it's valid.
//
// This is secp256k1_xonly_pubkey_parse: the 32 bytes are an x coordinate that must be below the
// field prime and on the curve; the key is the point with that x and an even y.
func DeserializeSchnorrPubKey(serializedPubKey []byte) (*SchnorrPublicKey, error) {
	if len(serializedPubKey) != SerializedSchnorrPublicKeySize {
		return nil, errors.New(fmt.Sprintf("serializedPubKey has to be %d bytes, instead got :%d", SerializedSchnorrPublicKeySize, len(serializedPubKey)))
	}
	var x fe
	var pk ge
	if !x.setB32(serializedPubKey) || !pk.setXOVar(&x, false) {
		return nil, errors.New("failed parsing the public key")
	}
	// secp256k1_ge_is_in_correct_subgroup always holds on secp256k1, whose cofactor is 1.
	key := SchnorrPublicKey{init: true}
	pubkeySave(&key.pubkey, &pk)
	return &key, nil
}

// Serialize serializes a schnorr public key
func (key *SchnorrPublicKey) Serialize() (*SerializedSchnorrPublicKey, error) {
	if !key.init {
		return nil, errors.WithStack(errNonInitializedKey)
	}
	// secp256k1_xonly_pubkey_serialize.
	var pk ge
	if !pubkeyLoad(&pk, &key.pubkey) {
		return nil, errors.WithStack(errInvalidKey)
	}
	serialized := SerializedSchnorrPublicKey{}
	pk.x.getB32(serialized[:])
	return &serialized, nil
}

// Add a tweak to the public key by doing `key + tweak*Generator`. this adds it in place.
// This is meant for creating BIP-32(HD) wallets
func (key *SchnorrPublicKey) Add(tweak [32]byte) error {
	_, err := key.addInternal(tweak)
	return err
}

// addInternal is secp256k1_xonly_pubkey_tweak_add followed by secp256k1_xonly_pubkey_from_pubkey.
// It fails when the tweak is not below the group order or the result is the point at infinity,
// and then leaves the key unchanged. It reports whether the tweaked point had an odd y.
func (key *SchnorrPublicKey) addInternal(tweak [32]byte) (bool, error) {
	if !key.init {
		return false, errors.WithStack(errNonInitializedKey)
	}
	var pk ge
	if !pubkeyLoad(&pk, &key.pubkey) {
		return false, errors.WithStack(errInvalidKey)
	}
	if !pubkeyTweakAddHelper(&pk, tweak[:]) {
		return false, errors.New("failed adding to the public key. Tweak is bigger than the order or the complement of the private key")
	}
	// secp256k1_pubkey_save then secp256k1_pubkey_load normalize the point.
	var full geStorage
	pubkeySave(&full, &pk)
	pubkeyLoad(&pk, &full)
	wasOdd := geEvenY(&pk)
	pubkeySave(&key.pubkey, &pk)
	return wasOdd, nil
}
