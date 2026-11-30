package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

type issue1012Host struct {
	issue1007Host
	home    string
	project string
}

func newIssue1012Host(t *testing.T, packs ...testsupport.Fixture) issue1012Host {
	t.Helper()
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, packs...)
	if fixture.options.SurfaceAdapters != nil || fixture.options.ClaudeAuthorization != nil {
		t.Fatal("issue 1012 tests require the production surface adapters")
	}
	project, err := fixture.options.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return issue1012Host{issue1007Host: issue1007Host{options: fixture.options, packID: packs[0].Manifest().ID}, home: fixture.home, project: project}
}

type issue1012Preview struct {
	ProjectionRevision string `json:"projection_revision"`
	CurrentEvidence    struct {
		State string `json:"state"`
	} `json:"current_evidence"`
}

func (h issue1012Host) preview(t *testing.T, args ...string) issue1012Preview {
	t.Helper()
	out := h.mustRun(t, append([]string{"check", h.packID, "--dry-run", "--json"}, args...)...)
	var preview issue1012Preview
	if err := json.Unmarshal([]byte(out), &preview); err != nil {
		t.Fatalf("decode controlled-check preview: %v\n%s", err, out)
	}
	return preview
}

func issue1012Replace(t *testing.T, path, old, next string) {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), old) {
		t.Fatalf("%s does not contain %q:\n%s", path, old, data)
	}
	writeAuthoringFile(t, path, strings.Replace(string(data), old, next, 1))
}

type issue1012Case struct {
	name        string
	surface     string
	project     bool
	resources   []string
	afterRecord func(t *testing.T, h issue1012Host)
}

func (c issue1012Case) scopeArgs() []string {
	args := []string{"--surface", c.surface}
	if c.project {
		args = append(args, "--project")
	}
	return args
}

func (c issue1012Case) setUp(t *testing.T) issue1012Host {
	t.Helper()
	h := newIssue1012Host(t, testsupport.CapabilityRich("issue1012-checked"), testsupport.SkillVariants("issue1012-skill"), testsupport.PortableAllSurfaces("issue1012-guidance"), testsupport.AllKindVariants("issue1012-variants"))
	verb := "activate"
	if c.project {
		verb = "install"
	}
	args := []string{verb, h.packID, "--surface", c.surface}
	for _, resource := range c.resources {
		args = append(args, "--resource", resource)
	}
	h.mustRun(t, append(args, "--yes")...)
	h.mustRun(t, append(append([]string{"check", h.packID}, c.scopeArgs()...), "--result", "positive")...)
	if out := h.mustRun(t, append(append([]string{"status", h.packID}, c.scopeArgs()...), "--json")...); !strings.Contains(out, `"controlled_check":{"state":"current"`) {
		t.Fatalf("status does not report recorded evidence as current:\n%s", out)
	}
	return h
}

func issue1012OtherPack(id, surface string, project bool, extra ...string) func(*testing.T, issue1012Host) {
	return func(t *testing.T, h issue1012Host) {
		verb := "activate"
		if project {
			verb = "install"
		}
		h.mustRun(t, append([]string{verb, id, "--surface", surface, "--yes"}, extra...)...)
	}
}

