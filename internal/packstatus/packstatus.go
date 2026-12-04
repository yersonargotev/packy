// Package packstatus inspects Packs without changing them: global status of
// the installed Pack receipts on each CLI surface, status of the Project Pack
// contract and the personal runtime of the current project, portable
// verification of that contract, the catalog-current Pack list, and one Pack's
// details. Each use case returns a domain report that the CLI and the TUI
// render.
package packstatus

import (
	"context"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

// Deps are what Pack status reads.
type Deps struct {
	// Catalog resolves current and retained Packs. It is empty when only
	// RegisteredCatalogs are known.
	Catalog capabilitypack.Catalog
	// RegisteredCatalogs, when not nil, names the registered catalog
	// repositories so project receipts are inspected without any Catalog
	// Snapshot.
	RegisteredCatalogs []string
	Contract           projectcontract.Store
	// Receipts are the installed Pack receipts of Packy Home.
	Receipts         capabilitypack.ActivationStore
	ControlledChecks capabilitypack.ControlledCheckEvidenceStore
	Tools            capabilitypack.ExecutableResolver
	Clock            func() time.Time
	// Adapters observe the global surfaces.
	Adapters map[capabilitypack.Surface]capabilitypack.SurfaceAdapter
	// ProjectAdapters observe the project projections and the personal
	// runtime of each surface.
	ProjectAdapters map[capabilitypack.Surface]capabilitypack.SurfaceAdapter
	// PackyHome holds the personal project activations.
	PackyHome string
}

// ProjectRequest names the project at ProjectRoot, optionally one Pack and
// surface, and the readiness the project status requires.
type ProjectRequest struct {
	ProjectRoot      string
	PackID           string
	Surface          capabilitypack.Surface
	RequireInstalled bool
	RequireUsable    bool
}

// Status reports the global status of request.
func Status(ctx context.Context, deps Deps, request capabilitypack.StatusRequest) (capabilitypack.StatusReport, error) {
	return deps.engine().Status(ctx, request)
}

// ActiveStatus reports the global status of every active Pack.
func ActiveStatus(ctx context.Context, deps Deps) (capabilitypack.StatusReport, error) {
	return deps.engine().ActiveStatus(ctx)
}

// ProjectStatus reports the project installation and personal runtime of
// request.
func ProjectStatus(ctx context.Context, deps Deps, request ProjectRequest) (capabilitypack.JSONProjectStatusReport, error) {
	return deps.engine().InspectProjectStatus(ctx, capabilitypack.ProjectStatusRequest{
		ProjectRoot: request.ProjectRoot, PackID: request.PackID, Surface: request.Surface,
		RequireInstalled: request.RequireInstalled, RequireUsable: request.RequireUsable,
		PackyHome: deps.PackyHome, Adapters: deps.ProjectAdapters, Resolver: deps.Tools,
	})
}

// Verify checks the Project Pack contract at projectRoot and every locked
// project projection, without reading personal runtime state.
func Verify(ctx context.Context, deps Deps, projectRoot string) capabilitypack.ProjectVerificationReport {
	return capabilitypack.VerifyProject(ctx, deps.Contract, projectRoot, deps.ProjectAdapters, deps.Clock())
}

// List returns the catalog-current Packs.
func List(ctx context.Context, deps Deps) ([]capabilitypack.Pack, error) {
	return deps.Catalog.ListCurrent(ctx)
}

// Show reports the catalog contract and surface intents of the Pack id.
func Show(ctx context.Context, deps Deps, id string) (capabilitypack.ShowReport, error) {
	return deps.engine().Show(ctx, id)
}

func (d Deps) engine() capabilitypack.Facade {
	options := []capabilitypack.FacadeOption{
		capabilitypack.WithClock(d.Clock),
		capabilitypack.WithProjectContract(d.Contract),
		capabilitypack.WithActivation(d.Receipts, d.Adapters),
		capabilitypack.WithControlledCheckEvidence(d.ControlledChecks),
		capabilitypack.WithExternalEffects(d.Tools, nil, nil),
	}
	if d.RegisteredCatalogs != nil {
		options = append(options, capabilitypack.WithRegisteredCatalogs(d.RegisteredCatalogs))
	}
	return capabilitypack.NewFacade(d.Catalog, options...)
}
