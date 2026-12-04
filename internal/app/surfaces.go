package app

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/yersonargotev/packy/internal/controlledcheck"
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/packactivation"
	"github.com/yersonargotev/packy/internal/packstatus"
	"github.com/yersonargotev/packy/internal/platform/engrambin"
	"github.com/yersonargotev/packy/internal/platform/toolbin"
	packyversion "github.com/yersonargotev/packy/internal/platform/version"
	"github.com/yersonargotev/packy/internal/platform/workstation"
	"github.com/yersonargotev/packy/internal/projectactivation"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/skilldiscovery"
	"github.com/yersonargotev/packy/internal/skilllayout"
	"github.com/yersonargotev/packy/internal/surface/agents"
	"github.com/yersonargotev/packy/internal/surface/claude"
)

// PackActivation is the dependencies of global Pack activation, update, and
// deactivation with the global Agents and Claude surfaces.
func (a App) PackActivation(ctx context.Context) (packactivation.Deps, error) {
	deps, _, err := a.globalActivation(ctx)
	return deps, err
}

// ControlledCheck is the dependencies of global and project controlled
// checks over the loaded Catalog Snapshots, with the global Agents and Claude
// surfaces and the personal runtime surfaces.
func (a App) ControlledCheck(ctx context.Context) (controlledcheck.Deps, error) {
	deps, packyHome, err := a.globalActivation(ctx)
	if err != nil {
		return controlledcheck.Deps{}, err
	}
	snapshot, err := a.workstation.Resolve(workstation.Options{})
	if err != nil {
		return controlledcheck.Deps{}, err
	}
	return controlledcheck.Deps{
		Catalog: deps.Catalog, Contract: a.options.ProjectContract, Receipts: deps.Receipts,
		Evidence: lifecycle.NewFileControlledCheckStore(packyHome), Tools: deps.Tools, Clock: deps.Clock, PackyHome: packyHome,
		Adapters: deps.Adapters, ProjectAdapters: a.projectStatusAdapters(ctx, snapshot),
	}, nil
}

// PackStatus is the dependencies of global status, Pack show, and project
// status over the loaded Catalog Snapshots, with the global Agents and Claude
// surfaces and the personal runtime surfaces.
func (a App) PackStatus(ctx context.Context) (packstatus.Deps, error) {
	deps, packyHome, err := a.globalActivation(ctx)
	if err != nil {
		return packstatus.Deps{}, err
	}
	snapshot, err := a.workstation.Resolve(workstation.Options{})
	if err != nil {
		return packstatus.Deps{}, err
	}
	return packstatus.Deps{
		Catalog: deps.Catalog, Contract: a.options.ProjectContract, Receipts: deps.Receipts,
		ControlledChecks: lifecycle.NewFileControlledCheckStore(packyHome), Tools: deps.Tools, Clock: deps.Clock,
		Adapters: deps.Adapters, ProjectAdapters: a.projectStatusAdapters(ctx, snapshot), PackyHome: packyHome,
	}, nil
}

func (a App) globalActivation(ctx context.Context) (packactivation.Deps, string, error) {
	composition, err := a.Compose(ctx)
	if err != nil {
		return packactivation.Deps{}, "", err
	}
	agentsAdapter := agents.NewSurfaceAdapter(composition.catalogRoot, composition.skills.Root(), composition.agents.RolesDir(), composition.packyHome)

	store := a.Receipts(composition.packyHome)
	claudeLayout := composition.claude
	claudeExecutable, _ := a.options.ClaudeLookPath("claude")
	ownership := claude.NewCapabilityPackOwnershipProvider(store, composition.Catalog.IntentPackResolver(), claudeLayout, composition.catalogRoot)
	var claudeAdapter *claude.SurfaceAdapter
	if a.options.ClaudeAuthorization != nil {
		claudeAdapter = claude.NewSurfaceAdapterWithAuthorization(composition.catalogRoot, claudeLayout, composition.packyHome, claudeExecutable, a.options.ClaudeRunner, ownership, a.options.ClaudeAuthorization)
	} else {
		claudeAdapter = claude.NewSurfaceAdapter(composition.catalogRoot, claudeLayout, composition.packyHome, claudeExecutable, a.options.ClaudeRunner, ownership)
	}
	if a.options.ClaudeRuntimeEvidence != nil {
		claudeAdapter = claudeAdapter.WithRuntimeEvidence(a.options.ClaudeRuntimeEvidence)
	}
	cwd, err := a.options.Getwd()
	if err != nil {
		return packactivation.Deps{}, "", err
	}
	adapters := a.options.SurfaceAdapters
	if adapters == nil {
		adapters = map[pack.Surface]lifecycle.SurfaceAdapter{
			pack.SurfaceAgents: a.withControlledCheckFacts(ctx, pack.SurfaceAgents, discoveryAdapter(pack.SurfaceAgents, agentsAdapter, composition.claude.Home, cwd)),

			pack.SurfaceClaude: a.withControlledCheckFacts(ctx, pack.SurfaceClaude, discoveryAdapter(pack.SurfaceClaude, claudeAdapter, composition.claude.Home, cwd)),
		}
	}
	acquirers := externalToolAcquirers(composition.engram)
	var executor lifecycle.ExternalExecutor = runnerExternalExecutor{runner: a.options.Runner}
	if a.options.candidate != nil {
		acquirers = nil
		executor = nil
	}
	return packactivation.Deps{
		Catalog: composition.Catalog, Receipts: store, Adapters: adapters,
		Tools: composition.tools, Acquirers: acquirers, Executor: executor, Clock: a.options.Clock,
	}, composition.packyHome, nil
}

