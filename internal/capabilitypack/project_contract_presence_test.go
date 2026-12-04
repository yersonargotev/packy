package capabilitypack

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yersonargotev/packy/internal/projectcontract"
)

func TestHasProjectContractTreatsIncompleteContractAsPresent(t *testing.T) {
	root := t.TempDir()
	present, err := HasProjectContract(projectcontract.Files{}, root)
	if err != nil || present {
		t.Fatalf("empty project presence = %t, err=%v", present, err)
	}

	if err := os.WriteFile(filepath.Join(root, "packy.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	present, err = HasProjectContract(projectcontract.Files{}, root)
	if err != nil || !present {
		t.Fatalf("incomplete project presence = %t, err=%v", present, err)
	}
}

func TestUnreadableProjectManifestIsPresentButFailsToLoad(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads a file without read permission")
	}
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "packy.json"), []byte("{}"), 0o000); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "packy.lock.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if present, err := HasProjectContract(projectcontract.Files{}, root); err != nil || !present {
		t.Fatalf("unreadable manifest presence = %t, err=%v", present, err)
	}
	if _, err := LoadProjectInstallation(projectcontract.Files{}, root); err == nil || !strings.HasPrefix(err.Error(), "read project manifest: ") {
		t.Fatalf("load of an unreadable manifest = %v; want a read project manifest error", err)
	}
}
