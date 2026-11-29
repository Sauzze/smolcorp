package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// FXTESTCOPY-SETUP: a test copy started with SMOLCORP_TEST_SETUP=1 lets the session its own setup link opens act as
// its Settings window; nothing else changes, and Smolcorp on its own port ignores the flag.

// testSetupFlag sets the flag as the core would have read it at its start.
func testSetupFlag(t *testing.T, on bool) {
	t.Helper()
	was := testSetupAsked
	testSetupAsked = on
	t.Cleanup(func() { testSetupAsked = was })
}

// linkToken is the token a setup link carries after o=.
func linkToken(t *testing.T, link string) string {
	t.Helper()
	_, rest, found := strings.Cut(link, "o=")
	token, _, _ := strings.Cut(rest, "&")
	if !found || token == "" {
		t.Fatalf("no token in %q", link)
	}
	return token
}

// handOverToken is POST /setup/session with a link's token, as the page does: its cookie, or "" with the answer.
func handOverToken(t *testing.T, d *Deck, token string) (string, *httptest.ResponseRecorder) {
	t.Helper()
	w := serve(t, d, call{method: "POST", target: "/setup/session", host: "localhost:7710", from: thisComputer, withoutSetupKey: true,
		headers: map[string]string{setupHeader: "1", setupTokenHeader: token}})
	if w.Code != http.StatusNoContent || len(w.Result().Cookies()) != 1 {
		return "", w
	}
	return w.Result().Cookies()[0].Value, w
}

// ownLinkSession is the session the app's first setup link opens: the one a test copy writes to its folder.
func ownLinkSession(t *testing.T, d *Deck) (session, token string) {
	t.Helper()
	token = linkToken(t, d.shellSetupLink(""))
	session, w := handOverToken(t, d, token)
	if session == "" {
		t.Fatalf("the copy's own link: %d %q", w.Code, w.Body)
	}
	return session, token
}

// windowProbes are what the tester needs, as one session asks them: the answer to each, in a line.
func windowProbes(t *testing.T, d *Deck, session string) []string {
	t.Helper()
	ask := func(method, target, body string) string {
		w := withSession(t, d, session, method, target, body)
		return method + " " + target + " → " + http.StatusText(w.Code) + " " + strings.TrimSpace(w.Body.String())
	}
	return []string{
		ask("POST", "/setup/hire-account?account=default", ""),
		ask("POST", "/setup/claude-accounts", `{"profiles":[]}`),
		ask("POST", "/setup/hiring?enabled=1", ""),
		ask("POST", "/setup/terminal/answer?id=nope&code=0-0-0-0&answer=allow", ""),
		ask("POST", "/setup/hire", `{"role":"janitor"}`),
		ask("POST", "/setup/hire/gm", ""),
		ask("POST", "/setup/gm/fire", `{"id":"nope"}`),
		ask("POST", "/setup/office", ""),
	}
}

// officeTokensMade is how many office links this run has made.
func officeTokensMade(d *Deck) int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.access.officeTokens)
}

