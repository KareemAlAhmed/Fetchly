package server

import (
	"fmt"
	"os"
)

func sprintf(f string, a ...any) string { return fmt.Sprintf(f, a...) }

func statSize(p string) (int64, error) {
	st, err := os.Stat(p)
	if err != nil {
		return 0, err
	}
	return st.Size(), nil
}

// fileExists reports whether p is an existing file (not a folder).
func fileExists(p string) bool {
	st, err := os.Stat(p)
	return err == nil && !st.IsDir()
}
