package agents

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestReceiptInspectionPreservesAppliedEvidenceWithoutHistoricalSource(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "bundle")
	if err := os.MkdirAll(bundle, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bundle, "guide.md"), []byte("historical guidance\n"), 0600); err != nil {
		t.Fatal(err)
	}
	adapter := NewSurfaceAdapter(bundle, filepath.Join(root, "skills"), filepath.Join(root, "roles"), "")
	desired := pack.Pack{ID: "old", Resources: []pack.Resource{{Kind: "agent", ID: "guide", Source: "guide.md", Bindings: []pack.Binding{{Surface: pack.SurfaceAgents, Projection: "agent", Name: "guide", ClientProjection: &pack.ClientProjection{Client: "codex", Scopes: []string{"global"}}}}}}}
	observed, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, Desired: desired, Client: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	var actions []lifecycle.ProjectionAction
	var owners []receipt.ProjectionOwnership
	for _, p := range observed.Projections {
		actions = append(actions, p.Action)
		owners = append(owners, receipt.ProjectionOwnership{ID: p.ID, Target: p.Action.Target, Fingerprint: p.DesiredFingerprint, PackID: "old", Surface: pack.SurfaceAgents})
	}
	if err := adapter.ApplyProjections(context.Background(), actions); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(bundle); err != nil {
		t.Fatal(err)
	}
	inspection, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, ReceiptOwnership: owners})
	if err != nil {
		t.Fatal(err)
	}
	if len(inspection.Projections) != len(owners) || inspection.Readiness.AuthorizationObserved {
		t.Fatalf("receipt inspection = %#v", inspection)
	}
	for _, p := range inspection.Projections {
		if !p.Exists || p.Goal != lifecycle.ProjectionPresent || p.DesiredFingerprint != p.ObservedFingerprint || p.Action.Content != "" || p.Action.Mode != "" {
			t.Fatalf("receipt projection = %#v", p)
		}
	}
	target := owners[0].Target
	if err := os.WriteFile(target, []byte("changed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	drifted, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, ReceiptOwnership: owners})
	if err != nil {
		t.Fatal(err)
	}
	if drifted.Projections[0].ObservedFingerprint == owners[0].Fingerprint {
		t.Fatal("drift was hidden")
	}
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	missing, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, ReceiptOwnership: owners})
	if err != nil {
		t.Fatal(err)
	}
	if missing.Projections[0].Exists {
		t.Fatal("missing projection was hidden")
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatalf("inspection wrote target: %v", err)
	}
}

func TestReceiptInspectionRejectsInvalidOwnership(t *testing.T) {
	root := t.TempDir()
	bundle := filepath.Join(root, "unavailable")
	adapter := NewSurfaceAdapter(bundle, filepath.Join(root, "skills"), filepath.Join(root, "roles"), "")
	_, target, _, err := adapter.receiptTarget("agent:guide")
	if err != nil {
		t.Fatal(err)
	}
	valid := receipt.ProjectionOwnership{ID: "agent:guide", Target: target, Fingerprint: "recorded", PackID: "old", Surface: pack.SurfaceAgents}
	for _, test := range []struct {
		name   string
		mutate func(*receipt.ProjectionOwnership)
	}{
		{"unknown", func(o *receipt.ProjectionOwnership) { o.ID = "unknown:guide" }},
		{"traversal", func(o *receipt.ProjectionOwnership) { o.ID = "skill:../outside" }},
		{"target", func(o *receipt.ProjectionOwnership) { o.Target = filepath.Join(root, "outside") }},
		{"surface", func(o *receipt.ProjectionOwnership) { o.Surface = pack.SurfaceClaude }},
		{"fingerprint", func(o *receipt.ProjectionOwnership) { o.Fingerprint = "" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			owner := valid
			test.mutate(&owner)
			if _, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, ReceiptOwnership: []receipt.ProjectionOwnership{owner}}); err == nil {
				t.Fatal("invalid receipt accepted")
			}
		})
	}
	if _, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, ReceiptOwnership: []receipt.ProjectionOwnership{valid, valid}}); err == nil {
		t.Fatal("duplicate receipt accepted")
	}
	outside := filepath.Join(root, "outside")
	if err := os.WriteFile(outside, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, target); err != nil {
		t.Fatal(err)
	}
	if _, err := adapter.InspectSurface(context.Background(), lifecycle.SurfaceTransition{ObservedAt: testObservedAt, ReceiptOwnership: []receipt.ProjectionOwnership{valid}}); err == nil {
		t.Fatal("symlink file accepted")
	}
}
