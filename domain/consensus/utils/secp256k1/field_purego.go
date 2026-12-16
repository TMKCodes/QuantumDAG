//go:build (!amd64 && !arm64) || !gc

package secp256k1

func feMulInner(r, a, b *[5]uint64) {
	feMulInnerGo(r, a, b)
}

func feSqrInner(r, a *[5]uint64) {
	feSqrInnerGo(r, a)
}
