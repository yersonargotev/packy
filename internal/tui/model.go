// Package tui presents Packy's interactive application state in a terminal UI.
package tui

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/help"
	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	"charm.land/bubbles/v2/spinner"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

const postApplyInspectionTimeout = 30 * time.Second
const dashboardWheelDelta = 3

// Backend is the presentation-neutral seam through which the TUI loads Packy
// state, initializes Packy's Installed Source, refreshes every registered
// catalog, and applies consented previews.
type Backend interface {
	Load(context.Context) (Dashboard, error)
	Initialize(context.Context, func(string)) error
	RefreshCatalogs(context.Context, func(string)) ([]CatalogRefresh, error)
	Preview(context.Context, PreviewRequest) (Preview, error)
	Apply(context.Context, ApplyRequest, func(ApplyProgress)) (ApplyResult, error)
}

type ApplyRequest struct {
	Preview               Preview
	ApprovedPhases        []string
	ControlledCheckResult string
}

type ApplyProgress struct{ Phase string }

type ApplyResult struct {
	Stage, Summary    string
	Verified          bool
	Details           []string
	PendingActions    []string
	FollowUpOperation string
	RuntimeActivation string
	RollbackVerified  bool
}

type Selection struct {
	Client string
	Mode   string
	Roots  []string
}

type PreviewRequest struct {
	Operation   string
	PackID      string
	Surface     string
	Scope       string
	ProjectRoot string
	Selection   Selection
}

type PreviewResource struct {
	Identity        string
	Role            string
	DependencyChain []string
}

type PreviewAuthority struct{ Resource, Detail string }
type PreviewEffect struct{ Kind, Target, Description string }
type PreviewDiff struct {
	Added, Changed, Removed, Retained []string
	BaselineAvailable                 bool
	UnavailableReason                 string
}
type PreviewBlocker struct{ Kind, Subject, Detail string }
type PreviewPhase struct {
	Kind             string
	ApprovalRequired bool
	Actions          []string
}

type Preview struct {
	ResourceDefinitions                 []string
	ID, Digest, Operation, Disposition  string
	PackID, PackVersion, Surface, Scope string
	ProjectRoot                         string
	Selection                           Selection
	Resources                           []PreviewResource
	Authorities                         []PreviewAuthority
	Effects                             []PreviewEffect
	Diff                                PreviewDiff
	Blockers                            []PreviewBlocker
	Phases                              []PreviewPhase
	PendingActions                      []string
	Instructions                        []string
	ValidityIdentity                    string
	ProjectionRevision                  string
	Stale                               bool
	StaleReason                         string
	Recovery                            string
}

type Health struct {
	Status   string
	Passes   int
	Warnings int
	Failures int
	Checks   []HealthCheck
}

type HealthCheck struct {
	Name     string
	Severity string
	Detail   string
}

type Pack struct {
	ID              string
	Version         string
	Description     string
	Catalog         string
	CatalogState    string
	Surfaces        []string
	Requirements    []string
	Resources       []Resource
	Exclusions      []Exclusion
	SurfaceStatuses []SurfaceStatus
}

type Resource struct {
	ClientProjections   []ClientProjection
	Definitions         []string
	Identity            string
	Description         string
	Role                string
	Requirements        []string
	Conflicts           []string
	SurfaceCapabilities []SurfaceCapability
	// SelectionClosures contains domain-resolved resources by CLI surface.
	SelectionClosures map[string][]string
}

type ClientProjection struct {
	Surface string
	Client  string
	Scopes  []string
}

type SurfaceCapability struct {
	Surface string
	Type    string
	Tool    string
}

type Exclusion struct {
	ID      string
	Surface string
	Mode    string
	Code    string
	Reason  string
}

type SurfaceStatus struct {
	Selection                      Selection
	Name                           string
	Supported                      bool
	Active                         bool
	UpdateAvailable                bool
	CatalogUpdateAvailable         bool
	InstalledVersion               string
	HistoricalEvidenceMessage      string
	Installation                   string
	Runtime                        string
	Configured                     string
	Authorized                     string
	Usable                         string
	ControlledCheckActionAvailable bool
	ControlledCheckState           string
	ControlledCheckResult          string
	ControlledCheckObserved        string
	ControlledCheckIdentity        string
	Ownership                      int
	Drift                          int
	Blockers                       []string
	PendingActions                 []string
	Evidence                       []string
	Conditions                     []ReadinessCondition
}

// ReadinessCondition is the presentation DTO for a domain readiness fact.
// The CLI adapter copies each field without assigning policy to the TUI.
type ReadinessCondition struct {
	Type             string
	Scope            string
	Pack             string
	Surface          string
	Resource         string
	Dimension        string
	Value            string
	Reason           string
	Message          string
	Evidence         []string
	ObservedAt       string
	ValidityIdentity string
}

type Scope struct {
	Available    bool
	Root         string
	Packs        []Pack
	Interruption Interruption
}

type Interruption struct {
	Code, Cause, Remediation string
}

type Dashboard struct {
	Health   Health
	Setup    Setup
	Catalogs []Catalog
	Global   Scope
	Project  Scope
}

type Catalog struct {
	Repository  string
	Trust       string
	WeakerTrust bool
	Workflow    string
	SnapshotID  string
	Digest      string
	Packs       int
}

// CatalogRefresh is the result of refreshing one registered catalog. Changed
// reports that it selected another Catalog Snapshot. A failed refresh keeps
// its previous selection in SnapshotID.
type CatalogRefresh struct {
	Repository string
	SnapshotID string
	Changed    bool
	Err        error
}

type Setup struct {
	InitializationAvailable bool
	Blockers                []SetupBlocker
}

type SetupBlocker struct {
	Cause           string
	AffectedActions []string
}

type loadResult struct {
	dashboard Dashboard
	err       error
}

type catalogOperationProgress struct {
	detail string
}

type catalogOperationFinished struct {
	refreshes []CatalogRefresh
	err       error
}

type catalogOperation uint8

const (
	catalogOperationInitialize catalogOperation = iota + 1
	catalogOperationRefresh
)

type requestCanceled struct{}

type previewLoad struct{ cancel context.CancelFunc }

type previewResult struct {
	load    *previewLoad
	preview Preview
	err     error
}

type applyFinished struct {
	result ApplyResult
	err    error
}

type applyProgressMessage struct{ phase string }

type Model struct {
	backend                  Backend
	ctx                      context.Context
	cancel                   context.CancelFunc
	dashboard                Dashboard
	err                      error
	loaded                   bool
	project                  bool
	globalRow                int
	projectRow               int
	width                    int
	height                   int
	showHelp                 bool
	inspecting               bool
	choosingAction           bool
	operation                string
	actionChoice             int
	selecting                bool
	selectionPreviewFocus    bool
	resourceList             list.Model
	initialSelected          map[string]bool
	selectedRoots            map[string]bool
	selectionNotice          string
	selectedClient           string
	surfaceIndex             int
	previewLoad              *previewLoad
	previewRequest           PreviewRequest
	preview                  *Preview
	previewErr               error
	previewScroll            int
	consenting               bool
	choosingCheckResult      bool
	controlledCheckResult    string
	consentIndex             int
	consentApprove           bool
	approvedPhases           []string
	applying                 bool
	applyPhase               string
	applyStartedAt           time.Time
	clock                    func() time.Time
	applyEvents              chan tea.Msg
	applyContext             context.Context
	applySpinner             spinner.Model
	deferredQuit             bool
	showingApplyResult       bool
	applyOutcome             ApplyResult
	applyErr                 error
	applyReloadComplete      bool
	applyReloaded            bool
	applyReloadErr           error
	resultDetailsExpanded    bool
	filtering                bool
	filter                   string
	healthExpanded           bool
	dashboardScroll          int
	detailScroll             int
	pagedScreenScroll        int
	catalogOperationRunning  bool
	catalogOperation         catalogOperation
	catalogOperationResult   bool
	catalogOperationErr      error
	catalogRefreshes         []CatalogRefresh
	catalogOperationProgress []string
	catalogOperationEvents   chan tea.Msg
	help                     help.Model
}

func NewModel(backend Backend, clock func() time.Time) Model {
	return newModel(context.Background(), backend, clock)
}

func newModel(ctx context.Context, backend Backend, clock func() time.Time) Model {
	operationCtx, cancel := context.WithCancel(ctx)
	return Model{backend: backend, clock: clock, ctx: operationCtx, cancel: cancel, applySpinner: spinner.New(), help: newHelpModel()}
}

// Run executes the full-screen dashboard with caller-owned process I/O.
func Run(ctx context.Context, backend Backend, clock func() time.Time, input io.Reader, output io.Writer) error {
	model := newModel(ctx, backend, clock)
	defer model.cancel()
	programCtx, stopProgram := context.WithCancel(context.WithoutCancel(ctx))
	program := tea.NewProgram(model, tea.WithContext(programCtx), tea.WithInput(input), tea.WithOutput(output), tea.WithoutSignalHandler())
	requestRelayDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			program.Send(requestCanceled{})
		case <-requestRelayDone:
		}
	}()
	_, err := program.Run()
	stopProgram()
	close(requestRelayDone)
	return err
}

func (m Model) Init() tea.Cmd {
	return m.load(m.ctx)
}

func (m Model) load(ctx context.Context) tea.Cmd {
	return func() tea.Msg {
		dashboard, err := m.backend.Load(ctx)
		return loadResult{dashboard: dashboard, err: err}
	}
}

func (m Model) loadPostApply() tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(m.applyContext, postApplyInspectionTimeout)
		defer cancel()
		dashboard, err := m.backend.Load(ctx)
		return loadResult{dashboard: dashboard, err: err}
	}
}

