// Package receipt owns the Installed Pack receipt: the active intents and
// projection ownership of each surface, and their Packy Home stores.
package receipt

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/pack"
)

// FileActivationStore keeps the installed Pack receipts of Packy Home in its
// packs.json file.
type FileActivationStore struct {
	Path string
	mu   sync.Mutex
}

// MemoryActivationStore keeps the installed Pack receipt document in memory,
// encoded exactly as FileActivationStore writes it to packs.json.
type MemoryActivationStore struct {
	mu       sync.Mutex
	document []byte
}

type ActivationDocument struct {
	SchemaVersion int                   `json:"schema_version"`
	Revision      int                   `json:"revision"`
	Activations   []ActivationState     `json:"activations"`
	Ownership     []ProjectionOwnership `json:"ownership,omitempty"`
}

type InstalledPackIdentity struct {
	ID      string `json:"id"`
	Version string `json:"version"`
	pack.CatalogRef
}

type InstalledProjection struct {
	ID       string `json:"id"`
	Target   string `json:"target"`
	Digest   string `json:"digest"`
	FileMode uint32 `json:"file_mode,omitempty"`
}

type InstalledPackReceipt struct {
	RoleBindings         []LifecycleBinding           `json:"role_bindings,omitempty"`
	Pack                 InstalledPackIdentity        `json:"pack"`
	Surface              pack.Surface                 `json:"surface"`
	ReadinessObligations []pack.ReadinessObligation   `json:"readiness_obligations"`
	ExternalRequirements []string                     `json:"external_requirements"`
	Selection            pack.ResourceSelection       `json:"selection"`
	Aliases              []SurfaceAlias               `json:"aliases,omitempty"`
	Resources            []pack.ResourceIdentity      `json:"resources"`
	Projections          []InstalledProjection        `json:"projections"`
	Sensitive            []ProjectSensitiveDisclosure `json:"sensitive,omitempty"`
}

const (
	earliestInstalledReceiptSchemaVersion = 1
	installedReceiptSchemaVersion         = 2
)

type InstalledReceiptDocument struct {
	SchemaVersion int                    `json:"schema_version"`
	Revision      int                    `json:"revision"`
	Receipts      []InstalledPackReceipt `json:"receipts"`
}

func NewFileActivationStore(path string) *FileActivationStore {
	return &FileActivationStore{Path: path}
}

func NewMemoryActivationStore() *MemoryActivationStore {
	return &MemoryActivationStore{}
}

