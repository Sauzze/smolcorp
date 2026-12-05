package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// "Remember this General Manager" (gmremember.go, RMB-CORE): every row with a fake store and a fake reader of the
// asker; no real store, no real reader, nothing written to the owner's.

// fakeRememberStore stands in for the system's store: in memory, never a file, and told to fail when a row asks.
type fakeRememberStore struct {
	mu                           sync.Mutex
	kept                         *rememberGrant
	readErr, writeErr, removeErr error
	writes, removes              int
	// beforeWrite, when set, runs once at the next write's start, before it's taken: a store slow to write.
	beforeWrite func()
}

func (f *fakeRememberStore) read() (*rememberGrant, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.readErr != nil || f.kept == nil {
		return nil, f.readErr
	}
	g := *f.kept
	g.Argv = slices.Clone(g.Argv)
	return &g, nil
}

func (f *fakeRememberStore) write(g rememberGrant) error {
	f.mu.Lock()
	wait := f.beforeWrite
	f.beforeWrite = nil
	f.mu.Unlock()
	if wait != nil {
		wait()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.writes++
	if f.writeErr != nil {
		return f.writeErr
	}
	g.Argv = slices.Clone(g.Argv)
	f.kept = &g
	return nil
}

func (f *fakeRememberStore) remove() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removes++
	if f.removeErr != nil {
		return f.removeErr
	}
	f.kept = nil
	return nil
}

// grant is what the store holds now, nil for nothing.
func (f *fakeRememberStore) grant() *rememberGrant {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.kept == nil {
		return nil
	}
	g := *f.kept
	g.Argv = slices.Clone(g.Argv)
	return &g
}

// counts is how many writes and removes the store was asked.
func (f *fakeRememberStore) counts() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes, f.removes
}

func (f *fakeRememberStore) set(change func(*fakeRememberStore)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	change(f)
}

// rmbID is the conversation the remembered General Manager goes on with: a made-up id in a conversation's shape.
const rmbID = "3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b"

// rmbFacts is what the system reads of the owner's own `smolcorp gm login -- claude --resume <id> --model opus`.
func rmbFacts() askerFacts {
	return askerFacts{read: true, argv: []string{"claude", "--resume", rmbID, "--model", "opus"}, folder: "/work/wonder",
		configDir: "/work/claude-ada", cli: "smolcorp, a made-up team's", sandbox: sandboxOutside, parents: parentsNoDesk}
}

// claimsQuery is the ask of a terminal that says of itself what the system read of it.
func claimsQuery(f askerFacts) url.Values {
	q := url.Values{"kind": {askGM}, "folder": {f.folder}, "argv": f.argv, "configDir": {f.configDir}}
	if id, ok := resumeOf(f.argv); ok {
		q.Set("resume", id)
	}
	return q
}

// rmbRig is a deck under a stand-in Mac app with "by hand" on, the fake store, and a fake reader that reads facts.
// login is the process asking, as macOS reads it on a Mac (loginOnAMac): the GM's root once allowed, whose
// descendants alone are handed the token there (gmhandover.go); gmTree's 100, or none for a login that couldn't be told.
// The reader reads facts of the login's own process (its pid and run), unless facts name another holder.
type rmbRig struct {
	t     *testing.T
	d     *Deck
	store *fakeRememberStore
	facts askerFacts
	login gmRoot
}

func newRememberRig(t *testing.T) *rmbRig {
	t.Helper()
	isolate(t)
	withMac(t)
	r := &rmbRig{t: t, store: &fakeRememberStore{}, facts: rmbFacts(), login: gmRoot{pid: 100, started: 1_000}}
	loginOnAMac(t, &r.login)
	savedStore, savedFacts, savedClock := rememberStoreFor, askerFactsOf, rememberClock
	t.Cleanup(func() { rememberStoreFor, askerFactsOf, rememberClock = savedStore, savedFacts, savedClock })
	rememberStoreFor = func(hostBridge) rememberStore { return r.store }
	askerFactsOf = func(_ *http.Request, asker askAsker) askerFacts {
		f := r.facts
		if f.pid == 0 {
			f.pid, f.run = asker.login.pid, asker.login.run
		}
		return f
	}
	shortAskWait(t)
	noDeskStartsChecked(t)
	r.start()
	if code, _, body := fromPage(t, r.d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	return r
}

// noDeskStartsChecked has the row start with no desk's start checked by this core (checked.desks, which other rows'
// desks may have left), and puts back what was there after it: the database rule reads it (gmremember.go).
func noDeskStartsChecked(t *testing.T) {
	checked.Lock()
	saved := maps.Clone(checked.desks)
	clear(checked.desks)
	checked.Unlock()
	t.Cleanup(func() {
		checked.Lock()
		checked.desks = saved
		checked.Unlock()
	})
}

func (r *rmbRig) start() {
	r.d = startDeck(r.t)
	r.d.summaryProviders.set(map[summaryProvider]providerState{})
}

// restart is Smolcorp quit and opened again, with the same store and folders.
func (r *rmbRig) restart() {
	stopDecksOf(r.t)
	r.start()
}

// fresh is what a new run knows of a GM started by hand, without a restart: nothing, no let-in yet, no ask waiting.
func (r *rmbRig) fresh() {
	r.d.mu.Lock()
	r.d.gmHand = gmByHandState{}
	r.d.mu.Unlock()
	r.d.remember.mu.Lock()
	r.d.remember.autos = 0
	r.d.remember.mu.Unlock()
	r.d.asks.mu.Lock()
	r.d.asks.all = nil
	r.d.asks.mu.Unlock()
}

// ask is a General Manager's login with claims q (the read's own for nil): its status, and what it is told.
func (r *rmbRig) ask(q url.Values) (int, map[string]any) {
	if q == nil {
		q = claimsQuery(r.facts)
	}
	w := serve(r.t, r.d, call{method: http.MethodPost, target: terminalAskPath + "?" + q.Encode(), host: "localhost:7710", from: thisComputer,
		headers: map[string]string{setupHeader: "1"}})
	var said map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &said)
	return w.Code, said
}

// letIn is a login, and whether it came in without a click: told so, and its ticket takes a working GM token.
// Otherwise it waits for the owner, shown in the window.
func (r *rmbRig) letIn(q url.Values) (bool, string, map[string]any) {
	r.t.Helper()
	code, said := r.ask(q)
	if code != http.StatusOK {
		r.t.Fatalf("the login: %d %v", code, said)
	}
	if said["remembered"] != true {
		if r.shown(said) == nil {
			r.t.Fatalf("a login not let in isn't waiting for a click: %v", said)
		}
		return false, "", said
	}
	_, got := waitFromTerminal(r.t, r.d, said["ticket"].(string))
	token := loginsToken(r.t, r.d, got)
	if got["state"] != "allowed" || token == "" || !worksAsGM(r.d, token) {
		r.t.Fatalf("let in, but its ticket took %v", got)
	}
	return true, token, said
}

// shown is the ask the window shows for what its terminal was told, nil if none.
func (r *rmbRig) shown(said map[string]any) map[string]any {
	for _, ask := range shownAsks(r.t, r.d) {
		if ask["code"] == said["code"] {
			return ask
		}
	}
	return nil
}

// answer is the window's answer to that ask: answer=<query>.
func (r *rmbRig) answer(said map[string]any, query string) *httptest.ResponseRecorder {
	r.t.Helper()
	shown := r.shown(said)
	if shown == nil {
		r.t.Fatalf("the ask isn't shown: %v", said)
	}
	return answerAsk(r.t, r.d, r.windowNow(), shown["id"].(string), said["code"].(string), query)
}

// windowNow is a session of Smolcorp's own window, new: a page's requests make sessions, and the oldest go.
func (r *rmbRig) windowNow() string {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	return r.d.access.NewSetupSession()
}

