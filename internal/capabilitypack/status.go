package capabilitypack

import (
	"context"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

type StatusRequest struct {
	PackID        string
	Surface       Surface
	Resource      string
	RequireUsable bool
	PackyHome     string
}

type IntentStatus struct {
	Active    bool
	Revision  int
	Version   string
	Selection ResourceSelection
	Resources []ResourceIdentity
}

// CanonicalSelection is the intent's resource selection in canonical form: an
// all selection has no roots and custom roots are distinct and ordered.
func (s IntentStatus) CanonicalSelection() ResourceSelection {
	selection, _ := canonicalSelection(s.Selection)
	return selection
}

type PackLifecycleState string

const (
	PackLifecycleActive        PackLifecycleState = "active"
	PackLifecycleInactiveClean PackLifecycleState = "inactive-clean"
)

type ProjectionHealth string

const (
	ProjectionVerified  ProjectionHealth = "verified"
	ProjectionMissing   ProjectionHealth = "missing"
	ProjectionDrifted   ProjectionHealth = "drifted"
	ProjectionAmbiguous ProjectionHealth = "ambiguous"
	ProjectionUnmanaged ProjectionHealth = "unmanaged"
)

type ProjectionStatus struct {
	ID, Target, ObservedFingerprint, DesiredFingerprint string
	Health                                              ProjectionHealth
	Owner                                               string
}

type ProjectionSummary struct {
	Verified, Missing, Drifted, Ambiguous, Unmanaged int
}

func (s ProjectionSummary) requiresReconciliation() bool {
	return s.Missing > 0 || s.Drifted > 0 || s.Ambiguous > 0 || s.Unmanaged > 0
}

type ResourceSelectionStatus struct {
	Resource        ResourceIdentity
	Selected        bool
	Role            ResourceRole
	DependencyChain []ResourceIdentity
}

type ResourceStatus struct {
	Resource        ResourceIdentity
	Role            ResourceRole
	DependencyChain []ResourceIdentity
	Readiness       ReadinessStatus
	Conditions      []ReadinessCondition
	Projections     ProjectionSummary
	Blockers        []string
}

// ReadinessObservation is fresh host-owned evidence. Observed distinguishes a
// negative observation from an adapter that cannot inspect that dimension.
type ReadinessObservation struct {
	SkillDiscovery           []SkillDiscoveryFact
	AuthorizationObserved    bool
	Authorized               bool
	UsabilityObserved        bool
	Usable                   bool
	OptionalAuthorities      []OptionalAuthorityObservation
	PendingHumanActions      []string
	ControlledCheckSatisfies []string
	Evidence                 []string
}

type OptionalAuthorityState string

const (
	OptionalAuthorityAvailable   OptionalAuthorityState = "available"
	OptionalAuthorityUnavailable OptionalAuthorityState = "unavailable"
	OptionalAuthorityUnknown     OptionalAuthorityState = "unknown"
)

// OptionalAuthorityObservation reports invocation-time authority separately
// from the required configured/authorized/usable readiness dimensions.
type OptionalAuthorityObservation struct {
	ModeID    string
	Authority string
	State     OptionalAuthorityState
	Fallback  string
}

// UnknownOptionalAuthorities returns one explicit unknown observation for every
// optional authority declared by the Pack contract.
func UnknownOptionalAuthorities(pack Pack) []OptionalAuthorityObservation {
	result := []OptionalAuthorityObservation{}
	for _, mode := range pack.Contract.OptionalModes {
		for _, authority := range mode.Authorities {
			result = append(result, OptionalAuthorityObservation{
				ModeID:    mode.ID,
				Authority: authority,
				State:     OptionalAuthorityUnknown,
				Fallback:  mode.Fallback,
			})
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].ModeID != result[j].ModeID {
			return result[i].ModeID < result[j].ModeID
		}
		return result[i].Authority < result[j].Authority
	})
	return result
}

// HistoricalEvidenceStatus states whether the applied manifest semantics are available.
type HistoricalEvidenceStatus struct {
	Available bool   `json:"available"`
	Message   string `json:"message,omitempty"`
}

