package projectcontract

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/platform/durablefs"
)

// Files keeps the Project Pack contract in the files of the project.
type Files struct{}

func (Files) Stat(root string, name Name) (File, error) {
	info, err := os.Lstat(filepath.Join(root, string(name)))
	if errors.Is(err, fs.ErrNotExist) {
		return File{}, nil
	}
	if err != nil {
		return File{}, err
	}
	return File{Exists: true, Regular: info.Mode().IsRegular(), Mode: info.Mode().Perm()}, nil
}

func (Files) Read(root string, name Name) ([]byte, error) {
	return os.ReadFile(filepath.Join(root, string(name)))
}

// Write publishes content through a synced file beside the target. The file
// takes mode as filtered by the process umask.
func (f Files) Write(root string, name Name, content []byte, mode fs.FileMode, precondition string) error {
	if err := Check(f, root, name, precondition); err != nil {
		return err
	}
	path, stage := filepath.Join(root, string(name)), stagePath(root, name)
	if err := os.Remove(stage); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	defer os.Remove(stage)
	if err := os.WriteFile(stage, content, mode); err != nil {
		return fmt.Errorf("stage: %w", err)
	}
	if err := durablefs.Sync(stage); err != nil {
		return fmt.Errorf("sync staged: %w", err)
	}
	if err := durablefs.Rename(stage, path); err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	return nil
}

func (f Files) Remove(root string, name Name, precondition string) error {
	if err := Check(f, root, name, precondition); err != nil {
		return err
	}
	return durablefs.RemoveAll(filepath.Join(root, string(name)))
}

func (Files) Settle(root string, name Name) error {
	return durablefs.RemoveAll(stagePath(root, name))
}

func stagePath(root string, name Name) string {
	return filepath.Join(root, ".packy-contract-"+string(name))
}

// Root finds the nearest enclosing directory whose .git marker names a valid
// Git directory, after resolving symbolic links in currentDirectory.
func (Files) Root(currentDirectory string) (string, error) {
	if currentDirectory == "" {
		return "", failurecode.Error{Code: failurecode.ProjectUnavailable, Message: "current directory is unavailable"}
	}
	absolute, err := filepath.Abs(currentDirectory)
	if err != nil {
		return "", failurecode.Wrap(failurecode.ProjectUnavailable, fmt.Errorf("resolve current directory: %w", err))
	}
	canonical, err := filepath.EvalSymlinks(absolute)
	if err != nil {
		return "", failurecode.Wrap(failurecode.ProjectUnavailable, fmt.Errorf("resolve current directory: %w", err))
	}
	for candidate := filepath.Clean(canonical); ; candidate = filepath.Dir(candidate) {
		marker := filepath.Join(candidate, ".git")
		info, statErr := os.Lstat(marker)
		if statErr == nil {
			valid, markerErr := validGitWorktreeMarker(candidate, marker, info)
			if markerErr != nil {
				return "", failurecode.Wrap(failurecode.ProjectUnavailable, markerErr)
			}
			if valid {
				return candidate, nil
			}
		}
		if statErr != nil && !os.IsNotExist(statErr) {
			return "", failurecode.Wrap(failurecode.ProjectUnavailable, fmt.Errorf("inspect Git worktree marker: %w", statErr))
		}
		parent := filepath.Dir(candidate)
		if parent == candidate {
			break
		}
	}
	return "", ProjectNotFoundError{CurrentDirectory: currentDirectory}
}

func validGitWorktreeMarker(root, marker string, info os.FileInfo) (bool, error) {
	if info.IsDir() {
		return validGitDirectory(marker)
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	data, err := os.ReadFile(marker)
	if err != nil {
		return false, fmt.Errorf("read Git worktree marker: %w", err)
	}
	value := strings.TrimSpace(string(data))
	const prefix = "gitdir: "
	if !strings.HasPrefix(value, prefix) {
		return false, nil
	}
	gitDirectory := strings.TrimSpace(strings.TrimPrefix(value, prefix))
	if !filepath.IsAbs(gitDirectory) {
		gitDirectory = filepath.Join(root, gitDirectory)
	}
	return validGitDirectory(gitDirectory)
}

func validGitDirectory(gitDirectory string) (bool, error) {
	head, err := os.ReadFile(filepath.Join(gitDirectory, "HEAD"))
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("read Git worktree HEAD: %w", err)
	}
	if strings.TrimSpace(string(head)) == "" {
		return false, nil
	}
	commonDirectory := gitDirectory
	commondir, err := os.ReadFile(filepath.Join(gitDirectory, "commondir"))
	if err == nil {
		commonDirectory = strings.TrimSpace(string(commondir))
		if commonDirectory == "" {
			return false, nil
		}
		if !filepath.IsAbs(commonDirectory) {
			commonDirectory = filepath.Join(gitDirectory, commonDirectory)
		}
	} else if !os.IsNotExist(err) {
		return false, fmt.Errorf("read linked Git common directory: %w", err)
	}
	for _, name := range []string{"objects", "refs"} {
		info, err := os.Stat(filepath.Join(commonDirectory, name))
		if err != nil {
			if os.IsNotExist(err) {
				return false, nil
			}
			return false, fmt.Errorf("inspect Git %s directory: %w", name, err)
		}
		if !info.IsDir() {
			return false, nil
		}
	}
	return true, nil
}
