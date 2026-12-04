package filelock

import (
	"context"
	"testing"
	"time"
)

func TestAcquireSerializesHolders(t *testing.T) {
	dir := t.TempDir()
	first, err := Acquire(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	acquired := make(chan *Guard, 1)
	errs := make(chan error, 1)
	go func() {
		guard, err := Acquire(context.Background(), dir)
		if err != nil {
			errs <- err
			return
		}
		acquired <- guard
	}()
	select {
	case <-acquired:
		t.Fatal("second holder acquired the directory lock concurrently")
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(50 * time.Millisecond):
	}
	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case second := <-acquired:
		if err := second.Release(); err != nil {
			t.Fatal(err)
		}
	case err := <-errs:
		t.Fatal(err)
	case <-time.After(time.Second):
		t.Fatal("waiting holder did not acquire the released directory lock")
	}
}

func TestAcquireHonorsCancellationWhileWaiting(t *testing.T) {
	dir := t.TempDir()
	guard, err := Acquire(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Release()
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Millisecond)
	defer cancel()
	if _, err := Acquire(ctx, dir); err == nil {
		t.Fatal("cancelled waiter unexpectedly acquired the lock")
	}
}