type StatusEntry struct {
	CatalogCurrent                 bool
	HistoricalEvidence             HistoricalEvidenceStatus
	Pack                           Pack
	Surface                        Surface
	Intent                         IntentStatus
	IntentPresent                  bool
	UpdateAvailable                bool
	UpdateActionAvailable          bool
	Readiness                      ReadinessStatus
	Conditions                     []ReadinessCondition
	OptionalAuthorities            []OptionalAuthorityObservation
	RuntimeModes                   []RuntimeModeResult
	ControlledCheck                ControlledCheckStatus
	ControlledCheckActionAvailable bool
	Projections                    ProjectionSummary
	ProjectionDetails              []ProjectionStatus
	ResourceSelections             []ResourceSelectionStatus
	Resources                      []ResourceStatus
	Blockers                       []string
	MissingRequirements            []string
	InspectionFailed               bool
	PendingHumanActions            []string
	Evidence                       []string
	Contract                       LifecycleContract
	ActivationRole                 ActivationRole
	LifecycleState                 PackLifecycleState
}

type StatusRequirement struct {
	Resource  ResourceIdentity
	Readiness string
	Satisfied bool
}

type StatusReport struct {
	Entries             []StatusEntry
	ObservationFailures []Surface
	Focused             *ResourceStatus
	Requirement         *StatusRequirement
}

type ActiveIntentObservation struct {
	Intents        []ActivationIntent
	FailedSurfaces []Surface
	Failures       map[Surface]string
}

// Deps are what the Pack use cases read and write. Each use case reads only
// the dependencies it needs.
type Deps struct {
	Catalog Catalog
	// RegisteredCatalogs, when not nil, names the registered catalog
	// repositories so receipts are inspected without any Catalog Snapshot.
	RegisteredCatalogs []string
	// Contract stores every Project Pack contract; nil reads and writes files.
	Contract projectcontract.Store
	// Receipts stores the installed Pack receipts of Packy Home.
	Receipts ActivationStore
	// Adapters project the catalog onto the workstation, one per surface.
	Adapters  map[Surface]SurfaceAdapter
	Tools     ExecutableResolver
	Acquirers map[SurfaceCapabilityType]ExecutableAcquirer
	Executor  ExternalExecutor
	// ControlledChecks keeps the controlled check evidence of Packy Home.
	ControlledChecks ControlledCheckEvidenceStore
	// Clock is the observation clock; nil reads the wall clock.
	Clock func() time.Time
}

// engine runs the Pack use cases over one set of Deps.
type engine Deps

func newEngine(deps Deps) engine {
	if deps.Clock == nil {
		deps.Clock = time.Now
	}
	if deps.Contract == nil {
		deps.Contract = projectcontract.Files{}
	}
	return engine(deps)
}

func (f engine) observationTime() time.Time {
	return f.Clock().UTC().Truncate(time.Second)
}

func Status(ctx context.Context, deps Deps, request StatusRequest) (StatusReport, error) {
	f := newEngine(deps)
	if request.Surface != "" {
		if err := ValidateSurface(request.Surface); err != nil {
			return StatusReport{}, err
		}
	}
	return withCatalogObservation(ctx, f, func(locked engine) (StatusReport, error) {
		return locked.status(ctx, request)
	})
}

// ActiveStatus reports fresh status only for explicitly active pack intents.
// It is the read-only summary seam used by Doctor; inactive catalog entries are
// deliberately not inspected.
func ActiveStatus(ctx context.Context, deps Deps) (StatusReport, error) {
	return withCatalogObservation(ctx, newEngine(deps), func(locked engine) (StatusReport, error) {
		return locked.activeStatus(ctx)
	})
}

// ObserveActiveIntents reads durable activation intent without resolving or
// inspecting catalog packs. Per-surface failures remain detached health facts
// so Doctor can still render the most complete report possible.
func ObserveActiveIntents(ctx context.Context, store ActivationStore) ActiveIntentObservation {
	var observation ActiveIntentObservation
	for _, surface := range statusSurfaces() {
		state, err := store.LoadSnapshot(ctx, surface)
		if err != nil {
			observation.FailedSurfaces = append(observation.FailedSurfaces, surface)
			if observation.Failures == nil {
				observation.Failures = map[Surface]string{}
			}
			observation.Failures[surface] = err.Error()
			continue
		}
		for _, intent := range activeIntents(state) {
			if intent.Active && intent.Surface == surface {
				observation.Intents = append(observation.Intents, intent)
			}
		}
	}
	sort.Slice(observation.Intents, func(i, j int) bool {
		if observation.Intents[i].PackID != observation.Intents[j].PackID {
			return observation.Intents[i].PackID < observation.Intents[j].PackID
		}
		return observation.Intents[i].Surface < observation.Intents[j].Surface
	})
	return observation
}

