package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/platform/githubfake"
	"github.com/yersonargotev/packy/internal/tui"
)

func TestProjectInstallRestoresAnApplyKilledBySIGKILL(t *testing.T) {
	transport := builtIssue929Transport(t)
	commit := strings.Repeat("d", 40)
	fixtures := t.TempDir()
	dist := buildIssue929Dist(t, transport, issue929OfficialCatalog, commit, githubfake.Pack{ID: "fixture", Version: "1.0.0"})
	if err := githubfake.Publish(fixtures, issue929OfficialCatalog, commit, dist); err != nil {
		t.Fatal(err)
	}
	environment := startIssue929GitHub(t, fixtures)
	if out, err := runIssue929(t, transport, environment, "catalog", "refresh"); err != nil {
		t.Fatalf("catalog refresh: %v\n%s", err, out)
	}
	install := []string{"install", "fixture", "--surface", "agents", "--yes"}
	abandoned := writeInterruptedInstallJournal(t, filepath.Join(issue929Home(t, environment), ".packy"), t.TempDir(), "fixture", []byte("{}\n"))

	var project string
	for attempt := 1; ; attempt++ {
		project = t.TempDir()
		writeTestGitWorktree(t, project)
		killAtFirstProjection(t, transport, environment, project, filepath.Join(project, ".agents", "skills", "fixture"), install...)
		if _, err := os.Lstat(filepath.Join(project, "packy.lock.json")); errors.Is(err, fs.ErrNotExist) {
			t.Logf("SIGKILL on attempt %d left %v", attempt, slices.Sorted(maps.Keys(projectTreeFiles(t, project))))
			break
		}
		if attempt == 50 {
			t.Fatal("every SIGKILL landed after the project lock was published")
		}
	}
	residue := projectTreeFiles(t, project)
	root, err := filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(root))
	journal := filepath.Join(issue929Home(t, environment), ".packy", "projects", hex.EncodeToString(digest[:]), "apply-journal")
	if _, err := os.Lstat(journal); err != nil {
		t.Fatalf("SIGKILL left no journal for the project: %v", err)
	}

	out, err := runIssue929At(t, transport, environment, project, "status", "--project")
	if !issue929Exit(err, 1) || !strings.Contains(out, "Installation: interrupted") || !strings.Contains(out, "project_apply_interrupted") || !strings.Contains(out, capabilitypack.ProjectApplyInterruptedRemediation) {
		t.Fatalf("status --project after SIGKILL: %v\n%s", err, out)
	}
	out, err = runIssue929At(t, transport, environment, project, "status", "--project", "--json")
	var failure struct {
		Report string `json:"report"`
		Error  struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if !issue929Exit(err, 1) || json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &failure) != nil || failure.Report != "project-lifecycle-failure" || failure.Error.Code != "project_apply_interrupted" || !strings.Contains(failure.Error.Message, capabilitypack.ProjectApplyInterruptedRemediation) {
		t.Fatalf("status --project --json after SIGKILL: %v\n%s", err, out)
	}
	if out, err := runIssue929At(t, transport, environment, project, "install", "fixture", "--surface", "agents", "--dry-run"); err == nil || !strings.Contains(out, "interrupted") {
		t.Fatalf("install --dry-run after SIGKILL: %v\n%s", err, out)
	}
	if differences := diffTreeFiles(residue, projectTreeFiles(t, project)); len(differences) > 0 {
		t.Fatalf("read-only commands changed the interrupted project: %v", differences)
	}

	out, err = runIssue929At(t, transport, environment, project, install...)
	if err != nil || !strings.Contains(out, "Restored an interrupted install of fixture in project") {
		t.Fatalf("install after SIGKILL: %v\n%s", err, out)
	}
	out, err = runIssue929At(t, transport, environment, project, "status", "--project", "--require", "installed")
	if err != nil || !strings.Contains(out, "Installation: installed") {
		t.Fatalf("status after recovery: %v\n%s", err, out)
	}
	if out, err := runIssue929At(t, transport, environment, project, install...); err != nil || strings.Contains(out, "interrupted") {
		t.Fatalf("second install after recovery: %v\n%s", err, out)
	}
	if _, err := os.Lstat(journal); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("journal remains after recovery: %s %v", journal, err)
	}
	if _, err := os.Lstat(abandoned); err != nil {
		t.Fatalf("the abandoned project's journal is gone: %v", err)
	}
}

func TestProjectUninstallRecoversAnInterruptedApplyBeforeItPreviews(t *testing.T) {
	transport := builtIssue929Transport(t)
	commit := strings.Repeat("e", 40)
	fixtures := t.TempDir()
	dist := buildIssue929Dist(t, transport, issue929OfficialCatalog, commit, githubfake.Pack{ID: "fixture", Version: "1.0.0"}, githubfake.Pack{ID: "second", Version: "1.0.0"})
	if err := githubfake.Publish(fixtures, issue929OfficialCatalog, commit, dist); err != nil {
		t.Fatal(err)
	}
	environment := startIssue929GitHub(t, fixtures)
	if out, err := runIssue929(t, transport, environment, "catalog", "refresh"); err != nil {
		t.Fatalf("catalog refresh: %v\n%s", err, out)
	}
	journals := filepath.Join(issue929Home(t, environment), ".packy", "projects", "*", "apply-journal")

	var project string
	for attempt := 1; ; attempt++ {
		project = t.TempDir()
		writeTestGitWorktree(t, project)
		if out, err := runIssue929At(t, transport, environment, project, "install", "fixture", "--surface", "agents", "--yes"); err != nil {
			t.Fatalf("install fixture: %v\n%s", err, out)
		}
		killAtFirstProjection(t, transport, environment, project, filepath.Join(project, ".agents", "skills", "second"), "install", "second", "--surface", "agents", "--yes")
		if pending, err := filepath.Glob(journals); err == nil && len(pending) == 1 {
			break
		}
		if attempt == 50 {
			t.Fatal("no SIGKILL landed while the install of second had a journal")
		}
	}

	out, err := runIssue929At(t, transport, environment, project, "uninstall", "fixture", "--yes")
	if err != nil || !strings.Contains(out, "Restored an interrupted install of second in project") {
		t.Fatalf("uninstall after SIGKILL: %v\n%s", err, out)
	}
	if pending, err := filepath.Glob(journals); err != nil || len(pending) != 0 {
		t.Fatalf("journal remains after recovery: %v %v", pending, err)
	}
	for _, path := range []string{".agents/skills/fixture", ".agents/skills/second", "packy.json", "packy.lock.json"} {
		if _, err := os.Lstat(filepath.Join(project, path)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s remains after recovery and uninstall: %v", path, err)
		}
	}
}