// ProjectControlledCheck is the dependencies of project controlled checks
// over composition's catalog, with snapshot's personal runtime surfaces.
func (a App) ProjectControlledCheck(ctx context.Context, composition Composition, snapshot workstation.Snapshot) controlledcheck.Deps {
	return controlledcheck.Deps{
		Catalog: composition.Catalog, Contract: a.options.ProjectContract, Receipts: a.Receipts(composition.packyHome),
		Evidence: lifecycle.NewFileControlledCheckStore(composition.packyHome), Tools: composition.tools, Clock: a.options.Clock,
		PackyHome: snapshot.PackyHome(), ProjectAdapters: a.projectStatusAdapters(ctx, snapshot),
	}
}

// ProjectInstall is the dependencies of project installation and update over
// composition's catalog, with snapshot's Packy Home.
func (a App) ProjectInstall(composition Composition, snapshot workstation.Snapshot) projectinstall.Deps {
	skillsRoot := composition.skills.Root()
	home := filepath.Dir(filepath.Dir(skillsRoot))
	adapters := map[pack.Surface]lifecycle.SurfaceAdapter{
		pack.SurfaceClaude: claudeProjectAdapter(composition.catalogRoot),
		pack.SurfaceAgents: agents.NewSurfaceAdapter(composition.catalogRoot, skillsRoot, composition.agents.RolesDir(), ""),
	}
	for host, adapter := range adapters {
		adapters[host] = discoveryAdapter(host, adapter, home, "")
	}
	return projectinstall.Deps{
		Catalog: composition.Catalog, Contract: a.options.ProjectContract, Tools: composition.tools,
		Clock: a.options.Clock, PackyHome: snapshot.PackyHome(), Adapters: adapters,
	}
}

// ProjectUninstall is the dependencies of project uninstall, and of the
// recovery of an interrupted project Apply, with snapshot's Packy Home. Both
// work from what the project lock and the undo journal record, so they need no
// catalog.
func (a App) ProjectUninstall(snapshot workstation.Snapshot) projectinstall.Deps {
	return projectinstall.Deps{Contract: a.options.ProjectContract, Clock: a.options.Clock, PackyHome: snapshot.PackyHome(), Adapters: ProjectOfflineAdapters()}
}

// ProjectActivation is the dependencies of personal project activation over
// composition's catalog and Packy Home receipts, with snapshot's Packy Home.
func (a App) ProjectActivation(ctx context.Context, composition Composition, snapshot workstation.Snapshot) projectactivation.Deps {
	return projectactivation.Deps{
		Catalog: composition.Catalog, Contract: a.options.ProjectContract, Receipts: a.Receipts(composition.packyHome),
		Tools: composition.tools, Clock: a.options.Clock, PackyHome: snapshot.PackyHome(), Adapters: a.projectStatusAdapters(ctx, snapshot),
	}
}

// ProjectActivationOf is the dependencies of the personal project activation
// of packID on surface. It loads the Catalog Snapshots only when a global
// activation of that Pack surface, or unreadable global state of surface, can
// compose with the project runtime. Otherwise it inspects project receipts
// against the registered catalogs.
func (a App) ProjectActivationOf(ctx context.Context, snapshot workstation.Snapshot, packID string, surface pack.Surface) (projectactivation.Deps, error) {
	repositories, err := a.registeredCatalogRepositories(snapshot)
	if err != nil {
		return projectactivation.Deps{}, err
	}
	global := lifecycle.ObserveActiveIntents(ctx, a.Receipts(snapshot.PackyHome()))
	relevant := slices.Contains(global.FailedSurfaces, surface)
	for _, intent := range global.Intents {
		relevant = relevant || intent.PackID == packID && intent.Surface == surface
	}
	if relevant {
		composition, err := a.Compose(ctx)
		if err != nil {
			return projectactivation.Deps{}, err
		}
		return a.ProjectActivation(ctx, composition, snapshot), nil
	}
	return projectactivation.Deps{
		RegisteredCatalogs: repositories, Contract: a.options.ProjectContract, Tools: a.executableResolver(),
		Clock: a.options.Clock, PackyHome: snapshot.PackyHome(), Adapters: a.projectStatusAdapters(ctx, snapshot),
	}, nil
}

