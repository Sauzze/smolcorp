//go:build !windows

package desktop

import (
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// FXCLAUDETMP (RT126IMGDR1's B1 and O1): every Claude Code desk the engine starts gets CLAUDE_CODE_TMPDIR set to a
// temp folder of its own, hires/<id>/tmp, which the core makes (0700, the owner's, never a link) and takes away at its
// fire; so its pasted images, background output and scratchpad are never in the shared /tmp/claude-<uid>. Stand-ins
// only: the tests' own support folder, no real Claude Code.

// tempChanges is the plan's CLAUDE_CODE_TMPDIR changes.
func tempChanges(p deskPlan) []envChange {
	return slices.DeleteFunc(slices.Clone(p.Changes), func(c envChange) bool { return c.Name != deskTempEnvironment })
}

// wantsOwnTemp checks a desk's start script sets CLAUDE_CODE_TMPDIR to its own temp folder, made as the core makes it.
func wantsOwnTemp(t *testing.T, what, script, id string) {
	t.Helper()
	folder := deskTempFolder(supportDir, id)
	if want := "export " + deskTempEnvironment + "=" + shellQuoted(folder) + "\n"; !strings.Contains(script, want) {
		t.Errorf("%s: the start lacks %q:\n%s", what, want, script)
	}
	if info, err := os.Lstat(folder); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Errorf("%s: its own temp folder isn't a folder, 0700: %v %v", what, info, err)
	}
}

func TestADesksPlanSetsItsOwnTempFolderOverTheTerminals(t *testing.T) {
	isolate(t)
	start := hireStart{Role: testHireRole(), Message: "go", DefaultAccount: true, DeskClaude: "/s/hires/x/claude", DeskTemp: "/s/hires/x/tmp",
		Settings: testSettings("/s/hires/x/settings.json"), SendKey: "fake-send-tmp", HookKey: "fake-hook-tmp"}
	plan, err := start.plan()
	if err != nil {
		t.Fatal(err)
	}
	if got := tempChanges(plan); len(got) != 1 || got[0] != (envChange{Name: deskTempEnvironment, Value: "/s/hires/x/tmp"}) {
		t.Errorf("CLAUDE_CODE_TMPDIR: %+v", got)
	}
	// The terminal's own value is replaced: never the shared folder, nor one the owner's shell names.
	env, err := deskEnvironment([]string{deskTempEnvironment + "=/tmp", "PATH=/bin"}, plan, nil)
	if err != nil || !slices.Contains(env, deskTempEnvironment+"=/s/hires/x/tmp") || slices.Contains(env, deskTempEnvironment+"=/tmp") {
		t.Errorf("the pane's environment %q (%v)", env, err)
	}
	// Another agent's start says nothing of Claude Code's temp folder.
	codex, err := hireStart{Role: Role{Name: "Co", Agent: "codex"}, Message: "x", DefaultAccount: true, DeskTemp: "/s/t"}.plan()
	if err != nil || len(tempChanges(codex)) != 0 {
		t.Errorf("codex's plan: %+v %v", codex.Changes, err)
	}
}

// The managed hire's start, the GM's too, sets it; its fire and a start that never reports take it away; Take over's
// Hand back resumes with it; Restart in the sandbox makes it new; the launcher's engine hire is given it.
func TestEveryEngineStartGivesClaudeCodeItsOwnTempFolder(t *testing.T) {
	resumeClaude(t, "2.1.332 (Claude Code)") // Hand back goes on only on a Claude Code that keeps a held call from running (FXREALROWS)
	d, r, hire := hiredForFire(t, "")
	wantsOwnTemp(t, "a managed hire", r.script(hire), hire.ID)

	// Take over's Hand back: the same folder, its files with it.
	writeFile(t, filepath.Join(deskTempFolder(supportDir, hire.ID), "kept"), "x")
	r.tmux.up = false
	_ = os.Remove(hire.TmuxSocket)
	handBackSession(t, hire, "")
	if _, err := d.t3ResumeInTmux(hire, t3TakeOverSession, nil); err != nil {
		t.Fatal(err)
	}
	wantsOwnTemp(t, "Hand back", r.script(hire), hire.ID)
	if _, err := os.Stat(filepath.Join(deskTempFolder(supportDir, hire.ID), "kept")); err != nil {
		t.Errorf("Hand back emptied its temp folder: %v", err)
	}

	// Its fire takes it away, its own folder (its recap) staying.
	windowShows(r, pane(t, "idle-empty"), true)
	exitingPane(r, "0", true)
	if _, err := fireEngineHire(hire, 0, r.o, false); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(deskTempFolder(supportDir, hire.ID)); !os.IsNotExist(err) {
		t.Errorf("the fired desk's temp folder is still there: %v", err)
	}
	if _, err := os.Stat(hireFolder(supportDir, hire.ID)); err != nil {
		t.Errorf("the hire's own folder went too: %v", err)
	}

	// The GM's start, and a start that never reports.
	stopDecksOf(t)
	r2 := newEngineRig(t)
	gm, err := runManagedHire(r2.request("gm"), r2.o)
	if err != nil {
		t.Fatal(err)
	}
	wantsOwnTemp(t, "the GM", r2.script(gm), gm.ID)
	late, err := runManagedHire(r2.request("janitor"), r2.o)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1000, 0)
	r2.o.Now = func() time.Time { return now }
	r2.o.Pause = func(d time.Duration) { now = now.Add(d) }
	watchManagedHire(late, 0, r2.o)
	if _, err := os.Lstat(deskTempFolder(supportDir, late.ID)); !os.IsNotExist(err) {
		t.Errorf("a start that never reported left its temp folder: %v", err)
	}
}

