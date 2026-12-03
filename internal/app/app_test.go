package app

import (
	"context"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/cataloglayout"
	"github.com/yersonargotev/packy/internal/catalogstore"
)

func TestSnapshotCatalogRefUsesTheCanonicalRepository(t *testing.T) {
	commit := strings.Repeat("a", 40)
	ref, err := SnapshotCatalogRef(catalogstore.Snapshot{Commit: commit, Index: cataloglayout.CatalogSnapshotIndex{Source: cataloglayout.CatalogSnapshotSource{Repository: "YersonArgotev/Packy-Catalog", Commit: commit}}})
	if err != nil || ref.Repository != "yersonargotev/packy-catalog" || ref.Commit != commit {
		t.Fatalf("SnapshotCatalogRef() = %+v, %v; want yersonargotev/packy-catalog@%s", ref, err, commit)
	}
}

type versionOutputRunner struct{ output string }

func (r versionOutputRunner) LookPath(name string) (string, error)         { return "/bin/" + name, nil }
func (r versionOutputRunner) Run(context.Context, string, ...string) error { return nil }
func (r versionOutputRunner) RunOutput(context.Context, string, ...string) (string, string, int, error) {
	return r.output, "", 0, nil
}

func TestObservableSurfaceVersionUsesSanitizedHostVersion(t *testing.T) {
	if got := observableSurfaceVersion(context.Background(), versionOutputRunner{output: "agents-cli 2.4.1\n"}, "agents"); got != "agents/2.4.1" {
		t.Fatalf("host version = %q", got)
	}
	if got := observableSurfaceVersion(context.Background(), versionOutputRunner{output: "TOKEN=secret"}, "agents"); got != "unobservable" {
		t.Fatalf("secret-shaped host output = %q", got)
	}
	if got := observableSurfaceVersion(context.Background(), versionOutputRunner{output: "/Users/alice/agents build"}, "agents"); got != "unobservable" {
		t.Fatalf("path-shaped host output = %q", got)
	}
}
