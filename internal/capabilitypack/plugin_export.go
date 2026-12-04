package capabilitypack

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/yersonargotev/packy/internal/skilltemplate"
	"go.yaml.in/yaml/v3"
)

// ExportedResource describes the selected native closure, not runtime readiness.
// Roles have no package path: their definitions are never registered or copied.
type ExportedResource struct {
	Resource    ResourceIdentity `json:"resource"`
	Source      string           `json:"source"`
	Path        string           `json:"path,omitempty"`
	Origin      *ResourceOrigin  `json:"origin,omitempty"`
	License     string           `json:"license,omitempty"`
	Attribution string           `json:"attribution,omitempty"`
	Roles       []PluginRole     `json:"roles,omitempty"`
}

type PluginExclusionReason string

const (
	ExclusionNoSurfaceBinding     PluginExclusionReason = "no_surface_binding"
	ExclusionNotReviewedForFormat PluginExclusionReason = "not_reviewed_for_format"
	ExclusionBlockedDependency    PluginExclusionReason = "blocked_dependency"
)

type ExcludedSkill struct {
	Skill     string                `json:"skill"`
	Reason    PluginExclusionReason `json:"reason"`
	BlockedBy string                `json:"blocked_by,omitempty"`
}

func (e ExcludedSkill) Describe(surface Surface, format string) string {
	switch e.Reason {
	case ExclusionNoSurfaceBinding:
		return e.Skill + ": no " + string(surface) + " binding"
	case ExclusionNotReviewedForFormat:
		return e.Skill + ": not reviewed for " + format
	default:
		return e.Skill + ": depends on " + e.BlockedBy + ", which cannot be exported"
	}
}

type PluginExportResult struct {
	SnapshotID      string             `json:"snapshot_id"`
	PackID          string             `json:"pack_id"`
	PackVersion     string             `json:"pack_version"`
	Surface         Surface            `json:"surface"`
	Format          string             `json:"format"`
	SelectedSkills  []string           `json:"selected_skills"`
	ExcludedSkills  []ExcludedSkill    `json:"excluded_skills"`
	Resources       []ExportedResource `json:"resources"`
	PluginName      string             `json:"plugin_name"`
	OutputDirectory string             `json:"output_directory"`
	ContentSHA256   string             `json:"content_sha256"`
	Prerequisites   []string           `json:"prerequisites"`
}

type pluginFile struct {
	data []byte
	mode fs.FileMode
}
type pluginPlan struct {
	result PluginExportResult
	files  map[string]pluginFile
}

var retainedPluginSnapshot = regexp.MustCompile(`^[0-9a-f]{40}$`)

// ExportPlugin consumes an already validated immutable snapshot supplied by the
// retained catalog boundary. All planning and validation precede publication.
func ExportPlugin(ctx context.Context, snapshotRoot string, ref CatalogRef, packID string, surface Surface, skills []string, output string) (PluginExportResult, error) {
	if !IdPattern.MatchString(packID) || ref.Repository == "" || !retainedPluginSnapshot.MatchString(ref.Commit) {
		return PluginExportResult{}, fmt.Errorf("export requires a Pack ID and retained immutable Catalog Snapshot identity")
	}
	if surface != SurfaceAgents && surface != SurfaceClaude {
		return PluginExportResult{}, fmt.Errorf("plugin export supports agents and claude; received %q", surface)
	}
	pack, err := ValidatePackContent(snapshotRoot, packID)
	if err != nil {
		return PluginExportResult{}, err
	}
	if !pack.Selectable || !slices.Contains(pack.Surfaces, surface) {
		return PluginExportResult{}, fmt.Errorf("Pack %s is not selectable on %s", packID, surface)
	}
	plan, err := planPluginExport(ctx, pack, ref, surface, skills)
	if err != nil {
		return PluginExportResult{}, err
	}
	destination, err := publishPlugin(ctx, snapshotRoot, output, plan.files)
	if err != nil {
		return PluginExportResult{}, err
	}
	plan.result.OutputDirectory = destination
	return plan.result, nil
}

