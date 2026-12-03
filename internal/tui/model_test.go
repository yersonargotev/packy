package tui_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/yersonargotev/packy/internal/tui"
)

type fakeBackend struct {
	dashboard       tui.Dashboard
	err             error
	load            func() (tui.Dashboard, error)
	loads           int
	initializations int
	initialize      func(func(string)) error
	refreshes       int
	refresh         func(func(string)) ([]tui.CatalogRefresh, error)
	preview         tui.Preview
	previewErr      error
	previewFor      func(tui.PreviewRequest) (tui.Preview, error)
	previewRequests []tui.PreviewRequest
	previewContexts []context.Context
	applyRequests   []tui.ApplyRequest
	applyResult     tui.ApplyResult
	applyErr        error
	apply           func(func(tui.ApplyProgress)) (tui.ApplyResult, error)
	applyFor        func(tui.ApplyRequest, func(tui.ApplyProgress)) (tui.ApplyResult, error)
}

func (b *fakeBackend) RefreshCatalogs(_ context.Context, progress func(string)) ([]tui.CatalogRefresh, error) {
	b.refreshes++
	if b.refresh != nil {
		return b.refresh(progress)
	}
	return nil, nil
}

func (b *fakeBackend) Initialize(_ context.Context, progress func(string)) error {
	b.initializations++
	if b.initialize != nil {
		return b.initialize(progress)
	}
	return nil
}

const (
	officialCatalog = "yersonargotev/packy-catalog"
	acmeCatalog     = "acme/packs"
	teamCatalog     = "team/private-packs"
)

func TestCatalogInspectionAndExplicitRefreshRemainSeparateFromLifecycle(t *testing.T) {
	initial := tui.Dashboard{
		Health:   tui.Health{Status: "healthy"},
		Catalogs: []tui.Catalog{{Repository: officialCatalog, Trust: "attested", Workflow: ".github/workflows/publish.yml", SnapshotID: strings.Repeat("a", 40), Digest: strings.Repeat("b", 64), Packs: 1}},
		Global:   tui.Scope{Available: true, Packs: []tui.Pack{{ID: "argote", Version: "1.0.0", Catalog: officialCatalog, Surfaces: []string{"agents"}}}},
	}
	refreshed := initial
	refreshed.Catalogs = []tui.Catalog{{Repository: officialCatalog, Trust: "attested", SnapshotID: strings.Repeat("c", 40), Digest: strings.Repeat("b", 64), Packs: 1}}
	refreshed.Global.Packs = []tui.Pack{{ID: "argote", Version: "2.0.0", Catalog: officialCatalog, Surfaces: []string{"agents"}}}
	backend := &fakeBackend{dashboard: initial}
	backend.refresh = func(func(string)) ([]tui.CatalogRefresh, error) {
		backend.dashboard = refreshed
		return []tui.CatalogRefresh{{Repository: officialCatalog, SnapshotID: refreshed.Catalogs[0].SnapshotID, Changed: true}}, nil
	}

	model := loadModel(t, backend)
	view := ansi.Strip(model.View().Content)
	assertCatalogRow(t, view, officialCatalog, "attested", initial.Catalogs[0].SnapshotID)
	if strings.Contains(view, initial.Catalogs[0].Digest) {
		t.Fatalf("catalog summary shows the digest before details:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: '?', Text: "?"}))
	view = ansi.Strip(model.View().Content)
	for _, want := range []string{"Reviewed Pack catalogs", officialCatalog, "Trust: attested by .github/workflows/publish.yml", "Selected snapshot: " + initial.Catalogs[0].SnapshotID, "Inventory: 1 Pack", "Catalog digest: " + initial.Catalogs[0].Digest, "c refresh"} {
		if !strings.Contains(view, want) {
			t.Fatalf("catalog inspection missing %q:\n%s", want, view)
		}
	}

	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Text: "c"}))
	model = runModelCommand(t, model, command)
	if backend.refreshes != 1 {
		t.Fatalf("catalog refresh calls = %d, want 1", backend.refreshes)
	}
	view = ansi.Strip(model.View().Content)
	for _, want := range []string{"Catalog refresh succeeded", "[OK] " + officialCatalog, "  selected Catalog Snapshot " + refreshed.Catalogs[0].SnapshotID, "Enter dashboard"} {
		if !strings.Contains(view, want) {
			t.Fatalf("catalog refresh result missing %q:\n%s", want, view)
		}
	}

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view = ansi.Strip(model.View().Content)
	if !strings.Contains(view, refreshed.Catalogs[0].SnapshotID) || !strings.Contains(view, "argote  2.0.0") {
		t.Fatalf("refreshed availability was not reloaded:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if !strings.Contains(ansi.Strip(model.View().Content), "resources") {
		t.Fatal("catalog refresh removed the existing lifecycle")
	}
}

func TestDashboardListsEveryCatalogWithTrustSnapshotAndPackCatalog(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy"},
		Catalogs: []tui.Catalog{
			{Repository: officialCatalog, Trust: "attested", SnapshotID: strings.Repeat("a", 40), Packs: 1},
			{Repository: acmeCatalog, Trust: "attested", SnapshotID: strings.Repeat("c", 40), Packs: 2},
			{Repository: teamCatalog, Trust: "access-controlled", WeakerTrust: true, SnapshotID: strings.Repeat("e", 40), Packs: 1},
		},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{
			{ID: "acme", Version: "1.0.0", Catalog: acmeCatalog},
			{ID: "acme-tools", Version: "1.2.0", Catalog: acmeCatalog},
			{ID: "fixture", Version: "1.0.0", Catalog: officialCatalog},
			{ID: "team", Version: "0.1.0", Catalog: teamCatalog},
		}},
	}}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.WindowSizeMsg{Width: 160, Height: 40})
	view := ansi.Strip(model.View().Content)
	assertCatalogRow(t, view, officialCatalog, "attested", strings.Repeat("a", 40))
	assertCatalogRow(t, view, acmeCatalog, "attested", strings.Repeat("c", 40))
	assertCatalogRow(t, view, teamCatalog, "access-controlled \\(weaker\\)", strings.Repeat("e", 40))
	for _, want := range []string{"acme  1.0.0  " + acmeCatalog, "acme-tools  1.2.0  " + acmeCatalog, "fixture  1.0.0  " + officialCatalog, "team  0.1.0  " + teamCatalog} {
		if !strings.Contains(view, want) {
			t.Fatalf("Pack row missing its catalog %q:\n%s", want, view)
		}
	}

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: '?', Text: "?"}))
	view = ansi.Strip(model.View().Content)
	for _, want := range []string{"Trust: access-controlled (weaker). Packy relies on GitHub access control instead of build provenance.", "Selected snapshot: " + strings.Repeat("e", 40), "Inventory: 2 Packs"} {
		if !strings.Contains(view, want) {
			t.Fatalf("catalog details missing %q:\n%s", want, view)
		}
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: '?', Text: "?"}))

	model, _ = model.Update(tea.WindowSizeMsg{Width: 80, Height: 40})
	view = ansi.Strip(model.View().Content)
	assertCatalogRow(t, view, officialCatalog, "attested", strings.Repeat("a", 12))
	assertCatalogRow(t, view, teamCatalog, "access-controlled \\(weaker\\)", strings.Repeat("e", 12))
	for _, line := range strings.Split(view, "\n") {
		if width := ansi.StringWidth(line); width > 80 {
			t.Fatalf("80-column dashboard line width = %d:\n%s", width, view)
		}
	}

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: '/', Text: "/"}))
	for _, key := range "acme/" {
		model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: key, Text: string(key)}))
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view = ansi.Strip(model.View().Content)
	if !strings.Contains(view, "2 matches") || strings.Contains(view, "fixture  1.0.0") {
		t.Fatalf("catalog filter did not select the acme/packs Packs:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'i', Text: "i"}))
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Catalog: "+acmeCatalog) {
		t.Fatalf("Pack details omit the catalog:\n%s", view)
	}
}

const longCatalog = "acme-enterprise-platform-engineering/shared-agent-capability-packs"

const longestCatalog = "acme/platform-engineering-shared-agent-capability-packs-for-all"

func TestPackRowsFitPanelsWithoutCuttingRepositoryNames(t *testing.T) {
	repositories := []string{officialCatalog, acmeCatalog, longCatalog, longestCatalog}
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy"},
		Catalogs: []tui.Catalog{
			{Repository: officialCatalog, Trust: "attested", SnapshotID: strings.Repeat("a", 40), Packs: 1},
			{Repository: acmeCatalog, Trust: "attested", SnapshotID: strings.Repeat("c", 40), Packs: 1},
			{Repository: longCatalog, Trust: "access-controlled", WeakerTrust: true, SnapshotID: strings.Repeat("e", 40), Packs: 1},
			{Repository: longestCatalog, Trust: "attested", SnapshotID: strings.Repeat("f", 40), Packs: 1},
		},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{
			{ID: "acme", Version: "1.0.0", Catalog: acmeCatalog, Description: "Fixture Pack"},
			{ID: "fixture", Version: "1.0.0", Catalog: officialCatalog},
			{ID: "shared", Version: "2.0.0", Catalog: longCatalog},
			{ID: "everyone", Version: "3.0.0", Catalog: longestCatalog},
		}},
	}}
	repositoryToken := regexp.MustCompile(`^(…|[a-z0-9-]+)/[a-z0-9.-]*$`)
	for _, width := range []int{80, 100, 110, 160} {
		for _, row := range []int{0, 1, 2, 3} {
			t.Run(fmt.Sprintf("width=%d/row=%d", width, row), func(t *testing.T) {
				model := loadModel(t, backend)
				model, _ = model.Update(tea.WindowSizeMsg{Width: width, Height: 60})
				for range row {
					model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
				}
				view := ansi.Strip(model.View().Content)
				for _, line := range strings.Split(view, "\n") {
					if lineWidth := ansi.StringWidth(line); lineWidth > width {
						t.Fatalf("line width = %d, want <= %d:\n%s", lineWidth, width, view)
					}
					for _, token := range strings.Fields(line) {
						if !repositoryToken.MatchString(token) {
							continue
						}
						if !slices.ContainsFunc(repositories, func(repository string) bool { return identifiesCatalog(token, repository) }) {
							t.Fatalf("repository name cut to %q:\n%s", token, view)
						}
					}
				}
				lines := strings.Split(view, "\n")
				for index, pack := range backend.dashboard.Global.Packs {
					prefix := "  "
					if index == row {
						prefix = "› "
					}
					current := slices.IndexFunc(lines, func(line string) bool { return strings.Contains(line, prefix+pack.ID+"  "+pack.Version) })
					if current < 0 || !slices.ContainsFunc(shownCatalogs.FindAllStringSubmatch(strings.Join(lines[current:current+2], "\n"), -1), func(match []string) bool { return identifiesCatalog(match[1], pack.Catalog) }) {
						t.Fatalf("Pack %s does not show its catalog:\n%s", pack.ID, view)
					}
					weaker := pack.Catalog == longCatalog
					if weaker && !strings.Contains(strings.Join(lines[current:current+3], "\n"), "(access-controlled)") {
						t.Fatalf("Pack %s lacks the weaker-trust marker:\n%s", pack.ID, view)
					}
					if !weaker && strings.Contains(lines[current], "access-controlled") {
						t.Fatalf("attested Pack %s shows the weaker-trust marker:\n%s", pack.ID, view)
					}
				}
				if width == 160 && row != 2 {
					for _, want := range []string{"fixture  1.0.0  " + officialCatalog, "shared  2.0.0  …/shared-agent-capability-packs (access-controlled)"} {
						if !strings.Contains(view, want) {
							t.Fatalf("wide Pack row missing %q:\n%s", want, view)
						}
					}
				}
			})
		}
	}
}

var shownCatalogs = regexp.MustCompile(`(?:  |│ +)(\S+)`)

func identifiesCatalog(token, repository string) bool {
	_, name, _ := strings.Cut(repository, "/")
	if token == repository || token == "…/"+name {
		return true
	}
	prefix, truncated := strings.CutSuffix(token, "…")
	return truncated && len(prefix) > len("…/") && strings.HasPrefix("…/"+name, prefix)
}

func TestPacksFromAccessControlledCatalogsShowWeakerTrustAt80Columns(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy"},
		Catalogs: []tui.Catalog{
			{Repository: officialCatalog, Trust: "attested", SnapshotID: strings.Repeat("a", 40), Packs: 1},
			{Repository: teamCatalog, Trust: "access-controlled", WeakerTrust: true, SnapshotID: strings.Repeat("e", 40), Packs: 1},
			{Repository: longCatalog, Trust: "access-controlled", WeakerTrust: true, SnapshotID: strings.Repeat("e", 40), Packs: 1},
		},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{
			{ID: "fixture", Version: "1.0.0", Catalog: officialCatalog},
			{ID: "team", Version: "0.1.0", Catalog: teamCatalog},
			{ID: "shared", Version: "2.0.0", Catalog: longCatalog},
		}},
	}}
	for _, tc := range []struct {
		row     int
		rows    []string
		details string
	}{
		{row: 0, rows: []string{"team  0.1.0  team/private-packs (access-controlled)", "shared  2.0.0  …/shared-agent-capability-packs (access-controlled)"}},
		{row: 1, rows: []string{"› team  0.1.0  team/private-packs (access-controlled)  · selected"}, details: "Catalog: team/private-packs · access-controlled (weaker)"},
		{row: 2, rows: []string{"› shared  2.0.0  · selected", "    …/shared-agent-capability-packs (access-controlled)"}, details: "Trust: access-controlled (weaker)"},
	} {
		model := loadModel(t, backend)
		model, _ = model.Update(tea.WindowSizeMsg{Width: 80, Height: 60})
		for range tc.row {
			model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
		}
		view := ansi.Strip(model.View().Content)
		assertLinesFit(t, view, 80)
		for _, want := range tc.rows {
			if !strings.Contains(view, want) {
				t.Fatalf("Pack rows lack %q:\n%s", want, view)
			}
		}
		for _, line := range strings.Split(view, "\n") {
			if strings.Contains(line, "fixture  1.0.0") && strings.Contains(line, "access-controlled") {
				t.Fatalf("attested Pack row shows the weaker-trust marker:\n%s", view)
			}
		}

		model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'i', Text: "i"}))
		view = ansi.Strip(model.View().Content)
		assertLinesFit(t, view, 80)
		if tc.details == "" {
			if !strings.Contains(view, "Catalog: "+officialCatalog) || strings.Contains(view, "access-controlled") {
				t.Fatalf("attested Pack details show a weaker-trust marker:\n%s", view)
			}
			continue
		}
		if !regexp.MustCompile(regexp.QuoteMeta(tc.details) + ` *│`).MatchString(view) {
			t.Fatalf("Pack details lack whole line %q:\n%s", tc.details, view)
		}
	}
}

