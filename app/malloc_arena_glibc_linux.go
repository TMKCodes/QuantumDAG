//go:build cgo

package app

/*
#ifdef __GLIBC__
static int qdagIsGlibc(void) { return 1; }
#else
static int qdagIsGlibc(void) { return 0; }
#endif
*/
import "C"

func isGlibc() bool { return C.qdagIsGlibc() == 1 }
