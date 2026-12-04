// Package store owns registration, acquisition, validation, retention,
// and selection of immutable Catalog Snapshots of registered GitHub catalogs.
package store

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
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	cataloglayout "github.com/yersonargotev/packy/internal/catalog/layout"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/platform/filelock"
)

const (
	publisher         = "github-actions[bot]"
	archiveAsset      = "catalog-snapshot.tar.gz"
	checksumAsset     = "SHA256SUMS"
	registrationFile  = "registration.json"
	selectionFile     = "selected.json"
	maxArchiveBytes   = 96 << 20
	maxExtractedBytes = 64 << 20
	maxFileBytes      = 8 << 20
	maxFiles          = 2048
)

var (
	commitPattern  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	digestPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
	idPattern      = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	builderPattern = regexp.MustCompile(`^yersonargotev/packy@[0-9a-f]{40}$`)
)

// ErrEarlierLayout reports a Catalog Store that holds only the layout that
// predates catalog registrations.
var ErrEarlierLayout error = failurecode.Error{Code: failurecode.CatalogUnavailable, Message: "the Catalog Store holds only the layout that predates catalog registrations, which this Packy does not read; follow " + capabilitypack.CatalogAdoptionGuide}

// Source is the network boundary used only by explicit acquisition.
type Source interface {
	// Release reads the release of one commit of a catalog, or its latest
	// release when commit is empty.
	Release(ctx context.Context, registration Registration, commit string) (Release, error)
}

// Release is the complete downloaded evidence for one GitHub release.
type Release struct {
	Repository          string
	Tag                 string
	Commit              string
	Publisher           string
	Published           bool
	Draft               bool
	Prerelease          bool
	Immutable           bool
	AttestationVerified bool
	Assets              []Asset
}

// Asset carries GitHub's API digest together with the downloaded bytes.
type Asset struct {
	Name   string
	SHA256 string
	Data   []byte
}

// Snapshot identifies one retained immutable Catalog Snapshot.
type Snapshot struct {
	ID     string
	Commit string
	Tag    string
	Root   string
	Index  cataloglayout.CatalogSnapshotIndex
}

// Store is a filesystem-backed Catalog Snapshot store keyed by catalog
// registration. Each catalog keeps its selection and retained snapshots below
// catalog/v2/<owner>/<repo>. Every catalog except the built-in official one
// also keeps its registration.json there, and beside each retained snapshot
// the registration whose trust policy verified it.
//
// A Store runs the Catalog Snapshot integrity check of each retained snapshot
// once under each registration and serves later reads from that result, so one
// Store belongs to one invocation. It checks again after it locks the store for
// a change. A passed check of settled files leaves an integrity record, so a
// later invocation whose files still match it skips hashing and validating
// the content again (ADR 0052).
type Store struct {
	root       string
	source     Source
	mu         sync.Mutex
	checking   sync.Mutex // held while a check runs, so concurrent reads check once
	checked    map[checkKey]Snapshot
	generation int
	observe    func(Repository, string)
	clock      func() time.Time
}

type checkKey struct {
	registration Registration
	id           string
}

// DefaultDataRoot returns Packy's user data root.
func DefaultDataRoot(home string) string {
	return filepath.Join(home, ".local", "share", "packy")
}

// New constructs the default catalog store beneath a caller-provided data root.
func New(dataRoot string, source Source, clock func() time.Time) *Store {
	return &Store{root: filepath.Join(dataRoot, "catalog"), source: source, clock: clock}
}

// ObserveIntegrityChecks calls observe with the repository and snapshot ID of
// each Catalog Snapshot integrity check that the Store runs from then on.
func (s *Store) ObserveIntegrityChecks(observe func(repository Repository, snapshotID string)) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.observe = observe
}

// AcquireLatest downloads, fully validates, retains, and finally selects the
// latest immutable snapshot of a registered catalog.
func (s *Store) AcquireLatest(ctx context.Context, repository Repository) (Snapshot, error) {
	snapshot, _, err := s.acquireLatest(ctx, repository)
	return snapshot, err
}

// acquireLatest is AcquireLatest that also reports whether the selection
// changed.
func (s *Store) acquireLatest(ctx context.Context, repository Repository) (Snapshot, bool, error) {
	guard, err := s.lock(ctx)
	if err != nil {
		return Snapshot{}, false, err
	}
	defer guard.Release()
	return s.selectLatest(ctx, repository)
}

// selectLatest retains and selects the latest snapshot under the store lock.
// changed reports that the selection names another snapshot than before, or
// that the previous selection was absent or unreadable.
func (s *Store) selectLatest(ctx context.Context, repository Repository) (snapshot Snapshot, changed bool, err error) {
	registration, err := s.registration(repository)
	if err != nil {
		return Snapshot{}, false, err
	}
	snapshot, _, err = s.retain(ctx, registration, "")
	if err != nil {
		return Snapshot{}, false, err
	}
	before, beforeErr := s.readSelection(repository)
	if err := writeDocument(s.catalog(repository), selectionFile, newSelection(repository, snapshot.ID)); err != nil {
		return Snapshot{}, false, fmt.Errorf("select Catalog Snapshot: %w", err)
	}
	return snapshot, beforeErr != nil || before != snapshot.ID, nil
}

