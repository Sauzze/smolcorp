//go:build !windows

package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// "Make this my hired General Manager, keeping its conversation" (DSGMRESUME §4, piece R4): a GM started by hand, its
// Terminal session ended, hired in its sandbox from its own conversation, then Allow a General Manager started by hand
// switched off. Every row works on a stand-in home folder of its own with a 2.1.332-shaped transcript, under the
// stand-in Mac app, and starts nothing real.

// adoptDeck is gmKeepDeck under the Mac app, with Allow a General Manager started by hand on and the manager on, and a
// GM started by hand whose Terminal session (resumeTestID, in the folder for your hires) has ended: the core still
// remembers it, as after an /exit.
func adoptDeck(t *testing.T) (*Deck, *engineRig, *resumeRig) {
	t.Helper()
	withMac(t)
	d, e, r := gmKeepDeck(t)
	adoptWithin(d, 30*time.Second) // its start check is answered below, or the test ends first
	managerOn(d)
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=1", nil); code != http.StatusOK {
		t.Fatalf("by hand on: %d %s", code, body)
	}
	d.mu.Lock()
	d.gmHand = gmByHandState{seen: true, session: resumeTestID, remembered: resumeTestID}
	d.mu.Unlock()
	return d, e, r
}

// adoptWithin sets how long the engine waits for a hire's start, with the lock held: the deck's rounds read the engine
// with it held (under the Mac app, its first look at the Mac's facts may still be under way).
func adoptWithin(d *Deck, within time.Duration) {
	d.mu.Lock()
	d.engine.Within = within
	d.mu.Unlock()
}

// startedAsItsOwn answers the adopted GM's start check with its own first SessionStart, as Claude Code's fork sends
// it, and waits for its watch: the row then works.
func startedAsItsOwn(t *testing.T, d *Deck, hire Hire, folder string) {
	t.Helper()
	own := filepath.Join(deskClaudeFolder(supportDir, hire.ID), "projects", claudeProjectName(folder))
	fresh := sessionID(0xf1)
	if !d.ingestAs(currentHookDesks(), hire.ID, deskHookEvent("SessionStart", fresh, folder, filepath.Join(own, fresh+".jsonl")), "claude", "headless:"+hire.ID, folder, 0, "", nowMillis()) {
		t.Fatal("its first event was refused")
	}
	d.watching.Wait()
	if row := rowOf(t, hire.ID); row.State != "working" || row.Session != fresh {
		t.Errorf("after its own first SessionStart: %+v", row)
	}
}

// adoptCall is the page's POST /setup/gm/adopt with query.
func adoptCall(t *testing.T, d *Deck, query string) (int, map[string]any, string) {
	t.Helper()
	code, said, body := fromPage(t, d, http.MethodPost, "/setup/gm/adopt?"+query, nil)
	return code, said, strings.TrimSpace(body)
}

// byHandOn is whether the setting is on, in memory and as saved.
func byHandOn(t *testing.T, d *Deck) bool {
	t.Helper()
	d.mu.Lock()
	on := d.config.GMByHand
	d.mu.Unlock()
	if loadConfig().GMByHand != on {
		t.Errorf("the setting in memory (%v) isn't the one saved", on)
	}
	return on
}

// The GM started by hand, ended: Setup's row offers its conversation (GET), and the click hires it through the engine
// from that conversation, forked, as Start here's GM keeping a conversation; then, and only then, Allow a General
// Manager started by hand is off. Start here's own hire of that same conversation is still refused: the GM started
// by hand's conversation is spared that refusal on this route alone (RT126GMRESUMEDR1 N8). The account's file is as
// it was.
func TestAdoptKeepsTheGMStartedByHandsConversation(t *testing.T) {
	d, e, r := adoptDeck(t)
	before := r.sum()
	if code, said, body := fromPage(t, d, http.MethodGet, "/setup/gm/adopt", nil); code != http.StatusOK ||
		said["session"] != resumeTestID || said["live"] != false || said["account"] != claudeDefaultName || said["before"] != "" {
		t.Fatalf("the offer: %d %s", code, body)
	}
	if code, text := pageCall(t, d, http.MethodPost, "/setup/hire/gm?resume="+resumeTestID); code != http.StatusConflict || !strings.Contains(text, "started by hand's") {
		t.Fatalf("Start here's hire of the GM started by hand's conversation: %d %q", code, text)
	}
	if !byHandOn(t, d) {
		t.Fatal("a refused hire switched the setting off")
	}
	code, said, body := adoptCall(t, d, "resume="+strings.ToUpper(resumeTestID))
	if code != http.StatusOK || said["hired"] != true || said["byHandOff"] != true {
		t.Fatalf("the adoption: %d %s", code, body)
	}
	got := registered(t)
	if len(got) != 1 || got[0].Role != gmRole || got[0].ResumedFrom != resumeTestID || !got[0].Worktree.none() {
		t.Fatalf("registry %+v", got)
	}
	if script := e.script(got[0]); !strings.Contains(script, "'--resume' '"+resumeTestID+"' '--fork-session' '--' 'Smolcorp started you again as ") {
		t.Errorf("the start:\n%s", script)
	}
	if byHandOn(t, d) {
		t.Error("Allow a General Manager started by hand is still on")
	}
	d.mu.Lock()
	remembered, gmByHand := d.gmHand.remembered, d.managerState()["gmByHand"]
	d.mu.Unlock()
	if remembered != "" || gmByHand != false {
		t.Errorf("the GM started by hand is still known: %q, %v", remembered, gmByHand)
	}
	if _, err := os.Stat(gmSessionPath()); err == nil {
		t.Error("gm-session is still there")
	}
	if code, said, _ := fromPage(t, d, http.MethodGet, "/setup/gm/adopt", nil); code != http.StatusOK || said["session"] != "" {
		t.Errorf("offered again after: %v", said)
	}
	startedAsItsOwn(t, d, got[0], r.folder)
	if r.sum() != before {
		t.Error("the account's transcript changed")
	}
}

