package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fromPage is a request from the setup page, as the page sends it.
func fromPage(t *testing.T, d *Deck, method, target string, headers map[string]string) (int, map[string]any, string) {
	t.Helper()
	all := map[string]string{setupHeader: "1"}
	for name, value := range headers {
		all[name] = value
	}
	w := serve(t, d, call{method: method, target: target, host: "localhost:7710", from: thisComputer, headers: all})
	var said map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &said)
	return w.Code, said, w.Body.String()
}

// tokenNow is the GM's token, in the core's memory, and checks that no file holds it: gm-token is never written
// (1.26, SK2).
func tokenNow(t *testing.T, d *Deck) string {
	t.Helper()
	if _, err := os.Stat(gmTokenPath()); err == nil {
		t.Errorf("a gm-token file was written")
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.gmToken
}

// Without the Mac app (Linux, Windows) there is no GM started by hand and no new token: both routes are 404, the
// setup state names no file, and none is written.
func TestWithoutTheMacAppThereIsNoGMStartedByHand(t *testing.T) {
	d := newTestDeck(t)
	managerOn(d)
	for _, target := range []string{"/setup/gm/by-hand?enabled=1", "/setup/gm/token/rotate"} {
		if code, _, _ := fromPage(t, d, http.MethodPost, target, nil); code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", target, code)
		}
	}
	d.mu.Lock()
	manager := d.managerState()
	d.mu.Unlock()
	if manager["gmTokenFile"] != "" || manager["gmByHand"] != false {
		t.Errorf("manager state %v", manager)
	}
	if _, err := os.Stat(gmTokenPath()); err == nil {
		t.Error("a token file was written")
	}
}

// Under the Mac app: "Allow a General Manager started by hand" makes a token to give at a login, with the manager off
// too, and no file holds it; a GM that uses it is "started by hand", and the live session it names has the GM's role,
// in the office and on the team. Off takes the GM started by hand away.
func TestUnderTheMacAppAGMCanBeStartedByHand(t *testing.T) {
	isolate(t)
	withMac(t)
	d := startDeck(t)
	d.summaryProviders.set(map[summaryProvider]providerState{})
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=yes", nil); code != http.StatusBadRequest || !strings.Contains(body, "enabled=1 or enabled=0") {
		t.Errorf("enabled=yes: %d %q", code, body)
	}
	code, said, _ := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil)
	if code != http.StatusOK || said["gmByHand"] != true {
		t.Fatalf("by hand on, with the manager off: %d %v", code, said)
	}
	token := tokenNow(t, d)
	if token == "" || !loadConfig().GMByHand {
		t.Fatalf("no token: %v, saved %v", token != "", loadConfig().GMByHand)
	}
	d.mu.Lock()
	manager := d.managerState()
	d.mu.Unlock()
	if manager["gmTokenFile"] != "" || manager["gmByHand"] != true || manager["gmStartedByHand"] != false {
		t.Errorf("manager state %v", manager)
	}
	if said, _ := json.Marshal(manager); strings.Contains(string(said), token) {
		t.Error("the setup state carries the token")
	}

	// The GM, started by hand in a session of its own, uses the token.
	managerOn(d)
	d.mu.Lock()
	d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "session_id": "gm-1", "cwd": "/work/gm"}, Claude, "tty:/dev/ttys009", "", 1)
	d.mu.Unlock()
	if code, _, _ := fromPage(t, d, http.MethodGet, "/setup/gm/version", map[string]string{gmTokenHeader: token, gmSessionHeader: "gm-1"}); code != http.StatusOK {
		t.Fatalf("the GM's version: %d", code)
	}
	d.mu.Lock()
	started, session := d.startedByHand(), d.byHandGMSession()
	role, hasRole := d.sessionRole(d.sessions.Get("gm-1"))
	d.mu.Unlock()
	if !started || session != "gm-1" || !hasRole || role.ID != gmRole {
		t.Errorf("started by hand %v, session %q, role %v %q", started, session, hasRole, role.ID)
	}
	if _, err := os.Stat(gmSessionPath()); err == nil {
		t.Error("gm-session was written: no file keeps the GM started by hand's session (RT126GMRES-FINAL O2)")
	}
	_, team, _ := fromPage(t, d, http.MethodGet, "/setup/gm/team", nil)
	if !teamHasRole(team, "gm-1", gmRole) {
		t.Errorf("the team doesn't show gm-1 as the GM: %v", team["team"])
	}

	// After a restart: the old token opens nothing (no file kept it), so the GM started by hand logs in again, and its
	// session is the GM's from its first request with the new token.
	d.gmKept.flush(time.Minute)
	must(t, writePrivate(gmSessionPath(), []byte("gm-1\n"))) // as an earlier version left it
	d2 := startDeck(t)
	if _, err := os.Stat(gmSessionPath()); err == nil {
		t.Error("an earlier version's gm-session is still there after the start")
	}
	d2.mu.Lock()
	sameToken := d2.isGMToken(token)
	d2.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "session_id": "gm-1", "cwd": "/work/gm"}, Claude, "tty:/dev/ttys009", "", 2)
	before := d2.byHandGMSession()
	d2.mu.Unlock()
	if sameToken || before != "" {
		t.Errorf("after a restart: the old token works %v, session %q before a login", sameToken, before)
	}
	loggedIn := tokenNow(t, d2)
	if code, _, _ := fromPage(t, d2, http.MethodGet, "/setup/gm/version", map[string]string{gmTokenHeader: loggedIn, gmSessionHeader: "gm-1"}); code != http.StatusOK {
		t.Fatalf("the GM's version after its login: %d", code)
	}
	d2.mu.Lock()
	again := d2.byHandGMSession()
	d2.mu.Unlock()
	if again != "gm-1" {
		t.Errorf("after its login, the GM's session is %q", again)
	}

	// Off: no GM started by hand, and its session's file goes.
	if code, said, _ := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=0", nil); code != http.StatusOK || said["gmByHand"] != false {
		t.Fatalf("by hand off: %d %v", code, said)
	}
	for _, file := range []string{gmTokenPath(), gmSessionPath()} {
		if _, err := os.Stat(file); err == nil {
			t.Errorf("%s still there with the setting off", file)
		}
	}
	d.mu.Lock()
	if d.startedByHand() || d.byHandGMSession() != "" {
		t.Error("still started by hand with the setting off")
	}
	d.mu.Unlock()
}

