package ci_test

import (
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

func TestCurrentDocumentationDescribesOnlyCurrentArchitecture(t *testing.T) {
	root := repositoryRoot(t)

	adrs, err := filepath.Glob(filepath.Join(root, "docs", "adr", "*.md"))
	if err != nil {
		t.Fatal(err)
	}
	wantADR := []string{
		filepath.Join(root, "docs", "adr", "0031-simplify-packy-around-reviewed-packs.md"),
		filepath.Join(root, "docs", "adr", "0032-admit-single-source-packs-atomically.md"),
		filepath.Join(root, "docs", "adr", "0033-make-the-tui-the-primary-interactive-interface.md"),
		filepath.Join(root, "docs", "adr", "0034-make-packy-root-namespace-pack-oriented.md"),
		filepath.Join(root, "docs", "adr", "0035-make-pack-readiness-capability-driven.md"),
		filepath.Join(root, "docs", "adr", "0036-separate-executable-acquisition-from-host-setup.md"),
		filepath.Join(root, "docs", "adr", "0037-source-issue-delivery-from-an-independent-release.md"),
		filepath.Join(root, "docs", "adr", "0038-promote-releases-from-managed-pack-projects.md"),
		filepath.Join(root, "docs", "adr", "0039-publish-an-independent-canonical-pack-catalog.md"),
		filepath.Join(root, "docs", "adr", "0040-adopt-pack-local-catalog-layout.md"),
		filepath.Join(root, "docs", "adr", "0041-keep-logical-resource-identity-across-surface-variants.md"),
		filepath.Join(root, "docs", "adr", "0042-reuse-verified-catalog-origin-downloads.md"),
		filepath.Join(root, "docs", "adr", "0043-render-reviewed-skill-identities-and-references.md"),
		filepath.Join(root, "docs", "adr", "0044-provide-on-demand-skill-access.md"),
		filepath.Join(root, "docs", "adr", "0045-focus-surfaces-on-agents-and-claude.md"),
		filepath.Join(root, "docs", "adr", "0046-support-multiple-and-private-pack-catalogs.md"),
		filepath.Join(root, "docs", "adr", "0047-search-current-catalog-skills-by-text.md"),
		filepath.Join(root, "docs", "adr", "0048-accept-explicit-yes-as-lifecycle-consent.md"),
		filepath.Join(root, "docs", "adr", "0049-report-every-json-failure-with-a-coded-failure-report.md"),
		filepath.Join(root, "docs", "adr", "0050-print-a-lifecycle-summary-by-default.md"),
		filepath.Join(root, "docs", "adr", "0051-recover-interrupted-project-applies-with-an-undo-journal.md"),
		filepath.Join(root, "docs", "adr", "0052-remember-passed-catalog-snapshot-integrity-checks.md"),
		filepath.Join(root, "docs", "adr", "0053-organize-packy-by-use-case-slices.md"),
	}
	if strings.Join(adrs, "\n") != strings.Join(wantADR, "\n") {
		t.Fatalf("current ADRs = %v, want %v", adrs, wantADR)
	}

	if err := filepath.WalkDir(filepath.Join(root, ".scratch"), func(path string, entry os.DirEntry, err error) error {
		if os.IsNotExist(err) {
			return filepath.SkipDir
		}
		if err != nil {
			return err
		}
		if !entry.IsDir() {
			t.Errorf("retired current-tree planning artifact remains: %s", relativePath(root, path))
		}
		return nil
	}); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}

	requireDocumentationText(t, root, "docs/adr/0031-simplify-packy-around-reviewed-packs.md", []string{
		"`v0.2.0`", "`addy`", "`argote`", "`engram`", "`matty`", "Pack version `1.0.0`",
		"installed Pack receipt", "branch protection", "CodeQL", "human merge", "immutable",
	})
	requireDocumentationText(t, root, "docs/adr/0032-admit-single-source-packs-atomically.md", []string{
		"immutable Pack Source v2.3.0", "single-source Pack admission", "immutable initial history",
		"fail closed", "previous bundle", "two or more sources", "`yersonargotev/orchestrate-skill`",
		"canonical exact-content source", "Eric Provencher",
	})
	requireDocumentationText(t, root, "docs/adr/0037-source-issue-delivery-from-an-independent-release.md", []string{
		"`yersonargotev/issue-deliver-pack`", "immutable stable releases", "canonical authority",
		"admission configuration", "reviewed snapshot", "legal notice", "Pack manifest", "catalog entry", "immutable history",
	})
	requireDocumentationText(t, root, "docs/adr/0038-promote-releases-from-managed-pack-projects.md", []string{
		"Managed Pack Project", "root", "schema v1 `pack.json`", "exact-copy", "adapted",
		"Declared Pack Closure", "Managed Pack Registry", "Admission Records",
		"yersonargotev/skills-addy", "yersonargotev/pstack", "supersedes ADR 0032", "ADR 0035",
	})
	requireDocumentationText(t, root, "docs/adr/0039-publish-an-independent-canonical-pack-catalog.md", []string{
		"Catalog Project", "complete immutable Catalog Snapshot", "Catalog Publication",
		"explicit action", "rejected as a whole", "supersedes ADR 0038", "supporting evidence",
		"implicitly accepted",
	})
	requireDocumentationText(t, root, "docs/adr/0046-support-multiple-and-private-pack-catalogs.md", []string{
		"supersedes ADR 0039", "Catalog registration", "Catalog trust policy", "`attested`", "`access-controlled`",
		"GitHub Enterprise Cloud", "Pack IDs stay global", "never cross catalogs", "clean cut", "never stores credentials",
	})
	requireDocumentationText(t, root, "docs/adr/0033-make-the-tui-the-primary-interactive-interface.md", []string{
		"Bubble Tea v2 TUI", "minimum Go version to 1.25", "same `internal/capabilitypack` behavior",
		"one Pack, surface", "global or project", "preview, phase consent", "verification boundary",
		"defers exit until the operation returns", "fresh inspection",
	})
	requireDocumentationText(t, root, "docs/adr/0034-make-packy-root-namespace-pack-oriented.md", []string{
		"root namespace is Pack-oriented", "direct root commands", "obsolete `pack` grouping command is absent",
		"alias, forwarding command, fallback, or deprecation path", "`internal/cli` adapter boundary",
		"Pack lifecycle behavior remains in `internal/capabilitypack`", "structured-output report identifiers",
		"Cobra's ordinary unknown command behavior", "issue 589",
	})
	requireDocumentationText(t, root, "docs/adr/0035-make-pack-readiness-capability-driven.md", []string{
		"capability-pack domain owns readiness policy", "three-valued result", "false` dominates",
		"global and project Pack lifecycle", "strict usability gate requires fresh true usability",
		"controlled runtime check", "only in Packy Home", "informational conditions",
		"closed, reviewed surface-capability vocabulary", "issues 619 through 625",
	})
	requireDocumentationText(t, root, "CONTEXT.md", []string{
		"Readiness obligation", "Readiness condition", "Readiness dimensions", "Controlled runtime check",
		"configured, authorized, or usable", "true, false, or unknown", "Issue delivery policy",
		"Agent integration requires separate explicit authorization",
		"Catalog Project", "Catalog Snapshot", "Catalog Publication", "Catalog Refresh",
		"Catalog registration", "Catalog trust policy",
		"Pack Import", "Upstream Refresh", "External Source Project", "Declared Pack Closure",
	})
	requireDocumentationText(t, root, "docs/research/evidence/packy-catalog-architecture-proposal-2026-09-13.md", []string{
		"proposal for discussion", "not an accepted ADR or implementation", "40a4e93661ed2a94582d35a6d0936177c7b81ded",
	})
	requireDocumentationText(t, root, "docs/research/evidence/packy-catalog-distribution-options-2026-09-13.md", []string{
		"Date: 2026-09-13", "research and proposal", "not an accepted architectural decision",
	})
	requireDocumentationText(t, root, "docs/research/evidence/packy-future-ecosystem-2026-09-13.md", []string{
		"non-normative evidence", "September 13, 2026", "not demonstrated demand",
	})
	requireDocumentationText(t, root, "docs/research/evidence/packy-future-strategy-2026-09-13.md", []string{
		"recommendation to validate", "not an accepted product or architectural decision", "September 13, 2026",
	})
	requireDocumentationText(t, root, "docs/research/evidence/packy-future-trust-and-sustainability-2026-09-13.md", []string{
		"Date: 2026-09-13", "non-normative research evidence", "not an architecture decision or approved roadmap",
	})
	requireDocumentationText(t, root, "docs/research/evidence/engram-setup-codex-audit-2026-08-13.md", []string{
		"engram 1.20.0", "fresh temporary", "the real", "`~/.codex` was never modified",
		"Observed installation inventory", "What should remain", "What should not remain",
		"Conditional full-memory mode", "ADR 0036",
	})
	requireDocumentationText(t, root, "docs/research/evidence/pack-readiness-architecture.md", []string{
		"primary-source evidence", "Cockburn's original ports-and-adapters", "`True`,",
		"GitHub App manifest", "does not define additional Pack behavior or contracts",
	})
	requireDocumentationText(t, root, "docs/capability-packs.md", []string{
		"Catalog Project", "Declared Pack Closure", "whole-catalog validation",
		"exact-copy", "executing catalog content",
	})
	requireDocumentationText(t, root, "README.md", []string{
		"Catalog Project", "canonical authoring source", "Whole-catalog", "independent Pack version",
	})
	requireDocumentationText(t, root, "docs/catalog-project.md", []string{
		"yersonargotev/packy-catalog", "packs/*/pack.json", "Declared Pack Closure",
		"packy catalog validate", "strictly greater SemVer", "inert data", "same validator",
		"initial Packy engine release", "same installed Packy executable",
	})
	for _, path := range []string{"CONTEXT.md", "README.md", "docs/capability-packs.md", "docs/catalog-project.md", "docs/release-notes/next.md"} {
		requireDocumentationDoesNotContain(t, root, path, []string{
			"Pack Source", "single-source Pack admission", "Composite Pack Source Bundle", "pack-template",
		})
	}
	entries, err := os.ReadDir(filepath.Join(root, "bundle", "pack-template"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("retired in-bundle Pack template contains %d entries", len(entries))
	}
	requireDocumentationText(t, root, "docs/release.md", []string{
		"version tag", "Darwin", "Linux", "SHA256SUMS", "GitHub Release", "Homebrew formula", "newer version",
	})
	requireDocumentationText(t, root, "docs/reset-v0.2.md", []string{
		"Warning", "brew uninstall packy", "Back up", "~/.packy", "~/.local/share/packy",
		"packy.json", "packy.lock.json", "PACKY-NOTICES.md", "brew install yersonargotev/tap/packy",
		"packy init", "packy install", "no automatic", "migration command",
	})
}

func TestObsoleteManagedPackPromotionSurfaceIsRemoved(t *testing.T) {
	root := repositoryRoot(t)
	for _, path := range []string{
		".github/workflows/managed-pack-validation.yml",
		"docs/managed-pack-projects.md",
		"internal/catalog/layout/admission.go",
		"internal/catalog/layout/installed_integrity.go",
		"internal/catalog/layout/integrity.go",
		"internal/catalog/layout/preflight.go",
		"internal/catalog/layout/registry.go",
		"schemas/managed-pack/v1/admission-record.schema.json",
		"schemas/managed-pack/v1/registry.schema.json",
		"scripts/validate-pack-content.sh",
	} {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(path))); !os.IsNotExist(err) {
			t.Errorf("obsolete Managed Pack promotion path remains: %s", path)
		}
	}
	for _, path := range []string{
		"docs/packs",
		"internal/cataloglayoutpromotion",
		"internal/tools/managedpackvalidate",
		"internal/tools/packcontentvalidate",
		"internal/tools/packdocs",
		"internal/tools/promotepack",
		"managed-packs",
	} {
		absolute := filepath.Join(root, filepath.FromSlash(path))
		if err := filepath.WalkDir(absolute, func(entryPath string, entry os.DirEntry, err error) error {
			if os.IsNotExist(err) {
				return filepath.SkipDir
			}
			if err != nil {
				return err
			}
			if !entry.IsDir() {
				t.Errorf("obsolete Managed Pack promotion artifact remains: %s", relativePath(root, entryPath))
			}
			return nil
		}); err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
}

