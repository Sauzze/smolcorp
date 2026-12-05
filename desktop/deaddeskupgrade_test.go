//go:build !windows

package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// FXDEADHIRESUPG: the start's dead-desk sweep (deaddesk.go) leaves the hires from before the update to 1.26 alone, as
// Setup names them to hire again (hireFromBefore, upgrade.go): 1.24's desks ran on tmux servers that ended with it, so
// their sockets are gone, and marked failed they'd drop out of Setup's "Re-hire your hires from 1.24" line. A 1.26 desk
// whose session ended is still marked. Off a Mac, as CI's upgrade job runs it on Linux (scripts/upgrade): no Bring
// back, so the GM's row is looked at as any desk's. No tmux runs.

// office124 is the office CI's upgrade job leaves 1.24 with before it installs 1.26 over it (scripts/upgrade's
// seedFiles, field for field): two hires and the General Manager, working, with no hook key of their own, started an
// hour ago, their tmux sockets in the home folder and not there; the guard and the settings; and the setup key and
// hook key 1.24 writes at every start.
func office124(t *testing.T) {
	t.Helper()
	project := filepath.Join(homeDir, "project")
	must(t, os.MkdirAll(project, 0o700))
	write := func(name string, value any) {
		data, ok := value.([]byte)
		if !ok {
			var err error
			if data, err = json.Marshal(value); err != nil {
				t.Fatal(err)
			}
		}
		must(t, os.WriteFile(filepath.Join(supportDir, name), data, 0o600))
	}
	hire := func(id, name, nickname, role string) map[string]any {
		return map[string]any{"id": id, "name": name, "nickname": nickname, "role": role, "folder": project,
			"branch": "hire/" + id, "worktree": filepath.Join(project, ".worktrees", id), "repo": project,
			"tmuxSocket": filepath.Join(homeDir, "tmux-"+id), "account": "work", "model": "", "ports": "", "brief": "",
			"started": float64(time.Now().Add(-time.Hour).UnixMilli()), "state": "working", "notes": ""}
	}
	write(registryName, map[string]any{"version": 1, "hires": []any{
		hire("h1", "Builder", "Ada", "builder"), hire("h2", "Reviewer", "Bo", "reviewer"), hire("gm1", "General Manager", "", gmRole),
	}, "contacts": []map[string]string{{"from": "h1", "to": "h2"}, {"from": "h2", "to": "h1"}}})
	write(hireGuardFile, map[string]any{"groups": []map[string]any{
		{"name": "deploy", "on": false, "commands": []string{}}, {"name": guardExtraGroup, "on": true, "commands": []string{"terraform apply"}},
	}})
	write("config.json", map[string]any{"listen": "all", "hiringEnabled": true, "managerEnabled": true, "hasCompletedSetup": true})
	write("setup-key", []byte("fake-124-setup-key\n"))
	write("hook-key", []byte("fake-124-hook-key\n"))
	for _, id := range []string{"h1", "h2", "gm1"} {
		if _, err := os.Lstat(filepath.Join(homeDir, "tmux-"+id)); err == nil {
			t.Fatalf("tmux-%s is there", id)
		}
	}
}

// offAMac has the core run as on Linux for t: no Bring back, so a hired GM's row is swept as any desk's.
func offAMac(t *testing.T) {
	t.Helper()
	saved := resumeOnThisSystem
	resumeOnThisSystem = false
	t.Cleanup(func() { resumeOnThisSystem = saved })
}

// startSwept is a deck started as the app starts it, its dead-desk sweep on (isolate turns it off), stopped once that
// sweep and its other rounds are over, so what the start marked is in the registry. The switch is read by the start's
// round, so it stays on until the deck has stopped.
func startSwept(t *testing.T) *Deck {
	t.Helper()
	forgetHeldRegistries()
	forgetHeldGuard(filepath.Join(supportDir, hireGuardFile))
	saved := deadDesksSwept
	deadDesksSwept = true
	d := recordsDeck(t)
	stopDeck(d)
	deadDesksSwept = saved
	return d
}

// stillAsFrom124 fails t for each of ids no longer working with its notes empty, as 1.24 left it.
func stillAsFrom124(t *testing.T, ids ...string) {
	t.Helper()
	rows := rowsByID(t)
	for _, id := range ids {
		if h := rows[id]; h.State != "working" || h.Notes != "" {
			t.Errorf("hire %s from 1.24: %q %q, want working as it was", id, h.State, h.Notes)
		}
	}
}

// markedDead fails t unless desk id is marked failed by the sweep, its notes the sweep's.
func markedDead(t *testing.T, id string) {
	t.Helper()
	if h := rowsByID(t)[id]; h.State != "failed" || h.Notes != deadDeskNote {
		t.Errorf("desk %s: %q %q, want failed with the sweep's note", id, h.State, h.Notes)
	}
}

// updateNoteAt is the update's note's At, failing t when there's none.
func updateNoteAt(t *testing.T) int64 {
	t.Helper()
	note := readUpdateNote()
	if note == nil {
		t.Fatal("no update note")
	}
	return note.At
}