// remember is a login allowed in the window with Remember ticked for days: the token its terminal takes.
func (r *rmbRig) remember(days string) string {
	r.t.Helper()
	_, said := r.ask(nil)
	if w := r.answer(said, "allow&remember="+days); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"remembered":true`) {
		r.t.Fatalf("Allow with Remember: %d %s", w.Code, w.Body)
	}
	_, got := waitFromTerminal(r.t, r.d, said["ticket"].(string))
	token := loginsToken(r.t, r.d, got)
	if token == "" || !worksAsGM(r.d, token) {
		r.t.Fatalf("the allowed login took %v", got)
	}
	return token
}

// remembered is Setup's manager row's remembered, as the window's page reads it: nil when it isn't there.
func (r *rmbRig) remembered() map[string]any {
	w := serve(r.t, r.d, call{method: http.MethodGet, target: "/setup/state", host: "localhost:7710", from: thisComputer})
	var state struct {
		Manager map[string]any `json:"manager"`
	}
	_ = json.Unmarshal(w.Body.Bytes(), &state)
	shown, _ := state.Manager["remembered"].(map[string]any)
	return shown
}

// noFileHolds fails the row if any file in the support or home folder holds the remembered command line or its
// conversation's id: the grant is the store's alone, never a file's.
func noFileHolds(t *testing.T, when string) {
	t.Helper()
	whole := []byte(strings.Join(rmbFacts().argv, " "))
	for _, root := range []string{supportDir, homeDir} {
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || !entry.Type().IsRegular() {
				return nil
			}
			data, _ := os.ReadFile(path)
			if bytes.Contains(data, []byte(rmbID)) || bytes.Contains(data, whole) || bytes.Contains(data, []byte(`"--model","opus"`)) {
				t.Errorf("%s: %s holds the remembered command or its conversation's id", when, path)
			}
			return nil
		})
	}
}

// forgetFromWindow is Forget in Setup in Smolcorp's own window.
func (r *rmbRig) forgetFromWindow() map[string]any {
	r.t.Helper()
	code, said, body := fromPage(r.t, r.d, http.MethodPost, "/setup/gm/remembered/forget", nil)
	if code != http.StatusOK {
		r.t.Fatalf("Forget: %d %s", code, body)
	}
	return said
}

// The whole of it: Allow with Remember keeps a grant in the store (no file), its fields the system's read; after a
// restart the same login comes in without a click, with a new token, its ticket alone; the office says so, the
// grant's lastUsed moves and its expiry doesn't, and Setup's manager row shows it.
func TestARememberedGeneralManagerComesBackWithoutAClick(t *testing.T) {
	r := newRememberRig(t)
	clock := time.Date(2026, 12, 3, 13, 40, 0, 0, time.UTC)
	rememberClock = func() time.Time { return clock }
	_, said := r.ask(nil)
	shown := r.shown(said)
	if shown["rememberable"] != true || shown["claimsDiffer"] != false || shown["rememberedRunning"] != false ||
		shown["command"] != "claude --resume "+rmbID+" --model opus" {
		t.Errorf("the window shows %v", shown)
	}
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusOK {
		t.Fatalf("Allow with Remember: %d %s", w.Code, w.Body)
	}
	_, got := waitFromTerminal(t, r.d, said["ticket"].(string))
	first := loginsToken(t, r.d, got)
	g := r.store.grant()
	f := rmbFacts()
	switch {
	case first == "" || !worksAsGM(r.d, first):
		t.Fatalf("the allowed login took %v", got)
	case g == nil:
		t.Fatal("nothing was kept")
	case g.V != 1 || g.ID == "" || len(g.Nonce) < 32 || !slices.Equal(g.Argv, f.argv) || g.Resume != rmbID || g.Folder != f.folder ||
		g.ConfigDir != f.configDir || g.CLI != f.cli || g.Created != clock.UnixMilli() ||
		g.Expires != clock.Add(30*24*time.Hour).UnixMilli() || g.Generation != 1 || g.LastUsed != 0:
		t.Errorf("the grant kept: %+v", *g)
	}
	r.d.mu.Lock()
	via := r.d.gmHand.viaGrant
	r.d.mu.Unlock()
	if via {
		t.Error("a GM allowed by a click is taken as let in through the grant")
	}
	if shown := r.remembered(); shown == nil || shown["remembered"] != true || shown["folder"] != f.folder ||
		shown["command"] != "claude --resume "+rmbID+" --model opus" || shown["until"] != float64(g.Expires) || shown["lastLetIn"] != float64(0) ||
		shown["pendingForget"] != false {
		t.Errorf("Setup's row shows %v", shown)
	}
	noFileHolds(t, "after Remember")

	r.restart()
	clock = clock.Add(time.Hour)
	in, second, said := r.letIn(nil)
	if !in || second == first || said["code"] == "" || said["ticket"] == "" {
		t.Fatalf("after a restart: let in %v, a new token %v (%v)", in, second != first, said)
	}
	r.d.mu.Lock()
	via = r.d.gmHand.viaGrant
	r.d.mu.Unlock()
	if !via {
		t.Error("the GM let in without a click isn't marked as let in through the grant")
	}
	if again := r.store.grant(); again == nil || again.LastUsed != clock.UnixMilli() || again.Expires != g.Expires || again.Generation != 1 {
		t.Errorf("after the let-in the store holds %+v (lastUsed moves, expires doesn't)", again)
	}
	var line *eventEntry
	for _, e := range r.d.events.snapshot() {
		if e.Kind == eventKindGMRemembered {
			line = &e
		}
	}
	if line == nil || line.Folder != f.folder || !strings.Contains(line.Detail, "came back in without a click") ||
		!strings.Contains(line.Detail, "claude --resume 3f2a…") || strings.Contains(line.Detail, rmbID) {
		t.Errorf("the office's line: %+v", line)
	}
	if shown := r.remembered(); shown == nil || shown["lastLetIn"] != float64(clock.UnixMilli()) {
		t.Errorf("Setup's row after the let-in: %v", shown)
	}
	noFileHolds(t, "after a let-in")
}

// Remember is the window's Allow's alone, for 7, 30 or 90 days (30 when ticked with no value), never "never": a
// browser's Setup gets 403, any other value 400, Deny with it 400, a tool's ask 400; none of them keeps anything or
// answers the ask. Each new grant replaces the last, one generation up. An ask without the setup header is 403.
func TestTheWindowsAllowAloneRemembersForSevenThirtyOrNinetyDays(t *testing.T) {
	r := newRememberRig(t)
	clock := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	rememberClock = func() time.Time { return clock }
	if w := serve(t, r.d, call{method: http.MethodPost, target: terminalAskPath + "?" + claimsQuery(r.facts).Encode(), host: "localhost:7710",
		from: thisComputer}); w.Code != http.StatusForbidden {
		t.Errorf("an ask without the setup header: %d", w.Code)
	}
	_, said := r.ask(nil)
	shown := r.shown(said)
	r.d.mu.Lock()
	browser := r.d.access.NewSetupSessionFrom("fake-link-token")
	r.d.mu.Unlock()
	if w := answerAsk(t, r.d, browser, shown["id"].(string), said["code"].(string), "allow&remember=30"); w.Code != http.StatusForbidden {
		t.Errorf("Remember from a browser's Setup: %d %s", w.Code, w.Body)
	}
	for _, query := range []string{"allow&remember=0", "allow&remember=never", "allow&remember=365", "allow&remember=thirty",
		"allow&remember=-30", "allow&remember=30&remember=7", "deny&remember=30"} {
		if w := r.answer(said, query); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", query, w.Code, w.Body)
		}
	}
	if code, _ := askFromTerminal(t, r.d, askTool, "/work"); code != http.StatusOK {
		t.Fatalf("a tool's ask: %d", code)
	}
	for _, ask := range shownAsks(t, r.d) {
		if ask["kind"] == askTool {
			if _, isThere := ask["rememberable"]; isThere {
				t.Errorf("a tool's ask offers Remember: %v", ask)
			}
			if w := answerAsk(t, r.d, r.windowNow(), ask["id"].(string), ask["code"].(string), "allow&remember=30"); w.Code != http.StatusBadRequest ||
				!strings.Contains(w.Body.String(), rememberGMOnly) {
				t.Errorf("Remember on a tool's ask: %d %s", w.Code, w.Body)
			}
		}
	}
	if g, writes := r.store.grant(), writesOf(r.store.counts()); g != nil || writes != 0 {
		t.Fatalf("a refused Remember kept %+v", g)
	}
	if r.shown(said) == nil {
		t.Fatal("a refused Remember answered the ask")
	}
	for i, c := range []struct {
		value string
		days  int
	}{{"", 30}, {"7", 7}, {"90", 90}, {"30", 30}} {
		r.fresh()
		r.d.mu.Lock()
		r.d.gmHand.given = clock // the GM just allowed still runs: the grant made before lets nothing in, so a click
		r.d.mu.Unlock()
		r.remember(c.value)
		if g := r.store.grant(); g == nil || g.Expires != clock.Add(time.Duration(c.days)*24*time.Hour).UnixMilli() || g.Generation != i+1 {
			t.Errorf("remember=%s: %+v", c.value, g)
		}
	}
}

// A different command line gets a click, and its Allow is as before: one extra flag, another conversation,
// --continue or --fork-session appended, the same words in another order, or split otherwise. The grant stays.
func TestADifferentCommandLineGetsAClick(t *testing.T) {
	r := newRememberRig(t)
	r.remember("30")
	other := "0b7e8a2c-1111-4222-8333-444455556666"
	for name, argv := range map[string][]string{
		"one flag more":           {"claude", "--resume", rmbID, "--model", "opus", "--verbose"},
		"another conversation":    {"claude", "--resume", other, "--model", "opus"},
		"--continue appended":     {"claude", "--resume", rmbID, "--model", "opus", "--continue"},
		"--fork-session appended": {"claude", "--resume", rmbID, "--model", "opus", "--fork-session"},
		"reordered":               {"claude", "--model", "opus", "--resume", rmbID},
		"split otherwise":         {"claude", "--resume", rmbID, "--model opus"},
		"another program":         {"smolcorp", "run", "claude", "--resume", rmbID, "--model", "opus"},
	} {
		r.fresh()
		r.facts = rmbFacts()
		r.facts.argv = argv
		before := tokenNow(t, r.d)
		if in, _, _ := r.letIn(nil); in {
			t.Errorf("%s: let in without a click", name)
		}
		if tokenNow(t, r.d) != before {
			t.Errorf("%s: the GM's token changed without a click", name)
		}
	}
	if r.store.grant() == nil {
		t.Error("a login that didn't match took the grant away")
	}
}

// Every revocation deletes from the store, even what the book doesn't count (a record of another version, which a
// later Smolcorp might read): Forget, a GM's hire and fire, and "by hand" switched off each leave the store empty.
func TestEveryRevocationEmptiesTheStore(t *testing.T) {
	r := newRememberRig(t)
	for name, revoke := range map[string]func(){
		"Forget": func() { r.forgetFromWindow() },
		"a GM's hire": func() {
			if r.d.newGMToken() == "" {
				t.Fatal("no hire token")
			}
		},
		"a GM's fire": func() { r.d.afterGMFire(Hire{ID: "gm0001", Name: "GM", Role: gmRole}, "") },
		"the switch off": func() {
			if code, _, body := fromPage(t, r.d, http.MethodPost, "/setup/gm/by-hand?enabled=0", nil); code != http.StatusOK {
				t.Fatalf("by hand off: %d %s", code, body)
			}
		},
	} {
		r.store.set(func(f *fakeRememberStore) {
			f.kept = &rememberGrant{V: rememberVersion + 1, ID: "later", Argv: rmbFacts().argv, Resume: rmbID}
		})
		r.restart()
		if code, _, body := fromPage(t, r.d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
			t.Fatalf("by hand on: %d %s", code, body)
		}
		revoke()
		r.d.remember.flush()
		if g := r.store.grant(); g != nil {
			t.Errorf("%s left %+v in the store", name, *g)
		}
	}
}

// The same command, said truly, run in another folder, with another Claude folder, or with none: a click, and the
// token unchanged. Its claims are its read, so only the grant's own folder and Claude folder stop it.
func TestTheSameCommandElsewhereGetsAClick(t *testing.T) {
	r := newRememberRig(t)
	r.remember("30")
	for name, change := range map[string]func(*askerFacts){
		"another folder":        func(f *askerFacts) { f.folder = "/work/elsewhere" },
		"another Claude folder": func(f *askerFacts) { f.configDir = "/work/claude-other" },
		"no Claude folder":      func(f *askerFacts) { f.configDir = "" },
	} {
		r.fresh()
		r.facts = rmbFacts()
		change(&r.facts)
		before := tokenNow(t, r.d)
		in, _, said := r.letIn(nil)
		if in || tokenNow(t, r.d) != before {
			t.Errorf("%s: let in %v, the token changed %v", name, in, tokenNow(t, r.d) != before)
		}
		if shown := r.shown(said); shown == nil || shown["claimsDiffer"] != false || shown["rememberable"] != true {
			t.Errorf("%s: the window shows %v", name, shown)
		}
	}
	r.fresh()
	r.facts = rmbFacts()
	if in, _, _ := r.letIn(nil); !in {
		t.Error("the folders remembered, after the others: not let in")
	}
}

// A second program, the same command line but another smolcorp program (or none the system could check): a click.
func TestASecondProgramWithTheSameCommandGetsAClick(t *testing.T) {
	r := newRememberRig(t)
	r.remember("30")
	for _, cli := range []string{"a script that speaks the protocol", ""} {
		r.fresh()
		r.facts = rmbFacts()
		r.facts.cli = cli
		if in, _, _ := r.letIn(nil); in {
			t.Errorf("program %q: let in without a click", cli)
		}
	}
	r.fresh()
	r.facts = rmbFacts()
	if in, _, _ := r.letIn(nil); !in {
		t.Error("the program remembered, after the others: not let in")
	}
}

// A terminal that says of itself something the system didn't read (its command, folder, Claude folder or
// conversation): a click, the window flags it, and Remember is refused on it.
func TestAClaimThatDiffersFromTheReadGetsAClickAndAFlag(t *testing.T) {
	r := newRememberRig(t)
	r.remember("30")
	for name, change := range map[string]func(url.Values){
		"command":        func(q url.Values) { q["argv"] = []string{"claude", "--resume", rmbID} },
		"folder":         func(q url.Values) { q.Set("folder", "/work/elsewhere") },
		"Claude folder":  func(q url.Values) { q.Set("configDir", "") },
		"conversation":   func(q url.Values) { q.Set("resume", "0b7e8a2c-1111-4222-8333-444455556666") },
		"none at all":    func(q url.Values) { q.Del("argv"); q.Del("resume"); q.Del("configDir") },
		"far too long":   func(q url.Values) { q["argv"] = append(q["argv"], strings.Repeat("x", claimArgMost+1)) },
		"a doubled word": func(q url.Values) { q.Add("resume", rmbID) },
	} {
		r.fresh()
		q := claimsQuery(r.facts)
		change(q)
		in, _, said := r.letIn(q)
		if in {
			t.Errorf("%s: let in without a click", name)
			continue
		}
		shown := r.shown(said)
		if shown["rememberable"] != false || shown["claimsDiffer"] != (name != "none at all") {
			t.Errorf("%s: the window shows %v", name, shown)
		}
		if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict {
			t.Errorf("%s: Remember on it: %d %s", name, w.Code, w.Body)
		}
	}
}

// What the system couldn't read, or a holder it can't place outside a sandbox: a click, never Remember. A holder in
// a sandbox is refused before anything, as today.
func TestUnreadFactsOrASandboxGetAClick(t *testing.T) {
	r := newRememberRig(t)
	r.remember("30")
	for name, change := range map[string]func(*askerFacts){
		"nothing read":        func(f *askerFacts) { *f = askerFacts{} },
		"read said no":        func(f *askerFacts) { f.read = false },
		"no command":          func(f *askerFacts) { f.argv = nil },
		"no folder":           func(f *askerFacts) { f.folder = "" },
		"no program identity": func(f *askerFacts) { f.cli = "" },
		"sandbox unknown":     func(f *askerFacts) { f.sandbox = sandboxUnknown },
		"sandbox not asked":   func(f *askerFacts) { f.sandbox = sandboxNotAsked },
		"parents unread":      func(f *askerFacts) { f.parents = parentsUnread },
	} {
		r.fresh()
		r.facts = rmbFacts()
		change(&r.facts)
		in, _, said := r.letIn(claimsQuery(rmbFacts()))
		if in {
			t.Errorf("%s: let in without a click", name)
		} else if shown := r.shown(said); shown["rememberable"] != false {
			t.Errorf("%s: Remember offered: %v", name, shown)
		}
	}
	r.fresh()
	r.facts = rmbFacts()
	saved := askingProgram
	askingProgram = func(*http.Request) askAsker { return askAsker{sandbox: sandboxInside} }
	t.Cleanup(func() { askingProgram = saved })
	before := tokenNow(t, r.d)
	if code, said := r.ask(nil); code != http.StatusForbidden || said["remembered"] != nil || tokenNow(t, r.d) != before {
		t.Errorf("an ask from a sandbox: %d %v", code, said)
	}
}

// A desk's process among the asker's parents, by number and start time: a click. The same number started at another
// time isn't that process, and a name counts for nothing.
func TestADeskAmongTheAskersParentsGetsAClick(t *testing.T) {
	r := newRememberRig(t)
	r.remember("30")
	desks := []procStamp{{pid: 4100, started: 1_000}, {pid: 4200, started: 1_100}}
	read := func(parents []procStamp) askerFacts {
		f := rmbFacts()
		f.parents = map[bool]askParents{true: parentsDesk, false: parentsNoDesk}[deskAmong(parents, desks)]
		return f
	}
	for _, c := range []struct {
		name    string
		parents []procStamp
		in      bool
	}{
		{"a desk's process above it", []procStamp{{pid: 77, started: 500}, {pid: 4100, started: 1_000}}, false},
		{"a desk's process right above it", []procStamp{{pid: 4200, started: 1_100}}, false},
		{"its number again, started later", []procStamp{{pid: 77, started: 500}, {pid: 4100, started: 2_000}}, true},
		{"no desk's process", []procStamp{{pid: 77, started: 500}, {pid: 1, started: 1}}, true},
	} {
		r.fresh()
		r.facts = read(c.parents)
		in, _, said := r.letIn(nil)
		if in != c.in {
			t.Errorf("%s: let in %v", c.name, in)
		}
		if shown := r.shown(said); !c.in && (shown["rememberable"] != false) {
			t.Errorf("%s: Remember offered: %v", c.name, shown)
		}
	}
}

// While the remembered General Manager still runs, a matching login gets a click and the window says it runs: its
// session live, its token given less than 2 minutes ago, or used less than 10 minutes ago. At those marks, it's in.
func TestARememberedGMThatStillRunsGetsAClick(t *testing.T) {
	r := newRememberRig(t)
	clock := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	rememberClock = func() time.Time { return clock }
	r.remember("30")
	r.d.mu.Lock()
	r.d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "session_id": "own-gm", "cwd": "/work/wonder"}, Claude, "tty:/dev/ttys009", "", 1)
	r.d.mu.Unlock()
	for _, c := range []struct {
		name string
		hand gmByHandState
		in   bool
	}{
		{"its session live", gmByHandState{seen: true, session: "own-gm"}, false},
		{"its session gone", gmByHandState{seen: true, session: "gone-gm"}, true},
		{"given 1 m 59 s ago", gmByHandState{given: clock.Add(-119 * time.Second)}, false},
		{"given 2 minutes ago", gmByHandState{given: clock.Add(-2 * time.Minute)}, true},
		{"used 9 m 59 s ago", gmByHandState{seen: true, signed: clock.Add(-599 * time.Second)}, false},
		{"used 10 minutes ago", gmByHandState{seen: true, signed: clock.Add(-10 * time.Minute)}, true},
	} {
		r.fresh()
		r.d.mu.Lock()
		r.d.gmHand = c.hand
		r.d.mu.Unlock()
		in, _, said := r.letIn(nil)
		if in != c.in {
			t.Errorf("%s: let in %v", c.name, in)
		}
		if !in && r.shown(said)["rememberedRunning"] != true {
			t.Errorf("%s: the window doesn't say it still runs: %v", c.name, r.shown(said))
		}
	}
	// The GM let in signs a request with its token: for 10 minutes from then, a matching login is a click.
	r.fresh()
	in, token, _ := r.letIn(nil)
	if !in {
		t.Fatal("not let in")
	}
	clock = clock.Add(5 * time.Minute)
	if w := serve(t, r.d, call{method: http.MethodGet, target: "/setup/gm/team", host: "localhost:7710", from: thisComputer, withoutSetupKey: true,
		headers: map[string]string{gmTokenHeader: token, setupHeader: "1"}}); w.Code != http.StatusOK {
		t.Fatalf("the GM's request: %d", w.Code)
	}
	for _, c := range []struct {
		after time.Duration
		in    bool
	}{{10*time.Minute - time.Millisecond, false}, {10 * time.Minute, true}} {
		clock = clock.Add(c.after)
		if in, _, _ := r.letIn(nil); in != c.in {
			t.Errorf("%v after the GM's request: let in %v", c.after, in)
		}
		clock = clock.Add(-c.after)
	}
}

// Two matching logins at once: exactly one comes in, the other waits for a click.
func TestTwoMatchingLoginsAtOnceLetOneIn(t *testing.T) {
	r := newRememberRig(t)
	r.remember("30")
	for round := 0; round < 10; round++ {
		r.fresh()
		var wg sync.WaitGroup
		var in [2]bool
		start := make(chan struct{})
		for i := range in {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				code, said := r.ask(nil)
				in[i] = code == http.StatusOK && said["remembered"] == true
			}()
		}
		close(start)
		wg.Wait()
		if in[0] == in[1] {
			t.Fatalf("round %d: let in %v", round, in)
		}
	}
}

// At most three logins a run come in without a click: the fourth waits for one, and changes nothing meanwhile: the
// token is the same, and the GM let in third, idle, goes on working.
func TestTheFourthLetInOfARunGetsAClick(t *testing.T) {
	r := newRememberRig(t)
	r.remember("30")
	r.fresh()
	third := ""
	for i := 1; i <= 5; i++ {
		r.d.mu.Lock()
		r.d.gmHand = gmByHandState{} // the GM let in before is idle, long since given its token: it doesn't run
		r.d.mu.Unlock()
		before := tokenNow(t, r.d)
		in, token, _ := r.letIn(nil)
		if in != (i <= rememberAutosMost) {
			t.Errorf("login %d: let in %v", i, in)
		}
		if i == rememberAutosMost {
			third = token
		}
		if i > rememberAutosMost && (tokenNow(t, r.d) != before || third == "" || !worksAsGM(r.d, third)) {
			t.Errorf("login %d: the token changed %v; the GM let in third still works %v", i, tokenNow(t, r.d) != before, worksAsGM(r.d, third))
		}
	}
}

// A Forget, a GM's fire or any revocation while the first Remember is being written wins: the Allow says so (409,
// the login still waiting), the store holds nothing once it answers, even when the revocation's own delete never
// runs (Smolcorp quits first), and after a restart nothing is remembered and the login is a click.
func TestARevocationWhileRememberIsWrittenWinsAfterARestartToo(t *testing.T) {
	r := newRememberRig(t)
	clock := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	rememberClock = func() time.Time { return clock }
	phone := ""
	for _, c := range []struct {
		name   string
		revoke func()
	}{
		{"Forget from a paired phone", func() { askOffice(t, r.d, "/remembered/forget", phone, "", nil) }},
		{"a GM's fire", func() { r.d.afterGMFire(Hire{ID: "gm0001", Name: "GM", Role: gmRole}, "") }},
		{"a revocation whose own delete never runs", func() { r.d.remember.drop() }},
	} {
		r.store.set(func(f *fakeRememberStore) { f.kept = nil })
		r.restart()
		r.fresh()
		r.d.mu.Lock()
		phone = r.d.access.Phones.Pair("iPhone", true)
		r.d.mu.Unlock()
		_, said := r.ask(nil)
		shown := r.shown(said)
		if shown == nil {
			t.Fatalf("%s: the login isn't waiting", c.name)
		}
		entered, release := make(chan struct{}), make(chan struct{})
		r.store.set(func(f *fakeRememberStore) { f.beforeWrite = func() { close(entered); <-release } })
		window := r.windowNow()
		answered := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			answered <- answerAsk(t, r.d, window, shown["id"].(string), said["code"].(string), "allow&remember=30")
		}()
		<-entered
		r.d.remember.mu.Lock()
		epoch := r.d.remember.epoch
		r.d.remember.mu.Unlock()
		revoked := make(chan struct{})
		go func() { defer close(revoked); c.revoke() }() // a Forget waits for the write: on its own goroutine
		for deadline, moved := time.Now().Add(10*time.Second), false; !moved; {
			r.d.remember.mu.Lock()
			moved = r.d.remember.epoch != epoch
			r.d.remember.mu.Unlock()
			if !moved && time.Now().After(deadline) {
				close(release)
				t.Fatalf("%s: never forgot it", c.name)
			}
			time.Sleep(time.Millisecond)
		}
		close(release)
		w := <-answered
		if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), rememberForgottenNow) {
			t.Errorf("%s: the Allow with Remember answered %d %s", c.name, w.Code, w.Body)
		}
		if g := r.store.grant(); g != nil {
			t.Errorf("%s: once the Allow answered, the store holds %+v", c.name, *g)
		}
		<-revoked
		if r.shown(said) == nil || r.remembered() != nil {
			t.Errorf("%s: the login waits %v; Setup shows %v", c.name, r.shown(said) != nil, r.remembered())
		}
		r.restart()
		clock = clock.Add(time.Hour) // past the first minutes of the run, when a GM from the last one may still run
		if book := newRememberBook(r.store, rememberTombs{}); book.grant != nil || book.unreadable {
			t.Errorf("%s: a new run reads %+v", c.name, book.grant)
		}
		if in, _, _ := r.letIn(nil); in || r.remembered() != nil {
			t.Errorf("%s: after a restart, let in %v; Setup shows %v", c.name, in, r.remembered())
		}
	}
}

// With a General Manager hired, no login comes in, and its hire forgets the grant. Fire, Make this my hired General
// Manager (it switches "by hand" off) and the switch itself forget it too, and switching back on brings nothing back.
func TestAHiredGMFireAdoptAndTheSwitchForgetTheGrant(t *testing.T) {
	r := newRememberRig(t)
	r.remember("30")
	r.fresh()
	withHiredGM(t, "working")
	if in, _, _ := r.letIn(nil); in {
		t.Error("let in while a General Manager is hired")
	}
	writeRegistryRows(t)
	if r.d.newGMToken() == "" { // the hire's own token, as each hire makes it
		t.Fatal("no hire token")
	}
	r.d.remember.flush()
	if r.store.grant() != nil || r.remembered() != nil {
		t.Errorf("a GM's hire left the grant: %+v %v", r.store.grant(), r.remembered())
	}
	// In this order: the switches first, while the hire's token came before the grant's let-in, then the fire (which
	// starts afresh), so each run checks the same thing.
	for _, c := range []struct {
		name   string
		revoke func()
	}{
		{"the adopt's switch", func() {
			if refused := r.d.setGMByHand(false); refused != "" {
				t.Fatal(refused)
			}
		}},
		{"the switch", func() {
			if code, _, body := fromPage(t, r.d, http.MethodPost, "/setup/gm/by-hand?enabled=0", nil); code != http.StatusOK {
				t.Fatalf("by hand off: %d %s", code, body)
			}
		}},
		{"the fire", func() { r.d.afterGMFire(Hire{ID: "gm0001", Name: "GM", Role: gmRole}, "") }},
	} {
		name, revoke := c.name, c.revoke
		if code, _, body := fromPage(t, r.d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
			t.Fatalf("by hand on: %d %s", code, body)
		}
		r.fresh()
		r.remember("30")
		r.fresh()
		in, token, _ := r.letIn(nil)
		if !in {
			t.Fatalf("before %s: the grant let nothing in", name)
		}
		revoke()
		r.d.remember.flush()
		if r.store.grant() != nil {
			t.Errorf("%s left the grant", name)
		}
		// As after a Forget, the GM the grant let in is signed out (switching off ends a login's token).
		if worksAsGM(r.d, token) {
			t.Errorf("after %s, the token the grant let in still works", name)
		}
		if code, _, body := fromPage(t, r.d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
			t.Fatalf("by hand on again: %d %s", code, body)
		}
		r.fresh()
		if in, _, _ := r.letIn(nil); in || r.remembered() != nil {
			t.Errorf("after %s and the switch on again: let in %v, Setup shows %v", name, in, r.remembered())
		}
	}
}

// At and after its expiry the grant lets nothing in; a millisecond before, it does.
func TestAnExpiredGrantGetsAClick(t *testing.T) {
	r := newRememberRig(t)
	clock := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	rememberClock = func() time.Time { return clock }
	r.remember("7")
	expires := r.store.grant().Expires
	for _, c := range []struct {
		at time.Time
		in bool
	}{{time.UnixMilli(expires), false}, {time.UnixMilli(expires).Add(time.Hour), false}, {time.UnixMilli(expires - 1), true}} {
		r.fresh()
		clock = c.at
		if in, _, _ := r.letIn(nil); in != c.in {
			t.Errorf("at %v (expires %v): let in %v", c.at.UTC(), time.UnixMilli(expires).UTC(), in)
		}
	}
	if r.store.grant().Expires != expires {
		t.Error("a let-in moved the expiry")
	}
}

// Remember is offered only for a General Manager going on with one named conversation (the owner's ruling 5): with no
// --resume, two, an id not in a conversation's shape, or --continue, --fork-session or --session-id anywhere, it isn't
// offered and remember= is refused.
func TestRememberIsOnlyForOneNamedConversation(t *testing.T) {
	r := newRememberRig(t)
	for name, c := range map[string]struct {
		argv []string
		ok   bool
	}{
		"--resume <id>":     {[]string{"claude", "--resume", rmbID}, true},
		"-r <id>":           {[]string{"claude", "-r", rmbID, "--model", "opus"}, true},
		"no --resume":       {[]string{"claude", "--model", "opus"}, false},
		"two of them":       {[]string{"claude", "--resume", rmbID, "-r", rmbID}, false},
		"an id that isn't":  {[]string{"claude", "--resume", "latest"}, false},
		"--resume, no id":   {[]string{"claude", "--resume"}, false},
		"--resume=<id>":     {[]string{"claude", "--resume=" + rmbID}, false},
		"--continue":        {[]string{"claude", "--continue", "--resume", rmbID}, false},
		"-c":                {[]string{"claude", "-c", "--resume", rmbID}, false},
		"-vc beside it":     {[]string{"claude", "--resume", rmbID, "-vc"}, false},
		"--fork-session":    {[]string{"claude", "--resume", rmbID, "--fork-session"}, false},
		"--session-id":      {[]string{"claude", "--resume", rmbID, "--session-id", rmbID}, false},
		"--session-id=<id>": {[]string{"claude", "--resume", rmbID, "--session-id=" + rmbID}, false},
		// Beside one --resume <id> that is right, an = form of each (the program goes on with the last it's told).
		"and --resume=<other>":     {[]string{"claude", "--resume", rmbID, "--resume=0b7e8a2c-1111-4222-8333-444455556666"}, false},
		"and --session-id=<other>": {[]string{"claude", "--resume", rmbID, "--session-id=0b7e8a2c-1111-4222-8333-444455556666"}, false},
		"and --fork-session=true":  {[]string{"claude", "--resume", rmbID, "--fork-session=true"}, false},
		"and --continue=true":      {[]string{"claude", "--resume", rmbID, "--continue=true"}, false},
		// The rule's other branches, the one rule `smolcorp gm login` claims with too (internal/gm's ResumeOf).
		"-vr beside it":             {[]string{"claude", "--resume", rmbID, "-vr"}, false},
		"two, the second another":   {[]string{"claude", "--resume", rmbID, "-r", "0b7e8a2c-1111-4222-8333-444455556666"}, false},
		"-r <id>, then --resume":    {[]string{"claude", "-r", rmbID, "--resume"}, false},
		"an id a digit short":       {[]string{"claude", "--resume", rmbID[1:]}, false},
		"an id and a word in one":   {[]string{"claude", "--resume", rmbID + "x"}, false},
		"an id in upper-case hex":   {[]string{"claude", "--resume", strings.ToUpper(rmbID)}, true},
		"-c after it":               {[]string{"claude", "-r", rmbID, "-c"}, false},
		"--fork-session before it":  {[]string{"claude", "--fork-session", "-r", rmbID}, false},
		"--session-id= before it":   {[]string{"claude", "--session-id=" + rmbID, "-r", rmbID}, false},
		"--continue= before it":     {[]string{"claude", "--continue=true", "-r", rmbID}, false},
		"--fork-session= before it": {[]string{"claude", "--fork-session=true", "-r", rmbID}, false},
	} {
		if _, ok := resumeOf(c.argv); ok != c.ok {
			t.Errorf("%s: resumeOf says %v", name, ok)
		}
		r.fresh()
		r.facts = rmbFacts()
		r.facts.argv = c.argv
		_, said := r.ask(nil)
		if shown := r.shown(said); shown["rememberable"] != c.ok {
			t.Errorf("%s: Remember offered %v", name, shown["rememberable"])
		}
		if c.ok {
			continue
		}
		if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), rememberNoResume) {
			t.Errorf("%s: remember= answered %d %s", name, w.Code, w.Body)
		}
	}
	if writes, _ := r.store.counts(); writes != 0 {
		t.Errorf("%d writes to the store", writes)
	}
}

// Forget: the next login asks again. A GM let in through the grant is signed out at once (its token refused); one
// allowed by a click goes on working.
func TestForgetAsksAgainAndSignsOutOnlyAGMLetInThroughTheGrant(t *testing.T) {
	r := newRememberRig(t)
	clicked := r.remember("30")
	if said := r.forgetFromWindow(); said["forgotten"] != true || said["signedOut"] != false || said["pending"] != false {
		t.Errorf("Forget answered %v", said)
	}
	if !worksAsGM(r.d, clicked) {
		t.Error("Forget signed out a GM allowed by a click")
	}
	r.fresh()
	if in, _, _ := r.letIn(nil); in || r.store.grant() != nil || r.remembered() != nil {
		t.Errorf("after Forget: let in %v, kept %+v, shown %v", in, r.store.grant(), r.remembered())
	}

	r.fresh()
	r.remember("30")
	r.fresh()
	in, token, _ := r.letIn(nil)
	if !in {
		t.Fatal("not let in")
	}
	asGM := func() int {
		return serve(t, r.d, call{method: http.MethodGet, target: "/setup/gm/team", host: "localhost:7710", from: thisComputer, withoutSetupKey: true,
			headers: map[string]string{gmTokenHeader: token, setupHeader: "1"}}).Code
	}
	if code := asGM(); code != http.StatusOK {
		t.Fatalf("the GM let in: %d", code)
	}
	if said := r.forgetFromWindow(); said["signedOut"] != true || !strings.Contains(said["said"].(string), "smolcorp gm login") {
		t.Errorf("Forget answered %v", said)
	}
	if code := asGM(); code != http.StatusUnauthorized || worksAsGM(r.d, token) {
		t.Errorf("the GM let in through the grant, after Forget: %d", code)
	}
}

// Forget from the office: its own window and a paired phone may; the screen saver may not, nor the GM's token, nor
// Setup in a browser beside Smolcorp's own window (403). The phone never makes one: it answers no ask.
func TestForgetFromThePhoneYesFromABrowsersSetupNo(t *testing.T) {
	r := newRememberRig(t)
	r.d.mu.Lock()
	phone, saver := r.d.access.Phones.Pair("iPhone", true), r.d.access.Phones.Pair(phoneName("Mozilla/5.0 SauzzeDeckScreenSaver/1.0"), true)
	browser := r.d.access.NewSetupSessionFrom("fake-link-token")
	r.d.mu.Unlock()
	token := r.remember("30")
	refused := map[string]*httptest.ResponseRecorder{
		"a browser's Setup": serve(t, r.d, call{method: http.MethodPost, target: "/setup/gm/remembered/forget", host: "localhost:7710", from: thisComputer,
			withoutSetupKey: true, headers: map[string]string{setupHeader: "1", "Cookie": setupCookie() + "=" + browser}}),
		"the GM's token": serve(t, r.d, call{method: http.MethodPost, target: "/setup/gm/remembered/forget", host: "localhost:7710", from: thisComputer,
			withoutSetupKey: true, headers: map[string]string{setupHeader: "1", gmTokenHeader: token}}),
		"the screen saver":  askOffice(t, r.d, "/remembered/forget", saver, "", nil),
		"a phone's answer":  answerAsk(t, r.d, "", "x", "1234", "allow&remember=30"),
		"the GM's own page": askOffice(t, r.d, "/remembered/forget", "", "", map[string]string{gmTokenHeader: token, setupHeader: "1"}),
	}
	for name, w := range refused {
		if w.Code == http.StatusOK {
			t.Errorf("%s forgot it: %s", name, w.Body)
		}
	}
	if refused["a browser's Setup"].Code != http.StatusForbidden || refused["the screen saver"].Code != http.StatusForbidden {
		t.Errorf("a browser's Setup %d, the screen saver %d", refused["a browser's Setup"].Code, refused["the screen saver"].Code)
	}
	if r.store.grant() == nil {
		t.Fatal("a refused Forget forgot it")
	}
	if w := askOffice(t, r.d, "/remembered/forget", phone, "", nil); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"forgotten":true`) {
		t.Errorf("Forget from a paired phone: %d %s", w.Code, w.Body)
	}
	if r.store.grant() != nil {
		t.Error("the phone's Forget left the grant")
	}
	r.fresh()
	r.remember("30")
	if w := askOffice(t, r.d, "/remembered/forget", r.d.access.WindowKey, "", nil); w.Code != http.StatusOK || r.store.grant() != nil {
		t.Errorf("Forget from the office's own window: %d %s", w.Code, w.Body)
	}
	// With the manager off, Forget still works: it's a revocation.
	r.fresh()
	r.remember("30")
	r.d.mu.Lock()
	r.d.config.ManagerEnabled = false
	r.d.mu.Unlock()
	if said := r.forgetFromWindow(); said["forgotten"] != true || r.store.grant() != nil {
		t.Errorf("Forget with the manager off: %v", said)
	}
}

