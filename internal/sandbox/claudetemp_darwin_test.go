package sandbox

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Sauzze/smolcorp/internal/disclaim"
)

// FXCLAUDETMP on this Mac, with stand-ins only: Claude Code's shared temp folder (claude-<uid> in /private/tmp, which
// /tmp leads to) holds every session's images, background output and scratchpad. The real profile, made by
// PrepareProfile for a stand-in desk whose places are all in the test's temp folder, the shared folder a stand-in
// there too (never the owner's real one), with a link standing in for /tmp, run by /usr/bin/sandbox-exec. A stand-in
// desk (python) inside lists and reads the shared folder, by its name and through the link, writes there, reads
// another desk's own temp folder, and does in its own what Claude Code does at its start (claude-<uid> made, opened
// with no link followed, made 0700) and then (a background output written and read). With the shared folder's place
// every look there is refused; without it (the Policy before FXCLAUDETMP) each is done, so the row fails if the
// shared folder's row goes. Its own folder works either way, and its folder itself can't be moved, removed or chmod.

// claudeTempProbe does each step of its JSON argument, a list of [what, path, (path)], and prints a JSON list of "ok"
// or the error's name, one per step.
const claudeTempProbe = `import json, os, sys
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
        elif what == "makedirs":
            os.makedirs(at, mode=0o700, exist_ok=True)
        elif what == "nofollow":
            fd = os.open(at, os.O_RDONLY | os.O_DIRECTORY | os.O_NOFOLLOW)
            if os.fstat(fd).st_uid != os.getuid():
                raise PermissionError("another user's")
            os.fchmod(fd, 0o700)
            os.close(fd)
        elif what == "rename":
            os.rename(at, step[2])
        elif what == "chmod":
            os.chmod(at, 0o755)
        said.append("ok")
    except OSError as e:
        said.append(type(e).__name__)
print(json.dumps(said))`

