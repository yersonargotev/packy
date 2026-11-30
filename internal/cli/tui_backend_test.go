package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/catalogstore"
	"github.com/yersonargotev/packy/internal/tui"
)

type registeredCatalogSources struct {
	releases map[string]catalogstore.Release
	errs     map[string]error
}

func (s *registeredCatalogSources) Release(_ context.Context, registration catalogstore.Registration, _ string) (catalogstore.Release, error) {
	repository := registration.Repository.String()
	return s.releases[repository], s.errs[repository]
}

func TestTUIBackendListsEveryCatalogAndRefreshesEachIndependently(t *testing.T) {
	const official, acme, private = "yersonargotev/packy-catalog", "acme/packs", "zeta/private"
	officialPack, acmePack, privatePack := testsupport.SkillVariants("tui-official"), testsupport.SkillVariants("tui-acme"), testsupport.SkillVariants("tui-private")
	source := &registeredCatalogSources{
		releases: map[string]catalogstore.Release{
			official: catalogReleaseFixture(t, strings.Repeat("a", 40), officialPack),
			acme:     catalogRepositoryReleaseFixture(t, acme, strings.Repeat("c", 40), acmePack),
			private:  catalogRepositoryReleaseFixture(t, private, strings.Repeat("e", 40), privatePack),
		},
		errs: map[string]error{},
	}
	_, backend := registeredCatalogsBackend(t, source, officialPack)
	ctx := context.Background()

	catalogs := func() []tui.Catalog {
		t.Helper()
		dashboard, err := backend.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, pack := range []struct{ id, catalog string }{{officialPack.ID(), official}, {acmePack.ID(), acme}, {privatePack.ID(), private}} {
			if found := findTUIPack(dashboard.Global.Packs, pack.id); found == nil || found.Catalog != pack.catalog {
				t.Fatalf("Pack %s catalog = %#v, want %s", pack.id, found, pack.catalog)
			}
		}
		for i := range dashboard.Catalogs {
			if dashboard.Catalogs[i].Digest == "" {
				t.Fatalf("catalog %s has no digest", dashboard.Catalogs[i].Repository)
			}
			dashboard.Catalogs[i].Digest = ""
		}
		return dashboard.Catalogs
	}
	if got, want := catalogs(), []tui.Catalog{
		{Repository: official, Trust: "attested", Workflow: catalogstore.DefaultWorkflow, SnapshotID: strings.Repeat("a", 40), Packs: 1},
		{Repository: acme, Trust: "attested", Workflow: catalogstore.DefaultWorkflow, SnapshotID: strings.Repeat("c", 40), Packs: 1},
		{Repository: private, Trust: "access-controlled", WeakerTrust: true, SnapshotID: strings.Repeat("e", 40), Packs: 1},
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Load() catalogs = %#v, want %#v", got, want)
	}

	source.releases[official] = catalogReleaseFixture(t, strings.Repeat("b", 40), officialPack)
	source.releases[private] = catalogRepositoryReleaseFixture(t, private, strings.Repeat("f", 40), privatePack)
	source.errs[acme] = errors.New("latest release of acme/packs returned HTTP 500")
	var progress []string
	refreshes, err := backend.RefreshCatalogs(ctx, func(message string) { progress = append(progress, message) })
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"Acquiring the latest Catalog Snapshot of " + official, "Acquiring the latest Catalog Snapshot of " + acme, "Acquiring the latest Catalog Snapshot of " + private}; !reflect.DeepEqual(progress, want) {
		t.Fatalf("RefreshCatalogs() progress = %q, want %q", progress, want)
	}
	if len(refreshes) != 3 || refreshes[0] != (tui.CatalogRefresh{Repository: official, SnapshotID: strings.Repeat("b", 40), Changed: true}) ||
		refreshes[1].Repository != acme || refreshes[1].SnapshotID != strings.Repeat("c", 40) || refreshes[1].Err == nil || !strings.Contains(refreshes[1].Err.Error(), "HTTP 500") ||
		refreshes[2] != (tui.CatalogRefresh{Repository: private, SnapshotID: strings.Repeat("f", 40), Changed: true}) {
		t.Fatalf("RefreshCatalogs() = %#v", refreshes)
	}
	if got, want := catalogs(), []tui.Catalog{
		{Repository: official, Trust: "attested", Workflow: catalogstore.DefaultWorkflow, SnapshotID: strings.Repeat("b", 40), Packs: 1},
		{Repository: acme, Trust: "attested", Workflow: catalogstore.DefaultWorkflow, SnapshotID: strings.Repeat("c", 40), Packs: 1},
		{Repository: private, Trust: "access-controlled", WeakerTrust: true, SnapshotID: strings.Repeat("f", 40), Packs: 1},
	}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Load() after a partial refresh = %#v, want %#v", got, want)
	}
}

func registeredCatalogsBackend(t *testing.T, source catalogstore.Source, officialPack testsupport.Fixture) (Options, *tuiBackend) {
	t.Helper()
	opts := newSyntheticCLIFixture(t, &fakeTerminal{}, officialPack).options
	env := MapEnv{}
	for key, value := range opts.Env.(MapEnv) {
		env[key] = value
	}
	opts.catalogRootOverride, opts.Env, opts.CatalogSource = "", env, source
	opts = opts.withDefaults()
	resolver := newWorkstationResolver(opts)
	backend := newTUIBackend(opts, resolver)
	ctx := context.Background()
	if err := backend.Initialize(ctx, func(string) {}); err != nil {
		t.Fatal(err)
	}
	store, _, err := registryStore(opts, resolver)
	if err != nil {
		t.Fatal(err)
	}
	for _, registration := range []struct {
		repository string
		trust      catalogstore.TrustPolicy
	}{{"acme/packs", catalogstore.Attested{Workflow: catalogstore.DefaultWorkflow}}, {"zeta/private", catalogstore.AccessControlled{}}} {
		parsed, err := catalogstore.ParseRepository(registration.repository)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.Register(ctx, catalogstore.Registration{Repository: parsed, Trust: registration.trust}); err != nil {
			t.Fatal(err)
		}
	}
	return opts, backend
}