func assertLinesFit(t *testing.T, view string, width int) {
	t.Helper()
	for _, line := range strings.Split(view, "\n") {
		if lineWidth := ansi.StringWidth(line); lineWidth > width {
			t.Fatalf("line width = %d, want <= %d:\n%s", lineWidth, width, view)
		}
	}
}

func TestNarrowCatalogRowsElideLongRepositoryNames(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy"},
		Catalogs: []tui.Catalog{
			{Repository: officialCatalog, Trust: "attested", SnapshotID: strings.Repeat("a", 40), Packs: 1},
			{Repository: longCatalog, Trust: "access-controlled", WeakerTrust: true, SnapshotID: strings.Repeat("e", 40), Packs: 1},
		},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{{ID: "fixture", Version: "1.0.0", Catalog: officialCatalog}}},
	}}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.WindowSizeMsg{Width: 80, Height: 60})
	view := ansi.Strip(model.View().Content)
	for _, line := range strings.Split(view, "\n") {
		if width := ansi.StringWidth(line); width > 80 {
			t.Fatalf("80-column dashboard line width = %d:\n%s", width, view)
		}
	}
	assertCatalogRow(t, view, officialCatalog, "attested", strings.Repeat("a", 12))
	assertCatalogRow(t, view, "…/shared-agent-capability-packs", "access-controlled \\(weaker\\)", strings.Repeat("e", 12))

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: '?', Text: "?"}))
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, longCatalog) {
		t.Fatalf("catalog details omit the full repository %s:\n%s", longCatalog, view)
	}
}

func TestNarrowCatalogRefreshResultElidesLongRepositoryNames(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy"},
		Catalogs: []tui.Catalog{
			{Repository: officialCatalog, Trust: "attested", SnapshotID: strings.Repeat("a", 40), Packs: 1},
			{Repository: longCatalog, Trust: "attested", SnapshotID: strings.Repeat("e", 40), Packs: 1},
		},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{{ID: "fixture", Version: "1.0.0", Catalog: officialCatalog}}},
	}}
	backend.refresh = func(func(string)) ([]tui.CatalogRefresh, error) {
		return []tui.CatalogRefresh{
			{Repository: officialCatalog, SnapshotID: strings.Repeat("b", 40)},
			{Repository: longCatalog, SnapshotID: strings.Repeat("e", 40), Err: errors.New("latest release returned HTTP 500")},
		}, nil
	}
	for _, tc := range []struct {
		width int
		want  []string
	}{
		{width: 80, want: []string{"[OK] " + officialCatalog, "[FAIL] …/shared-agent-capability-packs"}},
		{width: 160, want: []string{"[OK] " + officialCatalog, "[FAIL] " + longCatalog}},
	} {
		model := loadModel(t, backend)
		model, _ = model.Update(tea.WindowSizeMsg{Width: tc.width, Height: 60})
		model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Text: "c"}))
		model = runModelCommand(t, model, command)
		view := ansi.Strip(model.View().Content)
		for _, line := range strings.Split(view, "\n") {
			if width := ansi.StringWidth(line); width > tc.width {
				t.Fatalf("%d-column refresh result line width = %d:\n%s", tc.width, width, view)
			}
		}
		for _, want := range tc.want {
			if !regexp.MustCompile(regexp.QuoteMeta(want) + ` *│`).MatchString(view) {
				t.Fatalf("%d-column refresh result lacks whole header %q:\n%s", tc.width, want, view)
			}
		}
	}
	// The framed panel at 80 columns holds 68 text cells, so headers of 66-68
	// cells stay whole and wider ones are elided rather than wrapped.
	const panelText = 68
	for _, severity := range []string{"[OK]", "[FAIL]"} {
		for headerWidth := 66; headerWidth <= 72; headerWidth++ {
			repository := "zz/" + strings.Repeat("n", headerWidth-len(severity)-1-len("zz/"))
			refresh := tui.CatalogRefresh{Repository: repository, SnapshotID: strings.Repeat("e", 40)}
			if severity == "[FAIL]" {
				refresh.Err = errors.New("latest release returned HTTP 500")
			}
			backend := &fakeBackend{dashboard: tui.Dashboard{
				Health:   tui.Health{Status: "healthy"},
				Catalogs: []tui.Catalog{{Repository: repository, Trust: "attested", SnapshotID: strings.Repeat("e", 40), Packs: 1}},
				Global:   tui.Scope{Available: true, Packs: []tui.Pack{{ID: "fixture", Version: "1.0.0", Catalog: repository}}},
			}}
			backend.refresh = func(func(string)) ([]tui.CatalogRefresh, error) { return []tui.CatalogRefresh{refresh}, nil }
			model := loadModel(t, backend)
			model, _ = model.Update(tea.WindowSizeMsg{Width: 80, Height: 60})
			model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Text: "c"}))
			model = runModelCommand(t, model, command)
			view := ansi.Strip(model.View().Content)
			for _, line := range strings.Split(view, "\n") {
				if width := ansi.StringWidth(line); width > 80 {
					t.Fatalf("%s %d-cell header line width = %d:\n%s", severity, headerWidth, width, view)
				}
			}
			header := regexp.QuoteMeta(severity) + ` (…/)?n+…? *│`
			if headerWidth <= panelText {
				header = regexp.QuoteMeta(severity+" "+repository) + ` *│`
			}
			if !regexp.MustCompile(header).MatchString(view) {
				t.Fatalf("%s %d-cell header is not whole on one panel line:\n%s", severity, headerWidth, view)
			}
		}
	}
}

func TestCatalogRefreshDistinguishesAnUnchangedSelection(t *testing.T) {
	kept, selected := strings.Repeat("a", 40), strings.Repeat("b", 40)
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy"},
		Catalogs: []tui.Catalog{
			{Repository: officialCatalog, Trust: "attested", SnapshotID: kept, Packs: 1},
			{Repository: acmeCatalog, Trust: "attested", SnapshotID: selected, Packs: 1},
		},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{{ID: "fixture", Version: "1.0.0", Catalog: officialCatalog}}},
	}}
	backend.refresh = func(func(string)) ([]tui.CatalogRefresh, error) {
		return []tui.CatalogRefresh{{Repository: officialCatalog, SnapshotID: kept}, {Repository: acmeCatalog, SnapshotID: selected, Changed: true}}, nil
	}
	model := loadModel(t, backend)
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Text: "c"}))
	model = runModelCommand(t, model, command)
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Catalog refresh succeeded", "[OK] " + officialCatalog, "  unchanged at Catalog Snapshot " + kept, "[OK] " + acmeCatalog, "  selected Catalog Snapshot " + selected} {
		if !strings.Contains(view, want) {
			t.Fatalf("catalog refresh result missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "selected Catalog Snapshot "+kept) {
		t.Fatalf("catalog refresh result reports the unchanged selection as selected:\n%s", view)
	}
}

func TestPartialCatalogRefreshReportsEachCatalogAndKeepsFailedSelection(t *testing.T) {
	previous, failed := strings.Repeat("a", 40), strings.Repeat("c", 40)
	refreshed := strings.Repeat("b", 40)
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy"},
		Catalogs: []tui.Catalog{
			{Repository: officialCatalog, Trust: "attested", SnapshotID: previous, Packs: 1},
			{Repository: acmeCatalog, Trust: "attested", SnapshotID: failed, Packs: 1},
		},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{{ID: "acme", Version: "1.0.0", Catalog: acmeCatalog}}},
	}}
	backend.refresh = func(func(string)) ([]tui.CatalogRefresh, error) {
		backend.dashboard.Catalogs[0].SnapshotID = refreshed
		return []tui.CatalogRefresh{
			{Repository: officialCatalog, SnapshotID: refreshed, Changed: true},
			{Repository: acmeCatalog, SnapshotID: failed, Err: errors.New("latest release of acme/packs returned HTTP 500")},
		}, nil
	}

	model := loadModel(t, backend)
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Text: "c"}))
	model = runModelCommand(t, model, command)
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{
		"[WARN] partial",
		"Catalog refresh failed for 1 of 2 catalogs",
		"[OK] " + officialCatalog,
		"  selected Catalog Snapshot " + refreshed,
		"[FAIL] " + acmeCatalog,
		"  failed and keeps Catalog Snapshot " + failed,
		"latest release of acme/packs returned HTTP 500",
		"Enter retry",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("partial refresh result missing %q:\n%s", want, view)
		}
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	view = ansi.Strip(model.View().Content)
	assertCatalogRow(t, view, officialCatalog, "attested", refreshed)
	assertCatalogRow(t, view, acmeCatalog, "attested", failed)

	model, command = model.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Text: "c"}))
	model = runModelCommand(t, model, command)
	model, command = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	runModelCommand(t, model, command)
	if backend.refreshes != 3 {
		t.Fatalf("catalog refresh calls after retry = %d, want 3", backend.refreshes)
	}
}

func TestFailedCatalogRefreshRetainsPreviousCatalogAndExplainsRecovery(t *testing.T) {
	snapshotID := strings.Repeat("d", 40)
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health:   tui.Health{Status: "healthy"},
		Catalogs: []tui.Catalog{{Repository: officialCatalog, Trust: "attested", SnapshotID: snapshotID, Packs: 1}},
		Global:   tui.Scope{Available: true, Packs: []tui.Pack{{ID: "argote", Version: "1.0.0", Surfaces: []string{"agents"}}}},
	}}
	backend.refresh = func(func(string)) ([]tui.CatalogRefresh, error) {
		return []tui.CatalogRefresh{{Repository: officialCatalog, SnapshotID: snapshotID, Err: errors.New("Catalog Snapshot requires Packy engine 2; update Packy and retry catalog refresh")}}, nil
	}

	model := loadModel(t, backend)
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Text: "c"}))
	model = runModelCommand(t, model, command)
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"[FAIL] failed", "Catalog refresh failed for 1 of 1 catalogs", "requires Packy engine 2", "keeps Catalog Snapshot " + snapshotID} {
		if !strings.Contains(view, want) {
			t.Fatalf("failed refresh missing %q:\n%s", want, view)
		}
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: '?', Text: "?"}))
	view = ansi.Strip(model.View().Content)
	if !strings.Contains(view, snapshotID) || !strings.Contains(view, "argote") {
		t.Fatalf("failed refresh did not retain prior catalog:\n%s", view)
	}
}

func assertCatalogRow(t *testing.T, view, repository, trust, snapshot string) {
	t.Helper()
	row := regexp.MustCompile("(?m)^[│ ]*" + regexp.QuoteMeta(repository) + " +" + trust + " +" + snapshot + "[│ ]*$")
	if !row.MatchString(view) {
		t.Fatalf("dashboard has no catalog row %s %s %s:\n%s", repository, trust, snapshot, view)
	}
}

func (b *fakeBackend) Preview(ctx context.Context, request tui.PreviewRequest) (tui.Preview, error) {
	b.previewRequests = append(b.previewRequests, request)
	b.previewContexts = append(b.previewContexts, ctx)
	if b.previewFor != nil {
		return b.previewFor(request)
	}
	return b.preview, b.previewErr
}

func (b *fakeBackend) Apply(_ context.Context, request tui.ApplyRequest, progress func(tui.ApplyProgress)) (tui.ApplyResult, error) {
	b.applyRequests = append(b.applyRequests, request)
	if b.applyFor != nil {
		return b.applyFor(request, progress)
	}
	if b.apply != nil {
		return b.apply(progress)
	}
	return b.applyResult, b.applyErr
}

