//go:build !windows

package desktop

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// FXGMRES-OLDER: the owner's conversations from before Smolcorp's records of its desks' conversations. A Mac that
// never had a desk marks the records as always begun; elsewhere they are listed apart, under Older, and only the
// owner's own page may keep one; Setup says how many there are and since when; and a General Manager is told nothing
// of them but that they are in Setup. Every row works on a stand-in home and support folder, and starts nothing real.

// olderList is the page's GET /setup/conversations with query, its list and its headers.
func olderList(t *testing.T, d *Deck, query string) (int, []conversationEntry, http.Header, string) {
	t.Helper()
	w := serve(t, d, call{method: http.MethodGet, target: "/setup/conversations" + query, host: "localhost:7710", from: thisComputer,
		headers: map[string]string{setupHeader: "1"}})
	var list []conversationEntry
	if w.Code == http.StatusOK {
		if err := json.Unmarshal(w.Body.Bytes(), &list); err != nil {
			t.Fatalf("the list isn't JSON: %v\n%s", err, w.Body)
		}
	}
	return w.Code, list, w.Header(), strings.TrimSpace(w.Body.String())
}

// entryIDs are the list's ids, each with " older" after it when it is in the Older group.
func entryIDs(list []conversationEntry) []string {
	got := []string{}
	for _, e := range list {
		if e.Older {
			got = append(got, e.ID+" older")
		} else {
			got = append(got, e.ID)
		}
	}
	return got
}

// noMark takes the records' mark out of the registry, as on a Mac before its first look.
func noMark(t *testing.T) {
	t.Helper()
	must(t, updateRegistry(func(f *registryFile) { delete(f.rest, heardSessionsSinceField) }))
}

// dated sets the file at path's date to at.
func dated(t *testing.T, path string, at time.Time) {
	t.Helper()
	must(t, os.Chtimes(path, at, at))
}

// (a), RT126GMRES-INTR1 N1's probe as a row: a Mac with no hire ever, no mark, and the owner's conversation in the
// folder for hires last written 24 h ago. The first look marks the records as always begun, so the conversation is
// listed (not as older), and Start here's General Manager keeps it.
func TestAMacThatNeverHadADeskKeepsTheOwnersEarlierConversations(t *testing.T) {
	d, _, r := gmKeepDeck(t)
	d.engine.Within = 30 * time.Second // its start check below answers it
	dated(t, r.transcript, time.Now().Add(-24*time.Hour))
	if _, marked := readRegistry(registryPath(), false).rest[heardSessionsSinceField]; marked {
		t.Fatal("the rig starts with a mark")
	}
	code, list, header, body := olderList(t, d, "?older=1")
	if code != http.StatusOK || !slices.Equal(entryIDs(list), []string{resumeTestID}) {
		t.Fatalf("Start here's list: %d %v %s", code, entryIDs(list), body)
	}
	if header.Get(conversationsOlderHeader) != "0" || header.Get(conversationsSinceHeader) != strconv.FormatInt(recordsAlways, 10) {
		t.Errorf("the headers: older %q since %q", header.Get(conversationsOlderHeader), header.Get(conversationsSinceHeader))
	}
	if began, marked := recordsMark(readRegistry(registryPath(), false)); !marked || began.UnixMilli() != recordsAlways {
		t.Errorf("the mark: %v %v, want always", began, marked)
	}
	if code, text := pageCall(t, d, http.MethodPost, "/setup/hire/gm?resume="+resumeTestID); code != http.StatusNoContent {
		t.Fatalf("the hire keeping it: %d %q", code, text)
	}
	got := registered(t)
	if len(got) != 1 || got[0].ResumedFrom != resumeTestID {
		t.Fatalf("registry %+v", got)
	}
	own := filepath.Join(deskClaudeFolder(supportDir, got[0].ID), "projects", claudeProjectName(r.folder))
	fresh := sessionID(0xf1)
	if !d.ingestAs(currentHookDesks(), got[0].ID, deskHookEvent("SessionStart", fresh, r.folder, filepath.Join(own, fresh+".jsonl")), "claude", "headless:"+got[0].ID, r.folder, 0, "", nowMillis()) {
		t.Fatal("its first event was refused")
	}
	d.watching.Wait()
	// Marked once: a later desk's conversations are the records' to keep.
	if began, _ := recordsMark(readRegistry(registryPath(), false)); began.UnixMilli() != recordsAlways {
		t.Errorf("the mark after the hire: %v", began)
	}
}

