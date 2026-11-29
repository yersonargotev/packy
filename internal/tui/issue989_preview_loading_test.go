package tui_test

import (
	"errors"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/yersonargotev/packy/internal/tui"
)

func pressKey(model tea.Model, code rune) (tea.Model, tea.Cmd) {
	return model.Update(tea.KeyPressMsg(tea.Key{Code: code}))
}

func pressText(model tea.Model, text string) (tea.Model, tea.Cmd) {
	return model.Update(tea.KeyPressMsg(tea.Key{Code: rune(text[0]), Text: text}))
}

func screen(t *testing.T, model tea.Model) string {
	t.Helper()
	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatalf("View panicked: %v", recovered)
		}
	}()
	return ansi.Strip(model.View().Content)
}

func updatablePack(id string) tui.Pack {
	return tui.Pack{ID: id, Version: "2.0.0", SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Active: true, UpdateAvailable: true}}}
}

func projectUpdatablePack(id string) tui.Pack {
	return tui.Pack{ID: id, Version: "2.0.0", SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true, Installation: "partial", UpdateAvailable: true}}}
}

func echoPreview(request tui.PreviewRequest, phases ...string) tui.Preview {
	preview := tui.Preview{ID: request.PackID + "-plan", Digest: request.PackID + "-plan", Operation: request.Operation, Disposition: "applicable", PackID: request.PackID, PackVersion: "2.0.0", Surface: request.Surface, Scope: request.Scope, ProjectRoot: request.ProjectRoot, Selection: request.Selection}
	if request.Scope == "project" {
		preview.Disposition = "previewable"
	}
	for _, phase := range phases {
		preview.Phases = append(preview.Phases, tui.PreviewPhase{Kind: phase, ApprovalRequired: true})
	}
	return preview
}

func TestIssue989KeysWhilePreviewLoadsNeitherActNorHideThePreview(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: []tui.Pack{updatablePack("alpha"), updatablePack("beta")}}}}
	backend.previewFor = func(request tui.PreviewRequest) (tui.Preview, error) {
		return echoPreview(request, "reversible-local"), nil
	}
	model := loadModel(t, backend)
	model, _ = pressKey(model, tea.KeyEnter)
	model, _ = pressKey(model, tea.KeyDown)
	model, previewCommand := pressKey(model, tea.KeyEnter)
	if view := screen(t, model); !strings.Contains(view, "Creating immutable preview") {
		t.Fatalf("update did not show the loading preview:\n%s", view)
	}
	for _, press := range []func(tea.Model) (tea.Model, tea.Cmd){
		func(m tea.Model) (tea.Model, tea.Cmd) { return pressKey(m, tea.KeyDown) },
		func(m tea.Model) (tea.Model, tea.Cmd) { return pressKey(m, tea.KeyEnter) },
		func(m tea.Model) (tea.Model, tea.Cmd) { return pressText(m, "r") },
		func(m tea.Model) (tea.Model, tea.Cmd) { return pressKey(m, tea.KeyTab) },
	} {
		var command tea.Cmd
		model, command = press(model)
		if command != nil {
			t.Fatal("a key pressed while the preview loads started work")
		}
		if view := screen(t, model); !strings.Contains(view, "Creating immutable preview") {
			t.Fatalf("a key pressed while the preview loads left the loading screen:\n%s", view)
		}
	}
	model = runModelCommand(t, model, previewCommand)
	if view := screen(t, model); !strings.Contains(view, "Immutable lifecycle preview") || strings.Contains(view, "Choose lifecycle action") {
		t.Fatalf("landed preview is hidden:\n%s", view)
	}
	model, _ = pressKey(model, tea.KeyEnter)
	if view := screen(t, model); !strings.Contains(view, "Consent 1 of 1") {
		t.Fatalf("Enter on the preview did not show its consent:\n%s", view)
	}
	model, _ = pressKey(model, tea.KeyEscape)
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: 'r', Text: "r"}))
	if len(backend.previewRequests) != 2 || backend.previewRequests[1].PackID != "alpha" || backend.previewRequests[1].Operation != "update" {
		t.Fatalf("regenerating alpha's update preview requested %#v", backend.previewRequests)
	}
	if backend.loads != 1 || len(backend.applyRequests) != 0 {
		t.Fatalf("keys while loading reached the dashboard: loads=%d applies=%d", backend.loads, len(backend.applyRequests))
	}
}

