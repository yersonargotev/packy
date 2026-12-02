package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
)

type issue987Report struct {
	Report      string                                   `json:"report"`
	Blockers    []capabilitypack.ProjectInstallBlocker   `json:"blockers"`
	Projections []capabilitypack.ProjectProjectionStatus `json:"projections"`
	Checks      []struct {
		Code        string `json:"code"`
		Remediation string `json:"remediation"`
	} `json:"checks"`
}

func decodeIssue987Report(t *testing.T, out, report string) issue987Report {
	t.Helper()
	var document struct {
		issue987Report
		Preview *issue987Report `json:"preview"`
	}
	if err := json.Unmarshal([]byte(out), &document); err != nil {
		t.Fatalf("decode %s report: %v\n%s", report, err, out)
	}
	if document.Preview != nil {
		document.issue987Report = *document.Preview
	}
	if document.Report != report {
		t.Fatalf("no %s report in output:\n%s", report, out)
	}
	return document.issue987Report
}

func issue987RelinkOutside(t *testing.T, path string) {
	t.Helper()
	outside := filepath.Join(t.TempDir(), filepath.Base(path))
	if err := os.Rename(path, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Fatal(err)
	}
}

func TestIssue987DriftRemediationNamesTheUnsafePathRemoval(t *testing.T) {
	for _, tc := range []struct {
		name       string
		ownedDrift bool
		mutate     func(*testing.T, issue975Project) string
	}{
		{name: "safe drifted target", ownedDrift: true, mutate: func(t *testing.T, p issue975Project) string {
			p.driftSkill(t)
			return ""
		}},
		{name: "linked target", ownedDrift: true, mutate: func(t *testing.T, p issue975Project) string {
			issue987RelinkOutside(t, p.skill)
			return p.skill
		}},
		{name: "linked ancestor", mutate: func(t *testing.T, p issue975Project) string {
			ancestor := filepath.Dir(p.skill)
			issue987RelinkOutside(t, ancestor)
			return ancestor
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := installIssue975Project(t)
			link := tc.mutate(t, p)
			remediation := p.repairCommand()
			if link != "" {
				remediation = "remove the unsafe link or non-directory project path, then run " + p.repairCommand()
			}
			before := snapshotTree(t, p.project)

			out, err := p.run(t, "verify")
			if err == nil || !strings.Contains(out, "Finding: project_drift") || !strings.Contains(out, "Remediation: "+remediation+"\n") {
				t.Fatalf("verify does not name %q: %v\n%s", remediation, err, out)
			}

			out, err = p.run(t, "status", p.packID, "--surface", "agents", "--project", "--json")
			if err != nil {
				t.Fatalf("project status: %v\n%s", err, out)
			}
			var status capabilitypack.JSONProjectStatusReport
			if err := json.Unmarshal([]byte(out), &status); err != nil || len(status.Packs) != 1 {
				t.Fatalf("decode project status: %v\n%s", err, out)
			}
			pack := status.Packs[0]
			if pack.Installation != capabilitypack.ProjectInstallationDrifted || len(pack.Projections) != 1 || pack.Projections[0].Health != "drifted" {
				t.Fatalf("status installation = %q, projections = %#v", pack.Installation, pack.Projections)
			}
			if got := pack.PendingHumanActions; len(got) != 1 || got[0] != remediation {
				t.Fatalf("status pending human actions = %q, want [%q]", got, remediation)
			}
			assertIssue987DriftRemediation(t, "status", pack.Blockers, "project_drift", remediation)

			out, err = p.run(t, "audit", "--json")
			if err == nil {
				t.Fatalf("audit passed with a drifted projection:\n%s", out)
			}
			audit := decodeIssue987Report(t, out, "packy-audit")
			found := false
			for _, check := range audit.Checks {
				if check.Code == "project_drift" {
					found = true
					if check.Remediation != remediation {
						t.Fatalf("audit remediation = %q, want %q", check.Remediation, remediation)
					}
				}
			}
			if !found {
				t.Fatalf("audit reports no project_drift check:\n%s", out)
			}

			out, err = p.run(t, "uninstall", p.packID, "--surface", "agents", "--force", "--dry-run", "--json")
			uninstall := decodeIssue987Report(t, out, "project-uninstall-preview")
			if link == "" {
				if err != nil || len(uninstall.Blockers) != 0 {
					t.Fatalf("forced uninstall dry-run of safe drift: %v\n%s", err, out)
				}
			} else {
				if err == nil {
					t.Fatalf("forced uninstall dry-run accepted an unsafe path:\n%s", out)
				}
				assertIssue987DriftRemediation(t, "uninstall", uninstall.Blockers, "project_drift", remediation)
				assertIssue987DriftRemediation(t, "uninstall", uninstall.Blockers, "unsafe_path", "remove the unsafe link or non-directory project path before uninstalling")
			}

			out, err = p.run(t, "install", p.packID, "--surface", "agents", "--dry-run", "--json")
			if err == nil {
				t.Fatalf("install dry-run accepted a drifted projection:\n%s", out)
			}
			install := decodeIssue987Report(t, out, "project-install-preview")
			if tc.ownedDrift {
				assertIssue987DriftRemediation(t, "install", install.Blockers, "owned_drift", remediation)
			} else if slices.ContainsFunc(install.Blockers, func(blocker capabilitypack.ProjectInstallBlocker) bool { return blocker.Code == "owned_drift" }) {
				t.Fatalf("install reports owned_drift for unchanged bytes behind a linked ancestor: %#v", install.Blockers)
			}
			if snapshotTree(t, p.project) != before {
				t.Fatal("inspection or dry-run mutated the project")
			}

			if link != "" {
				if err := os.Remove(link); err != nil {
					t.Fatal(err)
				}
			}
			if out, err := p.run(t, strings.Fields(p.repairCommand())[1:]...); err != nil {
				t.Fatalf("named repair command failed: %v\n%s", err, out)
			}
			p.assertVerifyPasses(t)
		})
	}
}

func assertIssue987DriftRemediation(t *testing.T, surface string, blockers []capabilitypack.ProjectInstallBlocker, code, remediation string) {
	t.Helper()
	found := false
	for _, blocker := range blockers {
		if blocker.Code == code {
			found = true
			if blocker.Remediation != remediation {
				t.Fatalf("%s %s remediation = %q, want %q", surface, code, blocker.Remediation, remediation)
			}
		}
	}
	if !found {
		t.Fatalf("%s reports no %s blocker: %#v", surface, code, blockers)
	}
}
