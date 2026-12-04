package receipt

import (
	"errors"
	"fmt"
	"sort"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/pack"
)

type ActivationState struct {
	SchemaVersion    int                   `json:"schema_version"`
	Intent           ActivationIntent      `json:"intent"`
	Intents          []ActivationIntent    `json:"intents,omitempty"`
	Ownership        []ProjectionOwnership `json:"ownership,omitempty"`
	DocumentRevision int                   `json:"-"`
	SnapshotManaged  bool                  `json:"-"`
}

type ActivationIntent struct {
	PackID  string       `json:"pack_id"`
	Surface pack.Surface `json:"surface"`
	Version string       `json:"version"`
	pack.CatalogRef
	Active               bool                       `json:"active"`
	Revision             int                        `json:"revision"`
	ReadinessObligations []pack.ReadinessObligation `json:"readiness_obligations"`
	ExternalRequirements []string                   `json:"external_requirements"`
	Aliases              []SurfaceAlias             `json:"aliases"`
	Selection            pack.ResourceSelection     `json:"selection"`
	Resources            []pack.ResourceIdentity    `json:"resources,omitempty"`
	Explicit             *bool                      `json:"explicit,omitempty"`
}

type ProjectionOwnership struct {
	ID           string       `json:"id"`
	ProjectionID string       `json:"projection_id,omitempty"`
	PhysicalID   string       `json:"-"`
	Target       string       `json:"target,omitempty"`
	Fingerprint  string       `json:"fingerprint"`
	PackID       string       `json:"pack_id"`
	Surface      pack.Surface `json:"surface"`
}

type SurfaceAlias struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

type LifecycleBinding struct {
	ClientProjection *pack.ClientProjection `json:"client_projection,omitempty"`
	Surface          pack.Surface           `json:"surface,omitempty"`
	Kind             string                 `json:"kind"`
	ID               string                 `json:"id"`
	Projection       string                 `json:"projection"`
	Name             string                 `json:"name"`
	Invocation       string                 `json:"invocation"`
	Mode             string                 `json:"mode"`
	Degradation      string                 `json:"degradation,omitempty"`
	Sharing          string                 `json:"sharing"`
}

type StalePlanError struct{ Precondition string }

func (e StalePlanError) Error() string { return fmt.Sprintf("%s: %s", ErrStalePlan, e.Precondition) }

func (e StalePlanError) Unwrap() error { return ErrStalePlan }

func (StalePlanError) FailureCode() failurecode.Code { return failurecode.PlanStale }

var ErrStalePlan = errors.New("reconciliation plan is stale")

func CloneActivationState(state ActivationState) ActivationState {
	state.Intent.Aliases = CloneAliases(state.Intent.Aliases)
	state.Intent.Selection = pack.CloneSelection(state.Intent.Selection)
	state.Intent.Resources = append([]pack.ResourceIdentity(nil), state.Intent.Resources...)
	state.Intent.ReadinessObligations = append([]pack.ReadinessObligation(nil), state.Intent.ReadinessObligations...)
	state.Intent.ExternalRequirements = append([]string{}, state.Intent.ExternalRequirements...)
	state.Ownership = append([]ProjectionOwnership(nil), state.Ownership...)
	state.Intents = append([]ActivationIntent(nil), state.Intents...)
	for i := range state.Intents {
		state.Intents[i].Aliases = CloneAliases(state.Intents[i].Aliases)
		state.Intents[i].Selection = pack.CloneSelection(state.Intents[i].Selection)
		state.Intents[i].Resources = append([]pack.ResourceIdentity(nil), state.Intents[i].Resources...)
		state.Intents[i].ReadinessObligations = append([]pack.ReadinessObligation(nil), state.Intents[i].ReadinessObligations...)
		state.Intents[i].ExternalRequirements = append([]string{}, state.Intents[i].ExternalRequirements...)
	}
	return state
}

func CloneAliases(aliases []SurfaceAlias) []SurfaceAlias {
	if aliases == nil {
		return nil
	}
	return append([]SurfaceAlias{}, aliases...)
}

func CloneOwnership(values []ProjectionOwnership) []ProjectionOwnership {
	result := append([]ProjectionOwnership(nil), values...)
	sort.Slice(result, func(i, j int) bool { return result[i].ID < result[j].ID })
	return result
}

func ActiveIntents(state ActivationState) []ActivationIntent {
	values := append([]ActivationIntent(nil), state.Intents...)
	if len(values) == 0 && state.Intent.PackID != "" {
		values = append(values, state.Intent)
	}
	result := values[:0]
	for _, intent := range values {
		if intent.Active {
			result = append(result, intent)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Surface != result[j].Surface {
			return result[i].Surface < result[j].Surface
		}
		return result[i].PackID < result[j].PackID
	})
	return result
}
