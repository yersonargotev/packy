package claude

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/localprojection"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
	"github.com/yersonargotev/packy/internal/skilltemplate"
)

func (a *SurfaceAdapter) inspectProject(_ context.Context, p pack.Pack, projectRoot string) (lifecycle.SurfaceInspection, error) {
	var projections []lifecycle.ObservedProjection
	var unrepresentable []lifecycle.UnrepresentableResource
	instructionPath := filepath.Join(projectRoot, "CLAUDE.md")
	instructionOriginal, err := readOptional(instructionPath)
	if err != nil {
		return lifecycle.SurfaceInspection{}, err
	}
	instructionDocument := append([]byte(nil), instructionOriginal...)
	for _, resource := range p.Resources {
		identity := pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID}
		if resource.Kind == "notice" {
			continue
		}
		binding, bound := claudeBinding(resource)
		projection, represented, projectErr := a.claudeProjectProjection(p, resource, binding, bound, projectRoot, instructionPath, &instructionDocument)
		if projectErr != nil {
			return lifecycle.SurfaceInspection{}, projectErr
		}
		if !represented {
			if resource.Kind != "asset" {
				unrepresentable = append(unrepresentable, lifecycle.UnrepresentableResource{Resource: identity, Reason: fmt.Sprintf("%s has no Claude project-native representation in this installation preview", identity)})
			}
			continue
		}
		projections = append(projections, projection)
	}
	for i := range projections {
		switch projections[i].Action.Kind {
		case lifecycle.ActionClaudeProjectInstruction:
			projections[i].Action.Content = string(instructionDocument)
		}
	}
	sort.Slice(projections, func(i, j int) bool { return projections[i].ID < projections[j].ID })
	evidence, err := pack.UnverifiedRuntimeModeEvidence(p, time.Unix(0, 0).UTC(), "project-install-preview")
	if err != nil {
		return lifecycle.SurfaceInspection{}, err
	}
	return lifecycle.SurfaceInspection{
		Revision:    localprojection.FingerprintBytes([]byte(projectRoot + "\x00" + string(instructionOriginal))),
		Projections: projections, Unrepresentable: unrepresentable,
		Readiness: readiness.ReadinessObservation{OptionalAuthorities: lifecycle.UnknownOptionalAuthorities(p)}, RuntimeModeEvidence: evidence,
	}, nil
}

