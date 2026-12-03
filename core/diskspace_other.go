//go:build !unix

package core

// freeSpace: unknown here (the server runs on Linux; this keeps other builds compiling)
func freeSpace(string) int64 { return 0 }

// device: unknown here
func device(string) (uint64, bool) { return 0, false }