func TestProjectInstallResultSeparatesAndOffersPersonalActivation(t *testing.T) {
	project := tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
		ID: "argote", Version: "1.0.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}},
		SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
	}}}
	backend := &fakeBackend{dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: project}}
	backend.previewFor = func(request tui.PreviewRequest) (tui.Preview, error) {
		switch request.Operation {
		case "install":
			return tui.Preview{ID: "install-1", Digest: "install-1", Operation: "install", Disposition: "previewable", PackID: "argote", PackVersion: "1.0.0", Surface: "agents", Scope: "project", Phases: []tui.PreviewPhase{{Kind: "project-install", ApprovalRequired: true}}}, nil
		case "activate":
			return tui.Preview{ID: "activation-1", Digest: "activation-1", Operation: "activate", Disposition: "previewable", PackID: "argote", PackVersion: "1.0.0", Surface: "agents", Scope: "project", Phases: []tui.PreviewPhase{{Kind: "trust", ApprovalRequired: true}}}, nil
		default:
			return tui.Preview{}, errors.New("unexpected operation")
		}
	}
	backend.applyFor = func(request tui.ApplyRequest, _ func(tui.ApplyProgress)) (tui.ApplyResult, error) {
		if request.Preview.Operation == "install" {
			return tui.ApplyResult{Stage: "verification", Verified: true, Summary: "Installed argote in the current project", FollowUpOperation: "activate"}, nil
		}
		return tui.ApplyResult{Stage: "verification", Verified: true, Summary: "Personally activated argote for the current project"}, nil
	}

	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelCommand(t, model, command)
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Project installation succeeded", "Installed argote in the current project", "Personal runtime activation: not yet activated", "Enter preview personal project activation"} {
		if !strings.Contains(view, want) {
			t.Fatalf("project installation result missing %q:\n%s", want, view)
		}
	}

	installOnly, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	if command != nil || len(backend.previewRequests) != 1 || len(backend.applyRequests) != 1 {
		t.Fatalf("leaving the Pack installed produced another operation: previews=%#v applies=%#v", backend.previewRequests, backend.applyRequests)
	}
	if view := ansi.Strip(installOnly.(tui.Model).View().Content); !strings.Contains(view, "Current project") {
		t.Fatalf("install-only path did not return to fresh project status:\n%s", view)
	}

	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 2 || backend.previewRequests[1].Operation != "activate" || backend.previewRequests[1].Scope != "project" {
		t.Fatalf("personal activation did not create its own preview: %#v", backend.previewRequests)
	}
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "activate argote") || !strings.Contains(view, "activation-1") {
		t.Fatalf("personal activation preview is not distinct:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, command = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelCommand(t, model, command)
	view = ansi.Strip(model.View().Content)
	if !strings.Contains(view, "Personal project activation succeeded") || len(backend.applyRequests) != 2 || backend.applyRequests[1].Preview.ID != "activation-1" {
		t.Fatalf("personal activation did not use its own consent and Apply:\n%s\nrequests=%#v", view, backend.applyRequests)
	}
}

func TestExistingProjectInstallationOffersFreshPersonalActivationWithoutReinstalling(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
			ID: "engram", Version: "1.0.1", SurfaceStatuses: []tui.SurfaceStatus{
				{Name: "agents", Supported: true},
				{Name: "claude", Supported: true, Installation: "installed", Runtime: "pending"},
			},
		}}}},
		preview: tui.Preview{ID: "activation-fresh", Digest: "activation-fresh", Operation: "activate", Disposition: "previewable", PackID: "engram", PackVersion: "1.0.1", Surface: "claude", Scope: "project", Phases: []tui.PreviewPhase{{Kind: "mcp", ApprovalRequired: true}}},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'i', Text: "i"}))
	for _, want := range []string{"Project installation: installed", "Personal runtime activation: pending", "Enter choose project lifecycle action"} {
		if view := ansi.Strip(model.View().Content); !strings.Contains(view, want) {
			t.Fatalf("existing installation detail missing %q:\n%s", want, view)
		}
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Configure project resources · selected") || !strings.Contains(view, "Activate for me") || !strings.Contains(view, "Uninstall") {
		t.Fatalf("installed pending project actions are incomplete:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 1 || backend.previewRequests[0].Operation != "activate" || backend.previewRequests[0].Surface != "claude" || backend.previewRequests[0].Selection.Mode != "" {
		t.Fatalf("existing installation did not request fresh personal activation: %#v", backend.previewRequests)
	}
	if view := ansi.Strip(model.View().Content); strings.Contains(view, "install engram") || !strings.Contains(view, "activate engram") {
		t.Fatalf("existing installation was routed through the wrong lifecycle:\n%s", view)
	}
}

func TestProjectStatusOffersOnlyApplicableUpdatePersonalDeactivationAndUninstall(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
			ID: "argote", Version: "2.0.0", SurfaceStatuses: []tui.SurfaceStatus{{
				Name: "agents", Supported: true, Installation: "installed", Runtime: "active", UpdateAvailable: true,
			}},
		}}}},
		preview: tui.Preview{ID: "project-update", Digest: "project-update", Operation: "update", Disposition: "previewable", PackID: "argote", PackVersion: "2.0.0", Scope: "project", ProjectRoot: "/workspace/project", Phases: []tui.PreviewPhase{{Kind: "project-update", ApprovalRequired: true}}},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))

	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Choose project lifecycle action", "Configure project resources · selected", "Update", "Deactivate for me", "Uninstall"} {
		if !strings.Contains(view, want) {
			t.Fatalf("project action menu missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Activate") || strings.Contains(view, "Install") {
		t.Fatalf("installed active project Pack offered an inapplicable action:\n%s", view)
	}

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 1 {
		t.Fatalf("project update preview requests = %d, want 1", len(backend.previewRequests))
	}
	request := backend.previewRequests[0]
	if request.Operation != "update" || request.Surface != "agents" || request.Scope != "project" || request.ProjectRoot != "/workspace/project" || request.Selection.Mode != "" {
		t.Fatalf("project update preview request = %#v", request)
	}
}

func TestProjectStatusNeverOffersUninstallForAnAbsentPack(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
			ID: "argote", Version: "2.0.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Installation: "absent"}},
		}}}},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'i', Text: "i"}))
	view := ansi.Strip(model.View().Content)
	if strings.Contains(view, "uninstall") || !strings.Contains(view, "Enter select resources for project installation") {
		t.Fatalf("absent project Pack exposed uninstall:\n%s", view)
	}
}

func TestProjectUninstallRequiresFocusedDestructiveApprovalAndCancellationIsSafe(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
			ID: "argote", Version: "2.0.0", SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Installation: "installed", Runtime: "pending"}},
		}}}},
		preview: tui.Preview{
			ID: "uninstall-exact", Digest: "uninstall-exact", Operation: "uninstall", Disposition: "previewable", PackID: "argote", PackVersion: "2.0.0", Surface: "agents", Scope: "project", ProjectRoot: "/workspace/project",
			Effects: []tui.PreviewEffect{{Kind: "owned-projection", Target: ".agents/skills/review/SKILL.md", Description: "remove exact owned projection"}, {Kind: "project-manifest", Target: "packy.json", Description: "remove Pack intent"}, {Kind: "project-lock", Target: "packy.lock.json", Description: "remove installed receipt"}},
			Diff:    tui.PreviewDiff{Removed: []string{".agents/skills/review/SKILL.md", "packy.json", "packy.lock.json"}},
			Phases:  []tui.PreviewPhase{{Kind: "destructive-cleanup", ApprovalRequired: true, Actions: []string{"remove .agents/skills/review/SKILL.md", "remove packy.json", "remove packy.lock.json"}}},
		},
		applyResult: tui.ApplyResult{Stage: "verification", Verified: true, Summary: "Uninstalled argote from the current project"},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 1 || backend.previewRequests[0].Operation != "uninstall" || backend.previewRequests[0].Selection.Mode != "" {
		t.Fatalf("project uninstall preview request = %#v", backend.previewRequests)
	}
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"uninstall argote", ".agents/skills/review/SKILL.md", "packy.json", "packy.lock.json"} {
		if !strings.Contains(view, want) {
			t.Fatalf("project uninstall preview missing %q:\n%s", want, view)
		}
	}

	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: 'u', Text: "u"}))
	if command != nil || len(backend.applyRequests) != 0 {
		t.Fatalf("global one-key shortcut applied uninstall: command=%v applies=%#v", command != nil, backend.applyRequests)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view = ansi.Strip(model.View().Content)
	for _, want := range []string{"Destructive cleanup confirmation", "Exact paths and effects", "Cancel ] · selected"} {
		if !strings.Contains(view, want) {
			t.Fatalf("project uninstall consent missing %q:\n%s", want, view)
		}
	}
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.applyRequests) != 0 || backend.loads != 2 {
		t.Fatalf("cancelled uninstall produced effects or skipped reload: applies=%#v loads=%d", backend.applyRequests, backend.loads)
	}

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, command = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelCommand(t, model, command)
	view = ansi.Strip(model.View().Content)
	if !strings.Contains(view, "Project uninstall succeeded") || !strings.Contains(view, "Fresh Pack status reloaded") || len(backend.applyRequests) != 1 {
		t.Fatalf("approved project uninstall did not report verified completion:\n%s\nrequests=%#v", view, backend.applyRequests)
	}
}

func TestProjectUninstallPartialFailureReportsDriftPendingEffectsAndOnlyVerifiedRollback(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
			ID: "argote", Version: "2.0.0", SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Installation: "installed", Runtime: "pending", Drift: 1}},
		}}}},
		preview:     tui.Preview{ID: "uninstall-partial", Digest: "uninstall-partial", Operation: "uninstall", Disposition: "previewable", PackID: "argote", PackVersion: "2.0.0", Surface: "agents", Scope: "project", ProjectRoot: "/workspace/project", Phases: []tui.PreviewPhase{{Kind: "destructive-cleanup", ApprovalRequired: true, Actions: []string{"remove packy.lock.json"}}}},
		applyResult: tui.ApplyResult{Stage: "verification", Summary: "Project Pack uninstalled with pending personal effects", PendingActions: []string{"Personal runtime still requires deactivation"}, RollbackVerified: true},
		applyErr:    errors.New("remaining owned projection drift requires recovery"),
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelCommand(t, model, command)
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Project uninstall failed", "remaining owned projection drift", "Personal runtime still requires deactivation", "Rollback: verified by the domain owner", "Enter create fresh preview"} {
		if !strings.Contains(view, want) {
			t.Fatalf("partial uninstall result missing %q:\n%s", want, view)
		}
	}

	backend.applyResult.RollbackVerified = false
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, command = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelCommand(t, model, command)
	if view := strings.ToLower(ansi.Strip(model.View().Content)); strings.Contains(view, "rollback") {
		t.Fatalf("unverified rollback was reported:\n%s", view)
	}
}

func TestProjectStatusOmitsNoOpUpdateAndRequiresDestructiveConsentForPersonalDeactivation(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
			ID: "engram", Version: "1.0.1", SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Installation: "installed", Runtime: "active"}},
		}}}},
		preview: tui.Preview{
			ID: "personal-deactivation", Digest: "personal-deactivation", Operation: "deactivate", Disposition: "previewable", PackID: "engram", PackVersion: "1.0.1", Surface: "agents", Scope: "project", ProjectRoot: "/workspace/project",
			Effects: []tui.PreviewEffect{{Kind: "personal-runtime", Target: "<agents-home>/config.toml", Description: "remove project trust"}}, Diff: tui.PreviewDiff{Removed: []string{"<agents-home>/config.toml"}},
			Phases: []tui.PreviewPhase{{Kind: "destructive-cleanup", ApprovalRequired: true, Actions: []string{"remove exact personal project trust contribution"}}},
		},
		applyResult: tui.ApplyResult{Stage: "verification", Verified: true, Summary: "Personally deactivated engram for the current project"},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: 'i', Text: "i"}))
	view := ansi.Strip(model.View().Content)
	if strings.Contains(view, "preview project update") || !strings.Contains(view, "Enter choose project lifecycle action") {
		t.Fatalf("catalog-current active project status exposed the wrong action:\n%s", view)
	}

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Configure project resources · selected") || !strings.Contains(view, "Deactivate for me") || !strings.Contains(view, "Uninstall") {
		t.Fatalf("installed active project actions are incomplete:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 1 || backend.previewRequests[0].Operation != "deactivate" || backend.previewRequests[0].Selection.Mode != "" {
		t.Fatalf("personal project deactivation preview request = %#v", backend.previewRequests)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view = ansi.Strip(model.View().Content)
	for _, want := range []string{"Destructive cleanup confirmation", "remove exact personal project trust contribution", "Cancel ] · selected"} {
		if !strings.Contains(view, want) {
			t.Fatalf("personal project deactivation consent missing %q:\n%s", want, view)
		}
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelCommand(t, model, command)
	view = ansi.Strip(model.View().Content)
	if !strings.Contains(view, "Personal project deactivation succeeded") || len(backend.applyRequests) != 1 || !slices.Equal(backend.applyRequests[0].ApprovedPhases, []string{"destructive-cleanup"}) {
		t.Fatalf("personal project deactivation did not use exact destructive consent:\n%s\nrequests=%#v", view, backend.applyRequests)
	}
}

func TestCancellingProjectConsentReloadsStatusWithoutInferringRollback(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
			ID: "argote", Version: "1.0.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}}},
		preview: tui.Preview{ID: "install-cancel", Digest: "install-cancel", Operation: "install", Disposition: "previewable", PackID: "argote", PackVersion: "1.0.0", Surface: "agents", Scope: "project", Phases: []tui.PreviewPhase{{Kind: "project-install", ApprovalRequired: true}}},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	view := strings.ToLower(ansi.Strip(model.View().Content))
	if backend.loads != 2 || len(backend.applyRequests) != 0 || !strings.Contains(view, "current project") {
		t.Fatalf("project cancellation did not reload fresh status: loads=%d applies=%#v\n%s", backend.loads, backend.applyRequests, view)
	}
	if strings.Contains(view, "rollback") || strings.Contains(view, "rolled back") {
		t.Fatalf("project cancellation inferred unverified rollback:\n%s", view)
	}
}

func TestFailedProjectApplyReloadsStatusWithoutClaimingRollback(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
			ID: "argote", Version: "1.0.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}}},
		preview:     tui.Preview{ID: "install-fail", Digest: "install-fail", Operation: "install", Disposition: "previewable", PackID: "argote", PackVersion: "1.0.0", Surface: "agents", Scope: "project", ProjectRoot: "/workspace/project", Phases: []tui.PreviewPhase{{Kind: "project-install", ApprovalRequired: true}}},
		applyResult: tui.ApplyResult{Stage: "apply", Verified: false, Summary: "Project installation stopped before verification"},
		applyErr:    errors.New("projection write failed"),
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view := strings.ToLower(ansi.Strip(model.View().Content))
	for _, want := range []string{"project installation failed", "projection write failed", "fresh pack status reloaded", "enter create fresh preview"} {
		if !strings.Contains(view, want) {
			t.Fatalf("failed project result missing %q:\n%s", want, view)
		}
	}
	if backend.loads != 2 || strings.Contains(view, "rollback") || strings.Contains(view, "rolled back") {
		t.Fatalf("failed project Apply did not rely on fresh status: loads=%d\n%s", backend.loads, view)
	}
}

func TestFailedProjectUpdateReloadsStatusAndRequiresANewPreview(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
			ID: "argote", Version: "2.0.0", SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Installation: "installed", Runtime: "active", UpdateAvailable: true}},
		}}}},
		preview:     tui.Preview{ID: "project-update-fail", Digest: "project-update-fail", Operation: "update", Disposition: "previewable", PackID: "argote", PackVersion: "2.0.0", Scope: "project", ProjectRoot: "/workspace/project", Phases: []tui.PreviewPhase{{Kind: "project-update", ApprovalRequired: true}}},
		applyResult: tui.ApplyResult{Stage: "apply", Verified: false, Summary: "Project update stopped before verification"},
		applyErr:    errors.New("second projection write failed after the first effect"),
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelCommand(t, model, command)

	view := strings.ToLower(ansi.Strip(model.View().Content))
	for _, want := range []string{"project update failed", "second projection write failed after the first effect", "fresh pack status reloaded", "enter create fresh preview"} {
		if !strings.Contains(view, want) {
			t.Fatalf("failed project update missing %q:\n%s", want, view)
		}
	}
	if backend.loads != 2 || len(backend.applyRequests) != 1 {
		t.Fatalf("failed project update did not reload exactly once: loads=%d applies=%#v", backend.loads, backend.applyRequests)
	}
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 2 || backend.previewRequests[1].Operation != "update" {
		t.Fatalf("failed project update reused its old preview: %#v", backend.previewRequests)
	}
}

