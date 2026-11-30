//go:build darwin

package desktop

import (
	"os"

	"github.com/Sauzze/smolcorp/internal/sandbox"
	"golang.org/x/sys/unix"
)

// deskTempFlagsDeepest is how many folders down clearDeskTempFlags goes, at most: each level holds one folder open.
const deskTempFlagsDeepest = 200

// clearDeskTempFlags clears the flags of everything in the desk's own temp folder, in its own folder root, so that its
// removal can go through (RT126CLAUDETMP O2): its sandbox lets the desk set a user flag (uchg, uappnd) on what it
// writes there, which makes every unlink of that name, or in that folder, fail as the owner too. Every step is made
// from the folder above, never through a link: a folder is opened with O_NOFOLLOW, anything else with O_SYMLINK (a
// link's own flags, never its target's), and only the thing looked at is changed (the same device and inode). A thing
// the core can't open (a file the desk made unreadable) keeps its flags, and the removal says so. It says whether it
// cleared anything.
func clearDeskTempFlags(root *os.Root) bool {
	own, err := root.Open(".")
	if err != nil {
		return false
	}
	defer own.Close()
	var st unix.Stat_t
	if unix.Fstatat(int(own.Fd()), sandbox.OwnTempName, &st, unix.AT_SYMLINK_NOFOLLOW) != nil || st.Mode&unix.S_IFMT != unix.S_IFDIR {
		return false
	}
	return clearFlagsAt(int(own.Fd()), sandbox.OwnTempName, st, 0)
}

// clearFlagsAt clears the flags of name in the folder dir, looked at as st, and, for a folder, of everything in it.
func clearFlagsAt(dir int, name string, st unix.Stat_t, depth int) bool {
	folder := st.Mode&unix.S_IFMT == unix.S_IFDIR
	if !folder && st.Flags == 0 {
		return false
	}
	how := unix.O_RDONLY | unix.O_CLOEXEC | unix.O_NONBLOCK | unix.O_SYMLINK
	if folder {
		how = unix.O_RDONLY | unix.O_CLOEXEC | unix.O_DIRECTORY | unix.O_NOFOLLOW
	}
	fd, err := unix.Openat(dir, name, how, 0)
	if err != nil {
		return false
	}
	defer unix.Close(fd)
	var now unix.Stat_t
	if unix.Fstat(fd, &now) != nil || now.Dev != st.Dev || now.Ino != st.Ino {
		return false // not what was looked at: changed meanwhile
	}
	cleared := now.Flags != 0 && unix.Fchflags(fd, 0) == nil
	if !folder || depth >= deskTempFlagsDeepest {
		return cleared
	}
	dup, err := unix.Dup(fd)
	if err != nil {
		return cleared
	}
	list := os.NewFile(uintptr(dup), name)
	names, _ := list.Readdirnames(-1)
	list.Close()
	for _, entry := range names {
		var at unix.Stat_t
		if unix.Fstatat(fd, entry, &at, unix.AT_SYMLINK_NOFOLLOW) == nil && clearFlagsAt(fd, entry, at, depth+1) {
			cleared = true
		}
	}
	return cleared
}
