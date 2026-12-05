//go:build !windows

package desktop

import (
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// The GM's token by handover on a Mac (gmhandover.go): the rows read the process table and the signatures through
// stand-ins (gmhandover_real_darwin_test.go reads its own process through the real calls).

// gmStartExport is where a GM's start script sets what it holds in place of its token, -1 if it doesn't: the token
// off a Mac, its marker alone on one (with no token anywhere in it).
func gmStartExport(script, token string) int {
	if !gmHandOverHere {
		return strings.Index(script, "export SMOLCORP_GM_TOKEN='"+token+"'\n")
	}
	if strings.Contains(script, token) || strings.Contains(script, "SMOLCORP_GM_TOKEN=") {
		return -1
	}
	return strings.Index(script, "export "+gmStartEnvironment+"='")
}

// gmStartHolds is whether env holds what a start should, for the GM (isGM) or another desk: off a Mac the GM's token
// alone; on a Mac never the token, and the GM's marker for the GM alone.
func gmStartHolds(env []string, token string, isGM bool) bool {
	value, has := environ(env, "SMOLCORP_GM_TOKEN", false)
	marker, marked := environ(env, gmStartEnvironment, false)
	if !gmHandOverHere {
		return !marked && isGM == (has && value == token && token != "")
	}
	return !has && isGM == (marked && gmStartIDShaped(marker))
}

func macHandOverOnly(t *testing.T) {
	t.Helper()
	if !gmHandOverHere {
		t.Skip("the GM's token is handed over on a Mac alone (Linux keeps it in its environment)")
	}
}

// gmProcs is a stand-in process table: each pid's parent and start time.
type gmProcs map[int]gmProc

func (p gmProcs) proc(pid int) (gmProc, bool) {
	found, ok := p[pid]
	return found, ok
}

// A GM's process tree: its root, 100 (the pane's helper, then claude in place), a shell it started, and the
// `smolcorp gm` that shell runs; and beside it a tree of the owner's that isn't the GM's.
var gmTree = gmProcs{
	100: {parent: 1, started: 1_000},
	200: {parent: 100, started: 1_100},
	300: {parent: 200, started: 1_200},
	150: {parent: 1, started: 900},
	400: {parent: 150, started: 1_300},
}

// asker is a run of pid (pidversion 7) the stand-ins read, Smolcorp's own when ours.
func asker(pid int, ours bool, procs gmProcs) gmHandOverLook {
	var run gmRun
	run[5], run[7] = uint32(pid), 7
	return gmHandOverLook{
		run:  func() (gmRun, bool) { return run, true },
		proc: procs.proc,
		ours: func(gmRun) bool { return ours },
	}
}

// handOverDeck is a deck with a hired GM whose root is 100 in gmTree, the manager on: its token and its root.
func handOverDeck(t *testing.T) (*Deck, string, gmRoot) { return handOverDeckAfter(t, func() {}) }

// handOverDeckAfter is handOverDeck, with before run on the test's folders before its deck starts.
func handOverDeckAfter(t *testing.T, before func()) (*Deck, string, gmRoot) {
	t.Helper()
	macHandOverOnly(t)
	d := newTestDeckAfter(t, before)
	managerOn(d)
	token := d.newGMToken()
	root := gmRoot{pid: 100, started: 1_000, kind: gmRootHired, startID: newGMStartID()}
	d.mu.Lock()
	rooted := d.rootGM(root.pid, root.started, root.kind, root.startID, d.gmCheck())
	d.mu.Unlock()
	if token == "" || !rooted {
		t.Fatalf("the GM's token made %v, its root set %v", token != "", rooted)
	}
	return d, token, root
}

// handedOver says what a handover answered, in words, never the token itself.
func handedOver(t *testing.T, d *Deck, look gmHandOverLook, startID, token string) string {
	t.Helper()
	got, why := d.handOverGM(look, startID)
	switch {
	case got == token && why == "":
		return "the token"
	case got != "":
		return "another token"
	case strings.Contains(why, token) || !strings.HasPrefix(why, gmRefusalStart):
		t.Errorf("a refusal isn't one of the fixed reasons, or holds the token")
	}
	return why
}

func TestOnAMacTheGMsTokenIsHandedToItsDescendantsAlone(t *testing.T) {
	d, token, root := handOverDeck(t)
	for _, c := range []struct {
		row  string
		pid  int
		want string
	}{
		{"the GM's `smolcorp gm`, a grandchild of its root", 300, "the token"},
		{"the root itself", 100, "the token"},
		{"a program in a tree of the owner's beside it", 400, gmHandNotGM},
		{"a process the table doesn't have", 500, gmHandNotGM},
	} {
		if got := handedOver(t, d, asker(c.pid, true, gmTree), root.startID, token); got != c.want {
			t.Errorf("%s: %s, want %s", c.row, got, c.want)
		}
	}
	// An orphan: its shell ended, so launchd took it. Its line no longer reaches the GM.
	orphan := gmProcs{100: gmTree[100], 300: {parent: 1, started: 1_200}}
	if got := handedOver(t, d, asker(300, true, orphan), "", token); got != gmHandNotGM {
		t.Errorf("a re-parented orphan: %s", got)
	}
	// A line exactly as long as the walk goes reaches the root; one step longer is refused, never followed for ever.
	long := gmProcs{100: gmTree[100]}
	for pid := 101; pid <= 101+gmWalkMost; pid++ {
		long[pid] = gmProc{parent: pid - 1, started: int64(1_000 + pid)}
	}
	if got := handedOver(t, d, asker(100+gmWalkMost, true, long), "", token); got != "the token" {
		t.Errorf("%d parents up to the root: %s, want the token", gmWalkMost, got)
	}
	if got := handedOver(t, d, asker(101+gmWalkMost, true, long), "", token); got != gmHandNotGM {
		t.Errorf("%d parents up to the root: %s", gmWalkMost+1, got)
	}
}

// loginOnAMac stands in for the process holding a `smolcorp gm login`'s ask on a Mac: *login as it is when the login
// asks (its pid and start time; none for one that couldn't be told). The core then hands the token to its
// descendants. The core's socket, which a login's root has it listen on, goes in a short folder of the test's own: a
// test's support folder is too long for a socket, and tmux's own folder is the owner's.
func loginOnAMac(t *testing.T, login *gmRoot) {
	t.Helper()
	if !gmHandOverHere {
		return
	}
	folder, err := os.MkdirTemp("", "gl")
	if err != nil {
		t.Fatal(err)
	}
	saved, savedFolder := askingProgram, hireSocketFolder
	askingProgram = func(*http.Request) askAsker { return askAsker{sandbox: sandboxOutside, login: *login} }
	hireSocketFolder = func() string { return folder }
	t.Cleanup(func() {
		askingProgram, hireSocketFolder = saved, savedFolder
		deskStarts.mu.Lock()
		if deskStarts.listener != nil && (strings.HasPrefix(deskStarts.path, folder) || strings.HasPrefix(deskStarts.path, supportDir)) {
			deskStarts.listener.Close()
			deskStarts.listener = nil
		}
		deskStarts.mu.Unlock()
		os.RemoveAll(folder)
	})
}

// loginsToken is the token the GM a login starts gets, said being the answer to the login's ask once allowed: off a
// Mac its key; on a Mac never that, but its start id, and the token the core hands a descendant of the login (300 in
// gmTree, for a login of 100).
func loginsToken(t *testing.T, d *Deck, said map[string]any) string {
	t.Helper()
	if !gmHandOverHere {
		key, _ := said["key"].(string)
		return key
	}
	if _, has := said["key"]; has {
		t.Error("on a Mac the Allow's answer holds the GM's token")
	}
	id, _ := said["startID"].(string)
	if !gmStartIDShaped(id) {
		t.Errorf("on a Mac the Allow's answer has no start id (%v)", said["why"])
		return ""
	}
	token, why := d.handOverGM(asker(300, true, gmTree), id)
	if token == "" {
		t.Errorf("the login's GM wasn't handed its token: %s", why)
	}
	return token
}

// A GM started by hand on a Mac: the owner's Allow makes its login's process the root, and the login is told its
// start id, never the token, which a descendant of the login is handed. A second login takes the root's place; a
// rotate, and switching "Allow a General Manager started by hand" off, take it away. A login whose process couldn't
// be told is told so, and why.
func TestOnAMacTheOwnersAllowMakesTheLoginTheGMsRoot(t *testing.T) {
	macHandOverOnly(t)
	d := newMacTestDeck(t)
	shortAskWait(t)
	var login gmRoot
	loginOnAMac(t, &login)
	byHand := func(on string) {
		t.Helper()
		if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled="+on, nil); code != http.StatusOK {
			t.Fatalf("by hand %s: %d %s", on, code, body)
		}
	}
	allow := func(as gmRoot) (said map[string]any, id string) {
		t.Helper()
		login = as
		code, asked := askFromTerminal(t, d, askGM, "/work/gm")
		shown := shownAsks(t, d)
		if code != http.StatusOK || len(shown) != 1 {
			t.Fatalf("the GM's ask: %d, shown %v", code, shown)
		}
		d.mu.Lock()
		window := d.access.NewSetupSession()
		d.mu.Unlock()
		if w := answerAsk(t, d, window, shown[0]["id"].(string), asked["code"].(string), "allow"); w.Code != http.StatusOK {
			t.Fatalf("the Allow: %d %s", w.Code, w.Body)
		}
		_, said = waitFromTerminal(t, d, asked["ticket"].(string))
		if _, has := said["key"]; has || said["state"] != "allowed" {
			t.Errorf("the Allow's answer is %q, with the token itself: %v", said["state"], has)
		}
		id, _ = said["startID"].(string)
		return said, id
	}
	byHand("1")
	said, first := allow(gmRoot{pid: 100, started: 1_000})
	if !gmStartIDShaped(first) || said["handover"] != nil {
		t.Fatalf("the login was told the start id %q, handover %v", first, said["handover"])
	}
	token := tokenNow(t, d)
	if got := handedOver(t, d, asker(300, true, gmTree), first, token); got != "the token" {
		t.Errorf("a descendant of the login: %s", got)
	}
	if got := handedOver(t, d, asker(400, true, gmTree), "", token); got != gmHandNotGM {
		t.Errorf("a process beside the login: %s", got)
	}

	// A second login: its tree is the GM's now, and the first's isn't.
	_, second := allow(gmRoot{pid: 150, started: 900})
	token = tokenNow(t, d)
	if !gmStartIDShaped(second) || second == first {
		t.Fatalf("the second login was told %q (the first %q)", second, first)
	}
	if got := handedOver(t, d, asker(300, true, gmTree), "", token); got != gmHandNotGM {
		t.Errorf("the first login's descendant, after a second login: %s", got)
	}
	if got := handedOver(t, d, asker(400, true, gmTree), first, token); got != gmHandOther {
		t.Errorf("the second login's descendant with the first's start id: %s", got)
	}
	if got := handedOver(t, d, asker(400, true, gmTree), second, token); got != "the token" {
		t.Errorf("the second login's descendant: %s", got)
	}

	// A rotate takes the root away, and so does switching by hand off.
	if !d.rotateGMToken() {
		t.Fatal("the rotate failed")
	}
	if got := handedOver(t, d, asker(400, true, gmTree), "", tokenNow(t, d)); got != gmHandNoRoot {
		t.Errorf("after a rotate: %s", got)
	}
	allow(gmRoot{pid: 150, started: 900})
	token = tokenNow(t, d)
	byHand("0")
	if got := handedOver(t, d, asker(400, true, gmTree), "", token); got != gmHandNoRoot {
		t.Errorf("with by hand switched off: %s", got)
	}

	// A login whose process couldn't be told (in a sandbox, or its connection shared): no start id, and why. Its Allow
	// makes no new token: the GM from before keeps its token and its root, and its calls still work (RTGMHANDR1 O-A).
	byHand("1")
	_, kept := allow(gmRoot{pid: 150, started: 900})
	token = tokenNow(t, d)
	if said, id := allow(gmRoot{}); id != "" || said["handover"] != "no" || said["why"] != gmLoginUntold {
		t.Errorf("a login that couldn't be told: start id %q, handover %v, why %q", id, said["handover"], said["why"])
	}
	if now := tokenNow(t, d); now != token {
		t.Error("a login that couldn't be told: its Allow made a new token, so the GM from before lost its own")
	}
	if code, body := gmCallTeam(t, d, token); code != http.StatusOK {
		t.Errorf("a login that couldn't be told: the GM from before is told %d %s", code, body)
	}
	if got := handedOver(t, d, asker(400, true, gmTree), kept, token); got != "the token" {
		t.Errorf("a login that couldn't be told: the GM from before is handed %s", got)
	}
}

