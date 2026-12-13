package secp256k1

import (
	"encoding/hex"

	"github.com/pkg/errors"
)

const (
	// SerializedECDSASignatureSize defines the length in bytes of SerializedECDSASignature
	SerializedECDSASignatureSize = 64
)

// ECDSASignature is a type representing a ECDSA Signature.
// The struct itself is an opaque data type that should only be created via the supplied methods.
type ECDSASignature struct {
	// r and s are below n: secp256k1_ecdsa_signature_parse_compact refuses anything else, and
	// signing produces them that way.
	r, s scalar
}

// SerializedECDSASignature is a is a byte array representing the storage representation of a ECDSASignature
type SerializedECDSASignature [SerializedECDSASignatureSize]byte

// IsEqual returns true if target is the same as signature.
func (signature *ECDSASignature) IsEqual(target *ECDSASignature) bool {
	if signature == nil && target == nil {
		return true
	}
	if signature == nil || target == nil {
		return false
	}
	return *signature.Serialize() == *target.Serialize()
}

// String returns the SerializedECDSASignature as the hexadecimal string
func (serialized SerializedECDSASignature) String() string {
	return hex.EncodeToString(serialized[:])
}

// String returns the ECDSASignature as the hexadecimal string
func (signature ECDSASignature) String() string {
	return signature.Serialize().String()
}

// Serialize returns a 64 byte serialized signature (secp256k1_ecdsa_signature_serialize_compact).
func (signature *ECDSASignature) Serialize() *SerializedECDSASignature {
	serialized := SerializedECDSASignature{}
	signature.r.getB32(serialized[:32])
	signature.s.getB32(serialized[32:])
	return &serialized
}

// DeserializeECDSASignature deserializes a 64 byte serialized ECDSA signature into a ECDSASignature type
// (secp256k1_ecdsa_signature_parse_compact): r and s must each be below the group order. A zero r
// or s parses, and fails verification.
func DeserializeECDSASignature(serializedSignature *SerializedECDSASignature) (*ECDSASignature, error) {
	signature := ECDSASignature{}
	overflowR := signature.r.setB32(serializedSignature[:32])
	overflowS := signature.s.setB32(serializedSignature[32:])
	if overflowR || overflowS {
		return nil, errors.New("failed parsing the ECDSA signature")
	}
	return &signature, nil
}

// DeserializeECDSASignatureFromSlice returns a ECDSASignature type from a serialized signature slice.
// will verify that it's SerializedECDSASignatureSize bytes long
func DeserializeECDSASignatureFromSlice(data []byte) (signature *ECDSASignature, err error) {
	if len(data) != SerializedECDSASignatureSize {
		return nil, errors.Errorf("invalid ECDSA signature length got %d, expected %d", len(data),
			SerializedECDSASignatureSize)
	}

	serialized := SerializedECDSASignature{}
	copy(serialized[:], data)
	return DeserializeECDSASignature(&serialized)
}
