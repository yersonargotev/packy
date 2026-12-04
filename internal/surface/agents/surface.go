package agents

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/localprojection"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/platform/filelock"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
	"github.com/yersonargotev/packy/internal/skilltemplate"
)

type SurfaceAdapter struct {
	catalogRoot string
	skillsDir   string
	rolesDir    string
	stateRoot   string
}

func NewSurfaceAdapter(catalogRoot, skillsDir, rolesDir, stateRoot string) *SurfaceAdapter {
	return &SurfaceAdapter{catalogRoot: catalogRoot, skillsDir: skillsDir, rolesDir: rolesDir, stateRoot: stateRoot}
}

func (a *SurfaceAdapter) InspectSurface(ctx context.Context, transition lifecycle.SurfaceTransition) (lifecycle.SurfaceInspection, error) {
	if transition.ProjectInstallation != nil {
		if transition.ProjectRoot == "" || len(transition.ProjectInstallation.Manifest.Packs) != 1 {
			return lifecycle.SurfaceInspection{}, fmt.Errorf("locked Agents project inspection requires one manifest pack and the project root")
		}
		return a.inspectLockedProject(transition.ProjectRoot, transition.ProjectInstallation.Manifest.Packs[0], transition.ProjectInstallation.Lock, transition.ProjectGoal, transition.ProjectInspectionScope)
	}
	if transition.ProjectRoot != "" {
		return a.inspectProject(ctx, transition.Desired, transition.ProjectRoot)
	}
	originalDesired := transition.Desired
	var unavailable []lifecycle.UnrepresentableResource
	if transition.ObservationOnly {
		transition.Desired.Resources = nil
	}
	for _, resource := range originalDesired.Resources {
		if resource.Kind == "agent" {
			if transition.Client != "codex" || a.rolesDir == "" {
				reason := fmt.Sprintf("agent %s requires explicit client codex at global scope", resource.ID)
				if !transition.ObservationOnly {
					return lifecycle.SurfaceInspection{}, fmt.Errorf("%s", reason)
				}
				unavailable = append(unavailable, lifecycle.UnrepresentableResource{Resource: pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID}, Reason: reason})
				continue
			}
			if err := validateCodexRole(resource); err != nil {
				return lifecycle.SurfaceInspection{}, err
			}
		}
		if transition.ObservationOnly {
			transition.Desired.Resources = append(transition.Desired.Resources, resource)
		}
	}
	var (
		observation lifecycle.SurfaceInspection
		err         error
	)
	if transition.ReceiptOwnership != nil {
		return a.inspectReceipt(transition.ReceiptOwnership)
	}
	if len(transition.ResidualOwnership) > 0 {
		observation, err = a.inspectOwnershipResidual(ctx, transition.Desired, transition.ResidualOwnership, transition.ResolvedExecutables)
	} else if transition.Prior.ID != "" {
		observation, err = a.inspectPriorTransition(ctx, transition.Prior, transition.Desired, transition.ResolvedExecutables)
	} else {
		observation, err = a.inspectDesired(ctx, transition.Desired, transition.ResolvedExecutables)
	}
	if err != nil {
		return lifecycle.SurfaceInspection{}, err
	}
	observation.Unrepresentable = append(observation.Unrepresentable, unavailable...)
	bindAdapterProvenance(&observation)
	applyRecordedOccupancyOwnership(&observation, transition.CurrentOwnership)
	readinessPack := originalDesired
	if readinessPack.ID == "" {
		readinessPack = transition.Prior
	}
	observation.Readiness, err = a.inspectReadiness(ctx, readinessPack, observation, transition.ResolvedExecutables)
	if err != nil {
		return lifecycle.SurfaceInspection{}, err
	}
	observation.RuntimeModeEvidence, err = pack.UnverifiedRuntimeModeEvidence(
		readinessPack, transition.ObservedAt, observation.Revision,
	)
	return observation, err
}