// ValidatePluginExports plans the default whole-Pack export on each plugin
// surface where the Pack is selectable, exactly as export would, so a catalog
// cannot publish a reviewed contract that export rejects. A surface with no
// exportable skill has nothing to package and is not an error.
func ValidatePluginExports(ctx context.Context, pack Pack) error {
	for _, surface := range []Surface{SurfaceAgents, SurfaceClaude} {
		if !pack.Selectable || !slices.Contains(pack.Surfaces, surface) {
			continue
		}
		format := pluginFormat(surface)
		resolved := WithSurfaceCapabilityDependencies(ResolvePackForSurface(pack, surface), surface)
		roots, excluded, err := pluginExportRoots(resolved, surface, format, nil)
		if err == nil && len(roots) > 0 {
			_, err = planPluginRoots(ctx, resolved, CatalogRef{}, surface, format, roots, excluded)
		}
		if err != nil {
			return fmt.Errorf("export on %s: %w", surface, err)
		}
	}
	return nil
}

func pluginFormat(surface Surface) string {
	if surface == SurfaceClaude {
		return ClaudePluginFormat
	}
	return AgentPluginsFormat
}

func planPluginExport(ctx context.Context, pack Pack, ref CatalogRef, surface Surface, skills []string) (pluginPlan, error) {
	format := pluginFormat(surface)
	pack = WithSurfaceCapabilityDependencies(ResolvePackForSurface(pack, surface), surface)
	roots, excluded, err := pluginExportRoots(pack, surface, format, skills)
	if err != nil {
		return pluginPlan{}, err
	}
	if len(roots) == 0 {
		summary := "none"
		if len(excluded) > 0 {
			reasons := make([]string, len(excluded))
			for i, exclusion := range excluded {
				reasons[i] = exclusion.Describe(surface, format)
			}
			summary = strings.Join(reasons, "; ")
		}
		return pluginPlan{}, fmt.Errorf("Pack %s has no skill exportable as %s on %s; excluded: %s", pack.ID, format, surface, summary)
	}
	return planPluginRoots(ctx, pack, ref, surface, format, roots, excluded)
}

// pluginExportRoots selects the root skills of an export: the requested skills,
// or every skill exportable from the surface-resolved Pack with the rest excluded.
func pluginExportRoots(pack Pack, surface Surface, format string, skills []string) ([]ResourceIdentity, []ExcludedSkill, error) {
	roots := []ResourceIdentity{}
	excluded := []ExcludedSkill{}
	if len(skills) == 0 {
		for _, resource := range pack.Resources {
			if resource.Kind != "skill" {
				continue
			}
			exclusion, err := pluginRootExclusion(pack, resource, surface, format)
			if err != nil {
				return nil, nil, err
			}
			if exclusion != nil {
				excluded = append(excluded, *exclusion)
				continue
			}
			roots = append(roots, ResourceIdentity{Kind: "skill", ID: resource.ID})
		}
		slices.SortFunc(excluded, func(a, b ExcludedSkill) int { return strings.Compare(a.Skill, b.Skill) })
	} else {
		for _, id := range skills {
			if !IdPattern.MatchString(id) {
				return nil, nil, fmt.Errorf("export skill %q must be a logical skill ID within Pack %s", id, pack.ID)
			}
			roots = append(roots, ResourceIdentity{Kind: "skill", ID: id})
		}
	}
	return roots, excluded, nil
}

