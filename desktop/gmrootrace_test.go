//go:build !windows

package desktop

import (
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

// The GM's root on a Mac, raced (RT1266COMB O1-O4): a remembered grant fits only the run of the process that becomes
// the root; the token's change, or "by hand" switched off, between the login's token and its root roots nothing, and
// the login is told which (RT1266R1 O-A); and a remembered login that couldn't become the root says nothing came back
// in, and keeps its place under the run's cap (RT1266R1 O-B).

// claimedLogin is a GM login (as *login, the process asking) shown in d's window and claimed there, as an Allow claims
// it: the ask, and its ticket.
func claimedLogin(t *testing.T, d *Deck) (*terminalAsk, string) {
	t.Helper()
	code, asked := askFromTerminal(t, d, askGM, "/work/gm")
	shown := shownAsks(t, d)
	if code != http.StatusOK || len(shown) != 1 {
		t.Fatalf("the GM's ask: %d, shown %v", code, shown)
	}
	ask := d.asks.claim(shown[0]["id"].(string), asked["code"].(string))
	if ask == nil {
		t.Fatal("the ask couldn't be claimed")
	}
	return ask, asked["ticket"].(string)
}

// byHandOffWords are the words a Mac's login is told when "Allow a General Manager started by hand" is off: where to
// turn it on again (gmLoginOff).
const byHandOffWords = "Turn on Allow a General Manager started by hand in Smolcorp's Settings, Hires and roles, then run smolcorp gm login again."

// replacedWords are the words a Mac's login is told when the GM's token changed before it became the root
// (gmLoginReplaced): true for a login the owner clicked and for one let in through the grant, which nobody answered.
const replacedWords = "The General Manager's token changed meanwhile (another hire or login, or a new one made in Setup), so this General Manager gets no token. Run smolcorp gm login again."

// notRooted fails the row unless settleAllowed said want, the login was told it gets no token, why (want), and nothing
// else, and no descendant of it (300 in gmTree) is handed the token now.
func notRooted(t *testing.T, d *Deck, why, ticket, what, want string) {
	t.Helper()
	if why != want {
		t.Errorf("%s: settleAllowed said %q, want %q", what, why, want)
	}
	toldOnly(t, d, ticket, what, want)
}

// toldOnly fails the row unless the login whose ticket this is was told it gets no token, why (want), and nothing
// else, it isn't the GM's root, and no descendant of it (300 in gmTree) is handed the token now.
func toldOnly(t *testing.T, d *Deck, ticket, what, want string) {
	t.Helper()
	_, got := waitFromTerminal(t, d, ticket)
	if _, has := got["key"]; has || got["state"] != "allowed" || got["startID"] != nil || got["handover"] != "no" || got["why"] != want {
		t.Errorf("%s: the login was told %v, want why %q", what, got, want)
	}
	d.mu.Lock()
	root := d.gmRoot
	d.mu.Unlock()
	if root.pid == 100 {
		t.Errorf("%s: the login became the GM's root: %+v", what, root)
	}
	// With "by hand" switched off, the login's token ended (switching off ends a login's token): there is none to hand.
	if token := tokenNow(t, d); token == "" {
		if got, _ := d.handOverGM(asker(300, true, gmTree), ""); got != "" {
			t.Errorf("%s: a descendant of the login is handed a token", what)
		}
	} else if got := handedOver(t, d, asker(300, true, gmTree), "", token); got == "the token" {
		t.Errorf("%s: a descendant of the login is handed the token", what)
	}
}

// RT1266COMB O2: "Allow a General Manager started by hand" switched off after the login's token is made, before its
// process becomes the root, roots nothing: the switch makes no new token, so the root's own check reads it. The login
// is told it's off, and where to turn it on again, not that the GM changed (RT1266R1 O-A). And a remembered GM's token
// isn't made with it off (gmKeyHeld's own check, behind letInRemembered's).
func TestOnAMacByHandSwitchedOffBeforeTheRootRootsNothing(t *testing.T) {
	macHandOverOnly(t)
	d := newMacTestDeck(t)
	shortAskWait(t)
	login := gmRoot{pid: 100, started: 1_000}
	loginOnAMac(t, &login)
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	ask, ticket := claimedLogin(t, d)
	key, why := d.keyForAsk(askGM)
	if key == "" {
		t.Fatalf("the login's token: %s", why)
	}
	if refused := d.setGMByHand(false); refused != "" {
		t.Fatalf("by hand off: %s", refused)
	}
	notRooted(t, d, d.settleAllowed(ask, key), ticket, "by hand switched off between the token and the root", byHandOffWords)

	// A remembered login reaching its token just after the switch went off: none is made, the one from before stays.
	before := tokenNow(t, d)
	d.gmHiring.Lock()
	key, why = d.gmKeyHeld(func() bool { return true }, true)
	d.gmHiring.Unlock()
	if key != "" || why == "" || tokenNow(t, d) != before {
		t.Errorf("a remembered GM's token with by hand off: given %v, why %q, a new token %v", key != "", why, tokenNow(t, d) != before)
	}
}

// RT1266COMB O3: the GM's token changed (a rotate in Setup, another login) after the login's token is made, before
// its process becomes the root: it roots nothing, so the new token isn't handed to the login's GM.
func TestOnAMacARotateBeforeTheRootRootsNothing(t *testing.T) {
	macHandOverOnly(t)
	d := newMacTestDeck(t)
	shortAskWait(t)
	login := gmRoot{pid: 100, started: 1_000}
	loginOnAMac(t, &login)
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	ask, ticket := claimedLogin(t, d)
	key, why := d.keyForAsk(askGM)
	if key == "" {
		t.Fatalf("the login's token: %s", why)
	}
	if !d.rotateGMToken() {
		t.Fatal("the rotate failed")
	}
	notRooted(t, d, d.settleAllowed(ask, key), ticket, "a rotate between the token and the root", replacedWords)
}

// RT1266COMB O1: a grant fits what was read of one holder, and the login's process, read apart, becomes the root.
// Unless both are the same run of the same process, it's a click: a facts holder 150 with the login at 100, or the
// login's pid in another run (an exec between the reads), isn't let in, and no token is made.
func TestOnAMacARememberedGrantFitsOnlyTheRunThatBecomesTheRoot(t *testing.T) {
	macHandOverOnly(t)
	r := newRememberRig(t)
	r.login = gmRoot{pid: 100, started: 1_000, run: 7}
	r.remember("30")
	for _, c := range []struct {
		row string
		pid int
		run uint32
	}{
		{"a facts holder 150, the login at 100", 150, 7},
		{"the login's pid in another run", 100, 8},
	} {
		r.fresh()
		r.facts.pid, r.facts.run = c.pid, c.run
		before := tokenNow(t, r.d)
		if in, _, _ := r.letIn(nil); in {
			t.Errorf("%s: let in without a click", c.row)
		}
		if tokenNow(t, r.d) != before {
			t.Errorf("%s: a new token was made", c.row)
		}
	}
	r.fresh()
	r.facts.pid, r.facts.run = 100, 7
	if in, _, said := r.letIn(nil); !in {
		t.Errorf("the login's own run: a click %v", said)
	}
}

// RT1266COMB O4: a remembered login let in through the grant whose process couldn't become the root (no start time
// read of it, as with the races above) is told why, and nothing says it came back in: no office line, inbox event
// or tray notice, and the grant's last use stays.
func TestOnAMacARememberedLoginThatIsntRootedSaysNothingCameBack(t *testing.T) {
	macHandOverOnly(t)
	r := newRememberRig(t)
	r.remember("30")
	shown := balloonsShown(t, nil)
	kept := r.store.grant()
	r.fresh()
	r.login = gmRoot{pid: 150}
	code, said := r.ask(nil)
	if code != http.StatusOK || said["remembered"] != true {
		t.Fatalf("the remembered login: %d %v", code, said)
	}
	_, got := waitFromTerminal(t, r.d, said["ticket"].(string))
	if _, has := got["key"]; has || got["startID"] != nil || got["handover"] != "no" || got["why"] != replacedWords {
		t.Errorf("the login was told %v", got)
	}
	for _, e := range r.d.events.snapshot() {
		if e.Kind == eventKindGMRemembered {
			t.Errorf("the office's line: %+v", e)
		}
	}
	if balloons := shown(); len(balloons) != 0 {
		t.Errorf("tray notices: %q", balloons)
	}
	if g := r.store.grant(); g == nil || kept == nil || g.LastUsed != kept.LastUsed {
		t.Errorf("the grant's last use: %+v, was %+v", g, kept)
	}
	if row := r.remembered(); row == nil || row["lastLetIn"] != float64(0) {
		t.Errorf("Setup's row: %v", row)
	}

	// RT1266R1 O-B: that let-in rotated the token, revoking the GM working then, so it keeps its place under the run's
	// cap: the next rememberAutosMost-1 logins are let in, and the one after is a click that changes no token.
	r.login = gmRoot{pid: 100, started: 1_000}
	for i := 2; i <= rememberAutosMost+1; i++ {
		r.d.mu.Lock()
		r.d.gmHand = gmByHandState{} // the GM let in before is idle, long since given its token: it doesn't run
		r.d.mu.Unlock()
		before := tokenNow(t, r.d)
		in, _, _ := r.letIn(nil)
		if in != (i <= rememberAutosMost) {
			t.Errorf("let-in %d of the run, after the one that wasn't rooted: let in %v", i, in)
		}
		if !in && tokenNow(t, r.d) != before {
			t.Errorf("let-in %d of the run: a click changed the token", i)
		}
	}
}

// RT1266R1 O-A: "Allow a General Manager started by hand" switched off once a remembered login's token is made, before
// its process becomes the root: the login, let in through the grant, is told the by-hand-off words, with where to turn
// it on again, and nothing else: no token or start id, not the root, and nothing says it came back in. The switch is
// the owner's own (setGMByHandHeld), made at the rig clock's second read: letInRemembered's is the first, and
// gmKeyHeld's, under d.mu once the token is made and the grant checked, before rootByHand, the second.
func TestOnAMacARememberedLoginWithByHandSwitchedOffBeforeTheRootIsToldItsOff(t *testing.T) {
	macHandOverOnly(t)
	r := newRememberRig(t)
	r.remember("30")
	shown := balloonsShown(t, nil)
	r.fresh()
	clock := rememberClock
	var reads atomic.Int32
	refused := "not switched"
	rememberClock = func() time.Time {
		if reads.Add(1) == 2 {
			refused = r.d.setGMByHandHeld(false)
		}
		return clock()
	}
	code, said := r.ask(nil) // the rig puts the clock back at the row's end, once nothing reads it
	if code != http.StatusOK || said["remembered"] != true {
		t.Fatalf("the remembered login: %d %v", code, said)
	}
	if refused != "" {
		t.Fatalf("by hand off between the token and the root: %s", refused)
	}
	// The switch ran inside gmKeyHeld, whose grant use (gmHand's viaGrant and given) lands after the off's
	// forgetByHand: a state no real switch leaves, as one made after gmKeyHeld forgets that too. So it's put as a real
	// switch leaves it, for anything this row checks after it (RT1266R2 O-R1).
	r.d.mu.Lock()
	r.d.gmHand = gmByHandState{}
	r.d.mu.Unlock()
	toldOnly(t, r.d, said["ticket"].(string), "a remembered login with by hand switched off before the root", byHandOffWords)
	for _, e := range r.d.events.snapshot() {
		if e.Kind == eventKindGMRemembered {
			t.Errorf("the office's line: %+v", e)
		}
	}
	if balloons := shown(); len(balloons) != 0 {
		t.Errorf("tray notices: %q", balloons)
	}
}

// RT1266R1 O-D: "Allow a General Manager started by hand" switched off and on again once a remembered login's token is
// made, before its process becomes the root. The off ended that token (switching off ends a login's token) and the
// on made a new one, so the login roots nothing, and is told the GM's token changed. The switches are the owner's own,
// made at the rig clock's second read, as in the row above.
func TestOnAMacARememberedLoginWithByHandSwitchedOffAndOnBeforeTheRootIsToldItChanged(t *testing.T) {
	macHandOverOnly(t)
	r := newRememberRig(t)
	r.remember("30")
	r.fresh()
	clock := rememberClock
	var reads atomic.Int32
	refused := "not switched"
	rememberClock = func() time.Time {
		if reads.Add(1) == 2 {
			if refused = r.d.setGMByHandHeld(false); refused == "" {
				refused = r.d.setGMByHandHeld(true)
			}
		}
		return clock()
	}
	code, said := r.ask(nil) // the rig puts the clock back at the row's end, once nothing reads it
	if code != http.StatusOK || said["remembered"] != true {
		t.Fatalf("the remembered login: %d %v", code, said)
	}
	if refused != "" {
		t.Fatalf("by hand off and on between the token and the root: %s", refused)
	}
	// As in the row above: the grant use gmKeyHeld lands after the switches is put as a real switch leaves it.
	r.d.mu.Lock()
	r.d.gmHand = gmByHandState{}
	r.d.mu.Unlock()
	toldOnly(t, r.d, said["ticket"].(string), "a remembered login with by hand switched off and on before the root", replacedWords)
}