func (m Model) Update(message tea.Msg) (tea.Model, tea.Cmd) {
	switch message := message.(type) {
	case loadResult:
		m.loaded = true
		m.dashboard = message.dashboard
		m.err = message.err
		m.globalRow = boundedRow(m.globalRow, len(m.dashboard.Global.Packs))
		m.projectRow = boundedRow(m.projectRow, len(m.dashboard.Project.Packs))
		m.revealDashboardSelection()
		if m.showingApplyResult {
			m.applyReloadComplete = true
			m.applyReloaded = message.err == nil
			m.applyReloadErr = message.err
			if m.deferredQuit {
				return m.quit()
			}
		}
		if message.err != nil && m.ctx.Err() != nil && !m.showingApplyResult {
			return m.quit()
		}
	case requestCanceled:
		if m.applying || (m.showingApplyResult && !m.applyReloadComplete) {
			m.deferredQuit = true
			return m, nil
		}
		return m.quit()
	case tea.WindowSizeMsg:
		m.width, m.height = message.Width, message.Height
		m.help.SetWidth(max(message.Width-4, 0))
		m.revealDashboardSelection()
	case catalogOperationProgress:
		m.catalogOperationProgress = append(m.catalogOperationProgress, message.detail)
		return m, waitForCatalogOperation(m.ctx, m.catalogOperationEvents)
	case catalogOperationFinished:
		m.catalogOperationRunning = false
		m.catalogOperationResult = true
		m.catalogOperationErr = message.err
		m.catalogRefreshes = message.refreshes
		m.pagedScreenScroll = 0
		m.catalogOperationEvents = nil
		if message.err != nil && m.ctx.Err() != nil {
			return m.quit()
		}
		return m, m.Init()
	case previewResult:
		if message.load != m.previewLoad {
			return m, nil
		}
		m.previewLoad.cancel()
		m.previewLoad = nil
		m.previewErr = message.err
		m.pagedScreenScroll = 0
		if message.err == nil {
			preview := message.preview
			m.preview = &preview
			m.previewScroll = 0
		}
		if message.err != nil && m.ctx.Err() != nil {
			return m.quit()
		}
	case applyProgressMessage:
		m.applyPhase = message.phase
		return m, waitForApply(m.applyContext, m.applyEvents)
	case applyFinished:
		m.applying = false
		m.showingApplyResult = true
		m.applyOutcome = message.result
		m.applyErr = message.err
		m.applyReloadComplete = false
		m.pagedScreenScroll = 0
		m.applyEvents = nil
		return m, m.loadPostApply()
	case spinner.TickMsg:
		if m.applying {
			var command tea.Cmd
			m.applySpinner, command = m.applySpinner.Update(message)
			return m, command
		}
	case tea.MouseWheelMsg:
		if !m.dashboardActive() || m.terminalUndersized() {
			return m, nil
		}
		_, maxOffset := m.dashboardScrollMetrics()
		switch message.Button {
		case tea.MouseWheelDown:
			m.dashboardScroll = min(min(m.dashboardScroll, maxOffset)+dashboardWheelDelta, maxOffset)
		case tea.MouseWheelUp:
			m.dashboardScroll = max(min(m.dashboardScroll, maxOffset)-dashboardWheelDelta, 0)
		}
		return m, nil
	case tea.KeyPressMsg:
		if m.applying {
			if key.Matches(message, dashboardKeys.Quit) || key.Matches(message, dashboardKeys.Back) {
				m.deferredQuit = true
			}
			return m, nil
		}
		if m.showingApplyResult && !m.applyReloadComplete {
			if key.Matches(message, dashboardKeys.Quit) || key.Matches(message, dashboardKeys.Back) {
				m.deferredQuit = true
			}
			return m, nil
		}
		if m.catalogOperationRunning {
			if key.Matches(message, dashboardKeys.Quit) || key.Matches(message, dashboardKeys.Back) {
				return m.quit()
			}
			return m, nil
		}
		if m.previewLoad != nil {
			if key.Matches(message, dashboardKeys.Quit) {
				return m.quit()
			}
			if key.Matches(message, dashboardKeys.Back) {
				m.previewLoad.cancel()
				m.previewLoad = nil
			}
			return m, nil
		}
		if m.terminalUndersized() {
			if key.Matches(message, dashboardKeys.Quit) {
				return m.quit()
			}
			return m, nil
		}
		if m.selecting && m.preview == nil && m.previewErr == nil && !m.showingApplyResult {
			return m.updateSelection(message)
		}
		if message.Code == tea.KeyPgDown {
			if m.dashboardActive() {
				page, maxOffset := m.dashboardScrollMetrics()
				m.dashboardScroll = min(min(m.dashboardScroll, maxOffset)+page, maxOffset)
			} else {
				m.pagedScreenScroll += max(m.height-10, 1)
			}
			return m, nil
		}
		if message.Code == tea.KeyPgUp {
			if m.dashboardActive() {
				page, maxOffset := m.dashboardScrollMetrics()
				m.dashboardScroll = max(min(m.dashboardScroll, maxOffset)-page, 0)
			} else {
				m.pagedScreenScroll = max(m.pagedScreenScroll-max(m.height-10, 1), 0)
			}
			return m, nil
		}
		if m.showingApplyResult {
			switch {
			case key.Matches(message, dashboardKeys.Help):
				m.resultDetailsExpanded = !m.resultDetailsExpanded
				return m, nil
			case key.Matches(message, dashboardKeys.Quit):
				return m.quit()
			case key.Matches(message, dashboardKeys.Back):
				m.leaveApplyResult()
				m.preview, m.previewErr, m.selecting, m.inspecting = nil, nil, false, false
				return m, nil
			case key.Matches(message, dashboardKeys.Inspect):
				failed := m.applyErr != nil || !m.applyOutcome.Verified
				followUp := m.applyOutcome.FollowUpOperation
				m.leaveApplyResult()
				if failed {
					return m.requestPreview(m.previewRequest)
				}
				if followUp != "" {
					request := m.previewRequest
					request.Operation, request.Selection = followUp, defaultSelection(followUp, request.Scope == "project")
					m.operation, m.selecting, m.inspecting = followUp, false, false
					return m.requestPreview(request)
				}
				m.preview, m.previewErr, m.selecting, m.inspecting = nil, nil, false, false
				return m, nil
			}
			return m, nil
		}
		if m.catalogOperationResult {
			switch {
			case key.Matches(message, dashboardKeys.Quit):
				return m.quit()
			case key.Matches(message, dashboardKeys.Back):
				m.catalogOperationResult = false
				return m, nil
			case key.Matches(message, dashboardKeys.Inspect):
				if m.catalogOperationFailed() {
					if m.catalogOperation == catalogOperationRefresh && len(m.dashboard.Catalogs) > 0 {
						return m.startCatalogRefresh()
					}
					if m.dashboard.Setup.InitializationAvailable {
						return m.startInitialization()
					}
				}
				m.catalogOperationResult = false
				return m, nil
			}
			return m, nil
		}
		if m.preview != nil || m.previewErr != nil {
			if m.choosingCheckResult {
				if key.Matches(message, dashboardKeys.Quit) {
					return m.quit()
				}
				if key.Matches(message, dashboardKeys.Back) {
					m.choosingCheckResult, m.controlledCheckResult = false, ""
					return m, nil
				}
				if key.Matches(message, dashboardKeys.Up) || key.Matches(message, dashboardKeys.Down) || message.Code == tea.KeyTab {
					if m.controlledCheckResult == "positive" {
						m.controlledCheckResult = "negative"
					} else {
						m.controlledCheckResult = "positive"
					}
					return m, nil
				}
				if key.Matches(message, dashboardKeys.Inspect) && m.controlledCheckResult != "" {
					m.choosingCheckResult = false
					phases := requiredConsentPhases(*m.preview)
					if len(phases) == 0 {
						return m.startApply(ApplyRequest{Preview: *m.preview, ControlledCheckResult: m.controlledCheckResult})
					}
					m.consenting, m.consentIndex, m.approvedPhases = true, 0, nil
					m.pagedScreenScroll = 0
					m.consentApprove = phases[0].Kind != "destructive-cleanup"
				}
				return m, nil
			}
			if m.consenting {
				if key.Matches(message, dashboardKeys.Quit) {
					return m.quit()
				}
				if key.Matches(message, dashboardKeys.Back) {
					m.cancelConsent()
					if m.preview.Scope == "project" {
						return m.reloadAfterProjectCancellation()
					}
					return m, nil
				}
				if message.Code == tea.KeyTab || key.Matches(message, dashboardKeys.Up) || key.Matches(message, dashboardKeys.Down) {
					m.consentApprove = !m.consentApprove
					return m, nil
				}
				if key.Matches(message, dashboardKeys.Inspect) {
					if !m.consentApprove {
						m.cancelConsent()
						if m.preview.Scope == "project" {
							return m.reloadAfterProjectCancellation()
						}
						return m, nil
					}
					phases := requiredConsentPhases(*m.preview)
					m.approvedPhases = append(m.approvedPhases, phases[m.consentIndex].Kind)
					m.consentIndex++
					if m.consentIndex < len(phases) {
						m.consentApprove = phases[m.consentIndex].Kind != "destructive-cleanup"
						return m, nil
					}
					m.consenting = false
					request := ApplyRequest{Preview: *m.preview, ApprovedPhases: append([]string(nil), m.approvedPhases...), ControlledCheckResult: m.controlledCheckResult}
					return m.startApply(request)
				}
				return m, nil
			}
			switch {
			case key.Matches(message, dashboardKeys.Quit):
				return m.quit()
			case key.Matches(message, dashboardKeys.Back):
				m.preview, m.previewErr, m.controlledCheckResult = nil, nil, ""
				return m, nil
			case key.Matches(message, dashboardKeys.Inspect):
				if m.preview != nil && previewCanApply(*m.preview) {
					if m.preview.Operation == "check" {
						m.choosingCheckResult, m.controlledCheckResult = true, ""
						m.pagedScreenScroll = 0
						return m, nil
					}
					phases := requiredConsentPhases(*m.preview)
					m.consenting, m.consentIndex, m.approvedPhases = true, 0, nil
					m.pagedScreenScroll = 0
					m.consentApprove = phases[0].Kind != "destructive-cleanup"
				}
				return m, nil
			case key.Matches(message, dashboardKeys.Reload):
				return m.requestPreview(m.previewRequest)
			case key.Matches(message, dashboardKeys.Down):
				m.previewScroll = min(m.previewScroll+1, m.previewViewportMaxOffset())
				return m, nil
			case key.Matches(message, dashboardKeys.Up):
				m.previewScroll = max(m.previewScroll-1, 0)
				return m, nil
			default:
				return m, nil
			}
		}
		if m.filtering {
			switch message.Code {
			case tea.KeyEnter:
				m.filtering = false
			case tea.KeyEscape:
				m.filtering, m.filter = false, ""
			case tea.KeyBackspace:
				characters := []rune(m.filter)
				if len(characters) > 0 {
					m.filter = string(characters[:len(characters)-1])
				}
			default:
				if message.Text != "" {
					m.filter += message.Text
				}
			}
			m.globalRow = boundedRow(m.globalRow, len(filteredPacks(m.dashboard.Global.Packs, m.filter)))
			m.projectRow = boundedRow(m.projectRow, len(filteredPacks(m.dashboard.Project.Packs, m.filter)))
			m.revealDashboardSelection()
			return m, nil
		}
		if m.choosingAction {
			return m.updateActionChoice(message)
		}
		switch {
		case key.Matches(message, dashboardKeys.Quit):
			return m.quit()
		case key.Matches(message, dashboardKeys.Reload):
			m.loaded, m.err, m.inspecting, m.selecting, m.preview = false, nil, false, false, nil
			return m, m.Init()
		case key.Matches(message, dashboardKeys.CatalogRefresh):
			if len(m.dashboard.Catalogs) > 0 {
				return m.startCatalogRefresh()
			}
		case key.Matches(message, dashboardKeys.Help):
			m.showHelp = !m.showHelp
		case key.Matches(message, dashboardKeys.Health):
			m.healthExpanded = !m.healthExpanded
			m.dashboardScroll = 0
		case key.Matches(message, dashboardKeys.Filter):
			m.filtering, m.inspecting = true, false
		case key.Matches(message, dashboardKeys.NextScope):
			if m.dashboard.Project.Available {
				m.project = true
				m.inspecting = false
				m.revealDashboardSelection()
			}
		case key.Matches(message, dashboardKeys.PreviousScope):
			m.project = false
			m.inspecting = false
			m.revealDashboardSelection()
		case key.Matches(message, dashboardKeys.Back):
			if m.inspecting {
				m.inspecting = false
				m.detailScroll = 0
			} else {
				m.project = false
			}
		case key.Matches(message, dashboardKeys.Inspect):
			if m.dashboard.Setup.InitializationAvailable {
				return m.startInitialization()
			}
			return m.openSelectedPack()
		case key.Matches(message, dashboardKeys.Details):
			if !m.inspecting && m.selectedPack() != nil {
				m.inspecting = true
				m.surfaceIndex = preferredSurfaceIndex(*m.selectedPack(), m.project)
				m.detailScroll = 0
			}
		case key.Matches(message, dashboardKeys.Down):
			if m.inspecting {
				m.detailScroll = min(m.detailScroll+1, m.detailViewportMaxOffset())
				break
			}
			m.inspecting = false
			if m.project {
				m.projectRow = nextRow(m.projectRow, len(filteredPacks(m.dashboard.Project.Packs, m.filter)), 1)
			} else {
				m.globalRow = nextRow(m.globalRow, len(filteredPacks(m.dashboard.Global.Packs, m.filter)), 1)
			}
			m.revealDashboardSelection()
		case key.Matches(message, dashboardKeys.Up):
			if m.inspecting {
				m.detailScroll = max(m.detailScroll-1, 0)
				break
			}
			m.inspecting = false
			if m.project {
				m.projectRow = nextRow(m.projectRow, len(filteredPacks(m.dashboard.Project.Packs, m.filter)), -1)
			} else {
				m.globalRow = nextRow(m.globalRow, len(filteredPacks(m.dashboard.Global.Packs, m.filter)), -1)
			}
			m.revealDashboardSelection()
		}
	}
	if m.selecting && m.previewLoad == nil && m.preview == nil && m.previewErr == nil && !m.applying && !m.showingApplyResult {
		return m.updateResourceList(message)
	}
	return m, nil
}

