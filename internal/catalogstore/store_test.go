package catalogstore_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yersonargotev/packy/internal/cataloglayout"
	"github.com/yersonargotev/packy/internal/catalogstore"
	"github.com/yersonargotev/packy/internal/failurecode"
)

// testClock is the injected clock of test Stores. It precedes every file a test
// writes, so no test snapshot settles and no integrity record is written.
func testClock() time.Time { return time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC) }

// settledClock follows every file a test writes by far more than the settle
// margin, so each passed integrity check is recorded.
func settledClock() time.Time { return time.Date(2100, time.January, 1, 0, 0, 0, 0, time.UTC) }

var official = catalogstore.Official().Repository

func TestStoreAcquiresValidatesAndSelectsAnImmutableOfficialSnapshot(t *testing.T) {
	commit := strings.Repeat("a", 40)
	release := validRelease(t, commit, validManifest("example", "1.2.3"))
	dataRoot := t.TempDir()
	store := catalogstore.New(dataRoot, staticSource{release: release}, testClock)

	snapshot, err := store.AcquireLatest(context.Background(), official)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.ID != commit || snapshot.Commit != commit || snapshot.Tag != "catalog-"+commit {
		t.Fatalf("snapshot identity = %#v", snapshot)
	}
	catalog := filepath.Join(dataRoot, "catalog", "v2", "yersonargotev", "packy-catalog")
	if snapshot.Root != filepath.Join(catalog, "snapshots", commit) {
		t.Fatalf("snapshot root = %s, want below %s", snapshot.Root, catalog)
	}
	if _, err := os.Stat(filepath.Join(catalog, "selected.json")); err != nil {
		t.Fatal(err)
	}
	selected, err := store.Selected(official)
	if err != nil || selected.ID != commit {
		t.Fatalf("Selected() = %#v, %v", selected, err)
	}
	root, err := store.Resolve(official, commit)
	if err != nil || root != snapshot.Root {
		t.Fatalf("Resolve() = %q, %v; want %q", root, err, snapshot.Root)
	}
}

func TestFailedAcquisitionPreservesPreviousSelection(t *testing.T) {
	firstCommit := strings.Repeat("a", 40)
	root := t.TempDir()
	store := catalogstore.New(root, staticSource{release: validRelease(t, firstCommit, validManifest("example", "1.2.3"))}, testClock)
	if _, err := store.AcquireLatest(context.Background(), official); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		mutate func(*catalogstore.Release)
		want   string
	}{
		{"unofficial publisher", func(r *catalogstore.Release) { r.Publisher = "someone" }, "publisher metadata"},
		{"release of another repository", func(r *catalogstore.Release) { r.Repository = "acme/packs" }, "publisher metadata"},
		{"index of another repository", func(r *catalogstore.Release) {
			*r = catalogRelease(t, official.String(), "acme/packs", r.Commit, validManifest("newer", "2.0.0"))
		}, "index names acme/packs@"},
		{"mutable release", func(r *catalogstore.Release) { r.Immutable = false }, "immutable"},
		{"unverified attestation", func(r *catalogstore.Release) { r.AttestationVerified = false }, "attestation"},
		{"unexpected asset", func(r *catalogstore.Release) { r.Assets = append(r.Assets, catalogstore.Asset{Name: "extra"}) }, "exactly"},
		{"API digest mismatch", func(r *catalogstore.Release) { r.Assets[0].SHA256 = strings.Repeat("0", 64) }, "API SHA-256"},
		{"checksum mismatch", func(r *catalogstore.Release) {
			r.Assets[1].Data = []byte(strings.Repeat("0", 64) + "  catalog-snapshot.tar.gz\n")
			r.Assets[1].SHA256 = digest(r.Assets[1].Data)
		}, "checksum"},
		{"retired manifest generation", func(r *catalogstore.Release) {
			replaceManifest(t, r, strings.Replace(validManifest("newer", "2.0.0"), `"schema_version":3`, `"schema_version":2`, 1))
		}, "newer Packy engine"},
		{"unknown engine vocabulary", func(r *catalogstore.Release) {
			replaceManifest(t, r, strings.Replace(validManifest("newer", "2.0.0"), `"resources":[`, `"future_engine_field":true,"resources":[`, 1))
		}, "newer Packy engine"},
		{"unsupported capability", func(r *catalogstore.Release) {
			replaceManifest(t, r, strings.Replace(validManifest("newer", "2.0.0"), `"capabilities":[]`, `"capabilities":[{"type":"future-capability"}]`, 1))
		}, "newer Packy engine"},
	}

	for i, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			candidate := validRelease(t, fmt.Sprintf("%040x", i+2), validManifest("newer", "2.0.0"))
			test.mutate(&candidate)
			failed := catalogstore.New(root, staticSource{release: candidate}, testClock)
			if _, err := failed.AcquireLatest(context.Background(), official); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("AcquireLatest() error = %v, want %q", err, test.want)
			}
			selected, err := failed.Selected(official)
			if err != nil || selected.ID != firstCommit {
				t.Fatalf("selection after failure = %#v, %v", selected, err)
			}
		})
	}
}

func TestConcurrentRepeatAcquisitionRetainsOneValidSnapshot(t *testing.T) {
	commit := strings.Repeat("a", 40)
	release := validRelease(t, commit, validManifest("example", "1.2.3"))
	root := t.TempDir()
	stores := []*catalogstore.Store{catalogstore.New(root, staticSource{release: release}, testClock), catalogstore.New(root, staticSource{release: release}, testClock)}
	var wait sync.WaitGroup
	errors := make(chan error, len(stores))
	for _, store := range stores {
		wait.Add(1)
		go func() {
			defer wait.Done()
			_, err := store.AcquireLatest(context.Background(), official)
			errors <- err
		}()
	}
	wait.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
	selected, err := stores[0].Selected(official)
	if err != nil || selected.ID != commit {
		t.Fatalf("Selected() = %#v, %v", selected, err)
	}
}

func TestConcurrentAcquisitionFetchesLatestReleaseInsideStoreLock(t *testing.T) {
	oldCommit := strings.Repeat("a", 40)
	newCommit := strings.Repeat("b", 40)
	source := &orderedSource{
		releases: []catalogstore.Release{
			validRelease(t, oldCommit, validManifest("example", "1.2.3")),
			validRelease(t, newCommit, validManifest("example", "1.2.4")),
		},
		firstStarted:  make(chan struct{}),
		releaseFirst:  make(chan struct{}),
		secondStarted: make(chan struct{}),
	}
	root := t.TempDir()
	first := catalogstore.New(root, source, testClock)
	second := catalogstore.New(root, source, testClock)
	firstDone := make(chan error, 1)
	go func() {
		_, err := first.AcquireLatest(context.Background(), official)
		firstDone <- err
	}()
	<-source.firstStarted

	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := second.AcquireLatest(cancelled, official); err == nil || !strings.Contains(err.Error(), "lock catalog store") {
		t.Fatalf("cancelled concurrent acquisition error = %v, want store lock failure", err)
	}
	select {
	case <-source.secondStarted:
		t.Fatal("second Latest started while the first acquisition held the store lock")
	default:
	}

	close(source.releaseFirst)
	if err := <-firstDone; err != nil {
		t.Fatal(err)
	}
	if _, err := second.AcquireLatest(context.Background(), official); err != nil {
		t.Fatal(err)
	}
	selected, err := second.Selected(official)
	if err != nil || selected.ID != newCommit {
		t.Fatalf("Selected() = %#v, %v; want new release %s", selected, err, newCommit)
	}
}

