// Package capabilitypack owns capability-pack discovery and policy.
package capabilitypack

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/filelock"
)

// CatalogAdoptionGuide is the public procedure for state that predates
// catalog-bound receipts.
const CatalogAdoptionGuide = "https://github.com/yersonargotev/packy/blob/main/docs/catalog-adoption.md"

// SupportedSurfaces returns Packy's complete product-owned CLI surface set in
// stable display order. Pack manifests decide which members each Pack supports.
func SupportedSurfaces() []Surface {
	return []Surface{SurfaceAgents, SurfaceClaude}
}

// ValidateSurface rejects contracts outside the current product surface set.
func ValidateSurface(surface Surface) error {
	if !slices.Contains(SupportedSurfaces(), surface) {
		return failurecode.Error{Code: failurecode.UnsupportedSurface, Message: fmt.Sprintf("unsupported CLI surface %q; use claude or agents. Remove retired installations with the previous Packy binary before upgrading", surface)}
	}
	return nil
}

var (
	idPattern     = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)
	semverPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)
)

type Surface string

const (
	SurfaceAgents Surface = "agents"
	SurfaceClaude Surface = "claude"
)

type Requirements struct {
	Tools []string `json:"tools"`
}

// ReadinessObligation identifies a Pack-level condition whose satisfaction is
// required for the Pack to be ready on a selected surface.
type ReadinessObligation string

const (
	ReadinessRuntimeUsability     ReadinessObligation = "runtime-usability"
	ReadinessSurfaceAuthorization ReadinessObligation = "surface-authorization"
)

// PackOrigin identifies one immutable reviewed upstream source.
type PackOrigin struct {
	ID         string `json:"id"`
	Repository string `json:"repository"`
	Commit     string `json:"commit"`
	Revision   string `json:"revision,omitempty"`
}

type Resource struct {
	PluginExports     PluginExports
	OnDemand          *OnDemandSkill
	Variants          []ResourceVariant
	Origin            *ResourceOrigin
	ResolvedVariant   Surface
	Kind              string
	ID                string
	Source            string
	Description       string
	Mode              string
	Tools             []string
	Permissions       []string
	Requires          []string
	Conflicts         []string
	RequiresTools     []string
	Notices           []string
	Bindings          []Binding
	SurfaceExclusions []SurfaceExclusion
	License           string
	Attribution       string
	RuntimeModes      []RuntimeMode
	catalogRoot       string
}

// CatalogRootOr returns the immutable Catalog Snapshot root that owns this
// resource. Runtime adapters use fallback for synthetic and authoring resources
// that do not belong to a downloaded snapshot.
func (r Resource) CatalogRootOr(fallback string) string {
	if r.catalogRoot != "" {
		return r.catalogRoot
	}
	return fallback
}

type RuntimeModeRole string
type RuntimeRequirementKind string
type RuntimeAuthorityKind string
type RuntimeEffectKind string
type RuntimeScope string
type RuntimeFallbackKind string
type RuntimeUnavailablePolicy string

const (
	RuntimeModePrimary      RuntimeModeRole = "primary"
	RuntimeModeFallbackOnly RuntimeModeRole = "fallback_only"

	RuntimeRequirementTool           RuntimeRequirementKind = "tool"
	RuntimeRequirementAuthentication RuntimeRequirementKind = "authentication"
	RuntimeRequirementProjectLink    RuntimeRequirementKind = "project_link"
	RuntimeRequirementEntitlement    RuntimeRequirementKind = "entitlement"
	RuntimeRequirementServiceData    RuntimeRequirementKind = "service_data"

	RuntimeScopeConsumerProject   RuntimeScope = "consumer_project"
	RuntimeScopePackResource      RuntimeScope = "pack_resource"
	RuntimeScopeWorkstation       RuntimeScope = "workstation"
	RuntimeScopeLocalGit          RuntimeScope = "local_git"
	RuntimeScopeRemoteGit         RuntimeScope = "remote_git"
	RuntimeScopeVercelAccount     RuntimeScope = "vercel_account"
	RuntimeScopeVercelProject     RuntimeScope = "vercel_project"
	RuntimeScopeDeploymentPayload RuntimeScope = "deployment_payload"

	RuntimeFallbackNone RuntimeFallbackKind = "none"
	RuntimeFallbackMode RuntimeFallbackKind = "mode"

	RuntimeFailBeforeEffects RuntimeUnavailablePolicy = "fail_before_effects"
)

const (
	RuntimeAuthorityFilesystemRead          RuntimeAuthorityKind = "filesystem_read"
	RuntimeAuthorityFilesystemWrite         RuntimeAuthorityKind = "filesystem_write"
	RuntimeAuthorityProcessExecute          RuntimeAuthorityKind = "process_execute"
	RuntimeAuthorityNetwork                 RuntimeAuthorityKind = "network"
	RuntimeAuthorityEnvironmentInspect      RuntimeAuthorityKind = "environment_inspect"
	RuntimeAuthoritySecretUse               RuntimeAuthorityKind = "secret_use"
	RuntimeAuthorityPackageManagerExecute   RuntimeAuthorityKind = "package_manager_execute"
	RuntimeAuthorityGitInspect              RuntimeAuthorityKind = "git_inspect"
	RuntimeAuthorityGitCommit               RuntimeAuthorityKind = "git_commit"
	RuntimeAuthorityGitPush                 RuntimeAuthorityKind = "git_push"
	RuntimeAuthorityVercelProjectMutate     RuntimeAuthorityKind = "vercel_project_mutate"
	RuntimeAuthorityVercelEnvironmentMutate RuntimeAuthorityKind = "vercel_environment_mutate"
	RuntimeAuthorityVercelDomainMutate      RuntimeAuthorityKind = "vercel_domain_mutate"
	RuntimeAuthorityPreviewDeploy           RuntimeAuthorityKind = "preview_deploy"
	RuntimeAuthorityProductionDeploy        RuntimeAuthorityKind = "production_deploy"
	RuntimeAuthorityUpload                  RuntimeAuthorityKind = "upload"
	RuntimeAuthoritySubagentDelegate        RuntimeAuthorityKind = "subagent_delegate"
)

const (
	RuntimeEffectAuthenticationStateChange       RuntimeEffectKind = "authentication_state_change"
	RuntimeEffectConsumerProjectFileChange       RuntimeEffectKind = "consumer_project_file_change"
	RuntimeEffectConsumerProjectDependencyChange RuntimeEffectKind = "consumer_project_dependency_change"
	RuntimeEffectLocalGitChange                  RuntimeEffectKind = "local_git_change"
	RuntimeEffectRemoteGitChange                 RuntimeEffectKind = "remote_git_change"
	RuntimeEffectToolInstallation                RuntimeEffectKind = "tool_installation"
	RuntimeEffectVercelProjectChange             RuntimeEffectKind = "vercel_project_change"
	RuntimeEffectVercelEnvironmentChange         RuntimeEffectKind = "vercel_environment_change"
	RuntimeEffectVercelDomainChange              RuntimeEffectKind = "vercel_domain_change"
	RuntimeEffectUpload                          RuntimeEffectKind = "upload"
	RuntimeEffectPreviewDeployment               RuntimeEffectKind = "preview_deployment"
	RuntimeEffectProductionDeployment            RuntimeEffectKind = "production_deployment"
)

type RuntimeMode struct {
	ID            string                   `json:"id"`
	Role          RuntimeModeRole          `json:"role"`
	Requirements  []RuntimeRequirement     `json:"requirements"`
	Authorities   []RuntimeAuthority       `json:"authorities"`
	Effects       []RuntimeEffect          `json:"effects"`
	Fallback      RuntimeFallback          `json:"fallback"`
	OnUnavailable RuntimeUnavailablePolicy `json:"on_unavailable"`
}

type RuntimeRequirement struct {
	Kind    RuntimeRequirementKind `json:"kind"`
	ID      string                 `json:"id"`
	Version string                 `json:"version,omitempty"`
}

type RuntimeAuthority struct {
	Kind  RuntimeAuthorityKind `json:"kind"`
	Scope RuntimeScope         `json:"scope,omitempty"`
}

type RuntimeEffect struct {
	Kind  RuntimeEffectKind `json:"kind"`
	Scope RuntimeScope      `json:"scope,omitempty"`
}

type RuntimeFallback struct {
	Kind RuntimeFallbackKind `json:"kind"`
	Mode string              `json:"mode,omitempty"`
}

type ObservationState string
type ObservationReason string

const (
	ObservationAvailable   ObservationState = "available"
	ObservationUnavailable ObservationState = "unavailable"
	ObservationUnverified  ObservationState = "unverified"

	ObservationReasonVerified         ObservationReason = "verified"
	ObservationReasonNotFound         ObservationReason = "not_found"
	ObservationReasonPermissionDenied ObservationReason = "permission_denied"
	ObservationReasonVersionMismatch  ObservationReason = "version_mismatch"
	ObservationReasonObserverError    ObservationReason = "observer_error"
	ObservationReasonStale            ObservationReason = "stale"
)

