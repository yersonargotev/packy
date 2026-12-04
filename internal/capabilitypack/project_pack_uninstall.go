package capabilitypack

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

// ProjectPackUninstallRequest composes shared project removal with every
// required personal runtime deactivation for one installed Pack.
type ProjectPackUninstallRequest struct {
	PackID           string
	Surface          Surface
	ProjectRoot      string
	Contract         projectcontract.Store
	PackyHome        string
	UninstallAdapter SurfaceAdapter
	RuntimeAdapter   SurfaceAdapter
	ObservedAt       time.Time
}

type ProjectPackUninstallPreview struct {
	ProjectRoot    string                         `json:"project_root"`
	Pack           ProjectManifestPack            `json:"pack"`
	Disposition    ProjectInstallDisposition      `json:"disposition"`
	Uninstall      JSONProjectUninstallPreview    `json:"uninstall"`
	Deactivation   JSONProjectDeactivationPreview `json:"deactivation"`
	ProjectEffects []ProjectPackUninstallEffect   `json:"project_effects"`
	Retained       []string                       `json:"retained"`
	Observation    string                         `json:"observation"`
	request        ProjectPackUninstallRequest
}

type ProjectPackUninstallEffect struct {
	Kind, Target, Description, Change string
}

type ProjectPackUninstallApplyRequest struct {
	Preview                    ProjectPackUninstallPreview
	DestructiveCleanupApproved bool
}

type ProjectPackUninstallApplyResult struct {
	Status           string
	Stage            string
	RollbackVerified bool
	PendingSurfaces  []Surface
}

func PreviewProjectPackUninstall(ctx context.Context, request ProjectPackUninstallRequest) (ProjectPackUninstallPreview, error) {
	preview := ProjectPackUninstallPreview{ProjectRoot: "<project-root>", request: request}
	if request.PackID == "" || request.Surface == "" || request.ProjectRoot == "" || request.Contract == nil || request.PackyHome == "" || request.UninstallAdapter == nil || request.RuntimeAdapter == nil {
		return preview, errors.New("project Pack uninstall preview requires the Pack, surface, project root, contract store, Packy Home, and lifecycle adapters")
	}
	installation, err := LoadProjectInstallation(request.Contract, request.ProjectRoot)
	if err != nil {
		return preview, err
	}
	installed := false
	for _, pack := range installation.Manifest.Packs {
		if pack.ID == request.PackID {
			preview.Pack = pack
			installed = true
			break
		}
	}
	if !installed {
		return preview, fmt.Errorf("capability pack %q is not declared by this project installation", request.PackID)
	}
	preview.Deactivation, err = PreviewProjectDeactivation(ctx, ProjectDeactivationRequest{
		PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, Contract: request.Contract, PackyHome: request.PackyHome, Adapter: request.RuntimeAdapter,
	})
	if err != nil {
		return preview, err
	}
	preview.Uninstall, err = PreviewProjectUninstall(ctx, ProjectUninstallRequest{PackID: request.PackID, Surface: request.Surface, ProjectRoot: request.ProjectRoot, Contract: request.Contract, ObservedAt: request.ObservedAt}, map[Surface]SurfaceAdapter{request.Surface: request.UninstallAdapter})
	if err != nil {
		return preview, err
	}
	plannedTargets := make(map[string]bool, len(preview.Uninstall.actions))
	for _, action := range preview.Uninstall.actions {
		target, targetErr := RelativeProjectTarget(request.ProjectRoot, action.Target)
		if targetErr != nil {
			return preview, targetErr
		}
		change := "changed"
		if action.Mode == ProjectionDeleteTarget {
			change = "removed"
		}
		preview.ProjectEffects = append(preview.ProjectEffects, ProjectPackUninstallEffect{Kind: string(action.Kind), Target: target, Description: action.Description, Change: change})
		plannedTargets[target] = true
	}
	for _, projection := range preview.Uninstall.Projections {
		if !plannedTargets[projection.Target] {
			preview.Retained = append(preview.Retained, projection.Target)
		}
	}
	preview.Disposition = preview.Uninstall.Disposition
	if preview.Deactivation.Disposition == ProjectDeactivationBlocked {
		preview.Disposition = ProjectInstallBlocked
	}
	preview.Observation = sealProjectPackUninstallPreview(preview)
	return preview, nil
}

