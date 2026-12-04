// Package filelock holds directory locks the kernel releases when their holder dies.
package filelock

import (
	"context"
	"errors"
	"fmt"
	"os"
	"syscall"
	"time"
)

const retryInterval = 5 * time.Millisecond

type Guard struct {
	file *os.File
}

func Acquire(ctx context.Context, dir string) (*Guard, error) {
	if ctx == nil {
		return nil, errors.New("directory lock requires a context")
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("lock directory is unavailable: %w", err)
	}
	file, err := os.Open(dir)
	if err != nil {
		return nil, fmt.Errorf("open lock directory: %w", err)
	}
	for {
		err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return &Guard{file: file}, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EAGAIN) {
			file.Close()
			return nil, fmt.Errorf("acquire directory lock: %w", err)
		}
		select {
		case <-ctx.Done():
			file.Close()
			return nil, fmt.Errorf("acquire directory lock: %w", ctx.Err())
		case <-time.After(retryInterval):
		}
	}
}

func (guard *Guard) Release() error {
	if guard == nil || guard.file == nil {
		return nil
	}
	file := guard.file
	guard.file = nil
	unlockErr := syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
	closeErr := file.Close()
	if unlockErr != nil {
		return fmt.Errorf("release directory lock: %w", unlockErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close directory lock: %w", closeErr)
	}
	return nil
}

func Hold(ctx context.Context, dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	guard, err := Acquire(ctx, dir)
	if err != nil {
		return nil, err
	}
	return func() { _ = guard.Release() }, nil
}

func WithExclusive(ctx context.Context, dir string, observe func() error) error {
	guard, err := Acquire(ctx, dir)
	if err != nil {
		return err
	}
	defer guard.Release()
	return observe()
}
