package capabilitypack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

var (
	ErrApprovalMismatch   = errors.New("approval does not match the exact plan")
	ErrStalePlan          = errors.New("reconciliation plan is stale")
	ErrVerificationFailed = errors.New("fresh verification did not match desired state")
	ErrPlanNotActionable  = errors.New("lifecycle plan is not actionable")
)

type PlanDisposition string

const (
	PlanConverged    PlanDisposition = "converged"
	PlanApplicable   PlanDisposition = "applicable"
	PlanMixed        PlanDisposition = "mixed"
	PlanBlocked      PlanDisposition = "blocked"
	PlanPendingHuman PlanDisposition = "pending-human-actions"
)

type PlanNotActionableError struct{ Disposition PlanDisposition }

func (e PlanNotActionableError) Error() string {
	return fmt.Sprintf("%s: %s", ErrPlanNotActionable, e.Disposition)
}
func (e PlanNotActionableError) Unwrap() error { return ErrPlanNotActionable }

func (PlanNotActionableError) FailureCode() failurecode.Code { return failurecode.PlanBlocked }

type ConsentKind string
type Operation string
type ProjectionActionKind string
type ProjectionActionMode string

const (
	ConsentReversibleLocal         ConsentKind          = "reversible-local"
	ConsentExecutableExternal      ConsentKind          = "executable-external"
	ConsentHostFollowUp            ConsentKind          = "host-follow-up"
	ConsentDestructiveCleanup      ConsentKind          = "destructive-cleanup"
	OperationActivate              Operation            = "activate"
	OperationUpdate                Operation            = "update"
	OperationDeactivate            Operation            = "deactivate"
	ActionSkillLink                ProjectionActionKind = "skill-link"
	ActionSkillTree                ProjectionActionKind = "skill-tree"
	ActionInstructionFile          ProjectionActionKind = "instruction-file"
	ActionCodexAgentFile           ProjectionActionKind = "codex-agent-file"
	ActionAgentsProjectSkillTree   ProjectionActionKind = "agents-project-skill-tree"
	ActionClaudeProjectSkillTree   ProjectionActionKind = "claude-project-skill-tree"
	ActionClaudeProjectFile        ProjectionActionKind = "claude-project-file"
	ActionClaudeProjectInstruction ProjectionActionKind = "claude-project-instruction"
	ActionProjectManifestFile      ProjectionActionKind = "project-manifest-file"
	ActionProjectLockFile          ProjectionActionKind = "project-lock-file"
	ActionProjectNoticesFile       ProjectionActionKind = "project-notices-file"
	ActionExternalCommand          ProjectionActionKind = "external-command"
	ActionHostFollowUp             ProjectionActionKind = "host-follow-up"
	ActionRestoreTree              ProjectionActionKind = "restore-tree"
	ActionRestoreFile              ProjectionActionKind = "restore-file"
	ActionRestoreLink              ProjectionActionKind = "restore-link"
	ProjectionRemoveContent        ProjectionActionMode = "remove-content"
	ProjectionDeleteTarget         ProjectionActionMode = "delete-target"
	// ProjectionSettleTarget only recovers a batch an interruption left at
	// the target and changes nothing else.
	ProjectionSettleTarget ProjectionActionMode = "settle-target"
)

type StalePlanError struct{ Precondition string }

func (e StalePlanError) Error() string { return fmt.Sprintf("%s: %s", ErrStalePlan, e.Precondition) }
func (e StalePlanError) Unwrap() error { return ErrStalePlan }

func (StalePlanError) FailureCode() failurecode.Code { return failurecode.PlanStale }

type ActivationRequest struct {
	PackID    string
	Surface   Surface
	Aliases   []SurfaceAlias
	Selection ResourceSelection
}

type UpdateRequest struct {
	PackID  string
	Surface Surface
	Aliases []SurfaceAlias
	// Selection replaces the current selection when supplied; nil preserves it.
	Selection *ResourceSelection
	Force     bool
}

type DeactivationRequest struct {
	PackID    string
	Surface   Surface
	Resources []ResourceIdentity
	Force     bool
}

// ExecutableResolution is the immutable fact set used to choose an external
// command. It intentionally contains no credentials or tool-owned data.
type ExecutableResolution struct {
	Tool                 string                `json:"tool"`
	Available            bool                  `json:"available"`
	Path                 string                `json:"path"`
	ResolvedPath         string                `json:"resolved_path"`
	Origin               string                `json:"origin"`
	Version              string                `json:"version,omitempty"`
	AcquisitionSupported bool                  `json:"acquisition_supported"`
	AcquisitionCommand   string                `json:"acquisition_command,omitempty"`
	AcquisitionArgs      []string              `json:"acquisition_args,omitempty"`
	AcquisitionSource    string                `json:"acquisition_source,omitempty"`
	AcquisitionVersion   string                `json:"acquisition_version,omitempty"`
	Precondition         string                `json:"precondition"`
	Capability           SurfaceCapabilityType `json:"-"`
}

type ExecutableAcquisition struct {
	Path    string
	Command string
	Args    []string
	Source  string
	Version string
}

// ExecutableResolver is owned by capabilitypack; the generic PATH observer is
// composed by the CLI at the edge of the application.
type ExecutableResolver interface {
	Resolve(context.Context, string) (ExecutableResolution, error)
}

// ExecutableAcquirer resolves one explicitly reviewed tool capability. It is
// separate from PATH observation so ordinary requirements never inherit a
// tool-specific installation or setup convention.
type ExecutableAcquirer interface {
	ResolveAcquisition(context.Context) (ExecutableAcquisition, error)
}

// ExternalExecutor is the only side-effect seam for executable/external
// actions. The facade supplies exact sealed actions; it never asks the
// executor to discover or construct a command.
type ExternalExecutor interface {
	Execute(context.Context, ProjectionAction) error
}

// ProjectionAction is an adapter-produced, host-specific local projection.
// Capability-pack policy orders and approves it; only the matching adapter executes it.
type ProjectionAction struct {
	ID                      string               `json:"id"`
	Surface                 Surface              `json:"surface,omitempty"`
	Description             string               `json:"description"`
	Kind                    ProjectionActionKind `json:"kind,omitempty"`
	Consent                 ConsentKind          `json:"consent,omitempty"`
	Source                  string               `json:"source,omitempty"`
	Target                  string               `json:"target,omitempty"`
	Content                 string               `json:"content,omitempty"`
	Command                 string               `json:"command,omitempty"`
	Args                    []string             `json:"args,omitempty"`
	Version                 string               `json:"version,omitempty"`
	FileMode                uint32               `json:"file_mode,omitempty"`
	Precondition            string               `json:"precondition,omitempty"`
	Consequences            string               `json:"consequences,omitempty"`
	RollbackLimits          string               `json:"rollback_limits,omitempty"`
	Mode                    ProjectionActionMode `json:"mode,omitempty"`
	AdapterProvenance       string               `json:"adapter_provenance,omitempty"`
	ContributionStartMarker string               `json:"contribution_start_marker,omitempty"`
	ContributionEndMarker   string               `json:"contribution_end_marker,omitempty"`
	// ProjectionKey identifies the physical target when several surface
	// adapters translate different logical projection IDs to one shared target.
	ProjectionKey string               `json:"projection_key,omitempty"`
	Shared        bool                 `json:"shared,omitempty"`
	PreviewOnly   bool                 `json:"preview_only,omitempty"`
	TreeFiles     []ProjectionTreeFile `json:"-"`
}

// ProjectionTreeFile carries one inert file for a generated tree projection.
// It is execution-only plan data and is never part of structured CLI output.
type ProjectionTreeFile struct {
	Path    string
	Content []byte
	Mode    uint32
}

func RemovalCandidate(projection ObservedProjection, mode ProjectionActionMode, content, description string) ObservedProjection {
	projection.Goal = ProjectionAbsent
	projection.DesiredFingerprint = ""
	projection.NeedsReconciliation = false
	projection.Action.Source = ""
	projection.Action.Content = content
	projection.Action.Mode = mode
	projection.Action.Description = description
	return projection
}

type ObservedProjection struct {
	ID                  string
	Goal                ProjectionGoal
	Exists              bool
	ObservedFingerprint string
	// ExactFingerprint seals the exact externally managed contribution while
	// ObservedFingerprint may represent a normalized semantic contract. Local
	// projections leave it empty because their observed fingerprint is exact.
	ExactFingerprint   string
	DesiredFingerprint string
	// NeedsReconciliation reports adapter-owned state outside the content
	// fingerprint that must converge through Action before verification passes.
	NeedsReconciliation bool
	AdapterProvenance   string
	ProjectionKey       string
	Shared              bool
	ExternallyManaged   bool
	Action              ProjectionAction
}

type ProjectionGoal string

const (
	ProjectionPresent ProjectionGoal = "present"
	ProjectionAbsent  ProjectionGoal = "absent"
)

// SurfaceTransition is the complete, lifecycle-neutral input to host
// inspection. Capability-pack decides which facts are relevant to each use
// case; adapters only translate those facts into host projections.
type SurfaceTransition struct {
	Client string
	// ObservationOnly requests status facts without reconstructing mutation
	// authority for unrelated installed Packs. It grants no apply authority.
	ObservationOnly   bool
	Prior             Pack
	Desired           Pack
	CurrentOwnership  []ProjectionOwnership
	ResidualOwnership []ProjectionOwnership
	// ReceiptOwnership requests read-only observation of exact installed projections.
	// A non-nil slice excludes all manifest-based projection discovery.
	ReceiptOwnership       []ProjectionOwnership
	ResolvedExecutables    []ExecutableResolution
	ProjectRoot            string
	ProjectInstallation    *ProjectInstallation
	ProjectGoal            ProjectionGoal
	ProjectInspectionScope ProjectInspectionScope
	// ObservedAt is the injected-clock instant of the inspection. Adapters stamp
	// runtime-mode evidence with it, and its freshness is evaluated at it.
	ObservedAt time.Time
}

type SurfaceInspection struct {
	SkillDiscovery []SkillDiscoveryFact
	Revision       string
	// ControlledCheck describes the host facts used to bind an explicit runtime
	// check. Empty fields are normalized by the capability-pack domain so older
	// adapters remain safe: they can never accidentally share evidence across a
	// later adapter or observable host identity.
	ControlledCheck     ControlledCheckDescriptor
	Projections         []ObservedProjection
	OccupiedNames       []OccupiedName
	RuntimeModeEvidence []RuntimeModeEvidence
	RuntimeModeResults  []RuntimeModeResult
	Readiness           ReadinessObservation
	PendingHumanActions []string
	Unrepresentable     []UnrepresentableResource
}

type UnrepresentableResource struct {
	Resource ResourceIdentity
	Reason   string
}

// OccupiedName is one freshly observed host namespace entry relied on by a
// surface plan. OwnerType is reserved, unmanaged, or packy.
type OccupiedName struct {
	Namespace   string
	Name        string
	OwnerType   string
	OwnerID     string
	Fingerprint string
}

type SurfaceAdapter interface {
	InspectSurface(context.Context, SurfaceTransition) (SurfaceInspection, error)
	ApplyProjections(context.Context, []ProjectionAction) *ProjectionActionError
}

type controlledCheckSurfaceAdapter struct {
	SurfaceAdapter
	describe func() ControlledCheckDescriptor
}

// WithControlledCheckDescriptor binds observable adapter and host facts to all
// inspection paths without moving readiness policy into a driving adapter.
// describe runs only when an inspection needs the facts, so a command that
// inspects no surface does not observe the host.
func WithControlledCheckDescriptor(adapter SurfaceAdapter, describe func() ControlledCheckDescriptor) SurfaceAdapter {
	return controlledCheckSurfaceAdapter{SurfaceAdapter: adapter, describe: describe}
}

func (a controlledCheckSurfaceAdapter) controlledCheckDescriptor() ControlledCheckDescriptor {
	return a.describe()
}

type ActivationIntent struct {
	PackID  string  `json:"pack_id"`
	Surface Surface `json:"surface"`
	Version string  `json:"version"`
	CatalogRef
	Active               bool                  `json:"active"`
	Revision             int                   `json:"revision"`
	ReadinessObligations []ReadinessObligation `json:"readiness_obligations"`
	ExternalRequirements []string              `json:"external_requirements"`
	Aliases              []SurfaceAlias        `json:"aliases"`
	Selection            ResourceSelection     `json:"selection"`
	Resources            []ResourceIdentity    `json:"resources,omitempty"`
	Explicit             *bool                 `json:"explicit,omitempty"`
}

type SurfaceAlias struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type ProjectionOwnership struct {
	ID           string  `json:"id"`
	ProjectionID string  `json:"projection_id,omitempty"`
	PhysicalID   string  `json:"-"`
	Target       string  `json:"target,omitempty"`
	Fingerprint  string  `json:"fingerprint"`
	PackID       string  `json:"pack_id"`
	Surface      Surface `json:"surface"`
}

type ProjectionActionError struct {
	ID                           string
	Err                          error
	RestoredFromInterruptedBatch []string
}

func (e ProjectionActionError) Error() string {
	return fmt.Sprintf("apply projection %s: %v", e.ID, e.Err)
}
func (e ProjectionActionError) Unwrap() error { return e.Err }

type ActivationState struct {
	SchemaVersion    int                   `json:"schema_version"`
	Intent           ActivationIntent      `json:"intent"`
	Intents          []ActivationIntent    `json:"intents,omitempty"`
	Ownership        []ProjectionOwnership `json:"ownership,omitempty"`
	documentRevision int
	snapshotManaged  bool
}

type ActivationStore interface {
	LoadSnapshot(context.Context, Surface) (ActivationState, error)
	SaveSnapshot(context.Context, Surface, int, ActivationState) (int, error)
}

func loadActivationState(ctx context.Context, store ActivationStore, surface Surface) (ActivationState, error) {
	return store.LoadSnapshot(ctx, surface)
}

func saveActivationState(ctx context.Context, store ActivationStore, surface Surface, state *ActivationState) error {
	revision, err := store.SaveSnapshot(ctx, surface, state.documentRevision, *state)
	if err == nil {
		state.documentRevision = revision
	}
	return err
}

type activationDependencies struct {
	store     ActivationStore
	adapters  map[Surface]SurfaceAdapter
	resolver  ExecutableResolver
	acquirers map[SurfaceCapabilityType]ExecutableAcquirer
	executor  ExternalExecutor
}

type FacadeOption func(*Facade)

// WithClock supplies the observation clock shared by facade use cases.
func WithClock(clock func() time.Time) FacadeOption {
	return func(f *Facade) {
		if clock != nil {
			f.clock = clock
		}
	}
}

func WithActivation(store ActivationStore, adapters map[Surface]SurfaceAdapter) FacadeOption {
	return func(f *Facade) {
		var resolver ExecutableResolver
		var acquirers map[SurfaceCapabilityType]ExecutableAcquirer
		var executor ExternalExecutor
		if f.activation != nil {
			resolver = f.activation.resolver
			acquirers = f.activation.acquirers
			executor = f.activation.executor
		}
		f.activation = &activationDependencies{store: store, adapters: adapters, resolver: resolver, acquirers: acquirers, executor: executor}
	}
}

func WithExternalEffects(resolver ExecutableResolver, acquirers map[SurfaceCapabilityType]ExecutableAcquirer, executor ExternalExecutor) FacadeOption {
	return func(f *Facade) {
		if f.activation == nil {
			f.activation = &activationDependencies{}
		}
		f.activation.resolver = resolver
		f.activation.acquirers = acquirers
		f.activation.executor = executor
	}
}

