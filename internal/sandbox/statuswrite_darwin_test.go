package sandbox

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Sauzze/smolcorp/internal/disclaim"
)

// FXSTATUSWRITE and FXSTATUSWRITER1 on this Mac, with stand-ins only: a hire's brief asks it to write its STATUS.md
// (and its report) in its own folder in the support folder, and Claude Code's Write and Edit tools first open that
// folder itself, then save the file whole through a temporary copy beside it. The profile let neither (EPERM), though
// the start's check, which opened STATUS.md in place, passed. The real profile, made by PrepareProfile for a stand-in
// desk whose places are all in the test's temp folder, run by /usr/bin/sandbox-exec; a stand-in (python) saves each
// file as Claude Code 2.1.332 does, and the real `enter` (this test program) checks the start.

// claudeSave does each step of its JSON argument, a list of [what, path, (more)], and prints a JSON list of "ok" or
// the error's name, one per step.
//
// "save" is Claude Code's Write and Edit tools (UHe): the file's folder opened O_RDONLY|O_DIRECTORY|O_CLOEXEC and held
// (pinWriteTarget, yw → Ps), any error but ENOENT refused; the file there read first (readExisting); a copy beside it,
// <path>.tmp.<pid>.<12 hex digits>, made new by its path with no link anywhere on it (O_NOFOLLOW_ANY, 0x20000000), with
// the file's mode when it was there; written, its mode set, synced, closed; renamed in the held folder (renameat). A
// copy it can't make is the error, but for EACCES on a file that's there, written in place; a rename refused with
// EXDEV, EPERM, EEXIST or EBUSY is written in place, the file made if it isn't there; a copy left behind is removed in
// the held folder (unlinkat).
//
// "read" opens a file and reads a byte; "list" lists a folder; "create" makes a new file by its name; "link" a hard
// link at the path to the one named after it; "rename" renames the path to the one named after it; "copyonto" makes
// a copy as "save" does, beside the file named after it, and renames it onto that file, removing it if refused.
const claudeSave = `import errno, json, os, secrets, sys
NOFOLLOW_ANY = 0x20000000
said = []
def in_place(at, content):
    fd = os.open(at, os.O_WRONLY | os.O_CREAT | os.O_NOFOLLOW, 0o644)
    try:
        os.ftruncate(fd, 0)
        os.write(fd, content)
        os.fsync(fd)
    finally:
        os.close(fd)
def make_copy(at, mode):
    tmp = "%s.tmp.%d.%s" % (at, os.getpid(), secrets.token_hex(6))
    fd = os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_CLOEXEC | NOFOLLOW_ANY, 0o600 if mode is not None else 0o644)
    return tmp, fd
def save(at, content):
    content = content.encode()
    held = os.open(os.path.dirname(at), os.O_RDONLY | os.O_DIRECTORY | os.O_CLOEXEC)
    try:
        mode = None
        try:
            mode = os.lstat(at).st_mode & 0o7777
            with open(at, "rb") as f:
                f.read()
        except FileNotFoundError:
            pass
        try:
            tmp, fd = make_copy(at, mode)
        except OSError as e:
            if e.errno == errno.EACCES and mode is not None:
                return in_place(at, content)
            raise
        name, tmpname = os.path.basename(at), os.path.basename(tmp)
        try:
            try:
                os.write(fd, content)
                if mode is not None:
                    os.fchmod(fd, mode)
                os.fsync(fd)
            finally:
                os.close(fd)
            try:
                os.rename(tmpname, name, src_dir_fd=held, dst_dir_fd=held)
            except OSError as e:
                if e.errno not in (errno.EXDEV, errno.EPERM, errno.EEXIST, errno.EBUSY):
                    raise
                in_place(at, content)
        finally:
            try:
                os.unlink(tmpname, dir_fd=held)
            except OSError:
                pass
    finally:
        os.close(held)
for step in json.loads(sys.argv[1]):
    what, at = step[0], step[1]
    try:
        if what == "save":
            save(at, step[2])
        elif what == "read":
            with open(at, "rb") as f:
                f.read(1)
        elif what == "list":
            os.listdir(at)
        elif what == "create":
            os.close(os.open(at, os.O_WRONLY | os.O_CREAT | os.O_EXCL | os.O_NOFOLLOW, 0o644))
        elif what == "link":
            os.link(step[2], at)
        elif what == "rename":
            os.rename(at, step[2])
        elif what == "copyonto":
            tmp, fd = make_copy(step[2], None)
            os.close(fd)
            try:
                os.rename(tmp, step[2])
            except OSError:
                os.unlink(tmp)
                raise
        said.append("ok")
    except OSError as e:
        said.append(type(e).__name__)
print(json.dumps(said))`