// asTheGM is GET /setup/gm/version with token alone, as the GM sends it: its status.
func asTheGM(t *testing.T, d *Deck, token string) int {
	t.Helper()
	return serve(t, d, call{method: http.MethodGet, target: "/setup/gm/version", host: "localhost:7710", from: thisComputer,
		withoutSetupKey: true, headers: map[string]string{setupHeader: "1", gmTokenHeader: token}}).Code
}

// Switching "Allow a General Manager started by hand" off is a revocation: the token a login got stops working at
// once, held or not, and it stays ended after a restart, even with a GM row open, whose token the start would keep
// otherwise: switching off ends a login's token, never a hired GM's.
func TestSwitchingByHandOffEndsTheTokenALoginGot(t *testing.T) {
	isolate(t)
	withMac(t)
	d := startDeck(t)
	d.summaryProviders.set(map[summaryProvider]providerState{})
	managerOn(d)
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	key, why := d.keyForAsk(askGM)
	if key == "" || why != "" {
		t.Fatalf("the login's token: %q", why)
	}
	if code := asTheGM(t, d, key); code != http.StatusOK {
		t.Fatalf("the login's token before the switch: %d", code)
	}
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=0", nil); code != http.StatusOK {
		t.Fatalf("by hand off: %d %s", code, body)
	}
	if code := asTheGM(t, d, key); code == http.StatusOK {
		t.Errorf("the login's token still works with the setting off: %d", code)
	}
	d.gmKept.flush(time.Minute)
	withHiredGM(t, "working")
	stopDecksOf(t)
	d = startDeck(t)
	if code := asTheGM(t, d, key); code == http.StatusOK {
		t.Errorf("after a restart with a GM row open, the login's token works again: %d", code)
	}
}

// The same, when a hired GM's token came first: the owner's Allow for a login makes the token a login's, so the switch
// ends it, whatever the hire's token was.
func TestALoginAllowedOverAHiredGMsTokenEndsAtTheSwitch(t *testing.T) {
	isolate(t)
	withMac(t)
	d := startDeck(t)
	d.summaryProviders.set(map[summaryProvider]providerState{})
	managerOn(d)
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	if d.newGMToken() == "" { // the hire's own token, as each hire makes it
		t.Fatal("no hire token")
	}
	key, why := d.keyForAsk(askGM)
	if key == "" || why != "" {
		t.Fatalf("the login's token: %q", why)
	}
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=0", nil); code != http.StatusOK {
		t.Fatalf("by hand off: %d %s", code, body)
	}
	if worksAsGM(d, key) {
		t.Error("a login allowed over a hired GM's token still works with the setting off")
	}
}