// No store here (every build until RMB-WIN and RMB-MAC-STORE), or one that fails: Remember isn't offered, is refused
// with words, and no file holds the command; a Forget the store can't take is held in memory, says so, and nothing
// counts until it's written; a store that couldn't be read at the start lets nothing in and isn't written over; nor
// while the records' key is held.
func TestAMissingOrFailingStoreRefusesRememberAndWritesNoFile(t *testing.T) {
	r := newRememberRig(t)
	r.store = nil
	rememberStoreFor = func(hostBridge) rememberStore { return noRememberStore{} }
	r.restart()
	_, said := r.ask(nil)
	if shown := r.shown(said); shown["rememberable"] != false {
		t.Errorf("with no store, Remember offered: %v", shown)
	}
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), rememberNoStore) {
		t.Errorf("with no store: %d %s", w.Code, w.Body)
	}
	noFileHolds(t, "with no store")

	r.store = &fakeRememberStore{writeErr: errors.New("the store said no")}
	rememberStoreFor = func(hostBridge) rememberStore { return r.store }
	r.restart()
	r.fresh()
	before := tokenNow(t, r.d)
	_, said = r.ask(nil)
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), rememberNotKept) {
		t.Errorf("a store that fails: %d %s", w.Code, w.Body)
	}
	if r.shown(said) == nil || tokenNow(t, r.d) != before {
		t.Error("a refused Remember answered the ask, or changed the token")
	}
	noFileHolds(t, "after a store failed")

	r.store.set(func(f *fakeRememberStore) { f.writeErr = nil })
	r.fresh()
	r.remember("30")
	r.store.set(func(f *fakeRememberStore) { f.removeErr = errors.New("the store said no") })
	if said := r.forgetFromWindow(); said["pending"] != true || !strings.Contains(said["said"].(string), "will try again") {
		t.Errorf("a Forget the store refused: %v", said)
	}
	if shown := r.remembered(); shown == nil || shown["pendingForget"] != true || shown["remembered"] != false {
		t.Errorf("Setup's row with a Forget pending: %v", shown)
	}
	r.fresh()
	if in, _, _ := r.letIn(nil); in {
		t.Error("let in while a Forget is pending")
	}
	r.store.set(func(f *fakeRememberStore) { f.removeErr = nil })
	r.fresh()
	if in, _, _ := r.letIn(nil); in || r.store.grant() != nil || r.remembered() != nil {
		t.Errorf("once the store takes the Forget: let in %v, kept %+v", in, r.store.grant())
	}
	noFileHolds(t, "after Forget")

	// Unreadable at the start (a locked keychain): a grant there lets nothing in, and nothing is written over it.
	r.store.set(func(f *fakeRememberStore) {
		f.kept = &rememberGrant{V: 1, ID: "kept", Argv: rmbFacts().argv, Resume: rmbID, Folder: "/work/wonder",
			ConfigDir: "/work/claude-ada", CLI: rmbFacts().cli, Expires: time.Now().Add(time.Hour).UnixMilli()}
		f.readErr = errors.New("locked")
	})
	r.restart()
	writes, _ := r.store.counts()
	r.store.set(func(f *fakeRememberStore) { f.readErr = nil })
	in, _, said := r.letIn(nil)
	if in || r.shown(said)["rememberable"] != false {
		t.Errorf("unreadable at the start: let in %v, %v", in, r.shown(said))
	}
	if w, now := r.answer(said, "allow&remember=30"), writesOf(r.store.counts()); w.Code != http.StatusConflict ||
		!strings.Contains(w.Body.String(), rememberUnreadable) || now != writes {
		t.Errorf("Remember over an unreadable store: %d %s, %d writes", w.Code, w.Body, now-writes)
	}
	if shown := r.remembered(); shown == nil || shown["unreadable"] != true {
		t.Errorf("Setup's row: %v", shown)
	}

	// The records' key held: nothing counts, and Remember is refused. A Forget writes nothing to config.json then, but
	// the store's delete needs no key, so it's asked all the same: done, nothing is left to count after a restart
	// (RTRMBMACSTORE N1, the ruling on this row's "0 removes while held").
	r.store.set(func(f *fakeRememberStore) { f.kept = nil })
	r.restart()
	r.fresh()
	r.remember("30")
	records.mu.Lock()
	was := records.state
	records.state = recordsUnreadable
	records.mu.Unlock()
	t.Cleanup(func() {
		records.mu.Lock()
		records.state = was
		records.mu.Unlock()
	})
	r.fresh()
	_, removes := r.store.counts()
	in, _, said = r.letIn(nil)
	if in {
		t.Error("let in while the records' key is held")
	}
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict {
		t.Errorf("Remember while the records' key is held: %d %s", w.Code, w.Body)
	}
	if said, now := r.forgetFromWindow(), removesOf(r.store.counts()); said["pending"] != false || now != removes+1 || r.store.grant() != nil {
		t.Errorf("Forget while the records' key is held: %v, %d removes, the grant left %v", said, now-removes, r.store.grant() != nil)
	}
}