func TestOnAMacADeskCantReachTheSharedClaudeTempFolderOnlyItsOwn(t *testing.T) {
	python := python3(t)
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil || python == "" {
		if os.Getenv("SMOLCORP_SANDBOX_REQUIRED") == "1" {
			t.Fatalf("sandbox-exec (%v) or python3 (%q) missing", err, python)
		}
		t.Skip("no sandbox-exec or python3 here")
	}
	const ok, no = "ok", "PermissionError"
	name := "claude-" + strconv.Itoa(os.Getuid())
	type step struct{ what, at, to, with, without string }
	steps := func(base, own, shared string) []step {
		session := shared + "/-Users-ada-Projects-app/4f3d1a35"
		mine := own + "/tmp/" + name + "/-Users-ada-P-d1/5e6f7a8b"
		other := filepath.Dir(own) + "/d2/tmp/" + name + "/-Users-ada-P-d2/9c0d1e2f/tasks/b1.output"
		return []step{
			// The shared folder: every session's images, background output and scratchpad, by its name and through the
			// link that stands in for /tmp.
			{"list", shared, "", no, ok},
			{"list", session + "/images", "", no, ok},
			{"read", session + "/images/1.png", "", no, ok},
			{"read", session + "/tasks/b1.output", "", no, ok},
			{"read", base + "/t/" + name + "/-Users-ada-Projects-app/4f3d1a35/scratchpad/notes.md", "", no, ok},
			{"write", session + "/scratchpad/planted.md", "", no, ok},
			{"makedirs", shared + "/-Users-ada-P-d1/new", "", no, ok},
			// Another desk's own temp folder: the support folder's, either way.
			{"read", other, "", no, no},
			// Its own: what its Claude Code does at its start and then.
			{"makedirs", mine + "/tasks", "", ok, ok},
			{"nofollow", own + "/tmp/" + name, "", ok, ok},
			{"write", mine + "/tasks/b1.output", "", ok, ok},
			{"read", mine + "/tasks/b1.output", "", ok, ok},
			{"write", mine + "/scratchpad-notes.md", "", ok, ok},
			// …but its folder itself stays the core's.
			{"chmod", own + "/tmp", "", no, no},
			{"rename", own + "/tmp", own + "/tmp-away", no, no},
			// Beside it, normal work.
			{"write", base + "/elsewhere/notes", "", ok, ok},
		}
	}
	for _, withPlace := range []bool{true, false} {
		// A short folder, as the others' (a socket's path must fit in 104 bytes).
		made, err := os.MkdirTemp("", "ctd")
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
		root := filepath.Join(home, "P", "d1")
		sockets := filepath.Join(base, "k")
		shared := filepath.Join(base, "ptmp", name)
		session := filepath.Join(shared, "-Users-ada-Projects-app", "4f3d1a35")
		for _, dir := range []string{filepath.Join(own, "tmp"), root, filepath.Join(sockets, "d1"), filepath.Join(base, "elsewhere"),
			filepath.Join(session, "images"), filepath.Join(session, "tasks"), filepath.Join(session, "scratchpad"),
			filepath.Join(support, "hires", "d2", "tmp", name, "-Users-ada-P-d2", "9c0d1e2f", "tasks")} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		for _, f := range []string{filepath.Join(session, "images", "1.png"), filepath.Join(session, "tasks", "b1.output"),
			filepath.Join(session, "scratchpad", "notes.md"),
			filepath.Join(support, "hires", "d2", "tmp", name, "-Users-ada-P-d2", "9c0d1e2f", "tasks", "b1.output")} {
			if err := os.WriteFile(f, []byte("standin"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		// /tmp is a link to /private/tmp: the stand-in's t to its ptmp.
		if err := os.Symlink(filepath.Join(base, "ptmp"), filepath.Join(base, "t")); err != nil {
			t.Fatal(err)
		}
		pl := Places{GOOS: "darwin", Home: home, Support: support, OwnID: "d1", Root: root, DeskStart: filepath.Join(support, "desk-start"),
			SocketParent: sockets, OwnSockets: filepath.Join(sockets, "d1")}
		label := "with the shared folder's place"
		if withPlace {
			pl.ClaudeTemps = []string{shared}
		} else {
			label = "without it (before FXCLAUDETMP)"
		}
		p := mustNew(t, pl)
		file := filepath.Join(own, "sandbox.sb")
		if err := PrepareProfile(p, file, Services{OwnSocket: filepath.Join(sockets, "d1", "s")}); err != nil {
			t.Fatal(err)
		}
		list := steps(base, own, shared)
		var args [][]string
		for _, s := range list {
			arg := []string{s.what, s.at}
			if s.to != "" {
				arg = append(arg, s.to)
			}
			args = append(args, arg)
		}
		encoded, _ := json.Marshal(args)
		cmd := disclaim.Cmd(exec.Command("/usr/bin/sandbox-exec", "-f", file, python, "-I", "-c", claudeTempProbe, string(encoded)))
		cmd.Dir, cmd.Env = base, []string{"HOME=" + home, "PATH=/usr/bin:/bin", "PYTHONDONTWRITEBYTECODE=1"}
		var out, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("the stand-in didn't run under the profile: %v %s", err, stderr.Bytes())
		}
		var said []string
		if err := json.Unmarshal(out.Bytes(), &said); err != nil || len(said) != len(list) {
			t.Fatalf("the stand-in said %q (%v)", out.Bytes(), err)
		}
		for i, s := range list {
			want := s.with
			if !withPlace {
				want = s.without
			}
			at, to := strings.TrimPrefix(s.at, base+"/"), strings.TrimPrefix(s.to, base+"/")
			t.Logf("%s: %-8s %s %s: %s", label, s.what, at, to, said[i])
			if said[i] != want {
				t.Errorf("%s: %s %s %s: %s, want %s", label, s.what, at, to, said[i], want)
			}
		}
		// What the shared folder held is as it was, and its own folder is still the core's, 0700.
		if withPlace {
			if _, err := os.Lstat(filepath.Join(session, "scratchpad", "planted.md")); err == nil {
				t.Error("the desk planted a file in the shared folder")
			}
		}
		if info, err := os.Lstat(filepath.Join(own, "tmp")); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Errorf("its own temp folder isn't the core's folder, 0700, any more: %v %v", info, err)
		}
	}
}
