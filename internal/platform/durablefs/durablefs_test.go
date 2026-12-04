package durablefs

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func recordSyncs(t *testing.T) *[]string {
	t.Helper()
	var synced []string
	original := syncFile
	t.Cleanup(func() { syncFile = original })
	syncFile = func(file *os.File) error {
		synced = append(synced, file.Name())
		return original(file)
	}
	return &synced
}

func TestWriteFileSyncsTheFileThenItsDirectory(t *testing.T) {
	dir := t.TempDir()
	synced := recordSyncs(t)
	path := filepath.Join(dir, "journal.json")
	if err := WriteFile(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if len(*synced) != 2 || filepath.Dir((*synced)[0]) != dir || !strings.HasSuffix((*synced)[0], ".tmp") || (*synced)[1] != dir {
		t.Fatalf("synced %v, want the temporary file and then %s", *synced, dir)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != "{}" {
		t.Fatalf("file = %q, %v", data, err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("directory holds %v, %v; want only the file", entries, err)
	}
}

func TestRenameRemoveAllAndMkdirAllSyncTheDirectoriesTheyChange(t *testing.T) {
	root := t.TempDir()
	synced := recordSyncs(t)
	created, err := MkdirAll(filepath.Join(root, "a", "b"), 0o700)
	if err != nil || !slices.Equal(created, []string{filepath.Join(root, "a"), filepath.Join(root, "a", "b")}) || !slices.Equal(*synced, []string{root, filepath.Join(root, "a")}) {
		t.Fatalf("MkdirAll created %v and synced %v: %v", created, *synced, err)
	}
	*synced = nil
	if err := os.WriteFile(filepath.Join(root, "a", "b", "file"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Rename(filepath.Join(root, "a", "b", "file"), filepath.Join(root, "file")); err != nil || !slices.Equal(*synced, []string{filepath.Join(root, "a", "b"), root}) {
		t.Fatalf("Rename synced %v: %v", *synced, err)
	}
	*synced = nil
	if err := RemoveAll(filepath.Join(root, "a")); err != nil || !slices.Equal(*synced, []string{root}) {
		t.Fatalf("RemoveAll synced %v: %v", *synced, err)
	}
	*synced = nil
	if err := RemoveAll(filepath.Join(root, "missing")); err != nil || len(*synced) != 0 {
		t.Fatalf("RemoveAll of a missing path synced %v: %v", *synced, err)
	}
}

func TestSyncFlushesEveryFileAndDirectoryOfATree(t *testing.T) {
	root := filepath.Join(t.TempDir(), "tree")
	for _, path := range []string{"SKILL.md", "references/detail.md"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, path), []byte(path), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	synced := recordSyncs(t)
	if err := Sync(root); err != nil {
		t.Fatal(err)
	}
	want := []string{root, filepath.Join(root, "SKILL.md"), filepath.Join(root, "references"), filepath.Join(root, "references", "detail.md")}
	if !slices.Equal(*synced, want) {
		t.Fatalf("Sync flushed %v, want %v", *synced, want)
	}
}
