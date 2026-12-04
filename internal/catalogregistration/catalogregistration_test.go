package catalogregistration_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/cataloglayout"
	"github.com/yersonargotev/packy/internal/catalogregistration"
	"github.com/yersonargotev/packy/internal/catalogstore"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

const official, acme = "yersonargotev/packy-catalog", "acme/packs"

var (
	a, b, c, d = strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40)
	settled    = time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC)
)

// source serves the release of each catalog commit and acquires the latest
// commit of a catalog unless it fails.
type source struct {
	latest   map[string]string
	releases map[string]catalogstore.Release
	failures map[string]error
}

func (s *source) Release(_ context.Context, registration catalogstore.Registration, commit string) (catalogstore.Release, error) {
	repository := registration.Repository.String()
	if err := s.failures[repository]; err != nil {
		return catalogstore.Release{}, err
	}
	if commit == "" {
		commit = s.latest[repository]
	}
	release, ok := s.releases[repository+"@"+commit]
	if !ok {
		return catalogstore.Release{}, fmt.Errorf("catalog %s has no release %s", repository, commit)
	}
	return release, nil
}

// catalogs serves official at commit a and acme/packs at commit c, each
// with one Pack, and also retains official at b and acme/packs at d.
func catalogs(t *testing.T) *source {
	t.Helper()
	officialPack, acmePack := testsupport.SkillVariants("registration-official"), testsupport.SkillVariants("registration-acme")
	return &source{
		latest: map[string]string{official: a, acme: c},
		releases: map[string]catalogstore.Release{
			official + "@" + a: release(t, official, a, officialPack), official + "@" + b: release(t, official, b, officialPack),
			acme + "@" + c: release(t, acme, c, acmePack), acme + "@" + d: release(t, acme, d, acmePack),
		},
		failures: map[string]error{},
	}
}

type origins map[string]string

func (o origins) Resolve(_ context.Context, origin cataloglayout.Origin) (string, error) {
	return o[origin.ID], nil
}