// This build reads nothing of the asker on any system (askerfacts_*.go, until RMB-WIN and RMB-MAC-ASK): with a grant
// that the asker's own words fit, no login comes in without a click, and Remember isn't offered. The row runs on each
// system's own reader (the Mac here; Linux and Windows in CI).
func TestNoReaderOfThisBuildLetsALoginInYet(t *testing.T) {
	if f := askerFactsHere(nil, askAsker{sandbox: sandboxOutside}); f.read || f.argv != nil || f.cli != "" || f.parents != parentsUnread {
		t.Errorf("this system's reader read %+v", f)
	}
	r := newRememberRig(t)
	clock := time.Now()
	r.store.set(func(f *fakeRememberStore) {
		facts := rmbFacts()
		f.kept = &rememberGrant{V: 1, ID: "planted", Argv: facts.argv, Resume: rmbID, Folder: facts.folder, ConfigDir: facts.configDir,
			CLI: facts.cli, Expires: clock.Add(time.Hour).UnixMilli(), Generation: 1}
	})
	askerFactsOf = askerFactsHere
	r.restart()
	in, _, said := r.letIn(claimsQuery(rmbFacts()))
	if in || r.shown(said)["rememberable"] != false || r.shown(said)["claimsDiffer"] != false {
		t.Errorf("this build: let in %v, the window shows %v", in, r.shown(said))
	}
}