func TestCurrentDocumentationLocalLinksResolve(t *testing.T) {
	root := repositoryRoot(t)
	paths := []string{filepath.Join(root, "README.md"), filepath.Join(root, "CONTEXT.md"), filepath.Join(root, "AGENTS.md")}
	for _, directory := range []string{"docs", "workflows"} {
		err := filepath.WalkDir(filepath.Join(root, directory), func(path string, entry os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
				paths = append(paths, path)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	sort.Strings(paths)

	link := regexp.MustCompile(`\[[^]]*\]\(([^)]+)\)`)
	for _, path := range paths {
		text := readFile(t, path)
		for _, match := range link.FindAllStringSubmatch(text, -1) {
			target := strings.Trim(strings.Fields(match[1])[0], "<>")
			if strings.HasPrefix(target, "#") {
				continue
			}
			parsed, err := url.Parse(target)
			if err != nil || parsed.Scheme != "" || parsed.Host != "" {
				continue
			}
			resolved, err := url.PathUnescape(parsed.Path)
			if err != nil {
				t.Errorf("%s has invalid local link %q: %v", relativePath(root, path), target, err)
				continue
			}
			if resolved == "" {
				continue
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(path), filepath.FromSlash(resolved))); err != nil {
				t.Errorf("%s has unresolved local link %q", relativePath(root, path), target)
			}
		}
	}
}

func requireDocumentationText(t *testing.T, root, path string, required []string) {
	t.Helper()
	text := readFile(t, filepath.Join(root, filepath.FromSlash(path)))
	for _, want := range required {
		if !strings.Contains(text, want) {
			t.Errorf("%s missing current documentation contract text %q", path, want)
		}
	}
}

func requireDocumentationDoesNotContain(t *testing.T, root, path string, forbidden []string) {
	t.Helper()
	text := readFile(t, filepath.Join(root, filepath.FromSlash(path)))
	for _, unwanted := range forbidden {
		if strings.Contains(text, unwanted) {
			t.Errorf("%s contains retired current documentation text %q", path, unwanted)
		}
	}
}

func relativePath(root, path string) string {
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return path
	}
	return filepath.ToSlash(relative)
}