func TestIssue989EscCancelsALoadingPreviewAndKeepsProjectScope(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"},
		Global:  tui.Scope{Available: true, Packs: []tui.Pack{updatablePack("globalpack")}},
		Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{projectUpdatablePack("projpack")}},
	}}
	backend.previewFor = func(request tui.PreviewRequest) (tui.Preview, error) {
		return echoPreview(request, "project-update"), nil
	}
	model := loadModel(t, backend)
	model, _ = pressKey(model, tea.KeyTab)
	model, previewCommand := pressKey(model, tea.KeyEnter)
	model, _ = pressKey(model, tea.KeyEscape)
	if view := screen(t, model); strings.Contains(view, "Creating immutable preview") || !strings.Contains(view, "Current project · selected") {
		t.Fatalf("Esc did not return to the project dashboard:\n%s", view)
	}
	model = runModelCommand(t, model, previewCommand)
	if err := backend.previewContexts[0].Err(); err == nil {
		t.Fatal("Esc did not cancel the preview request")
	}
	if view := screen(t, model); strings.Contains(view, "Immutable lifecycle preview") || !strings.Contains(view, "Current project · selected") {
		t.Fatalf("canceled preview replaced the project dashboard:\n%s", view)
	}
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 2 || backend.previewRequests[1].PackID != "projpack" || backend.previewRequests[1].Scope != "project" {
		t.Fatalf("preview after canceling targeted %#v", backend.previewRequests)
	}
}

func TestIssue989CanceledPreviewResultCannotReplaceAnOpenConsent(t *testing.T) {
	backend := &fakeBackend{dashboard: tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{projectUpdatablePack("alpha"), projectUpdatablePack("beta")}}}}
	backend.previewFor = func(request tui.PreviewRequest) (tui.Preview, error) {
		if request.PackID == "beta" {
			return echoPreview(request, "project-update", "destructive-cleanup"), nil
		}
		return echoPreview(request, "project-update"), nil
	}
	model := loadModel(t, backend)
	model, _ = pressKey(model, tea.KeyTab)
	model, alphaPreview := pressKey(model, tea.KeyEnter)
	model, _ = pressKey(model, tea.KeyEscape)
	model, _ = pressKey(model, tea.KeyDown)
	model, betaPreview := pressKey(model, tea.KeyEnter)
	model = runModelCommand(t, model, betaPreview)
	model, _ = pressKey(model, tea.KeyEnter)
	model, _ = pressKey(model, tea.KeyEnter)
	if view := screen(t, model); !strings.Contains(view, "Consent 2 of 2") {
		t.Fatalf("beta consent did not reach its second phase:\n%s", view)
	}
	model = runModelCommand(t, model, alphaPreview)
	if view := screen(t, model); !strings.Contains(view, "Consent 2 of 2") || !strings.Contains(view, "destructive-cleanup") {
		t.Fatalf("canceled alpha preview replaced beta's consent:\n%s", view)
	}
	model, _ = pressKey(model, tea.KeyTab)
	model, applyCommand := pressKey(model, tea.KeyEnter)
	runModelCommand(t, model, applyCommand)
	if len(backend.applyRequests) != 1 {
		t.Fatalf("applies = %#v", backend.applyRequests)
	}
	request := backend.applyRequests[0]
	if request.Preview.PackID != "beta" || strings.Join(request.ApprovedPhases, ",") != "project-update,destructive-cleanup" {
		t.Fatalf("apply mixed previews: Pack %s approvals %v", request.Preview.PackID, request.ApprovedPhases)
	}
}