// WithControlledCheckEvidence injects workstation-local controlled runtime
// evidence. It lets all facade reads, including Doctor's ActiveStatus, use
// the same personal store without coupling them to a CLI path convention.
func WithControlledCheckEvidence(store ControlledCheckEvidenceStore) FacadeOption {
	return func(f *Facade) { f.controlledChecks = store }
}

// WithProjectContract supplies the store of every Project Pack contract the
// facade reads or writes.
func WithProjectContract(store projectcontract.Store) FacadeOption {
	return func(f *Facade) { f.contract = store }
}

// WithRegisteredCatalogs names the registered catalog repositories for a
// Facade that inspects receipts without loading any Catalog Snapshot.
func WithRegisteredCatalogs(repositories []string) FacadeOption {
	return func(f *Facade) { f.registeredCatalogs = append([]string{}, repositories...) }
}

func (f Facade) catalogRegistered(repository string) bool {
	if f.registeredCatalogs == nil || repository == "" {
		return f.catalog.registers(repository)
	}
	return slices.Contains(f.registeredCatalogs, repository)
}

type PlanPhase struct {
	Kind             ConsentKind
	Digest           string
	ApprovalRequired bool
	Actions          []ProjectionAction
}

type ReconciliationPlan struct {
	id                     string
	digest                 string
	pack                   Pack
	operation              Operation
	surface                Surface
	intentRevision         int
	documentRevision       int
	oldVersion             string
	observationFingerprint string
	phases                 []PlanPhase
	desired                []projectionExpectation
	portable               []PortableOutcome
	resolutions            []ExecutableResolution
	runtimeModeResults     []RuntimeModeResult
	sensitiveEffects       []SensitiveEffectOrigin
	readiness              ReadinessStatus
	conditions             []ReadinessCondition
	observedEvidence       []string
	pendingEvidence        []string
	pendingHumanActions    []string
	noOp                   bool
	activations            []PlannedActivation
	blockers               []PlanBlocker
	compositionFacts       []Pack
	intentFacts            []ActivationIntent
	beforeIntentFacts      []ActivationIntent
	ownershipFacts         []ProjectionOwnership
	beforeCompositionFacts []Pack
	contractBaselineFacts  []Pack
	aliases                []SurfaceAlias
	previousAliases        []SurfaceAlias
	selection              ResourceSelection
	previousSelection      ResourceSelection
	partialSelection       bool
	selectionValidity      SelectionValidity
	force                  bool
	catalog                *CatalogDisclosure
}

type projectionExpectation struct {
	ID, Fingerprint   string
	ExternallyManaged bool
}
type PortableOutcome struct{ Kind, ID string }

func (p ReconciliationPlan) ID() string                   { return p.id }
func (p ReconciliationPlan) Digest() string               { return p.digest }
func (p ReconciliationPlan) Pack() Pack                   { return clonePack(p.pack) }
func (p ReconciliationPlan) Surface() Surface             { return p.surface }
func (p ReconciliationPlan) Operation() Operation         { return p.operation }
func (p ReconciliationPlan) Aliases() []SurfaceAlias      { return cloneAliases(p.aliases) }
func (p ReconciliationPlan) Selection() ResourceSelection { return cloneSelection(p.selection) }
func (p ReconciliationPlan) SensitiveEffects() []SensitiveEffectOrigin {
	return cloneSensitiveEffectOrigins(p.sensitiveEffects)
}

// Catalog returns the catalog repository and trust policy of the planned Pack,
// or nil when the Pack comes from a catalog root that Packy reads in place.
func (p ReconciliationPlan) Catalog() *CatalogDisclosure {
	if p.catalog == nil {
		return nil
	}
	catalog := *p.catalog
	return &catalog
}
func (p ReconciliationPlan) OldVersion() string  { return p.oldVersion }
func (p ReconciliationPlan) IntentRevision() int { return p.intentRevision }
func (p ReconciliationPlan) NoOp() bool          { return p.noOp }

// PartialSelection reports whether this deactivation removes only some
// resource roots and keeps the Pack active.
func (p ReconciliationPlan) PartialSelection() bool { return p.partialSelection }
func (p ReconciliationPlan) Applicable() bool {
	return p.Disposition() == PlanApplicable || p.Disposition() == PlanConverged || p.Disposition() == PlanPendingHuman
}
func (p ReconciliationPlan) Disposition() PlanDisposition {
	actions := false
	for _, phase := range p.phases {
		if phase.ApprovalRequired && len(phase.Actions) > 0 {
			actions = true
			break
		}
	}
	if len(p.blockers) > 0 {
		if actions {
			return PlanMixed
		}
		return PlanBlocked
	}
	if actions {
		return PlanApplicable
	}
	if len(p.pendingHumanActions) > 0 {
		return PlanPendingHuman
	}
	return PlanConverged
}
func (p ReconciliationPlan) Activations() []PlannedActivation {
	result := append([]PlannedActivation(nil), p.activations...)
	for i := range result {
		result[i].Pack = clonePack(result[i].Pack)
	}
	return result
}
func (p ReconciliationPlan) Blockers() []PlanBlocker {
	return append([]PlanBlocker(nil), p.blockers...)
}
func (p ReconciliationPlan) PortableOutcomes() []PortableOutcome {
	return append([]PortableOutcome(nil), p.portable...)
}
func (p ReconciliationPlan) RuntimeModeResults() []RuntimeModeResult {
	return cloneRuntimeModeResults(p.runtimeModeResults)
}
func (p ReconciliationPlan) Phases() []PlanPhase {
	result := make([]PlanPhase, len(p.phases))
	for i, phase := range p.phases {
		result[i] = phase
		result[i].Actions = append([]ProjectionAction(nil), phase.Actions...)
		for j := range result[i].Actions {
			result[i].Actions[j].Args = append([]string(nil), result[i].Actions[j].Args...)
		}
	}
	return result
}

func (p ReconciliationPlan) Resolutions() []ExecutableResolution {
	result := append([]ExecutableResolution(nil), p.resolutions...)
	for i := range result {
		result[i].AcquisitionArgs = append([]string(nil), result[i].AcquisitionArgs...)
	}
	return result
}

func (p ReconciliationPlan) PendingHumanActions() []string {
	return append([]string(nil), p.pendingHumanActions...)
}

func (p ReconciliationPlan) Readiness() ReadinessStatus { return p.readiness }
func (p ReconciliationPlan) Conditions() []ReadinessCondition {
	return cloneReadinessConditions(p.conditions)
}
func (p ReconciliationPlan) Evidence() []string { return append([]string(nil), p.observedEvidence...) }
func (p ReconciliationPlan) PendingEvidence() []string {
	return append([]string(nil), p.pendingEvidence...)
}

type ApprovalReceipt struct {
	planDigest, phaseDigest string
	kind                    ConsentKind
}

type ApplyRequest struct {
	Plan      ReconciliationPlan
	Approvals []ApprovalReceipt
}

type ApplyResult struct {
	Verified    bool
	PlanID      string
	Projections int
	// RemovedProjections counts this Pack's surface projections whose
	// ownership this verified Apply ended.
	RemovedProjections  int
	Readiness           ReadinessStatus
	Conditions          []ReadinessCondition
	PendingHumanActions []string
}

func (f Facade) Preview(ctx context.Context, request ActivationRequest) (ReconciliationPlan, error) {
	return withCatalogObservation(ctx, f, func(locked Facade) (ReconciliationPlan, error) {
		return locked.preview(ctx, request, OperationActivate, "", false)
	})
}

func (f Facade) PreviewUpdate(ctx context.Context, request UpdateRequest) (ReconciliationPlan, error) {
	return withCatalogObservation(ctx, f, func(locked Facade) (ReconciliationPlan, error) {
		return locked.previewUpdate(ctx, request)
	})
}

func (f Facade) previewUpdate(ctx context.Context, request UpdateRequest) (ReconciliationPlan, error) {
	activation := ActivationRequest{PackID: request.PackID, Surface: request.Surface, Aliases: request.Aliases}
	_, _, state, err := f.activationInputsForOperation(ctx, activation, OperationUpdate)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	intent, ok := intentForPack(state, request.PackID, request.Surface)
	if !ok || !intent.Active {
		return ReconciliationPlan{}, failurecode.Error{Code: failurecode.NotInstalled, Message: fmt.Sprintf("capability pack %q is not active on %s", request.PackID, request.Surface)}
	}
	current, err := f.catalog.catalogMetadata(request.PackID)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	if err := f.catalog.validateUpdateRoute(request.PackID, intent.Version, current.Version, request.Surface); err != nil {
		return ReconciliationPlan{}, err
	}
	selection := intent.Selection
	explicitClient := request.Selection != nil && request.Selection.Client != ""
	if request.Selection != nil {
		selection = *request.Selection
	}
	selected, err := selectPackResourcesForSurface(current, selection, request.Surface)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	if !explicitClient {
		selection.Client = ""
		if hasSelectedRole(selected, request.Surface) {
			selection.Client = intent.Selection.Client
		}
	}
	activation.Selection, err = canonicalSelection(selection)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	activation.Aliases = cloneAliases(intent.Aliases)
	if err := canonicalizeAliases(&activation.Aliases); err != nil {
		return ReconciliationPlan{}, err
	}
	if request.Aliases != nil {
		activation.Aliases = request.Aliases
	}
	plan, err := f.preview(ctx, activation, OperationUpdate, intent.Version, request.Force)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	if intent.Version == plan.pack.Version && slices.Equal(intent.Resources, packResourceIdentities(plan.pack)) {
		before, err := f.compose(current, state, request.Surface, true)
		if err != nil {
			return ReconciliationPlan{}, err
		}
		// The current immutable version and receipt closure support the prior contract.
		// Comparison facts do not grant projection reconciliation authority.
		plan.contractBaselineFacts = before.packs
	}
	plan.seal()
	return plan, nil
}

func (f Facade) PreviewDeactivate(ctx context.Context, request DeactivationRequest) (ReconciliationPlan, error) {
	return withCatalogObservation(ctx, f, func(locked Facade) (ReconciliationPlan, error) {
		return locked.previewDeactivate(ctx, request)
	})
}

func (f Facade) previewDeactivate(ctx context.Context, request DeactivationRequest) (ReconciliationPlan, error) {
	activation := ActivationRequest{PackID: request.PackID, Surface: request.Surface}
	requested, adapter, state, err := f.activationInputsForOperation(ctx, activation, OperationDeactivate)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	intent, active := intentForPack(state, request.PackID, request.Surface)
	selection := ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}
	if active {
		selection, err = canonicalSelection(intent.Selection)
		if err != nil {
			return ReconciliationPlan{}, err
		}
	}
	// An inactive Pack already lacks every requested resource, so it takes the
	// plain inactive path below and converges.
	if len(request.Resources) > 0 && active {
		nextSelection, selectionErr := removeResourceSelectionRoots(requested, selection, request.Resources)
		if selectionErr != nil {
			return ReconciliationPlan{}, selectionErr
		}
		if len(nextSelection.Roots) > 0 {
			return f.previewPartialDeactivate(ctx, request, requested, state, selection, nextSelection)
		}
	}
	currentRequested, err := selectPackResourcesForSurface(requested, selection, request.Surface)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	oldVersion := requested.Version
	if active && intent.Version != "" {
		oldVersion = intent.Version
		requested, err = f.catalog.resolveIntentPackAt(ctx, request.PackID, intent.Version, intent.CatalogRef)
		if err != nil {
			return ReconciliationPlan{}, err
		}
	}
	requested, err = selectPackResourcesForSurface(requested, selection, request.Surface)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	before, err := f.compose(requested, state, request.Surface, true)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	target := f.composeWithout(requested, state, request.Surface)
	combined := target.combinedPack()
	resolutions, err := f.resolveExecutables(ctx, before.combinedPack(), request.Surface, false)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	observation, err := inspectSurface(ctx, adapter, surfaceTransitionFacts(request.Surface, selection.Client, OperationDeactivate, before.combinedPack(), combined, state.Ownership, resolutions, f.observationTime()))
	if err != nil {
		return ReconciliationPlan{}, fmt.Errorf("inspect deactivation of pack %q on %s: %w", requested.ID, request.Surface, err)
	}
	targetCollisionBlockers := distinctResourceTargetCollisions(observation.Projections)
	plan := ReconciliationPlan{pack: currentRequested, operation: OperationDeactivate, surface: request.Surface, intentRevision: state.Intent.Revision, documentRevision: state.documentRevision, oldVersion: oldVersion, previousAliases: cloneAliases(intent.Aliases), selection: selection, previousSelection: selection, observationFingerprint: observationDigest(observation), resolutions: resolutions, runtimeModeResults: cloneRuntimeModeResults(observation.RuntimeModeResults), activations: target.activations, compositionFacts: target.packs, beforeCompositionFacts: before.packs, intentFacts: target.intentFacts, beforeIntentFacts: before.intentFacts, ownershipFacts: cloneOwnership(state.Ownership), force: request.Force}
	plan.blockers = append(plan.blockers, target.blockers...)
	plan.blockers = append(plan.blockers, targetCollisionBlockers...)
	sortBlockers(plan.blockers)
	for _, resource := range combined.Resources {
		plan.portable = append(plan.portable, PortableOutcome{Kind: resource.Kind, ID: resource.ID})
	}
	for _, projection := range observation.Projections {
		if projection.DesiredFingerprint != "" {
			plan.desired = append(plan.desired, projectionExpectation{ID: projection.ID, Fingerprint: projection.DesiredFingerprint, ExternallyManaged: projection.ExternallyManaged})
			if projection.Exists && !projectionNeedsReconciliation(projection) {
			} else {
				detail := fmt.Sprintf("preserved projection %s because it is missing, drifted, ambiguous, unmanaged, or ownership no longer matches", projection.ID)
				plan.pendingHumanActions = append(plan.pendingHumanActions, detail)
				plan.blockers = append(plan.blockers, PlanBlocker{Kind: BlockerOwnership, Subject: projection.ID, Detail: detail, Remediation: restoreRemediation(state, request.Surface, projection)})
			}
			continue
		}
		if projection.ExternallyManaged {
			if projection.Exists {
				plan.pendingHumanActions = append(plan.pendingHumanActions, fmt.Sprintf("preserved %s because no complete, exact, fresh external-effect receipt authorizes reversal; external executable, service, memory, data, sessions, credentials, and unrelated configuration remain untouched", projection.ID))
			}
			continue
		}
		owner, owned := ownershipForDeactivation(state, request.Surface, projection, request.Force)
		if active && projection.Exists && owned && owner.PackID == requested.ID && owner.Surface == request.Surface && receiptPermitsRemoval(owner, projection, request.Force) {
			plan.phases = appendPhaseAction(plan.phases, ConsentDestructiveCleanup, projection.Action)
			continue
		}
		if projection.Exists {
			detail := fmt.Sprintf("preserved %s because it is drifted, ambiguous, unmanaged, or ownership no longer matches", projection.ID)
			plan.pendingHumanActions = append(plan.pendingHumanActions, detail)
			plan.blockers = append(plan.blockers, PlanBlocker{Kind: BlockerOwnership, Subject: projection.ID, Detail: detail, Remediation: deactivationRemediation(state, request, projection, active && forceRemovesProjection(state, request, projection))})
		}
	}
	if !active {
		plan.noOp = len(plan.pendingHumanActions) == 0
		if !plan.noOp {
			plan.blockers = append(plan.blockers, PlanBlocker{Kind: BlockerOwnership, Subject: requested.ID, Detail: fmt.Sprintf("inactive pack %s has partial, drifted, or residual state; preserved it", requested.ID), Remediation: "resolve the preserved paths this plan reports, then deactivate again"})
		}
	}
	sortBlockers(plan.blockers)
	if len(plan.blockers) > 0 {
		plan.noOp = false
	}
	if len(targetCollisionBlockers) > 0 {
		plan.phases = nil
	}
	sort.Strings(plan.pendingHumanActions)
	plan.captureSensitiveEffects()
	plan.seal()
	return plan, nil
}