type RuntimeObservation struct {
	State            ObservationState  `json:"state"`
	Reason           ObservationReason `json:"reason"`
	ObservedAt       string            `json:"observed_at"`
	ObserverRevision string            `json:"observer_revision"`
	RedactedIdentity string            `json:"redacted_identity,omitempty"`
}

// RuntimeRequirementObservation and RuntimeAuthorityObservation identify only
// declared portable facts. Their wire shapes cannot carry probe output,
// credential values, commands, or secret fingerprints.
type RuntimeRequirementObservation struct {
	Kind RuntimeRequirementKind `json:"kind"`
	ID   string                 `json:"id"`
	RuntimeObservation
}

type RuntimeAuthorityObservation struct {
	Kind  RuntimeAuthorityKind `json:"kind"`
	Scope RuntimeScope         `json:"scope"`
	RuntimeObservation
}

type RuntimeEvidence struct {
	Requirements []RuntimeRequirementObservation `json:"requirements"`
	Authorities  []RuntimeAuthorityObservation   `json:"authorities"`
}

// ClientProjection declares the concrete client and scopes reviewed for a native role.
type ClientProjection struct {
	Client string   `json:"client"`
	Scopes []string `json:"scopes"`
}

type Binding struct {
	ClientProjection *ClientProjection   `json:"client_projection,omitempty"`
	Surface          Surface             `json:"surface"`
	Projection       string              `json:"projection"`
	Name             string              `json:"name"`
	Invocation       string              `json:"invocation"`
	Mode             string              `json:"mode"`
	Degradation      string              `json:"degradation,omitempty"`
	Sharing          string              `json:"sharing"`
	Capabilities     []SurfaceCapability `json:"capabilities"`
	// aliased marks a native name set by an explicit user alias rather than
	// the catalog.
	aliased bool
}

// ReferencedSourcePaths returns the typed capability paths owned by this
// binding. Keeping this switch with the capability vocabulary prevents callers
// from silently omitting a new source-bearing capability.
func (b Binding) ReferencedSourcePaths() []string {
	var paths []string
	for _, capability := range b.Capabilities {
		switch capability.Type {
		case SurfaceCapabilityProjectInstruction:
			if capability.ProjectInstruction != nil {
				paths = append(paths, capability.ProjectInstruction.Source)
			}
		}
	}
	return paths
}

type SurfaceCapabilityType string

const (
	SurfaceCapabilityClaudeAgentDocument           SurfaceCapabilityType = "claude-agent-document"
	SurfaceCapabilityClaudeCompositeSkill          SurfaceCapabilityType = "claude-composite-skill"
	SurfaceCapabilityExternalExecutableAcquisition SurfaceCapabilityType = "external-executable-acquisition"
	SurfaceCapabilityProjectInstruction            SurfaceCapabilityType = "project-instruction"
	SurfaceCapabilitySkillTemplate                 SurfaceCapabilityType = "skill-template"
)

// SurfaceCapability is one reviewed host-native behavior requested by a
// binding. Its closed wire shape deliberately cannot carry extension data.
type SurfaceCapability struct {
	ClaudeAgentDocument           *ClaudeAgentDocumentCapability           `json:"claude_agent_document,omitempty"`
	ClaudeCompositeSkill          *ClaudeCompositeSkillCapability          `json:"claude_composite_skill,omitempty"`
	Type                          SurfaceCapabilityType                    `json:"type"`
	ExternalExecutableAcquisition *ExternalExecutableAcquisitionCapability `json:"external_executable_acquisition,omitempty"`
	ProjectInstruction            *ProjectInstructionCapability            `json:"project_instruction,omitempty"`
	SkillTemplate                 *SkillTemplateCapability                 `json:"skill_template,omitempty"`
}

type SkillTemplateNaming string

const (
	SkillTemplateNamingNative SkillTemplateNaming = "native"
	SkillTemplateNamingPack   SkillTemplateNaming = "pack"
)

// SkillTemplateCapability opts one skill source into reviewed Packy template
// rendering. Naming controls only the default native name; explicit activation
// aliases are applied after this default is resolved.
type SkillTemplateCapability struct {
	Naming SkillTemplateNaming `json:"naming"`
}

type ClaudeCompositeSkillCapability struct {
	Dependencies []ResourceIdentity `json:"dependencies"`
	References   []ResourceIdentity `json:"references"`
}

type ClaudeAgentDocumentCapability struct {
	Skills    []ResourceIdentity `json:"skills"`
	Authority AgentAuthority     `json:"authority"`
}

type ExternalExecutableAcquisitionCapability struct {
	Tool string `json:"tool"`
}

type ProjectInstructionCapability struct {
	ID     string `json:"id"`
	Source string `json:"source"`
}

// RequestsSurfaceCapability reports whether the resource's binding for one
// surface requests a reviewed host-native behavior.
func (r Resource) RequestsSurfaceCapability(surface Surface, capability SurfaceCapabilityType) bool {
	_, ok := r.SurfaceCapability(surface, capability)
	return ok
}

// RendersSkillTree reports whether a skill projects as a generated tree whose
// SKILL.md carries the effective native name: a reviewed skill template, or a
// copied skill renamed by an explicit alias so the host discovers that name.
func (r Resource) RendersSkillTree(surface Surface) bool {
	if r.RequestsSurfaceCapability(surface, SurfaceCapabilitySkillTemplate) {
		return true
	}
	if r.Kind != "skill" || r.RequestsSurfaceCapability(surface, SurfaceCapabilityClaudeCompositeSkill) {
		return false
	}
	for _, binding := range r.Bindings {
		if binding.Surface == surface && binding.aliased {
			return true
		}
	}
	return false
}

// SurfaceCapability returns the reviewed capability data requested by the
// resource's binding for one surface.
func (r Resource) SurfaceCapability(surface Surface, capability SurfaceCapabilityType) (SurfaceCapability, bool) {
	for _, binding := range r.Bindings {
		if binding.Surface != surface {
			continue
		}
		for _, requested := range binding.Capabilities {
			if requested.Type == capability {
				return requested, true
			}
		}
	}
	return SurfaceCapability{}, false
}

func (p Pack) RequestsSurfaceCapability(surface Surface, capability SurfaceCapabilityType) bool {
	for _, resource := range p.Resources {
		if resource.RequestsSurfaceCapability(surface, capability) {
			return true
		}
	}
	return false
}

func (p Pack) externalToolCapability(surface Surface, tool string) (SurfaceCapabilityType, bool) {
	for _, resource := range p.Resources {
		capability, ok := resource.SurfaceCapability(surface, SurfaceCapabilityExternalExecutableAcquisition)
		if ok && capability.ExternalExecutableAcquisition.Tool == tool {
			return SurfaceCapabilityExternalExecutableAcquisition, true
		}
	}
	return "", false
}

type AgentAuthority struct {
	PermissionMode string            `json:"permission_mode"`
	Authorities    []AuthorityRecord `json:"authorities"`
}

type AuthorityRecord struct {
	Portable     string   `json:"portable"`
	Declarations []string `json:"declarations"`
	Outcome      string   `json:"outcome"`
	ClaudeTools  []string `json:"claude_tools"`
	Fallback     string   `json:"fallback"`
}

type SurfaceExclusion struct {
	Surface Surface `json:"surface"`
	Mode    string  `json:"mode"`
	Code    string  `json:"code"`
	Reason  string  `json:"reason"`
}

type Contract struct {
	OptionalModes []OptionalMode `json:"optional_modes"`
}

type OptionalMode struct {
	ID          string   `json:"id"`
	Authorities []string `json:"authorities"`
	Fallback    string   `json:"fallback"`
}

// CatalogRef names the catalog repository and the Catalog Snapshot commit
// that a Pack contract comes from. The zero value names no catalog, as for a
// catalog root that Packy reads in place.
type CatalogRef struct {
	Repository string `json:"catalog_repository,omitempty"`
	Commit     string `json:"catalog_snapshot,omitempty"`
}

func (r CatalogRef) label() string { return r.Repository + "@" + r.Commit }

func (r CatalogRef) paired() bool { return (r.Repository == "") == (r.Commit == "") }

var catalogRepositoryPattern = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// CanonicalCatalogRepository lowercases an ASCII GitHub owner/name to its
// canonical form and rejects any other value.
func CanonicalCatalogRepository(value string) (string, error) {
	owner, name, _ := strings.Cut(value, "/")
	if !catalogRepositoryPattern.MatchString(value) || strings.Trim(owner, ".") == "" || strings.Trim(name, ".") == "" {
		return "", fmt.Errorf("catalog repository %q is not a GitHub owner/repo", value)
	}
	return strings.ToLower(value), nil
}

// canonical returns r with its repository in canonical form. The zero value
// names no catalog and stays as it is.
func (r CatalogRef) canonical() (CatalogRef, error) {
	if r.Repository == "" {
		return r, nil
	}
	repository, err := CanonicalCatalogRepository(r.Repository)
	if err != nil {
		return CatalogRef{}, err
	}
	r.Repository = repository
	return r, nil
}