func (a *SurfaceAdapter) claudeProjectProjection(p pack.Pack, resource pack.Resource, binding pack.Binding, bound bool, projectRoot, instructionPath string, instructionDocument *[]byte) (lifecycle.ObservedProjection, bool, error) {
	identity := pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID}
	regular := func(kind lifecycle.ProjectionActionKind, target, content string) (lifecycle.ObservedProjection, bool, error) {
		observed, exists, err := localprojection.FingerprintPath(target)
		if err != nil {
			return lifecycle.ObservedProjection{}, false, err
		}
		desired := localprojection.FingerprintBytes([]byte(content))
		return lifecycle.ObservedProjection{ID: identity.String(), Goal: lifecycle.ProjectionPresent, Exists: exists, ObservedFingerprint: observed, DesiredFingerprint: desired, AdapterProvenance: "claude-project/v1/copied-file", Action: lifecycle.ProjectionAction{ID: identity.String(), Surface: pack.SurfaceClaude, Kind: kind, Target: target, Content: content, FileMode: 0o644, Precondition: observed, PreviewOnly: true}}, true, nil
	}
	switch resource.Kind {
	case "skill":
		if !bound || binding.Projection != "skill" || resource.Source == "" {
			return lifecycle.ObservedProjection{}, false, nil
		}
		if err := pack.ValidateClaudeSkillAssetClosure(p, resource, a.catalogRoot); err != nil {
			return lifecycle.ObservedProjection{}, false, err
		}
		if _, composite := resource.SurfaceCapability(pack.SurfaceClaude, pack.SurfaceCapabilityClaudeCompositeSkill); composite {
			return a.claudeProjectCompositeProjection(p, resource, binding, projectRoot)
		}
		source := filepath.Join(resource.CatalogRootOr(a.catalogRoot), resource.Source)
		if resource.RendersSkillTree(pack.SurfaceClaude) {
			files, desired, err := localprojection.RenderSkillTemplate(source, resource.ID, pack.SkillTemplateNames(p, pack.SurfaceClaude), 0o755)
			if err != nil {
				return lifecycle.ObservedProjection{}, false, fmt.Errorf("render %s source: %w", identity, err)
			}
			target := filepath.Join(projectRoot, ".claude", "skills", binding.Name)
			observed, exists, err := claudeProjectTreeFingerprint(target)
			if err != nil {
				return lifecycle.ObservedProjection{}, false, err
			}
			provenance := skilltemplate.RendererVersion + "/claude/project"
			action := lifecycle.ProjectionAction{ID: identity.String(), Surface: pack.SurfaceClaude, Kind: lifecycle.ActionClaudeProjectSkillTree, FileMode: 0o755, Target: target, Version: desired, Precondition: observed, AdapterProvenance: provenance, PreviewOnly: true, TreeFiles: files}
			return lifecycle.ObservedProjection{ID: identity.String(), Goal: lifecycle.ProjectionPresent, Exists: exists, ObservedFingerprint: observed, DesiredFingerprint: desired, AdapterProvenance: provenance, Action: action}, true, nil
		}
		desired, err := localprojection.FingerprintCopiedTree(source, 0o755)
		if err != nil {
			return lifecycle.ObservedProjection{}, false, fmt.Errorf("fingerprint %s source: %w", identity, err)
		}
		target := filepath.Join(projectRoot, ".claude", "skills", binding.Name)
		observed, exists, err := claudeProjectTreeFingerprint(target)
		if err != nil {
			return lifecycle.ObservedProjection{}, false, err
		}
		return lifecycle.ObservedProjection{ID: identity.String(), Goal: lifecycle.ProjectionPresent, Exists: exists, ObservedFingerprint: observed, DesiredFingerprint: desired, AdapterProvenance: "claude-project/v1/copied-skill-tree", Action: lifecycle.ProjectionAction{ID: identity.String(), Surface: pack.SurfaceClaude, Kind: lifecycle.ActionClaudeProjectSkillTree, FileMode: 0o755, Source: source, Target: target, Version: desired, Precondition: observed, PreviewOnly: true}}, true, nil
	case "agent":
		if !bound || binding.Projection != "agent" || resource.Source == "" {
			return lifecycle.ObservedProjection{}, false, nil
		}
		content, err := os.ReadFile(filepath.Join(resource.CatalogRootOr(a.catalogRoot), resource.Source))
		if err != nil {
			return lifecycle.ObservedProjection{}, false, err
		}
		if _, hasAgentDocument := resource.SurfaceCapability(pack.SurfaceClaude, pack.SurfaceCapabilityClaudeAgentDocument); hasAgentDocument {
			content, err = renderClaudeAgentDocument(p, resource, binding, content)
		} else if len(resource.Tools) > 0 || len(resource.Permissions) > 0 {
			err = fmt.Errorf("Claude agent %s is missing explicit authority translations", resource.ID)
		}
		if err != nil {
			return lifecycle.ObservedProjection{}, false, err
		}
		content, err = a.embedConsumerAssets(p, resource, content)
		if err != nil {
			return lifecycle.ObservedProjection{}, false, err
		}
		return regular(lifecycle.ActionClaudeProjectFile, filepath.Join(projectRoot, ".claude", "agents", binding.Name+".md"), string(content))
	case "asset":
		if resource.Source == "" {
			return lifecycle.ObservedProjection{}, false, nil
		}
		content, err := os.ReadFile(filepath.Join(resource.CatalogRootOr(a.catalogRoot), resource.Source))
		if err != nil {
			return lifecycle.ObservedProjection{}, false, err
		}
		return regular(lifecycle.ActionClaudeProjectFile, filepath.Join(projectRoot, ".claude", "assets", resource.ID, "RESOURCE"), string(content))
	case "instruction":
		if !bound || binding.Projection != "instruction" || resource.Source == "" {
			return lifecycle.ObservedProjection{}, false, nil
		}
		content, err := os.ReadFile(filepath.Join(resource.CatalogRootOr(a.catalogRoot), resource.Source))
		if err != nil {
			return lifecycle.ObservedProjection{}, false, err
		}
		contributor := instructionContributorID(p.ID, resource.ID)
		merged, err := UpsertInstructionContribution(string(*instructionDocument), InstructionContribution{ContributorID: contributor, Content: string(content)})
		if err != nil {
			return lifecycle.ObservedProjection{}, false, err
		}
		*instructionDocument = []byte(merged)
		observed, exists := observeInstructionContribution(instructionPath, contributor)
		desired := Fingerprint([]byte(strings.TrimSpace(string(content))))
		return lifecycle.ObservedProjection{ID: identity.String(), Goal: lifecycle.ProjectionPresent, Exists: exists, ObservedFingerprint: observed, DesiredFingerprint: desired, AdapterProvenance: "claude-project/v1/composable-instruction", Action: lifecycle.ProjectionAction{ID: identity.String(), Surface: pack.SurfaceClaude, Kind: lifecycle.ActionClaudeProjectInstruction, Target: instructionPath, FileMode: 0o644, Precondition: projectFileFingerprint(instructionPath), PreviewOnly: true}}, true, nil
	default:
		return lifecycle.ObservedProjection{}, false, nil
	}
}

