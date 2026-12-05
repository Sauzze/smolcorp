package desktop

import (
	"errors"
	"net/http"
	"strings"
	"testing"
)

// FXGMLOGINMGR: a General Manager started by hand works the moment the owner allows it. The Allow of its
// `smolcorp gm login`, in Smolcorp's own window, turns the manager on if it was off, saved; it leaves Hire and fire
// from the office as it is. While the manager is off, a GM's call is told where to turn it on.

// gmCallTeam is GET /setup/gm/team with the GM's token, as `smolcorp gm team` sends it.
func gmCallTeam(t *testing.T, d *Deck, token string) (int, string) {
	t.Helper()
	w := serve(t, d, call{method: "GET", target: "/setup/gm/team", host: "localhost:7710", from: thisComputer, withoutSetupKey: true,
		headers: map[string]string{setupHeader: "1", gmTokenHeader: token}})
	return w.Code, strings.TrimSpace(w.Body.String())
}

// switchesNow are the manager and hiring switches, in memory and as the config file holds them.
func switchesNow(d *Deck) (manager, hiring, savedManager, savedHiring bool) {
	d.mu.Lock()
	manager, hiring = d.config.ManagerEnabled, d.config.HiringEnabled
	d.mu.Unlock()
	saved := savedConfig()
	return manager, hiring, saved.ManagerEnabled, saved.HiringEnabled
}

// allowGMLogin asks as `smolcorp gm login` does, allows it in the window, and gives the window's answer and the token
// the login's GM got: the terminal's key, or on a Mac, where the answer is the login's start id alone, the token the
// core hands the GM's `smolcorp gm`, a descendant of the login (loginsToken).
func allowGMLogin(t *testing.T, d *Deck) (int, string) {
	t.Helper()
	loginOnAMac(t, &gmRoot{pid: 100, started: 1_000})
	code, asked := askFromTerminal(t, d, askGM, "/work/gm")
	if code != http.StatusOK {
		t.Fatalf("the GM's ask: %d %v", code, asked)
	}
	shown := shownAsks(t, d)
	if len(shown) != 1 || shown[0]["kind"] != askGM {
		t.Fatalf("shown %v", shown)
	}
	d.mu.Lock()
	window := d.access.NewSetupSession()
	d.mu.Unlock()
	w := answerAsk(t, d, window, shown[0]["id"].(string), asked["code"].(string), "allow")
	if w.Code != http.StatusOK {
		return w.Code, ""
	}
	_, said := waitFromTerminal(t, d, asked["ticket"].(string))
	return w.Code, loginsToken(t, d, said)
}

// The owner's Allow turns the manager on, in memory and in the saved (sealed) config, so the GM's first call works;
// Hire and fire from the office stays off. With the manager on already and hiring on, an Allow leaves both on.
func TestAGMLoginsAllowTurnsTheManagerOnAndLeavesHiringAlone(t *testing.T) {
	d := newMacTestDeck(t)
	shortAskWait(t)
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	if manager, hiring, _, _ := switchesNow(d); manager || hiring {
		t.Fatalf("at the start: manager %v, hiring %v; want both off", manager, hiring)
	}
	answered, token := allowGMLogin(t, d)
	if answered != http.StatusOK || token == "" {
		t.Fatalf("the Allow: %d, token given %v", answered, token != "")
	}
	manager, hiring, savedManager, savedHiring := switchesNow(d)
	if !manager || !savedManager {
		t.Errorf("after the Allow: manager %v, saved %v; want on and saved", manager, savedManager)
	}
	if hiring || savedHiring {
		t.Errorf("after the Allow: hiring %v, saved %v; the Allow turned Hire and fire from the office on", hiring, savedHiring)
	}
	if code, body := gmCallTeam(t, d, token); code != http.StatusOK {
		t.Errorf("the GM's first call after the Allow: %d %q, want 200", code, body)
	}
	// Hiring on, the manager on already: the next login's Allow changes neither.
	d.mu.Lock()
	d.config.HiringEnabled = true
	d.config.save()
	d.mu.Unlock()
	if answered, token = allowGMLogin(t, d); answered != http.StatusOK || token == "" {
		t.Fatalf("the second Allow: %d, token given %v", answered, token != "")
	}
	if manager, hiring, savedManager, savedHiring := switchesNow(d); !manager || !hiring || !savedManager || !savedHiring {
		t.Errorf("after the second Allow: manager %v (saved %v), hiring %v (saved %v); want all on", manager, savedManager, hiring, savedHiring)
	}
}

