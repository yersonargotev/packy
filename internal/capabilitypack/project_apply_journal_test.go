package capabilitypack_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/agents"
	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/capabilitypack/testsupport"
	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/localprojection"
)

type crashPhase string

const (
	crashBeforeFirstWrite crashPhase = "before the first write"
	crashMidBatch         crashPhase = "mid non-lock batch"
	crashBeforeLock       crashPhase = "after non-lock writes before the lock"
	crashAfterLock        crashPhase = "after the lock before journal deletion"
)

var errCrash = errors.New("simulated crash")

// crashingAdapter panics at one phase of a project Apply, leaving the files on
// disk as a SIGKILL there would.
type crashingAdapter struct {
	capabilitypack.SurfaceAdapter
	phase crashPhase
}

func (a crashingAdapter) ApplyProjections(ctx context.Context, actions []capabilitypack.ProjectionAction) *capabilitypack.ProjectionActionError {
	lock := slices.ContainsFunc(actions, func(action capabilitypack.ProjectionAction) bool {
		return action.Kind == capabilitypack.ActionProjectLockFile
	})
	switch {
	case a.phase == crashBeforeFirstWrite:
		panic(errCrash)
	case a.phase == crashMidBatch && !lock:
		half := (len(actions) + 1) / 2
		if err := a.SurfaceAdapter.ApplyProjections(ctx, actions[:half]); err != nil {
			return err
		}
		if half < len(actions) {
			interruptCommit(actions[half].Target)
		}
		panic(errCrash)
	case a.phase == crashBeforeLock && lock:
		panic(errCrash)
	case a.phase == crashAfterLock && lock:
		if err := a.SurfaceAdapter.ApplyProjections(ctx, actions); err != nil {
			return err
		}
		panic(errCrash)
	}
	return a.SurfaceAdapter.ApplyProjections(ctx, actions)
}

// interruptCommit leaves target as a batch does when it stops between moving
// the current target to its backup and publishing the staged replacement.
func interruptCommit(target string) {
	stage, backup := localprojection.StagePaths(target)
	if _, err := os.Lstat(target); err == nil {
		if err := os.Rename(target, backup); err != nil {
			panic(err)
		}
	}
	if err := os.WriteFile(stage, []byte("partial"), 0o600); err != nil {
		panic(err)
	}
}

func crash(t *testing.T, run func() error) {
	t.Helper()
	var recovered any
	var err error
	func() {
		defer func() { recovered = recover() }()
		err = run()
	}()
	if recovered != errCrash {
		t.Fatalf("Apply was not interrupted: recovered=%v err=%v", recovered, err)
	}
}

type journalHarness struct {
	t                 *testing.T
	project           string
	packyHome         string
	current, upgraded capabilitypack.Facade
	currentAdapter    capabilitypack.SurfaceAdapter
	upgradedAdapter   capabilitypack.SurfaceAdapter
}

const (
	journalAlpha = "journal-alpha"
	journalBeta  = "journal-beta"
)

func newJournalHarness(t *testing.T) *journalHarness {
	t.Helper()
	alpha := testsupport.SkillVariants(journalAlpha, testsupport.SurfaceAgents)
	beta := testsupport.PortableAllSurfaces(journalBeta)
	upgradedAlpha := alpha.WithVariantBytes(testsupport.SurfaceAgents, "SKILL.md", []byte("---\nname: guide\ndescription: Reviewed guide.\n---\n\nreviewed agents update\n")).Candidate()
	h := &journalHarness{t: t, project: t.TempDir(), packyHome: filepath.Join(t.TempDir(), ".packy")}
	h.current, h.currentAdapter = journalCatalog(t, alpha, beta)
	h.upgraded, h.upgradedAdapter = journalCatalog(t, upgradedAlpha, beta)
	return h
}

func journalCatalog(t *testing.T, fixtures ...testsupport.Fixture) (capabilitypack.Facade, capabilitypack.SurfaceAdapter) {
	t.Helper()
	bundle := t.TempDir()
	for _, fixture := range fixtures {
		if err := fixture.WriteCatalog(bundle); err != nil {
			t.Fatal(err)
		}
	}
	catalog, err := capabilitypack.DiscoverForDurableIntents(context.Background(), bundle)
	if err != nil {
		t.Fatal(err)
	}
	return capabilitypack.NewFacade(catalog), agents.NewSurfaceAdapter(bundle, filepath.Join(t.TempDir(), "skills"), filepath.Join(t.TempDir(), "roles"), "")
}