func TestGlobalLifecycleOffersOnlyApplicableActionsAndRequestsTheChosenOperation(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "2.0.0", Resources: []tui.Resource{
				{Identity: "skill:review", Role: "root"},
				{Identity: "skill:tdd", Role: "root"},
			}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Active: true, UpdateAvailable: true}},
		}}}},
		preview: tui.Preview{ID: "update-1", Digest: "digest-1", Operation: "update", Disposition: "applicable", PackID: "argote", PackVersion: "2.0.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"}, Phases: []tui.PreviewPhase{{Kind: "reversible-local", ApprovalRequired: true}}},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Choose lifecycle action", "Configure resources · selected", "Update", "Deactivate"} {
		if !strings.Contains(view, want) {
			t.Fatalf("active status action menu missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Activate") {
		t.Fatalf("active Pack offered activation:\n%s", view)
	}

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 1 || backend.previewRequests[0].Operation != "update" || backend.previewRequests[0].Selection.Mode != "" {
		t.Fatalf("update preview request = %#v", backend.previewRequests)
	}

	backend.preview.Operation = "deactivate"
	backend.previewRequests = nil
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 1 || backend.previewRequests[0].Operation != "deactivate" || backend.previewRequests[0].Selection.Mode != "all" {
		t.Fatalf("complete deactivation request = %#v", backend.previewRequests)
	}
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Immutable lifecycle preview") || !strings.Contains(view, "deactivate argote") || len(backend.applyRequests) != 0 {
		t.Fatalf("whole deactivation did not reach its read-only preview:\n%s", view)
	}
}

func TestChangingFromAnInactiveToActiveSurfaceRevealsItsLifecycleActions(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
		ID: "argote", Version: "2.0.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{
			{Name: "agents", Supported: true},
			{Name: "claude", Supported: true, Active: true, UpdateAvailable: true},
		},
	}}}}}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Select Pack resources") || !strings.Contains(view, "agents") {
		t.Fatalf("inactive default surface did not offer activation selection:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Choose lifecycle action", "claude", "Configure resources · selected", "Update", "Deactivate"} {
		if !strings.Contains(view, want) {
			t.Fatalf("active alternate surface missing %q:\n%s", want, view)
		}
	}
}

func TestGlobalStatusOmitsNoOpUpdateAndConfigurationRequestsDesiredRoots(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.0.0", Resources: []tui.Resource{
				{Identity: "skill:review", Role: "root"},
				{Identity: "skill:tdd", Role: "root"},
			}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Active: true, Selection: tui.Selection{Mode: "all"}}},
		}}}},
		preview: tui.Preview{ID: "configure-1", Digest: "digest-1", Operation: "update", Disposition: "applicable", PackID: "argote", PackVersion: "1.0.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "custom", Roots: []string{"skill:tdd"}}, Phases: []tui.PreviewPhase{{Kind: "destructive-cleanup", ApprovalRequired: true}}},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view := ansi.Strip(model.View().Content)
	if strings.Contains(view, "Update") || !strings.Contains(view, "Configure resources · selected") {
		t.Fatalf("no-op status exposed the wrong actions:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Text: " ", Code: ' '}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 1 {
		t.Fatalf("configuration previews = %d, want 1", len(backend.previewRequests))
	}
	request := backend.previewRequests[0]
	if request.Operation != "configure" || request.Selection.Mode != "custom" || !slices.Equal(request.Selection.Roots, []string{"skill:tdd"}) {
		t.Fatalf("resource configuration request = %#v", request)
	}
}

func TestUpdateUsesSharedConsentApplyResultAndFreshReloadFlow(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "2.0.0", SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Active: true, UpdateAvailable: true}},
		}}}},
		preview:     tui.Preview{ID: "update-2", Digest: "digest-2", Operation: "update", Disposition: "applicable", PackID: "argote", PackVersion: "2.0.0", Surface: "agents", Scope: "global", Phases: []tui.PreviewPhase{{Kind: "reversible-local", ApprovalRequired: true, Actions: []string{"replace owned projection"}}}, Diff: tui.PreviewDiff{Changed: []string{"$HOME/.agents/AGENTS.md"}}},
		applyResult: tui.ApplyResult{Stage: "verification", Verified: true, Summary: "Updated argote on agents"},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Changed: $HOME/.agents/AGENTS.md") || !strings.Contains(view, "Enter continue to consent") {
		t.Fatalf("update preview did not expose changed projections or continuation:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if command == nil {
		t.Fatal("approved update did not enter Apply")
	}
	model = runModelCommand(t, model, command)
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Update succeeded", "Verification: verified", "Updated argote on agents", "Fresh Pack status reloaded"} {
		if !strings.Contains(view, want) {
			t.Fatalf("shared update result missing %q:\n%s", want, view)
		}
	}
	if len(backend.applyRequests) != 1 || backend.applyRequests[0].Preview.Operation != "update" {
		t.Fatalf("update Apply request = %#v", backend.applyRequests)
	}
}

func TestDeactivationRefusalHasNoEffectsAndFailedUpdateRequiresFreshPreview(t *testing.T) {
	deactivate := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.0.0", SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Active: true}},
		}}}},
		preview: tui.Preview{ID: "deactivate-refused", Digest: "digest", Operation: "deactivate", Disposition: "applicable", PackID: "argote", PackVersion: "1.0.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"}, Phases: []tui.PreviewPhase{{Kind: "destructive-cleanup", ApprovalRequired: true, Actions: []string{"remove owned projection"}}}},
	}
	model := loadModel(t, deactivate)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if command != nil || len(deactivate.applyRequests) != 0 || !strings.Contains(ansi.Strip(model.View().Content), "Immutable lifecycle preview") {
		t.Fatalf("deactivation refusal produced effects: command=%v applies=%d", command != nil, len(deactivate.applyRequests))
	}

	update := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "2.0.0", SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Active: true, UpdateAvailable: true}},
		}}}},
		preview:  tui.Preview{ID: "update-failed", Digest: "digest", Operation: "update", Disposition: "applicable", PackID: "argote", PackVersion: "2.0.0", Surface: "agents", Scope: "global", Phases: []tui.PreviewPhase{{Kind: "reversible-local", ApprovalRequired: true}}},
		applyErr: errors.New("write failed"), applyResult: tui.ApplyResult{Stage: "apply", Verified: false},
	}
	model = loadModel(t, update)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, command = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelCommand(t, model, command)
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Update failed") || !strings.Contains(view, "Enter create fresh preview") {
		t.Fatalf("failed update did not require a fresh preview:\n%s", view)
	}
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(update.previewRequests) != 2 || update.previewRequests[1].Operation != "update" {
		t.Fatalf("failed update reused its preview: %#v", update.previewRequests)
	}
}

func TestApplicableActivationRequestsOnlyItsRequiredConsentClassesAndCanCancel(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.2.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}}},
		preview: tui.Preview{ID: "plan-1", Digest: "digest-1", Operation: "activate", Disposition: "applicable", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"}, Phases: []tui.PreviewPhase{
			{Kind: "reversible-local", ApprovalRequired: true, Actions: []string{"write AGENTS.md"}},
			{Kind: "host-follow-up", ApprovalRequired: false, Actions: []string{"restart Agents"}},
			{Kind: "executable-external", ApprovalRequired: true, Actions: []string{"install Engram"}},
		}},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))

	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if command != nil {
		t.Fatal("opening consent unexpectedly scheduled Apply")
	}
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Consent 1 of 2", "reversible-local", "write AGENTS.md", "Approve", "Cancel"} {
		if !strings.Contains(view, want) {
			t.Fatalf("consent screen missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "host-follow-up") || len(backend.applyRequests) != 0 {
		t.Fatalf("consent included a non-required class or applied early:\n%s", view)
	}

	model, command = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	if command != nil || len(backend.applyRequests) != 0 {
		t.Fatalf("canceling consent produced an effect: command=%v applies=%d", command != nil, len(backend.applyRequests))
	}
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Immutable lifecycle preview") || !strings.Contains(view, "plan-1") {
		t.Fatalf("cancel did not return to the exact preview:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, quit := model.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
	if quit == nil || len(backend.applyRequests) != 0 {
		t.Fatalf("quit during consent was ignored or applied effects: quit=%v applies=%d", quit != nil, len(backend.applyRequests))
	}
}

func TestDestructiveConsentDefaultsToCancelAndApprovesTheExactRequiredCombination(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.2.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}}},
		preview: tui.Preview{ID: "plan-2", Digest: "digest-2", Operation: "activate", Disposition: "applicable", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"}, Phases: []tui.PreviewPhase{
			{Kind: "reversible-local", ApprovalRequired: true, Actions: []string{"write $HOME/.agents/AGENTS.md"}},
			{Kind: "destructive-cleanup", ApprovalRequired: true, Actions: []string{"remove $HOME/.agents/skills/retired"}},
		}},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))

	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Destructive cleanup confirmation", "Consent 2 of 2", "destructive-cleanup", "Exact paths and effects", "Removal cannot be interrupted after Apply starts", "remove $HOME/.agents/skills/retired", "Cancel", "selected"} {
		if !strings.Contains(view, want) {
			t.Fatalf("destructive consent missing %q:\n%s", want, view)
		}
	}
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if command != nil || len(backend.applyRequests) != 0 || !strings.Contains(ansi.Strip(model.View().Content), "Immutable lifecycle preview") {
		t.Fatalf("default destructive choice did not cancel safely: command=%v applies=%d", command != nil, len(backend.applyRequests))
	}

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, command = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if command == nil {
		t.Fatal("approving every required class did not schedule Apply")
	}
	model = runModelCommand(t, model, command)
	if len(backend.applyRequests) != 1 || !slices.Equal(backend.applyRequests[0].ApprovedPhases, []string{"reversible-local", "destructive-cleanup"}) {
		t.Fatalf("Apply approvals = %#v, want exact required combination", backend.applyRequests)
	}
}

func TestApplyElapsedTimeComesFromTheInjectedClock(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.2.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}}},
		preview: tui.Preview{ID: "plan-3", Digest: "digest-3", Operation: "activate", Disposition: "applicable", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"}, Phases: []tui.PreviewPhase{{Kind: "reversible-local", ApprovalRequired: true}}},
	}
	now := fixedClock()
	model := tea.Model(tui.NewModel(backend, func() time.Time { return now }))
	model, _ = model.Update(model.Init()())
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, applyCommand := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if applyCommand == nil {
		t.Fatal("approved activation did not schedule Apply")
	}
	now = now.Add(3*time.Second + 400*time.Millisecond)
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "revalidation · elapsed 3s") {
		t.Fatalf("active Apply does not show the injected-clock elapsed time:\n%s", view)
	}
}

func TestApplyShowsKnownProgressAndReloadsFreshStatusIntoItsResult(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.2.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}}},
		preview: tui.Preview{ID: "plan-3", Digest: "digest-3", Operation: "activate", Disposition: "applicable", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"}, Phases: []tui.PreviewPhase{{Kind: "reversible-local", ApprovalRequired: true}}},
	}
	backend.apply = func(progress func(tui.ApplyProgress)) (tui.ApplyResult, error) {
		progress(tui.ApplyProgress{Phase: "reversible-local"})
		backend.dashboard.Global.Packs[0].SurfaceStatuses[0].Configured = "yes"
		return tui.ApplyResult{Stage: "verification", Verified: true, Summary: "Activated argote on Agents", Details: []string{"3 projections owned"}}, nil
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, applyCommand := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if applyCommand == nil {
		t.Fatal("approved activation did not schedule Apply")
	}
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Apply in progress", "revalidation", "elapsed 0s"} {
		if !strings.Contains(view, want) {
			t.Fatalf("active Apply missing %q:\n%s", want, view)
		}
	}
	model = runModelCommand(t, model, applyCommand)
	view = ansi.Strip(model.View().Content)
	for _, want := range []string{"Activation succeeded", "Stage: verification", "Verification: verified", "Activated argote on Agents", "Details collapsed · ? expand", "Fresh Pack status reloaded"} {
		if !strings.Contains(view, want) {
			t.Fatalf("activation result missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "3 projections owned") {
		t.Fatalf("result details were not initially collapsed:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Text: "?", Code: '?'}))
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Details expanded · ? collapse") || !strings.Contains(view, "3 projections owned") {
		t.Fatalf("result details did not expand:\n%s", view)
	}
	if backend.loads != 2 {
		t.Fatalf("loads = %d, want initial load plus post-result reload", backend.loads)
	}
}

func TestQuitDuringApplyIsVisibleThenCompletesAfterApplyAndFreshStatusReload(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.2.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}}},
		preview:     tui.Preview{ID: "plan-exit", Digest: "digest-exit", Operation: "activate", Disposition: "applicable", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"}, Phases: []tui.PreviewPhase{{Kind: "reversible-local", ApprovalRequired: true}}},
		applyResult: tui.ApplyResult{Stage: "verification", Verified: true},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, applyCommand := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, quit := model.Update(tea.KeyPressMsg(tea.Key{Code: 'c', Mod: tea.ModCtrl}))
	if quit != nil || !strings.Contains(ansi.Strip(model.View().Content), "Exit deferred until Apply returns") {
		t.Fatalf("ordinary quit was not visibly deferred: command=%v\n%s", quit != nil, ansi.Strip(model.View().Content))
	}
	_, exited := runModelCommandTrackingQuit(t, model, applyCommand)
	if !exited || backend.loads != 2 {
		t.Fatalf("deferred quit completed=%v after %d loads; want exit after fresh reload", exited, backend.loads)
	}
}