func TestIssue1012UnrelatedSurfaceChangesKeepControlledCheckCurrent(t *testing.T) {
	for _, c := range []issue1012Case{
		{name: "agents-other-pack-skill", surface: "agents", resources: []string{"skill:helper"}, afterRecord: issue1012OtherPack("issue1012-skill", "agents", false)},
		{name: "agents-user-skill-directory", surface: "agents", resources: []string{"skill:helper"}, afterRecord: func(t *testing.T, h issue1012Host) {
			writeAuthoringFile(t, filepath.Join(h.home, ".agents", "skills", "user-notes", "SKILL.md"), "---\nname: user-notes\ndescription: Unmanaged user skill.\n---\n\nUser content.\n")
		}},
		{name: "claude-other-pack-skill", surface: "claude", resources: []string{"skill:helper", "instruction:guidance"}, afterRecord: issue1012OtherPack("issue1012-skill", "claude", false)},
		{name: "claude-other-pack-instruction", surface: "claude", resources: []string{"skill:helper", "instruction:guidance"}, afterRecord: issue1012OtherPack("issue1012-variants", "claude", false, "--resource", "instruction:sample-instruction")},
		{name: "claude-user-instructions-edit", surface: "claude", resources: []string{"skill:helper", "instruction:guidance"}, afterRecord: func(t *testing.T, h issue1012Host) {
			appendTestFile(t, filepath.Join(h.home, ".claude", "CLAUDE.md"), "\n# User notes\n\nUnmanaged user guidance.\n")
		}},
		{name: "project-agents-other-pack", surface: "agents", project: true, resources: []string{"skill:helper"}, afterRecord: issue1012OtherPack("issue1012-guidance", "agents", true)},
		{name: "project-agents-user-skill-directory", surface: "agents", project: true, resources: []string{"skill:helper"}, afterRecord: func(t *testing.T, h issue1012Host) {
			writeAuthoringFile(t, filepath.Join(h.project, ".agents", "skills", "user-notes", "SKILL.md"), "---\nname: user-notes\ndescription: Unmanaged user skill.\n---\n\nUser content.\n")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := c.setUp(t)
			before := h.preview(t, c.scopeArgs()...)
			if before.CurrentEvidence.State != "current" {
				t.Fatalf("recorded evidence is %q before the unrelated change", before.CurrentEvidence.State)
			}
			c.afterRecord(t, h)
			after := h.preview(t, c.scopeArgs()...)
			if after.CurrentEvidence.State != "current" || after.ProjectionRevision != before.ProjectionRevision {
				t.Fatalf("unrelated change invalidated evidence: state=%q projection_revision %s -> %s", after.CurrentEvidence.State, before.ProjectionRevision, after.ProjectionRevision)
			}
			out := h.mustRun(t, append(append([]string{"status", h.packID}, c.scopeArgs()...), "--require", "usable", "--json")...)
			for _, want := range []string{`"authorized":"true"`, `"usable":"true"`, `"reason":"authorization-inferred"`} {
				if !strings.Contains(out, want) {
					t.Fatalf("status --require usable omitted %s:\n%s", want, out)
				}
			}
		})
	}
}

func TestIssue1012OwnProjectionDriftTurnsControlledCheckStale(t *testing.T) {
	for _, c := range []issue1012Case{
		{name: "agents-skill-file", surface: "agents", resources: []string{"skill:helper"}, afterRecord: func(t *testing.T, h issue1012Host) {
			appendTestFile(t, filepath.Join(h.home, ".agents", "skills", "helper", "SKILL.md"), "\nLocally edited.\n")
		}},
		{name: "claude-instruction-contribution", surface: "claude", resources: []string{"skill:helper", "instruction:guidance"}, afterRecord: func(t *testing.T, h issue1012Host) {
			issue1012Replace(t, filepath.Join(h.home, ".claude", "CLAUDE.md"), "Synthetic capability-rich guidance.", "Locally edited guidance.")
		}},
		{name: "project-agents-skill-file", surface: "agents", project: true, resources: []string{"skill:helper"}, afterRecord: func(t *testing.T, h issue1012Host) {
			appendTestFile(t, filepath.Join(h.project, ".agents", "skills", "helper", "SKILL.md"), "\nLocally edited.\n")
		}},
		{name: "agents-skill-removed", surface: "agents", resources: []string{"skill:helper"}, afterRecord: func(t *testing.T, h issue1012Host) {
			if err := os.RemoveAll(filepath.Join(h.home, ".agents", "skills", "helper")); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "agents-shadowing-skill", surface: "agents", resources: []string{"skill:helper"}, afterRecord: func(t *testing.T, h issue1012Host) {
			writeAuthoringFile(t, filepath.Join(h.project, ".agents", "skills", "helper", "SKILL.md"), "---\nname: helper\ndescription: Shadowing user skill.\n---\n\nShadow content.\n")
		}},
		{name: "project-agents-shadowing-skill", surface: "agents", project: true, resources: []string{"skill:helper"}, afterRecord: func(t *testing.T, h issue1012Host) {
			writeAuthoringFile(t, filepath.Join(h.home, ".agents", "skills", "helper", "SKILL.md"), "---\nname: helper\ndescription: Shadowing user skill.\n---\n\nShadow content.\n")
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := c.setUp(t)
			before := h.preview(t, c.scopeArgs()...)
			c.afterRecord(t, h)
			after := h.preview(t, c.scopeArgs()...)
			if after.CurrentEvidence.State != "stale" || after.ProjectionRevision == before.ProjectionRevision {
				t.Fatalf("own projection drift kept evidence: state=%q projection_revision %s -> %s", after.CurrentEvidence.State, before.ProjectionRevision, after.ProjectionRevision)
			}
			if status, out := h.run(t, append(append([]string{"status", h.packID}, c.scopeArgs()...), "--require", "usable")...); status == 0 {
				t.Fatalf("status --require usable passed after own projection drift:\n%s", out)
			}
		})
	}
}