func (m Model) openSelectedPack() (tea.Model, tea.Cmd) {
	pack := m.selectedPack()
	if pack == nil {
		return m, nil
	}
	m.surfaceIndex = preferredSurfaceIndex(*pack, m.project)
	if len(m.lifecycleActions()) == 0 {
		m.inspecting = true
		m.detailScroll = 0
		return m, nil
	}
	m.inspecting = false
	if m.project {
		actions := m.lifecycleActions()
		m.operation = ""
		if len(actions) > 0 {
			m.operation = actions[0]
		}
		if len(actions) > 1 || projectOrphanedExit(m.selectedSurfaceStatus()) {
			m.choosingAction = true
			m.actionChoice = 0
			m.pagedScreenScroll = 0
		} else if m.operation == "install" {
			m.beginSelection()
		} else if m.operation != "" {
			return m.startPreview()
		}
	} else if status := m.selectedSurfaceStatus(); status != nil && (status.Active || status.ControlledCheckActionAvailable) {
		m.choosingAction = true
		m.actionChoice = 0
		m.pagedScreenScroll = 0
		m.operation = firstLifecycleAction(*status)
	} else {
		m.operation = "activate"
		m.beginSelection()
	}
	return m, nil
}

func (m Model) startInitialization() (tea.Model, tea.Cmd) {
	return m.startCatalogOperation(catalogOperationInitialize)
}

func (m Model) startCatalogRefresh() (tea.Model, tea.Cmd) {
	return m.startCatalogOperation(catalogOperationRefresh)
}

func (m Model) startCatalogOperation(operation catalogOperation) (tea.Model, tea.Cmd) {
	m.catalogOperationRunning = true
	m.catalogOperation = operation
	m.catalogOperationResult = false
	m.catalogOperationErr = nil
	m.catalogRefreshes = nil
	m.catalogOperationProgress = nil
	m.pagedScreenScroll = 0
	m.catalogOperationEvents = make(chan tea.Msg, 64)
	events := m.catalogOperationEvents
	run := func() tea.Msg {
		progress := func(detail string) {
			sendOperationEvent(m.ctx, events, catalogOperationProgress{detail: detail})
		}
		var finished catalogOperationFinished
		if operation == catalogOperationRefresh {
			finished.refreshes, finished.err = m.backend.RefreshCatalogs(m.ctx, progress)
		} else {
			finished.err = m.backend.Initialize(m.ctx, progress)
		}
		sendOperationEvent(m.ctx, events, finished)
		close(events)
		return nil
	}
	return m, tea.Batch(run, waitForCatalogOperation(m.ctx, events))
}

func waitForCatalogOperation(ctx context.Context, events <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		select {
		case message, ok := <-events:
			if !ok {
				return catalogOperationFinished{err: ctx.Err()}
			}
			return message
		case <-ctx.Done():
			return catalogOperationFinished{err: ctx.Err()}
		}
	}
}

func sendOperationEvent(ctx context.Context, events chan<- tea.Msg, message tea.Msg) bool {
	select {
	case events <- message:
		return true
	case <-ctx.Done():
		return false
	}
}

func (m Model) startPreview() (tea.Model, tea.Cmd) {
	pack := m.selectedPack()
	if pack == nil {
		return m, nil
	}
	scope := "global"
	projectRoot := ""
	if m.project {
		scope, projectRoot = "project", m.dashboard.Project.Root
	}
	operation := m.operation
	selection := defaultSelection(m.operation, m.project)
	if m.selecting {
		selection.Mode = "custom"
		for _, resource := range operationalRoots(*pack) {
			if m.selectedRoots[resource.Identity] {
				selection.Roots = append(selection.Roots, resource.Identity)
			}
		}
		preserveCustom := false
		if status := m.selectedSurfaceStatus(); m.operation == "configure" && status != nil {
			preserveCustom = status.Selection.Mode == "custom"
		}
		if !preserveCustom && len(selection.Roots) > 0 && len(selection.Roots) == len(operationalRoots(*pack)) {
			selection = Selection{Mode: "all", Roots: []string{}}
		} else if len(selection.Roots) == 0 {
			if m.operation == "configure" {
				operation = "deactivate"
				if m.project {
					operation = "uninstall"
				}
				selection = Selection{Mode: "all"}
			} else {
				m.selectionNotice = "Select at least one resource to activate or install"
				return m, nil
			}
		}
	}
	surface := selectedSurface(*pack, m.surfaceIndex)
	if surface == "" {
		m.selectionNotice = "No supported CLI surface is available"
		return m, nil
	}
	if selection.Mode != "" {
		selection.Client = m.selectedClient
		if !m.selecting {
			selection.Client = ""
			if status := m.selectedSurfaceStatus(); status != nil {
				selection.Client = status.Selection.Client
			}
		}
	}
	return m.requestPreview(PreviewRequest{
		Operation: operation,
		PackID:    pack.ID, Surface: surface, Scope: scope, ProjectRoot: projectRoot,
		Selection: selection,
	})
}

func defaultSelection(operation string, project bool) Selection {
	if operation == "update" || (project && (operation == "activate" || operation == "deactivate" || operation == "uninstall")) {
		return Selection{}
	}
	return Selection{Mode: "all", Roots: []string{}}
}

func (m Model) requestPreview(request PreviewRequest) (tea.Model, tea.Cmd) {
	ctx, cancel := context.WithCancel(m.ctx)
	load := &previewLoad{cancel: cancel}
	m.previewLoad, m.previewRequest = load, request
	m.preview, m.previewErr, m.choosingCheckResult = nil, nil, false
	m.cancelConsent()
	return m, func() tea.Msg {
		preview, err := m.backend.Preview(ctx, request)
		return previewResult{load: load, preview: preview, err: err}
	}
}

func (m Model) updateActionChoice(message tea.KeyPressMsg) (tea.Model, tea.Cmd) {
	pack := m.selectedPack()
	if pack == nil {
		return m, nil
	}
	if key.Matches(message, dashboardKeys.Quit) {
		return m.quit()
	}
	if key.Matches(message, dashboardKeys.Back) {
		m.choosingAction = false
		return m, nil
	}
	surfaces := supportedSurfaces(*pack)
	if (message.Code == tea.KeyRight || message.Code == tea.KeyLeft) && len(surfaces) > 0 {
		direction := 1
		if message.Code == tea.KeyLeft {
			direction = -1
		}
		m.surfaceIndex = nextRow(m.surfaceIndex, len(surfaces), direction)
		m.actionChoice = 0
		if status := m.selectedSurfaceStatus(); status != nil {
			m.operation = firstLifecycleAction(*status)
		}
		return m, nil
	}
	actions := m.lifecycleActions()
	if key.Matches(message, dashboardKeys.Down) {
		m.actionChoice = nextRow(m.actionChoice, len(actions), 1)
	} else if key.Matches(message, dashboardKeys.Up) {
		m.actionChoice = nextRow(m.actionChoice, len(actions), -1)
	} else if key.Matches(message, dashboardKeys.Inspect) && len(actions) > 0 {
		m.operation = actions[m.actionChoice]
		m.choosingAction = false
		if m.operation == "update" || m.operation == "deactivate" || m.operation == "check" || m.operation == "uninstall" || (m.project && m.operation == "activate") {
			return m.startPreview()
		}
		m.beginSelection()
	}
	if len(actions) > 0 {
		m.operation = actions[m.actionChoice]
	}
	return m, nil
}

func firstLifecycleAction(status SurfaceStatus) string {
	return lifecycleActionsForStatus(status)[0]
}

func (m Model) lifecycleActions() []string {
	if pack := m.selectedPack(); pack != nil {
		status := m.selectedSurfaceStatus()
		if m.project && packHasProjectOrphan(*pack) {
			actions := []string{}
			if projectOrphanedExit(status) || (status != nil && status.Active) {
				actions = append(actions, "deactivate")
			}
			if status != nil && status.Installation != "" && status.Installation != "absent" {
				actions = append(actions, "uninstall")
			}
			return actions
		}
		if status != nil && !status.Supported && (status.Active || status.InstalledVersion != "") {
			if m.project {
				actions := []string{}
				if status.Active || status.Runtime == "orphaned" || status.Runtime == "blocked" || status.Runtime == "stale" {
					actions = append(actions, "deactivate")
				}
				if status.Installation != "" && status.Installation != "absent" {
					actions = append(actions, "uninstall")
				}
				return actions
			}
			if status != nil && status.Active {
				return []string{"deactivate"}
			}
			return nil
		}
		if len(supportedSurfaces(*pack)) == 0 && hasInstalledSurface(*pack) {
			return nil
		}
	}
	status := m.selectedSurfaceStatus()
	if m.project {
		return projectLifecycleActionsForStatus(status)
	}
	if status == nil {
		return []string{"activate"}
	}
	return lifecycleActionsForStatus(*status)
}