// A pid given again to a later process breaks the line: its parent, or the root's pid, started after it.
func TestOnAMacAPidGivenAgainBreaksTheGMsLine(t *testing.T) {
	d, token, _ := handOverDeck(t)
	reused := gmProcs{100: gmTree[100], 200: {parent: 100, started: 1_300}, 300: gmTree[300]}
	if got := handedOver(t, d, asker(300, true, reused), "", token); got != gmHandNotGM {
		t.Errorf("a parent whose pid was given again, started after its child: %s", got)
	}
	rootAgain := gmProcs{100: {parent: 1, started: 1_050}, 200: {parent: 100, started: 1_100}, 300: gmTree[300]}
	if got := handedOver(t, d, asker(300, true, rootAgain), "", token); got != gmHandNotGM {
		t.Errorf("the root's pid given to another process: %s", got)
	}
}

// Another program than Smolcorp's own is refused, whatever its line, and the program check is as the owner ruled.
func TestOnAMacOnlySmolcorpsOwnProgramIsHandedTheGMsToken(t *testing.T) {
	const team = "ABCDE12345"
	teamRequirement := `anchor apple generic and identifier "io.github.sauzze.smolcorp-cli" and certificate leaf[subject.OU] = "ABCDE12345"`
	const cdhash = "0123456789abcdef0123456789abcdef01234567"
	valid := uint32(gmCSValid | gmCSRuntime)
	signedAs := func(meets bool, status uint32, wantRequirement, wantTeam string) func(string, string) (bool, uint32) {
		return func(requirement, team string) (bool, uint32) {
			if requirement != wantRequirement || team != wantTeam {
				t.Errorf("asked %q of team %q, want %q of %q", requirement, team, wantRequirement, wantTeam)
			}
			return meets, status
		}
	}
	for _, c := range []struct {
		row    string
		own    gmSigning
		signed func(string, string) (bool, uint32)
		want   bool
	}{
		{"team-signed, the CLI of the same team", gmSigning{team: team, read: true}, signedAs(true, valid, teamRequirement, team), true},
		{"another team's program", gmSigning{team: team, read: true}, signedAs(false, valid, teamRequirement, team), false},
		{"no hardened runtime", gmSigning{team: team, read: true}, signedAs(true, gmCSValid, teamRequirement, team), false},
		{"a debugger let in", gmSigning{team: team, read: true}, signedAs(true, valid|gmCSGetTaskAllow, teamRequirement, team), false},
		{"a debugger attached", gmSigning{team: team, read: true}, signedAs(true, valid|gmCSDebugged, teamRequirement, team), false},
		{"not valid any more", gmSigning{team: team, read: true}, signedAs(true, gmCSRuntime, teamRequirement, team), false},
		{"a team not in Apple's shape", gmSigning{team: `X" or true`, read: true}, nil, false},
		{"ad hoc, the core's own code", gmSigning{cdhash: cdhash, read: true}, signedAs(true, gmCSValid, `cdhash H"`+cdhash+`"`, ""), true},
		{"ad hoc, another code", gmSigning{cdhash: cdhash, read: true}, signedAs(false, 0, `cdhash H"`+cdhash+`"`, ""), false},
		{"ad hoc, debugged", gmSigning{cdhash: cdhash, read: true}, signedAs(true, gmCSValid|gmCSDebugged, `cdhash H"`+cdhash+`"`, ""), false},
		{"a core with no signature at all", gmSigning{read: true}, nil, false},
		{"a core whose signature couldn't be read", gmSigning{}, nil, false},
	} {
		if c.signed == nil {
			c.signed = func(string, string) (bool, uint32) { t.Errorf("%s: asked macOS", c.row); return true, valid }
		}
		if got := gmProgramOurs(c.own, c.signed); got != c.want {
			t.Errorf("%s: Smolcorp's own %v, want %v", c.row, got, c.want)
		}
	}
	d, token, _ := handOverDeck(t)
	if got := handedOver(t, d, asker(300, false, gmTree), "", token); got != gmHandNotOurs {
		t.Errorf("a descendant that isn't Smolcorp's program (a python the GM runs): %s", got)
	}
}