type Pack struct {
	Origins              []PackOrigin
	ID                   string
	Version              string
	CatalogRef           CatalogRef
	Description          string
	Selectable           bool
	Surfaces             []Surface
	ReadinessObligations []ReadinessObligation
	Requires             Requirements
	Resources            []Resource
	Contract             Contract
	skillTemplateSurface Surface
}

type ResourceCounts struct {
	Skills       int
	Instructions int
	Agents       int
	Assets       int
	Notices      int
}

func (p Pack) ResourceCounts() ResourceCounts {
	var counts ResourceCounts
	for _, resource := range p.Resources {
		switch resource.Kind {
		case "skill":
			counts.Skills++
		case "instruction":
			counts.Instructions++
		case "agent":
			counts.Agents++
		case "asset":
			counts.Assets++
		case "notice":
			counts.Notices++
		}
	}
	return counts
}

// SelectedSnapshot names one Catalog Snapshot root, the catalog identity of
// its Packs, and the trust policy name of the catalog registration that
// verified it. The zero Ref names a catalog root that Packy reads in place,
// with no trust policy.
type SelectedSnapshot struct {
	Root  string
	Ref   CatalogRef
	Trust string
}

// CatalogDisclosure names the catalog repository that a Pack comes from and
// the trust policy of its registration.
type CatalogDisclosure struct {
	Repository string `json:"repository"`
	Trust      string `json:"trust"`
}

// Catalog is the set of Packs in every selected Catalog Snapshot. Pack IDs are
// unique across its snapshots.
type Catalog struct {
	packs                 []Pack
	snapshots             []SelectedSnapshot
	resolveSnapshot       SnapshotResolver
	entries               []catalogEntry
	deferSourceValidation bool
	transactionHeld       bool
	discoveredUnderLock   bool
	// retained marks a Catalog discovered from immutable retained Catalog
	// Snapshots. Every observation still runs their integrity check through
	// the resolver, so it serves the discovered Packs without reading them again.
	retained       bool
	validateSource func(context.Context) error
}

type catalogEntry struct {
	ID          string
	Description string
	Surfaces    []Surface
}

type CatalogDetail struct {
	Pack              Pack
	ResourceInventory []DescriptiveResource
}

// Discover loads the strict initial catalog from a Packy-owned catalog root.
func Discover(ctx context.Context, catalogRoot string) (Catalog, error) {
	return discoverProductionCatalog(ctx, []SelectedSnapshot{{Root: catalogRoot}}, true, nil)
}

// DiscoverForDurableIntents retains the lifecycle-facing name while loading
// only the current manifest generation.
func DiscoverForDurableIntents(ctx context.Context, catalogRoot string) (Catalog, error) {
	return discoverProductionCatalog(ctx, []SelectedSnapshot{{Root: catalogRoot}}, false, nil)
}

// DiscoverValidatedForDurableIntents validates the selected source under the
// catalog transaction before discovery and every subsequent catalog observation.
// Validation must be read-only and must not acquire the catalog lock itself.
func DiscoverValidatedForDurableIntents(ctx context.Context, catalogRoot string, validate func(context.Context) error) (Catalog, error) {
	return discoverProductionCatalog(ctx, []SelectedSnapshot{{Root: catalogRoot}}, false, validate)
}

// SnapshotResolver runs, or reuses from earlier in the invocation, the Catalog
// Snapshot integrity check of the retained snapshot that a CatalogRef names,
// including the resource sources of every Pack, and returns its root. It runs
// while a catalog observation lock is held, so it must be read-only and must
// not acquire a catalog lock.
type SnapshotResolver func(context.Context, CatalogRef) (string, error)

// DiscoverRetainedForDurableIntents loads the immutable selected Catalog
// Snapshots of every registered catalog as one Catalog. Historical lifecycle
// reads resolve through the supplied snapshot resolver instead of following a
// current selection. The resolver also validates every selected snapshot
// before discovery and every observation.
func DiscoverRetainedForDurableIntents(ctx context.Context, selected []SelectedSnapshot, resolveSnapshot SnapshotResolver) (Catalog, error) {
	catalog, err := discoverProductionCatalog(ctx, selected, false, func(ctx context.Context) error {
		for _, snapshot := range selected {
			root, err := resolveSnapshot(ctx, snapshot.Ref)
			if err != nil {
				return err
			}
			if filepath.Clean(root) != filepath.Clean(snapshot.Root) {
				return fmt.Errorf("retained Catalog Snapshot %s resolved outside its selected root", snapshot.Ref.label())
			}
		}
		return nil
	})
	if err != nil {
		return Catalog{}, err
	}
	catalog.resolveSnapshot = resolveSnapshot
	catalog.retained = true
	return catalog, nil
}

// discoverRetainedForDurableIntentsUnlocked reads a catalog root returned by a
// validating immutable-snapshot resolver. Callers may already hold another
// snapshot's observation lock, so this path must not acquire a catalog lock.
func discoverRetainedForDurableIntentsUnlocked(catalogRoot string, ref CatalogRef, resolveSnapshot SnapshotResolver) (Catalog, error) {
	catalog, err := discoverSnapshotsUnlocked([]SelectedSnapshot{{Root: catalogRoot, Ref: ref}}, false)
	if err != nil {
		return Catalog{}, err
	}
	catalog.resolveSnapshot = resolveSnapshot
	catalog.retained = true
	return catalog, nil
}

func discoverProductionCatalog(ctx context.Context, snapshots []SelectedSnapshot, validateSources bool, validate func(context.Context) error) (Catalog, error) {
	var catalog Catalog
	source := Catalog{snapshots: snapshots, validateSource: validate}
	err := source.withCatalogLock(ctx, func(locked Catalog) error {
		var err error
		catalog, err = discoverSnapshotsUnlocked(snapshots, validateSources)
		catalog.validateSource = locked.validateSource
		return err
	})
	return catalog, err
}

func discoverSnapshotsUnlocked(snapshots []SelectedSnapshot, validateSources bool) (Catalog, error) {
	catalog := Catalog{snapshots: slices.Clone(snapshots), deferSourceValidation: !validateSources}
	owners := map[string]CatalogRef{}
	for _, snapshot := range snapshots {
		packs, entries, err := discoverCurrentCatalogUnlocked(snapshot.Root, validateSources)
		if err != nil {
			return Catalog{}, err
		}
		for _, pack := range packs {
			if owner, duplicate := owners[pack.ID]; duplicate {
				return Catalog{}, fmt.Errorf("Pack %q is in both catalog %s and catalog %s", pack.ID, owner.Repository, snapshot.Ref.Repository)
			}
			owners[pack.ID] = snapshot.Ref
			pack.CatalogRef = snapshot.Ref
			catalog.packs = append(catalog.packs, pack)
		}
		catalog.entries = append(catalog.entries, entries...)
	}
	sort.Slice(catalog.packs, func(i, j int) bool { return catalog.packs[i].ID < catalog.packs[j].ID })
	sort.Slice(catalog.entries, func(i, j int) bool { return catalog.entries[i].ID < catalog.entries[j].ID })
	return catalog, nil
}

func discoverCurrentCatalogUnlocked(catalogRoot string, validateSources bool) ([]Pack, []catalogEntry, error) {
	entries, err := os.ReadDir(filepath.Join(catalogRoot, "packs"))
	if err != nil {
		return nil, nil, fmt.Errorf("read Pack catalog: %w", err)
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			return nil, nil, fmt.Errorf("unexpected Pack catalog entry %q", entry.Name())
		}
	}
	loaded := make([]Pack, len(entries))
	errs := make([]error, len(entries))
	var wg sync.WaitGroup
	for i, entry := range entries {
		wg.Go(func() {
			packRoot := filepath.Join(catalogRoot, "packs", entry.Name())
			loaded[i], errs[i] = LoadCurrentManifest(filepath.Join(packRoot, "pack.json"), packRoot, validateSources)
		})
	}
	wg.Wait()
	packs := make([]Pack, 0, len(entries))
	metadata := make([]catalogEntry, 0, len(entries))
	for i, entry := range entries {
		pack, err := loaded[i], errs[i]
		if err != nil {
			return nil, nil, err
		}
		if pack.ID != entry.Name() {
			return nil, nil, fmt.Errorf("Pack directory %q contains manifest id %q", entry.Name(), pack.ID)
		}
		if !pack.Selectable {
			continue
		}
		packs = append(packs, pack)
		metadata = append(metadata, catalogEntry{ID: pack.ID, Description: pack.Description, Surfaces: append([]Surface(nil), pack.Surfaces...)})
	}
	return packs, metadata, nil
}

