package lifecycle

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

// receiptStatusEntry observes installed evidence without consulting an unavailable
// historical manifest. A current catalog entry describes only the update target.
func (f engine) receiptStatusEntry(ctx context.Context, entry StatusEntry, intent receipt.ActivationIntent, state receipt.ActivationState, adapter SurfaceAdapter) (StatusEntry, error) {
	matches := 0
	for _, active := range receipt.ActiveIntents(state) {
		if active.PackID == intent.PackID && active.Surface == intent.Surface {
			matches++
		}
	}
	if matches != 1 {
		return StatusEntry{}, fmt.Errorf("installed receipt identity is duplicated or missing")
	}
	owners, err := statusReceiptOwnership(intent, state.Ownership)
	if err != nil {
		return StatusEntry{}, err
	}
	entry.Contract = LifecycleContract{}
	entry.HistoricalEvidence = HistoricalEvidenceStatus{Message: fmt.Sprintf("Pack %s@%s manifest is unavailable; installed projection and readiness policy evidence is retained, but resource, dependency, contract, and runtime semantics are unavailable", intent.PackID, intent.Version)}
	entry.LifecycleState = PackLifecycleActive
	entry.UpdateActionAvailable = slices.Contains(entry.Pack.Surfaces, intent.Surface)
	entry.ControlledCheck = readiness.ControlledCheckStatus{State: readiness.ControlledCheckUnknown}
	policy := pack.Pack{ID: intent.PackID, Version: intent.Version, ReadinessObligations: append([]pack.ReadinessObligation{}, intent.ReadinessObligations...), Requires: pack.Requirements{Tools: append([]string{}, intent.ExternalRequirements...)}}
	resolutions, resolveErr := f.resolveExecutables(ctx, policy, intent.Surface, false)
	unobserved := []string{}
	if resolveErr != nil {
		unobserved = append(unobserved, intent.ExternalRequirements...)
		entry.Blockers = append(entry.Blockers, resolveErr.Error())
	}
	for _, resolution := range resolutions {
		if !resolution.Available {
			entry.MissingRequirements = append(entry.MissingRequirements, resolution.Tool)
			entry.Blockers = append(entry.Blockers, fmt.Sprintf("required executable %s is missing", resolution.Tool))
			entry.PendingHumanActions = append(entry.PendingHumanActions, fmt.Sprintf("install %s and rerun status; Packy will not install it during Status", resolution.Tool))
		}
	}
	observation, err := inspectSurface(ctx, adapter, SurfaceTransition{ObservedAt: f.observationTime(), Client: intent.Selection.Client, ObservationOnly: true, ReceiptOwnership: owners, CurrentOwnership: adapterOwnershipForSurface(state.Ownership, intent.Surface)})
	if err != nil {
		return StatusEntry{}, err
	}
	if len(observation.Projections) != len(owners) {
		return StatusEntry{}, fmt.Errorf("receipt inspection omitted or added an installed projection")
	}
	byID := make(map[string]receipt.ProjectionOwnership, len(owners))
	for _, owner := range owners {
		byID[owner.ID] = owner
	}
	for _, p := range observation.Projections {
		owner, ok := byID[p.ID]
		if !ok || p.Action.Target != owner.Target || p.DesiredFingerprint != owner.Fingerprint || p.Goal != ProjectionPresent {
			return StatusEntry{}, fmt.Errorf("receipt inspection changed installed projection evidence for %q", p.ID)
		}
		detail := readiness.ProjectionStatus{ID: owner.ID, Target: portableProjectionTarget(owner.Target), DesiredFingerprint: owner.Fingerprint, ObservedFingerprint: p.ObservedFingerprint, Owner: "packy", Health: readiness.ProjectionVerified}
		switch {
		case !p.Exists:
			detail.Health = readiness.ProjectionMissing
		case p.ObservedFingerprint != owner.Fingerprint:
			detail.Health = readiness.ProjectionDrifted
		}
		entry.ProjectionDetails = append(entry.ProjectionDetails, detail)
		addProjectionHealth(&entry.Projections, detail.Health)
		entry.Evidence = append(entry.Evidence, fmt.Sprintf("%s: %s observed=%s desired=%s target=%s", detail.ID, detail.Health, detail.ObservedFingerprint, detail.DesiredFingerprint, detail.Target))
		if detail.Health != readiness.ProjectionVerified {
			entry.Blockers = append(entry.Blockers, fmt.Sprintf("%s is %s", detail.ID, detail.Health))
		}
	}
	for _, blocker := range readiness.SkillDiscoveryBlockers(observation.SkillDiscovery) {
		entry.Blockers = append(entry.Blockers, blocker.DetailWithRemediation())
		entry.PendingHumanActions = append(entry.PendingHumanActions, blocker.DetailWithRemediation())
	}
	// Historical host semantics and controlled-check validity cannot be inferred
	// from a receipt. Persisted obligations remain authoritative, with no runtime
	// observations imported from the current manifest or adapter resource graph.
	entry.Readiness, entry.Conditions = readiness.EvaluateReadiness(readiness.ReadinessEvaluation{Pack: policy, Surface: intent.Surface, Scope: readiness.ReadinessScopeGlobal, Projections: entry.ProjectionDetails, Resolutions: resolutions, UnobservedRequirements: unobserved, Observation: readiness.ReadinessObservation{SkillDiscovery: observation.SkillDiscovery}, Revision: observation.Revision, ObservedAt: f.observationTime()})
	sort.Strings(entry.Evidence)
	sort.Strings(entry.Blockers)
	sort.Strings(entry.MissingRequirements)
	sort.Strings(entry.PendingHumanActions)
	return entry, nil
}

