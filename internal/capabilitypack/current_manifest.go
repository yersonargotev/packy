package capabilitypack

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
)

type currentManifest struct {
	Origins              []PackOrigin
	ID                   string                `json:"id"`
	Version              string                `json:"version"`
	Description          string                `json:"description"`
	Selectable           *bool                 `json:"selectable"`
	Surfaces             []Surface             `json:"surfaces"`
	ReadinessObligations []ReadinessObligation `json:"readiness_obligations"`
	ExternalRequirements []string              `json:"external_requirements"`
	Resources            []json.RawMessage     `json:"resources"`
}

type managedCurrentManifest struct {
	SchemaVersion        *int                  `json:"schema_version"`
	ID                   string                `json:"id"`
	Version              string                `json:"version"`
	Description          string                `json:"description"`
	Selectable           *bool                 `json:"selectable"`
	Surfaces             []Surface             `json:"surfaces"`
	ReadinessObligations []ReadinessObligation `json:"readiness_obligations"`
	ExternalRequirements []string              `json:"external_requirements"`
	Origins              []PackOrigin          `json:"origins"`
	Resources            []json.RawMessage     `json:"resources"`
}

type currentResourceWire struct {
	PluginExports     PluginExports      `json:"plugin_exports,omitempty"`
	OnDemand          json.RawMessage    `json:"on_demand,omitempty"`
	Variants          ResourceVariants   `json:"variants,omitempty"`
	Origin            *ResourceOrigin    `json:"origin,omitempty"`
	Kind              string             `json:"kind"`
	ID                string             `json:"id"`
	Source            string             `json:"source,omitempty"`
	Description       string             `json:"description,omitempty"`
	Mode              string             `json:"mode,omitempty"`
	Tools             []string           `json:"tools,omitempty"`
	Permissions       []string           `json:"permissions,omitempty"`
	License           string             `json:"license,omitempty"`
	Attribution       string             `json:"attribution,omitempty"`
	Requires          []string           `json:"requires"`
	Conflicts         []string           `json:"conflicts"`
	Notices           []string           `json:"notices,omitempty"`
	Bindings          []Binding          `json:"bindings"`
	SurfaceExclusions []SurfaceExclusion `json:"surface_exclusions"`
}

type managedCurrentResourceWire struct {
	currentResourceWire
}

// LoadCurrentManifest loads one materialized Pack schema v3 contract from a
// Catalog Snapshot. It rejects manifests outside the current catalog model.
func LoadCurrentManifest(path, packRoot string, validateSources bool) (Pack, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Pack{}, fmt.Errorf("read Pack manifest %s: %w", path, err)
	}
	var managed managedCurrentManifest
	if err := strictDecode(data, &managed); err != nil || managed.SchemaVersion == nil {
		// Only a manifest that fails to decode needs the separate parse that
		// reports invalid JSON and a missing schema_version first.
		var shape struct {
			SchemaVersion json.RawMessage `json:"schema_version"`
		}
		if err := json.Unmarshal(data, &shape); err != nil {
			return Pack{}, fmt.Errorf("decode Pack manifest %s: %w", path, err)
		}
		if shape.SchemaVersion == nil {
			return Pack{}, fmt.Errorf("invalid Pack manifest %s: Managed Pack schema_version is required", path)
		}
		if err != nil {
			return Pack{}, fmt.Errorf("decode Pack manifest %s: %w", path, err)
		}
	}
	if managed.SchemaVersion == nil || *managed.SchemaVersion != 3 {
		return Pack{}, fmt.Errorf("invalid Pack manifest %s: Managed Pack schema_version must be 3", path)
	}
	if managed.Origins == nil {
		return Pack{}, fmt.Errorf("invalid Pack manifest %s: field origins is required", path)
	}
	return loadCurrentManifestRuntime(currentManifest{
		Origins:              managed.Origins,
		ID:                   managed.ID,
		Version:              managed.Version,
		Description:          managed.Description,
		Selectable:           managed.Selectable,
		Surfaces:             managed.Surfaces,
		ReadinessObligations: managed.ReadinessObligations,
		ExternalRequirements: managed.ExternalRequirements,
		Resources:            managed.Resources,
	}, path, packRoot, validateSources)
}

