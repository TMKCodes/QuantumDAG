package muhash

import (
	"encoding/binary"
	"math/bits"
)

// chacha20Element sets out to the first elementByteSize bytes of the ChaCha20 keystream (RFC 8439
// block function, 20 rounds) for key, with a zero nonce and block counter starting at zero, read as
// little-endian limbs. It is what XORing a zero buffer with golang.org/x/crypto/chacha20 gives, but
// it writes the keystream words straight into the limbs, with no cipher state or buffer;
// TestChacha20ElementMatchesXCrypto checks the two agree.
func chacha20Element(key *[32]byte, out *num3072) {
	const (
		c0 = 0x61707865 // "expa"
		c1 = 0x3320646e // "nd 3"
		c2 = 0x79622d32 // "2-by"
		c3 = 0x6b206574 // "te k"
	)
	k0 := binary.LittleEndian.Uint32(key[0:])
	k1 := binary.LittleEndian.Uint32(key[4:])
	k2 := binary.LittleEndian.Uint32(key[8:])
	k3 := binary.LittleEndian.Uint32(key[12:])
	k4 := binary.LittleEndian.Uint32(key[16:])
	k5 := binary.LittleEndian.Uint32(key[20:])
	k6 := binary.LittleEndian.Uint32(key[24:])
	k7 := binary.LittleEndian.Uint32(key[28:])

	const wordsPerBlock = 16
	const blocks = elementByteSize / (4 * wordsPerBlock)
	for block := uint32(0); block < blocks; block++ {
		x0, x1, x2, x3 := uint32(c0), uint32(c1), uint32(c2), uint32(c3)
		x4, x5, x6, x7 := k0, k1, k2, k3
		x8, x9, x10, x11 := k4, k5, k6, k7
		x12, x13, x14, x15 := block, uint32(0), uint32(0), uint32(0)

		for round := 0; round < 10; round++ {
			// Column rounds.
			x0, x4, x8, x12 = quarterRound(x0, x4, x8, x12)
			x1, x5, x9, x13 = quarterRound(x1, x5, x9, x13)
			x2, x6, x10, x14 = quarterRound(x2, x6, x10, x14)
			x3, x7, x11, x15 = quarterRound(x3, x7, x11, x15)
			// Diagonal rounds.
			x0, x5, x10, x15 = quarterRound(x0, x5, x10, x15)
			x1, x6, x11, x12 = quarterRound(x1, x6, x11, x12)
			x2, x7, x8, x13 = quarterRound(x2, x7, x8, x13)
			x3, x4, x9, x14 = quarterRound(x3, x4, x9, x14)
		}

		o := out[block*wordsPerBlock/2:]
		o = o[:wordsPerBlock/2]
		o[0] = uint64(x0+c0) | uint64(x1+c1)<<32
		o[1] = uint64(x2+c2) | uint64(x3+c3)<<32
		o[2] = uint64(x4+k0) | uint64(x5+k1)<<32
		o[3] = uint64(x6+k2) | uint64(x7+k3)<<32
		o[4] = uint64(x8+k4) | uint64(x9+k5)<<32
		o[5] = uint64(x10+k6) | uint64(x11+k7)<<32
		o[6] = uint64(x12+block) | uint64(x13)<<32
		o[7] = uint64(x14) | uint64(x15)<<32
	}
}

func quarterRound(a, b, c, d uint32) (uint32, uint32, uint32, uint32) {
	a += b
	d ^= a
	d = bits.RotateLeft32(d, 16)
	c += d
	b ^= c
	b = bits.RotateLeft32(b, 12)
	a += b
	d ^= a
	d = bits.RotateLeft32(d, 8)
	c += d
	b ^= c
	b = bits.RotateLeft32(b, 7)
	return a, b, c, d
}