func lifecycleActionsForStatus(status SurfaceStatus) []string {
	actions := []string{}
	if !status.Active {
		actions = append(actions, "activate")
	} else {
		actions = append(actions, "configure")
		if status.UpdateAvailable {
			actions = append(actions, "update")
		}
		actions = append(actions, "deactivate")
	}
	if status.ControlledCheckActionAvailable {
		actions = append(actions, "check")
	}
	return actions
}

func projectLifecycleOperation(status *SurfaceStatus) string {
	actions := projectLifecycleActionsForStatus(status)
	if len(actions) == 0 {
		return ""
	}
	return actions[0]
}

func projectOrphanedExit(status *SurfaceStatus) bool {
	return status != nil && (status.Runtime == "orphaned" || status.Runtime == "blocked") && (status.Installation == "" || status.Installation == "absent")
}

func packHasProjectOrphan(pack Pack) bool {
	for index := range pack.SurfaceStatuses {
		if projectOrphanedExit(&pack.SurfaceStatuses[index]) {
			return true
		}
	}
	return false
}

func projectLifecycleActionsForStatus(status *SurfaceStatus) []string {
	if status == nil || status.Installation == "" || status.Installation == "absent" {
		return []string{"install"}
	}
	actions := []string{}
	if status.UpdateAvailable {
		actions = append(actions, "update")
	}
	if status.Installation != "installed" {
		return actions
	}
	actions = append([]string{"configure"}, actions...)
	switch status.Runtime {
	case "pending", "blocked", "orphaned":
		actions = append(actions, "activate")
	case "active":
		actions = append(actions, "deactivate")
	case "stale":
		actions = append(actions, "activate", "deactivate")
	}
	if status.ControlledCheckActionAvailable {
		actions = append(actions, "check")
	}
	return append(actions, "uninstall")
}

func (m Model) selectedSurfaceStatus() *SurfaceStatus {
	pack := m.selectedPack()
	if pack == nil {
		return nil
	}
	surface := selectedSurface(*pack, m.surfaceIndex)
	for _, status := range pack.SurfaceStatuses {
		if status.Name == surface {
			copy := status
			return &copy
		}
	}
	return nil
}

func (m Model) resourceSelected(identity string) bool {
	pack := m.selectedPack()
	if pack == nil {
		return false
	}
	surface := selectedSurface(*pack, m.surfaceIndex)
	for _, resource := range pack.Resources {
		if m.selectedRoots[resource.Identity] && (resource.Identity == identity || slices.Contains(resource.SelectionClosures[surface], identity)) {
			return true
		}
	}
	return false
}

func (m *Model) toggleResource(identity string) {
	pack := m.selectedPack()
	if pack == nil {
		return
	}
	m.selectionNotice = ""
	if !m.resourceSelected(identity) {
		m.selectedRoots[identity] = true
		return
	}
	surface := selectedSurface(*pack, m.surfaceIndex)
	consumers := []string{}
	for _, resource := range pack.Resources {
		if m.selectedRoots[resource.Identity] && (resource.Identity == identity || slices.Contains(resource.SelectionClosures[surface], identity)) {
			delete(m.selectedRoots, resource.Identity)
			if resource.Identity != identity {
				consumers = append(consumers, resource.Identity)
			}
		}
	}
	if len(consumers) > 0 {
		m.selectionNotice = "Also deselected dependent resources: " + strings.Join(consumers, ", ") + ". Review before applying."
	}
}

func (m Model) selectedPack() *Pack {
	packs, row := m.dashboard.Global.Packs, m.globalRow
	if m.project {
		packs, row = m.dashboard.Project.Packs, m.projectRow
	}
	packs = filteredPacks(packs, m.filter)
	if row < 0 || row >= len(packs) {
		return nil
	}
	pack := packs[row]
	return &pack
}

func filteredPacks(packs []Pack, filter string) []Pack {
	filter = strings.ToLower(strings.TrimSpace(filter))
	if filter == "" {
		return packs
	}
	result := make([]Pack, 0, len(packs))
	for _, pack := range packs {
		if strings.Contains(strings.ToLower(packSearchText(pack)), filter) {
			result = append(result, pack)
		}
	}
	return result
}

func packSearchText(pack Pack) string {
	values := []string{pack.ID, pack.Description, pack.Catalog}
	values = append(values, pack.Surfaces...)
	values = append(values, pack.Requirements...)
	for _, resource := range pack.Resources {
		values = append(values, resource.Identity, resource.Description)
		values = append(values, resource.Requirements...)
		for _, capability := range resource.SurfaceCapabilities {
			values = append(values, capability.Surface, capability.Type, capability.Tool)
		}
	}
	return strings.Join(values, " ")
}

func boundedRow(row, length int) int {
	if length == 0 || row >= length {
		return 0
	}
	return row
}

func nextRow(row, length, direction int) int {
	if length == 0 {
		return 0
	}
	return (row + direction + length) % length
}

type keyMap struct {
	Up, Down, NextScope, PreviousScope, Inspect, Details, Back, Filter, Health, Help, Reload, CatalogRefresh, Quit key.Binding
}

var dashboardKeys = keyMap{
	Up:             key.NewBinding(key.WithKeys("up", "k"), key.WithHelp("↑/k", "up")),
	Down:           key.NewBinding(key.WithKeys("down", "j"), key.WithHelp("↓/j", "down")),
	NextScope:      key.NewBinding(key.WithKeys("tab", "right"), key.WithHelp("tab/→", "next scope")),
	PreviousScope:  key.NewBinding(key.WithKeys("shift+tab", "left"), key.WithHelp("shift+tab/←", "previous scope")),
	Inspect:        key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "manage")),
	Details:        key.NewBinding(key.WithKeys("i"), key.WithHelp("i", "details")),
	Back:           key.NewBinding(key.WithKeys("esc"), key.WithHelp("esc", "back")),
	Filter:         key.NewBinding(key.WithKeys("/"), key.WithHelp("/", "filter")),
	Health:         key.NewBinding(key.WithKeys("s"), key.WithHelp("s", "health")),
	Help:           key.NewBinding(key.WithKeys("?"), key.WithHelp("?", "help")),
	Reload:         key.NewBinding(key.WithKeys("r"), key.WithHelp("r", "reload")),
	CatalogRefresh: key.NewBinding(key.WithKeys("c"), key.WithHelp("c", "refresh catalogs")),
	Quit:           key.NewBinding(key.WithKeys("q", "ctrl+c"), key.WithHelp("q", "quit")),
}

func (m Model) View() tea.View {
	view := tea.NewView(m.render())
	view.AltScreen = true
	view.MouseMode = tea.MouseModeCellMotion
	view.WindowTitle = "Packy"
	view.BackgroundColor = mochaBase
	view.ForegroundColor = mochaText
	return view
}

func (m Model) render() string {
	if m.terminalUndersized() {
		action := "q quit"
		if m.applying || m.catalogOperationRunning {
			action = "Active operation must finish before exit"
		}
		return m.renderBody(strings.Join([]string{
			titleStyle.Render("Terminal too small"),
			"",
			"Packy needs at least 48 columns and 14 rows to show safety-critical details.",
			"Resize the terminal to continue.",
			"",
			action,
		}, "\n"))
	}
	if !m.loaded {
		return m.renderPagedScreen("Packy health", "Loading workspace state", "Loading Packy health…", "Please wait")
	}
	if m.applying {
		return m.renderApplyProgress()
	}
	if m.showingApplyResult {
		return m.renderApplyResult()
	}
	if m.err != nil {
		return m.renderPagedScreen("Packy health", "Unable to load dashboard", severityMarker("FAIL")+" "+m.err.Error(), "r reload · q quit")
	}
	if m.catalogOperationRunning {
		return m.renderCatalogOperationProgress()
	}
	if m.catalogOperationResult {
		return m.renderCatalogOperationResult()
	}
	if m.previewLoad != nil {
		return m.renderPagedScreen("Immutable lifecycle preview", "Creating immutable preview…", "Inspecting the exact plan and safety boundaries", "Esc cancel · q quit")
	}
	if m.choosingAction {
		return m.renderActionChoice()
	}
	if m.previewErr != nil {
		return m.renderPagedScreen("Immutable lifecycle preview", "Unable to create preview", severityMarker("FAIL")+" "+m.previewErr.Error(), "Esc back · q quit")
	}
	if m.preview != nil {
		if m.choosingCheckResult {
			return m.renderControlledCheckResult()
		}
		if m.consenting {
			return m.renderConsent()
		}
		return m.renderPreviewViewport(m.renderPreview(*m.preview))
	}
	if m.selecting {
		return m.renderSelection()
	}
	if m.inspecting {
		return m.renderDetail()
	}

	return m.renderDashboard()
}

func (m Model) renderDashboard() string {
	content, help := m.dashboardContent()
	return m.renderDashboardViewport(content, help)
}

func (m Model) dashboardContent() (string, string) {
	globalEmpty := "No reviewed Packs are available"
	projectEmpty := "No reviewed Packs are available in this project scope"
	if strings.TrimSpace(m.filter) != "" {
		globalEmpty, projectEmpty = "No reviewed Packs match the filter", "No reviewed Packs match the filter"
	}
	width := m.width
	if width <= 0 {
		width = 100
	}
	contentWidth := m.contentWidth()
	header := m.renderDashboardHeader(contentWidth)
	health := panel(m.renderHealth(), contentWidth, false)
	setup := m.renderSetup()
	if setup != "" {
		setup = "\n" + panel(setup, contentWidth, m.dashboard.Setup.InitializationAvailable)
	}

	globalPacks := filteredPacks(m.dashboard.Global.Packs, m.filter)
	projectPacks := filteredPacks(m.dashboard.Project.Packs, m.filter)
	globalWidth, projectWidth := contentWidth, contentWidth
	if width >= 96 {
		globalWidth = (contentWidth - 2) / 2
		projectWidth = contentWidth - globalWidth - 2
	}
	global := panel(m.renderScope("Workstation · global", globalPacks, m.globalRow, !m.project, globalEmpty, panelTextWidth(globalWidth)), globalWidth, !m.project)
	project := panel(m.renderProjectScope(projectPacks, projectEmpty, panelTextWidth(projectWidth)), projectWidth, m.project)
	scopes := global + "\n" + project
	if width >= 96 {
		scopes = lipgloss.JoinHorizontal(lipgloss.Top, global, "  ", project)
	}
	filter := ""
	if m.filtering || m.filter != "" {
		matches := len(globalPacks) + len(projectPacks)
		filter = "\n" + lipgloss.NewStyle().Foreground(mochaYellow).Render("Filter: ") + m.filter + dimStyle.Render(fmt.Sprintf(" · %d matches", matches))
		if m.filtering {
			filter += lipgloss.NewStyle().Foreground(mochaMauve).Render("▌") + "  " + dimStyle.Render("Esc clear")
		}
	}
	help := "Enter manage · i details · ↑/↓ select\nTab scope · / filter · ? help · q quit"
	if m.dashboard.Setup.InitializationAvailable {
		help = m.help.ShortHelpView(setupHelpBindings())
	}
	if m.showHelp {
		help = "j/k or arrows select · Tab/Shift+Tab scope · Enter manage · i details · s health · wheel or PgUp/PgDn scroll · / filter · Esc back · ? hide · r reload · c refresh catalogs · q/Ctrl+C quit"
	}
	catalog := ""
	if len(m.dashboard.Catalogs) > 0 {
		catalog = "\n" + lipgloss.NewStyle().Width(contentWidth).Render(m.renderCatalogs(contentWidth))
	}
	content := strings.Join([]string{header, "", health + setup, "", scopes + filter + catalog}, "\n")
	return content, help
}

