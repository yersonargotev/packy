package capabilitypack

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
)

func TestProjectControlledCheckResourcesAreScopedToTheReceiptSurface(t *testing.T) {
	lock := ProjectLockProposal{Receipts: []installedPackReceipt{
		{Pack: installedPackIdentity{ID: "receipt-scope", Version: "2.0.3"}, Surface: SurfaceAgents, Resources: []ResourceIdentity{{Kind: "notice", ID: "terms"}, {Kind: "skill", ID: "api"}}},
		{Pack: installedPackIdentity{ID: "receipt-scope", Version: "2.0.3"}, Surface: SurfaceClaude, Resources: []ResourceIdentity{{Kind: "asset", ID: "guide"}, {Kind: "notice", ID: "terms"}, {Kind: "skill", ID: "workflow"}}},
	}}

	want := []ResourceIdentity{{Kind: "notice", ID: "terms"}, {Kind: "skill", ID: "api"}}
	if got := projectReceiptResources(lock, "receipt-scope", SurfaceAgents); !reflect.DeepEqual(got, want) {
		t.Fatalf("Agents controlled-check resources = %#v, want %#v", got, want)
	}
}

func TestFacadeControlledCheckRecordsCurrentResultsAndGatesUsability(t *testing.T) {
	pack := controlledCheckTestPack("app")
	state := ActivationState{Intent: ActivationIntent{PackID: pack.ID, Version: pack.Version, Surface: SurfaceAgents, Active: true, Revision: 1, Selection: ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}}, Ownership: []ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: pack.ID, Surface: SurfaceAgents, Fingerprint: "exact"}}}
	observation := controlledCheckTestObservation("agents-v1", "1.2.3")
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{observation}}
	home := t.TempDir()
	facade := NewFacade(Catalog{packs: []Pack{pack}}, WithActivation(&fakeActivationStore{state: state}, map[Surface]SurfaceAdapter{SurfaceAgents: adapter}), WithControlledCheckEvidence(NewFileControlledCheckStore(home)))
	request := ControlledCheckRequest{PackID: pack.ID, Surface: SurfaceAgents, PackyHome: home}
	preview, err := facade.PreviewControlledCheck(context.Background(), request)
	if err != nil {
		t.Fatal(err)
	}
	if preview.CurrentEvidence.State != ControlledCheckUnknown || preview.AdapterVersion != "agents/v2" || preview.HostVersion != "1.2.3" || len(preview.Resources) != 1 || len(preview.Instructions) == 0 {
		t.Fatalf("preview = %#v", preview)
	}
	unknown, err := facade.Status(context.Background(), StatusRequest{PackID: pack.ID, Surface: SurfaceAgents, Resource: "skill:guide", RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if unknown.Focused == nil || unknown.Focused.Readiness.Usable != ReadinessUnknown || unknown.Requirement.Satisfied || !unknown.Entries[0].ControlledCheckActionAvailable || !hasReadinessReason(unknown.Focused.Conditions, ReasonRuntimeUnobservable) {
		t.Fatalf("unknown controlled check did not fail focused strict gate: %#v %#v", unknown.Focused, unknown.Requirement)
	}
	if _, err := facade.RecordControlledCheck(context.Background(), preview, ReadinessTrue); err != nil {
		t.Fatal(err)
	}
	report, err := facade.Status(context.Background(), StatusRequest{PackID: pack.ID, Surface: SurfaceAgents, RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	entry := report.Entries[0]
	if entry.ControlledCheck.State != ControlledCheckCurrent || entry.ControlledCheck.Result != ReadinessTrue || !report.Requirement.Satisfied || entry.Readiness.Usable != ReadinessTrue || entry.ControlledCheckActionAvailable {
		t.Fatalf("positive controlled check did not satisfy strict gate: %#v %#v", entry, report.Requirement)
	}
	focused, err := facade.Status(context.Background(), StatusRequest{PackID: pack.ID, Surface: SurfaceAgents, Resource: "skill:guide", RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if focused.Focused == nil || focused.Focused.Readiness.Usable != ReadinessTrue || !focused.Requirement.Satisfied || !hasReadinessReason(focused.Focused.Conditions, ReasonRuntimeConfirmed) {
		t.Fatalf("positive controlled check did not satisfy focused strict gate: %#v %#v", focused.Focused, focused.Requirement)
	}
	if _, err := facade.RecordControlledCheck(context.Background(), preview, ReadinessFalse); err != nil {
		t.Fatal(err)
	}
	report, err = facade.Status(context.Background(), StatusRequest{PackID: pack.ID, Surface: SurfaceAgents, RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.Entries[0].Readiness.Usable != ReadinessFalse || report.Requirement.Satisfied || !report.Entries[0].ControlledCheckActionAvailable {
		t.Fatalf("negative controlled check did not fail strict gate: %#v %#v", report.Entries[0], report.Requirement)
	}
	focused, err = facade.Status(context.Background(), StatusRequest{PackID: pack.ID, Surface: SurfaceAgents, Resource: "skill:guide", RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if focused.Focused == nil || focused.Focused.Readiness.Usable != ReadinessFalse || focused.Requirement.Satisfied || !hasReadinessReason(focused.Focused.Conditions, ReasonRuntimeRejected) {
		t.Fatalf("negative controlled check did not fail focused strict gate: %#v %#v", focused.Focused, focused.Requirement)
	}
}

func TestFacadeControlledCheckPreviewNormalizesInstructionsForGlobalAndProject(t *testing.T) {
	for _, test := range []struct {
		name         string
		instructions []string
		want         string
	}{
		{name: "adapter instructions", instructions: []string{"  Run the named Pack behavior.  "}, want: "Run the named Pack behavior."},
		{name: "fallback instructions", want: "Verify the selected Pack behavior in agents, then record whether it succeeded."},
	} {
		t.Run(test.name, func(t *testing.T) {
			pack := controlledCheckTestPack("app")
			observation := controlledCheckTestObservation("agents-v1", "1.2.3")
			observation.ControlledCheck.Instructions = test.instructions

			for _, scope := range []ControlledCheckScope{ControlledCheckGlobal, ControlledCheckProject} {
				t.Run(string(scope), func(t *testing.T) {
					home := t.TempDir()
					adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{observation}}
					request := ControlledCheckRequest{PackID: pack.ID, Surface: SurfaceAgents, PackyHome: home, Adapter: adapter}
					var facade Facade
					if scope == ControlledCheckGlobal {
						state := ActivationState{Intent: ActivationIntent{PackID: pack.ID, Version: pack.Version, Surface: SurfaceAgents, Active: true, Revision: 1, Selection: ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}}, Ownership: []ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: pack.ID, Surface: SurfaceAgents, Fingerprint: "exact"}}}
						facade = NewFacade(Catalog{packs: []Pack{pack}}, WithActivation(&fakeActivationStore{state: state}, map[Surface]SurfaceAdapter{SurfaceAgents: adapter}))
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
						facade = NewFacade(Catalog{packs: []Pack{pack}})
						install, err := facade.PreviewProjectInstall(context.Background(), ProjectInstallRequest{PackID: pack.ID, Surface: SurfaceAgents, ProjectRoot: project, PackyHome: home, Selection: ResourceSelection{Mode: SelectionAll}}, adapter)
						if err != nil {
							t.Fatal(err)
						}
						writeControlledCheckProjectInstallation(t, project, install)
					}

					preview, err := facade.PreviewControlledCheck(context.Background(), request)
					if err != nil {
						t.Fatal(err)
					}
					if len(preview.Instructions) != 1 || preview.Instructions[0] != test.want || preview.AdapterVersion != "agents/v2" || preview.HostVersion != "1.2.3" {
						t.Fatalf("preview = %#v", preview)
					}
					validity := preview.ValidityIdentity
					preview.Instructions[0] = "mutated by caller"
					repeated, err := facade.PreviewControlledCheck(context.Background(), request)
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

func TestFacadeControlledCheckRejectsStalePreviewAndReportsStaleEvidence(t *testing.T) {
	pack := controlledCheckTestPack("app")
	state := ActivationState{Intent: ActivationIntent{PackID: pack.ID, Version: pack.Version, Surface: SurfaceAgents, Active: true, Revision: 1, Selection: ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}}, Ownership: []ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: pack.ID, Surface: SurfaceAgents, Fingerprint: "exact"}}}
	ownDrift := controlledCheckTestObservation("agents-v1", "1.2.3")
	ownDrift.Projections[0].ObservedFingerprint = "drifted"
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{ownDrift, controlledCheckTestObservation("agents-v1", "1.2.3")}}
	home := t.TempDir()
	facade := NewFacade(Catalog{packs: []Pack{pack}}, WithActivation(&fakeActivationStore{state: state}, map[Surface]SurfaceAdapter{SurfaceAgents: adapter}), WithControlledCheckEvidence(NewFileControlledCheckStore(home)))
	preview, err := facade.PreviewControlledCheck(context.Background(), ControlledCheckRequest{PackID: pack.ID, Surface: SurfaceAgents, PackyHome: home})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := facade.RecordControlledCheck(context.Background(), preview, ReadinessTrue); err == nil || !strings.Contains(err.Error(), "stale") {
		t.Fatalf("stale preview error = %v", err)
	}
	// Record a current identity, then make only the host identity stale.
	adapter.observations = []SurfaceInspection{controlledCheckTestObservation("agents-v2", "1.2.3")}
	preview, err = facade.PreviewControlledCheck(context.Background(), ControlledCheckRequest{PackID: pack.ID, Surface: SurfaceAgents, PackyHome: home})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := facade.RecordControlledCheck(context.Background(), preview, ReadinessTrue); err != nil {
		t.Fatal(err)
	}
	adapter.observations = []SurfaceInspection{controlledCheckTestObservation("agents-v2", "1.2.4")}
	report, err := facade.Status(context.Background(), StatusRequest{PackID: pack.ID, Surface: SurfaceAgents, RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if report.Entries[0].ControlledCheck.State != ControlledCheckStale || report.Entries[0].Readiness.Usable != ReadinessUnknown || report.Requirement.Satisfied || !report.Entries[0].ControlledCheckActionAvailable || !hasReadinessReason(report.Entries[0].Conditions, ReasonRuntimeCheckStale) {
		t.Fatalf("stale controlled check = %#v", report.Entries[0])
	}
	focused, err := facade.Status(context.Background(), StatusRequest{PackID: pack.ID, Surface: SurfaceAgents, Resource: "skill:guide", RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if focused.Focused == nil || focused.Focused.Readiness.Usable != ReadinessUnknown || focused.Requirement.Satisfied || !hasReadinessReason(focused.Focused.Conditions, ReasonRuntimeCheckStale) {
		t.Fatalf("stale controlled check did not fail focused strict gate: %#v %#v", focused.Focused, focused.Requirement)
	}
}

func TestFacadeControlledCheckActionRequiresConfiguredRuntimeObligation(t *testing.T) {
	for _, test := range []struct {
		name        string
		obligations []ReadinessObligation
		configured  bool
	}{
		{name: "no runtime obligation", obligations: []ReadinessObligation{ReadinessSurfaceAuthorization}, configured: true},
		{name: "projection not configured", obligations: []ReadinessObligation{ReadinessSurfaceAuthorization, ReadinessRuntimeUsability}, configured: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			pack := controlledCheckTestPack("app")
			pack.ReadinessObligations = test.obligations
			state := ActivationState{Intent: ActivationIntent{PackID: pack.ID, Version: pack.Version, Surface: SurfaceAgents, Active: true, Revision: 1, Selection: ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}}, Ownership: []ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: pack.ID, Surface: SurfaceAgents, Fingerprint: "exact"}}}
			observation := controlledCheckTestObservation("agents-v1", "1.2.3")
			if !test.configured {
				observation.Projections[0].Exists = false
				observation.Projections[0].ObservedFingerprint = ""
			}
			facade := NewFacade(Catalog{packs: []Pack{pack}}, WithActivation(&fakeActivationStore{state: state}, map[Surface]SurfaceAdapter{SurfaceAgents: &fakeSurfaceAdapter{observations: []SurfaceInspection{observation}}}))
			report, err := facade.Status(context.Background(), StatusRequest{PackID: pack.ID, Surface: SurfaceAgents})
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
	base := ControlledCheckIdentity{Pack: "first", PackVersion: "1.0.0", Scope: ControlledCheckGlobal, Surface: SurfaceAgents, Resources: []ResourceIdentity{{Kind: "skill", ID: "guide"}}, ProjectionRevision: "projection-v1", AdapterVersion: "agents/v2", HostVersion: "1.2.3"}
	if _, err := store.Record(context.Background(), base, ReadinessTrue, time.Date(2026, 8, 9, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	for name, changed := range map[string]ControlledCheckIdentity{
		"version":    {Pack: base.Pack, PackVersion: "2.0.0", Scope: base.Scope, Surface: base.Surface, Resources: base.Resources, ProjectionRevision: base.ProjectionRevision, AdapterVersion: base.AdapterVersion, HostVersion: base.HostVersion},
		"resources":  {Pack: base.Pack, PackVersion: base.PackVersion, Scope: base.Scope, Surface: base.Surface, Resources: []ResourceIdentity{{Kind: "skill", ID: "other"}}, ProjectionRevision: base.ProjectionRevision, AdapterVersion: base.AdapterVersion, HostVersion: base.HostVersion},
		"projection": {Pack: base.Pack, PackVersion: base.PackVersion, Scope: base.Scope, Surface: base.Surface, Resources: base.Resources, ProjectionRevision: "projection-v2", AdapterVersion: base.AdapterVersion, HostVersion: base.HostVersion},
		"adapter":    {Pack: base.Pack, PackVersion: base.PackVersion, Scope: base.Scope, Surface: base.Surface, Resources: base.Resources, ProjectionRevision: base.ProjectionRevision, AdapterVersion: "agents/v3", HostVersion: base.HostVersion},
		"host":       {Pack: base.Pack, PackVersion: base.PackVersion, Scope: base.Scope, Surface: base.Surface, Resources: base.Resources, ProjectionRevision: base.ProjectionRevision, AdapterVersion: base.AdapterVersion, HostVersion: "1.2.4"},
	} {
		t.Run(name, func(t *testing.T) {
			status, err := store.Status(context.Background(), changed)
			if err != nil || status.State != ControlledCheckStale {
				t.Fatalf("status = %#v, %v", status, err)
			}
		})
	}
	secondPack := base
	secondPack.Pack = "second"
	status, err := store.Status(context.Background(), secondPack)
	if err != nil || status.State != ControlledCheckUnknown {
		t.Fatalf("evidence crossed synthetic Pack identities: %#v, %v", status, err)
	}
	project := base
	project.Scope, project.ProjectDigest = ControlledCheckProject, strings.Repeat("a", 64)
	status, err = store.Status(context.Background(), project)
	if err != nil || status.State != ControlledCheckUnknown {
		t.Fatalf("project evidence leaked from global state: %#v, %v", status, err)
	}
}

func TestFileControlledCheckStoreRejectsUnknownJSONFields(t *testing.T) {
	home := t.TempDir()
	if err := os.WriteFile(filepath.Join(home, "controlled-checks.json"), []byte(`{"schema_version":1,"entries":[],"secret":"no"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := NewFileControlledCheckStore(home).Status(context.Background(), ControlledCheckIdentity{Pack: "app", PackVersion: "1.0.0", Scope: ControlledCheckGlobal, Surface: SurfaceAgents, Resources: []ResourceIdentity{}, ProjectionRevision: "v1", AdapterVersion: "a", HostVersion: "h"})
	if err == nil || !strings.Contains(err.Error(), "unknown field") {
		t.Fatalf("error = %v", err)
	}
}

func controlledCheckTestPack(id string) Pack {
	return Pack{ID: id, Version: "1.0.0", Surfaces: []Surface{SurfaceAgents}, ReadinessObligations: []ReadinessObligation{ReadinessRuntimeUsability, ReadinessSurfaceAuthorization}, Resources: []Resource{{Kind: "skill", ID: "guide", Source: "guide", Description: "Guide", Requires: []string{}, Conflicts: []string{}, Bindings: testCapabilityBindings("guide"), SurfaceExclusions: []SurfaceExclusion{}}}, Contract: Contract{OptionalModes: []OptionalMode{}}}
}

func controlledCheckTestObservation(revision, host string) SurfaceInspection {
	return SurfaceInspection{Revision: revision, ControlledCheck: ControlledCheckDescriptor{AdapterVersion: "agents/v2", HostVersion: host, Instructions: []string{"Run the named Pack behavior."}}, Projections: []ObservedProjection{{ID: "skill:guide", Exists: true, ObservedFingerprint: "exact", DesiredFingerprint: "exact", Action: ProjectionAction{ID: "skill:guide", Target: "/tmp/guide", FileMode: 0o644}}}, Readiness: ReadinessObservation{AuthorizationObserved: true, Authorized: true, UsabilityObserved: false}}
}

func writeControlledCheckProjectInstallation(t *testing.T, project string, preview JSONProjectInstallPreview) {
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

func hasReadinessReason(conditions []ReadinessCondition, reason ReadinessReason) bool {
	for _, condition := range conditions {
		if condition.Reason == reason {
			return true
		}
	}
	return false
}

func TestFacadeControlledCheckRecordsAtTheFacadeClock(t *testing.T) {
	pack := controlledCheckTestPack("app")
	state := ActivationState{Intent: ActivationIntent{PackID: pack.ID, Version: pack.Version, Surface: SurfaceAgents, Active: true, Revision: 1, Selection: ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}}, Ownership: []ProjectionOwnership{{ID: "skill:guide", ProjectionID: "skill:guide", PackID: pack.ID, Surface: SurfaceAgents, Fingerprint: "exact"}}}
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{controlledCheckTestObservation("agents-v1", "1.2.3")}}
	home := t.TempDir()
	clock := func() time.Time { return time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC) }
	facade := NewFacade(Catalog{packs: []Pack{pack}}, WithClock(clock), WithActivation(&fakeActivationStore{state: state}, map[Surface]SurfaceAdapter{SurfaceAgents: adapter}), WithControlledCheckEvidence(NewFileControlledCheckStore(home)))
	preview, err := facade.PreviewControlledCheck(context.Background(), ControlledCheckRequest{PackID: pack.ID, Surface: SurfaceAgents, PackyHome: home})
	if err != nil {
		t.Fatal(err)
	}
	recorded, err := facade.RecordControlledCheck(context.Background(), preview, ReadinessTrue)
	if err != nil {
		t.Fatal(err)
	}
	if recorded.ObservedAt != "2026-12-01T00:00:00Z" {
		t.Fatalf("controlled check observed_at = %q, want the facade clock", recorded.ObservedAt)
	}
}

type alwaysCurrentPositiveEvidence struct{}

func (alwaysCurrentPositiveEvidence) Status(_ context.Context, identity ControlledCheckIdentity) (ControlledCheckStatus, error) {
	return ControlledCheckStatus{State: ControlledCheckCurrent, Result: ReadinessTrue, ObservedAt: "2026-01-01T00:00:00Z", ValidityIdentity: controlledCheckValidity(identity)}, nil
}

func (alwaysCurrentPositiveEvidence) Record(context.Context, ControlledCheckIdentity, ReadinessValue, time.Time) (ControlledCheckStatus, error) {
	return ControlledCheckStatus{}, errors.New("unexpected record")
}

func TestFacadeControlledCheckRequiresAnActivePackAndItsEvidenceCannotMakeAnInactivePackUsable(t *testing.T) {
	pack := controlledCheckTestPack("app")
	state := ActivationState{Intent: ActivationIntent{PackID: pack.ID, Version: pack.Version, Surface: SurfaceAgents, Active: false, Revision: 2, Selection: ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}}}
	adapter := &fakeSurfaceAdapter{observations: []SurfaceInspection{controlledCheckTestObservation("agents-v1", "1.2.3")}}
	facade := NewFacade(Catalog{packs: []Pack{pack}}, WithActivation(&fakeActivationStore{state: state}, map[Surface]SurfaceAdapter{SurfaceAgents: adapter}), WithControlledCheckEvidence(alwaysCurrentPositiveEvidence{}))
	_, err := facade.PreviewControlledCheck(context.Background(), ControlledCheckRequest{PackID: pack.ID, Surface: SurfaceAgents, PackyHome: t.TempDir()})
	if failurecode.Of(err) != failurecode.NotInstalled || !strings.Contains(err.Error(), "packy activate app --surface agents") {
		t.Fatalf("inactive Pack preview error = %v", err)
	}
	report, err := facade.Status(context.Background(), StatusRequest{PackID: pack.ID, Surface: SurfaceAgents, RequireUsable: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Entries) != 1 || report.Requirement.Satisfied || report.Entries[0].Readiness.Configured == ReadinessTrue {
		t.Fatalf("current positive evidence made an inactive Pack usable: %#v %#v", report.Entries[0].Readiness, report.Requirement)
	}
}
