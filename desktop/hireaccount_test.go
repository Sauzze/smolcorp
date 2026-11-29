package desktop

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
)

// Hire on (Settings › Hires and roles): the Claude account the office's hires go on with more than one. Who may
// choose it, and the page's select. What a hire does with it is hireaccount_office_test.go's.

// Only the page chooses Hire on: never a tool, the GM, a hire, nobody, an MCP key, a night job or a phone, and
// a browser's Setup beside Smolcorp's own window only looks (the window-only class, as every change of the page's).
func TestOnlyThePageChoosesHireOn(t *testing.T) {
	d := newTestDeck(t)
	gm, hireKey := withGMAndAHire(t, d)
	claudeFolder(t, filepath.Join(homeDir, ".claude-work"), ".claude.json")
	d.mu.Lock()
	d.config.ClaudeProfiles = []claudeProfile{{Name: "work", Dir: "~/.claude-work"}}
	d.mu.Unlock()
	kept := func() string { d.mu.Lock(); defer d.mu.Unlock(); return d.config.HireAccount }
	for _, method := range []string{"GET", "POST"} {
		for _, who := range allCallers {
			if got := routeAllows(who, method, "/setup/hire-account"); got != (who == callerPage) {
				t.Errorf("%s: routeAllows(%s) = %v", method, who.name(), got)
			}
			if who == callerPage {
				continue
			}
			c := asCaller(who, gm, hireKey)
			c.method, c.target, c.host, c.from = method, "/setup/hire-account?account=work", "localhost:7710", thisComputer
			if method == "POST" {
				c.headers = mergeHeaders(c.headers, map[string]string{setupHeader: "1"})
			}
			want := map[caller]int{callerNobody: 401}[who]
			if want == 0 {
				want = 403
			}
			if w := serve(t, d, c); w.Code != want || kept() != "" {
				t.Errorf("%s as %s: %d %s, Hire on %q; want %d and nothing kept", method, who.name(), w.Code, w.Body, kept(), want)
			}
		}
		for _, a := range []actor{mcpActor("claude-desktop"), nightActor("n1"), actorGM, actorHire, actorTool} {
			if v := d.decide(a, action{route: &routeAsk{method: method, path: "/setup/hire-account"}}); v.allowed() {
				t.Errorf("%s: %s may use Hire on", method, a)
			}
		}
	}
	for _, route := range everyPhoneRoute {
		if strings.HasPrefix(route[1], "/setup/hire-account") {
			t.Errorf("Hire on is a phone route: %v", route)
		}
	}
	// A paired phone, with its own key, from the Wi-Fi: Setup isn't there.
	phone := pair(t, d)
	if w := serve(t, d, call{method: "POST", target: "/setup/hire-account?account=work&t=" + phone, host: deckOnWiFi, from: aPhone,
		withoutSetupKey: true, headers: map[string]string{setupHeader: "1", "User-Agent": iPhone}}); w.Code < 400 || kept() != "" {
		t.Errorf("a phone: %d %s, Hire on %q", w.Code, w.Body, kept())
	}
	// A browser's Setup beside Smolcorp's own Settings window looks, and changes nothing.
	if !pageNeedsTheWindow("POST", "/setup/hire-account") || pageNeedsTheWindow("GET", "/setup/hire-account") {
		t.Error("Hire on isn't a change of the window-only class")
	}

	// The page: an account setup lists, kept and read back, and in config.json; then Ask each time again.
	hireOnAnswer := func() string {
		code, text := pageCall(t, d, "GET", "/setup/hire-account")
		var answer struct{ Account *string }
		if code != http.StatusOK || json.Unmarshal([]byte(text), &answer) != nil || answer.Account == nil {
			t.Fatalf("GET: %d %s", code, text)
		}
		return *answer.Account
	}
	if got := hireOnAnswer(); got != "" {
		t.Errorf("none chosen yet: %q", got)
	}
	if code, text := pageCall(t, d, "POST", "/setup/hire-account?account=work"); code != http.StatusNoContent || kept() != "work" ||
		hireOnAnswer() != "work" || loadConfig().HireAccount != "work" {
		t.Errorf("work: %d %q, Hire on %q, in the file %q", code, text, kept(), loadConfig().HireAccount)
	}
	if code, text := pageCall(t, d, "POST", "/setup/hire-account?account=nobody"); code != http.StatusNotFound ||
		text != "There's no Claude account called nobody. Pick one of: default, work." || kept() != "work" {
		t.Errorf("an account that isn't there: %d %q, Hire on %q", code, text, kept())
	}
	if code, _ := pageCall(t, d, "POST", "/setup/hire-account?account="); code != http.StatusNoContent || kept() != "" || hireOnAnswer() != "" {
		t.Errorf("Ask each time: %d, Hire on %q", code, kept())
	}
	// It isn't a security setting: choosing it leaves config.json's sealed part as it was.
	d.mu.Lock()
	before := configSecurityPart(d.config)
	d.mu.Unlock()
	pageCall(t, d, "POST", "/setup/hire-account?account=default")
	d.mu.Lock()
	after := configSecurityPart(d.config)
	d.mu.Unlock()
	if string(before) != string(after) || strings.Contains(string(after), "hireAccount") {
		t.Errorf("the sealed part moved: %s → %s", before, after)
	}
}

