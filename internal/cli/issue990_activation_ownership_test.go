package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func issue990Run(t *testing.T, opts app.Options, args ...string) string {
	t.Helper()
	out, err := executeCommand(t, NewRootCommand(opts), args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s", args, err, out)
	}
	return out
}

func issue990RequireAbsent(t *testing.T, path string) {
	t.Helper()
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatalf("%s remains: %v", path, err)
	}
}

func issue990RequireOnlyEntries(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, entry := range entries {
		got = append(got, entry.Name())
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("%s holds %v; want %v", dir, got, want)
	}
}

func issue990RequireStatus(t *testing.T, opts app.Options, packID, surface, want string) {
	t.Helper()
	if out := issue990Run(t, opts, "status", packID, "--surface", surface); !strings.Contains(out, want) {
		t.Fatalf("status %s on %s lacks %q:\n%s", packID, surface, want, out)
	}
}

func TestIssue990ActivationRefusesProjectionOwnedByAnotherPack(t *testing.T) {
	alpha, beta := testsupport.CapabilityRich("alpha"), testsupport.CapabilityRich("beta")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha, beta)
	opts := fixture.options
	helper := filepath.Join(fixture.home, ".agents", "skills", "helper")
	issue990Run(t, opts, "activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper")

	out, err := executeCommand(t, NewRootCommand(opts), "activate", beta.ID(), "--surface", "agents", "--resource", "skill:helper")
	if err == nil || !strings.Contains(out, "owned by Pack alpha") {
		t.Fatalf("activation of beta took over alpha's projection: err=%v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(helper, "SKILL.md")); err != nil {
		t.Fatalf("blocked activation changed alpha's projection: %v", err)
	}
	issue990RequireStatus(t, opts, alpha.ID(), "agents", "Projections: 1 verified; 0 drifted; 0 ambiguous; 0 missing; 0 unmanaged")
}

func TestIssue990ActivationRefusesIdenticalUnmanagedProjection(t *testing.T) {
	alpha := testsupport.CapabilityRich("alpha")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha)
	opts := fixture.options
	helper := filepath.Join(fixture.home, ".agents", "skills", "helper")
	aside := filepath.Join(t.TempDir(), "helper")
	issue990Run(t, opts, "activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper")
	if err := os.Rename(helper, aside); err != nil {
		t.Fatal(err)
	}
	issue990Run(t, opts, "deactivate", alpha.ID(), "--surface", "agents")
	if err := os.Rename(aside, helper); err != nil {
		t.Fatal(err)
	}

	out, err := executeCommand(t, NewRootCommand(opts), "activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper")
	if err == nil || !strings.Contains(out, "unmanaged") {
		t.Fatalf("activation adopted an identical file Packy did not write: err=%v\n%s", err, out)
	}
	if !strings.Contains(out, "remove "+helper+" and activate again") {
		t.Fatalf("blocker does not name the path to remove:\n%s", out)
	}
	issue990RequireStatus(t, opts, alpha.ID(), "agents", "Lifecycle state: inactive-clean")
	if _, err := os.Stat(filepath.Join(helper, "SKILL.md")); err != nil {
		t.Fatalf("blocked activation changed the unmanaged projection: %v", err)
	}
}

func TestIssue990FailedActivationLeavesNoProjection(t *testing.T) {
	alpha := testsupport.CapabilityRich("alpha")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha)
	opts := fixture.options
	helper := filepath.Join(fixture.home, ".agents", "skills", "helper")
	stateLock := filepath.Join(fixture.home, ".packy", "packs.json.lock")
	if err := os.MkdirAll(stateLock, 0o700); err != nil {
		t.Fatal(err)
	}

	if out, err := executeCommand(t, NewRootCommand(opts), "activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper"); err == nil {
		t.Fatalf("activation succeeded without saving its receipt:\n%s", out)
	}
	issue990RequireAbsent(t, helper)
	if err := os.Remove(stateLock); err != nil {
		t.Fatal(err)
	}
	issue990RequireStatus(t, opts, alpha.ID(), "agents", "0 unmanaged")
	if out := issue990Run(t, opts, "activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper"); !strings.Contains(out, "Plan disposition: applicable") {
		t.Fatalf("retry did not plan a reviewed activation:\n%s", out)
	}
	issue990RequireStatus(t, opts, alpha.ID(), "agents", "Projections: 1 verified; 0 drifted; 0 ambiguous; 0 missing; 0 unmanaged")
}