func (m Model) renderCatalogs(width int) string {
	if !m.showHelp {
		lines := []string{sectionTitleStyle.Render("◇ Reviewed Pack catalogs") + "  " + dimStyle.Render("· c refresh · ? details")}
		return strings.Join(append(lines, catalogRows(m.dashboard.Catalogs, width)...), "\n")
	}
	lines := []string{sectionTitleStyle.Render("◇ Reviewed Pack catalogs") + "  " + dimStyle.Render("· c refresh")}
	for _, catalog := range m.dashboard.Catalogs {
		trust := "  Trust: " + trustStyle(catalog).Render(trustLabel(catalog))
		if catalog.Workflow != "" {
			trust += " by " + catalog.Workflow
		}
		if catalog.WeakerTrust {
			trust += ". Packy relies on GitHub access control instead of build provenance."
		}
		lines = append(lines, catalog.Repository, trust, "  Selected snapshot: "+catalog.SnapshotID, "  Inventory: "+packCount(catalog.Packs))
		if catalog.Digest != "" {
			lines = append(lines, "  Catalog digest: "+catalog.Digest)
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) packCatalog(repository string) Catalog {
	for _, catalog := range m.dashboard.Catalogs {
		if catalog.Repository == repository {
			return catalog
		}
	}
	return Catalog{}
}

func trustLabel(catalog Catalog) string {
	if catalog.WeakerTrust {
		return catalog.Trust + " (weaker)"
	}
	return catalog.Trust
}

var weakerTrustStyle = lipgloss.NewStyle().Foreground(mochaYellow)

func trustStyle(catalog Catalog) lipgloss.Style {
	if catalog.WeakerTrust {
		return weakerTrustStyle
	}
	return lipgloss.NewStyle().Foreground(mochaGreen)
}

func catalogRows(catalogs []Catalog, width int) []string {
	repositoryWidth, trustWidth, snapshotWidth := 0, 0, 0
	for _, catalog := range catalogs {
		repositoryWidth = max(repositoryWidth, len(catalog.Repository))
		trustWidth = max(trustWidth, len(trustLabel(catalog)))
		snapshotWidth = max(snapshotWidth, len(catalog.SnapshotID))
	}
	if repositoryWidth+trustWidth+snapshotWidth+4 > width {
		snapshotWidth = min(snapshotWidth, 12)
	}
	repositoryWidth = min(repositoryWidth, max(width-trustWidth-snapshotWidth-4, 1))
	rows := make([]string, 0, len(catalogs))
	for _, catalog := range catalogs {
		repository := elideRepository(catalog.Repository, repositoryWidth)
		trust := trustStyle(catalog).Render(fmt.Sprintf("%-*s", trustWidth, trustLabel(catalog)))
		snapshot := catalog.SnapshotID[:min(snapshotWidth, len(catalog.SnapshotID))]
		rows = append(rows, repository+strings.Repeat(" ", repositoryWidth-ansi.StringWidth(repository))+"  "+trust+"  "+snapshot)
	}
	return rows
}

func elideRepository(repository string, width int) string {
	if fitted := fitRepository(repository, width); fitted != "" {
		return fitted
	}
	_, name, _ := strings.Cut(repository, "/")
	return "…/" + ansi.Truncate(name, max(width-2, 1), "…")
}

func fitRepository(repository string, width int) string {
	if len(repository) <= width {
		return repository
	}
	if _, name, ok := strings.Cut(repository, "/"); ok && len(name)+2 <= width {
		return "…/" + name
	}
	return ""
}

func packCount(packs int) string {
	if packs == 1 {
		return "1 Pack"
	}
	return fmt.Sprintf("%d Packs", packs)
}

func (m Model) dashboardActive() bool {
	return m.loaded && m.err == nil && !m.applying && !m.showingApplyResult && !m.catalogOperationRunning && !m.catalogOperationResult &&
		m.previewLoad == nil && !m.choosingAction && m.previewErr == nil && m.preview == nil && !m.selecting && !m.inspecting
}

func (m Model) dashboardScrollMetrics() (int, int) {
	content, footer := m.dashboardContent()
	layout := m.dashboardViewportLayout(content, footer)
	return layout.visible, layout.maxOffset
}

func (m *Model) revealDashboardSelection() {
	if !m.dashboardActive() {
		return
	}
	content, footer := m.dashboardContent()
	layout := m.dashboardViewportLayout(content, footer)
	m.dashboardScroll = min(max(m.dashboardScroll, 0), layout.maxOffset)
	pack := m.selectedPack()
	if pack == nil {
		return
	}
	needle := "› " + pack.ID + "  "
	for line, rendered := range layout.bodyLines {
		if !strings.Contains(ansi.Strip(rendered), needle) {
			continue
		}
		if line < m.dashboardScroll {
			m.dashboardScroll = line
		} else if line >= m.dashboardScroll+layout.visible {
			m.dashboardScroll = line - layout.visible + 1
		}
		m.dashboardScroll = min(max(m.dashboardScroll, 0), layout.maxOffset)
		return
	}
}

func (m Model) renderDashboardHeader(width int) string {
	left := brandStyle.Render("PACKY") + "  " + titleStyle.Render("Packy health · workspace control")
	right := statusBadge(m.dashboard.Health.Status)
	if lipgloss.Width(left)+lipgloss.Width(right)+2 > width {
		return left + "\n" + right
	}
	return left + strings.Repeat(" ", width-lipgloss.Width(left)-lipgloss.Width(right)) + right
}

func (m Model) renderHealth() string {
	metrics := strings.Join([]string{
		metric(m.dashboard.Health.Passes, "passing", mochaGreen),
		metric(m.dashboard.Health.Warnings, "warnings", mochaYellow),
		metric(m.dashboard.Health.Failures, "failures", mochaRed),
	}, "   ")
	disclosure := "s details"
	if m.healthExpanded {
		disclosure = "s collapse"
	}
	lines := []string{sectionTitleStyle.Render("◆ System health") + "  " + metrics + "  " + dimStyle.Render("· "+disclosure)}
	if !m.healthExpanded {
		return strings.Join(lines, "\n")
	}
	checks := m.dashboard.Health.Checks
	limit := len(checks)
	if m.height > 0 && m.height <= 26 {
		limit = min(limit, 2)
	} else if m.height > 0 && m.height <= 34 {
		limit = min(limit, 4)
	}
	for _, check := range checks[:limit] {
		lines = append(lines, severityMarker(check.Severity)+" "+check.Severity+"  "+lipgloss.NewStyle().Bold(true).Render(check.Name)+"  "+mutedStyle.Render(check.Detail))
	}
	if hidden := len(checks) - limit; hidden > 0 {
		lines = append(lines, dimStyle.Render(fmt.Sprintf("… %d more checks · run packy doctor for the complete report", hidden)))
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderProjectScope(packs []Pack, empty string, width int) string {
	if !m.dashboard.Project.Available {
		return strings.Join([]string{
			sectionTitleStyle.Render("Current project"),
			dimStyle.Render("No Git project"),
			mutedStyle.Render("Global inspection remains available"),
		}, "\n")
	}
	content := m.renderScope("Current project", packs, m.projectRow, m.project, empty, width)
	if interruption := m.dashboard.Project.Interruption; interruption.Code != "" {
		content += "\n" + severityMarker("FAIL") + " Installation: interrupted · " + interruption.Code + "\n" + interruption.Cause + "\nRemediation: " + interruption.Remediation
	}
	return content + "\n" + dimStyle.Render(m.dashboard.Project.Root)
}

func (m Model) terminalUndersized() bool {
	return (m.width > 0 && m.width < 48) || (m.height > 0 && m.height < 14)
}

func (m Model) renderSetup() string {
	if !m.dashboard.Setup.InitializationAvailable && len(m.dashboard.Setup.Blockers) == 0 {
		return ""
	}
	lines := []string{sectionTitleStyle.Render("◇ Setup required")}
	for _, blocker := range m.dashboard.Setup.Blockers {
		lines = append(lines, severityMarker("FAIL")+" Blocked: "+blocker.Cause)
		if len(blocker.AffectedActions) > 0 {
			lines = append(lines, "Affected actions: "+strings.Join(blocker.AffectedActions, ", "))
		}
	}
	if m.dashboard.Setup.InitializationAvailable {
		lines = append(lines, "", selectedRowStyle.Padding(0, 1).Render("› Initialize Packy")+" · selected")
	}
	return strings.Join(lines, "\n")
}

func (m Model) renderCatalogOperationProgress() string {
	title, status, waiting, acquiring := "Packy initialization", "Initialization in progress", "Packy will return when initialization finishes", "Acquiring the latest official Catalog Snapshot…"
	if m.catalogOperation == catalogOperationRefresh {
		title, status, waiting, acquiring = "Catalog refresh", "Catalog refresh in progress", "Packy will return when catalog refresh finishes", "Acquiring the latest Catalog Snapshot of every registered catalog…"
	}
	lines := []string{sectionHeading("Progress", 0)}
	if len(m.catalogOperationProgress) == 0 {
		lines = append(lines, acquiring)
	} else {
		for _, detail := range m.catalogOperationProgress {
			lines = append(lines, "  "+detail)
		}
	}
	content := strings.Join(lines, "\n")
	return m.renderViewportScreen(title, status, content, waiting, m.viewportMaxOffset(content))
}

func (m Model) catalogOperationFailed() bool {
	return m.catalogOperationErr != nil || slices.ContainsFunc(m.catalogRefreshes, func(refresh CatalogRefresh) bool { return refresh.Err != nil })
}

func (m Model) renderCatalogOperationResult() string {
	failed := m.catalogOperationFailed()
	action := "Enter dashboard"
	if failed {
		action = "Enter retry"
	}
	lines := []string{statusBadge(map[bool]string{true: "failed", false: "verified"}[failed])}
	if m.catalogOperation == catalogOperationRefresh {
		if failed && m.catalogOperationErr == nil && slices.ContainsFunc(m.catalogRefreshes, func(refresh CatalogRefresh) bool { return refresh.Err == nil }) {
			lines[0] = statusBadge("partial")
		}
		return m.renderPagedScreen("Catalog refresh", m.catalogRefreshStatus(), strings.Join(append(lines, m.catalogRefreshLines()...), "\n"), action+" · Esc dashboard · q quit")
	}
	status := "Initialization succeeded"
	if failed {
		status = "Initialization failed"
	}
	lines = append(lines, sectionHeading("Activity", 0))
	for _, detail := range m.catalogOperationProgress {
		lines = append(lines, "  "+detail)
	}
	if m.catalogOperationErr != nil {
		lines = append(lines, "", m.catalogOperationErr.Error())
	}
	return m.renderPagedScreen("Packy initialization", status, strings.Join(lines, "\n"), action+" · Esc dashboard · q quit")
}

func (m Model) catalogRefreshStatus() string {
	if m.catalogOperationErr != nil {
		return "Catalog refresh failed"
	}
	failed := 0
	for _, refresh := range m.catalogRefreshes {
		if refresh.Err != nil {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Sprintf("Catalog refresh failed for %d of %d catalogs", failed, len(m.catalogRefreshes))
	}
	return "Catalog refresh succeeded"
}

func (m Model) catalogRefreshLines() []string {
	lines := []string{sectionHeading("Catalogs", len(m.catalogRefreshes))}
	header := func(severity, repository string) string {
		marker := severityMarker(severity)
		return marker + " " + elideRepository(repository, m.viewportTextWidth()-ansi.StringWidth(marker)-1)
	}
	for _, refresh := range m.catalogRefreshes {
		if refresh.Err == nil {
			outcome := "  unchanged at Catalog Snapshot "
			if refresh.Changed {
				outcome = "  selected Catalog Snapshot "
			}
			lines = append(lines, header("PASS", refresh.Repository), outcome+refresh.SnapshotID)
			continue
		}
		lines = append(lines, header("FAIL", refresh.Repository))
		if refresh.SnapshotID != "" {
			lines = append(lines, "  failed and keeps Catalog Snapshot "+refresh.SnapshotID)
		}
		lines = append(lines, "  "+refresh.Err.Error())
	}
	if m.catalogOperationErr != nil {
		lines = append(lines, "", m.catalogOperationErr.Error())
	}
	return lines
}

func (m Model) renderBody(content string) string {
	style := bodyStyle
	if m.width > 0 {
		style = style.Width(m.width)
	}
	return style.Render(content)
}

func (m Model) renderScope(title string, packs []Pack, row int, selected bool, empty string, width int) string {
	if selected {
		title += " · selected"
	}
	titleLine := sectionTitleStyle.Render(title)
	if selected {
		titleLine = lipgloss.NewStyle().Bold(true).Foreground(mochaBlue).Render(title)
	}
	lines := []string{titleLine}
	if len(packs) == 0 {
		return strings.Join(append(lines, dimStyle.Render(empty)), "\n")
	}
	visible, offset := m.visibleScopePacks(packs, row, selected)
	for index, pack := range visible {
		current := selected && offset+index == row
		label := pack.ID + "  " + pack.Version
		rowText := "  " + pack.ID + "  " + versionStyle.Render(pack.Version)
		used := ansi.StringWidth(rowText)
		if current {
			used = ansi.StringWidth(" › " + label + "  · selected")
		}
		marker := ""
		if registered := m.packCatalog(pack.Catalog); registered.WeakerTrust {
			marker = " (" + registered.Trust + ")"
		}
		styledMarker := weakerTrustStyle.Render(marker)
		catalog := fitRepository(pack.Catalog, width-used-2-len(marker))
		if catalog != "" {
			label += "  " + catalog + marker
			rowText += "  " + dimStyle.Render(catalog) + styledMarker
		}
		if current {
			rowText = selectedRowStyle.Padding(0, 1).Render("› "+label) + " · selected"
		}
		lines = append(lines, rowText)
		if catalog == "" && pack.Catalog != "" {
			if repository := fitRepository(pack.Catalog, width-4-len(marker)); repository != "" {
				lines = append(lines, "    "+dimStyle.Render(repository)+styledMarker)
			} else {
				lines = append(lines, "    "+dimStyle.Render(elideRepository(pack.Catalog, width-4)))
				if marker != "" {
					lines = append(lines, "    "+weakerTrustStyle.Render(strings.TrimSpace(marker)))
				}
			}
		}
		if current && pack.Description != "" {
			lines = append(lines, "  "+mutedStyle.Render(pack.Description))
		}
	}
	if hidden := len(packs) - len(visible); hidden > 0 {
		lines = append(lines, dimStyle.Render(fmt.Sprintf("… %d more · ↑/↓ navigate", hidden)))
	}
	return strings.Join(lines, "\n")
}

func (m Model) visibleScopePacks(packs []Pack, row int, selected bool) ([]Pack, int) {
	limit := len(packs)
	if m.height > 0 && m.height <= 26 {
		limit = min(limit, 2)
	} else if m.height > 0 && m.height <= 34 {
		limit = min(limit, 4)
	}
	if limit == len(packs) {
		return packs, 0
	}
	offset := 0
	if selected && row >= limit {
		offset = row - limit + 1
	}
	return packs[offset : offset+limit], offset
}

func (m Model) renderDetail() string {
	pack := m.selectedPack()
	if pack == nil {
		return m.renderViewportScreen("Pack details", "Dashboard", "No Pack selected", "Esc back", 0)
	}
	scope := "Workstation · global"
	subtitle := pack.ID + " " + pack.Version + "  ·  " + scope
	if m.project {
		scope = "Current project"
		subtitle = pack.ID + " " + pack.Version + "  ·  " + scope + "  ·  " + m.dashboard.Project.Root
	}
	return m.renderViewportScreen("Pack details · "+scope, subtitle, m.renderDetailContent(*pack), m.detailAction()+" · Esc back · / filter · r reload · q quit", m.detailScroll)
}

func (m Model) renderDetailContent(pack Pack) string {
	lines := []string{sectionHeading("About this Pack", 0), pack.Description}
	if pack.Catalog != "" {
		catalog := "Catalog: " + pack.Catalog
		if registered := m.packCatalog(pack.Catalog); registered.WeakerTrust {
			marker := weakerTrustStyle.Render(trustLabel(registered))
			if ansi.StringWidth(catalog+" · "+marker) <= m.viewportTextWidth() {
				catalog += " · " + marker
			} else {
				catalog += "\nTrust: " + marker
			}
		}
		lines = append(lines, catalog)
	}
	lines = append(lines, "Requirements: "+joinOrNone(pack.Requirements), "", sectionHeading("Resources", len(pack.Resources)))
	if len(pack.Resources) == 0 {
		lines = append(lines, dimStyle.Render("none"))
	}
	for _, resource := range pack.Resources {
		line := lipgloss.NewStyle().Bold(true).Foreground(mochaBlue).Render("• "+resource.Identity) + "  " + roleBadge(resource.Role)
		if resource.Description != "" {
			line += "\n  " + mutedStyle.Render(resource.Description)
		}
		lines = append(lines, line)
		for _, definition := range resource.Definitions {
			lines = append(lines, "  "+definition)
		}
		if len(resource.Requirements) > 0 {
			lines = append(lines, "  "+dimStyle.Render("requires ")+strings.Join(resource.Requirements, ", "))
		}
		if len(resource.Conflicts) > 0 {
			lines = append(lines, "  "+lipgloss.NewStyle().Foreground(mochaRed).Render("conflicts ")+strings.Join(resource.Conflicts, ", "))
		}
	}
	lines = append(lines, "", sectionHeading("Conflicts and exclusions", len(pack.Exclusions)))
	if len(pack.Exclusions) == 0 {
		lines = append(lines, dimStyle.Render("none"))
	}
	for _, exclusion := range pack.Exclusions {
		identity := exclusion.ID
		qualifiers := make([]string, 0, 3)
		if exclusion.Surface != "" {
			qualifiers = append(qualifiers, "surface="+exclusion.Surface)
		}
		if exclusion.Mode != "" {
			qualifiers = append(qualifiers, "mode="+exclusion.Mode)
		}
		if exclusion.Code != "" {
			qualifiers = append(qualifiers, "code="+exclusion.Code)
		}
		if len(qualifiers) > 0 {
			identity += " (" + strings.Join(qualifiers, ", ") + ")"
		}
		lines = append(lines, lipgloss.NewStyle().Foreground(mochaRed).Render("• "+identity)+" — "+mutedStyle.Render(exclusion.Reason))
	}
	lines = append(lines, "", sectionHeading("CLI surfaces and status", len(pack.SurfaceStatuses)))
	if len(pack.SurfaceStatuses) == 0 && len(pack.Surfaces) > 0 {
		lines = append(lines, "Available on: "+strings.Join(pack.Surfaces, ", "))
	}
	for _, status := range pack.SurfaceStatuses {
		if !status.Supported {
			lines = append(lines, lipgloss.NewStyle().Bold(true).Render(status.Name+": unsupported")+"  "+statusBadge("unsupported"))
			if !status.Active && status.InstalledVersion == "" {
				continue
			}
			lines = append(lines, "  Current catalog does not support this surface; installed receipt evidence follows")
		} else {
			lines = append(lines, lipgloss.NewStyle().Bold(true).Foreground(mochaSapphire).Render("◆ "+status.Name+": supported")+"  "+statusBadge("supported"))
		}
		if m.project {
			installation, runtime := status.Installation, status.Runtime
			if installation == "" {
				installation = "absent"
			}
			if runtime == "" {
				runtime = "pending"
			}
			lines = append(lines, "  Project installation: "+installation, "  Personal runtime activation: "+runtime)
		}
		if status.Active {
			lines = append(lines, "  Installed version: "+status.InstalledVersion)
		}
		if status.UpdateAvailable || status.CatalogUpdateAvailable {
			lines = append(lines, "  Update available")
		}
		if status.HistoricalEvidenceMessage != "" {
			lines = append(lines, "  Historical evidence: unavailable; "+status.HistoricalEvidenceMessage)
		}
		lines = append(lines,
			fmt.Sprintf("  configured=%s authorized=%s usable=%s", status.Configured, status.Authorized, status.Usable),
			fmt.Sprintf("  Controlled runtime check: state=%s result=%s", status.ControlledCheckState, status.ControlledCheckResult),
			fmt.Sprintf("  observed_at=%s", status.ControlledCheckObserved),
			fmt.Sprintf("  identity=%s", status.ControlledCheckIdentity),
			fmt.Sprintf("  Ownership: %d projected paths", status.Ownership),
			fmt.Sprintf("  Drift: %d projections", status.Drift),
			"  Blockers: "+joinOrNone(status.Blockers),
			"  Pending actions: "+joinOrNone(status.PendingActions),
			"  Evidence: "+joinOrNone(status.Evidence),
		)
		for _, condition := range status.Conditions {
			lines = append(lines, fmt.Sprintf("  Readiness condition: dimension=%s  value=%s  reason=%s\n  %s", condition.Dimension, condition.Value, condition.Reason, condition.Message))
		}
	}
	return strings.Join(lines, "\n")
}

func (m Model) detailAction() string {
	action := "Enter select resources"
	if !m.project {
		actions := m.lifecycleActions()
		if len(actions) == 0 {
			action = "No applicable global action"
		} else if len(actions) > 1 {
			action = "Enter choose lifecycle action"
		} else if len(actions) == 1 && actions[0] == "check" {
			action = "Enter select resources for controlled runtime check"
		} else if len(actions) == 1 && actions[0] == "deactivate" {
			action = "Enter choose lifecycle action"
		}
	}
	if m.project {
		actions := m.lifecycleActions()
		switch {
		case projectOrphanedExit(m.selectedSurfaceStatus()):
			action = "Enter choose project lifecycle action"
		case len(actions) > 1:
			action = "Enter choose project lifecycle action"
		case len(actions) == 0:
			action = "No applicable project action"
		case actions[0] == "install":
			action = "Enter select resources for project installation"
		case actions[0] == "activate":
			action = "Enter preview personal project activation"
		case actions[0] == "update":
			action = "Enter preview project update"
		case actions[0] == "deactivate":
			action = "Enter preview personal project deactivation"
		case actions[0] == "check":
			action = "Enter preview controlled runtime check"
		case actions[0] == "uninstall":
			action = "Enter preview project Pack uninstall"
		}
	}
	return action
}

func (m Model) detailViewportMaxOffset() int {
	pack := m.selectedPack()
	if pack == nil {
		return 0
	}
	return m.viewportMaxOffset(m.renderDetailContent(*pack))
}

func (m Model) renderActionChoice() string {
	pack := m.selectedPack()
	if pack == nil {
		return m.renderPagedScreen("Choose lifecycle action", "Pack details", "No Pack selected", "Esc back")
	}
	surface := selectedSurface(*pack, m.surfaceIndex)
	title, scope := "Choose lifecycle action", "Workstation · global"
	if m.project {
		title, scope = "Choose project lifecycle action", "Current project"
	}
	lines := []string{sectionHeading("Available actions", len(m.lifecycleActions())), "CLI surface: " + surface + " · selected (←/→ change surface)", ""}
	for index, action := range m.lifecycleActions() {
		label := lifecycleActionLabel(action)
		if m.project {
			switch action {
			case "configure":
				label = "Configure project resources"
			case "activate":
				label = "Activate for me"
			case "deactivate":
				label = "Deactivate for me"
			}
		}
		row := "  " + label
		if index == m.actionChoice {
			row = selectedRowStyle.Padding(0, 1).Render("› " + label + " · selected")
		}
		lines = append(lines, row)
	}
	return m.renderPagedScreen(title, pack.ID+" · "+surface+" · "+scope, strings.Join(lines, "\n"), "↑/↓ choose · Enter continue · Esc back · q quit")
}

func lifecycleActionLabel(action string) string {
	if action == "configure" {
		return "Configure resources"
	}
	if action == "check" {
		return "Controlled runtime check"
	}
	return strings.ToUpper(action[:1]) + action[1:]
}

func operationalRoots(pack Pack) []Resource {
	result := []Resource{}
	for _, resource := range pack.Resources {
		if selectableResource(resource) {
			result = append(result, resource)
		}
	}
	return result
}

func selectableResource(resource Resource) bool {
	return resource.Role == "root" || resource.Role == "operational" || resource.Role == "dependency"
}

func hasInstalledSurface(pack Pack) bool {
	for _, status := range pack.SurfaceStatuses {
		if status.Active || status.InstalledVersion != "" {
			return true
		}
	}
	return false
}

func supportedSurfaces(pack Pack) []string {
	result := []string{}
	for _, status := range pack.SurfaceStatuses {
		if status.Supported || status.Active || status.InstalledVersion != "" {
			result = append(result, status.Name)
		}
	}
	if len(pack.SurfaceStatuses) == 0 {
		result = append(result, pack.Surfaces...)
	}
	return result
}

func selectedSurface(pack Pack, index int) string {
	surfaces := supportedSurfaces(pack)
	if len(surfaces) == 0 {
		return ""
	}
	return surfaces[boundedRow(index, len(surfaces))]
}

func preferredSurfaceIndex(pack Pack, project bool) int {
	if !project {
		for index, surface := range supportedSurfaces(pack) {
			for _, status := range pack.SurfaceStatuses {
				if status.Name == surface && !status.Supported && status.Active {
					return index
				}
			}
		}
		return 0
	}
	for index, surface := range supportedSurfaces(pack) {
		for statusIndex := range pack.SurfaceStatuses {
			status := &pack.SurfaceStatuses[statusIndex]
			if status.Name == surface && projectOrphanedExit(status) {
				return index
			}
		}
	}
	for index, surface := range supportedSurfaces(pack) {
		for _, status := range pack.SurfaceStatuses {
			if status.Name == surface && status.Installation != "" && status.Installation != "absent" {
				return index
			}
		}
	}
	return 0
}

func (m Model) renderPreview(preview Preview) string {
	selection := "Full Pack"
	if preview.Selection.Mode == "custom" {
		selection = "Advanced · " + joinOrNone(preview.Selection.Roots)
	}
	title := "Immutable lifecycle preview"
	if preview.Operation == "check" {
		title = "Immutable controlled runtime check"
	}
	lines := []string{
		titleStyle.Render(title),
		preview.Operation + " " + preview.PackID + " " + preview.PackVersion + " · " + preview.Surface + " · " + preview.Scope,
	}
	if preview.Selection.Client != "" {
		lines = append(lines, "Custom-agent client: "+preview.Selection.Client+" · scope: "+preview.Scope)
	}
	if preview.ProjectRoot != "" {
		lines = append(lines, "Project root: "+preview.ProjectRoot)
	}
	if preview.Recovery != "" {
		lines = append(lines, preview.Recovery)
	}
	if preview.ValidityIdentity != "" {
		lines = append(lines, "Validity identity: "+preview.ValidityIdentity)
	}
	if preview.ProjectionRevision != "" {
		lines = append(lines, "Projection revision: "+preview.ProjectionRevision)
	}
	if len(preview.Instructions) > 0 {
		lines = append(lines, "", "Check instructions")
		for _, instruction := range preview.Instructions {
			lines = append(lines, "  "+instruction)
		}
	}
	lines = append(lines, preview.ID+" · "+preview.Digest, "Disposition: "+preview.Disposition, "Selection: "+selection, "", "Dependency closure")
	if len(preview.Resources) == 0 {
		lines = append(lines, "  none")
	}
	lines = append(lines, preview.ResourceDefinitions...)
	for _, resource := range preview.Resources {
		line := "  " + resource.Identity + " [" + resource.Role + "]"
		if len(resource.DependencyChain) > 1 {
			line += " · " + strings.Join(resource.DependencyChain, " → ")
		}
		lines = append(lines, line)
	}
	lines = append(lines, "", "Authorities")
	if len(preview.Authorities) == 0 {
		lines = append(lines, "  none")
	}
	for _, authority := range preview.Authorities {
		lines = append(lines, "  "+authority.Resource+" — "+authority.Detail)
	}
	lines = append(lines, "", "Effects")
	if len(preview.Effects) == 0 {
		lines = append(lines, "  none")
	}
	for _, effect := range preview.Effects {
		line := "  " + effect.Kind + " — " + effect.Target
		if effect.Description != "" {
			line += " — " + effect.Description
		}
		lines = append(lines, line)
	}
	if preview.Scope == "global" {
		if preview.Diff.BaselineAvailable {
			lines = append(lines, "", "Contract diff baseline: available")
		} else {
			lines = append(lines, "", "Contract diff baseline: unavailable ("+preview.Diff.UnavailableReason+")",
				"  Prior resource contract is unavailable; empty categories do not mean no changes.")
		}
	}
	lines = append(lines, "", "Diff",
		"  Added: "+joinOrNone(preview.Diff.Added),
		"  Changed: "+joinOrNone(preview.Diff.Changed),
		"  Removed: "+joinOrNone(preview.Diff.Removed),
		"  Retained: "+joinOrNone(preview.Diff.Retained),
		"", "Blockers: "+renderPreviewBlockers(preview.Blockers), "", "Phases")
	if len(preview.Phases) == 0 {
		lines = append(lines, "  none")
	}
	for _, phase := range preview.Phases {
		approval := "no approval"
		if phase.ApprovalRequired {
			approval = "approval required"
		}
		lines = append(lines, "  "+phase.Kind+" · "+approval)
		for _, action := range phase.Actions {
			lines = append(lines, "    "+action)
		}
	}
	lines = append(lines, "", "Pending actions: "+joinOrNone(preview.PendingActions))
	if preview.Stale {
		lines = append(lines, "", "Stale preview — "+preview.StaleReason, "Create a fresh preview before continuing")
	}
	if previewCanApply(preview) {
		lines = append(lines, "", "Enter continue to consent · Esc back · q quit")
	} else {
		lines = append(lines, "", "Continue unavailable · Esc back · q quit")
	}
	return strings.Join(lines, "\n")
}

func previewCanApply(preview Preview) bool {
	operationSupported := preview.Operation == "activate" || preview.Operation == "update" || preview.Operation == "configure" || preview.Operation == "deactivate" || preview.Operation == "check"
	disposition := preview.Disposition == "applicable"
	if preview.Scope == "project" {
		operationSupported = operationSupported || preview.Operation == "install" || preview.Operation == "uninstall"
		disposition = preview.Disposition == "previewable"
	}
	return operationSupported && disposition && !preview.Stale && len(requiredConsentPhases(preview)) > 0
}

func requiredConsentPhases(preview Preview) []PreviewPhase {
	phases := make([]PreviewPhase, 0, len(preview.Phases))
	for _, phase := range preview.Phases {
		if phase.ApprovalRequired {
			phases = append(phases, phase)
		}
	}
	return phases
}

func (m *Model) cancelConsent() {
	m.consenting, m.consentIndex, m.consentApprove, m.approvedPhases, m.controlledCheckResult = false, 0, false, nil, ""
}

func (m Model) reloadAfterProjectCancellation() (tea.Model, tea.Cmd) {
	m.loaded, m.preview, m.previewErr, m.selecting, m.inspecting = false, nil, nil, false, false
	return m, m.Init()
}

func (m Model) startApply(request ApplyRequest) (tea.Model, tea.Cmd) {
	m.applying = true
	m.applyPhase = "revalidation"
	m.applyStartedAt = m.clock()
	m.applyEvents = make(chan tea.Msg, 64)
	m.applyContext = context.WithoutCancel(m.ctx)
	m.applyReloadComplete = false
	m.deferredQuit = false
	events := m.applyEvents
	applyCtx := m.applyContext
	apply := func() tea.Msg {
		result, err := m.backend.Apply(applyCtx, request, func(progress ApplyProgress) {
			sendOperationEvent(applyCtx, events, applyProgressMessage{phase: progress.Phase})
		})
		sendOperationEvent(applyCtx, events, applyFinished{result: result, err: err})
		close(events)
		return nil
	}
	return m, tea.Batch(apply, waitForApply(applyCtx, events), m.applySpinner.Tick)
}

func waitForApply(ctx context.Context, events <-chan tea.Msg) tea.Cmd {
	return func() tea.Msg {
		select {
		case message, ok := <-events:
			if !ok {
				return applyFinished{err: ctx.Err()}
			}
			return message
		case <-ctx.Done():
			return applyFinished{err: ctx.Err()}
		}
	}
}

func (m Model) quit() (tea.Model, tea.Cmd) {
	if m.cancel != nil {
		m.cancel()
	}
	return m, tea.Quit
}

func (m *Model) leaveApplyResult() {
	m.showingApplyResult, m.applyErr, m.applyReloadComplete, m.applyReloaded, m.deferredQuit = false, nil, false, false, false
	m.applyReloadErr = nil
	m.applyOutcome = ApplyResult{}
	m.resultDetailsExpanded = false
}

func (m Model) renderConsent() string {
	phases := requiredConsentPhases(*m.preview)
	phase := phases[m.consentIndex]
	title := fmt.Sprintf("Consent %d of %d", m.consentIndex+1, len(phases))
	effectsTitle := "Effects"
	warning := ""
	if phase.Kind == "destructive-cleanup" {
		title = "Destructive cleanup confirmation · " + title
		effectsTitle = "Exact paths and effects"
		warning = "Removal cannot be interrupted after Apply starts."
	}
	lines := []string{sectionHeading(effectsTitle, len(phase.Actions)), phase.Kind, "Exact plan: " + m.preview.ID + " · " + m.preview.Digest}
	if warning != "" {
		lines = append(lines, "", lipgloss.NewStyle().Bold(true).Foreground(mochaRed).Render("[DANGER] "+warning))
	}
	for _, action := range phase.Actions {
		lines = append(lines, "• "+action)
	}
	approve, cancel := "  [ Approve ]", "  [ Cancel ]"
	if m.consentApprove {
		approve = lipgloss.NewStyle().Bold(true).Foreground(mochaBase).Background(mochaGreen).Padding(0, 1).Render("› [ Approve ] · selected")
	} else {
		cancel = selectedRowStyle.Padding(0, 1).Render("› [ Cancel ] · selected")
	}
	choices := approve + "   " + cancel
	return m.renderPagedScreen(title, m.preview.PackID+" · "+m.preview.Surface+" · "+m.preview.Scope, strings.Join(lines, "\n"), choices+"\n↑/↓ or Tab choose · Enter confirm · Esc preview")
}

func (m Model) renderControlledCheckResult() string {
	preview := *m.preview
	positive, negative := "  [ Positive ]", "  [ Negative ]"
	if m.controlledCheckResult == "positive" {
		positive = lipgloss.NewStyle().Bold(true).Foreground(mochaBase).Background(mochaGreen).Padding(0, 1).Render("› [ Positive ] · selected")
	} else if m.controlledCheckResult == "negative" {
		negative = lipgloss.NewStyle().Bold(true).Foreground(mochaBase).Background(mochaRed).Padding(0, 1).Render("› [ Negative ] · selected")
	}
	lines := []string{
		"Exact plan: " + preview.ID + " · " + preview.Digest,
		"Selection: " + checkSelection(preview.Selection),
	}
	if preview.ValidityIdentity != "" {
		lines = append(lines, "Validity identity: "+preview.ValidityIdentity)
	}
	lines = append(lines, "", sectionHeading("Instructions", len(preview.Instructions)))
	if len(preview.Instructions) == 0 {
		lines = append(lines, "  No instructions supplied")
	} else {
		for _, instruction := range preview.Instructions {
			lines = append(lines, "  "+instruction)
		}
	}
	choices := positive + "   " + negative
	return m.renderPagedScreen("Record controlled runtime check result", preview.PackID+" "+preview.PackVersion+" · "+preview.Surface+" · "+preview.Scope, strings.Join(lines, "\n"), choices+"\n↑/↓ or Tab choose · Enter record result · Esc preview")
}

func checkSelection(selection Selection) string {
	if selection.Mode == "custom" {
		return "Advanced · " + joinOrNone(selection.Roots)
	}
	return "Full Pack"
}

func (m Model) renderApplyProgress() string {
	lines := []string{
		sectionHeading("Current phase", 0),
		fmt.Sprintf("%s %s · elapsed %s", m.applySpinner.View(), m.applyPhase, m.clock().Sub(m.applyStartedAt).Truncate(time.Second)),
		"", lipgloss.NewStyle().Foreground(mochaYellow).Render("Apply is non-interruptible; ordinary exit waits for the operation to return."),
	}
	if m.deferredQuit {
		lines = append(lines, "Exit deferred until Apply returns.")
	}
	return m.renderPagedScreen("Apply in progress", "Packy is applying the approved immutable plan", strings.Join(lines, "\n"), "Exit waits safely for Apply to finish")
}

func (m Model) renderApplyResult() string {
	succeeded := m.applyErr == nil && m.applyOutcome.Verified
	operation := "Activation"
	if m.preview != nil {
		switch m.preview.Operation {
		case "install":
			operation = "Project installation"
		case "activate":
			if m.preview.Scope == "project" {
				operation = "Personal project activation"
			}
		case "update":
			operation = "Update"
			if m.preview.Scope == "project" {
				operation = "Project update"
			}
		case "configure":
			operation = "Resource configuration"
		case "deactivate":
			operation = "Deactivation"
			if m.preview.Scope == "project" {
				operation = "Personal project deactivation"
			}
		case "uninstall":
			operation = "Project uninstall"
		case "check":
			operation = "Controlled runtime check"
		}
	}
	title := operation + " failed"
	verification := "not verified"
	if succeeded {
		title, verification = operation+" succeeded", "verified"
	}
	stage := m.applyOutcome.Stage
	if stage == "" {
		stage = "apply"
	}
	lines := []string{statusBadge(map[bool]string{true: "verified", false: "failed"}[succeeded])}
	if m.applyOutcome.Summary != "" {
		lines = append(lines, "Summary: "+m.applyOutcome.Summary)
	}
	if m.applyErr != nil {
		lines = append(lines, "Error: "+m.applyErr.Error())
	}
	if len(m.applyOutcome.Details) > 0 {
		detailState := "Details collapsed · ? expand"
		if m.resultDetailsExpanded {
			detailState = "Details expanded · ? collapse"
		}
		lines = append(lines, "", detailState)
		if m.resultDetailsExpanded {
			for _, detail := range m.applyOutcome.Details {
				lines = append(lines, "  "+detail)
			}
		}
	}
	if len(m.applyOutcome.PendingActions) > 0 {
		lines = append(lines, "", "Pending actions: "+strings.Join(m.applyOutcome.PendingActions, ", "))
	}
	if m.applyOutcome.RollbackVerified {
		lines = append(lines, "Rollback: verified by the domain owner")
	}
	if m.applyOutcome.RuntimeActivation != "" {
		lines = append(lines, "Personal runtime activation: "+m.applyOutcome.RuntimeActivation)
	}
	if m.applyReloaded {
		lines = append(lines, "", "Fresh Pack status reloaded")
	} else if m.applyReloadErr != nil {
		lines = append(lines, "", "Fresh Pack status reload failed: "+m.applyReloadErr.Error())
	}
	if m.deferredQuit {
		lines = append(lines, "Exit request was deferred during Apply")
	}
	action := "Enter dashboard"
	if !succeeded {
		action = "Enter create fresh preview"
	} else if m.applyOutcome.FollowUpOperation == "activate" {
		if m.applyOutcome.RuntimeActivation == "" {
			lines = append(lines, "Personal runtime activation: not yet activated")
		}
		action = "Enter preview personal project activation"
	}
	return m.renderPagedScreen(title, "Stage: "+stage+"  ·  Verification: "+verification, strings.Join(lines, "\n"), action+" · Esc dashboard · q quit")
}

func (m Model) renderPreviewViewport(content string) string {
	if m.preview == nil {
		return m.renderViewportScreen("Immutable lifecycle preview", "", content, "Esc back · q quit", m.previewScroll)
	}
	title, subtitle, body, footer := m.previewFrame(content)
	return m.renderViewportScreen(title, subtitle, body, footer, m.previewScroll)
}

func (m Model) previewViewportMaxOffset() int {
	if m.preview == nil {
		return 0
	}
	_, _, body, _ := m.previewFrame(m.renderPreview(*m.preview))
	return m.viewportMaxOffset(body)
}

func (m Model) previewFrame(content string) (string, string, string, string) {
	preview := *m.preview
	title := "Immutable lifecycle preview"
	if preview.Operation == "check" {
		title = "Immutable controlled runtime check"
	}
	subtitle := preview.Operation + " " + preview.PackID + " " + preview.PackVersion + " · " + preview.Surface + " · " + preview.Scope
	lines := strings.Split(content, "\n")
	if len(lines) >= 2 {
		lines = lines[2:]
	}
	footer := "Continue unavailable · Esc back · q quit"
	if previewCanApply(preview) {
		footer = "Enter continue to consent · Esc back · q quit"
	}
	if len(lines) > 0 && (strings.Contains(lines[len(lines)-1], "Esc back") || strings.Contains(lines[len(lines)-1], "Continue unavailable")) {
		lines = lines[:len(lines)-1]
	}
	body := strings.Join(lines, "\n")
	for _, section := range []string{"Check instructions", "Dependency closure", "Authorities", "Effects", "Diff", "Phases"} {
		body = strings.ReplaceAll(body, "\n"+section+"\n", "\n"+sectionHeading(section, 0)+"\n")
	}
	return title, subtitle, body, footer
}

func renderPreviewBlockers(blockers []PreviewBlocker) string {
	if len(blockers) == 0 {
		return "none"
	}
	values := make([]string, 0, len(blockers))
	for _, blocker := range blockers {
		value := blocker.Kind
		if blocker.Subject != "" {
			value += " " + blocker.Subject
		}
		if blocker.Detail != "" {
			value += " — " + blocker.Detail
		}
		values = append(values, value)
	}
	return strings.Join(values, "; ")
}

func joinOrNone(values []string) string {
	if len(values) == 0 {
		return "none"
	}
	return strings.Join(values, ", ")
}
