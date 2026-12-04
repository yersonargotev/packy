package lifecycle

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
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

type StatusRequest struct {
	PackID        string
	Surface       pack.Surface
	Resource      string
	RequireUsable bool
	PackyHome     string
}

type IntentStatus struct {
	Active    bool
	Revision  int
	Version   string
	Selection pack.ResourceSelection
	Resources []pack.ResourceIdentity
}

// CanonicalSelection is the intent's resource selection in canonical form: an
// all selection has no roots and custom roots are distinct and ordered.
func (s IntentStatus) CanonicalSelection() pack.ResourceSelection {
	selection, _ := pack.CanonicalSelection(s.Selection)
	return selection
}

type PackLifecycleState string

const (
	PackLifecycleActive        PackLifecycleState = "active"
	PackLifecycleInactiveClean PackLifecycleState = "inactive-clean"
)

type ProjectionSummary struct {
	Verified, Missing, Drifted, Ambiguous, Unmanaged int
}

func (s ProjectionSummary) requiresReconciliation() bool {
	return s.Missing > 0 || s.Drifted > 0 || s.Ambiguous > 0 || s.Unmanaged > 0
}

type ResourceStatus struct {
	Resource        pack.ResourceIdentity
	Role            pack.ResourceRole
	DependencyChain []pack.ResourceIdentity
	Readiness       readiness.ReadinessStatus
	Conditions      []readiness.ReadinessCondition
	Projections     ProjectionSummary
	Blockers        []string
}