func (f Facade) previewPartialDeactivate(ctx context.Context, request DeactivationRequest, requested Pack, state ActivationState, previousSelection, selection ResourceSelection) (ReconciliationPlan, error) {
	previousPack, err := selectPackResourcesForSurface(requested, previousSelection, request.Surface)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	targetPack, err := selectPackResourcesForSurface(requested, selection, request.Surface)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	if !hasSelectedRole(targetPack, request.Surface) {
		selection.Client = ""
	}
	previousAliases := intentAliases(state, request.PackID, request.Surface)
	aliases := aliasesForPack(targetPack, request.Surface, previousAliases)
	before, err := f.compose(previousPack, state, request.Surface, true)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	targetState := stateWithAliases(cloneActivationState(state), requested.ID, request.Surface, requested.Version, aliases)
	targetState = stateWithSelection(targetState, requested.ID, request.Surface, requested.Version, selection)
	target, err := f.compose(targetPack, targetState, request.Surface, true)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	combinedBefore, combined := before.combinedPack(), target.combinedPack()
	resolutions, err := f.resolveExecutables(ctx, combinedBefore, request.Surface, false)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	adapter := f.activation.adapters[request.Surface]
	observation, err := inspectSurface(ctx, adapter, surfaceTransitionFacts(request.Surface, previousSelection.Client, OperationDeactivate, combinedBefore, combined, state.Ownership, resolutions, f.observationTime()))
	if err != nil {
		return ReconciliationPlan{}, fmt.Errorf("inspect partial deactivation of pack %q on %s: %w", requested.ID, request.Surface, err)
	}
	targetCollisionBlockers := distinctResourceTargetCollisions(observation.Projections)
	plan := ReconciliationPlan{
		pack: targetPack, operation: OperationDeactivate, surface: request.Surface, intentRevision: state.Intent.Revision, documentRevision: state.documentRevision,
		oldVersion: requested.Version, aliases: cloneAliases(aliases), previousAliases: cloneAliases(previousAliases), selection: selection, previousSelection: previousSelection, partialSelection: true, force: request.Force,
		observationFingerprint: observationDigest(observation), resolutions: resolutions,
		runtimeModeResults: cloneRuntimeModeResults(observation.RuntimeModeResults), activations: target.activations,
		compositionFacts: target.packs, beforeCompositionFacts: before.packs, intentFacts: target.intentFacts, beforeIntentFacts: before.intentFacts,
		ownershipFacts: cloneOwnership(state.Ownership),
	}
	if intent, ok := intentForPack(state, request.PackID, request.Surface); ok && intent.Version != "" {
		plan.oldVersion = intent.Version
	}
	plan.blockers = append(plan.blockers, target.blockers...)
	plan.blockers = append(plan.blockers, targetCollisionBlockers...)
	sortBlockers(plan.blockers)
	for _, resource := range combined.Resources {
		plan.portable = append(plan.portable, PortableOutcome{Kind: resource.Kind, ID: resource.ID})
	}
	for _, projection := range observation.Projections {
		if projection.DesiredFingerprint != "" {
			plan.desired = append(plan.desired, projectionExpectation{ID: projection.ID, Fingerprint: projection.DesiredFingerprint, ExternallyManaged: projection.ExternallyManaged})
			if projection.Exists && !projectionNeedsReconciliation(projection) {
			} else {
				detail := fmt.Sprintf("preserved projection %s because it is missing, drifted, ambiguous, unmanaged, or ownership no longer matches", projection.ID)
				plan.pendingHumanActions = append(plan.pendingHumanActions, detail)
				plan.blockers = append(plan.blockers, PlanBlocker{Kind: BlockerOwnership, Subject: projection.ID, Detail: detail, Remediation: restoreRemediation(state, request.Surface, projection)})
			}
			continue
		}
		if projection.ExternallyManaged {
			if projection.Exists {
				plan.pendingHumanActions = append(plan.pendingHumanActions, fmt.Sprintf("preserved %s because no complete, exact, fresh external-effect receipt authorizes reversal; external executable, service, memory, data, sessions, credentials, and unrelated configuration remain untouched", projection.ID))
			}
			continue
		}
		owner, owned := ownershipForDeactivation(state, request.Surface, projection, request.Force)
		if projection.Exists && owned && owner.PackID == request.PackID && owner.Surface == request.Surface && receiptPermitsRemoval(owner, projection, request.Force) {
			plan.phases = appendPhaseAction(plan.phases, ConsentDestructiveCleanup, projection.Action)
			continue
		}
		if projection.Exists {
			detail := fmt.Sprintf("preserved %s because it is drifted, ambiguous, unmanaged, or ownership no longer matches", projection.ID)
			plan.pendingHumanActions = append(plan.pendingHumanActions, detail)
			plan.blockers = append(plan.blockers, PlanBlocker{Kind: BlockerOwnership, Subject: projection.ID, Detail: detail, Remediation: deactivationRemediation(state, request, projection, forceRemovesProjection(state, request, projection))})
		}
	}
	plan.readiness, plan.conditions = evaluateReadiness(readinessEvaluation{
		Pack: targetPack, Surface: request.Surface, Scope: ReadinessScopeGlobal,
		Projections: expectedReadinessProjections(observation.Projections, plan.blockers), Resolutions: resolutions,
		Observation: observation.Readiness, Revision: observation.Revision, ObservedAt: f.observationTime(),
	})
	for _, evidence := range observation.Readiness.Evidence {
		plan.observedEvidence = append(plan.observedEvidence, reportSafeObservationText(evidence, observation.Projections))
	}
	sort.Strings(plan.observedEvidence)
	for _, projection := range observation.Projections {
		if projectionNeedsReconciliation(projection) && !projection.ExternallyManaged {
			plan.pendingEvidence = append(plan.pendingEvidence, projection.ID+": verification pending Apply")
		}
	}
	if !observation.Readiness.AuthorizationObserved {
		plan.pendingEvidence = append(plan.pendingEvidence, "authorization evidence pending a host observation")
	}
	if !observation.Readiness.UsabilityObserved {
		plan.pendingEvidence = append(plan.pendingEvidence, "usability evidence pending a host observation")
	}
	sort.Strings(plan.pendingEvidence)
	sort.Strings(plan.pendingHumanActions)
	plan.noOp = digestJSON(previousSelection) == digestJSON(selection) && len(plan.phases) == 0 && len(plan.pendingHumanActions) == 0
	if len(plan.blockers) > 0 {
		plan.noOp = false
	}
	if len(targetCollisionBlockers) > 0 {
		plan.phases = nil
	}
	plan.captureSensitiveEffects()
	plan.seal()
	return plan, nil
}

func (f Facade) preview(ctx context.Context, request ActivationRequest, operation Operation, oldVersion string, force bool) (ReconciliationPlan, error) {
	requested, adapter, state, err := f.activationInputsForOperation(ctx, request, operation)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	selection, err := canonicalSelection(request.Selection)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	previousAliases := []SurfaceAlias{}
	previousSelection := ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}
	var contractBaselineFacts []Pack
	intent, requestedActive := intentForPack(state, requested.ID, request.Surface)
	if requestedActive {
		previousAliases = cloneAliases(intent.Aliases)
		previousSelection, err = canonicalSelection(intent.Selection)
		if err != nil {
			return ReconciliationPlan{}, err
		}
		if operation == OperationActivate && intent.Active {
			active, err := f.compose(requested, state, request.Surface, true)
			if err != nil {
				return ReconciliationPlan{}, err
			}
			contractBaselineFacts = active.packs
			switch {
			case selection.Mode == SelectionCustom && previousSelection.Mode == SelectionCustom:
				selection, err = mergeSelections(previousSelection, selection)
				if err != nil {
					return ReconciliationPlan{}, err
				}
			case selection.Mode == SelectionCustom && previousSelection.Mode == SelectionAll:
				if _, err = selectPackResources(requested, selection); err != nil {
					return ReconciliationPlan{}, err
				}
				selection = previousSelection
			case digestJSON(previousSelection) != digestJSON(selection):
				return ReconciliationPlan{}, fmt.Errorf("capability pack %q is already active on %s with a different resource selection; selection changes require an explicit lifecycle transition", requested.ID, request.Surface)
			}
		}
	}
	selectionValidityBlockers, selectionValidity, err := selectionBlockers(requested, selection, request.Surface)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	requested, err = selectPackResourcesForSurface(requested, selection, request.Surface)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	if err := validateSelectedClient(requested, selection, request.Surface, "global"); err != nil {
		return ReconciliationPlan{}, err
	}
	aliases, err := requestedAliases(requested, request.Surface, request.Aliases, state, operation)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	state = stateWithSelection(stateWithAliases(state, requested.ID, request.Surface, requested.Version, aliases), requested.ID, request.Surface, requested.Version, selection)
	composition, err := f.compose(requested, state, request.Surface, false)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	composition.blockers = append(composition.blockers, selectionValidityBlockers...)
	sortBlockers(composition.blockers)
	var beforeCompositionFacts []Pack
	var beforeIntentFacts []ActivationIntent
	var previousPack Pack
	var ownedBeforeUpdate func(ObservedProjection, string) bool
	pack := composition.combinedPack()
	resolutions, err := f.resolveExecutables(ctx, pack, request.Surface, operation == OperationActivate || operation == OperationUpdate)
	if err != nil {
		return ReconciliationPlan{}, err
	}
	observation, err := inspectSurface(ctx, adapter, surfaceTransitionFacts(request.Surface, selection.Client, operation, previousPack, pack, state.Ownership, resolutions, f.observationTime()))
	if err != nil {
		return ReconciliationPlan{}, fmt.Errorf("inspect activation of pack %q on %s: %w", pack.ID, request.Surface, err)
	}
	targetCollisionBlockers := distinctResourceTargetCollisions(observation.Projections)
	composition.blockers = append(composition.blockers, targetCollisionBlockers...)
	composition.blockers = append(composition.blockers, skillDiscoveryBlockers(observation.SkillDiscovery)...)
	colliding, collisionSubjects := map[ResourceIdentity]string{}, map[string]bool{}
	for _, fact := range observation.SkillDiscovery {
		if resource, ok := collisionResourceForTarget(pack, request.Surface, fact.Target); ok {
			colliding[resource] = fact.Target
		}
	}

	actions := make([]ProjectionAction, 0, len(observation.Projections))
	executableAdapterActions := make([]ProjectionAction, 0)
	destructiveActions := make([]ProjectionAction, 0)
	for _, projection := range observation.Projections {
		if projectionNeedsReconciliation(projection) {
			if projection.ExternallyManaged {
				continue
			}
			owned := ownedAtComposition(state.Ownership, projection, projection.ObservedFingerprint, composition)
			removal := projection.Action.Mode == ProjectionDeleteTarget || projection.Action.Mode == ProjectionRemoveContent
			if operation == OperationUpdate && removal && !owned && ownedBeforeUpdate != nil {
				owned = ownedBeforeUpdate(projection, projection.ObservedFingerprint)
			}
			drifted := forceRepairEligible(state.Ownership, projection, composition)
			managedDrift := force && projection.Exists && drifted
			if projection.Exists && !owned && !managedDrift {
				owner, found := projectionOwner(state.Ownership, projection, composition)
				reason := "projection is unmanaged"
				remediation := fmt.Sprintf("%s, then %s again", manualRemovalRemediation(projection), operation)
				switch {
				case drifted:
					reason = "projection is drifted from its installed Pack receipt"
				case found && (owner.PackID != requested.ID || owner.Surface != request.Surface):
					reason, remediation = ownedByOtherPack(owner), releaseOwnerRemediation(owner, operation)
				}
				detail := fmt.Sprintf("%s; preserving existing %s content at %s", reason, request.Surface, projection.Action.Target)
				if requestedActive && drifted {
					remediation = fmt.Sprintf("run `packy update %s --surface %s --force` to replace it with the Pack's content", request.PackID, request.Surface)
				} else if resource, ok := collisionResourceForTarget(pack, request.Surface, projection.Action.Target); ok {
					colliding[resource] = projection.Action.Target
					collisionSubjects[projection.ID] = true
				}
				composition.blockers = append(composition.blockers, PlanBlocker{Kind: BlockerOwnership, Subject: projection.ID, Detail: detail, Remediation: remediation})
				continue
			}
			if managedDrift {
				projection.Action.Description = "restore drifted Packy-managed projection " + projection.ID + " to intent-selected content: " + projection.Action.Description
			}
			if operation == OperationUpdate && removal {
				destructiveActions = append(destructiveActions, projection.Action)
			} else if projection.Action.Consent == ConsentExecutableExternal {
				executableAdapterActions = append(executableAdapterActions, projection.Action)
			} else {
				actions = append(actions, projection.Action)
			}
		} else if blocker, ok := adoptionBlocker(state.Ownership, projection, composition, operation); ok {
			if owner, owned := projectionOwner(state.Ownership, projection, composition); owned && owner.PackID != requested.ID {
				if resource, found := collisionResourceForTarget(pack, request.Surface, projection.Action.Target); found {
					colliding[resource] = projection.Action.Target
					collisionSubjects[projection.ID] = true
				}
			}
			composition.blockers = append(composition.blockers, blocker)
		}
	}
	sort.Slice(actions, func(i, j int) bool { return actions[i].ID < actions[j].ID })
	sort.Slice(executableAdapterActions, func(i, j int) bool { return executableAdapterActions[i].ID < executableAdapterActions[j].ID })
	sort.Slice(destructiveActions, func(i, j int) bool { return destructiveActions[i].ID < destructiveActions[j].ID })
	externalActions, externalBlockers := f.externalPlan(operation, pack, request.Surface, state, resolutions)
	externalActions = append(executableAdapterActions, externalActions...)
	composition.blockers = append(composition.blockers, externalBlockers...)
	if len(targetCollisionBlockers) > 0 {
		actions = nil
		externalActions = nil
		destructiveActions = nil
	}
	if operation == OperationActivate || operation == OperationUpdate {
		if remediation, ok := newCollisionRemediation(string(operation), requested, request.Surface, selection, aliases, colliding); ok {
			for i, blocker := range composition.blockers {
				if blocker.Kind == BlockerHostDiscovery || blocker.Kind == BlockerOwnership && collisionSubjects[blocker.Subject] {
					composition.blockers[i].Remediation = fmt.Sprintf("keep the existing content and %s: run `%s`", remediation.Summary, remediation.Command)
					composition.blockers[i].RemediationCommand = remediation.Command
				}
			}
		}
	}
	sortBlockers(composition.blockers)
	noOp := compositionActive(state, composition.packs, request.Surface) && ownershipMatchesPack(state.Ownership, observation.Projections, composition) && len(actions) == 0 && len(externalActions) == 0
	if current, ok := intentForPack(state, request.PackID, request.Surface); ok && digestJSON(current.Aliases) != digestJSON(aliases) {
		noOp = false
	}
	if digestJSON(previousSelection) != digestJSON(selection) {
		noOp = false
	}
	if operation == OperationActivate {
		if current, ok := intentForPack(state, request.PackID, request.Surface); ok && current.Active && !intentIsExplicit(current) {
			noOp = false
		}
	}
	readiness, conditions := evaluateReadiness(readinessEvaluation{
		Pack: requested, Surface: request.Surface, Scope: ReadinessScopeGlobal,
		Projections: expectedReadinessProjections(observation.Projections, composition.blockers), Resolutions: resolutions,
		Observation: observation.Readiness, Revision: observation.Revision, ObservedAt: f.observationTime(),
	})
	observedEvidence := make([]string, 0, len(observation.Readiness.Evidence))
	for _, evidence := range observation.Readiness.Evidence {
		observedEvidence = append(observedEvidence, reportSafeObservationText(evidence, observation.Projections))
	}
	sort.Strings(observedEvidence)
	pendingEvidence := []string{}
	for _, projection := range observation.Projections {
		if projectionNeedsReconciliation(projection) && !projection.ExternallyManaged {
			pendingEvidence = append(pendingEvidence, projection.ID+": verification pending Apply")
		}
	}
	if !observation.Readiness.AuthorizationObserved {
		pendingEvidence = append(pendingEvidence, "authorization evidence pending a host observation")
	}
	if !observation.Readiness.UsabilityObserved {
		pendingEvidence = append(pendingEvidence, "usability evidence pending a host observation")
	}
	sort.Strings(pendingEvidence)
	pendingHumanActions := make([]string, 0, len(observation.PendingHumanActions))
	for _, action := range observation.PendingHumanActions {
		pendingHumanActions = append(pendingHumanActions, reportSafeObservationText(action, observation.Projections))
	}
	sort.Strings(pendingHumanActions)
	plan := ReconciliationPlan{pack: requested, operation: operation, surface: request.Surface, intentRevision: state.Intent.Revision, documentRevision: state.documentRevision, oldVersion: oldVersion, aliases: cloneAliases(aliases), previousAliases: previousAliases, selection: selection, previousSelection: previousSelection, selectionValidity: selectionValidity, observationFingerprint: observationDigest(observation), resolutions: resolutions, runtimeModeResults: cloneRuntimeModeResults(observation.RuntimeModeResults), readiness: readiness, conditions: conditions, observedEvidence: observedEvidence, pendingEvidence: pendingEvidence, pendingHumanActions: pendingHumanActions, noOp: noOp, activations: composition.activations, blockers: composition.blockers, compositionFacts: composition.packs, intentFacts: composition.intentFacts, beforeIntentFacts: beforeIntentFacts, ownershipFacts: cloneOwnership(state.Ownership), beforeCompositionFacts: beforeCompositionFacts, contractBaselineFacts: contractBaselineFacts, force: force, catalog: f.catalog.Disclosure(requested.CatalogRef)}
	for _, resource := range pack.Resources {
		plan.portable = append(plan.portable, PortableOutcome{Kind: resource.Kind, ID: resource.ID})
	}
	sort.Slice(plan.portable, func(i, j int) bool {
		if plan.portable[i].Kind == plan.portable[j].Kind {
			return plan.portable[i].ID < plan.portable[j].ID
		}
		return plan.portable[i].Kind < plan.portable[j].Kind
	})
	for _, projection := range observation.Projections {
		plan.desired = append(plan.desired, projectionExpectation{projection.ID, projection.DesiredFingerprint, projection.ExternallyManaged})
	}
	sort.Slice(plan.desired, func(i, j int) bool { return plan.desired[i].ID < plan.desired[j].ID })
	if len(actions) > 0 {
		plan.phases = append(plan.phases, PlanPhase{Kind: ConsentReversibleLocal, ApprovalRequired: true, Actions: append([]ProjectionAction(nil), actions...)})
	}
	if len(externalActions) > 0 {
		plan.phases = append(plan.phases, PlanPhase{Kind: ConsentExecutableExternal, ApprovalRequired: true, Actions: externalActions})
	}
	if len(destructiveActions) > 0 {
		plan.phases = append(plan.phases, PlanPhase{Kind: ConsentDestructiveCleanup, ApprovalRequired: true, Actions: append([]ProjectionAction(nil), destructiveActions...)})
	}
	if len(pendingHumanActions) > 0 {
		hostActions := make([]ProjectionAction, 0, len(pendingHumanActions))
		for i, action := range pendingHumanActions {
			hostActions = append(hostActions, ProjectionAction{ID: fmt.Sprintf("host-follow-up:%s:%d", request.Surface, i), Kind: ActionHostFollowUp, Description: action})
		}
		plan.phases = append(plan.phases, PlanPhase{Kind: ConsentHostFollowUp, Actions: hostActions})
	}
	if len(plan.blockers) > 0 {
		plan.noOp = false
	}
	plan.captureSensitiveEffects()
	plan.seal()
	return plan, nil
}