// "By hand" switched off once a login's token is made, before it is given (letIn stands in for the moment, the one
// hook there): the login is told the setting is off, with where to turn it on, and the manager stays off.
func TestASwitchOffWhileALoginsTokenIsMadeSaysSoAndTurnsNothingOn(t *testing.T) {
	isolate(t)
	withMac(t)
	d := startDeck(t)
	d.summaryProviders.set(map[summaryProvider]providerState{})
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	d.mu.Lock()
	d.config.ManagerEnabled = false
	d.mu.Unlock()
	refused := "not switched"
	key, why := d.gmKeyHeld(func() bool { refused = d.setGMByHandHeld(false); return true }, true)
	if refused != "" {
		t.Fatalf("by hand off: %s", refused)
	}
	d.mu.Lock()
	on := d.config.ManagerEnabled
	d.mu.Unlock()
	if want := gmLoginOff(d.macHost() != nil, d.ownSettingsWindow()); key != "" || why != want || on {
		t.Errorf("a key given %v, why %q (want %q), the manager turned on %v", key != "", why, want, on)
	}
}

// On a Mac, a login's token whose verifier is still kept with the setting off (switched off while the store couldn't
// be written) ends at the next start, even with a GM row open: its root, kept beside it, says it was a login's.
func TestOnAMacALoginsTokenKeptPastTheSwitchEndsAtTheNextStart(t *testing.T) {
	if !gmHandOverHere {
		t.Skip("a root is kept beside the verifier on a Mac alone")
	}
	isolate(t)
	withMac(t)
	d := startDeck(t)
	d.summaryProviders.set(map[summaryProvider]providerState{})
	managerOn(d)
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	key, why := d.keyForAsk(askGM)
	if key == "" || why != "" {
		t.Fatalf("the login's token: %q", why)
	}
	d.mu.Lock()
	rooted := d.rootGM(100, 1_000, gmRootByHand, newGMStartID(), d.gmCheck())
	// The switch as the config saw it, with nothing else following: the store still holds the token's verifier.
	d.config.GMByHand = false
	d.config.save()
	d.mu.Unlock()
	if !rooted {
		t.Fatal("the login didn't become the root")
	}
	d.gmKept.flush(time.Minute)
	withHiredGM(t, "working")
	stopDecksOf(t)
	d = startDeck(t)
	if code := asTheGM(t, d, key); code == http.StatusOK {
		t.Errorf("after a restart with the setting off, a login's kept token works: %d", code)
	}
}

// The adopt (Make this my hired General Manager) switches "by hand" off once its hire has made the hired GM's token:
// that token goes on working, as it is no login's.
func TestTheAdoptsSwitchKeepsTheHiredGMsToken(t *testing.T) {
	isolate(t)
	withMac(t)
	d := startDeck(t)
	d.summaryProviders.set(map[summaryProvider]providerState{})
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	token := d.newGMToken()
	if token == "" {
		t.Fatal("no hire token")
	}
	if refused := d.setGMByHand(false); refused != "" {
		t.Fatal(refused)
	}
	if !worksAsGM(d, token) {
		t.Error("the adopt's switch ended the hired GM's token")
	}
}

// A new GM token (the page's alone, with the manager on): the old one stops working at once, the answer never carries
// it, no file holds it, and the GM started by hand is forgotten. One taken away (its GM fired) is replaced, so a GM
// can always be started by hand while the setting is on.
func TestANewGMTokenStopsTheOldOneAndNoFileHoldsIt(t *testing.T) {
	isolate(t)
	withMac(t)
	d := startDeck(t)
	d.summaryProviders.set(map[summaryProvider]providerState{})
	if code, _, _ := fromPage(t, d, http.MethodPost, "/setup/gm/token/rotate", nil); code != http.StatusConflict {
		t.Errorf("a new token with the manager off: %d, want 409", code)
	}
	managerOn(d)
	fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil)
	old := tokenNow(t, d)
	code, said, body := fromPage(t, d, http.MethodPost, "/setup/gm/token/rotate", nil)
	fresh := tokenNow(t, d)
	if code != http.StatusOK || said["rotated"] != true || said["message"] != gmRotated["message"] || fresh == "" || fresh == old || strings.Contains(body, fresh) {
		t.Errorf("rotate: %d %v (old %v, new %v)", code, said, old != "", fresh != "")
	}
	d.mu.Lock()
	if d.isGMToken(old) || !d.isGMToken(fresh) {
		t.Error("the old token still works, or the new one doesn't")
	}
	d.mu.Unlock()
	// The GM can't ask for a new one: the page's alone.
	asGM := serve(t, d, call{method: http.MethodPost, target: "/setup/gm/token/rotate", host: "localhost:7710", from: thisComputer,
		withoutSetupKey: true, headers: map[string]string{setupHeader: "1", gmTokenHeader: fresh}})
	if asGM.Code != http.StatusForbidden || tokenNow(t, d) != fresh {
		t.Errorf("the GM's own rotate: %d, token changed %v", asGM.Code, tokenNow(t, d) != fresh)
	}

	hired := d.newGMToken()
	if tokenNow(t, d) != hired {
		t.Error("the hired GM's token isn't the one in memory")
	}
	d.clearGMTokenIf(hired)
	left := tokenNow(t, d)
	d.mu.Lock()
	works := d.isGMToken(left)
	d.mu.Unlock()
	if left == "" || left == hired || !works {
		t.Errorf("after the GM went: a new token %v, the same as the fired GM's %v, works %v", left != "", left == hired, works)
	}
}