// A failed try makes the core forget the GM started by hand (the hire's new token does): the page carries the id, and
// the next click needs nothing the core forgot. With several accounts and the transcript no longer heard of, the one
// account holding that conversation in the folder for your hires is the hire's.
func TestAdoptAfterTheCoreForgotNeedsOnlyTheID(t *testing.T) {
	d, _, r := adoptDeck(t)
	other := filepath.Join(homeDir, "accounts", "work")
	must(t, os.MkdirAll(other, 0o700))
	d.mu.Lock()
	d.config.ClaudeProfiles = []claudeProfile{{Name: "work", Dir: other}}
	d.gmHand = gmByHandState{}
	d.mu.Unlock()
	if code, said, body := adoptCall(t, d, "resume="+resumeTestID); code != http.StatusOK || said["hired"] != true {
		t.Fatalf("the adoption with the id alone: %d %s", code, body)
	}
	got := registered(t)
	if len(got) != 1 || got[0].ResumedFrom != resumeTestID || got[0].Account != "" && got[0].Account != claudeDefaultName {
		t.Fatalf("registry %+v", got)
	}
	startedAsItsOwn(t, d, got[0], r.folder)
}

// A GM started by hand from before this update (RT126GMRES-FINAL N1): its conversation is kept by the records only as
// one found in the folder for your hires at their first start (the GM ran on across the update, so its file is newer),
// or its file is dated before the records began (whether the core still remembers it or the page alone names it).
// Setup's row says it can't be kept, in place of its button, and the click is refused in the same words, never as "a
// desk's", with nothing made; the hire's own check of it (openSetupResume) says the same.
func TestAdoptSaysAConversationFromBeforeThisUpdateCantBeKept(t *testing.T) {
	d, e, r := adoptDeck(t)
	if offer := adoptOffer(t, d); offer["session"] != resumeTestID || offer["before"] != "" {
		t.Fatalf("the offer of a conversation since the update: %v", offer)
	}
	seeded := func() {
		recordsBeganAt(t, time.Now().Add(-time.Hour))
		must(t, updateRegistry(func(f *registryFile) {
			setHeardSessions(f, []heardSession{{ID: strings.ToUpper(resumeTestID), By: heardBeforeRecords}})
		}))
	}
	dated := func() {
		older := time.Now().Add(-time.Hour)
		must(t, os.Chtimes(r.transcript, older, older))
		recordsBeganAt(t, time.Now().Add(-time.Minute))
	}
	forgotten := func() {
		dated()
		d.mu.Lock()
		d.gmHand = gmByHandState{}
		d.mu.Unlock()
	}
	for _, c := range []struct {
		name    string
		before  func()
		offered bool
	}{{"in the records as found at their first start", seeded, true}, {"dated before the records", dated, true},
		{"dated before the records, named by the page alone", forgotten, false}} {
		t.Run(c.name, func(t *testing.T) {
			now := time.Now()
			c.before()
			t.Cleanup(func() {
				must(t, os.Chtimes(r.transcript, now, now))
				must(t, updateRegistry(func(f *registryFile) { setHeardSessions(f, nil) }))
				recordsBeganAt(t, now.Add(-time.Minute))
				d.mu.Lock()
				d.gmHand = gmByHandState{seen: true, session: resumeTestID, remembered: resumeTestID}
				d.mu.Unlock()
			})
			if c.offered {
				if offer := adoptOffer(t, d); offer["session"] != resumeTestID || offer["before"] != adoptBeforeUpdate {
					t.Errorf("the offer: %v", offer)
				}
			}
			code, _, body := adoptCall(t, d, "resume="+resumeTestID)
			if code != http.StatusConflict || body != adoptBeforeUpdate {
				t.Errorf("the click: %d %q", code, body)
			}
			if source, status, why := d.openSetupResume(resumeTestID, "", resumeTestID); source != nil || status != http.StatusConflict || why != adoptBeforeUpdate {
				if source != nil {
					source.Close()
				}
				t.Errorf("the hire's own check of it: %d %q", status, why)
			}
			if made := registered(t); slices.ContainsFunc(made, func(h Hire) bool { return h.Role == gmRole }) || e.tmux.ran("new-session") || !byHandOn(t, d) {
				t.Errorf("a refused adopt changed something: %+v", made)
			}
		})
	}
}