func release(t *testing.T, repository, commit string, fixture testsupport.Fixture) catalogstore.Release {
	t.Helper()
	project := t.TempDir()
	if err := fixture.WriteCatalog(project); err != nil {
		t.Fatal(err)
	}
	resolved, err := fixture.WriteProject(t.TempDir(), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	validation, err := cataloglayout.ValidateCatalogProject(context.Background(), project, "", origins(resolved))
	if err != nil {
		t.Fatal(err)
	}
	built, err := cataloglayout.BuildCatalogSnapshot(context.Background(), project, validation, cataloglayout.CatalogSnapshotSource{
		Repository: repository, Commit: commit, Builder: "yersonargotev/packy@" + c,
	}, filepath.Join(t.TempDir(), "snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	asset := func(name, path string) catalogstore.Asset {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(data)
		return catalogstore.Asset{Name: name, SHA256: hex.EncodeToString(sum[:]), Data: data}
	}
	return catalogstore.Release{
		Repository: repository, Tag: "catalog-" + commit, Commit: commit,
		Publisher: "github-actions[bot]", Published: true, Immutable: true, AttestationVerified: true,
		Assets: []catalogstore.Asset{asset("catalog-snapshot.tar.gz", built.ArchivePath), asset("SHA256SUMS", built.ChecksumPath)},
	}
}

// workstation is the catalog registration of an empty Catalog Snapshot Store
// with in-memory receipts and Project Pack contracts, whose current directory
// is outside any project.
func workstation(t *testing.T, catalogs *source) catalogregistration.Deps {
	t.Helper()
	return catalogregistration.Deps{
		Store:       catalogstore.New(t.TempDir(), catalogs, func() time.Time { return settled }),
		Receipts:    capabilitypack.NewMemoryActivationStore(),
		Contract:    projectcontract.NewMemory(),
		PackyHome:   t.TempDir(),
		ProjectRoot: func() (string, error) { return "", projectcontract.ProjectNotFoundError{CurrentDirectory: "/outside"} },
	}
}

func repository(t *testing.T, name string) catalogstore.Repository {
	t.Helper()
	parsed, err := catalogstore.ParseRepository(name)
	if err != nil {
		t.Fatal(err)
	}
	return parsed
}

func attested(t *testing.T, name string) catalogstore.Registration {
	return catalogstore.Registration{Repository: repository(t, name), Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}
}

func listed(t *testing.T, deps catalogregistration.Deps) map[string]string {
	t.Helper()
	catalogs, err := catalogregistration.List(deps)
	if err != nil {
		t.Fatal(err)
	}
	selected := map[string]string{}
	for _, catalog := range catalogs {
		selected[catalog.Registration.Repository.String()] = catalog.SnapshotID
	}
	return selected
}

// refreshAll refreshes every registered catalog and returns the catalogs it
// acquired and the outcome of each.
func refreshAll(t *testing.T, deps catalogregistration.Deps) ([]string, []catalogstore.Refresh) {
	t.Helper()
	registrations, err := catalogregistration.Registrations(deps)
	if err != nil {
		t.Fatal(err)
	}
	var acquired []string
	var refreshes []catalogstore.Refresh
	err = catalogregistration.Refresh(context.Background(), deps, registrations, func(repository catalogstore.Repository) {
		acquired = append(acquired, repository.String())
	}, func(refresh catalogstore.Refresh) error {
		refreshes = append(refreshes, refresh)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return acquired, refreshes
}

func TestAddListAndRefreshTrackTheSelectionOfEachCatalog(t *testing.T) {
	catalogs := catalogs(t)
	deps := workstation(t, catalogs)
	ctx := context.Background()
	if got, want := listed(t, deps), map[string]string{official: ""}; !reflect.DeepEqual(got, want) {
		t.Fatalf("List() before any refresh = %v, want %v", got, want)
	}

	snapshot, err := catalogregistration.Add(ctx, deps, attested(t, acme))
	if err != nil || snapshot.ID != c {
		t.Fatalf("Add() = %s, %v, want Catalog Snapshot %s", snapshot.ID, err, c)
	}
	if _, err := catalogregistration.Add(ctx, deps, attested(t, acme)); err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("Add() of a registered catalog = %v", err)
	}
	if got, want := listed(t, deps), map[string]string{official: a, acme: c}; !reflect.DeepEqual(got, want) {
		t.Fatalf("List() after Add() = %v, want %v", got, want)
	}
	described, err := catalogregistration.Describe(deps, attested(t, acme))
	if err != nil || described != (catalogregistration.Catalog{Registration: attested(t, acme), SnapshotID: c}) {
		t.Fatalf("Describe() = %+v, %v", described, err)
	}

	catalogs.latest[official], catalogs.latest[acme] = b, d
	catalogs.failures[official] = errors.New("latest release returned HTTP 500")
	acquired, refreshes := refreshAll(t, deps)
	if want := []string{official, acme}; !reflect.DeepEqual(acquired, want) {
		t.Fatalf("Refresh() acquired %v, want %v", acquired, want)
	}
	if len(refreshes) != 2 || refreshes[0].SnapshotID != a || refreshes[0].Changed || failurecode.Of(refreshes[0].Err) != failurecode.CatalogAcquisitionFailed ||
		refreshes[1] != (catalogstore.Refresh{Repository: repository(t, acme), SnapshotID: d, Changed: true}) {
		t.Fatalf("Refresh() = %+v", refreshes)
	}
	if got, want := listed(t, deps), map[string]string{official: a, acme: d}; !reflect.DeepEqual(got, want) {
		t.Fatalf("List() after a partial refresh = %v, want %v", got, want)
	}
}

func TestRefreshAndRestoreRequireARegisteredCatalog(t *testing.T) {
	deps := workstation(t, catalogs(t))
	ctx := context.Background()
	if _, err := catalogregistration.Add(ctx, deps, attested(t, acme)); err != nil {
		t.Fatal(err)
	}
	registrations, err := catalogregistration.Registrations(deps)
	if err != nil {
		t.Fatal(err)
	}
	if registration, err := catalogregistration.Registered(registrations, repository(t, acme)); err != nil || registration != attested(t, acme) {
		t.Fatalf("Registered() = %+v, %v", registration, err)
	}
	unknown := "catalog nobody/none is not registered; run `packy catalog list` to see registered catalogs, or `packy catalog add nobody/none` to register it"
	if _, err := catalogregistration.Registered(registrations, repository(t, "nobody/none")); failurecode.For(err) != (failurecode.Error{Code: failurecode.UnknownCatalog, Message: unknown}) {
		t.Fatalf("Registered() of an unknown catalog = %v", err)
	}
	if _, _, err := catalogregistration.Restore(ctx, deps, repository(t, "nobody/none"), c); failurecode.For(err) != (failurecode.Error{Code: failurecode.UnknownCatalog, Message: unknown}) {
		t.Fatalf("Restore() of an unknown catalog = %v", err)
	}
	snapshot, restored, err := catalogregistration.Restore(ctx, deps, repository(t, acme), c)
	if err != nil || restored || snapshot.ID != c {
		t.Fatalf("Restore() of an intact Catalog Snapshot = %s, %t, %v", snapshot.ID, restored, err)
	}
}

func TestRemoveRefusesWhileAnInstallationNamesTheCatalog(t *testing.T) {
	ctx := context.Background()
	deps := workstation(t, catalogs(t))
	if _, err := catalogregistration.Add(ctx, deps, attested(t, acme)); err != nil {
		t.Fatal(err)
	}
	ref := capabilitypack.CatalogRef{Repository: acme, Commit: c}
	if _, err := deps.Receipts.SaveSnapshot(ctx, capabilitypack.SurfaceClaude, 0, capabilitypack.ActivationState{
		Intent: capabilitypack.ActivationIntent{PackID: "global", Surface: capabilitypack.SurfaceClaude, Version: "1.0.0", CatalogRef: ref, Active: true},
	}); err != nil {
		t.Fatal(err)
	}
	activation := filepath.Join(deps.PackyHome, "projects", "project", "state-personal-agents.json")
	if err := os.MkdirAll(filepath.Dir(activation), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(activation, []byte(`{"schema_version":2,"state":{"pack_id":"personal","version":"1.0.0","catalog_repository":"acme/packs","catalog_snapshot":"`+c+`","surface":"agents","active":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	project := "/work/project"
	contract := projectcontract.NewMemory(project)
	lock := `{"schema_version":2,"receipts":[{"pack":{"id":"locked","version":"1.0.0","catalog_repository":"acme/packs","catalog_snapshot":"` + c + `"},"surface":"agents","readiness_obligations":[],"external_requirements":[],"selection":{"mode":"all","roots":[]},"resources":[{"kind":"skill","id":"guide"}],"projections":[{"id":"skill:guide","target":".agents/skills/guide","digest":"` + strings.Repeat("a", 64) + `","file_mode":493}]}]}`
	if err := contract.Write(project, projectcontract.Lock, []byte(lock), 0o644, "missing"); err != nil {
		t.Fatal(err)
	}
	inProject := deps
	inProject.Contract = contract
	inProject.ProjectRoot = func() (string, error) { return contract.Root(project) }

	refusal := func(deps catalogregistration.Deps, message string) {
		t.Helper()
		if err := catalogregistration.Remove(ctx, deps, repository(t, acme)); failurecode.For(err) != (failurecode.Error{Code: failurecode.CatalogInUse, Message: message}) {
			t.Fatalf("Remove() = %v, want %s", err, message)
		}
		if got := listed(t, deps); got[acme] != c {
			t.Fatalf("refused Remove() changed the registration: %v", got)
		}
	}
	refusal(inProject, "catalog acme/packs is in use by installed Packs global on claude, personal on agents in a project, locked on agents in this project's lock; deactivate or uninstall them, then remove the catalog")
	deps.Receipts = capabilitypack.NewMemoryActivationStore()
	refusal(deps, "catalog acme/packs is in use by installed Pack personal on agents in a project; deactivate or uninstall it, then remove the catalog")
	if err := os.Remove(activation); err != nil {
		t.Fatal(err)
	}

	broken := deps
	broken.ProjectRoot = func() (string, error) { return "", errors.New("worktree marker is unreadable") }
	if err := catalogregistration.Remove(ctx, broken, repository(t, acme)); err == nil || err.Error() != "check the current project lock before removing catalog acme/packs: worktree marker is unreadable" {
		t.Fatalf("Remove() with an unreadable project = %v", err)
	}
	if err := catalogregistration.Remove(ctx, deps, repository(t, acme)); err != nil {
		t.Fatal(err)
	}
	if got, want := listed(t, deps), map[string]string{official: a}; !reflect.DeepEqual(got, want) {
		t.Fatalf("List() after Remove() = %v, want %v", got, want)
	}
	if err := catalogregistration.Remove(ctx, deps, repository(t, official)); failurecode.Of(err) != failurecode.InvalidArguments {
		t.Fatalf("Remove() of the official catalog = %v", err)
	}
}