// statusDesk is a stand-in desk d1 for these rows, its profile written, beside another, d2: its own folder with a
// brief, its fence, a file of the core's (notes.txt), a copy left from a save and the folders the core makes in it, and
// d2's STATUS.md. The test's temp folder is short, as the others' (a socket's path must fit in 104 bytes).
type statusDesk struct {
	base, support, own, other, profile, python string
}

// statusCopy is a copy's name as Claude Code makes one, after a file's.
const statusCopy = ".tmp.4242.0123456789ab"

func newStatusDesk(t *testing.T) statusDesk {
	t.Helper()
	python := python3(t)
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil || python == "" {
		if os.Getenv("SMOLCORP_SANDBOX_REQUIRED") == "1" {
			t.Fatalf("sandbox-exec (%v) or python3 (%q) missing", err, python)
		}
		t.Skip("no sandbox-exec or python3 here")
	}
	made, err := os.MkdirTemp("", "stw")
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
	d := statusDesk{base: base, support: support, own: filepath.Join(support, "hires", "d1"), other: filepath.Join(support, "hires", "d2"), python: python}
	root := filepath.Join(home, "P", "d1")
	sockets := filepath.Join(base, "k")
	for _, dir := range []string{d.own, d.other, root, filepath.Join(sockets, "d1"), filepath.Join(d.own, InboxName), filepath.Join(d.own, "claude"),
		filepath.Join(d.own, OwnTempName), filepath.Join(d.own, ReapMarkFolder)} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(d.own, "BRIEF.md"), filepath.Join(d.other, "STATUS.md"), filepath.Join(d.own, "settings.json"),
		filepath.Join(d.own, "notes.txt"), filepath.Join(d.own, "REPORT.md"+statusCopy), filepath.Join(d.own, InboxName, "1.png"),
		filepath.Join(d.own, "claude", ".claude.json"), filepath.Join(d.own, OwnTempName, "b1.output"), filepath.Join(d.own, ReapMarkFolder, "m")} {
		if err := os.WriteFile(f, []byte("standin\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	pl := Places{GOOS: "darwin", Home: home, Support: support, OwnID: "d1", Root: root, DeskStart: filepath.Join(support, "desk-start"),
		SocketParent: sockets, OwnSockets: filepath.Join(sockets, "d1"), ClaudeTemps: []string{filepath.Join(base, "ptmp", "claude-501")}}
	d.profile = filepath.Join(d.own, "sandbox.sb")
	if err := PrepareProfile(mustNew(t, pl), d.profile, Services{OwnSocket: filepath.Join(sockets, "d1", "s")}); err != nil {
		t.Fatal(err)
	}
	return d
}

// without writes d's profile with row's line taken out, beside it in the test's folder, and gives its path.
func without(t *testing.T, profile, row, at string) string {
	t.Helper()
	data, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal(err)
	}
	var kept []string
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasSuffix(line, " ; "+sbComment(row)) {
			kept = append(kept, line)
		}
	}
	if lines := strings.Count(string(data), "\n") + 1; lines-len(kept) != 1 {
		t.Fatalf("the profile has %d lines for %q, want 1", lines-len(kept), row)
	}
	file := filepath.Join(at, "without.sb")
	if err := os.WriteFile(file, []byte(strings.Join(kept, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	return file
}

// statusStep is one step of claudeSave, and what it must say.
type statusStep struct{ what, at, more, want string }

// said has the stand-in do steps under profile and gives what it said of each.
func (d statusDesk) said(t *testing.T, profile string, steps []statusStep) []string {
	t.Helper()
	var args [][]string
	for _, s := range steps {
		arg := []string{s.what, s.at}
		if s.more != "" {
			arg = append(arg, s.more)
		}
		args = append(args, arg)
	}
	encoded, _ := json.Marshal(args)
	cmd := disclaim.Cmd(exec.Command("/usr/bin/sandbox-exec", "-f", profile, d.python, "-I", "-c", claudeSave, string(encoded)))
	cmd.Dir, cmd.Env = d.base, []string{"HOME=" + filepath.Join(d.base, "h"), "PATH=/usr/bin:/bin", "PYTHONDONTWRITEBYTECODE=1"}
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the stand-in didn't run under the profile: %v %s", err, stderr.Bytes())
	}
	var said []string
	if err := json.Unmarshal(out.Bytes(), &said); err != nil || len(said) != len(steps) {
		t.Fatalf("the stand-in said %q (%v)", out.Bytes(), err)
	}
	return said
}

// run has the stand-in do steps under d's profile and checks what each said, and that no copy of a save is left in
// its folder but the one the test put there.
func (d statusDesk) run(t *testing.T, steps []statusStep) {
	t.Helper()
	said := d.said(t, d.profile, steps)
	for i, s := range steps {
		at := strings.TrimPrefix(s.at, d.base+"/")
		t.Logf("%-8s %s: %s", s.what, at, said[i])
		if said[i] != s.want {
			t.Errorf("%s %s: %s, want %s", s.what, at, said[i], s.want)
		}
	}
	left, _ := filepath.Glob(filepath.Join(d.own, "*.tmp.*"))
	if len(left) != 1 || left[0] != filepath.Join(d.own, "REPORT.md"+statusCopy) {
		t.Errorf("copies in its folder: %q", left)
	}
}

// The write row: under the desk's real profile, its STATUS.md is saved as Claude Code's Write tool saves it, made and
// then changed (its Edit tool, the same way), and so are a numbered status and a report beside it, as briefPlace
// names them; the start's own check still writes it in place. Without the row for its own folder, or the one for
// Claude Code's copy, each save is refused (PermissionError): the hire's report of 29 Nov.
func TestOnAMacAHireSavesItsStatusAsClaudeCodeDoes(t *testing.T) {
	d := newStatusDesk(t)
	status := filepath.Join(d.own, "STATUS.md")
	d.run(t, []statusStep{
		{"save", status, "Started.\n", "ok"},
		{"save", status, "Started.\nDone: the first part.\n", "ok"},
		{"save", filepath.Join(d.own, "STATUS-2.md"), "Started.\n", "ok"},
		{"save", filepath.Join(d.own, "REVIEW.md"), "Nothing found.\n", "ok"},
	})
	if got, err := os.ReadFile(status); err != nil || string(got) != "Started.\nDone: the first part.\n" {
		t.Errorf("its STATUS.md holds %q (%v), not what it saved last", got, err)
	}
}

// The "nothing else" row: under the same profile, the copy's name and the folder's read open nothing more. Its
// brief, numbered or not, is refused to Claude Code's save (the copy is made, the rename onto the brief and the write
// in place after it aren't, and the copy is gone) and keeps what it held, and a copy renamed onto its fence is refused;
// another hire's STATUS.md is refused, and so is the copy's name in another hire's folder, in the hires folder and at
// the top of the support folder; in its own folder, any other name (a file of another kind, another file's copy, a
// copy's name with a shorter tail, one that also names a brief) and a hard link to its brief under the copy's name are
// refused too. A copy is written, never read. Its own folder is the core's: it can't be renamed away.
func TestOnAMacClaudeCodesCopyOpensNothingElseInTheSupportFolder(t *testing.T) {
	d := newStatusDesk(t)
	const no = "PermissionError"
	brief := filepath.Join(d.own, "BRIEF.md")
	d.run(t, []statusStep{
		{"save", brief, "Do something else.\n", no},
		{"save", filepath.Join(d.own, "BRIEF-2.md"), "Do something else.\n", no},
		{"copyonto", "", brief, no},
		{"copyonto", "", filepath.Join(d.own, "settings.json"), no},
		{"save", filepath.Join(d.other, "STATUS.md"), "Not mine.\n", no},
		{"create", filepath.Join(d.other, "STATUS.md"+statusCopy), "", no},
		{"create", filepath.Join(d.support, "hires", "STATUS.md"+statusCopy), "", no},
		{"create", filepath.Join(d.support, "STATUS.md"+statusCopy), "", no},
		{"create", filepath.Join(d.own, "other.txt"), "", no},
		{"create", filepath.Join(d.own, "settings.json"+statusCopy), "", no},
		{"create", filepath.Join(d.own, "sandbox.sb"+statusCopy), "", no},
		{"create", filepath.Join(d.own, "STATUS.md.tmp.4242.0123"), "", no},
		{"create", filepath.Join(d.own, "BRIEF.md.tmp.4242.012345678.md"), "", no},
		{"link", filepath.Join(d.own, "STATUS.md"+statusCopy), brief, no},
		{"read", filepath.Join(d.own, "REPORT.md"+statusCopy), "", no},
		{"rename", d.own, d.own + "-away", no},
	})
	if got, err := os.ReadFile(brief); err != nil || string(got) != "standin\n" {
		t.Errorf("its brief holds %q (%v), not what the core wrote", got, err)
	}
	for _, f := range []string{filepath.Join(d.other, "STATUS.md"), filepath.Join(d.own, "settings.json")} {
		if got, err := os.ReadFile(f); err != nil || string(got) != "standin\n" {
			t.Errorf("%s holds %q (%v)", f, got, err)
		}
	}
}

// The two conditions on the folder's read, under the real profile and under the same profile without its line
// (the profile before FXSTATUSWRITER1): the one thing the line changes is the listing of the desk's own folder, by its
// own id. Every other look reads as it did: another hire's folder and the hires folder itself aren't listed; of the
// folders the core makes in its own, the mark's isn't listed, and its inbox, Claude folder and temp folder are listed
// as they were, by their own rows; and every file in its folder reads as before: its brief and fence, which its own
// rows let it read, yes, and a file of the core's and a copy, no.
func TestOnAMacTheOwnFoldersReadListsOnlyThatFolder(t *testing.T) {
	d := newStatusDesk(t)
	const ok, no = "ok", "PermissionError"
	steps := []statusStep{
		{"list", d.own, "", ok},
		{"list", d.other, "", no},
		{"list", filepath.Join(d.support, "hires"), "", no},
		{"list", d.support, "", no},
		{"list", filepath.Join(d.own, ReapMarkFolder), "", no},
		{"list", filepath.Join(d.own, InboxName), "", ok},
		{"list", filepath.Join(d.own, "claude"), "", ok},
		{"list", filepath.Join(d.own, OwnTempName), "", ok},
		{"read", filepath.Join(d.own, "BRIEF.md"), "", ok},
		{"read", filepath.Join(d.own, "settings.json"), "", ok},
		{"read", filepath.Join(d.own, "sandbox.sb"), "", ok},
		{"read", filepath.Join(d.own, "notes.txt"), "", no},
		{"read", filepath.Join(d.own, "REPORT.md"+statusCopy), "", no},
		{"read", filepath.Join(d.own, ReapMarkFolder, "m"), "", no},
		{"read", filepath.Join(d.other, "STATUS.md"), "", no},
	}
	with := d.said(t, d.profile, steps)
	before := d.said(t, without(t, d.profile, rowOwnFolder, d.base), steps)
	for i, s := range steps {
		at := strings.TrimPrefix(s.at, d.base+"/")
		t.Logf("%-5s %s: %s (before: %s)", s.what, at, with[i], before[i])
		if with[i] != s.want {
			t.Errorf("%s %s: %s, want %s", s.what, at, with[i], s.want)
		}
		if changed := with[i] != before[i]; changed != (i == 0) {
			t.Errorf("%s %s: %s, and %s without the folder's line: only its own folder's listing may change", s.what, at, with[i], before[i])
		}
	}
}

// The start's check (N1): under the real profile, the real `enter` saves beside the desk's status as Claude Code does,
// and passes; under the same profile without the folder's line, or without the copy's, the start is refused on that
// row, and nothing runs. Either way nothing it made is left in its folder.
func TestOnAMacTheStartSavesItsStatusAsClaudeCodeDoes(t *testing.T) {
	sandboxExec := sandboxExecOrSkip(t)
	for _, missing := range []string{"", rowOwnFolder, rowStatusCopy} {
		d := newStandInDesk(t)
		p := mustNew(t, Places{GOOS: "darwin", Home: d.home, Support: d.support, OwnID: "h1", Root: d.root,
			HiresFolder: filepath.Dir(d.root), SocketParent: filepath.Join(d.base, "k"), OwnSockets: filepath.Join(d.base, "k", "h1")})
		profile := filepath.Join(d.own, "sandbox.sb")
		if err := PrepareProfile(p, profile); err != nil {
			t.Fatal(err)
		}
		if missing != "" {
			profile = without(t, profile, missing, d.base)
		}
		names := func() []string {
			entries, _ := os.ReadDir(d.own)
			var names []string
			for _, e := range entries {
				names = append(names, e.Name())
			}
			return names
		}
		was := names()
		s := mustStart(t, d.checks)
		waited, stderr, out := runEnter(t, s, d, sandboxExec, "-f", profile)
		var refused *Refused
		switch {
		case missing == "" && waited != nil:
			t.Errorf("the real profile: the core refused enter: %v (%s)", waited, stderr)
		case missing != "" && !errors.As(waited, &refused):
			t.Errorf("without %q: the core took it: %v (%s)", missing, waited, stderr)
		case missing != "" && !strings.Contains(refused.Why, "not saved as Claude Code saves it"):
			t.Errorf("without %q: refused for another row: %v", missing, refused)
		}
		t.Logf("without %q: %v", missing, waited)
		if _, err := os.Lstat(out); (err == nil) != (missing == "") {
			t.Errorf("without %q: the desk's program ran: %v", missing, err == nil)
		}
		if now := names(); !slices.Equal(now, was) {
			t.Errorf("without %q: its folder held %q, and %q after enter", missing, was, now)
		}
	}
}