func bindAdapterProvenance(observation *lifecycle.SurfaceInspection) {
	for i := range observation.Projections {
		projection := &observation.Projections[i]
		provenance := projection.AdapterProvenance
		if provenance == "" {
			provenance = projection.Action.AdapterProvenance
		}
		if provenance == "" {
			provenance = "agents-projection/v1/" + string(projection.Action.Kind)
		}
		projection.AdapterProvenance = provenance
		if projection.Action.Kind == lifecycle.ActionSkillTree && projection.Action.Target != "" {
			projection.ProjectionKey = "path:" + filepath.Clean(projection.Action.Target)
			projection.Shared = true
			projection.Action.ProjectionKey = projection.ProjectionKey
			projection.Action.Shared = true
		}
	}
}

// inspectReadiness is filesystem-only. Shared discovery paths do not identify
// a runtime client or establish its authorization and execution capabilities.
func (a *SurfaceAdapter) inspectReadiness(_ context.Context, pack pack.Pack, observation lifecycle.SurfaceInspection, _ []readiness.ExecutableResolution) (readiness.ReadinessObservation, error) {
	return readiness.ReadinessObservation{OptionalAuthorities: lifecycle.UnknownOptionalAuthorities(pack), PendingHumanActions: observation.PendingHumanActions, Evidence: []string{"Agents filesystem projections inspected; client authorization and runtime loading are not observed"}}, nil
}

func (a *SurfaceAdapter) inspectDesired(_ context.Context, p pack.Pack, resolutions []readiness.ExecutableResolution) (lifecycle.SurfaceInspection, error) {
	var projections []lifecycle.ObservedProjection
	var unrepresentable []lifecycle.UnrepresentableResource
	var revisionParts []string
	templateNames := pack.SkillTemplateNames(p, pack.SurfaceAgents)
	for _, resource := range p.Resources {
		switch resource.Kind {
		case "skill":
			source := filepath.Join(resource.CatalogRootOr(a.catalogRoot), filepath.Clean(resource.Source))
			name, ok := agentsBindingName(resource, "skill")
			if !ok {
				continue
			}
			target := filepath.Join(a.skillsDir, name)
			id := "skill:" + name
			if resource.RendersSkillTree(pack.SurfaceAgents) {
				files, desired, err := localprojection.RenderSkillTemplate(source, resource.ID, templateNames, 0o700)
				if err != nil {
					return lifecycle.SurfaceInspection{}, fmt.Errorf("render skill template %q: %w", resource.ID, err)
				}
				observed, exists, err := localprojection.ObserveSkillTarget(target)
				if err != nil {
					return lifecycle.SurfaceInspection{}, err
				}
				provenance := skilltemplate.RendererVersion + "/agents/global"
				action := lifecycle.ProjectionAction{ID: id, Kind: lifecycle.ActionSkillTree, Target: target, TreeFiles: files, FileMode: 0o700, Version: desired, Precondition: observed, AdapterProvenance: provenance, Description: fmt.Sprintf("render skill template %s at %s", resource.ID, target)}
				projections = append(projections, lifecycle.ObservedProjection{ID: id, Exists: exists, ObservedFingerprint: observed, DesiredFingerprint: desired, AdapterProvenance: provenance, Action: action})
				revisionParts = append(revisionParts, id+"="+observed)
				continue
			}
			desired, err := localprojection.FingerprintCopiedTree(source, 0o700)
			if err != nil {
				return lifecycle.SurfaceInspection{}, fmt.Errorf("fingerprint skill %q: %w", resource.ID, err)
			}
			observed, exists, err := localprojection.ObserveSkillTarget(target)
			if err != nil {
				return lifecycle.SurfaceInspection{}, err
			}
			projections = append(projections, lifecycle.ObservedProjection{ID: id, Exists: exists, ObservedFingerprint: observed, DesiredFingerprint: desired, Action: lifecycle.ProjectionAction{ID: id, Kind: lifecycle.ActionSkillTree, Source: source, Target: target, FileMode: 0o700, Version: desired, Precondition: observed, Description: fmt.Sprintf("copy complete skill %s at %s", resource.ID, target)}})
			revisionParts = append(revisionParts, id+"="+observed)
		case "instruction":
			unrepresentable = append(unrepresentable, lifecycle.UnrepresentableResource{Resource: pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID}, Reason: "Agents instructions are supported only at project scope"})
		case "mcp_server", "command", "hook":
			return lifecycle.SurfaceInspection{}, fmt.Errorf("Agents does not support %s projections", resource.Kind)
		case "agent":
			name, ok := agentsBindingName(resource, "agent")
			if !ok {
				continue
			}
			source := filepath.Join(resource.CatalogRootOr(a.catalogRoot), filepath.Clean(resource.Source))
			prompt, err := os.ReadFile(source)
			if err != nil {
				return lifecycle.SurfaceInspection{}, fmt.Errorf("read agent %q: %w", resource.ID, err)
			}
			content := renderCodexRole(resource, name, prompt)
			target := filepath.Join(a.rolesDir, name+".toml")
			projection, revision, err := fileProjection("agent:"+name, lifecycle.ActionCodexAgentFile, target, content, fmt.Sprintf("write Codex agent %s at global scope in %s", name, target))
			if err != nil {
				return lifecycle.SurfaceInspection{}, err
			}
			projections = append(projections, projection)
			revisionParts = append(revisionParts, revision)

		}
	}
	for i := range projections {
		projections[i].Goal = lifecycle.ProjectionPresent
	}
	for i, projection := range projections {
		for _, prior := range projections[:i] {
			if !exclusivePathKind(projection.Action.Kind) && !exclusivePathKind(prior.Action.Kind) {
				continue
			}
			if projection.Action.Target != "" && prior.Action.Target != "" && pathsOverlap(prior.Action.Target, projection.Action.Target) && prior.ID != projection.ID {
				return lifecycle.SurfaceInspection{}, fmt.Errorf("Agents projections %s and %s have overlapping targets %s and %s", prior.ID, projection.ID, prior.Action.Target, projection.Action.Target)
			}
		}
	}
	sort.Strings(revisionParts)
	sort.Slice(projections, func(i, j int) bool { return projections[i].ID < projections[j].ID })
	occupied, err := a.inspectOccupiedNames()
	if err != nil {
		return lifecycle.SurfaceInspection{}, err
	}
	for _, name := range occupied {
		revisionParts = append(revisionParts, "occupied:"+name.Namespace+":"+name.Name+"="+name.OwnerType+":"+name.OwnerID+":"+name.Fingerprint)
	}
	sort.Strings(revisionParts)
	return lifecycle.SurfaceInspection{Revision: localprojection.FingerprintBytes([]byte(strings.Join(revisionParts, "\n"))), Projections: projections, OccupiedNames: occupied, Unrepresentable: unrepresentable}, nil
}

