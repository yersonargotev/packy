package projectcontract

import (
	"bytes"
	"errors"
	"io/fs"
	"path/filepath"

	"github.com/yersonargotev/packy/internal/failurecode"
)

// Memory keeps the Project Pack contracts of its worktrees in memory.
type Memory struct {
	worktrees map[string]bool
	files     map[string]map[Name]memoryFile
}

type memoryFile struct {
	File
	content  []byte
	dangling bool
}

// NewMemory returns an empty contract store whose Git worktrees are roots.
func NewMemory(roots ...string) *Memory {
	m := &Memory{worktrees: map[string]bool{}, files: map[string]map[Name]memoryFile{}}
	for _, root := range roots {
		m.worktrees[filepath.Clean(root)] = true
	}
	return m
}

func (m *Memory) Root(currentDirectory string) (string, error) {
	if currentDirectory == "" {
		return "", failurecode.Error{Code: failurecode.ProjectUnavailable, Message: "current directory is unavailable"}
	}
	for candidate := filepath.Clean(currentDirectory); ; candidate = filepath.Dir(candidate) {
		if m.worktrees[candidate] {
			return candidate, nil
		}
		if filepath.Dir(candidate) == candidate {
			return "", ProjectNotFoundError{CurrentDirectory: currentDirectory}
		}
	}
}

func (m *Memory) Stat(root string, name Name) (File, error) {
	return m.files[filepath.Clean(root)][name].File, nil
}

func (m *Memory) Read(root string, name Name) ([]byte, error) {
	file := m.files[filepath.Clean(root)][name]
	path := filepath.Join(root, string(name))
	switch {
	case !file.Exists || file.dangling:
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	case !file.Regular:
		return nil, &fs.PathError{Op: "read", Path: path, Err: errors.New("not a regular file")}
	}
	return bytes.Clone(file.content), nil
}

func (m *Memory) Write(root string, name Name, content []byte, mode fs.FileMode, precondition string) error {
	if err := Check(m, root, name, precondition); err != nil {
		return err
	}
	m.put(root, name, memoryFile{File: File{Exists: true, Regular: true, Mode: mode.Perm()}, content: bytes.Clone(content)})
	return nil
}

func (m *Memory) Remove(root string, name Name, precondition string) error {
	if err := Check(m, root, name, precondition); err != nil {
		return err
	}
	delete(m.files[filepath.Clean(root)], name)
	return nil
}

func (m *Memory) Settle(string, Name) error {
	return nil
}

func (m *Memory) put(root string, name Name, file memoryFile) {
	root = filepath.Clean(root)
	if m.files[root] == nil {
		m.files[root] = map[Name]memoryFile{}
	}
	m.files[root][name] = file
}
