package app

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/yersonargotev/packy/internal/agents"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/claudecode"
	"github.com/yersonargotev/packy/internal/engrambin"
	"github.com/yersonargotev/packy/internal/packactivation"
	"github.com/yersonargotev/packy/internal/packstatus"
	"github.com/yersonargotev/packy/internal/projectactivation"
	"github.com/yersonargotev/packy/internal/projectinstall"
	"github.com/yersonargotev/packy/internal/skilldiscovery"
	"github.com/yersonargotev/packy/internal/skilllayout"
	"github.com/yersonargotev/packy/internal/toolbin"
	packyversion "github.com/yersonargotev/packy/internal/version"
	"github.com/yersonargotev/packy/internal/workstation"
)

// PackActivation is the dependencies of global Pack activation, update, and
// deactivation with the global Agents and Claude surfaces.
func (a App) PackActivation(ctx context.Context) (packactivation.Deps, error) {
	deps, _, err := a.globalActivation(ctx)
	return deps, err
}

// ActivationFacade is the facade for global controlled checks, with the
// global Agents and Claude surfaces.
func (a App) ActivationFacade(ctx context.Context) (capabilitypack.Facade, error) {
	deps, packyHome, err := a.globalActivation(ctx)
	if err != nil {
		return capabilitypack.Facade{}, err
	}
	return capabilitypack.NewFacade(deps.Catalog,
		capabilitypack.WithClock(deps.Clock),
		capabilitypack.WithProjectContract(a.options.ProjectContract),
		capabilitypack.WithActivation(deps.Receipts, deps.Adapters),
		capabilitypack.WithControlledCheckEvidence(capabilitypack.NewFileControlledCheckStore(packyHome)),
		capabilitypack.WithExternalEffects(deps.Tools, deps.Acquirers, deps.Executor),
	), nil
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
		ControlledChecks: capabilitypack.NewFileControlledCheckStore(packyHome), Tools: deps.Tools, Clock: deps.Clock,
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
	ownership := claudecode.NewCapabilityPackOwnershipProvider(store, composition.Catalog.IntentPackResolver(), claudeLayout, composition.catalogRoot)
	var claudeAdapter *claudecode.SurfaceAdapter
	if a.options.ClaudeAuthorization != nil {
		claudeAdapter = claudecode.NewSurfaceAdapterWithAuthorization(composition.catalogRoot, claudeLayout, composition.packyHome, claudeExecutable, a.options.ClaudeRunner, ownership, a.options.ClaudeAuthorization)
	} else {
		claudeAdapter = claudecode.NewSurfaceAdapter(composition.catalogRoot, claudeLayout, composition.packyHome, claudeExecutable, a.options.ClaudeRunner, ownership)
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
		adapters = map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
			capabilitypack.SurfaceAgents: a.withControlledCheckFacts(ctx, capabilitypack.SurfaceAgents, discoveryAdapter(capabilitypack.SurfaceAgents, agentsAdapter, composition.claude.Home, cwd)),

			capabilitypack.SurfaceClaude: a.withControlledCheckFacts(ctx, capabilitypack.SurfaceClaude, discoveryAdapter(capabilitypack.SurfaceClaude, claudeAdapter, composition.claude.Home, cwd)),
		}
	}
	acquirers := externalToolAcquirers(composition.engram)
	var executor capabilitypack.ExternalExecutor = runnerExternalExecutor{runner: a.options.Runner}
	if a.options.candidate != nil {
		acquirers = nil
		executor = nil
	}
	return packactivation.Deps{
		Catalog: composition.Catalog, Receipts: store, Adapters: adapters,
		Tools: composition.tools, Acquirers: acquirers, Executor: executor, Clock: a.options.Clock,
	}, composition.packyHome, nil
}

// ProjectFacade is the facade for the project controlled checks of the TUI
// over composition's catalog.
func (a App) ProjectFacade(composition Composition) capabilitypack.Facade {
	return capabilitypack.NewFacade(composition.Catalog,
		capabilitypack.WithClock(a.options.Clock),
		capabilitypack.WithProjectContract(a.options.ProjectContract),
		capabilitypack.WithActivation(a.Receipts(composition.packyHome), nil),
		capabilitypack.WithControlledCheckEvidence(capabilitypack.NewFileControlledCheckStore(composition.packyHome)),
		capabilitypack.WithExternalEffects(composition.tools, nil, nil),
	)
}

