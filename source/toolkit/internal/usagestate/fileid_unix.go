//go:build unix

package usagestate

import (
	"io/fs"
	"syscall"
)

// fileID returns the device and inode of the file fi describes. Both are zero
// when fi carries no *syscall.Stat_t, which reads as an unknown identity.
func fileID(fi fs.FileInfo) (dev, ino uint64) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0
	}
	return uint64(st.Dev), uint64(st.Ino) // #nosec G115 -- device and inode numbers are compared, never used as sizes
}
