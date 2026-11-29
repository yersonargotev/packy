package cli

import (
	"encoding/json"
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
