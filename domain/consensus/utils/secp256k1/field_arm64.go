//go:build arm64 && gc

package secp256k1

//go:noescape
func feMulInnerAsm(r, a, b *[5]uint64)

//go:noescape
func feSqrInnerAsm(r, a *[5]uint64)

func feMulInner(r, a, b *[5]uint64) {
	feMulInnerAsm(r, a, b)
}

func feSqrInner(r, a *[5]uint64) {
	feSqrInnerAsm(r, a)
}
