package claudecode

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/testprocess"
)

type blockingOwnershipProvider struct{ ready string }

func (p blockingOwnershipProvider) ObserveOwnership(context.Context) (OwnershipSnapshot, error) {
	if err := os.WriteFile(p.ready, nil, 0o600); err != nil {
		return OwnershipSnapshot{}, err
	}
	select {}
}

func instructionReplacement(layout CanonicalLayout) []capabilitypack.ProjectionAction {
	return []capabilitypack.ProjectionAction{{ID: "instruction:x", Kind: ActionInstructionContribution, Target: layout.InstructionsFile, Content: "new", Command: Fingerprint([]byte("old"))}}
}

func TestClaudeHostEffectLockHolderHelper(t *testing.T) {
	home := os.Getenv("PACKY_CLAUDE_LOCK_HOLDER_HOME")
	if home == "" {
		t.Skip("helper process only")
	}
	layout := NewCanonicalLayout(home)
	a := NewSurfaceAdapter("", layout, filepath.Join(home, "state"), "claude", &recordingRunner{}, blockingOwnershipProvider{ready: filepath.Join(home, "holding")})
	a.ApplyProjections(context.Background(), instructionReplacement(layout))
}

func TestApplyProceedsAfterTheLockHolderIsKilled(t *testing.T) {
	home := t.TempDir()
	layout := NewCanonicalLayout(home)
	if err := os.MkdirAll(layout.ConfigDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(layout.InstructionsFile, []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	holder := exec.Command(executable, "-test.run=^TestClaudeHostEffectLockHolderHelper$")
	holder.Env = testprocess.Env(t, "PACKY_CLAUDE_LOCK_HOLDER_HOME="+home)
	if err := holder.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(home, "holding")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			_ = holder.Process.Kill()
			t.Fatal("helper never held the Claude host-effect lock")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := holder.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = holder.Wait()

	a := NewSurfaceAdapter("", layout, filepath.Join(home, "state"), "claude", &recordingRunner{}, StaticOwnershipSnapshot(OwnershipSnapshot{}))
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := a.ApplyProjections(ctx, instructionReplacement(layout)); err != nil {
		t.Fatalf("apply after the lock holder was killed: %v", err)
	}
	mustFile(t, layout.InstructionsFile, "new")
}
