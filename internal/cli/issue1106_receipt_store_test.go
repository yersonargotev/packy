package cli

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/pack/testsupport"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestIssue1106GlobalLifecycleKeepsReceiptsInTheInjectedStore(t *testing.T) {
	synthetic := testsupport.SkillVariants("issue1106-pack")
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, synthetic)
	receipts := receipt.NewMemoryActivationStore()
	fixture.options.Receipts = receipts
	layout := newCLITestFixture(t, fixture.options)

	if output, err := executeCommand(t, NewRootCommand(fixture.options), "activate", synthetic.ID(), "--surface", "agents"); err != nil {
		t.Fatalf("activate: %v\n%s", err, output)
	}
	state, err := receipts.LoadSnapshot(context.Background(), pack.SurfaceAgents)
	if err != nil || len(state.Intents) != 1 || state.Intents[0].PackID != synthetic.ID() || len(state.Ownership) == 0 {
		t.Fatalf("injected receipts after activation = %+v, %v", state, err)
	}
	if _, err := os.Stat(layout.packState.File()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("activation wrote Packy Home receipts on disk: %v", err)
	}

	if output, err := executeCommand(t, NewRootCommand(fixture.options), "deactivate", synthetic.ID(), "--surface", "agents"); err != nil {
		t.Fatalf("deactivate: %v\n%s", err, output)
	}
	state, err = receipts.LoadSnapshot(context.Background(), pack.SurfaceAgents)
	if err != nil || len(state.Intents) != 0 || len(state.Ownership) != 0 {
		t.Fatalf("injected receipts after deactivation = %+v, %v", state, err)
	}
	if _, err := os.Stat(layout.packState.File()); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("deactivation wrote Packy Home receipts on disk: %v", err)
	}
}
