package capabilitypack

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCollisionRemediationSelectsOtherRootsWhenTheAliasIsTaken(t *testing.T) {
	skills := t.TempDir()
	if err := os.MkdirAll(filepath.Join(skills, "app-guide"), 0o755); err != nil {
		t.Fatal(err)
	}
	pack := Pack{ID: "app", Version: "1.0.0", Surfaces: []Surface{SurfaceAgents}, Resources: []Resource{
		{Kind: "skill", ID: "guide", Source: "guide", Bindings: testCapabilityBindings("guide")},
		{Kind: "skill", ID: "notes", Source: "notes", Bindings: testCapabilityBindings("notes")},
	}}
	colliding := map[ResourceIdentity]string{{Kind: "skill", ID: "guide"}: filepath.Join(skills, "guide")}
	all := ResourceSelection{Mode: SelectionAll, Roots: []ResourceIdentity{}}
	remediation, ok := newCollisionRemediation("install", pack, SurfaceAgents, all, nil, colliding)
	if want := "packy install app --surface agents --resource skill:notes"; !ok || remediation.Command != want {
		t.Fatalf("remediation = %+v, %v; want %q", remediation, ok, want)
	}
	if err := os.Remove(filepath.Join(skills, "app-guide")); err != nil {
		t.Fatal(err)
	}
	remediation, ok = newCollisionRemediation("install", pack, SurfaceAgents, all, nil, colliding)
	if want := "packy install app --surface agents --alias skill:guide=app-guide"; !ok || remediation.Command != want {
		t.Fatalf("remediation = %+v, %v; want %q", remediation, ok, want)
	}
}
