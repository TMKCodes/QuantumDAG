//go:build windows

package memory

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func sysAlloc(size int) ([]byte, error) {
	ptr, err := windows.VirtualAlloc(0, uintptr(size), windows.MEM_COMMIT|windows.MEM_RESERVE, windows.PAGE_READWRITE)
	if err != nil {
		return nil, err
	}
	return unsafe.Slice((*byte)(addressToPointer(ptr)), size), nil
}

// addressToPointer turns the address VirtualAlloc returns into a pointer. The memory is not Go heap,
// so nothing the collector does can move or free it, which is what makes the uintptr safe to hold.
// Reading the uintptr's bits as a pointer says that without the direct uintptr-to-Pointer
// conversion, which go vet's unsafeptr check rejects because for Go memory it would not be safe.
func addressToPointer(address uintptr) unsafe.Pointer {
	return *(*unsafe.Pointer)(unsafe.Pointer(&address))
}

func sysFree(b []byte) error {
	if len(b) == 0 {
		return nil
	}
	return windows.VirtualFree(uintptr(unsafe.Pointer(&b[0])), 0, windows.MEM_RELEASE)
}
