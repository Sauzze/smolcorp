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

// FXSTARTBELOW on this Mac, with stand-ins only (RT126IMG2CR1 N1's own stand-in, the other way round): the real
// profile, made by PrepareProfile for a stand-in hire whose place is tree and which starts in tree/sub, run by
// /usr/bin/sandbox-exec. Inside, python can't rename tree/sub (so nothing is put in its place) or tree/sub/.claude, and still
// writes, renames and removes inside tree/sub as before. inboxProbe (profilegen_darwin_test.go) does the steps.
func TestOnAMacADeskStartedBelowItsTreeCantMoveWhereItStarted(t *testing.T) {
	python := python3(t)
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil || python == "" {
		if os.Getenv("SMOLCORP_SANDBOX_REQUIRED") == "1" {
			t.Fatalf("sandbox-exec (%v) or python3 (%q) missing", err, python)
		}
		t.Skip("no sandbox-exec or python3 here")
	}
	made, err := os.MkdirTemp("", "stb") // short, as the others': a socket's path must fit in 104 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(made) })
	base, err := filepath.EvalSymlinks(made)
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "h")
	support := filepath.Join(home, "L", "AD")
	own := filepath.Join(support, "hires", "d1")
	tree, sockets := filepath.Join(home, "P", "tree"), filepath.Join(base, "k")
	sub := filepath.Join(tree, "sub")
	settings := filepath.Join(sub, ".claude", "settings.json")
	for _, dir := range []string{own, filepath.Join(sub, ".claude"), filepath.Join(sub, "src"), filepath.Join(sockets, "d1")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{settings, filepath.Join(sub, "notes.md"), filepath.Join(tree, "top.md")} {
		if err := os.WriteFile(f, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pl := Places{GOOS: "darwin", Home: home, Support: support, OwnID: "d1", Root: tree, Starts: []string{sub},
		DeskStart: filepath.Join(support, "desk-start"), SocketParent: sockets, OwnSockets: filepath.Join(sockets, "d1"),
		ClaudeTemps: []string{filepath.Join(base, "ptmp", "claude-501")}}
	file := filepath.Join(own, "sandbox.sb")
	if err := PrepareProfile(mustNew(t, pl), file, Services{OwnSocket: filepath.Join(sockets, "d1", "s")}); err != nil {
		t.Fatal(err)
	}
	if written, err := os.ReadFile(file); err != nil || !bytes.HasPrefix(written, []byte("; smolcorp-profile 2\n")) {
		t.Fatalf("the profile written starts %q (%v)", strings.SplitN(string(written), "\n", 2)[0], err)
	}
	const ok, no = "ok", "PermissionError"
	steps := [][]string{
		// Where it started: not renamed, in its tree or out of it, so nothing (a folder, a link) is put in its place;
		// nor its mode changed.
		{"rename", sub, filepath.Join(tree, "sub2"), no},
		{"rename", sub, filepath.Join(home, "away"), no},
		{"chmod", sub, no},
		// Its project settings' folder and file, as before.
		{"rename", filepath.Join(sub, ".claude"), filepath.Join(sub, ".claude-old"), no},
		{"write", settings, no},
		// Inside it, its own work as before: written, made, renamed, removed.
		{"write", filepath.Join(sub, "notes.md"), ok},
		{"write", filepath.Join(sub, "new.md"), ok},
		{"mkdir", filepath.Join(sub, "made"), ok},
		{"rename", filepath.Join(sub, "src"), filepath.Join(sub, "lib"), ok},
		{"rename", filepath.Join(sub, "new.md"), filepath.Join(sub, "renamed.md"), ok},
		{"remove", filepath.Join(sub, "renamed.md"), ok},
		// …and beside it in its tree.
		{"write", filepath.Join(tree, "top.md"), ok},
		{"mkdir", filepath.Join(tree, "sub3"), ok},
		{"rename", filepath.Join(tree, "sub3"), filepath.Join(tree, "sub4"), ok},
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
	// Its project settings are where they were, in the very folder it started in.
	if data, err := os.ReadFile(settings); err != nil || string(data) != "{}" {
		t.Errorf("its project settings changed: %q %v", data, err)
	}
	if _, err := os.Lstat(filepath.Join(tree, "sub2")); err == nil {
		t.Error("tree/sub2 is there")
	}
}

// The profile's text: one write deny of each folder itself, from where the desk starts up to its place, none of its
// place again, and none of what's below where it starts. Its generation's line says 2 with or without one.
func TestAMacProfileHoldsWhereItsDeskStartsBelowItsPlace(t *testing.T) {
	pl := startBelowPlaces()
	p, svc := mustNew(t, pl), goldenServices(pl)
	profile, err := p.Profile(svc)
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"/sub/deeper", "/sub", "/linked/to", "/linked"} {
		line := `(deny file-write* file-link (literal "` + pl.Root + folder + `")) ; ` + rowStartBelow
		if strings.Count(profile, "\n"+line+"\n") != 1 {
			t.Errorf("the profile has %d lines %s", strings.Count(profile, "\n"+line+"\n"), line)
		}
	}
	if n := strings.Count(profile, "; "+rowStartBelow+"\n"); n != 4 {
		t.Errorf("%d lines of the start's row, want 4", n)
	}
	if strings.Contains(profile, `(literal "`+pl.Root+`")) ; `+rowStartBelow) {
		t.Error("its place is held by the start's row too")
	}
	if !strings.HasPrefix(profile, "; smolcorp-profile 2\n") {
		t.Errorf("the profile starts %q", strings.SplitN(profile, "\n", 2)[0])
	}
	// Without its start's rows the rest of the profile is what it was: they only add final denies.
	without := profileWithout(t, p, svc, func(r Rule) bool { return r.Row == rowStartBelow })
	plain := hirePlaces(realSupport)
	plain.ClaudeTemps = pl.ClaudeTemps
	if before, err := mustNew(t, plain).Profile(goldenServices(plain)); err != nil || without != before {
		t.Errorf("without its start's rows the profile differs from one with no start below its place (%v)", err)
	}
}