// An account taken off in General › Claude accounts takes Hire on with it: the office's hires ask again. The default
// account is always there, and stays chosen.
func TestRemovingTheHireOnAccountAsksEachTimeAgain(t *testing.T) {
	d := newTestDeck(t)
	claudeFolder(t, filepath.Join(homeDir, ".claude-work"), ".claude.json")
	claudeFolder(t, filepath.Join(homeDir, ".claude-test"), ".claude.json")
	save := func(names ...string) {
		t.Helper()
		profiles := []string{}
		for _, name := range names {
			profiles = append(profiles, `{"name":"`+name+`","dir":"~/.claude-`+name+`"}`)
		}
		w := serve(t, d, call{method: "POST", target: "/setup/claude-accounts", host: "localhost:7710", from: thisComputer,
			body: `{"profiles":[` + strings.Join(profiles, ",") + `]}`, headers: map[string]string{setupHeader: "1"}})
		if w.Code != http.StatusOK {
			t.Fatalf("saving %v: %d %s", names, w.Code, w.Body)
		}
	}
	kept := func() string { d.mu.Lock(); defer d.mu.Unlock(); return d.config.HireAccount }
	save("work", "test")
	pageCall(t, d, "POST", "/setup/hire-account?account=work")
	if save("test", "work"); kept() != "work" {
		t.Errorf("the list saved again with work in it: Hire on %q", kept())
	}
	if save("test"); kept() != "" || loadConfig().HireAccount != "" {
		t.Errorf("work taken off: Hire on %q", kept())
	}
	pageCall(t, d, "POST", "/setup/hire-account?account=default")
	if save(); kept() != claudeDefaultName {
		t.Errorf("every other account taken off: Hire on %q, want the default kept", kept())
	}
}