// Refresh is the outcome of refreshing one registered catalog. SnapshotID
// names the selection after the refresh. Changed reports that a successful
// refresh selected another Catalog Snapshot than the one selected before it,
// or the first one. A failed refresh keeps the previous selection. SnapshotID
// is empty when the catalog had none or when Err reports it unreadable.
type Refresh struct {
	Repository Repository
	SnapshotID string
	Changed    bool
	Err        error
}

// RefreshCatalogs acquires and selects the latest Catalog Snapshot of each
// given registered catalog in order. A failed catalog keeps its previous selection
// and does not stop the others. acquiring runs before each acquisition and
// refreshed after it. RefreshCatalogs stops at the first error from refreshed.
func (s *Store) RefreshCatalogs(ctx context.Context, registrations []Registration, acquiring func(Repository), refreshed func(Refresh) error) error {
	for _, registration := range registrations {
		acquiring(registration.Repository)
		refresh := Refresh{Repository: registration.Repository}
		snapshot, changed, err := s.acquireLatest(ctx, registration.Repository)
		if err == nil {
			refresh.SnapshotID, refresh.Changed = snapshot.ID, changed
		} else {
			if failurecode.Of(err) == failurecode.Unclassified {
				err = failurecode.Wrap(failurecode.CatalogAcquisitionFailed, err)
			}
			refresh.Err = err
			previous, selectionErr := s.SelectedID(registration.Repository)
			if selectionErr != nil {
				refresh.Err = fmt.Errorf("%w; the previous selection is unreadable: %v", err, selectionErr)
			}
			refresh.SnapshotID = previous
		}
		if err := refreshed(refresh); err != nil {
			return err
		}
	}
	return nil
}

