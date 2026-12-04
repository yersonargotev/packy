package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	catalogcandidate "github.com/yersonargotev/packy/internal/catalog/candidate"
	"github.com/yersonargotev/packy/internal/catalog/layout"
	catalogstore "github.com/yersonargotev/packy/internal/catalog/store"
	"github.com/yersonargotev/packy/internal/catalogregistration"
	"github.com/yersonargotev/packy/internal/claudecode"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/platform/engrambin"
	"github.com/yersonargotev/packy/internal/platform/githubauth"
	"github.com/yersonargotev/packy/internal/platform/toolbin"
	"github.com/yersonargotev/packy/internal/platform/workstation"
	"github.com/yersonargotev/packy/internal/skilllayout"
	"github.com/yersonargotev/packy/internal/surface/agents"
	"github.com/yersonargotev/packy/internal/tools/catalogorigin"
)

// CatalogStore is the Catalog Snapshot Store of snapshot's home, acquiring
// from GitHub unless Options inject a source.
func (a App) CatalogStore(snapshot workstation.Snapshot) *catalogstore.Store {
	source := a.options.CatalogSource
	if source == nil {
		client := a.options.HTTPClient
		if client == nil {
			client = &http.Client{Timeout: 2 * time.Minute}
		}
		verifier := a.options.AttestationVerifier
		if verifier == nil {
			verifier = catalogstore.NewGitHubAttestationVerifier()
		}
		source = catalogstore.NewGitHubSource(client, verifier, func(ctx context.Context) (githubauth.Token, error) {
			return githubauth.Lookup(ctx, a.options.Env.Getenv)
		})
	}
	store := catalogstore.New(catalogstore.DefaultDataRoot(snapshot.Home()), source, a.options.Clock)
	if a.options.ObserveIntegrityCheck != nil {
		store.ObserveIntegrityChecks(a.options.ObserveIntegrityCheck)
	}
	return store
}

// CatalogRegistration is the dependencies of catalog registration in the
// resolved workstation.
func (a App) CatalogRegistration() (catalogregistration.Deps, error) {
	station, err := a.workstation.Resolve(workstation.Options{})
	if err != nil {
		return catalogregistration.Deps{}, err
	}
	return catalogregistration.Deps{
		Store: a.CatalogStore(station), Receipts: a.Receipts(station.PackyHome()), Contract: a.options.ProjectContract,
		PackyHome: station.PackyHome(), ProjectRoot: func() (string, error) { return a.ProjectRoot(station) },
	}, nil
}

// CatalogOrigins resolves upstream origins for Catalog Project authoring. The
// caller runs the returned cleanup when it is done.
func (a App) CatalogOrigins() (layout.OriginResolver, func() error, error) {
	if a.options.CatalogOriginResolver != nil {
		return a.options.CatalogOriginResolver, func() error { return nil }, nil
	}
	resolver, err := catalogorigin.New()
	if err != nil {
		return nil, nil, err
	}
	return resolver, resolver.Close, nil
}

// PackSnapshot returns the root and identity of the retained Catalog Snapshot
// that provides packID, read offline. In a candidate workspace it is the
// workspace's own snapshot. A non-empty snapshotID pins the revision.
func (a App) PackSnapshot(ctx context.Context, station workstation.Snapshot, packID, snapshotID string) (string, capabilitypack.CatalogRef, error) {
	if candidate := a.options.candidate; candidate != nil {
		identity, err := SnapshotCatalogRef(candidate.Snapshot)
		if snapshotID != "" {
			identity.Commit = snapshotID
		}
		if err != nil {
			return "", identity, err
		}
		root, err := candidate.Resolve(ctx, identity.Commit)
		return root, identity, err
	}
	snapshot, err := a.retainedCatalogStore(station).Providing(packID, snapshotID)
	if err != nil {
		return "", capabilitypack.CatalogRef{}, err
	}
	ref, err := SnapshotCatalogRef(snapshot)
	return snapshot.Root, ref, err
}

// retainedCatalogStore reads retained Catalog Snapshots and registrations
// without any acquisition source.
func (a App) retainedCatalogStore(station workstation.Snapshot) *catalogstore.Store {
	return catalogstore.New(catalogstore.DefaultDataRoot(station.Home()), nil, a.options.Clock)
}

func (a App) registeredCatalogRepositories(snapshot workstation.Snapshot) ([]string, error) {
	registrations, err := a.retainedCatalogStore(snapshot).Registrations()
	if err != nil {
		return nil, err
	}
	repositories := make([]string, 0, len(registrations))
	for _, registration := range registrations {
		repositories = append(repositories, registration.Repository.String())
	}
	return repositories, nil
}

// Sources are the Catalog Snapshots one command reads Packs from.
type Sources struct {
	catalogRoot string
	// Default reports that Packs come from the selected Catalog Snapshots of
	// every registered catalog.
	Default   bool
	Snapshot  catalogstore.Snapshot
	Others    []catalogstore.Snapshot
	trust     map[string]string
	Store     *catalogstore.Store
	candidate *catalogcandidate.Workspace
}

