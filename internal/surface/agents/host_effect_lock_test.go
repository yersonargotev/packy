package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/platform/filelock"
)

func TestApplyWaitsForTheHeldAgentsHostEffectLock(t *testing.T) {
	root := t.TempDir()
	state := filepath.Join(root, "state")
	lockDir := filepath.Join(state, "agents-host-effect")
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		t.Fatal(err)
	}
	guard, err := filelock.Acquire(context.Background(), lockDir)
	if err != nil {
		t.Fatal(err)
	}
	defer guard.Release()
	adapter := NewSurfaceAdapter(root, filepath.Join(root, "skills"), filepath.Join(root, "roles"), state)
	target := filepath.Join(root, "roles", "first.toml")
	done := make(chan *capabilitypack.ProjectionActionError, 1)
	go func() {
		done <- adapter.ApplyProjections(context.Background(), []capabilitypack.ProjectionAction{{ID: "agent:first", Kind: capabilitypack.ActionCodexAgentFile, Target: target, Content: "first"}})
	}()
	select {
	case err := <-done:
		t.Fatalf("apply finished while another holder had the Agents host-effect lock: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("apply wrote %s while another holder had the lock: %v", target, err)
	}
	if err := guard.Release(); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("apply after the lock was released: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("apply never acquired the released Agents host-effect lock")
	}
	content, err := os.ReadFile(target)
	if err != nil || string(content) != "first" {
		t.Fatalf("target = %q, %v", content, err)
	}
}
