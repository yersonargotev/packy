package cli

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/platform/githubfake"
	"github.com/yersonargotev/packy/internal/platform/testprocess"
)

func TestIssue1085CatalogRemoveOfAnUnregisteredCatalogIsUnknownCatalog(t *testing.T) {
	stdout, stderr, status := runIssue985(t, issue985Catalogs(t), "catalog", "remove", "nobody/none", "--json")
	if status != 1 || stderr != "catalog nobody/none is not registered\n" {
		t.Fatalf("catalog remove --json: status=%d stderr=%q stdout=%s", status, stderr, stdout)
	}
	if document := issue985Document(t, stdout, "command-failure.schema.json"); document != `{"schema_version":1,"report":"command-failure","command":"catalog remove","error":{"code":"unknown_catalog","message":"catalog nobody/none is not registered"}}` {
		t.Fatalf("command-failure = %s", document)
	}
	stdout, stderr, status = runIssue985(t, issue985Catalogs(t), "catalog", "remove", issue929OfficialCatalog, "--json")
	if status != 1 || stderr != "catalog yersonargotev/packy-catalog is built in and cannot be removed\n" {
		t.Fatalf("catalog remove official --json: status=%d stderr=%q stdout=%s", status, stderr, stdout)
	}
	if document := issue985Document(t, stdout, "command-failure.schema.json"); document != `{"schema_version":1,"report":"command-failure","command":"catalog remove","error":{"code":"invalid_arguments","message":"catalog yersonargotev/packy-catalog is built in and cannot be removed"}}` {
		t.Fatalf("command-failure = %s", document)
	}
}

func TestIssue1085CatalogRefreshOfAnUnregisteredCatalogIsUnknownCatalog(t *testing.T) {
	const message = "catalog nobody/packs is not registered; run `packy catalog list` to see registered catalogs, or `packy catalog add nobody/packs` to register it"
	stdout, stderr, status := runIssue985(t, issue985Catalogs(t), "catalog", "refresh", "nobody/packs", "--json")
	if status != 1 || stderr != message+"\n" {
		t.Fatalf("catalog refresh --json: status=%d stderr=%q stdout=%s", status, stderr, stdout)
	}
	if document := issue985Document(t, stdout, "catalog-refresh.schema.json"); document != `{"schema_version":3,"report":"catalog-refresh","catalogs":[{"repository":"nobody/packs","result":"failed","snapshot_id":null,"error":{"code":"unknown_catalog","message":"`+message+`"}}]}` {
		t.Fatalf("catalog-refresh = %s", document)
	}
}

func TestIssue1085ExportWithoutARequiredFlagIsAUsageError(t *testing.T) {
	for name, test := range map[string]struct {
		args    []string
		message string
	}{
		"no --output":  {[]string{"export", "issue1085", "--surface", "agents"}, `required flag(s) "output" not set`},
		"no --surface": {[]string{"export", "issue1085", "--output", filepath.Join(t.TempDir(), "plugin")}, `required flag(s) "surface" not set`},
		"neither":      {[]string{"export", "issue1085"}, `required flag(s) "output", "surface" not set`},
	} {
		t.Run(name, func(t *testing.T) {
			stdout, stderr, status := runIssue985(t, bareOptions(t), append(test.args, "--json")...)
			if status != 1 || stderr != test.message+"\n" {
				t.Fatalf("export --json: status=%d stderr=%q stdout=%s", status, stderr, stdout)
			}
			if document := issue985Document(t, stdout, "command-failure.schema.json"); document != `{"schema_version":1,"report":"command-failure","command":"export","error":{"code":"usage_error","message":`+strconv.Quote(test.message)+`}}` {
				t.Fatalf("command-failure = %s", document)
			}
		})
	}
}

func TestIssue1085ExportRejectsAnInvalidFlagValue(t *testing.T) {
	for name, test := range map[string]struct {
		args    []string
		message string
	}{
		"unknown surface": {[]string{"--surface", "codex", "--output", "plugin"}, "--surface must be agents or claude"},
		"empty output":    {[]string{"--surface", "agents", "--output", ""}, "--output must name a new or empty directory"},
	} {
		t.Run(name, func(t *testing.T) {
			args := append(append([]string{"export", "issue1085"}, test.args...), "--json")
			stdout, stderr, status := runIssue985(t, bareOptions(t), args...)
			if status != 1 || stderr != test.message+"\n" {
				t.Fatalf("export --json: status=%d stderr=%q stdout=%s", status, stderr, stdout)
			}
			if document := issue985Document(t, stdout, "plugin-export.schema.json"); document != `{"schema_version":1,"report":"plugin-export","result":"failed","error":{"code":"invalid_arguments","message":"`+test.message+`"}}` {
				t.Fatalf("plugin-export = %s", document)
			}
		})
	}
}

