package download

import (
	"os"
	"syscall"
	"unsafe"
)

const fsctlSetSparse = 0x000900C4 // FSCTL_SET_SPARSE

// preallocate sizes f for parallel ranged writes.
//
// On NTFS a plain Truncate only moves the end of file: the first WriteAt far
// past the written data makes Windows fill the gap with zeros before returning
// (about 2 s per 2 GB on an SSD, and that much extra disk traffic). Marking the
// file sparse first skips the zero-fill. File systems without sparse support
// (FAT32, exFAT) refuse the call; the download then goes on as before.
func preallocate(f *os.File, size int64) error {
	setSparse(f, true)
	return f.Truncate(size)
}

// finishPrealloc clears the sparse flag once every byte is written, so the
// finished file is an ordinary file. Only call it after a complete download:
// on a file with holes Windows would allocate and zero them.
func finishPrealloc(f *os.File) {
	setSparse(f, false)
}

func setSparse(f *os.File, on bool) error {
	var in byte // FILE_SET_SPARSE_BUFFER.SetSparse
	if on {
		in = 1
	}
	var ret uint32
	return syscall.DeviceIoControl(syscall.Handle(f.Fd()), fsctlSetSparse,
		(*byte)(unsafe.Pointer(&in)), 1, nil, 0, &ret, nil)
}