func distinctResourceTargetCollisions(projections []ObservedProjection) []PlanBlocker {
	byTarget := map[string]string{}
	seen := map[string]bool{}
	var blockers []PlanBlocker
	for _, projection := range projections {
		if projection.Action.Target == "" {
			continue
		}
		if !isPackResourceProjection(projection.ID) {
			continue
		}
		target := filepath.Clean(projection.Action.Target)
		prior, exists := byTarget[target]
		if !exists {
			byTarget[target] = projection.ID
			continue
		}
		if prior == projection.ID {
			continue
		}
		pair := prior + "+" + projection.ID
		if seen[pair] {
			continue
		}
		seen[pair] = true
		blockers = append(blockers, PlanBlocker{Kind: BlockerTargetCollision, Subject: pair, Detail: fmt.Sprintf("distinct Pack resources %s and %s target the same path; shared ownership is not supported", prior, projection.ID), Remediation: fmt.Sprintf("select only one of %s and %s, or give one a distinct native name with `packy activate --alias` or `packy update --alias`", prior, projection.ID)})
	}
	sortBlockers(blockers)
	return blockers
}

func isPackResourceProjection(id string) bool {
	kind, _, ok := strings.Cut(id, ":")
	if !ok {
		return false
	}
	switch kind {
	case "skill", "instruction", "agent", "asset", "notice":
		return true
	default:
		return false
	}
}

// Approve records approval of the phase kind of exactly this plan. A phase
// that needs no approval yields an empty receipt.
func (p ReconciliationPlan) Approve(kind ConsentKind) ApprovalReceipt {
	for _, phase := range p.phases {
		if phase.Kind == kind && phase.ApprovalRequired {
			return ApprovalReceipt{planDigest: p.digest, phaseDigest: phase.Digest, kind: kind}
		}
	}
	return ApprovalReceipt{}
}

func (f Facade) Apply(ctx context.Context, request ApplyRequest) (ApplyResult, error) {
	result, err := withCatalogObservation(ctx, f, func(locked Facade) (ApplyResult, error) {
		return locked.apply(ctx, request)
	})
	return result, ReportSafeError(err, &request.Plan)
}

func (f Facade) apply(ctx context.Context, request ApplyRequest) (ApplyResult, error) {
	if !request.Plan.Applicable() {
		return ApplyResult{}, PlanNotActionableError{Disposition: request.Plan.Disposition()}
	}
	if !request.Plan.validSeal() {
		return ApplyResult{}, ErrApprovalMismatch
	}
	if request.Plan.noOp {
		preflight, err := f.preflightPlan(ctx, request.Plan)
		if err != nil {
			return ApplyResult{}, err
		}
		return ApplyResult{Verified: true, PlanID: request.Plan.id, Projections: packOwnershipCount(preflight.state.Ownership, request.Plan.pack.ID, request.Plan.surface), Readiness: request.Plan.readiness, PendingHumanActions: request.Plan.PendingHumanActions()}, nil
	}
	for _, phase := range request.Plan.phases {
		if !phase.ApprovalRequired {
			continue
		}
		approved := false
		for _, receipt := range request.Approvals {
			if receipt.planDigest == request.Plan.digest && receipt.phaseDigest == phase.Digest && receipt.kind == phase.Kind {
				approved = true
				break
			}
		}
		if !approved {
			return ApplyResult{}, ErrApprovalMismatch
		}
	}
	preflight, err := f.preflightPlan(ctx, request.Plan)
	if err != nil {
		return ApplyResult{}, err
	}
	pack, adapter, state := preflight.pack, preflight.adapter, preflight.state
	_, combined, resolutions := preflight.composition, preflight.combined, preflight.resolutions
	if hasExternalCommand(request.Plan.phases) && f.activation.executor == nil {
		return ApplyResult{}, fmt.Errorf("external effects are not configured")
	}

	state.SchemaVersion = 3
	{
		previousIntents := activeIntents(state)
		previousByID := map[string]ActivationIntent{}
		for _, intent := range previousIntents {
			previousByID[intent.PackID] = intent
		}
		activeTarget := request.Plan.operation != OperationDeactivate || request.Plan.partialSelection
		targetVersion := pack.Version
		if request.Plan.operation == OperationDeactivate && request.Plan.oldVersion != "" {
			targetVersion = request.Plan.oldVersion
		}
		explicit := true
		state.Intent = ActivationIntent{PackID: pack.ID, Surface: request.Plan.surface, Version: targetVersion, CatalogRef: pack.CatalogRef, Active: activeTarget, Revision: state.Intent.Revision + 1, ReadinessObligations: append([]ReadinessObligation(nil), pack.ReadinessObligations...), ExternalRequirements: append([]string{}, pack.Requires.Tools...), Aliases: cloneAliases(request.Plan.aliases), Selection: request.Plan.selection, Resources: packResourceIdentities(pack), Explicit: &explicit}
		byID := map[string]ActivationIntent{}
		for _, intent := range previousIntents {
			byID[intent.PackID] = intent
		}
		for _, activation := range request.Plan.activations {
			previous, previouslyActive := previousByID[activation.Pack.ID]
			aliases := previous.Aliases
			if activation.Pack.ID == pack.ID {
				aliases = request.Plan.aliases
			}
			activationSelection := activation.Selection
			explicitIntent := activation.Role != ActivationRequired
			explicitFact := &explicitIntent
			if previouslyActive {
				explicitFact = previous.Explicit
			}
			byID[activation.Pack.ID] = ActivationIntent{PackID: activation.Pack.ID, Surface: request.Plan.surface, Version: activation.Pack.Version, CatalogRef: activation.Pack.CatalogRef, Active: true, Revision: state.Intent.Revision, ReadinessObligations: append([]ReadinessObligation(nil), activation.Pack.ReadinessObligations...), ExternalRequirements: append([]string{}, activation.Pack.Requires.Tools...), Aliases: cloneAliases(aliases), Selection: activationSelection, Resources: packResourceIdentities(activation.Pack), Explicit: explicitFact}
			if activation.Pack.ID == pack.ID {
				byID[activation.Pack.ID] = state.Intent
			}
		}
		if request.Plan.operation == OperationDeactivate {
			byID[pack.ID] = state.Intent
			for id, candidate := range byID {
				if id == pack.ID || !candidate.Active || intentIsExplicit(candidate) {
					continue
				}
				candidate.Active = false
				byID[id] = candidate
			}
		}
		state.Intents = nil
		for _, intent := range byID {
			state.Intents = append(state.Intents, intent)
		}
		sort.Slice(state.Intents, func(i, j int) bool { return state.Intents[i].PackID < state.Intents[j].PackID })
	}
	localActions := phaseActions(request.Plan.phases, ConsentReversibleLocal)
	externalActions := externalEffectActions(request.Plan.phases)
	adapterExternalActions := make([]ProjectionAction, 0, len(externalActions))
	for _, action := range externalActions {
		if action.Kind != ActionExternalCommand {
			adapterExternalActions = append(adapterExternalActions, action)
		}
	}
	destructiveActions := phaseActions(request.Plan.phases, ConsentDestructiveCleanup)
	rollback, err := captureMutationRollback("", nil, slices.Concat(localActions, adapterExternalActions, destructiveActions))
	if err != nil {
		return ApplyResult{}, err
	}
	fail := func(cause error) (ApplyResult, error) {
		if err := rollback.restore(ctx, adapter); err != nil {
			return ApplyResult{}, fmt.Errorf("%w; rollback of local changes failed: %v", cause, err)
		}
		return ApplyResult{}, fmt.Errorf("%w; local changes were rolled back", cause)
	}
	if len(localActions) > 0 {
		if err := rollback.apply(ctx, adapter, localActions); err != nil {
			return fail(ReportSafeError(err, &request.Plan))
		}
	}
	prior := priorCombinedPack(request.Plan, pack)
	verified, err := inspectSurface(ctx, adapter, surfaceTransitionFacts(request.Plan.surface, request.Plan.transitionClient(), request.Plan.operation, prior, combined, state.Ownership, resolutions, f.observationTime()))
	if err != nil {
		return fail(ReportSafeError(err, &request.Plan))
	}
	verificationDesired := withoutExternallyManagedExpectations(request.Plan.desired)
	verificationDesired = withoutActionExpectations(verificationDesired, adapterExternalActions)
	if len(destructiveActions) > 0 {
		verificationDesired = withoutActionExpectations(verificationDesired, destructiveActions)
	}
	verifiedMatches := len(verificationDesired) == 0 || verificationMatches(verificationDesired, verified.Projections)
	if len(verificationDesired) != len(request.Plan.desired) {
		verifiedMatches = verificationMatchesSubset(verificationDesired, verified.Projections)
	}
	if request.Plan.operation == OperationDeactivate && len(destructiveActions) > 0 {
		verifiedMatches = verificationMatchesSubset(verificationDesired, verified.Projections)
	} else if request.Plan.operation == OperationDeactivate {
		present := make([]ObservedProjection, 0, len(verified.Projections))
		for _, projection := range verified.Projections {
			if projection.Goal == ProjectionPresent {
				present = append(present, projection)
			}
		}
		verifiedMatches = verificationMatchesDeactivation(request.Plan.desired, present)
	}
	if !verifiedMatches {
		return fail(fmt.Errorf("%w: %s", ErrVerificationFailed, verificationMismatch(request.Plan.desired, verified.Projections)))
	}
	for _, action := range externalActions {
		var actionErr error
		if action.Kind == ActionExternalCommand {
			actionErr = f.activation.executor.Execute(ctx, action)
		} else if err := rollback.apply(ctx, adapter, []ProjectionAction{action}); err != nil {
			actionErr = err
		}
		if actionErr != nil {
			actionErr = ReportSafeError(actionErr, &request.Plan)
			return fail(fmt.Errorf("external action %s failed; later actions stopped: %w", action.ID, actionErr))
		}
	}
	for _, action := range destructiveActions {
		if err := rollback.apply(ctx, adapter, []ProjectionAction{action}); err != nil {
			return fail(ReportSafeError(err, &request.Plan))
		}
	}
	if len(externalActions) > 0 || len(destructiveActions) > 0 {
		verified, err = inspectSurface(ctx, adapter, surfaceTransitionFacts(request.Plan.surface, request.Plan.transitionClient(), request.Plan.operation, prior, combined, state.Ownership, resolutions, f.observationTime()))
		if err != nil {
			return fail(ReportSafeError(err, &request.Plan))
		}
		verificationProjections := verified.Projections
		if request.Plan.operation == OperationDeactivate {
			actionIDs := make(map[string]bool, len(destructiveActions))
			for _, action := range destructiveActions {
				actionIDs[action.ID] = true
			}
			verificationProjections = make([]ObservedProjection, 0, len(verified.Projections))
			for _, projection := range verified.Projections {
				if projection.Goal == ProjectionPresent || actionIDs[projection.ID] {
					verificationProjections = append(verificationProjections, projection)
				}
			}
		}
		matches := verificationMatches(request.Plan.desired, verificationProjections)
		if request.Plan.operation == OperationUpdate && len(destructiveActions) > 0 {
			matches = verificationMatchesAfterCleanup(request.Plan.desired, verified.Projections, destructiveActions)
		}
		if request.Plan.operation == OperationDeactivate {
			matches = verificationMatchesDeactivation(request.Plan.desired, verificationProjections)
		}
		if !matches {
			return fail(fmt.Errorf("%w: %s", ErrVerificationFailed, verificationMismatch(request.Plan.desired, verified.Projections)))
		}
	}
	previousOwnership := cloneOwnership(state.Ownership)
	state.Ownership = make([]ProjectionOwnership, 0, len(verified.Projections))
	observedOwnershipIDs := map[string]bool{}
	for _, projection := range verified.Projections {
		observedOwnershipIDs[ownershipIDForState(state, request.Plan.surface, projection)] = true
	}
	// Ownership is document-wide. Preserve facts for physical projections not
	// inspected by this surface; a surface adapter may update only identities it
	// actually observed in its sealed transition.
	if state.snapshotManaged {
		for _, owner := range previousOwnership {
			if !observedOwnershipIDs[owner.ID] {
				state.Ownership = append(state.Ownership, owner)
			}
		}
	}
	for _, projection := range verified.Projections {
		if projection.ExternallyManaged || hasPhaseActionID(request.Plan.phases, ConsentDestructiveCleanup, projection.ID) {
			continue
		}
		if projection.DesiredFingerprint == "" {
			continue
		}
		previous, previouslyOwned := ownershipByID(previousOwnership, ownershipIDForState(state, request.Plan.surface, projection))
		owner := ProjectionOwnership{ID: ownershipIDForState(state, request.Plan.surface, projection), ProjectionID: projection.ID, Target: projection.Action.Target, Fingerprint: projection.DesiredFingerprint, PackID: request.Plan.pack.ID, Surface: request.Plan.surface}
		if previouslyOwned {
			owner = previous
			owner.Fingerprint = projection.DesiredFingerprint
			owner.Target = projection.Action.Target
		}
		owner.PackID = request.Plan.pack.ID
		owner.Surface = request.Plan.surface
		state.Ownership = append(state.Ownership, owner)
	}
	sort.Slice(state.Ownership, func(i, j int) bool { return state.Ownership[i].ID < state.Ownership[j].ID })
	if err := saveActivationState(ctx, f.activation.store, request.Plan.surface, &state); err != nil {
		return fail(err)
	}
	fresh := verified.Readiness
	readiness, conditions := evaluateReadiness(readinessEvaluation{
		Pack: request.Plan.pack, Surface: request.Plan.surface, Scope: ReadinessScopeGlobal,
		Projections: observedReadinessProjections(verified.Projections), Resolutions: request.Plan.resolutions,
		Observation: fresh, Revision: verified.Revision, ObservedAt: f.observationTime(),
	})
	var pendingHumanActions []string
	if slices.ContainsFunc(verified.Projections, func(projection ObservedProjection) bool { return projection.Goal == ProjectionPresent }) {
		pendingHumanActions = append(pendingHumanActions, fresh.PendingHumanActions...)
		if len(pendingHumanActions) == 0 {
			pendingHumanActions = append(pendingHumanActions, verified.PendingHumanActions...)
		}
	}
	return ApplyResult{Verified: true, PlanID: request.Plan.id, Projections: packOwnershipCount(state.Ownership, request.Plan.pack.ID, request.Plan.surface), RemovedProjections: removedPackOwnershipCount(previousOwnership, state.Ownership, request.Plan.pack.ID, request.Plan.surface), Readiness: readiness, Conditions: conditions, PendingHumanActions: pendingHumanActions}, nil
}