func TestCatalogRefreshReportsTheSameOutcomesInCLIAndTUI(t *testing.T) {
	const official, acme, private = "yersonargotev/packy-catalog", "acme/packs", "zeta/private"
	officialPack, privatePack := testsupport.SkillVariants("refresh-official"), testsupport.SkillVariants("refresh-private")
	source := &registeredCatalogSources{
		releases: map[string]catalogstore.Release{
			official: catalogReleaseFixture(t, strings.Repeat("a", 40), officialPack),
			acme:     catalogRepositoryReleaseFixture(t, acme, strings.Repeat("c", 40), testsupport.SkillVariants("refresh-acme")),
			private:  catalogRepositoryReleaseFixture(t, private, strings.Repeat("e", 40), privatePack),
		},
		errs: map[string]error{},
	}
	opts, backend := registeredCatalogsBackend(t, source, officialPack)
	refreshText := func(wantErr, want string) {
		t.Helper()
		out, err := executeCommand(t, NewRootCommand(opts), "catalog", "refresh")
		if err == nil || err.Error() != wantErr || out != want {
			t.Fatalf("catalog refresh = %v\n%s\nwant\n%s", err, out, want)
		}
	}
	refreshJSON := func(wantErr, want string) {
		t.Helper()
		out, err := executeCommand(t, NewRootCommand(opts), "catalog", "refresh", "--json")
		if err == nil || err.Error() != wantErr || out != want+"\n" {
			t.Fatalf("catalog refresh --json = %v\n%s\nwant\n%s", err, out, want)
		}
	}
	refreshTUI := func(want ...string) {
		t.Helper()
		refreshes, err := backend.RefreshCatalogs(context.Background(), func(string) {})
		if err != nil {
			t.Fatal(err)
		}
		got := make([]string, 0, len(refreshes))
		for _, refresh := range refreshes {
			outcome := refresh.Repository + " " + refresh.SnapshotID
			switch {
			case refresh.Err != nil:
				outcome += " " + refresh.Err.Error()
			case refresh.Changed:
				outcome += " selected"
			default:
				outcome += " unchanged"
			}
			got = append(got, outcome)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("RefreshCatalogs() = %q, want %q", got, want)
		}
	}
	refresh := func(wantErr, want, wantJSON string, wantTUI []string) {
		t.Helper()
		refreshText(wantErr, want)
		refreshJSON(wantErr, wantJSON)
		refreshTUI(wantTUI...)
	}

	b, c, d, f := strings.Repeat("b", 40), strings.Repeat("c", 40), strings.Repeat("d", 40), strings.Repeat("f", 40)
	source.releases[official] = catalogReleaseFixture(t, b, officialPack)
	source.releases[private] = catalogRepositoryReleaseFixture(t, private, f, privatePack)
	source.errs[acme] = errors.New("latest release of acme/packs returned HTTP 500")
	acmeErr := "latest release of acme/packs returned HTTP 500"
	failed := "1 of 3 catalogs failed to refresh and keep their previous Catalog Snapshot"
	acmeLine := "packy catalog refresh: acme/packs failed and keeps Catalog Snapshot " + c + ": " + acmeErr + "\n"
	acmeJSON := `{"repository":"acme/packs","result":"failed","snapshot_id":"` + c + `","error":{"code":"catalog_acquisition_failed","message":"` + acmeErr + `"}}`
	refreshText(failed, "packy catalog refresh: selected Catalog Snapshot "+b+" of "+official+"\n"+acmeLine+"packy catalog refresh: selected Catalog Snapshot "+f+" of "+private+"\n")
	refreshJSON(failed, `{"schema_version":3,"report":"catalog-refresh","catalogs":[`+
		`{"repository":"`+official+`","result":"unchanged","snapshot_id":"`+b+`"},`+acmeJSON+`,`+
		`{"repository":"`+private+`","result":"unchanged","snapshot_id":"`+f+`"}]}`)
	refreshTUI(official+" "+b+" unchanged", acme+" "+c+" "+acmeErr, private+" "+f+" unchanged")

	source.releases[official] = catalogReleaseFixture(t, d, officialPack)
	refreshTUI(official+" "+d+" selected", acme+" "+c+" "+acmeErr, private+" "+f+" unchanged")
	refreshText(failed, "packy catalog refresh: "+official+" unchanged at Catalog Snapshot "+d+"\n"+acmeLine+"packy catalog refresh: "+private+" unchanged at Catalog Snapshot "+f+"\n")
	source.releases[private] = catalogRepositoryReleaseFixture(t, private, b, privatePack)
	refreshJSON(failed, `{"schema_version":3,"report":"catalog-refresh","catalogs":[`+
		`{"repository":"`+official+`","result":"unchanged","snapshot_id":"`+d+`"},`+acmeJSON+`,`+
		`{"repository":"`+private+`","result":"selected","snapshot_id":"`+b+`"}]}`)

	source.errs[private] = errors.New("latest release of zeta/private returned HTTP 404")
	if err := os.WriteFile(filepath.Join(opts.Env.(MapEnv)["HOME"], ".local", "share", "packy", "catalog", "v2", "zeta", "private", "selected.json"), []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	unreadable := "selected Catalog Snapshot of zeta/private has invalid identity"
	officialErr := "check Pack IDs against catalog zeta/private: " + unreadable
	privateErr := "latest release of zeta/private returned HTTP 404; the previous selection is unreadable: " + unreadable
	refresh("3 of 3 catalogs failed to refresh and keep their previous Catalog Snapshot",
		"packy catalog refresh: "+official+" failed and keeps Catalog Snapshot "+d+": "+officialErr+"\n"+
			"packy catalog refresh: acme/packs failed and keeps Catalog Snapshot "+c+": "+acmeErr+"\n"+
			"packy catalog refresh: zeta/private failed: "+privateErr+"\n",
		`{"schema_version":3,"report":"catalog-refresh","catalogs":[`+
			`{"repository":"`+official+`","result":"failed","snapshot_id":"`+d+`","error":{"code":"catalog_acquisition_failed","message":"`+officialErr+`"}},`+
			`{"repository":"acme/packs","result":"failed","snapshot_id":"`+c+`","error":{"code":"catalog_acquisition_failed","message":"`+acmeErr+`"}},`+
			`{"repository":"`+private+`","result":"failed","snapshot_id":null,"error":{"code":"catalog_acquisition_failed","message":"`+privateErr+`"}}]}`,
		[]string{official + " " + d + " " + officialErr, acme + " " + c + " " + acmeErr, private + "  " + privateErr},
	)
}

func TestTUICatalogAdapterPreservesSearchableSurfaceCapabilities(t *testing.T) {
	details := []capabilitypack.CatalogDetail{{
		Pack: capabilitypack.Pack{
			ID: "synthetic", Surfaces: []capabilitypack.Surface{capabilitypack.SurfaceClaude},
			Requires: capabilitypack.Requirements{Tools: []string{"pack-tool"}},
			Resources: []capabilitypack.Resource{{
				Kind: "skill", ID: "coordinate", Description: "Coordinate workers", RequiresTools: []string{"resource-tool"},
				Bindings: []capabilitypack.Binding{{
					Surface: capabilitypack.SurfaceClaude,
					Capabilities: []capabilitypack.SurfaceCapability{{
						Type:                          capabilitypack.SurfaceCapabilityExternalExecutableAcquisition,
						ExternalExecutableAcquisition: &capabilitypack.ExternalExecutableAcquisitionCapability{Tool: "capability-tool"},
					}},
				}},
			}},
		},
		ResourceInventory: []capabilitypack.DescriptiveResource{{
			Resource:    capabilitypack.ResourceIdentity{Kind: "skill", ID: "coordinate"},
			Description: "Coordinate workers", Role: capabilitypack.ResourceInventoryRoleOperational,
		}},
	}}

	packs := catalogPacksForTUI(details, nil, nil)
	if len(packs) != 1 || len(packs[0].Resources) != 1 {
		t.Fatalf("adapted catalog = %#v", packs)
	}
	resource := packs[0].Resources[0]
	if !slices.Equal(packs[0].Surfaces, []string{"claude"}) || !slices.Equal(packs[0].Requirements, []string{"pack-tool"}) {
		t.Fatalf("Pack search metadata = %#v", packs[0])
	}
	if resource.Identity != "skill:coordinate" || resource.Description != "Coordinate workers" || !slices.Contains(resource.Requirements, "resource-tool") {
		t.Fatalf("resource search metadata = %#v", resource)
	}
	if len(resource.SurfaceCapabilities) != 1 {
		t.Fatalf("surface capabilities = %#v", resource.SurfaceCapabilities)
	}
	capability := resource.SurfaceCapabilities[0]
	if capability.Surface != "claude" || capability.Type != "external-executable-acquisition" || capability.Tool != "capability-tool" {
		t.Fatalf("surface capability = %#v", capability)
	}
}

func TestTUIBackendPreviewsAndRecordsControlledRuntimeCheck(t *testing.T) {
	pack := testsupport.ExternalTool("tui-controlled-global")
	manifest := pack.Manifest()
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	opts := fixture.options
	makeSyntheticExternalToolObservable(t, &opts)
	resource := syntheticResource(t, pack, "skill", "memory")
	resourceID := resource.Kind + ":" + resource.ID
	if _, err := executeCommand(t, NewRootCommand(opts), "activate", manifest.ID, "--surface", "agents", "--resource", resourceID); err != nil {
		t.Fatal(err)
	}
	opts = opts.withDefaults()
	backend := newTUIBackend(opts, newWorkstationResolver(opts))
	beforeCheck, err := backend.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	packBefore := findTUIPack(beforeCheck.Global.Packs, manifest.ID)
	beforeIndex := slices.IndexFunc(packBefore.SurfaceStatuses, func(status tui.SurfaceStatus) bool { return status.Name == "agents" })
	if beforeIndex < 0 || !packBefore.SurfaceStatuses[beforeIndex].ControlledCheckActionAvailable {
		t.Fatalf("domain-owned controlled check action did not flow to TUI status: %#v", packBefore)
	}
	preview, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "check", PackID: manifest.ID, Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"}})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Operation != "check" || preview.ValidityIdentity == "" || preview.ProjectionRevision == "" || len(preview.Instructions) == 0 || len(preview.Resources) == 0 {
		t.Fatalf("controlled check preview = %#v", preview)
	}
	result, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: preview, ApprovedPhases: []string{"controlled-check"}, ControlledCheckResult: "positive"}, func(tui.ApplyProgress) {})
	if err != nil || !result.Verified {
		t.Fatalf("controlled check apply = %#v, %v", result, err)
	}
	dashboard, err := backend.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	packStatus := findTUIPack(dashboard.Global.Packs, manifest.ID)
	index := slices.IndexFunc(packStatus.SurfaceStatuses, func(status tui.SurfaceStatus) bool { return status.Name == "agents" })
	if index < 0 || packStatus.SurfaceStatuses[index].Usable != "true" || packStatus.SurfaceStatuses[index].ControlledCheckActionAvailable || packStatus.SurfaceStatuses[index].ControlledCheckState != "current" || packStatus.SurfaceStatuses[index].ControlledCheckResult != "true" || packStatus.SurfaceStatuses[index].ControlledCheckIdentity == "" {
		t.Fatalf("controlled check did not flow to TUI status: %#v", packStatus)
	}
}

