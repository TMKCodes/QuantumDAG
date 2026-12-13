// Package muhash is a pure Go MuHash: a multiplicative, order-independent hash of a multiset that
// elements can be added to and removed from without rehashing the rest. It is the UTXO commitment
// of the consensus.
//
// It is a port of github.com/kaspanet/go-muhash (ISC License, Copyright (c) the kaspanet
// developers), whose field multiplication is C called through cgo. The API, the element hashing
// and the serialization are the same, and so is every result: the serialized form is the
// canonical residue mod p, which does not depend on how the multiplication is carried out.
// The tests pin the upstream vectors and check the field arithmetic against math/big.
package muhash

import (
	"encoding/binary"
	"encoding/hex"
	"hash"
	"sync"

	"github.com/pkg/errors"
	"golang.org/x/crypto/blake2b"
)

const (
	// HashSize is the size of a finalized MuHash. See Hash.
	HashSize = 32
	// SerializedMuHashSize is the size of SerializedMuHash.
	SerializedMuHashSize = elementByteSize

	elementBitSize  = 3072
	elementByteSize = elementBitSize / 8
)

var (
	// EmptyMuHashHash is the hash of `NewMuHash().Finalize()`.
	EmptyMuHashHash = Hash{0x54, 0x4e, 0xb3, 0x14, 0x2c, 0x0, 0xf, 0xa, 0xd2, 0xc7, 0x6a, 0xc4, 0x1f, 0x42, 0x22, 0xab, 0xba, 0xba, 0xbe, 0xd8, 0x30, 0xee, 0xaf, 0xee, 0x4b, 0x6d, 0xc5, 0x6b, 0x52, 0xd5, 0xca, 0xc0}

	errOverflow = errors.New("Overflow in the MuHash field")
)

// Hash is a finalized MuHash: a blake2b-256 of its serialization.
type Hash [HashSize]byte

// IsEqual returns true if target is the same as hash.
func (hash Hash) IsEqual(target *Hash) bool {
	if target == nil {
		return false
	}
	return hash == *target
}

// SetBytes sets the bytes which represent the hash. An error is returned if
// the number of bytes passed in is not HashSize.
func (hash *Hash) SetBytes(newHash []byte) error {
	if len(newHash) != HashSize {
		return errors.Errorf("invalid hash length got %d, expected %d", len(newHash), HashSize)
	}
	copy(hash[:], newHash)
	return nil
}

// AsArray returns a pointer to the underlying byte array.
func (hash *Hash) AsArray() *[HashSize]byte {
	return (*[HashSize]byte)(hash)
}

// String returns the Hash as a hexadecimal string.
func (hash Hash) String() string {
	return hex.EncodeToString(hash[:])
}

// MuHash is a rolling (homomorphic) hash of a multiset: elements can be added and removed in any
// order, and the result is the same as if the removed elements had never been added. It keeps the
// added elements' product as the numerator and the removed elements' product as the denominator,
// so that a removal costs one multiplication; the division happens only on Serialize or Finalize.
// Use NewMuHash to make an empty one, or DeserializeMuHash to parse one.
type MuHash struct {
	numerator   num3072
	denominator num3072
}

// SerializedMuHash is the storage representation of a MuHash.
type SerializedMuHash [SerializedMuHashSize]byte

// String returns the SerializedMuHash as a hexadecimal string.
func (serialized SerializedMuHash) String() string {
	return hex.EncodeToString(serialized[:])
}

// String returns the serialized MuHash as a hexadecimal string.
func (mu MuHash) String() string {
	return mu.Serialize().String()
}

// NewMuHash returns an empty MuHash.
func NewMuHash() *MuHash {
	return &MuHash{
		numerator:   oneNum3072(),
		denominator: oneNum3072(),
	}
}

// Reset makes mu empty, the same as a new MuHash.
func (mu *MuHash) Reset() {
	mu.numerator = oneNum3072()
	mu.denominator = oneNum3072()
}