// CI's upgrade job, in-process: 1.26's first start over 1.24's office keeps its hires and GM working, though their
// sockets are gone, and Setup names all three to hire again. At a later start, a 1.26 desk beside them whose session
// ended is marked failed as before, and the three are still kept and named.
func TestTheStartLeavesTheHiresFromBeforeTheUpdateToBeHiredAgain(t *testing.T) {
	isolate(t)
	offAMac(t)
	office124(t)
	d := startSwept(t)
	at := updateNoteAt(t)
	if started := rowsByID(t)["h1"].Started; int64(started) >= at {
		t.Fatalf("hire h1 started at %v, not before the update's %d", started, at)
	}
	stillAsFrom124(t, "h1", "h2", "gm1")
	if lines := deadDeskLines(d); len(lines) != 0 {
		t.Errorf("the start's lines: %q", lines)
	}
	rehire := "Re-hire your hires from 1.24 (Ada, Bo and the General Manager): they still run as they started"
	updateLineSays(t, d, time.Now(), checkTodo, []string{updateKept, rehire})

	// A 1.26 desk, with its hook key, started after the update; its server ended, its socket file left.
	socket := filepath.Join(deadSocketFolder(t), "dd26")
	deadSocket(t, socket)
	desk := deadDeskRow(t, "dd26", physical(t.TempDir()), physical(t.TempDir()), socket)
	desk.Started = float64(time.Now().UnixMilli())
	putRows(t, desk)
	again := startSwept(t)
	markedDead(t, "dd26")
	stillAsFrom124(t, "h1", "h2", "gm1")
	if lines := deadDeskLines(again); len(lines) != 1 || lines[0] != deadDeskLine(desk) {
		t.Errorf("the second start's lines: %q", lines)
	}
	updateLineSays(t, again, time.Now(), checkTodo, []string{rehire})
}

// A hire from before the update that has a hook key of its own (T3 Code's hand-back gives one, keeping when it
// started) isn't named by Setup, so the sweep treats it as a 1.26 desk: marked when its session ended.
func TestTheStartMarksAHireFromBeforeTheUpdateWithAHookKey(t *testing.T) {
	isolate(t)
	offAMac(t)
	office124(t)
	startSwept(t)
	if _, err := newHookKey(registryPath(), "h2"); err != nil {
		t.Fatal(err)
	}
	d := startSwept(t)
	markedDead(t, "h2")
	stillAsFrom124(t, "h1", "gm1")
	updateLineSays(t, d, time.Now(), checkTodo, []string{"Re-hire your hires from 1.24 (Ada and the General Manager)"}, "Bo")
}

// An open desk with no hook key that started when the update ran, or after it, isn't from before it: Setup doesn't
// name it, and the sweep marks it when its session ended.
func TestTheStartMarksADeskWithNoHookKeyStartedAtOrAfterTheUpdate(t *testing.T) {
	isolate(t)
	offAMac(t)
	office124(t)
	startSwept(t)
	at := updateNoteAt(t)
	sockets := deadSocketFolder(t)
	repo, trees := physical(t.TempDir()), physical(t.TempDir())
	same := deadDeskRow(t, "dsame", repo, trees, filepath.Join(sockets, "dsame"))
	same.Started = float64(at)
	later := deadDeskRow(t, "dlate", repo, trees, filepath.Join(sockets, "dlate"))
	later.Started = float64(at + 1)
	must(t, updateRegistry(func(f *registryFile) { f.hires = append(f.hires, same, later) }))
	d := startSwept(t)
	if h := rowsByID(t)["dlate"]; h.State != "failed" {
		t.Errorf("a desk with no hook key started after the update: %q, want failed", h.State)
	}
	if h := rowsByID(t)["dsame"]; h.State != "failed" {
		t.Errorf("a desk with no hook key started as the update ran: %q, want failed", h.State)
	}
	stillAsFrom124(t, "h1", "h2", "gm1")
	updateLineSays(t, d, time.Now(), checkTodo, []string{"Re-hire your hires from 1.24 (Ada, Bo and the General Manager)"}, "dsame", "dlate")
}

// With no update note, an open desk with no hook key of its own may still be a 1.24 hire: it's kept as it was. A desk
// with one is marked. The marker is as 1.26 writes it again once deleted over a config.json of its own (noteUpdate):
// its text, no note.
func TestWithNoUpdateNoteTheStartKeepsADeskWithNoHookKey(t *testing.T) {
	isolate(t)
	offAMac(t)
	office124(t)
	startSwept(t)
	marker := filepath.Join(supportDir, recordsRotatedFile)
	must(t, writeKeysChanged(marker, nil))
	if readUpdateNote() != nil {
		t.Fatal("the marker holds a note")
	}
	if data, err := os.ReadFile(marker); err != nil || strings.Contains(string(data), "{") {
		t.Fatalf("the marker: %q %v", data, err)
	}
	socket := filepath.Join(deadSocketFolder(t), "dd26")
	deadSocket(t, socket)
	desk := deadDeskRow(t, "dd26", physical(t.TempDir()), physical(t.TempDir()), socket)
	desk.Started = float64(time.Now().UnixMilli())
	putRows(t, desk)
	startSwept(t)
	stillAsFrom124(t, "h1", "h2", "gm1")
	markedDead(t, "dd26")
}