func TestIssue990FailedUpdateRestoresPreviousProjection(t *testing.T) {
	alpha := testsupport.CapabilityRich("alpha")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha)
	opts := fixture.options
	skill := filepath.Join(fixture.home, ".agents", "skills", "helper", "SKILL.md")
	issue990Run(t, opts, "activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper")
	original, err := os.ReadFile(skill)
	if err != nil {
		t.Fatal(err)
	}
	next := []byte("---\nname: helper\ndescription: Synthetic helper skill v2.\n---\n\nUse the reviewed helper workflow v2.\n")
	if err := alpha.Candidate().WithExactCopyBytes("skill:helper", "SKILL.md", next).WriteCatalog(fixture.catalogRoot); err != nil {
		t.Fatal(err)
	}
	stateLock := filepath.Join(fixture.home, ".packy", "packs.json.lock")
	if err := os.Remove(stateLock); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateLock, 0o700); err != nil {
		t.Fatal(err)
	}

	if out, err := executeCommand(t, NewRootCommand(opts), "update", alpha.ID(), "--surface", "agents"); err == nil {
		t.Fatalf("update succeeded without saving its receipt:\n%s", out)
	}
	if got, err := os.ReadFile(skill); err != nil || string(got) != string(original) {
		t.Fatalf("failed update left %q (%v); want the receipt-owned bytes %q", got, err, original)
	}
	issue990RequireOnlyEntries(t, filepath.Dir(filepath.Dir(skill)), "helper")
	if err := os.Remove(stateLock); err != nil {
		t.Fatal(err)
	}
	issue990RequireStatus(t, opts, alpha.ID(), "agents", "Projections: 1 verified; 0 drifted; 0 ambiguous; 0 missing; 0 unmanaged")
	issue990Run(t, opts, "update", alpha.ID(), "--surface", "agents")
	if got, err := os.ReadFile(skill); err != nil || string(got) != string(next) {
		t.Fatalf("retried update wrote %q (%v); want %q", got, err, next)
	}
}

func TestIssue990FailedDeactivationKeepsProjection(t *testing.T) {
	alpha := testsupport.CapabilityRich("alpha")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha)
	opts := fixture.options
	skill := filepath.Join(fixture.home, ".agents", "skills", "helper", "SKILL.md")
	issue990Run(t, opts, "activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper")
	stateLock := filepath.Join(fixture.home, ".packy", "packs.json.lock")
	if err := os.Remove(stateLock); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.MkdirAll(stateLock, 0o700); err != nil {
		t.Fatal(err)
	}

	if out, err := executeCommand(t, NewRootCommand(opts), "deactivate", alpha.ID(), "--surface", "agents"); err == nil {
		t.Fatalf("deactivation succeeded without saving its receipt:\n%s", out)
	}
	if _, err := os.Stat(skill); err != nil {
		t.Fatalf("failed deactivation removed the receipt-owned projection: %v", err)
	}
	issue990RequireOnlyEntries(t, filepath.Dir(filepath.Dir(skill)), "helper")
	if err := os.Remove(stateLock); err != nil {
		t.Fatal(err)
	}
	issue990RequireStatus(t, opts, alpha.ID(), "agents", "Projections: 1 verified; 0 drifted; 0 ambiguous; 0 missing; 0 unmanaged")
}

type issue990FailingRunner struct {
	fakeRunner
	during func()
}

func (r *issue990FailingRunner) Run(ctx context.Context, name string, args ...string) error {
	_ = r.fakeRunner.Run(ctx, name, args...)
	if r.during != nil {
		r.during()
	}
	return errors.New("simulated acquisition failure")
}

func TestIssue990FailedExternalActionLeavesNoProjection(t *testing.T) {
	pack := testsupport.ExternalTool("ext-fail")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	opts := fixture.options
	opts.Runner = &issue990FailingRunner{}
	opts.Env.(app.MapEnv)["HOMEBREW_PREFIX"] = t.TempDir()

	out, err := executeCommand(t, NewRootCommand(opts), "activate", pack.ID(), "--surface", "agents")
	if err == nil || !strings.Contains(err.Error(), "simulated acquisition failure") {
		t.Fatalf("activation did not stop at the failed acquisition: err=%v\n%s", err, out)
	}
	issue990RequireAbsent(t, filepath.Join(fixture.home, ".agents", "skills", "memory"))
	issue990RequireStatus(t, opts, pack.ID(), "agents", "0 unmanaged")
	issue990Run(t, opts, "deactivate", pack.ID(), "--surface", "agents")
}

func TestIssue990RollbackKeepsChangesMadeDuringApply(t *testing.T) {
	pack := testsupport.ExternalTool("ext-fail")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	opts := fixture.options
	skill := filepath.Join(fixture.home, ".agents", "skills", "memory", "SKILL.md")
	opts.Runner = &issue990FailingRunner{during: func() {
		if err := os.WriteFile(skill, []byte("edited during Apply\n"), 0o600); err != nil {
			t.Error(err)
		}
	}}
	opts.Env.(app.MapEnv)["HOMEBREW_PREFIX"] = t.TempDir()

	_, err := executeCommand(t, NewRootCommand(opts), "activate", pack.ID(), "--surface", "agents")
	if err == nil || !strings.Contains(err.Error(), "rollback of local changes failed") {
		t.Fatalf("rollback did not report the concurrent change: %v", err)
	}
	if got, err := os.ReadFile(skill); err != nil || string(got) != "edited during Apply\n" {
		t.Fatalf("rollback overwrote a change made during Apply: %q %v", got, err)
	}
}

func TestIssue990FailedClaudeAgentWriteLeavesNoSkill(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only agents directory does not stop root from writing")
	}
	pack := testsupport.CapabilityRich("alpha").WithSurfaces(testsupport.SurfaceClaude)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	agentsDir := filepath.Join(fixture.home, ".claude", "agents")
	if err := os.MkdirAll(agentsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(agentsDir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(agentsDir, 0o700) })

	out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", pack.ID(), "--surface", "claude", "--resource", "agent:reviewer")
	if err == nil {
		t.Fatalf("activation succeeded without writing its agent:\n%s", out)
	}
	issue990RequireAbsent(t, filepath.Join(fixture.home, ".claude", "skills", "helper"))
	issue990RequireStatus(t, fixture.options, pack.ID(), "claude", "0 unmanaged")
}