// InstalledFromCatalog returns every active installed Pack receipt that names
// the catalog repository. It fails when any surface's receipts cannot be read,
// so a caller never mistakes unreadable state for an unused catalog.
func InstalledFromCatalog(ctx context.Context, store ActivationStore, repository string) ([]ActivationIntent, error) {
	var installed []ActivationIntent
	for _, surface := range statusSurfaces() {
		state, err := store.LoadSnapshot(ctx, surface)
		if err != nil {
			return nil, err
		}
		for _, intent := range activeIntents(state) {
			if intent.Surface == surface && intent.CatalogRef.Repository == repository {
				installed = append(installed, intent)
			}
		}
	}
	return installed, nil
}

func statusSurfaces() []Surface {
	return SupportedSurfaces()
}

func (f engine) activeStatus(ctx context.Context) (StatusReport, error) {
	if f.Receipts == nil {
		return StatusReport{}, fmt.Errorf("surface inspection is not configured")
	}
	type target struct {
		intent  ActivationIntent
		surface Surface
		state   ActivationState
	}
	var targets []target
	var report StatusReport
	for _, surface := range statusSurfaces() {
		state, err := f.Receipts.LoadSnapshot(ctx, surface)
		if err != nil {
			report.ObservationFailures = append(report.ObservationFailures, surface)
			continue
		}
		for _, intent := range activeIntents(state) {
			if !intent.Active || intent.Surface != surface {
				continue
			}
			targets = append(targets, target{intent: intent, surface: surface, state: state})
		}
	}
	sort.Slice(targets, func(i, j int) bool {
		if targets[i].intent.PackID != targets[j].intent.PackID {
			return targets[i].intent.PackID < targets[j].intent.PackID
		}
		return targets[i].surface < targets[j].surface
	})

	for _, target := range targets {
		pack, current := f.Catalog.currentFor(target.intent.PackID, target.intent.CatalogRef)
		var err error
		if !current {
			pack, err = f.Catalog.resolveIntentPackAt(ctx, target.intent.PackID, target.intent.Version, target.intent.CatalogRef)
			if err != nil {
				report.Entries = append(report.Entries, failedActiveStatusEntry(target.intent, target.surface))
				continue
			}
		}
		entry, err := f.statusEntryWithState(ctx, pack, target.surface, activeOnlyStatusState(target.state))
		if err != nil {
			report.Entries = append(report.Entries, failedActiveStatusEntry(target.intent, target.surface))
			continue
		}
		entry.CatalogCurrent = current
		if !current {
			entry.UpdateAvailable = false
			entry.UpdateActionAvailable = false
		}
		report.Entries = append(report.Entries, entry)
	}
	return report, nil
}

func activeOnlyStatusState(state ActivationState) ActivationState {
	filtered := cloneActivationState(state)
	activePackIDs := map[string]bool{}
	filtered.Intents = filtered.Intents[:0]
	for _, intent := range activeIntents(state) {
		if !intent.Active {
			continue
		}
		activePackIDs[intent.PackID] = true
		filtered.Intents = append(filtered.Intents, intent)
	}
	if !filtered.Intent.Active {
		filtered.Intent = ActivationIntent{}
	}
	filtered.Ownership = filtered.Ownership[:0]
	for _, owner := range state.Ownership {
		if activePackIDs[owner.PackID] {
			filtered.Ownership = append(filtered.Ownership, owner)
		}
	}
	return filtered
}

func failedActiveStatusEntry(intent ActivationIntent, surface Surface) StatusEntry {
	return StatusEntry{
		Pack:             Pack{ID: intent.PackID, Version: intent.Version, CatalogRef: intent.CatalogRef},
		Surface:          surface,
		Intent:           IntentStatus{Active: true, Revision: intent.Revision, Version: intent.Version},
		IntentPresent:    true,
		InspectionFailed: true,
		LifecycleState:   PackLifecycleActive,
	}
}

