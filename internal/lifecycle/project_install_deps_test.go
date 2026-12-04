package lifecycle_test

import (
	"time"

	"github.com/yersonargotev/packy/internal/lifecycle"
	"github.com/yersonargotev/packy/internal/pack"
	"github.com/yersonargotev/packy/internal/projectcontract"
	"github.com/yersonargotev/packy/internal/projectinstall"
)

// projectInstallDeps installs Packs of catalog through adapter on every
// surface, with the contract in files when contract is nil.
func projectInstallDeps(catalog pack.Catalog, contract projectcontract.Store, packyHome string, adapter lifecycle.SurfaceAdapter) projectinstall.Deps {
	if contract == nil {
		contract = projectcontract.Files{}
	}
	return projectinstall.Deps{
		Catalog: catalog, Contract: contract, Clock: func() time.Time { return testObservedAt }, PackyHome: packyHome,
		Adapters: map[pack.Surface]lifecycle.SurfaceAdapter{pack.SurfaceAgents: adapter, pack.SurfaceClaude: adapter},
	}
}

// projectUninstallDeps uninstalls through adapters, with the contract in
// files when contract is nil.
func projectUninstallDeps(contract projectcontract.Store, packyHome string, adapters map[pack.Surface]lifecycle.SurfaceAdapter) projectinstall.Deps {
	if contract == nil {
		contract = projectcontract.Files{}
	}
	return projectinstall.Deps{Contract: contract, Clock: func() time.Time { return testObservedAt }, PackyHome: packyHome, Adapters: adapters}
}
