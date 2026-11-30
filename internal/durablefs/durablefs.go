// Package durablefs creates, replaces, and removes paths so that each change
// is on stable storage before the call returns.
package durablefs

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// WriteFile replaces path with data through a synced temporary file in the
// same directory.
func WriteFile(path string, data []byte, perm fs.FileMode) error {
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	name := temp.Name()
	defer os.Remove(name)
	if err = temp.Chmod(perm); err == nil {
		_, err = temp.Write(data)
	}
	if err == nil {
		err = syncFile(temp)
	}
	if closeErr := temp.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return Rename(name, path)
}

// Sync flushes a regular file, or every file and directory of a tree, to
// stable storage. Symbolic links are flushed by their parent directory.
func Sync(path string) error {
	return filepath.WalkDir(path, func(current string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type()&fs.ModeSymlink != 0 {
			return err
		}
		return syncPath(current)
	})
}

// Rename renames from to to and flushes the directories that changed.
func Rename(from, to string) error {
	if err := os.Rename(from, to); err != nil {
		return err
	}
	if filepath.Dir(from) != filepath.Dir(to) {
		if err := SyncDir(filepath.Dir(from)); err != nil {
			return err
		}
	}
	return SyncDir(filepath.Dir(to))
}

// RemoveAll removes path and flushes its parent directory.
func RemoveAll(path string) error {
	if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	return SyncDir(filepath.Dir(path))
}

// MkdirAll creates dir and its missing parents, flushes the parent of each
// directory it created, and returns those directories from the outermost.
func MkdirAll(dir string, perm fs.FileMode) ([]string, error) {
	var missing []string
	for current := filepath.Clean(dir); ; current = filepath.Dir(current) {
		if _, err := os.Lstat(current); err == nil {
			break
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		missing = append([]string{current}, missing...)
		if filepath.Dir(current) == current {
			break
		}
	}
	if err := os.MkdirAll(dir, perm); err != nil {
		return nil, err
	}
	for _, created := range missing {
		if err := SyncDir(filepath.Dir(created)); err != nil {
			return nil, err
		}
	}
	return missing, nil
}

// SyncDir flushes the entries of dir to stable storage.
func SyncDir(dir string) error {
	return syncPath(dir)
}

var syncFile = (*os.File).Sync

func syncPath(path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	err = syncFile(file)
	if closeErr := file.Close(); err == nil {
		err = closeErr
	}
	return err
}