func removedPackOwnershipCount(before, after []ProjectionOwnership, packID string, surface Surface) int {
	kept := make(map[string]bool, len(after))
	for _, owner := range after {
		if ownershipBelongsToReceipt(owner, packID, surface) {
			kept[owner.ID] = true
		}
	}
	count := 0
	for _, owner := range before {
		if ownershipBelongsToReceipt(owner, packID, surface) && !kept[owner.ID] {
			count++
		}
	}
	return count
}

func packOwnershipCount(values []ProjectionOwnership, packID string, surface Surface) int {
	count := 0
	for _, owner := range values {
		if ownershipBelongsToReceipt(owner, packID, surface) {
			count++
		}
	}
	return count
}

func expectedReadinessProjections(values []ObservedProjection, blockers []PlanBlocker) []ProjectionStatus {
	blocked := make(map[string]bool, len(blockers))
	for _, blocker := range blockers {
		blocked[blocker.Subject] = true
	}
	result := make([]ProjectionStatus, 0, len(values))
	for _, value := range values {
		if value.DesiredFingerprint == "" {
			continue
		}
		health := ProjectionVerified
		if blocked[value.ID] {
			health = ProjectionAmbiguous
		}
		result = append(result, ProjectionStatus{ID: value.ID, Target: value.Action.Target, Health: health, ObservedFingerprint: value.ObservedFingerprint, DesiredFingerprint: value.DesiredFingerprint})
	}
	return result
}

func observedReadinessProjections(values []ObservedProjection) []ProjectionStatus {
	result := make([]ProjectionStatus, 0, len(values))
	for _, value := range values {
		if value.DesiredFingerprint == "" {
			continue
		}
		health := ProjectionMissing
		if value.Exists {
			health = ProjectionDrifted
			if !projectionNeedsReconciliation(value) {
				health = ProjectionVerified
			}
		}
		result = append(result, ProjectionStatus{ID: value.ID, Target: value.Action.Target, Health: health, ObservedFingerprint: value.ObservedFingerprint, DesiredFingerprint: value.DesiredFingerprint})
	}
	return result
}

func projectionNeedsReconciliation(projection ObservedProjection) bool {
	return projection.NeedsReconciliation || projection.ObservedFingerprint != projection.DesiredFingerprint
}

func verificationMatchesSubset(desired []projectionExpectation, observed []ObservedProjection) bool {
	byID := make(map[string]ObservedProjection, len(observed))
	for _, projection := range observed {
		byID[projection.ID] = projection
	}
	for _, expectation := range desired {
		projection, ok := byID[expectation.ID]
		if !ok || projection.NeedsReconciliation || projection.ObservedFingerprint != expectation.Fingerprint {
			return false
		}
	}
	return true
}

func verificationMatchesAfterCleanup(desired []projectionExpectation, observed []ObservedProjection, actions []ProjectionAction) bool {
	if !verificationMatchesSubset(withoutActionExpectations(desired, actions), observed) {
		return false
	}
	byID := make(map[string]ObservedProjection, len(observed))
	for _, projection := range observed {
		byID[projection.ID] = projection
	}
	for _, action := range actions {
		projection, ok := byID[action.ID]
		if !ok || projection.Exists {
			return false
		}
	}
	return true
}

func withoutActionExpectations(values []projectionExpectation, actions []ProjectionAction) []projectionExpectation {
	ids := map[string]bool{}
	for _, action := range actions {
		ids[action.ID] = true
	}
	result := make([]projectionExpectation, 0, len(values))
	for _, value := range values {
		if !ids[value.ID] {
			result = append(result, value)
		}
	}
	return result
}

func hasPhaseActionID(phases []PlanPhase, kind ConsentKind, id string) bool {
	for _, action := range phaseActions(phases, kind) {
		if action.ID == id {
			return true
		}
	}
	return false
}

type planPreflight struct {
	pack        Pack
	adapter     SurfaceAdapter
	state       ActivationState
	composition composition
	combined    Pack
	resolutions []ExecutableResolution
}

func priorCombinedPack(plan ReconciliationPlan, requested Pack) Pack {
	if plan.operation == OperationUpdate && len(plan.beforeCompositionFacts) == 0 {
		return Pack{}
	}
	return composition{
		requested:   requested,
		packs:       plan.beforeCompositionFacts,
		intentFacts: plan.beforeIntentFacts,
		surface:     plan.surface,
	}.combinedPack()
}

func (f Facade) preflightPlan(ctx context.Context, plan ReconciliationPlan) (planPreflight, error) {
	pack, adapter, state, err := f.activationInputsForOperation(ctx, ActivationRequest{PackID: plan.pack.ID, Surface: plan.surface, Selection: plan.selection}, plan.operation)
	if err != nil {
		return planPreflight{}, err
	}
	if state.documentRevision != plan.documentRevision {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("capability-pack state revision changed from %d to %d after Preview; rerun %s to preview a fresh plan", plan.documentRevision, state.documentRevision, plan.operation)}
	}
	pack, err = selectPackResourcesForSurface(pack, plan.selection, plan.surface)
	if err != nil {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("resource selection became invalid after Preview: %v; rerun %s to preview a fresh plan", err, plan.operation)}
	}
	if digestJSON(pack) != digestJSON(plan.pack) {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("catalog-current pack changed after Preview; rerun %s to preview a fresh plan", plan.operation)}
	}
	if plan.operation != OperationDeactivate && digestJSON(f.catalog.Disclosure(pack.CatalogRef)) != digestJSON(plan.catalog) {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("catalog trust policy changed after Preview; rerun %s to preview a fresh plan", plan.operation)}
	}
	loadedIntentRevision := state.Intent.Revision
	currentAliases := []SurfaceAlias{}
	if intent, ok := intentForPack(state, plan.pack.ID, plan.surface); ok {
		currentAliases = intent.Aliases
	}
	canonicalCurrentAliases, canonicalPreviousAliases := cloneAliases(currentAliases), cloneAliases(plan.previousAliases)
	_ = canonicalizeAliases(&canonicalCurrentAliases)
	_ = canonicalizeAliases(&canonicalPreviousAliases)
	if digestJSON(canonicalCurrentAliases) != digestJSON(canonicalPreviousAliases) {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("activation aliases changed after Preview; rerun %s to preview a fresh plan", plan.operation)}
	}
	currentSelection, selectionErr := canonicalSelection(ResourceSelection{})
	if intent, ok := intentForPack(state, plan.pack.ID, plan.surface); ok {
		currentSelection, selectionErr = canonicalSelection(intent.Selection)
	}
	if selectionErr != nil || digestJSON(currentSelection) != digestJSON(plan.previousSelection) {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("resource selection changed after Preview; rerun %s to preview a fresh plan", plan.operation)}
	}
	if plan.operation == OperationDeactivate {
		intent, ok := intentForPack(state, plan.pack.ID, plan.surface)
		if ok && intent.Version != "" {
			pack, err = f.catalog.resolveIntentPackAt(ctx, intent.PackID, intent.Version, intent.CatalogRef)
			if err != nil {
				return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("historical artifact changed after Preview: %v; rerun deactivate to preview a fresh plan", err)}
			}
		}
	}
	if plan.operation != OperationDeactivate {
		state = stateWithSelection(stateWithAliases(state, plan.pack.ID, plan.surface, plan.pack.Version, plan.aliases), plan.pack.ID, plan.surface, plan.pack.Version, plan.selection)
		if state.Intent.PackID == plan.pack.ID && state.Intent.Surface == plan.surface {
			state.Intent.Revision = plan.intentRevision
		}
		for i := range state.Intents {
			if state.Intents[i].PackID == plan.pack.ID && state.Intents[i].Surface == plan.surface {
				state.Intents[i].Revision = plan.intentRevision
			}
		}
	}
	var current composition
	if plan.operation == OperationDeactivate && plan.partialSelection {
		previousPack, previousErr := selectPackResourcesForSurface(pack, plan.previousSelection, plan.surface)
		if previousErr != nil {
			return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("previous resource selection changed after Preview: %v; rerun deactivate to preview a fresh plan", previousErr)}
		}
		before, beforeErr := f.compose(previousPack, state, plan.surface, true)
		if beforeErr != nil || digestJSON(before.packs) != digestJSON(plan.beforeCompositionFacts) {
			return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("previous resource composition changed after Preview; rerun deactivate to preview a fresh plan")}
		}
		state = stateWithSelection(stateWithAliases(cloneActivationState(state), plan.pack.ID, plan.surface, plan.pack.Version, plan.aliases), plan.pack.ID, plan.surface, plan.pack.Version, plan.selection)
		current, err = f.compose(pack, state, plan.surface, true)
	} else {
		useRequestedIntent := plan.operation == OperationDeactivate
		current, err = f.compose(pack, state, plan.surface, useRequestedIntent)
	}
	if err != nil {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("catalog or historical artifact changed after Preview: %v; rerun %s to preview a fresh plan", err, plan.operation)}
	}
	if plan.operation == OperationUpdate && len(plan.beforeCompositionFacts) > 0 {
		before, beforeErr := f.compose(pack, state, plan.surface, true)
		if beforeErr != nil || digestJSON(before.packs) != digestJSON(plan.beforeCompositionFacts) {
			return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("historical update comparison changed after Preview; rerun %s to preview a fresh plan", plan.operation)}
		}
	}
	if plan.operation == OperationDeactivate {
		if plan.partialSelection {
			if digestJSON(current.intentFacts) != digestJSON(plan.intentFacts) {
				return planPreflight{}, StalePlanError{Precondition: "resource selection or active intents changed after Preview; rerun deactivate to preview a fresh plan"}
			}
		} else {
			before := current
			target := f.composeWithout(pack, state, plan.surface)
			if digestJSON(before.packs) != digestJSON(plan.beforeCompositionFacts) {
				return planPreflight{}, StalePlanError{Precondition: "active Pack composition changed after Preview; rerun deactivate to preview a fresh plan"}
			}
			current = target
		}
	}
	planned := composition{requested: plan.pack, surface: plan.surface, packs: plan.compositionFacts, activations: plan.activations, blockers: plan.blockers, intentFacts: plan.intentFacts}
	if current.identityDigest() != planned.identityDigest() {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("dependency or catalog composition changed after Preview; rerun %s to preview a fresh plan", plan.operation)}
	}
	if digestJSON(cloneOwnership(state.Ownership)) != digestJSON(plan.ownershipFacts) {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("projection ownership changed after Preview; rerun %s to preview a fresh plan", plan.operation)}
	}
	combined := current.combinedPack()
	resolutionPack := combined
	if plan.operation == OperationDeactivate {
		resolutionPack = priorCombinedPack(plan, pack)
	}
	resolutions, err := f.resolveExecutables(ctx, resolutionPack, plan.surface, plan.operation == OperationActivate || plan.operation == OperationUpdate)
	if err != nil {
		return planPreflight{}, err
	}
	if !sameResolutions(plan.resolutions, resolutions) {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("executable resolution changed after Preview; rerun %s to preview a fresh plan", plan.operation)}
	}
	before := priorCombinedPack(plan, pack)
	observation, err := inspectSurface(ctx, adapter, surfaceTransitionFacts(plan.surface, plan.transitionClient(), plan.operation, before, combined, state.Ownership, resolutions, f.observationTime()))
	if err != nil {
		return planPreflight{}, err
	}
	if loadedIntentRevision != plan.intentRevision {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("activation intent revision changed from %d to %d; rerun %s to preview a fresh plan", plan.intentRevision, loadedIntentRevision, plan.operation)}
	}
	if observationDigest(observation) != plan.observationFingerprint {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("%s projections changed after Preview; rerun %s to preview a fresh plan", plan.surface, plan.operation)}
	}
	// Historical deactivation inspection needs the complete source Pack above,
	// but the retained receipt must describe only the exact selected closure.
	pack, err = selectPackResourcesForSurface(pack, plan.selection, plan.surface)
	if err != nil {
		return planPreflight{}, StalePlanError{Precondition: fmt.Sprintf("selected resource closure changed after Preview: %v", err)}
	}
	return planPreflight{pack: pack, adapter: adapter, state: state, composition: current, combined: combined, resolutions: resolutions}, nil
}