func TestTUIBackendPreservesProjectControlledCheckActionMeaning(t *testing.T) {
	pack := testsupport.PortableAllSurfaces("tui-controlled-project")
	manifest := pack.Manifest()
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, pack)
	opts := fixture.options
	opts.Getwd = func() (string, error) { return project, nil }
	resource := syntheticResource(t, pack, "instruction", "guidance")
	resourceID := resource.Kind + ":" + resource.ID
	if output, err := executeCommand(t, NewRootCommand(opts), "install", manifest.ID, "--surface", "agents", "--resource", resourceID); err != nil {
		t.Fatalf("install synthetic project Pack: %v\n%s", err, output)
	}
	opts = opts.withDefaults()
	backend := newTUIBackend(opts, newWorkstationResolver(opts))
	dashboard, err := backend.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	packStatus := findTUIPack(dashboard.Project.Packs, manifest.ID)
	index := slices.IndexFunc(packStatus.SurfaceStatuses, func(status tui.SurfaceStatus) bool { return status.Name == "agents" })
	if index < 0 || !packStatus.SurfaceStatuses[index].ControlledCheckActionAvailable {
		t.Fatalf("project controlled check action did not flow to TUI status: %#v", packStatus)
	}
	preview, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "check", PackID: manifest.ID, Surface: "agents", Scope: "project", ProjectRoot: project, Selection: tui.Selection{Mode: "all"}})
	if err != nil {
		t.Fatal(err)
	}
	if result, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: preview, ApprovedPhases: []string{"controlled-check"}, ControlledCheckResult: "positive"}, func(tui.ApplyProgress) {}); err != nil || !result.Verified {
		t.Fatalf("record project controlled check = %#v, %v", result, err)
	}
	dashboard, err = backend.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	packStatus = findTUIPack(dashboard.Project.Packs, manifest.ID)
	index = slices.IndexFunc(packStatus.SurfaceStatuses, func(status tui.SurfaceStatus) bool { return status.Name == "agents" })
	if index < 0 || packStatus.SurfaceStatuses[index].ControlledCheckActionAvailable {
		t.Fatalf("current positive project check still offered an action: %#v", packStatus)
	}
}