// Settings › Hires and roles has Hire on beside the folder for hires: Ask each time first, then each account by
// name, shown with two accounts or more, saved through its route, with its one-line help.
func TestHireOnIsASelectInHiresAndRoles(t *testing.T) {
	page := setupPageText(t)
	row := between(t, page, `<div class="step" id="step-hire-account"`, `<div class="step" id="step-hiring"`)
	for _, want := range []string{`<div class="title">Hire on</div>`, `<select id="hire-account" aria-label="The Claude account the office's hires go on">`,
		`<div class="detail">Used when you hire from the office or a paired phone. Settings' own Hire asks every time.</div>`, `id="hire-account-saved" role="status"`,
		`id="hire-account-problem" role="alert" hidden`, `data-search="Hire on"`} {
		if !strings.Contains(row, want) {
			t.Errorf("Hire on's row has no %s:\n%s", want, row)
		}
	}
	// Beside the folder for hires: right after its row, in Hires and roles' Hiring box.
	if folder, on := strings.Index(page, `id="step-hire-folder"`), strings.Index(page, `id="step-hire-account"`); folder < 0 || on < folder ||
		strings.Count(page[folder:on], `<div class="step"`) != 1 {
		t.Error("Hire on isn't the row after the folder for hires")
	}
	script := between(t, page, "  let hireAccountKept;", "  $('hire-account').onchange")
	for _, want := range []string{"new Option('Ask each time', ''), ...names.map((name) => new Option(name, name))",
		"$('step-hire-account').hidden = profiles.length < 2 ||", "fetch('/setup/hire-account'"} {
		if !strings.Contains(script, want) {
			t.Errorf("Hire on's script has no %s", want)
		}
	}
	change := between(t, page, "  $('hire-account').onchange", "  };")
	if !strings.Contains(change, "post(`/setup/hire-account?account=${encodeURIComponent(chosen)}`)") {
		t.Errorf("Hire on isn't saved through its route:\n%s", change)
	}
	// Drawn with the accounts, at every refresh; asked again once the accounts are saved (one taken off takes it along).
	if !strings.Contains(page, "    renderAccounts();\n    renderHireAccount();\n") || !strings.Contains(page, "      hireAccountKept = undefined;\n") {
		t.Error("Hire on isn't drawn with the accounts, or isn't asked again once they're saved")
	}
}

// setupPageText is setup.html as the core serves it.
func setupPageText(t *testing.T) string {
	t.Helper()
	d := newTestDeck(t)
	return serve(t, d, call{method: "GET", target: "/setup", host: "localhost:7710", from: thisComputer}).Body.String()
}

// between is page from the first from up to the next to after it.
func between(t *testing.T, page, from, to string) string {
	t.Helper()
	start := strings.Index(page, from)
	if start < 0 {
		t.Fatalf("no %q in the page", from)
	}
	end := strings.Index(page[start+len(from):], to)
	if end < 0 {
		t.Fatalf("no %q after %q in the page", to, from)
	}
	return page[start : start+len(from)+end]
}

// The cold review's P2: while the records' key can't be read, a change to Hire on would be "saved" and then come back
// at the restart. It's refused, as every setting that isn't plain is, and nothing moves, in memory or after the restart.
func TestHireOnIsRefusedWhileTheKeyIsUnreadable(t *testing.T) {
	d, mac, _, _ := macDeck(t)
	work := claudeFolder(t, filepath.Join(homeDir, ".claude-work"), ".claude.json")
	d.mu.Lock()
	d.config.ClaudeProfiles = []claudeProfile{{Name: "work", Dir: work}}
	d.config.HireAccount = "work"
	d.config.save()
	d.mu.Unlock()
	mac.recordLook = "unreadable"
	held := restart(t)
	if !recordsHeldOnly() {
		t.Fatalf("not held: %q", recordsState())
	}
	kept := func(d *Deck) string { d.mu.Lock(); defer d.mu.Unlock(); return d.config.HireAccount }
	if got := kept(held); got != "work" {
		t.Fatalf("the held run has Hire on %q", got)
	}
	for _, target := range []string{"/setup/hire-account?account=", "/setup/hire-account?account=default"} {
		if code, _, body := fromPage(t, held, http.MethodPost, target, nil); code != http.StatusConflict || body != recordsHeldAnswer || kept(held) != "work" {
			t.Errorf("%s while held: %d %q, Hire on %q; want 409 %q and work kept", target, code, body, kept(held), recordsHeldAnswer)
		}
	}
	// What the file holds already isn't a change: taken.
	if code, _, body := fromPage(t, held, http.MethodPost, "/setup/hire-account?account=work", nil); code != http.StatusNoContent {
		t.Errorf("work again while held: %d %q", code, body)
	}
	mac.recordLook = ""
	if got := kept(restart(t)); got != "work" {
		t.Errorf("after the unlocked restart Hire on is %q", got)
	}
}
