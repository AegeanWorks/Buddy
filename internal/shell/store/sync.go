package store

import (
	"os"
	"runtime"
)

// syncDir fsyncs a directory where the platform supports it (Windows cannot
// fsync a directory handle; rename durability there is covered by the file
// fsync + MoveFileEx-style semantics).
func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	serr := d.Sync()
	cerr := d.Close()
	if runtime.GOOS == "windows" {
		return nil
	}
	if serr != nil {
		return serr
	}
	return cerr
}