// A rotation that fails leaves the manager off: the Allow turns it on only once the new token is kept, so a Keychain
// write that fails (a stand-in here, as every test's store is) answers 409 and changes neither switch, in memory or in
// the file, and gives no key.
func TestAGMLoginWhoseTokenCantBeSavedLeavesTheManagerOff(t *testing.T) {
	d := newMacTestDeck(t)
	shortAskWait(t)
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	d.gmKept.writing.Lock()
	d.gmKept.store.write = func(string) error { return errors.New("stand-in: the Keychain can't be written") }
	d.gmKept.writing.Unlock()
	answered, token := allowGMLogin(t, d)
	if answered != http.StatusConflict || token != "" {
		t.Errorf("the Allow with the token unsaved: %d, token given %v; want 409 and none", answered, token != "")
	}
	if manager, hiring, savedManager, savedHiring := switchesNow(d); manager || hiring || savedManager || savedHiring {
		t.Errorf("after the failed rotation: manager %v (saved %v), hiring %v (saved %v); want all off", manager, savedManager, hiring, savedHiring)
	}
}

// Don't allow leaves the manager off: only the owner's yes turns it on.
func TestAGMLoginsDenyLeavesTheManagerOff(t *testing.T) {
	d := newMacTestDeck(t)
	shortAskWait(t)
	if code, _, _ := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d", code)
	}
	_, asked := askFromTerminal(t, d, askGM, "/work/gm")
	shown := shownAsks(t, d)
	if len(shown) != 1 {
		t.Fatalf("shown %v", shown)
	}
	d.mu.Lock()
	window := d.access.NewSetupSession()
	d.mu.Unlock()
	if w := answerAsk(t, d, window, shown[0]["id"].(string), asked["code"].(string), "deny"); w.Code != http.StatusOK {
		t.Fatalf("the Deny: %d %s", w.Code, w.Body)
	}
	if manager, _, savedManager, _ := switchesNow(d); manager || savedManager {
		t.Errorf("after Don't allow: manager %v, saved %v; want off", manager, savedManager)
	}
}

// While the manager is off, the GM's call is a 409 that names the switch and where it is, word for word.
func TestWithTheManagerOffTheGMIsToldWhereToTurnItOn(t *testing.T) {
	d := newMacTestDeck(t)
	token := d.newGMToken()
	const want = "The manager is off. Turn on Let a General Manager run your team in Smolcorp's Settings, under Hires and roles."
	if code, body := gmCallTeam(t, d, token); code != http.StatusConflict || body != want {
		t.Errorf("the GM's call, manager off: %d %q, want 409 %q", code, body, want)
	}
}

// gmLoginPageScript is Setup's own lines for the manager's hints, run in node on a stand-in DOM: the GM token box,
// the manager's box, and the window's asks.
func gmLoginPageScript(t *testing.T) string {
	return `
class El {
  constructor() { this.hidden = false; this.textContent = ''; this.children = []; this.q = {}; this.attrs = {}; this.dataset = {}; this.classList = { toggle() {} }; }
  set innerHTML(v) {}
  setAttribute(k, v) { this.attrs[k] = v; }
  querySelector(sel) { return this.q[sel] ||= new El(); }
  replaceChildren(...c) { this.children = c; }
}
const els = {};
const $ = (id) => els[id] ||= new El();
const document = { createElement: () => new El() };
let state = {}, gmHired = false, teamByHand = null;
// What the page asks of Smolcorp, what it tells the owner and how often it loads again, recorded.
const fetched = [], told = [];
let loads = 0, answer = { ok: true };
globalThis.fetch = async (url, opts) => { fetched.push([url, opts.method]); return answer; };
const byHandHere = () => true, resetRotate = () => {}, setupHeaders = () => ({}), wording = (s) => s;
const tell = (id, text) => told.push([id, text]), load = () => { loads++; };
` + memoryPagePart(t, "setup.html", "  function changed(host, from) {", "\n  }\n") +
		memoryPagePart(t, "setup.html", "  async function refusal(res, fallback) {", "\n  }\n") +
		memoryPagePart(t, "setup.html", "  const MANAGER_OFF_LINE = ", "on Easy setup).';\n") +
		memoryPagePart(t, "setup.html", "  function renderGmHiringOff(m) {", "\n  }\n") +
		memoryPagePart(t, "setup.html", "  function renderGmToken(m) {", "\n  }\n") +
		// Setup's row of the General Manager Smolcorp remembers, which renderGmToken draws (gmrememberui_test.go).
		memoryPagePart(t, "setup.html", "  function day(ms) {", "\n  }\n") +
		memoryPagePart(t, "setup.html", "  function ago(ms) {", "\n  }\n") +
		memoryPagePart(t, "setup.html", "  function renderRemembered(r) {", "\n  }\n") +
		memoryPagePart(t, "setup.html", "  function renderTerminalAsks() {", "\n  }\n")
}