func (c Catalog) refreshed(ctx context.Context) (Catalog, error) {
	if len(c.roots()) == 0 || c.discoveredUnderLock || c.retained {
		return c, nil
	}
	var refreshed Catalog
	err := c.withCatalogLock(ctx, func(locked Catalog) error {
		var err error
		refreshed, err = discoverSnapshotsUnlocked(c.snapshots, !c.deferSourceValidation)
		refreshed.transactionHeld = locked.transactionHeld
		refreshed.discoveredUnderLock = true
		refreshed.validateSource = locked.validateSource
		refreshed.resolveSnapshot = locked.resolveSnapshot
		return err
	})
	return refreshed, err
}

// withCatalogLock holds the observation lock of every snapshot root, acquired
// in path order so that observations spanning several catalogs cannot
// deadlock.
func (c Catalog) withCatalogLock(ctx context.Context, observe func(Catalog) error) error {
	roots := c.roots()
	if len(roots) == 0 || c.transactionHeld {
		return observe(c)
	}
	held := c
	held.transactionHeld = true
	var lock func([]string) error
	lock = func(remaining []string) error {
		if len(remaining) > 0 {
			return filelock.WithExclusive(ctx, remaining[0], func() error { return lock(remaining[1:]) })
		}
		if c.validateSource != nil {
			if err := c.validateSource(ctx); err != nil {
				return err
			}
		}
		return observe(held)
	}
	return lock(roots)
}

func (c Catalog) roots() []string {
	roots := []string{}
	for _, snapshot := range c.snapshots {
		if snapshot.Root != "" {
			roots = append(roots, filepath.Clean(snapshot.Root))
		}
	}
	slices.Sort(roots)
	return slices.Compact(roots)
}

// Disclosure returns the repository and trust policy of the registered catalog
// that ref names, or nil when ref names no catalog with a trust policy, as for
// a catalog root that Packy reads in place.
func (c Catalog) Disclosure(ref CatalogRef) *CatalogDisclosure {
	for _, snapshot := range c.snapshots {
		if ref.Repository != "" && snapshot.Ref.Repository == ref.Repository && snapshot.Trust != "" {
			return &CatalogDisclosure{Repository: ref.Repository, Trust: snapshot.Trust}
		}
	}
	return nil
}

// bound reports whether the Catalog names the catalog of its Packs, as every
// downloaded Catalog Snapshot does.
func (c Catalog) bound() bool {
	for _, snapshot := range c.snapshots {
		if snapshot.Ref != (CatalogRef{}) {
			return true
		}
	}
	return false
}

// registers reports whether a Pack from repository can resolve here. It can
// when the repository has a selected Catalog Snapshot or when the Catalog
// names no catalog.
func (c Catalog) registers(repository string) bool {
	if !c.bound() {
		return true
	}
	for _, snapshot := range c.snapshots {
		if snapshot.Ref.Repository == repository {
			return true
		}
	}
	return false
}

// UnregisteredCatalogError reports a Pack whose receipt or lock names a
// catalog that the workstation has not registered.
type UnregisteredCatalogError struct {
	PackID     string
	Repository string
}

func (e UnregisteredCatalogError) Error() string {
	return fmt.Sprintf("capability pack %q comes from catalog %s, which is not registered on this workstation; register it with `packy catalog add %s`", e.PackID, e.Repository, e.Repository)
}

func (UnregisteredCatalogError) FailureCode() failurecode.Code { return failurecode.CatalogUnavailable }

func unregisteredCatalogError(id, repository string) error {
	return UnregisteredCatalogError{PackID: id, Repository: repository}
}

func (c Catalog) selects(ref CatalogRef) bool {
	if len(c.snapshots) == 0 {
		return ref == CatalogRef{}
	}
	for _, snapshot := range c.snapshots {
		if snapshot.Ref == ref {
			return true
		}
	}
	return false
}

func (c Catalog) List() []Pack {
	packs := make([]Pack, len(c.packs))
	for i, pack := range c.packs {
		packs[i] = clonePack(pack)
	}
	return packs
}

// ListDetails returns detached metadata only after every advertised current
// pack has passed the same fresh validation as ListCurrent.
func (c Catalog) ListDetails(ctx context.Context) ([]CatalogDetail, error) {
	var details []CatalogDetail
	err := c.withCatalogLock(ctx, func(locked Catalog) error {
		fresh, err := locked.refreshed(ctx)
		if err != nil {
			return err
		}
		details = make([]CatalogDetail, 0, len(fresh.packs))
		for _, metadata := range fresh.packs {
			pack, err := fresh.showUnlocked(metadata.ID)
			if err != nil {
				return err
			}
			details = append(details, catalogDetail(pack))
		}
		return nil
	})
	return details, err
}

func (c Catalog) ShowDetail(ctx context.Context, id string) (CatalogDetail, error) {
	pack, err := c.Show(ctx, id)
	if err != nil {
		return CatalogDetail{}, err
	}
	return catalogDetail(pack), nil
}

// ListCurrent returns only after every advertised catalog-current pack has
// passed the same source validation as direct current selection.
func (c Catalog) ListCurrent(ctx context.Context) ([]Pack, error) {
	var packs []Pack
	err := c.withCatalogLock(ctx, func(locked Catalog) error {
		fresh, err := locked.refreshed(ctx)
		if err != nil {
			return err
		}
		packs = make([]Pack, 0, len(fresh.packs))
		for _, metadata := range fresh.packs {
			pack, err := fresh.showUnlocked(metadata.ID)
			if err != nil {
				return err
			}
			packs = append(packs, pack)
		}
		return nil
	})
	return packs, err
}

func (c Catalog) Show(ctx context.Context, id string) (Pack, error) {
	if !c.deferSourceValidation && c.validateSource == nil {
		return c.showUnlocked(id)
	}
	var pack Pack
	err := c.withCatalogLock(ctx, func(locked Catalog) error {
		fresh, err := locked.refreshed(ctx)
		if err != nil {
			return err
		}
		pack, err = fresh.showUnlocked(id)
		return err
	})
	return pack, err
}

func (c Catalog) showUnlocked(id string) (Pack, error) {
	for _, pack := range c.packs {
		if pack.ID == id {
			if c.deferSourceValidation && !c.snapshotsValidateSources() {
				if err := validatePackResourceSources(pack, ""); err != nil {
					return Pack{}, fmt.Errorf("invalid catalog-current pack %q: %w", id, err)
				}
			}
			return clonePack(pack), nil
		}
	}
	return Pack{}, failurecode.Error{Code: failurecode.UnknownPack, Message: fmt.Sprintf("unknown capability pack %q; run `packy list` to see available packs", id)}
}

// snapshotsValidateSources reports that every snapshot root of the catalog
// comes from a SnapshotResolver, whose Catalog Snapshot integrity check already
// validated the resource sources of every Pack in this invocation, so Show does
// not validate them again.
func (c Catalog) snapshotsValidateSources() bool { return c.resolveSnapshot != nil }

func (c Catalog) catalogMetadata(id string) (Pack, error) {
	if pack, ok := c.catalogMetadataIfPresent(id); ok {
		return pack, nil
	}
	return Pack{}, failurecode.Error{Code: failurecode.UnknownPack, Message: fmt.Sprintf("unknown capability pack %q; run `packy list` to see available packs", id)}
}

func (c Catalog) catalogMetadataIfPresent(id string) (Pack, bool) {
	for _, pack := range c.packs {
		if pack.ID == id {
			return clonePack(pack), true
		}
	}
	return Pack{}, false
}

// currentFor returns the catalog-current Pack only when it comes from the
// catalog that ref names, so an installed Pack never follows its ID into
// another catalog.
func (c Catalog) currentFor(id string, ref CatalogRef) (Pack, bool) {
	pack, ok := c.catalogMetadataIfPresent(id)
	if !ok || ref.Repository != "" && pack.CatalogRef.Repository != ref.Repository {
		return Pack{}, false
	}
	return pack, true
}

