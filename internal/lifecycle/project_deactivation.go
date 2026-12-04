package lifecycle

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/receipt"
)

type ProjectDeactivationDisposition string

const (
	ProjectDeactivationPreviewable ProjectDeactivationDisposition = "previewable"
	ProjectDeactivationConverged   ProjectDeactivationDisposition = "converged"
	ProjectDeactivationBlocked     ProjectDeactivationDisposition = "blocked"
)

type ProjectDeactivationRequest struct {
	PackID      string
	Surface     pack.Surface
	ProjectRoot string
	Contract    projectcontract.Store
	PackyHome   string
}

// ProjectDeactivationPlan is the plan of one personal project deactivation.
// Digest seals it, except for the project root.
type ProjectDeactivationPlan struct {
	// ProjectRoot is the disclosed project root, never a host path.
	ProjectRoot           string
	Pack                  ProjectManifestPack
	Surface               pack.Surface
	Runtime               ProjectRuntimeState
	Blockers              []ProjectInstallBlocker
	Disposition           ProjectDeactivationDisposition
	SensitiveLockIdentity string
	Digest                string
	projectRoot           string
	packyHome             string
}

type ProjectDeactivationApplyRequest struct {
	Plan                       ProjectDeactivationPlan
	Contract                   projectcontract.Store
	DestructiveCleanupApproved bool
}

func PreviewProjectDeactivation(ctx context.Context, request ProjectDeactivationRequest) (ProjectDeactivationPlan, error) {
	report := ProjectDeactivationPlan{
		ProjectRoot: "<project-root>", Surface: request.Surface, Blockers: []ProjectInstallBlocker{},
		projectRoot: request.ProjectRoot, packyHome: request.PackyHome,
	}
	if err := pack.ValidateSurface(request.Surface); err != nil {
		return report, err
	}
	if request.ProjectRoot == "" || request.Contract == nil || request.PackyHome == "" || request.PackID == "" {
		return report, errors.New("project deactivation preview requires the project root, contract store, Packy Home, and pack")
	}
	document, exists, err := loadProjectActivationDocumentForSurface(request.PackyHome, request.ProjectRoot, request.PackID, request.Surface)
	if err != nil {
		return report, err
	}
	if !exists {
		report.Pack = ProjectManifestPack{ID: request.PackID, Surfaces: []pack.Surface{request.Surface}, Selection: pack.ResourceSelection{Roots: []pack.ResourceIdentity{}}, Aliases: []receipt.SurfaceAlias{}}
		report.Runtime, report.Disposition = ProjectRuntimePending, ProjectDeactivationConverged
		if version, runtimeRequired, installed := installedProjectSurface(request.Contract, request.ProjectRoot, request.PackID, request.Surface); installed {
			report.Pack.Version = version
			if !runtimeRequired {
				report.Runtime = ProjectRuntimeNotRequired
			}
		}
		report.Digest = sealProjectDeactivationPlan(report)
		return report, nil
	}
	if document.State.PackID != request.PackID {
		return report, fmt.Errorf("personal project activation belongs to capability pack %q, not %q", document.State.PackID, request.PackID)
	}
	report.Pack = ProjectManifestPack{ID: document.State.PackID, Version: document.State.Version, Surfaces: []pack.Surface{request.Surface}, Selection: pack.ResourceSelection{Roots: []pack.ResourceIdentity{}}, Aliases: []receipt.SurfaceAlias{}}
	report.SensitiveLockIdentity = document.SensitiveLockIdentity
	report.Runtime = ProjectRuntimeActive
	manifest, manifestErr := request.Contract.Stat(request.ProjectRoot, projectcontract.Manifest)
	lock, lockErr := request.Contract.Stat(request.ProjectRoot, projectcontract.Lock)
	if manifestErr != nil || lockErr != nil {
		return report, errors.Join(manifestErr, lockErr)
	}
	manifestMissing, lockMissing := !manifest.Exists, !lock.Exists
	if manifestMissing && lockMissing {
		report.Runtime = ProjectRuntimeOrphaned
	} else if manifestMissing != lockMissing {
		report.Runtime = ProjectRuntimeBlocked
		report.Blockers = append(report.Blockers, ProjectInstallBlocker{Code: "project_contract_incomplete", Detail: "packy.json and packy.lock.json are not consistently present", Remediation: "restore or remove the shared project contract before retrying personal deactivation"})
	}
	if len(report.Blockers) > 0 {
		report.Disposition = ProjectDeactivationBlocked
	} else {
		report.Disposition = ProjectDeactivationPreviewable
	}
	report.Digest = sealProjectDeactivationPlan(report)
	return report, nil
}