func TestApplyFailureReloadsStatusAndRetryCreatesANewPreview(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.2.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}}},
		preview:     tui.Preview{ID: "plan-failed", Digest: "digest-failed", Operation: "activate", Disposition: "applicable", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"}, Phases: []tui.PreviewPhase{{Kind: "reversible-local", ApprovalRequired: true}}},
		applyResult: tui.ApplyResult{Stage: "apply", Verified: false, Summary: "Activation stopped before verification", Details: []string{"projection write rejected"}},
		applyErr:    errors.New("permission denied"),
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Activation failed", "Stage: apply", "Verification: not verified", "permission denied", "Details collapsed · ? expand", "Fresh Pack status reloaded", "Enter create fresh preview"} {
		if !strings.Contains(view, want) {
			t.Fatalf("failed activation result missing %q:\n%s", want, view)
		}
	}

	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 2 || len(backend.applyRequests) != 1 {
		t.Fatalf("retry reused Apply instead of creating a fresh preview: previews=%d applies=%d", len(backend.previewRequests), len(backend.applyRequests))
	}
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Immutable lifecycle preview") || !strings.Contains(view, "plan-failed") {
		t.Fatalf("fresh retry did not return to preview review:\n%s", view)
	}
}

func TestActivationResultRemainsVisibleWhenFreshStatusReloadFails(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.2.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}}},
		preview:     tui.Preview{ID: "plan-4", Digest: "digest-4", Operation: "activate", Disposition: "applicable", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"}, Phases: []tui.PreviewPhase{{Kind: "reversible-local", ApprovalRequired: true}}},
		applyResult: tui.ApplyResult{Stage: "verification", Verified: true, Summary: "Activated argote on Agents"},
	}
	backend.apply = func(func(tui.ApplyProgress)) (tui.ApplyResult, error) {
		backend.err = errors.New("status unavailable")
		return backend.applyResult, nil
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Activation succeeded", "Activated argote on Agents", "Fresh Pack status reload failed: status unavailable"} {
		if !strings.Contains(view, want) {
			t.Fatalf("result with reload failure missing %q:\n%s", want, view)
		}
	}
}

func TestRunEntersAndRestoresAlternateScreen(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}}}
	input := bytes.NewBufferString("q")
	var output bytes.Buffer
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()

	if err := tui.Run(ctx, backend, fixedClock, input, &output); err != nil {
		t.Fatal(err)
	}
	for _, sequence := range []string{"\x1b[?1049h", "\x1b[?1049l"} {
		if !strings.Contains(output.String(), sequence) {
			t.Fatalf("terminal output missing alternate-screen sequence %q: %q", sequence, output.String())
		}
	}
}

func TestGlobalControlledRuntimeCheckRecordsPositiveResultAfterItsOwnPreview(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
		ID: "orchestrate", Version: "1.0.0", Resources: []tui.Resource{{Identity: "skill:orchestrate", Role: "root"}},
		SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Configured: "false", Usable: "true", ControlledCheckActionAvailable: true}},
	}}}}}
	backend.previewFor = func(request tui.PreviewRequest) (tui.Preview, error) {
		if request.Operation != "check" || request.Scope != "global" || request.Selection.Mode != "all" {
			return tui.Preview{}, errors.New("unexpected controlled-check preview request")
		}
		return tui.Preview{
			ID: "runtime-check-global", Digest: "runtime-check-global", Operation: "check", Disposition: "applicable",
			PackID: "orchestrate", PackVersion: "1.0.0", Surface: "agents", Scope: "global", Selection: request.Selection,
			ValidityIdentity: "projection-revision=7; adapter=agents-1; host=agents-2", ProjectionRevision: "revision-7", Instructions: []string{"Run the reviewed delegation workflow in Agents."},
			Phases: []tui.PreviewPhase{{Kind: "record-runtime-evidence", ApprovalRequired: true}},
		}, nil
	}
	backend.applyResult = tui.ApplyResult{Stage: "verification", Verified: true, Summary: "Recorded current positive runtime evidence"}

	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Immutable controlled runtime check", "Check instructions", "Projection revision: revision-7", "projection-revision=7", "Enter continue to consent"} {
		if !strings.Contains(view, want) {
			t.Fatalf("controlled-check preview missing %q:\n%s", want, view)
		}
	}

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Record controlled runtime check result") || !strings.Contains(view, "[ Positive ]") || !strings.Contains(view, "[ Negative ]") {
		t.Fatalf("controlled-check result choice is not explicit:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyUp}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelCommand(t, model, command)
	if len(backend.applyRequests) != 1 || backend.applyRequests[0].ControlledCheckResult != "positive" {
		t.Fatalf("controlled check Apply request = %#v, want positive result", backend.applyRequests)
	}
	if view := ansi.Strip(model.View().Content); !strings.Contains(view, "Controlled runtime check succeeded") {
		t.Fatalf("controlled-check result is not distinct from activation:\n%s", view)
	}
}

func TestProjectControlledRuntimeCheckRecordsNegativeResultAndCanBeCancelled(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
		ID: "orchestrate", Version: "1.0.0", Resources: []tui.Resource{{Identity: "skill:orchestrate", Role: "root"}},
		SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Installation: "installed", Configured: "false", Usable: "true", ControlledCheckActionAvailable: true}},
	}}}}}
	backend.preview = tui.Preview{ID: "runtime-check-project", Digest: "runtime-check-project", Operation: "check", Disposition: "previewable", PackID: "orchestrate", PackVersion: "1.0.0", Surface: "agents", Scope: "project", ProjectRoot: "/workspace/project", Selection: tui.Selection{Mode: "all"}, Instructions: []string{"Confirm the runtime behavior."}, Phases: []tui.PreviewPhase{{Kind: "record-runtime-evidence", ApprovalRequired: true}}}
	backend.applyResult = tui.ApplyResult{Stage: "verification", Verified: true}

	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 1 || backend.previewRequests[0].Operation != "check" || backend.previewRequests[0].Scope != "project" {
		t.Fatalf("project controlled-check preview request = %#v", backend.previewRequests)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
	if len(backend.applyRequests) != 0 || !strings.Contains(ansi.Strip(model.View().Content), "Immutable controlled runtime check") {
		t.Fatalf("cancelling the unselected check result applied evidence or left the preview")
	}

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model = runModelCommand(t, model, command)
	if len(backend.applyRequests) != 1 || backend.applyRequests[0].ControlledCheckResult != "negative" {
		t.Fatalf("controlled check Apply request = %#v, want negative result", backend.applyRequests)
	}
}

func TestDashboardNavigationKeyMapAndNarrowLayout(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "warnings", Passes: 2, Warnings: 1},
		Global: tui.Scope{Packs: []tui.Pack{
			{ID: "argote", Version: "1.2.0", Description: "Agent guidance"},
			{ID: "matty", Version: "1.0.0", Description: "Product review"},
		}},
		Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{ID: "matty", Version: "1.0.0"}}},
	}}
	model := tui.NewModel(backend, fixedClock)
	current, _ := model.Update(model.Init()())
	current, _ = current.Update(tea.WindowSizeMsg{Width: 64, Height: 30})

	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "j", Code: 'j'}))
	view := ansi.Strip(current.View().Content)
	if !strings.Contains(view, "› matty") || !strings.Contains(view, "Product review") {
		t.Fatalf("down navigation did not select the next Pack:\n%s", view)
	}
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: 'i', Text: "i"}))
	view = ansi.Strip(current.View().Content)
	for _, want := range []string{"Pack details", "Product review"} {
		if !strings.Contains(view, want) {
			t.Fatalf("Enter did not inspect the selected Pack; missing %q:\n%s", want, view)
		}
	}
	for _, line := range strings.Split(current.View().Content, "\n") {
		if width := ansi.StringWidth(line); width > 64 {
			t.Fatalf("narrow line width = %d, want <= 64: %q", width, ansi.Strip(line))
		}
	}

	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	view = ansi.Strip(current.View().Content)
	if !strings.Contains(view, "Current project · selected") || !strings.Contains(view, "/workspace/project") {
		t.Fatalf("tab did not select project scope:\n%s", view)
	}
	if strings.Contains(lineContaining(view, "Workstation"), "Current project") {
		t.Fatalf("narrow layout did not stack scopes:\n%s", view)
	}

	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "?", Code: '?'}))
	view = ansi.Strip(current.View().Content)
	help := strings.Join(strings.Fields(view), " ")
	for _, want := range []string{"j/k or arrows", "Tab/Shift+Tab", "Enter", "s health", "wheel or PgUp/PgDn", "Esc", "r reload", "q/Ctrl+C quit"} {
		if !strings.Contains(help, want) {
			t.Fatalf("expanded key help missing %q:\n%s", want, view)
		}
	}
}

func TestDashboardHealthDefaultsCompactAndTogglesDetails(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "warnings", Passes: 4, Warnings: 2, Checks: []tui.HealthCheck{
			{Name: "first-check", Severity: "WARN", Detail: strings.Repeat("wrapped health detail ", 20)},
			{Name: "second-check", Severity: "INFO", Detail: "runtime usability cannot be observed"},
		}},
		Global: tui.Scope{Packs: []tui.Pack{
			{ID: "argote", Version: "1.0.3", Description: "Agent guidance"},
			{ID: "matty", Version: "1.0.0", Description: "Product review"},
		}},
		Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{ID: "engram", Version: "3.3.1"}}},
	}}
	current := loadModel(t, backend)
	current, _ = current.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	compact := ansi.Strip(current.View().Content)
	for _, want := range []string{"System health", "4 passing", "2 warnings", "s details", "argote", "engram"} {
		if !strings.Contains(compact, want) {
			t.Fatalf("compact dashboard missing %q:\n%s", want, compact)
		}
	}
	if strings.Contains(compact, "first-check") {
		t.Fatalf("compact dashboard exposed health details:\n%s", compact)
	}
	current, _ = current.Update(tea.WindowSizeMsg{Width: 48, Height: 14})
	narrow := ansi.Strip(current.View().Content)
	if lines := strings.Count(narrow, "\n") + 1; lines > 14 {
		t.Fatalf("compact dashboard height = %d lines, want <= 14:\n%s", lines, narrow)
	}
	if !strings.Contains(narrow, "› argote") || strings.Contains(narrow, "first-check") {
		t.Fatalf("compact narrow dashboard did not keep the selected Pack visible:\n%s", narrow)
	}
	current, _ = current.Update(tea.WindowSizeMsg{Width: 100, Height: 30})

	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "j", Code: 'j'}))
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "s", Code: 's'}))
	expanded := ansi.Strip(current.View().Content)
	for _, want := range []string{"first-check", "second-check", "s collapse"} {
		if !strings.Contains(expanded, want) {
			t.Fatalf("expanded dashboard missing %q:\n%s", want, expanded)
		}
	}

	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "s", Code: 's'}))
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: 'i', Text: "i"}))
	detail := ansi.Strip(current.View().Content)
	if !strings.Contains(detail, "Product review") {
		t.Fatalf("health toggle changed selected Pack:\n%s", detail)
	}
}

func TestDashboardMouseWheelScrollsAndClamps(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "warnings", Warnings: 1, Checks: []tui.HealthCheck{{
			Name: "long-health-check", Severity: "WARN", Detail: strings.Repeat("wrapped health detail ", 30),
		}}},
		Global:  tui.Scope{Packs: []tui.Pack{{ID: "argote", Version: "1.0.3"}}},
		Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{ID: "engram", Version: "3.3.1"}}},
	}}
	current := loadModel(t, backend)
	current, _ = current.Update(tea.WindowSizeMsg{Width: 48, Height: 14})
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "s", Code: 's'}))

	if mode := current.View().MouseMode; mode != tea.MouseModeCellMotion {
		t.Fatalf("mouse mode = %v, want cell motion", mode)
	}
	initial := current.View().Content
	current, _ = current.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelRight}))
	if got := current.View().Content; got != initial {
		t.Fatalf("horizontal wheel changed dashboard:\n%s", ansi.Strip(got))
	}
	current, _ = current.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelDown}))
	if got := current.View().Content; got == initial {
		t.Fatal("wheel down did not scroll dashboard")
	}
	for range 100 {
		current, _ = current.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelDown}))
	}
	bottom := current.View().Content
	current, _ = current.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelDown}))
	if got := current.View().Content; got != bottom {
		t.Fatalf("wheel down did not clamp at bottom:\n%s", ansi.Strip(got))
	}
	current, _ = current.Update(tea.MouseWheelMsg(tea.Mouse{Button: tea.MouseWheelUp}))
	if got := current.View().Content; got == bottom {
		t.Fatal("wheel up did not move immediately from bottom")
	}
}

func TestDashboardPackNavigationRevealsSelection(t *testing.T) {
	globalPacks := make([]tui.Pack, 8)
	for index := range globalPacks {
		globalPacks[index] = tui.Pack{ID: fmt.Sprintf("pack-%02d", index+1), Version: "1.0.0"}
	}
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health:  tui.Health{Status: "healthy", Passes: 1},
		Global:  tui.Scope{Packs: globalPacks},
		Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{ID: "project-pack", Version: "1.0.0"}}},
	}}
	current := loadModel(t, backend)
	current, _ = current.Update(tea.WindowSizeMsg{Width: 48, Height: 14})

	for range 6 {
		current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "j", Code: 'j'}))
	}
	view := ansi.Strip(current.View().Content)
	if !strings.Contains(view, "› pack-07") {
		t.Fatalf("j navigation did not reveal selected Pack:\n%s", view)
	}

	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	view = ansi.Strip(current.View().Content)
	for _, want := range []string{"Current project · selected", "› project-pack"} {
		if !strings.Contains(view, want) {
			t.Fatalf("scope navigation did not reveal %q:\n%s", want, view)
		}
	}
}