// RT126GMRES-OLDERR1 O1 and O5: while the records' bound is a clamped mark still ahead of now, a GM started by hand's
// conversation written today isn't called « from before this update »: the row, the click and the hire's own check say
// Smolcorp can't date it yet, and when it can. With an old mark that can't be read, they say it can't be dated at
// all. Nothing is made either way.
func TestAdoptSaysWhyItCantDateAConversationWhileTheOldMarkIsAhead(t *testing.T) {
	d, e, r := adoptDeck(t)
	old := time.Now().AddDate(0, 0, 30).Truncate(time.Millisecond)
	recordsBeganAt(t, old)
	now := time.Now()
	must(t, os.Chtimes(r.transcript, now, now)) // written today
	clock := fmt.Sprintf(adoptClockAhead, shownMoment(old, now))
	if strings.Contains(clock, "before this update") || !strings.Contains(clock, shownMoment(old, now)+".") {
		t.Fatalf("the words: %q", clock)
	}
	for _, c := range []struct {
		name, want string
		before     func()
	}{{"a clamped mark still ahead", clock, func() {}}, {"an old mark that can't be read", adoptUndated, func() {
		recordsBeganAt(t, now.Add(-time.Hour))
		must(t, updateRegistry(func(f *registryFile) { f.rest[recordsAheadField] = json.RawMessage(`"x"`) }))
	}}} {
		t.Run(c.name, func(t *testing.T) {
			c.before()
			if offer := adoptOffer(t, d); offer["session"] != resumeTestID || offer["before"] != c.want {
				t.Errorf("the offer: %v, want before %q", offer, c.want)
			}
			if code, _, body := adoptCall(t, d, "resume="+resumeTestID); code != http.StatusConflict || body != c.want {
				t.Errorf("the click: %d %q", code, body)
			}
			if source, status, why := d.openSetupResume(resumeTestID, "", resumeTestID); source != nil || status != http.StatusConflict || why != c.want {
				if source != nil {
					source.Close()
				}
				t.Errorf("the hire's own check of it: %d %q", status, why)
			}
			if made := registered(t); slices.ContainsFunc(made, func(h Hire) bool { return h.Role == gmRole }) || e.tmux.ran("new-session") || !byHandOn(t, d) {
				t.Errorf("a refused adopt changed something: %+v", made)
			}
		})
	}
}

// RT126GMRES-FINAL O1: while a General Manager is hired, its token is the hired one's, and what the core heard with it
// is no GM started by hand's: the click is refused before anything is read or made.
func TestAdoptIsRefusedWhileAGMIsHired(t *testing.T) {
	d, e, _ := adoptDeck(t)
	writeRegistryRows(t, Hire{ID: "g1", Name: "Boss", Role: gmRole, State: "working"})
	if code, _, body := adoptCall(t, d, "resume="+resumeTestID); code != http.StatusConflict || body != adoptGMHired {
		t.Errorf("with a GM hired: %d %q", code, body)
	}
	d.mu.Lock()
	remembered := d.gmHand.remembered
	d.mu.Unlock()
	if made := registered(t); len(made) != 1 || e.tmux.ran("new-session") || !byHandOn(t, d) || remembered != resumeTestID {
		t.Errorf("a refused adopt changed something: %+v, remembered %q", made, remembered)
	}
}