func identityAdapter(adapter capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter {
	return adapter
}

func (h *journalHarness) install(packID string, wrap func(capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter) error {
	adapter := wrap(h.currentAdapter)
	preview, err := h.current.PreviewProjectInstall(context.Background(), capabilitypack.ProjectInstallRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents, ProjectRoot: h.project, PackyHome: h.packyHome}, adapter)
	if err != nil {
		return err
	}
	if preview.Disposition != capabilitypack.ProjectInstallPreviewable {
		h.t.Fatalf("install %s preview = %s blockers=%#v", packID, preview.Disposition, preview.Blockers)
	}
	_, err = h.current.ApplyProjectInstall(context.Background(), capabilitypack.ProjectInstallApplyRequest{Preview: preview, PackyHome: h.packyHome, Adapter: adapter})
	return err
}

func (h *journalHarness) update(packID string, wrap func(capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter) error {
	adapter := wrap(h.upgradedAdapter)
	preview, err := h.upgraded.PreviewProjectUpdate(context.Background(), capabilitypack.ProjectUpdateRequest{PackID: packID, Surface: capabilitypack.SurfaceAgents, ProjectRoot: h.project, PackyHome: h.packyHome}, adapter)
	if err != nil {
		return err
	}
	if preview.Disposition != capabilitypack.ProjectInstallPreviewable {
		h.t.Fatalf("update %s preview = %s blockers=%#v", packID, preview.Disposition, preview.Blockers)
	}
	_, err = h.upgraded.ApplyProjectInstall(context.Background(), capabilitypack.ProjectInstallApplyRequest{Preview: preview, PackyHome: h.packyHome, Adapter: adapter, DestructiveCleanupApproved: true})
	return err
}

func (h *journalHarness) uninstall(packID string, wrap func(capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter) error {
	adapters := offlineProjectUninstallAdapters()
	preview, err := capabilitypack.PreviewProjectUninstall(context.Background(), capabilitypack.ProjectUninstallRequest{ObservedAt: testObservedAt, PackID: packID, ProjectRoot: h.project}, adapters)
	if err != nil {
		return err
	}
	if preview.Disposition != capabilitypack.ProjectInstallPreviewable {
		h.t.Fatalf("uninstall %s preview = %s blockers=%#v", packID, preview.Disposition, preview.Blockers)
	}
	for surface, adapter := range adapters {
		adapters[surface] = wrap(adapter)
	}
	_, err = capabilitypack.ApplyProjectUninstall(context.Background(), capabilitypack.ProjectUninstallApplyRequest{Preview: preview, PackyHome: h.packyHome, Adapters: adapters})
	return err
}

func (h *journalHarness) must(err error) {
	h.t.Helper()
	if err != nil {
		h.t.Fatal(err)
	}
}

func (h *journalHarness) recover() (capabilitypack.ProjectRecovery, error) {
	return capabilitypack.RecoverProjectApply(context.Background(), capabilitypack.ProjectRecoveryRequest{
		ProjectRoot: h.project, PackyHome: h.packyHome,
		Adapter: capabilitypack.NewProjectSurfaceAdapterSet(offlineProjectUninstallAdapters(), capabilitypack.SurfaceAgents),
	})
}

func (h *journalHarness) journals() []string {
	h.t.Helper()
	matches, err := filepath.Glob(filepath.Join(h.packyHome, "projects", "*", "apply-journal", "*"))
	if err != nil {
		h.t.Fatal(err)
	}
	return matches
}

// projectFiles maps each project file to its mode and content and each link to
// its target. It skips directories, which are structure, not content.
func projectFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			link, err := os.Readlink(path)
			files[filepath.ToSlash(relative)] = "link:" + link
			return err
		}
		data, err := os.ReadFile(path)
		files[filepath.ToSlash(relative)] = info.Mode().String() + ":" + string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func diffProjectFiles(want, got map[string]string) []string {
	var differences []string
	for path, content := range want {
		if got[path] != content {
			differences = append(differences, "changed or missing "+path)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			differences = append(differences, "unexpected "+path)
		}
	}
	slices.Sort(differences)
	return differences
}

func (h *journalHarness) installedPacks() []string {
	h.t.Helper()
	status, err := capabilitypack.InspectProjectStatus(context.Background(), capabilitypack.ProjectStatusRequest{ObservedAt: testObservedAt, ProjectRoot: h.project, PackyHome: h.packyHome, Adapters: map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{capabilitypack.SurfaceAgents: h.currentAdapter}})
	if err != nil {
		h.t.Fatalf("project status: %v", err)
	}
	var packs []string
	for _, pack := range status.Packs {
		if pack.Installation != capabilitypack.ProjectInstallationInstalled {
			h.t.Fatalf("%s is %s after recovery: %#v", pack.Pack.ID, pack.Installation, pack.Blockers)
		}
		packs = append(packs, pack.Pack.ID+"@"+pack.Pack.Version)
	}
	slices.Sort(packs)
	return packs
}

type journalScenario struct {
	name      string
	operation string
	packID    string
	setup     func(*journalHarness)
	run       func(*journalHarness, func(capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter) error
	installed []string
}

func journalScenarios() []journalScenario {
	alphaV1, alphaV2, beta := journalAlpha+"@1.0.0", journalAlpha+"@1.0.1", journalBeta+"@1.0.0"
	return []journalScenario{
		{
			name: "first install", operation: "install", packID: journalAlpha,
			setup: func(*journalHarness) {},
			run: func(h *journalHarness, wrap func(capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter) error {
				return h.install(journalAlpha, wrap)
			},
			installed: []string{alphaV1},
		},
		{
			name: "second-Pack install", operation: "install", packID: journalBeta,
			setup: func(h *journalHarness) { h.must(h.install(journalAlpha, identityAdapter)) },
			run: func(h *journalHarness, wrap func(capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter) error {
				return h.install(journalBeta, wrap)
			},
			installed: []string{alphaV1, beta},
		},
		{
			name: "update", operation: "update", packID: journalAlpha,
			setup: func(h *journalHarness) { h.must(h.install(journalAlpha, identityAdapter)) },
			run: func(h *journalHarness, wrap func(capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter) error {
				return h.update(journalAlpha, wrap)
			},
			installed: []string{alphaV2},
		},
		{
			name: "partial uninstall", operation: "uninstall", packID: journalAlpha,
			setup: func(h *journalHarness) {
				h.must(h.install(journalAlpha, identityAdapter))
				h.must(h.install(journalBeta, identityAdapter))
			},
			run: func(h *journalHarness, wrap func(capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter) error {
				return h.uninstall(journalAlpha, wrap)
			},
			installed: []string{beta},
		},
		{
			name: "last-Pack uninstall", operation: "uninstall", packID: journalAlpha,
			setup: func(h *journalHarness) { h.must(h.install(journalAlpha, identityAdapter)) },
			run: func(h *journalHarness, wrap func(capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter) error {
				return h.uninstall(journalAlpha, wrap)
			},
		},
	}
}

func TestInterruptedProjectApplyRecoversBeforeTheNextCommandConverges(t *testing.T) {
	for _, scenario := range journalScenarios() {
		for _, phase := range []crashPhase{crashBeforeFirstWrite, crashMidBatch, crashBeforeLock, crashAfterLock} {
			t.Run(scenario.name+"/"+string(phase), func(t *testing.T) {
				h := newJournalHarness(t)
				scenario.setup(h)
				prior := projectFiles(t, h.project)
				crash(t, func() error {
					return scenario.run(h, func(adapter capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter {
						return crashingAdapter{SurfaceAdapter: adapter, phase: phase}
					})
				})
				if len(h.journals()) != 1 {
					t.Errorf("interrupted Apply left journal files %v, want one journal", h.journals())
				}

				recovery, err := h.recover()
				if err != nil {
					t.Fatalf("recover interrupted %s: %v", scenario.operation, err)
				}
				if phase != crashAfterLock {
					if differences := diffProjectFiles(prior, projectFiles(t, h.project)); len(differences) > 0 {
						t.Fatalf("recovery did not restore the prior project state: %v", differences)
					}
				}
				if recovery.Operation != scenario.operation || recovery.PackID != scenario.packID || recovery.Committed != (phase == crashAfterLock) {
					t.Fatalf("recovery = %#v, want %s of %s committed=%v", recovery, scenario.operation, scenario.packID, phase == crashAfterLock)
				}
				if phase != crashAfterLock {
					h.must(scenario.run(h, identityAdapter))
				}
				if journals := h.journals(); len(journals) != 0 {
					t.Fatalf("journal remains after recovery and Apply: %v", journals)
				}
				if got := h.installedPacks(); !slices.Equal(got, scenario.installed) {
					t.Fatalf("installed Packs = %v, want %v", got, scenario.installed)
				}
				for path := range projectFiles(t, h.project) {
					if strings.Contains(path, ".packy-stage-") {
						t.Fatalf("batch residue %s remains after recovery", path)
					}
				}
			})
		}
	}
}

func TestProjectRecoveryKeepsEveryFileAndTheJournalWhenAJournaledTargetChanged(t *testing.T) {
	h := newJournalHarness(t)
	crash(t, func() error {
		return h.install(journalAlpha, func(adapter capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter {
			return crashingAdapter{SurfaceAdapter: adapter, phase: crashBeforeLock}
		})
	})
	edited := filepath.Join(h.project, ".agents", "skills", "guide", "SKILL.md")
	if err := os.WriteFile(edited, []byte("edited after the crash\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := projectFiles(t, h.project)
	journals := h.journals()

	_, err := h.recover()
	if code := failurecode.Of(err); code != "project_recovery_conflict" {
		t.Fatalf("recovery error = %v (code %s), want project_recovery_conflict", err, code)
	}
	if len(journals) != 1 || !strings.Contains(err.Error(), ".agents/skills/guide") || !strings.Contains(err.Error(), journals[0]) {
		t.Fatalf("conflict %q does not name the changed path and the journal %v", err, journals)
	}
	if differences := diffProjectFiles(before, projectFiles(t, h.project)); len(differences) > 0 {
		t.Fatalf("conflicting recovery changed files: %v", differences)
	}
	if got := h.journals(); !slices.Equal(got, journals) {
		t.Fatalf("conflicting recovery changed the journal: %v, want %v", got, journals)
	}
}

func TestProjectStatusReportsAnInterruptedApplyWithoutChangingFiles(t *testing.T) {
	h := newJournalHarness(t)
	h.must(h.install(journalAlpha, identityAdapter))
	crash(t, func() error {
		return h.install(journalBeta, func(adapter capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter {
			return crashingAdapter{SurfaceAdapter: adapter, phase: crashMidBatch}
		})
	})
	before := projectFiles(t, h.project)
	journals := h.journals()

	_, err := capabilitypack.InspectProjectStatus(context.Background(), capabilitypack.ProjectStatusRequest{ObservedAt: testObservedAt, ProjectRoot: h.project, PackyHome: h.packyHome, Adapters: map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{capabilitypack.SurfaceAgents: h.currentAdapter}})
	report := capabilitypack.JSONProjectFailureFor("status", "command", err)
	if report.Error.Code != "project_apply_interrupted" || !strings.Contains(report.Error.Message, "interrupted") || !strings.Contains(report.Error.Message, capabilitypack.ProjectApplyInterruptedRemediation) {
		t.Fatalf("status failure = %#v, want an interrupted install of %s", report.Error, journalBeta)
	}
	if differences := diffProjectFiles(before, projectFiles(t, h.project)); len(differences) > 0 {
		t.Fatalf("status changed files: %v", differences)
	}
	if got := h.journals(); len(got) != 1 || !slices.Equal(got, journals) {
		t.Fatalf("status changed the journal: %v, want %v", got, journals)
	}
}

func TestProjectApplyLeavesNoJournalAfterItVerifiesOrRollsBack(t *testing.T) {
	h := newJournalHarness(t)
	h.must(h.install(journalAlpha, identityAdapter))
	if journals := h.journals(); len(journals) != 0 {
		t.Fatalf("verified install left journal %v", journals)
	}
	err := h.install(journalBeta, func(adapter capabilitypack.SurfaceAdapter) capabilitypack.SurfaceAdapter {
		return failingLockAdapter{SurfaceAdapter: adapter}
	})
	var mutation capabilitypack.ProjectMutationError
	if !errors.As(err, &mutation) || !mutation.RollbackVerified {
		t.Fatalf("failed lock publication = %v, want a verified rollback", err)
	}
	if journals := h.journals(); len(journals) != 0 {
		t.Fatalf("verified rollback left journal %v", journals)
	}
}

type failingLockAdapter struct {
	capabilitypack.SurfaceAdapter
}

func (a failingLockAdapter) ApplyProjections(ctx context.Context, actions []capabilitypack.ProjectionAction) *capabilitypack.ProjectionActionError {
	for _, action := range actions {
		if action.Kind == capabilitypack.ActionProjectLockFile {
			return &capabilitypack.ProjectionActionError{ID: action.ID, Err: errors.New("lock publication failed")}
		}
	}
	return a.SurfaceAdapter.ApplyProjections(ctx, actions)
}
