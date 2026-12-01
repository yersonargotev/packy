package catalogstore_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/catalogstore"
)

// Each Store stands for one invocation: it checks a retained Catalog Snapshot
// once, and the next invocation's Store checks every file and its content again.
func TestStoreChecksASnapshotOnceAndTheNextStoreChecksItAgain(t *testing.T) {
	skill := filepath.Join("packs", "example", "skills", "example", "SKILL.md")
	for _, test := range []struct {
		name   string
		change func(root string) error
		want   string
	}{
		{"modified file", func(root string) error { return os.WriteFile(filepath.Join(root, skill), []byte("tampered\n"), 0o644) }, "does not match its indexed identity"},
		{"missing file", func(root string) error { return os.Remove(filepath.Join(root, skill)) }, "do not exactly match the index"},
		{"extra file", func(root string) error {
			return os.WriteFile(filepath.Join(root, "packs", "example", "extra.md"), []byte("added\n"), 0o644)
		}, "do not exactly match the index"},
	} {
		t.Run(test.name, func(t *testing.T) {
			dataRoot, commit := t.TempDir(), strings.Repeat("a", 40)
			if _, err := catalogstore.New(dataRoot, staticSource{release: validRelease(t, commit, validManifest("example", "1.2.3"))}).AcquireLatest(context.Background(), official); err != nil {
				t.Fatal(err)
			}
			store := catalogstore.New(dataRoot, nil)
			checked, err := store.Selected(official)
			if err != nil {
				t.Fatal(err)
			}
			if err := test.change(checked.Root); err != nil {
				t.Fatal(err)
			}
			if snapshot, err := store.Selected(official); err != nil || snapshot.Root != checked.Root {
				t.Fatalf("Selected() from the Store that checked the snapshot = %#v, %v", snapshot, err)
			}
			if id, err := store.SelectedID(official); err != nil || id != commit {
				t.Fatalf("SelectedID() from the Store that checked the snapshot = %q, %v", id, err)
			}
			if root, err := store.Resolve(official, commit); err != nil || root != checked.Root {
				t.Fatalf("Resolve() from the Store that checked the snapshot = %q, %v", root, err)
			}
			if snapshot, err := store.Providing("example", commit); err != nil || snapshot.Root != checked.Root {
				t.Fatalf("Providing() from the Store that checked the snapshot = %#v, %v", snapshot, err)
			}

			restore := "run `packy catalog restore yersonargotev/packy-catalog " + commit + "`"
			next := func() *catalogstore.Store { return catalogstore.New(dataRoot, nil) }
			if _, err := next().Selected(official); err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), restore) {
				t.Fatalf("Selected() from a new Store = %v; want %q and %q", err, test.want, restore)
			}
			if _, err := next().Resolve(official, commit); err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), restore) {
				t.Fatalf("Resolve() from a new Store = %v; want %q and %q", err, test.want, restore)
			}
			if _, err := next().Providing("example", commit); err == nil || !strings.Contains(err.Error(), test.want) || !strings.Contains(err.Error(), restore) {
				t.Fatalf("Providing() from a new Store = %v; want %q and %q", err, test.want, restore)
			}
		})
	}
}