func clonePack(pack Pack) Pack {
	pack.Origins = slices.Clone(pack.Origins)
	pack.Surfaces = slices.Clone(pack.Surfaces)
	pack.ReadinessObligations = slices.Clone(pack.ReadinessObligations)
	pack.Requires.Tools = slices.Clone(pack.Requires.Tools)
	pack.Resources = slices.Clone(pack.Resources)
	for i := range pack.Resources {
		pack.Resources[i].PluginExports = clonePluginExports(pack.Resources[i].PluginExports)
		pack.Resources[i].OnDemand = cloneOnDemand(pack.Resources[i].OnDemand)
		pack.Resources[i].Variants = cloneVariants(pack.Resources[i].Variants)
		if pack.Resources[i].Origin != nil {
			origin := *pack.Resources[i].Origin
			pack.Resources[i].Origin = &origin
		}
		pack.Resources[i].Tools = slices.Clone(pack.Resources[i].Tools)
		pack.Resources[i].Permissions = slices.Clone(pack.Resources[i].Permissions)
		pack.Resources[i].Requires = slices.Clone(pack.Resources[i].Requires)
		pack.Resources[i].Conflicts = slices.Clone(pack.Resources[i].Conflicts)
		pack.Resources[i].RequiresTools = slices.Clone(pack.Resources[i].RequiresTools)
		pack.Resources[i].Notices = slices.Clone(pack.Resources[i].Notices)
		pack.Resources[i].Bindings = slices.Clone(pack.Resources[i].Bindings)
		pack.Resources[i].SurfaceExclusions = slices.Clone(pack.Resources[i].SurfaceExclusions)
		for j := range pack.Resources[i].Bindings {
			binding := &pack.Resources[i].Bindings[j]
			if binding.ClientProjection != nil {
				projection := *binding.ClientProjection
				projection.Scopes = slices.Clone(projection.Scopes)
				binding.ClientProjection = &projection
			}
			binding.Capabilities = slices.Clone(binding.Capabilities)
			for k := range binding.Capabilities {
				if binding.Capabilities[k].ClaudeCompositeSkill != nil {
					copy := *binding.Capabilities[k].ClaudeCompositeSkill
					copy.Dependencies = slices.Clone(copy.Dependencies)
					copy.References = slices.Clone(copy.References)
					binding.Capabilities[k].ClaudeCompositeSkill = &copy
				}
				if binding.Capabilities[k].ClaudeAgentDocument != nil {
					copy := *binding.Capabilities[k].ClaudeAgentDocument
					copy.Skills = slices.Clone(copy.Skills)
					copy.Authority.Authorities = slices.Clone(copy.Authority.Authorities)
					for n := range copy.Authority.Authorities {
						copy.Authority.Authorities[n].Declarations = slices.Clone(copy.Authority.Authorities[n].Declarations)
						copy.Authority.Authorities[n].ClaudeTools = slices.Clone(copy.Authority.Authorities[n].ClaudeTools)
					}
					binding.Capabilities[k].ClaudeAgentDocument = &copy
				}
				if binding.Capabilities[k].ExternalExecutableAcquisition != nil {
					copy := *binding.Capabilities[k].ExternalExecutableAcquisition
					binding.Capabilities[k].ExternalExecutableAcquisition = &copy
				}
				if binding.Capabilities[k].ProjectInstruction != nil {
					copy := *binding.Capabilities[k].ProjectInstruction
					binding.Capabilities[k].ProjectInstruction = &copy
				}
				if binding.Capabilities[k].SkillTemplate != nil {
					copy := *binding.Capabilities[k].SkillTemplate
					binding.Capabilities[k].SkillTemplate = &copy
				}
			}
		}
	}
	pack.Contract.OptionalModes = slices.Clone(pack.Contract.OptionalModes)
	for i := range pack.Contract.OptionalModes {
		pack.Contract.OptionalModes[i].Authorities = slices.Clone(pack.Contract.OptionalModes[i].Authorities)
	}
	return pack
}

func catalogDetail(pack Pack) CatalogDetail {
	return CatalogDetail{
		Pack:              clonePack(pack),
		ResourceInventory: descriptiveResourceInventory(pack),
	}
}

func validateV3Surfaces(surfaces []Surface) error {
	if len(surfaces) == 0 {
		return fmt.Errorf("surfaces must contain at least one surface")
	}
	for i, surface := range surfaces {
		if err := ValidateSurface(surface); err != nil {
			return err
		}
		if i > 0 && surfaces[i-1] >= surface {
			return fmt.Errorf("surfaces must be a sorted set")
		}
	}
	return nil
}

var runtimeRequirementKinds = map[RuntimeRequirementKind]bool{
	RuntimeRequirementTool:           true,
	RuntimeRequirementAuthentication: true,
	RuntimeRequirementProjectLink:    true,
	RuntimeRequirementEntitlement:    true,
	RuntimeRequirementServiceData:    true,
}

var runtimeAuthorityScopes = map[RuntimeAuthorityKind]map[RuntimeScope]bool{
	RuntimeAuthorityFilesystemRead:          {RuntimeScopeConsumerProject: true, RuntimeScopePackResource: true},
	RuntimeAuthorityFilesystemWrite:         {RuntimeScopeConsumerProject: true},
	RuntimeAuthorityProcessExecute:          {RuntimeScopeConsumerProject: true, RuntimeScopeLocalGit: true},
	RuntimeAuthorityNetwork:                 {RuntimeScopeRemoteGit: true, RuntimeScopeVercelAccount: true, RuntimeScopeVercelProject: true},
	RuntimeAuthorityEnvironmentInspect:      {RuntimeScopeConsumerProject: true},
	RuntimeAuthoritySecretUse:               {RuntimeScopeVercelAccount: true},
	RuntimeAuthorityPackageManagerExecute:   {RuntimeScopeWorkstation: true},
	RuntimeAuthorityGitInspect:              {RuntimeScopeLocalGit: true},
	RuntimeAuthorityGitCommit:               {RuntimeScopeLocalGit: true},
	RuntimeAuthorityGitPush:                 {RuntimeScopeRemoteGit: true},
	RuntimeAuthorityVercelProjectMutate:     {RuntimeScopeVercelProject: true},
	RuntimeAuthorityVercelEnvironmentMutate: {RuntimeScopeVercelProject: true},
	RuntimeAuthorityVercelDomainMutate:      {RuntimeScopeVercelProject: true},
	RuntimeAuthorityPreviewDeploy:           {RuntimeScopeVercelProject: true},
	RuntimeAuthorityProductionDeploy:        {RuntimeScopeVercelProject: true},
	RuntimeAuthorityUpload:                  {RuntimeScopeDeploymentPayload: true},
	RuntimeAuthoritySubagentDelegate:        {RuntimeScopeConsumerProject: true},
}

func runtimeScopedKey[K ~string, S ~string](kind K, scope S) string {
	return string(kind) + "\x00" + string(scope)
}

var observationReasons = map[ObservationState]map[ObservationReason]bool{
	ObservationAvailable:   {ObservationReasonVerified: true},
	ObservationUnavailable: {ObservationReasonNotFound: true, ObservationReasonPermissionDenied: true, ObservationReasonVersionMismatch: true},
	ObservationUnverified:  {ObservationReasonObserverError: true, ObservationReasonStale: true},
}

func validateRuntimeObservation(observation RuntimeObservation) error {
	if !observationReasons[observation.State][observation.Reason] {
		return fmt.Errorf("observation state or reason is invalid")
	}
	if _, err := time.Parse(time.RFC3339, observation.ObservedAt); err != nil {
		return fmt.Errorf("observation observed_at must be RFC3339")
	}
	if strings.TrimSpace(observation.ObserverRevision) == "" {
		return fmt.Errorf("observation observer_revision is required")
	}
	if observation.RedactedIdentity != "" && !idPattern.MatchString(observation.RedactedIdentity) {
		return fmt.Errorf("observation redacted_identity must be portable kebab-case")
	}
	return nil
}

func ValidateRuntimeRequirementObservation(observation RuntimeRequirementObservation) error {
	if !runtimeRequirementKinds[observation.Kind] || !idPattern.MatchString(observation.ID) {
		return fmt.Errorf("requirement observation identity is invalid")
	}
	return validateRuntimeObservation(observation.RuntimeObservation)
}

func ValidateRuntimeAuthorityObservation(observation RuntimeAuthorityObservation) error {
	if !runtimeAuthorityScopes[observation.Kind][observation.Scope] {
		return fmt.Errorf("authority observation kind or scope is invalid")
	}
	return validateRuntimeObservation(observation.RuntimeObservation)
}

func ValidateRuntimeEvidence(evidence RuntimeEvidence) error {
	if evidence.Requirements == nil || evidence.Authorities == nil {
		return fmt.Errorf("runtime evidence arrays are required and non-null")
	}
	for i, observation := range evidence.Requirements {
		if err := ValidateRuntimeRequirementObservation(observation); err != nil {
			return err
		}
		if i > 0 && runtimeScopedKey(evidence.Requirements[i-1].Kind, evidence.Requirements[i-1].ID) >= runtimeScopedKey(observation.Kind, observation.ID) {
			return fmt.Errorf("runtime requirement observations must be sorted without duplicates")
		}
	}
	for i, observation := range evidence.Authorities {
		if err := ValidateRuntimeAuthorityObservation(observation); err != nil {
			return err
		}
		if i > 0 && runtimeScopedKey(evidence.Authorities[i-1].Kind, evidence.Authorities[i-1].Scope) >= runtimeScopedKey(observation.Kind, observation.Scope) {
			return fmt.Errorf("runtime authority observations must be sorted without duplicates")
		}
	}
	return nil
}

func DecodeRuntimeEvidence(data []byte) (RuntimeEvidence, error) {
	var evidence RuntimeEvidence
	if err := strictDecode(data, &evidence); err != nil {
		return RuntimeEvidence{}, err
	}
	if err := ValidateRuntimeEvidence(evidence); err != nil {
		return RuntimeEvidence{}, err
	}
	return evidence, nil
}

