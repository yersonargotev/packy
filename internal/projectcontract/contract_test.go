package projectcontract

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"github.com/yersonargotev/packy/internal/failurecode"
)

// adapter is one Store under test with a project root that is a Git
// worktree, an outside directory, and ways to put a non-regular file or a
// dangling symbolic link at a contract path.
type adapter struct {
	store      Store
	root       string
	outside    string
	nonRegular func(t *testing.T, name Name)
	dangling   func(t *testing.T, name Name)
}

func adapters() map[string]func(t *testing.T) adapter {
	return map[string]func(t *testing.T) adapter{
		"files": func(t *testing.T) adapter {
			base, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			root, outside := filepath.Join(base, "project"), filepath.Join(base, "outside")
			for _, dir := range []string{filepath.Join(root, ".git", "objects"), filepath.Join(root, ".git", "refs"), filepath.Join(root, "nested", "deeper"), outside} {
				if err := os.MkdirAll(dir, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(root, ".git", "HEAD"), []byte("ref: refs/heads/main\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			return adapter{store: Files{}, root: root, outside: outside, nonRegular: func(t *testing.T, name Name) {
				if err := os.Mkdir(filepath.Join(root, string(name)), 0o755); err != nil {
					t.Fatal(err)
				}
			}, dangling: func(t *testing.T, name Name) {
				if err := os.Symlink("missing-target", filepath.Join(root, string(name))); err != nil {
					t.Fatal(err)
				}
			}}
		},
		"memory": func(t *testing.T) adapter {
			root := filepath.Join(string(filepath.Separator), "work", "project")
			memory := NewMemory(root)
			return adapter{store: memory, root: root, outside: filepath.Join(string(filepath.Separator), "work", "outside"), nonRegular: func(t *testing.T, name Name) {
				memory.put(root, name, memoryFile{File: File{Exists: true, Mode: 0o755}})
			}, dangling: func(t *testing.T, name Name) {
				memory.put(root, name, memoryFile{File: File{Exists: true, Mode: 0o755}, dangling: true})
			}}
		},
	}
}

func eachAdapter(t *testing.T, run func(t *testing.T, a adapter)) {
	for name, build := range adapters() {
		t.Run(name, func(t *testing.T) { run(t, build(t)) })
	}
}

func TestStoreFindsTheEnclosingGitWorktree(t *testing.T) {
	eachAdapter(t, func(t *testing.T, a adapter) {
		for _, directory := range []string{a.root, filepath.Join(a.root, "nested", "deeper")} {
			if root, err := a.store.Root(directory); err != nil || root != a.root {
				t.Fatalf("Root(%s) = %q, %v; want %q", directory, root, err, a.root)
			}
		}
		var absent ProjectNotFoundError
		if _, err := a.store.Root(a.outside); !errors.As(err, &absent) || absent.CurrentDirectory != a.outside || failurecode.Of(err) != failurecode.ProjectUnavailable {
			t.Fatalf("Root outside a worktree = %v; want ProjectNotFoundError", err)
		}
		if _, err := a.store.Root(""); failurecode.Of(err) != failurecode.ProjectUnavailable || errors.As(err, &absent) {
			t.Fatalf("Root of an unavailable directory = %v; want project_unavailable", err)
		}
	})
}

func TestStoreWritesReadsAndRemovesAContractFile(t *testing.T) {
	eachAdapter(t, func(t *testing.T, a adapter) {
		if missing, err := a.store.Stat(a.root, Manifest); err != nil || missing.Exists {
			t.Fatalf("missing manifest = %#v, %v", missing, err)
		}
		if _, err := a.store.Read(a.root, Manifest); !errors.Is(err, fs.ErrNotExist) || Fingerprint(nil, err) != "missing" {
			t.Fatalf("read of a missing manifest = %v; want fs.ErrNotExist", err)
		}
		if err := a.store.Write(a.root, Manifest, []byte("first\n"), 0o644, "missing"); err != nil {
			t.Fatal(err)
		}
		if first, err := a.store.Stat(a.root, Manifest); err != nil || !first.Exists || !first.Regular || first.Mode != 0o644 {
			t.Fatalf("written manifest = %#v, %v", first, err)
		}
		content, err := a.store.Read(a.root, Manifest)
		if err != nil || string(content) != "first\n" {
			t.Fatalf("written manifest content = %q, %v", content, err)
		}
		first := Fingerprint(content, nil)
		if err := a.store.Write(a.root, Manifest, []byte("second\n"), 0o600, first); err != nil {
			t.Fatal(err)
		}
		if second, err := a.store.Stat(a.root, Manifest); err != nil || second.Mode != 0o600 {
			t.Fatalf("replaced manifest = %#v, %v", second, err)
		}
		content, err = a.store.Read(a.root, Manifest)
		second := Fingerprint(content, err)
		if string(content) != "second\n" || second == first {
			t.Fatalf("replaced manifest content = %q, %v", content, err)
		}
		if other, err := a.store.Stat(a.root, Lock); err != nil || other.Exists {
			t.Fatalf("lock after a manifest write = %#v, %v; want missing", other, err)
		}
		if err := a.store.Remove(a.root, Manifest, second); err != nil {
			t.Fatal(err)
		}
		if removed, err := a.store.Stat(a.root, Manifest); err != nil || removed.Exists {
			t.Fatalf("removed manifest = %#v, %v", removed, err)
		}
		if err := a.store.Remove(a.root, Manifest, "missing"); err != nil {
			t.Fatalf("removing a missing manifest = %v", err)
		}
	})
}

func TestStoreChangesNothingWhenThePreconditionIsStale(t *testing.T) {
	eachAdapter(t, func(t *testing.T, a adapter) {
		if err := a.store.Write(a.root, Lock, []byte("current\n"), 0o644, "missing"); err != nil {
			t.Fatal(err)
		}
		current := Fingerprint(a.store.Read(a.root, Lock))
		if err := a.store.Write(a.root, Lock, []byte("stale\n"), 0o644, "missing"); err == nil {
			t.Fatal("write over a changed lock succeeded")
		}
		if err := a.store.Remove(a.root, Lock, "missing"); err == nil {
			t.Fatal("removal of a changed lock succeeded")
		}
		if err := a.store.Write(a.root, Notices, []byte("notices\n"), 0o644, current); err == nil {
			t.Fatal("write of missing notices with another file's fingerprint succeeded")
		}
		if after, err := a.store.Read(a.root, Lock); err != nil || string(after) != "current\n" {
			t.Fatalf("lock after refused changes = %q, %v", after, err)
		}
		if notices, err := a.store.Stat(a.root, Notices); err != nil || notices.Exists {
			t.Fatalf("notices after a refused write = %#v, %v", notices, err)
		}
	})
}

func TestStoreRefusesToReplaceANonRegularContractTarget(t *testing.T) {
	eachAdapter(t, func(t *testing.T, a adapter) {
		a.nonRegular(t, Notices)
		observed, err := a.store.Stat(a.root, Notices)
		if err != nil || !observed.Exists || observed.Regular {
			t.Fatalf("non-regular notices = %#v, %v", observed, err)
		}
		content, err := a.store.Read(a.root, Notices)
		if err == nil || errors.Is(err, fs.ErrNotExist) || Fingerprint(content, err) != "unreadable" {
			t.Fatalf("read of non-regular notices = %q, %v; want an unreadable target", content, err)
		}
		if _, err := Observe(a.store, a.root, Notices); err == nil {
			t.Fatal("Observe fingerprinted a non-regular target")
		}
		if err := a.store.Write(a.root, Notices, []byte("notices\n"), 0o644, "unreadable"); err == nil {
			t.Fatal("write over a non-regular target succeeded")
		}
		if err := a.store.Remove(a.root, Notices, "unreadable"); err == nil {
			t.Fatal("removal of a non-regular target succeeded")
		}
		if after, err := a.store.Stat(a.root, Notices); err != nil || !after.Exists || after.Regular {
			t.Fatalf("non-regular notices after refused changes = %#v, %v", after, err)
		}
	})
}

func TestStoreReadsADanglingLinkAsMissingButRefusesToWriteOverIt(t *testing.T) {
	eachAdapter(t, func(t *testing.T, a adapter) {
		a.dangling(t, Notices)
		if fingerprint := Fingerprint(a.store.Read(a.root, Notices)); fingerprint != "missing" {
			t.Fatalf("read fingerprint of a dangling notices link = %q; want missing", fingerprint)
		}
		if observed, err := Observe(a.store, a.root, Notices); err != nil || observed != "broken" {
			t.Fatalf("observed dangling notices link = %q, %v; want broken", observed, err)
		}
		err := a.store.Write(a.root, Notices, []byte("notices\n"), 0o644, "missing")
		if want := "target changed after preflight: expected missing, observed broken"; err == nil || err.Error() != want {
			t.Fatalf("write over a dangling notices link = %v; want %q", err, want)
		}
		if err := a.store.Write(a.root, Notices, []byte("notices\n"), 0o644, "broken"); err == nil {
			t.Fatal("write over a dangling link with its own fingerprint succeeded")
		}
		if after, err := a.store.Stat(a.root, Notices); err != nil || !after.Exists || after.Regular {
			t.Fatalf("dangling notices link after refused writes = %#v, %v", after, err)
		}
	})
}

func TestFilesSettleDiscardsWhatAnInterruptedWriteLeft(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, string(Lock)), []byte("published\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(stagePath(root, Lock), []byte("interrupted\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (Files{}).Settle(root, Lock); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 1 || entries[0].Name() != string(Lock) {
		t.Fatalf("project after settle = %v, %v; want only the published lock", entries, err)
	}
	if content, err := (Files{}).Read(root, Lock); err != nil || string(content) != "published\n" {
		t.Fatalf("lock after settle = %q, %v", content, err)
	}
}

func TestNameOfRecognizesOnlyContractFilesAtTheProjectRoot(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "work", "project")
	for target, want := range map[string]Name{
		filepath.Join(root, "packy.json"):               Manifest,
		filepath.Join(root, "packy.lock.json"):          Lock,
		filepath.Join(root, "PACKY-NOTICES.md"):         Notices,
		filepath.Join(root, "nested", "packy.json"):     "",
		filepath.Join(root, "AGENTS.md"):                "",
		filepath.Join(filepath.Dir(root), "packy.json"): "",
	} {
		if name, ok := NameOf(root, target); name != want || ok != (want != "") {
			t.Fatalf("NameOf(%s) = %q, %t; want %q", target, name, ok, want)
		}
	}
	if _, ok := NameOf("", "packy.json"); ok {
		t.Fatal("NameOf without a project root recognized a contract file")
	}
}

func TestNoticeContributionsMergeAndExtractByMarkers(t *testing.T) {
	start, end := NoticeMarkers("pack", "agents")
	block := start + "\nreviewed\n" + end
	if merged := MergeNotice("", block, start, end); merged != block+"\n" {
		t.Fatalf("merge into empty notices = %q", merged)
	}
	foreign := "# Notices\n\nforeign text\n\n"
	merged := MergeNotice(foreign, block, start, end)
	if merged != "# Notices\n\nforeign text\n\n"+block+"\n" {
		t.Fatalf("merge after foreign text = %q", merged)
	}
	replacement := start + "\nupdated\n" + end
	if replaced := MergeNotice(merged, replacement, start, end); replaced != "# Notices\n\nforeign text\n\n"+replacement+"\n" {
		t.Fatalf("merge over an existing contribution = %q", replaced)
	}
	if fragment, found := ExtractNotice(merged, start, end); !found || fragment != block {
		t.Fatalf("extract = %q, %t; want %q", fragment, found, block)
	}
	if _, found := ExtractNotice(foreign+start, start, end); found {
		t.Fatal("extract found a contribution without its end marker")
	}
}