func loadCurrentManifestRuntime(raw currentManifest, path, packRoot string, validateSources bool) (Pack, error) {
	if raw.Selectable == nil {
		return Pack{}, fmt.Errorf("invalid Pack manifest %s: field selectable is required", path)
	}
	if raw.Resources == nil {
		return Pack{}, fmt.Errorf("invalid Pack manifest %s: field resources is a required non-null array", path)
	}
	pack := Pack{
		Origins:              raw.Origins,
		ID:                   raw.ID,
		Version:              raw.Version,
		Description:          raw.Description,
		Selectable:           *raw.Selectable,
		Surfaces:             raw.Surfaces,
		ReadinessObligations: raw.ReadinessObligations,
		Requires:             Requirements{Tools: raw.ExternalRequirements},
		Contract:             Contract{OptionalModes: []OptionalMode{}},
		Resources:            make([]Resource, 0, len(raw.Resources)),
	}
	// Resources decode independently, and the largest manifests list hundreds,
	// so they decode concurrently; the first failing resource is reported.
	wires := make([]currentResourceWire, len(raw.Resources))
	onDemands := make([]*OnDemandSkill, len(raw.Resources))
	errs := make([]error, len(raw.Resources))
	workers := min(runtime.GOMAXPROCS(0), len(raw.Resources))
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Go(func() {
			for i := worker; i < len(raw.Resources); i += workers {
				wire, err := decodeCurrentResource(raw.Resources[i])
				if err == nil {
					onDemands[i], err = DecodeOnDemandSkill(wire.OnDemand)
				}
				wires[i], errs[i] = wire, err
			}
		})
	}
	wg.Wait()
	for i, wire := range wires {
		if errs[i] != nil {
			return Pack{}, fmt.Errorf("Pack %q resource %d: %w", raw.ID, i, errs[i])
		}
		pack.Resources = append(pack.Resources, Resource{
			PluginExports: wire.PluginExports,
			OnDemand:      onDemands[i],
			Kind:          wire.Kind, ID: wire.ID, Source: wire.Source,
			Variants: wire.Variants, Origin: wire.Origin,
			Description: wire.Description, Mode: wire.Mode,
			Tools: wire.Tools, Permissions: wire.Permissions,
			License: wire.License, Attribution: wire.Attribution,
			Requires: wire.Requires, Conflicts: wire.Conflicts, Notices: wire.Notices,
			Bindings: wire.Bindings, SurfaceExclusions: wire.SurfaceExclusions,
			RequiresTools: []string{},
			catalogRoot:   packRoot,
		})
	}
	if err := validateCurrentPack(pack); err != nil {
		return Pack{}, fmt.Errorf("invalid Pack manifest %s: %w", path, err)
	}
	if validateSources {
		if err := validatePackResourceSources(pack, packRoot); err != nil {
			return Pack{}, fmt.Errorf("invalid Pack manifest %s: %w", path, err)
		}
	}
	return pack, nil
}

func decodeCurrentResource(encoded json.RawMessage) (currentResourceWire, error) {
	var wire managedCurrentResourceWire
	if err := strictDecode(encoded, &wire); err != nil {
		return currentResourceWire{}, err
	}
	return wire.currentResourceWire, nil
}

// ValidateProjectPack validates the runtime-facing portion of a Managed Pack
// manifest against the same capability vocabulary used by Packy's catalog.
// Managed Pack provenance and closure remain owned by internal/catalog/layout.
func ValidateProjectPack(pack Pack, projectRoot string) error {
	pack.Contract = Contract{OptionalModes: []OptionalMode{}}
	if err := validateCurrentPack(pack); err != nil {
		return err
	}
	if err := validatePackResourceSources(pack, projectRoot); err != nil {
		return err
	}
	return ValidateClaudeSkillAssetClosures(pack, projectRoot)
}