// The asker's audit token read again after the walk must be the same: another run, or another process given its
// pid meanwhile, is refused.
func TestOnAMacAnAskerThatChangedDuringTheWalkIsRefused(t *testing.T) {
	d, token, _ := handOverDeck(t)
	look := asker(300, true, gmTree)
	first, _ := look.run()
	reads := 0
	look.run = func() (gmRun, bool) {
		reads++
		run := first
		if reads > 1 {
			run[7]++ // pidversion: it ran another program (exec), or its pid went to a new process
		}
		return run, true
	}
	if got := handedOver(t, d, look, "", token); got != gmHandMoved {
		t.Errorf("pidversion moved: %s", got)
	}
}

func TestOnAMacNoTokenIsHandedWhileTheRecordsAreHeldOrTheManagerIsOff(t *testing.T) {
	d, token, _ := handOverDeck(t)
	records.mu.Lock()
	was := records.state
	records.state = recordsUnreadable
	records.mu.Unlock()
	got := handedOver(t, d, asker(300, true, gmTree), "", token)
	records.mu.Lock()
	records.state = was
	records.mu.Unlock()
	if got != gmHandHeld {
		t.Errorf("the records held: %s", got)
	}
	d.mu.Lock()
	d.config.ManagerEnabled = false
	d.mu.Unlock()
	if got := handedOver(t, d, asker(300, true, gmTree), "", token); got != gmHandOff {
		t.Errorf("the manager off: %s", got)
	}
}

