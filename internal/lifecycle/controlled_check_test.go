package lifecycle

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/readiness"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestProjectControlledCheckResourcesAreScopedToTheReceiptSurface(t *testing.T) {
	lock := ProjectLockProposal{Receipts: []receipt.InstalledPackReceipt{
		{Pack: receipt.InstalledPackIdentity{ID: "receipt-scope", Version: "2.0.3"}, Surface: pack.SurfaceAgents, Resources: []pack.ResourceIdentity{{Kind: "notice", ID: "terms"}, {Kind: "skill", ID: "api"}}},
		{Pack: receipt.InstalledPackIdentity{ID: "receipt-scope", Version: "2.0.3"}, Surface: pack.SurfaceClaude, Resources: []pack.ResourceIdentity{{Kind: "asset", ID: "guide"}, {Kind: "notice", ID: "terms"}, {Kind: "skill", ID: "workflow"}}},
	}}

	want := []pack.ResourceIdentity{{Kind: "notice", ID: "terms"}, {Kind: "skill", ID: "api"}}
	if got := projectReceiptResources(lock, "receipt-scope", pack.SurfaceAgents); !reflect.DeepEqual(got, want) {
		t.Fatalf("Agents controlled-check resources = %#v, want %#v", got, want)
	}
}

func TestControlledCheckRecordsCurrentResultsAndGatesUsability(t *testing.T) {
	p := controlledCheckTestPack("app")
	state := receipt.ActivationState{Intent: receipt.ActivationIntent{PackID: p.ID, Version: p.Version, Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}}, Ownership: []receipt.ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: p.ID, Surface: pack.SurfaceAgents, Fingerprint: "exact"}}}
	observation := controlledCheckTestObservation("agents-v1", "1.2.3")
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{observation}}
	home := t.TempDir()
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: &fakeActivationStore{state: state}, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}, ControlledChecks: NewFileControlledCheckStore(home)}
	request := ControlledCheckRequest{PackID: p.ID, Surface: pack.SurfaceAgents, PackyHome: home}
	preview, err := PreviewControlledCheck(context.Background(), deps, request)
	if err != nil {
		t.Fatal(err)
	}
	if preview.CurrentEvidence.State != readiness.ControlledCheckUnknown || preview.AdapterVersion != "agents/v2" || preview.HostVersion != "1.2.3" || len(preview.Resources) != 1 || len(preview.Instructions) == 0 {
		t.Fatalf("preview = %#v", preview)
	}
	unknown, err := Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Resource: "skill:guide", RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if unknown.Focused == nil || unknown.Focused.Readiness.Usable != readiness.ReadinessUnknown || unknown.Requirement.Satisfied || !unknown.Entries[0].ControlledCheckActionAvailable || !hasReadinessReason(unknown.Focused.Conditions, readiness.ReasonRuntimeUnobservable) {
		t.Fatalf("unknown controlled check did not fail focused strict gate: %#v %#v", unknown.Focused, unknown.Requirement)
	}
	if _, err := RecordControlledCheck(context.Background(), deps, preview, readiness.ReadinessTrue); err != nil {
		t.Fatal(err)
	}
	report, err := Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents, RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	entry := report.Entries[0]
	if entry.ControlledCheck.State != readiness.ControlledCheckCurrent || entry.ControlledCheck.Result != readiness.ReadinessTrue || !report.Requirement.Satisfied || entry.Readiness.Usable != readiness.ReadinessTrue || entry.ControlledCheckActionAvailable {
		t.Fatalf("positive controlled check did not satisfy strict gate: %#v %#v", entry, report.Requirement)
	}
	focused, err := Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Resource: "skill:guide", RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if focused.Focused == nil || focused.Focused.Readiness.Usable != readiness.ReadinessTrue || !focused.Requirement.Satisfied || !hasReadinessReason(focused.Focused.Conditions, readiness.ReasonRuntimeConfirmed) {
		t.Fatalf("positive controlled check did not satisfy focused strict gate: %#v %#v", focused.Focused, focused.Requirement)
	}
	if _, err := RecordControlledCheck(context.Background(), deps, preview, readiness.ReadinessFalse); err != nil {
		t.Fatal(err)
	}
	report, err = Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents, RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.Entries[0].Readiness.Usable != readiness.ReadinessFalse || report.Requirement.Satisfied || !report.Entries[0].ControlledCheckActionAvailable {
		t.Fatalf("negative controlled check did not fail strict gate: %#v %#v", report.Entries[0], report.Requirement)
	}
	focused, err = Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Resource: "skill:guide", RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if focused.Focused == nil || focused.Focused.Readiness.Usable != readiness.ReadinessFalse || focused.Requirement.Satisfied || !hasReadinessReason(focused.Focused.Conditions, readiness.ReasonRuntimeRejected) {
		t.Fatalf("negative controlled check did not fail focused strict gate: %#v %#v", focused.Focused, focused.Requirement)
	}
}

