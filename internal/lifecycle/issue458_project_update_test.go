package lifecycle

import (
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/receipt"
)

func TestProjectUpdateAvailabilityRequiresAnIntactOlderInstallation(t *testing.T) {
	tests := []struct {
		name         string
		installation ProjectInstallationState
		installed    string
		catalog      string
		want         bool
	}{
		{name: "older installed Pack", installation: ProjectInstallationInstalled, installed: "1.0.0", catalog: "1.0.1", want: true},
		{name: "catalog current", installation: ProjectInstallationInstalled, installed: "1.0.1", catalog: "1.0.1"},
		{name: "drifted", installation: ProjectInstallationDrifted, installed: "1.0.0", catalog: "1.0.1"},
		{name: "blocked", installation: ProjectInstallationBlocked, installed: "1.0.0", catalog: "1.0.1"},
		{name: "absent installed version", installation: ProjectInstallationInstalled, catalog: "1.0.1"},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := ProjectUpdateAvailable(test.installation, test.installed, test.catalog); got != test.want {
				t.Fatalf("ProjectUpdateAvailable(%q, %q, %q) = %v, want %v", test.installation, test.installed, test.catalog, got, test.want)
			}
		})
	}
}

func TestIssue458ClassifiesSensitiveVersionChangesForFreshPersonalActivation(t *testing.T) {
	oldHook := receipt.ProjectSensitiveDisclosure{Category: receipt.ProjectActivationAuthentication, Surface: pack.SurfaceAgents, Resource: pack.ResourceIdentity{Kind: "lifecycle", ID: "memory"}, Detail: "hook:memory"}
	newMCP := receipt.ProjectSensitiveDisclosure{Category: receipt.ProjectActivationTrust, Surface: pack.SurfaceClaude, Resource: pack.ResourceIdentity{Kind: "agent", ID: "memory"}, Detail: "mcp:memory"}
	prior := ProjectLockProposal{Receipts: []receipt.InstalledPackReceipt{{Pack: receipt.InstalledPackIdentity{ID: "memory", Version: "1.0.0"}, Surface: pack.SurfaceAgents}}, Sensitive: []receipt.ProjectSensitiveDisclosure{oldHook}}
	desired := ProjectLockProposal{Receipts: []receipt.InstalledPackReceipt{{Pack: receipt.InstalledPackIdentity{ID: "memory", Version: "2.0.0"}, Surface: pack.SurfaceAgents}}, Sensitive: []receipt.ProjectSensitiveDisclosure{oldHook, newMCP}}

	changes := projectSensitiveChanges(prior, desired, pack.SurfaceAgents)
	if len(changes) != 1 || changes[0].Change != "changed" || changes[0].Resource != oldHook.Resource {
		t.Fatalf("sensitive changes = %#v", changes)
	}
	for _, change := range changes {
		if !strings.Contains(change.Detail, "fresh personal project activation") {
			t.Fatalf("sensitive change omitted reactivation disclosure: %#v", change)
		}
	}
}

func TestIssue626DerivedProjectPackUsesSemanticVersionPrecedence(t *testing.T) {
	pack := deriveProjectManifestPack(ProjectManifestPack{ID: "app", SurfaceIntents: []ProjectSurfaceIntent{
		{Surface: pack.SurfaceAgents, Version: "1.0.0-alpha.2", Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}, Aliases: []receipt.SurfaceAlias{}},
		{Surface: pack.SurfaceClaude, Version: "1.0.0-alpha.10", Selection: pack.ResourceSelection{Mode: pack.SelectionAll, Roots: []pack.ResourceIdentity{}}, Aliases: []receipt.SurfaceAlias{}},
	}})
	if pack.Version != "1.0.0-alpha.10" {
		t.Fatalf("derived version = %q, want semantic maximum", pack.Version)
	}
}