func TestDashboardScrollRevealsPacksBelowWrappedHealth(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "warnings", Warnings: 1, Checks: []tui.HealthCheck{{
			Name:     "long-health-check",
			Severity: "INFO",
			Detail:   strings.Repeat("runtime and historical evidence is unavailable; ", 38),
		}}},
		Global:  tui.Scope{Available: true, Packs: []tui.Pack{{ID: "argote", Version: "1.0.3"}}},
		Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{ID: "engram", Version: "3.3.1"}}},
	}}
	current := loadModel(t, backend)
	current, _ = current.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "s", Code: 's'}))

	initial := ansi.Strip(current.View().Content)
	if lines := strings.Count(initial, "\n") + 1; lines > 30 {
		t.Fatalf("dashboard height = %d lines, want <= 30:\n%s", lines, initial)
	}
	if strings.Contains(initial, "argote") || strings.Contains(initial, "engram") {
		t.Fatalf("fixture did not place Pack scopes below wrapped health:\n%s", initial)
	}
	if !strings.Contains(strings.Join(strings.Fields(initial), " "), "Scroll for more") {
		t.Fatalf("clipped dashboard did not advertise scrolling:\n%s", initial)
	}

	seen := initial
	for range 3 {
		current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
		view := ansi.Strip(current.View().Content)
		if lines := strings.Count(view, "\n") + 1; lines > 30 {
			t.Fatalf("scrolled dashboard height = %d lines, want <= 30:\n%s", lines, view)
		}
		seen += "\n" + view
	}
	for _, want := range []string{"Workstation · global", "argote", "Current project", "engram", "↑/↓ select"} {
		if !strings.Contains(seen, want) {
			t.Fatalf("scrollable dashboard never exposed %q:\n%s", want, seen)
		}
	}
	for range 20 {
		current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
	}
	bottom := current.View().Content
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}))
	if current.View().Content == bottom {
		t.Fatal("PageUp did not move immediately after repeated PageDown at the bottom")
	}
	for range 20 {
		current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgUp}))
	}
	returned := ansi.Strip(current.View().Content)
	if !strings.Contains(returned, "System health") || strings.Contains(returned, "argote") {
		t.Fatalf("PageUp did not return to wrapped health at the top:\n%s", returned)
	}
}

func TestDashboardPagingKeepsPacksReachableWithWrappedFooter(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "warnings", Warnings: 1, Checks: []tui.HealthCheck{{
			Name: "long-health-check", Severity: "INFO", Detail: strings.Repeat("wrapped health detail ", 20),
		}}},
		Global:  tui.Scope{Available: true, Packs: []tui.Pack{{ID: "argote", Version: "1.0.3"}}},
		Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{ID: "engram", Version: "3.3.1"}}},
	}}
	current := loadModel(t, backend)
	current, _ = current.Update(tea.WindowSizeMsg{Width: 48, Height: 14})
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "s", Code: 's'}))
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "?", Code: '?'}))

	seen := ""
	for range 40 {
		view := ansi.Strip(current.View().Content)
		if lines := strings.Count(view, "\n") + 1; lines > 14 {
			t.Fatalf("narrow dashboard height = %d lines, want <= 14:\n%s", lines, view)
		}
		seen += "\n" + view
		previous := current.View().Content
		current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
		if current.View().Content == previous {
			break
		}
	}
	compactSeen := strings.Join(strings.Fields(seen), " ")
	for _, want := range []string{"Scroll for more", "wheel or PgUp/PgDn", "Workstation · global", "argote", "Current project", "engram", "q/Ctrl+C quit"} {
		if !strings.Contains(compactSeen, want) {
			t.Fatalf("narrow dashboard paging never exposed %q:\n%s", want, seen)
		}
	}
}

func TestCatalogCanBeFilteredAndOpensCompletePackDetail(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy"},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{
			{ID: "argote", Version: "1.2.0", Description: "Agent guidance"},
			{
				ID: "orchestrate", Version: "1.0.0", Description: "Coordination workflow",
				Requirements: []string{"git"},
				Resources:    []tui.Resource{{Identity: "skill:orchestrate", Description: "Coordinate agents", Role: "operational", Requirements: []string{"notice:mit"}, Conflicts: []string{"skill:legacy"}}},
				Exclusions: []tui.Exclusion{
					{ID: "windows", Reason: "POSIX shell required"},
					{ID: "skill:orchestrate", Surface: "claude", Mode: "unsupported", Code: "surface-unsupported", Reason: "Agents only"},
				},
				SurfaceStatuses: []tui.SurfaceStatus{
					{Name: "claude", Supported: false},
					{Name: "agents", Supported: true, Configured: "yes", Authorized: "yes", Usable: "no", ControlledCheckState: "stale", ControlledCheckResult: "true", ControlledCheckObserved: "2026-08-09T00:00:00Z", ControlledCheckIdentity: "check-identity", Ownership: 2, Drift: 1, Blockers: []string{"runtime unavailable"}, PendingActions: []string{"install helper"}, Evidence: []string{"projection verified with a deliberately long host-owned fingerprint"}},
				},
			},
		}},
	}}
	model := tui.NewModel(backend, fixedClock)
	current, _ := model.Update(model.Init()())
	current, _ = current.Update(tea.WindowSizeMsg{Width: 64, Height: 30})

	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "/", Code: '/'}))
	for _, char := range "orch" {
		current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: string(char), Code: char}))
	}
	view := ansi.Strip(current.View().Content)
	if strings.Contains(view, "argote") || !strings.Contains(view, "orchestrate") || !strings.Contains(view, "Filter: orch") {
		t.Fatalf("catalog filter did not narrow the visible list:\n%s", view)
	}

	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: 'i', Text: "i"}))
	view = ansi.Strip(current.View().Content)
	initialDetailView := view
	allDetailViews := view
	for range 12 {
		current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "j", Code: 'j'}))
		view = ansi.Strip(current.View().Content)
		if lines := strings.Count(view, "\n") + 1; lines > 30 {
			t.Fatalf("scrollable Pack detail height = %d, want <= 30:\n%s", lines, view)
		}
		allDetailViews += "\n" + view
	}
	if view == initialDetailView || !strings.Contains(view, "Pack details · Workstation · global") || !strings.Contains(view, "Enter select resources") {
		t.Fatalf("Pack detail did not scroll while keeping its header and actions fixed:\n%s", view)
	}
	for _, want := range []string{
		"Pack details · Workstation · global", "About this Pack", "orchestrate 1.0.0", "Coordination workflow",
		"skill:orchestrate", "Coordinate agents", "requires notice:mit", "conflicts skill:legacy",
		"Requirements: git", "windows — POSIX shell required",
		"skill:orchestrate (surface=claude", "mode=unsupported",
		"claude: unsupported", "agents: supported", "configured=yes authorized=yes usable=no",
		"Controlled runtime check: state=stale result=true", "identity=check-identity",
		"Ownership: 2 projected paths", "Drift: 1 projections", "runtime unavailable",
		"install helper", "projection verified",
	} {
		if !strings.Contains(allDetailViews, want) {
			t.Fatalf("Pack detail missing %q after scrolling:\n%s", want, allDetailViews)
		}
	}
	if text := strings.Join(strings.Fields(strings.ReplaceAll(allDetailViews, "│", "")), " "); !strings.Contains(text, "code=surface-unsupported) — Agents only") {
		t.Fatalf("Pack detail cut the exclusion reason:\n%s", allDetailViews)
	}
	for _, line := range strings.Split(current.View().Content, "\n") {
		if width := ansi.StringWidth(line); width > 64 {
			t.Fatalf("detail line width = %d, want <= 64: %q", width, ansi.Strip(line))
		}
	}
}

func TestCatalogFilterMatchesSearchableCatalogMetadata(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Global: tui.Scope{Available: true, Packs: []tui.Pack{
			{
				ID: "coordination", Description: "Delegate complex work", Surfaces: []string{"claude"}, Requirements: []string{"pack-tool", "shared-value"},
				Resources: []tui.Resource{{
					Identity: "skill:orchestrate", Description: "Route specialist agents", Requirements: []string{"resource-tool", "shared-value"},
					SurfaceCapabilities: []tui.SurfaceCapability{{Surface: "claude", Type: "external-executable-acquisition", Tool: "capability-tool"}},
				}},
			},
			{ID: "guidance", Description: "Write instructions"},
		}},
	}}
	filter := func(t *testing.T, query string) string {
		t.Helper()
		model := loadModel(t, backend)
		model, _ = model.Update(tea.KeyPressMsg(tea.Key{Text: "/", Code: '/'}))
		for _, character := range query {
			model, _ = model.Update(tea.KeyPressMsg(tea.Key{Text: string(character), Code: character}))
		}
		return ansi.Strip(model.View().Content)
	}

	for name, query := range map[string]string{
		"Pack ID":                       "COORD",
		"Pack description":              "complex work",
		"supported CLI surface":         "CLAUDE",
		"Pack external requirement":     "pack-tool",
		"resource identity":             "skill:orchestrate",
		"resource description":          "specialist agents",
		"resource external requirement": "resource-tool",
		"surface capability type":       "executable-acquisition",
		"capability tool":               "capability-tool",
		"multiple matching fields":      "shared-value",
	} {
		t.Run(name, func(t *testing.T) {
			view := filter(t, query)
			if !strings.Contains(view, "coordination") || strings.Contains(view, "guidance") || !strings.Contains(view, "1 match") {
				t.Fatalf("filter %q did not find exactly the owning Pack:\n%s", query, view)
			}
		})
	}

	t.Run("no match", func(t *testing.T) {
		view := filter(t, "absent-catalog-value")
		if !strings.Contains(view, "No reviewed Packs match the filter") || !strings.Contains(view, "0 matches") {
			t.Fatalf("no-match filter result =\n%s", view)
		}
	})

	t.Run("clearing restores catalog and navigation", func(t *testing.T) {
		model := loadModel(t, backend)
		model, _ = model.Update(tea.KeyPressMsg(tea.Key{Text: "/", Code: '/'}))
		for _, character := range "skill:orchestrate" {
			model, _ = model.Update(tea.KeyPressMsg(tea.Key{Text: string(character), Code: character}))
		}
		model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEscape}))
		model, _ = model.Update(tea.KeyPressMsg(tea.Key{Text: "j", Code: 'j'}))
		view := ansi.Strip(model.View().Content)
		if !strings.Contains(view, "coordination") || !strings.Contains(view, "› guidance") || strings.Contains(view, "Filter:") {
			t.Fatalf("clearing the filter did not restore catalog navigation:\n%s", view)
		}
	})
}

func TestPackLifecycleSelectionDefaultsToAllResourcesAndExplainsResourceRoles(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy"},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.2.0", Description: "Agent guidance",
			Resources: []tui.Resource{
				{Identity: "skill:review", Role: "root", Description: "Review changes", SelectionClosures: map[string][]string{"agents": {"asset:template", "notice:mit"}}},
				{Identity: "instruction:guidance", Role: "dependency", Description: "Shared guidance"},
				{Identity: "asset:template", Role: "asset", Description: "Report template"},
				{Identity: "notice:mit", Role: "notice", Description: "MIT notice"},
			},
			SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}},
	}}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))

	view := ansi.Strip(model.View().Content)
	for _, want := range []string{
		"Select Pack resources", "argote · agents · Workstation · global",
		"[x] skill:review", "[x] instruction:guidance",
		"asset:template", "notice:mit", "auto · on", "Included automatically",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("selection screen missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Full Pack") || strings.Contains(view, "Choose resources") || strings.Count(view, "auto · on") != 2 {
		t.Fatalf("selection did not expose the direct checklist with both automatic resources:\n%s", view)
	}
}

func TestFullPackSelectionCreatesAndRendersCompleteImmutablePreview(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{
			Health: tui.Health{Status: "healthy"},
			Global: tui.Scope{Available: true, Packs: []tui.Pack{{
				ID: "argote", Version: "1.2.0",
				Resources:       []tui.Resource{{Identity: "skill:review", Role: "root"}},
				SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
			}}},
		},
		preview: tui.Preview{
			ID: "plan-42", Digest: "sha256:exact", Operation: "activate", Disposition: "applicable",
			PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global",
			Selection: tui.Selection{Mode: "all"},
			Resources: []tui.PreviewResource{
				{Identity: "skill:review", Role: "root", DependencyChain: []string{"skill:review"}},
				{Identity: "instruction:guidance", Role: "dependency", DependencyChain: []string{"skill:review", "instruction:guidance"}},
			},
			Authorities:    []tui.PreviewAuthority{{Resource: "skill:review", Detail: "read project files"}},
			Effects:        []tui.PreviewEffect{{Kind: "skill-link", Target: "$HOME/.agents/skills/review", Description: "create reviewed skill link"}},
			Diff:           tui.PreviewDiff{Added: []string{"skill:review"}, Retained: []string{"instruction:guidance"}},
			Blockers:       []tui.PreviewBlocker{},
			Phases:         []tui.PreviewPhase{{Kind: "reversible-local", ApprovalRequired: true, Actions: []string{"skill-link $HOME/.agents/skills/review"}}},
			PendingActions: []string{"restart Agents"},
		},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))

	if len(backend.previewRequests) != 1 {
		t.Fatalf("preview requests = %d, want 1", len(backend.previewRequests))
	}
	request := backend.previewRequests[0]
	if request.PackID != "argote" || request.Surface != "agents" || request.Scope != "global" || request.Selection.Mode != "all" || len(request.Selection.Roots) != 0 {
		t.Fatalf("preview target or default selection is not exact: %#v", request)
	}
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{
		"Immutable lifecycle preview", "activate argote 1.2.0 · agents · global", "plan-42 · sha256:exact",
		"Selection: Full Pack", "skill:review [root]", "skill:review → instruction:guidance",
		"Authorities", "skill:review — read project files", "Effects", "skill-link — $HOME/.agents/skills/review",
		"Diff", "Added: skill:review", "Retained: instruction:guidance", "Blockers: none",
		"Phases", "reversible-local · approval required", "Pending actions: restart Agents", "Enter continue to consent",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("preview screen missing %q:\n%s", want, view)
		}
	}
}

func TestResourceChecklistExposesOperationalResourcesAndSendsExactCustomSelection(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{
			Health: tui.Health{Status: "healthy"},
			Global: tui.Scope{Available: true, Packs: []tui.Pack{{
				ID: "argote", Version: "1.2.0",
				Resources: []tui.Resource{
					{Identity: "skill:review", Role: "root", SelectionClosures: map[string][]string{"agents": {"asset:template", "notice:mit"}}},
					{Identity: "agent:critic", Role: "root"},
					{Identity: "instruction:guidance", Role: "dependency"},
					{Identity: "asset:template", Role: "asset"},
					{Identity: "notice:mit", Role: "notice"},
				},
				SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
			}}},
		},
		preview: tui.Preview{Operation: "activate", Disposition: "applicable", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "custom", Roots: []string{"agent:critic", "instruction:guidance"}}},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))

	view := ansi.Strip(model.View().Content)
	for _, want := range []string{
		"[x] skill:review", "[x] agent:critic",
		"[x] instruction:guidance",
		"asset:template", "notice:mit", "auto · on", "Included automatically",
	} {
		if !strings.Contains(view, want) {
			t.Fatalf("resource checklist missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "[x] asset:template") || strings.Contains(view, "[x] notice:mit") {
		t.Fatalf("non-root resource was independently selectable:\n%s", view)
	}

	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Text: " ", Code: ' '}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 1 {
		t.Fatalf("preview requests = %d, want 1", len(backend.previewRequests))
	}
	selection := backend.previewRequests[0].Selection
	if selection.Mode != "custom" || !slices.Equal(selection.Roots, []string{"agent:critic", "instruction:guidance"}) {
		t.Fatalf("resource checklist selection = %#v, want retained operational resources", selection)
	}
}

