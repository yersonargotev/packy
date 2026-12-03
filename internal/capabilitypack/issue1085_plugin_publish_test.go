package capabilitypack

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestIssue1085NonEmptyOutputNamesTheRemediation(t *testing.T) {
	parent, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(parent, "plugin")
	if err := os.Mkdir(output, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(output, "kept.txt"), []byte("caller content\n"), 0644); err != nil {
		t.Fatal(err)
	}
	_, err = publishPlugin(context.Background(), t.TempDir(), output, map[string]pluginFile{"plugin.json": {[]byte("{}\n"), 0644}})
	if want := "export output directory " + output + " is not empty; choose a new or empty directory, or remove its contents"; err == nil || err.Error() != want {
		t.Fatalf("publishPlugin() error = %v, want %q", err, want)
	}
	entries, err := os.ReadDir(output)
	if err != nil || len(entries) != 1 || entries[0].Name() != "kept.txt" {
		t.Fatalf("refused export changed the output: %v, %v", entries, err)
	}
}
