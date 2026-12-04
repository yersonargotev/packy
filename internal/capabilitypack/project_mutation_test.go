package capabilitypack

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/projectcontract"
)

func writtenRollback(t *testing.T) (*mutationRollback, string) {
	t.Helper()
	target := filepath.Join(t.TempDir(), "SKILL.md")
	rollback, err := captureMutationRollback("", nil, []ProjectionAction{{ID: "skill", Target: target}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("written by Packy\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	rollback.observe()
	return rollback, target
}

func TestProjectMutationErrorReportsOnlyADomainVerifiedRollback(t *testing.T) {
	cause := errors.New("second project write failed")
	err := rollbackProjectMutation(context.Background(), &fakeSurfaceAdapter{}, &mutationRollback{}, cause)
	var mutationErr ProjectMutationError
	if !errors.As(err, &mutationErr) || !mutationErr.RollbackVerified || !errors.Is(err, cause) {
		t.Fatalf("verified rollback error = %#v", err)
	}

	rollback, _ := writtenRollback(t)
	failed := rollbackProjectMutation(context.Background(), &fakeSurfaceAdapter{applyErr: errors.New("restore failed")}, rollback, cause)
	if errors.As(failed, &mutationErr) && mutationErr.RollbackVerified {
		t.Fatalf("failed rollback reported verification: %v", failed)
	}

	rollback, _ = writtenRollback(t)
	unverified := rollbackProjectMutation(context.Background(), &fakeSurfaceAdapter{}, rollback, cause)
	if errors.As(unverified, &mutationErr) && mutationErr.RollbackVerified {
		t.Fatalf("rollback the adapter did not perform reported verification: %v", unverified)
	}
}

func TestMutationRollbackRestoresThroughAdapterWithPrecondition(t *testing.T) {
	rollback, target := writtenRollback(t)
	adapter := &fakeSurfaceAdapter{}
	_ = rollback.restore(context.Background(), adapter)
	if len(adapter.applied) != 1 || len(adapter.applied[0]) != 1 {
		t.Fatalf("restore actions = %#v; want one adapter batch with one action", adapter.applied)
	}
	restore := adapter.applied[0][0]
	if restore.Kind != ActionRestoreTree || restore.Mode != ProjectionDeleteTarget || restore.Target != target || restore.Precondition != fingerprintProjectBytes([]byte("written by Packy\n")) {
		t.Fatalf("restore action = %#v; want a delete guarded by what Packy wrote", restore)
	}
}

func TestMutationRollbackSkipsPathsChangedByAnotherWriter(t *testing.T) {
	rollback, target := writtenRollback(t)
	if err := os.WriteFile(target, []byte("edited during Apply\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	adapter := &fakeSurfaceAdapter{}
	if err := rollback.restore(context.Background(), adapter); err == nil {
		t.Fatal("rollback reported success over a concurrent change")
	}
	if len(adapter.applied) != 0 {
		t.Fatalf("rollback sent %#v to the adapter; want nothing", adapter.applied)
	}
}

func TestProjectMutationRollbackOutlivesCanceledRequest(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	adapter := &fakeSurfaceAdapter{}
	rollback, _ := writtenRollback(t)

	_ = rollbackProjectMutation(ctx, adapter, rollback, errors.New("write canceled"))
	if len(adapter.applied) != 1 {
		t.Fatalf("restore batches = %d; want 1", len(adapter.applied))
	}
	if adapter.applyContextErr != nil {
		t.Fatalf("rollback context error = %v; want independent bounded context", adapter.applyContextErr)
	}
	if !adapter.applyContextDeadline {
		t.Fatal("rollback context has no independent deadline")
	}
}

type recoveringSurfaceAdapter struct {
	fakeSurfaceAdapter
	recovered string
}

func (a *recoveringSurfaceAdapter) ApplyProjections(ctx context.Context, actions []ProjectionAction) *ProjectionActionError {
	if a.recovered == "" {
		return a.fakeSurfaceAdapter.ApplyProjections(ctx, actions)
	}
	target := a.recovered
	a.recovered = ""
	if err := os.WriteFile(target, []byte("the only copy\n"), 0o600); err != nil {
		return &ProjectionActionError{ID: actions[0].ID, Err: err}
	}
	return &ProjectionActionError{ID: actions[0].ID, Err: errors.New("restored the copy an interrupted batch left"), RestoredFromInterruptedBatch: []string{target}}
}

func TestMutationRollbackKeepsTheCopyAnInterruptedBatchLeft(t *testing.T) {
	target := filepath.Join(t.TempDir(), "SKILL.md")
	actions := []ProjectionAction{{ID: "skill", Target: target}}
	rollback, err := captureMutationRollback("", nil, actions)
	if err != nil {
		t.Fatal(err)
	}
	adapter := &recoveringSurfaceAdapter{recovered: target}
	if err := rollback.apply(context.Background(), adapter, actions); err == nil {
		t.Fatal("refused batch reported success")
	}

	if err := rollback.restore(context.Background(), adapter); err != nil {
		t.Fatalf("rollback after a refused batch: %v", err)
	}
	if len(adapter.applied) != 0 {
		t.Fatalf("rollback sent %#v to the adapter; want nothing", adapter.applied)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "the only copy\n" {
		t.Fatalf("target after rollback = %q (%v); want the recovered copy", data, err)
	}
}

func TestMutationRollbackRefusesATargetItCouldNotRecaptureAfterRecovery(t *testing.T) {
	target := filepath.Join(t.TempDir(), "helper")
	rollback, err := captureMutationRollback("", nil, []ProjectionAction{{ID: "skill", Target: target}})
	if err != nil {
		t.Fatal(err)
	}
	writeCopy := func() {
		if err := os.RemoveAll(target); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte("the only copy\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeCopy()
	rollback.observe()
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("elsewhere", filepath.Join(target, "link")); err != nil {
		t.Fatal(err)
	}
	rollback.adoptRestoredAsBaseline([]string{target})
	writeCopy()

	adapter := &fakeSurfaceAdapter{}
	if err := rollback.restore(context.Background(), adapter); err == nil || !strings.Contains(err.Error(), target) {
		t.Fatalf("rollback error = %v; want a refusal naming %s", err, target)
	}
	if len(adapter.applied) != 0 {
		t.Fatalf("rollback sent %#v to the adapter; want nothing", adapter.applied)
	}
	if data, err := os.ReadFile(target); err != nil || string(data) != "the only copy\n" {
		t.Fatalf("target after rollback = %q (%v); want the recovered copy", data, err)
	}
}

func TestCheckInterruptedProjectApplyIgnoresTheJournalOfALiveApply(t *testing.T) {
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	if err := beginProjectApplyJournal(packyHome, project, "install", "live", &mutationRollback{}); err != nil {
		t.Fatal(err)
	}
	guard, err := acquireProjectInstallGuard(context.Background(), project)
	if err != nil {
		t.Fatal(err)
	}
	var interrupted ProjectApplyInterruptedError
	if err := CheckInterruptedProjectApply(packyHome, project); err != nil {
		t.Fatalf("journal of a live Apply was reported: %v", err)
	}
	if _, err := InspectProjectStatus(context.Background(), ProjectStatusRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt, ProjectRoot: project, PackyHome: packyHome}); errors.As(err, &interrupted) {
		t.Fatalf("status reported the journal of a live Apply: %v", err)
	}
	if err := guard.Close(); err != nil {
		t.Fatal(err)
	}
	if err := CheckInterruptedProjectApply(packyHome, project); !errors.As(err, &interrupted) || interrupted.PackID != "live" {
		t.Fatalf("journal without a live Apply = %v", err)
	}
	if _, err := InspectProjectStatus(context.Background(), ProjectStatusRequest{Contract: projectcontract.Files{}, ObservedAt: testObservedAt, ProjectRoot: project, PackyHome: packyHome}); !errors.As(err, &interrupted) {
		t.Fatalf("status of an interrupted project = %v", err)
	}
}