func TestTUIProductionBackendKeepsProjectInspectionWhenGlobalStatusIsBlocked(t *testing.T) {
	pack := testsupport.PortableAllSurfaces("tui-project-inspection")
	project := t.TempDir()
	writeTestGitWorktree(t, project)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, pack)
	home := fixture.home
	stateFile := filepath.Join(home, ".packy", "packs.json")
	if err := os.MkdirAll(filepath.Dir(stateFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stateFile, []byte("not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	opts := fixture.options
	opts.Getwd = func() (string, error) { return project, nil }
	opts = opts.withDefaults()
	projectRoot, err := filepath.EvalSymlinks(project)
	if err != nil {
		t.Fatal(err)
	}

	dashboard, err := newTUIBackend(opts, newWorkstationResolver(opts)).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(dashboard.Setup.Blockers) != 1 || !strings.Contains(dashboard.Setup.Blockers[0].Cause, "global Pack status") {
		t.Fatalf("global status blocker missing or unclear: %#v", dashboard.Setup.Blockers)
	}
	if !dashboard.Project.Available || dashboard.Project.Root != projectRoot || len(dashboard.Project.Packs) == 0 {
		t.Fatalf("global status blocker hid unaffected project inspection: %#v", dashboard.Project)
	}
}

func TestTUIProductionBackendPreviewsFullAndPartialSelectionWithoutMutatingState(t *testing.T) {
	synthetic := testsupport.SkillVariants("tui-selection")
	manifest := synthetic.Manifest()
	projectRoot := t.TempDir()
	writeTestGitWorktree(t, projectRoot)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, synthetic)
	home := fixture.home
	opts := fixture.options
	opts.Getwd = func() (string, error) { return projectRoot, nil }
	opts = opts.withDefaults()
	backend := newTUIBackend(opts, newWorkstationResolver(opts))
	dashboard, err := backend.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	pack := findTUIPack(dashboard.Global.Packs, manifest.ID)
	if pack == nil {
		t.Fatal("synthetic Pack missing from isolated catalog")
	}
	var root string
	for _, resource := range pack.Resources {
		if resource.Role == "root" || resource.Role == "operational" {
			root = resource.Identity
			break
		}
	}
	if root == "" {
		t.Fatalf("synthetic Pack exposes no operational root: %#v", pack.Resources)
	}
	before := snapshotTree(t, home)
	if _, err := backend.Preview(context.Background(), tui.PreviewRequest{PackID: manifest.ID, Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"}}); err == nil || !strings.Contains(err.Error(), "operation") {
		t.Fatalf("missing lifecycle operation was accepted: %v", err)
	}

	full, err := backend.Preview(context.Background(), tui.PreviewRequest{
		Operation: "activate", PackID: manifest.ID, Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"},
	})
	if err != nil {
		t.Fatal(err)
	}
	partial, err := backend.Preview(context.Background(), tui.PreviewRequest{
		Operation: "activate", PackID: manifest.ID, Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "custom", Roots: []string{root}},
	})
	if err != nil {
		t.Fatal(err)
	}
	project, err := backend.Preview(context.Background(), tui.PreviewRequest{
		Operation: "install", PackID: manifest.ID, Surface: "agents", Scope: "project", ProjectRoot: projectRoot, Selection: tui.Selection{Mode: "all"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if full.ID == "" || full.Digest == "" || full.PackID != manifest.ID || full.Surface != "agents" || full.Scope != "global" || full.Selection.Mode != "all" {
		t.Fatalf("full-Pack preview omitted its immutable exact target: %#v", full)
	}
	if partial.ID == "" || partial.Digest == "" || partial.Selection.Mode != "custom" || !slices.Equal(partial.Selection.Roots, []string{root}) {
		t.Fatalf("partial preview omitted its exact selected root: %#v", partial)
	}
	if len(full.Resources) == 0 || len(partial.Resources) == 0 {
		t.Fatalf("preview omitted resource closure: full=%#v partial=%#v", full.Resources, partial.Resources)
	}
	if project.ID == "" || project.PackID != manifest.ID || project.Surface != "agents" || project.Scope != "project" || project.Operation != "install" {
		t.Fatalf("project preview omitted its immutable exact target: %#v", project)
	}
	effectKinds := make(map[string]bool)
	for _, effect := range project.Effects {
		effectKinds[effect.Kind] = true
	}
	for _, kind := range []string{"project-manifest", "project-lock", "project-notices"} {
		if !effectKinds[kind] {
			t.Fatalf("project preview omitted %s effect: %#v", kind, project.Effects)
		}
	}
	diffFacts := append(append(append(append([]string{}, project.Diff.Added...), project.Diff.Changed...), project.Diff.Removed...), project.Diff.Retained...)
	for _, target := range []string{project.Effects[0].Target, project.Effects[1].Target, project.Effects[2].Target} {
		if target == "" || !slices.Contains(diffFacts, target) {
			t.Fatalf("project preview omitted exact effect target %q from diff: %#v", target, project.Diff)
		}
	}
	if after := snapshotTree(t, home); after != before {
		t.Fatalf("immutable previews mutated HOME\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestTUIProductionBackendRejectsStaleApprovalAndAppliesAnExactGlobalActivation(t *testing.T) {
	synthetic := testsupport.SkillVariants("tui-exact-activation")
	manifest := synthetic.Manifest()
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, synthetic)
	home := fixture.home
	opts := fixture.options
	opts = opts.withDefaults()
	backend := newTUIBackend(opts, newWorkstationResolver(opts))
	preview, err := backend.Preview(context.Background(), tui.PreviewRequest{
		Operation: "activate", PackID: manifest.ID, Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"},
	})
	if err != nil {
		t.Fatal(err)
	}
	approved := make([]string, 0)
	for _, phase := range preview.Phases {
		if phase.ApprovalRequired {
			approved = append(approved, phase.Kind)
		}
	}
	before := snapshotTree(t, home)
	stale := preview
	stale.Digest = "superseded-digest"
	result, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: stale, ApprovedPhases: approved}, func(tui.ApplyProgress) {})
	if err == nil || result.Stage != "revalidation" || !strings.Contains(err.Error(), "fresh preview") {
		t.Fatalf("stale Apply = result %#v, err %v; want revalidation failure", result, err)
	}
	if after := snapshotTree(t, home); after != before {
		t.Fatalf("stale Apply mutated HOME\nbefore:\n%s\nafter:\n%s", before, after)
	}

	var progress []string
	result, err = backend.Apply(context.Background(), tui.ApplyRequest{Preview: preview, ApprovedPhases: approved}, func(update tui.ApplyProgress) {
		progress = append(progress, update.Phase)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Verified || result.Stage != "verification" || !strings.Contains(result.Summary, manifest.ID) || !slices.Equal(progress, []string{"revalidation", "apply", "verification"}) {
		t.Fatalf("activation result/progress = %#v / %v", result, progress)
	}
	dashboard, err := backend.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	pack := findTUIPack(dashboard.Global.Packs, manifest.ID)
	if pack == nil {
		t.Fatal("fresh status omitted synthetic Pack")
	}
	index := slices.IndexFunc(pack.SurfaceStatuses, func(status tui.SurfaceStatus) bool { return status.Name == "agents" })
	if index < 0 || pack.SurfaceStatuses[index].Configured != "true" {
		t.Fatalf("fresh status did not observe activation: %#v", pack)
	}
}

func TestTUIProductionBackendInstallsThenPersonallyActivatesInTheCurrentProject(t *testing.T) {
	synthetic := testsupport.PortableAllSurfaces("tui-project-install")
	manifest := synthetic.Manifest()
	project := filepath.Join(t.TempDir(), "project")
	writeTestGitWorktree(t, project)
	otherProject := filepath.Join(t.TempDir(), "other-project")
	writeTestGitWorktree(t, otherProject)
	currentDirectory := project
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, synthetic)
	home := fixture.home
	opts := fixture.options
	opts.Getwd = func() (string, error) { return currentDirectory, nil }
	opts = opts.withDefaults()
	backend := newTUIBackend(opts, newWorkstationResolver(opts))
	if _, err := backend.Preview(context.Background(), tui.PreviewRequest{
		Operation: "install", PackID: manifest.ID, Surface: "agents", Scope: "project", ProjectRoot: otherProject, Selection: tui.Selection{Mode: "all"},
	}); err == nil || !strings.Contains(err.Error(), "current Git project") {
		t.Fatalf("project preview accepted a different Git repository: %v", err)
	}
	install, err := backend.Preview(context.Background(), tui.PreviewRequest{
		Operation: "install", PackID: manifest.ID, Surface: "claude", Scope: "project", ProjectRoot: project, Selection: tui.Selection{Mode: "all"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if install.Operation != "install" || install.Disposition != "previewable" || len(install.Resources) == 0 || len(install.Effects) == 0 || len(install.Phases) != 1 {
		t.Fatalf("project install preview = %#v", install)
	}
	for _, effect := range install.Effects {
		if !slices.ContainsFunc(install.Phases[0].Actions, func(action string) bool { return strings.Contains(action, effect.Target) }) {
			t.Fatalf("project consent omitted exact effect target %q: %#v", effect.Target, install.Phases[0])
		}
	}
	beforeProject, beforeHome := snapshotTree(t, project), snapshotTree(t, home)
	wrongTarget := install
	wrongTarget.ProjectRoot = otherProject
	result, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: wrongTarget, ApprovedPhases: requiredTUIPhases(install)}, func(tui.ApplyProgress) {})
	if err == nil || result.Stage != "revalidation" || !strings.Contains(err.Error(), "current Git project") {
		t.Fatalf("project Apply accepted a different current repository: %#v, %v", result, err)
	}
	if snapshotTree(t, project) != beforeProject || snapshotTree(t, home) != beforeHome {
		t.Fatal("wrong-current-project Apply mutated project or personal state")
	}
	stale := install
	stale.Digest = "stale-install"
	result, err = backend.Apply(context.Background(), tui.ApplyRequest{Preview: stale, ApprovedPhases: requiredTUIPhases(install)}, func(tui.ApplyProgress) {})
	if err == nil || result.Stage != "revalidation" || !strings.Contains(err.Error(), "fresh preview") {
		t.Fatalf("stale project install = %#v, %v", result, err)
	}
	if snapshotTree(t, project) != beforeProject || snapshotTree(t, home) != beforeHome {
		t.Fatal("stale project install mutated project or personal state")
	}

	var progress []string
	result, err = backend.Apply(context.Background(), tui.ApplyRequest{Preview: install, ApprovedPhases: requiredTUIPhases(install)}, func(update tui.ApplyProgress) {
		progress = append(progress, update.Phase)
	})
	if err != nil || !result.Verified || result.FollowUpOperation != "" || result.RuntimeActivation != "not required" || !slices.Equal(progress, []string{"revalidation", "apply", "verification"}) {
		t.Fatalf("project install result/progress = %#v / %v / %v", result, progress, err)
	}
	for _, path := range []string{"packy.json", "packy.lock.json", "PACKY-NOTICES.md"} {
		if _, err := os.Stat(filepath.Join(project, path)); err != nil {
			t.Fatalf("project installation omitted %s: %v", path, err)
		}
	}

	dashboard, err := backend.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	pack := findTUIPack(dashboard.Project.Packs, manifest.ID)
	index := slices.IndexFunc(pack.SurfaceStatuses, func(status tui.SurfaceStatus) bool { return status.Name == "claude" })
	if index < 0 || pack.SurfaceStatuses[index].Installation != "installed" {
		t.Fatalf("fresh project status did not retain project installation: %#v", pack)
	}
}

func TestTUIProductionBackendCoordinatesPersonalDeactivationAndUninstallsAnInstalledProjectPack(t *testing.T) {
	synthetic := testsupport.PortableAllSurfaces("tui-project-uninstall")
	manifest := synthetic.Manifest()
	project := filepath.Join(t.TempDir(), "project")
	writeTestGitWorktree(t, project)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, synthetic)
	opts := fixture.options
	opts.Getwd = func() (string, error) { return project, nil }
	opts = opts.withDefaults()
	backend := newTUIBackend(opts, newWorkstationResolver(opts))

	install, err := backend.Preview(context.Background(), tui.PreviewRequest{
		Operation: "install", PackID: manifest.ID, Surface: "claude", Scope: "project", ProjectRoot: project, Selection: tui.Selection{Mode: "all"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: install, ApprovedPhases: requiredTUIPhases(install)}, func(tui.ApplyProgress) {}); err != nil {
		t.Fatal(err)
	}
	preview, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "uninstall", PackID: manifest.ID, Surface: "claude", Scope: "project", ProjectRoot: project})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Operation != "uninstall" || preview.Disposition != "previewable" || preview.Surface != "claude" || !slices.Equal(requiredTUIPhases(preview), []string{"destructive-cleanup"}) {
		t.Fatalf("project uninstall preview = %#v", preview)
	}
	for _, target := range []string{"packy.json", "packy.lock.json", "PACKY-NOTICES.md"} {
		if !slices.Contains(preview.Diff.Removed, target) {
			t.Fatalf("project uninstall preview omitted contract %q: %#v", target, preview)
		}
	}
	if len(preview.PendingActions) != 0 {
		t.Fatalf("project uninstall preview introduced an unrelated runtime prerequisite: %#v", preview.PendingActions)
	}
	for _, effect := range preview.Effects {
		if effect.Target != "" && !slices.ContainsFunc(preview.Phases[0].Actions, func(action string) bool { return strings.Contains(action, effect.Target) }) {
			t.Fatalf("destructive consent omitted exact effect target %q: %#v", effect.Target, preview.Phases[0])
		}
	}

	before := snapshotTree(t, project)
	stale := preview
	stale.Digest = "stale-project-uninstall"
	result, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: stale, ApprovedPhases: requiredTUIPhases(preview)}, func(tui.ApplyProgress) {})
	if err == nil || result.Stage != "revalidation" || !strings.Contains(err.Error(), "fresh preview") {
		t.Fatalf("stale project uninstall = %#v, %v", result, err)
	}
	if after := snapshotTree(t, project); after != before {
		t.Fatalf("stale project uninstall mutated project\nbefore:\n%s\nafter:\n%s", before, after)
	}

	var progress []string
	result, err = backend.Apply(context.Background(), tui.ApplyRequest{Preview: preview, ApprovedPhases: requiredTUIPhases(preview)}, func(update tui.ApplyProgress) { progress = append(progress, update.Phase) })
	if err != nil || !result.Verified || !strings.Contains(result.Summary, "Uninstalled "+manifest.ID) || !slices.Equal(progress, []string{"revalidation", "apply", "verification"}) {
		t.Fatalf("project uninstall result = %#v / %v / %v", result, progress, err)
	}
	for _, target := range []string{"packy.json", "packy.lock.json"} {
		if _, err := os.Stat(filepath.Join(project, target)); !os.IsNotExist(err) {
			t.Fatalf("verified uninstall retained %s: %v", target, err)
		}
	}
	dashboard, err := backend.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	pack := findTUIPack(dashboard.Project.Packs, manifest.ID)
	index := slices.IndexFunc(pack.SurfaceStatuses, func(status tui.SurfaceStatus) bool { return status.Name == "claude" })
	if index < 0 || (pack.SurfaceStatuses[index].Installation != "" && pack.SurfaceStatuses[index].Installation != "absent") || pack.SurfaceStatuses[index].Runtime == "active" {
		t.Fatalf("fresh status did not verify complete uninstall: %#v", pack)
	}
}

func TestTUIProductionBackendShowsProjectUninstallDriftAndRefusesApply(t *testing.T) {
	synthetic := testsupport.PortableAllSurfaces("tui-project-drift")
	manifest := synthetic.Manifest()
	project := filepath.Join(t.TempDir(), "project")
	writeTestGitWorktree(t, project)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, synthetic)
	opts := fixture.options
	opts.Getwd = func() (string, error) { return project, nil }
	opts = opts.withDefaults()
	backend := newTUIBackend(opts, newWorkstationResolver(opts))
	install, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "install", PackID: manifest.ID, Surface: "claude", Scope: "project", ProjectRoot: project, Selection: tui.Selection{Mode: "all"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: install, ApprovedPhases: requiredTUIPhases(install)}, func(tui.ApplyProgress) {}); err != nil {
		t.Fatal(err)
	}
	projectionPath := syntheticProjectProjectionTarget(t, project)
	if err := os.WriteFile(projectionPath, []byte("operator edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotTree(t, project)
	preview, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "uninstall", PackID: manifest.ID, Surface: "claude", Scope: "project", ProjectRoot: project})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Disposition != "blocked" || len(preview.Blockers) == 0 || len(requiredTUIPhases(preview)) != 0 || !slices.ContainsFunc(preview.Blockers, func(blocker tui.PreviewBlocker) bool { return blocker.Kind == "project_drift" }) {
		t.Fatalf("drifted project uninstall did not fail closed: %#v", preview)
	}
	if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: preview}, func(tui.ApplyProgress) {}); err == nil {
		t.Fatal("blocked project uninstall Apply succeeded")
	}
	if after := snapshotTree(t, project); after != before {
		t.Fatalf("blocked project uninstall mutated the project\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func TestTUIBackendUninstallSelectedSurfaceRetainsOtherSurface(t *testing.T) {
	synthetic := testsupport.CapabilityRich("tui-selected-surface")
	packID := synthetic.ID()
	shared := synthetic.OperationalResource()
	agentsOnly := testsupport.ResourceIdentity{Kind: "instruction", ID: "guidance"}
	project := filepath.Join(t.TempDir(), "project")
	writeTestGitWorktree(t, project)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{interactive: true, approve: true}, synthetic)
	opts := fixture.options
	opts.Getwd = func() (string, error) { return project, nil }
	installs := []struct {
		surface string
		roots   []string
	}{
		{surface: "agents", roots: []string{agentsOnly.String(), shared.String()}},
		{surface: "claude", roots: []string{shared.String()}},
	}
	for _, current := range installs {
		args := []string{"install", packID, "--surface", current.surface}
		for _, root := range current.roots {
			args = append(args, "--resource", root)
		}
		if output, installErr := executeCommand(t, NewRootCommand(opts), args...); installErr != nil {
			t.Fatalf("install %s synthetic Pack: %v\n%s", current.surface, installErr, output)
		}
	}
	opts = opts.withDefaults()
	backend := newTUIBackend(opts, newWorkstationResolver(opts))
	before, err := capabilitypack.LoadProjectInstallation(project)
	if err != nil {
		t.Fatal(err)
	}
	type projectionKey struct {
		resource capabilitypack.ResourceIdentity
		target   string
	}
	projectionSurfaces := map[projectionKey]map[capabilitypack.Surface]bool{}
	for _, projection := range before.Lock.Projections {
		if projection.OwnerPack != packID || projection.Target == "PACKY-NOTICES.md" {
			continue
		}
		key := projectionKey{resource: projection.Resource, target: projection.Target}
		if projectionSurfaces[key] == nil {
			projectionSurfaces[key] = map[capabilitypack.Surface]bool{}
		}
		projectionSurfaces[key][projection.Surface] = true
	}
	var removedTarget, retainedTarget string
	for key, surfaces := range projectionSurfaces {
		switch {
		case surfaces[capabilitypack.SurfaceClaude]:
			retainedTarget = key.target
		case surfaces[capabilitypack.SurfaceAgents] && !surfaces[capabilitypack.SurfaceClaude]:
			removedTarget = key.target
		}
	}
	if removedTarget == "" || retainedTarget == "" || removedTarget == retainedTarget {
		t.Fatalf("synthetic installation lacks distinct removed/retained projections: %#v", before.Lock.Projections)
	}
	preview, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "uninstall", PackID: packID, Surface: "agents", Scope: "project", ProjectRoot: project})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Surface != "agents" || !slices.Contains(preview.Diff.Changed, "packy.json") || !slices.Contains(preview.Diff.Changed, "packy.lock.json") || !slices.Contains(preview.Diff.Removed, removedTarget) || slices.Contains(preview.Diff.Removed, retainedTarget) {
		t.Fatalf("selected-surface uninstall preview = %#v", preview)
	}
	result, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: preview, ApprovedPhases: requiredTUIPhases(preview)}, func(tui.ApplyProgress) {})
	if err != nil || !result.Verified || !strings.Contains(result.Summary, "from agents") || !slices.Contains(result.Details, "Other installed surfaces remain independently installed") {
		t.Fatalf("selected-surface uninstall result = %#v, %v", result, err)
	}
	installation, err := capabilitypack.LoadProjectInstallation(project)
	if err != nil {
		t.Fatal(err)
	}
	if len(installation.Manifest.Packs) != 1 || !slices.Equal(installation.Manifest.Packs[0].Surfaces, []capabilitypack.Surface{capabilitypack.SurfaceClaude}) {
		t.Fatalf("selected-surface uninstall changed retained intent: %#v", installation.Manifest.Packs)
	}
	if len(installation.Lock.Receipts) != 1 || installation.Lock.Receipts[0].Surface != capabilitypack.SurfaceClaude {
		t.Fatalf("selected-surface uninstall retained wrong receipts: %#v", installation.Lock.Receipts)
	}
	if _, err := os.Stat(filepath.Join(project, filepath.FromSlash(removedTarget))); !os.IsNotExist(err) {
		t.Fatalf("selected-surface uninstall retained Agents-only target %s: %v", removedTarget, err)
	}
	for _, retained := range []string{"packy.json", "packy.lock.json", retainedTarget} {
		if _, err := os.Stat(filepath.Join(project, retained)); err != nil {
			t.Fatalf("selected-surface uninstall removed retained %s: %v", retained, err)
		}
	}
}

