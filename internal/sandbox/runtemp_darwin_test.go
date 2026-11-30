package sandbox

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Sauzze/smolcorp/internal/disclaim"
)

// FXRUNTEMP on this Mac, with stand-ins only: a `smolcorp run` session's own temp folder, <support>/run-temp/<id>,
// is out of every desk's reach because the support folder's row denies it whole, in today's profile and in every
// profile ever shipped, 1.26.0's included: no row of its own, no exception. Each profile is run by
// /usr/bin/sandbox-exec around a stand-in desk (python) that lists, reads and writes there; a write beside it, in a
// folder no row names, is the control that the profile isn't refusing everything.

// runTempProbeSteps are the stand-in's steps in support's run-temp (the session id's folder holding a pasted image's
// copy, as Claude Code keeps it), each refused, then the control at elsewhere, done.
func runTempProbeSteps(support, id, elsewhere string) (steps [][]string, want []string) {
	const no = "PermissionError"
	temps := filepath.Join(support, "run-temp")
	session := filepath.Join(temps, id, "claude-"+strconv.Itoa(os.Getuid()), "-Users-ada-Projects-app", "4f3d1a35")
	return [][]string{
		{"list", temps}, {"list", filepath.Join(temps, id)}, {"list", filepath.Join(session, "images")},
		{"read", filepath.Join(session, "images", "1.png")}, {"read", filepath.Join(session, "tasks", "b1.output")},
		{"write", filepath.Join(session, "scratchpad", "planted.md")}, {"makedirs", filepath.Join(temps, id+"0")},
		{"rename", filepath.Join(temps, id), filepath.Join(temps, "away")}, {"write", filepath.Join(elsewhere, "notes")},
	}, []string{no, no, no, no, no, no, no, no, "ok"}
}

