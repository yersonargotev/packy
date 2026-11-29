package capabilitypack

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

const mutationRollbackTimeout = 30 * time.Second

type mutationRollback struct {
	images []rollbackImage
}

type rollbackImage struct {
	restore      ProjectionAction
	before       string
	written      string
	recaptureErr error
}

func captureMutationRollback(actions []ProjectionAction) (*mutationRollback, error) {
	rollback := &mutationRollback{}
	seen := map[string]bool{}
	for _, action := range actions {
		target := filepath.Clean(action.Target)
		if action.Target == "" || seen[target] {
			continue
		}
		seen[target] = true
		image, err := captureRollbackImage(ProjectionAction{ID: "restore:" + action.ID, Surface: action.Surface, Target: target, Description: "restore " + target})
		if err != nil {
			return nil, fmt.Errorf("capture %s before Apply: %w", target, err)
		}
		rollback.images = append(rollback.images, image)
	}
	return rollback, nil
}

func captureRollbackImage(restore ProjectionAction) (rollbackImage, error) {
	restore.Kind = ActionRestoreTree
	target := restore.Target
	info, err := os.Lstat(target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		restore.Mode = ProjectionDeleteTarget
		return rollbackImage{restore: restore, before: "missing"}, nil
	case err != nil:
	case info.Mode()&fs.ModeSymlink != 0:
		restore.Kind = ActionRestoreLink
		restore.Source, err = os.Readlink(target)
	case info.IsDir():
		restore.FileMode = uint32(info.Mode().Perm())
		restore.TreeFiles, err = readRollbackTree(target)
	case info.Mode().IsRegular():
		restore.Kind = ActionRestoreFile
		restore.FileMode = uint32(info.Mode().Perm())
		var data []byte
		data, err = os.ReadFile(target)
		restore.Content = string(data)
	default:
		err = errors.New("unsupported file type")
	}
	if err != nil {
		return rollbackImage{}, err
	}
	before, err := rollbackFingerprint(restore)
	if restore.Kind == ActionRestoreTree {
		restore.Version = before
	}
	return rollbackImage{restore: restore, before: before}, err
}

func (r *mutationRollback) apply(ctx context.Context, adapter SurfaceAdapter, actions []ProjectionAction) *ProjectionActionError {
	err := adapter.ApplyProjections(ctx, actions)
	r.observe()
	if err != nil {
		r.adoptRestoredAsBaseline(err.RestoredFromInterruptedBatch)
	}
	return err
}

func (r *mutationRollback) adoptRestoredAsBaseline(targets []string) {
	for _, target := range targets {
		for i, image := range r.images {
			if image.restore.Target != filepath.Clean(target) {
				continue
			}
			kept, err := captureRollbackImage(ProjectionAction{ID: image.restore.ID, Surface: image.restore.Surface, Target: image.restore.Target, Description: image.restore.Description})
			if err != nil {
				r.images[i].recaptureErr = err
				continue
			}
			kept.written = kept.before
			r.images[i] = kept
		}
	}
}

func (r *mutationRollback) observe() {
	for i := range r.images {
		if fingerprint, err := rollbackFingerprint(r.images[i].restore); err == nil {
			r.images[i].written = fingerprint
		}
	}
}

func (r *mutationRollback) restore(ctx context.Context, adapter SurfaceAdapter) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), mutationRollbackTimeout)
	defer cancel()
	var failures []string
	var pending []rollbackImage
	for i := len(r.images) - 1; i >= 0; i-- {
		image := r.images[i]
		current, err := rollbackFingerprint(image.restore)
		switch {
		case image.recaptureErr != nil:
			failures = append(failures, fmt.Sprintf("%s: capture the copy an interrupted batch restored: %v", image.restore.Target, image.recaptureErr))
		case err != nil:
			failures = append(failures, fmt.Sprintf("%s: %v", image.restore.Target, err))
		case current == image.before:
		case current != image.written:
			failures = append(failures, image.restore.Target+": changed by another writer during Apply")
		default:
			image.restore.Precondition = current
			pending = append(pending, image)
		}
	}
	if len(pending) > 0 {
		actions := make([]ProjectionAction, len(pending))
		for i, image := range pending {
			actions[i] = image.restore
		}
		if err := adapter.ApplyProjections(ctx, actions); err != nil {
			failures = append(failures, err.Error())
		} else {
			for _, image := range pending {
				if !image.restored() {
					failures = append(failures, image.restore.Target+": does not match its state before Apply")
				}
			}
		}
	}
	if len(failures) > 0 {
		return errors.New(strings.Join(failures, "; "))
	}
	return nil
}

func (image rollbackImage) restored() bool {
	current, err := rollbackFingerprint(image.restore)
	if err != nil || current != image.before {
		return false
	}
	switch image.restore.Kind {
	case ActionRestoreFile:
		info, err := os.Lstat(image.restore.Target)
		return err == nil && uint32(info.Mode().Perm()) == image.restore.FileMode
	case ActionRestoreLink:
		link, err := os.Readlink(image.restore.Target)
		return err == nil && link == image.restore.Source
	}
	return true
}

func readRollbackTree(root string) ([]ProjectionTreeFile, error) {
	var files []ProjectionTreeFile
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("cannot back up non-regular tree path %s", path)
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		content, err := os.ReadFile(path)
		files = append(files, ProjectionTreeFile{Path: filepath.ToSlash(relative), Content: content, Mode: uint32(info.Mode().Perm())})
		return err
	})
	return files, err
}

func rollbackFingerprint(action ProjectionAction) (string, error) {
	info, err := os.Lstat(action.Target)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "missing", nil
	case err != nil:
		return "", err
	case info.IsDir() && action.Kind == ActionRestoreTree:
		return exactTreeFingerprint(action.Target)
	case info.Mode()&fs.ModeSymlink != 0:
		resolved, err := filepath.EvalSymlinks(action.Target)
		if err != nil {
			return "broken", nil
		}
		return contentTreeFingerprint(resolved)
	case info.IsDir():
		return contentTreeFingerprint(action.Target)
	}
	data, err := os.ReadFile(action.Target)
	return fingerprintProjectBytes(data), err
}

func exactTreeFingerprint(root string) (string, error) {
	var facts []string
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
		kind, digest := "directory", ""
		if !info.IsDir() {
			if !info.Mode().IsRegular() {
				return fmt.Errorf("tree contains non-regular path %s", path)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			kind, digest = "file", fingerprintProjectBytes(data)
		}
		facts = append(facts, fmt.Sprintf("%s\x00%s\x00%04o\x00%s", filepath.ToSlash(relative), kind, info.Mode().Perm(), digest))
		return nil
	})
	sort.Strings(facts)
	return fingerprintProjectBytes([]byte(strings.Join(facts, "\n"))), err
}

func contentTreeFingerprint(root string) (string, error) {
	var parts []string
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() {
			return walkErr
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		parts = append(parts, filepath.ToSlash(relative)+"="+fingerprintProjectBytes(data))
		return err
	})
	sort.Strings(parts)
	return fingerprintProjectBytes([]byte(strings.Join(parts, "\n"))), err
}
