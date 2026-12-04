package cli

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/testprocess"
)

func installSyntheticVerificationProject(t *testing.T, pack testsupport.Fixture) (app.Options, string) {
	t.Helper()
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	fixture.options.Getwd = func() (string, error) { return project, nil }
	if out, err := executeCommand(t, NewRootCommand(fixture.options), "install", pack.Manifest().ID, "--surface", "agents"); err != nil {
		t.Fatalf("seed synthetic project install: %v\n%s", err, out)
	}
	return fixture.options, project
}

func syntheticProjectProjectionTarget(t *testing.T, project string) string {
	t.Helper()
	installation, err := capabilitypack.LoadProjectInstallation(projectcontract.Files{}, project)
	if err != nil {
		t.Fatal(err)
	}
	for _, projection := range installation.Lock.Projections {
		if projection.Target != "PACKY-NOTICES.md" {
			return filepath.Join(project, filepath.FromSlash(projection.Target))
		}
	}
	t.Fatal("synthetic project has no non-notice projection")
	return ""
}

func TestProjectVerifyPassesOfflineWithoutPersonalState(t *testing.T) {
	opts, project := installSyntheticVerificationProject(t, testsupport.PortableAllSurfaces("verify-offline"))
	opts.Env = app.MapEnv{}
	before := snapshotTree(t, project)

	out, err := executeCommand(t, NewRootCommand(opts), "verify", "--json")
	if err != nil {
		t.Fatalf("verify: %v\n%s", err, out)
	}
	var report capabilitypack.ProjectVerificationReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode verification: %v\n%s", err, out)
	}
	if report.Report != "project-verification" || report.Result != capabilitypack.ProjectVerificationPassed || report.ProjectRoot != "<project-root>" || report.Summary.Packs != 1 || report.Summary.Surfaces != 1 || report.Summary.Verified != report.Summary.Projections {
		t.Fatalf("verification report = %#v", report)
	}
	if snapshotTree(t, project) != before {
		t.Fatal("verification mutated the project")
	}
}

func TestProjectVerifyDriftCarriesVerificationFailedCode(t *testing.T) {
	opts, project := installSyntheticVerificationProject(t, testsupport.PortableAllSurfaces("verify-drift-code"))
	if err := os.RemoveAll(syntheticProjectProjectionTarget(t, project)); err != nil {
		t.Fatal(err)
	}
	out, err := executeCommand(t, NewRootCommand(opts), "verify", "--json")
	if err == nil {
		t.Fatalf("drifted verification passed:\n%s", out)
	}
	root, _ := filepath.Abs(filepath.Join("..", ".."))
	assertProjectStructuredOutput(t, root, "project-verification.schema.json", out)
	var report capabilitypack.ProjectVerificationReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatal(err)
	}
	if report.Result != capabilitypack.ProjectVerificationFailed || report.Error == nil || report.Error.Code != failurecode.VerificationFailed || report.Error.Message != err.Error() || len(report.Entries) != 1 {
		t.Fatalf("drifted verification = %s", out)
	}
}

func TestProjectVerifyPassesAfterGitCheckout(t *testing.T) {
	for _, surface := range []string{"agents", "claude"} {
		t.Run(surface, func(t *testing.T) {
			pack := testsupport.SkillVariants("verify-checkout", testsupport.Surface(surface))
			fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
			project := t.TempDir()
			environment := testprocess.Env(t)
			git := func(directory string, args ...string) {
				t.Helper()
				cmd := exec.Command("git", args...)
				cmd.Dir, cmd.Env = directory, environment
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %v: %v\n%s", args, err, out)
				}
			}
			git(project, "init", "--quiet")
			opts := fixture.options
			opts.Getwd = func() (string, error) { return project, nil }
			if out, err := executeCommand(t, NewRootCommand(opts), "install", pack.ID(), "--surface", surface, "--json"); err != nil {
				t.Fatalf("install: %v\n%s", err, out)
			}
			git(project, "add", ".")
			git(project, "-c", "user.name=Packy test", "-c", "user.email=packy@example.invalid", "commit", "--quiet", "--no-gpg-sign", "-m", "Install project Pack")
			checkout := filepath.Join(t.TempDir(), "checkout")
			git(project, "clone", "--quiet", "--no-local", project, checkout)
			opts.Getwd = func() (string, error) { return checkout, nil }
			opts.Env = app.MapEnv{}
			out, err := executeCommand(t, NewRootCommand(opts), "verify", "--json")
			if err != nil {
				t.Fatalf("verify Git checkout: %v\n%s", err, out)
			}
		})
	}
}