func validateCurrentPack(pack Pack) error {
	if !idPattern.MatchString(pack.ID) {
		return fmt.Errorf("Pack %q field id must be lowercase kebab-case", pack.ID)
	}
	if !validSemver(pack.Version) {
		return fmt.Errorf("Pack %q field version %q must be SemVer", pack.ID, pack.Version)
	}
	if strings.TrimSpace(pack.Description) == "" {
		return fmt.Errorf("Pack %q field description is required", pack.ID)
	}
	if err := validateV3Surfaces(pack.Surfaces); err != nil {
		return fmt.Errorf("Pack %q field surfaces: %w", pack.ID, err)
	}
	if !validReadinessObligations(pack.ReadinessObligations) {
		return fmt.Errorf("Pack %q field readiness_obligations must be a sorted set of supported readiness obligations", pack.ID)
	}
	if pack.Requires.Tools == nil || !sortedPortableSet(pack.Requires.Tools, idPattern.MatchString) {
		return fmt.Errorf("Pack %q field external_requirements must be a sorted set of lowercase kebab-case tool identities", pack.ID)
	}
	if pack.Resources == nil {
		return fmt.Errorf("Pack %q field resources is a required non-null array", pack.ID)
	}
	identities := make(map[string]bool, len(pack.Resources))
	ordered := make([]string, 0, len(pack.Resources))
	for _, resource := range pack.Resources {
		identity := resource.Kind + ":" + resource.ID
		if !idPattern.MatchString(resource.ID) {
			return fmt.Errorf("Pack %q resource %q field id must be lowercase kebab-case", pack.ID, identity)
		}
		if identities[identity] {
			return fmt.Errorf("Pack %q has duplicate resource %q", pack.ID, identity)
		}
		identities[identity] = true
		ordered = append(ordered, identity)
		if strings.TrimSpace(resource.Description) == "" {
			return fmt.Errorf("Pack %q resource %q field description is required", pack.ID, identity)
		}
		if resource.Conflicts == nil {
			return fmt.Errorf("Pack %q resource %q field conflicts is a required non-null array", pack.ID, identity)
		}
		if err := validateResourceV3(resource, pack.Surfaces, nil); err != nil {
			return fmt.Errorf("Pack %q resource %q: %w", pack.ID, identity, err)
		}
	}
	if !sort.StringsAreSorted(ordered) {
		return fmt.Errorf("Pack %q field resources must be sorted by kind and id", pack.ID)
	}
	if err := validateDependencies(pack.Resources, identities); err != nil {
		return fmt.Errorf("Pack %q: %w", pack.ID, err)
	}
	if err := validateClaudeCompositionCapabilities(pack, identities); err != nil {
		return fmt.Errorf("Pack %q: %w", pack.ID, err)
	}
	if err := validateResourceConflicts(pack.Resources, identities); err != nil {
		return fmt.Errorf("Pack %q: %w", pack.ID, err)
	}
	if err := validateOptionalModes(pack.Contract.OptionalModes); err != nil {
		return fmt.Errorf("Pack %q: %w", pack.ID, err)
	}
	if err := validateSkillTemplateNames(pack); err != nil {
		return fmt.Errorf("Pack %q: %w", pack.ID, err)
	}
	acquisitions := map[string]string{}
	for _, resource := range pack.Resources {
		for _, binding := range resource.Bindings {
			capability, ok := resource.SurfaceCapability(binding.Surface, SurfaceCapabilityExternalExecutableAcquisition)
			if !ok {
				continue
			}
			tool := capability.ExternalExecutableAcquisition.Tool
			if !containsString(pack.Requires.Tools, tool) {
				return fmt.Errorf("Pack %q surface capability %q requires external requirement %q", pack.ID, capability.Type, tool)
			}
			key := string(binding.Surface) + ":" + tool
			identity := resource.Kind + ":" + resource.ID
			if prior, exists := acquisitions[key]; exists {
				return fmt.Errorf("Pack %q resources %q and %q declare duplicate external executable acquisition for %s", pack.ID, prior, identity, key)
			}
			acquisitions[key] = identity
		}
	}
	return validateVariants(pack)
}

func validateSkillTemplateNames(pack Pack) error {
	for _, resource := range pack.Resources {
		for _, binding := range resource.Bindings {
			capability, ok := resource.SurfaceCapability(binding.Surface, SurfaceCapabilitySkillTemplate)
			if !ok || capability.SkillTemplate == nil || capability.SkillTemplate.Naming != SkillTemplateNamingPack {
				continue
			}
			generated := pack.ID + "-" + binding.Name
			if len(generated) > 64 {
				return fmt.Errorf("resource %q surface %q skill-template generated name %q exceeds 64 characters", resource.Kind+":"+resource.ID, binding.Surface, generated)
			}
		}
	}
	return nil
}