// planPluginRoots plans the closure of the selected roots of a surface-resolved Pack.
func planPluginRoots(ctx context.Context, pack Pack, ref CatalogRef, surface Surface, format string, roots []ResourceIdentity, excluded []ExcludedSkill) (pluginPlan, error) {
	selection, err := CanonicalSelection(ResourceSelection{Mode: SelectionCustom, Roots: roots})
	if err != nil {
		return pluginPlan{}, err
	}
	resources, _, err := ResolveResourceClosure(pack, selection.Roots)
	if err != nil {
		return pluginPlan{}, err
	}
	// Legal references are part of the closure even when a notice itself carries
	// another reviewed notice. The native operational dependency graph stays intact.
	selected := map[string]bool{}
	for _, r := range resources {
		selected[r.Kind+":"+r.ID] = true
	}
	for i := 0; i < len(resources); i++ {
		for _, notice := range resources[i].Notices {
			if selected[notice] {
				continue
			}
			found := false
			for _, r := range pack.Resources {
				if r.Kind+":"+r.ID == notice {
					resources = append(resources, r)
					selected[notice] = true
					found = true
					break
				}
			}
			if !found {
				return pluginPlan{}, fmt.Errorf("missing legal resource %s", notice)
			}
		}
	}
	sort.Slice(resources, func(i, j int) bool {
		return resources[i].Kind+":"+resources[i].ID < resources[j].Kind+":"+resources[j].ID
	})
	result := PluginExportResult{SnapshotID: ref.Commit, PackID: pack.ID, PackVersion: pack.Version, Surface: surface, Format: format, PluginName: pack.ID, SelectedSkills: []string{}, ExcludedSkills: excluded, Resources: []ExportedResource{}, Prerequisites: slices.Clone(pack.Requires.Tools)}
	for _, root := range selection.Roots {
		result.SelectedSkills = append(result.SelectedSkills, root.ID)
	}
	targets := map[string]string{}
	names := map[string]string{}
	prereqs := map[string]bool{}
	for _, p := range result.Prerequisites {
		prereqs[p] = true
	}
	for _, resource := range resources {
		identity := resource.Kind + ":" + resource.ID
		if _, _, err := pluginResourceBlocker(resource, surface, format); err != nil {
			return pluginPlan{}, err
		}
		if resource.Kind == "skill" {
			contract := pluginContract(resource, format)
			for _, existing := range names {
				if existing == contract.Name {
					return pluginPlan{}, fmt.Errorf("duplicate plugin skill name %s", existing)
				}
			}
			names[identity] = contract.Name
			targets[identity] = path.Join("skills", contract.Name)
			for _, p := range contract.Prerequisites {
				prereqs[p] = true
			}
			for _, role := range contract.Roles {
				if role.Resolution == "external" && slices.Contains(resource.Requires, role.Resource) {
					prereqs[role.Resource+": "+role.Description] = true
				}
			}
		} else if resource.Kind == "asset" || resource.Kind == "notice" {
			targets[identity] = resource.Source
		}
	}
	files := map[string]pluginFile{}
	for _, resource := range resources {
		if err := ctx.Err(); err != nil {
			return pluginPlan{}, err
		}
		identity := resource.Kind + ":" + resource.ID
		source := resource.Source
		origin := resource.Origin
		var roles []PluginRole
		if resource.Kind == "skill" {
			contract := pluginContract(resource, format)
			roles = contract.Roles
			if contract.Source != "" {
				source = contract.Source
				origin = contract.Origin
			}
		}
		result.Resources = append(result.Resources, ExportedResource{Resource: ResourceIdentity{Kind: resource.Kind, ID: resource.ID}, Source: source, Path: targets[identity], Origin: origin, License: resource.License, Attribution: resource.Attribution, Roles: roles})
		if resource.Kind == "agent" {
			continue
		}
		root, err := os.OpenRoot(resource.CatalogRootOr(""))
		if err != nil {
			return pluginPlan{}, err
		}
		copied, err := pluginSourceFiles(ctx, root, source, targets[identity], resource.Kind == "skill")
		root.Close()
		if err != nil {
			return pluginPlan{}, fmt.Errorf("export %s: %w", identity, err)
		}
		if resource.Kind == "skill" {
			contract := pluginContract(resource, format)
			if err := renderPluginReferences(resource, contract, copied, targets, names); err != nil {
				return pluginPlan{}, fmt.Errorf("export %s: %w", identity, err)
			}
			entry := path.Join(targets[identity], "SKILL.md")
			file, ok := copied[entry]
			if !ok {
				return pluginPlan{}, fmt.Errorf("skill %s is missing SKILL.md", identity)
			}
			file.data, err = skilltemplate.RenameFrontmatterName(file.data, contract.Name)
			if err != nil {
				return pluginPlan{}, err
			}
			if err := validatePluginSkill(file.data, contract.Name, format); err != nil {
				return pluginPlan{}, fmt.Errorf("skill %s: %w", identity, err)
			}
			copied[entry] = file
		}
		for target, file := range copied {
			if _, exists := files[target]; exists {
				return pluginPlan{}, fmt.Errorf("plugin output path collision at %s", target)
			}
			files[target] = file
		}
	}
	result.Prerequisites = []string{}
	for p := range prereqs {
		result.Prerequisites = append(result.Prerequisites, p)
	}
	slices.Sort(result.Prerequisites)
	manifest := struct {
		Schema      string `json:"$schema"`
		Name        string `json:"name"`
		Version     string `json:"version"`
		Description string `json:"description"`
	}{"https://agent-plugins.org/schemas/1.0.0/plugin.schema.json", pack.ID, pack.Version, pack.Description}
	if len(pack.ID) > 64 {
		return pluginPlan{}, fmt.Errorf("plugin Pack name exceeds 64 characters")
	}
	manifestPath := "plugin.json"
	var data []byte
	if format == ClaudePluginFormat {
		manifestPath = ".claude-plugin/plugin.json"
		data, _ = json.MarshalIndent(struct {
			Name        string `json:"name"`
			Version     string `json:"version"`
			Description string `json:"description"`
		}{pack.ID, pack.Version, pack.Description}, "", "  ")
	} else {
		data, _ = json.MarshalIndent(manifest, "", "  ")
	}
	if _, exists := files[manifestPath]; exists {
		return pluginPlan{}, fmt.Errorf("plugin output path collision at %s", manifestPath)
	}
	if _, exists := files["packy-provenance.json"]; exists {
		return pluginPlan{}, fmt.Errorf("plugin output path collision at packy-provenance.json")
	}
	files[manifestPath] = pluginFile{append(data, '\n'), 0644}
	origins, err := selectedPluginOrigins(pack, result.Resources)
	if err != nil {
		return pluginPlan{}, err
	}
	provenance := struct {
		CatalogRepository string             `json:"catalog_repository"`
		SnapshotID        string             `json:"snapshot_id"`
		Origins           []PackOrigin       `json:"origins"`
		PackID            string             `json:"pack_id"`
		PackVersion       string             `json:"pack_version"`
		Resources         []ExportedResource `json:"resources"`
	}{ref.Repository, ref.Commit, origins, pack.ID, pack.Version, result.Resources}
	data, err = json.MarshalIndent(provenance, "", "  ")
	if err != nil {
		return pluginPlan{}, err
	}
	files["packy-provenance.json"] = pluginFile{append(data, '\n'), 0644}
	if format == ClaudePluginFormat {
		for file := range files {
			for _, reserved := range []string{"agents/", "commands/", "hooks/", ".mcp.json", ".lsp.json", "settings.json"} {
				if file == reserved || strings.HasPrefix(file, reserved) {
					return pluginPlan{}, fmt.Errorf("Claude plugin contains unsupported runtime component %s", file)
				}
			}
		}
	}
	if err := validatePluginFiles(files); err != nil {
		return pluginPlan{}, err
	}
	result.ContentSHA256 = pluginFilesDigest(files)
	return pluginPlan{result: result, files: files}, nil
}