// ProjectDeactivation is the dependencies of personal project deactivation
// with snapshot's Packy Home. Deactivation removes what Packy Home records, so
// it needs no catalog or surface.
func (a App) ProjectDeactivation(snapshot workstation.Snapshot) projectactivation.Deps {
	return projectactivation.Deps{Contract: a.options.ProjectContract, Clock: a.options.Clock, PackyHome: snapshot.PackyHome()}
}

// ProjectPackStatus is the dependencies of project status with the global
// activation state and the personal runtime surfaces, without loading any
// Catalog Snapshot.
func (a App) ProjectPackStatus(ctx context.Context, snapshot workstation.Snapshot) (packstatus.Deps, error) {
	repositories, err := a.registeredCatalogRepositories(snapshot)
	if err != nil {
		return packstatus.Deps{}, err
	}
	return packstatus.Deps{
		RegisteredCatalogs: repositories, Contract: a.options.ProjectContract, Receipts: a.Receipts(snapshot.PackyHome()),
		ControlledChecks: lifecycle.NewFileControlledCheckStore(snapshot.PackyHome()), Tools: a.executableResolver(), Clock: a.options.Clock,
		ProjectAdapters: a.projectStatusAdapters(ctx, snapshot), PackyHome: snapshot.PackyHome(),
	}, nil
}

// ProjectVerification is the dependencies of portable project verification,
// which observes project projections without any catalog or personal runtime.
func (a App) ProjectVerification() packstatus.Deps {
	return packstatus.Deps{Contract: a.options.ProjectContract, Clock: a.options.Clock, ProjectAdapters: ProjectOfflineAdapters()}
}

// PackList is the dependencies of the catalog-current Pack list.
func (a App) PackList(ctx context.Context) (packstatus.Deps, error) {
	composition, err := a.Compose(ctx)
	if err != nil {
		return packstatus.Deps{}, err
	}
	return packstatus.Deps{Catalog: composition.Catalog}, nil
}

// executableResolver finds host executables on the injected runner's PATH.
func (a App) executableResolver() lifecycle.ExecutableResolver {
	return toolbin.NewPATHResolver(a.options.Runner.LookPath)
}

func (a App) nativeProjectRuntimeAdapter(ctx context.Context, surface pack.Surface, snapshot workstation.Snapshot) lifecycle.SurfaceAdapter {
	if adapter := a.options.SurfaceAdapters[surface]; adapter != nil {
		return adapter
	}
	home := snapshot.Home()
	if surface == pack.SurfaceAgents && home != "" {
		layout := agents.NewCanonicalLayout(home)
		return a.withControlledCheckFacts(ctx, surface, agents.NewSurfaceAdapter("", "", layout.RolesDir(), ""))
	}
	if surface == pack.SurfaceClaude && home != "" {
		executable, _ := a.options.ClaudeLookPath("claude")
		layout := claude.NewCanonicalLayout(home)
		var adapter *claude.SurfaceAdapter
		if a.options.ClaudeAuthorization != nil {
			adapter = claude.NewSurfaceAdapterWithAuthorization("", layout, snapshot.PackyHome(), executable, a.options.ClaudeRunner, nil, a.options.ClaudeAuthorization)
		} else {
			adapter = claude.NewSurfaceAdapter("", layout, snapshot.PackyHome(), executable, a.options.ClaudeRunner, nil)
		}
		if a.options.ClaudeRuntimeEvidence != nil {
			adapter = adapter.WithRuntimeEvidence(a.options.ClaudeRuntimeEvidence)
		}
		return a.withControlledCheckFacts(ctx, surface, adapter)
	}
	return a.withControlledCheckFacts(ctx, surface, nativeProjectOfflineAdapter(surface))
}