func (f engine) status(ctx context.Context, request StatusRequest) (StatusReport, error) {
	if request.Resource != "" && (request.PackID == "" || request.Surface == "") {
		return StatusReport{}, fmt.Errorf("a pack and --surface are required when a resource is specified")
	}
	if request.RequireUsable && (request.PackID == "" || request.Surface == "") {
		return StatusReport{}, fmt.Errorf("a pack and --surface are required for require-usable")
	}
	var focused ResourceIdentity
	if request.Resource != "" {
		var err error
		focused, err = ParseResourceIdentity(request.Resource)
		if err != nil {
			return StatusReport{}, fmt.Errorf("invalid resource %q: %w", request.Resource, err)
		}
	}
	packs := f.Catalog.List()
	currentPacks := make(map[string]bool, len(packs))
	knownPacks := make(map[string]bool, len(packs))
	for _, pack := range packs {
		currentPacks[pack.ID] = true
		knownPacks[pack.ID] = true
	}
	states := map[Surface]ActivationState{}
	loadState := func(surface Surface) (ActivationState, error) {
		if state, ok := states[surface]; ok {
			return state, nil
		}
		if f.Receipts == nil {
			return ActivationState{}, fmt.Errorf("surface inspection is not configured")
		}
		state, err := f.Receipts.LoadSnapshot(ctx, surface)
		if err == nil {
			states[surface] = state
		}
		return state, err
	}
	if request.PackID != "" {
		pack, current := f.Catalog.catalogMetadataIfPresent(request.PackID)
		if !current {
			found := false
			for _, surface := range statusSurfaces() {
				if request.Surface != "" && request.Surface != surface {
					continue
				}
				state, err := loadState(surface)
				if err != nil {
					return StatusReport{}, fmt.Errorf("inspect pack %q on %s: %w", request.PackID, surface, err)
				}
				intent, installed := intentForPack(state, request.PackID, surface)
				if !installed || !intent.Active {
					continue
				}
				pack, err = f.Catalog.resolveIntentPackAt(ctx, request.PackID, intent.Version, intent.CatalogRef)
				if err != nil {
					return StatusReport{}, err
				}
				found = true
				break
			}
			if !found {
				return StatusReport{}, failurecode.Error{Code: failurecode.UnknownPack, Message: fmt.Sprintf("unknown capability pack %q in the current catalog; run `packy list` to see available packs", request.PackID)}
			}
			currentPacks[pack.ID] = false
			knownPacks[pack.ID] = true
		}
		packs = []Pack{pack}
	} else {
		if request.Surface != "" {
			if err := ValidateSurface(request.Surface); err != nil {
				return StatusReport{}, err
			}
		}
		for _, surface := range statusSurfaces() {
			if request.Surface != "" && request.Surface != surface {
				continue
			}
			state, err := loadState(surface)
			if err != nil {
				return StatusReport{}, fmt.Errorf("inspect installed packs on %s: %w", surface, err)
			}
			for _, intent := range activeIntents(state) {
				if !intent.Active || knownPacks[intent.PackID] {
					continue
				}
				pack, err := f.Catalog.resolveIntentPackAt(ctx, intent.PackID, intent.Version, intent.CatalogRef)
				if err != nil {
					return StatusReport{}, fmt.Errorf("inspect withdrawn pack %q on %s: %w", intent.PackID, surface, err)
				}
				packs = append(packs, pack)
				currentPacks[intent.PackID] = false
				knownPacks[intent.PackID] = true
			}
		}
	}
	type inspection struct {
		pack    Pack
		surface Surface
		state   ActivationState
		current bool
	}
	var inspections []inspection
	for _, pack := range packs {
		for _, surface := range statusSurfaces() {
			if request.Surface != "" && request.Surface != surface {
				continue
			}
			state, err := loadState(surface)
			if err != nil {
				return StatusReport{}, fmt.Errorf("inspect pack %q on %s: %w", pack.ID, surface, err)
			}
			inspectionPack := pack
			current := currentPacks[pack.ID]
			intent, installed := intentForPack(state, pack.ID, surface)
			// A pack without a surface reports only the surfaces where it is active.
			if request.PackID != "" && request.Surface == "" && (!installed || !intent.Active) {
				continue
			}
			if current && installed && intent.Active && intent.CatalogRef.Repository != "" && intent.CatalogRef.Repository != pack.CatalogRef.Repository {
				current = false
			}
			if !current {
				if !installed || !intent.Active {
					continue
				}
				inspectionPack, err = f.Catalog.resolveIntentPackAt(ctx, intent.PackID, intent.Version, intent.CatalogRef)
				if err != nil {
					return StatusReport{}, fmt.Errorf("inspect withdrawn pack %q on %s: %w", pack.ID, surface, err)
				}
			}
			if !slices.Contains(inspectionPack.Surfaces, surface) {
				intent, installed := intentForPack(state, inspectionPack.ID, surface)
				if !installed || !intent.Active {
					continue
				}
			}
			inspections = append(inspections, inspection{pack: inspectionPack, surface: surface, state: state, current: current})
		}
	}
	// Each entry only observes the surfaces and the held catalog, so the
	// entries are inspected concurrently and reported in order.
	report := StatusReport{Entries: make([]StatusEntry, len(inspections))}
	errs := make([]error, len(inspections))
	var wg sync.WaitGroup
	limit := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i, job := range inspections {
		limit <- struct{}{}
		wg.Go(func() {
			defer func() { <-limit }()
			entry, err := f.statusEntryWithStateAt(ctx, job.pack, job.surface, job.state, request.PackyHome)
			if err != nil {
				errs[i] = fmt.Errorf("inspect pack %q on %s: %w", job.pack.ID, job.surface, err)
				return
			}
			entry.CatalogCurrent = job.current
			if !entry.CatalogCurrent {
				entry.UpdateAvailable = false
				entry.UpdateActionAvailable = false
			}
			report.Entries[i] = entry
		})
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return StatusReport{}, err
		}
	}
	if len(report.Entries) == 0 {
		report.Entries = nil
	}
	if request.PackID != "" && request.Surface != "" && len(report.Entries) == 0 {
		return StatusReport{}, fmt.Errorf("pack %q does not support CLI surface %q", request.PackID, request.Surface)
	}
	if request.Resource != "" {
		entry := report.Entries[0]
		if !entry.HistoricalEvidence.Available {
			for _, resource := range entry.Intent.Resources {
				if resource == focused {
					return StatusReport{}, fmt.Errorf("resource %q is selected in the installed receipt, but its historical resource semantics are unavailable for Pack %s@%s", focused.String(), entry.Pack.ID, entry.Intent.Version)
				}
			}
		}
		for i := range report.Entries[0].Resources {
			resource := &report.Entries[0].Resources[i]
			if resource.Resource == focused {
				report.Focused = resource
				if request.RequireUsable {
					report.Requirement = &StatusRequirement{Resource: focused, Readiness: "usable", Satisfied: resource.Readiness.SatisfiesUsable()}
				}
				return report, nil
			}
		}
		return StatusReport{}, fmt.Errorf("resource %q is unknown or unselected for capability pack %q on %s", focused.String(), request.PackID, request.Surface)
	}
	if request.RequireUsable {
		report.Requirement = &StatusRequirement{Readiness: "usable", Satisfied: report.Entries[0].Readiness.SatisfiesUsable()}
	}
	return report, nil
}

