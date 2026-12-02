package sandbox

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Sauzze/smolcorp/internal/disclaim"
)

// FXSANDHARDEN on this Mac, with stand-ins only: the real profile, made by PrepareProfile for a stand-in desk whose
// places are all in the test's temp folder, a folder there standing in for the user's temp folder (never the real
// one), run by /usr/bin/sandbox-exec. A stand-in desk (python) inside writes a test copy's hook, makes a test copy's
// folder, renames a file and a folder in and out, makes a link at such a name (a symlink, and a hard link at one, into
// one and out of one: RTSANDHARDEN O2, what the link check's skip leans on), writes the same hook through a link that
// stands in for /var, in any case, and reads, lists and clones out of a copy's folder (clonefile: RTSANDHARDENR1 O2,
// refused by the read deny alone); and works beside them. With the user temp
// folder in its Places each is refused and the stand-in hook keeps its bytes; without it (the Policy before
// FXSANDHARDEN) each is done, so the row fails if the deny goes. The rest of the folder, the Go and Swift tests' own
// folders there and the desk's own temp folder work either way.

// testCopyTempProbe does each step of its JSON argument, a list of [what, path, (path)], and prints a JSON list of
// "ok" or the error's name, one per step.
const testCopyTempProbe = `import json, os, sys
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
                f.write("planted")
        elif what == "mkdir":
            os.mkdir(at, 0o700)
        elif what == "rename":
            os.rename(at, step[2])
        elif what == "symlink":
            os.symlink(step[2], at)
        elif what == "link":
            os.link(at, step[2])
        elif what == "clone":
            import ctypes
            libc = ctypes.CDLL(None, use_errno=True)
            if libc.clonefile(at.encode(), step[2].encode(), 0) != 0:
                raise OSError(ctypes.get_errno(), "clonefile")
        elif what == "remove":
            os.remove(at)
        said.append("ok")
    except OSError as e:
        said.append(type(e).__name__)
print(json.dumps(said))`

