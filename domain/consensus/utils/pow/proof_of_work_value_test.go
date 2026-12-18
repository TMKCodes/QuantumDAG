package pow_test

import (
	"math/big"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/blockheader"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/pow"
)

// BenchmarkProofOfWorkValue measures what BlockLevel pays for every header whose proof-of-work value
// is not cached: hashing the header, building the matrix and evaluating the proof of work.
func BenchmarkProofOfWorkValue(b *testing.B) {
	parent := externalapi.NewDomainHashFromByteArray(&[externalapi.DomainHashSize]byte{1})
	header := blockheader.NewImmutableBlockHeader(1,
		[]externalapi.BlockLevelParents{{parent}},
		&externalapi.DomainHash{}, &externalapi.DomainHash{}, &externalapi.DomainHash{},
		1725374568455, 0x1e7fffff, 42, 1000, 900, big.NewInt(12345), &externalapi.DomainHash{})
	b.ReportAllocs()
	for b.Loop() {
		pow.ProofOfWorkValue(header)
	}
}
