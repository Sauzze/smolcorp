package sandbox

import (
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/unix"
)

// saveBeside saves a file beside path the way Claude Code 2.1.332's Write and Edit tools save one there
// (FXSTATUSWRITER1): its folder, by its real path, opened O_RDONLY|O_DIRECTORY and held (pinWriteTarget); a copy
// beside the file, <name>.tmp.<pid>.<12 hex digits>, made new by its path, with no link anywhere on it
// (O_NOFOLLOW_ANY); its mode set, synced, closed; renamed in the held folder (renameat). The rename goes to a name of
// its own ending in .md, not over the file: a run's check happens while the desk works, and a rename over its status
// would undo what it just wrote. That name is removed again (unlinkat), and so is the copy when the rename fails.
// Nothing else is touched. It gives the step that failed and why, or "" and nil.
func (realSystem) saveBeside(path string) (string, error) {
	// Its folder by its real path, as the tool takes it (realpath): O_NOFOLLOW_ANY refuses a link anywhere on the way,
	// /var's to /private/var included.
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil {
		return "its folder not found", err
	}
	name := filepath.Base(path)
	word := make([]byte, 6)
	if _, err := rand.Read(word); err != nil {
		return "a name for its copy", err
	}
	tail := strconv.Itoa(os.Getpid()) + "." + hex.EncodeToString(word)
	held, err := unix.Open(dir, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return "its folder not opened", err
	}
	defer unix.Close(held)
	copyName := name + ".tmp." + tail
	fd, err := unix.Open(filepath.Join(dir, copyName), unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_CLOEXEC|unix.O_NOFOLLOW_ANY, 0o600)
	if err != nil {
		return "its copy not made", err
	}
	err = unix.Fchmod(fd, 0o600)
	if err == nil {
		err = unix.Fsync(fd)
	}
	if cerr := unix.Close(fd); err == nil {
		err = cerr
	}
	if err != nil {
		unix.Unlinkat(held, copyName, 0)
		return "its copy not written", err
	}
	saved := "." + name + ".enter-" + tail + ".md"
	if err := unix.Renameat(held, copyName, held, saved); err != nil {
		unix.Unlinkat(held, copyName, 0)
		return "its copy not renamed", err
	}
	if err := unix.Unlinkat(held, saved, 0); err != nil {
		return "saved, then not removed", err
	}
	return "", nil
}