func validateResourceV3(resource Resource, surfaces []Surface, optionalModes []OptionalMode) error {
	if err := validatePluginExports(resource); err != nil {
		return err
	}
	if err := validateOnDemand(resource); err != nil {
		return err
	}
	if resource.Requires == nil || resource.Bindings == nil || resource.SurfaceExclusions == nil {
		return fmt.Errorf("requires, bindings, and surface_exclusions are required non-null arrays")
	}
	if !sort.StringsAreSorted(resource.Requires) || hasDuplicateStrings(resource.Requires) {
		return fmt.Errorf("requires must be a sorted set of canonical identities")
	}
	for _, dependency := range resource.Requires {
		if !validResourceIdentity(dependency) {
			return fmt.Errorf("requires identity %q must be <kind>:<id>", dependency)
		}
	}
	switch resource.Kind {
	case "skill", "instruction", "agent", "asset", "notice":
		if err := validateSourcePath(resource.Source); err != nil {
			return fmt.Errorf("source: %w", err)
		}
	default:
		return fmt.Errorf("unsupported resource kind %q", resource.Kind)
	}
	if resource.Kind == "agent" {
		if strings.TrimSpace(resource.Description) == "" || (resource.Mode != "primary" && resource.Mode != "subagent") || resource.Tools == nil || resource.Permissions == nil {
			return fmt.Errorf("agent description, mode, tools, and permissions are required")
		}
		if !sortedPortableSet(resource.Tools, idPattern.MatchString) || !sortedPortableSet(resource.Permissions, func(v string) bool { return portableAuthorities[v] }) {
			return fmt.Errorf("agent tools and permissions must be sorted supported sets")
		}
	}
	if resource.Kind == "notice" {
		if resource.License == "" || strings.TrimSpace(resource.Attribution) == "" || len(resource.Requires) != 0 || len(resource.Bindings) != 0 || len(resource.SurfaceExclusions) != 0 {
			return fmt.Errorf("notice requires license and attribution and empty requires, bindings, and surface_exclusions")
		}
		return nil
	}
	if resource.Kind == "asset" {
		if len(resource.Bindings) != 0 || len(resource.SurfaceExclusions) != 0 {
			return fmt.Errorf("asset bindings and surface_exclusions must be empty")
		}
		return nil
	}
	seen := map[Surface]bool{}
	for _, binding := range resource.Bindings {
		if seen[binding.Surface] {
			return fmt.Errorf("duplicate or contradictory surface outcome %q", binding.Surface)
		}
		seen[binding.Surface] = true
		if err := validateBindingV3(resource, binding, optionalModes); err != nil {
			return err
		}
	}
	for i, exclusion := range resource.SurfaceExclusions {
		if i > 0 && resource.SurfaceExclusions[i-1].Surface >= exclusion.Surface {
			return fmt.Errorf("surface_exclusions must be sorted by surface without duplicates")
		}
		if seen[exclusion.Surface] {
			return fmt.Errorf("duplicate or contradictory surface outcome %q", exclusion.Surface)
		}
		seen[exclusion.Surface] = true
		if exclusion.Mode != "optional" && exclusion.Mode != "mandatory" {
			return fmt.Errorf("surface exclusion mode must be optional or mandatory")
		}
		if !idPattern.MatchString(exclusion.Code) || strings.TrimSpace(exclusion.Reason) == "" {
			return fmt.Errorf("surface exclusion code and reason are required")
		}
	}
	for i, b := range resource.Bindings {
		if i > 0 && resource.Bindings[i-1].Surface >= b.Surface {
			return fmt.Errorf("bindings must be sorted by surface without duplicates")
		}
	}
	for _, surface := range surfaces {
		if !seen[surface] {
			return fmt.Errorf("missing binding-or-exclusion outcome for surface %q", surface)
		}
	}
	if len(seen) != len(surfaces) {
		return fmt.Errorf("surface outcome targets an undeclared surface")
	}
	return nil
}

func validateBindingV3(resource Resource, binding Binding, optionalModes []OptionalMode) error {
	kind := resource.Kind
	if err := validateClientProjection(kind, binding); err != nil {
		return err
	}
	if binding.Surface != SurfaceClaude && binding.Surface != SurfaceAgents {
		return fmt.Errorf("binding surface %q is unsupported", binding.Surface)
	}
	if !idPattern.MatchString(binding.Name) || strings.TrimSpace(binding.Invocation) == "" || (binding.Mode != "native" && binding.Mode != "degraded") || (binding.Sharing != "exclusive" && binding.Sharing != "shared") {
		return fmt.Errorf("binding name, invocation, mode, and sharing are invalid")
	}
	if binding.Mode == "degraded" && strings.TrimSpace(binding.Degradation) == "" {
		return fmt.Errorf("degradation is required when mode is degraded")
	}
	if binding.Mode == "native" && binding.Degradation != "" {
		return fmt.Errorf("degradation is forbidden when mode is native")
	}
	if binding.Capabilities == nil {
		return fmt.Errorf("capabilities is a required non-null array")
	}
	for i, capability := range binding.Capabilities {
		if i > 0 && binding.Capabilities[i-1].Type >= capability.Type {
			return fmt.Errorf("capabilities must be sorted by type without duplicates")
		}
		switch capability.Type {
		case SurfaceCapabilityExternalExecutableAcquisition:
			if capability.ExternalExecutableAcquisition == nil {
				return fmt.Errorf("surface capability %q requires external_executable_acquisition data", capability.Type)
			}
			if capability.ClaudeAgentDocument != nil || capability.ClaudeCompositeSkill != nil || capability.ProjectInstruction != nil || capability.SkillTemplate != nil {
				return fmt.Errorf("surface capability %q does not accept other capability data", capability.Type)
			}
			if !idPattern.MatchString(capability.ExternalExecutableAcquisition.Tool) {
				return fmt.Errorf("surface capability %q external_executable_acquisition tool must be lowercase kebab-case", capability.Type)
			}
			if capability.ExternalExecutableAcquisition.Tool != "engram" {
				return fmt.Errorf("surface capability %q external_executable_acquisition tool %q is unsupported", capability.Type, capability.ExternalExecutableAcquisition.Tool)
			}
		case SurfaceCapabilityProjectInstruction:
			if binding.Surface != SurfaceAgents {
				return fmt.Errorf("surface capability %q requires a agents binding", capability.Type)
			}
			if capability.ProjectInstruction == nil {
				return fmt.Errorf("surface capability %q requires project_instruction data", capability.Type)
			}
			if capability.ClaudeAgentDocument != nil || capability.ClaudeCompositeSkill != nil || capability.ExternalExecutableAcquisition != nil || capability.SkillTemplate != nil {
				return fmt.Errorf("surface capability %q does not accept external_executable_acquisition data", capability.Type)
			}
			if !idPattern.MatchString(capability.ProjectInstruction.ID) {
				return fmt.Errorf("surface capability %q project_instruction id must be lowercase kebab-case", capability.Type)
			}
			if err := validateSourcePath(capability.ProjectInstruction.Source); err != nil {
				return fmt.Errorf("surface capability %q project_instruction source: %w", capability.Type, err)
			}
		case SurfaceCapabilityClaudeCompositeSkill:
			if binding.Surface != SurfaceClaude || binding.Projection != "skill" || resource.Kind != "skill" {
				return fmt.Errorf("surface capability %q requires a Claude skill binding", capability.Type)
			}
			if capability.ClaudeCompositeSkill == nil {
				return fmt.Errorf("surface capability %q requires claude_composite_skill data", capability.Type)
			}
			if capability.ClaudeAgentDocument != nil || capability.ExternalExecutableAcquisition != nil || capability.ProjectInstruction != nil || capability.SkillTemplate != nil {
				return fmt.Errorf("surface capability %q does not accept other capability data", capability.Type)
			}
			if capability.ClaudeCompositeSkill.Dependencies == nil || capability.ClaudeCompositeSkill.References == nil {
				return fmt.Errorf("surface capability %q dependencies and references are required non-null arrays", capability.Type)
			}
		case SurfaceCapabilityClaudeAgentDocument:
			if binding.Surface != SurfaceClaude || binding.Projection != "agent" || resource.Kind != "agent" {
				return fmt.Errorf("surface capability %q requires a Claude agent binding", capability.Type)
			}
			if capability.ClaudeAgentDocument == nil {
				return fmt.Errorf("surface capability %q requires claude_agent_document data", capability.Type)
			}
			if capability.ClaudeCompositeSkill != nil || capability.ExternalExecutableAcquisition != nil || capability.ProjectInstruction != nil || capability.SkillTemplate != nil {
				return fmt.Errorf("surface capability %q does not accept other capability data", capability.Type)
			}
			if capability.ClaudeAgentDocument.Skills == nil {
				return fmt.Errorf("surface capability %q skills is a required non-null array", capability.Type)
			}
		case SurfaceCapabilitySkillTemplate:
			if resource.RequestsSurfaceCapability(binding.Surface, SurfaceCapabilityClaudeCompositeSkill) {
				return fmt.Errorf("skill-template cannot be combined with claude-composite-skill")
			}
			if resource.Kind != "skill" || binding.Projection != "skill" {
				return fmt.Errorf("surface capability %q requires a skill binding projected as skill", capability.Type)
			}
			if binding.Invocation != nativeSkillInvocation(binding.Surface, binding.Name) {
				return fmt.Errorf("surface capability %q requires the canonical native skill invocation", capability.Type)
			}
			if capability.SkillTemplate == nil {
				return fmt.Errorf("surface capability %q requires skill_template data", capability.Type)
			}
			if capability.ClaudeAgentDocument != nil || capability.ClaudeCompositeSkill != nil || capability.ExternalExecutableAcquisition != nil || capability.ProjectInstruction != nil {
				return fmt.Errorf("surface capability %q does not accept other capability data", capability.Type)
			}
			if capability.SkillTemplate.Naming != SkillTemplateNamingNative && capability.SkillTemplate.Naming != SkillTemplateNamingPack {
				return fmt.Errorf("surface capability %q naming must be native or pack", capability.Type)
			}
		default:
			return fmt.Errorf("surface capability %q is unsupported; remove the obsolete capability declaration and validate the complete catalog with this Packy version", capability.Type)
		}
	}
	if binding.Surface != SurfaceClaude {
		return validateBinding(kind, binding)
	}
	want := map[string]string{"skill": "skill", "instruction": "instruction", "agent": "agent"}[kind]
	if binding.Projection != want {
		return fmt.Errorf("%s binding on claude must project as %s", kind, want)
	}
	if kind == "agent" && (len(resource.Tools) > 0 || len(resource.Permissions) > 0) && !resource.RequestsSurfaceCapability(SurfaceClaude, SurfaceCapabilityClaudeAgentDocument) {
		return fmt.Errorf("Claude agent with tools or permissions requires %q", SurfaceCapabilityClaudeAgentDocument)
	}
	return nil
}