// Refused before anything is made, the setting turned, or the core's memory of the GM started by hand touched, each in
// its own words: no conversation named, named twice or in another spelling, not an id, the setting off, its session
// still running, another conversation than the one remembered, a desk's (the exemption is that one refusal alone),
// another account or another folder than the one its hooks named, a conversation stopped in a tool call.
func TestAdoptIsRefusedBeforeAnythingIsMade(t *testing.T) {
	d, e, r := adoptDeck(t)
	transcriptAt := func(account, folder string) func() {
		return func() {
			d.mu.Lock()
			defer d.mu.Unlock()
			d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "session_id": resumeTestID, "cwd": folder,
				"transcript_path": filepath.Join(account, "projects", claudeProjectName(folder), resumeTestID+".jsonl")}, Claude, "tty:/dev/ttys009", "", 1)
			d.sessions.Prune(func(string) bool { return false }, float64(time.Now().UnixMilli())) // its tab closed: heard of, not live
		}
	}
	elsewhere := filepath.Join(homeDir, "Elsewhere")
	for _, c := range []struct {
		name   string
		before func()
		query  string
		status int
		want   string
	}{
		{"no conversation named", nil, "account=", http.StatusBadRequest, adoptNoResume},
		{"named twice", nil, "resume=" + resumeTestID + "&resume=" + sessionID(0x71), http.StatusBadRequest, adoptNoResume},
		{"in another spelling", nil, "Resume=" + resumeTestID, http.StatusBadRequest, adoptNoResume},
		{"beside another spelling", nil, "resume=" + resumeTestID + "&reſume=" + sessionID(0x71), http.StatusBadRequest, adoptNoResume},
		{"not an id", nil, "resume=" + url.QueryEscape("../../x"), http.StatusBadRequest, "isn't a Claude Code conversation's id"},
		{"the setting off", func() {
			d.mu.Lock()
			d.config.GMByHand = false
			d.mu.Unlock()
		}, "resume=" + resumeTestID, http.StatusConflict, adoptNoByHand},
		{"still running", func() {
			d.mu.Lock()
			d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "session_id": resumeTestID, "cwd": r.folder}, Claude, "tty:/dev/ttys009", "", 1)
			d.mu.Unlock()
		}, "resume=" + resumeTestID, http.StatusConflict, adoptStillRunning},
		{"another conversation", nil, "resume=" + sessionID(0x72), http.StatusConflict, adoptNotItsOwn},
		{"a desk's", func() {
			must(t, updateRegistry(func(f *registryFile) {
				f.hires = append(f.hires, Hire{ID: "f9", Name: "Dev", Role: "developer", Folder: keptPath("/x"), State: "fired", Session: resumeTestID})
			}))
		}, "resume=" + resumeTestID, http.StatusConflict, "a Smolcorp desk's"},
		{"another account than its hooks named", transcriptAt(r.account, r.folder), "resume=" + resumeTestID + "&account=work", http.StatusConflict, "works on your Claude account " + claudeDefaultName + ", not work"},
		{"an account Smolcorp doesn't know", transcriptAt(filepath.Join(homeDir, ".claude-unknown"), r.folder), "resume=" + resumeTestID, http.StatusConflict, "a Claude folder Smolcorp doesn't know"},
		{"another folder", transcriptAt(r.account, elsewhere), "resume=" + resumeTestID, http.StatusConflict, "not in your hires' folder"},
		// After an /exit the core has forgotten where it worked: no account holds it in the folder for your hires
		// (RT126GMRES-R4 O3).
		{"forgotten, in another folder", func() { must(t, os.Remove(r.transcript)) }, "resume=" + resumeTestID, http.StatusConflict,
			"Your General Manager's conversation isn't in your hires' folder " + shownInWords(r.folder) + ": it works in another folder."},
		{"stopped in a tool call", func() {
			r.write(r.Text + r.row(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant",
				"content": []any{map[string]any{"type": "tool_use", "id": "toolu_y", "name": "Bash", "input": map[string]any{}}}}}))
		}, "resume=" + resumeTestID, http.StatusConflict, resumeMidCall},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := r.Text
			if c.before != nil {
				c.before()
			}
			t.Cleanup(func() {
				r.write(text)
				must(t, updateRegistry(func(f *registryFile) { f.hires = nil }))
				d.mu.Lock()
				d.config.GMByHand = true
				d.sessions = NewSessions()
				d.gmHand = gmByHandState{seen: true, session: resumeTestID, remembered: resumeTestID}
				d.mu.Unlock()
			})
			code, _, said := adoptCall(t, d, c.query)
			if code != c.status || !strings.Contains(said, c.want) {
				t.Errorf("%d %q, want %d %q", code, said, c.status, c.want)
			}
			d.mu.Lock()
			on, remembered := d.config.GMByHand, d.gmHand.remembered
			d.mu.Unlock()
			if made := registered(t); slices.ContainsFunc(made, func(h Hire) bool { return h.Role == gmRole }) || e.tmux.ran("new-session") {
				t.Errorf("something was made: rows %+v, tmux %v", made, e.tmux.ran("new-session"))
			}
			if c.name != "the setting off" && (!on || remembered != resumeTestID) {
				t.Errorf("the setting (%v) or the GM started by hand (%q) changed", on, remembered)
			}
		})
	}
}

