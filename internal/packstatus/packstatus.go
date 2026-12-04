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

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

// Deps are what Pack status reads.
type Deps struct {
	// Catalog resolves current and retained Packs. It is empty when only
	// RegisteredCatalogs are known.
	Catalog pack.Catalog
	// RegisteredCatalogs, when not nil, names the registered catalog
	// repositories so project receipts are inspected without any Catalog
	// Snapshot.
	RegisteredCatalogs []string
	Contract           projectcontract.Store
	// Receipts are the installed Pack receipts of Packy Home.
	Receipts         lifecycle.ActivationStore
	ControlledChecks lifecycle.ControlledCheckEvidenceStore
	Tools            lifecycle.ExecutableResolver
	Clock            func() time.Time
	// Adapters observe the global surfaces.
	Adapters map[pack.Surface]lifecycle.SurfaceAdapter
	// ProjectAdapters observe the project projections and the personal
	// runtime of each surface.
	ProjectAdapters map[pack.Surface]lifecycle.SurfaceAdapter
	// PackyHome holds the personal project activations.
	PackyHome string
}

// ProjectRequest names the project at ProjectRoot, optionally one Pack and
// surface, and the readiness the project status requires.
type ProjectRequest struct {
	ProjectRoot      string
	PackID           string
	Surface          pack.Surface
	RequireInstalled bool
	RequireUsable    bool
}

// Status reports the global status of request.
func Status(ctx context.Context, deps Deps, request lifecycle.StatusRequest) (lifecycle.StatusReport, error) {
	return lifecycle.Status(ctx, deps.core(), request)
}

// ActiveStatus reports the global status of every active Pack.
func ActiveStatus(ctx context.Context, deps Deps) (lifecycle.StatusReport, error) {
	return lifecycle.ActiveStatus(ctx, deps.core())
}

// ProjectStatus reports the project installation and personal runtime of
// request.
func ProjectStatus(ctx context.Context, deps Deps, request ProjectRequest) (lifecycle.ProjectStatusReport, error) {
	return lifecycle.ProjectStatus(ctx, deps.core(), lifecycle.ProjectStatusRequest{
		ProjectRoot: request.ProjectRoot, PackID: request.PackID, Surface: request.Surface,
		RequireInstalled: request.RequireInstalled, RequireUsable: request.RequireUsable,
		PackyHome: deps.PackyHome, Adapters: deps.ProjectAdapters, Resolver: deps.Tools,
	})
}

// Verify checks the Project Pack contract at projectRoot and every locked
// project projection, without reading personal runtime state.
func Verify(ctx context.Context, deps Deps, projectRoot string) lifecycle.ProjectVerificationReport {
	return lifecycle.VerifyProject(ctx, deps.Contract, projectRoot, deps.ProjectAdapters, deps.Clock())
}

// List returns the catalog-current Packs.
func List(ctx context.Context, deps Deps) ([]pack.Pack, error) {
	return deps.Catalog.ListCurrent(ctx)
}

// Show reports the catalog contract and surface intents of the Pack id.
func Show(ctx context.Context, deps Deps, id string) (lifecycle.ShowReport, error) {
	return lifecycle.Show(ctx, deps.core(), id)
}

func (d Deps) core() lifecycle.Deps {
	return lifecycle.Deps{
		Catalog: d.Catalog, RegisteredCatalogs: d.RegisteredCatalogs, Contract: d.Contract, Receipts: d.Receipts,
		Adapters: d.Adapters, ControlledChecks: d.ControlledChecks, Tools: d.Tools, Clock: d.Clock,
	}
}
