package lifecycle

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

func TestProjectNoticesTreatADanglingLinkAsMissingAndADirectoryAsAnError(t *testing.T) {
	for _, test := range []struct {
		name     string
		place    func(path string) error
		readable bool
	}{
		{name: "dangling link", place: func(path string) error { return os.Symlink("missing", path) }, readable: true},
		{name: "directory", place: func(path string) error { return os.Mkdir(path, 0o755) }},
	} {
		t.Run(test.name, func(t *testing.T) {
			root := t.TempDir()
			if err := test.place(filepath.Join(root, "PACKY-NOTICES.md")); err != nil {
				t.Fatal(err)
			}
			preview := ProjectInstallPlan{projectRoot: root, Pack: ProjectManifestPack{ID: "synthetic", Version: "1.0.0"}, Surface: pack.SurfaceAgents, Notices: ProjectNoticesProposal{Path: "PACKY-NOTICES.md"}}
			_, _, before, _, blockers, err := planProjectNotices(projectcontract.Files{}, preview, false, false, "")
			if test.readable && (err != nil || before != "missing" || len(blockers) != 0) {
				t.Fatalf("install notices plan = before %q, blockers %#v, %v; want a missing target", before, blockers, err)
			}
			if !test.readable && err == nil {
				t.Fatalf("install notices plan over a directory = before %q, blockers %#v; want an error", before, blockers)
			}
			_, blockers, err = planProjectNoticeRemoval(projectcontract.Files{}, root, ProjectManifestPack{ID: "synthetic", Surfaces: []pack.Surface{pack.SurfaceAgents}}, pack.SurfaceAgents, ProjectLockProposal{})
			if want := (ProjectInstallBlocker{Code: "project_drift", Target: "PACKY-NOTICES.md", Detail: "the mandatory project notice contribution is missing", Remediation: "restore the exact locked notice contribution before uninstalling"}); test.readable && (err != nil || len(blockers) != 1 || blockers[0] != want) {
				t.Fatalf("uninstall notices plan = %#v, %v; want the missing contribution blocker", blockers, err)
			}
			if !test.readable && err == nil {
				t.Fatalf("uninstall notices plan over a directory = %#v; want an error", blockers)
			}
		})
	}
}