// The account comes from the transcript the core heard while it still knows it (a confirmed account's, and only the
// one named), else from the request, else from the one account holding that conversation in the folder for your hires.
func TestAdoptsAccountIsTheOneItsHooksNamed(t *testing.T) {
	r := newResumeRig(t)
	other := filepath.Join(homeDir, "accounts", "work")
	must(t, os.MkdirAll(filepath.Join(other, "projects", claudeProjectName(r.folder)), 0o700))
	saved := []claudeProfile{{Name: "work", Dir: other}}
	heard := filepath.Join(other, "projects", claudeProjectName(r.folder), resumeTestID+".jsonl")
	check := func(name, transcript, asked, want string, status int) {
		t.Helper()
		got, code, why := adoptAccount(resumeTestID, transcript, asked, r.folder, r.folder, saved)
		if got != want || code != status || status != 0 && !strings.Contains(why, "Set that folder for your hires first") && transcript == "" {
			t.Errorf("%s: %q %d %q, want %q %d", name, got, code, why, want, status)
		}
	}
	check("heard on work", heard, "", "work", 0)
	check("heard on work, work named", heard, "work", "work", 0)
	check("heard on work, another named", heard, claudeDefaultName, "", http.StatusConflict)
	check("heard on an unknown folder", filepath.Join(homeDir, ".claude-x", "projects", "p", resumeTestID+".jsonl"), "", "", http.StatusConflict)
	check("forgotten, found on the default account alone", "", "", claudeDefaultName, 0)
	// Not on the account named, there in the folder for your hires: §4 step 4's words, not the hire's 404 (O3).
	check("forgotten, work named, not there", "", "work", "", http.StatusConflict)
	check("forgotten, a name Smolcorp doesn't know", "", "nobody's", "nobody's", 0)
	must(t, os.WriteFile(heard, []byte(r.Text), 0o600))
	check("forgotten, work named", "", "work", "work", 0)
	// On two accounts: none picked, so the hire asks which.
	check("on two accounts", "", "", "", 0)
	// On none: the words, whichever account (O3).
	must(t, os.Remove(heard))
	must(t, os.Remove(r.transcript))
	check("on none", "", "", "", http.StatusConflict)
}

// The conversation is read as the hire reads it: one "resume", in that spelling, once.
func TestAdoptReadsResumeAsTheHireReadsIt(t *testing.T) {
	for query, want := range map[string]string{
		"resume=a":             "a",
		"resume=a&account=b":   "a",
		"":                     "",
		"resume=":              "",
		"resume=a&resume=b":    "",
		"RESUME=a":             "",
		"resume=a&Resume=a":    "",
		"re%C5%BFume=a":        "",
		"resume=a&re%C5%BFume": "",
	} {
		values, _ := url.ParseQuery(query)
		got, ok := adoptResumeOf(values)
		if got != want || ok != (want != "") {
			t.Errorf("%q: %q %v, want %q", query, got, ok, want)
		}
	}
}

// Its two routes are the page's alone (RT126GMRESUMED N7): never the GM's token, though /setup/gm/* lets it in, a
// tool's key, a hire's, nobody, an MCP key or a night job; and no phone route reaches them.
func TestAdoptsRoutesAreThePagesAlone(t *testing.T) {
	d := newTestDeck(t)
	managerOn(d)
	gm, hireKey := withGMAndAHire(t, d)
	for _, method := range []string{"GET", "POST"} {
		for _, who := range allCallers {
			if got := routeAllows(who, method, "/setup/gm/adopt"); got != (who == callerPage) {
				t.Errorf("routeAllows(%s, %s) = %v", who.name(), method, got)
			}
			c := asCaller(who, gm, hireKey)
			c.method, c.target, c.host, c.from = method, "/setup/gm/adopt?resume="+resumeTestID, "localhost:7710", thisComputer
			c.headers = mergeHeaders(c.headers, map[string]string{setupHeader: "1"})
			w := serve(t, d, c)
			switch {
			case who == callerPage && (method == "GET" && w.Code != 200 || method == "POST" && w.Code != http.StatusConflict):
				t.Errorf("%s as the page: %d %s", method, w.Code, w.Body)
			case who == callerNobody && w.Code != 401, who != callerPage && who != callerNobody && w.Code != 403:
				t.Errorf("%s as %s: %d %s", method, who.name(), w.Code, w.Body)
			}
			if who == callerPage && method == "GET" {
				var answer map[string]any
				if json.Unmarshal(w.Body.Bytes(), &answer) != nil || len(answer) != 5 || answer["session"] != "" || answer["said"] != "" || answer["before"] != "" {
					t.Errorf("GET's answer without the Mac app: %s", w.Body)
				}
			}
		}
		for _, a := range []actor{mcpActor("claude-desktop"), nightActor("n1"), actorGM, actorHire, actorTool} {
			if v := d.decide(a, action{route: &routeAsk{method: method, path: "/setup/gm/adopt"}}); v.allowed() {
				t.Errorf("%s may use %s /setup/gm/adopt", a, method)
			}
		}
	}
	for _, route := range everyPhoneRoute {
		if strings.HasPrefix(route[1], "/setup/gm/adopt") {
			t.Errorf("an adopt route is a phone route: %v", route)
		}
	}
	// Where Smolcorp has its own Settings window, a browser's Setup beside it doesn't read the GM started by hand's
	// conversation or its account either (RT126GMRES-R4 O2).
	hostedByTheMacApp(d)
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if got := d.windowOnlyRefusal(sessionRequest(method, "/setup/gm/adopt", browserSession(d)), callerPage); got == "" || method == http.MethodGet && got != windowOnlyRead {
			t.Errorf("%s from a browser's Setup beside the window: %q", method, got)
		}
		if got := d.windowOnlyRefusal(sessionRequest(method, "/setup/gm/adopt", windowSession(d)), callerPage); got != "" {
			t.Errorf("%s from Smolcorp's own window: %q", method, got)
		}
	}
}