// Smolcorp on its own port, with SMOLCORP_TEST_SETUP=1 and a support folder of a test copy's beside it: the flag does
// nothing. Hire on, a terminal's Allow and the office stay the window's: the link's session is told exactly what it
// is without the flag, and no office link is made.
func TestTheRealOfficeIgnoresTheTestSetupFlag(t *testing.T) {
	onPort(t, portFromEnvironment(""))
	t.Setenv(testSupportVariable, t.TempDir())
	if testCopyPort() != 0 {
		t.Fatal("not the office's own port")
	}
	answers := map[bool][]string{}
	for _, flag := range []bool{false, true} {
		t.Run(map[bool]string{false: "without", true: "with"}[flag], func(t *testing.T) {
			testSetupFlag(t, flag)
			d := newTestDeck(t)
			hostedByTheMacApp(d)
			shortAskWait(t)
			session, _ := ownLinkSession(t, d)
			if testSetupOn() || d.isWindowPage(sessionRequest("POST", "/setup/office", session)) {
				t.Errorf("flag %v: the real office took its link's session for the window", flag)
			}
			answers[flag] = windowProbes(t, d, session)
			// A real ask, too: the link's Setup can't answer it.
			_, asked := askFromTerminal(t, d, askTool, "/work")
			if shown := shownAsks(t, d); len(shown) == 1 {
				w := answerAsk(t, d, session, shown[0]["id"].(string), asked["code"].(string), "allow")
				answers[flag] = append(answers[flag], "the ask's Allow → "+http.StatusText(w.Code)+" "+strings.TrimSpace(w.Body.String()))
			} else {
				t.Errorf("flag %v: the ask isn't shown: %v", flag, shown)
			}
			for _, said := range answers[flag] {
				t.Logf("real office, flag %v: %s", flag, said)
				if !strings.Contains(said, "Forbidden ") {
					t.Errorf("real office, flag %v: %s, want 403", flag, said)
				}
			}
			if made := officeTokensMade(d); made != 0 {
				t.Errorf("real office, flag %v: %d office link(s) made for a browser", flag, made)
			}
			if state := setupStateOf(t, withSession(t, d, session, "GET", "/setup/state", "")); state["testSetup"] != nil || state["windowOnly"] == nil {
				t.Errorf("real office, flag %v: the page says %v / %v", flag, state["testSetup"], state["windowOnly"])
			}
			// The app's own Settings window still opens the office's window, as ever: 204, the bridge asked, no link
			// (RT126TESTCOPY-SETUP O4).
			app := &fixtureHost{answer: bridgeAnswer{OK: true}}
			d.mu.Lock()
			d.mac.host = app
			d.mu.Unlock()
			if w := withSession(t, d, windowSession(d), "POST", "/setup/office", ""); w.Code != http.StatusNoContent || !app.sawAction("office") ||
				officeTokensMade(d) != 0 {
				t.Errorf("real office, flag %v: the app's window opening the office: %d %q, bridge asked %v", flag, w.Code, w.Body, app.all)
			}
		})
	}
	if strings.Join(answers[true], "\n") != strings.Join(answers[false], "\n") {
		t.Errorf("the flag changed the real office:\n%s\nwithout it:\n%s", answers[true], answers[false])
	}
}

// A test copy without the flag: its own link's session is a browser beside the window, as before.
func TestATestCopyWithoutTheFlagKeepsItsSetupInABrowserLooking(t *testing.T) {
	onMarkedPort(t, 7799)
	testSetupFlag(t, false)
	d := newTestDeck(t)
	hostedByTheMacApp(d)
	session, _ := ownLinkSession(t, d)
	for _, said := range windowProbes(t, d, session) {
		if !strings.Contains(said, "Forbidden ") {
			t.Errorf("a test copy without the flag: %s, want 403", said)
		}
	}
	if made := officeTokensMade(d); made != 0 {
		t.Errorf("%d office link(s) made", made)
	}
}