func TestRetainedSnapshotReadsFailClosedAfterLocalTampering(t *testing.T) {
	commit := strings.Repeat("a", 40)
	store := catalogstore.New(t.TempDir(), staticSource{release: validRelease(t, commit, validManifest("example", "1.2.3"))}, testClock)
	snapshot, err := store.AcquireLatest(context.Background(), official)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(snapshot.Root, "packs", "example", "skills", "example", "SKILL.md"), []byte("tampered\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Selected(official); err == nil || !strings.Contains(err.Error(), "indexed identity") {
		t.Fatalf("Selected() error = %v, want integrity failure", err)
	}
	if _, err := store.Resolve(official, commit); err == nil || !strings.Contains(err.Error(), "indexed identity") {
		t.Fatalf("Resolve() error = %v, want integrity failure", err)
	}
}

func TestRefreshRestoresATamperedRetainedSnapshot(t *testing.T) {
	commit := strings.Repeat("a", 40)
	release := validRelease(t, commit, validManifest("example", "1.2.3"))
	store := catalogstore.New(t.TempDir(), staticSource{release: release}, testClock)
	snapshot, err := store.AcquireLatest(context.Background(), official)
	if err != nil {
		t.Fatal(err)
	}
	manifest := filepath.Join(snapshot.Root, "packs", "example", "pack.json")
	original, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(snapshot.Root, "packs", "example", "extra.md"), []byte("added\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Selected(official); err == nil {
		t.Fatal("Selected() accepted a tampered snapshot")
	}
	restored, err := store.AcquireLatest(context.Background(), official)
	if err != nil || restored.ID != commit || restored.Root != snapshot.Root {
		t.Fatalf("AcquireLatest() = %#v, %v; want the restored snapshot %s", restored, err, commit)
	}
	if after, err := os.ReadFile(manifest); err != nil || !bytes.Equal(after, original) {
		t.Fatalf("pack.json after refresh = %q, %v; want the released bytes", after, err)
	}
	if _, err := store.Selected(official); err != nil {
		t.Fatalf("Selected() after refresh: %v", err)
	}
	entries, err := os.ReadDir(filepath.Dir(snapshot.Root))
	if err != nil || len(entries) != 1 || entries[0].Name() != commit {
		t.Fatalf("snapshots after refresh = %v, %v; want only %s", entries, err, commit)
	}
}

func TestReadsOfATamperedRetainedSnapshotNameTheRestoreCommand(t *testing.T) {
	root := t.TempDir()
	older, newer := strings.Repeat("a", 40), strings.Repeat("b", 40)
	for _, commit := range []string{older, newer} {
		if _, err := catalogstore.New(root, staticSource{release: validRelease(t, commit, validManifest("example", "1.2.3"))}, testClock).AcquireLatest(context.Background(), official); err != nil {
			t.Fatal(err)
		}
	}
	store := catalogstore.New(root, nil, testClock)
	for _, commit := range []string{older, newer} {
		tamper(t, filepath.Join(root, "catalog", "v2", "yersonargotev", "packy-catalog", "snapshots", commit))
	}
	hint := func(commit string) string {
		return "run `packy catalog restore yersonargotev/packy-catalog " + commit + "`"
	}
	if _, err := store.Resolve(official, older); err == nil || !strings.Contains(err.Error(), hint(older)) {
		t.Fatalf("Resolve() error = %v, want %q", err, hint(older))
	}
	if _, err := store.Providing("example", older); err == nil || !strings.Contains(err.Error(), hint(older)) {
		t.Fatalf("Providing() error = %v, want %q", err, hint(older))
	}
	if _, err := store.Selected(official); err == nil || !strings.Contains(err.Error(), hint(newer)) {
		t.Fatalf("Selected() error = %v, want %q", err, hint(newer))
	}
}

func TestProvidingAnExactSnapshotReportsTheCatalogThatRetainsIt(t *testing.T) {
	acme := mustRepository(t, "acme/packs")
	commit := strings.Repeat("c", 40)
	root := t.TempDir()
	store := catalogstore.New(root, catalogSource{
		official.String(): validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3")),
		acme.String():     catalogRelease(t, "acme/packs", "acme/packs", commit, validManifest("tools", "1.0.0")),
	}, testClock)
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: acme, Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}); err != nil {
		t.Fatal(err)
	}
	tamper(t, filepath.Join(root, "catalog", "v2", "acme", "packs", "snapshots", commit))
	want := "run `packy catalog restore acme/packs " + commit + "`"
	if _, err := store.Providing("tools", commit); err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("Providing() error = %v, want %q", err, want)
	}
}

func TestPackIDCheckNamesTheRestoreOfAnUnreadableOtherIndex(t *testing.T) {
	acme := mustRepository(t, "acme/packs")
	officialCommit, acmeCommit := strings.Repeat("a", 40), strings.Repeat("c", 40)
	root := t.TempDir()
	store := catalogstore.New(root, catalogSource{
		official.String(): validRelease(t, officialCommit, validManifest("example", "1.2.3")),
		acme.String():     catalogRelease(t, "acme/packs", "acme/packs", acmeCommit, validManifest("tools", "1.0.0")),
	}, testClock)
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: acme, Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}); err != nil {
		t.Fatal(err)
	}
	for _, snapshot := range []string{filepath.Join("yersonargotev", "packy-catalog", "snapshots", officialCommit), filepath.Join("acme", "packs", "snapshots", acmeCommit)} {
		if err := os.WriteFile(filepath.Join(root, "catalog", "v2", snapshot, "catalog-index.json"), []byte("unreadable\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, test := range []struct {
		refreshed catalogstore.Repository
		want      string
	}{
		{official, "run `packy catalog restore acme/packs " + acmeCommit + "`"},
		{acme, "run `packy catalog restore yersonargotev/packy-catalog " + officialCommit + "`"},
	} {
		if _, err := store.AcquireLatest(context.Background(), test.refreshed); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Fatalf("AcquireLatest(%s) error = %v, want %q", test.refreshed, err, test.want)
		}
	}
	if _, restored, err := store.Restore(context.Background(), acme, acmeCommit); err != nil || !restored {
		t.Fatalf("Restore(acme/packs) = %t, %v", restored, err)
	}
	if _, err := store.AcquireLatest(context.Background(), official); err != nil {
		t.Fatalf("AcquireLatest(official) after restoring acme/packs: %v", err)
	}
	for _, repository := range []catalogstore.Repository{official, acme} {
		if _, err := store.Selected(repository); err != nil {
			t.Fatalf("Selected(%s) after both repairs: %v", repository, err)
		}
	}
}