func pluginResourceBlocker(resource Resource, surface Surface, format string) (reason PluginExclusionReason, blockedBy string, err error) {
	identity := resource.Kind + ":" + resource.ID
	switch resource.Kind {
	case "skill":
		if bindingForSurface(resource, surface) == nil {
			return ExclusionNoSurfaceBinding, "", fmt.Errorf("required skill %s is not reviewed for %s on %s", identity, format, surface)
		}
		contract := pluginContract(resource, format)
		if contract == nil {
			return ExclusionNotReviewedForFormat, "", fmt.Errorf("required skill %s is not reviewed for %s on %s", identity, format, surface)
		}
		for _, dep := range resource.Requires {
			if strings.HasPrefix(dep, "agent:") && !slices.ContainsFunc(contract.Roles, func(role PluginRole) bool { return role.Resource == dep }) {
				return ExclusionBlockedDependency, dep, fmt.Errorf("skill %s requires a reviewed plugin adaptation or external prerequisite for %s", identity, dep)
			}
		}
		return "", "", nil
	case "asset", "notice", "agent":
		for _, dep := range resource.Requires {
			if strings.HasPrefix(dep, "agent:") {
				return ExclusionBlockedDependency, dep, fmt.Errorf("required role %s through %s has no reviewed plugin resolution", dep, identity)
			}
		}
		return "", "", nil
	default:
		return ExclusionBlockedDependency, identity, fmt.Errorf("plugin closure cannot contain %s", identity)
	}
}

// pluginRootExclusion walks the closure breadth-first, so BlockedBy names the
// blocked resource nearest to the root.
func pluginRootExclusion(pack Pack, root Resource, surface Surface, format string) (*ExcludedSkill, error) {
	if reason, blockedBy, err := pluginResourceBlocker(root, surface, format); err != nil {
		return &ExcludedSkill{Skill: root.ID, Reason: reason, BlockedBy: blockedBy}, nil
	}
	resources := map[string]Resource{}
	for _, resource := range pack.Resources {
		resources[resource.Kind+":"+resource.ID] = resource
	}
	seen := map[string]bool{root.Kind + ":" + root.ID: true}
	queue := slices.Clone(root.Requires)
	for len(queue) > 0 {
		identity := queue[0]
		queue = queue[1:]
		if seen[identity] {
			continue
		}
		seen[identity] = true
		resource, ok := resources[identity]
		if !ok {
			return nil, fmt.Errorf("skill:%s requires %s, which does not exist in Pack %s", root.ID, identity, pack.ID)
		}
		if _, _, err := pluginResourceBlocker(resource, surface, format); err != nil {
			return &ExcludedSkill{Skill: root.ID, Reason: ExclusionBlockedDependency, BlockedBy: identity}, nil
		}
		queue = append(queue, resource.Requires...)
	}
	return nil, nil
}

