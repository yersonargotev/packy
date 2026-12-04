// Package projectcontract owns the Project Pack contract of a Git worktree:
// the manifest, the lock, and the notices derived from them. A Store finds the
// worktree and reads and writes each contract file. Files keeps the contract
// on disk; Memory keeps it in memory for tests.
package projectcontract

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"

	"github.com/yersonargotev/packy/internal/failurecode"
)

// Name is one contract file at the root of a project.
type Name string

const (
	Manifest Name = "packy.json"
	Lock     Name = "packy.lock.json"
	Notices  Name = "PACKY-NOTICES.md"
)

// NameOf reports which contract file target is in the project at root.
func NameOf(root, target string) (Name, bool) {
	if root == "" || filepath.Dir(filepath.Clean(target)) != filepath.Clean(root) {
		return "", false
	}
	switch name := Name(filepath.Base(target)); name {
	case Manifest, Lock, Notices:
		return name, true
	}
	return "", false
}

// File is the type and mode of one contract file, observed without following
// a symbolic link.
type File struct {
	Exists  bool
	Regular bool
	Mode    fs.FileMode
}

// Fingerprint identifies the result of a Read: "missing" when the file does
// not exist, "unreadable" when it cannot be read, and the SHA-256 of its
// content otherwise.
func Fingerprint(content []byte, err error) string {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "missing"
	case err != nil:
		return "unreadable"
	}
	sum := sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// Store reads and writes the contract files of a project. Write and Remove
// change a file only while its fingerprint is precondition and refuse a
// target that is not a regular file.
type Store interface {
	// Root returns the Git worktree that encloses currentDirectory, or a
	// ProjectNotFoundError when there is none.
	Root(currentDirectory string) (string, error)
	Stat(root string, name Name) (File, error)
	// Read returns the content of a contract file, following a symbolic
	// link. The error for a missing file wraps fs.ErrNotExist.
	Read(root string, name Name) ([]byte, error)
	Write(root string, name Name, content []byte, mode fs.FileMode, precondition string) error
	Remove(root string, name Name, precondition string) error
	// Settle discards what an interrupted Write of a contract file left.
	Settle(root string, name Name) error
}

// ProjectNotFoundError means the current directory has no enclosing Git
// worktree. Callers may treat this expected context absence differently from
// an unreadable or malformed worktree.
type ProjectNotFoundError struct {
	CurrentDirectory string
}

func (e ProjectNotFoundError) Error() string {
	return fmt.Sprintf("current directory %q is outside a Git worktree", e.CurrentDirectory)
}

func (ProjectNotFoundError) FailureCode() failurecode.Code { return failurecode.ProjectUnavailable }

// Observe fingerprints a contract file as a write precondition sees it:
// "missing", "broken" for a dangling symbolic link, or the SHA-256 of a
// regular file. A read error or another kind of file is an error.
func Observe(store Store, root string, name Name) (string, error) {
	file, err := store.Stat(root, name)
	if err != nil {
		return "", err
	}
	if !file.Exists {
		return "missing", nil
	}
	content, err := store.Read(root, name)
	if !file.Regular {
		if errors.Is(err, fs.ErrNotExist) {
			return "broken", nil
		}
		return "", fmt.Errorf("project contract target %s is not a regular file", name)
	}
	if err != nil {
		return "", err
	}
	return Fingerprint(content, nil), nil
}

// Check reports why a Write or Remove of a contract file under precondition
// would refuse to change it, or nil when it would proceed.
func Check(store Store, root string, name Name, precondition string) error {
	observed, err := Observe(store, root, name)
	if err != nil {
		return err
	}
	if observed != precondition {
		return fmt.Errorf("target changed after preflight: expected %s, observed %s", precondition, observed)
	}
	if observed == "broken" {
		return fmt.Errorf("project contract target %s is not a regular file", name)
	}
	return nil
}
