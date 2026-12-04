package capabilitypack_test

import (
	"time"

	"github.com/yersonargotev/packy/internal/capabilitypack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
)

// projectInstallDeps installs Packs of catalog through adapter on every
// surface, with the contract in files when contract is nil.
func projectInstallDeps(catalog capabilitypack.Catalog, contract projectcontract.Store, packyHome string, adapter capabilitypack.SurfaceAdapter) projectinstall.Deps {
	if contract == nil {
		contract = projectcontract.Files{}
	}
	return projectinstall.Deps{
		Catalog: catalog, Contract: contract, Clock: func() time.Time { return testObservedAt }, PackyHome: packyHome,
		Adapters: map[capabilitypack.Surface]capabilitypack.SurfaceAdapter{capabilitypack.SurfaceAgents: adapter, capabilitypack.SurfaceClaude: adapter},
	}
}

// projectUninstallDeps uninstalls through adapters, with the contract in
// files when contract is nil.
func projectUninstallDeps(contract projectcontract.Store, packyHome string, adapters map[capabilitypack.Surface]capabilitypack.SurfaceAdapter) projectinstall.Deps {
	if contract == nil {
		contract = projectcontract.Files{}
	}
	return projectinstall.Deps{Contract: contract, Clock: func() time.Time { return testObservedAt }, PackyHome: packyHome, Adapters: adapters}
}