// Sources selects the catalog the command at snapshot reads: the candidate
// workspace, an explicit catalog root, or every registered catalog's selected
// Catalog Snapshot.
func (a App) Sources(ctx context.Context, snapshot workstation.Snapshot) (Sources, error) {
	if candidate := a.options.candidate; candidate != nil {
		return Sources{catalogRoot: candidate.Snapshot.Root, Snapshot: candidate.Snapshot, candidate: candidate}, nil
	}
	explicit := strings.TrimSpace(a.options.CatalogRoot)
	if explicit != "" {
		if !filepath.IsAbs(explicit) {
			currentDirectory, err := snapshot.CurrentDirectory()
			if err != nil {
				return Sources{}, fmt.Errorf("resolve catalog root: %w", err)
			}
			explicit = filepath.Join(currentDirectory, explicit)
		}
		return Sources{catalogRoot: filepath.Clean(explicit)}, nil
	}
	store := a.CatalogStore(snapshot)
	selected, err := store.Selected(catalogstore.Official().Repository)
	if errors.Is(err, catalogstore.ErrEarlierLayout) {
		return Sources{}, err
	}
	if err != nil {
		return Sources{}, failurecode.Wrap(failurecode.CatalogUnavailable, fmt.Errorf("official Catalog Snapshot is unavailable; run `packy init`: %w", err))
	}
	registrations, err := store.Registrations()
	if err != nil {
		return Sources{}, err
	}
	var others []catalogstore.Snapshot
	trust := map[string]string{}
	for _, registration := range registrations {
		trust[registration.Repository.String()], _ = catalogstore.TrustPolicyName(registration.Trust)
		if registration.Repository == catalogstore.Official().Repository {
			continue
		}
		other, err := store.Selected(registration.Repository)
		if err != nil {
			return Sources{}, failurecode.Wrap(failurecode.CatalogUnavailable, fmt.Errorf("catalog %s has no usable Catalog Snapshot; run `packy catalog refresh %s`: %w", registration.Repository, registration.Repository, err))
		}
		others = append(others, other)
	}
	return Sources{
		catalogRoot: selected.Root,
		Default:     true,
		Snapshot:    selected,
		Others:      others,
		trust:       trust,
		Store:       store,
	}, nil
}

// LoadCatalog preserves source selection intent while the catalog owns
// the transaction spanning validation, discovery, and later resource reads.
func (s Sources) LoadCatalog(ctx context.Context) (capabilitypack.Catalog, error) {
	catalogRoot := s.catalogRoot
	if !s.Default && s.candidate == nil {
		return capabilitypack.DiscoverForDurableIntents(ctx, catalogRoot)
	}
	var selected []capabilitypack.SelectedSnapshot
	for _, snapshot := range append([]catalogstore.Snapshot{s.Snapshot}, s.Others...) {
		ref, err := SnapshotCatalogRef(snapshot)
		if err != nil {
			return capabilitypack.Catalog{}, err
		}
		selected = append(selected, capabilitypack.SelectedSnapshot{Root: snapshot.Root, Ref: ref, Trust: s.trust[ref.Repository]})
	}
	if s.candidate != nil {
		return capabilitypack.DiscoverRetainedForDurableIntents(ctx, selected, func(ctx context.Context, ref capabilitypack.CatalogRef) (string, error) {
			if ref.Repository != selected[0].Ref.Repository {
				return "", fmt.Errorf("catalog %s is outside this candidate workspace", ref.Repository)
			}
			return s.candidate.Resolve(ctx, ref.Commit)
		})
	}
	return capabilitypack.DiscoverRetainedForDurableIntents(ctx, selected, func(_ context.Context, ref capabilitypack.CatalogRef) (string, error) {
		return resolveRetainedSnapshot(s.Store, ref)
	})
}

// SnapshotCatalogRef is the catalog identity of a Catalog Snapshot.
func SnapshotCatalogRef(snapshot catalogstore.Snapshot) (capabilitypack.CatalogRef, error) {
	repository, err := catalogstore.ParseRepository(snapshot.Index.Source.Repository)
	if err != nil {
		return capabilitypack.CatalogRef{}, err
	}
	return capabilitypack.CatalogRef{Repository: repository.String(), Commit: snapshot.Commit}, nil
}

func resolveRetainedSnapshot(store *catalogstore.Store, ref capabilitypack.CatalogRef) (string, error) {
	repository, err := catalogstore.ParseRepository(ref.Repository)
	if err != nil {
		return "", err
	}
	return store.Resolve(repository, ref.Commit)
}

// Composition is the catalog, Packy Home state, global layouts, and tools
// that one lifecycle command works on.
type Composition struct {
	Catalog     capabilitypack.Catalog
	catalogRoot string
	packyHome   string
	skills      skilllayout.GlobalLayout
	agents      agents.CanonicalLayout
	claude      claudecode.CanonicalLayout
	tools       toolbin.PATHResolver
	engram      engrambin.Acquirer
}

// Compose resolves the workstation and loads the command's catalog.
func (a App) Compose(ctx context.Context) (Composition, error) {
	snapshot, err := a.workstation.Resolve(workstation.Options{})
	if err != nil {
		return Composition{}, err
	}
	sources, err := a.Sources(ctx, snapshot)
	if err != nil {
		return Composition{}, err
	}
	catalog, err := sources.LoadCatalog(ctx)
	if err != nil {
		return Composition{}, err
	}
	engramAcquirer := engrambin.NewAcquirer(snapshot.HomebrewPrefix())
	if a.options.EngramFormulaInspector != nil {
		engramAcquirer = engramAcquirer.WithFormulaInspector(a.options.EngramFormulaInspector)
	}
	return Composition{
		Catalog:     catalog,
		catalogRoot: sources.catalogRoot,
		packyHome:   snapshot.PackyHome(),
		skills:      skilllayout.NewGlobalLayout(snapshot.Home()),
		agents:      agents.NewCanonicalLayout(snapshot.Home()),
		claude:      claudecode.NewCanonicalLayout(snapshot.Home()),
		tools:       toolbin.NewPATHResolver(a.options.Runner.LookPath),
		engram:      engramAcquirer,
	}, nil
}