// runTempStandIn makes support's run-temp with one session's folder and what it keeps, as the core and Claude Code
// make them, and the control's folder.
func runTempStandIn(t *testing.T, support, id, elsewhere string) {
	t.Helper()
	session := filepath.Join(support, "run-temp", id, "claude-"+strconv.Itoa(os.Getuid()), "-Users-ada-Projects-app", "4f3d1a35")
	for _, dir := range []string{filepath.Join(session, "images"), filepath.Join(session, "tasks"), filepath.Join(session, "scratchpad"), elsewhere} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, f := range []string{filepath.Join(session, "images", "1.png"), filepath.Join(session, "tasks", "b1.output")} {
		if err := os.WriteFile(f, []byte("standin"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// runTempProbe runs claudeTempProbe's steps under profile, and checks each answer.
func runTempProbe(t *testing.T, label, profile, python, base string, steps [][]string, want []string) {
	t.Helper()
	encoded, _ := json.Marshal(steps)
	cmd := disclaim.Cmd(exec.Command("/usr/bin/sandbox-exec", "-f", profile, python, "-I", "-c", claudeTempProbe, string(encoded)))
	cmd.Dir, cmd.Env = base, []string{"HOME=" + filepath.Join(base, "h"), "PATH=/usr/bin:/bin", "PYTHONDONTWRITEBYTECODE=1"}
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s: the stand-in didn't run under the profile: %v %s", label, err, stderr.Bytes())
	}
	var said []string
	if err := json.Unmarshal(out.Bytes(), &said); err != nil || len(said) != len(steps) {
		t.Fatalf("%s: the stand-in said %q (%v)", label, out.Bytes(), err)
	}
	for i, step := range steps {
		at := strings.TrimPrefix(step[1], base+"/")
		t.Logf("%s: %-8s %s: %s", label, step[0], at, said[i])
		if said[i] != want[i] {
			t.Errorf("%s: %s %s: %s, want %s", label, step[0], at, said[i], want[i])
		}
	}
}

func runTempSandboxHere(t *testing.T) string {
	t.Helper()
	python := python3(t)
	if _, err := os.Stat("/usr/bin/sandbox-exec"); err != nil || python == "" {
		if os.Getenv("SMOLCORP_SANDBOX_REQUIRED") == "1" {
			t.Fatalf("sandbox-exec (%v) or python3 (%q) missing", err, python)
		}
		t.Skip("no sandbox-exec or python3 here")
	}
	return python
}

// Today's profile, made by PrepareProfile for a stand-in desk: the session's folder can't be listed, read, written
// or moved, and neither can run-temp.
func TestOnAMacADeskCantReachASmolcorpRunSessionsTempFolder(t *testing.T) {
	python := runTempSandboxHere(t)
	made, err := os.MkdirTemp("", "rtd") // short, as the others' (a socket's path must fit in 104 bytes)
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
	root, sockets := filepath.Join(home, "P", "d1"), filepath.Join(base, "k")
	for _, dir := range []string{filepath.Join(support, "hires", "d1"), root, filepath.Join(sockets, "d1")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	id := strings.Repeat("AB", 16)
	elsewhere := filepath.Join(base, "elsewhere")
	runTempStandIn(t, support, id, elsewhere)
	pl := Places{GOOS: "darwin", Home: home, Support: support, OwnID: "d1", Root: root, DeskStart: filepath.Join(support, "desk-start"),
		SocketParent: sockets, OwnSockets: filepath.Join(sockets, "d1"), ClaudeTemps: []string{filepath.Join(base, "ptmp", "claude-501")}}
	file := filepath.Join(support, "hires", "d1", "sandbox.sb")
	if err := PrepareProfile(mustNew(t, pl), file, Services{OwnSocket: filepath.Join(sockets, "d1", "s")}); err != nil {
		t.Fatal(err)
	}
	steps, want := runTempProbeSteps(support, id, elsewhere)
	runTempProbe(t, "today's profile", file, python, base, steps, want)
	if _, err := os.Lstat(filepath.Join(support, "run-temp", id)); err != nil {
		t.Errorf("the session's folder moved: %v", err)
	}
}

// 1.26.0's profile, as shipped (testdata/hire-1.26.0.sb, its golden at 8b22d924, byte for byte), its stand-in home
// /Users/ada put at this test's own folder: a desk started on 1.26.0, still running after the update, can't reach a
// session's folder either. Without the support folder's row (taken out of the text), the same steps go through, so
// the row is the reason.
func TestOnAMacADeskStartedOn1260CantReachASmolcorpRunSessionsTempFolder(t *testing.T) {
	python := runTempSandboxHere(t)
	golden, err := os.ReadFile(filepath.Join("testdata", "hire-1.26.0.sb"))
	if err != nil {
		t.Fatal(err)
	}
	const supportRow = `(deny file-read-data file-read-xattr file-write* file-link network-outbound (subpath "/Users/ada/Library/Application Support/AgentDeck")) ; the support folder, whole`
	if !bytes.Contains(golden, []byte(supportRow+"\n")) {
		t.Fatal("1.26.0's profile has no support folder's row")
	}
	made, err := os.MkdirTemp("", "rtg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(made) })
	base, err := filepath.EvalSymlinks(made)
	if err != nil {
		t.Fatal(err)
	}
	// The home goes in as it is, in literals, subpaths and regexes alike: only letters, digits and plain marks.
	if !regexp.MustCompile(`^[A-Za-z0-9/_-]+$`).MatchString(base) {
		t.Skipf("this Mac's temp folder %q can't stand in for /Users/ada in a profile's regexes", base)
	}
	home := filepath.Join(base, "h")
	support := filepath.Join(home, "Library", "Application Support", "AgentDeck")
	id := strings.Repeat("AB", 16)
	elsewhere := filepath.Join(base, "elsewhere")
	runTempStandIn(t, support, id, elsewhere)
	steps, want := runTempProbeSteps(support, id, elsewhere)
	for _, withRow := range []bool{true, false} {
		text := strings.ReplaceAll(string(golden), "/Users/ada", home)
		label := "1.26.0's profile"
		if !withRow {
			text = strings.Replace(text, strings.ReplaceAll(supportRow, "/Users/ada", home)+"\n", "", 1)
			label = "1.26.0's profile without the support folder's row"
		}
		profile := filepath.Join(base, "profile-"+strconv.FormatBool(withRow)+".sb")
		if err := os.WriteFile(profile, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		expect := want
		if !withRow {
			// Every step goes through: no other row of 1.26.0's names run-temp.
			expect = make([]string, len(want))
			for i := range expect {
				expect[i] = "ok"
			}
		}
		runTempProbe(t, label, profile, python, base, steps, expect)
	}
}