func TestProjectVerifyRunsWithNoHomeOrPath(t *testing.T) {
	terminal := &fakeTerminal{interactive: true, approve: true}
	pack := testsupport.ExternalTool("verify-empty-environment")
	fixture := newSyntheticCLIFixture(t, terminal, pack)
	opts := fixture.options
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	opts.Getwd = func() (string, error) { return project, nil }
	if out, err := executeCommand(t, NewRootCommand(opts), "install", pack.Manifest().ID, "--surface", "agents"); err != nil {
		t.Fatalf("seed external-requirement project: %v\n%s", err, out)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(executable, "-test.run=^TestProjectVerifyEmptyEnvironmentHelper$")
	cmd.Env = []string{"PACKY_VERIFY_HELPER=1", "PACKY_VERIFY_PROJECT=" + project}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("verify under empty environment: %v\n%s", err, out)
	}
	var report capabilitypack.ProjectVerificationReport
	if json.Unmarshal(firstJSONDocument(t, string(out)), &report) != nil || report.Result != capabilitypack.ProjectVerificationPassed {
		t.Fatalf("empty-environment verification = %#v\n%s", report, out)
	}
}

func TestProjectVerifyEmptyEnvironmentHelper(t *testing.T) {
	if os.Getenv("PACKY_VERIFY_HELPER") != "1" {
		return
	}
	project := os.Getenv("PACKY_VERIFY_PROJECT")
	opts := app.Options{Env: app.MapEnv{}, Getwd: func() (string, error) { return project, nil }}
	out, err := executeCommand(t, NewRootCommand(opts), "verify", "--json")
	if err != nil {
		t.Fatalf("verify: %v\n%s", err, out)
	}
	fmt.Print(out)
}

