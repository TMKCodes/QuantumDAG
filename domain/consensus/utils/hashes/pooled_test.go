package hashes

import (
	"math/rand"
	"sync"
	"testing"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/model/externalapi"
)

// TestPooledWritersHashLikeFreshWriters checks that a pooled writer, reused across inputs of every
// size, including ones long enough to fill the hasher's chunk buffer and subtree stack, hashes
// exactly as a newly made writer of the same domain does.
func TestPooledWritersHashLikeFreshWriters(t *testing.T) {
	domains := []struct {
		name   string
		pooled func(func(HashWriter)) []byte
		fresh  func() HashWriter
	}{
		{"TransactionHash", pooledBytes(WithTransactionHashWriter), NewTransactionHashWriter},
		{"TransactionID", pooledBytes(WithTransactionIDWriter), NewTransactionIDWriter},
		{"TransactionSigningHash", pooledBytes(WithTransactionSigningHashWriter), NewTransactionSigningHashWriter},
		{"MerkleBranch", pooledBytes(WithMerkleBranchHashWriter), NewMerkleBranchHashWriter},
		{"BlockHash", pooledBytes(WithBlockHashWriter), NewBlockHashWriter},
		{"CoinbaseEntropy", pooledBytes(WithCoinbaseEntropyHashWriter), NewCoinbaseEntropyHashWriter},
		{"Blake3", pooledBytes(WithBlake3HashWriter), Blake3HashWriter},
	}
	sizes := []int{0, 1, 31, 32, 63, 64, 65, 1023, 1024, 1025, 2048, 5000, 70_000, 3, 1024 * 33, 0, 7}

	random := rand.New(rand.NewSource(1))
	for _, domain := range domains {
		t.Run(domain.name, func(t *testing.T) {
			for round := 0; round < 3; round++ {
				for _, size := range sizes {
					data := make([]byte, size)
					random.Read(data)
					// Write in two pieces so a write that straddles a chunk boundary is covered too.
					split := size / 3

					want := domain.fresh()
					want.InfallibleWrite(data[:split])
					want.InfallibleWrite(data[split:])
					got := domain.pooled(func(writer HashWriter) {
						writer.InfallibleWrite(data[:split])
						writer.InfallibleWrite(data[split:])
					})
					if string(got) != string(want.Finalize().ByteSlice()) {
						t.Fatalf("round %d, %d bytes: pooled hash %x, fresh hash %x", round, size, got,
							want.Finalize().ByteSlice())
					}
				}
			}
		})
	}
}

// TestPooledWritersAreSafeConcurrently hashes from many goroutines at once, so -race sees writers
// passing through the pool between goroutines.
func TestPooledWritersAreSafeConcurrently(t *testing.T) {
	inputs := make([][]byte, 64)
	want := make([][]byte, len(inputs))
	for i := range inputs {
		inputs[i] = make([]byte, i*97)
		rand.New(rand.NewSource(int64(i))).Read(inputs[i])
		writer := NewTransactionSigningHashWriter()
		writer.InfallibleWrite(inputs[i])
		want[i] = writer.Finalize().ByteSlice()
	}

	var wg sync.WaitGroup
	errs := make(chan string, 8)
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for n := 0; n < 200; n++ {
				i := (g*31 + n) % len(inputs)
				got := WithTransactionSigningHashWriter(func(writer HashWriter) {
					writer.InfallibleWrite(inputs[i])
				})
				if string(got.ByteSlice()) != string(want[i]) {
					errs <- "concurrent pooled hash differs from the fresh hash"
					return
				}
			}
		}(g)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func pooledBytes(with func(func(HashWriter)) *externalapi.DomainHash) func(func(HashWriter)) []byte {
	return func(write func(HashWriter)) []byte {
		return with(write).ByteSlice()
	}
}