// (a), any one sign of an earlier desk (fail closed): the first look writes the normal mark, this core's start, and
// the owner's conversation from 24 h ago is older, listed apart only with older=1. A start that finds conversations
// in the folder for hires on a Mac with no such sign marks always and keeps none of them as a desk's.
func TestAnySignOfAnEarlierDeskMarksTheRecordsAsUsual(t *testing.T) {
	for _, c := range []struct {
		name string
		sign func(t *testing.T)
	}{
		{"a fired hire in the registry", func(t *testing.T) {
			must(t, updateRegistry(func(f *registryFile) { f.hires = append(f.hires, Hire{ID: "f1", Role: "developer", State: "fired"}) }))
		}},
		{"a hire's key", func(t *testing.T) {
			must(t, updateRegistry(func(f *registryFile) { f.keys = map[string]string{"f1": "stand-in"} }))
		}},
		{"a hire's hook key", func(t *testing.T) {
			must(t, updateRegistry(func(f *registryFile) { f.hookKeys = map[string]string{"f1": "stand-in"} }))
		}},
		{"a conversation in the records", func(t *testing.T) {
			must(t, updateRegistry(func(f *registryFile) { setHeardSessions(f, []heardSession{{ID: sessionID(0x5e), By: "w1"}}) }))
		}},
		{"the hires folder", func(t *testing.T) { must(t, os.MkdirAll(filepath.Join(supportDir, "hires"), 0o700)) }},
		{"a registry set aside", func(t *testing.T) {
			must(t, os.WriteFile(filepath.Join(supportDir, "registry.broken.json"), []byte("{"), 0o600))
		}},
		{"a desk in sessions.json", func(t *testing.T) {
			must(t, os.WriteFile(sessionsFile, []byte(`{"sessions":[{"id":"`+sessionID(0x5f)+`","desk":"f1"}]}`), 0o600))
		}},
		{"a sessions.json that can't be read", func(t *testing.T) { must(t, os.WriteFile(sessionsFile, []byte("{"), 0o600)) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newConvoRig(t)
			r.d.saveSessions() // whatever the deck keeps in sessions.json, before the sign's own
			transcript := filepath.Join(homeDir, ".claude", "projects", claudeProjectName(r.folder), resumeTestID+".jsonl")
			dated(t, transcript, time.Now().Add(-24*time.Hour))
			noMark(t)
			c.sign(t)
			if code, list, header, body := olderList(t, r.d, ""); code != http.StatusOK || len(list) != 0 || header.Get(conversationsOlderHeader) != "1" {
				t.Errorf("the list: %d %v %s, older %q", code, entryIDs(list), body, header.Get(conversationsOlderHeader))
			}
			if began, marked := recordsMark(readRegistry(registryPath(), false)); !marked || began.UnixMilli() != coreStartedAt.UnixMilli() {
				t.Errorf("the mark: %v %v, want this core's start %v", began, marked, coreStartedAt)
			}
			if code, list, _, body := olderList(t, r.d, "?older=1"); code != http.StatusOK || !slices.Equal(entryIDs(list), []string{resumeTestID + " older"}) {
				t.Errorf("with older=1: %d %v %s", code, entryIDs(list), body)
			}
		})
	}
	t.Run("the first start's seed, no sign", func(t *testing.T) {
		isolate(t)
		folder := filepath.Join(homeDir, "hires")
		must(t, os.MkdirAll(folder, 0o700))
		id := sessionID(0xbef5)
		writeTranscript(t, filepath.Join(homeDir, ".claude"), folder, id)
		seedHeardSessions(folder, nil)
		f := readRegistry(registryPath(), false)
		if began, marked := recordsMark(f); !marked || began.UnixMilli() != recordsAlways || len(heardSessions(f)) != 0 {
			t.Errorf("the seed: mark %v %v, list %+v", began, marked, heardSessions(f))
		}
	})
}