func TestRestoreRepairsAnOlderRetainedSnapshotAndKeepsTheSelection(t *testing.T) {
	root := t.TempDir()
	older, newer := strings.Repeat("a", 40), strings.Repeat("b", 40)
	releases := releasesSource{validRelease(t, older, validManifest("example", "1.0.0")), validRelease(t, newer, validManifest("example", "2.0.0"))}
	if _, err := catalogstore.New(root, staticSource{release: releases[0]}, testClock).AcquireLatest(context.Background(), official); err != nil {
		t.Fatal(err)
	}
	store := catalogstore.New(root, releases, testClock)
	if _, err := store.AcquireLatest(context.Background(), official); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(root, "catalog", "v2", "yersonargotev", "packy-catalog", "snapshots", older)
	manifest := filepath.Join(snapshot, "packs", "example", "pack.json")
	released, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	tamper(t, snapshot)
	if err := os.WriteFile(filepath.Join(snapshot, "packs", "example", "extra.md"), []byte("added\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	restored, changed, err := store.Restore(context.Background(), official, older)
	if err != nil || !changed || restored.ID != older || restored.Root != snapshot {
		t.Fatalf("Restore() = %#v, %t, %v; want the restored snapshot %s", restored, changed, err, older)
	}
	if after, err := os.ReadFile(manifest); err != nil || !bytes.Equal(after, released) {
		t.Fatalf("pack.json after restore = %q, %v; want the released bytes", after, err)
	}
	if _, err := store.Resolve(official, older); err != nil {
		t.Fatalf("Resolve() after restore: %v", err)
	}
	if selected, err := store.Selected(official); err != nil || selected.ID != newer {
		t.Fatalf("Selected() after restore = %#v, %v; want %s", selected, err, newer)
	}
	entries, err := os.ReadDir(filepath.Dir(snapshot))
	if err != nil || len(entries) != 2 || entries[0].Name() != older || entries[1].Name() != newer {
		t.Fatalf("snapshots after restore = %v, %v; want only %s and %s", entries, err, older, newer)
	}
	if _, changed, err := store.Restore(context.Background(), official, older); err != nil || changed {
		t.Fatalf("Restore() of an intact snapshot = %t, %v; want no change", changed, err)
	}
	if err := os.RemoveAll(snapshot); err != nil {
		t.Fatal(err)
	}
	if _, changed, err := store.Restore(context.Background(), official, older); err != nil || !changed {
		t.Fatalf("Restore() of a missing snapshot = %t, %v", changed, err)
	}
	if _, err := store.Resolve(official, older); err != nil {
		t.Fatalf("Resolve() after restoring a missing snapshot: %v", err)
	}
}

func TestRestoreRefusesAnotherCommitAndInvalidRequests(t *testing.T) {
	root := t.TempDir()
	older, newer := strings.Repeat("a", 40), strings.Repeat("b", 40)
	store := catalogstore.New(root, staticSource{release: validRelease(t, newer, validManifest("example", "2.0.0"))}, testClock)
	if _, _, err := store.Restore(context.Background(), official, older); err == nil || !strings.Contains(err.Error(), "release of commit "+older+" names commit "+newer) {
		t.Fatalf("Restore() of a release that names another commit = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "catalog", "v2", "yersonargotev", "packy-catalog", "snapshots", newer)); !os.IsNotExist(err) {
		t.Fatalf("Restore() retained the release of another commit: %v", err)
	}
	if _, _, err := store.Restore(context.Background(), official, "catalog-"+older); err == nil || !strings.Contains(err.Error(), "invalid Catalog Snapshot identity") {
		t.Fatalf("Restore() of an invalid identity = %v", err)
	}
	if _, _, err := store.Restore(context.Background(), mustRepository(t, "acme/packs"), older); err == nil || !strings.Contains(err.Error(), "catalog acme/packs is not registered") {
		t.Fatalf("Restore() of an unregistered catalog = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "catalog", "v2", "yersonargotev", "packy-catalog", "selected.json")); !os.IsNotExist(err) {
		t.Fatalf("Restore() wrote a selection: %v", err)
	}
}

func tamper(t *testing.T, snapshot string) {
	t.Helper()
	path := filepath.Join(snapshot, "packs")
	entries, err := os.ReadDir(path)
	if err != nil || len(entries) == 0 {
		t.Fatalf("Packs of %s: %v %v", snapshot, entries, err)
	}
	manifest := filepath.Join(path, entries[0].Name(), "pack.json")
	data, err := os.ReadFile(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(manifest, append(data, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestFailedSourceKeepsThePreviousSelection(t *testing.T) {
	root := t.TempDir()
	commit := strings.Repeat("a", 40)
	if _, err := catalogstore.New(root, staticSource{release: validRelease(t, commit, validManifest("example", "1.2.3"))}, testClock).AcquireLatest(context.Background(), official); err != nil {
		t.Fatal(err)
	}
	failing := catalogstore.New(root, staticSource{err: fmt.Errorf("GitHub returned 500")}, testClock)
	if _, err := failing.AcquireLatest(context.Background(), official); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("AcquireLatest() error = %v", err)
	}
	if selected, err := failing.Selected(official); err != nil || selected.ID != commit {
		t.Fatalf("Selected() = %#v, %v", selected, err)
	}
}

func TestRefreshCatalogsKeepsAFailedSelectionAndRefreshesTheOthers(t *testing.T) {
	acme := mustRepository(t, "acme/packs")
	source := catalogSource{
		official.String(): validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3")),
		acme.String():     catalogRelease(t, "acme/packs", "acme/packs", strings.Repeat("b", 40), validManifest("tools", "1.0.0")),
	}
	store := catalogstore.New(t.TempDir(), source, testClock)
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: acme, Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}); err != nil {
		t.Fatal(err)
	}
	registrations, err := store.Registrations()
	if err != nil {
		t.Fatal(err)
	}
	delete(source, official.String())
	source[acme.String()] = catalogRelease(t, "acme/packs", "acme/packs", strings.Repeat("c", 40), validManifest("tools", "2.0.0"))

	var acquiring []catalogstore.Repository
	var refreshes []catalogstore.Refresh
	err = store.RefreshCatalogs(context.Background(), registrations, func(repository catalogstore.Repository) {
		acquiring = append(acquiring, repository)
	}, func(refresh catalogstore.Refresh) error {
		refreshes = append(refreshes, refresh)
		return nil
	})
	if err != nil || len(acquiring) != 2 || acquiring[0] != official || acquiring[1] != acme {
		t.Fatalf("RefreshCatalogs() = %v, acquired %v", err, acquiring)
	}
	if len(refreshes) != 2 || refreshes[0].Repository != official || refreshes[0].SnapshotID != strings.Repeat("a", 40) || refreshes[0].Err == nil || !strings.Contains(refreshes[0].Err.Error(), "no release for "+official.String()) ||
		refreshes[1] != (catalogstore.Refresh{Repository: acme, SnapshotID: strings.Repeat("c", 40), Changed: true}) {
		t.Fatalf("RefreshCatalogs() refreshes = %#v", refreshes)
	}
	if code := failurecode.Of(refreshes[0].Err); code != failurecode.CatalogAcquisitionFailed {
		t.Fatalf("Of(%v) = %q, want %q", refreshes[0].Err, code, failurecode.CatalogAcquisitionFailed)
	}
	if selected, err := store.SelectedID(acme); err != nil || selected != strings.Repeat("c", 40) {
		t.Fatalf("SelectedID(%s) = %q, %v", acme, selected, err)
	}

	stop := errors.New("stop")
	acquiring = nil
	if err := store.RefreshCatalogs(context.Background(), registrations, func(repository catalogstore.Repository) {
		acquiring = append(acquiring, repository)
	}, func(catalogstore.Refresh) error { return stop }); !errors.Is(err, stop) || len(acquiring) != 1 {
		t.Fatalf("RefreshCatalogs() with a failing caller = %v, acquired %v", err, acquiring)
	}
	refreshes = nil
	if err := store.RefreshCatalogs(context.Background(), registrations[1:], func(catalogstore.Repository) {}, func(refresh catalogstore.Refresh) error {
		refreshes = append(refreshes, refresh)
		return nil
	}); err != nil || len(refreshes) != 1 || refreshes[0] != (catalogstore.Refresh{Repository: acme, SnapshotID: strings.Repeat("c", 40)}) {
		t.Fatalf("a second RefreshCatalogs() = %v, %#v, want an unchanged selection", err, refreshes)
	}
}

func TestRegistrationLifecycleKeepsRetainedSnapshots(t *testing.T) {
	root := t.TempDir()
	acme := mustRepository(t, "Acme/Packs")
	private := mustRepository(t, "acme/private")
	commit := strings.Repeat("c", 40)
	unattested := catalogRelease(t, "acme/private", "acme/private", commit, validManifest("secret", "1.0.0"))
	unattested.AttestationVerified = false
	source := catalogSource{
		official.String(): validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3")),
		"acme/packs":      catalogRelease(t, "acme/packs", "ACME/packs", strings.Repeat("b", 40), validManifest("tools", "1.0.0")),
		"acme/private":    unattested,
	}
	store := catalogstore.New(root, source, testClock)
	if _, err := store.AcquireLatest(context.Background(), acme); err == nil || !strings.Contains(err.Error(), "catalog acme/packs is not registered") {
		t.Fatalf("AcquireLatest() of an unregistered catalog = %v", err)
	}
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: acme, Trust: catalogstore.Attested{Workflow: ".github/workflows/publish.yml"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: private, Trust: catalogstore.AccessControlled{}}); err != nil {
		t.Fatal(err)
	}
	unattested.Repository, unattested.Commit, unattested.Tag = "acme/unverified", strings.Repeat("d", 40), "catalog-"+strings.Repeat("d", 40)
	source["acme/unverified"] = unattested
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: mustRepository(t, "acme/unverified"), Trust: catalogstore.Attested{Workflow: ".github/workflows/publish.yml"}}); err == nil || !strings.Contains(err.Error(), "attestation is not verified") {
		t.Fatalf("Register() of an attested catalog without attestation = %v", err)
	}
	registrations, err := store.Registrations()
	if err != nil {
		t.Fatal(err)
	}
	want := []catalogstore.Registration{
		catalogstore.Official(),
		{Repository: acme, Trust: catalogstore.Attested{Workflow: ".github/workflows/publish.yml"}},
		{Repository: private, Trust: catalogstore.AccessControlled{}},
	}
	if fmt.Sprint(registrations) != fmt.Sprint(want) {
		t.Fatalf("Registrations() = %v, want %v", registrations, want)
	}
	selected, err := store.Selected(acme)
	if err != nil || selected.ID != strings.Repeat("b", 40) {
		t.Fatalf("Selected(acme/packs) = %#v, %v", selected, err)
	}
	if _, err := store.Register(context.Background(), want[1]); err == nil || !strings.Contains(err.Error(), "already registered") {
		t.Fatalf("second Register() = %v", err)
	}
	if _, err := store.Register(context.Background(), catalogstore.Official()); err == nil || !strings.Contains(err.Error(), "built in") {
		t.Fatalf("Register(official) = %v", err)
	}
	free := func(context.Context, catalogstore.Repository) error { return nil }
	if err := store.Unregister(context.Background(), official, free); err == nil || !strings.Contains(err.Error(), "cannot be removed") {
		t.Fatalf("Unregister(official) = %v", err)
	}
	inUse := errors.New("an installed Pack receipt names acme/packs")
	if err := store.Unregister(context.Background(), acme, func(_ context.Context, repository catalogstore.Repository) error {
		if repository != acme {
			t.Fatalf("guard checked %s, want %s", repository, acme)
		}
		return inUse
	}); !errors.Is(err, inUse) {
		t.Fatalf("Unregister() past a refusing guard = %v", err)
	}
	if again, err := store.Selected(acme); err != nil || again.ID != selected.ID {
		t.Fatalf("Selected() after a refused Unregister() = %#v, %v", again, err)
	}
	if err := store.Unregister(context.Background(), acme, free); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(selected.Root); err != nil {
		t.Fatalf("Unregister() removed the retained snapshot: %v", err)
	}
	if _, err := store.Selected(acme); err == nil || err.Error() != "catalog acme/packs is not registered" || failurecode.Of(err) != failurecode.UnknownCatalog {
		t.Fatalf("Selected() after Unregister() = %v (%s)", err, failurecode.Of(err))
	}
	if _, err := store.Resolve(acme, selected.ID); err == nil || !strings.Contains(err.Error(), "not registered") {
		t.Fatalf("Resolve() after Unregister() = %v", err)
	}
	if registrations, err := store.Registrations(); err != nil || len(registrations) != 2 {
		t.Fatalf("Registrations() after Unregister() = %v, %v", registrations, err)
	}
	if _, err := store.Register(context.Background(), want[1]); err != nil {
		t.Fatalf("Register() over retained snapshots: %v", err)
	}
}

func TestAccessControlledRegistrationKeepsTheReleaseChecks(t *testing.T) {
	private := mustRepository(t, "acme/private")
	commit := strings.Repeat("c", 40)
	for _, test := range []struct {
		name   string
		mutate func(*catalogstore.Release)
		want   string
	}{
		{"unofficial publisher", func(r *catalogstore.Release) { r.Publisher = "someone" }, "publisher metadata"},
		{"release of another repository", func(r *catalogstore.Release) { r.Repository = "acme/packs" }, "publisher metadata"},
		{"index of another repository", func(r *catalogstore.Release) {
			*r = catalogRelease(t, "acme/private", "acme/packs", commit, validManifest("secret", "1.0.0"))
		}, "index names acme/packs@"},
	} {
		t.Run(test.name, func(t *testing.T) {
			release := catalogRelease(t, "acme/private", "acme/private", commit, validManifest("secret", "1.0.0"))
			test.mutate(&release)
			release.AttestationVerified = false
			store := catalogstore.New(t.TempDir(), catalogSource{
				official.String(): validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3")),
				"acme/private":    release,
			}, testClock)
			if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: private, Trust: catalogstore.AccessControlled{}}); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("Register() error = %v, want %q", err, test.want)
			}
			if registrations, err := store.Registrations(); err != nil || len(registrations) != 1 {
				t.Fatalf("Registrations() after a refused release = %v, %v", registrations, err)
			}
		})
	}
}

