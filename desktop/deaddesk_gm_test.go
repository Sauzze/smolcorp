//go:build !windows

package desktop

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// RT1266R5 B1: where Bring back is (bringBackHere), the start's dead-desk sweep leaves a hired GM's row open, so Start
// here still offers to bring it back after a Mac restart; elsewhere it marks it as any desk's, and a new GM's hire
// gets past it. The GM is bringBackRig's: sandboxed, its desk gone.

// freePids are n pids no process has now.
func freePids(t *testing.T, n int) []int {
	t.Helper()
	var pids []int
	for pid := 99000; pid > 90000 && len(pids) < n; pid-- {
		if processGone(pid) {
			pids = append(pids, pid)
		}
	}
	if len(pids) < n {
		t.Fatal("no free pid")
	}
	return pids
}

// asAfterARestart leaves desk id as a new core finds it after a Mac restart: no process its row records runs, and no
// start of this run is watched (hiresWatched is the core's memory alone).
func asAfterARestart(t *testing.T, id string) {
	t.Helper()
	pids := freePids(t, 2)
	must(t, updateRegistry(func(f *registryFile) {
		i := slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == id })
		f.hires[i].TmuxPane, f.hires[i].TmuxServer, f.hires[i].TmuxPaneStarted = pids[0], pids[1], 0
	}))
	hiresWatched.Lock()
	watched, was := hiresWatched.ids[id]
	delete(hiresWatched.ids, id)
	hiresWatched.Unlock()
	t.Cleanup(func() {
		hiresWatched.Lock()
		if was {
			hiresWatched.ids[id] = watched
		}
		hiresWatched.Unlock()
	})
}

// A hired GM whose desk ended while Smolcorp was stopped, its row open, is the one Setup offers to bring back: the
// start's sweep leaves it working and offered, says nothing of it, and still marks a dead desk beside it.
func TestRT5TheStartsSweepKeepsTheGMToBringBack(t *testing.T) {
	b := newBringBackRig(t)
	d := b.d
	asAfterARestart(t, b.gm.ID)
	other := deadDeskRow(t, "dd99", physical(t.TempDir()), physical(t.TempDir()), filepath.Join(deadSocketFolder(t), "dd99"))
	putRows(t, other)
	if o, _ := d.gmBringBackOffer()["offer"].(map[string]any); o == nil {
		t.Fatalf("no offer before the sweep: %v", d.gmBringBackOffer())
	}
	d.sweepDeadDesks()
	claudeWorkers.Wait()
	row := rowOf(t, b.gm.ID)
	after := d.gmBringBackOffer()
	_, status, why := d.bringBackOf("")
	if o, _ := after["offer"].(map[string]any); o == nil || row.State != "working" || row.Notes != b.gm.Notes {
		t.Errorf("the start's sweep marked the hired GM %s (%q) and took away its Bring back: %d %q", row.State, row.Notes, status, why)
	}
	if lines := deadDeskLines(d); !slices.Equal(lines, []string{deadDeskLine(other)}) {
		t.Errorf("the start's lines: %q, want the other desk's alone", lines)
	}
	if got := rowOf(t, other.ID); got.State != "failed" {
		t.Errorf("the dead desk beside it: %s, want failed (the sweep ran)", got.State)
	}
}

// The second way there: a bring back a crash left unchecked is taken back at the start (takeBackBringBacksLeft), its
// desk ended, and Setup says "press Bring back again". The sweep after it leaves the row open, so both stay true.
func TestTheStartsSweepKeepsAGMTakenBackAtTheStartForBringBack(t *testing.T) {
	b := newBringBackRig(t)
	d := b.d
	pid, end := deskAgent(t)
	b.paneRuns(pid)
	b.waits(8*time.Second, 30*time.Second, nil, nil)
	if status, answer := d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	left := rowOf(t, b.gm.ID)
	// As TestABringBackACrashLeftUncheckedIsTakenBackAtTheNextStart: the row as the crash left it, the token as the
	// next start restores it, and nothing in memory.
	b.hear(t, sessionID(8), b.folder)
	d.watching.Wait()
	must(t, updateRegistry(func(f *registryFile) {
		i := slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == b.gm.ID })
		f.hires[i] = left
	}))
	d.mu.Lock()
	d.gmVerifier, d.gmToken = d.gmCheck(), ""
	d.mu.Unlock()
	noteBringBack("", "", false)
	if !strings.HasPrefix(left.BringBack, bringBackUnchecked) {
		t.Fatalf("not left unchecked: %q", left.BringBack)
	}
	d.takeBackBringBacksLeft(d.engine)
	end()
	b.r.tmux.up = false
	asAfterARestart(t, b.gm.ID)
	said, _ := b.setupSaid()
	if !strings.Contains(said, "press Bring back again") {
		t.Fatalf("Setup's row before the sweep: %q", said)
	}
	d.sweepDeadDesks()
	claudeWorkers.Wait()
	row := rowOf(t, b.gm.ID)
	offer := d.gmBringBackOffer()
	if now, _ := offer["said"].(string); row.State != "working" || offer["offer"] == nil || now != said {
		t.Errorf("after the sweep: row %s (%q), offer %v, said %q, want it offered with %q", row.State, row.Notes, offer["offer"], now, said)
	}
}

// Off a Mac there's no Bring back: a dead GM's row is marked as any desk's, and a new GM's hire isn't refused for it.
func TestOffAMacTheStartsSweepMarksADeadGMAndANewGMGetsPastIt(t *testing.T) {
	b := newBringBackRig(t)
	d := b.d
	asAfterARestart(t, b.gm.ID)
	playSandboxedHere(t, false)
	saved := resumeOnThisSystem
	resumeOnThisSystem = false
	t.Cleanup(func() { resumeOnThisSystem = saved })
	d.sweepDeadDesks()
	claudeWorkers.Wait()
	if row := rowOf(t, b.gm.ID); row.State != "failed" || !strings.HasPrefix(row.Notes, deadDeskNote) {
		t.Errorf("off a Mac, the dead GM: %s %q, want failed", row.State, row.Notes)
	}
	d.mu.Lock()
	err := d.gmRefusal()
	d.mu.Unlock()
	if err != nil {
		t.Errorf("a new GM's hire is refused past the dead one: %v", err)
	}
}