// (b) and N2: those from before the records are left out of the list, counted in its headers with when the records
// began, its shape as it was; with older=1 they follow it, each marked older, with its title, first prompt, date and
// folder. One a Smolcorp start message opens is never among them, nor counted (RT126GMRES-OLDER O3); one the records
// say a desk wrote is neither listed nor counted.
func TestOlderConversationsAreListedApartWithTheirWords(t *testing.T) {
	c := newConvoRig(t)
	since := time.Now().Add(-time.Hour) // the rig's own conversation was written since
	recordsBeganAt(t, since)
	older, deskStart, desks := sessionID(0x01de1), sessionID(0x01de2), sessionID(0x01de3)
	c.putAt(older, time.Now().Add(-48*time.Hour), userSays("Fix the totals on the invoice page"), assistantSays("Done."), titled("custom-title", "Invoice totals"))
	c.putAt(deskStart, time.Now().Add(-49*time.Hour), userSays("Smolcorp started you again as Janitor, in a folder; your earlier conversation is above."))
	c.putAt(desks, time.Now().Add(-50*time.Hour), userSays("a desk's own words"))
	must(t, updateRegistry(func(f *registryFile) {
		f.hires = append(f.hires, Hire{ID: "f1", Role: "developer", State: "fired", Sessions: desks})
	}))
	code, list, header, body := olderList(t, c.d, "")
	if code != http.StatusOK || !slices.Equal(entryIDs(list), []string{resumeTestID}) || strings.Contains(body, `"older"`) || strings.Contains(body, `"prompt"`) {
		t.Errorf("the list: %d %v %s", code, entryIDs(list), body)
	}
	if header.Get(conversationsOlderHeader) != "1" || header.Get(conversationsSinceHeader) != strconv.FormatInt(since.UnixMilli(), 10) {
		t.Errorf("the headers: older %q since %q, want 1 and %d", header.Get(conversationsOlderHeader), header.Get(conversationsSinceHeader), since.UnixMilli())
	}
	code, list, header, body = olderList(t, c.d, "?older=1")
	if code != http.StatusOK || !slices.Equal(entryIDs(list), []string{resumeTestID, older + " older"}) || header.Get(conversationsOlderHeader) != "1" {
		t.Fatalf("with older=1: %d %v %s", code, entryIDs(list), body)
	}
	if e := list[1]; e.Title != "Invoice totals" || e.TitleIs != "title" || e.Prompt != "Fix the totals on the invoice page" || e.Folder != c.folder ||
		e.Mark != "" || time.Since(e.Modified) < 47*time.Hour {
		t.Errorf("the older one: %+v", e)
	}
}

// (b): the owner's page keeps an older conversation, by their own click, on Start here's General Manager and on
// setup's hire sheet, every other check as for any.
func TestTheOwnersPageKeepsAnOlderConversation(t *testing.T) {
	t.Run("Start here", func(t *testing.T) {
		d, _, r := gmKeepDeck(t)
		d.engine.Within = 30 * time.Second
		recordsBeganAt(t, time.Now().Add(-time.Minute))
		dated(t, r.transcript, time.Now().Add(-48*time.Hour))
		if code, text := pageCall(t, d, http.MethodPost, "/setup/hire/gm?resume="+resumeTestID); code != http.StatusNoContent {
			t.Fatalf("the hire: %d %q", code, text)
		}
		got := registered(t)
		if len(got) != 1 || got[0].ResumedFrom != resumeTestID {
			t.Fatalf("registry %+v", got)
		}
		own := filepath.Join(deskClaudeFolder(supportDir, got[0].ID), "projects", claudeProjectName(r.folder))
		fresh := sessionID(0xf2)
		if !d.ingestAs(currentHookDesks(), got[0].ID, deskHookEvent("SessionStart", fresh, r.folder, filepath.Join(own, fresh+".jsonl")), "claude", "headless:"+got[0].ID, r.folder, 0, "", nowMillis()) {
			t.Fatal("its first event was refused")
		}
		d.watching.Wait()
	})
	t.Run("the hire sheet", func(t *testing.T) {
		d, _, _ := engineDeck(t)
		letGo := sheetWatchHeld(t, d)
		folder := filepath.Join(homeDir, "notes")
		must(t, os.MkdirAll(folder, 0o700))
		folder = physical(folder)
		r := sheetConversation(t, folder)
		recordsBeganAt(t, time.Now().Add(-time.Minute))
		dated(t, r.transcript, time.Now().Add(-48*time.Hour))
		body := `{"role":"janitor","folder":` + jsonText(folder) + `,"resume":"` + resumeTestID + `"}`
		if code, text := sheetHire(t, d, "/setup/hire", "", body); code != http.StatusOK {
			t.Fatalf("the hire: %d %q", code, text)
		}
		if got := registered(t); len(got) != 1 || got[0].ResumedFrom != resumeTestID {
			t.Errorf("registry %+v", got)
		}
		letGo()
	})
}

