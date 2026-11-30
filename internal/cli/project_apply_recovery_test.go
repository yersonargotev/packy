package cli

import (
	"bytes"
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

	"github.com/yersonargotev/packy/internal/githubfake"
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

	out, err := runIssue929At(t, transport, environment, project, "status", "--project")
	if !issue929Exit(err, 1) || !strings.Contains(out, "Installation: interrupted") || !strings.Contains(out, "project_apply_interrupted") || !strings.Contains(out, "re-run any project command") {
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
	if !issue929Exit(err, 1) || json.Unmarshal([]byte(strings.SplitN(out, "\n", 2)[0]), &failure) != nil || failure.Report != "project-lifecycle-failure" || failure.Error.Code != "project_apply_interrupted" || !strings.Contains(failure.Error.Message, "re-run any project command") {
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
	journals, err := filepath.Glob(filepath.Join(issue929Home(t, environment), ".packy", "projects", "*", "apply-journal"))
	if err != nil || len(journals) != 0 {
		t.Fatalf("journal remains after recovery: %v %v", journals, err)
	}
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
		default:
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
