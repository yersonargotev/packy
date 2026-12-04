package lifecycle

import (
	"context"

	"github.com/yersonargotev/packy/internal/readiness"
)

// SkillDiscoveryObserver supplies native filesystem discovery facts without
// granting ownership or choosing lifecycle policy.
type SkillDiscoveryObserver func(context.Context, SurfaceTransition, SurfaceInspection) ([]readiness.SkillDiscoveryFact, error)

type discoverySurfaceAdapter struct {
	SurfaceAdapter
	observe SkillDiscoveryObserver
}

func WithSkillDiscoveryObserver(adapter SurfaceAdapter, observe SkillDiscoveryObserver) SurfaceAdapter {
	return discoverySurfaceAdapter{SurfaceAdapter: adapter, observe: observe}
}

func (a discoverySurfaceAdapter) InspectSurface(ctx context.Context, transition SurfaceTransition) (SurfaceInspection, error) {
	observation, err := inspectSurface(ctx, a.SurfaceAdapter, transition)
	if err != nil {
		return observation, err
	}
	observation.SkillDiscovery, err = a.observe(ctx, transition, observation)
	return observation, err
}
