package lifecycle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestIssue876RetiredSurfaceAndCapabilityAreRejected(t *testing.T) {
	retired := pack.Surface("opencode")
	if slices.Contains(pack.SupportedSurfaces(), retired) {
		t.Error("retired surface is advertised")
	}
	if err := pack.ValidateV3Surfaces([]pack.Surface{retired}); err == nil {
		t.Error("catalog accepts retired surface")
	}
	binding := pack.Binding{Surface: pack.SurfaceAgents, Name: "guide", Invocation: "$guide", Projection: "skill", Mode: "native", Sharing: "exclusive", Capabilities: []pack.SurfaceCapability{{Type: "opencode-primary-prompt"}}}
	if err := pack.ValidateBindingV3(pack.Resource{Kind: "skill"}, binding, nil); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Errorf("retired capability: %v", err)
	}
}

func TestIssue876RetiredReceiptContractsFailClosed(t *testing.T) {
	retired := pack.Surface("opencode")
	installed := receipt.InstalledPackReceipt{Pack: receipt.InstalledPackIdentity{ID: "reviewed", Version: "1.0.0"}, Surface: retired}
	if _, err := receipt.ActivationDocumentFromReceipts(receipt.InstalledReceiptDocument{SchemaVersion: 1, Receipts: []receipt.InstalledPackReceipt{installed}}); err == nil || !strings.Contains(err.Error(), "unsupported CLI surface") {
		t.Fatalf("global receipt: %v", err)
	}
	if err := validateProjectReceipts([]receipt.InstalledPackReceipt{installed}); err == nil || !strings.Contains(err.Error(), "unsupported CLI surface") {
		t.Fatalf("project receipt: %v", err)
	}
	store := receipt.NewFileActivationStore(filepath.Join(t.TempDir(), "state", "packs.json"))
	if _, err := store.SaveSnapshot(context.Background(), retired, 0, receipt.ActivationState{}); err == nil {
		t.Fatal("saved a retired surface")
	}
	if _, err := os.Stat(filepath.Dir(store.Path)); !os.IsNotExist(err) {
		t.Fatalf("invalid save created state: %v", err)
	}
}

func TestIssue876RetiredPersonalStateBlocksProjectInstallAndApply(t *testing.T) {
	for _, afterPreview := range []bool{false, true} {
		t.Run(fmt.Sprint("after-preview=", afterPreview), func(t *testing.T) {
			project, packyHome := t.TempDir(), t.TempDir()
			p := pack.Pack{ID: "orphan-race", Version: "1.0.0", Surfaces: []pack.Surface{pack.SurfaceAgents}, ReadinessObligations: []pack.ReadinessObligation{}, Requires: pack.Requirements{Tools: []string{}}, Resources: []pack.Resource{}, Contract: pack.Contract{OptionalModes: []pack.OptionalMode{}}}
			adapter := &fakeSurfaceAdapter{}
			deps := Deps{Catalog: pack.Catalog{Packs: []pack.Pack{p}}}
			request := ProjectInstallRequest{PackID: p.ID, Surface: pack.SurfaceAgents, ProjectRoot: project, PackyHome: packyHome, Selection: pack.ResourceSelection{Mode: pack.SelectionAll}}
			preview, err := PreviewProjectInstall(context.Background(), deps, request, adapter)
			if err != nil || preview.Disposition != ProjectInstallPreviewable {
				t.Fatalf("initial preview: %v %+v", err, preview)
			}
			// Model an old binary's valid receipt without asking the current writer to accept it.
			saveIssue797Orphan(t, packyHome, project, p.ID, pack.SurfaceAgents)
			directory, err := projectActivationDirectory(packyHome, project)
			if err != nil {
				t.Fatal(err)
			}
			oldPath := filepath.Join(directory, projectActivationStateFile(p.ID, pack.SurfaceAgents))
			data, err := os.ReadFile(oldPath)
			if err != nil {
				t.Fatal(err)
			}
			data = []byte(strings.ReplaceAll(string(data), `"agents"`, `"opencode"`))
			retiredPath := filepath.Join(directory, projectActivationStateFile(p.ID, pack.Surface("opencode")))
			if err := os.WriteFile(retiredPath, data, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(oldPath); err != nil {
				t.Fatal(err)
			}
			if afterPreview {
				_, err = RepreviewProjectInstall(context.Background(), deps, preview, adapter)
			} else {
				_, err = PreviewProjectInstall(context.Background(), deps, request, adapter)
			}
			if err == nil || !strings.Contains(err.Error(), "unsupported CLI surface") {
				t.Fatalf("retired personal receipt accepted: %v", err)
			}
			for _, file := range []string{"packy.json", "packy.lock.json", "PACKY-NOTICES.md"} {
				if _, err := os.Stat(filepath.Join(project, file)); !os.IsNotExist(err) {
					t.Fatalf("rejection wrote %s: %v", file, err)
				}
			}
			if got, err := os.ReadFile(retiredPath); err != nil || string(got) != string(data) {
				t.Fatalf("retired receipt changed: %v", err)
			}
		})
	}
}