func TestOnAMacAStartIDThatIsntTheRootsIsRefused(t *testing.T) {
	d, token, root := handOverDeck(t)
	for _, c := range []struct{ row, id, want string }{
		{"its root's", root.startID, "the token"},
		{"none (the marker isn't trusted, nor needed)", "", "the token"},
		{"another start's", newGMStartID(), gmHandOther},
	} {
		if got := handedOver(t, d, asker(300, true, gmTree), c.id, token); got != c.want {
			t.Errorf("a start id that is %s: %s, want %s", c.row, got, c.want)
		}
	}
}

// After a restart the core has only the verifier: the first handover makes a new token, keeping the root, and the
// old one stops working. A root whose pane runs another process since is gone.
func TestOnAMacAfterARestartTheFirstHandoverMakesANewToken(t *testing.T) {
	macHandOverOnly(t)
	isolate(t)
	withMac(t)
	pane := struct {
		pid     int
		started int64
	}{100, 1_000}
	was := gmPaneNow
	gmPaneNow = func() (int, int64, bool) { return pane.pid, pane.started, true }
	t.Cleanup(func() { gmPaneNow = was })
	withHiredGM(t, "working")
	first := startDeck(t)
	managerOn(first)
	old := first.newGMToken()
	first.mu.Lock()
	// Never without its start id, nor for another token's start.
	unrooted := !first.rootGM(100, 1_000, gmRootHired, "", first.gmCheck()) && !first.rootGM(100, 1_000, gmRootHired, newGMStartID(), hashKey("another"))
	root := gmRoot{pid: 100, started: 1_000, kind: gmRootHired, startID: newGMStartID()}
	first.rootGM(root.pid, root.started, root.kind, root.startID, first.gmCheck())
	first.mu.Unlock()
	first.gmKept.flush(time.Minute)
	if !unrooted {
		t.Error("a GM's pane with no start id, or another token's, became its root")
	}

	again := startDeck(t)
	managerOn(again)
	again.mu.Lock()
	kept := again.gmRoot
	again.mu.Unlock()
	if kept != root {
		t.Fatalf("after a restart, the root kept is %+v, want %+v", kept, root)
	}
	fresh, why := again.handOverGM(asker(300, true, gmTree), root.startID)
	if fresh == "" || fresh == old || why != "" {
		t.Fatalf("after a restart, the first handover: a token %v, a new one %v (%s)", fresh != "", fresh != old, why)
	}
	if worksAsGM(again, old) || !worksAsGM(again, fresh) {
		t.Error("after a restart's handover, the old token works or the new one doesn't")
	}
	if next, _ := again.handOverGM(asker(300, true, gmTree), ""); next != fresh {
		t.Error("the next handover makes another token")
	}

	// The pane runs another process: the root is gone at the next start.
	again.gmKept.flush(time.Minute)
	pane.pid = 101
	respawned := startDeck(t)
	managerOn(respawned)
	if _, why := respawned.handOverGM(asker(300, true, gmTree), ""); why != gmHandNoRoot {
		t.Errorf("after the pane was respawned: %s", why)
	}
}