func TestControlledCheckPreviewNormalizesInstructionsForGlobalAndProject(t *testing.T) {
	for _, test := range []struct {
		name         string
		instructions []string
		want         string
	}{
		{name: "adapter instructions", instructions: []string{"  Run the named Pack behavior.  "}, want: "Run the named Pack behavior."},
		{name: "fallback instructions", want: "Verify the selected Pack behavior in agents, then record whether it succeeded."},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := controlledCheckTestPack("app")
			observation := controlledCheckTestObservation("agents-v1", "1.2.3")
			observation.ControlledCheck.Instructions = test.instructions

			for _, scope := range []ControlledCheckScope{ControlledCheckGlobal, ControlledCheckProject} {
				t.Run(string(scope), func(t *testing.T) {
					home := t.TempDir()
					adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{observation}}
					request := ControlledCheckRequest{PackID: p.ID, Surface: pack.SurfaceAgents, PackyHome: home, Adapter: adapter}
					var deps Deps
					if scope == ControlledCheckGlobal {
						state := receipt.ActivationState{Intent: receipt.ActivationIntent{PackID: p.ID, Version: p.Version, Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}}, Ownership: []receipt.ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: p.ID, Surface: pack.SurfaceAgents, Fingerprint: "exact"}}}
						deps = Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: &fakeActivationStore{state: state}, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}
					} else {
						project := t.TempDir()
						projectObservation := observation
						projectObservation.Projections = append([]ObservedProjection(nil), observation.Projections...)
						projectObservation.Projections[0].DesiredFingerprint = strings.Repeat("a", 64)
						projectObservation.Projections[0].ObservedFingerprint = strings.Repeat("a", 64)
						projectObservation.Projections[0].Action.Target = filepath.Join(project, ".agents", "skills", "guide")
						projectObservation.Projections[0].Action.PreviewOnly = true
						adapter = &fakeSurfaceAdapter{observations: []SurfaceInspection{projectObservation}}
						request.Adapter = adapter
						request.ProjectRoot = project
						deps = Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}}
						install, err := PreviewProjectInstall(context.Background(), deps, ProjectInstallRequest{PackID: p.ID, Surface: pack.SurfaceAgents, ProjectRoot: project, PackyHome: home, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}}, adapter)
						if err != nil {
							t.Fatal(err)
						}
						writeControlledCheckProjectInstallation(t, project, install)
					}

					preview, err := PreviewControlledCheck(context.Background(), deps, request)
					if err != nil {
						t.Fatal(err)
					}
					if len(preview.Instructions) != 1 || preview.Instructions[0] != test.want || preview.AdapterVersion != "agents/v2" || preview.HostVersion != "1.2.3" {
						t.Fatalf("preview = %#v", preview)
					}
					validity := preview.ValidityIdentity
					preview.Instructions[0] = "mutated by caller"
					repeated, err := PreviewControlledCheck(context.Background(), deps, request)
					if err != nil {
						t.Fatal(err)
					}
					if repeated.ValidityIdentity != validity || len(repeated.Instructions) != 1 || repeated.Instructions[0] != test.want {
						t.Fatalf("repeated preview = %#v", repeated)
					}
				})
			}
		})
	}
}