func TestProjectVerifyFailsWithActionableDriftFinding(t *testing.T) {
	opts, project := installSyntheticVerificationProject(t, testsupport.PortableAllSurfaces("verify-drift"))
	drift := syntheticProjectProjectionTarget(t, project)
	if err := os.WriteFile(drift, []byte("drift\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	before := snapshotTree(t, project)

	out, err := executeCommand(t, NewRootCommand(opts), "verify", "--json")
	if err == nil || !strings.Contains(err.Error(), "verification failed") {
		t.Fatalf("verify error = %v\n%s", err, out)
	}
	var report capabilitypack.ProjectVerificationReport
	if json.Unmarshal([]byte(out), &report) != nil || report.Result != capabilitypack.ProjectVerificationFailed || report.Summary.Findings == 0 || len(report.Entries) != 1 || len(report.Entries[0].Findings) == 0 {
		t.Fatalf("verification report = %#v\n%s", report, out)
	}
	if snapshotTree(t, project) != before {
		t.Fatal("failed verification mutated the project")
	}
}

func TestProjectVerifyRejectsChangedProjectionMode(t *testing.T) {
	opts, project := installSyntheticVerificationProject(t, testsupport.PortableAllSurfaces("verify-projection-mode"))
	target := syntheticProjectProjectionTarget(t, project)
	if err := os.Chmod(target, 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := executeCommand(t, NewRootCommand(opts), "verify", "--json")
	if err == nil || !strings.Contains(out, `"target":"AGENTS.md"`) {
		t.Fatalf("projection mode verification = %v\n%s", err, out)
	}
}

func TestProjectLockRequiresProjectionModeEvidence(t *testing.T) {
	_, project := installSyntheticVerificationProject(t, testsupport.PortableAllSurfaces("verify-lock-evidence"))
	lockPath := filepath.Join(project, "packy.lock.json")
	data, err := os.ReadFile(lockPath)
	if err != nil {
		t.Fatal(err)
	}
	var lock map[string]any
	if err := json.Unmarshal(data, &lock); err != nil {
		t.Fatal(err)
	}
	receipts := lock["receipts"].([]any)
	projections := receipts[0].(map[string]any)["projections"].([]any)
	for _, value := range projections {
		projection := value.(map[string]any)
		if projection["target"] != "PACKY-NOTICES.md" {
			delete(projection, "file_mode")
			break
		}
	}
	data, err = json.MarshalIndent(lock, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	data = append(data, '\n')
	if err := os.WriteFile(lockPath, data, 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := capabilitypack.LoadProjectInstallation(projectcontract.Files{}, project); err == nil || !strings.Contains(err.Error(), "invalid projection evidence") {
		t.Fatalf("load project lock without projection mode = %v", err)
	}
}

func TestProjectVerifyFailsCleanlyWhenContractIsAbsent(t *testing.T) {
	opts, _, _ := sandboxOptions(t)
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	opts.Getwd = func() (string, error) { return project, nil }

	out, err := executeCommand(t, NewRootCommand(opts), "verify")
	if err == nil || !strings.Contains(out, "project_contract_absent") || !strings.Contains(out, "packy install") {
		t.Fatalf("absent verification = %v\n%s", err, out)
	}
}

func TestProjectVerifyRejectsDuplicateNoticeContributions(t *testing.T) {
	opts, project := installSyntheticVerificationProject(t, testsupport.PortableAllSurfaces("verify-duplicate-notices"))
	noticesPath := filepath.Join(project, "PACKY-NOTICES.md")
	notices, err := os.ReadFile(noticesPath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(noticesPath, append(append([]byte(nil), notices...), notices...), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := executeCommand(t, NewRootCommand(opts), "verify", "--json")
	if err == nil || !strings.Contains(out, `"target":"PACKY-NOTICES.md"`) {
		t.Fatalf("duplicate notices verification = %v\n%s", err, out)
	}
}

func TestProjectVerifyRejectsChangedNoticeMode(t *testing.T) {
	opts, project := installSyntheticVerificationProject(t, testsupport.PortableAllSurfaces("verify-notice-mode"))
	noticesPath := filepath.Join(project, "PACKY-NOTICES.md")
	if err := os.Chmod(noticesPath, 0o600); err != nil {
		t.Fatal(err)
	}

	out, err := executeCommand(t, NewRootCommand(opts), "verify", "--json")
	if err == nil || !strings.Contains(out, `"target":"PACKY-NOTICES.md"`) {
		t.Fatalf("notice mode verification = %v\n%s", err, out)
	}
}

func TestProjectVerifyRedactsProjectRootFromInspectionErrors(t *testing.T) {
	opts, project := installSyntheticVerificationProject(t, testsupport.PortableAllSurfaces("verify-redaction"))
	target := syntheticProjectProjectionTarget(t, project)
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(target, 0o700); err != nil {
		t.Fatal(err)
	}

	out, err := executeCommand(t, NewRootCommand(opts), "verify", "--json")
	var report capabilitypack.ProjectVerificationReport
	decodeErr := json.Unmarshal([]byte(out), &report)
	if err == nil || decodeErr != nil || len(report.Findings) != 1 || strings.Contains(report.Findings[0].Detail, project) || !strings.Contains(report.Findings[0].Detail, "<project-root>") {
		t.Fatalf("redacted verification = %v\n%s", err, out)
	}
}