func TestBlockedNoOpAndStalePreviewsNeverOfferConsent(t *testing.T) {
	tests := []struct {
		name    string
		preview tui.Preview
		wants   []string
	}{
		{
			name: "blocked",
			preview: tui.Preview{Operation: "activate", Disposition: "blocked", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global",
				Selection: tui.Selection{Mode: "all"}, Blockers: []tui.PreviewBlocker{{Kind: "ownership", Subject: "AGENTS.md", Detail: "owned by another Pack"}}},
			wants: []string{"Disposition: blocked", "Blockers: ownership AGENTS.md — owned by another Pack", "Continue unavailable"},
		},
		{
			name: "no-op",
			preview: tui.Preview{Operation: "activate", Disposition: "converged", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global",
				Selection: tui.Selection{Mode: "all"}},
			wants: []string{"Disposition: converged", "Blockers: none", "Continue unavailable"},
		},
		{
			name: "stale",
			preview: tui.Preview{Operation: "activate", Disposition: "applicable", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global",
				Selection: tui.Selection{Mode: "all"}, Stale: true, StaleReason: "catalog changed after preview"},
			wants: []string{"Stale preview — catalog changed after preview", "Create a fresh preview before continuing", "Continue unavailable"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			backend := &fakeBackend{dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
				ID: "argote", Version: "1.2.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
			}}}}, preview: test.preview}
			model := loadModel(t, backend)
			model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
			model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
			model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
			view := ansi.Strip(model.View().Content)
			for _, want := range test.wants {
				if !strings.Contains(view, want) {
					t.Fatalf("preview missing %q:\n%s", want, view)
				}
			}
			updated, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
			if command != nil || len(backend.previewRequests) != 1 || ansi.Strip(updated.View().Content) != view {
				t.Fatalf("preview advanced despite being review-only: command=%v requests=%d", command != nil, len(backend.previewRequests))
			}
		})
	}
}

func TestPreviewWrapsSafetyEvidenceInNarrowTerminalWithoutTruncation(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.2.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}}},
		preview: tui.Preview{Operation: "activate", Disposition: "blocked", PackID: "argote", PackVersion: "1.2.0", Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"},
			Blockers:       []tui.PreviewBlocker{{Kind: "ownership", Subject: "a-very-long-projection-target", Detail: "the complete blocker detail remains visible instead of being shortened"}},
			PendingActions: []string{"a long pending action whose complete meaning must remain visible"}},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.WindowSizeMsg{Width: 48, Height: 80})
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"the complete blocker detail remains visible", "a long pending action whose complete meaning must remain visible"} {
		borderless := strings.NewReplacer("│", " ", "╭", " ", "╮", " ", "╰", " ", "╯", " ", "─", " ").Replace(view)
		if !strings.Contains(strings.Join(strings.Fields(borderless), " "), want) {
			t.Fatalf("narrow preview truncated %q:\n%s", want, view)
		}
	}
	for _, line := range strings.Split(model.View().Content, "\n") {
		if width := ansi.StringWidth(line); width > 48 {
			t.Fatalf("narrow preview line width = %d, want <= 48: %q", width, ansi.Strip(line))
		}
	}

	model, _ = model.Update(tea.WindowSizeMsg{Width: 48, Height: 14})
	seen := ""
	for range 80 {
		view := ansi.Strip(model.View().Content)
		if lines := strings.Count(view, "\n") + 1; lines > 14 {
			t.Fatalf("preview height = %d lines, want <= 14:\n%s", lines, view)
		}
		seen += "\n" + view
		model, _ = model.Update(tea.KeyPressMsg(tea.Key{Text: "j", Code: 'j'}))
	}
	borderless := strings.NewReplacer("│", " ", "╭", " ", "╮", " ", "╰", " ", "╯", " ", "─", " ").Replace(seen)
	normalized := strings.Join(strings.Fields(borderless), " ")
	for _, want := range []string{"Immutable lifecycle preview", "Dependency closure", "Authorities", "Effects", "Diff", "Blockers", "Phases", "Pending actions", "complete meaning must remain visible"} {
		if !strings.Contains(normalized, want) {
			t.Fatalf("scrollable preview never exposed %q:\n%s", want, seen)
		}
	}
}

func TestSelectionMakesTheSingleCLISurfaceVisibleAndChangeable(t *testing.T) {
	backend := &fakeBackend{
		dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
			ID: "argote", Version: "1.2.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}},
			SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}, {Name: "claude", Supported: true}},
		}}}},
		preview: tui.Preview{Operation: "activate", Disposition: "applicable", PackID: "argote", PackVersion: "1.2.0", Surface: "claude", Scope: "global", Selection: tui.Selection{Mode: "all"}},
	}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view := ansi.Strip(model.View().Content)
	if !strings.Contains(view, "CLI surface: agents · selected") || !strings.Contains(view, "←/→ change surface") {
		t.Fatalf("default exact surface is not reviewable:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyRight}))
	view = ansi.Strip(model.View().Content)
	if !strings.Contains(view, "CLI surface: claude · selected") || strings.Contains(view, "CLI surface: agents · selected") {
		t.Fatalf("surface navigation did not choose the next supported surface:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 1 || backend.previewRequests[0].Surface != "claude" {
		t.Fatalf("preview did not target the reviewed surface: %#v", backend.previewRequests)
	}
}

func TestSelectionCannotPreviewAnExplicitlyUnsupportedCLISurface(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
		ID: "orchestrate", Version: "1.0.0", Surfaces: []string{"claude"}, Resources: []tui.Resource{{Identity: "skill:orchestrate", Role: "root"}},
		SurfaceStatuses: []tui.SurfaceStatus{{Name: "claude", Supported: false}},
	}}}}}
	model := loadModel(t, backend)
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view := ansi.Strip(model.View().Content)
	if !strings.Contains(view, "CLI surface: unavailable") {
		t.Fatalf("incompatible Pack did not expose unavailable surface:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	updated, command := model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view = ansi.Strip(updated.View().Content)
	if command != nil || len(backend.previewRequests) != 0 || !strings.Contains(view, "No supported CLI surface is available") {
		t.Fatalf("unsupported surface reached preview: command=%v requests=%#v\n%s", command != nil, backend.previewRequests, view)
	}
}

func TestScopeStatusCannotBeMistakenInPackDetail(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health:  tui.Health{Status: "healthy"},
		Global:  tui.Scope{Available: true, Packs: []tui.Pack{{ID: "matty", Version: "1.0.0"}}},
		Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{ID: "matty", Version: "1.0.0"}}},
	}}
	model := tui.NewModel(backend, fixedClock)
	current, _ := model.Update(model.Init()())
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: 'i', Text: "i"}))
	view := ansi.Strip(current.View().Content)
	for _, want := range []string{"Pack details · Current project", "/workspace/project"} {
		if !strings.Contains(view, want) {
			t.Fatalf("project detail missing scope marker %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "Pack details · Workstation · global") {
		t.Fatalf("project detail was mislabeled as global:\n%s", view)
	}
}

func lineContaining(value, target string) string {
	for _, line := range strings.Split(value, "\n") {
		if strings.Contains(line, target) {
			return line
		}
	}
	return ""
}

func TestDashboardRendersEmptyAndLoadFailureStates(t *testing.T) {
	tests := []struct {
		name    string
		backend *fakeBackend
		want    []string
	}{
		{
			name:    "empty",
			backend: &fakeBackend{dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}}},
			want:    []string{"No reviewed Packs are available", "No Git project", "Global inspection remains available"},
		},
		{
			name:    "failure",
			backend: &fakeBackend{err: errors.New("catalog is unavailable")},
			want:    []string{"Unable to load dashboard", "catalog is unavailable", "r reload", "q quit"},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			model := tui.NewModel(test.backend, fixedClock)
			updated, _ := model.Update(model.Init()())
			view := updated.View().Content
			for _, want := range test.want {
				if !strings.Contains(view, want) {
					t.Fatalf("view missing %q:\n%s", want, view)
				}
			}
		})
	}
}

func TestDashboardReloadsAfterFailureAndAlwaysRequestsAlternateScreen(t *testing.T) {
	backend := &fakeBackend{err: errors.New("temporary failure")}
	model := tui.NewModel(backend, fixedClock)
	current, _ := model.Update(model.Init()())
	if !current.View().AltScreen {
		t.Fatal("dashboard did not request the alternate screen")
	}

	backend.err = nil
	backend.dashboard = tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Packs: []tui.Pack{{ID: "argote", Version: "1.0.0"}}}}
	current, reload := current.Update(tea.KeyPressMsg(tea.Key{Text: "r", Code: 'r'}))
	if reload == nil || !strings.Contains(current.View().Content, "Loading Packy health") {
		t.Fatalf("reload did not return to loading state:\n%s", current.View().Content)
	}
	current, _ = current.Update(reload())
	if backend.loads != 2 || !strings.Contains(current.View().Content, "argote") {
		t.Fatalf("reload did not replace the failure state: loads=%d\n%s", backend.loads, current.View().Content)
	}
}

func TestReloadReflectsDynamicCatalogChanges(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy"},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{{ID: "first", Version: "1.0.0"}}},
	}}
	model := tui.NewModel(backend, fixedClock)
	current, _ := model.Update(model.Init()())

	backend.dashboard.Global.Packs = []tui.Pack{{ID: "newly-reviewed", Version: "2.0.0"}}
	current, reload := current.Update(tea.KeyPressMsg(tea.Key{Text: "r", Code: 'r'}))
	current, _ = current.Update(reload())
	view := ansi.Strip(current.View().Content)
	if strings.Contains(view, "first") || !strings.Contains(view, "newly-reviewed") {
		t.Fatalf("reload retained a hard-coded catalog instead of backend data:\n%s", view)
	}
}

func (b *fakeBackend) Load(context.Context) (tui.Dashboard, error) {
	b.loads++
	if b.load != nil {
		return b.load()
	}
	return b.dashboard, b.err
}

func TestDashboardLoadsThroughInjectedBackendOutsideUpdate(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy", Passes: 1, Checks: []tui.HealthCheck{{Name: "packy-core", Severity: "PASS", Detail: "Packy core is available"}}},
		Global: tui.Scope{Packs: []tui.Pack{{ID: "matty", Version: "1.0.0"}}},
	}}
	model := tui.NewModel(backend, fixedClock)

	if backend.loads != 0 {
		t.Fatal("constructing the model performed I/O")
	}
	if view := model.View().Content; !strings.Contains(view, "Loading Packy health") {
		t.Fatalf("loading view = %q", view)
	}

	load := model.Init()
	if load == nil {
		t.Fatal("Init did not schedule loading")
	}
	message := load()
	if backend.loads != 1 {
		t.Fatalf("backend loads = %d, want 1", backend.loads)
	}
	updated, _ := model.Update(message)
	updated, _ = updated.Update(tea.KeyPressMsg(tea.Key{Text: "s", Code: 's'}))
	view := updated.View().Content
	for _, want := range []string{"Packy health", "healthy", "packy-core", "PASS", "Packy core is available", "Workstation", "matty", "1.0.0"} {
		if !strings.Contains(view, want) {
			t.Fatalf("ready view missing %q:\n%s", want, view)
		}
	}
}

func TestDashboardUsesMochaPanelsAndAccessibleStatusLabels(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{
			Status:   "failures",
			Passes:   1,
			Warnings: 1,
			Failures: 1,
			Checks: []tui.HealthCheck{
				{Name: "ready", Severity: "PASS", Detail: "available"},
				{Name: "limited", Severity: "WARN", Detail: "needs attention"},
				{Name: "broken", Severity: "FAIL", Detail: "inspection failed"},
			},
		},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{{ID: "argote", Version: "1.0.0"}}},
	}}
	current := loadModel(t, backend)
	current, _ = current.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "s", Code: 's'}))
	view := current.View()
	plain := ansi.Strip(view.Content)

	if view.BackgroundColor == nil || view.ForegroundColor == nil {
		t.Fatal("dashboard did not set its terminal-wide Catppuccin foreground and background")
	}
	for _, want := range []string{
		"PACKY", "Packy health · workspace control", "◆ System health",
		"[FAIL] failures", "[OK] PASS", "[WARN] WARN", "[FAIL] FAIL",
		"╭", "Workstation · global · selected", "Enter manage",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("themed dashboard missing %q:\n%s", want, plain)
		}
	}
	if !strings.Contains(view.Content, "\x1b[") {
		t.Fatal("themed dashboard did not emit terminal styling")
	}
}

func TestUninitializedDashboardRequiresExplicitFocusedInitialization(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy", Passes: 1},
		Setup: tui.Setup{
			InitializationAvailable: true,
			Blockers: []tui.SetupBlocker{{
				Cause:           "Installed Source is missing",
				AffectedActions: []string{"Pack catalog inspection", "Pack lifecycle actions"},
			}},
		},
	}}
	model := tui.NewModel(backend, fixedClock)
	current, _ := model.Update(model.Init()())
	view := ansi.Strip(current.View().Content)
	for _, want := range []string{"healthy", "Installed Source is missing", "Affected actions: Pack catalog inspection, Pack lifecycle actions", "Initialize Packy", "selected", "Enter initialize"} {
		if !strings.Contains(view, want) {
			t.Fatalf("uninitialized dashboard missing %q:\n%s", want, view)
		}
	}
	if backend.initializations != 0 {
		t.Fatalf("entering the dashboard initialized Packy %d times", backend.initializations)
	}

	current, command := current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if command == nil || backend.initializations != 0 {
		t.Fatalf("focused initialization was not scheduled explicitly: command=%v initializations=%d", command != nil, backend.initializations)
	}
	if view := ansi.Strip(current.View().Content); !strings.Contains(view, "Initialization in progress") {
		t.Fatalf("initialization did not enter progress state:\n%s", view)
	}
	current, quit := current.Update(tea.KeyPressMsg(tea.Key{Text: "q", Code: 'q'}))
	if quit == nil {
		t.Fatal("active initialization did not make ordinary exit cancelable")
	}
	current, _ = current.Update(tea.WindowSizeMsg{Width: 48, Height: 20})
	for _, line := range strings.Split(current.View().Content, "\n") {
		if width := ansi.StringWidth(line); width > 48 {
			t.Fatalf("active initialization froze responsive rendering: width=%d line=%q", width, ansi.Strip(line))
		}
	}
}

