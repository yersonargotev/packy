package capabilitypack

import (
	"testing"

	"github.com/yersonargotev/packy/internal/failurecode"
	"github.com/yersonargotev/packy/internal/projectcontract"
)

func TestProjectWithoutManifestIsNotInstalledWithoutItsPath(t *testing.T) {
	_, err := LoadProjectInstallation(projectcontract.Files{}, t.TempDir())
	if err == nil || err.Error() != "project has no packy.json" || failurecode.Of(err) != failurecode.NotInstalled {
		t.Fatalf("LoadProjectInstallation() = %v (%s)", err, failurecode.Of(err))
	}
}