func (a *SurfaceAdapter) inspectOccupiedNames() ([]lifecycle.OccupiedName, error) {
	var result []lifecycle.OccupiedName
	for _, namespace := range []struct{ name, dir, suffix string }{{"skill", a.skillsDir, ""}, {"agent", a.rolesDir, ".toml"}} {
		if namespace.dir == "" {
			continue
		}
		entries, err := os.ReadDir(namespace.dir)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("inspect Agents %s namespace: %w", namespace.name, err)
		}
		for _, entry := range entries {
			if strings.HasPrefix(entry.Name(), ".") || (namespace.suffix != "" && filepath.Ext(entry.Name()) != namespace.suffix) {
				continue
			}
			path := filepath.Join(namespace.dir, entry.Name())
			fingerprint, exists, err := localprojection.FingerprintPath(path)
			if namespace.name == "skill" {
				fingerprint, exists, err = localprojection.ObserveSkillTarget(path)
			}
			if err != nil {
				return nil, err
			}
			if !exists {
				continue
			}
			name := strings.TrimSuffix(entry.Name(), namespace.suffix)
			occupied := lifecycle.OccupiedName{Namespace: namespace.name, Name: name, OwnerType: "unmanaged", Fingerprint: fingerprint}
			result = append(result, occupied)
		}
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Namespace != result[j].Namespace {
			return result[i].Namespace < result[j].Namespace
		}
		return result[i].Name < result[j].Name
	})
	return result, nil
}

