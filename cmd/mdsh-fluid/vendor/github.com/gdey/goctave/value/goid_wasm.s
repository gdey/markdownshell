//go:build gc

#include "textflag.h"

// func goroutineKey() uintptr
//
// On wasm the runtime keeps the current goroutine's descriptor in the g
// register (a wasm global), which assembly can read as on arm64.
TEXT ·goroutineKey(SB),NOSPLIT,$0-8
	MOVD g, ret+0(FP)
	RET
