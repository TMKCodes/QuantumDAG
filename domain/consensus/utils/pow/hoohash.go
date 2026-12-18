package pow

import (
	"math"
	"math/bits"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/hashes"
)

// HoohashV2 is the only proof-of-work algorithm, for every block version. It is a port of
// hoohash_v2.c on the HoohashV2 branch of the hoohash C reference, and testdata/hoohash_v2_vectors.json
// was generated from that reference (see testdata/gen_hoohash_v2_vectors.c).
//
// HoohashV2 differs from HoohashV1.1.0 in two places, and is otherwise the same algorithm:
//  1. sin, cos and exp are replaced by hooSin, hooCos and hooExp: fixed Taylor polynomials after an
//     exact fmod, built only from operations IEEE-754 rounds correctly. libm sin/cos/exp differ by
//     about 1 ulp between Go on amd64 and arm64, glibc, MSVC and CUDA, so v1.1.0 output depended on
//     the platform.
//  2. The final pass folds all 64 bits of every product into the hash. v1.1.0 used only the low byte
//     of each product's integer part, so a miner could approximate FP64 with low-precision fixed
//     point and still produce valid hashes (QDAG #149).
//
// Determinism rule: the Go spec lets the compiler fuse x*y+z into one FMA instruction (arm64,
// ppc64le, s390x, riscv64 and loong64 do; amd64 does from GOAMD64=v3), which skips the rounding of
// x*y and changes the result. An explicit float64() conversion forces that rounding. Every product
// below that feeds an addition or subtraction, directly or after the compiler rewrites a division by
// a power of two into a multiplication, is wrapped in float64(). Removing one produces hashes that
// the rest of the network rejects on some architectures. TestHoohashV2NoFMA checks the compiled code.

type floatMatrix [64][64]float64

// GenerateHoohashMatrix builds the per-block 64x64 matrix from the pre-PoW header hash, with entries
// in [0, 1e6].
func GenerateHoohashMatrix(hash *externalapi.DomainHash) *floatMatrix {
	var mat floatMatrix
	mat.generate(hash)
	return &mat
}

// generate fills mat with the matrix GenerateHoohashMatrix builds for hash. The matrix is 32 KiB, so
// NewState fills the one inside its State rather than allocating a second one to copy from.
func (mat *floatMatrix) generate(hash *externalapi.DomainHash) {
	generator := newxoShiRo256PlusPlus(hash)
	const normalize float64 = 1000000

	for i := range 64 {
		for j := range 64 {
			val := generator.Uint64()
			lower4Bytes := uint32(val & 0xFFFFFFFF)
			mat[i][j] = float64(lower4Bytes) / float64(math.MaxUint32) * normalize
		}
	}
}

// The constants are given as hex floats, the same values the C reference uses, so no implementation
// depends on decimal parsing.
const (
	hooTwoPi = 0x1.921fb54442d18p+2 // 2*pi rounded to float64
	hooPi    = 0x1.921fb54442d18p+1 // pi rounded to float64

	// Correctly rounded 1/n!
	invF2  = 0x1.0000000000000p-1
	invF3  = 0x1.5555555555555p-3
	invF4  = 0x1.5555555555555p-5
	invF5  = 0x1.1111111111111p-7
	invF6  = 0x1.6c16c16c16c17p-10
	invF7  = 0x1.a01a01a01a01ap-13
	invF8  = 0x1.a01a01a01a01ap-16
	invF9  = 0x1.71de3a556c734p-19
	invF10 = 0x1.27e4fb7789f5cp-22
	invF11 = 0x1.ae64567f544e4p-26
	invF12 = 0x1.1eed8eff8d898p-29
	invF13 = 0x1.6124613a86d09p-33
	invF14 = 0x1.93974a8c07c9dp-37
	invF15 = 0x1.ae7f3e733b81fp-41
	invF16 = 0x1.ae7f3e733b81fp-45
	invF17 = 0x1.952c77030ad4ap-49
	invF18 = 0x1.6827863b97d97p-53
	invF19 = 0x1.2f49b46814157p-57
	invF20 = 0x1.e542ba4020225p-62
	invF21 = 0x1.71b8ef6dcf572p-66
	invF22 = 0x1.0ce396db7f853p-70
	invF23 = 0x1.761b41316381ap-75
	invF24 = 0x1.f2cf01972f578p-80
	invF25 = 0x1.3f3ccdd165fa9p-84

	complexTransformMultiplier = 0.000001
	hooDivider                 = 0.0001
	hooMultiplier              = 1234
)

