package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
)

func TestIssue1044DeactivatedPackKeepsNoReceiptOrOwnershipAfterReload(t *testing.T) {
	alpha := testsupport.CapabilityRich("alpha")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, alpha)
	opts := fixture.options
	helper := filepath.Join(fixture.home, ".agents", "skills", "helper")
	receipts := func() []map[string]any {
		t.Helper()
		data, err := os.ReadFile(filepath.Join(fixture.home, ".packy", "packs.json"))
		if err != nil {
			t.Fatal(err)
		}
		var document struct {
			Receipts []map[string]any `json:"receipts"`
		}
		if err := json.Unmarshal(data, &document); err != nil {
			t.Fatal(err)
		}
		return document.Receipts
	}

	issue990Run(t, opts, "activate", alpha.ID(), "--surface", "agents", "--resource", "skill:helper", "--yes")
	issue1020Drift(t, helper)
	deactivate := []string{"deactivate", alpha.ID(), "--surface", "agents", "--yes"}
	if out, err := executeCommand(t, NewRootCommand(opts), deactivate...); err == nil || !strings.Contains(out, "preserved skill:helper") {
		t.Fatalf("deactivation did not preserve the drifted projection: err=%v\n%s", err, out)
	}
	if got := receipts(); len(got) != 1 || len(got[0]["projections"].([]any)) != 1 {
		t.Fatalf("blocked deactivation changed the receipt: %v", got)
	}

	issue990Run(t, opts, append(deactivate, "--force")...)
	issue990RequireAbsent(t, helper)
	if got := receipts(); len(got) != 0 {
		t.Fatalf("deactivated Pack keeps a receipt or ownership after reload: %v", got)
	}
	out := issue990Run(t, opts, "status", alpha.ID(), "--surface", "agents", "--json")
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateStructuredOutput(t, root, "pack-status.schema.json", []byte(out)); err != nil {
		t.Fatalf("status does not validate: %v\n%s", err, out)
	}
	var status struct {
		Entries []struct {
			Intent struct {
				State string `json:"state"`
			} `json:"intent"`
			LifecycleState string   `json:"lifecycle_state"`
			Blockers       []string `json:"blockers"`
		} `json:"entries"`
	}
	if err := json.Unmarshal([]byte(out), &status); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if len(status.Entries) != 1 || status.Entries[0].Intent.State != "absent" || status.Entries[0].LifecycleState != "inactive-clean" || len(status.Entries[0].Blockers) != 0 {
		t.Fatalf("status after reload = %+v", status)
	}
	if out := issue990Run(t, opts, deactivate...); !strings.Contains(out, "already inactive") {
		t.Fatalf("repeated deactivation is not converged:\n%s", out)
	}
}