func TestIssue1085ExportIntoANonEmptyDirectoryNamesTheRemediation(t *testing.T) {
	binary := builtPackyExecutable(t)
	assets := pluginExportAssets(t, pluginExportProject(t, nil), strings.Repeat("a", 40))
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(parent, "plugin")
	if err := os.Mkdir(output, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, "kept.txt"), []byte("caller content\n"), 0644); err != nil {
		t.Fatal(err)
	}
	message := "export output directory " + output + " is not empty; choose a new or empty directory, or remove its contents"
	for _, jsonOutput := range []bool{false, true} {
		args := []string{"catalog", "candidate", "--snapshot", assets, "--workspace", filepath.Join(t.TempDir(), "candidate"), "--", "export", "reviewed", "--surface", "agents", "--output", output}
		if jsonOutput {
			args = append(args, "--json")
		}
		stdout, stderr, err := runSkillAccessCLI(t, binary, t.TempDir(), testprocess.Env(t, "PATH="+t.TempDir()), args...)
		var exit *exec.ExitError
		lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
		if !errors.As(err, &exit) || exit.ExitCode() != 1 || lines[len(lines)-1] != message {
			t.Fatalf("export --json=%t: %v stderr=%q stdout=%s", jsonOutput, err, stderr, stdout)
		}
		if !jsonOutput {
			if len(stdout) != 0 {
				t.Fatalf("text export wrote stdout %q", stdout)
			}
			continue
		}
		want, err := json.Marshal(pluginExportReport{SchemaVersion: 1, Report: "plugin-export", Result: "failed", Error: &failurecode.Error{Code: failurecode.ExportFailed, Message: message}})
		if err != nil {
			t.Fatal(err)
		}
		if document := issue985Document(t, string(stdout), "plugin-export.schema.json"); document != string(want) {
			t.Fatalf("plugin-export = %s, want %s", document, want)
		}
	}
	entries, err := os.ReadDir(output)
	if err != nil || len(entries) != 1 || entries[0].Name() != "kept.txt" {
		t.Fatalf("refused export changed the output: %v, %v", entries, err)
	}
}

func TestIssue1085CandidateExportWithoutOutputIsAUsageError(t *testing.T) {
	binary := builtPackyExecutable(t)
	assets := pluginExportAssets(t, pluginExportProject(t, nil), strings.Repeat("a", 40))
	output, stderr, err := runSkillAccessCLI(t, binary, t.TempDir(), testprocess.Env(t, "PATH="+t.TempDir()), "catalog", "candidate", "--snapshot", assets, "--workspace", filepath.Join(t.TempDir(), "candidate"), "--", "export", "reviewed", "--surface", "agents", "--json")
	var exit *exec.ExitError
	lines := strings.Split(strings.TrimSuffix(stderr, "\n"), "\n")
	if !errors.As(err, &exit) || exit.ExitCode() != 1 || lines[len(lines)-1] != `required flag(s) "output" not set` {
		t.Fatalf("candidate export: %v stderr=%q stdout=%s", err, stderr, output)
	}
	if document := issue985Document(t, string(output), "command-failure.schema.json"); document != `{"schema_version":1,"report":"command-failure","command":"catalog candidate export","error":{"code":"usage_error","message":"required flag(s) \"output\" not set"}}` {
		t.Fatalf("command-failure = %s", document)
	}
}

func TestIssue1085CatalogAddOfAnInaccessibleRepositoryHidesTheTokenLookup(t *testing.T) {
	transport := builtIssue929Transport(t)
	issue929Dists.root = t.TempDir()
	issue929Dists.built.Clear()
	_, environment, _ := startIssue937(t, transport, githubfake.Repository{})
	gh := t.TempDir()
	called := filepath.Join(t.TempDir(), "gh-called")
	if err := os.WriteFile(filepath.Join(gh, "gh"), []byte("#!/bin/sh\n: > '"+called+"'\necho 'no oauth token found' >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	environment = issue929Setenv(environment, "PATH="+gh)
	want := "packy catalog add: repository nobody/does-not-exist was not found or is not accessible; if it is private, set GH_TOKEN or GITHUB_TOKEN, or sign in with `gh auth login`; see https://github.com/yersonargotev/packy/blob/main/docs/private-catalogs.md\n"
	if out := assertIssue929RefusedRegistration(t, transport, environment, "nobody/does-not-exist", want); out != want {
		t.Fatalf("catalog add = %q, want %q", out, want)
	}
	if _, err := os.Stat(called); err != nil {
		t.Fatalf("catalog add did not ask gh for a token: %v", err)
	}
	if message := issue979FailureMessage(t, transport, environment, "catalog", "add", "nobody/does-not-exist", "--json"); message+"\n" != want {
		t.Fatalf("catalog add --json message = %q, want %q", message, want)
	}
}
