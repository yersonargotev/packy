package lifecycle

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
)

func TestCollisionRemediationSelectsOtherRootsWhenTheAliasIsTaken(t *testing.T) {
	skills := t.TempDir()
	if err := os.MkdirAll(filepath.Join(skills, "app-guide"), 0o755); err != nil {
		t.Fatal(err)
	}
	p := pack.Pack{ID: "app", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, Resources: []pack.Resource{
		{Kind: "skill", ID: "guide", Source: "guide", Bindings: testCapabilityBindings("guide")},
		{Kind: "skill", ID: "notes", Source: "notes", Bindings: testCapabilityBindings("notes")},
	}}
	colliding := map[pack.ResourceIdentity]string{{Kind: "skill", ID: "guide"}: filepath.Join(skills, "guide")}
	all := pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}
	remediation, ok := newCollisionRemediation("install", p, pack.SurfaceAgents, all, nil, colliding)
	if want := "packy install app --surface agents --resource skill:notes"; !ok || remediation.Command != want {
		t.Fatalf("remediation = %+v, %v; want %q", remediation, ok, want)
	}
	if err := os.Remove(filepath.Join(skills, "app-guide")); err != nil {
		t.Fatal(err)
	}
	remediation, ok = newCollisionRemediation("install", p, pack.SurfaceAgents, all, nil, colliding)
	if want := "packy install app --surface agents --alias skill:guide=app-guide"; !ok || remediation.Command != want {
		t.Fatalf("remediation = %+v, %v; want %q", remediation, ok, want)
	}
}
