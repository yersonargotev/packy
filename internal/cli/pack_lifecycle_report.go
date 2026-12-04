package cli

import (
	"errors"
	"sort"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

const lifecycleJSONSchemaVersion = 17

type lifecyclePhaseReport struct {
	Kind             lifecycle.ConsentKind        `json:"kind"`
	Digest           string                       `json:"digest"`
	ApprovalRequired bool                         `json:"approval_required"`
	Actions          []lifecycle.ProjectionAction `json:"actions"`
}

// lifecyclePreviewReport is the --json document of a global activate,
// update, or deactivate preview.
type lifecyclePreviewReport struct {
	SchemaVersion       int                               `json:"schema_version"`
	Report              string                            `json:"report"`
	PlanID              string                            `json:"plan_id"`
	Operation           lifecycle.Operation               `json:"operation"`
	Disposition         lifecycle.PlanDisposition         `json:"disposition"`
	Digest              string                            `json:"digest"`
	Pack                string                            `json:"pack"`
	PackVersion         string                            `json:"pack_version"`
	Catalog             *pack.CatalogDisclosure           `json:"catalog,omitempty"`
	Surface             pack.Surface                      `json:"surface"`
	IntentRevision      int                               `json:"intent_revision"`
	DocumentRevision    int                               `json:"document_revision"`
	Selection           pack.ResourceSelection            `json:"selection"`
	ResourceGraph       pack.ResourceGraph                `json:"resource_graph"`
	SensitiveEffects    []lifecycle.SensitiveEffectOrigin `json:"sensitive_effects"`
	Contract            lifecycle.LifecycleContract       `json:"contract"`
	Aliases             []receipt.SurfaceAlias            `json:"aliases"`
	Blockers            []pack.PlanBlocker                `json:"blockers"`
	Phases              []lifecyclePhaseReport            `json:"phases"`
	PendingHumanActions []string                          `json:"pending_human_actions"`
	ExpectedReadiness   readiness.ReadinessStatus         `json:"expected_readiness"`
	Conditions          []readiness.ReadinessCondition    `json:"conditions"`
	Evidence            []string                          `json:"evidence"`
	PendingEvidence     []string                          `json:"pending_evidence"`
	RuntimeModes        []pack.RuntimeModeResult          `json:"runtime_modes,omitempty"`
	MandatoryActions    []lifecycle.ProjectionAction      `json:"mandatory_actions"`
	ContractDiff        lifecycleContractDiffReport       `json:"contract_diff"`
	DryRun              bool                              `json:"dry_run"`
}

type lifecycleContractDiffReport struct {
	BaselineAvailable bool     `json:"baseline_available"`
	UnavailableReason string   `json:"unavailable_reason,omitempty"`
	Added             []string `json:"added"`
	Changed           []string `json:"changed"`
	Removed           []string `json:"removed"`
	Retained          []string `json:"retained"`
}

func newLifecyclePreviewReport(plan lifecycle.ReconciliationPlan, dryRun bool) lifecyclePreviewReport {
	planPhases := plan.Phases()
	phases := make([]lifecyclePhaseReport, 0, len(planPhases))
	mandatory := []lifecycle.ProjectionAction{}
	for _, phase := range planPhases {
		actions := append([]lifecycle.ProjectionAction{}, phase.Actions...)
		for i := range actions {
			actions[i] = lifecycle.RedactedAction(actions[i])
		}
		phases = append(phases, lifecyclePhaseReport{Kind: phase.Kind, Digest: phase.Digest, ApprovalRequired: phase.ApprovalRequired, Actions: actions})
		mandatory = append(mandatory, actions...)
	}
	blockers := append([]pack.PlanBlocker{}, plan.Blockers()...)
	sort.Slice(blockers, func(i, j int) bool {
		if blockers[i].Kind != blockers[j].Kind {
			return blockers[i].Kind < blockers[j].Kind
		}
		if blockers[i].Subject != blockers[j].Subject {
			return blockers[i].Subject < blockers[j].Subject
		}
		if blockers[i].Detail != blockers[j].Detail {
			return blockers[i].Detail < blockers[j].Detail
		}
		return blockers[i].Remediation < blockers[j].Remediation
	})
	runtimeModes := plan.RuntimeModeResults()
	sort.Slice(runtimeModes, func(i, j int) bool {
		return runtimeModes[i].ResourceID+"\x00"+runtimeModes[i].ModeID < runtimeModes[j].ResourceID+"\x00"+runtimeModes[j].ModeID
	})
	pack := plan.Pack()
	contract := plan.LifecycleContract()
	selection := plan.CanonicalSelection()
	return lifecyclePreviewReport{SchemaVersion: lifecycleJSONSchemaVersion, Report: "pack-lifecycle-preview", PlanID: plan.ID(),
		Operation: plan.Operation(), Disposition: plan.Disposition(), Digest: plan.Digest(), Pack: pack.ID, PackVersion: pack.Version, Catalog: plan.Catalog(),
		Surface: plan.Surface(), IntentRevision: plan.IntentRevision(), DocumentRevision: plan.DocumentRevision(), Selection: selection,
		ResourceGraph:    lifecycle.ResourceGraphForSurface(pack, selection, plan.Surface(), false),
		SensitiveEffects: plan.SensitiveEffects(), Contract: contract, Aliases: contract.Aliases,
		Blockers: blockers, Phases: phases, PendingHumanActions: sortedStrings(plan.PendingHumanActions()),
		ExpectedReadiness: plan.Readiness(), Conditions: append([]readiness.ReadinessCondition{}, plan.Conditions()...),
		Evidence: sortedStrings(plan.Evidence()), PendingEvidence: sortedStrings(plan.PendingEvidence()),
		RuntimeModes: runtimeModes, MandatoryActions: mandatory, ContractDiff: lifecycleContractDiffReport(plan.ContractDiff()), DryRun: dryRun}
}

// lifecycleApplyReport is the --json document of a verified global Apply.
type lifecycleApplyReport struct {
	SchemaVersion       int                            `json:"schema_version"`
	Report              string                         `json:"report"`
	Plan                lifecyclePreviewReport         `json:"plan"`
	Verified            bool                           `json:"verified"`
	Projections         int                            `json:"projections"`
	Readiness           readiness.ReadinessStatus      `json:"readiness"`
	Conditions          []readiness.ReadinessCondition `json:"conditions"`
	PendingHumanActions []string                       `json:"pending_human_actions"`
}

func newLifecycleApplyReport(plan lifecycle.ReconciliationPlan, applied lifecycle.ApplyResult) lifecycleApplyReport {
	return lifecycleApplyReport{SchemaVersion: lifecycleJSONSchemaVersion, Report: "pack-lifecycle-apply", Plan: newLifecyclePreviewReport(plan, false),
		Verified: applied.Verified, Projections: applied.Projections,
		Readiness: applied.Readiness, Conditions: append([]readiness.ReadinessCondition{}, applied.Conditions...), PendingHumanActions: sortedStrings(applied.PendingHumanActions)}
}

// lifecycleNoOpReport reports a converged deactivation. It changed nothing,
// so it names the plan instead of embedding it.
type lifecycleNoOpReport struct {
	SchemaVersion int                 `json:"schema_version"`
	Report        string              `json:"report"`
	Status        string              `json:"status"`
	Operation     lifecycle.Operation `json:"operation"`
	Pack          string              `json:"pack"`
	PackVersion   string              `json:"pack_version"`
	Surface       pack.Surface        `json:"surface"`
	PlanID        string              `json:"plan_id"`
}

// newLifecycleNoOpReport reports only a converged deactivation; any other
// no-op writes its preview.
func newLifecycleNoOpReport(plan lifecycle.ReconciliationPlan) (lifecycleNoOpReport, bool) {
	if !plan.NoOp() || plan.Operation() != lifecycle.OperationDeactivate {
		return lifecycleNoOpReport{}, false
	}
	return lifecycleNoOpReport{SchemaVersion: lifecycleJSONSchemaVersion, Report: "pack-lifecycle-apply", Status: "no-op", Operation: plan.Operation(), Pack: plan.Pack().ID, PackVersion: plan.OldVersion(), Surface: plan.Surface(), PlanID: plan.ID()}, true
}

// lifecycleFailureReport is the --json document of a global lifecycle that
// stopped at stage.
type lifecycleFailureReport struct {
	SchemaVersion     int                     `json:"schema_version"`
	Report            string                  `json:"report"`
	Stage             string                  `json:"stage"`
	Error             failurecode.Error       `json:"error"`
	Plan              *lifecyclePreviewReport `json:"plan,omitempty"`
	ActionsExecuted   *int                    `json:"actions_executed,omitempty"`
	ApprovalRequested *bool                   `json:"approval_requested,omitempty"`
}

func newLifecycleFailureReport(stage string, err error, plan *lifecycle.ReconciliationPlan, dryRun bool, approvalRequested *bool, actionsExecuted *int) lifecycleFailureReport {
	err = lifecycle.ReportSafeError(err, plan)
	result := lifecycleFailureReport{SchemaVersion: lifecycleJSONSchemaVersion, Report: "pack-lifecycle-failure", Stage: stage, Error: failurecode.For(err)}
	result.ApprovalRequested, result.ActionsExecuted = approvalRequested, actionsExecuted
	if plan != nil {
		report := newLifecyclePreviewReport(*plan, dryRun)
		if errors.Is(err, receipt.ErrStalePlan) && report.Contract.CompatibilityObserved {
			report.Contract.Compatibility = lifecycle.CompatibilityBlocked
		}
		result.Plan = &report
	}
	return result
}
