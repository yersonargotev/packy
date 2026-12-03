package capabilitypack

import (
	"fmt"
	"path/filepath"
)

// ValidatePackContent validates one named Pack or Pack directory through the
// current authoring contract and verifies every referenced reviewed resource.
func ValidatePackContent(catalogRoot, pack string) (Pack, error) {
	manifestPath, packDir, err := currentManifestPath(catalogRoot, pack)
	if err != nil {
		return Pack{}, err
	}
	loaded, err := LoadCurrentManifest(manifestPath, packDir, true)
	if err != nil {
		return Pack{}, err
	}
	if filepath.Clean(filepath.Dir(packDir)) == filepath.Clean(filepath.Join(catalogRoot, "packs")) && loaded.ID != filepath.Base(packDir) {
		return Pack{}, fmt.Errorf("Pack directory %q contains manifest id %q", filepath.Base(packDir), loaded.ID)
	}
	return loaded, nil
}