// (b): every caller but the page is refused an older conversation on the owner's hire paths, as any conversation
// (the page's own on the GM's hire route, not an owner's path: TestAGMNamingAnOlderConversationIsToldOnlyThatSetupHasThem).
// Nothing is made.
func TestEveryOtherCallerIsRefusedAnOlderConversation(t *testing.T) {
	d, e, r := gmKeepDeck(t)
	gm, hireKey := withGMAndAHire(t, d)
	recordsBeganAt(t, time.Now().Add(-time.Minute))
	dated(t, r.transcript, time.Now().Add(-48*time.Hour))
	before := registered(t)
	for _, who := range allCallers {
		if who == callerPage {
			continue
		}
		for _, target := range []struct{ path, body string }{
			{"/setup/hire/gm?resume=" + resumeTestID, ""},
			{"/setup/hire", `{"role":"janitor","folder":` + jsonText(r.folder) + `,"resume":"` + resumeTestID + `"}`},
		} {
			c := asCaller(who, gm, hireKey)
			c.method, c.target, c.host, c.from, c.body = http.MethodPost, target.path, "localhost:7710", thisComputer, target.body
			if c.headers == nil {
				c.headers = map[string]string{}
			}
			c.headers[setupHeader] = "1"
			if w := serve(t, d, c); w.Code != http.StatusForbidden && w.Code != http.StatusUnauthorized {
				t.Errorf("%s on %s: %d %s", who.name(), target.path, w.Code, w.Body)
			}
		}
	}
	if got := registered(t); len(got) != len(before) || e.tmux.ran("new-session") {
		t.Errorf("something was made: %+v", got)
	}
}

// The narrowing (the owner's own ask): a GM naming an older conversation, one that isn't there, or "last" with only
// older ones, and an MCP key as the GM, are each told the same words, before any ask or grant record is made. Nothing
// of the conversation (id, title, first prompt, date, folder) is in the answer, nor afterwards in what the GM reads
// (its team, its events, its approvals), Setup's state, or the grant records the deck's sheet reads.
func TestAGMNamingAnOlderConversationIsToldOnlyThatSetupHasThem(t *testing.T) {
	d, e, h, token, r := gmResumeRig(t)
	before := r.sum()
	recordsBeganAt(t, time.Now().Add(-time.Minute))
	when := time.Date(2026, 3, 14, 9, 26, 0, 0, time.Local)
	dated(t, r.transcript, when)
	secret := []string{resumeTestID, "Checkout rounding", "Fix checkout total rounding", "Fix the checkout total rounding", r.folder,
		when.Format("2 Jan 2006"), when.UTC().Format("2006-01-02")}
	tell := func(name, text string) {
		t.Helper()
		for _, s := range secret {
			if strings.Contains(text, s) {
				t.Errorf("%s carries %q: %s", name, s, text)
			}
		}
	}
	for _, c := range []struct{ name, resume string }{
		{"an older one", resumeTestID},
		{"one that isn't there", "00000000-0000-4000-8000-0000000000aa"},
		{"last, with only older ones", "last"},
	} {
		code, text := gmHireBy(t, d, token, gmResumeBody(r.folder, c.resume))
		if code != http.StatusNotFound || text != resumeOlderOwnersOnly {
			t.Errorf("%s: %d %q, want 404 %q", c.name, code, text, resumeOlderOwnersOnly)
		}
		if records := d.grants.records(t); len(records) != 0 {
			t.Fatalf("%s: a grant record was made: %+v", c.name, records)
		}
	}
	d.mu.Lock()
	janitor := d.config.Roles[slices.IndexFunc(d.config.Roles, func(r Role) bool { return r.ID == "janitor" })]
	d.mu.Unlock()
	for _, id := range []string{resumeTestID, "last"} {
		source, grant, status, why := d.gmHireResume(mcpActor("claude-desktop"), "", id, janitor, r.folder, "", "Site")
		if source != nil || grant != nil || status != http.StatusNotFound || why != resumeOlderOwnersOnly {
			t.Errorf("an MCP key naming %s: %v %v %d %q", id, source != nil, grant != nil, status, why)
		}
	}
	if records := d.grants.records(t); len(records) != 0 {
		t.Fatalf("a grant record was made: %+v", records)
	}
	for _, path := range []string{"/setup/gm/team", "/setup/gm/events", "/setup/gm/approvals"} {
		w := serve(t, d, call{method: http.MethodGet, target: path, host: "localhost", from: thisComputer, withoutSetupKey: true,
			headers: map[string]string{gmTokenHeader: token}})
		if w.Code != http.StatusOK {
			t.Errorf("the GM's %s: %d %s", path, w.Code, w.Body)
		}
		tell("the GM's "+path, w.Body.String())
	}
	_, state, text := fromPage(t, d, http.MethodGet, "/setup/state", nil)
	if asks, _ := state["gmAsks"].([]any); len(asks) != 0 {
		t.Errorf("Setup's gmAsks: %v", asks)
	}
	tell("Setup's state", text)
	if data, err := os.ReadFile(filepath.Join(supportDir, "grants.jsonl")); err == nil {
		tell("the grant records", string(data))
	}
	// The owner's own page on that route keeps none either: it isn't one of the owner's hire paths.
	if code, text := sheetHire(t, d, "/setup/gm/hire", "", gmResumeBody(r.folder, resumeTestID)); code != http.StatusConflict || text != resumeBeforeRecords {
		t.Errorf("the page on the GM's hire route: %d %q", code, text)
	}
	nothingMade(t, e, h)
	if r.sum() != before {
		t.Error("the account's transcript changed")
	}
}

