// Package app is Packy's composition root. It builds the catalog, Packy Home
// state, tools, clock, and surface adapters from one Options value, so the
// CLI and the TUI obtain the same dependencies from the same App.
package app

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	catalogcandidate "github.com/yersonargotev/packy/internal/catalog/candidate"
	"github.com/yersonargotev/packy/internal/catalog/layout"
	"github.com/yersonargotev/packy/internal/catalog/store"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/platform/engrambin"
	"github.com/yersonargotev/packy/internal/platform/workstation"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/receipt"
	"github.com/yersonargotev/packy/internal/setuphealth"
	"github.com/yersonargotev/packy/internal/surface/claude"
)

// DefaultClock is the clock of an App whose Options leave Clock nil. Tests
// fix it in TestMain so every App they build shares one deterministic time.
var DefaultClock = time.Now

// Options carries the injectable process boundaries of one Packy process. The
// zero value uses the real OS environment, runner, terminal, and clock. Only
// this package reads Options; commands and the TUI use the App built from it.
type Options struct {
	Env                    Env
	Getwd                  func() (string, error)
	Runner                 Runner
	Clock                  func() time.Time
	Terminal               Terminal
	SurfaceAdapters        map[pack.Surface]lifecycle.SurfaceAdapter
	EngramFormulaInspector func(context.Context, string) (engrambin.FormulaMetadata, error)
	SetupHealthDiagnose    func() (setuphealth.Report, error)
	ClaudeRunner           claude.Runner
	ClaudeLookPath         claude.LookPath
	ClaudeAuthorization    claude.AuthorizationObserver
	ClaudeRuntimeEvidence  claude.RuntimeEvidenceObserver
	TUIRunner              func(context.Context, App, io.Reader, io.Writer) error
	CatalogSource          store.Source
	HTTPClient             *http.Client
	AttestationVerifier    store.AttestationVerifier
	CatalogOriginResolver  layout.OriginResolver
	// CatalogRoot reads Packs from this catalog directory instead of the
	// selected Catalog Snapshots.
	CatalogRoot           string
	ObserveIntegrityCheck func(store.Repository, string)
	// ProjectContract stores every Project Pack contract. Nil keeps the
	// contracts in the files of each project.
	ProjectContract projectcontract.Store
	// Receipts stores the installed Pack receipts of Packy Home. Nil keeps
	// them in packs.json under the resolved Packy Home.
	Receipts  lifecycle.ActivationStore
	candidate *catalogcandidate.Workspace
}

func (o Options) withDefaults() Options {
	runnerInjected := o.Runner != nil
	if o.Env == nil {
		o.Env = osEnv{}
	}
	if o.Runner == nil {
		o.Runner = execRunner{}
	}
	if o.ClaudeRunner == nil {
		if runnerInjected {
			o.ClaudeRunner = claudeRunner{runner: o.Runner}
		} else {
			o.ClaudeRunner = execClaudeRunner{}
		}
	}
	if o.ClaudeLookPath == nil {
		o.ClaudeLookPath = claude.LookPath(o.Runner.LookPath)
	}
	if o.Getwd == nil {
		o.Getwd = os.Getwd
	}
	if o.Clock == nil {
		o.Clock = DefaultClock
	}
	if o.Terminal == nil {
		o.Terminal = processTerminal{}
	}
	if o.ProjectContract == nil {
		o.ProjectContract = projectcontract.Files{}
	}
	return o
}

// App holds the dependencies of one Packy process. Commands and the TUI
// backend obtain the catalog, state, tools, clock, and surface adapters from
// it instead of assembling them.
type App struct {
	options     Options
	workstation *workstation.Resolver
}

// New builds the App for options, filling every unset process boundary with
// its production default.
func New(options Options) App {
	options = options.withDefaults()
	return App{options: options, workstation: newWorkstationResolver(options)}
}

// ForCandidate returns the App that runs commands inside a local authoring
// candidate workspace: its home and project replace the host's, its Catalog
// Snapshot is the only catalog, and host executables are unavailable.
func (a App) ForCandidate(workspace *catalogcandidate.Workspace) App {
	options := a.options
	options.Env = MapEnv{"HOME": workspace.Home, "XDG_CONFIG_HOME": workspace.ConfigurationHome}
	options.Getwd = func() (string, error) { return workspace.Project, nil }
	options.Runner = candidateRunner{}
	options.ClaudeRunner = claudeRunner{runner: options.Runner}
	options.ClaudeLookPath = claude.LookPath(options.Runner.LookPath)
	options.candidate = workspace
	options.CatalogRoot = ""
	return New(options)
}

// Now is the only source of time for commands and the TUI.
func (a App) Now() time.Time { return a.options.Clock() }

// ProjectContract reads and writes each Project Pack contract and finds the
// Git worktree that holds it.
func (a App) ProjectContract() projectcontract.Store { return a.options.ProjectContract }

// ProjectRoot is the root of the Git worktree that holds the current
// directory of snapshot. It fails with projectcontract.ProjectNotFoundError
// outside one.
func (a App) ProjectRoot(snapshot workstation.Snapshot) (string, error) {
	cwd, err := snapshot.CurrentDirectory()
	if err != nil {
		return "", failurecode.Wrap(failurecode.ProjectUnavailable, fmt.Errorf("resolve current directory: %w", err))
	}
	return a.options.ProjectContract.Root(cwd)
}

// Receipts reads and writes the installed Pack receipts of packyHome.
func (a App) Receipts(packyHome string) lifecycle.ActivationStore {
	if a.options.Receipts != nil {
		return a.options.Receipts
	}
	return receipt.NewFileActivationStore(lifecycle.NewStateLayout(packyHome).File())
}

// Terminal answers whether a person is present and asks for approval.
func (a App) Terminal() Terminal { return a.options.Terminal }

// Workstation resolves the home, configuration, and current directory.
func (a App) Workstation() *workstation.Resolver { return a.workstation }

// WorkingDirectory is the directory Packy was started in.
func (a App) WorkingDirectory() (string, error) { return a.options.Getwd() }

// TUIRunner is the injected terminal application, or nil for the real one.
func (a App) TUIRunner() func(context.Context, App, io.Reader, io.Writer) error {
	return a.options.TUIRunner
}

// SetupHealthDiagnose is the injected setup diagnosis, or nil for the real one.
func (a App) SetupHealthDiagnose() func() (setuphealth.Report, error) {
	return a.options.SetupHealthDiagnose
}

// Candidate is the local authoring candidate workspace, or nil outside one.
func (a App) Candidate() *catalogcandidate.Workspace { return a.options.candidate }

// ExplicitCatalogRoot reports whether Packs come from a catalog directory
// instead of the selected Catalog Snapshots, which packy init cannot change.
func (a App) ExplicitCatalogRoot() bool { return strings.TrimSpace(a.options.CatalogRoot) != "" }

func newWorkstationResolver(options Options) *workstation.Resolver {
	return workstation.NewResolver(func() (workstation.Inputs, error) {
		cwd, err := options.Getwd()
		return workstation.Inputs{
			Home:                 options.Env.Getenv("HOME"),
			ConfigurationHome:    options.Env.Getenv("XDG_CONFIG_HOME"),
			ExecutableSearchPath: options.Env.Getenv("PATH"),
			HomebrewPrefix:       options.Env.Getenv("HOMEBREW_PREFIX"),
			CurrentDirectory:     cwd,
			CurrentDirectoryErr:  err,
		}, nil
	})
}