// Without Smolcorp's own window (Linux, a Windows without WebView2) there's no GM started by hand, so nothing of
// Remember: the login is refused as today, the answer and Setup's Forget too, and the state shows nothing of a grant
// even one the store held.
func TestWithoutItsOwnWindowNothingIsRemembered(t *testing.T) {
	isolate(t)
	store := &fakeRememberStore{kept: &rememberGrant{V: 1, ID: "kept", Argv: rmbFacts().argv, Resume: rmbID, Expires: time.Now().Add(time.Hour).UnixMilli()}}
	savedStore, savedFacts := rememberStoreFor, askerFactsOf
	t.Cleanup(func() { rememberStoreFor, askerFactsOf = savedStore, savedFacts })
	rememberStoreFor = func(hostBridge) rememberStore { return store }
	askerFactsOf = func(*http.Request, askAsker) askerFacts { return rmbFacts() }
	d := newTestDeck(t)
	if d.ownSettingsWindow() {
		t.Skip("this computer gives a test deck its own window")
	}
	d.mu.Lock()
	d.config.GMByHand = true
	d.mu.Unlock()
	r := &rmbRig{t: t, d: d, store: store, facts: rmbFacts()}
	if code, _ := r.ask(nil); code != http.StatusForbidden {
		t.Errorf("a GM's login: %d", code)
	}
	if w := answerAsk(t, d, r.windowNow(), "x", "1234", "allow&remember=30"); w.Code != http.StatusForbidden {
		t.Errorf("an answer with Remember: %d", w.Code)
	}
	if code, _, _ := fromPage(t, d, http.MethodPost, "/setup/gm/remembered/forget", nil); code != http.StatusForbidden {
		t.Errorf("Setup's Forget: %d", code)
	}
	if shown := r.remembered(); shown != nil {
		t.Errorf("the state shows %v", shown)
	}
}

