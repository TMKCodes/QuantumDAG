//go:build cgo

package app

/*
#ifdef __GLIBC__
static int gdagIsGlibc(void) { return 1; }
#else
static int gdagIsGlibc(void) { return 0; }
#endif
*/
import "C"

func isGlibc() bool { return C.gdagIsGlibc() == 1 }
