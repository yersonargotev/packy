// Package controlledcheck previews and records a controlled runtime check: a
// person exercises the installed closure of a Pack on one surface, globally or
// in the current project, and records the positive or negative result they
// observed. The evidence is personal and kept only in Packy Home. Preview
// computes the exact check identity, Approve records the consent of a person
// to one observed result, and Apply recomputes the preview and records the
// result only when that identity is unchanged.
package controlledcheck

import (
	"context"
	"errors"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

// Deps are what controlled runtime checks read and write.
type Deps struct {
	Catalog  capabilitypack.Catalog
	Contract projectcontract.Store
	// Receipts are the installed Pack receipts of Packy Home.
	Receipts capabilitypack.ActivationStore
	// Evidence keeps the controlled check evidence of Packy Home.
	Evidence  capabilitypack.ControlledCheckEvidenceStore
	Tools     capabilitypack.ExecutableResolver
	Clock     func() time.Time
	PackyHome string
	// Adapters observe the global surfaces.
	Adapters map[capabilitypack.Surface]capabilitypack.SurfaceAdapter
	// ProjectAdapters observe the personal runtime of each surface.
	ProjectAdapters map[capabilitypack.Surface]capabilitypack.SurfaceAdapter
}

// Request names the Pack surface to check. With ProjectRoot it checks the
// Pack installed in that project; otherwise it checks the global activation,
// whose Selection may name the explicit client and resources the active
// selection must hold.
type Request struct {
	PackID      string
	Surface     capabilitypack.Surface
	ProjectRoot string
	Selection   capabilitypack.ResourceSelection
}

// Consent approves recording one observed result for one exact preview.
type Consent struct {
	validity string
	result   capabilitypack.ReadinessValue
}

// Preview computes the exact controlled check of request and its current
// evidence.
func Preview(ctx context.Context, deps Deps, request Request) (capabilitypack.ControlledCheckPreview, error) {
	var adapter capabilitypack.SurfaceAdapter
	if request.ProjectRoot != "" {
		adapter = deps.ProjectAdapters[request.Surface]
	}
	return deps.engine().PreviewControlledCheck(ctx, capabilitypack.ControlledCheckRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot,
		PackyHome: deps.PackyHome, Selection: request.Selection, Adapter: adapter,
	})
}

// Approve records the consent of a person to record result, which must be
// true or false, for exactly preview.
func Approve(preview capabilitypack.ControlledCheckPreview, result capabilitypack.ReadinessValue) (Consent, error) {
	if result != capabilitypack.ReadinessTrue && result != capabilitypack.ReadinessFalse {
		return Consent{}, errors.New("controlled check result must be true or false")
	}
	return Consent{validity: preview.ValidityIdentity, result: result}, nil
}

// Apply records the consented result of preview at the injected clock. It
// fails when the Pack, selection, projection, adapter, or host changed since
// preview.
func Apply(ctx context.Context, deps Deps, preview capabilitypack.ControlledCheckPreview, consent Consent) (capabilitypack.ControlledCheckStatus, error) {
	if consent.validity == "" || consent.validity != preview.ValidityIdentity {
		return capabilitypack.ControlledCheckStatus{}, errors.New("controlled check record requires consent to the exact preview")
	}
	return deps.engine().RecordControlledCheck(ctx, preview, consent.result)
}

func (d Deps) engine() capabilitypack.Facade {
	return capabilitypack.NewFacade(d.Catalog,
		capabilitypack.WithClock(d.Clock),
		capabilitypack.WithProjectContract(d.Contract),
		capabilitypack.WithActivation(d.Receipts, d.Adapters),
		capabilitypack.WithControlledCheckEvidence(d.Evidence),
		capabilitypack.WithExternalEffects(d.Tools, nil, nil),
	)
}
