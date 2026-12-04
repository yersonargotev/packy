package lifecycle

import (
	"context"
	"errors"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

type surfaceInspectionCall struct {
	prior       pack.Pack
	desired     pack.Pack
	ownership   []receipt.ProjectionOwnership
	resolutions []readiness.ExecutableResolution
}

type fakeSurfaceAdapter struct {
	observations         []SurfaceInspection
	readiness            []readiness.ReadinessObservation
	calls                []surfaceInspectionCall
	applied              [][]ProjectionAction
	inspectCalls         int
	actions              []ProjectionAction
	applyErr             error
	applyContextErr      error
	applyContextDeadline bool
	inspect              func(SurfaceTransition) SurfaceInspection
}

func (f *fakeSurfaceAdapter) InspectSurface(_ context.Context, transition SurfaceTransition) (SurfaceInspection, error) {
	f.inspectCalls++
	f.calls = append(f.calls, surfaceInspectionCall{prior: transition.Prior, desired: transition.Desired, ownership: receipt.CloneOwnership(transition.ResidualOwnership), resolutions: cloneResolutions(transition.ResolvedExecutables)})
	var result SurfaceInspection
	if f.inspect != nil {
		result = f.inspect(transition)
	} else if len(f.observations) != 0 {
		index := f.inspectCalls - 1
		if index >= len(f.observations) {
			index = len(f.observations) - 1
		}
		result = f.observations[index]
	}
	if index := f.inspectCalls - 1; len(f.readiness) != 0 {
		if index >= len(f.readiness) {
			index = len(f.readiness) - 1
		}
		result.Readiness = f.readiness[index]
	}
	for i := range result.Projections {
		projection := &result.Projections[i]
		if projection.Action.ID == "" {
			projection.Action.ID = projection.ID
		}
		if projection.Action.Mode == ProjectionDeleteTarget || projection.Action.Mode == ProjectionRemoveContent || ((transition.Prior.ID != "" || transition.ResidualOwnership != nil) && (projection.DesiredFingerprint == "" || projection.DesiredFingerprint == "missing")) {
			projection.Goal = ProjectionAbsent
			projection.DesiredFingerprint = ""
			if projection.Action.Mode == "" {
				projection.Action.Mode = ProjectionDeleteTarget
			}
		} else if projection.Goal == "" {
			projection.Goal = ProjectionPresent
		}
	}
	return result, nil
}

func (f *fakeSurfaceAdapter) ApplyProjections(ctx context.Context, actions []ProjectionAction) *ProjectionActionError {
	f.applyContextErr = ctx.Err()
	_, f.applyContextDeadline = ctx.Deadline()
	f.actions = append(f.actions, actions...)
	f.applied = append(f.applied, append([]ProjectionAction(nil), actions...))
	if f.applyErr == nil {
		return nil
	}
	var actionErr ProjectionActionError
	if errors.As(f.applyErr, &actionErr) {
		return &actionErr
	}
	return &ProjectionActionError{ID: actions[0].ID, Err: f.applyErr}
}

type fakeActivationStore struct {
	state receipt.ActivationState
	saves []receipt.ActivationState
}

func (f *fakeActivationStore) LoadSnapshot(context.Context, pack.Surface) (receipt.ActivationState, error) {
	return receipt.CloneActivationState(f.state), nil
}

func (f *fakeActivationStore) SaveSnapshot(_ context.Context, _ pack.Surface, expectedRevision int, state receipt.ActivationState) (int, error) {
	if f.state.DocumentRevision != expectedRevision {
		return f.state.DocumentRevision, receipt.ErrStalePlan
	}
	state.DocumentRevision = expectedRevision + 1
	f.state = receipt.CloneActivationState(state)
	f.saves = append(f.saves, receipt.CloneActivationState(state))
	return state.DocumentRevision, nil
}

func testCapabilityBindings(name string) []pack.Binding {
	return []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "skill", Name: name, Mode: "native", Sharing: "exclusive"}}
}

func updateFixture(packs []pack.Pack, state receipt.ActivationState, observations ...SurfaceInspection) (Deps, *fakeSurfaceAdapter, *fakeActivationStore) {
	adapter := &fakeSurfaceAdapter{observations: observations}
	store := &fakeActivationStore{state: state}
	deps := Deps{Catalog: pack.Catalog{Packs: packs}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}
	return deps, adapter, store
}

func deactivationFixture(packs []pack.Pack, state receipt.ActivationState, observations ...SurfaceInspection) (Deps, *fakeSurfaceAdapter, *fakeActivationStore) {
	adapter := &fakeSurfaceAdapter{observations: observations}
	store := &fakeActivationStore{state: state}
	deps := Deps{Catalog: pack.Catalog{Packs: packs}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}
	return deps, adapter, store
}