// Setup's lines: with Allow a General Manager started by hand on and the manager off, its box says what the GM is
// told, with a button that turns the manager on (it posts the switch's own route, and says a refusal); a GM there
// (hired or by hand) with hiring off is told its hires, fires and projects need Let the office hire and fire; and a
// GM's ask, while the manager is off, says its Allow turns it on. The asks are drawn with the page's own changed: an
// ask drawn with the manager on gets the line once the switch goes off, and loses it once it's back on.
func TestSetupSaysTheManagerIsOffWhereAGMStartedByHandIsAllowed(t *testing.T) {
	script := gmLoginPageScript(t) + `
(async () => {
const out = {};
const box = (m) => { renderGmToken(m); const e = $('gm-manager-off'); return [e.hidden, $('gm-manager-off-line').textContent]; };
out.token = [box({ gmByHand: true, enabled: false }), box({ gmByHand: true, enabled: true }), box({ gmByHand: false, enabled: false })];
const hiringLine = (m, hiring, hired) => { state.hiring = { enabled: hiring }; gmHired = hired; renderGmHiringOff(m); const e = $('gm-hiring-off'); return [e.hidden, e.textContent]; };
out.hiring = [hiringLine({ enabled: false, gmStartedByHand: true }, false, false), hiringLine({ enabled: false, gmStartedByHand: true }, true, false),
  hiringLine({ enabled: true, gmStartedByHand: false }, false, true), hiringLine({ enabled: false, gmStartedByHand: false }, false, false)];
const asks = [{ id: 'a', kind: 'gm', folder: '/w', code: '1-2-3-4' }, { id: 'b', kind: 'tool', folder: '/w', code: '5-6-7-8' }];
state = { manager: { enabled: true }, hiring: { enabled: true }, terminalAsks: asks };
const also = () => { renderTerminalAsks(); return $('terminal-asks').children.map((c) => [c.q['.also'].hidden, c.q['.also'].textContent]); };
out.asks = [also()];
const drawn = $('terminal-asks').children[0];
out.asks.push(also());
out.kept = $('terminal-asks').children[0] === drawn;
state.manager.enabled = false;
out.asks.push(also());
state.manager.enabled = true;
out.asks.push(also());
renderGmToken({ gmByHand: true, enabled: false });
await $('gm-manager-on').onclick();
answer = { ok: false, text: async () => 'Stand-in refusal.' };
await $('gm-manager-on').onclick();
out.button = { fetched, told, loads };
console.log(JSON.stringify(out));
})();`
	quote := func(s string) string { return strings.ReplaceAll(s, `"`, `\"`) }
	off, ask := quote(managerOffAnswer), "This also turns on Let a General Manager run your team."
	hiring := "Your General Manager can't hire, fire or start a project while Let the office hire and fire is off: turn it on under Hiring, above (Hire and fire from the office on Easy setup)."
	want := `{"token":[[false,"` + off + `"],[true,""],[true,""]],` +
		`"hiring":[[false,"` + hiring + `"],[true,""],[false,"` + hiring + `"],[true,""]],` +
		`"asks":[[[true,""],[true,""]],[[true,""],[true,""]],[[false,"` + ask + `"],[true,""]],[[true,""],[true,""]]],"kept":true,` +
		`"button":{"fetched":[["/setup/gm/manager?enabled=1","POST"],["/setup/gm/manager?enabled=1","POST"]],` +
		`"told":[["gm-problem",""],["gm-problem","Stand-in refusal."]],"loads":1}}`
	if got := memoryNode(t, script); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}