func ApplyProjectPackUninstall(ctx context.Context, request ProjectPackUninstallApplyRequest) (ProjectPackUninstallApplyResult, error) {
	preview := request.Preview
	if !request.DestructiveCleanupApproved {
		return ProjectPackUninstallApplyResult{Stage: "approval"}, errors.New("project Pack uninstall requires approval of the exact destructive-cleanup phase")
	}
	if preview.request.UninstallAdapter == nil || preview.Observation == "" {
		return ProjectPackUninstallApplyResult{Stage: "revalidation"}, errors.New("project Pack uninstall Apply requires the exact preview")
	}
	fresh, err := PreviewProjectPackUninstall(ctx, preview.request)
	if err != nil {
		return ProjectPackUninstallApplyResult{Stage: "revalidation"}, err
	}
	if fresh.Observation != preview.Observation {
		return ProjectPackUninstallApplyResult{Stage: "revalidation"}, failurecode.Error{Code: failurecode.PlanStale, Message: "project Pack uninstall preview is stale; create a fresh preview before Apply"}
	}
	if fresh.Disposition != ProjectInstallPreviewable {
		return ProjectPackUninstallApplyResult{Stage: "revalidation"}, ProjectUninstallNotActionableError{Disposition: fresh.Disposition}
	}
	applied, err := ApplyProjectUninstall(ctx, ProjectUninstallApplyRequest{Preview: fresh.Uninstall, PackyHome: fresh.request.PackyHome, Adapters: map[Surface]SurfaceAdapter{fresh.request.Surface: fresh.request.UninstallAdapter}})
	if err != nil {
		result := ProjectPackUninstallApplyResult{Stage: "apply"}
		var mutationErr ProjectMutationError
		if errors.As(err, &mutationErr) {
			result.RollbackVerified = mutationErr.RollbackVerified
		}
		return result, err
	}
	if applied.Status != "verified" {
		return ProjectPackUninstallApplyResult{Stage: "verification"}, errors.New("project uninstall was not verified")
	}
	approved := fresh.Deactivation
	if approved.Disposition == ProjectDeactivationConverged {
		return ProjectPackUninstallApplyResult{Status: "verified", Stage: "verification"}, nil
	}
	if _, err := ApplyProjectDeactivationAfterUninstall(ctx, approved); err != nil {
		return ProjectPackUninstallApplyResult{Status: "partial", Stage: "verification", PendingSurfaces: []Surface{approved.Surface}}, err
	}
	return ProjectPackUninstallApplyResult{Status: "verified", Stage: "verification"}, nil
}

func ApplyProjectDeactivationAfterUninstall(ctx context.Context, approved JSONProjectDeactivationPreview) (ProjectDeactivationApplyResult, error) {
	current, err := PreviewProjectDeactivation(ctx, approved.request)
	if err != nil {
		return ProjectDeactivationApplyResult{}, err
	}
	if projectDeactivationConsentDigest(current) != projectDeactivationConsentDigest(approved) {
		return ProjectDeactivationApplyResult{}, errors.New("personal deactivation consent changed after project-owned removal")
	}
	deactivated, err := ApplyProjectDeactivation(ctx, ProjectDeactivationApplyRequest{Preview: current, Adapter: approved.request.Adapter, DestructiveCleanupApproved: true})
	if err != nil {
		return deactivated, err
	}
	if deactivated.Status != "inactive" {
		return deactivated, errors.New("personal project deactivation was not verified")
	}
	return deactivated, nil
}

func sealProjectPackUninstallPreview(preview ProjectPackUninstallPreview) string {
	preview.ProjectRoot, preview.Observation, preview.request = "", "", ProjectPackUninstallRequest{}
	data, _ := json.Marshal(preview)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func projectDeactivationConsentDigest(preview JSONProjectDeactivationPreview) string {
	data, _ := json.Marshal(struct {
		Pack     ProjectManifestPack
		Surface  Surface
		Identity string
	}{preview.Pack, preview.Surface, preview.SensitiveLockIdentity})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