// A General Manager's login asks while a hired one's row is open: its ask names the hired one its Allow stops
// (DSGMRESUME §4), for the page alone; with no hired one open, it doesn't.
func TestAGMLoginsAskNamesTheHiredGMItStops(t *testing.T) {
	d := newTestDeck(t)
	if _, why := d.asks.add(askGM, "/work/gm", askAsker{}); why != "" {
		t.Fatal(why)
	}
	stops := func() any {
		t.Helper()
		_, state, body := fromPage(t, d, http.MethodGet, "/setup/state", nil)
		asks, _ := state["terminalAsks"].([]any)
		if len(asks) != 1 {
			t.Fatalf("the asks: %s", body)
		}
		return asks[0].(map[string]any)["stops"]
	}
	if got := stops(); got != nil {
		t.Errorf("with no hired GM: %v", got)
	}
	must(t, updateRegistry(func(f *registryFile) {
		f.hires = append(f.hires, Hire{ID: "g1", Name: "General Manager", Nickname: "Ada", Role: gmRole, Folder: keptPath("/x"), State: "working"})
	}))
	if got := stops(); got != "Ada" {
		t.Errorf("with Ada hired: %v", got)
	}
	must(t, updateRegistry(func(f *registryFile) { f.hires[0].State = "fired" }))
	if got := stops(); got != nil {
		t.Errorf("with Ada fired: %v", got)
	}
}

// Setup's manager row: the button and its line before the click, the id the page keeps for Try again, every word the
// core says put in as text, never markup; and the login ask's line naming the hired GM it stops.
func TestSetupsAdoptRowSaysTheCoresWordsAsText(t *testing.T) {
	data, err := os.ReadFile("../Resources/web/setup.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	for _, want := range []string{
		`<button class="btn" id="gm-adopt-go">Make this my hired General Manager, keeping its conversation</button>`,
		"readGmAdopt(!gm);",
		`fetch('/setup/gm/adopt', { cache: 'no-store', headers: setupHeaders() })`,
		"fetch(`/setup/gm/adopt?resume=${encodeURIComponent(a.session)}${account ? `&account=${encodeURIComponent(account)}` : ''}`,",
		"else if (a && gmAdopt.failed) gmAdopt = { ...gmAdopt, live: !!a.live };",
		"$('gm-adopt-line').textContent = a.before || (a.live ? 'Quit your General Manager in Terminal (type /exit), then click here.' : ADOPT_LINE);",
		"$('gm-adopt-go').hidden = !!a.before;",
		"if (!a.session || a.live || a.running || a.before) return;",
		"live: !!a.live, before: a.before || '' };",
		"$('gm-adopt-said').textContent = a.said;",
		"if (a && a.said && !gmAdopt.running) gmAdopt = { ...gmAdopt, said: a.said };",
		"turns off Allow a General Manager started by hand. ",
		"goes to your General Manager, who reads all of it.",
		": ask.stops ? `Allowing this stops your hired General Manager ${ask.stops}.` : 'It gets a new token: a General Manager already running stops working.';",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("setup.html lacks %q", want)
		}
	}
	if strings.Contains(page, "gm-adopt-said').innerHTML") || strings.Contains(page, "gm-adopt-line').innerHTML") {
		t.Error("the row puts words in as markup")
	}
}

// adoptOffer is GET /setup/gm/adopt's answer.
func adoptOffer(t *testing.T, d *Deck) map[string]any {
	t.Helper()
	code, said, body := fromPage(t, d, http.MethodGet, "/setup/gm/adopt", nil)
	if code != http.StatusOK {
		t.Fatalf("the offer: %d %s", code, body)
	}
	return said
}