func (f engine) statusEntryWithState(ctx context.Context, pack Pack, surface Surface, state ActivationState) (StatusEntry, error) {
	return f.statusEntryWithStateAt(ctx, pack, surface, state, "")
}

func (f engine) statusEntryWithStateAt(ctx context.Context, pack Pack, surface Surface, state ActivationState, packyHome string) (StatusEntry, error) {
	adapter := f.Adapters[surface]
	if adapter == nil {
		return StatusEntry{}, fmt.Errorf("no activation adapter configured for CLI surface %q", surface)
	}
	entry := StatusEntry{Pack: pack, Surface: surface, HistoricalEvidence: HistoricalEvidenceStatus{Available: true}}
	var err error
	var evidencePack Pack
	var aliases []SurfaceAlias
	selection := ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}
	if intent, ok := intentForPack(state, pack.ID, surface); ok {
		aliases = intent.Aliases
		selection, err = canonicalSelection(intent.Selection)
		if err != nil {
			return StatusEntry{}, err
		}
		entry.Contract = LifecycleContractFor(pack, surface, intent.Aliases)
		entry.Intent = IntentStatus{Active: intent.Active, Revision: intent.Revision, Version: intent.Version, Selection: selection, Resources: append([]ResourceIdentity{}, intent.Resources...)}
		entry.ActivationRole = ActivationExplicit
		entry.IntentPresent = true
		entry.UpdateAvailable = intent.Version != pack.Version
		if entry.UpdateAvailable {
			evidencePack, err = f.Catalog.resolveIntentPackAt(ctx, pack.ID, intent.Version, intent.CatalogRef)
			if err != nil {
				return f.receiptStatusEntry(ctx, entry, intent, state, adapter)
			}
			entry.Contract = LifecycleContractFor(evidencePack, surface, intent.Aliases)
		}
		contractPack := pack
		if evidencePack.ID != "" {
			contractPack = evidencePack
		}
		if !slices.Contains(contractPack.Surfaces, surface) {
			return StatusEntry{}, fmt.Errorf("installed receipt surface %q is absent from matching catalog Pack %s@%s", surface, contractPack.ID, contractPack.Version)
		}
		if evidencePack.ID == "" {
			evidencePack, err = f.Catalog.resolveIntentPackAt(ctx, pack.ID, intent.Version, intent.CatalogRef)
		}
		if err != nil {
			return StatusEntry{}, err
		}
	} else if evidencePack, err = f.Catalog.Show(ctx, pack.ID); err != nil {
		return StatusEntry{}, err
	}
	if entry.Contract.AuthorityDisclosure == "" {
		entry.Contract = LifecycleContractFor(pack, surface, nil)
	}
	if entry.Intent.Active {
		entry.Contract.ResourceDefinitions = definitionsInGraph(entry.Contract.ResourceDefinitions, ResourceGraphForSurface(evidencePack, selection, surface, false))
	}
	entry.ResourceSelections = resourceSelectionFacts(evidencePack, selection, surface, entry.Intent.Active)
	graph := ResourceGraphForSurface(evidencePack, selection, surface, true)
	facts := make(map[string]ResourceClosureFact, len(graph.Resources))
	for _, fact := range graph.Resources {
		facts[fact.Resource.String()] = fact
	}
	for i := range entry.ResourceSelections {
		fact := facts[entry.ResourceSelections[i].Resource.String()]
		entry.ResourceSelections[i].Role = fact.Role
		entry.ResourceSelections[i].DependencyChain = append([]ResourceIdentity{}, fact.DependencyChain...)
		if !entry.Intent.Active {
			entry.ResourceSelections[i].Role = ResourceRoleUnselected
			entry.ResourceSelections[i].DependencyChain = []ResourceIdentity{}
		}
	}
	surfaceComposition, err := f.compose(evidencePack, state, surface, true)
	if err != nil {
		return StatusEntry{}, err
	}
	selectedEvidencePack, err := selectPackResourcesForSurface(evidencePack, selection, surface)
	if err != nil {
		return StatusEntry{}, err
	}
	relevantPack, err := f.statusEvidencePack(selectedEvidencePack, surface, aliases)
	if err != nil {
		return StatusEntry{}, err
	}
	resolutions, err := f.resolveExecutables(ctx, relevantPack, surface, false)
	unobservedRequirements := []string{}
	if err != nil {
		entry.Blockers = append(entry.Blockers, err.Error())
		unobservedRequirements = append(unobservedRequirements, relevantPack.Requires.Tools...)
		resolutions = nil
	}
	for _, resolution := range resolutions {
		if !resolution.Available {
			entry.MissingRequirements = append(entry.MissingRequirements, resolution.Tool)
			entry.Blockers = append(entry.Blockers, fmt.Sprintf("required executable %s is missing", resolution.Tool))
			if entry.Intent.Active {
				entry.PendingHumanActions = append(entry.PendingHumanActions, fmt.Sprintf("install %s and rerun status; Packy will not install it during Status", resolution.Tool))
			}
		}
	}
	observation, inspectErr := inspectSurface(ctx, adapter, SurfaceTransition{ObservedAt: f.observationTime(), Client: selection.Client, ObservationOnly: true, Desired: relevantPack, CurrentOwnership: state.Ownership, ResolvedExecutables: resolutions})
	if inspectErr != nil {
		return StatusEntry{}, inspectErr
	}
	for _, blocker := range skillDiscoveryBlockers(observation.SkillDiscovery) {
		entry.Blockers = append(entry.Blockers, blocker.detailWithRemediation())
	}
	entry.LifecycleState = lifecycleStateForStatus(entry)
	projections := observation.Projections
	if !entry.Intent.Active {
		projections = existingProjections(projections)
	}
	entry.ProjectionDetails, entry.Projections = deriveProjectionStatus(pack.ID, projections, state.Ownership, surfaceComposition)
	entry.UpdateActionAvailable = slices.Contains(entry.Pack.Surfaces, surface) && (entry.UpdateAvailable || entry.Intent.Active && entry.Projections.requiresReconciliation())
	entry.RuntimeModes = cloneRuntimeModeResults(observation.RuntimeModeResults)
	for _, detail := range entry.ProjectionDetails {
		entry.Evidence = append(entry.Evidence, fmt.Sprintf("%s: %s observed=%s desired=%s target=%s", detail.ID, detail.Health, detail.ObservedFingerprint, detail.DesiredFingerprint, detail.Target))
		if detail.Health != ProjectionVerified {
			entry.Blockers = append(entry.Blockers, fmt.Sprintf("%s is %s", detail.ID, detail.Health))
		}
	}
	fresh := observation.Readiness
	if entry.Projections.Verified == len(projections) && len(projections) > 0 {
		entry.PendingHumanActions = append(entry.PendingHumanActions, fresh.PendingHumanActions...)
	}
	entry.Evidence = append(entry.Evidence, fresh.Evidence...)
	entry.OptionalAuthorities = cloneOptionalAuthorities(fresh.OptionalAuthorities)
	if store := f.controlledCheckStore(packyHome); store != nil {
		identity := controlledCheckIdentityFor(evidencePack, surface, ControlledCheckGlobal, "", controlledCheckResources(ResourceGraphForSurface(evidencePack, selection, surface, false)), observation, normalizedControlledCheckDescriptor(surface, observation.ControlledCheck))
		entry.ControlledCheck, err = store.Status(ctx, identity)
		if err != nil {
			return StatusEntry{}, err
		}
	} else {
		entry.ControlledCheck = ControlledCheckStatus{State: ControlledCheckUnknown}
	}
	evaluation := readinessEvaluation{
		Pack: relevantPack, Surface: surface, Scope: ReadinessScopeGlobal,
		Projections: entry.ProjectionDetails, Resolutions: resolutions, UnobservedRequirements: unobservedRequirements, Observation: fresh, Revision: observation.Revision, ObservedAt: f.observationTime(),
		ControlledCheck: &entry.ControlledCheck,
	}
	entry.Readiness, entry.Conditions = evaluateReadiness(evaluation)
	entry.ControlledCheckActionAvailable = controlledCheckActionAvailable(entry.Readiness, entry.Conditions)
	entry.PendingHumanActions = pendingAfterControlledCheck(entry.PendingHumanActions, fresh, &entry.ControlledCheck)
	if entry.Intent.Active {
		entry.Resources = deriveResourceStatuses(graph, evaluation)
	}
	if entry.Readiness.Configured == ReadinessTrue && len(fresh.PendingHumanActions) == 0 {
		entry.PendingHumanActions = append(entry.PendingHumanActions, observation.PendingHumanActions...)
	}
	if entry.Readiness.Authorized == ReadinessFalse {
		entry.Blockers = append(entry.Blockers, "authorization/trust is not freshly demonstrated")
	}
	if entry.Readiness.Usable == ReadinessFalse {
		entry.Blockers = append(entry.Blockers, "runtime usability is not freshly demonstrated")
	}
	sort.Strings(entry.Blockers)
	sort.Strings(entry.MissingRequirements)
	sort.Strings(entry.PendingHumanActions)
	sort.Strings(entry.Evidence)
	return entry, nil
}