func TestNextStoreRejectsASnapshotTheCurrentTrustPolicyDidNotVerify(t *testing.T) {
	root := t.TempDir()
	private := mustRepository(t, "acme/private")
	older, newer := strings.Repeat("c", 40), strings.Repeat("d", 40)
	source := catalogSource{
		official.String(): validRelease(t, strings.Repeat("a", 40), validManifest("example", "1.2.3")),
		"acme/private":    catalogRelease(t, "acme/private", "acme/private", older, validManifest("secret", "1.0.0")),
	}
	if _, err := catalogstore.New(root, source).Register(context.Background(), catalogstore.Registration{Repository: private, Trust: catalogstore.AccessControlled{}}); err != nil {
		t.Fatal(err)
	}
	store := catalogstore.New(root, nil)
	if _, err := store.Resolve(private, older); err != nil {
		t.Fatalf("Resolve() under the trust policy that verified the snapshot = %v", err)
	}

	other := catalogstore.New(root, source)
	if err := other.Unregister(context.Background(), private, func(context.Context, catalogstore.Repository) error { return nil }); err != nil {
		t.Fatal(err)
	}
	source["acme/private"] = catalogRelease(t, "acme/private", "acme/private", newer, validManifest("secret", "2.0.0"))
	if _, err := other.Register(context.Background(), catalogstore.Registration{Repository: private, Trust: catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}); err != nil {
		t.Fatal(err)
	}

	want, restore := "did not verify it", "run `packy catalog restore acme/private "+older+"`"
	for name, current := range map[string]*catalogstore.Store{"the Store that checked it": store, "a new Store": catalogstore.New(root, nil)} {
		if _, err := current.Resolve(private, older); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), restore) {
			t.Fatalf("Resolve() from %s = %v; want %q and %q", name, err, want, restore)
		}
		if _, err := current.Providing("secret", older); err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), restore) {
			t.Fatalf("Providing() from %s = %v; want %q and %q", name, err, want, restore)
		}
	}
}

func TestStoreChecksSnapshotsAgainAfterItLocksTheStore(t *testing.T) {
	commit := strings.Repeat("a", 40)
	source := catalogSource{official.String(): validRelease(t, commit, validManifest("example", "1.2.3"))}
	store := catalogstore.New(t.TempDir(), source)
	snapshot, err := store.AcquireLatest(context.Background(), official)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Selected(official); err != nil {
		t.Fatal(err)
	}
	tamper(t, snapshot.Root)
	if _, err := store.Selected(official); err != nil {
		t.Fatalf("Selected() of a snapshot this Store already checked = %v", err)
	}
	delete(source, official.String())
	if _, err := store.AcquireLatest(context.Background(), official); err == nil {
		t.Fatal("AcquireLatest() without a release succeeded")
	}
	restore := "run `packy catalog restore yersonargotev/packy-catalog " + commit + "`"
	if _, err := store.Selected(official); err == nil || !strings.Contains(err.Error(), restore) {
		t.Fatalf("Selected() after a refresh = %v; want %q", err, restore)
	}
}

func TestStoreReportsEachIntegrityCheckItRuns(t *testing.T) {
	commit := strings.Repeat("a", 40)
	dataRoot := t.TempDir()
	if _, err := catalogstore.New(dataRoot, staticSource{release: validRelease(t, commit, validManifest("example", "1.2.3"))}).AcquireLatest(context.Background(), official); err != nil {
		t.Fatal(err)
	}
	store := catalogstore.New(dataRoot, nil)
	var checks []string
	store.ObserveIntegrityChecks(func(repository catalogstore.Repository, id string) {
		checks = append(checks, repository.String()+"@"+id)
	})
	for range 2 {
		if _, err := store.Selected(official); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Resolve(official, commit); err != nil {
			t.Fatal(err)
		}
	}
	if want := official.String() + "@" + commit; len(checks) != 1 || checks[0] != want {
		t.Fatalf("integrity checks = %v; want only %s", checks, want)
	}
}

func TestSnapshotValidationReportsTheFirstInvalidPackInIndexOrder(t *testing.T) {
	manifests := []string{}
	for i := range 24 {
		id := fmt.Sprintf("pack-%02d", i)
		manifest := validManifest(id, "1.0.0")
		switch i {
		case 5:
			manifest = strings.Replace(manifest, "\"source\":\"skills/"+id+"\"", "\"source\":\"skills/missing\"", 1)
		case 6, 17:
			manifest = strings.Replace(manifest, "\"selectable\":true", "\"selectable\":true,\"future\":true", 1)
		}
		manifests = append(manifests, manifest)
	}
	release := validRelease(t, strings.Repeat("a", 40), manifests...)
	for range 10 {
		_, err := catalogstore.New(t.TempDir(), staticSource{release: release}).AcquireLatest(context.Background(), official)
		if err == nil || !strings.HasPrefix(err.Error(), "validate Catalog Snapshot Pack \"pack-05\": ") {
			t.Fatalf("AcquireLatest() = %v; want the error of pack-05, the first invalid Pack in the index", err)
		}
	}
}
