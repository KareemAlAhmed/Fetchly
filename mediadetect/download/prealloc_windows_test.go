package download

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

const fileAttributeSparse = 0x200 // FILE_ATTRIBUTE_SPARSE_FILE

func isSparse(t *testing.T, path string) bool {
	t.Helper()
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return st.Sys().(*syscall.Win32FileAttributeData).FileAttributes&fileAttributeSparse != 0
}

// Writing at the end of a large preallocated file must not wait for NTFS to
// zero-fill everything before it, and the finished file must not stay sparse.
func TestPreallocateSkipsZeroFill(t *testing.T) {
	path := filepath.Join(t.TempDir(), "big.bin")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	const size = 1 << 30
	if err := preallocate(f, size); err != nil {
		t.Fatal(err)
	}
	if !isSparse(t, path) {
		t.Skip("file system does not support sparse files")
	}
	start := time.Now()
	if _, err := f.WriteAt(make([]byte, 64<<10), size-64<<10); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 200*time.Millisecond {
		t.Errorf("write at the end took %v; NTFS is still zero-filling", d)
	}
}

func TestFinishPreallocClearsSparseFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "done.bin")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := preallocate(f, 1<<20); err != nil {
		t.Fatal(err)
	}
	if !isSparse(t, path) {
		t.Skip("file system does not support sparse files")
	}
	if _, err := f.WriteAt(make([]byte, 1<<20), 0); err != nil {
		t.Fatal(err)
	}
	finishPrealloc(f)
	if isSparse(t, path) {
		t.Error("finished file is still marked sparse")
	}
}
