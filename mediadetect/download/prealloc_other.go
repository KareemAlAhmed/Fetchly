//go:build !windows

package download

import "os"

// preallocate sizes f for parallel ranged writes. On Linux and macOS file
// systems, Truncate already leaves a hole that costs nothing to write past.
func preallocate(f *os.File, size int64) error { return f.Truncate(size) }

func finishPrealloc(f *os.File) {}