// Clone returns a copy of mu.
func (mu MuHash) Clone() *MuHash {
	return &mu
}

// Add hashes data into an element and adds it to the multiset.
func (mu *MuHash) Add(data []byte) {
	var element num3072
	dataToElement(data, &element)
	mu.numerator.mul(&element)
}

// Remove hashes data into an element and removes it from the multiset.
func (mu *MuHash) Remove(data []byte) {
	var element num3072
	dataToElement(data, &element)
	mu.denominator.mul(&element)
}

// Combine adds every element of other to mu and removes every element other removed, the same as
// repeating other's additions and removals on mu.
func (mu *MuHash) Combine(other *MuHash) {
	mu.numerator.mul(&other.numerator)
	mu.denominator.mul(&other.denominator)
}

// normalize divides the numerator by the denominator, leaving the numerator canonical and the
// denominator one. A denominator that is already one, as after an earlier normalize or for a set
// nothing was removed from, needs no inversion.
func (mu *MuHash) normalize() {
	if mu.denominator == oneNum3072() {
		mu.numerator.canonicalize()
		return
	}
	mu.numerator.divide(&mu.denominator)
	mu.denominator = oneNum3072()
}

// Serialize returns the storage form of mu. It is not a hash: use Finalize for that.
func (mu *MuHash) Serialize() *SerializedMuHash {
	var out SerializedMuHash
	mu.serializeInner(&out)
	return &out
}

func (mu *MuHash) serializeInner(out *SerializedMuHash) {
	mu.normalize()
	for i, limb := range mu.numerator {
		binary.LittleEndian.PutUint64(out[i*8:], limb)
	}
}

// DeserializeMuHash parses what Serialize returned. It fails if the value is not below the
// modulus, which Serialize never returns.
func DeserializeMuHash(serialized *SerializedMuHash) (*MuHash, error) {
	var numerator num3072
	bytesToLimbs((*[elementByteSize]byte)(serialized), &numerator)
	if numerator.isOverflow() {
		return nil, errOverflow
	}
	return &MuHash{
		numerator:   numerator,
		denominator: oneNum3072(),
	}, nil
}

// Finalize returns the hash (blake2b-256 keyed with "MuHashFinalize") of mu's serialization.
// It cannot be turned back into a MuHash: store Serialize's result instead.
func (mu *MuHash) Finalize() Hash {
	blake, err := blake2b.New256([]byte("MuHashFinalize"))
	if err != nil {
		panic(errors.Wrap(err, "this should never happen. MuHashFinalize is less than 64 bytes"))
	}
	var serialized SerializedMuHash
	mu.serializeInner(&serialized)
	var res Hash
	blake.Write(serialized[:])
	blake.Sum(res[:0])
	return res
}

// elementHasher is a blake2b-256 hasher keyed with "MuHashElement" and a buffer for its sum, which
// would escape to the heap if it lived on the stack of dataToElement.
type elementHasher struct {
	hash.Hash
	sum [HashSize]byte
}

// elementHashers holds elementHashers, so that hashing an element does not allocate.
var elementHashers = sync.Pool{
	New: func() any {
		h, err := blake2b.New256([]byte("MuHashElement"))
		if err != nil {
			panic(errors.Wrap(err, "this should never happen. MuHashElement is less than 64 bytes"))
		}
		return &elementHasher{Hash: h}
	},
}

// dataToElement maps data to a 3072-bit element: blake2b-256 keyed with "MuHashElement" seeds a
// ChaCha20 keystream (zero nonce), whose first 384 bytes are the element in little endian.
func dataToElement(data []byte, out *num3072) {
	h := elementHashers.Get().(*elementHasher)
	h.Reset()
	h.Write(data)
	h.Sum(h.sum[:0])
	chacha20Element(&h.sum, out)
	elementHashers.Put(h)
}

func bytesToLimbs(b *[elementByteSize]byte, out *num3072) {
	for i := range out {
		out[i] = binary.LittleEndian.Uint64(b[i*8:])
	}
}
