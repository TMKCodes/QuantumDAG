package consensushashing_test

import (
	"runtime"
	"runtime/debug"
	"testing"
	"unsafe"

	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/consensushashing"
	"github.com/QuantumDAG/QDAG/v2/domain/consensus/utils/subnetworks"
	"lukechampine.com/blake3"
)

// TestSignatureHashDoesNotAllocateHashers checks that a signature hash, computed as every
// validation pass computes it (new reused values for the transaction), allocates less than a
// single blake3 hasher. Making a new hasher for each of the up to six hashes involved allocated
// about 17 KB per signature hash, and under load was the largest source of garbage in the node.
func TestSignatureHashDoesNotAllocateHashers(t *testing.T) {
	if raceEnabled() {
		t.Skip("the race detector makes sync.Pool drop items at random")
	}
	tx := generateTransaction(t, []consensushashing.SigHashType{consensushashing.SigHashAll}, 1)
	tx.Outputs = append(tx.Outputs, tx.Outputs[0].Clone())
	tx.SubnetworkID = subnetworks.SubnetworkIDNative
	tx.Gas = 0
	tx.Payload = nil

	hash := func() {
		_, err := consensushashing.CalculateSignatureHashSchnorr(tx, 0, consensushashing.SigHashAll,
			&consensushashing.SighashReusedValues{})
		if err != nil {
			t.Fatalf("CalculateSignatureHashSchnorr: %+v", err)
		}
	}
	hash() // fill the pools

	const runs = 1000
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for i := 0; i < runs; i++ {
		hash()
	}
	runtime.ReadMemStats(&after)

	perHash := (after.TotalAlloc - before.TotalAlloc) / runs
	hasherSize := uint64(unsafe.Sizeof(blake3.Hasher{}))
	if perHash >= hasherSize {
		t.Fatalf("a signature hash allocates %d bytes, want less than one %d-byte blake3 hasher",
			perHash, hasherSize)
	}
	t.Logf("a signature hash allocates %d bytes; a blake3 hasher is %d bytes", perHash, hasherSize)
}

func raceEnabled() bool {
	info, ok := debug.ReadBuildInfo()
	if !ok {
		return false
	}
	for _, setting := range info.Settings {
		if setting.Key == "-race" {
			return setting.Value == "true"
		}
	}
	return false
}
