package lifecycle

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/pack"
)

func TestIssue1065ProjectStatusFreshnessUsesInjectedClockWithoutCatalog(t *testing.T) {
	observedAt := time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
	project, packyHome := t.TempDir(), filepath.Join(t.TempDir(), ".packy")
	installed := pack.Pack{
		ID: "installed", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents},
		ReadinessObligations: []pack.ReadinessObligation{pack.ReadinessRuntimeUsability, pack.ReadinessSurfaceAuthorization}, Requires: pack.Requirements{Tools: []string{}},
		Resources: []pack.Resource{{Kind: "skill", ID: "guide", Source: "guide", Description: "Guide", Requires: []string{}, Conflicts: []string{}, Bindings: testCapabilityBindings("guide"), SurfaceExclusions: []pack.SurfaceExclusion{}}},
		Contract:  pack.Contract{OptionalModes: []pack.OptionalMode{}},
	}
	adapter := &syntheticRequirementAdapter{target: filepath.Join(project, ".agents", "skills", "guide")}
	preview, err := PreviewProjectInstall(context.Background(), Deps{Catalog: pack.Catalog{Packs: []pack.Pack{installed}}}, ProjectInstallRequest{
		PackID: installed.ID, Surface: pack.SurfaceAgents, ProjectRoot: project, PackyHome: packyHome, Selection: pack.ResourceSelection{Mode: pack.SelectionAll},
	}, adapter)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := marshalProjectManifest(preview.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := marshalProjectLock(preview.Lock)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string][]byte{"packy.json": manifest, "packy.lock.json": lock, "PACKY-NOTICES.md": []byte(preview.noticeContent)} {
		if err := os.WriteFile(filepath.Join(project, name), content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	adapter.applied = true
	saveIssue797Orphan(t, packyHome, project, "orphan", pack.SurfaceClaude)
	absentProject := t.TempDir()

	offline := Deps{Catalog: pack.Catalog{}, Clock: func() time.Time { return observedAt }}
	for _, test := range []struct {
		name    string
		request ProjectStatusRequest
		want    map[ProjectInstallationState]int
	}{
		{name: "installed and orphaned", request: ProjectStatusRequest{ProjectRoot: project, PackyHome: packyHome, Adapters: map[pack.Surface]SurfaceAdapter{pack.SurfaceAgents: adapter}}, want: map[ProjectInstallationState]int{ProjectInstallationInstalled: 1, ProjectInstallationAbsent: 1}},
		{name: "absent", request: ProjectStatusRequest{ProjectRoot: absentProject, PackyHome: packyHome, PackID: installed.ID, Surface: pack.SurfaceAgents}, want: map[ProjectInstallationState]int{ProjectInstallationAbsent: 1}},
	} {
		t.Run(test.name, func(t *testing.T) {
			report, err := ProjectStatus(context.Background(), offline, test.request)
			if err != nil {
				t.Fatal(err)
			}
			got := map[ProjectInstallationState]int{}
			for _, status := range report.Packs {
				got[status.Installation]++
				if len(status.Conditions) == 0 {
					t.Fatalf("%s/%s reports no readiness conditions", status.Pack.ID, status.Surface)
				}
				for _, condition := range status.Conditions {
					if condition.Freshness.ObservedAt != observedAt.Format(time.RFC3339) {
						t.Errorf("%s/%s (%s, runtime %s) %s observed_at = %q, want %q", status.Pack.ID, status.Surface, status.Installation, status.Runtime, condition.Type, condition.Freshness.ObservedAt, observedAt.Format(time.RFC3339))
					}
				}
			}
			if len(got) != len(test.want) {
				t.Fatalf("installation states = %v, want %v", got, test.want)
			}
			for state, count := range test.want {
				if got[state] != count {
					t.Fatalf("installation states = %v, want %v", got, test.want)
				}
			}
		})
	}
}