func (a *SurfaceAdapter) claudeProjectCompositeProjection(p pack.Pack, resource pack.Resource, binding pack.Binding, projectRoot string) (lifecycle.ObservedProjection, bool, error) {
	identity := pack.ResourceIdentity{Kind: resource.Kind, ID: resource.ID}
	composite, err := claudeCompositeSkill(p, resource, binding, a.catalogRoot)
	if err != nil {
		return lifecycle.ObservedProjection{}, false, err
	}
	target := filepath.Join(projectRoot, ".claude", "skills", binding.Name)
	observed, exists, err := claudeProjectTreeFingerprint(target)
	if err != nil {
		return lifecycle.ObservedProjection{}, false, err
	}
	files := make([]lifecycle.ProjectionTreeFile, len(composite.Files))
	for i, file := range composite.Files {
		files[i] = lifecycle.ProjectionTreeFile{Path: file.Path, Content: append([]byte(nil), file.Content...), Mode: file.Mode}
	}
	fingerprint, err := fingerprintCompositeFiles(composite.Files, 0o755)
	if err != nil {
		return lifecycle.ObservedProjection{}, false, err
	}
	action := lifecycle.ProjectionAction{ID: identity.String(), Surface: pack.SurfaceClaude, Kind: lifecycle.ActionClaudeProjectSkillTree, FileMode: 0o755, Target: target, Version: fingerprint, Precondition: observed, PreviewOnly: true, TreeFiles: files}
	return lifecycle.ObservedProjection{ID: identity.String(), Goal: lifecycle.ProjectionPresent, Exists: exists, ObservedFingerprint: observed, DesiredFingerprint: fingerprint, AdapterProvenance: "claude-project/v1/composite-skill", Action: action}, true, nil
}

