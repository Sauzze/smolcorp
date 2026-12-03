//go:build !windows

package desktop

import (
	"fmt"
	"os"
	"syscall"
)

// noFollow makes opening a link fail, so a file checked a moment ago can't be swapped for one.
const noFollow = syscall.O_NOFOLLOW

// noWait makes opening a pipe return at once rather than wait for its other end, so a pipe put in a file's place can't
// hold the core (ownerfile.go's done line). A plain file opened with it is written as any other.
const noWait = syscall.O_NONBLOCK

// oneLink is whether the file info is of has no other name: an existing file a done line goes to with a second name
// (a hard link) could be any other file on the volume (ownerfile.go, RTOB3 O2).
func oneLink(info os.FileInfo) bool {
	stat, ok := info.Sys().(*syscall.Stat_t)
	return !ok || stat.Nlink == 1
}

// fileKey is which file info is of, its volume and inode, so a file renamed over by another of the same size and time
// still reads as changed (ownerfile.go, RTOB3 O3).
func fileKey(info os.FileInfo) string {
	if stat, ok := info.Sys().(*syscall.Stat_t); ok {
		return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino)
	}
	return ""
}
