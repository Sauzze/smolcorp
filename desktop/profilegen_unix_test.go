//go:build !windows

package desktop

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// IMG1: a desk's profile generation is read from its own sandbox.sb alone, as the core writes it, never through a link;
// and Setup's "Restart to apply" for a desk whose profile is from before the images comes from the hires' records and
// their own profiles, so a desk started before the core's own start (the update's) is tagged and can be restarted
// (RT126IMGDR4's N1).

// oldProfile is a profile's first lines as a version before IMG1 wrote it: no generation line.
const oldProfile = ";; A desk's sandbox (Smolcorp, SANDBOX-PLAN Appendix A), made from its Policy at its start.\n(version 1)\n"

// writeProfile writes text as desk id's own profile, where its start writes it.
func writeProfile(t *testing.T, id, text string) string {
	t.Helper()
	profile := filepath.Join(hireFolder(supportDir, id), "sandbox.sb")
	if err := os.MkdirAll(filepath.Dir(profile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(profile, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return profile
}

func TestADesksProfileGenerationIsReadFromItsOwnProfileAlone(t *testing.T) {
	isolate(t)
	elsewhere := filepath.Join(t.TempDir(), "sandbox.sb")
	if err := os.WriteFile(elsewhere, []byte("; smolcorp-profile 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name    string
		make    func(id string)
		gen     int
		ok      bool
		refused bool // not even read
	}{
		{"no profile at all", func(string) {}, 0, true, false},
		{"generation 1", func(id string) { writeProfile(t, id, "; smolcorp-profile 1\n"+oldProfile) }, 1, true, false},
		{"from before the line", func(id string) { writeProfile(t, id, oldProfile) }, 0, true, false},
		{"a line the core didn't write", func(id string) { writeProfile(t, id, "; smolcorp-profile 1x\n") }, 0, false, false},
		{"empty", func(id string) { writeProfile(t, id, "") }, 0, false, false},
		{"a first line past what's read", func(id string) { writeProfile(t, id, string(make([]byte, profileHeadMost+1))) }, 0, false, false},
		{"a link to a generation-1 profile", func(id string) {
			if err := os.MkdirAll(hireFolder(supportDir, id), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, filepath.Join(hireFolder(supportDir, id), "sandbox.sb")); err != nil {
				t.Fatal(err)
			}
		}, 0, false, true},
		{"a hard link to it", func(id string) {
			if err := os.MkdirAll(hireFolder(supportDir, id), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Link(elsewhere, filepath.Join(hireFolder(supportDir, id), "sandbox.sb")); err != nil {
				t.Fatal(err)
			}
		}, 0, false, true},
		{"its own folder a link to another desk's", func(id string) {
			writeProfile(t, "other-"+id, "; smolcorp-profile 1\n")
			if err := os.MkdirAll(filepath.Join(supportDir, "hires"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(hireFolder(supportDir, "other-"+id), hireFolder(supportDir, id)); err != nil {
				t.Fatal(err)
			}
		}, 0, false, true},
		{"a fifo, which is never waited on", func(id string) {
			if err := os.MkdirAll(hireFolder(supportDir, id), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := syscall.Mkfifo(filepath.Join(hireFolder(supportDir, id), "sandbox.sb"), 0o600); err != nil {
				t.Fatal(err)
			}
		}, 0, false, true},
	} {
		id := "d" + time.Now().Format("150405.000000000")
		c.make(id)
		done := make(chan [2]any, 1)
		go func() { gen, ok := deskProfileGeneration(supportDir, id); done <- [2]any{gen, ok} }()
		select {
		case got := <-done:
			if got[0] != c.gen || got[1] != c.ok {
				t.Errorf("%s: %v %v, want %d %v", c.name, got[0], got[1], c.gen, c.ok)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: the read waited", c.name)
		}
	}
	for _, id := range []string{"", ".", "..", "../x", "a/b"} {
		if _, ok := deskProfileGeneration(supportDir, id); ok {
			t.Errorf("an id %q that isn't one name gave a generation", id)
		}
	}
}

// The tag comes from the records alone: a running Claude Code desk in its sandbox whose own profile is below
// generation 1, or says none, is tagged; one at generation 1, one not in its sandbox, a fired one, a Codex desk (a
// restart wouldn't let it take images) and a T3 desk aren't. Ten fired desks' old profiles change nothing. The hired
// GM is tagged, but Setup's restart refuses it with its own words (fire it and hire it again), never a restart. It
// joins another tag rather than hiding it, or being hidden. While images are off (turned off here: on since 1.26.2),
// nothing is tagged.
func TestTheImagesTagComesFromEachDesksOwnRecordAndProfile(t *testing.T) {
	isolate(t)
	turnOff(t, &photoOn)
	playSandboxedHere(t, true)
	freshChecks(t)
	roles := []Role{{ID: "janitor", Name: "Janitor"}, {ID: "coder", Name: "Coder", Agent: string(Codex)}, {ID: gmRole, Name: "General Manager"}}
	hire := func(id, role string, sandboxed bool) Hire {
		return Hire{ID: id, Name: id, Role: role, Sandboxed: sandboxed, State: "running"}
	}
	old, fresh, malformed, unsandboxed, codex, gm := hire("old", "janitor", true), hire("fresh", "janitor", true),
		hire("bad", "janitor", true), hire("plain", "janitor", false), hire("codex", "coder", true), hire("gm1", gmRole, true)
	t3 := hire("t3", "janitor", true)
	t3.Engine = t3Engine
	// A desk on IMG1's generation 1, started before its start folder was held (FXSTARTBELOW): tagged as one from before.
	inbox1 := hire("inbox1", "janitor", true)
	hires := []Hire{old, fresh, malformed, unsandboxed, codex, gm, t3, inbox1}
	for _, h := range []Hire{old, unsandboxed, codex, gm, t3} {
		writeProfile(t, h.ID, oldProfile)
	}
	writeProfile(t, fresh.ID, "; smolcorp-profile 2\n"+oldProfile)
	writeProfile(t, inbox1.ID, "; smolcorp-profile 1\n"+oldProfile)
	writeProfile(t, malformed.ID, "; smolcorp-profile one\n")
	for i := range 10 {
		fired := hire("fired"+string(rune('a'+i)), "janitor", true)
		fired.State = "fired"
		writeProfile(t, fired.ID, oldProfile)
		hires = append(hires, fired)
	}
	if tags := toApply(false, false, hires, roles, 0); len(tags) != 0 {
		t.Errorf("with images off: %v", tags)
	}
	turnOn(t, &photoOn)
	tags := toApply(false, false, hires, roles, 0)
	// The hired GM's row names no "Restart": it isn't restarted there (RT126IMG1 O1).
	want := map[string]string{old.ID: imageRestartWords, malformed.ID: imageRestartWords, gm.ID: imageRestartGM, inbox1.ID: imageRestartWords}
	if len(tags) != len(want) {
		t.Errorf("tagged %v, want %v", tags, want)
	}
	for id, words := range want {
		if tags[id] != words {
			t.Errorf("%s: %q, want %q", id, tags[id], words)
		}
	}
	// The tagged desk is offered its restart on Setup's row (TestADeskStartedBeforeTheUpdateIsOfferedARestartForImages);
	// the hired GM gets its own words instead; a desk at generation 2 runs in its sandbox already.
	if _, _, why := restartRefusal(gm, roles, nil, false, tags[gm.ID]); !strings.HasPrefix(why, "Your General Manager isn't restarted here") {
		t.Errorf("the hired GM: %q", why)
	}
	if _, _, why := restartRefusal(fresh, roles, nil, false, tags[fresh.ID]); why != "fresh runs in its sandbox already." {
		t.Errorf("the desk at generation 2: %q", why)
	}

	// Beside another tag: both said, in one.
	checked.Lock()
	checked.desks[old.ID], checked.desks[fresh.ID] = sandboxChecked{}, sandboxChecked{}
	checked.remoteLogin, checked.remoteLoginAt = true, time.Now()
	checked.Unlock()
	ssh := restartToApplyKnown(false, nil, 0)[fresh.ID]
	tags = toApply(false, false, hires, roles, 0)
	if ssh == "" || tags[fresh.ID] != ssh || tags[old.ID] != ssh+" "+imageRestartAlso || tags[gm.ID] != imageRestartGM || strings.Contains(tags[gm.ID], "Restart") {
		t.Errorf("with Remote Login on since: %v", tags)
	}
	// Start here counts only a change on this Mac.
	if n := len(toApply(false, false, nil, nil, 0)); n != 2 {
		t.Errorf("Start here's count: %d", n)
	}
	// No sandbox on this computer: no tag at all.
	playSandboxedHere(t, false)
	if tags := toApply(false, false, hires, roles, 0); len(tags) != 0 {
		t.Errorf("with no sandbox here: %v", tags)
	}
}

// RT126IMGDR4's N1, end to end on Setup's row: a desk running in its sandbox on a profile from before the images, with
// a core that has checked no start since its own (checked.desks empty, as after the update), is tagged and offered
// Restart, and POST /setup/sandbox/restart takes it. Its restart writes its profile again (the stand-in start writes
// the line a generation-1 profile starts with, as prepareProfile does), and the tag and the offer go. With images off
// (turned off here first: on since 1.26.2), no tag and no offer.
func TestADeskStartedBeforeTheUpdateIsOfferedARestartForImages(t *testing.T) {
	d, r, old, _ := oldDeskRig(t)
	turnOff(t, &photoOn)
	// It runs in its sandbox, started by a build before the line.
	if status, answer := d.restartInSandbox(old.ID); status != http.StatusOK {
		t.Fatalf("its first start in its sandbox: %d %v", status, answer)
	}
	writeProfile(t, old.ID, oldProfile)
	// A real start's pane runs the process its row names, which the stand-in's 4242 isn't: only then is a row saying
	// its start kept the databases shut trusted by a core that didn't check that start (RTRMBFINALR2 O2).
	pid, _ := deskAgent(t)
	if err := updateRegistry(func(f *registryFile) {
		for i := range f.hires {
			if f.hires[i].ID == old.ID {
				f.hires[i].TmuxPane, f.hires[i].TmuxPaneStarted = pid, paneStartedAt(pid)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	// The update: a new core, which checked no start.
	freshChecks(t)
	if row := deskRow(sandboxAnswer(t, d), old.ID); row == nil || row["apply"] != nil || row["restart"] == true {
		t.Errorf("with images off: %v", row)
	}
	imagesOn(t)
	if row := deskRow(sandboxAnswer(t, d), old.ID); row == nil || row["apply"] != imageRestartWords || row["restart"] != true {
		t.Fatalf("an old desk isn't tagged and offered a restart: %v", row)
	}
	// Its card says the same (IMG2c): restart it in Setup, which offers it.
	card := func() deskPhoto {
		t.Helper()
		for _, h := range readRegistry(registryPath(), false).hires {
			if h.ID == old.ID {
				// As its hooks send it, with its own hook key.
				d.ingestAs(currentHookDesks(), old.ID, map[string]any{"hook_event_name": "Stop", "session_id": "s7", "cwd": h.Worktree.storedOnly()},
					"claude", "tmux:%1@"+h.TmuxSocket, h.Worktree.storedOnly(), 0, "", nowMillis())
			}
		}
		return d.photoTaking("s7", deskTyping{OK: true}, Claude)
	}
	if photo := card(); photo != (deskPhoto{Why: photoRestartInSetup}) {
		t.Errorf("its card: %+v", photo)
	}
	// What it left in its inbox while outside its sandbox (RT126IMG2A O4) goes at its restart.
	inbox := filepath.Join(hireFolder(supportDir, old.ID), sandbox.InboxName)
	if err := os.MkdirAll(filepath.Join(inbox, "left"), 0o755); err != nil || os.Chmod(inbox, 0o755) != nil {
		t.Fatal(err)
	}
	// The stand-in profile goes before the restart: on a Mac a desk with a profile runs its git in its sandbox
	// (deskRunsSandboxed), which a stand-in's text can't be. With none, the desk is still tagged (no profile is
	// generation 0), and its restart writes its profile again.
	if err := os.Remove(filepath.Join(hireFolder(supportDir, old.ID), "sandbox.sb")); err != nil {
		t.Fatal(err)
	}
	if row := deskRow(sandboxAnswer(t, d), old.ID); row == nil || row["apply"] != imageRestartWords || row["restart"] != true {
		t.Fatalf("with no profile: %v", row)
	}
	starter := d.engine.Sandbox
	d.engine.Sandbox = func(s *deskSandbox) tmuxStarter {
		start := starter(s)
		return func(args []string) (string, int, error) {
			writeProfile(t, s.at.ID, "; smolcorp-profile 2\n"+oldProfile)
			return start(args)
		}
	}
	windowShows(r, pane(t, "idle-empty"), true)
	d.engine.Tmux = r.o.Tmux
	if status, body := pagePOST(t, d, "/setup/sandbox/restart?id="+old.ID); status != http.StatusOK {
		t.Fatalf("POST /setup/sandbox/restart: %d %s", status, body)
	}
	if gen, ok := deskProfileGeneration(supportDir, old.ID); !ok || gen != sandbox.ProfileGenStartBelow {
		t.Fatalf("after its restart: generation %d %v", gen, ok)
	}
	if row := deskRow(sandboxAnswer(t, d), old.ID); row != nil && (row["apply"] != nil || row["restart"] == true) {
		t.Errorf("after its restart: %v", row)
	}
	if _, err := os.Lstat(inbox); err == nil {
		t.Error("after its restart, its old inbox is still there")
	}
	if photo := card(); photo != (deskPhoto{OK: true, Note: photoNoteOwn}) {
		t.Errorf("its card after its restart: %+v", photo)
	}
	if status, why := d.restartInSandbox(old.ID); status != http.StatusConflict || why != "Janitor runs in its sandbox already." {
		t.Errorf("again: %d %v", status, why)
	}
}

// deskRow is desk id's row in GET /setup/sandbox's answer, or nil.
func deskRow(answer map[string]any, id string) map[string]any {
	desks, _ := answer["desks"].([]any)
	for _, desk := range desks {
		if row, _ := desk.(map[string]any); row["id"] == id {
			return row
		}
	}
	return nil
}