// A rotate stays a revoke: the root goes, so the GM running isn't handed the new token. So does a new hire's token.
func TestOnAMacARotateClearsTheGMsRoot(t *testing.T) {
	d, token, _ := handOverDeck(t)
	if !d.rotateGMToken() {
		t.Fatal("the rotate failed")
	}
	if got := handedOver(t, d, asker(300, true, gmTree), "", token); got != gmHandNoRoot {
		t.Errorf("after a rotate: %s", got)
	}
	d.mu.Lock()
	d.rootGM(100, 1_000, gmRootHired, newGMStartID(), d.gmCheck())
	d.mu.Unlock()
	fresh := d.newGMToken()
	if got := handedOver(t, d, asker(300, true, gmTree), "", fresh); got != gmHandNoRoot {
		t.Errorf("after a new hire's token: %s", got)
	}
}

// The update: a verifier an older version kept (no root beside it) is made new once. The token in a running GM's
// environment stops working, and the hired GM still running is registered from its pane, then handed the new token.
func TestOnAMacTheUpdateRotatesOnceAndRegistersTheRunningHiredGM(t *testing.T) {
	macHandOverOnly(t)
	isolate(t)
	mac := withMac(t)
	running := true
	was := gmPaneNow
	gmPaneNow = func() (int, int64, bool) { return 100, 1_000, running }
	t.Cleanup(func() { gmPaneNow = was })
	older := sealGMVerifier(gmVerifierForm(hashKey(fakeKeptToken)))
	mac.secrets = map[string]string{gmTokenItem: older}
	withHiredGM(t, "working")
	d := startDeck(t)
	managerOn(d)
	if worksAsGM(d, fakeKeptToken) {
		t.Error("the token in the GM's environment from before the update still works")
	}
	d.mu.Lock()
	root := d.gmRoot
	d.mu.Unlock()
	if root.pid != 100 || root.started != 1_000 || root.kind != gmRootHired || !gmStartIDShaped(root.startID) {
		t.Fatalf("the running hired GM isn't the root: %+v", root)
	}
	token, why := d.handOverGM(asker(300, true, gmTree), "")
	if token == "" || token == fakeKeptToken || !worksAsGM(d, token) {
		t.Fatalf("the hired GM's handover after the update: %s", why)
	}
	d.gmKept.flush(time.Minute)
	item, _ := mac.sealedItem()
	if !strings.Contains(item, ";"+root.keptForm()+":") || strings.Contains(item, token) {
		t.Errorf("the item after the update doesn't keep the root beside the verifier, or holds the token")
	}

	// Once only: the next start keeps the root and the token's verifier.
	again := startDeck(t)
	if !worksAsGM(again, token) {
		t.Error("the update's rotate ran again at the next start")
	}

	// With no hired GM running at the update, nobody is the GM until the next hire.
	mac.secrets = map[string]string{gmTokenItem: older}
	running = false
	none := startDeck(t)
	managerOn(none)
	if worksAsGM(none, fakeKeptToken) {
		t.Error("with no GM running, the token from before the update works")
	}
	if _, why := none.handOverGM(asker(300, true, gmTree), ""); why != gmHandNoRoot {
		t.Errorf("with no GM running at the update: %s", why)
	}
}