func TestTUIProductionBackendUpdatesAnOlderGlobalPack(t *testing.T) {
	for _, surface := range []string{"agents", "claude"} {
		t.Run(surface, func(t *testing.T) {
			synthetic := testsupport.SkillVariants("tui-global-update")
			manifest := synthetic.Manifest()
			fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, synthetic)
			opts := fixture.options
			outsideProject := t.TempDir()
			opts.Getwd = func() (string, error) { return outsideProject, nil }
			opts = opts.withDefaults()
			backend := newTUIBackend(opts, newWorkstationResolver(opts))
			activate, err := backend.Preview(context.Background(), tui.PreviewRequest{
				Operation: "activate", PackID: manifest.ID, Surface: surface, Scope: "global", Selection: tui.Selection{Mode: "all"},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: activate, ApprovedPhases: requiredTUIPhases(activate)}, func(tui.ApplyProgress) {}); err != nil {
				t.Fatal(err)
			}
			if err := synthetic.Candidate().WriteCatalog(fixture.catalogRoot); err != nil {
				t.Fatal(err)
			}
			before := snapshotTree(t, fixture.home)
			dashboard, err := backend.Load(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(dashboard.Setup.Blockers) != 0 {
				t.Fatalf("older installed version blocked the dashboard: %#v", dashboard.Setup.Blockers)
			}
			pack := findTUIPack(dashboard.Global.Packs, manifest.ID)
			if pack == nil {
				t.Fatal("installed Pack missing from dashboard")
			}
			index := slices.IndexFunc(pack.SurfaceStatuses, func(status tui.SurfaceStatus) bool { return status.Name == surface })
			if index < 0 || !pack.SurfaceStatuses[index].UpdateAvailable || pack.SurfaceStatuses[index].InstalledVersion != manifest.Version {
				t.Fatalf("older installed version did not offer Update: %#v", pack)
			}
			if pack.SurfaceStatuses[index].Drift != 0 || pack.SurfaceStatuses[index].Ownership == 0 {
				t.Fatalf("catalog changes replaced receipt evidence: %#v", pack.SurfaceStatuses[index])
			}
			if after := snapshotTree(t, fixture.home); after != before {
				t.Fatal("loading status changed the installed Pack")
			}
			if surface != "agents" {
				return
			}
			update, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "update", PackID: manifest.ID, Surface: surface, Scope: "global"})
			if err != nil {
				t.Fatal(err)
			}
			if update.PackVersion != synthetic.CandidateVersion() {
				t.Fatalf("update targets %s, want %s", update.PackVersion, synthetic.CandidateVersion())
			}
			if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: update, ApprovedPhases: requiredTUIPhases(update)}, func(tui.ApplyProgress) {}); err != nil {
				t.Fatal(err)
			}
			dashboard, err = backend.Load(context.Background())
			if err != nil || len(dashboard.Setup.Blockers) != 0 {
				t.Fatalf("updated dashboard: %#v, %v", dashboard.Setup, err)
			}
			pack = findTUIPack(dashboard.Global.Packs, manifest.ID)
			if pack == nil || slices.ContainsFunc(pack.SurfaceStatuses, func(status tui.SurfaceStatus) bool { return status.Name == surface && status.UpdateAvailable }) {
				t.Fatalf("updated Pack still offers Update: %#v", pack)
			}
		})
	}
}