func lifecycleStateForStatus(entry StatusEntry) PackLifecycleState {
	if entry.IntentPresent && entry.Intent.Active {
		return PackLifecycleActive
	}
	return PackLifecycleInactiveClean
}

func deriveResourceStatuses(graph ResourceGraph, evaluation readinessEvaluation) []ResourceStatus {
	result := make([]ResourceStatus, 0, len(graph.Resources))
	projections := evaluation.Projections
	allConfigured := len(projections) > 0
	for _, projection := range projections {
		allConfigured = allConfigured && projection.Health == ProjectionVerified
	}
	for _, fact := range graph.Resources {
		if fact.Role == ResourceRoleUnselected {
			continue
		}
		status := ResourceStatus{Resource: fact.Resource, Role: fact.Role, DependencyChain: append([]ResourceIdentity{}, fact.DependencyChain...)}
		resourceProjections := make([]ProjectionStatus, 0, len(projections))
		for _, projection := range projections {
			if projection.ID == fact.Resource.String() {
				resourceProjections = append(resourceProjections, projection)
				addProjectionHealth(&status.Projections, projection.Health)
				if projection.Health != ProjectionVerified {
					status.Blockers = append(status.Blockers, fmt.Sprintf("%s is %s", projection.ID, projection.Health))
				}
			}
		}
		covered := status.Projections.Verified+status.Projections.Missing+status.Projections.Drifted+status.Projections.Ambiguous+status.Projections.Unmanaged > 0
		if !covered {
			resourceProjections = projections
		}
		resourceEvaluation := evaluation
		resourceEvaluation.Resource = &fact.Resource
		resourceEvaluation.Projections = resourceProjections
		status.Readiness, status.Conditions = evaluateReadiness(resourceEvaluation)
		if !covered {
			status.Readiness.Configured = configuredReadiness(allConfigured)
		}
		sort.Strings(status.Blockers)
		result = append(result, status)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Resource.String() < result[j].Resource.String() })
	return result
}