func applyRecordedOccupancyOwnership(observation *lifecycle.SurfaceInspection, ownership []receipt.ProjectionOwnership) {
	byID := make(map[string]receipt.ProjectionOwnership, len(ownership))
	for _, owner := range ownership {
		byID[owner.ID] = owner
	}
	for i := range observation.OccupiedNames {
		occupied := &observation.OccupiedNames[i]
		for _, projection := range observation.Projections {
			if !projection.Exists || projection.ObservedFingerprint != occupied.Fingerprint {
				continue
			}
			namespace, name, ok := strings.Cut(projection.ID, ":")
			if !ok || namespace != occupied.Namespace || name != occupied.Name {
				continue
			}
			owner, recorded := byID[projection.ID]
			if recorded && owner.Fingerprint == occupied.Fingerprint {
				occupied.OwnerType, occupied.OwnerID = "packy", owner.PackID
			}
		}
	}
}

func (a *SurfaceAdapter) inspectPriorTransition(ctx context.Context, active, desired pack.Pack, resolutions []readiness.ExecutableResolution) (lifecycle.SurfaceInspection, error) {
	current, err := a.inspectDesired(ctx, active, resolutions)
	if err != nil {
		return lifecycle.SurfaceInspection{}, err
	}
	result, err := a.inspectDesired(ctx, desired, resolutions)
	if err != nil {
		return lifecycle.SurfaceInspection{}, err
	}
	retained := map[string]bool{}
	for _, projection := range result.Projections {
		retained[projection.ID] = true
	}
	for _, projection := range current.Projections {
		if !retained[projection.ID] {
			result.Projections = append(result.Projections, lifecycle.RemovalCandidate(projection, lifecycle.ProjectionDeleteTarget, "", "remove Agents projection "+projection.ID))
		}
	}
	sort.Slice(result.Projections, func(i, j int) bool { return result.Projections[i].ID < result.Projections[j].ID })
	result.Revision = localprojection.FingerprintBytes([]byte(current.Revision + "\n" + result.Revision))
	return result, nil
}

func (a *SurfaceAdapter) inspectOwnershipResidual(ctx context.Context, desired pack.Pack, ownership []receipt.ProjectionOwnership, resolutions []readiness.ExecutableResolution) (lifecycle.SurfaceInspection, error) {
	result, err := a.inspectDesired(ctx, desired, resolutions)
	if err != nil {
		return lifecycle.SurfaceInspection{}, err
	}
	retained := map[string]bool{}
	for _, projection := range result.Projections {
		retained[projection.ID] = true
	}
	for _, owner := range ownership {
		if retained[owner.ID] {
			continue
		}
		projection, err := a.inspectOwnedProjection(owner.ID)
		if err != nil {
			return lifecycle.SurfaceInspection{}, err
		}
		result.Projections = append(result.Projections, projection)
	}
	sort.Slice(result.Projections, func(i, j int) bool { return result.Projections[i].ID < result.Projections[j].ID })
	return result, nil
}

func (a *SurfaceAdapter) inspectOwnedProjection(id string) (lifecycle.ObservedProjection, error) {
	root, target, skill, err := a.receiptTarget(id)
	if err != nil {
		return lifecycle.ObservedProjection{}, err
	}
	if err := localprojection.ValidateReceiptTarget(root, target, skill); err != nil {
		return lifecycle.ObservedProjection{}, err
	}
	kind := lifecycle.ActionCodexAgentFile
	observed, exists, err := localprojection.FingerprintPath(target)
	if skill {
		kind = lifecycle.ActionSkillTree
		observed, exists, err = localprojection.ObserveSkillTarget(target)
	}
	projection := lifecycle.ObservedProjection{ID: id, Exists: exists, ObservedFingerprint: observed, Action: lifecycle.ProjectionAction{ID: id, Kind: kind, Target: target}}
	return lifecycle.RemovalCandidate(projection, lifecycle.ProjectionDeleteTarget, "", "remove Agents projection "+id), err
}