// The terminal's claims are capped: too many words, a word too long, or the whole too long make them count for
// nothing (a click), as does a word given twice; and remember= takes 7, 30, 90 or no value alone.
func TestTheClaimsAreCappedAndTheDaysAreFew(t *testing.T) {
	long := url.Values{"argv": make([]string, claimArgsMost+1)}
	for name, c := range map[string]struct {
		q       url.Values
		tooLong bool
	}{
		"as sent":            {claimsQuery(rmbFacts()), false},
		"65 words":           {long, true},
		"a word too long":    {url.Values{"argv": {strings.Repeat("a", claimArgMost+1)}}, true},
		"all too long":       {url.Values{"argv": slices.Repeat([]string{strings.Repeat("a", claimArgMost)}, 5)}, true},
		"a resume too long":  {url.Values{"resume": {strings.Repeat("a", claimShortMost+1)}}, true},
		"two resumes":        {url.Values{"resume": {rmbID, rmbID}}, true},
		"two Claude folders": {url.Values{"configDir": {"/a", "/b"}}, true},
	} {
		got := claimsOf(c.q)
		if got.tooLong != c.tooLong || !got.given || c.tooLong && (got.argv != nil || got.resume != "") {
			t.Errorf("%s: %+v", name, got)
		}
	}
	if claimsOf(url.Values{"folder": {"/work"}}).given {
		t.Error("a folder alone, as every older terminal sends it, counts as claims")
	}
	for value, days := range map[string]int{"": 30, "7": 7, "30": 30, "90": 90, "0": 0, "never": 0, "365": 0, "1": 0, " 30": 0, "30d": 0} {
		if got, ok := rememberDays(value); got != days || ok != (days != 0) {
			t.Errorf("remember=%q: %d %v", value, got, ok)
		}
	}
}

