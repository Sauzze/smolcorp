//go:build darwin && cgo

package desktop

import (
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"testing"
)

// The bring back's reap (DSGMRESUME §3.2 step 3, RT126GMRES-R3B O4), on the bring back's rig with the reap's stand-ins
// (deskreap_darwin_test.go's): what the GM's last run left running in its sandbox, which may hold its old token, is
// ended before its desk starts again, and another desk's and a bystander are left; what can't be ended refuses the
// bring back in words that say what ends it, with nothing started and the token as it was.

// gmLeftovers is the bring back rig's GM with its last run's stand-in processes still running in its sandbox.
func gmLeftovers(t *testing.T) (*bringBackRig, standInProcs) {
	t.Helper()
	needSandboxExec(t)
	shortReap(t)
	b := newBringBackRig(t)
	s, ok := deskSandboxOf(b.gm.ID)
	if !ok {
		t.Fatal("no sandbox kept for the GM")
	}
	desk := startStandInDesk(t, s, deskProfileFor(t, s, b.gm.TmuxSocket))
	for _, pid := range desk.all() {
		if !inDesk(t, pid, desk.profile) {
			t.Fatalf("process %d isn't taken for the GM's desk", pid)
		}
	}
	return b, desk
}

// Ended before its desk starts again: none of it is in its sandbox as its tmux starts; the others are left.
func TestABringBackEndsWhatTheGMsLastRunLeftInItsSandboxFirst(t *testing.T) {
	b, desk := gmLeftovers(t)
	other, bystander := otherDeskAndBystander(t)
	var left []int
	looked := false
	b.during = func() {
		looked = true
		for _, pid := range desk.all() {
			if inDesk(t, pid, desk.profile) {
				left = append(left, pid)
			}
		}
	}
	if status, answer := b.d.bringBackGM(b.gm.ID); status != http.StatusOK {
		t.Fatalf("%d %v", status, answer)
	}
	if !looked || len(left) != 0 {
		t.Errorf("as its desk started again (looked %v), its last run's processes %v still ran in its sandbox", looked, left)
	}
	untouched(t, other, bystander)
	b.hear(t, sessionID(8), b.folder)
	b.d.watching.Wait()
}

// One it can't end refuses it, naming the program, with nothing started, its token and its row as they were.
func TestABringBackThatCantEndWhatTheGMsLastRunLeftIsRefused(t *testing.T) {
	b, desk := gmLeftovers(t)
	signal := deskReapSystem.signal
	t.Cleanup(func() { deskReapSystem.signal = signal })
	deskReapSystem.signal = func(run reapRun, sig syscall.Signal) error {
		if run.pid == desk.setsid {
			return nil // stood in as sent, and not: it can't be ended
		}
		return signal(run, sig)
	}
	program := reapName(desk.setsid)
	if program == "" {
		t.Fatalf("macOS didn't name the desk's process %d", desk.setsid)
	}
	status, answer := b.d.bringBackGM(b.gm.ID)
	why, _ := answer.(string)
	for _, want := range []string{"(" + program + ", process " + strconv.Itoa(desk.setsid) + ")",
		". Fire General Manager to end it, then hire your General Manager again."} {
		if status != http.StatusConflict || !strings.Contains(why, want) {
			t.Errorf("%d %q, want 409 with %q", status, why, want)
		}
	}
	b.d.mu.Lock()
	works := b.d.isGMToken(b.token)
	b.d.mu.Unlock()
	if b.started() || !works || b.held() {
		t.Errorf("after the refusal: started %v, the token works %v, held %v", b.started(), works, b.held())
	}
	if row := rowOf(t, b.gm.ID); !isOpen(row) || row.Session != b.session {
		t.Errorf("its row changed: %+v", row)
	}
}