func TestPackIDCollisionIsRejectedWithoutResidue(t *testing.T) {
	root := t.TempDir()
	acme := mustRepository(t, "acme/packs")
	officialCommit := strings.Repeat("a", 40)
	source := catalogSource{
		official.String(): validRelease(t, officialCommit, validManifest("example", "1.2.3")),
		"acme/packs":      catalogRelease(t, "acme/packs", "acme/packs", strings.Repeat("b", 40), validManifest("example", "9.0.0")),
	}
	store := catalogstore.New(root, source, testClock)
	if _, err := store.AcquireLatest(context.Background(), official); err != nil {
		t.Fatal(err)
	}
	registration := catalogstore.Registration{Repository: acme, Trust: catalogstore.Attested{Workflow: ".github/workflows/publish.yml"}}
	if _, err := store.Register(context.Background(), registration); err == nil || !strings.Contains(err.Error(), `introduces Pack "example"`) || !strings.Contains(err.Error(), official.String()) {
		t.Fatalf("Register() with a colliding Pack ID = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "catalog", "v2", "acme")); !os.IsNotExist(err) {
		t.Fatalf("rejected registration left residue: %v", err)
	}
	if registrations, err := store.Registrations(); err != nil || len(registrations) != 1 {
		t.Fatalf("Registrations() = %v, %v", registrations, err)
	}

	source["acme/packs"] = catalogRelease(t, "acme/packs", "acme/packs", strings.Repeat("b", 40), validManifest("tools", "1.0.0"))
	if _, err := store.Register(context.Background(), registration); err != nil {
		t.Fatal(err)
	}
	source[official.String()] = validRelease(t, strings.Repeat("c", 40), validManifest("tools", "2.0.0"))
	if _, err := store.AcquireLatest(context.Background(), official); err == nil || !strings.Contains(err.Error(), `introduces Pack "tools"`) || !strings.Contains(err.Error(), "run `packy catalog remove acme/packs` so the official catalog can be selected") {
		t.Fatalf("official refresh with a colliding Pack ID = %v", err)
	}
	if selected, err := store.Selected(official); err != nil || selected.ID != officialCommit {
		t.Fatalf("official selection after collision = %#v, %v", selected, err)
	}
	if _, err := os.Stat(filepath.Join(root, "catalog", "v2", "yersonargotev", "packy-catalog", "snapshots", strings.Repeat("c", 40))); !os.IsNotExist(err) {
		t.Fatalf("colliding snapshot was retained: %v", err)
	}
}

func TestRegisterSelectsTheOfficialCatalogFirst(t *testing.T) {
	root := t.TempDir()
	evil, acme := mustRepository(t, "evil/packs"), mustRepository(t, "acme/packs")
	source := catalogSource{
		"evil/packs": catalogRelease(t, "evil/packs", "evil/packs", strings.Repeat("e", 40), validManifest("example", "9.0.0")),
		"acme/packs": catalogRelease(t, "acme/packs", "acme/packs", strings.Repeat("b", 40), validManifest("tools", "1.0.0")),
	}
	store := catalogstore.New(root, source, testClock)
	attested := catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: acme, Trust: attested}); err == nil || !strings.HasPrefix(err.Error(), "select the official catalog first: ") || !strings.Contains(err.Error(), "no release for "+official.String()) {
		t.Fatalf("Register() while the official catalog cannot be selected = %v", err)
	}
	if _, err := os.Stat(filepath.Join(root, "catalog", "v2", "acme")); !os.IsNotExist(err) {
		t.Fatalf("refused registration left residue: %v", err)
	}

	source[official.String()] = validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3"))
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: evil, Trust: attested}); err == nil || !strings.Contains(err.Error(), `evil/packs introduces Pack "example"`) || !strings.Contains(err.Error(), official.String()+" already provides") {
		t.Fatalf("Register() of a catalog that claims an official Pack ID before the official selection = %v", err)
	}
	if selected, err := store.Selected(official); err != nil || selected.ID != strings.Repeat("a", 40) {
		t.Fatalf("official selection after Register() = %#v, %v", selected, err)
	}
	if registrations, err := store.Registrations(); err != nil || len(registrations) != 1 {
		t.Fatalf("Registrations() = %v, %v", registrations, err)
	}
}