// The singularity guard in hooIntermediateComplexNonLinear compares against the C reference's
// PI / 2 and 3 * PI / 2, where PI is a double. Computing them from a float64 variable rounds 3*pi
// before the division, as C does; a Go constant expression would be evaluated exactly instead.
var (
	hooPiVar      float64 = hooPi
	hooHalfPi             = hooPiVar / 2
	hooThreeHalfP         = 3 * hooPiVar / 2
)

// hooReduce maps x to [-pi, pi). math.Mod is exact (the remainder is always representable), so this
// is deterministic. For huge |x| it is not the mathematical x mod 2*pi, which does not matter for a
// hash: hooSin and hooCos stay bounded, smooth sin/cos-like functions.
func hooReduce(x float64) float64 {
	t := math.Mod(x, hooTwoPi)
	if t < 0 {
		t = t + hooTwoPi
	}
	return t - hooPi
}

// hooSinPoly is sin(u) as a Taylor series to u^25 in Horner form; |error| < 3e-15 on [-pi, pi].
func hooSinPoly(u float64) float64 {
	u2 := float64(u * u)
	s := float64(invF25)
	s = float64(s*u2) - invF23
	s = float64(s*u2) + invF21
	s = float64(s*u2) - invF19
	s = float64(s*u2) + invF17
	s = float64(s*u2) - invF15
	s = float64(s*u2) + invF13
	s = float64(s*u2) - invF11
	s = float64(s*u2) + invF9
	s = float64(s*u2) - invF7
	s = float64(s*u2) + invF5
	s = float64(s*u2) - invF3
	s = float64(s*u2) + 1.0
	return float64(s * u)
}

// hooCosPoly is cos(u) as a Taylor series to u^24 in Horner form; |error| < 3e-14 on [-pi, pi].
func hooCosPoly(u float64) float64 {
	u2 := float64(u * u)
	c := float64(invF24)
	c = float64(c*u2) - invF22
	c = float64(c*u2) + invF20
	c = float64(c*u2) - invF18
	c = float64(c*u2) + invF16
	c = float64(c*u2) - invF14
	c = float64(c*u2) + invF12
	c = float64(c*u2) - invF10
	c = float64(c*u2) + invF8
	c = float64(c*u2) - invF6
	c = float64(c*u2) + invF4
	c = float64(c*u2) - invF2
	c = float64(c*u2) + 1.0
	return c
}

// hooSin and hooCos use sin(t) = -sin(t - pi) and cos(t) = -cos(t - pi).
func hooSin(x float64) float64 { return -hooSinPoly(hooReduce(x)) }
func hooCos(x float64) float64 { return -hooCosPoly(hooReduce(x)) }

// hooExp is exp(y) as a Taylor series to y^20 in Horner form. It is only called with
// |y| <= ~1.42 (the range of sin + cos).
func hooExp(y float64) float64 {
	e := float64(invF20)
	e = float64(e*y) + invF19
	e = float64(e*y) + invF18
	e = float64(e*y) + invF17
	e = float64(e*y) + invF16
	e = float64(e*y) + invF15
	e = float64(e*y) + invF14
	e = float64(e*y) + invF13
	e = float64(e*y) + invF12
	e = float64(e*y) + invF11
	e = float64(e*y) + invF10
	e = float64(e*y) + invF9
	e = float64(e*y) + invF8
	e = float64(e*y) + invF7
	e = float64(e*y) + invF6
	e = float64(e*y) + invF5
	e = float64(e*y) + invF4
	e = float64(e*y) + invF3
	e = float64(e*y) + invF2
	e = float64(e*y) + 1.0
	e = float64(e*y) + 1.0
	return e
}

// hooMediumComplexNonLinear is exp(sin(x) + cos(x)), sharing one argument reduction.
func hooMediumComplexNonLinear(x float64) float64 {
	r := hooReduce(x)
	return hooExp(-hooSinPoly(r) - hooCosPoly(r))
}