// A test copy with the flag: its own link's session passes every window-only gate, answers a terminal's ask, reaches
// Hire on, the accounts, hiring, the fires, and gets the office's link for a browser. Another link, another session
// and the same link again stay a browser's, and the copy's own refusals stay.
func TestATestCopysOwnLinkActsAsItsSettingsWindowUnderTheFlag(t *testing.T) {
	onMarkedPort(t, 7799)
	testSetupFlag(t, true)
	d := newTestDeck(t)
	hostedByTheMacApp(d)
	shortAskWait(t)
	own, token := ownLinkSession(t, d)
	later, _ := handOverToken(t, d, linkToken(t, d.shellSetupLink("")))
	other := browserSession(d)
	if later == "" {
		t.Fatal("a later link opened nothing")
	}

	// Every route of the window-only class lets the own session by, and keeps the others out.
	passed := 0
	for _, route := range pageRoutes() {
		method, path := route[0], route[1]
		if !pageNeedsTheWindow(method, path) {
			continue
		}
		if why := d.windowOnlyRefusal(sessionRequest(method, path, own), callerPage); why != "" {
			t.Errorf("%s %s: the copy's own Setup is refused: %q", method, path, why)
		}
		for name, session := range map[string]string{"a later link": later, "another browser": other} {
			if why := d.windowOnlyRefusal(sessionRequest(method, path, session), callerPage); why == "" {
				t.Errorf("%s %s: %s passes as the window", method, path, name)
			}
		}
		passed++
	}
	t.Logf("the copy's own Setup passes %d window-only routes", passed)

	// Every probe answers the own session from its handler, never the window's 403; the others get the 403 still.
	for _, said := range windowProbes(t, d, own) {
		t.Logf("own link: %s", said)
		if strings.Contains(said, strictChangeWords) || strings.Contains(said, strictReadWords) || strings.Contains(said, "not in a browser") {
			t.Errorf("own link: %s", said)
		}
	}
	for name, session := range map[string]string{"a later link": later, "another browser": other} {
		for _, said := range windowProbes(t, d, session) {
			if !strings.Contains(said, "Forbidden ") {
				t.Errorf("%s: %s, want 403", name, said)
			}
		}
	}

	// It confirms an account and puts Hire on it (the copy's folders, as setup's own rows do).
	work := claudeFolder(t, filepath.Join(homeDir, ".claude-ada"), ".claude.json")
	if w := withSession(t, d, own, "POST", "/setup/claude-accounts", `{"profiles":[{"name":"ada","dir":"`+work+`"}]}`); w.Code != http.StatusOK {
		t.Fatalf("confirm the account: %d %s", w.Code, w.Body)
	}
	if w := withSession(t, d, own, "POST", "/setup/hire-account?account=ada", ""); w.Code != http.StatusNoContent {
		t.Fatalf("Hire on: %d %s", w.Code, w.Body)
	}
	d.mu.Lock()
	hireOn := d.config.HireAccount
	d.mu.Unlock()
	if hireOn != "ada" {
		t.Errorf("Hire on is %q", hireOn)
	}
	// The copy's own refusals stay: Hire on the default account is the copy's to refuse at the hire.
	if err := testCopyRefusal(testCopyPort(), "claude", ""); err == nil {
		t.Error("the test copy would hire on the default account")
	}

	// A terminal's ask (smolcorp gm login's Allow) is answered there, and only there.
	code, asked := askFromTerminal(t, d, askTool, "/work")
	ticket, _ := asked["ticket"].(string)
	shown := shownAsks(t, d)
	if code != http.StatusOK || len(shown) != 1 {
		t.Fatalf("the ask: %d %v, shown %v", code, asked, shown)
	}
	id, _ := shown[0]["id"].(string)
	for name, session := range map[string]string{"a later link": later, "another browser": other} {
		if w := answerAsk(t, d, session, id, asked["code"].(string), "allow"); w.Code != http.StatusForbidden {
			t.Errorf("%s answered the ask: %d %s", name, w.Code, w.Body)
		}
	}
	if w := answerAsk(t, d, own, id, asked["code"].(string), "allow"); w.Code != http.StatusOK {
		t.Fatalf("the own Setup's Allow: %d %s", w.Code, w.Body)
	}
	if code, said := waitFromTerminal(t, d, ticket); code != http.StatusOK || said["state"] != "allowed" {
		t.Errorf("after the Allow: %d %v", code, said["state"])
	}

	// It says what it is at its top; the others are told they only look; no key is in either.
	d.mu.Lock()
	windowKey, browserKey := d.access.WindowKey, d.access.BrowserKey
	d.mu.Unlock()
	ownState := withSession(t, d, own, "GET", "/setup/state", "")
	if state := setupStateOf(t, ownState); state["testSetup"] != testSetupLine || state["windowOnly"] != nil {
		t.Errorf("the own Setup says %v / %v", state["testSetup"], state["windowOnly"])
	}
	otherState := withSession(t, d, other, "GET", "/setup/state", "")
	if state := setupStateOf(t, otherState); state["testSetup"] != nil || state["windowOnly"] == nil {
		t.Errorf("another browser is told %v / %v", state["testSetup"], state["windowOnly"])
	}
	if state := setupStateOf(t, withSession(t, d, windowSession(d), "GET", "/setup/state", "")); state["testSetup"] != nil {
		t.Errorf("the app's own window session is told %v", state["testSetup"])
	}
	for _, body := range []string{ownState.Body.String(), otherState.Body.String()} {
		if strings.Contains(body, windowKey) || strings.Contains(body, browserKey) || strings.Contains(body, token) {
			t.Error("a key or the link's token is in Setup's state")
		}
	}

	// The office: a link for a browser, good once, with no key in it; the app's real window session gets none.
	if w := withSession(t, d, windowSession(d), "POST", "/setup/office", ""); strings.Contains(w.Body.String(), "link") {
		t.Errorf("the app's own window session was handed a link: %d %s", w.Code, w.Body)
	}
	before := officeTokensMade(d)
	w := withSession(t, d, own, "POST", "/setup/office", "")
	var answer struct{ Link string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &answer) != nil || !strings.Contains(answer.Link, "/office?o=") ||
		strings.Contains(w.Body.String(), windowKey) || strings.Contains(w.Body.String(), browserKey) {
		t.Fatalf("the office from the own Setup: %d %s", w.Code, w.Body)
	}
	if made := officeTokensMade(d) - before; made != 1 {
		t.Errorf("%d office links made, want 1", made)
	}

	// The same link again ends the session it opened, as any link used twice does: it stands for the window no more.
	if again, w := handOverToken(t, d, token); again != "" || w.Code != http.StatusConflict {
		t.Errorf("the own link again: %d %s", w.Code, w.Body)
	}
	if d.isWindowPage(sessionRequest("POST", "/setup/office", own)) {
		t.Error("the own session outlived its link's second use")
	}
}