func TestIssue989RetryAfterFailedApplyPreviewsTheFailedPackWhenRowsShift(t *testing.T) {
	alpha := tui.Pack{ID: "alpha", Version: "1.0.0", CatalogState: "retained", SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: false, Active: true, InstalledVersion: "1.0.0"}}}
	beta := updatablePack("beta")
	backend := &fakeBackend{}
	backend.load = func() (tui.Dashboard, error) {
		packs := []tui.Pack{alpha, beta}
		if backend.loads > 1 {
			packs = []tui.Pack{beta}
		}
		return tui.Dashboard{Health: tui.Health{Status: "healthy"}, Global: tui.Scope{Available: true, Packs: packs}}, nil
	}
	backend.previewFor = func(request tui.PreviewRequest) (tui.Preview, error) {
		return echoPreview(request, "reversible-local"), nil
	}
	backend.applyResult, backend.applyErr = tui.ApplyResult{Stage: "verification"}, errors.New("verification failed")
	model := loadModel(t, backend)
	model, _ = pressKey(model, tea.KeyEnter)
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = pressKey(model, tea.KeyEnter)
	model, applyCommand := pressKey(model, tea.KeyEnter)
	model = runModelCommand(t, model, applyCommand)
	runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 2 || backend.previewRequests[1].PackID != "alpha" || backend.previewRequests[1].Operation != "deactivate" {
		t.Fatalf("retry after alpha's failed deactivation requested %#v", backend.previewRequests)
	}
}

func TestIssue989PersonalActivationFollowUpTargetsTheInstalledPack(t *testing.T) {
	fresh := func(id string) tui.Pack {
		return tui.Pack{ID: id, Version: "1.0.0", Resources: []tui.Resource{{Identity: "skill:review", Role: "root"}}, SurfaceStatuses: []tui.SurfaceStatus{{Name: "agents", Supported: true}}}
	}
	installed := fresh("beta")
	installed.SurfaceStatuses = []tui.SurfaceStatus{{Name: "agents", Supported: true, Installation: "installed", Runtime: "pending"}}
	backend := &fakeBackend{}
	backend.load = func() (tui.Dashboard, error) {
		project := tui.Scope{Available: true, Root: "/workspace/project", Packs: []tui.Pack{fresh("beta")}}
		if backend.loads > 1 {
			project.Packs = []tui.Pack{fresh("alpha"), installed}
		}
		return tui.Dashboard{Health: tui.Health{Status: "healthy"}, Project: project}, nil
	}
	backend.previewFor = func(request tui.PreviewRequest) (tui.Preview, error) {
		if request.Operation == "install" {
			return echoPreview(request, "project-install"), nil
		}
		return echoPreview(request, "trust"), nil
	}
	backend.applyFor = func(request tui.ApplyRequest, _ func(tui.ApplyProgress)) (tui.ApplyResult, error) {
		if request.Preview.Operation == "install" {
			return tui.ApplyResult{Stage: "verification", Verified: true, FollowUpOperation: "activate"}, nil
		}
		return tui.ApplyResult{Stage: "verification", Verified: true}, nil
	}
	model := loadModel(t, backend)
	model, _ = pressKey(model, tea.KeyTab)
	model, _ = pressKey(model, tea.KeyEnter)
	model, _ = pressKey(model, tea.KeyTab)
	model = runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	model, _ = pressKey(model, tea.KeyEnter)
	model, applyCommand := pressKey(model, tea.KeyEnter)
	model = runModelCommand(t, model, applyCommand)
	runModelMessage(t, model, tea.KeyPressMsg(tea.Key{Code: tea.KeyEnter}))
	if len(backend.previewRequests) != 2 {
		t.Fatalf("preview requests = %#v", backend.previewRequests)
	}
	followUp := backend.previewRequests[1]
	if followUp.Operation != "activate" || followUp.PackID != "beta" || followUp.Scope != "project" || followUp.ProjectRoot != "/workspace/project" {
		t.Fatalf("personal activation follow-up requested %#v", followUp)
	}
}