func TestTUIProductionBackendUpdatesAnInstalledProjectPack(t *testing.T) {
	synthetic := testsupport.PortableAllSurfaces("tui-project-update")
	manifest := synthetic.Manifest()
	project := filepath.Join(t.TempDir(), "project")
	writeTestGitWorktree(t, project)
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, synthetic)
	opts := fixture.options
	opts.Getwd = func() (string, error) { return project, nil }
	backend := newTUIBackend(opts.withDefaults(), newWorkstationResolver(opts.withDefaults()))

	install, err := backend.Preview(context.Background(), tui.PreviewRequest{
		Operation: "install", PackID: manifest.ID, Surface: "agents", Scope: "project", ProjectRoot: project, Selection: tui.Selection{Mode: "all"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: install, ApprovedPhases: requiredTUIPhases(install)}, func(tui.ApplyProgress) {}); err != nil {
		t.Fatal(err)
	}

	noOp, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "update", PackID: manifest.ID, Surface: "agents", Scope: "project", ProjectRoot: project})
	if err != nil {
		t.Fatal(err)
	}
	if noOp.Disposition != "converged" || len(requiredTUIPhases(noOp)) != 0 {
		t.Fatalf("catalog-current project update was not an explicit no-op: %#v", noOp)
	}

	updatedVersion := synthetic.CandidateVersion()
	if err := synthetic.Candidate().WriteCatalog(fixture.catalogRoot); err != nil {
		t.Fatal(err)
	}

	dashboard, err := backend.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	pack := findTUIPack(dashboard.Project.Packs, manifest.ID)
	index := slices.IndexFunc(pack.SurfaceStatuses, func(status tui.SurfaceStatus) bool { return status.Name == "agents" })
	if index < 0 || !pack.SurfaceStatuses[index].UpdateAvailable {
		t.Fatalf("updated catalog did not offer a synthetic Pack update: %#v", pack)
	}

	update, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "update", PackID: manifest.ID, Surface: "agents", Scope: "project", ProjectRoot: project})
	if err != nil {
		t.Fatal(err)
	}
	if update.Disposition != "previewable" || update.PackVersion != updatedVersion {
		t.Fatalf("project update preview = %#v", update)
	}
	if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: update, ApprovedPhases: requiredTUIPhases(update)}, func(tui.ApplyProgress) {}); err != nil {
		t.Fatal(err)
	}
	installation, err := capabilitypack.LoadProjectInstallation(project)
	if err != nil {
		t.Fatal(err)
	}
	if len(installation.Manifest.Packs) != 1 || installation.Manifest.Packs[0].Version != updatedVersion {
		t.Fatalf("project update did not record the selected Pack version: %#v", installation.Manifest.Packs)
	}
}
func TestTUIProductionBackendPreviewsNoOpUpdateAndAppliesPartialThenCompleteDeactivation(t *testing.T) {
	synthetic := testsupport.CapabilityRich("tui-partial-deactivation")
	manifest := synthetic.Manifest()
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, synthetic)
	opts := fixture.options
	opts = opts.withDefaults()
	backend := newTUIBackend(opts, newWorkstationResolver(opts))

	activate, err := backend.Preview(context.Background(), tui.PreviewRequest{
		Operation: "activate", PackID: manifest.ID, Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "custom", Client: "codex", Roots: []string{"agent:reviewer", "skill:helper"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: activate, ApprovedPhases: requiredTUIPhases(activate)}, func(tui.ApplyProgress) {}); err != nil {
		t.Fatal(err)
	}

	update, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "update", PackID: manifest.ID, Surface: "agents", Scope: "global"})
	if err != nil {
		t.Fatal(err)
	}
	if update.Operation != "update" || update.Disposition != "converged" {
		t.Fatalf("catalog-current update = %#v; want explicit no-op", update)
	}

	resource := syntheticResource(t, synthetic, "agent", "reviewer")
	root := resource.Kind + ":" + resource.ID
	partial, err := backend.Preview(context.Background(), tui.PreviewRequest{
		Operation: "deactivate", PackID: manifest.ID, Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "custom", Roots: []string{root}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if partial.Operation != "deactivate" || partial.Disposition != "applicable" || !slices.Equal(partial.Selection.Roots, []string{root}) || len(partial.Diff.Removed) == 0 || len(partial.Diff.Retained) == 0 {
		t.Fatalf("partial deactivation preview = %#v", partial)
	}
	if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: partial, ApprovedPhases: requiredTUIPhases(partial)}, func(tui.ApplyProgress) {}); err != nil {
		t.Fatal(err)
	}

	retained, err := capabilitypack.NewFileActivationStore(filepath.Join(fixture.home, ".packy", "packs.json")).LoadSnapshot(context.Background(), capabilitypack.SurfaceAgents)
	if err != nil {
		t.Fatal(err)
	}
	for _, intent := range retained.Intents {
		if intent.PackID != manifest.ID {
			continue
		}
		if intent.Selection.Client != "" || !slices.Equal(intent.Selection.Roots, []capabilitypack.ResourceIdentity{{Kind: "skill", ID: "helper"}}) {
			t.Fatalf("partial removal changed retained selection: %#v", intent)
		}
		if slices.ContainsFunc(intent.Resources, func(resource capabilitypack.ResourceIdentity) bool {
			return resource.Kind == "instruction" || resource.Kind == "agent"
		}) {
			t.Fatalf("partial removal broadened retained resources: %#v", intent.Resources)
		}
	}

	beforeReaddition := snapshotTree(t, fixture.home)
	readd := tui.PreviewRequest{Operation: "activate", PackID: manifest.ID, Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "custom", Roots: []string{"agent:reviewer"}}}
	if _, err := backend.Preview(context.Background(), readd); err == nil || snapshotTree(t, fixture.home) != beforeReaddition {
		t.Fatalf("role readdition reused removed client authority or mutated state: %v", err)
	}
	readd.Selection.Client = "codex"
	readded, err := backend.Preview(context.Background(), readd)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: readded, ApprovedPhases: requiredTUIPhases(readded)}, func(tui.ApplyProgress) {}); err != nil {
		t.Fatal(err)
	}

	complete, err := backend.Preview(context.Background(), tui.PreviewRequest{
		Operation: "deactivate", PackID: manifest.ID, Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "all"},
	})
	if err != nil {
		t.Fatal(err)
	}
	stale := complete
	stale.Digest = "stale"
	if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: stale, ApprovedPhases: requiredTUIPhases(complete)}, func(tui.ApplyProgress) {}); err == nil || !strings.Contains(err.Error(), "fresh preview") {
		t.Fatalf("stale deactivation err = %v", err)
	}
	result, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: complete, ApprovedPhases: requiredTUIPhases(complete)}, func(tui.ApplyProgress) {})
	if err != nil || !result.Verified || !strings.Contains(result.Summary, "Deactivated") {
		t.Fatalf("complete deactivation = %#v, %v", result, err)
	}
	state, err := capabilitypack.NewFileActivationStore(capabilitypack.NewStateLayout(fixture.home).File()).LoadSnapshot(context.Background(), capabilitypack.SurfaceAgents)
	if err != nil {
		t.Fatal(err)
	}
	if state.Intent.Active || slices.ContainsFunc(state.Intents, func(intent capabilitypack.ActivationIntent) bool {
		return intent.PackID == manifest.ID && intent.Active
	}) || slices.ContainsFunc(state.Ownership, func(ownership capabilitypack.ProjectionOwnership) bool { return ownership.PackID == manifest.ID }) {
		t.Fatalf("fresh activation state retained deactivated Pack: %#v", state)
	}
}

