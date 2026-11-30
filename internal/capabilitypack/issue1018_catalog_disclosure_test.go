package capabilitypack

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestLifecyclePlanDisclosesAndSealsCatalogTrust(t *testing.T) {
	ctx := context.Background()
	ref := testAcmeRef("c")
	pack := Pack{ID: "app", Version: "1.0.0", CatalogRef: ref, Surfaces: []Surface{SurfaceAgents}, Resources: []Resource{{Kind: "skill", ID: "guide", Source: "guide.md", Bindings: testCapabilityBindings("guide")}}}
	store := NewFileActivationStore(filepath.Join(t.TempDir(), "packs.json"))
	facade := func(trust string) Facade {
		return NewFacade(Catalog{snapshots: []SelectedSnapshot{{Ref: testCatalogRef("a"), Trust: "attested"}, {Ref: ref, Trust: trust}}, packs: []Pack{pack}}, WithActivation(store, map[Surface]SurfaceAdapter{SurfaceAgents: &fakeSurfaceAdapter{}}))
	}
	attested, accessControlled := facade("attested"), facade("access-controlled")
	attestedPlan, err := attested.Preview(ctx, ActivationRequest{PackID: "app", Surface: SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	accessControlledPlan, err := accessControlled.Preview(ctx, ActivationRequest{PackID: "app", Surface: SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	for plan, want := range map[*ReconciliationPlan]string{&attestedPlan: "attested", &accessControlledPlan: "access-controlled"} {
		if got := plan.JSONReport(true).Catalog; got == nil || *got != (CatalogDisclosure{Repository: "acme/packs", Trust: want}) {
			t.Fatalf("plan catalog = %+v, want acme/packs (%s)", got, want)
		}
	}
	if attestedPlan.Digest() == accessControlledPlan.Digest() {
		t.Fatal("the plan digest does not change with the catalog trust policy")
	}
	_, err = accessControlled.Apply(ctx, ApplyRequest{Plan: attestedPlan, Approvals: []ApprovalReceipt{accessControlled.Approve(attestedPlan, ConsentReversibleLocal)}})
	if !errors.As(err, new(StalePlanError)) || !strings.Contains(err.Error(), "catalog trust policy changed after Preview") {
		t.Fatalf("Apply after the catalog trust policy changed = %v, want a stale plan", err)
	}
}

func TestCatalogDisclosureNeedsARegisteredCatalog(t *testing.T) {
	ref := testAcmeRef("c")
	catalog := Catalog{snapshots: []SelectedSnapshot{{Ref: ref, Trust: "access-controlled"}, {Root: "in-place"}}}
	if got := catalog.Disclosure(ref); got == nil || *got != (CatalogDisclosure{Repository: "acme/packs", Trust: "access-controlled"}) {
		t.Fatalf("Disclosure(acme/packs) = %+v", got)
	}
	for _, other := range []CatalogRef{{}, {Repository: "gone/packs", Commit: ref.Commit}} {
		if got := catalog.Disclosure(other); got != nil {
			t.Fatalf("Disclosure(%+v) = %+v, want nil", other, got)
		}
	}
}

func TestProjectInstallPreviewDisclosesAndSealsCatalogTrust(t *testing.T) {
	ctx := context.Background()
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	ref := testAcmeRef("c")
	pack := Pack{
		ID: "app", Version: "1.0.0", CatalogRef: ref, Surfaces: []Surface{SurfaceAgents},
		ReadinessObligations: []ReadinessObligation{}, Requires: Requirements{Tools: []string{}}, Resources: []Resource{}, Contract: Contract{OptionalModes: []OptionalMode{}},
	}
	adapter := &fakeSurfaceAdapter{}
	preview := func(facade Facade) JSONProjectInstallPreview {
		t.Helper()
		report, err := facade.PreviewProjectInstall(ctx, ProjectInstallRequest{PackID: pack.ID, Surface: SurfaceAgents, ProjectRoot: project, PackyHome: packyHome, Selection: ResourceSelection{Mode: SelectionAll}}, adapter)
		if err != nil || report.Disposition != ProjectInstallPreviewable {
			t.Fatalf("project install preview = %#v, %v", report, err)
		}
		return report
	}
	facade := func(trust string) Facade {
		return NewFacade(Catalog{snapshots: []SelectedSnapshot{{Ref: ref, Trust: trust}}, packs: []Pack{pack}})
	}
	attested, accessControlled := facade("attested"), facade("access-controlled")
	attestedPreview, accessControlledPreview := preview(attested), preview(accessControlled)
	for report, want := range map[*JSONProjectInstallPreview]string{&attestedPreview: "attested", &accessControlledPreview: "access-controlled"} {
		if report.Catalog == nil || *report.Catalog != (CatalogDisclosure{Repository: "acme/packs", Trust: want}) {
			t.Fatalf("project install preview catalog = %+v, want acme/packs (%s)", report.Catalog, want)
		}
	}
	if attestedPreview.Observation == accessControlledPreview.Observation {
		t.Fatal("the project install preview seal does not change with the catalog trust policy")
	}
	freshness, err := accessControlled.CheckProjectInstallFreshness(ctx, attestedPreview, adapter)
	if err != nil || freshness.Disposition != ProjectInstallBlocked || len(freshness.Blockers) != 1 || freshness.Blockers[0].Code != "stale_observation" {
		t.Fatalf("freshness after the catalog trust policy changed = %+v, %v", freshness, err)
	}
}