// Restart in the sandbox: an old desk ran as the owner, so whatever it left at its temp folder's name (here a link to
// another desk's) is taken away as a link and the folder made new, the core's.
func TestARestartInTheSandboxMakesTheDesksTempFolderNew(t *testing.T) {
	d, r, old, _ := oldDeskRig(t)
	other := filepath.Join(t.TempDir(), "another-desks-tmp")
	writeFile(t, filepath.Join(other, "images", "1.png"), "standin")
	folder := deskTempFolder(supportDir, old.ID)
	if err := os.RemoveAll(folder); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, folder); err != nil {
		t.Fatal(err)
	}
	if status, answer := d.restartInSandbox(old.ID); status != http.StatusOK {
		t.Fatalf("%d %v", status, answer)
	}
	wantsOwnTemp(t, "a restart", r.script(registered(t)[0]), old.ID)
	if _, err := os.Stat(filepath.Join(other, "images", "1.png")); err != nil {
		t.Errorf("the link was followed: %v", err)
	}
}

// The launcher's engine hire (Windows's way, tested on every system its rig runs on) is handed its own temp folder
// with its environment, made in its own folder, and its fire takes it away (RT126CLAUDETMP O2), its own folder (its
// recap) staying.
func TestTheLaunchersEngineHireGetsItsOwnTempFolder(t *testing.T) {
	r := newLRig(t)
	var janitor Hire
	for _, role := range []string{"janitor", "gm"} {
		hire, window := r.hire(role)
		if got := window.env.Set[deskTempEnvironment]; got != deskTempFolder(supportDir, hire.ID) {
			t.Errorf("%s: CLAUDE_CODE_TMPDIR %q, want %q", role, got, deskTempFolder(supportDir, hire.ID))
		}
		if info, err := os.Lstat(deskTempFolder(supportDir, hire.ID)); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
			t.Errorf("%s: its temp folder: %v %v", role, info, err)
		}
		if role == "janitor" {
			janitor = hire
		}
	}
	writeFile(t, filepath.Join(deskTempFolder(supportDir, janitor.ID), "claude-501", "p", "s", "tasks", "b1.output"), "standin")
	if kept, err := r.d.fireLauncherHire(janitor, r.o, false); err != nil || kept != "" {
		t.Fatalf("fire: %q %v", kept, err)
	}
	if _, err := os.Lstat(deskTempFolder(supportDir, janitor.ID)); !os.IsNotExist(err) {
		t.Errorf("the fired launcher hire's temp folder is still there: %v", err)
	}
	if _, err := os.Stat(hireFolder(supportDir, janitor.ID)); err != nil {
		t.Errorf("the hire's own folder went too: %v", err)
	}
}

// A Mac desk's Places name the shared folder as the kernel finds it, and the one the core's own CLAUDE_CODE_TMPDIR
// names, once.
func TestTheSharedTempFoldersAreSpelledAsTheKernelFindsThem(t *testing.T) {
	name := "claude-" + strconv.Itoa(os.Getuid())
	shared := filepath.Join(physical("/tmp"), name)
	own := t.TempDir()
	for _, c := range []struct {
		env  string
		want []string
	}{
		{"", []string{shared}},
		{"/tmp", []string{shared}},
		{"/tmp/", []string{shared}},
		{"relative/tmp", []string{shared}},
		{own, []string{shared, filepath.Join(physical(own), name)}},
	} {
		got := claudeSharedTemps(func(v string) string {
			if v == deskTempEnvironment {
				return c.env
			}
			return ""
		})
		if !slices.Equal(got, c.want) {
			t.Errorf("CLAUDE_CODE_TMPDIR=%q: %q, want %q", c.env, got, c.want)
		}
	}
	if physical("/tmp") == "/tmp" && runtime.GOOS == "darwin" {
		t.Error("/tmp isn't resolved")
	}
}

// The start's link check passes over the shared folder, which every session grows (a scratchpad can hold whole
// trees): a desk starts beside one bigger than the check looks through. Without the pass-over, the same folder refuses
// every start on a Mac, as one wasn't, the first time this row ran a real start.
func TestTheLinkCheckPassesOverTheSharedTempFolder(t *testing.T) {
	tr := newLinkTree(t)
	pl := tr.places()
	shared := filepath.Join(tr.base, "ptmp", "claude-"+strconv.Itoa(os.Getuid()))
	for i := range 1200 {
		writeFile(t, filepath.Join(shared, "-p", "s", "scratchpad", "tree", strconv.Itoa(i)), "standin")
	}
	pl.ClaudeTemps = []string{shared}
	pol, err := sandbox.New(pl)
	if err != nil {
		t.Fatal(err)
	}
	was := linkCheckMost
	linkCheckMost = 1000
	t.Cleanup(func() { linkCheckMost = was })
	if _, err := checkLinks(pol, pl); err != nil {
		t.Fatalf("the shared folder refused the start: %v", err)
	}
	if runtime.GOOS != "darwin" {
		return // the row is a Mac's: nothing to pass over elsewhere
	}
	const row = "Claude Code's shared temp folder, whole"
	why, ok := linkCheckSkipped[row]
	if !ok {
		t.Fatalf("no pass-over for %q", row)
	}
	delete(linkCheckSkipped, row)
	defer func() { linkCheckSkipped[row] = why }()
	if _, err := checkLinks(pol, pl); err == nil || !strings.Contains(err.Error(), "more than 1000") {
		t.Errorf("without the pass-over: %v", err)
	}
}
