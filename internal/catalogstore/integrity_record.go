package catalogstore

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strconv"
	"sync"
	"time"

	"github.com/yersonargotev/packy/internal/cataloglayout"
)

// settleMargin is how long before a full check every file of a snapshot must
// have last changed for the check to be recorded. A file that changes twice
// within one filesystem timestamp tick keeps its facts, so facts taken right
// after a change cannot prove that no later change follows.
const settleMargin = 2 * time.Second

// An integrity record lets a later invocation pass the Catalog Snapshot
// integrity check of a retained snapshot without hashing and validating its
// content again. It holds one digest over the identity of the Packy executable
// that passed the full check, the snapshot root, and the lstat facts of every
// directory and file, which the check took before it read them (ADR 0052).
func integrityRecord(root string) string {
	return filepath.Join(integrityRecords(filepath.Dir(root)), filepath.Base(root)+".json")
}

// integrityRecords is the directory of the integrity records of the retained
// snapshots in a snapshots directory. It sits beside that directory, so writing
// a record changes neither a snapshot nor the directory that holds them.
func integrityRecords(snapshots string) string {
	return filepath.Join(filepath.Dir(snapshots), "integrity")
}

// checkSnapshot runs the Catalog Snapshot integrity check of a retained
// snapshot, served from its integrity record when the record still matches. It
// records a passed check only when every file settled before now.
func checkSnapshot(root string, repository Repository, commit string, now time.Time) (cataloglayout.CatalogSnapshotIndex, error) {
	engine := executableIdentity()
	if engine != "" {
		if record, err := readIntegrityRecord(root); err == nil {
			if facts, _, err := snapshotFacts(root, engine, record.Paths, time.Time{}); err == nil && facts == record.Facts {
				if index, err := readIndex(root); err == nil {
					return index, nil
				}
			}
		}
	}
	var paths []string
	var facts string
	settled := false
	if engine != "" {
		var err error
		if paths, err = snapshotPaths(root); err == nil {
			facts, settled, err = snapshotFacts(root, engine, paths, now.Add(-settleMargin))
		}
		settled = settled && err == nil
	}
	index, err := validateSnapshot(root, repository, commit)
	if err != nil {
		_ = os.Remove(integrityRecord(root))
		return index, err
	}
	if settled {
		record := integrityRecord(root)
		if os.MkdirAll(filepath.Dir(record), 0o755) == nil {
			_ = writeDocument(filepath.Dir(record), filepath.Base(record), integrityRecordDocument{Facts: facts, Paths: paths})
		}
	}
	return index, nil
}

// integrityRecordDocument names every directory and file of a snapshot and
// digests their lstat facts. Directories are included because adding,
// removing, or renaming an entry changes the ctime of its directory.
type integrityRecordDocument struct {
	Facts string   `json:"facts"`
	Paths []string `json:"paths"`
}

func readIntegrityRecord(root string) (integrityRecordDocument, error) {
	var record integrityRecordDocument
	data, err := os.ReadFile(integrityRecord(root))
	if err == nil {
		err = json.Unmarshal(data, &record)
	}
	if err == nil && (len(record.Paths) == 0 || record.Paths[0] != ".") {
		err = errors.New("invalid integrity record")
	}
	return record, err
}

// snapshotPaths lists root and every directory and file below it, relative to
// root, in lexical walk order.
func snapshotPaths(root string) ([]string, error) {
	var paths []string
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		paths = append(paths, rel)
		return err
	})
	return paths, err
}

// snapshotFacts digests the lstat facts of each listed path below root and
// reports whether every path last changed before settledBefore.
func snapshotFacts(root, engine string, paths []string, settledBefore time.Time) (string, bool, error) {
	stats := make([]fileStat, len(paths))
	errs := make([]error, len(paths))
	forEachChunk(len(paths), func(i int) {
		if !filepath.IsLocal(paths[i]) {
			errs[i] = fmt.Errorf("integrity record path %q is outside the snapshot", paths[i])
			return
		}
		info, err := os.Lstat(filepath.Join(root, paths[i]))
		if err != nil {
			errs[i] = err
			return
		}
		stat, ok := statFacts(info)
		if !ok || !info.Mode().IsRegular() && !info.IsDir() {
			errs[i] = fmt.Errorf("Catalog Snapshot contains non-regular file %q", paths[i])
			return
		}
		stats[i] = stat
	})
	hash := sha256.New()
	fmt.Fprintf(hash, "%s\x00%s\n", engine, root)
	settled := true
	for i, path := range paths {
		if errs[i] != nil {
			return "", false, errs[i]
		}
		settled = settled && stats[i].changed.Before(settledBefore)
		hash.Write([]byte(path + "\x00" + stats[i].text + "\n"))
	}
	return hex.EncodeToString(hash.Sum(nil)), settled, nil
}

type sysFacts struct {
	ctime         time.Time
	inode, device uint64
}

type fileStat struct {
	text    string    // mode, size, mtime, ctime, inode, and device
	changed time.Time // ctime
}

func statFacts(info fs.FileInfo) (fileStat, bool) {
	stat, ok := sysStat(info)
	if !ok {
		return fileStat{}, false
	}
	text := strconv.FormatUint(uint64(info.Mode()), 8) + " " + strconv.FormatInt(info.Size(), 10) + " " +
		strconv.FormatInt(info.ModTime().UnixNano(), 10) + " " + strconv.FormatInt(stat.ctime.UnixNano(), 10) + " " +
		strconv.FormatUint(stat.inode, 10) + " " + strconv.FormatUint(stat.device, 10)
	return fileStat{text: text, changed: stat.ctime}, true
}

// executableIdentity names the running Packy executable by its build
// information, path, and lstat facts, or is empty when they are unavailable.
// The build information keeps a binary replaced in place before the first
// check from passing as the binary that replaced it.
var executableIdentity = sync.OnceValue(func() string {
	build, ok := debug.ReadBuildInfo()
	if !ok {
		return ""
	}
	path, err := os.Executable()
	if err != nil {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil {
		return ""
	}
	stat, ok := statFacts(info)
	if !ok {
		return ""
	}
	return build.String() + "\x00" + path + "\x00" + stat.text
})

// forEachChunk runs work for every index below n, splitting the indexes into
// one contiguous chunk per available processor. Unlike forEachConcurrently it
// suits many tiny calls, such as lstat, whose cost is close to a goroutine's.
func forEachChunk(n int, work func(i int)) {
	workers := min(runtime.GOMAXPROCS(0), n)
	if workers == 0 {
		return
	}
	size := (n + workers - 1) / workers
	var wg sync.WaitGroup
	for lo := 0; lo < n; lo += size {
		wg.Go(func() {
			for i := lo; i < min(lo+size, n); i++ {
				work(i)
			}
		})
	}
	wg.Wait()
}