// ProjectInstall is the dependencies of project installation and update over
// composition's catalog, with snapshot's Packy Home.
func (a App) ProjectInstall(composition Composition, snapshot workstation.Snapshot) projectinstall.Deps {
	skillsRoot := composition.skills.Root()
	home := filepath.Dir(filepath.Dir(skillsRoot))
	adapters := map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
		capabilitypack.SurfaceClaude: claudeProjectAdapter(composition.catalogRoot),
		capabilitypack.SurfaceAgents: agents.NewSurfaceAdapter(composition.catalogRoot, skillsRoot, composition.agents.RolesDir(), ""),
	}
	for host, adapter := range adapters {
		adapters[host] = discoveryAdapter(host, adapter, home, "")
	}
	return projectinstall.Deps{
		Catalog: composition.Catalog, Contract: a.options.ProjectContract, Tools: composition.tools,
		Clock: a.options.Clock, PackyHome: snapshot.PackyHome(), Adapters: adapters,
	}
}

// ProjectUninstall is the dependencies of project uninstall with snapshot's
// Packy Home. Uninstall removes what the project lock records, so it needs no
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
func (a App) ProjectActivationOf(ctx context.Context, snapshot workstation.Snapshot, packID string, surface capabilitypack.Surface) (projectactivation.Deps, error) {
	repositories, err := a.registeredCatalogRepositories(snapshot)
	if err != nil {
		return projectactivation.Deps{}, err
	}
	global := capabilitypack.ObserveActiveIntents(ctx, a.Receipts(snapshot.PackyHome()))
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
		ControlledChecks: capabilitypack.NewFileControlledCheckStore(snapshot.PackyHome()), Tools: a.executableResolver(), Clock: a.options.Clock,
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
func (a App) executableResolver() capabilitypack.ExecutableResolver {
	return toolbin.NewPATHResolver(a.options.Runner.LookPath)
}

// ProjectRuntimeAdapter is the personal runtime adapter of surface at
// snapshot's home.
func (a App) ProjectRuntimeAdapter(ctx context.Context, surface capabilitypack.Surface, snapshot workstation.Snapshot) capabilitypack.SurfaceAdapter {
	if surface == "" {
		return ProjectOfflineAdapter(surface)
	}
	return discoveryAdapter(surface, a.nativeProjectRuntimeAdapter(ctx, surface, snapshot), snapshot.Home(), "")
}

func (a App) nativeProjectRuntimeAdapter(ctx context.Context, surface capabilitypack.Surface, snapshot workstation.Snapshot) capabilitypack.SurfaceAdapter {
	if adapter := a.options.SurfaceAdapters[surface]; adapter != nil {
		return adapter
	}
	home := snapshot.Home()
	if surface == capabilitypack.SurfaceAgents && home != "" {
		layout := agents.NewCanonicalLayout(home)
		return a.withControlledCheckFacts(ctx, surface, agents.NewSurfaceAdapter("", "", layout.RolesDir(), ""))
	}
	if surface == capabilitypack.SurfaceClaude && home != "" {
		executable, _ := a.options.ClaudeLookPath("claude")
		layout := claudecode.NewCanonicalLayout(home)
		var adapter *claudecode.SurfaceAdapter
		if a.options.ClaudeAuthorization != nil {
			adapter = claudecode.NewSurfaceAdapterWithAuthorization("", layout, snapshot.PackyHome(), executable, a.options.ClaudeRunner, nil, a.options.ClaudeAuthorization)
		} else {
			adapter = claudecode.NewSurfaceAdapter("", layout, snapshot.PackyHome(), executable, a.options.ClaudeRunner, nil)
		}
		if a.options.ClaudeRuntimeEvidence != nil {
			adapter = adapter.WithRuntimeEvidence(a.options.ClaudeRuntimeEvidence)
		}
		return a.withControlledCheckFacts(ctx, surface, adapter)
	}
	return a.withControlledCheckFacts(ctx, surface, nativeProjectOfflineAdapter(surface))
}

// projectStatusAdapters are the personal runtime adapters of every surface.
func (a App) projectStatusAdapters(ctx context.Context, snapshot workstation.Snapshot) map[capabilitypack.Surface]capabilitypack.SurfaceAdapter {
	return map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
		capabilitypack.SurfaceClaude: a.ProjectRuntimeAdapter(ctx, capabilitypack.SurfaceClaude, snapshot),
		capabilitypack.SurfaceAgents: a.ProjectRuntimeAdapter(ctx, capabilitypack.SurfaceAgents, snapshot),
	}
}