// The office from the copy's own Setup is the office in a browser: its send, /talk/photo included, goes the real
// way, while what only the app's own window does stays refused to it (officeInABrowser).
func TestATestCopysOwnSetupSendsAPictureThroughTheOffice(t *testing.T) {
	onMarkedPort(t, 7799)
	testSetupFlag(t, true)
	turnOn(t, &photoOn)
	d, _ := stageDeck(t)
	hostedByTheMacApp(d)
	own, _ := ownLinkSession(t, d)
	w := withSession(t, d, own, "POST", "/setup/office", "")
	var answer struct{ Link string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &answer) != nil {
		t.Fatalf("the office's link: %d %s", w.Code, w.Body)
	}
	link, err := url.Parse(answer.Link)
	if err != nil {
		t.Fatal(err)
	}
	opened := serve(t, d, call{method: "GET", target: link.RequestURI(), host: link.Host, from: thisComputer})
	to, _ := url.Parse(opened.Header().Get("Location"))
	key := to.Query().Get("t")
	d.mu.Lock()
	browserKey := d.access.BrowserKey
	d.mu.Unlock()
	if opened.Code != http.StatusSeeOther || key != browserKey || !to.Query().Has(ownWindowMark) {
		t.Fatalf("opening the link: %d to %q", opened.Code, opened.Header().Get("Location"))
	}
	if again := serve(t, d, call{method: "GET", target: link.RequestURI(), host: link.Host, from: thisComputer}); again.Code == http.StatusSeeOther {
		t.Error("the office's link worked twice")
	}

	send := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(testPNG(t)))
		r.Host, r.RemoteAddr = link.Host, thisComputer
		r.Header.Set(hookKeyHeader, key)
		r.Header.Set("Content-Type", "image/png")
		w := httptest.NewRecorder()
		(&router{deck: d}).ServeHTTP(w, r)
		return w
	}
	// Let in as the office's own send: the picture reaches staging, where the copy's own keep-away answers for a
	// desk that isn't one of its tmux hires (s1 is a launcher's tab), as it does for the window's.
	if w := send("/talk/photo?session=s1"); w.Code != http.StatusConflict || strings.TrimSpace(w.Body.String()) != testCopyKeepsTerminal {
		t.Errorf("the picture to a tab not the copy's own: %d %s", w.Code, w.Body)
	}
	unkeyed := httptest.NewRequest(http.MethodPost, "/talk/photo?session=s1", bytes.NewReader(testPNG(t)))
	unkeyed.Host, unkeyed.RemoteAddr = link.Host, thisComputer
	refused := httptest.NewRecorder()
	(&router{deck: d}).ServeHTTP(refused, unkeyed)
	if refused.Code != http.StatusUnauthorized {
		t.Errorf("the picture without the office's key: %d", refused.Code)
	}
	// With the keep-away out of the way (the office's own port), the same key stages it, the office's whole path.
	onDefaultPort(t)
	staged := send("/talk/photo?session=s1")
	var photo map[string]any
	if staged.Code != http.StatusOK || json.Unmarshal(staged.Body.Bytes(), &photo) != nil || !stagedID.MatchString(fmt.Sprint(photo["photo"])) {
		t.Fatalf("the picture from the office: %d %s", staged.Code, staged.Body)
	}
	if kept := photosOf(t, d, "s1"); len(kept) != 1 {
		t.Errorf("kept %v", kept)
	}
	// What only the app's window does stays its own: a hire's window, from the office in a browser.
	if w := send("/hire/window?session=s1"); w.Code != http.StatusForbidden || strings.TrimSpace(w.Body.String()) != officeWindowOnly {
		t.Errorf("a hire's window from the office in a browser: %d %s", w.Code, w.Body)
	}
}