func (a *SurfaceAdapter) ApplyProjections(ctx context.Context, actions []lifecycle.ProjectionAction) *lifecycle.ProjectionActionError {
	if len(actions) == 0 {
		return nil
	}
	unlock, err := a.lock(ctx)
	if err != nil {
		return &lifecycle.ProjectionActionError{ID: actions[0].ID, Err: err}
	}
	defer unlock()
	executor := localprojection.Executor{
		Host:         "Agents",
		SymlinkKinds: map[lifecycle.ProjectionActionKind]bool{lifecycle.ActionRestoreLink: true},
		TreeKinds:    map[lifecycle.ProjectionActionKind]bool{lifecycle.ActionSkillTree: true, lifecycle.ActionAgentsProjectSkillTree: true, lifecycle.ActionRestoreTree: true},
		FileKinds: map[lifecycle.ProjectionActionKind]bool{
			lifecycle.ActionRestoreFile:     true,
			lifecycle.ActionInstructionFile: true,
			lifecycle.ActionCodexAgentFile:  true,
		},
	}
	err = executor.Apply(actions)
	if err == nil {
		lifecycle.RemoveEmptyParents(filepath.Dir(a.skillsDir), actions)
		if a.rolesDir != "" {
			lifecycle.RemoveEmptyParents(filepath.Dir(a.rolesDir), actions)
		}
		return nil
	}
	if actionErr, ok := err.(lifecycle.ProjectionActionError); ok {
		return &actionErr
	}
	return &lifecycle.ProjectionActionError{ID: actions[0].ID, Err: err}
}

func (a *SurfaceAdapter) lock(ctx context.Context) (func(), error) {
	if a.stateRoot == "" {
		return func() {}, nil
	}
	unlock, err := filelock.Hold(ctx, filepath.Join(a.stateRoot, "agents-host-effect"))
	if err != nil {
		return nil, fmt.Errorf("acquire Agents host-effect lock: %w", err)
	}
	return unlock, nil
}

func agentsBindingName(resource pack.Resource, projection string) (string, bool) {
	for _, binding := range resource.Bindings {
		if binding.Surface == pack.SurfaceAgents && binding.Projection == projection {
			return binding.Name, true
		}
	}
	return "", false
}

func fileProjection(id string, kind lifecycle.ProjectionActionKind, target, content, description string) (lifecycle.ObservedProjection, string, error) {
	observed, exists, err := localprojection.FingerprintPath(target)
	if err != nil {
		return lifecycle.ObservedProjection{}, "", err
	}
	desired := localprojection.FingerprintBytes([]byte(content))
	return lifecycle.ObservedProjection{ID: id, Exists: exists, ObservedFingerprint: observed, DesiredFingerprint: desired, Action: lifecycle.ProjectionAction{ID: id, Kind: kind, Target: target, Content: content, Description: description}}, id + "=" + observed, nil
}

func pathsOverlap(left, right string) bool {
	for _, pair := range [][2]string{{left, right}, {right, left}} {
		rel, err := filepath.Rel(pair[0], pair[1])
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

func exclusivePathKind(kind lifecycle.ProjectionActionKind) bool {
	return kind == lifecycle.ActionSkillTree || kind == lifecycle.ActionCodexAgentFile
}

func extractBlock(content, startMarker, endMarker string) (string, bool) {
	start := strings.Index(content, startMarker)
	if start < 0 {
		return "", false
	}
	relEnd := strings.Index(content[start:], endMarker)
	if relEnd < 0 {
		return "", false
	}
	end := start + relEnd + len(endMarker)
	return content[start:end], true
}
func mergeBlock(content, block, startMarker, endMarker string) string {
	if existing, ok := extractBlock(content, startMarker, endMarker); ok {
		return strings.Replace(content, existing, block, 1)
	}
	trimmed := strings.TrimRight(content, "\n")
	if trimmed == "" {
		return block + "\n"
	}
	return trimmed + "\n\n" + block + "\n"
}