func TestTUIProductionBackendShowsDriftAndFailsDeactivationClosed(t *testing.T) {
	synthetic := testsupport.ExternalTool("tui-global-drift")
	manifest := synthetic.Manifest()
	fixture := newSyntheticCLIFixture(t, &fakeTerminal{}, synthetic)
	home := fixture.home
	opts := fixture.options
	makeSyntheticExternalToolObservable(t, &opts)
	opts = opts.withDefaults()
	backend := newTUIBackend(opts, newWorkstationResolver(opts))
	resource := syntheticResource(t, synthetic, "skill", "memory")
	resourceID := resource.Kind + ":" + resource.ID
	activate, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "activate", PackID: manifest.ID, Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "custom", Roots: []string{resourceID}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: activate, ApprovedPhases: requiredTUIPhases(activate)}, func(tui.ApplyProgress) {}); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(home, ".agents", "skills", resource.ID, "SKILL.md")
	if err := os.Remove(target); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("operator edit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := snapshotTree(t, home)
	dashboard, err := backend.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	pack := findTUIPack(dashboard.Global.Packs, manifest.ID)
	index := slices.IndexFunc(pack.SurfaceStatuses, func(status tui.SurfaceStatus) bool { return status.Name == "agents" })
	if index < 0 || !pack.SurfaceStatuses[index].UpdateAvailable {
		t.Fatalf("drifted active selection did not offer Update: %#v", pack)
	}
	preview, err := backend.Preview(context.Background(), tui.PreviewRequest{Operation: "deactivate", PackID: manifest.ID, Surface: "agents", Scope: "global", Selection: tui.Selection{Mode: "custom", Roots: []string{resourceID}}})
	if err != nil {
		t.Fatal(err)
	}
	if preview.Disposition == "applicable" || len(preview.Blockers) == 0 {
		t.Fatalf("drifted deactivation did not fail closed: %#v", preview)
	}
	if _, err := backend.Apply(context.Background(), tui.ApplyRequest{Preview: preview, ApprovedPhases: requiredTUIPhases(preview)}, func(tui.ApplyProgress) {}); err == nil {
		t.Fatal("drifted mixed deactivation unexpectedly applied")
	}
	if after := snapshotTree(t, home); after != before {
		t.Fatalf("drift preview mutated HOME\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

func requiredTUIPhases(preview tui.Preview) []string {
	result := []string{}
	for _, phase := range preview.Phases {
		if phase.ApprovalRequired {
			result = append(result, phase.Kind)
		}
	}
	return result
}

func makeSyntheticExternalToolObservable(t *testing.T, opts *Options) {
	t.Helper()
	executable := writeEngramExecutable(t, filepath.Join(t.TempDir(), "bin"), "engram version 1.19.0")
	opts.Runner = &fakeRunner{path: map[string]string{"engram": executable}}
	env := opts.Env.(MapEnv)
	env["PATH"] = filepath.Dir(executable)
}

func findTUIPack(packs []tui.Pack, id string) *tui.Pack {
	for _, pack := range packs {
		if pack.ID == id {
			return &pack
		}
	}
	return nil
}