func TestControlledCheckRejectsStalePreviewAndReportsStaleEvidence(t *testing.T) {
	p := controlledCheckTestPack("app")
	state := receipt.ActivationState{Intent: receipt.ActivationIntent{PackID: p.ID, Version: p.Version, Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}}, Ownership: []receipt.ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: p.ID, Surface: pack.SurfaceAgents, Fingerprint: "exact"}}}
	ownDrift := controlledCheckTestObservation("agents-v1", "1.2.3")
	ownDrift.Projections[0].ObservedFingerprint = "drifted"
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{ownDrift, controlledCheckTestObservation("agents-v1", "1.2.3")}}
	home := t.TempDir()
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: &fakeActivationStore{state: state}, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}, ControlledChecks: NewFileControlledCheckStore(home)}
	preview, err := PreviewControlledCheck(context.Background(), deps, ControlledCheckRequest{PackID: p.ID, Surface: pack.SurfaceAgents, PackyHome: home})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecordControlledCheck(context.Background(), deps, preview, readiness.ReadinessTrue); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale preview error = %v", err)
	}
	// Record a current identity, then make only the host identity stale.
	adapter.observations = []SurfaceInspection{controlledCheckTestObservation("agents-v2", "1.2.3")}
	preview, err = PreviewControlledCheck(context.Background(), deps, ControlledCheckRequest{PackID: p.ID, Surface: pack.SurfaceAgents, PackyHome: home})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := RecordControlledCheck(context.Background(), deps, preview, readiness.ReadinessTrue); err != nil {
		t.Fatal(err)
	}
	adapter.observations = []SurfaceInspection{controlledCheckTestObservation("agents-v2", "1.2.4")}
	report, err := Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents, RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.Entries[0].ControlledCheck.State != readiness.ControlledCheckStale || report.Entries[0].Readiness.Usable != readiness.ReadinessUnknown || report.Requirement.Satisfied || !report.Entries[0].ControlledCheckActionAvailable || !hasReadinessReason(report.Entries[0].Conditions, readiness.ReasonRuntimeCheckStale) {
		t.Fatalf("stale controlled check = %#v", report.Entries[0])
	}
	focused, err := Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents, Resource: "skill:guide", RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if focused.Focused == nil || focused.Focused.Readiness.Usable != readiness.ReadinessUnknown || focused.Requirement.Satisfied || !hasReadinessReason(focused.Focused.Conditions, readiness.ReasonRuntimeCheckStale) {
		t.Fatalf("stale controlled check did not fail focused strict gate: %#v %#v", focused.Focused, focused.Requirement)
	}
}

func TestControlledCheckActionRequiresConfiguredRuntimeObligation(t *testing.T) {
	for _, test := range []struct {
		name        string
		obligations []pack.ReadinessObligation
		configured  bool
	}{
		{name: "no runtime obligation", obligations: []pack.ReadinessObligation{pack.ReadinessSurfaceAuthorization}, configured: true},
		{name: "projection not configured", obligations: []pack.ReadinessObligation{pack.ReadinessSurfaceAuthorization, pack.ReadinessRuntimeUsability}, configured: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := controlledCheckTestPack("app")
			p.ReadinessObligations = test.obligations
			state := receipt.ActivationState{Intent: receipt.ActivationIntent{PackID: p.ID, Version: p.Version, Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}}, Ownership: []receipt.ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: p.ID, Surface: pack.SurfaceAgents, Fingerprint: "exact"}}}
			observation := controlledCheckTestObservation("agents-v1", "1.2.3")
			if !test.configured {
				observation.Projections[0].Exists = false
				observation.Projections[0].ObservedFingerprint = ""
			}
			deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: &fakeActivationStore{state: state}, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: &fakeSurfaceAdapter{observations: []SurfaceInspection{observation}}}}
			report, err := Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents})
			if err != nil {
				t.Fatal(err)
			}
			if report.Entries[0].ControlledCheckActionAvailable {
				t.Fatalf("controlled check action available without configured runtime obligation: %#v", report.Entries[0])
			}
		})
	}
}