// RT126GMRES-INTR1 O3, with RT126GMRES-OLDER O2: a mark ahead of now (a clock put right since) is clamped to now and
// kept so, the mark it replaced kept beside it as a second bound. What is last written before that old mark is from
// before the records all the same: under Older, the owner's click alone, even what was written since the clamp.
func TestAMarkAheadOfNowIsClampedToNow(t *testing.T) {
	c := newConvoRig(t)
	old := time.Now().AddDate(0, 0, 30).Truncate(time.Millisecond)
	recordsBeganAt(t, old)
	ahead := time.Now()
	began := recordsBegan()
	if !began.Equal(old) {
		t.Fatalf("read as %v, want the old mark %v", began, old)
	}
	f := readRegistry(registryPath(), false)
	if kept, _ := recordsMark(f); kept.Before(ahead.Truncate(time.Millisecond)) || kept.After(time.Now()) {
		t.Errorf("kept as %v, want now (%v)", kept, ahead)
	}
	if bound := recordsAheadMark(f); !bound.Equal(old) {
		t.Errorf("the second bound: %v, want %v", bound, old)
	}
	if again := recordsBegan(); !again.Equal(old) {
		t.Errorf("read again as %v, want %v", again, old)
	}
	since := sessionID(0xc1a)
	c.putAt(since, time.Now().Add(time.Millisecond), userSays("written since"))
	code, list, header, body := olderList(t, c.d, "?older=1")
	if code != http.StatusOK || !slices.Equal(entryIDs(list), []string{since + " older", resumeTestID + " older"}) ||
		header.Get(conversationsSinceHeader) != strconv.FormatInt(old.UnixMilli(), 10) {
		t.Errorf("the list: %d %v %s, since %q", code, entryIDs(list), body, header.Get(conversationsSinceHeader))
	}
	// RT126GMRES-OLDERR1 O1: while the old mark is ahead of now, the list says why, so the page never names it as the
	// records' start.
	if why := header.Get(conversationsAheadHeader); why != recordsAheadClock {
		t.Errorf("the list's %s: %q, want %q", conversationsAheadHeader, why, recordsAheadClock)
	}
	// RT126GMRES-OLDERR1 O2: a second jump back of the clock (the mark ahead again, but less far) is clamped too and
	// keeps the later old mark; one further ahead than it takes its place.
	markAt := func(at time.Time) {
		must(t, updateRegistry(func(f *registryFile) { f.rest[heardSessionsSinceField], _ = json.Marshal(at.UnixMilli()) }))
	}
	markAt(time.Now().AddDate(0, 0, 10))
	if again := recordsBegan(); !again.Equal(old) {
		t.Errorf("after a second clamp, read as %v, want the first old mark %v", again, old)
	}
	if kept := recordsAheadMark(readRegistry(registryPath(), false)); !kept.Equal(old) {
		t.Errorf("after a second clamp, the second bound is %v, want the first old mark %v", kept, old)
	}
	further := time.Now().AddDate(0, 0, 60).Truncate(time.Millisecond)
	markAt(further)
	if again := recordsBegan(); !again.Equal(further) {
		t.Errorf("after a clamp further ahead, read as %v, want %v", again, further)
	}
	if kept := recordsAheadMark(readRegistry(registryPath(), false)); !kept.Equal(further) {
		t.Errorf("after a clamp further ahead, the second bound is %v, want %v", kept, further)
	}
}