// A hire never inherits the flag, in a test copy or the office's own.
func TestAHireNeverInheritsTheTestSetupFlag(t *testing.T) {
	for _, port := range []int{portFromEnvironment(""), 7799} {
		onPort(t, port)
		for _, variable := range hireEnvironmentOf([]string{"PATH=/usr/bin", testSetupVariable + "=1"}) {
			if strings.HasPrefix(variable, testSetupVariable+"=") {
				t.Errorf("port %d: a hire is given %s", port, variable)
			}
		}
	}
}

// RT126TESTCOPY-SETUP N3: Setup's Open the office, run in node on setup.html's own handler. The window's 204 keeps its
// words; a test copy's own Setup, handed the office's link (200 {link}), says the link is ready and shows it as a link,
// never that a window opened; any other link, or none, is not shown, and the line says it couldn't read one (R1 O2).
// Without node the test is skipped.
func TestSetupsOpenTheOfficeSaysWhenItWasHandedALink(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed: setup.html's office button can't be run")
	}
	data, err := os.ReadFile(filepath.Join("..", "Resources", "web", "setup.html"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	start := strings.Index(page, "  $('start-office').onclick = async (e) => {")
	helper := strings.Index(page[max(start, 0):], "  function officeOpened(button) {")
	if start < 0 || helper < 0 {
		t.Fatal("setup.html has no office button handler")
	}
	end := strings.Index(page[start+helper:], "\n  }\n")
	if end < 0 {
		t.Fatal("setup.html's officeOpened doesn't end")
	}
	script := `
const kids = (e) => e.children.map((k) => typeof k === 'string' ? k : '<a href="' + k.href + '">' + k.textContent + '</a>').join('');
const document = { createElement: (tag) => {
  const e = { tag, hidden: false, children: [], attrs: {}, setAttribute(k, v) { this.attrs[k] = v; },
    matches(selector) { return selector === '.office-opened' && this.className === 'office-opened'; },
    replaceChildren(...children) { this.children = children; } };
  Object.defineProperty(e, 'textContent', { get() { return this.children.map((k) => typeof k === 'string' ? k : k.textContent).join(''); },
    set(text) { this.children = [String(text)]; } });
  return e;
} };
const button = { textContent: 'Open the office', disabled: false, nextElementSibling: null, after(e) { this.nextElementSibling = e; } };
const holder = {};
const $ = (id) => { if (id !== 'start-office') throw new Error('asked for ' + id); return holder; };
const onMac = () => true, setupHeaders = () => ({}), location = { origin: 'http://127.0.0.1:7799' };
const startSaids = [];
const startSaid = (text) => startSaids.push(text);
const setTimeout = (fn, ms) => { if (ms === 2500) fn(); return ms; }, clearTimeout = () => {};
let answer;
const fetch = async (path, init) => {
  if (path !== '/setup/office' || init.method !== 'POST') throw new Error('fetched ' + path);
  return answer;
};
` + page[start:start+helper+end+4] + `
const press = async (status, body) => {
  answer = { status, ok: status >= 200 && status < 300, json: async () => { if (body === undefined) throw new Error('no body'); return body; },
    text: async () => '' };
  await holder.onclick({ currentTarget: button });
  const said = button.nextElementSibling;
  return { said: kids(said), hidden: said.hidden, button: button.textContent, disabled: button.disabled };
};
(async () => console.log(JSON.stringify([
  await press(204),
  await press(200, { link: 'http://localhost:7799/office?o=Ab-c_1' }),
  await press(204),
  await press(200, { link: 'javascript:alert(1)' }),
  await press(200),
  startSaids,
])))();`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	var got []any
	if err := json.Unmarshal(out, &got); err != nil || len(got) != 6 {
		t.Fatalf("node said %s", out)
	}
	window := map[string]any{"said": "The office opened in its own window.", "hidden": false, "button": "Open the office", "disabled": false}
	ready := map[string]any{"said": `The office's link is ready: <a href="http://localhost:7799/office?o=Ab-c_1">http://localhost:7799/office?o=Ab-c_1</a>`,
		"hidden": false, "button": "Open the office", "disabled": false}
	// A 200 whose link has another shape, or none, opened nothing: never the window's words (RT126TESTCOPY-SETUPR1 O2).
	unread := map[string]any{"said": "Couldn't read the office's link.", "hidden": false, "button": "Open the office", "disabled": false}
	for i, want := range []any{window, ready, window, unread, unread, []any{}} {
		if fmt.Sprint(got[i]) != fmt.Sprint(want) {
			t.Errorf("press %d: got %v, want %v", i+1, got[i], want)
		}
	}
}

// RT126TESTCOPY-SETUPR1 O1: the office's ⚙︎ in a Mac test copy. The app shows no Settings window there
// (TestCopy.mayComeForward) yet would answer the bridge's settings with yes, a 204 with nothing open. So the copy
// answers 409 with its sentence, asks the app nothing, and the office, given anything but 204 or 502, opens its own
// settings sheet (deck.html's openSettings). On the office's own port the ⚙︎ still asks the app, with either key.
func TestATestCopysOfficeCogOpensTheOfficesOwnSettings(t *testing.T) {
	testSetupFlag(t, true)
	d := newTestDeck(t)
	fake := &fakeHost{answer: bridgeAnswer{OK: true}}
	d.mu.Lock()
	d.mac.host = fake
	windowKey, browserKey := d.access.WindowKey, d.access.BrowserKey
	d.mu.Unlock()
	gear := func(port int, key string) *httptest.ResponseRecorder {
		return serve(t, d, call{method: "POST", target: "/act?action=settings&t=" + key, host: fmt.Sprintf("localhost:%d", port), from: thisComputer})
	}
	asked := func() int {
		n := 0
		for _, a := range fake.asked {
			if a.Action == "settings" {
				n++
			}
		}
		return n
	}

	onDefaultPort(t)
	for _, key := range []string{windowKey, browserKey} {
		before := asked()
		if w := gear(portFromEnvironment(""), key); w.Code != http.StatusNoContent || asked() != before+1 {
			t.Errorf("the office's own ⚙︎: %d %q, the app asked %d times", w.Code, w.Body, asked()-before)
		}
	}

	onMarkedPort(t, 7799)
	before := asked()
	for name, key := range map[string]string{"the window's key": windowKey, "the office in a browser": browserKey} {
		w := gear(7799, key)
		if w.Code != http.StatusConflict || strings.TrimSpace(w.Body.String()) != testCopyKeepsSettingsWindow {
			t.Errorf("a test copy's ⚙︎, %s: %d %q; want 409 %q", name, w.Code, w.Body, testCopyKeepsSettingsWindow)
		}
	}
	if asked() != before {
		t.Errorf("a test copy's ⚙︎ asked the app for its Settings window %d times", asked()-before)
	}

	// The office reads anything but 204 (opened) or 502 (couldn't) as "open your own": its settings sheet.
	data, err := os.ReadFile(filepath.Join("..", "Resources", "web", "deck.html"))
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	i := strings.Index(page, "    async settings() {")
	j := strings.Index(page[max(i, 0):], "\n    },\n")
	if i < 0 || j < 0 {
		t.Fatal("deck.html has no ⚙︎ handler")
	}
	handler := page[i : i+j]
	if strings.Count(handler, "return") != 2 || !strings.Contains(handler, "res.status === 204) return;") ||
		!strings.Contains(handler, "res.status === 502) return flash(") || !strings.HasSuffix(handler, "      openSettings();") {
		t.Errorf("the office's ⚙︎ no longer falls to its own settings on a 409: %s", handler)
	}
}
