// Package atomicfile writes persistent state files so a crash or
// power loss mid-write can never leave a truncated file behind:
// the new content goes to a unique temp file in the same directory,
// is flushed to disk, and is then renamed over the target. Readers
// always see either the whole old file or the whole new one.
package atomicfile

import (
	"os"
	"path/filepath"
)

// Write replaces path with data atomically (same-directory temp
// file + fsync + rename). The parent directory must already exist.
// On any failure the previous file, if any, is left untouched and
// the temp file is removed.
func Write(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer func() { _ = os.Remove(tmpName) }() // cleanup only; no-op once rename succeeds, failure leaves a temp file, never bad data
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close() // primary error already in hand; close failure adds nothing
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close() // primary error already in hand; close failure adds nothing
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close() // primary error already in hand; close failure adds nothing
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	// Best effort: flush the directory entry so the rename itself
	// survives a crash. Windows does not support syncing a
	// directory handle, so errors here are ignored.
	if d, err := os.Open(dir); err == nil {
		_ = d.Sync()
		_ = d.Close()
	}
	return nil
}
