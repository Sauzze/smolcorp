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

// IMG1 on this Mac, with stand-ins only: the real profile, made by PrepareProfile for a stand-in desk whose places are
// all in the test's temp folder, run by /usr/bin/sandbox-exec. A stand-in desk (python) inside lists and reads its own
// inbox, and can't write, make, rename, remove or link anything there, nor change the folder itself; another desk's
// inbox it can neither list nor read. The profile written starts with its generation's line.

// inboxProbe does each step of its JSON argument, a list of [what, path, (path)], and prints a JSON list of "ok" or the
// error's name, one per step.
const inboxProbe = `import json, os, sys
said = []
for step in json.loads(sys.argv[1]):
    what, at = step[0], step[1]
    try:
        if what == "read":
            with open(at) as f:
                f.read()
        elif what == "list":
            os.listdir(at)
        elif what == "write":
            with open(at, "w") as f:
                f.write("standin")
        elif what == "mkdir":
            os.mkdir(at)
        elif what == "rename":
            os.rename(at, step[2])
        elif what == "remove":
            os.remove(at)
        elif what == "link":
            os.link(at, step[2])
        elif what == "symlink":
            os.symlink(step[2], at)
        elif what == "chmod":
            os.chmod(at, 0o777)
        said.append("ok")
    except OSError as e:
        said.append(type(e).__name__)
print(json.dumps(said))`

func TestOnAMacADeskReadsOnlyItsOwnInboxAndChangesNothingThere(t *testing.T) {
	python := python3(t)
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil || python == "" {
		if os.Getenv("SMOLCORP_SANDBOX_REQUIRED") == "1" {
			t.Fatalf("sandbox-exec (%v) or python3 (%q) missing", err, python)
		}
		t.Skip("no sandbox-exec or python3 here")
	}
	// A short folder, as the others' (a socket's path must fit in 104 bytes).
	made, err := os.MkdirTemp("", "ibx")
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
	inbox, other := filepath.Join(own, InboxName), filepath.Join(support, "hires", "d2", InboxName)
	root, sockets := filepath.Join(home, "P", "d1"), filepath.Join(base, "k")
	sent, theirs := filepath.Join(inbox, "smolcorp-photo-0123456789abcdef0123456789abcdef.png"), filepath.Join(other, "smolcorp-photo-fedcba9876543210fedcba9876543210.png")
	for _, dir := range []string{inbox, other, root, filepath.Join(sockets, "d1"), filepath.Join(base, "elsewhere")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{sent, theirs, filepath.Join(root, "notes.md")} {
		if err := os.WriteFile(f, []byte("standin"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	pl := Places{GOOS: "darwin", Home: home, Support: support, OwnID: "d1", Root: root, DeskStart: filepath.Join(support, "desk-start"),
		SocketParent: sockets, OwnSockets: filepath.Join(sockets, "d1"), ClaudeTemps: []string{filepath.Join(base, "ptmp", "claude-501")}}
	file := filepath.Join(own, "sandbox.sb")
	if err := PrepareProfile(mustNew(t, pl), file, Services{OwnSocket: filepath.Join(sockets, "d1", "s")}); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(file)
	if err != nil || !bytes.HasPrefix(written, []byte("; smolcorp-profile 2\n")) {
		t.Fatalf("the profile written starts %q (%v)", strings.SplitN(string(written), "\n", 2)[0], err)
	}
	const ok, no = "ok", "PermissionError"
	steps := [][]string{
		// Its own inbox: listed, and what the owner sent read.
		{"list", inbox, ok},
		{"read", sent, ok},
		// …nothing changed there.
		{"write", sent, no},
		{"write", filepath.Join(inbox, "planted.png"), no},
		{"mkdir", filepath.Join(inbox, "sub"), no},
		{"rename", sent, filepath.Join(inbox, "renamed.png"), no},
		{"rename", sent, filepath.Join(root, "taken.png"), no},
		{"remove", sent, no},
		{"link", filepath.Join(root, "notes.md"), filepath.Join(inbox, "linked.png"), no},
		{"symlink", filepath.Join(inbox, "pointer.png"), filepath.Join(root, "notes.md"), no},
		{"chmod", inbox, no},
		{"rename", inbox, filepath.Join(own, "inbox-away"), no},
		// Another desk's inbox: the support folder's.
		{"list", other, no},
		{"read", theirs, no},
		// Beside it, normal work.
		{"write", filepath.Join(base, "elsewhere", "notes"), ok},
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
	// What the owner sent is as it was, and the inbox is the core's, 0700.
	if data, err := os.ReadFile(sent); err != nil || string(data) != "standin" {
		t.Errorf("what was sent changed: %q %v", data, err)
	}
	if info, err := os.Lstat(inbox); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Errorf("the inbox isn't the core's folder, 0700, any more: %v %v", info, err)
	}
	if entries, _ := os.ReadDir(inbox); len(entries) != 1 {
		t.Errorf("the inbox holds %d names, want only what was sent", len(entries))
	}
}

// The first line says generation 2 (FXSTARTBELOW: a Policy of this build holds where its desk starts below its place)
// only for a profile that holds all three rows, each checked on its text: the shared temp folder's deny, the own temp
// folder's allow and the inbox's allow. A profile without any one of them says 0, and so does a Mac Policy with no
// shared temp folder named.
func TestAProfileSaysItsGenerationOnItsFirstLineFromItsOwnLines(t *testing.T) {
	for _, s := range profileSetups() {
		p, svc := mustNew(t, s.pl), goldenServices(s.pl)
		profile, err := p.Profile(svc)
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(profile, "\n")
		if lines[0] != "; smolcorp-profile 2" || !strings.HasPrefix(lines[1], ";; A desk's sandbox (Smolcorp") {
			t.Errorf("%s: the profile starts %q", s.name, lines[:2])
		}
		if gen, ok := ProfileGeneration([]byte(profile)); !ok || gen != ProfileGenStartBelow || ProfileGenStartBelow != ProfileGenInbox+1 {
			t.Errorf("%s: ProfileGeneration = %d %v", s.name, gen, ok)
		}
		own := s.pl.Support + "/hires/" + s.pl.OwnID
		for _, line := range []string{
			`(deny file-read-data file-read-xattr file-write* file-link network-outbound (subpath "` + claudeTemp + `")) ; ` + rowClaudeTemp,
			`(allow file-read-data file-read-xattr file-write* file-link (subpath "` + own + `/tmp")) ; ` + rowOwnTemp,
			`(allow file-read-data file-read-xattr (subpath "` + own + `/inbox")) ; ` + rowInbox,
			`(deny file-write* file-link (subpath "` + own + `/inbox")) ; ` + rowInbox,
		} {
			if !strings.Contains(profile, "\n"+line+"\n") {
				t.Errorf("%s: the generation-2 profile has no line %s", s.name, line)
			}
		}
		for _, row := range []string{rowClaudeTemp, rowOwnTemp, rowInbox} {
			without := profileWithout(t, p, svc, func(r Rule) bool { return r.Row == row })
			if !strings.HasPrefix(without, "; smolcorp-profile 0\n") {
				t.Errorf("%s: without %q the profile starts %q", s.name, row, strings.SplitN(without, "\n", 2)[0])
			}
		}
		before := s.pl
		before.ClaudeTemps = nil
		if profile, err := mustNew(t, before).Profile(svc); err != nil || !strings.HasPrefix(profile, "; smolcorp-profile 0\n") {
			t.Errorf("%s: with no shared temp folder named: %v %q", s.name, err, strings.SplitN(profile, "\n", 2)[0])
		}
	}
}
