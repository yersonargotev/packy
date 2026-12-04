package cli

import (
	"testing"

	"github.com/yersonargotev/packy/internal/app"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/platform/workstation"
	"github.com/yersonargotev/packy/internal/skilllayout"
	"github.com/yersonargotev/packy/internal/surface/agents"
)

// cliTestFixture gathers owner-derived layout values for CLI integration tests.
// It deliberately contains no path derivation of its own.
type cliTestFixture struct {
	workstation workstation.Snapshot
	packState   capabilitypack.StateLayout
	skills      skilllayout.GlobalLayout
	agents      agents.CanonicalLayout
}

func newCLITestFixture(t *testing.T, opts app.Options) cliTestFixture {
	t.Helper()
	snapshot, err := app.New(opts).Workstation().Resolve(workstation.Options{})
	if err != nil {
		t.Fatalf("resolve workstation fixture: %v", err)
	}
	return cliTestFixture{
		workstation: snapshot,
		packState:   capabilitypack.NewStateLayout(snapshot.PackyHome()),
		skills:      skilllayout.NewGlobalLayout(snapshot.Home()),
		agents:      agents.NewCanonicalLayout(snapshot.Home()),
	}
}