// installedProjectSurface reports the version that a valid project
// installation declares for one Pack surface and whether that surface needs
// personal runtime activation. Without a personal record, deactivation changes
// nothing, so an unreadable contract only leaves these facts unknown.
func installedProjectSurface(contract projectcontract.Store, projectRoot, packID string, surface pack.Surface) (version string, runtimeRequired, installed bool) {
	installation, err := LoadProjectInstallation(contract, projectRoot)
	if err != nil {
		return "", false, false
	}
	pack, found := findProjectManifestPack(installation.Manifest.Packs, packID)
	if !found {
		return "", false, false
	}
	for _, intent := range pack.SurfaceIntents {
		if intent.Surface == surface {
			return intent.Version, ProjectPackRequiresActivation(installation.Lock, packID, surface), true
		}
	}
	return "", false, false
}

// ApplyProjectDeactivation removes the personal activation request.Plan
// describes once it confirms the plan is unchanged.
func ApplyProjectDeactivation(ctx context.Context, request ProjectDeactivationApplyRequest) error {
	preview := request.Plan
	if !request.DestructiveCleanupApproved {
		return errors.New("project deactivation requires approval of the exact destructive-cleanup phase")
	}
	if preview.projectRoot == "" || preview.packyHome == "" {
		return errors.New("project deactivation Apply requires the exact preview")
	}
	if preview.Disposition == ProjectDeactivationBlocked {
		return failurecode.Error{Code: failurecode.PlanBlocked, Message: "project deactivation preview is blocked"}
	}
	if preview.Disposition == ProjectDeactivationConverged {
		return nil
	}
	fresh, err := PreviewProjectDeactivation(ctx, preview.repreview(request.Contract))
	if err != nil {
		return err
	}
	if fresh.Digest != preview.Digest {
		return failurecode.Error{Code: failurecode.PlanStale, Message: "project deactivation preview is stale; run the deactivation preview again"}
	}
	return removeProjectActivationRecord(preview.packyHome, preview.projectRoot, preview.Pack.ID, preview.Surface)
}

// repreview is the request that previews plan again against contract.
func (plan ProjectDeactivationPlan) repreview(contract projectcontract.Store) ProjectDeactivationRequest {
	return ProjectDeactivationRequest{PackID: plan.Pack.ID, Surface: plan.Surface, ProjectRoot: plan.projectRoot, Contract: contract, PackyHome: plan.packyHome}
}

func removeProjectActivationRecord(packyHome, projectRoot, packID string, surface pack.Surface) error {
	directory, err := projectActivationDirectory(packyHome, projectRoot)
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(directory, projectActivationStateFile(packID, surface))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	_ = os.Remove(directory)
	_ = os.Remove(filepath.Dir(directory))
	_ = os.Remove(packyHome)
	return nil
}

// projectDeactivationSeal is what a ProjectDeactivationPlan digest seals. It
// keeps the field layout of the schema 3 deactivation preview document. The
// project root and digest fields are always zero.
type projectDeactivationSeal struct {
	SensitiveLockIdentity string                         `json:"sensitive_lock_identity,omitempty"`
	SchemaVersion         int                            `json:"schema_version"`
	Report                string                         `json:"report"`
	DryRun                bool                           `json:"dry_run"`
	ProjectRoot           string                         `json:"project_root"`
	Pack                  ProjectManifestPack            `json:"pack"`
	Surface               pack.Surface                   `json:"surface"`
	Runtime               ProjectRuntimeState            `json:"runtime"`
	Blockers              []ProjectInstallBlocker        `json:"blockers"`
	Disposition           ProjectDeactivationDisposition `json:"disposition"`
	Digest                string                         `json:"digest"`
}

func sealProjectDeactivationPlan(plan ProjectDeactivationPlan) string {
	data, _ := json.Marshal(projectDeactivationSeal{
		SensitiveLockIdentity: plan.SensitiveLockIdentity, SchemaVersion: 3, Report: "project-deactivation-preview", DryRun: true,
		Pack: plan.Pack, Surface: plan.Surface, Runtime: plan.Runtime, Blockers: plan.Blockers, Disposition: plan.Disposition,
	})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// ApplyProjectDeactivationAfterUninstall removes the personal activation
// approved describes after a project uninstall removed the Pack, provided
// the consented personal effects did not change.
func ApplyProjectDeactivationAfterUninstall(ctx context.Context, contract projectcontract.Store, approved ProjectDeactivationPlan) error {
	current, err := PreviewProjectDeactivation(ctx, approved.repreview(contract))
	if err != nil {
		return err
	}
	if projectDeactivationConsentDigest(current) != projectDeactivationConsentDigest(approved) {
		return errors.New("personal deactivation consent changed after project-owned removal")
	}
	return ApplyProjectDeactivation(ctx, ProjectDeactivationApplyRequest{Plan: current, Contract: contract, DestructiveCleanupApproved: true})
}

func projectDeactivationConsentDigest(preview ProjectDeactivationPlan) string {
	data, _ := json.Marshal(struct {
		Pack     ProjectManifestPack
		Surface  pack.Surface
		Identity string
	}{preview.Pack, preview.Surface, preview.SensitiveLockIdentity})
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
