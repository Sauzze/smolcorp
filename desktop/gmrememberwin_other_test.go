//go:build !windows

package desktop

import (
	"os"
	"path/filepath"
	"testing"
)

// unreadablePath is the CLI by a path this program may not open: a hard link to it in a folder no one may enter. False
// when this program may enter it all the same (run as root).
func unreadablePath(t *testing.T, cli string) (string, bool) {
	t.Helper()
	shut := filepath.Join(t.TempDir(), "shut")
	if err := os.Mkdir(shut, 0o755); err != nil {
		t.Fatal(err)
	}
	denied := filepath.Join(shut, "smolcorp-cli.exe")
	if err := os.Link(cli, denied); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(shut, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(shut, 0o755) })
	if _, err := os.Stat(denied); err == nil {
		t.Logf("this program may open %s all the same (run as root?): no path here it may not open", denied)
		return "", false
	}
	return denied, true
}