func statusReceiptOwnership(intent receipt.ActivationIntent, ownership []receipt.ProjectionOwnership) ([]receipt.ProjectionOwnership, error) {
	invalid := func() ([]receipt.ProjectionOwnership, error) {
		return nil, fmt.Errorf("installed receipt for %s on %s contains invalid identity, selection, readiness, or ownership evidence", intent.PackID, intent.Surface)
	}
	if !pack.IdPattern.MatchString(intent.PackID) || !pack.ValidSemver(intent.Version) || intent.Revision < 0 {
		return invalid()
	}
	if err := receipt.ValidateReceiptClient(receipt.InstalledPackReceipt{Surface: intent.Surface, Selection: intent.Selection, Resources: intent.Resources}, "global"); err != nil {
		return invalid()
	}
	if len(intent.ReadinessObligations) > 0 && !pack.ValidReadinessObligations(intent.ReadinessObligations) {
		return invalid()
	}
	if !sort.StringsAreSorted(intent.ExternalRequirements) || pack.HasDuplicateStrings(intent.ExternalRequirements) {
		return invalid()
	}
	for _, requirement := range intent.ExternalRequirements {
		if !pack.IdPattern.MatchString(requirement) {
			return invalid()
		}
	}
	resources := map[pack.ResourceIdentity]bool{}
	for _, resource := range intent.Resources {
		if _, err := pack.ParseResourceIdentity(resource.String()); err != nil || resources[resource] {
			return invalid()
		}
		resources[resource] = true
	}
	if len(resources) == 0 {
		return invalid()
	}
	selection, err := pack.CanonicalSelection(intent.Selection)
	if err != nil || len(selection.Roots) != len(intent.Selection.Roots) {
		return invalid()
	}
	for _, root := range selection.Roots {
		if !resources[root] {
			return invalid()
		}
	}
	result := []receipt.ProjectionOwnership{}
	seen := map[string]bool{}
	physical := map[string]bool{}
	for _, owner := range ownership {
		if owner.PackID != intent.PackID || owner.Surface != intent.Surface {
			continue
		}
		if owner.ProjectionID == "" || owner.Target == "" || !projectDigestPattern.MatchString(strings.TrimPrefix(owner.Fingerprint, "sha256:")) {
			return invalid()
		}
		if owner.ID != receipt.ReceiptProjectionOwnershipID(owner.Surface, receipt.InstalledProjection{ID: owner.ProjectionID, Target: owner.Target}) {
			return invalid()
		}
		if seen[owner.ProjectionID] || physical[owner.ID] || filepath.Clean(owner.Target) != owner.Target {
			return invalid()
		}
		for _, other := range ownership {
			if other.ID == owner.ID && (other.PackID != owner.PackID || other.Surface != owner.Surface) {
				return invalid()
			}
		}
		seen[owner.ProjectionID], physical[owner.ID] = true, true
		owner.PhysicalID, owner.ID = owner.ID, owner.ProjectionID
		result = append(result, owner)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result, nil
}
