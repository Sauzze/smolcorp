package sandbox

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Sauzze/smolcorp/internal/disclaim"
)

// IMG2a on this Mac, with stand-ins only (the image drop's design §8.4): an image staged for a desk sits in the
// support folder's photos folder, in a folder of its own with a random name, until Send. Under the real profile of
// the very desk it is staged for, a stand-in desk (python) can't list the photos folder or the image's folder, nor
// read, change or remove the image; so ✕ takes back what no sandboxed desk could ever see. Its own inbox, where the
// image is copied at Send, holds nothing before.
func TestOnAMacADeskCantSeeAnImageStagedForIt(t *testing.T) {
	python := python3(t)
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil || python == "" {
		if os.Getenv("SMOLCORP_SANDBOX_REQUIRED") == "1" {
			t.Fatalf("sandbox-exec (%v) or python3 (%q) missing", err, python)
		}
		t.Skip("no sandbox-exec or python3 here")
	}
	made, err := os.MkdirTemp("", "stg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = os.Chmod(filepath.Join(made, "h", "L", "AD", "photos"), 0o700)
		os.RemoveAll(made)
	})
	base, err := filepath.EvalSymlinks(made)
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "h")
	support := filepath.Join(home, "L", "AD")
	own := filepath.Join(support, "hires", "d1")
	photos := filepath.Join(support, "photos")
	folder := filepath.Join(photos, "0123456789abcdef0123456789abcdef")
	staged := filepath.Join(folder, "smolcorp-photo-fedcba9876543210fedcba9876543210.png")
	root, sockets := filepath.Join(home, "P", "d1"), filepath.Join(base, "k")
	for _, dir := range []string{own, folder, root, filepath.Join(sockets, "d1")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(staged, []byte("standin"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The photos folder as the core leaves it: unlisted (photo_unlisted_other.go).
	if err := os.Chmod(photos, 0o300); err != nil {
		t.Fatal(err)
	}
	pl := Places{GOOS: "darwin", Home: home, Support: support, OwnID: "d1", Root: root, DeskStart: filepath.Join(support, "desk-start"),
		SocketParent: sockets, OwnSockets: filepath.Join(sockets, "d1"), ClaudeTemps: []string{filepath.Join(base, "ptmp", "claude-501")}}
	file := filepath.Join(own, "sandbox.sb")
	if err := PrepareProfile(mustNew(t, pl), file, Services{OwnSocket: filepath.Join(sockets, "d1", "s")}); err != nil {
		t.Fatal(err)
	}
	const ok, no = "ok", "PermissionError"
	steps := [][]string{
		{"list", photos, no},
		{"list", folder, no},
		{"read", staged, no},
		{"write", staged, no},
		{"remove", staged, no},
		{"rename", staged, filepath.Join(root, "taken.png"), no},
		{"link", staged, filepath.Join(root, "linked.png"), no},
		{"write", filepath.Join(folder, "planted.png"), no},
		// Its own inbox isn't there before Send, and it can't make one.
		{"mkdir", filepath.Join(own, InboxName), no},
		// Beside it, normal work.
		{"write", filepath.Join(root, "notes"), ok},
	}
	var args [][]string
	for _, s := range steps {
		args = append(args, s[:len(s)-1])
	}
	encoded, _ := json.Marshal(args)
	cmd := disclaim.Cmd(exec.Command("/usr/bin/sandbox-exec", "-f", file, python, "-I", "-c", inboxProbe, string(encoded)))
	cmd.Dir, cmd.Env = base, []string{"HOME=" + home, "PATH=/usr/bin:/bin", "PYTHONDONTWRITEBYTECODE=1"}
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the stand-in didn't run under the profile: %v %s", err, stderr.Bytes())
	}
	var said []string
	if err := json.Unmarshal(out.Bytes(), &said); err != nil || len(said) != len(steps) {
		t.Fatalf("the stand-in said %q (%v)", out.Bytes(), err)
	}
	for i, s := range steps {
		if want := s[len(s)-1]; said[i] != want {
			t.Errorf("%s %s: %s, want %s", s[0], strings.TrimPrefix(strings.Join(s[1:len(s)-1], " "), base+"/"), said[i], want)
		}
	}
	if data, err := os.ReadFile(staged); err != nil || string(data) != "standin" {
		t.Errorf("the staged image changed: %q %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(own, InboxName)); err == nil {
		t.Error("an inbox was made before Send")
	}
}