func TestControlledCheckStoreStalesEveryIdentityDimensionAndIsNonPortable(t *testing.T) {
	store := NewFileControlledCheckStore(t.TempDir())
	base := ControlledCheckIdentity{Pack: "first", PackVersion: "1.0.0", Scope: ControlledCheckGlobal, Surface: pack.SurfaceAgents, Resources: []pack.ResourceIdentity{{Kind: "skill", ID: "guide"}}, ProjectionRevision: "projection-v1", AdapterVersion: "agents/v2", HostVersion: "1.2.3"}
	if _, err := store.Record(context.Background(), base, readiness.ReadinessTrue, time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	for name, changed := range map[string]ControlledCheckIdentity{
		"version":    {Pack: base.Pack, PackVersion: "2.0.0", Scope: base.Scope, Surface: base.Surface, Resources: base.Resources, ProjectionRevision: base.ProjectionRevision, AdapterVersion: base.AdapterVersion, HostVersion: base.HostVersion},
		"resources":  {Pack: base.Pack, PackVersion: base.PackVersion, Scope: base.Scope, Surface: base.Surface, Resources: []pack.ResourceIdentity{{Kind: "skill", ID: "other"}}, ProjectionRevision: base.ProjectionRevision, AdapterVersion: base.AdapterVersion, HostVersion: base.HostVersion},
		"projection": {Pack: base.Pack, PackVersion: base.PackVersion, Scope: base.Scope, Surface: base.Surface, Resources: base.Resources, ProjectionRevision: "projection-v2", AdapterVersion: base.AdapterVersion, HostVersion: base.HostVersion},
		"adapter":    {Pack: base.Pack, PackVersion: base.PackVersion, Scope: base.Scope, Surface: base.Surface, Resources: base.Resources, ProjectionRevision: base.ProjectionRevision, AdapterVersion: "agents/v3", HostVersion: base.HostVersion},
		"host":       {Pack: base.Pack, PackVersion: base.PackVersion, Scope: base.Scope, Surface: base.Surface, Resources: base.Resources, ProjectionRevision: base.ProjectionRevision, AdapterVersion: base.AdapterVersion, HostVersion: "1.2.4"},
	} {
		t.Run(name, func(t *testing.T) {
			status, err := store.Status(context.Background(), changed)
			if err != nil || status.State != readiness.ControlledCheckStale {
				t.Fatalf("status = %#v, %v", status, err)
			}
		})
	}
	secondPack := base
	secondPack.Pack = "second"
	status, err := store.Status(context.Background(), secondPack)
	if err != nil || status.State != readiness.ControlledCheckUnknown {
		t.Fatalf("evidence crossed synthetic Pack identities: %#v, %v", status, err)
	}
	project := base
	project.Scope, project.ProjectDigest = ControlledCheckProject, strings.Repeat("a", 64)
	status, err = store.Status(context.Background(), project)
	if err != nil || status.State != readiness.ControlledCheckUnknown {
		t.Fatalf("project evidence leaked from global state: %#v, %v", status, err)
	}
}

func TestFileControlledCheckStoreRejectsUnknownJSONFields(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "controlled-checks.json"), []byte(`{"schema_version":1,"entries":[],"secret":"no"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := NewFileControlledCheckStore(home).Status(context.Background(), ControlledCheckIdentity{Pack: "app", PackVersion: "1.0.0", Scope: ControlledCheckGlobal, Surface: pack.SurfaceAgents, Resources: []pack.ResourceIdentity{}, ProjectionRevision: "v1", AdapterVersion: "a", HostVersion: "h"})
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("error = %v", err)
	}
}

func controlledCheckTestPack(id string) pack.Pack {
	return pack.Pack{ID: id, Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, ReadinessObligations: []pack.ReadinessObligation{pack.ReadinessRuntimeUsability, pack.ReadinessSurfaceAuthorization}, Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Description: "Guide", Requires: []string{}, Conflicts: []string{}, Bindings: testCapabilityBindings("guide"), SurfaceExclusions: []pack.SurfaceExclusion{}}}, Contract: pack.Contract{OptionalModes: []pack.OptionalMode{}}}
}

func controlledCheckTestObservation(revision, host string) SurfaceInspection {
	return SurfaceInspection{Revision: revision, ControlledCheck: ControlledCheckDescriptor{AdapterVersion: "agents/v2", HostVersion: host, Instructions: []string{"Run the named Pack behavior."}}, Projections: []ObservedProjection{{ID: "skill:guide", Exists: true, ObservedFingerprint: "exact", DesiredFingerprint: "exact", Action: ProjectionAction{ID: "skill:guide", Target: "/tmp/guide", FileMode: 0o644}}}, Readiness: readiness.ReadinessObservation{AuthorizationObserved: true, Authorized: true, UsabilityObserved: false}}
}

func writeControlledCheckProjectInstallation(t *testing.T, project string, preview ProjectInstallPlan) {
	t.Helper()
	manifest, err := marshalProjectManifest(preview.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := marshalProjectLock(preview.Lock)
	if err != nil {
		t.Fatal(err)
	}
	for path, content := range map[string][]byte{
		filepath.Join(project, "packy.json"):       manifest,
		filepath.Join(project, "packy.lock.json"):  lock,
		filepath.Join(project, "PACKY-NOTICES.md"): []byte(preview.noticeContent),
	} {
		if err := os.WriteFile(path, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func hasReadinessReason(conditions []readiness.ReadinessCondition, reason readiness.ReadinessReason) bool {
	for _, condition := range conditions {
		if condition.Reason == reason {
			return true
		}
	}
	return false
}

func TestControlledCheckRecordsAtTheInjectedClock(t *testing.T) {
	p := controlledCheckTestPack("app")
	state := receipt.ActivationState{Intent: receipt.ActivationIntent{PackID: p.ID, Version: p.Version, Surface: pack.SurfaceAgents, Active: true, Revision: 1, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}}, Ownership: []receipt.ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: p.ID, Surface: pack.SurfaceAgents, Fingerprint: "exact"}}}
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{controlledCheckTestObservation("agents-v1", "1.2.3")}}
	home := t.TempDir()
	clock := func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Clock: clock, Receipts: &fakeActivationStore{state: state}, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}, ControlledChecks: NewFileControlledCheckStore(home)}
	preview, err := PreviewControlledCheck(context.Background(), deps, ControlledCheckRequest{PackID: p.ID, Surface: pack.SurfaceAgents, PackyHome: home})
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := RecordControlledCheck(context.Background(), deps, preview, readiness.ReadinessTrue)
	if err != nil {
		t.Fatal(err)
	}
	if recorded.ObservedAt != "2026-12-01T00:00:00Z" {
		t.Fatalf("controlled check observed_at = %q, want the injected clock", recorded.ObservedAt)
	}
}

type alwaysCurrentPositiveEvidence struct{}

func (alwaysCurrentPositiveEvidence) Status(_ context.Context, identity ControlledCheckIdentity) (readiness.ControlledCheckStatus, error) {
	return readiness.ControlledCheckStatus{State: readiness.ControlledCheckCurrent, Result: readiness.ReadinessTrue, ObservedAt: "2026-01-01T00:00:00Z", ValidityIdentity: controlledCheckValidity(identity)}, nil
}

func (alwaysCurrentPositiveEvidence) Record(context.Context, ControlledCheckIdentity, readiness.ReadinessValue, time.Time) (readiness.ControlledCheckStatus, error) {
	return readiness.ControlledCheckStatus{}, errors.New("unexpected record")
}

func TestControlledCheckRequiresAnActivePackAndItsEvidenceCannotMakeAnInactivePackUsable(t *testing.T) {
	p := controlledCheckTestPack("app")
	state := receipt.ActivationState{Intent: receipt.ActivationIntent{PackID: p.ID, Version: p.Version, Surface: pack.SurfaceAgents, Active: false, Revision: 2, Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}}}
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{controlledCheckTestObservation("agents-v1", "1.2.3")}}
	deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}, Receipts: &fakeActivationStore{state: state}, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}, ControlledChecks: alwaysCurrentPositiveEvidence{}}
	_, err := PreviewControlledCheck(context.Background(), deps, ControlledCheckRequest{PackID: p.ID, Surface: pack.SurfaceAgents, PackyHome: t.TempDir()})
	if failurecode.Of(err) != failurecode.NotInstalled || !strings.Contains(err.Error(), "packy activate app --surface agents") {
		t.Fatalf("inactive Pack preview error = %v", err)
	}
	report, err := Status(context.Background(), deps, StatusRequest{PackID: p.ID, Surface: pack.SurfaceAgents, RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Entries) != 1 || report.Requirement.Satisfied || report.Entries[0].Readiness.Configured == readiness.ReadinessTrue {
		t.Fatalf("current positive evidence made an inactive Pack usable: %#v %#v", report.Entries[0].Readiness, report.Requirement)
	}
}
