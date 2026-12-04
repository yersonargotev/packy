package lifecycle

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestLifecyclePlanDisclosesAndSealsCatalogTrust(t *testing.T) {
	ctx := context.Background()
	ref := testAcmeRef("c")
	p := pack.Pack{ID: "app", Version: "1.0.0", CatalogRef: ref, Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide.md", Bindings: testCapabilityBindings("guide")}}}
	store := receipt.NewFileActivationStore(filepath.Join(t.TempDir(), "packs.json"))
	deps := func(trust string) Deps {
		return Deps{Catalog: pack.Catalog{Snapshots: []pack.SelectedSnapshot{{Ref: testCatalogRef("a"), Trust: "attested"}, {Ref: ref, Trust: trust}}, Packs: []pack.Pack{p}}, Receipts: store, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: &fakeSurfaceAdapter{}}}
	}
	attested, accessControlled := deps("attested"), deps("access-controlled")
	attestedPlan, err := Preview(ctx, attested, ActivationRequest{PackID: "app", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	accessControlledPlan, err := Preview(ctx, accessControlled, ActivationRequest{PackID: "app", Surface: pack.SurfaceAgents})
	if err != nil {
		t.Fatal(err)
	}
	for plan, want := range map[*ReconciliationPlan]string{&attestedPlan: "attested", &accessControlledPlan: "access-controlled"} {
		if got := plan.Catalog(); got == nil || *got != (pack.CatalogDisclosure{Repository: "acme/packs", Trust: want}) {
			t.Fatalf("plan catalog = %+v, want acme/packs (%s)", got, want)
		}
	}
	if attestedPlan.Digest() == accessControlledPlan.Digest() {
		t.Fatal("the plan digest does not change with the catalog trust policy")
	}
	_, err = Apply(ctx, accessControlled, ApplyRequest{Plan: attestedPlan, Approvals: []Consent{attestedPlan.Approve(ConsentReversibleLocal)}})
	if !errors.As(err, new(receipt.StalePlanError)) || !strings.Contains(err.Error(), "catalog trust policy changed after Preview") {
		t.Fatalf("Apply after the catalog trust policy changed = %v, want a stale plan", err)
	}
}

func TestCatalogDisclosureNeedsARegisteredCatalog(t *testing.T) {
	ref := testAcmeRef("c")
	catalog := pack.Catalog{Snapshots: []pack.SelectedSnapshot{{Ref: ref, Trust: "access-controlled"}, {Root: "in-place"}}}
	if got := catalog.Disclosure(ref); got == nil || *got != (pack.CatalogDisclosure{Repository: "acme/packs", Trust: "access-controlled"}) {
		t.Fatalf("Disclosure(acme/packs) = %+v", got)
	}
	for _, other := range []pack.CatalogRef{{}, {Repository: "gone/packs", Commit: ref.Commit}} {
		if got := catalog.Disclosure(other); got != nil {
			t.Fatalf("Disclosure(%+v) = %+v, want nil", other, got)
		}
	}
}

func TestProjectInstallPreviewDisclosesAndSealsCatalogTrust(t *testing.T) {
	ctx := context.Background()
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	ref := testAcmeRef("c")
	p := pack.Pack{
		ID: "app", Version: "1.0.0", CatalogRef: ref, Surfaces: []pack.Surface{pack.SurfaceAgents},
		ReadinessObligations: []pack.ReadinessObligation{}, Requires: pack.Requirements{Tools: []string{}}, Resources: []pack.Resource{}, Contract: pack.Contract{OptionalModes: []pack.OptionalMode{}},
	}
	adapter := &fakeSurfaceAdapter{}
	preview := func(deps Deps) ProjectInstallPlan {
		t.Helper()
		report, err := PreviewProjectInstall(ctx, deps, ProjectInstallRequest{PackID: p.ID, Surface: pack.SurfaceAgents, ProjectRoot: project, PackyHome: packyHome, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}}, adapter)
		if err != nil || report.Disposition != ProjectInstallPreviewable {
			t.Fatalf("project install preview = %#v, %v", report, err)
		}
		return report
	}
	deps := func(trust string) Deps {
		return Deps{Catalog: pack.Catalog{Snapshots: []pack.SelectedSnapshot{{Ref: ref, Trust: trust}}, Packs: []pack.Pack{p}}}
	}
	attested, accessControlled := deps("attested"), deps("access-controlled")
	attestedPreview, accessControlledPreview := preview(attested), preview(accessControlled)
	for report, want := range map[*ProjectInstallPlan]string{&attestedPreview: "attested", &accessControlledPreview: "access-controlled"} {
		if report.Catalog == nil || *report.Catalog != (pack.CatalogDisclosure{Repository: "acme/packs", Trust: want}) {
			t.Fatalf("project install preview catalog = %+v, want acme/packs (%s)", report.Catalog, want)
		}
	}
	if attestedPreview.Observation == accessControlledPreview.Observation {
		t.Fatal("the project install preview seal does not change with the catalog trust policy")
	}
}