// N1 (RT126GMRES-R4): the adopted GM never says it started, after the click's 200. The adopt is undone: its failed row
// no longer names the conversation (its desk never did), "by hand" is on again, the conversation is the GM started by
// hand's again and Setup's row offers it and says why; Start here's own hire of it is refused as before the click,
// and Try again hires it, this time for good.
func TestAnAdoptedGMsFailedStartGivesItsConversationBack(t *testing.T) {
	d, _, r := adoptDeck(t)
	adoptWithin(d, 150*time.Millisecond) // nothing answers its start
	if code, said, body := adoptCall(t, d, "resume="+resumeTestID); code != http.StatusOK || said["byHandOff"] != true {
		t.Fatalf("the adoption: %d %s", code, body)
	}
	d.watching.Wait()
	got := registered(t)
	if len(got) != 1 || got[0].State != "failed" || got[0].ResumedFrom != "" {
		t.Fatalf("its row after a start that never came: %+v", got)
	}
	if !byHandOn(t, d) {
		t.Fatal("Allow a General Manager started by hand is still off")
	}
	offer := adoptOffer(t, d)
	if said, _ := offer["said"].(string); offer["session"] != resumeTestID ||
		!strings.HasPrefix(said, "Your hired General Manager didn't start going on with its conversation: ") ||
		!strings.HasSuffix(said, "Allow a General Manager started by hand is on again: carry on with it in Terminal, or try again here.") {
		t.Errorf("the offer after: %v", offer)
	}
	if _, err := os.Stat(gmSessionPath()); err == nil {
		t.Error("gm-session was written: no file keeps the GM started by hand's session (RT126GMRES-FINAL O2)")
	}
	if code, text := pageCall(t, d, http.MethodPost, "/setup/hire/gm?resume="+resumeTestID); code != http.StatusConflict || !strings.Contains(text, "started by hand's") {
		t.Errorf("Start here's hire of it after: %d %q", code, text)
	}
	adoptWithin(d, 30*time.Second)
	d.mu.Lock()
	d.lastHire = time.Time{} // the owner reads the row's words first: the minute between two hires is long gone
	d.mu.Unlock()
	if code, said, body := adoptCall(t, d, "resume="+resumeTestID); code != http.StatusOK || said["byHandOff"] != true {
		t.Fatalf("Try again: %d %s", code, body)
	}
	if offer := adoptOffer(t, d); offer["said"] != "" || offer["session"] != "" {
		t.Errorf("the offer once hired again: %v", offer)
	}
	got = registered(t)
	if len(got) != 2 || got[1].State != "starting" || got[1].ResumedFrom != resumeTestID {
		t.Fatalf("registry after Try again: %+v", got)
	}
	startedAsItsOwn(t, d, got[1], r.folder)
	if byHandOn(t, d) {
		t.Error("by hand is on again after a start that worked")
	}
}

// N1, its other half: the adopted GM's start check refuses it, its desk having named the conversation it was resumed
// from as its own. That id stays a desk's, as any a desk named; "by hand" is on again all the same, so the owner
// carries on with it in Terminal, and Setup's row says so, offering no Try again.
func TestAnAdoptedGMRefusedAtItsStartTurnsByHandBackOn(t *testing.T) {
	d, _, r := adoptDeck(t)
	if code, said, body := adoptCall(t, d, "resume="+resumeTestID); code != http.StatusOK || said["byHandOff"] != true {
		t.Fatalf("the adoption: %d %s", code, body)
	}
	hire := registered(t)[0]
	own := filepath.Join(deskClaudeFolder(supportDir, hire.ID), "projects", claudeProjectName(r.folder))
	d.ingestAs(currentHookDesks(), hire.ID, deskHookEvent("SessionStart", resumeTestID, r.folder, filepath.Join(own, resumeTestID+".jsonl")),
		"claude", "headless:"+hire.ID, r.folder, 0, "", nowMillis())
	d.watching.Wait()
	if row := rowOf(t, hire.ID); row.State != "failed" || row.ResumedFrom != resumeTestID || !strings.Contains(row.Notes, "didn't start this conversation as Smolcorp expects") {
		t.Fatalf("its row: %+v", row)
	}
	if !byHandOn(t, d) {
		t.Fatal("Allow a General Manager started by hand is still off")
	}
	if offer := adoptOffer(t, d); offer["session"] != "" ||
		!strings.HasSuffix(offer["said"].(string), "Allow a General Manager started by hand is on again: carry on with it in Terminal.") {
		t.Errorf("the offer after: %v", offer)
	}
	if code, text := pageCall(t, d, http.MethodPost, "/setup/hire/gm?resume="+resumeTestID); code != http.StatusConflict || !strings.Contains(text, "a Smolcorp desk's") {
		t.Errorf("Start here's hire of it after: %d %q", code, text)
	}
}

// N1: the owner's own switch stands. Switched by hand while the adopted GM was starting, it isn't turned back.
func TestAnAdoptedGMsFailedStartLeavesTheOwnersSwitchAlone(t *testing.T) {
	d, _, _ := adoptDeck(t)
	adoptWithin(d, 150*time.Millisecond)
	if code, _, body := adoptCall(t, d, "resume="+resumeTestID); code != http.StatusOK {
		t.Fatalf("the adoption: %d %s", code, body)
	}
	if code, _, body := fromPage(t, d, http.MethodPost, "/setup/gm/by-hand?enabled=0", nil); code != http.StatusOK {
		t.Fatalf("by hand off: %d %s", code, body)
	}
	d.watching.Wait()
	if byHandOn(t, d) || adoptOffer(t, d)["said"] != "" {
		t.Errorf("turned back on, or said so, over the owner's switch: %v", adoptOffer(t, d))
	}
	if got := registered(t); len(got) != 1 || got[0].ResumedFrom != "" {
		t.Errorf("its row still names the conversation its desk never had: %+v", got)
	}
}