func hooIntermediateComplexNonLinear(x float64) float64 {
	if x == hooHalfPi || x == hooThreeHalfP {
		return 0 // Avoid singularity
	}
	s := hooSin(x)
	return s * s
}

// hooHighComplexNonLinear is deterministic: sqrt and division are correctly rounded.
func hooHighComplexNonLinear(x float64) float64 {
	return 1.0 / math.Sqrt(math.Abs(x)+1)
}

func hooComplexNonLinear(x float64) float64 {
	scaled := float64(x * complexTransformMultiplier)
	transformFactorOne := float64(scaled/8.0) - math.Floor(scaled/8.0)
	transformFactorTwo := float64(scaled/4.0) - math.Floor(scaled/4.0)

	var f func(float64) float64
	if transformFactorOne < 0.33 {
		f = hooMediumComplexNonLinear
	} else if transformFactorOne < 0.66 {
		f = hooIntermediateComplexNonLinear
	} else {
		f = hooHighComplexNonLinear
	}

	if transformFactorTwo < 0.25 {
		return f(x + (1 + transformFactorTwo))
	} else if transformFactorTwo < 0.5 {
		return f(x - (1 + transformFactorTwo))
	} else if transformFactorTwo < 0.75 {
		return f(float64(x * (1 + transformFactorTwo)))
	}
	return f(float64(x / (1 + transformFactorTwo)))
}

// hooForComplex retries with a smaller input while the result is not finite.
//
// The C reference's retry loop does not recompute the result, so it would never terminate. It is
// never entered: inputs are finite and below ~6.4e16, and all three branches of hooComplexNonLinear
// return finite values for finite inputs. This version recomputes, as v1.1.0 did, so that it gives
// the reference's result whenever the reference returns at all.
func hooForComplex(forComplex float64) float64 {
	rounds := 1.0
	complex := hooComplexNonLinear(forComplex)
	for math.IsNaN(complex) || math.IsInf(complex, 0) {
		forComplex = float64(forComplex * 0.1)
		if forComplex <= 0.0000000000001 {
			return 0 * rounds
		}
		rounds++
		complex = hooComplexNonLinear(forComplex)
	}
	return complex * rounds
}

func hooTransformFactor(x float64) float64 {
	const granularity = 1024.0
	return float64(x/granularity) - math.Floor(x/granularity)
}

// HoohashMatrixMultiplication runs the HoohashV2 matrix pass over the first blake3 hash and returns
// the final blake3 hash, which is the proof-of-work value.
func (mat *floatMatrix) HoohashMatrixMultiplication(hash *externalapi.DomainHash, nonce uint64) *externalapi.DomainHash {
	hashBytes := hash.ByteArray()
	H := hash.Uint32Array() // big-endian words, as in the C reference
	hashMod := float64(H[0] ^ H[1] ^ H[2] ^ H[3] ^ H[4] ^ H[5] ^ H[6] ^ H[7])
	nonceMod := float64(nonce & 0xFF)
	var vector [64]float64
	var product [64]float64
	sw := 0.0

	for i := range 32 {
		vector[2*i] = float64(hashBytes[i] >> 4)
		vector[2*i+1] = float64(hashBytes[i] & 0x0F)
	}

	for i := range 64 {
		for j := range 64 {
			if sw <= 0.02 {
				input := float64(float64(mat[i][j]*hashMod)*vector[j]) + nonceMod
				product[i] += float64(float64(hooForComplex(input)*vector[j]) * hooMultiplier)
			} else {
				product[i] += float64(float64(mat[i][j]*hooDivider) * vector[j])
			}
			sw = hooTransformFactor(product[i])
		}
	}

	// Fold all 64 IEEE-754 bits of both products of a pair into one byte, so that any single-bit
	// difference in any product changes the hash.
	var res [32]byte
	for i := 0; i < 64; i += 2 {
		v := math.Float64bits(product[i]) ^ bits.RotateLeft64(math.Float64bits(product[i+1]), 32)
		v ^= v >> 32
		v ^= v >> 16
		v ^= v >> 8
		res[i/2] = hashBytes[i/2] ^ byte(v)
	}
	return hashes.WithBlake3HashWriter(func(writer hashes.HashWriter) {
		writer.InfallibleWrite(res[:])
	})
}