// hiredPaneRuns stands in for the hired GM's pane, still running 100 started at 1 000, for the row.
func hiredPaneRuns(t *testing.T) {
	was := gmPaneNow
	gmPaneNow = func() (int, int64, bool) { return 100, 1_000, true }
	t.Cleanup(func() { gmPaneNow = was })
}

// Switching "by hand" off ends a login's token, never a hired GM's: on a Mac, after a restart that brought its root
// back, the hired GM's token goes on working past the switch, and so does the one its first handover renewed it with.
func TestOnAMacAHiredGMsTokenSurvivesTheSwitchAfterARestartAndARenew(t *testing.T) {
	macHandOverOnly(t)
	isolate(t)
	withMac(t)
	hiredPaneRuns(t)
	withHiredGM(t, "working")
	first := startDeck(t)
	managerOn(first)
	if code, _, body := fromPage(t, first, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	old := first.newGMToken()
	first.mu.Lock()
	rooted := first.rootGM(100, 1_000, gmRootHired, newGMStartID(), first.gmCheck())
	first.mu.Unlock()
	if !rooted {
		t.Fatal("the hired GM's pane didn't become the root")
	}
	first.gmKept.flush(time.Minute)
	stopDecksOf(t)
	again := startDeck(t)
	managerOn(again)
	if !worksAsGM(again, old) {
		t.Fatal("after a restart, the hired GM's token doesn't work")
	}
	if refused := again.setGMByHand(false); refused != "" {
		t.Fatal(refused)
	}
	if !worksAsGM(again, old) {
		t.Error("after a restart, the switch ended the hired GM's token, its root brought back")
	}
	fresh, why := again.handOverGM(asker(300, true, gmTree), "")
	if fresh == "" {
		t.Fatalf("the hired GM's handover: %s", why)
	}
	if refused := again.setGMByHand(true); refused != "" {
		t.Fatal(refused)
	}
	if refused := again.setGMByHand(false); refused != "" {
		t.Fatal(refused)
	}
	if !worksAsGM(again, fresh) {
		t.Error("the switch ended the token the hired GM's handover renewed it with")
	}
}

// The same past the update: the hired GM the update's one rotate made the root keeps its new token past the switch.
func TestOnAMacTheUpdatesHiredRootKeepsItsTokenPastTheSwitch(t *testing.T) {
	macHandOverOnly(t)
	isolate(t)
	mac := withMac(t)
	hiredPaneRuns(t)
	mac.secrets = map[string]string{gmTokenItem: sealGMVerifier(gmVerifierForm(hashKey(fakeKeptToken)))}
	withHiredGM(t, "working")
	d := startDeck(t)
	managerOn(d)
	token, why := d.handOverGM(asker(300, true, gmTree), "")
	if token == "" {
		t.Fatalf("the hired GM's handover after the update: %s", why)
	}
	if refused := d.setGMByHand(true); refused != "" {
		t.Fatal(refused)
	}
	if refused := d.setGMByHand(false); refused != "" {
		t.Fatal(refused)
	}
	if !worksAsGM(d, token) {
		t.Error("the switch ended the token the update made for the running hired GM")
	}
}

// And at a start with "by hand" already off: the start ends a login's kept token, never the hired GM's, its root kept.
func TestOnAMacAStartWithByHandOffKeepsTheHiredGMsToken(t *testing.T) {
	macHandOverOnly(t)
	isolate(t)
	withMac(t)
	hiredPaneRuns(t)
	withHiredGM(t, "working")
	first := startDeck(t)
	managerOn(first)
	old := first.newGMToken()
	first.mu.Lock()
	rooted := first.rootGM(100, 1_000, gmRootHired, newGMStartID(), first.gmCheck())
	first.mu.Unlock()
	if !rooted {
		t.Fatal("the hired GM's pane didn't become the root")
	}
	first.gmKept.flush(time.Minute)
	stopDecksOf(t)
	if again := startDeck(t); !worksAsGM(again, old) {
		t.Error("a start with by hand off ended the hired GM's kept token")
	}
}

// The hired GM's start on a Mac: its marker, and no token, in what its pane runs with; the token's check and its
// start id go to its ticket, so its pane becomes the root.
func TestOnAMacTheHiredGMsStartHasItsMarkerAndNoToken(t *testing.T) {
	macHandOverOnly(t)
	isolate(t)
	plan, err := hireStart{Role: Role{ID: gmRole, Name: "General Manager", Agent: "claude"}, Message: "go", GMToken: testGMToken}.plan()
	if err != nil {
		t.Fatal(err)
	}
	env, err := deskEnvironment(deskBaseEnvironment(), plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	marker, _ := environ(env, gmStartEnvironment, false)
	if !gmStartHolds(env, testGMToken, true) || strings.Contains(strings.Join(env, "\n"), testGMToken) || marker != plan.GMStart {
		t.Errorf("the GM's start environment has the token, or not its marker")
	}
	if plan.GMCheck != hashKey(testGMToken) {
		t.Error("the GM's ticket doesn't carry its token's check")
	}
	other, err := hireStart{Role: Role{ID: "janitor", Name: "Janitor", Agent: "claude"}, Message: "go"}.plan()
	if err != nil || other.GMStart != "" {
		t.Errorf("another hire's start has a GM start id (%v)", err)
	}
	t.Setenv(gmStartEnvironment, newGMStartID())
	if slicesHas(hireEnvironment(), gmStartEnvironment+"=") {
		t.Error("a hire's environment keeps a GM's marker it inherited")
	}
}

func slicesHas(env []string, prefix string) bool {
	for _, variable := range env {
		if strings.HasPrefix(variable, prefix) {
			return true
		}
	}
	return false
}

// The source: the token goes in a start's environment off a Mac alone, and the Mac's build says it hands it over.
func TestTheGMsTokenGoesInAStartsEnvironmentOnlyOffAMac(t *testing.T) {
	source, err := os.ReadFile("hirestart.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	if strings.Count(text, `set("SMOLCORP_GM_TOKEN"`) != 1 || !strings.Contains(text, "if !gmHandOverHere {\n\t\t\tset(\"SMOLCORP_GM_TOKEN\", h.GMToken)") {
		t.Error("hirestart.go sets the GM's token other than off a Mac")
	}
	mac, err := os.ReadFile("gmhandover_darwin.go")
	if err != nil || !strings.Contains(string(mac), "const gmHandOverHere = true") {
		t.Errorf("the Mac's build doesn't hand the token over (%v)", err)
	}
}