func (a *SurfaceAdapter) inspectLockedProject(ctx context.Context, projectRoot string, p lifecycle.ProjectManifestPack, lock lifecycle.ProjectLockProposal, goal lifecycle.ProjectionGoal, inspectionScope lifecycle.ProjectInspectionScope) (lifecycle.SurfaceInspection, error) {
	if goal == "" {
		goal = lifecycle.ProjectionPresent
	}
	bindings := make(map[pack.ResourceIdentity]receipt.LifecycleBinding, len(lock.Bindings))
	for _, binding := range lock.Bindings {
		if binding.Surface != "" && binding.Surface != pack.SurfaceClaude {
			continue
		}
		bindings[pack.ResourceIdentity{Kind: binding.Kind, ID: binding.ID}] = binding
	}
	var projections []lifecycle.ObservedProjection
	var revision []string
	instructionTarget := filepath.Join(projectRoot, "CLAUDE.md")
	instructionOriginal, err := readOptional(instructionTarget)
	if err != nil {
		return lifecycle.SurfaceInspection{}, err
	}
	instructionDocument := string(instructionOriginal)
	instructionPrecondition := projectFileFingerprint(instructionTarget)
	for _, locked := range lock.Projections {
		if locked.OwnerPack != p.ID || locked.Surface != pack.SurfaceClaude {
			continue
		}
		binding := bindings[locked.Resource]
		expected := claudeLockedProjectTarget(locked, binding)
		if expected == "" || filepath.Clean(filepath.FromSlash(locked.Target)) != filepath.Clean(expected) {
			return lifecycle.SurfaceInspection{}, fmt.Errorf("project lock projection %s target %q does not match the re-derived Claude target %q", locked.Resource, locked.Target, filepath.ToSlash(expected))
		}
		target := filepath.Join(projectRoot, expected)
		if _, err := lifecycle.RelativeProjectTarget(projectRoot, target); err != nil {
			return lifecycle.SurfaceInspection{}, err
		}
		action := lifecycle.ProjectionAction{ID: locked.Resource.String(), Surface: pack.SurfaceClaude, Target: target, Command: locked.Command, Args: append([]string(nil), locked.Args...), PreviewOnly: true}
		var observed string
		var exists bool
		var err error
		switch locked.Resource.Kind {
		case "skill":
			action.Kind = lifecycle.ActionClaudeProjectSkillTree
			observed, exists, err = claudeProjectTreeFingerprint(target)
		case "instruction":
			action.Kind = lifecycle.ActionClaudeProjectInstruction
			contribution := instructionContributorID(p.ID, locked.Resource.ID)
			observed, exists = observeInstructionContribution(target, contribution)
			if goal == lifecycle.ProjectionAbsent && exists {
				action.Content, err = RemoveInstructionContribution(instructionDocument, contribution)
				if err == nil {
					instructionDocument = action.Content
					action.Precondition = instructionPrecondition
					action.FileMode = projectFileMode(target)
					action.Mode = lifecycle.ProjectionRemoveContent
					if strings.TrimSpace(action.Content) == "" {
						action.Mode = lifecycle.ProjectionDeleteTarget
					}
				}
			}
		default:
			action.Kind = lifecycle.ActionClaudeProjectFile
			observed, exists, err = localprojection.FingerprintPath(target)
		}
		if err != nil {
			return lifecycle.SurfaceInspection{}, err
		}
		observed = strings.TrimPrefix(observed, "sha256:")
		item := lifecycle.ObservedProjection{ID: locked.Resource.String(), Goal: goal, Exists: exists, ObservedFingerprint: observed, AdapterProvenance: "claude-project/v1/locked-" + locked.Mode, Action: action}
		if goal == lifecycle.ProjectionPresent {
			item.DesiredFingerprint = locked.DesiredFingerprint
		} else if action.Mode == "" {
			item.Action.Mode = lifecycle.ProjectionDeleteTarget
		}
		projections = append(projections, item)
		revision = append(revision, item.ID+"="+observed)
	}
	sort.Strings(revision)
	return lifecycle.SurfaceInspection{Revision: Fingerprint([]byte(strings.Join(revision, "\n"))), Projections: projections}, nil
}

func claudeLockedProjectTarget(locked lifecycle.ProjectProjectionPlan, binding receipt.LifecycleBinding) string {
	switch locked.Resource.Kind {
	case "skill":
		return filepath.Join(".claude", "skills", binding.Name)
	case "agent":
		return filepath.Join(".claude", "agents", binding.Name+".md")
	case "instruction":
		return "CLAUDE.md"
	case "asset":
		return filepath.Join(".claude", "assets", locked.Resource.ID, "RESOURCE")
	default:
		return ""
	}
}

func claudeProjectTreeFingerprint(target string) (string, bool, error) {
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		return "missing", false, nil
	}
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		if err != nil {
			return "", false, err
		}
		return localprojection.FingerprintPath(target)
	}
	fingerprint, err := localprojection.FingerprintExactTree(target)
	return fingerprint, true, err
}

func projectFileFingerprint(path string) string {
	data, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return "missing"
	}
	if err != nil {
		return "unreadable"
	}
	return localprojection.FingerprintBytes(data)
}

func projectFileMode(path string) uint32 {
	info, err := os.Lstat(path)
	if err == nil && info.Mode().IsRegular() {
		return uint32(info.Mode().Perm())
	}
	return 0o644
}

func observeInstructionContribution(path, contributor string) (string, bool) {
	observation := ObserveInstructions(path)
	if observation.Err != nil {
		return "invalid", true
	}
	fingerprint, exists := observation.Contributions[contributor]
	if !exists {
		return "missing", false
	}
	return fingerprint, true
}