func TestTUIBackendShowsAnInterruptedProjectAndRecoversItOnAProjectAction(t *testing.T) {
	pack := testsupport.PortableAllSurfaces("tui-interrupted")
	packID := pack.Manifest().ID
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, pack)
	opts := fixture.options
	project, err := opts.Getwd()
	if err == nil {
		project, err = filepath.EvalSymlinks(project)
	}
	if err != nil {
		t.Fatal(err)
	}
	manifest := []byte("{}\n")
	if err := os.WriteFile(filepath.Join(project, "packy.json"), manifest, 0o644); err != nil {
		t.Fatal(err)
	}
	journal := writeInterruptedInstallJournal(t, filepath.Join(fixture.home, ".packy"), project, packID, manifest)
	backend := newTUIBackend(app.New(opts))

	dashboard, err := backend.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	interruption := dashboard.Project.Interruption
	if !dashboard.Project.Available || dashboard.Project.Root != project || interruption.Code != "project_apply_interrupted" || interruption.Remediation != capabilitypack.ProjectApplyInterruptedRemediation || !strings.Contains(interruption.Cause, packID) || findTUIPack(dashboard.Project.Packs, packID).ID == "" || len(dashboard.Setup.Blockers) != 0 {
		t.Fatalf("dashboard does not show the interrupted project: %#v %#v", dashboard.Project, dashboard.Setup)
	}

	preview, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "install", PackID: packID, Surface: "agents", Scope: "project", ProjectRoot: project, Selection: tui.Selection{Mode: "all"}})
	if err != nil || preview.Recovery != "Restored an interrupted install of "+packID+" in project" {
		t.Fatalf("project install preview did not recover: %#v %v", preview, err)
	}
	if _, err := os.Lstat(filepath.Dir(journal)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("journal remains after recovery: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(project, "packy.json")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("recovery kept the interrupted manifest: %v", err)
	}
	if dashboard, err := backend.Load(context.Background()); err != nil || dashboard.Project.Interruption.Code != "" {
		t.Fatalf("dashboard after recovery: %#v %v", dashboard.Project, err)
	}
}

// writeInterruptedInstallJournal leaves the journal of a first install killed
// after it wrote packy.json and before it published the lock.
func writeInterruptedInstallJournal(t *testing.T, packyHome, project, packID string, manifest []byte) string {
	t.Helper()
	digest := sha256.Sum256([]byte(project))
	fingerprint := func(data []byte) string {
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	path := filepath.Join(packyHome, "projects", hex.EncodeToString(digest[:]), "apply-journal", "journal.json")
	data, err := json.Marshal(map[string]any{
		"schema_version": 1, "operation": "install", "pack_id": packID, "commit_target": "packy.lock.json",
		"images": []map[string]string{
			{"id": "project-contract:manifest", "target": "packy.json", "kind": "restore-file", "before": "missing", "written": fingerprint(manifest)},
			{"id": "project-contract:lock", "target": "packy.lock.json", "kind": "restore-file", "before": "missing", "written": fingerprint([]byte("lock"))},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// killAtFirstProjection runs binary with args in project and sends it SIGKILL
// as soon as target appears; the command may finish before the signal lands.
func killAtFirstProjection(t *testing.T, binary string, environment []string, project, target string, args ...string) {
	t.Helper()
	command := exec.Command(binary, args...)
	command.Dir, command.Env = project, environment
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- command.Wait() }()
	deadline := time.Now().Add(time.Minute)
	for {
		if _, err := os.Lstat(target); err == nil || time.Now().After(deadline) {
			if err := command.Process.Signal(syscall.SIGKILL); err != nil && !errors.Is(err, os.ErrProcessDone) {
				t.Fatal(err)
			}
			<-exited
			if err != nil {
				t.Fatalf("%v did not write %s: %v\n%s", args, target, err, output.String())
			}
			return
		}
		select {
		case err := <-exited:
			if _, statErr := os.Lstat(target); statErr != nil {
				t.Fatalf("%v exited before it wrote %s: %v\n%s", args, target, err, output.String())
			}
			return
		case <-time.After(time.Millisecond):
		}
	}
}

func projectTreeFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		files[filepath.ToSlash(relative)] = info.Mode().String() + ":" + string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func diffTreeFiles(want, got map[string]string) []string {
	var differences []string
	for path, content := range want {
		if got[path] != content {
			differences = append(differences, "changed or missing "+path)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			differences = append(differences, "unexpected "+path)
		}
	}
	return differences
}