func TestDashboardShowsAnInterruptedProjectAndKeepsItsActions(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy"},
		Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{
			ID: "argote", Version: "1.0.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}},
			SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}},
		}}, Interruption: tui.Interruption{Code: "project_apply_interrupted", Cause: "the install of argote did not finish", Remediation: "run a project install, update, or uninstall to restore it"}},
	}}
	model := loadModel(t, backend)
	view := ansi.Strip(model.View().Content)
	for _, want := range []string{"Installation: interrupted", "project_apply_interrupted", "the install of argote did not finish", "Remediation: run a project install", "argote"} {
		if !strings.Contains(view, want) {
			t.Fatalf("interrupted project missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "No Git project") {
		t.Fatalf("interrupted project was shown as no project:\n%s", view)
	}
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
	runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 1 || backend.previewRequests[0].Operation != "install" || backend.previewRequests[0].Scope != "project" || backend.previewRequests[0].ProjectRoot != "/workspace/project" {
		t.Fatalf("interrupted project action did not request a project preview: %#v", backend.previewRequests)
	}
}

func TestSetupBlockersDisableOnlyAffectedActions(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "warnings", Warnings: 1},
		Setup: tui.Setup{Blockers: []tui.SetupBlocker{{
			Cause:           "project status is unavailable",
			AffectedActions: []string{"Current-project status", "Project Pack lifecycle actions"},
		}}},
		Global: tui.Scope{Available: true, Packs: []tui.Pack{{ID: "argote", Version: "1.0.0", Description: "Agent guidance"}}},
	}}
	current := loadModel(t, backend)
	view := ansi.Strip(current.View().Content)
	for _, want := range []string{"project status is unavailable", "Affected actions: Current-project status, Project Pack lifecycle actions", "argote"} {
		if !strings.Contains(view, want) {
			t.Fatalf("blocked dashboard missing %q:\n%s", want, view)
		}
	}
	current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: 'i', Text: "i"}))
	if view := ansi.Strip(current.View().Content); !strings.Contains(view, "Pack details") || !strings.Contains(view, "Agent guidance") {
		t.Fatalf("setup blocker disabled unaffected global inspection:\n%s", view)
	}
}

func TestDashboardShowsMinimumSizeStateAndRecoversIntoOneColumn(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health:  tui.Health{Status: "healthy", Passes: 1},
		Global:  tui.Scope{Available: true, Packs: []tui.Pack{{ID: "argote", Version: "1.0.0"}}},
		Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{{ID: "matty", Version: "1.0.0"}}},
	}}
	current := loadModel(t, backend)
	current, _ = current.Update(tea.WindowSizeMsg{Width: 39, Height: 10})
	view := ansi.Strip(current.View().Content)
	for _, want := range []string{"Terminal too small", "48 columns", "rows to show safety-critical details", "q quit"} {
		if !strings.Contains(view, want) {
			t.Fatalf("minimum-size state missing %q:\n%s", want, view)
		}
	}
	if strings.Contains(view, "argote") || strings.Contains(view, "matty") {
		t.Fatalf("undersized terminal rendered safety-critical dashboard content:\n%s", view)
	}
	for range 4 {
		current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	}
	if len(backend.previewRequests) != 0 || !strings.Contains(ansi.Strip(current.View().Content), "Terminal too small") {
		t.Fatalf("undersized terminal accepted hidden navigation or preview: requests=%#v\n%s", backend.previewRequests, ansi.Strip(current.View().Content))
	}

	current, _ = current.Update(tea.WindowSizeMsg{Width: 60, Height: 24})
	view = ansi.Strip(current.View().Content)
	lines := strings.Split(view, "\n")
	globalLine, projectLine := -1, -1
	for index, line := range lines {
		if strings.Contains(line, "Workstation · global") {
			globalLine = index
		}
		if strings.Contains(line, "Current project") {
			projectLine = index
		}
	}
	if globalLine < 0 || projectLine-globalLine < 2 {
		t.Fatalf("narrow dashboard did not recover into one column:\n%s", view)
	}
	for _, line := range strings.Split(current.View().Content, "\n") {
		if width := ansi.StringWidth(line); width > 60 {
			t.Fatalf("narrow dashboard line width = %d, want <= 60: %q", width, ansi.Strip(line))
		}
	}
}

func TestInitializationProgressResultReloadAndRetryAreRecoverable(t *testing.T) {
	attempt := 0
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health: tui.Health{Status: "healthy", Passes: 1},
		Setup:  tui.Setup{InitializationAvailable: true},
	}}
	backend.initialize = func(progress func(string)) error {
		attempt++
		progress("cloning Installed Source")
		if attempt == 1 {
			return errors.New("network unavailable")
		}
		backend.dashboard.Setup = tui.Setup{}
		backend.dashboard.Global = tui.Scope{Available: true, Packs: []tui.Pack{{ID: "argote", Version: "1.0.0"}}}
		return nil
	}

	current := loadModel(t, backend)
	current = runModelMessage(t, current, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view := ansi.Strip(current.View().Content)
	for _, want := range []string{"Initialization failed", "network unavailable", "cloning Installed Source", "Enter retry", "Esc dashboard"} {
		if !strings.Contains(view, want) {
			t.Fatalf("failed result missing %q:\n%s", want, view)
		}
	}
	if backend.loads != 2 {
		t.Fatalf("failed initialization loads = %d, want initial load plus fresh diagnosis", backend.loads)
	}

	current = runModelMessage(t, current, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view = ansi.Strip(current.View().Content)
	for _, want := range []string{"Initialization succeeded", "cloning Installed Source", "Enter dashboard"} {
		if !strings.Contains(view, want) {
			t.Fatalf("successful result missing %q:\n%s", want, view)
		}
	}
	if backend.initializations != 2 || backend.loads != 3 {
		t.Fatalf("retry/reload counts = initializations %d, loads %d; want 2 and 3", backend.initializations, backend.loads)
	}

	updated, _ := current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	view = ansi.Strip(updated.View().Content)
	if !strings.Contains(view, "argote") || strings.Contains(view, "Initialization succeeded") {
		t.Fatalf("successful result did not continue to reloaded dashboard:\n%s", view)
	}
}

// fixedClock is the injected clock of test models; Apply shows no elapsed time.
func fixedClock() time.Time { return time.Date(2026, time.December, 1, 0, 0, 0, 0, time.UTC) }

func loadModel(t *testing.T, backend *fakeBackend) tea.Model {
	t.Helper()
	model := tui.NewModel(backend, fixedClock)
	current, _ := model.Update(model.Init()())
	return current
}

func runModelMessage(t *testing.T, model tea.Model, message tea.Msg) tea.Model {
	t.Helper()
	current, command := model.Update(message)
	return runModelCommand(t, current, command)
}

func runModelCommand(t *testing.T, model tea.Model, command tea.Cmd) tea.Model {
	t.Helper()
	current, _ := runModelCommandTrackingQuit(t, model, command)
	return current
}

func runModelCommandTrackingQuit(t *testing.T, model tea.Model, command tea.Cmd) (tea.Model, bool) {
	t.Helper()
	if command == nil {
		t.Fatal("expected command")
	}
	queue := []tea.Cmd{command}
	current := model
	exited := false
	for len(queue) > 0 {
		command, queue = queue[0], queue[1:]
		message := command()
		if batch, ok := message.(tea.BatchMsg); ok {
			queue = append(queue, []tea.Cmd(batch)...)
			continue
		}
		if _, ok := message.(tea.QuitMsg); ok {
			exited = true
			continue
		}
		if message == nil {
			continue
		}
		var next tea.Cmd
		current, next = current.Update(message)
		if next != nil {
			queue = append(queue, next)
		}
	}
	return current, exited
}

func TestUpdatePreviewDisplaysContractBaselineAvailability(t *testing.T) {
	for _, available := range []bool{true, false} {
		t.Run(fmt.Sprint(available), func(t *testing.T) {
			diff := tui.PreviewDiff{BaselineAvailable: available}
			want := "Contract diff baseline: available"
			if available {
				diff.Retained = []string{"skill:guide"}
			} else {
				diff.UnavailableReason = "historical_contract_unavailable"
				want = "Contract diff baseline: unavailable (historical_contract_unavailable)"
			}
			backend := &fakeBackend{
				dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{{
					ID: "contract-fixture", Version: "2.0.0", SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Active: true, UpdateAvailable: true}},
				}}}},
				preview: tui.Preview{ID: "update", Digest: "exact", Operation: "update", Disposition: "applicable", PackID: "contract-fixture", PackVersion: "2.0.0", Surface: "agents", Scope: "global", Diff: diff},
			}
			model := loadModel(t, backend)
			model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
			model, _ = model.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyDown}))
			model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
			view := ansi.Strip(model.View().Content)
			if !strings.Contains(view, want) {
				t.Fatalf("missing availability %q:\n%s", want, view)
			}
			if available && !strings.Contains(view, "Retained: skill:guide") {
				t.Fatalf("missing retained resources:\n%s", view)
			}
			if !available && !strings.Contains(view, "empty categories do not mean no changes") {
				t.Fatalf("missing unavailable meaning:\n%s", view)
			}
		})
	}
}

func TestDashboardCatalogPagingFitsNarrowTerminal(t *testing.T) {
	const snapshot = "0123456789abcdefABCDEFGHIJKLMNOPQRSTUVWX"
	const digest = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789ab"
	backend := &fakeBackend{dashboard: tui.Dashboard{
		Health:   tui.Health{Status: "healthy"},
		Global:   tui.Scope{Available: true, Packs: []tui.Pack{{ID: "focused", Version: "1.0.0"}}},
		Project:  tui.Scope{Available: true, Root: "/project", Packs: []tui.Pack{{ID: "focused", Version: "1.0.0"}}},
		Catalogs: []tui.Catalog{{Repository: officialCatalog, Trust: "attested", SnapshotID: snapshot, Digest: "sha256:" + digest, Packs: 1}},
	}}
	for _, expanded := range []bool{false, true} {
		t.Run(fmt.Sprintf("expanded=%t", expanded), func(t *testing.T) {
			current := loadModel(t, backend)
			current, _ = current.Update(tea.WindowSizeMsg{Width: 48, Height: 14})
			footer := "Enter manage"
			if expanded {
				current, _ = current.Update(tea.KeyPressMsg(tea.Key{Text: "?", Code: '?'}))
				footer = "j/k or arrows select"
			}
			seen := ""
			for range 10 {
				view := ansi.Strip(current.View().Content)
				lines := strings.Split(view, "\n")
				if len(lines) > 14 {
					t.Fatalf("dashboard height = %d, want <= 14:\n%s", len(lines), view)
				}
				for _, line := range lines {
					if width := ansi.StringWidth(line); width > 48 {
						t.Fatalf("dashboard line width = %d, want <= 48:\n%s", width, view)
					}
				}
				if !strings.Contains(view, footer) {
					t.Fatalf("dashboard footer missing %q:\n%s", footer, view)
				}
				seen += "\n" + view
				previous := current.View().Content
				current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
				if current.View().Content == previous {
					break
				}
			}
			if !strings.Contains(seen, "Reviewed Pack catalog") {
				t.Fatalf("paging never exposed catalog:\n%s", seen)
			}
			if expanded {
				for _, want := range []string{"yersonargotev/packy-catalog", "Selected snapshot:", "Catalog digest:"} {
					if !strings.Contains(seen, want) {
						t.Fatalf("paging never exposed %q:\n%s", want, seen)
					}
				}
				compact := strings.Join(strings.Fields(seen), "")
				for _, value := range []string{snapshot, digest} {
					for offset := 0; offset < len(value); offset += 8 {
						part := value[offset:min(offset+8, len(value))]
						if !strings.Contains(compact, part) {
							t.Fatalf("paging never exposed provenance segment %q:\n%s", part, seen)
						}
					}
				}
			}
		})
	}
}

func TestUnavailableProjectPackShowsDiagnostics(t *testing.T) {
	for _, installation := range []string{"blocked", "drifted"} {
		t.Run(installation, func(t *testing.T) {
			backend := &fakeBackend{dashboard: tui.Dashboard{Project: tui.Scope{
				Available: true, Root: "/project", Packs: []tui.Pack{{
					ID: "unavailable", Version: "1.0.0", SurfaceStatuses: []tui.SurfaceStatus{{
						Name: "agents", Supported: true, Installation: installation, InstalledVersion: "1.0.0",
						Blockers: []string{"owned projection has changed"},
					}},
				}},
			}}}
			current := loadModel(t, backend)
			current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyTab}))
			var cmd tea.Cmd
			current, cmd = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
			if cmd != nil {
				t.Fatal("opening unavailable Pack started an operation")
			}
			seen := ""
			for range 20 {
				seen += "\n" + ansi.Strip(current.View().Content)
				previous := current.View().Content
				current, _ = current.Update(tea.KeyPressMsg(tea.Key{Code: tea.KeyPgDown}))
				if current.View().Content == previous {
					break
				}
			}
			for _, want := range []string{"No applicable project action", "Project installation: " + installation, "owned projection has changed"} {
				if !strings.Contains(seen, want) {
					t.Fatalf("diagnostics missing %q:\n%s", want, seen)
				}
			}
			if len(backend.previewRequests) != 0 || len(backend.applyRequests) != 0 {
				t.Fatal("opening unavailable Pack changed lifecycle state")
			}
		})
	}
}