func validateAgentAuthority(authority AgentAuthority, tools, permissions []string, optionalModes []OptionalMode) error {
	if authority.PermissionMode != "default" {
		return fmt.Errorf("agent_authority permission_mode must be default")
	}
	if authority.Authorities == nil {
		return fmt.Errorf("agent_authority authorities is a required non-null array")
	}

	expected := map[string]string{}
	for _, tool := range tools {
		expected["tool:"+tool] = tool
	}
	for _, permission := range permissions {
		expected["permission:"+permission] = permission
	}
	for _, mode := range optionalModes {
		for _, portable := range mode.Authorities {
			declaration := "optional-mode:" + mode.ID + ":" + portable
			expected[declaration] = portable
		}
	}
	declaredFallbacks := map[string]string{}
	for _, mode := range optionalModes {
		for _, portable := range mode.Authorities {
			if fallback, exists := declaredFallbacks[portable]; exists && fallback != mode.Fallback {
				return fmt.Errorf("agent_authority portable authority %q has conflicting declared fallbacks", portable)
			}
			declaredFallbacks[portable] = mode.Fallback
		}
	}

	approvedClaudeTools := map[string]bool{
		"Bash": true, "Edit": true, "Glob": true, "Grep": true, "Read": true,
		"WebFetch": true, "WebSearch": true, "Write": true,
	}
	compatibleClaudeTools := map[string]map[string]bool{
		"filesystem": {"Edit": true, "Glob": true, "Grep": true, "Read": true, "Write": true},
		"network":    {"WebFetch": true, "WebSearch": true},
		"process":    {"Bash": true}, "package-manager": {"Bash": true},
		"commit": {"Bash": true}, "deploy": {"Bash": true},
		"browser": {}, "subagent": {},
	}
	seenDeclarations := map[string]bool{}
	for i, record := range authority.Authorities {
		if !portableAuthorities[record.Portable] {
			return fmt.Errorf("agent_authority portable authority %q is unsupported", record.Portable)
		}
		if i > 0 && authority.Authorities[i-1].Portable >= record.Portable {
			return fmt.Errorf("agent_authority authorities must be sorted by portable without duplicates")
		}
		if record.Declarations == nil || record.ClaudeTools == nil {
			return fmt.Errorf("agent_authority declarations and claude_tools are required non-null arrays")
		}
		if len(record.Declarations) == 0 {
			return fmt.Errorf("agent_authority record %q has no declarations", record.Portable)
		}
		if !sort.StringsAreSorted(record.Declarations) || hasDuplicateStrings(record.Declarations) {
			return fmt.Errorf("agent_authority declarations must be sorted without duplicates")
		}
		for _, declaration := range record.Declarations {
			portable, exists := expected[declaration]
			if !exists {
				return fmt.Errorf("agent_authority declaration %q is dangling or unknown", declaration)
			}
			if portable != record.Portable {
				return fmt.Errorf("agent_authority declaration %q belongs to portable authority %q", declaration, portable)
			}
			if seenDeclarations[declaration] {
				return fmt.Errorf("agent_authority declaration %q is duplicated", declaration)
			}
			seenDeclarations[declaration] = true
		}
		if !sort.StringsAreSorted(record.ClaudeTools) || hasDuplicateStrings(record.ClaudeTools) {
			return fmt.Errorf("agent_authority claude_tools must be sorted without duplicates")
		}
		switch record.Outcome {
		case "native", "fallback", "guarded":
		default:
			return fmt.Errorf("agent_authority outcome %q is unsupported", record.Outcome)
		}
		allowedOutcomes := map[string]map[string]bool{
			"browser":         {"fallback": true},
			"subagent":        {"fallback": true},
			"commit":          {"guarded": true},
			"deploy":          {"guarded": true},
			"process":         {"native": true},
			"package-manager": {"native": true},
			"filesystem":      {"native": true},
			"network":         {"native": true, "fallback": true},
		}
		if !allowedOutcomes[record.Portable][record.Outcome] {
			return fmt.Errorf("agent_authority portable authority %q does not allow %s outcome", record.Portable, record.Outcome)
		}
		if fallback, exists := declaredFallbacks[record.Portable]; exists && record.Fallback != fallback {
			return fmt.Errorf("agent_authority portable authority %q fallback must exactly match declared fallback %q", record.Portable, fallback)
		}
		for _, tool := range record.ClaudeTools {
			if !approvedClaudeTools[tool] {
				return fmt.Errorf("agent_authority Claude tool %q is unsupported", tool)
			}
			if !compatibleClaudeTools[record.Portable][tool] {
				return fmt.Errorf("agent_authority Claude tool %q is incompatible with portable authority %q", tool, record.Portable)
			}
		}
		exactTools := map[string][]string{
			"network": {"WebFetch", "WebSearch"}, "process": {"Bash"},
			"package-manager": {"Bash"}, "commit": {"Bash"}, "deploy": {"Bash"},
			"browser": {}, "subagent": {},
		}
		if want, exact := exactTools[record.Portable]; exact {
			if record.Outcome == "fallback" && record.Portable == "network" {
				want = []string{}
			}
			matches := len(record.ClaudeTools) == len(want)
			for i := 0; matches && i < len(record.ClaudeTools); i++ {
				matches = matches && record.ClaudeTools[i] == want[i]
			}
			if !matches {
				return fmt.Errorf("agent_authority portable authority %q requires exact claude_tools %v", record.Portable, want)
			}
		}
		switch record.Outcome {
		case "native":
			if len(record.ClaudeTools) == 0 || strings.TrimSpace(record.Fallback) == "" {
				return fmt.Errorf("agent_authority native outcome requires claude_tools and a nonempty fallback value")
			}
		case "fallback":
			if len(record.ClaudeTools) != 0 || strings.TrimSpace(record.Fallback) == "" || record.Fallback == "none" {
				return fmt.Errorf("agent_authority fallback outcome requires no claude_tools and a non-none fallback")
			}
		case "guarded":
			if len(record.ClaudeTools) == 0 || record.Fallback != "none" {
				return fmt.Errorf("agent_authority guarded outcome requires claude_tools and fallback none")
			}
		}
	}
	for declaration := range expected {
		if !seenDeclarations[declaration] {
			return fmt.Errorf("agent_authority declaration %q is missing", declaration)
		}
	}
	return nil
}

var portableAuthorities = map[string]bool{
	"filesystem": true, "process": true, "network": true, "browser": true,
	"subagent": true, "package-manager": true, "commit": true, "deploy": true,
}

func validateClientProjection(kind string, binding Binding) error {
	if kind != "agent" {
		if binding.ClientProjection != nil {
			return fmt.Errorf("client_projection is supported only for native agent bindings")
		}
		return nil
	}
	projection := binding.ClientProjection
	if binding.Surface == SurfaceAgents {
		if projection == nil || projection.Client != "codex" || len(projection.Scopes) != 1 || projection.Scopes[0] != "global" {
			return fmt.Errorf("Agents agent binding requires an explicit reviewed client_projection for codex at global scope; other client/scope combinations are unsupported")
		}
	} else if binding.Surface == SurfaceClaude {
		if projection == nil || projection.Client != "claude" || len(projection.Scopes) == 0 || !sortedPortableSet(projection.Scopes, func(scope string) bool { return scope == "global" || scope == "project" }) {
			return fmt.Errorf("Claude agent binding requires an explicit reviewed client_projection for claude with supported global/project scopes")
		}
	}
	return nil
}

