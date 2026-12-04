// Package catalogregistration registers, unregisters, lists, refreshes, and
// restores the catalogs a workstation reads Packs from. Each catalog has a
// trust policy and a selected Catalog Snapshot in the Catalog Snapshot Store.
// A catalog that an installed Pack receipt, a personal project activation, or
// the lock of the current project names stays registered.
package catalogregistration

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/catalogstore"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

// Deps are what catalog registration reads and writes.
type Deps struct {
	Store *catalogstore.Store
	// Receipts are the installed Pack receipts of Packy Home.
	Receipts capabilitypack.ActivationStore
	Contract projectcontract.Store
	// PackyHome holds the personal project activations.
	PackyHome string
	// ProjectRoot finds the current project. It fails with
	// projectcontract.ProjectNotFoundError outside one.
	ProjectRoot func() (string, error)
}

// Catalog is one registered catalog and its selected Catalog Snapshot.
type Catalog struct {
	Registration catalogstore.Registration
	// SnapshotID is the selected Catalog Snapshot, or empty when the catalog
	// has none.
	SnapshotID string
}

// Add registers a catalog and selects its first Catalog Snapshot.
func Add(ctx context.Context, deps Deps, registration catalogstore.Registration) (catalogstore.Snapshot, error) {
	return deps.Store.Register(ctx, registration)
}

// Describe returns registration with its selected Catalog Snapshot.
func Describe(deps Deps, registration catalogstore.Registration) (Catalog, error) {
	id, err := deps.Store.SelectedID(registration.Repository)
	if err != nil {
		return Catalog{}, err
	}
	return Catalog{Registration: registration, SnapshotID: id}, nil
}

// List returns every registered catalog, the official one first.
func List(deps Deps) ([]Catalog, error) {
	registrations, err := deps.Store.Registrations()
	if err != nil {
		return nil, err
	}
	catalogs := make([]Catalog, 0, len(registrations))
	for _, registration := range registrations {
		catalog, err := Describe(deps, registration)
		if err != nil {
			return nil, err
		}
		catalogs = append(catalogs, catalog)
	}
	return catalogs, nil
}

// Registrations returns every registered catalog, the official one first.
func Registrations(deps Deps) ([]catalogstore.Registration, error) {
	return deps.Store.Registrations()
}

// Registered returns the registration of repository among registrations. It
// fails with an unknown catalog error when repository is not registered.
func Registered(registrations []catalogstore.Registration, repository catalogstore.Repository) (catalogstore.Registration, error) {
	index := slices.IndexFunc(registrations, func(registration catalogstore.Registration) bool { return registration.Repository == repository })
	if index < 0 {
		return catalogstore.Registration{}, failurecode.Error{Code: failurecode.UnknownCatalog, Message: fmt.Sprintf("catalog %s is not registered; run `packy catalog list` to see registered catalogs, or `packy catalog add %s` to register it", repository, repository)}
	}
	return registrations[index], nil
}

// Refresh acquires and selects the latest Catalog Snapshot of each of
// registrations in order. It calls acquiring before each acquisition and
// refreshed with each outcome; a catalog that fails keeps its previous
// selection. An error from refreshed stops the refresh.
func Refresh(ctx context.Context, deps Deps, registrations []catalogstore.Registration, acquiring func(catalogstore.Repository), refreshed func(catalogstore.Refresh) error) error {
	return deps.Store.RefreshCatalogs(ctx, registrations, acquiring, refreshed)
}

// Restore downloads Catalog Snapshot snapshotID of a registered catalog again
// and restores its retained files if they changed. It reports whether it
// restored any. The selection stays.
func Restore(ctx context.Context, deps Deps, repository catalogstore.Repository, snapshotID string) (catalogstore.Snapshot, bool, error) {
	registrations, err := deps.Store.Registrations()
	if err != nil {
		return catalogstore.Snapshot{}, false, err
	}
	if _, err := Registered(registrations, repository); err != nil {
		return catalogstore.Snapshot{}, false, err
	}
	return deps.Store.Restore(ctx, repository, snapshotID)
}

// Remove unregisters a catalog. It refuses while an installed Pack receipt, a
// personal project activation, or the lock of the current project names the
// catalog. Retained Catalog Snapshots stay.
func Remove(ctx context.Context, deps Deps, repository catalogstore.Repository) error {
	return deps.Store.Unregister(ctx, repository, deps.refuseInUse)
}

func (d Deps) refuseInUse(ctx context.Context, repository catalogstore.Repository) error {
	installed, err := capabilitypack.InstalledFromCatalog(ctx, d.Receipts, repository.String())
	if err != nil {
		return fmt.Errorf("check installed Pack receipts before removing catalog %s: %w", repository, err)
	}
	activated, err := capabilitypack.ProjectActivationsFromCatalog(d.PackyHome, repository.String())
	if err != nil {
		return fmt.Errorf("check personal project activations before removing catalog %s: %w", repository, err)
	}
	locked, err := d.currentProjectLock(repository)
	if err != nil {
		return fmt.Errorf("check the current project lock before removing catalog %s: %w", repository, err)
	}
	if len(installed) == 0 && len(activated) == 0 && len(locked) == 0 {
		return nil
	}
	names := make([]string, 0, len(installed)+len(activated)+len(locked))
	for _, intent := range installed {
		names = append(names, fmt.Sprintf("%s on %s", intent.PackID, intent.Surface))
	}
	for _, intent := range activated {
		names = append(names, fmt.Sprintf("%s on %s in a project", intent.PackID, intent.Surface))
	}
	for _, intent := range locked {
		names = append(names, fmt.Sprintf("%s on %s in this project's lock", intent.PackID, intent.Surface))
	}
	packs, them := "Packs", "them"
	if len(names) == 1 {
		packs, them = "Pack", "it"
	}
	return failurecode.Error{Code: failurecode.CatalogInUse, Message: fmt.Sprintf("catalog %s is in use by installed %s %s; deactivate or uninstall %s, then remove the catalog", repository, packs, strings.Join(names, ", "), them)}
}

func (d Deps) currentProjectLock(repository catalogstore.Repository) ([]capabilitypack.ActivationIntent, error) {
	projectRoot, err := d.ProjectRoot()
	if errors.As(err, new(projectcontract.ProjectNotFoundError)) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return capabilitypack.ProjectLockFromCatalog(d.Contract, projectRoot, repository.String())
}
