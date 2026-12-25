// Package watomic provides the atomic types goctave uses on its hot
// paths: caches on syntax nodes, the shared mark of values and the switch
// of memory accounting.
//
// On most platforms they are sync/atomic's. Under WebAssembly a Go module
// runs on a single thread, where a word-sized load or store cannot be torn
// or reordered against another thread, and an atomic operation is a chain
// of function calls rather than an instruction; there they are plain
// fields.
package watomic