func validateClaudeCompositionCapabilities(pack Pack, identities map[string]bool) error {
	byIdentity := make(map[string]Resource, len(pack.Resources))
	for _, resource := range pack.Resources {
		byIdentity[resource.Kind+":"+resource.ID] = resource
	}
	for _, resource := range pack.Resources {
		owner := resource.Kind + ":" + resource.ID
		for _, binding := range resource.Bindings {
			for _, capability := range binding.Capabilities {
				var roles []struct {
					name     string
					values   []ResourceIdentity
					kind     string
					required bool
				}
				switch capability.Type {
				case SurfaceCapabilityClaudeCompositeSkill:
					roles = append(roles,
						struct {
							name     string
							values   []ResourceIdentity
							kind     string
							required bool
						}{"dependencies", capability.ClaudeCompositeSkill.Dependencies, "", true},
						struct {
							name     string
							values   []ResourceIdentity
							kind     string
							required bool
						}{"references", capability.ClaudeCompositeSkill.References, "asset", false},
					)
				case SurfaceCapabilityClaudeAgentDocument:
					if err := validateAgentAuthority(capability.ClaudeAgentDocument.Authority, resource.Tools, resource.Permissions, []OptionalMode{}); err != nil {
						return fmt.Errorf("resource %q Claude agent document authority: %w", owner, err)
					}
					roles = append(roles, struct {
						name     string
						values   []ResourceIdentity
						kind     string
						required bool
					}{"skills", capability.ClaudeAgentDocument.Skills, "skill", true})
				}
				for _, role := range roles {
					for i, value := range role.values {
						identity := value.Kind + ":" + value.ID
						if !identities[identity] || role.kind != "" && value.Kind != role.kind {
							return fmt.Errorf("resource %q Claude capability %s contains invalid %q", owner, role.name, identity)
						}
						if i > 0 {
							prior := role.values[i-1]
							if prior.Kind > value.Kind || prior.Kind == value.Kind && prior.ID >= value.ID {
								return fmt.Errorf("resource %q Claude capability %s must be sorted without duplicates", owner, role.name)
							}
						}
						if role.required && !containsString(resource.Requires, identity) {
							return fmt.Errorf("resource %q Claude capability %s must be a direct dependency %q", owner, role.name, identity)
						}
						dependency := byIdentity[identity]
						if value.Kind == "skill" || value.Kind == "agent" {
							matches := 0
							for _, candidate := range dependency.Bindings {
								if candidate.Surface == SurfaceClaude && candidate.Name != "" && candidate.Projection == value.Kind {
									matches++
								}
							}
							if matches != 1 {
								return fmt.Errorf("resource %q Claude capability %s dependency %q has no unique Claude binding", owner, role.name, identity)
							}
						}
					}
				}
			}
		}
	}
	return nil
}

func validReadinessObligations(obligations []ReadinessObligation) bool {
	if obligations == nil {
		return false
	}
	values := make([]string, len(obligations))
	for i, obligation := range obligations {
		switch obligation {
		case ReadinessRuntimeUsability, ReadinessSurfaceAuthorization:
			values[i] = string(obligation)
		default:
			return false
		}
	}
	return sort.StringsAreSorted(values) && !hasDuplicateReadinessObligations(values)
}

func hasDuplicateReadinessObligations(values []string) bool {
	for i := 1; i < len(values); i++ {
		if values[i] == values[i-1] {
			return true
		}
	}
	return false
}

func currentManifestPath(catalogRoot, pack string) (string, string, error) {
	packDir := pack
	if !filepath.IsAbs(pack) && filepath.Clean(pack) == pack && !strings.ContainsRune(pack, filepath.Separator) {
		packDir = filepath.Join(catalogRoot, "packs", pack)
	}
	abs, err := filepath.Abs(packDir)
	if err != nil {
		return "", "", fmt.Errorf("resolve Pack directory %q: %w", pack, err)
	}
	return filepath.Join(abs, "pack.json"), abs, nil
}