// Register acquires, validates, and selects the initial snapshot of a new
// catalog, then records its registration. When the official catalog has no
// selection, Register first selects its latest snapshot, so the new catalog's
// Pack IDs are always checked against it. A failed registration leaves no
// registration, selection, or newly retained snapshot of the new catalog
// behind.
func (s *Store) Register(ctx context.Context, registration Registration) (Snapshot, error) {
	if err := registration.validate(); err != nil {
		return Snapshot{}, err
	}
	if registration.Repository == Official().Repository {
		return Snapshot{}, fmt.Errorf("catalog %s is built in and always registered", registration.Repository)
	}
	guard, err := s.lock(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	defer guard.Release()
	directory := s.catalog(registration.Repository)
	if _, err := os.Lstat(filepath.Join(directory, registrationFile)); err == nil {
		return Snapshot{}, fmt.Errorf("catalog %s is already registered", registration.Repository)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return Snapshot{}, fmt.Errorf("inspect catalog %s registration: %w", registration.Repository, err)
	}
	if _, err := s.readSelection(Official().Repository); errors.Is(err, fs.ErrNotExist) {
		if _, _, err := s.selectLatest(ctx, Official().Repository); err != nil {
			return Snapshot{}, fmt.Errorf("select the official catalog first: %w", err)
		}
	} else if err != nil {
		return Snapshot{}, err
	}
	_, statErr := os.Lstat(directory)
	fresh := errors.Is(statErr, fs.ErrNotExist)
	snapshot, placed, err := s.retain(ctx, registration, "")
	if err == nil {
		err = writeDocument(directory, selectionFile, newSelection(registration.Repository, snapshot.ID))
	}
	if err == nil {
		err = writeDocument(directory, registrationFile, encodeRegistration(registration))
	}
	if err != nil {
		if fresh {
			_ = os.RemoveAll(directory)
			_ = os.Remove(filepath.Dir(directory))
		} else {
			_ = os.Remove(filepath.Join(directory, selectionFile))
			if placed == created {
				_ = os.RemoveAll(snapshot.Root)
				_ = os.Remove(verificationRecord(snapshot.Root))
				_ = os.Remove(integrityRecord(snapshot.Root))
			}
		}
		return Snapshot{}, err
	}
	return snapshot, nil
}

// Restore downloads and validates the release of one exact commit of a
// registered catalog. When the retained snapshot of that commit is changed or
// missing, Restore puts the verified release in its place. It never changes
// the selection. restored reports whether the retained snapshot changed.
func (s *Store) Restore(ctx context.Context, repository Repository, commit string) (snapshot Snapshot, restored bool, err error) {
	if !commitPattern.MatchString(commit) {
		return Snapshot{}, false, fmt.Errorf("invalid Catalog Snapshot identity %q", commit)
	}
	guard, err := s.lock(ctx)
	if err != nil {
		return Snapshot{}, false, err
	}
	defer guard.Release()
	registration, err := s.registration(repository)
	if err != nil {
		return Snapshot{}, false, err
	}
	snapshot, placed, err := s.retain(ctx, registration, commit)
	return snapshot, placed != kept, err
}

// Unregister removes a catalog registration and its selection. Retained
// snapshots stay in place. inUse runs under the store lock and refuses the
// removal with its error, as when an installed Pack receipt names the catalog.
func (s *Store) Unregister(ctx context.Context, repository Repository, inUse func(context.Context, Repository) error) error {
	if repository == Official().Repository {
		return failurecode.Error{Code: failurecode.InvalidArguments, Message: fmt.Sprintf("catalog %s is built in and cannot be removed", repository)}
	}
	guard, err := s.lock(ctx)
	if err != nil {
		return err
	}
	defer guard.Release()
	if _, err := s.registration(repository); err != nil {
		return err
	}
	if err := inUse(ctx, repository); err != nil {
		return err
	}
	directory := s.catalog(repository)
	if err := os.Remove(filepath.Join(directory, selectionFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove catalog %s selection: %w", repository, err)
	}
	if err := os.Remove(filepath.Join(directory, registrationFile)); err != nil {
		return fmt.Errorf("remove catalog %s registration: %w", repository, err)
	}
	return nil
}

// Registrations returns the official registration followed by every other
// registered catalog in repository order.
func (s *Store) Registrations() ([]Registration, error) {
	paths, err := filepath.Glob(filepath.Join(s.layout(), "*", "*", registrationFile))
	if err != nil {
		return nil, err
	}
	sort.Strings(paths)
	result := []Registration{Official()}
	for _, path := range paths {
		registration, err := readRegistration(path)
		if err != nil {
			return nil, err
		}
		if registration.Repository == Official().Repository || path != filepath.Join(s.catalog(registration.Repository), registrationFile) {
			return nil, failurecode.Error{Code: failurecode.CatalogRegistrationFailed, Message: fmt.Sprintf("catalog registration %s does not match its location", path)}
		}
		result = append(result, registration)
	}
	return result, nil
}

// Selected returns the selected retained snapshot of a registered catalog
// without using Source.
func (s *Store) Selected(repository Repository) (Snapshot, error) {
	registration, err := s.registration(repository)
	if err != nil {
		return Snapshot{}, err
	}
	id, err := s.readSelection(repository)
	if err != nil {
		err = s.earlierLayout(repository, err)
		if errors.Is(err, fs.ErrNotExist) && recordsTrustPolicy(repository) {
			return Snapshot{}, fmt.Errorf("catalog %s is registered without a selection; run `packy catalog refresh %s` to select its latest Catalog Snapshot or `packy catalog remove %s` to finish removing it: %w", repository, repository, repository, err)
		}
		return Snapshot{}, err
	}
	return s.selected(registration, id)
}

// SelectedID returns the ID of the selected Catalog Snapshot of a registered
// catalog, or an empty ID when the catalog has no selection. A selection whose
// snapshot is unreadable fails.
func (s *Store) SelectedID(repository Repository) (string, error) {
	registration, err := s.registration(repository)
	if err != nil {
		return "", err
	}
	id, err := s.readSelection(repository)
	if errors.Is(err, fs.ErrNotExist) {
		if err := s.earlierLayout(repository, err); errors.Is(err, ErrEarlierLayout) {
			return "", err
		}
		return "", nil
	}
	if err != nil {
		return "", err
	}
	snapshot, err := s.selected(registration, id)
	return snapshot.ID, err
}

func (s *Store) selected(registration Registration, id string) (Snapshot, error) {
	snapshot, err := s.validateRetained(registration, id)
	if err != nil {
		return Snapshot{}, fmt.Errorf("selected Catalog Snapshot %s of %s: %w", id, registration.Repository, restorable(registration.Repository, id, err))
	}
	return snapshot, nil
}

// Resolve returns one retained snapshot root of a registered catalog without
// using Source.
func (s *Store) Resolve(repository Repository, snapshotID string) (string, error) {
	snapshot, err := s.retained(repository, snapshotID)
	return snapshot.Root, err
}

// ErrAmbiguousPack reports a Pack that more than one registered catalog
// provides at the requested Catalog Snapshot.
var ErrAmbiguousPack error = failurecode.Error{Code: failurecode.AmbiguousPack, Message: "several registered catalogs provide the Pack"}

// Providing returns the Catalog Snapshot of a registered catalog whose index
// lists packID, reading each catalog's selected snapshot, or its retained
// snapshot snapshotID when one is given. It fails with ErrAmbiguousPack when
// several catalogs provide the Pack there, as forks that share a commit can.
// When no catalog provides the Pack, it returns the error from reading
// snapshotID in the first catalog that retains it on disk. Otherwise it
// returns the official catalog's snapshot, or the error from reading it, so
// the caller reports the unknown Pack against the official catalog.
func (s *Store) Providing(packID, snapshotID string) (Snapshot, error) {
	registrations, err := s.Registrations()
	if err != nil {
		return Snapshot{}, err
	}
	var official Snapshot
	var officialErr, unreadable error
	var providing []Snapshot
	for _, registration := range registrations {
		var snapshot Snapshot
		var err error
		if snapshotID == "" {
			snapshot, err = s.Selected(registration.Repository)
		} else {
			snapshot, err = s.retained(registration.Repository, snapshotID)
		}
		if registration.Repository == Official().Repository {
			official, officialErr = snapshot, err
		} else if err != nil && snapshotID == "" {
			return Snapshot{}, fmt.Errorf("catalog %s: %w", registration.Repository, err)
		}
		if err != nil {
			if snapshotID != "" && unreadable == nil {
				if _, statErr := os.Lstat(s.snapshot(registration.Repository, snapshotID)); statErr == nil {
					unreadable = err
				}
			}
			continue
		}
		for _, pack := range snapshot.Index.Packs {
			if pack.ID == packID {
				providing = append(providing, snapshot)
			}
		}
	}
	switch {
	case len(providing) == 0 && unreadable != nil:
		return Snapshot{}, unreadable
	case len(providing) == 0:
		return official, officialErr
	case len(providing) == 1:
		return providing[0], nil
	}
	catalogs := make([]string, len(providing))
	for i, snapshot := range providing {
		catalogs[i] = snapshot.Index.Source.Repository + "@" + snapshot.ID
	}
	return Snapshot{}, fmt.Errorf("Pack %q is ambiguous: %w: %s; remove the catalog you do not use with `packy catalog remove <owner/repo>`", packID, ErrAmbiguousPack, strings.Join(catalogs, ", "))
}

func (s *Store) retained(repository Repository, snapshotID string) (Snapshot, error) {
	if !commitPattern.MatchString(snapshotID) {
		return Snapshot{}, fmt.Errorf("invalid Catalog Snapshot identity %q", snapshotID)
	}
	registration, err := s.registration(repository)
	if err != nil {
		return Snapshot{}, err
	}
	snapshot, err := s.validateRetained(registration, snapshotID)
	if err != nil {
		return Snapshot{}, fmt.Errorf("resolve Catalog Snapshot %s of %s: %w", snapshotID, repository, restorable(repository, snapshotID, s.earlierLayout(repository, err)))
	}
	return snapshot, nil
}

// validateRetained runs the Catalog Snapshot integrity check of a retained
// snapshot under registration, or returns the result of the check this Store
// already passed. Failures are never remembered.
func (s *Store) validateRetained(registration Registration, id string) (Snapshot, error) {
	key := checkKey{registration, id}
	s.checking.Lock()
	defer s.checking.Unlock()
	s.mu.Lock()
	snapshot, ok := s.checked[key]
	generation, observe := s.generation, s.observe
	s.mu.Unlock()
	if ok {
		return snapshot, nil
	}
	if observe != nil {
		observe(registration.Repository, id)
	}
	snapshot, err := s.checkRetained(registration, id)
	if err != nil {
		return Snapshot{}, err
	}
	s.mu.Lock()
	if s.generation == generation {
		if s.checked == nil {
			s.checked = map[checkKey]Snapshot{}
		}
		s.checked[key] = snapshot
	}
	s.mu.Unlock()
	return snapshot, nil
}

func (s *Store) checkRetained(registration Registration, id string) (Snapshot, error) {
	repository := registration.Repository
	root := s.snapshot(repository, id)
	index, err := checkSnapshot(root, repository, id, s.clock())
	if err != nil {
		return Snapshot{}, err
	}
	if recordsTrustPolicy(repository) {
		verified, err := readRegistration(verificationRecord(root))
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return Snapshot{}, fmt.Errorf("read the trust policy that verified it: %w", err)
		}
		if err != nil || verified != registration {
			return Snapshot{}, fmt.Errorf("the current trust policy of catalog %s did not verify it", repository)
		}
	}
	return snapshotFrom(index, "catalog-"+id, root), nil
}

func (s *Store) layout() string { return filepath.Join(s.root, "v2") }

func (s *Store) catalog(repository Repository) string {
	return filepath.Join(s.layout(), repository.owner, repository.name)
}

func (s *Store) snapshot(repository Repository, id string) string {
	return filepath.Join(s.catalog(repository), "snapshots", id)
}

func verificationRecord(root string) string { return root + "." + registrationFile }

func recordsTrustPolicy(repository Repository) bool { return repository != Official().Repository }

func (s *Store) lock(ctx context.Context) (*filelock.Guard, error) {
	if err := os.MkdirAll(s.layout(), 0o755); err != nil {
		return nil, fmt.Errorf("prepare catalog store: %w", err)
	}
	guard, err := filelock.Acquire(ctx, s.layout())
	if err != nil {
		return nil, fmt.Errorf("lock catalog store: %w", err)
	}
	s.mu.Lock()
	s.checked = nil
	s.generation++
	s.mu.Unlock()
	s.removeResidue()
	return guard, nil
}

func (s *Store) removeResidue() {
	for _, pattern := range []string{".staging-*", ".discarded-*", ".*." + registrationFile + "-*"} {
		residue, _ := filepath.Glob(filepath.Join(s.layout(), "*", "*", "snapshots", pattern))
		for _, path := range residue {
			_ = os.RemoveAll(path)
		}
	}
	residue, _ := filepath.Glob(filepath.Join(s.layout(), "*", "*", "integrity", ".*.json-*"))
	for _, path := range residue {
		_ = os.Remove(path)
	}
}

func (s *Store) registration(repository Repository) (Registration, error) {
	if repository == Official().Repository {
		return Official(), nil
	}
	if repository == (Repository{}) {
		return Registration{}, errors.New("catalog repository is required")
	}
	registration, err := readRegistration(filepath.Join(s.catalog(repository), registrationFile))
	if errors.Is(err, fs.ErrNotExist) {
		return Registration{}, failurecode.Error{Code: failurecode.UnknownCatalog, Message: fmt.Sprintf("catalog %s is not registered", repository)}
	}
	if err != nil {
		return Registration{}, err
	}
	if registration.Repository != repository {
		return Registration{}, fmt.Errorf("catalog %s registration names %s", repository, registration.Repository)
	}
	return registration, nil
}

// earlierLayout explains a missing retained file when a catalog has no
// current selection and the store still holds the layout that predates
// catalog registrations.
func (s *Store) earlierLayout(repository Repository, err error) error {
	if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if _, statErr := os.Lstat(filepath.Join(s.root, selectionFile)); statErr != nil {
		return err
	}
	if _, statErr := os.Lstat(filepath.Join(s.catalog(repository), selectionFile)); !errors.Is(statErr, fs.ErrNotExist) {
		return err
	}
	return fmt.Errorf("%s: %w", s.root, ErrEarlierLayout)
}

// placement reports what retain did to the retained snapshot of a release.
type placement int

const (
	kept     placement = iota // the retained snapshot already held the release
	replaced                  // the release replaced changed retained files
	created                   // the release became a new retained snapshot
)

// retain validates the release of commit, or the latest release when commit
// is empty, into the retained snapshots of a catalog without selecting it.
// Only the latest release is checked against the Pack IDs of other catalogs,
// because only it can become a new selection, and ADR 0046 checks Pack IDs
// only against selections.
func (s *Store) retain(ctx context.Context, registration Registration, commit string) (Snapshot, placement, error) {
	if s.source == nil {
		return Snapshot{}, kept, errors.New("catalog Source is required")
	}
	repository := registration.Repository
	release, err := s.source.Release(ctx, registration, commit)
	if err != nil {
		return Snapshot{}, kept, err
	}
	if commit != "" && release.Commit != commit {
		return Snapshot{}, kept, fmt.Errorf("catalog %s release of commit %s names commit %s", repository, commit, release.Commit)
	}
	assets, err := validateRelease(registration, release)
	if err != nil {
		return Snapshot{}, kept, err
	}
	if err := ctx.Err(); err != nil {
		return Snapshot{}, kept, err
	}
	snapshots := filepath.Join(s.catalog(repository), "snapshots")
	if err := os.MkdirAll(snapshots, 0o755); err != nil {
		return Snapshot{}, kept, fmt.Errorf("prepare catalog %s snapshots: %w", repository, err)
	}
	// Creating the integrity record directory here keeps the first read from
	// changing the catalog directory; a read creates it when it is missing.
	_ = os.MkdirAll(integrityRecords(snapshots), 0o755)
	stage, err := os.MkdirTemp(snapshots, ".staging-")
	if err != nil {
		return Snapshot{}, kept, fmt.Errorf("stage Catalog Snapshot: %w", err)
	}
	defer os.RemoveAll(stage)
	if err := extractSnapshot(ctx, assets[archiveAsset].Data, stage); err != nil {
		return Snapshot{}, kept, err
	}
	index, err := validateSnapshot(stage, repository, release.Commit)
	if err != nil {
		return Snapshot{}, kept, err
	}
	if commit == "" {
		if err := s.checkPackIDs(repository, index); err != nil {
			return Snapshot{}, kept, err
		}
	}
	destination := s.snapshot(repository, release.Commit)
	placed, err := place(stage, destination, repository, release.Commit, index.CatalogSHA256)
	if err != nil {
		return Snapshot{}, kept, err
	}
	snapshot := snapshotFrom(index, release.Tag, destination)
	if recordsTrustPolicy(repository) {
		if err := writeDocument(snapshots, filepath.Base(verificationRecord(destination)), encodeRegistration(registration)); err != nil {
			return snapshot, placed, fmt.Errorf("record the trust policy of Catalog Snapshot %s of %s: %w", release.Commit, repository, err)
		}
	}
	return snapshot, placed, nil
}

func place(stage, destination string, repository Repository, commit, catalogSHA256 string) (placement, error) {
	if _, err := os.Lstat(destination); errors.Is(err, fs.ErrNotExist) {
		if err := os.Rename(stage, destination); err != nil {
			return kept, fmt.Errorf("retain Catalog Snapshot: %w", err)
		}
		return created, nil
	} else if err != nil {
		return kept, fmt.Errorf("inspect retained Catalog Snapshot: %w", err)
	}
	if retained, err := validateSnapshot(destination, repository, commit); err == nil && retained.CatalogSHA256 == catalogSHA256 {
		return kept, nil
	}
	if err := restoreSnapshot(stage, destination); err != nil {
		return kept, fmt.Errorf("restore retained Catalog Snapshot %s of %s: %w", commit, repository, err)
	}
	return replaced, nil
}

// restorable names the command that restores a retained snapshot that fails
// to read. A store that holds only the earlier layout needs adoption instead.
func restorable(repository Repository, id string, err error) error {
	if errors.Is(err, ErrEarlierLayout) {
		return err
	}
	return fmt.Errorf("%w; run `packy catalog restore %s %s` to restore it", err, repository, id)
}

func restoreSnapshot(stage, destination string) error {
	discarded, err := os.MkdirTemp(filepath.Dir(destination), ".discarded-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(discarded)
	if err := os.Rename(destination, filepath.Join(discarded, "snapshot")); err != nil {
		return err
	}
	return os.Rename(stage, destination)
}

// checkPackIDs rejects a snapshot of one catalog that introduces a Pack ID
// already present in the selected snapshot of another registered catalog.
func (s *Store) checkPackIDs(repository Repository, index cataloglayout.CatalogSnapshotIndex) error {
	registrations, err := s.Registrations()
	if err != nil {
		return err
	}
	introduced := make(map[string]bool, len(index.Packs))
	for _, pack := range index.Packs {
		introduced[pack.ID] = true
	}
	for _, other := range registrations {
		if other.Repository == repository {
			continue
		}
		id, err := s.readSelection(other.Repository)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("check Pack IDs against catalog %s: %w", other.Repository, err)
		}
		selected, err := readIndex(s.snapshot(other.Repository, id))
		if err != nil {
			return fmt.Errorf("check Pack IDs against catalog %s: %w", other.Repository, restorable(other.Repository, id, err))
		}
		for _, pack := range selected.Packs {
			if !introduced[pack.ID] {
				continue
			}
			err := fmt.Errorf("Catalog Snapshot %s of %s introduces Pack %q, which selected Catalog Snapshot %s of %s already provides", index.Source.Commit, repository, pack.ID, id, other.Repository)
			if repository == Official().Repository {
				err = fmt.Errorf("%w; run `packy catalog remove %s` so the official catalog can be selected", err, other.Repository)
			}
			return err
		}
	}
	return nil
}

type selectionDocument struct {
	SchemaVersion int    `json:"schema_version"`
	Repository    string `json:"repository"`
	SnapshotID    string `json:"snapshot_id"`
}

func newSelection(repository Repository, id string) selectionDocument {
	return selectionDocument{SchemaVersion: 2, Repository: repository.String(), SnapshotID: id}
}

func (s *Store) readSelection(repository Repository) (string, error) {
	data, err := os.ReadFile(filepath.Join(s.catalog(repository), selectionFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", unselectedError{repository}
	}
	if err != nil {
		return "", fmt.Errorf("read selected Catalog Snapshot of %s: %w", repository, err)
	}
	var selection selectionDocument
	if err := strictDecode(data, &selection); err != nil {
		return "", fmt.Errorf("decode selected Catalog Snapshot of %s: %w", repository, err)
	}
	if selection != newSelection(repository, selection.SnapshotID) || !commitPattern.MatchString(selection.SnapshotID) {
		return "", fmt.Errorf("selected Catalog Snapshot of %s has invalid identity", repository)
	}
	return selection.SnapshotID, nil
}

type unselectedError struct{ repository Repository }

func (e unselectedError) Error() string {
	return fmt.Sprintf("no Catalog Snapshot of %s is selected", e.repository)
}

func (unselectedError) Unwrap() error { return fs.ErrNotExist }

func readRegistration(path string) (Registration, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Registration{}, failurecode.Wrap(failurecode.CatalogRegistrationFailed, fmt.Errorf("read catalog registration: %w", err))
	}
	var document registrationDocument
	if err := strictDecode(data, &document); err != nil {
		return Registration{}, failurecode.Wrap(failurecode.CatalogRegistrationFailed, fmt.Errorf("decode catalog registration %s: %w", path, err))
	}
	registration, err := decodeRegistration(document)
	if err != nil {
		return Registration{}, failurecode.Wrap(failurecode.CatalogRegistrationFailed, fmt.Errorf("decode catalog registration %s: %w", path, err))
	}
	return registration, nil
}

func validateRelease(registration Registration, release Release) (map[string]Asset, error) {
	repository := registration.Repository
	if release.Repository != repository.String() || release.Publisher != publisher {
		return nil, fmt.Errorf("catalog %s release does not have the expected repository and publisher metadata", repository)
	}
	if !release.Published || release.Draft || release.Prerelease || !release.Immutable {
		return nil, fmt.Errorf("catalog %s release must be published, stable, and immutable", repository)
	}
	if _, attested := registration.Trust.(Attested); attested && !release.AttestationVerified {
		return nil, fmt.Errorf("catalog %s artifact attestation is not verified", repository)
	}
	if !commitPattern.MatchString(release.Commit) || release.Tag != "catalog-"+release.Commit {
		return nil, errors.New("catalog release tag and source commit do not match")
	}
	if len(release.Assets) != 2 {
		return nil, errors.New("catalog release must contain exactly catalog-snapshot.tar.gz and SHA256SUMS")
	}
	assets := make(map[string]Asset, 2)
	for _, asset := range release.Assets {
		if asset.Name != archiveAsset && asset.Name != checksumAsset || assets[asset.Name].Name != "" {
			return nil, errors.New("catalog release must contain exactly catalog-snapshot.tar.gz and SHA256SUMS")
		}
		if len(asset.Data) > maxArchiveBytes {
			return nil, fmt.Errorf("catalog asset %q exceeds size limit", asset.Name)
		}
		apiDigest := strings.TrimPrefix(asset.SHA256, "sha256:")
		if !digestPattern.MatchString(apiDigest) || digest(asset.Data) != apiDigest {
			return nil, fmt.Errorf("catalog asset %q API SHA-256 does not match downloaded bytes", asset.Name)
		}
		assets[asset.Name] = asset
	}
	archiveDigest, err := parseChecksum(assets[checksumAsset].Data)
	if err != nil || archiveDigest != digest(assets[archiveAsset].Data) {
		return nil, errors.New("catalog archive checksum does not match downloaded bytes")
	}
	return assets, nil
}

func parseChecksum(data []byte) (string, error) {
	line := string(data)
	if !strings.HasSuffix(line, "\n") || strings.Count(line, "\n") != 1 {
		return "", errors.New("invalid checksum")
	}
	parts := strings.Split(strings.TrimSuffix(line, "\n"), "  ")
	if len(parts) != 2 || parts[1] != archiveAsset || !digestPattern.MatchString(parts[0]) {
		return "", errors.New("invalid checksum")
	}
	return parts[0], nil
}

func extractSnapshot(ctx context.Context, archive []byte, root string) error {
	gz, err := gzip.NewReader(bytes.NewReader(archive))
	if err != nil {
		return fmt.Errorf("open Catalog Snapshot archive: %w", err)
	}
	defer gz.Close()
	reader := tar.NewReader(io.LimitReader(gz, maxExtractedBytes+1))
	seen := map[string]bool{}
	var total int64
	for count := 0; ; count++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		header, err := reader.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return fmt.Errorf("read Catalog Snapshot archive: %w", err)
		}
		if count >= maxFiles {
			return errors.New("Catalog Snapshot archive contains too many entries")
		}
		name := header.Name
		if !safeArchivePath(name) || seen[name] {
			return fmt.Errorf("Catalog Snapshot archive contains unsafe or duplicate path %q", name)
		}
		seen[name] = true
		if header.Typeflag != tar.TypeReg && header.Typeflag != tar.TypeRegA {
			return fmt.Errorf("Catalog Snapshot archive entry %q is not a regular file", name)
		}
		if header.Size < 0 || header.Size > maxFileBytes || total+header.Size > maxExtractedBytes {
			return fmt.Errorf("Catalog Snapshot archive entry %q exceeds size limits", name)
		}
		total += header.Size
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return fmt.Errorf("prepare Catalog Snapshot path: %w", err)
		}
		mode := os.FileMode(0o644)
		if header.Mode&0o111 != 0 {
			mode = 0o755
		}
		file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
		if err != nil {
			return fmt.Errorf("create Catalog Snapshot entry %q: %w", name, err)
		}
		_, copyErr := io.CopyN(file, reader, header.Size)
		closeErr := file.Close()
		if copyErr != nil {
			return fmt.Errorf("extract Catalog Snapshot entry %q: %w", name, copyErr)
		}
		if closeErr != nil {
			return fmt.Errorf("close Catalog Snapshot entry %q: %w", name, closeErr)
		}
	}
	return nil
}