// RT126GMRES-OLDERR1 O5: an old mark that is there but isn't a positive number of milliseconds up to the year 9999
// fails closed: the bound is recordsUndated, so every conversation is under Older, the list says why with no moment,
// and a clamp leaves the field as it is. Put right by hand (taken out), the list is as before.
func TestAnOldMarkThatCantBeReadMakesEveryConversationOlder(t *testing.T) {
	c := newConvoRig(t)
	began := time.Now().Add(-2 * time.Hour) // the rig's own conversation was written since
	recordsBeganAt(t, began)
	plain := func(t *testing.T) {
		t.Helper()
		code, list, header, body := olderList(t, c.d, "?older=1")
		if code != http.StatusOK || !slices.Equal(entryIDs(list), []string{resumeTestID}) || header.Get(conversationsAheadHeader) != "" ||
			header.Get(conversationsSinceHeader) != strconv.FormatInt(began.UnixMilli(), 10) {
			t.Errorf("the list: %d %v %s, ahead %q", code, entryIDs(list), body, header.Get(conversationsAheadHeader))
		}
	}
	plain(t)
	for _, raw := range []string{`"x"`, `0`, `-5`, `null`, `1.5`, `true`, `{}`, `253402300800000`} {
		t.Run(raw, func(t *testing.T) {
			recordsBeganAt(t, began)
			must(t, updateRegistry(func(f *registryFile) { f.rest[recordsAheadField] = json.RawMessage(raw) }))
			if got := recordsBegan(); !got.Equal(recordsUndated) {
				t.Errorf("read as %v, want %v", got, recordsUndated)
			}
			code, list, header, body := olderList(t, c.d, "?older=1")
			if code != http.StatusOK || !slices.Equal(entryIDs(list), []string{resumeTestID + " older"}) ||
				header.Get(conversationsAheadHeader) != recordsAheadUnreadable ||
				header.Get(conversationsSinceHeader) != strconv.FormatInt(recordsUndated.UnixMilli(), 10) || header.Get(conversationsOlderHeader) != "1" {
				t.Errorf("the list: %d %v %s, headers %v", code, entryIDs(list), body, header)
			}
			// The clock jumps ahead again: the mark is clamped, and no date is written over the old one.
			must(t, updateRegistry(func(f *registryFile) {
				f.rest[heardSessionsSinceField], _ = json.Marshal(time.Now().AddDate(0, 0, 30).UnixMilli())
			}))
			if got := recordsBegan(); !got.Equal(recordsUndated) {
				t.Errorf("clamped, read as %v, want %v", got, recordsUndated)
			}
			f := readRegistry(registryPath(), false)
			if mark, ok := recordsMark(f); !ok || mark.After(time.Now()) || string(f.rest[recordsAheadField]) != raw {
				t.Errorf("after the clamp: mark %v, old mark %s, want it left as %s", mark, f.rest[recordsAheadField], raw)
			}
		})
	}
	recordsBeganAt(t, began) // put right by hand: the old mark taken out
	plain(t)
}