func TestEarlierStoreLayoutIsRejectedWithAdoptionGuidance(t *testing.T) {
	root := t.TempDir()
	earlier := filepath.Join(root, "catalog")
	commit := strings.Repeat("a", 40)
	files := map[string]string{
		"selected.json": `{"schema_version":1,"snapshot_id":"` + commit + `"}` + "\n",
		filepath.Join("snapshots", commit, "catalog-index.json"): "{}\n",
	}
	for name, content := range files {
		path := filepath.Join(earlier, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	incompatible := validRelease(t, strings.Repeat("c", 40), strings.Replace(validManifest("example", "1.2.3"), `"resources":[`, `"future_engine_field":true,"resources":[`, 1))
	if _, err := catalogstore.New(root, staticSource{release: incompatible}, testClock).AcquireLatest(context.Background(), official); err == nil {
		t.Fatal("AcquireLatest() accepted an incompatible snapshot")
	}
	store := catalogstore.New(root, staticSource{release: validRelease(t, strings.Repeat("b", 40), validManifest("example", "1.2.3"))}, testClock)
	if _, err := store.Selected(official); !errors.Is(err, catalogstore.ErrEarlierLayout) {
		t.Fatalf("Selected() over the earlier layout = %v", err)
	}
	if _, err := store.Resolve(official, commit); !errors.Is(err, catalogstore.ErrEarlierLayout) {
		t.Fatalf("Resolve() over the earlier layout = %v", err)
	}
	if _, err := store.AcquireLatest(context.Background(), official); err != nil {
		t.Fatal(err)
	}
	if selected, err := store.Selected(official); err != nil || selected.ID != strings.Repeat("b", 40) {
		t.Fatalf("Selected() after refresh = %#v, %v", selected, err)
	}
	if _, err := store.Resolve(official, commit); err == nil || strings.Contains(err.Error(), "docs/catalog-adoption.md") || !strings.Contains(err.Error(), "no such file") {
		t.Fatalf("Resolve() of a missing snapshot beside the earlier layout = %v", err)
	}
	for name, content := range files {
		if data, err := os.ReadFile(filepath.Join(earlier, name)); err != nil || string(data) != content {
			t.Fatalf("earlier layout file %s changed: %q %v", name, data, err)
		}
	}
}

func TestSelectionMustNameItsCatalog(t *testing.T) {
	root := t.TempDir()
	commit := strings.Repeat("a", 40)
	store := catalogstore.New(root, staticSource{release: validRelease(t, commit, validManifest("example", "1.2.3"))}, testClock)
	snapshot, err := store.AcquireLatest(context.Background(), official)
	if err != nil {
		t.Fatal(err)
	}
	selection := filepath.Join(filepath.Dir(filepath.Dir(snapshot.Root)), "selected.json")
	data, err := os.ReadFile(selection)
	if err != nil || !strings.Contains(string(data), `"repository": "yersonargotev/packy-catalog"`) {
		t.Fatalf("selected.json = %s, %v", data, err)
	}
	for _, document := range []string{
		`{"schema_version":1,"snapshot_id":"` + commit + `"}`,
		`{"schema_version":2,"repository":"acme/packs","snapshot_id":"` + commit + `"}`,
	} {
		if err := os.WriteFile(selection, []byte(document), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Selected(official); err == nil || !strings.Contains(err.Error(), "invalid identity") {
			t.Fatalf("Selected() accepted %s: %v", document, err)
		}
	}
}

func TestRegistrationsFailClosedOnAnInvalidRegistration(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "catalog", "v2", "acme", "packs", "registration.json")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, document := range []string{
		`{"schema_version":1,"repository":"acme/packs","trust":"unverified"}`,
		`{"schema_version":1,"repository":"acme/packs","trust":"attested","workflow":"../publish.yml"}`,
		`{"schema_version":1,"repository":"acme/packs","trust":"attested"}`,
		`{"schema_version":1,"repository":"acme/packs","trust":"access-controlled","workflow":".github/workflows/publish.yml"}`,
		`{"schema_version":1,"repository":"acme/other","trust":"access-controlled"}`,
		`{"schema_version":1,"repository":"acme/packs","trust":"access-controlled","extra":true}`,
	} {
		if err := os.WriteFile(path, []byte(document), 0o644); err != nil {
			t.Fatal(err)
		}
		if registrations, err := catalogstore.New(root, nil, testClock).Registrations(); err == nil {
			t.Fatalf("Registrations() accepted %s: %v", document, registrations)
		}
	}
}

func TestParseTrustPolicyDefaultsTheAttestedWorkflow(t *testing.T) {
	for _, test := range []struct {
		name, workflow string
		want           catalogstore.TrustPolicy
	}{
		{"attested", "", catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}},
		{"attested", ".github/workflows/release.yaml", catalogstore.Attested{Workflow: ".github/workflows/release.yaml"}},
		{"access-controlled", "", catalogstore.AccessControlled{}},
	} {
		if got, err := catalogstore.ParseTrustPolicy(test.name, test.workflow); err != nil || got != test.want {
			t.Errorf("ParseTrustPolicy(%q, %q) = %#v, %v; want %#v", test.name, test.workflow, got, err, test.want)
		}
	}
	if _, err := catalogstore.ParseTrustPolicy("access-controlled", catalogstore.DefaultWorkflow); err == nil {
		t.Fatal("ParseTrustPolicy() accepted an access-controlled policy with a workflow")
	}
}

func TestParseRepositoryCanonicalizesGitHubNames(t *testing.T) {
	repository, err := catalogstore.ParseRepository("Acme/Packs.v2")
	if err != nil || repository.String() != "acme/packs.v2" {
		t.Fatalf("ParseRepository() = %v, %v", repository, err)
	}
	for _, value := range []string{"", "acme", "acme/", "/packs", "acme/packs/extra", "../packs", "acme/..", "acme/pa cks", "https://github.com/acme/packs", "acme/\u212Ait"} {
		if _, err := catalogstore.ParseRepository(value); err == nil {
			t.Errorf("ParseRepository(%q) succeeded", value)
		}
	}
}

func TestSelectedIDReportsASelectionWhoseSnapshotIsMissing(t *testing.T) {
	root := t.TempDir()
	commit := strings.Repeat("a", 40)
	store := catalogstore.New(root, staticSource{release: validRelease(t, commit, validManifest("example", "1.2.3"))}, testClock)
	if id, err := store.SelectedID(official); id != "" || err != nil {
		t.Fatalf("SelectedID() before any selection = %q, %v", id, err)
	}
	snapshot, err := store.AcquireLatest(context.Background(), official)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(snapshot.Root); err != nil {
		t.Fatal(err)
	}
	restore := "packy catalog restore " + official.String() + " " + commit
	if id, err := store.SelectedID(official); err == nil || !strings.Contains(err.Error(), restore) {
		t.Fatalf("SelectedID() of a missing selected snapshot = %q, %v; want an error naming %q", id, err, restore)
	}
	failing := catalogstore.New(root, staticSource{err: errors.New("network down")}, testClock)
	var refreshes []catalogstore.Refresh
	if err := failing.RefreshCatalogs(context.Background(), []catalogstore.Registration{catalogstore.Official()}, func(catalogstore.Repository) {}, func(refresh catalogstore.Refresh) error {
		refreshes = append(refreshes, refresh)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if len(refreshes) != 1 || refreshes[0].Err == nil || !strings.Contains(refreshes[0].Err.Error(), "previous selection is unreadable") || !strings.Contains(refreshes[0].Err.Error(), restore) {
		t.Fatalf("failed refresh of a missing selected snapshot = %+v", refreshes)
	}
}

func TestRetainedSnapshotsServeOnlyTheTrustPolicyThatVerifiedThem(t *testing.T) {
	root := t.TempDir()
	private := mustRepository(t, "acme/private")
	older, newer := strings.Repeat("c", 40), strings.Repeat("d", 40)
	unattested := catalogRelease(t, "acme/private", "acme/private", older, validManifest("secret", "1.0.0"))
	unattested.AttestationVerified = false
	source := catalogSource{
		official.String(): validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3")),
		"acme/private":    unattested,
	}
	store := catalogstore.New(root, source, testClock)
	accessControlled := catalogstore.Registration{Repository: private, Trust: catalogstore.AccessControlled{}}
	attested := catalogstore.Registration{Repository: private, Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}
	free := func(context.Context, catalogstore.Repository) error { return nil }
	if _, err := store.Register(context.Background(), accessControlled); err != nil {
		t.Fatal(err)
	}
	if err := store.Unregister(context.Background(), private, free); err != nil {
		t.Fatal(err)
	}
	source["acme/private"] = catalogRelease(t, "acme/private", "acme/private", newer, validManifest("secret", "2.0.0"))
	if _, err := store.Register(context.Background(), accessControlled); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Providing("secret", older); err != nil {
		t.Fatalf("Providing() of a snapshot retained under the same trust policy = %v", err)
	}
	if err := store.Unregister(context.Background(), private, free); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(context.Background(), attested); err != nil {
		t.Fatal(err)
	}
	restore := "packy catalog restore acme/private " + older
	if snapshot, err := store.Providing("secret", older); err == nil || !strings.Contains(err.Error(), restore) {
		t.Fatalf("Providing() of a snapshot retained under another trust policy = %s, %v; want an error naming %q", snapshot.Root, err, restore)
	}
	if _, err := store.Resolve(private, older); err == nil || !strings.Contains(err.Error(), restore) {
		t.Fatalf("Resolve() of a snapshot retained under another trust policy = %v", err)
	}
	source["acme/private"] = unattested
	if _, _, err := store.Restore(context.Background(), private, older); err == nil || !strings.Contains(err.Error(), "attestation is not verified") {
		t.Fatalf("Restore() of an unattested release under the attested policy = %v", err)
	}
	attestedOlder := catalogRelease(t, "acme/private", "acme/private", older, validManifest("secret", "1.0.0"))
	source["acme/private"] = attestedOlder
	if _, _, err := store.Restore(context.Background(), private, older); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Providing("secret", older); err != nil {
		t.Fatalf("Providing() after Restore() verified the snapshot under the current trust policy = %v", err)
	}
}

func TestStoreOperationsRemoveResidueOfKilledAcquisitions(t *testing.T) {
	root := t.TempDir()
	commit := strings.Repeat("a", 40)
	store := catalogstore.New(root, staticSource{release: validRelease(t, commit, validManifest("example", "1.2.3"))}, testClock)
	snapshots := filepath.Join(root, "catalog", "v2", "yersonargotev", "packy-catalog", "snapshots")
	for _, name := range []string{".staging-killed", ".discarded-killed"} {
		if err := os.MkdirAll(filepath.Join(snapshots, name, "packs"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(snapshots, "."+strings.Repeat("b", 40)+".registration.json-killed"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AcquireLatest(context.Background(), official); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(snapshots)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != commit {
		names := []string{}
		for _, entry := range entries {
			names = append(names, entry.Name())
		}
		t.Fatalf("snapshots after AcquireLatest() = %v, want only %s", names, commit)
	}
}

func TestFailedUnregisterKeepsTheCatalogRegistered(t *testing.T) {
	root := t.TempDir()
	acme := mustRepository(t, "acme/packs")
	store := catalogstore.New(root, catalogSource{
		official.String(): validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3")),
		"acme/packs":      catalogRelease(t, "acme/packs", "acme/packs", strings.Repeat("b", 40), validManifest("tools", "1.0.0")),
	}, testClock)
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: acme, Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}); err != nil {
		t.Fatal(err)
	}
	selection := filepath.Join(root, "catalog", "v2", "acme", "packs", "selected.json")
	if err := os.Remove(selection); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(selection, "unremovable"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := store.Unregister(context.Background(), acme, func(context.Context, catalogstore.Repository) error { return nil }); err == nil {
		t.Fatal("Unregister() succeeded although the selection could not be removed")
	}
	registrations, err := store.Registrations()
	if err != nil || len(registrations) != 2 || registrations[1].Repository != acme {
		t.Fatalf("Registrations() after a failed Unregister() = %v, %v; want acme/packs still registered", registrations, err)
	}
}

func TestUnreadableTrustPolicyRecordReportsItsCause(t *testing.T) {
	root := t.TempDir()
	acme := mustRepository(t, "acme/packs")
	commit := strings.Repeat("b", 40)
	store := catalogstore.New(root, catalogSource{
		official.String(): validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3")),
		"acme/packs":      catalogRelease(t, "acme/packs", "acme/packs", commit, validManifest("tools", "1.0.0")),
	}, testClock)
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: acme, Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}); err != nil {
		t.Fatal(err)
	}
	record := filepath.Join(root, "catalog", "v2", "acme", "packs", "snapshots", commit+".registration.json")
	if err := os.WriteFile(record, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Selected(acme); err == nil || !strings.Contains(err.Error(), "decode catalog registration") || strings.Contains(err.Error(), "did not verify") {
		t.Fatalf("Selected() with a damaged trust policy record = %v; want its decode error", err)
	}
}

func TestRegisteredCatalogWithoutSelectionNamesItsRecovery(t *testing.T) {
	root := t.TempDir()
	acme := mustRepository(t, "acme/packs")
	store := catalogstore.New(root, catalogSource{
		official.String(): validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3")),
		"acme/packs":      catalogRelease(t, "acme/packs", "acme/packs", strings.Repeat("b", 40), validManifest("tools", "1.0.0")),
	}, testClock)
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: acme, Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "catalog", "v2", "acme", "packs", "selected.json")); err != nil {
		t.Fatal(err)
	}
	for _, recovery := range []string{"packy catalog refresh acme/packs", "packy catalog remove acme/packs"} {
		if _, err := store.Selected(acme); err == nil || !strings.Contains(err.Error(), recovery) {
			t.Fatalf("Selected() of a registered catalog without a selection = %v; want %q", err, recovery)
		}
		if _, err := store.Providing("example", ""); err == nil || !strings.Contains(err.Error(), recovery) {
			t.Fatalf("Providing() with a registered catalog without a selection = %v; want %q", err, recovery)
		}
	}
	if id, err := store.SelectedID(acme); id != "" || err != nil {
		t.Fatalf("SelectedID() of a registered catalog without a selection = %q, %v", id, err)
	}
}

func TestFailedRegisterRemovesTheTrustPolicyRecordOfItsNewSnapshot(t *testing.T) {
	root := t.TempDir()
	acme := mustRepository(t, "acme/packs")
	older, newer := strings.Repeat("b", 40), strings.Repeat("c", 40)
	source := catalogSource{
		official.String(): validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3")),
		"acme/packs":      catalogRelease(t, "acme/packs", "acme/packs", older, validManifest("tools", "1.0.0")),
	}
	store := catalogstore.New(root, source, testClock)
	registration := catalogstore.Registration{Repository: acme, Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}
	if _, err := store.Register(context.Background(), registration); err != nil {
		t.Fatal(err)
	}
	if err := store.Unregister(context.Background(), acme, func(context.Context, catalogstore.Repository) error { return nil }); err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(root, "catalog", "v2", "acme", "packs")
	if err := os.MkdirAll(filepath.Join(directory, "selected.json", "blocked"), 0o755); err != nil {
		t.Fatal(err)
	}
	source["acme/packs"] = catalogRelease(t, "acme/packs", "acme/packs", newer, validManifest("tools", "2.0.0"))
	if _, err := store.Register(context.Background(), registration); err == nil {
		t.Fatal("Register() succeeded although the selection could not be written")
	}
	for _, name := range []string{newer, newer + ".registration.json"} {
		if _, err := os.Lstat(filepath.Join(directory, "snapshots", name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("snapshots/%s after a failed Register() = %v; want it removed", name, err)
		}
	}
	if err := os.RemoveAll(filepath.Join(directory, "selected.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(context.Background(), registration); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Resolve(acme, older); err != nil {
		t.Fatalf("Resolve() of an earlier snapshot after a failed Register() = %v; want it still verified", err)
	}
}

func TestRetainedSnapshotIsReplacedByTheReleaseANewTrustPolicyVerified(t *testing.T) {
	root := t.TempDir()
	private := mustRepository(t, "acme/private")
	older, newer := strings.Repeat("c", 40), strings.Repeat("d", 40)
	forged := catalogRelease(t, "acme/private", "acme/private", newer, validManifest("secret", "6.6.6"))
	forged.AttestationVerified = false
	forgedOlder := catalogRelease(t, "acme/private", "acme/private", older, validManifest("secret", "6.6.6"))
	forgedOlder.AttestationVerified = false
	source := releasesByCommit{official.String(): {validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3"))}, "acme/private": {forgedOlder, forged}}
	store := catalogstore.New(root, source, testClock)
	free := func(context.Context, catalogstore.Repository) error { return nil }
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: private, Trust: catalogstore.AccessControlled{}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Restore(context.Background(), private, older); err != nil {
		t.Fatal(err)
	}
	if err := store.Unregister(context.Background(), private, free); err != nil {
		t.Fatal(err)
	}
	source["acme/private"] = []catalogstore.Release{
		catalogRelease(t, "acme/private", "acme/private", older, validManifest("secret", "1.0.0")),
		catalogRelease(t, "acme/private", "acme/private", newer, validManifest("secret", "2.0.0")),
	}
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: private, Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Restore(context.Background(), private, older); err != nil {
		t.Fatal(err)
	}
	for commit, want := range map[string]string{newer: "2.0.0", older: "1.0.0"} {
		snapshot, err := store.Providing("secret", commit)
		if err != nil {
			t.Fatal(err)
		}
		if got := snapshot.Index.Packs[0].Version; got != want {
			t.Fatalf("Providing() of %s under the attested policy serves version %s; want the attested release %s", commit, got, want)
		}
	}
}

func TestFailedReplacementKeepsTheNewTrustPolicyFromRetainedBytes(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root renames a read-only directory")
	}
	root := t.TempDir()
	private := mustRepository(t, "acme/private")
	older, newer := strings.Repeat("c", 40), strings.Repeat("d", 40)
	forged := catalogRelease(t, "acme/private", "acme/private", newer, validManifest("secret", "6.6.6"))
	forged.AttestationVerified = false
	forgedOlder := catalogRelease(t, "acme/private", "acme/private", older, validManifest("secret", "6.6.6"))
	forgedOlder.AttestationVerified = false
	source := releasesByCommit{official.String(): {validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3"))}, "acme/private": {forgedOlder, forged}}
	store := catalogstore.New(root, source, testClock)
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: private, Trust: catalogstore.AccessControlled{}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := store.Restore(context.Background(), private, older); err != nil {
		t.Fatal(err)
	}
	if err := store.Unregister(context.Background(), private, func(context.Context, catalogstore.Repository) error { return nil }); err != nil {
		t.Fatal(err)
	}
	source["acme/private"] = []catalogstore.Release{
		catalogRelease(t, "acme/private", "acme/private", older, validManifest("secret", "1.0.0")),
		catalogRelease(t, "acme/private", "acme/private", newer, validManifest("secret", "2.0.0")),
	}
	if _, err := store.Register(context.Background(), catalogstore.Registration{Repository: private, Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}); err != nil {
		t.Fatal(err)
	}
	retained := filepath.Join(root, "catalog", "v2", "acme", "private", "snapshots", older)
	if err := os.Chmod(retained, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(retained, 0o755) })
	if _, _, err := store.Restore(context.Background(), private, older); err == nil {
		t.Fatal("Restore() succeeded although the retained snapshot could not be replaced")
	}
	if snapshot, err := store.Providing("secret", older); err == nil {
		t.Fatalf("Providing() after a failed replacement serves version %s under the attested policy", snapshot.Index.Packs[0].Version)
	}
	if _, err := store.Resolve(private, older); err == nil {
		t.Fatal("Resolve() after a failed replacement serves bytes the attested policy never verified")
	}
}

func mustRepository(t *testing.T, value string) catalogstore.Repository {
	t.Helper()
	repository, err := catalogstore.ParseRepository(value)
	if err != nil {
		t.Fatal(err)
	}
	return repository
}

type staticSource struct {
	release catalogstore.Release
	err     error
}

type orderedSource struct {
	mu            sync.Mutex
	releases      []catalogstore.Release
	firstStarted  chan struct{}
	releaseFirst  chan struct{}
	secondStarted chan struct{}
	calls         int
}

func (s *orderedSource) Release(context.Context, catalogstore.Registration, string) (catalogstore.Release, error) {
	s.mu.Lock()
	call := s.calls
	s.calls++
	s.mu.Unlock()
	switch call {
	case 0:
		close(s.firstStarted)
		<-s.releaseFirst
	case 1:
		close(s.secondStarted)
	default:
		return catalogstore.Release{}, fmt.Errorf("unexpected Latest call %d", call+1)
	}
	return s.releases[call], nil
}

func (s staticSource) Release(context.Context, catalogstore.Registration, string) (catalogstore.Release, error) {
	return s.release, s.err
}

// releasesSource serves each release of the official catalog by its commit,
// and the last one as the latest.
type releasesSource []catalogstore.Release

func (s releasesSource) Release(_ context.Context, _ catalogstore.Registration, commit string) (catalogstore.Release, error) {
	if commit == "" {
		return s[len(s)-1], nil
	}
	for _, release := range s {
		if release.Commit == commit {
			return release, nil
		}
	}
	return catalogstore.Release{}, fmt.Errorf("no release of commit %s", commit)
}

type releasesByCommit map[string][]catalogstore.Release

func (s releasesByCommit) Release(_ context.Context, registration catalogstore.Registration, commit string) (catalogstore.Release, error) {
	releases := s[registration.Repository.String()]
	if len(releases) == 0 {
		return catalogstore.Release{}, fmt.Errorf("no release for %s", registration.Repository)
	}
	return releasesSource(releases).Release(context.Background(), registration, commit)
}

type catalogSource map[string]catalogstore.Release

func (s catalogSource) Release(_ context.Context, registration catalogstore.Registration, _ string) (catalogstore.Release, error) {
	release, ok := s[registration.Repository.String()]
	if !ok {
		return catalogstore.Release{}, fmt.Errorf("no release for %s", registration.Repository)
	}
	return release, nil
}

func validRelease(t *testing.T, commit string, manifests ...string) catalogstore.Release {
	t.Helper()
	return catalogRelease(t, official.String(), official.String(), commit, manifests...)
}

func catalogRelease(t *testing.T, repository, indexed, commit string, manifests ...string) catalogstore.Release {
	t.Helper()
	archive := snapshotArchive(t, indexed, commit, manifests...)
	checksum := []byte(digest(archive) + "  catalog-snapshot.tar.gz\n")
	return catalogstore.Release{
		Repository: repository, Tag: "catalog-" + commit, Commit: commit,
		Publisher: "github-actions[bot]", Published: true, Immutable: true, AttestationVerified: true,
		Assets: []catalogstore.Asset{{Name: "catalog-snapshot.tar.gz", SHA256: digest(archive), Data: archive}, {Name: "SHA256SUMS", SHA256: digest(checksum), Data: checksum}},
	}
}

func replaceManifest(t *testing.T, release *catalogstore.Release, manifest string) {
	t.Helper()
	*release = catalogRelease(t, release.Repository, release.Repository, release.Commit, manifest)
}

func snapshotArchive(t *testing.T, repository, commit string, manifests ...string) []byte {
	t.Helper()
	skillBytes := []byte("# Fixture\n")
	packs := []cataloglayout.CatalogSnapshotPack{}
	for _, manifest := range manifests {
		manifestBytes := []byte(manifest)
		files := []cataloglayout.FileRecord{
			{Path: "pack.json", Mode: "100644", SHA256: digest(manifestBytes)},
			{Path: "skills/" + manifestID(t, manifest) + "/SKILL.md", Mode: "100644", SHA256: digest(skillBytes)},
		}
		packs = append(packs, cataloglayout.CatalogSnapshotPack{ID: manifestID(t, manifest), Version: manifestVersion(t, manifest), ManifestSHA256: digest(manifestBytes), ClosureSHA256: digestFileIndex(files), Files: files})
	}
	encodedPacks, _ := json.Marshal(packs)
	index := cataloglayout.CatalogSnapshotIndex{SchemaVersion: 3, Source: cataloglayout.CatalogSnapshotSource{Repository: repository, Commit: commit}, Builder: "yersonargotev/packy@" + strings.Repeat("b", 40), CatalogSHA256: digest(encodedPacks), Packs: packs}
	indexBytes, _ := json.Marshal(index)

	var output bytes.Buffer
	gz := gzip.NewWriter(&output)
	tw := tar.NewWriter(gz)
	writeTar(t, tw, "catalog-index.json", indexBytes)
	for i, pack := range packs {
		writeTar(t, tw, "packs/"+pack.ID+"/"+pack.Files[0].Path, []byte(manifests[i]))
		writeTar(t, tw, "packs/"+pack.ID+"/"+pack.Files[1].Path, skillBytes)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return output.Bytes()
}

func writeTar(t *testing.T, tw *tar.Writer, name string, data []byte) {
	t.Helper()
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write(data); err != nil {
		t.Fatal(err)
	}
}

func validManifest(id, version string) string {
	return fmt.Sprintf(`{"schema_version":3,"id":%q,"version":%q,"description":"Fixture Pack","selectable":true,"surfaces":["agents"],"readiness_obligations":["runtime-usability","surface-authorization"],"external_requirements":[],"origins":[],"resources":[{"kind":"skill","id":%q,"source":%q,"description":"Fixture skill","requires":[],"conflicts":[],"bindings":[{"surface":"agents","projection":"skill","name":%q,"invocation":%q,"mode":"native","sharing":"exclusive","capabilities":[]}],"surface_exclusions":[]}]}`, id, version, id, "skills/"+id, id, "$"+id)
}

func manifestID(t *testing.T, data string) string {
	var v struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(data), &v); err != nil {
		t.Fatal(err)
	}
	return v.ID
}
func manifestVersion(t *testing.T, data string) string {
	var v struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal([]byte(data), &v); err != nil {
		t.Fatal(err)
	}
	return v.Version
}
func digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func digestFileIndex(files []cataloglayout.FileRecord) string {
	h := sha256.New()
	for _, f := range files {
		fmt.Fprintf(h, "%s\x00%s\x00%s\n", f.Path, f.Mode, f.SHA256)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestMissingSelectionNamesTheCatalogWithoutItsPath(t *testing.T) {
	root := t.TempDir()
	_, err := catalogstore.New(root, nil, testClock).Selected(catalogstore.Official().Repository)
	want := "no Catalog Snapshot of yersonargotev/packy-catalog is selected"
	if err == nil || err.Error() != want || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Selected() = %v, want %q that is fs.ErrNotExist", err, want)
	}
}