// ProjectOfflineAdapter is the surface adapter that removes or recovers
// project projections without any catalog, or every surface's adapter when
// surface is empty.
func ProjectOfflineAdapter(surface capabilitypack.Surface) capabilitypack.SurfaceAdapter {
	if surface != "" {
		return discoveryAdapter(surface, nativeProjectOfflineAdapter(surface), "", "")
	}
	return capabilitypack.NewProjectSurfaceAdapterSet(ProjectOfflineAdapters())
}

// ProjectOfflineAdapters are the offline adapters of every surface.
func ProjectOfflineAdapters() map[capabilitypack.Surface]capabilitypack.SurfaceAdapter {
	return map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{
		capabilitypack.SurfaceAgents: ProjectOfflineAdapter(capabilitypack.SurfaceAgents),
		capabilitypack.SurfaceClaude: ProjectOfflineAdapter(capabilitypack.SurfaceClaude),
	}
}

func nativeProjectOfflineAdapter(surface capabilitypack.Surface) capabilitypack.SurfaceAdapter {
	if surface == capabilitypack.SurfaceClaude {
		return claudeProjectAdapter("")
	}
	return agents.NewSurfaceAdapter("", "", "", "")
}

func claudeProjectAdapter(catalogRoot string) capabilitypack.SurfaceAdapter {
	return claudecode.NewSurfaceAdapter(catalogRoot, claudecode.NewCanonicalLayout(""), "", "", nil, nil)
}

func discoveryAdapter(surface capabilitypack.Surface, adapter capabilitypack.SurfaceAdapter, home, cwd string) capabilitypack.SurfaceAdapter {
	roots := map[capabilitypack.Surface]string{}
	if home != "" && home != "." {
		roots[capabilitypack.SurfaceAgents] = skilllayout.NewGlobalLayout(home).Root()
		roots[capabilitypack.SurfaceClaude] = claudecode.NewCanonicalLayout(home).SkillsDir
	}
	observer := skilldiscovery.Observer{Surface: surface, GlobalRoots: roots, WorkingDirectory: cwd}
	return capabilitypack.WithSkillDiscoveryObserver(adapter, observer.Observe)
}

func externalToolAcquirers(engram engrambin.Acquirer) map[capabilitypack.SurfaceCapabilityType]capabilitypack.ExecutableAcquirer {
	return map[capabilitypack.SurfaceCapabilityType]capabilitypack.ExecutableAcquirer{
		capabilitypack.SurfaceCapabilityExternalExecutableAcquisition: engram,
	}
}

func (a App) withControlledCheckFacts(ctx context.Context, surface capabilitypack.Surface, adapter capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter {
	if surface == capabilitypack.SurfaceAgents {
		return capabilitypack.WithControlledCheckDescriptor(adapter, func() capabilitypack.ControlledCheckDescriptor {
			return capabilitypack.ControlledCheckDescriptor{
				AdapterVersion: "packy/" + packyversion.Value + "/agents-surface/v1",
				HostVersion:    "unobservable",
				Instructions:   []string{"In your explicitly selected client, exercise the selected Pack behavior. Projected content alone does not establish authorization or runtime usability."},
			}
		})
	}
	return capabilitypack.WithControlledCheckDescriptor(adapter, sync.OnceValue(func() capabilitypack.ControlledCheckDescriptor {
		return capabilitypack.ControlledCheckDescriptor{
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