func (f Facade) activationInputsForOperation(ctx context.Context, request ActivationRequest, operation Operation) (Pack, SurfaceAdapter, ActivationState, error) {
	if f.activation == nil || f.activation.store == nil {
		return Pack{}, nil, ActivationState{}, fmt.Errorf("activation is not configured")
	}
	if err := ValidateSurface(request.Surface); err != nil {
		return Pack{}, nil, ActivationState{}, err
	}
	adapter := f.activation.adapters[request.Surface]
	if adapter == nil {
		return Pack{}, nil, ActivationState{}, fmt.Errorf("no activation adapter configured for CLI surface %q", request.Surface)
	}
	state, err := loadActivationState(ctx, f.activation.store, request.Surface)
	if err != nil {
		return Pack{}, nil, ActivationState{}, err
	}
	intent, hasIntent := intentForPack(state, request.PackID, request.Surface)
	if operation == OperationDeactivate && hasIntent {
		pack, err := f.catalog.resolveIntentPackAt(ctx, request.PackID, intent.Version, intent.CatalogRef)
		if err != nil {
			return Pack{}, nil, ActivationState{}, err
		}
		return pack, adapter, state, nil
	}
	pack, current := f.catalog.catalogMetadataIfPresent(request.PackID)
	if !current {
		return Pack{}, nil, ActivationState{}, failurecode.Error{Code: failurecode.UnknownPack, Message: fmt.Sprintf("unknown capability pack %q in the current catalog; run `packy list` to see available packs", request.PackID)}
	}
	if hasIntent && intent.Active && f.catalog.bound() && intent.CatalogRef == (CatalogRef{}) {
		return Pack{}, nil, ActivationState{}, unboundReceiptError(request.PackID)
	}
	if hasIntent && intent.Active && intent.CatalogRef.Repository != "" && pack.CatalogRef.Repository != "" && intent.CatalogRef.Repository != pack.CatalogRef.Repository {
		return Pack{}, nil, ActivationState{}, crossCatalogError(operation, request.PackID, request.Surface, intent.CatalogRef.Repository, pack.CatalogRef.Repository)
	}
	if operation == OperationActivate && hasIntent && intent.Active && intent.Version != pack.Version {
		return Pack{}, nil, ActivationState{}, fmt.Errorf("capability pack %q is active at %s on %s; use explicit pack update to target catalog current %s", request.PackID, intent.Version, request.Surface, pack.Version)
	}
	pack, err = f.catalog.Show(ctx, request.PackID)
	if err != nil {
		return Pack{}, nil, ActivationState{}, err
	}
	return pack, adapter, state, nil
}

// crossCatalogError explains how to move a Pack ID to the catalog that now
// provides it. The move is an explicit deactivation and a new activation.
func crossCatalogError(operation Operation, id string, surface Surface, installed, current string) error {
	move := fmt.Sprintf("to install it from %s, run `packy deactivate %s --surface %s` and then activate it again", current, id, surface)
	if operation == OperationUpdate {
		return fmt.Errorf("capability pack %q on %s is installed from catalog %s, and updates look only in that catalog, which no longer provides it; %s", id, surface, installed, move)
	}
	return fmt.Errorf("capability pack %q on %s is installed from catalog %s, not %s; %s", id, surface, installed, current, move)
}

func (p *ReconciliationPlan) seal() {
	for i := range p.phases {
		p.phases[i].Digest = digestJSON(struct {
			Kind             ConsentKind
			ApprovalRequired bool
			Actions          []ProjectionAction
		}{p.phases[i].Kind, p.phases[i].ApprovalRequired, p.phases[i].Actions})
	}
	p.digest = digestJSON(p.sealPayload())
	p.id = "plan-" + p.digest[:12]
}

func (p *ReconciliationPlan) captureSensitiveEffects() {
	p.sensitiveEffects = sensitiveEffectOriginsForComposition(
		p.compositionFacts,
		p.activations,
		p.intentFacts,
		p.pack.ID,
		p.selection,
		p.surface,
	)
}
func (p ReconciliationPlan) validSeal() bool {
	copy := p
	copy.seal()
	return copy.digest == p.digest && copy.id == p.id
}
func (p ReconciliationPlan) sealPayload() any {
	return struct {
		PackID, Version   string
		Operation         Operation
		Surface           Surface
		IntentRevision    int
		DocumentRevision  int
		OldVersion        string
		Observation       string
		Phases            []PlanPhase
		Desired           []projectionExpectation
		Portable          []PortableOutcome
		Resolutions       []ExecutableResolution
		RuntimeModes      []RuntimeModeResult
		SensitiveEffects  []SensitiveEffectOrigin
		Readiness         ReadinessStatus
		Pending           []string
		NoOp              bool
		Activations       []PlannedActivation
		Blockers          []PlanBlocker
		Composition       []Pack
		IntentFacts       []ActivationIntent
		BeforeIntentFacts []ActivationIntent
		OwnershipFacts    []ProjectionOwnership
		Before            []Pack
		UpdateContract    []Pack
		Aliases           []SurfaceAlias
		PreviousAliases   []SurfaceAlias
		Selection         ResourceSelection
		PreviousSelection ResourceSelection
		PartialSelection  bool
		SelectionValidity SelectionValidity
		Force             bool
		Catalog           *CatalogDisclosure
	}{p.pack.ID, p.pack.Version, p.operation, p.surface, p.intentRevision, p.documentRevision, p.oldVersion, p.observationFingerprint, p.phases, p.desired, p.portable, p.resolutions, p.runtimeModeResults, p.sensitiveEffects, p.readiness, p.pendingHumanActions, p.noOp, p.activations, p.blockers, p.compositionFacts, p.intentFacts, p.beforeIntentFacts, p.ownershipFacts, p.beforeCompositionFacts, p.contractBaselineFacts, p.aliases, p.previousAliases, p.selection, p.previousSelection, p.partialSelection, p.selectionValidity, p.force, p.catalog}
}

func ownershipByID(values []ProjectionOwnership, id string) (ProjectionOwnership, bool) {
	for _, value := range values {
		if value.ID == id {
			return value, true
		}
	}
	return ProjectionOwnership{}, false
}

func projectionOwnershipID(projection ObservedProjection) string {
	if projection.ProjectionKey != "" {
		return projection.ProjectionKey
	}
	if projection.Action.ProjectionKey != "" {
		return projection.Action.ProjectionKey
	}
	return projection.ID
}

func physicalProjectionID(surface Surface, projection ObservedProjection) string {
	if projection.ProjectionKey != "" || projection.Action.ProjectionKey != "" {
		return projectionOwnershipID(projection)
	}
	return "surface:" + string(surface) + ":" + projection.ID
}

func ownershipIDForState(state ActivationState, surface Surface, projection ObservedProjection) string {
	if state.snapshotManaged {
		return physicalProjectionID(surface, projection)
	}
	return projectionOwnershipID(projection)
}

func appendPhaseAction(phases []PlanPhase, kind ConsentKind, action ProjectionAction) []PlanPhase {
	for i := range phases {
		if phases[i].Kind == kind {
			phases[i].Actions = append(phases[i].Actions, action)
			return phases
		}
	}
	return append(phases, PlanPhase{Kind: kind, ApprovalRequired: true, Actions: []ProjectionAction{action}})
}

func hasExternalCommand(phases []PlanPhase) bool {
	for _, action := range externalEffectActions(phases) {
		if action.Kind == ActionExternalCommand {
			return true
		}
	}
	return false
}

func externalEffectActions(phases []PlanPhase) []ProjectionAction {
	return phaseActions(phases, ConsentExecutableExternal)
}