// RT126GMRES-OLDERR1 O5, for a GM: with an old mark that can't be read, the GM naming the owner's conversation, or
// « last », is told only the fixed words, and no ask or grant is made.
func TestAnOldMarkThatCantBeReadKeepsEveryConversationFromAGM(t *testing.T) {
	d, e, h, token, r := gmResumeRig(t)
	recordsBeganAt(t, time.Now().Add(-2*time.Hour))
	must(t, updateRegistry(func(f *registryFile) { f.rest[recordsAheadField] = json.RawMessage(`"x"`) }))
	for _, id := range []string{resumeTestID, "last"} {
		if code, text := gmHireBy(t, d, token, gmResumeBody(r.folder, id)); code != http.StatusNotFound || text != resumeOlderOwnersOnly {
			t.Errorf("the GM's hire of %s: %d %q, want 404 %q", id, code, text, resumeOlderOwnersOnly)
		}
	}
	if records := d.grants.records(t); len(records) != 0 || len(d.grants.waiting()) != 0 {
		t.Errorf("an ask or a grant was made: %+v", records)
	}
	nothingMade(t, e, h)
}

// RT126GMRES-OLDER O2, the reviewer's probe as a row: a mark 30 days ahead, a conversation dated a little ahead of now
// (within a clock's skew), the clock put right (the mark clamped to now), and then real time passing its date. The
// conversation is still from before the records: a GM naming it is told the fixed words, and no ask or grant is made.
// The owner's own list has it under Older.
func TestAClampedMarkNeverMakesAConversationFromBeforeItTheOwners(t *testing.T) {
	d, e, h, token, r := gmResumeRig(t)
	old := time.Now().AddDate(0, 0, 30)
	recordsBeganAt(t, old)
	its := time.Now().Add(300 * time.Millisecond)
	dated(t, r.transcript, its)
	if began := recordsBegan(); !began.Equal(old.Truncate(time.Millisecond)) {
		t.Fatalf("the clamped read: %v, want %v", began, old)
	}
	if kept, _ := recordsMark(readRegistry(registryPath(), false)); !kept.Before(its) {
		t.Fatalf("the clamped mark %v isn't before the conversation's date %v", kept, its)
	}
	time.Sleep(time.Until(its) + 50*time.Millisecond) // real time passes its date
	code, text := gmHireBy(t, d, token, gmResumeBody(r.folder, resumeTestID))
	if code != http.StatusNotFound || text != resumeOlderOwnersOnly {
		t.Errorf("the GM's hire: %d %q, want 404 %q", code, text, resumeOlderOwnersOnly)
	}
	if code, text := gmHireBy(t, d, token, gmResumeBody(r.folder, "last")); code != http.StatusNotFound || text != resumeOlderOwnersOnly {
		t.Errorf("the GM's last: %d %q", code, text)
	}
	if records := d.grants.records(t); len(records) != 0 || len(d.grants.waiting()) != 0 {
		t.Errorf("an ask or a grant was made: %+v", records)
	}
	nothingMade(t, e, h)
}

// RT126GMRES-OLDER O3: the count is exactly those under Older and those left out of it by its caps (10 shown, 20
// checked) or its check, never one a Smolcorp start message opens, whether it was checked or only read past the caps.
func TestTheOlderCountIsWhatOlderShowsAndWhatItLeavesOut(t *testing.T) {
	c := newConvoRig(t)
	recordsBeganAt(t, time.Now().Add(-time.Hour))
	at := time.Now().Add(-48 * time.Hour)
	next := func() time.Time { at = at.Add(-time.Minute); return at }
	var plain []string
	c.putAt(sessionID(0x5a1), next(), userSays("Smolcorp started you again as Janitor, in a folder; your earlier conversation is above."))
	c.putAt(sessionID(0x5a2), next(), userSays("You've started in a folder of your own."))
	c.putAt(sessionID(0xbad), next(), map[string]any{"type": "user", "cwd": "/somewhere/else", "message": map[string]any{"role": "user", "content": "elsewhere"}})
	for i := range 12 {
		id := sessionID(0x9100 + i)
		plain = append(plain, id)
		c.putAt(id, next(), userSays("plain "+strconv.Itoa(i)))
	}
	c.putAt(sessionID(0x5a3), next(), userSays("Smolcorp started you again as Janitor, in a folder; your earlier conversation is above."))
	c.putAt(sessionID(0x5a4), next(), userSays("You've started in a folder of your own."))
	code, list, header, body := olderList(t, c.d, "?older=1")
	var older []string
	for _, e := range list {
		if e.Older {
			older = append(older, e.ID)
		}
	}
	// Shown: the first ten plain ones; left out: the two past the cap and the one its check refuses (13). The four a
	// start message opens, two checked and two read past the caps, are neither.
	if code != http.StatusOK || !slices.Equal(older, plain[:10]) || header.Get(conversationsOlderHeader) != "13" {
		t.Errorf("the list: %d %v, older %q, want %v and 13\n%s", code, older, header.Get(conversationsOlderHeader), plain[:10], body)
	}
	if _, _, header, _ := olderList(t, c.d, ""); header.Get(conversationsOlderHeader) != "13" {
		t.Errorf("without older=1: %q", header.Get(conversationsOlderHeader))
	}
}