// UnknownOptionalAuthorities returns one explicit unknown observation for every
// optional authority declared by the Pack contract.
func UnknownOptionalAuthorities(pack pack.Pack) []readiness.OptionalAuthorityObservation {
	result := []readiness.OptionalAuthorityObservation{}
	for _, mode := range pack.Contract.OptionalModes {
		for _, authority := range mode.Authorities {
			result = append(result, readiness.OptionalAuthorityObservation{
				ModeID:    mode.ID,
				Authority: authority,
				State:     readiness.OptionalAuthorityUnknown,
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
	Pack                           pack.Pack
	Surface                        pack.Surface
	Intent                         IntentStatus
	IntentPresent                  bool
	UpdateAvailable                bool
	UpdateActionAvailable          bool
	Readiness                      readiness.ReadinessStatus
	Conditions                     []readiness.ReadinessCondition
	OptionalAuthorities            []readiness.OptionalAuthorityObservation
	RuntimeModes                   []pack.RuntimeModeResult
	ControlledCheck                readiness.ControlledCheckStatus
	ControlledCheckActionAvailable bool
	Projections                    ProjectionSummary
	ProjectionDetails              []readiness.ProjectionStatus
	ResourceSelections             []pack.ResourceSelectionStatus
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
	Resource  pack.ResourceIdentity
	Readiness string
	Satisfied bool
}

type StatusReport struct {
	Entries             []StatusEntry
	ObservationFailures []pack.Surface
	Focused             *ResourceStatus
	Requirement         *StatusRequirement
}

type ActiveIntentObservation struct {
	Intents        []receipt.ActivationIntent
	FailedSurfaces []pack.Surface
	Failures       map[pack.Surface]string
}

// Deps are what the Pack use cases read and write. Each use case reads only
// the dependencies it needs.
type Deps struct {
	Catalog pack.Catalog
	// RegisteredCatalogs, when not nil, names the registered catalog
	// repositories so receipts are inspected without any Catalog Snapshot.
	RegisteredCatalogs []string
	// Contract stores every Project Pack contract; nil reads and writes files.
	Contract projectcontract.Store
	// Receipts stores the installed Pack receipts of Packy Home.
	Receipts ActivationStore
	// Adapters project the catalog onto the workstation, one per surface.
	Adapters  map[pack.Surface]SurfaceAdapter
	Tools     ExecutableResolver
	Acquirers map[pack.SurfaceCapabilityType]ExecutableAcquirer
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
		if err := pack.ValidateSurface(request.Surface); err != nil {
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
				observation.Failures = map[pack.Surface]string{}
			}
			observation.Failures[surface] = err.Error()
			continue
		}
		for _, intent := range receipt.ActiveIntents(state) {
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
func InstalledFromCatalog(ctx context.Context, store ActivationStore, repository string) ([]receipt.ActivationIntent, error) {
	var installed []receipt.ActivationIntent
	for _, surface := range statusSurfaces() {
		state, err := store.LoadSnapshot(ctx, surface)
		if err != nil {
			return nil, err
		}
		for _, intent := range receipt.ActiveIntents(state) {
			if intent.Surface == surface && intent.CatalogRef.Repository == repository {
				installed = append(installed, intent)
			}
		}
	}
	return installed, nil
}

func statusSurfaces() []pack.Surface {
	return pack.SupportedSurfaces()
}

func (f engine) activeStatus(ctx context.Context) (StatusReport, error) {
	if f.Receipts == nil {
		return StatusReport{}, fmt.Errorf("surface inspection is not configured")
	}
	type target struct {
		intent  receipt.ActivationIntent
		surface pack.Surface
		state   receipt.ActivationState
	}
	var targets []target
	var report StatusReport
	for _, surface := range statusSurfaces() {
		state, err := f.Receipts.LoadSnapshot(ctx, surface)
		if err != nil {
			report.ObservationFailures = append(report.ObservationFailures, surface)
			continue
		}
		for _, intent := range receipt.ActiveIntents(state) {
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
		pack, current := f.Catalog.CurrentFor(target.intent.PackID, target.intent.CatalogRef)
		var err error
		if !current {
			pack, err = f.Catalog.ResolveIntentPackAt(ctx, target.intent.PackID, target.intent.Version, target.intent.CatalogRef)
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

func activeOnlyStatusState(state receipt.ActivationState) receipt.ActivationState {
	filtered := receipt.CloneActivationState(state)
	activePackIDs := map[string]bool{}
	filtered.Intents = filtered.Intents[:0]
	for _, intent := range receipt.ActiveIntents(state) {
		if !intent.Active {
			continue
		}
		activePackIDs[intent.PackID] = true
		filtered.Intents = append(filtered.Intents, intent)
	}
	if !filtered.Intent.Active {
		filtered.Intent = receipt.ActivationIntent{}
	}
	filtered.Ownership = filtered.Ownership[:0]
	for _, owner := range state.Ownership {
		if activePackIDs[owner.PackID] {
			filtered.Ownership = append(filtered.Ownership, owner)
		}
	}
	return filtered
}

func failedActiveStatusEntry(intent receipt.ActivationIntent, surface pack.Surface) StatusEntry {
	return StatusEntry{
		Pack:             pack.Pack{ID: intent.PackID, Version: intent.Version, CatalogRef: intent.CatalogRef},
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
	var focused pack.ResourceIdentity
	if request.Resource != "" {
		var err error
		focused, err = pack.ParseResourceIdentity(request.Resource)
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
	states := map[pack.Surface]receipt.ActivationState{}
	loadState := func(surface pack.Surface) (receipt.ActivationState, error) {
		if state, ok := states[surface]; ok {
			return state, nil
		}
		if f.Receipts == nil {
			return receipt.ActivationState{}, fmt.Errorf("surface inspection is not configured")
		}
		state, err := f.Receipts.LoadSnapshot(ctx, surface)
		if err == nil {
			states[surface] = state
		}
		return state, err
	}
	if request.PackID != "" {
		p, current := f.Catalog.CatalogMetadataIfPresent(request.PackID)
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
				p, err = f.Catalog.ResolveIntentPackAt(ctx, request.PackID, intent.Version, intent.CatalogRef)
				if err != nil {
					return StatusReport{}, err
				}
				found = true
				break
			}
			if !found {
				return StatusReport{}, failurecode.Error{Code: failurecode.UnknownPack, Message: fmt.Sprintf("unknown capability pack %q in the current catalog; run `packy list` to see available packs", request.PackID)}
			}
			currentPacks[p.ID] = false
			knownPacks[p.ID] = true
		}
		packs = []pack.Pack{p}
	} else {
		if request.Surface != "" {
			if err := pack.ValidateSurface(request.Surface); err != nil {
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
			for _, intent := range receipt.ActiveIntents(state) {
				if !intent.Active || knownPacks[intent.PackID] {
					continue
				}
				pack, err := f.Catalog.ResolveIntentPackAt(ctx, intent.PackID, intent.Version, intent.CatalogRef)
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
		pack    pack.Pack
		surface pack.Surface
		state   receipt.ActivationState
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
				inspectionPack, err = f.Catalog.ResolveIntentPackAt(ctx, intent.PackID, intent.Version, intent.CatalogRef)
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

func (f engine) statusEntryWithState(ctx context.Context, pack pack.Pack, surface pack.Surface, state receipt.ActivationState) (StatusEntry, error) {
	return f.statusEntryWithStateAt(ctx, pack, surface, state, "")
}

func (f engine) statusEntryWithStateAt(ctx context.Context, p pack.Pack, surface pack.Surface, state receipt.ActivationState, packyHome string) (StatusEntry, error) {
	adapter := f.Adapters[surface]
	if adapter == nil {
		return StatusEntry{}, fmt.Errorf("no activation adapter configured for CLI surface %q", surface)
	}
	entry := StatusEntry{Pack: p, Surface: surface, HistoricalEvidence: HistoricalEvidenceStatus{Available: true}}
	var err error
	var evidencePack pack.Pack
	var aliases []receipt.SurfaceAlias
	selection := pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}
	if intent, ok := intentForPack(state, p.ID, surface); ok {
		aliases = intent.Aliases
		selection, err = pack.CanonicalSelection(intent.Selection)
		if err != nil {
			return StatusEntry{}, err
		}
		entry.Contract = LifecycleContractFor(p, surface, intent.Aliases)
		entry.Intent = IntentStatus{Active: intent.Active, Revision: intent.Revision, Version: intent.Version, Selection: selection, Resources: append([]pack.ResourceIdentity{}, intent.Resources...)}
		entry.ActivationRole = ActivationExplicit
		entry.IntentPresent = true
		entry.UpdateAvailable = intent.Version != p.Version
		if entry.UpdateAvailable {
			evidencePack, err = f.Catalog.ResolveIntentPackAt(ctx, p.ID, intent.Version, intent.CatalogRef)
			if err != nil {
				return f.receiptStatusEntry(ctx, entry, intent, state, adapter)
			}
			entry.Contract = LifecycleContractFor(evidencePack, surface, intent.Aliases)
		}
		contractPack := p
		if evidencePack.ID != "" {
			contractPack = evidencePack
		}
		if !slices.Contains(contractPack.Surfaces, surface) {
			return StatusEntry{}, fmt.Errorf("installed receipt surface %q is absent from matching catalog Pack %s@%s", surface, contractPack.ID, contractPack.Version)
		}
		if evidencePack.ID == "" {
			evidencePack, err = f.Catalog.ResolveIntentPackAt(ctx, p.ID, intent.Version, intent.CatalogRef)
		}
		if err != nil {
			return StatusEntry{}, err
		}
	} else if evidencePack, err = f.Catalog.Show(ctx, p.ID); err != nil {
		return StatusEntry{}, err
	}
	if entry.Contract.AuthorityDisclosure == "" {
		entry.Contract = LifecycleContractFor(p, surface, nil)
	}
	if entry.Intent.Active {
		entry.Contract.ResourceDefinitions = pack.DefinitionsInGraph(entry.Contract.ResourceDefinitions, ResourceGraphForSurface(evidencePack, selection, surface, false))
	}
	entry.ResourceSelections = pack.ResourceSelectionFacts(evidencePack, selection, surface, entry.Intent.Active)
	graph := ResourceGraphForSurface(evidencePack, selection, surface, true)
	facts := make(map[string]pack.ResourceClosureFact, len(graph.Resources))
	for _, fact := range graph.Resources {
		facts[fact.Resource.String()] = fact
	}
	for i := range entry.ResourceSelections {
		fact := facts[entry.ResourceSelections[i].Resource.String()]
		entry.ResourceSelections[i].Role = fact.Role
		entry.ResourceSelections[i].DependencyChain = append([]pack.ResourceIdentity{}, fact.DependencyChain...)
		if !entry.Intent.Active {
			entry.ResourceSelections[i].Role = pack.ResourceRoleUnselected
			entry.ResourceSelections[i].DependencyChain = []pack.ResourceIdentity{}
		}
	}
	surfaceComposition, err := f.compose(evidencePack, state, surface, true)
	if err != nil {
		return StatusEntry{}, err
	}
	selectedEvidencePack, err := pack.SelectPackResourcesForSurface(evidencePack, selection, surface)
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
	for _, blocker := range readiness.SkillDiscoveryBlockers(observation.SkillDiscovery) {
		entry.Blockers = append(entry.Blockers, blocker.DetailWithRemediation())
	}
	entry.LifecycleState = lifecycleStateForStatus(entry)
	projections := observation.Projections
	if !entry.Intent.Active {
		projections = existingProjections(projections)
	}
	entry.ProjectionDetails, entry.Projections = deriveProjectionStatus(p.ID, projections, state.Ownership, surfaceComposition)
	entry.UpdateActionAvailable = slices.Contains(entry.Pack.Surfaces, surface) && (entry.UpdateAvailable || entry.Intent.Active && entry.Projections.requiresReconciliation())
	entry.RuntimeModes = pack.CloneRuntimeModeResults(observation.RuntimeModeResults)
	for _, detail := range entry.ProjectionDetails {
		entry.Evidence = append(entry.Evidence, fmt.Sprintf("%s: %s observed=%s desired=%s target=%s", detail.ID, detail.Health, detail.ObservedFingerprint, detail.DesiredFingerprint, detail.Target))
		if detail.Health != readiness.ProjectionVerified {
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
		entry.ControlledCheck = readiness.ControlledCheckStatus{State: readiness.ControlledCheckUnknown}
	}
	evaluation := readiness.ReadinessEvaluation{
		Pack: relevantPack, Surface: surface, Scope: readiness.ReadinessScopeGlobal,
		Projections: entry.ProjectionDetails, Resolutions: resolutions, UnobservedRequirements: unobservedRequirements, Observation: fresh, Revision: observation.Revision, ObservedAt: f.observationTime(),
		ControlledCheck: &entry.ControlledCheck,
	}
	entry.Readiness, entry.Conditions = readiness.EvaluateReadiness(evaluation)
	entry.ControlledCheckActionAvailable = readiness.ControlledCheckActionAvailable(entry.Readiness, entry.Conditions)
	entry.PendingHumanActions = readiness.PendingAfterControlledCheck(entry.PendingHumanActions, fresh, &entry.ControlledCheck)
	if entry.Intent.Active {
		entry.Resources = deriveResourceStatuses(graph, evaluation)
	}
	if entry.Readiness.Configured == readiness.ReadinessTrue && len(fresh.PendingHumanActions) == 0 {
		entry.PendingHumanActions = append(entry.PendingHumanActions, observation.PendingHumanActions...)
	}
	if entry.Readiness.Authorized == readiness.ReadinessFalse {
		entry.Blockers = append(entry.Blockers, "authorization/trust is not freshly demonstrated")
	}
	if entry.Readiness.Usable == readiness.ReadinessFalse {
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

func deriveResourceStatuses(graph pack.ResourceGraph, evaluation readiness.ReadinessEvaluation) []ResourceStatus {
	result := make([]ResourceStatus, 0, len(graph.Resources))
	projections := evaluation.Projections
	allConfigured := len(projections) > 0
	for _, projection := range projections {
		allConfigured = allConfigured && projection.Health == readiness.ProjectionVerified
	}
	for _, fact := range graph.Resources {
		if fact.Role == pack.ResourceRoleUnselected {
			continue
		}
		status := ResourceStatus{Resource: fact.Resource, Role: fact.Role, DependencyChain: append([]pack.ResourceIdentity{}, fact.DependencyChain...)}
		resourceProjections := make([]readiness.ProjectionStatus, 0, len(projections))
		for _, projection := range projections {
			if projection.ID == fact.Resource.String() {
				resourceProjections = append(resourceProjections, projection)
				addProjectionHealth(&status.Projections, projection.Health)
				if projection.Health != readiness.ProjectionVerified {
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
		status.Readiness, status.Conditions = readiness.EvaluateReadiness(resourceEvaluation)
		if !covered {
			status.Readiness.Configured = readiness.ConfiguredReadiness(allConfigured)
		}
		sort.Strings(status.Blockers)
		result = append(result, status)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Resource.String() < result[j].Resource.String() })
	return result
}

func addProjectionHealth(summary *ProjectionSummary, health readiness.ProjectionHealth) {
	switch health {
	case readiness.ProjectionVerified:
		summary.Verified++
	case readiness.ProjectionMissing:
		summary.Missing++
	case readiness.ProjectionDrifted:
		summary.Drifted++
	case readiness.ProjectionAmbiguous:
		summary.Ambiguous++
	case readiness.ProjectionUnmanaged:
		summary.Unmanaged++
	}
}

// statusEvidencePack excludes unrelated active packs while retaining the
// requested pack's dependency closure and its recorded surface aliases.
func (f engine) statusEvidencePack(p pack.Pack, surface pack.Surface, aliases []receipt.SurfaceAlias) (pack.Pack, error) {
	composition, err := f.composeProject(p, receipt.ActivationState{}, surface, aliases)
	if err != nil {
		return pack.Pack{}, err
	}
	return composition.combinedPack(), nil
}

func deriveProjectionStatus(packID string, observed []ObservedProjection, ownership []receipt.ProjectionOwnership, c composition) ([]readiness.ProjectionStatus, ProjectionSummary) {
	result := make([]readiness.ProjectionStatus, 0, len(observed))
	var summary ProjectionSummary
	for _, p := range observed {
		status := readiness.ProjectionStatus{ID: p.ID, Target: portableProjectionTarget(p.Action.Target), ObservedFingerprint: p.ObservedFingerprint, DesiredFingerprint: p.DesiredFingerprint}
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
			status.Health = readiness.ProjectionMissing
			summary.Missing++
		case p.ExternallyManaged && !projectionNeedsReconciliation(p):
			status.Health = readiness.ProjectionVerified
			summary.Verified++
		case p.ExternallyManaged:
			status.Health = readiness.ProjectionDrifted
			summary.Drifted++
		case projectionNeedsReconciliation(p) && owned:
			status.Health = readiness.ProjectionDrifted
			summary.Drifted++
		case projectionNeedsReconciliation(p):
			status.Health = readiness.ProjectionUnmanaged
			summary.Unmanaged++
		case !owned:
			status.Health = readiness.ProjectionUnmanaged
			summary.Unmanaged++
		case owner.Fingerprint != p.DesiredFingerprint || owner.PackID != packID || owner.Surface != c.surface:
			status.Health = readiness.ProjectionAmbiguous
			summary.Ambiguous++
		default:
			status.Health = readiness.ProjectionVerified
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