func pluginSourceFiles(ctx context.Context, root *os.Root, source, target string, tree bool) (map[string]pluginFile, error) {
	result := map[string]pluginFile{}
	if !validPluginPath(source) || !validPluginPath(target) {
		return nil, fmt.Errorf("unsafe plugin source or destination path")
	}
	// Lstat every ancestor as well as leaves: no linked directory can import
	// another resource or escape the declared source tree.
	current := ""
	for _, component := range strings.Split(source, "/") {
		current = path.Join(current, component)
		info, err := root.Lstat(current)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("linked source %s is unsupported", current)
		}
	}
	read := func(file, destination string) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		info, err := root.Lstat(file)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("non-regular source %s", file)
		}
		data, err := root.ReadFile(file)
		if err != nil {
			return err
		}
		if info.Mode().Perm() != 0644 && info.Mode().Perm() != 0755 {
			return fmt.Errorf("unsupported source mode for %s", file)
		}
		result[destination] = pluginFile{data, info.Mode().Perm()}
		return nil
	}
	if !tree {
		return result, read(source, target)
	}
	err := fs.WalkDir(root.FS(), source, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(filepath.FromSlash(source), filepath.FromSlash(file))
		if err != nil {
			return err
		}
		return read(file, path.Join(target, filepath.ToSlash(rel)))
	})
	return result, err
}

func renderPluginReferences(resource Resource, contract *PluginExport, files map[string]pluginFile, targets, names map[string]string) error {
	base := targets["skill:"+resource.ID]
	for _, ref := range contract.References {
		filePath := path.Join(base, ref.File)
		file, ok := files[filePath]
		if !ok {
			return fmt.Errorf("plugin reference %s file %s is missing", ref.ID, ref.File)
		}
		marker := "{{packy.export:" + ref.ID + "}}"
		if !bytes.Contains(file.data, []byte(marker)) {
			return fmt.Errorf("plugin reference %s has no exact authored marker", ref.ID)
		}
		value := ""
		switch ref.Kind {
		case "name":
			value = names[ref.Target]
		case "invocation":
			if names[ref.Target] != "" {
				value = ref.Value
			}
		case "path":
			if target := targets[ref.Target]; target != "" {
				relative, err := filepath.Rel(filepath.FromSlash(path.Dir(filePath)), filepath.FromSlash(target))
				if err != nil {
					return err
				}
				value = filepath.ToSlash(relative)
			}
		}
		if value == "" {
			return fmt.Errorf("plugin reference %s target %s is not packaged", ref.ID, ref.Target)
		}
		file.data = bytes.ReplaceAll(file.data, []byte(marker), []byte(value))
		files[filePath] = file
	}
	return nil
}

