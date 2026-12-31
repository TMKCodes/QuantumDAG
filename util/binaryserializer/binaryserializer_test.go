package binaryserializer

import (
	"runtime"
	"testing"
	"unsafe"
)

func TestBinaryFreeList(t *testing.T) {
	expectedCapacity := 8
	expectedLength := 8

	first := Borrow()
	if cap(first) != expectedCapacity {
		t.Errorf("MsgTx.TestBinaryFreeList: Expected capacity for first %d, but got %d",
			expectedCapacity, cap(first))
	}
	if len(first) != expectedLength {
		t.Errorf("MsgTx.TestBinaryFreeList: Expected length for first %d, but got %d",
			expectedLength, len(first))
	}
	Return(first)

	// Borrow again, and check that the underlying array is re-used. sync.Pool does not promise that for
	// any single Put: under the race detector it drops a random quarter of them, and a GC or a move to
	// another P can lose one too. So only a pool that never re-uses an array is a failure.
	const maxAttempts = 100
	reused := false
	for range maxAttempts {
		previous := Borrow()
		previousArrayAddress := underlyingArrayAddress(previous)
		Return(previous)

		next := Borrow()
		if cap(next) != expectedCapacity {
			t.Errorf("TestBinaryFreeList: Expected capacity for next %d, but got %d",
				expectedCapacity, cap(next))
		}
		if len(next) != expectedLength {
			t.Errorf("TestBinaryFreeList: Expected length for next %d, but got %d",
				expectedLength, len(next))
		}
		// previous is kept alive so that a new array cannot be allocated at its address.
		reused = underlyingArrayAddress(next) == previousArrayAddress
		runtime.KeepAlive(previous)
		Return(next)
		if reused {
			break
		}
	}
	if !reused {
		t.Errorf("No underlying array was re-used in %d attempts", maxAttempts)
	}

	const maxItems = 1024
	// test there's no crash when channel is full because borrowed too much
	buffers := make([][]byte, maxItems+1)
	for i := range maxItems + 1 {
		buffers[i] = Borrow()
	}
	for i := range maxItems + 1 {
		Return(buffers[i])
	}
}

func underlyingArrayAddress(buf []byte) uint64 {
	return uint64(uintptr(unsafe.Pointer(unsafe.SliceData(buf))))
}