func cloneOwnership(values []ProjectionOwnership) []ProjectionOwnership {
	result := append([]ProjectionOwnership(nil), values...)
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

func intentForPack(state ActivationState, packID string, surface Surface) (ActivationIntent, bool) {
	for _, intent := range activeIntents(state) {
		if intent.PackID == packID && intent.Surface == surface {
			return intent, true
		}
	}
	return ActivationIntent{}, false
}

func compositionActive(state ActivationState, packs []Pack, surface Surface) bool {
	active := map[string]ActivationIntent{}
	for _, intent := range activeIntents(state) {
		active[intent.PackID] = intent
	}
	for _, pack := range packs {
		intent, ok := active[pack.ID]
		if !ok || !intent.Active || intent.Surface != surface || intent.Version != pack.Version {
			return false
		}
	}
	return len(packs) > 0
}

func ownershipMatchesPack(owners []ProjectionOwnership, projections []ObservedProjection, c composition) bool {
	for _, projection := range projections {
		if projection.NeedsReconciliation {
			return false
		}
		if projection.ExternallyManaged {
			if projection.ObservedFingerprint != projection.DesiredFingerprint {
				return false
			}
			continue
		}
		owner, ok := ownershipByID(owners, physicalProjectionID(c.surface, projection))
		if !ok {
			owner, ok = ownershipByID(owners, projectionOwnershipID(projection))
		}
		if !ok || owner.Fingerprint != projection.DesiredFingerprint || owner.PackID != c.requested.ID || owner.Surface != c.surface {
			return false
		}
	}
	return true
}

func withoutExternallyManagedExpectations(values []projectionExpectation) []projectionExpectation {
	result := make([]projectionExpectation, 0, len(values))
	for _, value := range values {
		if !value.ExternallyManaged {
			result = append(result, value)
		}
	}
	return result
}
func digestJSON(value any) string {
	data, _ := json.Marshal(value)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
func observationDigest(o SurfaceInspection) string {
	type fingerprintProjection struct {
		ID                  string
		Exists              bool
		ObservedFingerprint string
		ExactFingerprint    string `json:",omitempty"`
		DesiredFingerprint  string
		NeedsReconciliation bool
		AdapterProvenance   string `json:",omitempty"`
		ExternallyManaged   bool
		Action              ProjectionAction
	}
	var projections []fingerprintProjection
	for _, projection := range o.Projections {
		projections = append(projections, fingerprintProjection{
			ID: projection.ID, Exists: projection.Exists,
			ObservedFingerprint: projection.ObservedFingerprint,
			ExactFingerprint:    projection.ExactFingerprint,
			DesiredFingerprint:  projection.DesiredFingerprint,
			NeedsReconciliation: projection.NeedsReconciliation,
			AdapterProvenance:   projection.AdapterProvenance,
			ExternallyManaged:   projection.ExternallyManaged,
			Action:              projection.Action,
		})
	}
	sort.Slice(projections, func(i, j int) bool { return projections[i].ID < projections[j].ID })
	pending := append([]string(nil), o.PendingHumanActions...)
	sort.Strings(pending)
	return digestJSON(struct {
		Revision            string
		SkillDiscovery      []SkillDiscoveryFact `json:",omitempty"`
		Projections         []fingerprintProjection
		RuntimeModes        []runtimeModeFingerprint `json:",omitempty"`
		Readiness           ReadinessStatus
		PendingHumanActions []string
	}{Revision: o.Revision, SkillDiscovery: o.SkillDiscovery, Projections: projections, RuntimeModes: runtimeModeFingerprints(o.RuntimeModeResults), PendingHumanActions: pending})
}

type runtimeObservationFingerprint struct {
	State            ObservationState
	Reason           ObservationReason
	ObserverRevision string
	RedactedIdentity string
}

type runtimeModeFingerprint struct {
	ResourceID   string
	ModeID       string
	State        RuntimeModeState
	Requirements []runtimeObservationFingerprint
	Authorities  []runtimeObservationFingerprint
}

// runtimeModeFingerprints deliberately omits ObservedAt. A refreshed probe
// with the same semantic facts and observer revision must not stale a sealed
// plan merely because the adapter stamped a later wall-clock instant.
func runtimeModeFingerprints(values []RuntimeModeResult) []runtimeModeFingerprint {
	result := make([]runtimeModeFingerprint, 0, len(values))
	for _, value := range values {
		item := runtimeModeFingerprint{ResourceID: value.ResourceID, ModeID: value.ModeID, State: value.State, Requirements: []runtimeObservationFingerprint{}, Authorities: []runtimeObservationFingerprint{}}
		for _, fact := range value.Evidence.Requirements {
			item.Requirements = append(item.Requirements, runtimeObservationFingerprint{fact.State, fact.Reason, fact.ObserverRevision, fact.RedactedIdentity})
		}
		for _, fact := range value.Evidence.Authorities {
			item.Authorities = append(item.Authorities, runtimeObservationFingerprint{fact.State, fact.Reason, fact.ObserverRevision, fact.RedactedIdentity})
		}
		result = append(result, item)
	}
	return result
}
func verificationMatches(expected []projectionExpectation, values []ObservedProjection) bool {
	if len(values) != len(expected) || len(values) == 0 {
		return false
	}
	byID := map[string]ObservedProjection{}
	for _, value := range values {
		byID[value.ID] = value
	}
	for _, want := range expected {
		value, ok := byID[want.ID]
		if !ok || value.NeedsReconciliation || value.DesiredFingerprint != want.Fingerprint || value.ObservedFingerprint != want.Fingerprint {
			return false
		}
	}
	return true
}

func verificationMatchesDeactivation(expected []projectionExpectation, values []ObservedProjection) bool {
	byID := map[string]ObservedProjection{}
	for _, value := range values {
		byID[value.ID] = value
	}
	for _, want := range expected {
		value, ok := byID[want.ID]
		if !ok || value.NeedsReconciliation || value.ObservedFingerprint != want.Fingerprint || value.DesiredFingerprint != want.Fingerprint {
			return false
		}
		delete(byID, want.ID)
	}
	for _, value := range byID {
		if value.Exists {
			return false
		}
	}
	return true
}

func verificationMismatch(expected []projectionExpectation, values []ObservedProjection) string {
	want := map[string]string{}
	for _, projection := range expected {
		want[projection.ID] = projection.Fingerprint
	}
	got := map[string]ObservedProjection{}
	for _, projection := range values {
		got[projection.ID] = projection
	}
	var details []string
	ids := make([]string, 0, len(want)+len(got))
	seen := map[string]bool{}
	for id := range want {
		seen[id] = true
		ids = append(ids, id)
	}
	for id := range got {
		if !seen[id] {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	for _, id := range ids {
		observed := got[id]
		if want[id] != observed.ObservedFingerprint {
			details = append(details, fmt.Sprintf("%s expected %s observed %s", id, want[id], observed.ObservedFingerprint))
		} else if observed.NeedsReconciliation {
			details = append(details, fmt.Sprintf("%s adapter reconciliation still pending", id))
		}
	}
	return fmt.Sprintf("expected %d projections, observed %d; %s", len(expected), len(values), strings.Join(details, "; "))
}
func ownedAtComposition(owners []ProjectionOwnership, projection ObservedProjection, fingerprint string, c composition) bool {
	for _, owner := range owners {
		identityMatches := owner.ID == physicalProjectionID(c.surface, projection) || owner.ID == projectionOwnershipID(projection)
		if identityMatches && owner.Fingerprint == fingerprint && owner.PackID == c.requested.ID && owner.Surface == c.surface {
			return true
		}
	}
	return false
}

func forceRepairEligible(owners []ProjectionOwnership, projection ObservedProjection, c composition) bool {
	if projection.Action.Target == "" {
		return false
	}
	owner, ok := ownershipByID(owners, physicalProjectionID(c.surface, projection))
	if !ok {
		owner, ok = ownershipByID(owners, projectionOwnershipID(projection))
	}
	if !ok {
		for _, candidate := range owners {
			if candidate.Target != "" && filepath.Clean(candidate.Target) == filepath.Clean(projection.Action.Target) {
				owner, ok = candidate, true
				break
			}
		}
	}
	return ok && owner.Target != "" && filepath.Clean(owner.Target) == filepath.Clean(projection.Action.Target) && owner.PackID == c.requested.ID && owner.Surface == c.surface
}

// contributesToSharedTarget reports whether a projection writes a block into a
// file other content shares, so remediation removes the block, not the file.
func contributesToSharedTarget(projection ObservedProjection) bool {
	return strings.HasPrefix(projection.ID, "instruction:")
}

func remediationTarget(projection ObservedProjection) string {
	if projection.Action.Target == "" {
		return projection.ID
	}
	return projection.Action.Target
}

func manualRemovalRemediation(projection ObservedProjection) string {
	target := remediationTarget(projection)
	if contributesToSharedTarget(projection) {
		return "remove its Packy contribution from " + target
	}
	return "move or remove " + target
}

func deactivateCommand(request DeactivationRequest) string {
	command := fmt.Sprintf("packy deactivate %s --surface %s", request.PackID, request.Surface)
	for _, resource := range request.Resources {
		command += " --resource " + resource.String()
	}
	return command
}

func forceRemovesProjection(state ActivationState, request DeactivationRequest, projection ObservedProjection) bool {
	owner, owned := ownershipForDeactivation(state, request.Surface, projection, true)
	return owned && owner.PackID == request.PackID && owner.Surface == request.Surface && receiptPermitsRemoval(owner, projection, true)
}

func deactivationRemediation(state ActivationState, request DeactivationRequest, projection ObservedProjection, forceRemoves bool) string {
	if forceRemoves {
		return fmt.Sprintf("run `%s --force` to remove it", deactivateCommand(request))
	}
	if owner, owned := ownershipForDeactivation(state, request.Surface, projection, false); owned && (owner.PackID != request.PackID || owner.Surface != request.Surface) {
		return fmt.Sprintf("run `packy deactivate %s --surface %s` to release it, then deactivate again", owner.PackID, owner.Surface)
	}
	return manualRemovalRemediation(projection) + ", then deactivate again"
}

func restoreRemediation(state ActivationState, surface Surface, projection ObservedProjection) string {
	if owner, owned := ownershipByID(state.Ownership, ownershipIDForState(state, surface, projection)); owned {
		if _, active := intentForPack(state, owner.PackID, surface); active {
			command := fmt.Sprintf("packy update %s --surface %s", owner.PackID, surface)
			if projection.Exists {
				command += " --force"
			}
			return fmt.Sprintf("run `%s` to restore it, then deactivate again", command)
		}
	}
	return fmt.Sprintf("restore %s by updating the Pack that still provides it on %s, then deactivate again", remediationTarget(projection), surface)
}

func adoptionBlocker(owners []ProjectionOwnership, projection ObservedProjection, c composition, operation Operation) (PlanBlocker, bool) {
	if !projection.Exists || projection.ExternallyManaged || projection.DesiredFingerprint == "" {
		return PlanBlocker{}, false
	}
	owner, ok := projectionOwner(owners, projection, c)
	switch {
	case !ok:
		return PlanBlocker{Kind: BlockerOwnership, Subject: projection.ID, Detail: fmt.Sprintf("projection is unmanaged; preserving existing %s content at %s", c.surface, projection.Action.Target), Remediation: fmt.Sprintf("if an interrupted Apply left it, %s and %s again", manualRemovalRemediation(projection), operation)}, true
	case owner.PackID != c.requested.ID || owner.Surface != c.surface:
		return PlanBlocker{Kind: BlockerOwnership, Subject: projection.ID, Detail: ownedByOtherPack(owner) + "; preserving its receipt", Remediation: releaseOwnerRemediation(owner, operation)}, true
	}
	return PlanBlocker{}, false
}

func ownedByOtherPack(owner ProjectionOwnership) string {
	return fmt.Sprintf("projection is owned by Pack %s on %s", owner.PackID, owner.Surface)
}

func releaseOwnerRemediation(owner ProjectionOwnership, operation Operation) string {
	return fmt.Sprintf("run `packy deactivate %s --surface %s` to release it, then %s again", owner.PackID, owner.Surface, operation)
}

func projectionOwner(owners []ProjectionOwnership, projection ObservedProjection, c composition) (ProjectionOwnership, bool) {
	owner, ok := ownershipByID(owners, physicalProjectionID(c.surface, projection))
	if !ok {
		owner, ok = ownershipByID(owners, projectionOwnershipID(projection))
	}
	return owner, ok
}

func receiptTargetMatches(owner ProjectionOwnership, projection ObservedProjection) bool {
	return owner.Target != "" && projection.Action.Target != "" && filepath.Clean(owner.Target) == filepath.Clean(projection.Action.Target)
}

func ownershipByReceiptTarget(owners []ProjectionOwnership, projection ObservedProjection) (ProjectionOwnership, bool) {
	var matched ProjectionOwnership
	found := false
	for _, owner := range owners {
		if !receiptTargetMatches(owner, projection) {
			continue
		}
		if found {
			return ProjectionOwnership{}, false
		}
		matched, found = owner, true
	}
	return matched, found
}

func ownershipForDeactivation(state ActivationState, surface Surface, projection ObservedProjection, force bool) (ProjectionOwnership, bool) {
	owner, owned := ownershipByID(state.Ownership, ownershipIDForState(state, surface, projection))
	if force && !owned {
		return ownershipByReceiptTarget(state.Ownership, projection)
	}
	return owner, owned
}

func receiptPermitsRemoval(owner ProjectionOwnership, projection ObservedProjection, force bool) bool {
	return owner.Fingerprint == projection.ObservedFingerprint || force && receiptTargetMatches(owner, projection)
}

func cloneActivationState(state ActivationState) ActivationState {
	state.Intent.Aliases = cloneAliases(state.Intent.Aliases)
	state.Intent.Selection = cloneSelection(state.Intent.Selection)
	state.Intent.Resources = append([]ResourceIdentity(nil), state.Intent.Resources...)
	state.Intent.ReadinessObligations = append([]ReadinessObligation(nil), state.Intent.ReadinessObligations...)
	state.Intent.ExternalRequirements = append([]string{}, state.Intent.ExternalRequirements...)
	state.Ownership = append([]ProjectionOwnership(nil), state.Ownership...)
	state.Intents = append([]ActivationIntent(nil), state.Intents...)
	for i := range state.Intents {
		state.Intents[i].Aliases = cloneAliases(state.Intents[i].Aliases)
		state.Intents[i].Selection = cloneSelection(state.Intents[i].Selection)
		state.Intents[i].Resources = append([]ResourceIdentity(nil), state.Intents[i].Resources...)
		state.Intents[i].ReadinessObligations = append([]ReadinessObligation(nil), state.Intents[i].ReadinessObligations...)
		state.Intents[i].ExternalRequirements = append([]string{}, state.Intents[i].ExternalRequirements...)
	}
	return state
}

func packResourceIdentities(pack Pack) []ResourceIdentity {
	resources := make([]ResourceIdentity, 0, len(pack.Resources))
	for _, resource := range pack.Resources {
		resources = append(resources, ResourceIdentity{Kind: resource.Kind, ID: resource.ID})
	}
	sort.Slice(resources, func(i, j int) bool { return resources[i].String() < resources[j].String() })
	return resources
}

func cloneAliases(aliases []SurfaceAlias) []SurfaceAlias {
	if aliases == nil {
		return nil
	}
	return append([]SurfaceAlias{}, aliases...)
}

func requestedAliases(pack Pack, surface Surface, supplied []SurfaceAlias, state ActivationState, operation Operation) ([]SurfaceAlias, error) {
	if supplied == nil {
		if intent, ok := intentForPack(state, pack.ID, surface); ok {
			if operation != OperationActivate || intent.Active {
				return cloneAliases(intent.Aliases), nil
			}
		}
	}
	aliases := cloneAliases(supplied)
	if err := canonicalizeAliases(&aliases); err != nil {
		return nil, err
	}
	for _, alias := range aliases {
		if !idPattern.MatchString(alias.Name) {
			return nil, fmt.Errorf("activation alias name %q is invalid", alias.Name)
		}
		if !packHasAliasTarget(pack, alias, surface) {
			return nil, fmt.Errorf("activation alias %s:%s does not identify a resource in the resulting selected closure bound to %s in pack %q", alias.Kind, alias.ID, surface, pack.ID)
		}
	}
	return aliases, nil
}

func intentAliases(state ActivationState, packID string, surface Surface) []SurfaceAlias {
	if intent, ok := intentForPack(state, packID, surface); ok {
		return intent.Aliases
	}
	return nil
}

func aliasesForPack(pack Pack, surface Surface, aliases []SurfaceAlias) []SurfaceAlias {
	if aliases == nil {
		return nil
	}
	result := make([]SurfaceAlias, 0, len(aliases))
	for _, alias := range aliases {
		if packHasAliasTarget(pack, alias, surface) {
			result = append(result, alias)
		}
	}
	_ = canonicalizeAliases(&result)
	return result
}

func stateWithAliases(state ActivationState, packID string, surface Surface, version string, aliases []SurfaceAlias) ActivationState {
	state = cloneActivationState(state)
	intents := activeIntents(state)
	found := false
	for i := range intents {
		if intents[i].PackID == packID && intents[i].Surface == surface {
			intents[i].Aliases = cloneAliases(aliases)
			found = true
		}
	}
	if !found {
		intents = append(intents, ActivationIntent{PackID: packID, Surface: surface, Version: version, Active: true, Revision: state.Intent.Revision, Aliases: cloneAliases(aliases)})
	}
	state.Intents = intents
	for _, intent := range intents {
		if intent.PackID == packID && intent.Surface == surface {
			state.Intent = intent
			break
		}
	}
	return state
}

func stateWithSelection(state ActivationState, packID string, surface Surface, version string, selection ResourceSelection) ActivationState {
	selection, _ = canonicalSelection(selection)
	for i := range state.Intents {
		if state.Intents[i].PackID == packID && state.Intents[i].Surface == surface {
			state.Intents[i].Selection = cloneSelection(selection)
		}
	}
	if state.Intent.PackID == packID && state.Intent.Surface == surface {
		state.Intent.Selection = cloneSelection(selection)
	}
	return state
}

func (f Facade) externalPlan(operation Operation, pack Pack, surface Surface, state ActivationState, resolutions []ExecutableResolution) ([]ProjectionAction, []PlanBlocker) {
	var actions []ProjectionAction
	var blockers []PlanBlocker
	for _, resolution := range resolutions {
		if !resolution.Available {
			if resolution.Capability == "" {
				blockers = append(blockers, PlanBlocker{Kind: BlockerGlobalRequirement, Subject: resolution.Tool, Detail: fmt.Sprintf("required executable %s is missing from PATH", resolution.Tool), Remediation: fmt.Sprintf("install %s on PATH, then retry", resolution.Tool)})
				continue
			}
			if operation != OperationActivate && operation != OperationUpdate {
				blockers = append(blockers, PlanBlocker{Kind: BlockerGlobalRequirement, Subject: resolution.Tool, Detail: "executable acquisition requires an explicit activation or update", Remediation: fmt.Sprintf("preview `packy activate %s --surface %s` or `packy update %s --surface %s` to acquire %s, or install it on PATH", pack.ID, surface, pack.ID, surface, resolution.Tool)})
				continue
			}
			if !resolution.AcquisitionSupported || strings.TrimSpace(resolution.AcquisitionCommand) == "" {
				blockers = append(blockers, PlanBlocker{Kind: BlockerGlobalRequirement, Subject: resolution.Tool, Detail: "no supported acquisition action is available", Remediation: fmt.Sprintf("install %s on PATH, then retry", resolution.Tool)})
				continue
			}
			if strings.TrimSpace(resolution.AcquisitionSource) == "" || strings.TrimSpace(resolution.AcquisitionVersion) == "" {
				blockers = append(blockers, PlanBlocker{Kind: BlockerGlobalRequirement, Subject: resolution.Tool, Detail: "supported acquisition did not resolve an exact source and version", Remediation: fmt.Sprintf("install %s on PATH, then retry", resolution.Tool)})
				continue
			}
			acquisition := ProjectionAction{
				ID: "external:" + resolution.Tool + ":acquire", Kind: ActionExternalCommand, Consent: ConsentExecutableExternal,
				Source: resolution.AcquisitionSource, Version: resolution.AcquisitionVersion,
				Command: resolution.AcquisitionCommand, Args: append([]string(nil), resolution.AcquisitionArgs...),
				Description:    fmt.Sprintf("acquire global tool %s via %s %s", resolution.Tool, resolution.AcquisitionCommand, strings.Join(resolution.AcquisitionArgs, " ")),
				Consequences:   fmt.Sprintf("installs the shared global executable %s at %s for Packy and other workflows", resolution.Tool, resolution.Path),
				RollbackLimits: "pack deactivation does not uninstall the shared executable or delete tool-owned data and credentials",
			}
			actions = append(actions, acquisition)
		}
	}
	sortBlockers(blockers)
	return actions, blockers
}

// inspectSurface is the only gateway from capability-pack policy to host
// observation. It isolates caller and adapter memory, validates the complete
// contract, and canonicalizes facts used by planning and plan sealing.
func inspectSurface(ctx context.Context, adapter SurfaceAdapter, transition SurfaceTransition) (SurfaceInspection, error) {
	transition = cloneSurfaceTransition(transition)
	observation, err := adapter.InspectSurface(ctx, transition)
	if err != nil {
		return SurfaceInspection{}, err
	}
	observation = cloneSurfaceInspection(observation)
	for _, fact := range observation.SkillDiscovery {
		if fact.Name == "" || fact.Target == "" || fact.OtherTarget == "" || fact.Fingerprint == "" || fact.OtherFingerprint == "" || (fact.Host != SurfaceAgents && fact.Host != SurfaceClaude) {
			return SurfaceInspection{}, errors.New("surface adapter returned malformed skill discovery facts")
		}
	}
	sort.Slice(observation.SkillDiscovery, func(i, j int) bool {
		left, right := observation.SkillDiscovery[i], observation.SkillDiscovery[j]
		if left.Target != right.Target {
			return left.Target < right.Target
		}
		return left.OtherTarget < right.OtherTarget
	})
	if len(observation.SkillDiscovery) > 0 {
		observation.Revision = digestJSON(struct {
			Revision  string
			Discovery []SkillDiscoveryFact
		}{observation.Revision, observation.SkillDiscovery})
	}
	observation.Readiness.SkillDiscovery = append([]SkillDiscoveryFact(nil), observation.SkillDiscovery...)
	for _, fact := range observation.SkillDiscovery {
		if fact.Fingerprint == fact.OtherFingerprint && fact.Fingerprint != "unverified" {
			observation.Readiness.Evidence = append(observation.Readiness.Evidence, fmt.Sprintf("%s also discovers an equivalent skill tree %q at %s; this grants no ownership and does not confirm runtime loading", fact.Host, fact.Name, portableProjectionTarget(fact.OtherTarget)))
		}
	}
	for _, blocker := range skillDiscoveryBlockers(observation.SkillDiscovery) {
		observation.PendingHumanActions = append(observation.PendingHumanActions, blocker.detailWithRemediation())
		observation.Readiness.PendingHumanActions = append(observation.Readiness.PendingHumanActions, blocker.detailWithRemediation())
		observation.Readiness.UsabilityObserved = false
		observation.Readiness.Usable = false
	}

	if provider, ok := adapter.(interface {
		controlledCheckDescriptor() ControlledCheckDescriptor
	}); ok {
		descriptor := provider.controlledCheckDescriptor()
		if observation.ControlledCheck.AdapterVersion == "" {
			observation.ControlledCheck.AdapterVersion = descriptor.AdapterVersion
		}
		if observation.ControlledCheck.HostVersion == "" {
			observation.ControlledCheck.HostVersion = descriptor.HostVersion
		}
		if len(observation.ControlledCheck.Instructions) == 0 {
			observation.ControlledCheck.Instructions = append([]string(nil), descriptor.Instructions...)
		}
	}
	seen := make(map[string]struct{}, len(observation.Projections))
	for i := range observation.Projections {
		projection := &observation.Projections[i]
		if projection.ID == "" || projection.Action.ID != projection.ID {
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned a malformed projection identity")
		}
		if _, duplicate := seen[projection.ID]; duplicate {
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned duplicate projection %q", projection.ID)
		}
		if projection.Action.Consent != "" && projection.Action.Consent != ConsentExecutableExternal {
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned unsupported consent %q for projection %q", projection.Action.Consent, projection.ID)
		}
		seen[projection.ID] = struct{}{}
		if transition.ProjectRoot != "" {
			if projection.Action.Target == "" {
				return SurfaceInspection{}, fmt.Errorf("project surface adapter omitted target for projection %q", projection.ID)
			}
			if _, err := RelativeProjectTarget(transition.ProjectRoot, projection.Action.Target); err != nil {
				return SurfaceInspection{}, err
			}
			if !projection.Action.PreviewOnly {
				return SurfaceInspection{}, fmt.Errorf("project preview adapter returned applicable projection %q before project mutation exists", projection.ID)
			}
		} else if projection.Action.PreviewOnly {
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned preview-only projection %q outside a project preview", projection.ID)
		}
		switch projection.Goal {
		case ProjectionPresent:
			if projection.DesiredFingerprint == "" || projection.Action.Mode == ProjectionDeleteTarget || projection.Action.Mode == ProjectionRemoveContent {
				return SurfaceInspection{}, fmt.Errorf("surface adapter returned incompatible present goal for projection %q", projection.ID)
			}
			if projection.NeedsReconciliation && projection.ExternallyManaged {
				return SurfaceInspection{}, fmt.Errorf("surface adapter returned externally managed reconciliation for projection %q", projection.ID)
			}
		case ProjectionAbsent:
			if projection.NeedsReconciliation || projection.DesiredFingerprint != "" || (projection.Action.Mode != ProjectionDeleteTarget && projection.Action.Mode != ProjectionRemoveContent) {
				return SurfaceInspection{}, fmt.Errorf("surface adapter returned incompatible absent goal for projection %q", projection.ID)
			}
		default:
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned zero goal for projection %q", projection.ID)
		}
	}
	unrepresentable := make(map[string]struct{}, len(observation.Unrepresentable))
	for _, resource := range observation.Unrepresentable {
		key := resource.Resource.String()
		if resource.Resource.Kind == "" || resource.Resource.ID == "" || resource.Reason == "" {
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned malformed unrepresentable resource %q", key)
		}
		if _, duplicate := unrepresentable[key]; duplicate {
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned duplicate unrepresentable resource %q", key)
		}
		unrepresentable[key] = struct{}{}
	}
	occupied := make(map[string]struct{}, len(observation.OccupiedNames))
	for _, name := range observation.OccupiedNames {
		key := name.Namespace + ":" + name.Name
		if name.Namespace == "" || name.Name == "" || name.Fingerprint == "" || (name.OwnerType != "reserved" && name.OwnerType != "unmanaged" && name.OwnerType != "packy") {
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned malformed occupied name %q", key)
		}
		if _, duplicate := occupied[key]; duplicate {
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned duplicate occupied name %q", key)
		}
		occupied[key] = struct{}{}
	}
	optionalModes := make(map[string]OptionalMode)
	declaredOptionalAuthorities := make(map[string]struct{})
	contract := transition.Desired.Contract
	if transition.Desired.ID == "" {
		contract = transition.Prior.Contract
	}
	for _, mode := range contract.OptionalModes {
		if _, duplicate := optionalModes[mode.ID]; duplicate {
			return SurfaceInspection{}, fmt.Errorf("surface transition declared duplicate optional mode %q", mode.ID)
		}
		optionalModes[mode.ID] = mode
		for _, authority := range mode.Authorities {
			key := mode.ID + ":" + authority
			if _, duplicate := declaredOptionalAuthorities[key]; duplicate {
				return SurfaceInspection{}, fmt.Errorf("surface transition declared duplicate optional authority %q", key)
			}
			declaredOptionalAuthorities[key] = struct{}{}
		}
	}
	optionalAuthorities := make(map[string]struct{}, len(observation.Readiness.OptionalAuthorities))
	for _, authority := range observation.Readiness.OptionalAuthorities {
		key := authority.ModeID + ":" + authority.Authority
		mode, modeExists := optionalModes[authority.ModeID]
		if authority.ModeID == "" || authority.Authority == "" || authority.Fallback == "" || !modeExists || !slices.Contains(mode.Authorities, authority.Authority) || authority.Fallback != mode.Fallback {
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned malformed optional authority %q", key)
		}
		switch authority.State {
		case OptionalAuthorityAvailable, OptionalAuthorityUnavailable, OptionalAuthorityUnknown:
		default:
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned unsupported optional authority state %q for %q", authority.State, key)
		}
		if _, duplicate := optionalAuthorities[key]; duplicate {
			return SurfaceInspection{}, fmt.Errorf("surface adapter returned duplicate optional authority %q", key)
		}
		optionalAuthorities[key] = struct{}{}
	}
	for key := range declaredOptionalAuthorities {
		if _, observed := optionalAuthorities[key]; !observed {
			return SurfaceInspection{}, fmt.Errorf("surface adapter omitted optional authority %q", key)
		}
	}
	relevantPack := transition.Desired
	if transition.Prior.ID != "" {
		relevantPack = transition.Prior
	}
	results, err := EvaluateRuntimeModes(relevantPack, observation.RuntimeModeEvidence, transition.ObservedAt.UTC().Truncate(time.Second), runtimeEvidenceFreshness)
	if err != nil {
		return SurfaceInspection{}, err
	}
	observation.RuntimeModeResults = results
	sort.Slice(observation.Projections, func(i, j int) bool { return observation.Projections[i].ID < observation.Projections[j].ID })
	sort.Slice(observation.Unrepresentable, func(i, j int) bool {
		return observation.Unrepresentable[i].Resource.String() < observation.Unrepresentable[j].Resource.String()
	})
	sort.Slice(observation.OccupiedNames, func(i, j int) bool {
		if observation.OccupiedNames[i].Namespace != observation.OccupiedNames[j].Namespace {
			return observation.OccupiedNames[i].Namespace < observation.OccupiedNames[j].Namespace
		}
		return observation.OccupiedNames[i].Name < observation.OccupiedNames[j].Name
	})

	sort.Strings(observation.PendingHumanActions)
	sort.Strings(observation.Readiness.PendingHumanActions)
	sort.Strings(observation.Readiness.ControlledCheckSatisfies)
	sort.Strings(observation.Readiness.Evidence)
	sort.Slice(observation.Readiness.OptionalAuthorities, func(i, j int) bool {
		if observation.Readiness.OptionalAuthorities[i].ModeID != observation.Readiness.OptionalAuthorities[j].ModeID {
			return observation.Readiness.OptionalAuthorities[i].ModeID < observation.Readiness.OptionalAuthorities[j].ModeID
		}
		return observation.Readiness.OptionalAuthorities[i].Authority < observation.Readiness.OptionalAuthorities[j].Authority
	})
	sort.Slice(observation.RuntimeModeEvidence, func(i, j int) bool {
		return runtimeModeEvidenceKey(observation.RuntimeModeEvidence[i].ResourceID, observation.RuntimeModeEvidence[i].ModeID) <
			runtimeModeEvidenceKey(observation.RuntimeModeEvidence[j].ResourceID, observation.RuntimeModeEvidence[j].ModeID)
	})
	return observation, nil
}

// Deactivation still needs the prior explicit client to inspect and retire its
// role, even when the retained selection no longer contains a native role.
func (p ReconciliationPlan) transitionClient() string {
	if p.operation == OperationDeactivate {
		return p.previousSelection.Client
	}
	return p.selection.Client
}

func surfaceTransitionFacts(surface Surface, client string, operation Operation, prior, desired Pack, ownership []ProjectionOwnership, resolutions []ExecutableResolution, observedAt time.Time) SurfaceTransition {
	adapterOwnership := adapterOwnershipForSurface(ownership, surface)
	transition := SurfaceTransition{Client: client, Desired: desired, CurrentOwnership: adapterOwnership, ResolvedExecutables: resolutions, ObservedAt: observedAt}
	switch operation {
	case OperationDeactivate:
		transition.Prior = prior
	case OperationUpdate:
		transition.Prior = prior
		for _, owner := range adapterOwnership {
			if owner.PackID == desired.ID {
				transition.ResidualOwnership = append(transition.ResidualOwnership, owner)
			}
		}
	}
	return transition
}

func adapterOwnershipForSurface(ownership []ProjectionOwnership, surface Surface) []ProjectionOwnership {
	var result []ProjectionOwnership
	for _, durable := range cloneOwnership(ownership) {
		if strings.HasPrefix(durable.ID, "surface:") && !strings.HasPrefix(durable.ID, "surface:"+string(surface)+":") {
			continue
		}
		if durable.ProjectionID != "" {
			durable.PhysicalID = durable.ID
			durable.ID = durable.ProjectionID
		}
		result = append(result, durable)
	}
	return result
}

func cloneSurfaceTransition(value SurfaceTransition) SurfaceTransition {
	value.Prior = clonePack(value.Prior)
	value.Desired = clonePack(value.Desired)
	value.CurrentOwnership = cloneOwnership(value.CurrentOwnership)
	value.ResidualOwnership = cloneOwnership(value.ResidualOwnership)
	if value.ReceiptOwnership != nil {
		value.ReceiptOwnership = append([]ProjectionOwnership{}, value.ReceiptOwnership...)
	}
	value.ResolvedExecutables = cloneResolutions(value.ResolvedExecutables)
	if value.ProjectInstallation != nil {
		data, _ := json.Marshal(value.ProjectInstallation)
		var installation ProjectInstallation
		_ = json.Unmarshal(data, &installation)
		if hydrated, err := hydrateProjectLock(installation.Lock); err == nil {
			installation.Lock = hydrated
		}
		value.ProjectInstallation = &installation
	}
	return value
}

func cloneSurfaceInspection(value SurfaceInspection) SurfaceInspection {
	value.SkillDiscovery = append([]SkillDiscoveryFact(nil), value.SkillDiscovery...)
	value.ControlledCheck.Instructions = append([]string(nil), value.ControlledCheck.Instructions...)
	value.Projections = append([]ObservedProjection(nil), value.Projections...)
	value.OccupiedNames = append([]OccupiedName(nil), value.OccupiedNames...)
	value.RuntimeModeEvidence = cloneRuntimeModeEvidence(value.RuntimeModeEvidence)
	value.RuntimeModeResults = cloneRuntimeModeResults(value.RuntimeModeResults)
	for i := range value.Projections {
		value.Projections[i].Action.Args = append([]string(nil), value.Projections[i].Action.Args...)
	}
	value.PendingHumanActions = append([]string(nil), value.PendingHumanActions...)
	value.Unrepresentable = append([]UnrepresentableResource(nil), value.Unrepresentable...)
	value.Readiness.SkillDiscovery = append([]SkillDiscoveryFact(nil), value.Readiness.SkillDiscovery...)
	value.Readiness.PendingHumanActions = append([]string(nil), value.Readiness.PendingHumanActions...)
	value.Readiness.ControlledCheckSatisfies = append([]string(nil), value.Readiness.ControlledCheckSatisfies...)
	value.Readiness.Evidence = append([]string(nil), value.Readiness.Evidence...)
	value.Readiness.OptionalAuthorities = cloneOptionalAuthorities(value.Readiness.OptionalAuthorities)
	return value
}

func cloneOptionalAuthorities(values []OptionalAuthorityObservation) []OptionalAuthorityObservation {
	return append([]OptionalAuthorityObservation(nil), values...)
}

func cloneResolutions(values []ExecutableResolution) []ExecutableResolution {
	result := append([]ExecutableResolution(nil), values...)
	for i := range result {
		result[i].AcquisitionArgs = append([]string(nil), result[i].AcquisitionArgs...)
	}
	return result
}

func (f Facade) resolveExecutables(ctx context.Context, pack Pack, surface Surface, includeAcquisition bool) ([]ExecutableResolution, error) {
	if len(pack.Requires.Tools) == 0 {
		return nil, nil
	}
	if f.activation == nil || f.activation.resolver == nil {
		return nil, fmt.Errorf("pack %q requires an executable resolver", pack.ID)
	}
	result := make([]ExecutableResolution, 0, len(pack.Requires.Tools))
	for _, tool := range pack.Requires.Tools {
		resolution, err := f.activation.resolver.Resolve(ctx, tool)
		if err != nil {
			return nil, fmt.Errorf("resolve required executable %q: %w", tool, err)
		}
		resolution.Tool = tool
		if capability, ok := pack.externalToolCapability(surface, tool); ok {
			resolution.Capability = capability
			if includeAcquisition && !resolution.Available && f.activation.acquirers != nil {
				if acquirer := f.activation.acquirers[capability]; acquirer != nil {
					acquisition, acquisitionErr := acquirer.ResolveAcquisition(ctx)
					if acquisitionErr != nil {
						return nil, fmt.Errorf("resolve acquisition for required executable %q: %w", tool, acquisitionErr)
					}
					resolution.Path = acquisition.Path
					resolution.AcquisitionSupported = acquisition.Command != ""
					resolution.AcquisitionCommand = acquisition.Command
					resolution.AcquisitionArgs = append([]string(nil), acquisition.Args...)
					resolution.AcquisitionSource = acquisition.Source
					resolution.AcquisitionVersion = acquisition.Version
				}
			}
		}
		resolution.AcquisitionArgs = append([]string(nil), resolution.AcquisitionArgs...)
		if resolution.Precondition == "" {
			resolution.Precondition = resolutionFingerprint(resolution)
		}
		result = append(result, resolution)
	}
	return result, nil
}

func resolutionFingerprint(resolution ExecutableResolution) string {
	return digestJSON(struct {
		Tool, Path, ResolvedPath, Origin, Version, Precondition string
		Available, AcquisitionSupported                         bool
		AcquisitionCommand                                      string
		AcquisitionArgs                                         []string
		Capability                                              SurfaceCapabilityType
	}{resolution.Tool, resolution.Path, resolution.ResolvedPath, resolution.Origin, resolution.Version, "", resolution.Available, resolution.AcquisitionSupported, resolution.AcquisitionCommand, resolution.AcquisitionArgs, resolution.Capability})
}

func sameResolutions(want, got []ExecutableResolution) bool {
	if len(want) != len(got) {
		return false
	}
	for i := range want {
		if resolutionFingerprint(want[i]) != resolutionFingerprint(got[i]) || want[i].Precondition != got[i].Precondition {
			return false
		}
	}
	return true
}

func phaseActions(phases []PlanPhase, kind ConsentKind) []ProjectionAction {
	var actions []ProjectionAction
	for _, phase := range phases {
		if phase.Kind == kind {
			for _, action := range phase.Actions {
				action.Args = append([]string(nil), action.Args...)
				actions = append(actions, action)
			}
		}
	}
	return actions
}
