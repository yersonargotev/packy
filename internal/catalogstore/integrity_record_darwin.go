package catalogstore

import (
	"io/fs"
	"syscall"
	"time"
)

func sysStat(info fs.FileInfo) (sysFacts, bool) {
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return sysFacts{}, false
	}
	return sysFacts{ctime: time.Unix(stat.Ctimespec.Unix()), inode: stat.Ino, device: uint64(stat.Dev)}, true
}