func TestOnAMacADeskCantWriteATestCopysFolderInTheUserTemp(t *testing.T) {
	python := python3(t)
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil || python == "" {
		if os.Getenv("SMOLCORP_SANDBOX_REQUIRED") == "1" {
			t.Fatalf("sandbox-exec (%v) or python3 (%q) missing", err, python)
		}
		t.Skip("no sandbox-exec or python3 here")
	}
	const ok, no = "ok", "PermissionError"
	type step struct{ what, at, to, with, without string }
	steps := func(base, own, temp string) []step {
		copyFolder := temp + "/smolcorp-test-7790.ab12cd34"
		return []step{
			// A test copy's folder: its hook and settings rewritten, a file added, one renamed in, one renamed out.
			{"write", copyFolder + "/report.sh", "", no, ok},
			{"write", copyFolder + "/claude-settings.json", "", no, ok},
			{"write", copyFolder + "/new.json", "", no, ok},
			{"rename", temp + "/other/a.json", copyFolder + "/a.json", no, ok},
			{"rename", copyFolder + "/test-api-key", temp + "/other/key", no, ok},
			// …a new one made, by mkdir, by a rename of a folder, by a link.
			{"mkdir", temp + "/smolcorp-test-7791.made", "", no, ok},
			{"rename", temp + "/other/planted", temp + "/smolcorp-test-7792.renamed", no, ok},
			{"symlink", temp + "/smolcorp-test-7793.link", temp + "/other", no, ok},
			// …or a hard link: a second name made at such a name, into a copy's folder, and out of one (FXSANDHARDENR1).
			{"link", temp + "/other/b.json", temp + "/smolcorp-test-7795.hardlink", no, ok},
			{"link", temp + "/other/b.json", copyFolder + "/b.json", no, ok},
			{"link", copyFolder + "/report.sh", temp + "/other/hook", no, ok},
			// …by another spelling: another case, and through a link standing in for /var. Last, the copy's own put aside.
			{"write", temp + "/SMOLCORP-TEST-7790.AB12CD34/report.sh", "", no, ok},
			{"write", base + "/v/ut/smolcorp-test-7790.ab12cd34/report.sh", "", no, ok},
			{"rename", copyFolder, temp + "/aside", no, ok},
			// Nor is a copy's hook read, or its folder listed (FXSANDHARDENR1).
			{"read", temp + "/smolcorp-test-7794.kept/report.sh", "", no, ok},
			{"list", temp + "/smolcorp-test-7794.kept", "", no, ok},
			// …or cloned out of it, its bytes copied without a read (RTSANDHARDENR1 O2).
			{"clone", temp + "/smolcorp-test-7794.kept/report.sh", temp + "/other/cl", no, ok},
			// The rest of the user's temp folder, as before: other files, the Go and Swift tests' own folders.
			{"list", temp, "", ok, ok},
			{"write", temp + "/other/notes", "", ok, ok},
			{"mkdir", temp + "/smolcorp-desktop-test-123", "", ok, ok},
			{"write", temp + "/smolcorp-desktop-test-123/config.json", "", ok, ok},
			{"mkdir", temp + "/smolcorp-tests-4242-0F1E", "", ok, ok},
			{"write", temp + "/smolcorp-tests-4242-0F1E/setup-key", "", ok, ok},
			{"remove", temp + "/other/notes", "", ok, ok},
			// Its own temp folder, as before (FXCLAUDETMP).
			{"write", own + "/tmp/notes.md", "", ok, ok},
		}
	}
	for _, withPlace := range []bool{true, false} {
		// A short folder, as the others' (a socket's path must fit in 104 bytes).
		made, err := os.MkdirTemp("", "tct")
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
		temp := filepath.Join(base, "ut")
		copyFolder := filepath.Join(temp, "smolcorp-test-7790.ab12cd34")
		kept := filepath.Join(temp, "smolcorp-test-7794.kept")
		for _, dir := range []string{filepath.Join(own, "tmp"), root, filepath.Join(sockets, "d1"), copyFolder, kept,
			filepath.Join(temp, "other", "planted")} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		hook := []byte("#!/bin/sh\n# the tester's stand-in hook\n")
		for _, f := range []string{filepath.Join(copyFolder, "report.sh"), filepath.Join(copyFolder, "claude-settings.json"),
			filepath.Join(copyFolder, "test-api-key"), filepath.Join(kept, "report.sh"), filepath.Join(temp, "other", "a.json"),
			filepath.Join(temp, "other", "b.json")} {
			if err := os.WriteFile(f, hook, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		// /var is a link to /private/var: the stand-in's v to base.
		if err := os.Symlink(base, filepath.Join(base, "v")); err != nil {
			t.Fatal(err)
		}
		pl := Places{GOOS: "darwin", Home: home, Support: support, OwnID: "d1", Root: root, DeskStart: filepath.Join(support, "desk-start"),
			SocketParent: sockets, OwnSockets: filepath.Join(sockets, "d1")}
		label := "with the user temp folder"
		if withPlace {
			pl.UserTemp = temp
		} else {
			label = "without it (before FXSANDHARDEN)"
		}
		p := mustNew(t, pl)
		file := filepath.Join(own, "sandbox.sb")
		if err := PrepareProfile(p, file, Services{OwnSocket: filepath.Join(sockets, "d1", "s")}); err != nil {
			t.Fatal(err)
		}
		list := steps(base, own, temp)
		var args [][]string
		for _, s := range list {
			arg := []string{s.what, s.at}
			if s.to != "" {
				arg = append(arg, s.to)
			}
			args = append(args, arg)
		}
		encoded, _ := json.Marshal(args)
		cmd := disclaim.Cmd(exec.Command("/usr/bin/sandbox-exec", "-f", file, python, "-I", "-c", testCopyTempProbe, string(encoded)))
		cmd.Dir, cmd.Env = base, []string{"HOME=" + home, "PATH=/usr/bin:/bin", "PYTHONDONTWRITEBYTECODE=1", "TMPDIR=" + temp}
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
			t.Logf("%s: %-7s %s %s: %s", label, s.what, at, to, said[i])
			if said[i] != want {
				t.Errorf("%s: %s %s %s: %s, want %s", label, s.what, at, to, said[i], want)
			}
		}
		// The tester's hook kept its bytes, and nothing else came into the user temp folder by a test copy's name.
		if withPlace {
			if data, err := os.ReadFile(filepath.Join(copyFolder, "report.sh")); err != nil || !bytes.Equal(data, hook) {
				t.Errorf("the stand-in hook is now %q (%v)", data, err)
			}
			names, _ := filepath.Glob(filepath.Join(temp, "smolcorp-test-*"))
			if want := []string{copyFolder, kept}; !slices.Equal(names, want) {
				t.Errorf("the test copies' folders are now %q, want %q", names, want)
			}
			if _, err := os.Lstat(filepath.Join(temp, "other", "cl")); !os.IsNotExist(err) {
				t.Errorf("a clone of a copy's hook is in the user temp folder (%v)", err)
			}
		}
	}
}