func addProjectionHealth(summary *ProjectionSummary, health ProjectionHealth) {
	switch health {
	case ProjectionVerified:
		summary.Verified++
	case ProjectionMissing:
		summary.Missing++
	case ProjectionDrifted:
		summary.Drifted++
	case ProjectionAmbiguous:
		summary.Ambiguous++
	case ProjectionUnmanaged:
		summary.Unmanaged++
	}
}

// statusEvidencePack excludes unrelated active packs while retaining the
// requested pack's dependency closure and its recorded surface aliases.
func (f engine) statusEvidencePack(pack Pack, surface Surface, aliases []SurfaceAlias) (Pack, error) {
	composition, err := f.composeProject(pack, ActivationState{}, surface, aliases)
	if err != nil {
		return Pack{}, err
	}
	return composition.combinedPack(), nil
}

func deriveProjectionStatus(packID string, observed []ObservedProjection, ownership []ProjectionOwnership, c composition) ([]ProjectionStatus, ProjectionSummary) {
	result := make([]ProjectionStatus, 0, len(observed))
	var summary ProjectionSummary
	for _, p := range observed {
		status := ProjectionStatus{ID: p.ID, Target: portableProjectionTarget(p.Action.Target), ObservedFingerprint: p.ObservedFingerprint, DesiredFingerprint: p.DesiredFingerprint}
		owner, owned := ownershipByID(ownership, physicalProjectionID(c.surface, p))
		if !owned {
			owner, owned = ownershipByID(ownership, projectionOwnershipID(p))
		}
		if p.ExternallyManaged {
			status.Owner = "external"
		} else if owned {
			status.Owner = "packy"
		} else {
			status.Owner = "unmanaged"
		}
		switch {
		case !p.Exists:
			status.Health = ProjectionMissing
			summary.Missing++
		case p.ExternallyManaged && !projectionNeedsReconciliation(p):
			status.Health = ProjectionVerified
			summary.Verified++
		case p.ExternallyManaged:
			status.Health = ProjectionDrifted
			summary.Drifted++
		case projectionNeedsReconciliation(p) && owned:
			status.Health = ProjectionDrifted
			summary.Drifted++
		case projectionNeedsReconciliation(p):
			status.Health = ProjectionUnmanaged
			summary.Unmanaged++
		case !owned:
			status.Health = ProjectionUnmanaged
			summary.Unmanaged++
		case owner.Fingerprint != p.DesiredFingerprint || owner.PackID != packID || owner.Surface != c.surface:
			status.Health = ProjectionAmbiguous
			summary.Ambiguous++
		default:
			status.Health = ProjectionVerified
			summary.Verified++
		}
		result = append(result, status)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, summary
}

func existingProjections(observed []ObservedProjection) []ObservedProjection {
	result := make([]ObservedProjection, 0, len(observed))
	for _, projection := range observed {
		if projection.Exists {
			result = append(result, projection)
		}
	}
	return result
}

func portableProjectionTarget(target string) string {
	if target == "" || !filepath.IsAbs(target) {
		return target
	}
	return filepath.Join("<host-path>", filepath.Base(filepath.Clean(target)))
}