func (s *FileActivationStore) LoadSnapshot(_ context.Context, surface pack.Surface) (ActivationState, error) {
	if err := pack.ValidateSurface(surface); err != nil {
		return ActivationState{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	document, err := s.load()
	if err != nil {
		return ActivationState{}, err
	}
	return snapshotStateForSurface(document, surface), nil
}

func (s *FileActivationStore) SaveSnapshot(_ context.Context, surface pack.Surface, expectedDocumentRevision int, state ActivationState) (int, error) {
	if err := pack.ValidateSurface(surface); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(s.Path), 0o700); err != nil {
		return 0, fmt.Errorf("create capability-pack state directory: %w", err)
	}
	lock, err := os.OpenFile(s.Path+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return 0, fmt.Errorf("open capability-pack state lock: %w", err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return 0, fmt.Errorf("lock capability-pack state: %w", err)
	}
	defer syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	document, err := s.load()
	if err != nil {
		return 0, err
	}
	data, revision, err := saveSnapshot(document, surface, expectedDocumentRevision, state)
	if err != nil {
		return revision, err
	}
	if err := AtomicWriteState(s.Path, data); err != nil {
		return revision, err
	}
	return revision, nil
}

func (s *FileActivationStore) load() (ActivationDocument, error) {
	data, err := os.ReadFile(s.Path)
	if os.IsNotExist(err) {
		return ActivationDocument{}, nil
	}
	if err != nil {
		return ActivationDocument{}, fmt.Errorf("read capability-pack state %s: %w", s.Path, err)
	}
	document, err := decodeReceiptDocument(data)
	if err != nil {
		return ActivationDocument{}, fmt.Errorf("read capability-pack state %s: %w", s.Path, err)
	}
	return document, nil
}

func (s *MemoryActivationStore) LoadSnapshot(_ context.Context, surface pack.Surface) (ActivationState, error) {
	if err := pack.ValidateSurface(surface); err != nil {
		return ActivationState{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	document, err := s.load()
	if err != nil {
		return ActivationState{}, err
	}
	return snapshotStateForSurface(document, surface), nil
}

func (s *MemoryActivationStore) SaveSnapshot(_ context.Context, surface pack.Surface, expectedDocumentRevision int, state ActivationState) (int, error) {
	if err := pack.ValidateSurface(surface); err != nil {
		return 0, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	document, err := s.load()
	if err != nil {
		return 0, err
	}
	data, revision, err := saveSnapshot(document, surface, expectedDocumentRevision, state)
	if err != nil {
		return revision, err
	}
	s.document = data
	return revision, nil
}

func (s *MemoryActivationStore) load() (ActivationDocument, error) {
	if s.document == nil {
		return ActivationDocument{}, nil
	}
	return decodeReceiptDocument(s.document)
}

// saveSnapshot replaces the activation of surface in document with state and
// returns the encoded receipt document at its next revision. It refuses a
// state previewed from another document revision.
func saveSnapshot(document ActivationDocument, surface pack.Surface, expectedDocumentRevision int, state ActivationState) ([]byte, int, error) {
	if document.Revision != expectedDocumentRevision {
		return nil, document.Revision, StalePlanError{Precondition: fmt.Sprintf("capability-pack state revision changed from %d to %d before persistence; rerun activation to preview a fresh plan", expectedDocumentRevision, document.Revision)}
	}
	state.SchemaVersion = 3
	state.Intent.Surface = surface
	if err := canonicalizeActivationState(&state); err != nil {
		return nil, document.Revision, err
	}
	replaced := false
	for i := range document.Activations {
		if document.Activations[i].Intent.Surface == surface {
			document.Activations[i] = CloneActivationState(state)
			replaced = true
			break
		}
	}
	if !replaced {
		document.Activations = append(document.Activations, CloneActivationState(state))
	}
	sort.Slice(document.Activations, func(i, j int) bool {
		return document.Activations[i].Intent.Surface < document.Activations[j].Intent.Surface
	})
	document.SchemaVersion = 1
	document.Revision++
	document.Ownership = CloneOwnership(state.Ownership)
	for i := range document.Activations {
		document.Activations[i].Ownership = nil
	}
	data, err := json.MarshalIndent(ReceiptDocumentFromActivation(document), "", "  ")
	if err != nil {
		return nil, document.Revision, fmt.Errorf("encode capability-pack state: %w", err)
	}
	return append(data, '\n'), document.Revision, nil
}

func snapshotStateForSurface(document ActivationDocument, surface pack.Surface) ActivationState {
	state := activationForSurface(document, surface)
	state.Ownership = CloneOwnership(document.Ownership)
	state.DocumentRevision = document.Revision
	state.SnapshotManaged = true
	return state
}

func activationForSurface(document ActivationDocument, surface pack.Surface) ActivationState {
	for _, state := range document.Activations {
		if state.Intent.Surface == surface {
			return CloneActivationState(state)
		}
	}
	return ActivationState{}
}

func decodeReceiptDocument(data []byte) (ActivationDocument, error) {
	var receipts InstalledReceiptDocument
	if err := pack.StrictDecode(data, &receipts); err != nil {
		var fields map[string]json.RawMessage
		if json.Unmarshal(data, &fields) == nil && (fields["activations"] != nil || fields["ownership"] != nil) {
			return ActivationDocument{}, errors.New("unsupported legacy capability-pack state; reset Packy state before using v0.2")
		}
		return ActivationDocument{}, fmt.Errorf("invalid installed receipt document: %w", err)
	}
	// The previous Packy leaves an empty schema_version 1 document after its
	// last deactivation, and that document holds no catalog state to reject.
	if receipts.SchemaVersion == earliestInstalledReceiptSchemaVersion && len(receipts.Receipts) > 0 {
		return ActivationDocument{}, fmt.Errorf("installed receipts at schema_version %d do not name their catalog; follow %s to reinstall them", receipts.SchemaVersion, pack.CatalogAdoptionGuide)
	}
	if receipts.SchemaVersion != earliestInstalledReceiptSchemaVersion && receipts.SchemaVersion != installedReceiptSchemaVersion {
		return ActivationDocument{}, fmt.Errorf("unsupported schema_version %d", receipts.SchemaVersion)
	}
	return ActivationDocumentFromReceipts(receipts)
}

func ReceiptDocumentFromActivation(document ActivationDocument) InstalledReceiptDocument {
	receipts := InstalledReceiptDocument{SchemaVersion: installedReceiptSchemaVersion, Revision: document.Revision, Receipts: []InstalledPackReceipt{}}
	for _, state := range document.Activations {
		for _, intent := range ActiveIntents(state) {
			if !intent.Active {
				continue
			}
			receipt := InstalledPackReceipt{
				Pack: InstalledPackIdentity{ID: intent.PackID, Version: intent.Version, CatalogRef: intent.CatalogRef}, Surface: intent.Surface,
				ReadinessObligations: append([]pack.ReadinessObligation(nil), intent.ReadinessObligations...),
				ExternalRequirements: append([]string{}, intent.ExternalRequirements...),
				Selection:            pack.CloneSelection(intent.Selection), Aliases: CloneAliases(intent.Aliases),
				Resources: append([]pack.ResourceIdentity(nil), intent.Resources...),
			}
			for _, owner := range document.Ownership {
				if !OwnershipBelongsToReceipt(owner, intent.PackID, intent.Surface) {
					continue
				}
				receipt.Projections = append(receipt.Projections, InstalledProjection{
					ID: owner.ProjectionID, Target: owner.Target, Digest: owner.Fingerprint,
				})
			}
			sort.Slice(receipt.Resources, func(i, j int) bool { return receipt.Resources[i].String() < receipt.Resources[j].String() })
			sort.Slice(receipt.Projections, func(i, j int) bool { return receipt.Projections[i].Target < receipt.Projections[j].Target })
			receipts.Receipts = append(receipts.Receipts, receipt)
		}
	}
	sort.Slice(receipts.Receipts, func(i, j int) bool {
		if receipts.Receipts[i].Pack.ID != receipts.Receipts[j].Pack.ID {
			return receipts.Receipts[i].Pack.ID < receipts.Receipts[j].Pack.ID
		}
		return receipts.Receipts[i].Surface < receipts.Receipts[j].Surface
	})
	return receipts
}

func ActivationDocumentFromReceipts(receipts InstalledReceiptDocument) (ActivationDocument, error) {
	document := ActivationDocument{SchemaVersion: 1, Revision: receipts.Revision, Activations: []ActivationState{}, Ownership: []ProjectionOwnership{}}
	bySurface := map[pack.Surface]*ActivationState{}
	owners := map[string]ProjectionOwnership{}
	for _, receipt := range receipts.Receipts {
		if err := ValidateReceiptClient(receipt, "global"); err != nil {
			return ActivationDocument{}, err
		}
		if err := pack.ValidateSurface(receipt.Surface); err != nil {
			return ActivationDocument{}, err
		}
		if receipt.Pack.ID == "" || receipt.Pack.Version == "" || receipt.Surface == "" || !receipt.Pack.CatalogRef.Paired() {
			return ActivationDocument{}, fmt.Errorf("installed receipt requires Pack identity, version, surface, and a paired catalog repository and snapshot")
		}
		ref, err := receipt.Pack.CatalogRef.Canonical()
		if err != nil {
			return ActivationDocument{}, fmt.Errorf("installed receipt for capability pack %q: %w", receipt.Pack.ID, err)
		}
		state := bySurface[receipt.Surface]
		if state == nil {
			state = &ActivationState{SchemaVersion: 3}
			bySurface[receipt.Surface] = state
		}
		explicit := true
		intent := ActivationIntent{PackID: receipt.Pack.ID, Version: receipt.Pack.Version, CatalogRef: ref, Surface: receipt.Surface, Active: true, Revision: receipts.Revision, ReadinessObligations: append([]pack.ReadinessObligation(nil), receipt.ReadinessObligations...), ExternalRequirements: append([]string{}, receipt.ExternalRequirements...), Aliases: CloneAliases(receipt.Aliases), Selection: pack.CloneSelection(receipt.Selection), Resources: append([]pack.ResourceIdentity(nil), receipt.Resources...), Explicit: &explicit}
		state.Intents = append(state.Intents, intent)
		state.Intent = intent
		for _, projection := range receipt.Projections {
			owner := ProjectionOwnership{
				ID: ReceiptProjectionOwnershipID(receipt.Surface, projection), ProjectionID: projection.ID, Target: projection.Target, Fingerprint: projection.Digest,
				PackID: receipt.Pack.ID, Surface: receipt.Surface,
			}
			if _, exists := owners[owner.ID]; exists {
				return ActivationDocument{}, fmt.Errorf("installed receipts collide at projection %q", owner.ID)
			}
			owners[owner.ID] = owner
		}
	}
	for _, state := range bySurface {
		sort.Slice(state.Intents, func(i, j int) bool { return state.Intents[i].PackID < state.Intents[j].PackID })
		document.Activations = append(document.Activations, *state)
	}
	for _, owner := range owners {
		document.Ownership = append(document.Ownership, owner)
	}
	if err := canonicalizeActivationDocument(&document); err != nil {
		return ActivationDocument{}, err
	}
	return document, nil
}

func ReceiptProjectionOwnershipID(surface pack.Surface, projection InstalledProjection) string {
	if surface == pack.SurfaceAgents && strings.HasPrefix(projection.ID, "skill:") && projection.Target != "" {
		return "path:" + filepath.Clean(projection.Target)
	}
	return "surface:" + string(surface) + ":" + projection.ID
}

func OwnershipBelongsToReceipt(owner ProjectionOwnership, packID string, surface pack.Surface) bool {
	return owner.PackID == packID && owner.Surface == surface
}

func canonicalizeActivationDocument(document *ActivationDocument) error {
	document.SchemaVersion = 1
	for i := range document.Activations {
		if err := canonicalizeActivationState(&document.Activations[i]); err != nil {
			return err
		}
	}
	sort.Slice(document.Ownership, func(i, j int) bool { return document.Ownership[i].ID < document.Ownership[j].ID })
	return nil
}

func canonicalizeActivationState(state *ActivationState) error {
	state.SchemaVersion = 3
	var err error
	state.Intent.Selection, err = pack.CanonicalSelection(state.Intent.Selection)
	if err != nil {
		return err
	}
	if err := CanonicalizeAliases(&state.Intent.Aliases); err != nil {
		return err
	}
	for i := range state.Intents {
		state.Intents[i].Selection, err = pack.CanonicalSelection(state.Intents[i].Selection)
		if err != nil {
			return err
		}
		if err := CanonicalizeAliases(&state.Intents[i].Aliases); err != nil {
			return err
		}
	}
	return nil
}

func CanonicalizeAliases(aliases *[]SurfaceAlias) error {
	if *aliases == nil {
		*aliases = []SurfaceAlias{}
	}
	seen := map[string]bool{}
	for _, alias := range *aliases {
		if alias.Kind != "skill" && alias.Kind != "agent" {
			return fmt.Errorf("activation alias kind %q is unsupported", alias.Kind)
		}
		if !pack.IdPattern.MatchString(alias.ID) {
			return fmt.Errorf("activation alias id %q is invalid", alias.ID)
		}
		if alias.Name == "" || strings.TrimSpace(alias.Name) != alias.Name {
			return fmt.Errorf("activation alias name must be nonempty canonical text")
		}
		key := alias.Kind + ":" + alias.ID
		if seen[key] {
			return fmt.Errorf("activation alias identity %q is duplicated", key)
		}
		seen[key] = true
	}
	sort.Slice(*aliases, func(i, j int) bool {
		if (*aliases)[i].Kind != (*aliases)[j].Kind {
			return (*aliases)[i].Kind < (*aliases)[j].Kind
		}
		return (*aliases)[i].ID < (*aliases)[j].ID
	})
	return nil
}

func AtomicWriteState(path string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".packs-*.tmp")
	if err != nil {
		return fmt.Errorf("create capability-pack state temp file: %w", err)
	}
	tempPath := temp.Name()
	defer os.Remove(tempPath)
	if err := temp.Chmod(0o600); err != nil {
		temp.Close()
		return err
	}
	if _, err := temp.Write(data); err != nil {
		temp.Close()
		return fmt.Errorf("write capability-pack state: %w", err)
	}
	if err := temp.Sync(); err != nil {
		temp.Close()
		return fmt.Errorf("sync capability-pack state: %w", err)
	}
	if err := temp.Close(); err != nil {
		return fmt.Errorf("close capability-pack state: %w", err)
	}
	if err := os.Rename(tempPath, path); err != nil {
		return fmt.Errorf("replace capability-pack state: %w", err)
	}
	return nil
}

func ValidateReceiptClient(receipt InstalledPackReceipt, scope string) error {
	if receipt.Selection.Client != "" && receipt.Surface != pack.SurfaceAgents {
		return failurecode.Error{Code: failurecode.IncompatibleResource, Message: fmt.Sprintf("receipt client selection is unsupported on %s", receipt.Surface)}
	}
	if receipt.Selection.Client != "" && scope != "global" {
		return failurecode.Error{Code: failurecode.IncompatibleResource, Message: "project receipt client selection is unsupported"}
	}
	roleSelected := false
	for _, resource := range receipt.Resources {
		if resource.Kind == "mcp_server" || resource.Kind == "command" || resource.Kind == "lifecycle" {
			return failurecode.Error{Code: failurecode.IncompatibleResource, Message: fmt.Sprintf("retired %s receipt is unsupported", resource.Kind)}
		}
		if receipt.Surface != pack.SurfaceAgents {
			continue
		}
		switch resource.Kind {
		case "agent":
			roleSelected = true
			if scope != "global" || receipt.Selection.Client != "codex" {
				return failurecode.Error{Code: failurecode.IncompatibleResource, Message: "Agents role receipt requires explicit codex client at global scope"}
			}
		case "instruction":
			if scope != "project" {
				return failurecode.Error{Code: failurecode.IncompatibleResource, Message: "Agents instruction receipt is project-only"}
			}
		}
	}
	if receipt.Selection.Client != "" && !roleSelected {
		return failurecode.Error{Code: failurecode.IncompatibleResource, Message: "receipt client selection requires an installed native role"}
	}
	return nil
}