// N2 (RT126GMRES-R4): a General Manager's login Allowed while the adopt's hire is under way is refused, so no token
// given then goes on working once "by hand" is off: the click holds d.gmHiring until it is.
func TestAGMLoginIsRefusedWhileTheAdoptsHireIsUnderWay(t *testing.T) {
	d, _, r := adoptDeck(t)
	var key, why string
	asked := false
	d.mu.Lock()
	run := d.engine.Tmux
	d.engine.Tmux = func(args []string) (string, int, bool) {
		if len(args) > 2 && args[2] == "new-session" && !asked {
			asked = true
			key, why = d.keyForAsk(askGM) // the owner's Allow, in the middle of the hire
		}
		return run(args)
	}
	d.mu.Unlock()
	if code, said, body := adoptCall(t, d, "resume="+resumeTestID); code != http.StatusOK || said["byHandOff"] != true {
		t.Fatalf("the adoption: %d %s", code, body)
	}
	if !asked {
		t.Fatal("the hire started no tmux session")
	}
	d.mu.Lock()
	works := key != "" && d.isGMToken(key)
	d.mu.Unlock()
	if key != "" || why != gmBeingHired || works {
		t.Errorf("an Allow during the hire: key given %v (working %v), %q", key != "", works, why)
	}
	if key, why := d.keyForAsk(askGM); key != "" || why == gmBeingHired {
		t.Errorf("an Allow after, by hand off: key given %v, %q", key != "", why)
	}
	// Start here's own GM hire holds it too: no Allow while it runs.
	d.gmHiring.Lock()
	key, why = d.keyForAsk(askGM)
	d.gmHiring.Unlock()
	if key != "" || why != gmBeingHired {
		t.Errorf("an Allow during Start here's hire: key given %v, %q", key != "", why)
	}
	startedAsItsOwn(t, d, registered(t)[0], r.folder)
}

// O1 (RT126GMRES-R4): with the records' key held, the click is refused before anything: switching "by hand" off at
// the end couldn't be saved. No hire is begun, and the token, the setting and the core's
// memory stay.
func TestAdoptIsRefusedWhileTheRecordsKeyIsHeld(t *testing.T) {
	d, e, _ := adoptDeck(t)
	token := tokenNow(t, d)
	records.mu.Lock()
	was := records.state
	records.state = recordsUnreadable
	records.mu.Unlock()
	t.Cleanup(func() {
		records.mu.Lock()
		records.state = was
		records.mu.Unlock()
	})
	earlier := time.Now().Add(-time.Hour)
	d.mu.Lock()
	d.lastHire = earlier
	d.mu.Unlock()
	if code, _, said := adoptCall(t, d, "resume="+resumeTestID); code != http.StatusConflict || said != recordsHeldAnswer {
		t.Errorf("%d %q, want 409 %q", code, said, recordsHeldAnswer)
	}
	if made := registered(t); len(made) != 0 || e.tmux.ran("new-session") {
		t.Errorf("something was made: rows %+v", made)
	}
	// Not even begun: a hire begun marks its time and, refused, clears it (hire.go).
	d.mu.Lock()
	last := d.lastHire
	d.mu.Unlock()
	if !last.Equal(earlier) {
		t.Errorf("a hire was begun: the last hire's time is %v", last)
	}
	d.mu.Lock()
	on, remembered, manager, hiring := d.config.GMByHand, d.gmHand.remembered, d.config.ManagerEnabled, d.config.HiringEnabled
	d.mu.Unlock()
	if !on || remembered != resumeTestID || tokenNow(t, d) != token || !manager || !hiring {
		t.Errorf("changed: by hand %v, remembered %q, token kept %v, manager %v, hiring %v", on, remembered, tokenNow(t, d) == token, manager, hiring)
	}
}

// O4 (RT126GMRES-R4): a live session with that id is refused in the click's own words, quit it first, even once the
// core has forgotten the GM started by hand.
func TestAdoptSaysQuitFirstOfAnyLiveSessionWithItsID(t *testing.T) {
	d, e, r := adoptDeck(t)
	d.mu.Lock()
	d.gmHand = gmByHandState{}
	d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "session_id": resumeTestID, "cwd": r.folder}, Claude, "tty:/dev/ttys009", "", 1)
	d.mu.Unlock()
	if code, _, said := adoptCall(t, d, "resume="+resumeTestID); code != http.StatusConflict || said != adoptStillRunning {
		t.Errorf("%d %q, want 409 %q", code, said, adoptStillRunning)
	}
	if made := registered(t); len(made) != 0 || e.tmux.ran("new-session") || !byHandOn(t, d) {
		t.Errorf("something changed: rows %+v", made)
	}
}