func validatePluginSkill(data []byte, name, format string) error {
	if !utf8.Valid(data) {
		return fmt.Errorf("SKILL.md must be UTF-8")
	}
	normalized := bytes.ReplaceAll(data, []byte("\r\n"), []byte("\n"))
	if !bytes.HasPrefix(normalized, []byte("---\n")) {
		return fmt.Errorf("SKILL.md requires YAML frontmatter")
	}
	end := bytes.Index(normalized[4:], []byte("\n---\n"))
	if end < 0 {
		return fmt.Errorf("SKILL.md requires a closing frontmatter delimiter")
	}
	var header map[string]any
	if err := yaml.Unmarshal(normalized[4:4+end], &header); err != nil {
		return err
	}
	for field := range header {
		switch field {
		case "name", "description", "license", "compatibility", "metadata", "allowed-tools":
		case "when_to_use", "argument-hint", "arguments", "disable-model-invocation", "user-invocable", "disallowed-tools", "model", "effort", "context", "agent", "background", "paths":
			if format != ClaudePluginFormat {
				return fmt.Errorf("unsupported Agent Skills frontmatter field %q; declare a reviewed plugin adaptation", field)
			}
		default:
			return fmt.Errorf("unsupported Agent Skills frontmatter field %q; declare a reviewed plugin adaptation", field)
		}
	}
	if header["name"] != name {
		return fmt.Errorf("skill name does not match plugin directory")
	}
	description, ok := header["description"].(string)
	if !ok || strings.TrimSpace(description) == "" || utf8.RuneCountInString(description) > 1024 {
		return fmt.Errorf("skill description must be a nonempty string of at most 1024 characters")
	}
	for _, field := range []string{"license", "compatibility", "allowed-tools"} {
		if value, exists := header[field]; exists {
			text, ok := value.(string)
			if !ok && !(field == "allowed-tools" && format == ClaudePluginFormat && pluginStringList(value)) || field == "compatibility" && (text == "" || utf8.RuneCountInString(text) > 500) {
				return fmt.Errorf("invalid skill %s metadata", field)
			}
		}
	}
	if format == ClaudePluginFormat {
		if value, ok := header["context"]; ok && fmt.Sprint(value) != "fork" {
			return fmt.Errorf("Claude skill context must be fork")
		}
		if _, ok := header["background"]; ok && fmt.Sprint(header["context"]) != "fork" {
			return fmt.Errorf("Claude skill background requires context: fork")
		}
		if value, ok := header["effort"]; ok && !slices.Contains([]string{"low", "medium", "high", "xhigh", "max"}, fmt.Sprint(value)) {
			return fmt.Errorf("invalid Claude skill effort")
		}
		for _, field := range []string{"when_to_use", "argument-hint", "model", "effort", "context", "agent"} {
			if value, exists := header[field]; exists {
				if _, ok := value.(string); !ok {
					return fmt.Errorf("invalid skill %s metadata", field)
				}
			}
		}
		for _, field := range []string{"disable-model-invocation", "user-invocable", "background"} {
			if value, exists := header[field]; exists {
				if _, ok := value.(bool); !ok {
					return fmt.Errorf("invalid skill %s metadata", field)
				}
			}
		}
		for _, field := range []string{"arguments", "disallowed-tools", "paths"} {
			if value, exists := header[field]; exists {
				if _, ok := value.(string); !ok && !pluginStringList(value) {
					return fmt.Errorf("invalid skill %s metadata", field)
				}
			}
		}
	}
	if value, exists := header["metadata"]; exists {
		mapping, ok := value.(map[string]any)
		if !ok {
			return fmt.Errorf("skill metadata must be a string mapping")
		}
		for _, v := range mapping {
			if _, ok := v.(string); !ok {
				return fmt.Errorf("skill metadata must be a string mapping")
			}
		}
	}
	return nil
}

func pluginStringList(value any) bool {
	items, ok := value.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		if _, ok := item.(string); !ok {
			return false
		}
	}
	return true
}

func validatePluginFiles(files map[string]pluginFile) error {
	for file, content := range files {
		if !validPluginPath(file) || strings.Contains("/"+strings.ToLower(file)+"/", "/.git/") {
			return fmt.Errorf("unsafe plugin output path %s", file)
		}
		// Do not infer or rewrite prose. Unrendered authored Packy markers are invalid
		// rather than silently producing a package dependent on catalog preparation.
		if bytes.Contains(content.data, []byte("{{packy.")) {
			return fmt.Errorf("unresolved Packy reference in %s", file)
		}
		for parent := path.Dir(file); parent != "."; parent = path.Dir(parent) {
			if _, ok := files[parent]; ok {
				return fmt.Errorf("plugin file/directory collision at %s", parent)
			}
		}
	}
	return nil
}

func pluginFilesDigest(files map[string]pluginFile) string {
	keys := make([]string, 0, len(files))
	for key := range files {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	hash := sha256.New()
	for _, key := range keys {
		file := files[key]
		fmt.Fprintf(hash, "%s\x00%o\x00%d\x00", key, file.mode, len(file.data))
		hash.Write(file.data)
	}
	return hex.EncodeToString(hash.Sum(nil))
}

func selectedPluginOrigins(pack Pack, resources []ExportedResource) ([]PackOrigin, error) {
	required := map[string]bool{}
	for _, resource := range resources {
		if resource.Origin != nil {
			required[resource.Origin.ID] = true
		}
	}
	result := []PackOrigin{}
	for _, origin := range pack.Origins {
		if required[origin.ID] {
			result = append(result, origin)
			delete(required, origin.ID)
		}
	}
	if len(required) > 0 {
		missing := []string{}
		for id := range required {
			missing = append(missing, id)
		}
		slices.Sort(missing)
		return nil, fmt.Errorf("plugin provenance is missing reviewed origins %v", missing)
	}
	slices.SortFunc(result, func(a, b PackOrigin) int { return strings.Compare(a.ID, b.ID) })
	return result, nil
}