func writesOf(writes, _ int) int   { return writes }
func removesOf(_, removes int) int { return removes }

// The General Manager Smolcorp remembers, and what a GM's login says it runs, are Smolcorp's own window's alone: a
// browser's Setup beside it, a tool's key and the GM's token read neither (no remembered, no command, no flags).
func TestOnlyTheWindowReadsTheRememberedGM(t *testing.T) {
	r := newRememberRig(t)
	token := r.remember("30")
	_, said := r.ask(nil) // the GM just let in runs: this one waits, flagged
	if shown := r.shown(said); shown["command"] != "claude --resume "+rmbID+" --model opus" || shown["rememberedRunning"] != true ||
		r.remembered() == nil {
		t.Fatalf("the window reads %v and %v", shown, r.remembered())
	}
	r.d.mu.Lock()
	browser := r.d.access.NewSetupSessionFrom("fake-link-token")
	r.d.mu.Unlock()
	for name, w := range map[string]*httptest.ResponseRecorder{
		"a browser's Setup": withSession(t, r.d, browser, http.MethodGet, "/setup/state", ""),
		"a tool's key":      serve(t, r.d, call{method: http.MethodGet, target: "/setup/state", host: "localhost:7710", from: thisComputer, asTool: true}),
		"the GM's token": serve(t, r.d, call{method: http.MethodGet, target: "/setup/state", host: "localhost:7710", from: thisComputer,
			withoutSetupKey: true, headers: map[string]string{gmTokenHeader: token, setupHeader: "1"}}),
	} {
		var state struct {
			Manager    map[string]any   `json:"manager"`
			Asks       []map[string]any `json:"terminalAsks"`
			WindowOnly string           `json:"windowOnly"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &state)
		t.Logf("%s: %d, the manager row %v, %d asks", name, w.Code, state.Manager != nil, len(state.Asks))
		if _, shown := state.Manager["remembered"]; shown || strings.Contains(w.Body.String(), rmbID) {
			t.Errorf("%s reads the General Manager remembered, or its conversation: %d %s", name, w.Code, w.Body)
		}
		for _, ask := range state.Asks {
			for _, key := range []string{"command", "claimsDiffer", "rememberedRunning"} {
				if _, shown := ask[key]; shown {
					t.Errorf("%s reads a login's %s: %v", name, key, ask)
				}
			}
		}
		if name == "a browser's Setup" && (w.Code != http.StatusOK || state.WindowOnly == "" || len(state.Asks) == 0) {
			t.Errorf("a browser's Setup: %d, note %q, %d asks", w.Code, state.WindowOnly, len(state.Asks))
		}
	}
}

// A grant counts only from its making to its expiry, and only for the 7, 30 or 90 days the window gives: a clock
// set back before it was made, a record running past 90 days or for an odd span is a click, shown as unreadable, and
// never written over by a Remember. One that runs exactly 30 days counts.
func TestAGrantOutsideItsDaysCountsForNothing(t *testing.T) {
	r := newRememberRig(t)
	clock := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	rememberClock = func() time.Time { return clock }
	refused := func(name string) {
		t.Helper()
		before := tokenNow(t, r.d)
		in, _, said := r.letIn(nil)
		if in || tokenNow(t, r.d) != before {
			t.Errorf("%s: let in %v, the token changed %v", name, in, tokenNow(t, r.d) != before)
		}
		if shown := r.remembered(); shown == nil || shown["unreadable"] != true || shown["remembered"] != false {
			t.Errorf("%s: Setup shows %v", name, shown)
		}
		writes, _ := r.store.counts()
		if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), rememberUnreadable) {
			t.Errorf("%s: Remember over it: %d %s", name, w.Code, w.Body)
		}
		if now, _ := r.store.counts(); now != writes {
			t.Errorf("%s: written over (%d writes)", name, now-writes)
		}
	}

	made := clock
	r.remember("30")
	r.fresh()
	clock = made.Add(-time.Minute)
	refused("a clock set back before it was made")
	r.fresh()
	clock = made.Add(time.Hour)
	if in, _, _ := r.letIn(nil); in {
		t.Error("the clock right again in the same run: let in")
	}

	day := 24 * time.Hour.Milliseconds()
	for _, c := range []struct {
		name string
		span int64
		in   bool
	}{
		{"a record running 365 days", 365 * day, false},
		{"a record running 91 days", 91 * day, false},
		{"a record running 30 days and a millisecond", 30*day + 1, false},
		{"a record running 30 days", 30 * day, true},
	} {
		created := clock.Add(-24 * time.Hour).UnixMilli()
		r.store.set(func(f *fakeRememberStore) {
			facts := rmbFacts()
			f.kept = &rememberGrant{V: 1, ID: "planted", Argv: facts.argv, Resume: rmbID, Folder: facts.folder, ConfigDir: facts.configDir,
				CLI: facts.cli, Created: created, Expires: created + c.span, Generation: 1}
		})
		r.restart()
		clock = clock.Add(time.Hour) // past the run's first minutes
		if c.in {
			if in, _, _ := r.letIn(nil); !in {
				t.Errorf("%s: not let in", c.name)
			}
			continue
		}
		refused(c.name)
	}
}

// A token kept from the last run may still be in a running GM's hands, idle. A GM started by hand never keeps one
// (restore takes it away at the start), but one is kept while a GM is hired as the run starts; if the registry then
// stops calling it hired, without its fire, that token still works. Until it signs a request, a matching login in
// the run's first 10 minutes gets a click, flagged as still running, and the token goes on working. Then it's in.
func TestAGMWithATokenFromTheLastRunCountsAsRunningAtFirst(t *testing.T) {
	r := newRememberRig(t)
	clock := time.Date(2026, 12, 3, 9, 0, 0, 0, time.UTC)
	rememberClock = func() time.Time { return clock }
	old := r.remember("30")
	startWithItsTokenKept := func() {
		t.Helper()
		withHiredGM(t, "working")
		r.restart()
		writeRegistryRows(t) // no longer hired, and no fire
		if !worksAsGM(r.d, old) {
			t.Fatal("the token from the last run doesn't work after the restart")
		}
	}
	startWithItsTokenKept()
	clock = clock.Add(10*time.Minute - time.Millisecond)
	in, _, said := r.letIn(nil)
	if in || r.shown(said)["rememberedRunning"] != true || !worksAsGM(r.d, old) {
		t.Errorf("9m59.999s into the run: let in %v, the window shows %v, the old token works %v", in, r.shown(said), worksAsGM(r.d, old))
	}
	startWithItsTokenKept()
	clock = clock.Add(10 * time.Minute)
	if in, _, _ := r.letIn(nil); !in {
		t.Error("10 minutes into the run: not let in")
	}
}

// While a General Manager is hired, Remember is refused at the Allow, with words: the two never stand together.
// Nothing is kept, and the login still waits.
func TestRememberIsRefusedWhileAGMIsHired(t *testing.T) {
	r := newRememberRig(t)
	withHiredGM(t, "working")
	_, said := r.ask(nil)
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), rememberGMHired) {
		t.Errorf("Remember with a GM hired: %d %s", w.Code, w.Body)
	}
	if writes, _ := r.store.counts(); writes != 0 || r.shown(said) == nil {
		t.Errorf("%d writes; the login waits %v", writes, r.shown(said) != nil)
	}
}
