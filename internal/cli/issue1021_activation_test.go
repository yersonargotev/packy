package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func issue1021ContractDiff(t *testing.T, opts Options, args ...string) map[string][]string {
	t.Helper()
	out := issue990Run(t, opts, append(args, "--dry-run", "--json")...)
	var report struct {
		ContractDiff map[string]any `json:"contract_diff"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("decode %v: %v\n%s", args, err, out)
	}
	diff := map[string][]string{}
	for _, category := range []string{"added", "changed", "removed", "retained"} {
		values, _ := report.ContractDiff[category].([]any)
		diff[category] = []string{}
		for _, value := range values {
			diff[category] = append(diff[category], value.(string))
		}
	}
	return diff
}

func TestIssue1021AdditiveActivationRetainsActiveResources(t *testing.T) {
	alpha := testsupport.CapabilityRich("alpha")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha)
	opts := fixture.options
	first := []string{"activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper"}
	active := issue1021ContractDiff(t, opts, first...)["added"]
	issue990Run(t, opts, append(first, "--yes")...)

	additive := []string{"activate", alpha.ID(), "--surface", "agents", "--resource", "skill:workflow"}
	diff := issue1021ContractDiff(t, opts, additive...)
	for _, resource := range active {
		if slices.Contains(diff["added"], resource) || !slices.Contains(diff["retained"], resource) {
			t.Fatalf("already active %s is not reported as retained: %v", resource, diff)
		}
	}
	if !slices.Contains(diff["added"], "skill:workflow") {
		t.Fatalf("new resource is not reported as added: %v", diff)
	}
	verbose := issue990Run(t, opts, append(additive, "--dry-run", "--verbose")...)
	want := "Contract diff: added=" + strings.Join(diff["added"], ", ") + " changed=none removed=none retained=" + strings.Join(diff["retained"], ", ")
	if !strings.Contains(verbose, want) {
		t.Fatalf("text contract diff disagrees with JSON; want %q in:\n%s", want, verbose)
	}
}

func TestIssue1021UnmanagedTargetBlockerNamesTargetAndRemediation(t *testing.T) {
	instructionBlock := func(body string) string {
		return "<!-- packy:claude:start -->\n<!-- contributor:pack:alpha:guidance -->\n" + body + "<!-- /contributor:pack:alpha:guidance -->\n<!-- packy:claude:end -->\n"
	}
	cases := []struct {
		name, surface, resource, projection, target, content string
		want                                                 func(target string) string
	}{
		{
			name: "skill", surface: "agents", resource: "skill:helper", projection: "skill:helper",
			target: filepath.Join(".agents", "skills", "helper", "SKILL.md"), content: "---\nname: helper\ndescription: Mine.\n---\n",
			want: func(target string) string {
				return "projection is unmanaged or drifted; preserving existing agents content at " + filepath.Dir(target) + "; move or remove it, then activate again"
			},
		},
		{
			name: "drifted instruction", surface: "claude", resource: "instruction:guidance", projection: "instruction:alpha:guidance",
			target: filepath.Join(".claude", "CLAUDE.md"), content: instructionBlock("Mine.\n"),
			want: func(target string) string {
				return "projection is unmanaged or drifted; preserving existing claude content at " + target + "; remove its Packy contribution, then activate again"
			},
		},
		{
			name: "interrupted instruction", surface: "claude", resource: "instruction:guidance", projection: "instruction:alpha:guidance",
			target: filepath.Join(".claude", "CLAUDE.md"), content: instructionBlock("# Alpha capabilities\n\nSynthetic capability-rich guidance.\n"),
			want: func(target string) string {
				return "projection is unmanaged; preserving existing claude content at " + target + "; if an interrupted Apply left it, remove its Packy contribution from " + target + " and activate again"
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			alpha := testsupport.CapabilityRich("alpha")
			fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha)
			target := filepath.Join(fixture.home, tc.target)
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte(tc.content), 0o644); err != nil {
				t.Fatal(err)
			}

			out, err := executeCommand(t, NewRootCommand(fixture.options), "activate", alpha.ID(), "--surface", tc.surface, "--resource", tc.resource, "--yes")
			want := "Blocker: ownership " + tc.projection + " — " + tc.want(target) + "\n"
			if err == nil || !strings.Contains(out, want) {
				t.Fatalf("activation did not block with %q: err=%v\n%s", want, err, out)
			}
		})
	}
}
