package muhash

import (
	"math/big"
	"math/rand"
	"testing"
)

var two3072 = new(big.Int).Lsh(big.NewInt(1), 3072)

func randomNum3072(r *rand.Rand) num3072 {
	var n num3072
	for i := range n {
		n[i] = r.Uint64()
	}
	return n
}

func num3072FromBig(t *testing.T, n *big.Int) num3072 {
	t.Helper()
	if n.Sign() < 0 || n.Cmp(two3072) >= 0 {
		t.Fatalf("%x is outside [0, 2^3072)", n)
	}
	var x num3072
	x.setBig(n)
	return x
}

// edgeNum3072s are the values where the reductions in mul take their rare branches: around p,
// around 2^3072, and with long runs of all-ones limbs.
func edgeNum3072s(t *testing.T) []num3072 {
	var edges []num3072
	for _, delta := range []int64{-2, -1, 0, 1, 2, primeDiff / 2, primeDiff - 1} {
		edges = append(edges, num3072FromBig(t, new(big.Int).Add(prime, big.NewInt(delta))))
	}
	for _, v := range []int64{0, 1, 2, primeDiff, primeDiff + 1} {
		edges = append(edges, num3072FromBig(t, big.NewInt(v)))
	}
	var allOnes num3072
	for i := range allOnes {
		allOnes[i] = maxLimb
	}
	edges = append(edges, allOnes)
	highOnes := allOnes
	highOnes[0] = 0
	edges = append(edges, highOnes)
	var topLimb num3072
	topLimb[limbs-1] = maxLimb
	edges = append(edges, topLimb)
	return edges
}

func checkMul(t *testing.T, x, y num3072) {
	t.Helper()
	want := new(big.Int).Mul(x.toBig(), y.toBig())
	want.Mod(want, prime)

	got := x
	got.mul(&y)
	gotBig := got.toBig()
	if gotBig.Cmp(two3072) >= 0 {
		t.Fatalf("mul(%x, %x) left a value above 2^3072", x.toBig(), y.toBig())
	}
	if new(big.Int).Mod(gotBig, prime).Cmp(want) != 0 {
		t.Fatalf("mul(%x, %x) = %x, which is not %x mod p", x.toBig(), y.toBig(), gotBig, want)
	}
	got.canonicalize()
	if got.toBig().Cmp(want) != 0 {
		t.Fatalf("mul(%x, %x) canonicalized to %x, expected %x", x.toBig(), y.toBig(), got.toBig(), want)
	}

	// mul must allow its operand to be its receiver.
	sq := x
	sq.mul(&sq)
	wantSq := new(big.Int).Mul(x.toBig(), x.toBig())
	wantSq.Mod(wantSq, prime)
	if new(big.Int).Mod(sq.toBig(), prime).Cmp(wantSq) != 0 {
		t.Fatalf("x.mul(&x) for x=%x = %x, expected %x mod p", x.toBig(), sq.toBig(), wantSq)
	}
}

func TestNum3072MulMatchesBigInt(t *testing.T) {
	t.Parallel()
	edges := edgeNum3072s(t)
	for _, x := range edges {
		for _, y := range edges {
			checkMul(t, x, y)
		}
	}
	r := rand.New(rand.NewSource(0))
	for _, x := range edges {
		checkMul(t, x, randomNum3072(r))
	}
	for i := 0; i < 2000; i++ {
		checkMul(t, randomNum3072(r), randomNum3072(r))
	}
}

func TestNum3072IsOverflow(t *testing.T) {
	t.Parallel()
	var n num3072
	if n.isOverflow() {
		t.Fatal("zero isn't overflown")
	}
	for delta := int64(-3); delta <= 3; delta++ {
		v := new(big.Int).Add(prime, big.NewInt(delta))
		x := num3072FromBig(t, v)
		if got, want := x.isOverflow(), delta >= 0; got != want {
			t.Fatalf("isOverflow(p%+d) = %t, expected %t", delta, got, want)
		}
	}
	var max num3072
	for i := range max {
		max[i] = maxLimb
	}
	if !max.isOverflow() {
		t.Fatal("2^3072-1 is above p")
	}
}

func TestNum3072FullReduce(t *testing.T) {
	t.Parallel()
	for delta := int64(0); delta < primeDiff; delta += primeDiff / 97 {
		x := num3072FromBig(t, new(big.Int).Add(prime, big.NewInt(delta)))
		x.fullReduce()
		if x.toBig().Cmp(big.NewInt(delta)) != 0 {
			t.Fatalf("fullReduce(p+%d) = %x, expected %d", delta, x.toBig(), delta)
		}
	}
}

func TestNum3072InverseAndDivide(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewSource(1))
	values := append(edgeNum3072s(t), randomNum3072(r), randomNum3072(r), randomNum3072(r))
	for _, x := range values {
		xMod := new(big.Int).Mod(x.toBig(), prime)
		inv := x.inverse()
		if xMod.Sign() == 0 {
			if inv != (num3072{}) {
				t.Fatalf("inverse of %x (zero mod p) = %x, expected zero", x.toBig(), inv.toBig())
			}
			continue
		}
		want := new(big.Int).ModInverse(xMod, prime)
		if inv.toBig().Cmp(want) != 0 {
			t.Fatalf("inverse(%x) = %x, expected %x", x.toBig(), inv.toBig(), want)
		}
		if again := inv.inverse(); again.toBig().Cmp(xMod) != 0 {
			t.Fatalf("inverse(inverse(%x)) = %x", x.toBig(), again.toBig())
		}

		for _, y := range values {
			q := y
			q.divide(&x)
			wantQ := new(big.Int).Mul(y.toBig(), want)
			wantQ.Mod(wantQ, prime)
			if q.toBig().Cmp(wantQ) != 0 {
				t.Fatalf("%x / %x = %x, expected %x", y.toBig(), x.toBig(), q.toBig(), wantQ)
			}
		}
	}
}

func TestNum3072BigRoundTrip(t *testing.T) {
	t.Parallel()
	r := rand.New(rand.NewSource(2))
	for i := 0; i < 100; i++ {
		x := randomNum3072(r)
		var y num3072
		y.setBig(x.toBig())
		if x != y {
			t.Fatalf("%x did not survive a round trip through big.Int: %x", x, y)
		}
	}
}

func BenchmarkNum3072Mul(b *testing.B) {
	r := rand.New(rand.NewSource(0))
	x, y := randomNum3072(r), randomNum3072(r)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x.mul(&y)
	}
}

func BenchmarkNum3072Inverse(b *testing.B) {
	r := rand.New(rand.NewSource(0))
	x := randomNum3072(r)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		x.inverse()
	}
}