func validateBinding(kind string, binding Binding) error {
	if binding.Surface != SurfaceAgents {
		return fmt.Errorf("binding surface %q is unsupported", binding.Surface)
	}
	if kind != "skill" && kind != "instruction" && kind != "agent" {
		return fmt.Errorf("Agents %s projection is unsupported; use reviewed skills, project instructions, or explicitly targeted custom agents", kind)
	}
	if !idPattern.MatchString(binding.Name) || strings.TrimSpace(binding.Invocation) == "" {
		return fmt.Errorf("binding name and invocation are required")
	}
	if binding.Mode != "native" || binding.Degradation != "" {
		return fmt.Errorf("Agents bindings must be native; command degradation is unsupported")
	}
	if binding.Sharing != "exclusive" && binding.Sharing != "shared" {
		return fmt.Errorf("sharing must be exclusive or shared")
	}
	if binding.Projection != kind {
		return fmt.Errorf("%s binding on %s must project as %s", kind, binding.Surface, kind)
	}
	return validateClientProjection(kind, binding)
}

func validateDependencies(resources []Resource, identities map[string]bool) error {
	dependencies := make(map[string][]string, len(resources))
	for _, resource := range resources {
		identity := resource.Kind + ":" + resource.ID
		for _, dependency := range resource.Requires {
			if !identities[dependency] {
				return fmt.Errorf("resource %q dependency %q does not exist", identity, dependency)
			}
			kind := strings.SplitN(dependency, ":", 2)[0]
			if kind == "notice" {
				return fmt.Errorf("resource %q dependency may not target notice", identity)
			}
		}
		dependencies[identity] = resource.Requires
	}
	visiting, visited := map[string]bool{}, map[string]bool{}
	var visit func(string) error
	visit = func(identity string) error {
		if visiting[identity] {
			return fmt.Errorf("dependency cycle includes %q", identity)
		}
		if visited[identity] {
			return nil
		}
		visiting[identity] = true
		for _, dependency := range dependencies[identity] {
			if err := visit(dependency); err != nil {
				return err
			}
		}
		delete(visiting, identity)
		visited[identity] = true
		return nil
	}
	for identity := range dependencies {
		if err := visit(identity); err != nil {
			return err
		}
	}
	return nil
}

func validateResourceConflicts(resources []Resource, identities map[string]bool) error {
	byIdentity := make(map[string]Resource, len(resources))
	for _, resource := range resources {
		byIdentity[resource.Kind+":"+resource.ID] = resource
	}
	for _, resource := range resources {
		if resource.Kind == "notice" {
			continue
		}
		identity := resource.Kind + ":" + resource.ID
		for _, conflict := range resource.Conflicts {
			if conflict == identity {
				return fmt.Errorf("resource %q must not conflict with itself", identity)
			}
			if !identities[conflict] {
				return fmt.Errorf("resource %q conflict %q does not exist", identity, conflict)
			}
			target := byIdentity[conflict]
			if target.Kind == "notice" {
				return fmt.Errorf("resource %q conflict %q may not target notice", identity, conflict)
			}
			if !containsString(target.Conflicts, identity) {
				return fmt.Errorf("resource conflict between %q and %q must be symmetric", identity, conflict)
			}
		}

		closure := map[string]bool{identity: true}
		var visitDependencies func(string)
		visitDependencies = func(candidate string) {
			for _, dependency := range byIdentity[candidate].Requires {
				if closure[dependency] {
					continue
				}
				closure[dependency] = true
				visitDependencies(dependency)
			}
		}
		visitDependencies(identity)
		for _, conflict := range resource.Conflicts {
			if conflict != identity && closure[conflict] {
				return fmt.Errorf("resource %q must not conflict with mandatory dependency %q", identity, conflict)
			}
		}
		closureIdentities := make([]string, 0, len(closure))
		for candidate := range closure {
			closureIdentities = append(closureIdentities, candidate)
		}
		sort.Strings(closureIdentities)
		for _, candidate := range closureIdentities {
			if candidate == identity {
				continue
			}
			for _, conflict := range byIdentity[candidate].Conflicts {
				if conflict != identity && candidate < conflict && closure[conflict] {
					return fmt.Errorf("resource %q mandatory dependency closure contains conflicting resources %q and %q", identity, candidate, conflict)
				}
			}
		}
	}
	return nil
}

func validateOptionalModes(modes []OptionalMode) error {
	if modes == nil {
		return fmt.Errorf("optional_modes is a required array")
	}
	if !sortedByID(modes, func(value OptionalMode) string { return value.ID }) {
		return fmt.Errorf("optional_modes entries must be sorted by id without duplicates")
	}
	for _, mode := range modes {
		if !idPattern.MatchString(mode.ID) || mode.Authorities == nil || len(mode.Authorities) == 0 || !sortedPortableSet(mode.Authorities, func(value string) bool { return portableAuthorities[value] }) {
			return fmt.Errorf("optional mode %q authorities must be sorted supported values", mode.ID)
		}
		if strings.TrimSpace(mode.Fallback) == "" {
			return fmt.Errorf("optional mode %q fallback is required", mode.ID)
		}
	}
	return nil
}

func validResourceIdentity(value string) bool {
	parts := strings.Split(value, ":")
	return len(parts) == 2 && idPattern.MatchString(parts[0]) && idPattern.MatchString(parts[1])
}

func sortedPortableSet(values []string, valid func(string) bool) bool {
	if !sort.StringsAreSorted(values) || hasDuplicateStrings(values) {
		return false
	}
	for _, value := range values {
		if !valid(value) {
			return false
		}
	}
	return true
}

func hasDuplicateStrings(values []string) bool {
	for i := 1; i < len(values); i++ {
		if values[i-1] == values[i] {
			return true
		}
	}
	return false
}

func sortedByID[T any](values []T, id func(T) string) bool {
	for i := range values {
		if !idPattern.MatchString(id(values[i])) || i > 0 && id(values[i-1]) >= id(values[i]) {
			return false
		}
	}
	return true
}

func validatePackResourceSources(pack Pack, fallbackRoot string) error {
	var bodies []Resource
	for _, resource := range pack.Resources {
		bodies = append(bodies, DeclaredResourceBodies(resource)...)
		bodies = append(bodies, PluginExportBodies(resource)...)
	}
	for _, resource := range bodies {
		root := resource.CatalogRootOr(fallbackRoot)
		if resource.Kind == "skill" || resource.Kind == "instruction" || resource.Kind == "agent" || resource.Kind == "asset" || resource.Kind == "notice" {
			if err := validateSource(root, resource); err != nil {
				return fmt.Errorf("resource %q source: %w", resource.Kind+":"+resource.ID, err)
			}
		}
		for _, binding := range resource.Bindings {
			for _, source := range binding.ReferencedSourcePaths() {
				if err := validateSource(root, Resource{Kind: "instruction", Source: source}); err != nil {
					return fmt.Errorf("resource %q surface capability source: %w", resource.Kind+":"+resource.ID, err)
				}
			}
		}
	}
	return validateSkillTemplateSources(pack, fallbackRoot)
}

func validateSourcePath(source string) error {
	if source == "" || filepath.IsAbs(source) {
		return fmt.Errorf("%q must be a relative path", source)
	}
	clean := filepath.Clean(source)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%q escapes the catalog root", source)
	}
	return nil
}

func validSemver(version string) bool {
	if !semverPattern.MatchString(version) {
		return false
	}
	withoutBuild := strings.SplitN(version, "+", 2)[0]
	parts := strings.SplitN(withoutBuild, "-", 2)
	if len(parts) == 1 {
		return true
	}
	for _, identifier := range strings.Split(parts[1], ".") {
		if len(identifier) > 1 && identifier[0] == '0' {
			numeric := true
			for _, char := range identifier {
				if char < '0' || char > '9' {
					numeric = false
					break
				}
			}
			if numeric {
				return false
			}
		}
	}
	return true
}

func validateSource(root string, resource Resource) error {
	source := resource.Source
	if err := validateSourcePath(source); err != nil {
		return err
	}
	clean := filepath.Clean(source)
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("resolve catalog root: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(root, clean))
	if err != nil {
		return fmt.Errorf("resolve %q: %w", source, err)
	}
	rel, err := filepath.Rel(resolvedRoot, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("%q resolves outside the catalog root", source)
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return fmt.Errorf("inspect %q: %w", source, err)
	}
	if resource.Kind == "skill" {
		if !info.IsDir() {
			return fmt.Errorf("%q must be a skill directory", source)
		}
		if _, err := os.Stat(filepath.Join(resolved, "SKILL.md")); err != nil {
			return fmt.Errorf("%q missing SKILL.md: %w", source, err)
		}
	} else if !info.Mode().IsRegular() {
		return fmt.Errorf("%q must be a regular source file", source)
	}
	return nil
}