// projectStatusAdapters are the personal runtime adapters of every surface at
// snapshot's home.
func (a App) projectStatusAdapters(ctx context.Context, snapshot workstation.Snapshot) map[pack.Surface]lifecycle.SurfaceAdapter {
	adapters := map[pack.Surface]lifecycle.SurfaceAdapter{}
	for _, surface := range []pack.Surface{pack.SurfaceClaude, pack.SurfaceAgents} {
		adapters[surface] = discoveryAdapter(surface, a.nativeProjectRuntimeAdapter(ctx, surface, snapshot), snapshot.Home(), "")
	}
	return adapters
}

// ProjectOfflineAdapters are the surface adapters that remove or recover
// project projections without any catalog, one per surface.
func ProjectOfflineAdapters() map[pack.Surface]lifecycle.SurfaceAdapter {
	adapters := make(map[pack.Surface]lifecycle.SurfaceAdapter, 2)
	for _, surface := range []pack.Surface{pack.SurfaceAgents, pack.SurfaceClaude} {
		adapters[surface] = discoveryAdapter(surface, nativeProjectOfflineAdapter(surface), "", "")
	}
	return adapters
}

func nativeProjectOfflineAdapter(surface pack.Surface) lifecycle.SurfaceAdapter {
	if surface == pack.SurfaceClaude {
		return claudeProjectAdapter("")
	}
	return agents.NewSurfaceAdapter("", "", "", "")
}

func claudeProjectAdapter(catalogRoot string) lifecycle.SurfaceAdapter {
	return claude.NewSurfaceAdapter(catalogRoot, claude.NewCanonicalLayout(""), "", "", nil, nil)
}

func discoveryAdapter(surface pack.Surface, adapter lifecycle.SurfaceAdapter, home, cwd string) lifecycle.SurfaceAdapter {
	roots := map[pack.Surface]string{}
	if home != "" && home != "." {
		roots[pack.SurfaceAgents] = skilllayout.NewGlobalLayout(home).Root()
		roots[pack.SurfaceClaude] = claude.NewCanonicalLayout(home).SkillsDir
	}
	observer := skilldiscovery.Observer{Surface: surface, GlobalRoots: roots, WorkingDirectory: cwd}
	return lifecycle.WithSkillDiscoveryObserver(adapter, observer.Observe)
}

func externalToolAcquirers(engram engrambin.Acquirer) map[pack.SurfaceCapabilityType]lifecycle.ExecutableAcquirer {
	return map[pack.SurfaceCapabilityType]lifecycle.ExecutableAcquirer{
		pack.SurfaceCapabilityExternalExecutableAcquisition: engram,
	}
}

func (a App) withControlledCheckFacts(ctx context.Context, surface pack.Surface, adapter lifecycle.SurfaceAdapter) lifecycle.SurfaceAdapter {
	if surface == pack.SurfaceAgents {
		return lifecycle.WithControlledCheckDescriptor(adapter, func() lifecycle.ControlledCheckDescriptor {
			return lifecycle.ControlledCheckDescriptor{
				AdapterVersion: "packy/" + packyversion.Value + "/agents-surface/v1",
				HostVersion:    "unobservable",
				Instructions:   []string{"In your explicitly selected client, exercise the selected Pack behavior. Projected content alone does not establish authorization or runtime usability."},
			}
		})
	}
	return lifecycle.WithControlledCheckDescriptor(adapter, sync.OnceValue(func() lifecycle.ControlledCheckDescriptor {
		return lifecycle.ControlledCheckDescriptor{
			AdapterVersion: "packy/" + packyversion.Value + "/" + string(surface) + "-surface/v1",
			HostVersion:    observableSurfaceVersion(ctx, a.options.Runner, string(surface)),
			Instructions:   []string{fmt.Sprintf("In a fresh %s session, exercise the selected Pack behavior and record whether it succeeds.", surface)},
		}
	}))
}

func observableSurfaceVersion(ctx context.Context, runner Runner, command string) string {
	path, err := runner.LookPath(command)
	if err != nil {
		return "unobservable"
	}
	output, ok := runner.(outputRunner)
	if !ok {
		return "unobservable"
	}
	stdout, stderr, exitCode, err := output.RunOutput(ctx, path, "--version")
	if err != nil || exitCode != 0 {
		return "unobservable"
	}
	outputText := strings.TrimSpace(stdout)
	if outputText == "" {
		outputText = strings.TrimSpace(stderr)
	}
	if index := strings.IndexByte(outputText, '\n'); index >= 0 {
		outputText = outputText[:index]
	}
	version := observableVersionPattern.FindString(outputText)
	if version == "" {
		return "unobservable"
	}
	return command + "/" + version
}

var observableVersionPattern = regexp.MustCompile(`\bv?[0-9]+(?:\.[0-9]+)+(?:[-+][0-9A-Za-z.-]+)?\b`)