func safeArchivePath(name string) bool {
	if name == "" || strings.Contains(name, `\`) || filepath.IsAbs(name) || filepath.ToSlash(filepath.Clean(name)) != name {
		return false
	}
	return name == "catalog-index.json" || strings.HasPrefix(name, "packs/")
}

func validateSnapshot(root string, repository Repository, commit string) (cataloglayout.CatalogSnapshotIndex, error) {
	index, err := readIndex(root)
	if err != nil {
		return cataloglayout.CatalogSnapshotIndex{}, err
	}
	if index.SchemaVersion != 3 {
		return cataloglayout.CatalogSnapshotIndex{}, errors.New("Catalog Snapshot index schema_version must be 3")
	}
	if indexed, err := ParseRepository(index.Source.Repository); err != nil || indexed != repository || index.Source.Commit != commit {
		return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("Catalog Snapshot index names %s@%s, not %s@%s", index.Source.Repository, index.Source.Commit, repository, commit)
	}
	if !builderPattern.MatchString(index.Builder) || len(index.Packs) == 0 {
		return cataloglayout.CatalogSnapshotIndex{}, errors.New("Catalog Snapshot index has invalid builder or empty catalog identity")
	}
	encodedPacks, err := json.Marshal(index.Packs)
	if err != nil || digest(encodedPacks) != index.CatalogSHA256 {
		return cataloglayout.CatalogSnapshotIndex{}, errors.New("Catalog Snapshot catalog SHA-256 does not match Pack identities")
	}
	expected := map[string]cataloglayout.FileRecord{"catalog-index.json": {Path: "catalog-index.json"}}
	for i, pack := range index.Packs {
		if !idPattern.MatchString(pack.ID) || pack.Version == "" || i > 0 && index.Packs[i-1].ID >= pack.ID || len(pack.Files) == 0 {
			return cataloglayout.CatalogSnapshotIndex{}, errors.New("Catalog Snapshot Pack identities must be valid, sorted, and unique")
		}
		if digestFileIndex(pack.Files) != pack.ClosureSHA256 {
			return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("Catalog Snapshot Pack %q closure SHA-256 does not match file identities", pack.ID)
		}
		manifestFound := false
		for j, file := range pack.Files {
			if !safeCatalogPath(file.Path) || !digestPattern.MatchString(file.SHA256) || file.Mode != "100644" && file.Mode != "100755" || j > 0 && pack.Files[j-1].Path >= file.Path {
				return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("Catalog Snapshot Pack %q has invalid file identities", pack.ID)
			}
			archivePath := "packs/" + pack.ID + "/" + file.Path
			if _, duplicate := expected[archivePath]; duplicate {
				return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("Catalog Snapshot file %q has multiple owners", file.Path)
			}
			expected[archivePath] = file
			if file.Path == "pack.json" && file.SHA256 == pack.ManifestSHA256 {
				manifestFound = true
			}
		}
		if !manifestFound {
			return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("Catalog Snapshot Pack %q manifest identity does not match", pack.ID)
		}
	}
	actual, err := snapshotFiles(root)
	if err != nil {
		return cataloglayout.CatalogSnapshotIndex{}, err
	}
	if len(actual) != len(expected) {
		return cataloglayout.CatalogSnapshotIndex{}, errors.New("Catalog Snapshot extracted files do not exactly match the index")
	}
	for name, record := range expected {
		if name == "catalog-index.json" {
			continue
		}
		fact, ok := actual[name]
		if !ok || fact.SHA256 != record.SHA256 || fact.Mode != record.Mode {
			return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("Catalog Snapshot file %q does not match its indexed identity", name)
		}
	}
	loadedPacks := make([]capabilitypack.Pack, len(index.Packs))
	loadErrs := make([]error, len(index.Packs))
	forEachConcurrently(len(index.Packs), func(i int) {
		loadedPacks[i], loadErrs[i] = capabilitypack.ValidatePackContent(root, index.Packs[i].ID)
	})
	runtimePacks := []capabilitypack.Pack{}
	for i, pack := range index.Packs {
		loaded, loadErr := loadedPacks[i], loadErrs[i]
		if loadErr != nil {
			message := loadErr.Error()
			if strings.Contains(message, "unknown field") || strings.Contains(message, "unsupported") || strings.Contains(message, "schema_version") {
				return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("Catalog Snapshot Pack %q requires a newer Packy engine: %w", pack.ID, loadErr)
			}
			return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("validate Catalog Snapshot Pack %q: %w", pack.ID, loadErr)
		}
		runtimePacks = append(runtimePacks, loaded)
		if loaded.ID != pack.ID || loaded.Version != pack.Version {
			return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("Catalog Snapshot Pack %q manifest identity does not match index", pack.ID)
		}
	}
	if err := capabilitypack.ValidateOnDemandCatalog(runtimePacks); err != nil {
		return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("validate Catalog Snapshot on-demand contracts: %w", err)
	}
	return index, nil
}

type fileFact struct{ Mode, SHA256 string }

func snapshotFiles(root string) (map[string]fileFact, error) {
	type file struct{ path, name, mode string }
	var files []file
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return fmt.Errorf("Catalog Snapshot contains non-regular file %q", path)
		}
		rel, _ := filepath.Rel(root, path)
		mode := "100644"
		if info.Mode()&0o111 != 0 {
			mode = "100755"
		}
		files = append(files, file{path: path, name: filepath.ToSlash(rel), mode: mode})
		return nil
	})
	if err != nil {
		return nil, err
	}
	digests := make([]string, len(files))
	readErrs := make([]error, len(files))
	forEachConcurrently(len(files), func(i int) {
		data, err := os.ReadFile(files[i].path)
		if err != nil {
			readErrs[i] = err
			return
		}
		digests[i] = digest(data)
	})
	result := make(map[string]fileFact, len(files))
	for i, file := range files {
		if readErrs[i] != nil {
			return nil, readErrs[i]
		}
		result[file.name] = fileFact{Mode: file.mode, SHA256: digests[i]}
	}
	return result, nil
}

// forEachConcurrently runs work for every index below n on at most GOMAXPROCS
// goroutines at a time and returns when all have finished.
func forEachConcurrently(n int, work func(i int)) {
	var wg sync.WaitGroup
	limit := make(chan struct{}, runtime.GOMAXPROCS(0))
	for i := range n {
		limit <- struct{}{}
		wg.Go(func() {
			defer func() { <-limit }()
			work(i)
		})
	}
	wg.Wait()
}

func safeCatalogPath(name string) bool {
	if name == "" || strings.Contains(name, `\`) || filepath.IsAbs(name) || filepath.ToSlash(filepath.Clean(name)) != name || name == "." || strings.HasPrefix(name, "../") {
		return false
	}
	for _, component := range strings.Split(name, "/") {
		if strings.EqualFold(component, ".git") {
			return false
		}
	}
	return true
}

func readIndex(root string) (cataloglayout.CatalogSnapshotIndex, error) {
	data, err := os.ReadFile(filepath.Join(root, "catalog-index.json"))
	if err != nil {
		return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("read Catalog Snapshot index: %w", err)
	}
	var index cataloglayout.CatalogSnapshotIndex
	if err := strictDecode(data, &index); err != nil {
		return cataloglayout.CatalogSnapshotIndex{}, fmt.Errorf("decode Catalog Snapshot index: %w", err)
	}
	return index, nil
}

func writeDocument(directory, name string, value any) error {
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	temporary, err := os.CreateTemp(directory, "."+name+"-")
	if err != nil {
		return err
	}
	staged := temporary.Name()
	defer os.Remove(staged)
	if err := temporary.Chmod(0o644); err != nil {
		temporary.Close()
		return err
	}
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Sync(); err != nil {
		temporary.Close()
		return err
	}
	if err := temporary.Close(); err != nil {
		return err
	}
	return os.Rename(staged, filepath.Join(directory, name))
}

func strictDecode(data []byte, value any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func snapshotFrom(index cataloglayout.CatalogSnapshotIndex, tag, root string) Snapshot {
	return Snapshot{ID: index.Source.Commit, Commit: index.Source.Commit, Tag: tag, Root: root, Index: index}
}

func digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func digestFileIndex(files []cataloglayout.FileRecord) string {
	copyFiles := append([]cataloglayout.FileRecord(nil), files...)
	if !sort.SliceIsSorted(copyFiles, func(i, j int) bool { return copyFiles[i].Path < copyFiles[j].Path }) {
		return ""
	}
	hash := sha256.New()
	for _, file := range files {
		fmt.Fprintf(hash, "%s\x00%s\x00%s\n", file.Path, file.Mode, file.SHA256)
	}
	return hex.EncodeToString(hash.Sum(nil))
}
