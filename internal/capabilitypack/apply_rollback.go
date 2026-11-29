package capabilitypack

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const missingPathDigest = "missing"

// localRollback restores the host paths a global Apply changed when a later
// step fails before the receipt commits, so no Packy write outlives a failure
// without a receipt.
type localRollback struct {
	backups string
	images  []pathImage
	written map[string]string
}

type pathImage struct {
	path   string
	digest string
	mode   fs.FileMode
	data   []byte
	link   string
	tree   string
}

func captureLocalRollback(actions []ProjectionAction) (*localRollback, error) {
	backups, err := os.MkdirTemp("", "packy-activation-rollback-")
	if err != nil {
		return nil, err
	}
	rollback := &localRollback{backups: backups, written: map[string]string{}}
	seen := map[string]bool{}
	for _, action := range actions {
		path := filepath.Clean(action.Target)
		if action.Target == "" || seen[path] {
			continue
		}
		seen[path] = true
		image, err := capturePath(path, filepath.Join(backups, strconv.Itoa(len(rollback.images))))
		if err != nil {
			rollback.discard()
			return nil, fmt.Errorf("capture %s before Apply: %w", path, err)
		}
		rollback.images = append(rollback.images, image)
	}
	return rollback, nil
}

func capturePath(path, backup string) (pathImage, error) {
	digest, err := pathDigest(path)
	if err != nil || digest == missingPathDigest {
		return pathImage{path: path, digest: digest}, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return pathImage{}, err
	}
	image := pathImage{path: path, digest: digest, mode: info.Mode()}
	switch {
	case info.Mode()&fs.ModeSymlink != 0:
		image.link, err = os.Readlink(path)
	case info.IsDir():
		image.tree = backup
		err = copyPathTree(path, backup)
	default:
		image.data, err = os.ReadFile(path)
	}
	return image, err
}

// observe records what Packy left at each captured path after a mutation, so
// a rollback never overwrites a change another writer made afterwards.
func (r *localRollback) observe() {
	for _, image := range r.images {
		if digest, err := pathDigest(image.path); err == nil {
			r.written[image.path] = digest
		}
	}
}

func (r *localRollback) restore(cause error) error {
	var failures []string
	for i := len(r.images) - 1; i >= 0; i-- {
		if err := r.restoreImage(r.images[i]); err != nil {
			failures = append(failures, fmt.Sprintf("%s: %v", r.images[i].path, err))
		}
	}
	if len(failures) > 0 {
		return fmt.Errorf("%w; rollback of local changes failed: %s", cause, strings.Join(failures, "; "))
	}
	return fmt.Errorf("%w; local changes were rolled back", cause)
}

func (r *localRollback) restoreImage(image pathImage) error {
	current, err := pathDigest(image.path)
	if err != nil || current == image.digest {
		return err
	}
	if current != r.written[image.path] {
		return errors.New("changed after Packy wrote it")
	}
	if err := restorePath(image); err != nil {
		return err
	}
	if current, err = pathDigest(image.path); err == nil && current != image.digest {
		err = errors.New("does not match its state before Apply")
	}
	return err
}

func (r *localRollback) discard() {
	_ = os.RemoveAll(r.backups)
}

func restorePath(image pathImage) error {
	if image.digest == missingPathDigest {
		return os.RemoveAll(image.path)
	}
	stage := filepath.Join(filepath.Dir(image.path), ".packy-restore-"+filepath.Base(image.path))
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	err := stagePath(image, stage)
	if info, statErr := os.Lstat(image.path); err == nil && statErr == nil && (info.IsDir() || image.mode.IsDir()) {
		err = os.RemoveAll(image.path)
	}
	if err == nil {
		err = os.Rename(stage, image.path)
	}
	if err != nil {
		_ = os.RemoveAll(stage)
	}
	return err
}

func stagePath(image pathImage, stage string) error {
	switch {
	case image.mode&fs.ModeSymlink != 0:
		return os.Symlink(image.link, stage)
	case image.mode.IsDir():
		return copyPathTree(image.tree, stage)
	default:
		return writePathFile(stage, image.data, image.mode.Perm())
	}
}

func pathDigest(root string) (string, error) {
	if _, err := os.Lstat(root); errors.Is(err, fs.ErrNotExist) {
		return missingPathDigest, nil
	}
	hash := sha256.New()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		mode := info.Mode()
		var content []byte
		switch {
		case mode&fs.ModeSymlink != 0:
			mode = fs.ModeSymlink
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			content = []byte(link)
		case mode.IsRegular():
			if content, err = os.ReadFile(path); err != nil {
				return err
			}
		case !mode.IsDir():
			return fmt.Errorf("unsupported file type at %s", path)
		}
		fmt.Fprintf(hash, "%s\x00%s\x00%x\x00", filepath.ToSlash(relative), mode, sha256.Sum256(content))
		return nil
	})
	return hex.EncodeToString(hash.Sum(nil)), err
}

func copyPathTree(source, target string) error {
	type directory struct {
		path string
		mode fs.FileMode
	}
	var directories []directory
	err := filepath.WalkDir(source, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		relative, err := filepath.Rel(source, path)
		if err != nil {
			return err
		}
		destination := filepath.Join(target, relative)
		switch {
		case info.Mode()&fs.ModeSymlink != 0:
			link, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(link, destination)
		case info.IsDir():
			directories = append(directories, directory{destination, info.Mode().Perm()})
			return os.MkdirAll(destination, 0o700)
		case info.Mode().IsRegular():
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			return writePathFile(destination, data, info.Mode().Perm())
		}
		return fmt.Errorf("unsupported file type at %s", path)
	})
	for i := len(directories) - 1; err == nil && i >= 0; i-- {
		err = os.Chmod(directories[i].path, directories[i].mode)
	}
	if err != nil {
		_ = os.RemoveAll(target)
	}
	return err
}

func writePathFile(path string, data []byte, mode fs.FileMode) error {
	if err := os.WriteFile(path, data, mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}