// A gm-token file an earlier version left (or another program wrote) is taken away as the core starts, unread: its
// token never works, setting on or off (1.26, SK2).
func TestAnOldTokenFileIsTakenAwayUnread(t *testing.T) {
	for _, byHand := range []bool{true, false} {
		stopDecksOf(t)
		isolate(t)
		withMac(t)
		config := loadConfig()
		config.GMByHand = byHand
		config.save()
		if err := os.WriteFile(gmTokenPath(), []byte(fakeOtherToken+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		d := startDeck(t)
		if worksAsGM(d, fakeOtherToken) {
			t.Errorf("by hand %v: the file's token works", byHand)
		}
		if _, err := os.Stat(gmTokenPath()); err == nil {
			t.Errorf("by hand %v: the file is still there", byHand)
		}
	}
}

func teamHasRole(team map[string]any, session, role string) bool {
	rows, _ := team["team"].([]any)
	for _, row := range rows {
		r, _ := row.(map[string]any)
		if r["sessionId"] == session {
			return r["role"] == role
		}
	}
	return false
}

// RT126GMRES-FINAL O1: the GM's token names its session by a header, and a hired GM sees every live session's id. So
// the header is weighed only while no General Manager is hired, and never for a session a desk reported or on a desk's
// tab: none of those becomes the GM started by hand's (whose conversation Make this my hired General Manager offers).
// With no GM hired, the owner's own session in Terminal still does.
func TestTheGMsSessionHeaderNamesNoDesksSessionNorAnyWhileAGMIsHired(t *testing.T) {
	isolate(t)
	withMac(t)
	d := startDeck(t)
	managerOn(d)
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	token := tokenNow(t, d)
	socket := filepath.Join(physical(t.TempDir()), hireSocketPrefix+"aaa111")
	desk := Hire{ID: "aaa111", Name: "Ada", Role: "janitor", Folder: keptPath("/proj"), TmuxSocket: socket, State: "working"}
	writeRegistryRows(t, desk)
	if key, err := newHookKey(registryPath(), desk.ID); err != nil || key == "" {
		t.Fatalf("its hook key: %v", err)
	}
	d.mu.Lock()
	d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "session_id": "own-1", "cwd": "/work/gm"}, Claude, "tty:/dev/ttys009", "", 1)
	d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "session_id": "on-tab", "cwd": "/proj"}, Claude, "tmux:%1@"+socket, "", 1)
	d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "session_id": "reported", "cwd": "/proj"}, Claude, "tty:/dev/ttys010", "", 1)
	d.sessions.Get("reported").reportedBy = desk.ID
	d.launchers["L1"] = &launcherTab{agent: Claude, folder: "/proj", hireID: desk.ID}
	d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "session_id": "in-launcher", "cwd": "/proj"}, Claude, "launcher:L1", "", 1)
	d.mu.Unlock()
	named := func(id string) (string, string) {
		t.Helper()
		if code, _, body := fromPage(t, d, http.MethodGet, "/setup/gm/version", map[string]string{gmTokenHeader: token, gmSessionHeader: id}); code != http.StatusOK {
			t.Fatalf("the GM's version naming %s: %d %s", id, code, body)
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.gmHand.session, d.gmHand.remembered
	}
	for _, id := range []string{"on-tab", "in-launcher", "reported"} {
		if session, remembered := named(id); session != "" || remembered != "" {
			t.Errorf("a desk's session %s became the GM's: %q %q", id, session, remembered)
		}
	}
	writeRegistryRows(t, desk, Hire{ID: "g1", Name: "Boss", Role: gmRole, State: "working"})
	if session, remembered := named("own-1"); session != "" || remembered != "" {
		t.Errorf("with a GM hired, the owner's session became the GM started by hand's: %q %q", session, remembered)
	}
	d.mu.Lock()
	seen := d.gmHand.seen
	d.mu.Unlock()
	if !seen {
		t.Error("the token's use with the setting on no longer counts (the header alone is ignored)")
	}
	writeRegistryRows(t, desk)
	if session, remembered := named("own-1"); session != "own-1" || remembered != "own-1" {
		t.Errorf("with no GM hired, the owner's own session: %q %q", session, remembered)
	}
	if _, err := os.Stat(gmSessionPath()); err == nil {
		t.Error("gm-session was written (RT126GMRES-FINAL O2)")
	}
}
