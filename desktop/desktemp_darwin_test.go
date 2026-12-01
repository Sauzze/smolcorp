//go:build darwin

package desktop

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// RT126CLAUDETMP O2: its sandbox lets a desk set a user flag on what it writes in its own temp folder (uchg on a file,
// uappnd on a folder), which makes a plain removal fail as the owner too. The removal at its fire clears them and goes
// through, never through a link: a flagged file a link there leads to keeps its flag.
func TestOnAMacADesksFlaggedFilesDontKeepItsTempFolderPastItsFire(t *testing.T) {
	isolate(t)
	const id = "d2flag"
	if err := os.MkdirAll(hireFolder(supportDir, id), 0o700); err != nil {
		t.Fatal(err)
	}
	folder, err := makeDeskTemp(supportDir, id)
	if err != nil {
		t.Fatal(err)
	}
	session := filepath.Join(folder, "claude-501", "-p", "s")
	locked, appendOnly := filepath.Join(session, "scratchpad", "locked"), filepath.Join(session, "tasks")
	writeFile(t, locked, "standin")
	writeFile(t, filepath.Join(appendOnly, "b1.output"), "standin")
	outside := filepath.Join(t.TempDir(), "outside")
	writeFile(t, outside, "standin")
	if err := os.Symlink(outside, filepath.Join(session, "link")); err != nil {
		t.Fatal(err)
	}
	// Cleared again whatever happens, so the test's own folders can go.
	t.Cleanup(func() {
		for _, at := range []string{locked, appendOnly, outside} {
			_ = unix.Chflags(at, 0)
		}
	})
	for at, flag := range map[string]int{locked: unix.UF_IMMUTABLE, appendOnly: unix.UF_APPEND, outside: unix.UF_IMMUTABLE} {
		if err := unix.Chflags(at, flag); err != nil {
			t.Fatal(err)
		}
	}
	if os.Remove(locked) == nil {
		t.Fatal("the stand-in's flag didn't hold")
	}
	removeDeskTemp(supportDir, id)
	if _, err := os.Lstat(folder); !os.IsNotExist(err) {
		t.Errorf("its temp folder outlived its fire: %v", err)
	}
	var st unix.Stat_t
	if err := unix.Lstat(outside, &st); err != nil || st.Flags&unix.UF_IMMUTABLE == 0 {
		t.Errorf("the flag of a file a link led to was cleared: %v %#x", err, st.Flags)
	}
}
