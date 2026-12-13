package secp256k1

import (
	"crypto/rand"
	"sync"
)

// This file ports libsecp256k1's ecmult_gen_impl.h: r = gn*G in constant time, for signing and
// key generation. It uses the comb with ECMULT_GEN_PREC_BITS = 4 that the cgo package built, table
// lookups by conditional moves, and a blinding of the scalar and the starting point that is
// randomized once, as the cgo package's init randomized its context.

const (
	genPrecB = 4              // ECMULT_GEN_PREC_B
	genPrecG = 1 << genPrecB  // ECMULT_GEN_PREC_G
	genPrecN = 256 / genPrecB // ECMULT_GEN_PREC_N
)

// ecmultGenContext is secp256k1_ecmult_gen_context.
type ecmultGenContext struct {
	// prec[j][i] = (PREC_G)^j * i * G + U_i, where the U_i sum to zero.
	prec [genPrecN][genPrecG]geStorage
	// blind and initial: the multiplication computes (gn+blind)*G + initial, with
	// initial = -blind*G.
	blind   scalar
	initial gej
}

var (
	ecmultGenCtxOnce sync.Once
	ecmultGenCtx     *ecmultGenContext
)

func getEcmultGenContext() *ecmultGenContext {
	ecmultGenCtxOnce.Do(func() {
		ctx := &ecmultGenContext{}
		ctx.build()
		var seed [32]byte
		if _, err := rand.Read(seed[:]); err != nil {
			panic("Failed getting random values on initializing")
		}
		ctx.blindWith(seed[:])
		ecmultGenCtx = ctx
	})
	return ecmultGenCtx
}

// build is secp256k1_ecmult_gen_context_build.
func (ctx *ecmultGenContext) build() {
	var prec [genPrecN * genPrecG]ge
	var gj, numsGej gej

	// get the generator
	gj.setGe(&geConstG)

	// Construct a group element with no known corresponding scalar (nothing up my sleeve).
	{
		numsB32 := []byte("The scalar for this x is unknown")
		var numsX fe
		var numsGe ge
		numsX.setB32(numsB32)
		numsGe.setXOVar(&numsX, false)
		numsGej.setGe(&numsGe)
		// Add G to make the bits in x uniformly distributed.
		numsGej.addGeVar(&numsGej, &geConstG, nil)
	}

	// compute prec.
	{
		var precj [genPrecN * genPrecG]gej // Jacobian versions of prec.
		gbase := gj                        // PREC_G^j * G
		numsbase := numsGej                // 2^j * nums.
		for j := 0; j < genPrecN; j++ {
			// Set precj[j*PREC_G .. j*PREC_G+(PREC_G-1)] to (numsbase, numsbase + gbase, ...,
			// numsbase + (PREC_G-1)*gbase).
			precj[j*genPrecG] = numsbase
			for i := 1; i < genPrecG; i++ {
				precj[j*genPrecG+i].addVar(&precj[j*genPrecG+i-1], &gbase, nil)
			}
			// Multiply gbase by PREC_G.
			for i := 0; i < genPrecB; i++ {
				gbase.doubleVar(&gbase, nil)
			}
			// Multiply numbase by 2.
			numsbase.doubleVar(&numsbase, nil)
			if j == genPrecN-2 {
				// In the last iteration, numsbase is (1 - 2^j) * nums instead.
				numsbase.neg(&numsbase)
				numsbase.addVar(&numsbase, &numsGej, nil)
			}
		}
		geSetAllGejVar(prec[:], precj[:])
	}
	for j := 0; j < genPrecN; j++ {
		for i := 0; i < genPrecG; i++ {
			prec[j*genPrecG+i].toStorage(&ctx.prec[j][i])
		}
	}
	ctx.blindWith(nil)
}

// ecmultGen is secp256k1_ecmult_gen: r = gn*G, in constant time.
func (ctx *ecmultGenContext) ecmultGen(r *gej, gn *scalar) {
	var add ge
	var adds geStorage
	var gnb scalar

	*r = ctx.initial
	// Blind scalar/point multiplication by computing (n-b)G + bG instead of nG.
	gnb.add(gn, &ctx.blind)
	add.infinity = false
	for j := 0; j < genPrecN; j++ {
		bits := gnb.getBits(uint(j*genPrecB), genPrecB)
		for i := 0; i < genPrecG; i++ {
			// This uses a conditional move to avoid any secret data in array indexes.
			adds.cmov(&ctx.prec[j][i], uint64(i) == bits)
		}
		add.fromStorage(&adds)
		r.addGe(r, &add)
	}
	add.clear()
	gnb.clear()
}

// blindWith is secp256k1_ecmult_gen_blind: set up the blinding values. A nil seed resets them.
func (ctx *ecmultGenContext) blindWith(seed32 []byte) {
	var b scalar
	var gb gej
	var s fe
	var nonce32 [32]byte
	keydata := make([]byte, 0, 64)

	if seed32 == nil {
		// When seed is NULL, reset the initial point and blinding value.
		ctx.initial.setGe(&geConstG)
		ctx.initial.neg(&ctx.initial)
		ctx.blind.setInt(1)
	}
	// The prior blinding value (if not reset) is chained forward by including it in the hash.
	ctx.blind.getB32(nonce32[:])
	// Using a CSPRNG allows a failure free interface, avoids needing large amounts of random data,
	// and guards against weak or adversarial seeds.
	keydata = append(keydata, nonce32[:]...)
	if seed32 != nil {
		keydata = append(keydata, seed32...)
	}
	rng := newRFC6979(keydata)
	// Accept unobservably small non-uniformity.
	nonce32 = rng.generate()
	overflow := !s.setB32(nonce32[:])
	overflow = overflow || s.isZero()
	s.cmov(&feOne, overflow)
	// Randomize the projection to defend against multiplier sidechannels.
	ctx.initial.rescale(&s)
	s.clear()
	nonce32 = rng.generate()
	b.setB32(nonce32[:])
	// A blinding value of 0 works, but would undermine the projection hardening.
	b.cmov(&scalarOne, b.isZero())
	ctx.ecmultGen(&gb, &b)
	b.negate(&b)
	ctx.blind = b
	ctx.initial = gb
}