// RT126GMRES-OLDER O4: « Allow a General Manager started by hand » on (or a config that can't be read) is a sign of an
// earlier desk: such a GM's sessions were never kept past its run. The first look writes the normal mark; with it off,
// a Mac with no other sign is marked always.
func TestAGMStartedByHandCountsAsAnEarlierDesk(t *testing.T) {
	for _, c := range []struct {
		name   string
		config string
		always bool
	}{
		{"on", `{"gmByHand":true}`, false},
		{"a config that can't be read", `{`, false},
		{"off", `{"gmByHand":false}`, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newConvoRig(t)
			r.d.saveSessions()
			noMark(t)
			must(t, os.WriteFile(configFile, []byte(c.config), 0o600))
			want := coreStartedAt.UnixMilli()
			if c.always {
				want = recordsAlways
			}
			if began := recordsBegan(); began.UnixMilli() != want {
				t.Errorf("the mark: %v, want %d", began, want)
			}
		})
	}
}

// RT126GMRES-INTR1 O4: Start here's conversation named in another spelling (Resume, reſume) is refused from the page,
// told to spell it so, never a fresh start; from the GM's token, as any resume. Nothing is made.
func TestStartHeresResumeSpelledOtherwiseIsRefused(t *testing.T) {
	d, e, _ := gmKeepDeck(t)
	gm := d.newGMToken()
	for _, spelling := range []string{"Resume", "RESUME", url.QueryEscape("reſume")} {
		if code, text := pageCall(t, d, http.MethodPost, "/setup/hire/gm?"+spelling+"="+resumeTestID); code != http.StatusBadRequest || text != resumeSpelledOtherwise {
			t.Errorf("the page's %s: %d %q", spelling, code, text)
		}
		w := serve(t, d, call{method: http.MethodPost, target: "/setup/hire/gm?" + spelling + "=" + resumeTestID, host: "localhost:7710", from: thisComputer,
			withoutSetupKey: true, headers: map[string]string{gmTokenHeader: gm, setupHeader: "1"}})
		if w.Code != http.StatusForbidden || strings.TrimSpace(w.Body.String()) != resumeOwnersOnly {
			t.Errorf("the GM's %s: %d %s", spelling, w.Code, w.Body)
		}
	}
	d.mu.Lock()
	on := d.config.ManagerEnabled
	d.mu.Unlock()
	if len(registered(t)) != 0 || e.tmux.ran("new-session") || on {
		t.Errorf("something was made: %+v, manager %v", registered(t), on)
	}
}

// RT126GMRES-STACK N1: Bring back clears an earlier Unguarded mark with the new pane, as a restart and Hand back do:
// the mark was about the earlier pane, and the new one is looked at again.
func TestBringBackClearsAnEarlierUnguardedMark(t *testing.T) {
	b := newBringBackRig(t)
	must(t, updateRegistry(func(f *registryFile) {
		f.hires[slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == b.gm.ID })].Unguarded = "its pane was started again by another program"
	}))
	if status, answer := b.d.bringBackGM(b.gm.ID); status != http.StatusOK {
		t.Fatalf("%d %v", status, answer)
	}
	if row := rowOf(t, b.gm.ID); row.Unguarded != "" || row.TmuxPaneID != "%1" {
		t.Errorf("after the bring back: unguarded %q, pane %q", row.Unguarded, row.TmuxPaneID)
	}
	b.hear(t, sessionID(9), b.folder)
	b.d.watching.Wait()
}
