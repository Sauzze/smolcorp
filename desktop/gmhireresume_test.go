//go:build !windows

package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
)

// The GM's hire carrying on one of the owner's conversations (DSGMRESUME §2.3, piece R6a): the GM's token asks, the
// owner's tap answers, and the same request goes through once on a yes, for the very bytes the owner was asked about.
// Every row works on a stand-in home, with the 2.1.332-shaped fixture, and starts nothing.

// gmResumeRig is the GM's deck (gmHireDeck) and an owner's conversation had in a plain folder of the home folder, where
// a hire works in place.
func gmResumeRig(t *testing.T) (*Deck, *engineRig, *hiring, string, *resumeRig) {
	t.Helper()
	d, e, h, token := gmHireDeck(t)
	// Each row asks again at once; the spacing of the GM's reads has a row of its own.
	saved := resumeReadSpacing
	resumeReadSpacing = 0
	t.Cleanup(func() { resumeReadSpacing = saved })
	folder := filepath.Join(homeDir, "notes")
	must(t, os.MkdirAll(folder, 0o700))
	return d, e, h, token, sheetConversation(t, physical(folder))
}

// gmResumeBody is the GM's hire of a janitor nicknamed Site in folder, carrying on resume.
func gmResumeBody(folder, resume string) string {
	return `{"role":"janitor","folder":` + jsonText(folder) + `,"nickname":"Site","resume":` + jsonText(resume) + `}`
}

// waitsFor is the ask a GM's hire waits on, from its 403: its id and its brief, which its words say and nothing more.
func waitsFor(t *testing.T, code int, text string) (ask, brief string) {
	t.Helper()
	var a struct {
		Error         string
		WaitsForOwner bool
		Ask, Brief    string
	}
	if code != http.StatusForbidden || json.Unmarshal([]byte(text), &a) != nil || !a.WaitsForOwner || !grantIDForm.MatchString(a.Ask) {
		t.Fatalf("not waiting for the owner: %d %s", code, text)
	}
	if a.Error != askOwnerAnswer+a.Brief {
		t.Errorf("the GM is told %q, want its brief %q", a.Error, a.Brief)
	}
	return a.Ask, a.Brief
}

// ownerSays is the owner's yes or no to ask, from the setup page.
func ownerSays(t *testing.T, d *Deck, ask, answer string) {
	t.Helper()
	if code, text := sheetHire(t, d, "/setup/grants/answer?id="+ask+"&answer="+answer, "", ""); code != http.StatusNoContent {
		t.Fatalf("the owner's %s: %d %q", answer, code, text)
	}
}

// asksSeenBy is GET /setup/gm/approvals' asks, as the GM's token reads them ("" for the page).
func asksSeenBy(t *testing.T, d *Deck, token string) []map[string]any {
	t.Helper()
	c := call{method: "GET", target: "/setup/gm/approvals", host: "localhost:7710", from: thisComputer, headers: map[string]string{}}
	if token != "" {
		c.host, c.withoutSetupKey, c.headers[gmTokenHeader] = "localhost", true, token
	}
	w := serve(t, d, c)
	var a struct{ Asks []map[string]any }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &a) != nil {
		t.Fatalf("the approvals: %d %s", w.Code, w.Body)
	}
	return a.Asks
}

// The GM's resume makes an ask and nothing else: the same request waits on the same ask, the GM reads only its brief
// (role, folder, id), the owner reads the core's words with the conversation's title, date, size and id, and what the
// GM named, in quotes. On the owner's yes the same request goes through, once, through the engine's copy; the
// account's transcript is never written.
func TestTheGMsResumeAsksTheOwnerFirstAndGoesThroughOnceOnTheirYes(t *testing.T) {
	d, e, h, token, r := gmResumeRig(t)
	letGo := sheetWatchHeld(t, d)
	before := r.sum()
	body := gmResumeBody(r.folder, resumeTestID)
	code, text := sheetHire(t, d, "/setup/gm/hire", token, body)
	ask, brief := waitsFor(t, code, text)
	if want := "Hire Janitor in " + r.folder + " from the owner's conversation " + resumeTestID + "."; brief != want {
		t.Errorf("the brief %q, want %q", brief, want)
	}
	if strings.Contains(text, "ounding") {
		t.Errorf("the GM is told the owner's text: %s", text)
	}
	nothingMade(t, e, h)
	code, text = sheetHire(t, d, "/setup/gm/hire", token, body)
	if again, _ := waitsFor(t, code, text); again != ask || len(d.grants.waiting()) != 1 {
		t.Errorf("asked again: %s, %d waiting", again, len(d.grants.waiting()))
	}
	what := d.grants.waiting()[0].What
	for _, want := range []string{`Your General Manager asks to carry on your conversation "Checkout rounding" (its title; last written `,
		", id " + resumeTestID + ") in a new hire in " + r.folder + ", on your account default. Everything in that conversation, " +
			"including anything you pasted or it read, goes to that hire, who reads all of it. Named by your General Manager: " +
			`the role "Janitor", the nickname "Site".`} {
		if !strings.Contains(what, want) {
			t.Errorf("the owner reads %q, want it to hold %q", what, want)
		}
	}
	gm, page := asksSeenBy(t, d, token), asksSeenBy(t, d, "")
	if len(gm) != 1 || gm[0]["what"] != brief || gm[0]["kind"] != grantKindResume || gm[0]["id"] != ask {
		t.Errorf("the GM's approvals: %v", gm)
	}
	if len(page) != 1 || page[0]["what"] != what || page[0]["kind"] != grantKindResume {
		t.Errorf("the page's approvals: %v", page)
	}
	// The GM can't answer its own ask; the owner's page can.
	c := call{method: "POST", target: "/setup/grants/answer?id=" + ask + "&answer=yes", host: "localhost", from: thisComputer,
		withoutSetupKey: true, headers: map[string]string{setupHeader: "1", gmTokenHeader: token}}
	if w := serve(t, d, c); w.Code != http.StatusForbidden {
		t.Errorf("the GM's own yes: %d %s", w.Code, w.Body)
	}
	ownerSays(t, d, ask, "yes")
	if code, text = sheetHire(t, d, "/setup/gm/hire", token, body); code != http.StatusOK {
		t.Fatalf("the hire after the owner's yes: %d %s", code, text)
	}
	got := registered(t)
	if len(got) != 1 || got[0].ResumedFrom != resumeTestID || got[0].Nickname != "Site" {
		t.Fatalf("registry %+v", got)
	}
	own := filepath.Join(deskClaudeFolder(supportDir, got[0].ID), "projects", claudeProjectName(r.folder))
	if copied, err := os.ReadFile(filepath.Join(own, resumeTestID+".jsonl")); err != nil || string(copied) != deskCopyOf(r.Text) {
		t.Errorf("the copy: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(own, resumeTestID, "tool-results", "toolu_01StandIn0001.txt")); err != nil {
		t.Errorf("its tool output: %v", err)
	}
	resumeStarts.heard(got[0].ID, "SessionStart", sessionID(2), r.folder, true)
	letGo()
	d.watching.Wait()
	records := d.grants.records(t)
	if len(records) != 1 || records[0].State != grantUsed {
		t.Errorf("the grant: %+v", records)
	}
	// Once: the same request again, past the cooldown, finds the conversation a desk's now, and asks nothing.
	d.mu.Lock()
	d.gmLastHire = time.Time{}
	d.mu.Unlock()
	if code, text = sheetHire(t, d, "/setup/gm/hire", token, body); code != http.StatusConflict || !strings.Contains(text, "a Smolcorp desk's") {
		t.Errorf("the same hire again: %d %s", code, text)
	}
	if len(d.grants.waiting()) != 0 || len(registered(t)) != 1 {
		t.Errorf("asked or hired again: %d waiting, %d rows", len(d.grants.waiting()), len(registered(t)))
	}
	if r.sum() != before {
		t.Error("the account's transcript changed")
	}
}

// records is the grant store's asks, as a test reads them.
func (s *grantStore) records(t *testing.T) []grantRecord {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	records, err := s.load()
	if err != nil {
		t.Fatal(err)
	}
	return records
}

// rewriteKeepingDate writes text at path in place of what is there, the same length, with the date it had: nothing the
// owner is shown of it changes.
func rewriteKeepingDate(t *testing.T, path, old, new string) {
	t.Helper()
	info, err := os.Stat(path)
	must(t, err)
	data, err := os.ReadFile(path)
	must(t, err)
	if len(old) != len(new) || !strings.Contains(string(data), old) {
		t.Fatalf("can't rewrite %q in %s", old, path)
	}
	must(t, os.WriteFile(path, []byte(strings.Replace(string(data), old, new, 1)), 0o600))
	must(t, os.Chtimes(path, info.ModTime(), info.ModTime()))
}

// A yes covers the bytes the owner was asked about (RT126GMRESUMEDR1 N3): the transcript rewritten in place, or a tool
// output changed, with nothing the owner reads changed, is another ask, and the yes isn't spent on it. A new ask about
// the same conversation closes the older one still waiting (N10). A yes to what is there now carries exactly that.
func TestAYesToCarryAConversationCoversOnlyTheBytesItWasAskedAbout(t *testing.T) {
	d, e, h, token, r := gmResumeRig(t)
	letGo := sheetWatchHeld(t, d)
	body := gmResumeBody(r.folder, resumeTestID)
	first, _ := askedBy(t, d, token, body)
	ownerSays(t, d, first, "yes")
	rewriteKeepingDate(t, r.transcript, "Fix the checkout total rounding", "Fix the checkout total ROUNDING")
	second, _ := askedBy(t, d, token, body)
	tool := filepath.Join(filepath.Dir(r.transcript), resumeTestID, "tool-results", "toolu_01StandIn0001.txt")
	rewriteKeepingDate(t, tool, "checkout.js", "CHECKOUT.js")
	third, _ := askedBy(t, d, token, body)
	if first == second || second == third || first == third {
		t.Fatalf("the same ask for other bytes: %s %s %s", first, second, third)
	}
	waiting := d.grants.waiting()
	if len(waiting) != 1 || waiting[0].ID != third {
		t.Errorf("waiting %+v, want only the newest ask", waiting)
	}
	states := map[string]string{}
	for _, record := range d.grants.records(t) {
		states[record.ID] = record.State
	}
	if states[first] != grantGranted || states[second] != grantClosed || states[third] != grantOpen {
		t.Errorf("the asks' states: %v", states)
	}
	nothingMade(t, e, h)
	// The second's no, told, can't come back: the newest is answered, and carries the bytes as they are now.
	ownerSays(t, d, third, "yes")
	if code, text := gmHireBy(t, d, token, body); code != http.StatusOK {
		t.Fatalf("the hire on the newest yes: %d %s", code, text)
	}
	got := registered(t)
	if len(got) != 1 {
		t.Fatalf("registry %+v", got)
	}
	own := filepath.Join(deskClaudeFolder(supportDir, got[0].ID), "projects", claudeProjectName(r.folder))
	now, _ := os.ReadFile(r.transcript)
	if copied, err := os.ReadFile(filepath.Join(own, resumeTestID+".jsonl")); err != nil || string(copied) != deskCopyOf(string(now)) {
		t.Errorf("the copy isn't the transcript as asked about: %v", err)
	}
	if copied, _ := os.ReadFile(filepath.Join(own, resumeTestID, "tool-results", "toolu_01StandIn0001.txt")); string(copied) != "CHECKOUT.js\n" {
		t.Errorf("its tool output: %q", copied)
	}
	if states := d.grants.records(t); len(states) != 3 {
		t.Errorf("%d asks kept", len(states))
	}
	resumeStarts.heard(got[0].ID, "SessionStart", sessionID(2), r.folder, true)
	letGo()
	d.watching.Wait()
}

// askedBy is the ask the GM's hire with body waits on.
func askedBy(t *testing.T, d *Deck, token, body string) (ask, brief string) {
	t.Helper()
	code, text := gmHireBy(t, d, token, body)
	return waitsFor(t, code, text)
}

// gmHireBy is the GM's POST /setup/gm/hire with body, by its token.
func gmHireBy(t *testing.T, d *Deck, token, body string) (int, string) {
	t.Helper()
	return sheetHire(t, d, "/setup/gm/hire", token, body)
}

// The owner's no stands, and the GM is told it in its brief's words alone, never the conversation's title: once as a
// no, then as a no a moment ago. Nothing is made.
func TestAnOwnersNoToCarryAConversationStandsAndTellsTheGMOnlyItsBrief(t *testing.T) {
	d, e, h, token, r := gmResumeRig(t)
	body := gmResumeBody(r.folder, resumeTestID)
	ask, brief := askedBy(t, d, token, body)
	ownerSays(t, d, ask, "no")
	for _, want := range []string{"The owner said no to this: " + brief, "The owner said no to this a moment ago; ask again later: " + brief} {
		if code, text := gmHireBy(t, d, token, body); code != http.StatusForbidden || text != want {
			t.Errorf("after the owner's no: %d %q, want %q", code, text, want)
		}
	}
	nothingMade(t, e, h)
}

// The owner's no cools every ask of the GM's about that conversation, or in that folder, for grantCoolDown, not only
// the ask it answered (RT126GMRES-R6B N1): another nickname, the next conversation in that folder, and its ask made
// before the no are each refused with the no's words, and that one, still waiting, is closed with the no, so the
// owner isn't asked again and again until they give in. An ask in another folder still waits. Once the cool-down is
// over, the GM may ask again. Fail-first: on R6b, a no cooled its own ask alone, and another nickname asked again.
func TestAnOwnersNoCoolsTheGMsAsksAboutThatConversationAndFolder(t *testing.T) {
	d, e, h, token, r := gmResumeRig(t)
	const next, elsewhere = "00000000-0000-4000-8000-0000000000c2", "00000000-0000-4000-8000-0000000000c3"
	r.put(next+".jsonl", resumeFixture(t, r.folder, next))
	must(t, os.MkdirAll(filepath.Join(homeDir, "site"), 0o700))
	other := physical(filepath.Join(homeDir, "site"))
	there := filepath.Join(r.account, "projects", claudeProjectName(other), elsewhere+".jsonl")
	must(t, os.MkdirAll(filepath.Dir(there), 0o700))
	must(t, os.WriteFile(there, []byte(resumeFixture(t, other, elsewhere)), 0o600))
	nicknamed := func(folder, resume, nickname string) string {
		return strings.Replace(gmResumeBody(folder, resume), `"nickname":"Site"`, `"nickname":`+jsonText(nickname), 1)
	}

	body := gmResumeBody(r.folder, resumeTestID)
	ask, brief := askedBy(t, d, token, body)
	nextAsk, nextBrief := askedBy(t, d, token, gmResumeBody(r.folder, next))
	elsewhereAsk, _ := askedBy(t, d, token, gmResumeBody(other, elsewhere))
	ownerSays(t, d, ask, "no")
	if got := askState(t, d, nextAsk); got != grantClosed {
		t.Errorf("the ask about the next conversation in that folder is %q after the no, want closed", got)
	}
	if waiting := d.grants.waiting(); len(waiting) != 1 || waiting[0].ID != elsewhereAsk {
		t.Errorf("waiting after the no: %+v, want only the ask in another folder", waiting)
	}
	cooled := func(when, body, brief string) {
		t.Helper()
		if code, text := gmHireBy(t, d, token, body); code != http.StatusForbidden || text != grantSaidNoNear+brief {
			t.Errorf("%s: %d %q, want %q", when, code, text, grantSaidNoNear+brief)
		}
	}
	// Before the GM is told the no, and after.
	cooled("another nickname, untold", nicknamed(r.folder, resumeTestID, "Site2"), brief)
	cooled("the next conversation there, its ask closed", gmResumeBody(r.folder, next), nextBrief)
	if code, text := gmHireBy(t, d, token, body); code != http.StatusForbidden || text != "The owner said no to this: "+brief {
		t.Errorf("the ask answered: %d %q", code, text)
	}
	cooled("another nickname, told", nicknamed(r.folder, resumeTestID, "Site3"), brief)
	cooled("no nickname", strings.Replace(body, `,"nickname":"Site"`, "", 1), brief)
	if again, _ := askedBy(t, d, token, gmResumeBody(other, elsewhere)); again != elsewhereAsk {
		t.Errorf("the ask in another folder: %s, want %s", again, elsewhereAsk)
	}
	if waiting := d.grants.waiting(); len(waiting) != 1 {
		t.Errorf("asks kept while cooling: %+v", waiting)
	}
	nothingMade(t, e, h)

	d.grants.mu.Lock()
	d.grants.now = func() time.Time { return time.Now().Add(grantCoolDown + time.Minute) }
	d.grants.mu.Unlock()
	if again, _ := askedBy(t, d, token, nicknamed(r.folder, resumeTestID, "Site2")); again == ask {
		t.Error("once the cool-down is over, the old ask came back")
	}
}

// The owner's own page on the GM's hire route gave no yes, so a hire of its that fails is never told one went with it
// (RT126GMRES-R6B O2).
func TestTheOwnersPageIsNeverToldOfAYesItDidntGive(t *testing.T) {
	d, e, _, _, r := gmResumeRig(t)
	e.tmux.starts = false
	code, text := sheetHire(t, d, "/setup/gm/hire", "", gmResumeBody(r.folder, resumeTestID))
	if code == http.StatusOK || strings.Contains(text, "yes went with") {
		t.Errorf("the page's failed hire: %d %q", code, text)
	}
	if records := d.grants.records(t); len(records) != 0 {
		t.Errorf("the page's hire kept an ask: %+v", records)
	}
}

// What can't be carried, or can't be asked, is refused before any ask is kept: a resume that isn't text, a spelling of
// it the hire wouldn't read, a hire into T3 Code, an id that isn't one or names no conversation there, a desk's
// conversation by the records, one from before the records, hiring off, and resume asks off. Nothing is made and the
// account's file is unchanged.
func TestTheGMsResumeIsRefusedBeforeAnyAskWhereNoneCouldBeKept(t *testing.T) {
	d, e, h, token, r := gmResumeRig(t)
	before := r.sum()
	id, folder := jsonText(resumeTestID), jsonText(r.folder)
	for _, c := range []struct {
		name, body string
		status     int
		want       string
		setUp      func()
	}{
		{name: "a number", body: `{"role":"janitor","folder":` + folder + `,"resume":1}`, status: http.StatusBadRequest, want: "The conversation to keep is named by its id, or last."},
		{name: "Resume", body: `{"role":"janitor","folder":` + folder + `,"Resume":` + id + `}`, status: http.StatusBadRequest, want: `Name the conversation to keep as "resume".`},
		{name: "a long ſ", body: `{"role":"janitor","folder":` + folder + `,"reſume":` + id + `}`, status: http.StatusBadRequest, want: `Name the conversation to keep as "resume".`},
		{name: "a long ſ, escaped", body: `{"role":"janitor","folder":` + folder + `,"re\u017fume":` + id + `}`, status: http.StatusBadRequest, want: `Name the conversation to keep as "resume".`},
		{name: "resume escaped, then Resume", body: `{"role":"janitor","folder":` + folder + `,"\u0072esume":null,"Resume":` + id + `}`, status: http.StatusBadRequest, want: `Name the conversation to keep as "resume".`},
		{name: "into T3 Code", body: `{"role":"janitor","folder":` + folder + `,"engine":"t3","resume":` + id + `}`, status: http.StatusConflict, want: "A hire in T3 Code can't keep a conversation yet: start fresh."},
		{name: "not an id", body: gmResumeBody(r.folder, "../x"), status: http.StatusBadRequest, want: "That isn't a Claude Code conversation's id."},
		// None there and one from before the records are one answer to a GM (FXGMRES-OLDER): it can't tell them apart.
		{name: "no such conversation", body: gmResumeBody(r.folder, "00000000-0000-4000-8000-000000000000"), status: http.StatusNotFound, want: resumeOlderOwnersOnly},
		{name: "a desk's", body: gmResumeBody(r.folder, resumeTestID), status: http.StatusConflict, want: "That conversation is a Smolcorp desk's, not yours.", setUp: func() {
			must(t, updateRegistry(func(f *registryFile) {
				f.hires = append(f.hires, Hire{ID: "f1", Role: "developer", State: "fired", Sessions: resumeTestID})
			}))
		}},
		// One last written before the records began (RT126GMRES-INT N2), as setup's list and hire refuse it.
		{name: "from before the records", body: gmResumeBody(r.folder, resumeTestID), status: http.StatusNotFound, want: resumeOlderOwnersOnly, setUp: func() {
			must(t, updateRegistry(func(f *registryFile) { f.hires = nil }))
			recordsBeganAt(t, time.Now().Add(time.Minute))
		}},
		{name: "hiring off", body: gmResumeBody(r.folder, resumeTestID), status: http.StatusForbidden, want: hiringOff, setUp: func() {
			must(t, updateRegistry(func(f *registryFile) { f.hires = nil }))
			recordsBeganAt(t, recordsBeganLongAgo)
			d.mu.Lock()
			d.config.HiringEnabled = false
			d.mu.Unlock()
		}},
		{name: "resume asks off", body: gmResumeBody(r.folder, resumeTestID), status: http.StatusForbidden, want: resumeOwnersOnly, setUp: func() {
			d.mu.Lock()
			d.config.HiringEnabled = true
			d.mu.Unlock()
			resumeAsksOn = false
			t.Cleanup(func() { resumeAsksOn = true })
		}},
	} {
		if c.setUp != nil {
			c.setUp()
		}
		code, text := gmHireBy(t, d, token, c.body)
		if code != c.status || !strings.HasPrefix(text, c.want) {
			t.Errorf("%s: %d %q, want %d %q", c.name, code, text, c.status, c.want)
		}
		if waiting := d.grants.waiting(); len(waiting) != 0 {
			t.Fatalf("%s: an ask kept %+v", c.name, waiting)
		}
	}
	must(t, updateRegistry(func(f *registryFile) { f.hires = nil }))
	nothingMade(t, e, h)
	if r.sum() != before {
		t.Error("the account's transcript changed")
	}
}

// The GM's "last" is the owner's newest conversation in the folder that a hire could keep and that no Smolcorp start
// message opens (RT126GMRESUMEDR1 O1). The GM's brief doesn't name its id; the owner's words do. One from before the
// records began is never it (RT126GMRES-INT N2). With none but marked ones, there is none.
func TestTheGMsLastIsTheOwnersNewestUnmarkedConversation(t *testing.T) {
	d, e, h, token, r := gmResumeRig(t)
	const marked = "9d2e3b4c-5d6e-4f70-8b9c-1d2e3f4a5b6c"
	desk := strings.Replace(resumeFixture(t, r.folder, marked), "Fix the checkout total rounding", "Smolcorp started you again as Janitor, in a folder; your earlier conversation is above.", 1)
	path := filepath.Join(filepath.Dir(r.transcript), marked+".jsonl")
	must(t, os.WriteFile(path, []byte(desk), 0o600))
	older := time.Now().Add(-time.Hour)
	must(t, os.Chtimes(r.transcript, older, older))
	recordsBeganAt(t, recordsBeganLongAgo)
	ask, brief := askedBy(t, d, token, gmResumeBody(r.folder, "last"))
	if want := "Hire Janitor in " + r.folder + " from the owner's newest conversation there."; brief != want {
		t.Errorf("the brief %q, want %q", brief, want)
	}
	if waiting := d.grants.waiting(); len(waiting) != 1 || waiting[0].ID != ask || !strings.Contains(waiting[0].What, "id "+resumeTestID+")") ||
		waiting[0].About != resumeTestID {
		t.Errorf("the ask %+v, want the unmarked conversation", waiting)
	}
	// One from before the records began is never the newest, as in setup's list (RT126GMRES-INT N2).
	recordsBeganAt(t, time.Now().Add(-time.Minute))
	if code, text := gmHireBy(t, d, token, gmResumeBody(r.folder, "last")); code != http.StatusNotFound || text != resumeOlderOwnersOnly {
		t.Errorf("only one from before the records and a marked one: %d %q", code, text)
	}
	recordsBeganAt(t, recordsBeganLongAgo)
	must(t, os.Remove(r.transcript))
	if code, text := gmHireBy(t, d, token, gmResumeBody(r.folder, "last")); code != http.StatusNotFound || text != resumeOlderOwnersOnly {
		t.Errorf("only a marked one: %d %q", code, text)
	}
	nothingMade(t, e, h)
}

// The owner's own page on the GM's hire route keeps a conversation without asking anyone: their click is their act.
func TestTheOwnersPageKeepsAConversationOnTheGMsHireWithoutAnAsk(t *testing.T) {
	d, _, _, _, r := gmResumeRig(t)
	letGo := sheetWatchHeld(t, d)
	if code, text := sheetHire(t, d, "/setup/gm/hire", "", gmResumeBody(r.folder, resumeTestID)); code != http.StatusOK {
		t.Fatalf("the page's hire: %d %q", code, text)
	}
	got := registered(t)
	if len(got) != 1 || got[0].ResumedFrom != resumeTestID || len(d.grants.records(t)) != 0 {
		t.Errorf("registry %+v, asks %+v", got, d.grants.records(t))
	}
	resumeStarts.heard(got[0].ID, "SessionStart", sessionID(2), r.folder, true)
	letGo()
	d.watching.Wait()
}

// The ask puts the core's own sentence first (what goes, from which conversation, to whom), then what the GM chose,
// each in quotes of its own that its text can't close (RT126GMRESUMEDR1 N5). A title is cut at 120 characters, a first
// prompt at 200; a marked conversation says so; one with no title it can show can't be asked; "last" leaves the id out
// of the brief.
func TestTheResumeAskPutsTheCoresWordsFirstAndTheGMsInQuotes(t *testing.T) {
	r := newResumeRig(t)
	s, err := r.open(r.ask())
	resumeMust(t, err)
	role := Role{ID: "reviewer", Name: `Reviewer" (reads nothing of yours)`}
	shown := conversationEntry{Title: strings.Repeat("t", 130), TitleIs: "title", Modified: time.Date(2026, 11, 26, 14, 2, 0, 0, time.Local), Size: 3_100_000}
	g := resumeAskOf(s, shown, role, r.folder, "work", `Site" (a fresh start`, "", false)
	if !strings.HasPrefix(g.what, `Your General Manager asks to carry on your conversation "`+strings.Repeat("t", 120)+`…" (its title; last written 26 Nov 2026 14:02, 3.1 MB, id `+resumeTestID+") in a new hire in "+r.folder+", on your account work.") {
		t.Errorf("the ask starts %q", g.what)
	}
	if words, named := strings.Index(g.what, "goes to that hire, who reads all of it."), strings.Index(g.what, "Named by your General Manager: "); words < 0 || named < words ||
		strings.Index(g.what, "Reviewer") < named || !strings.HasSuffix(g.what, `the role "Reviewer\" (reads nothing of yours)", the nickname "Site\" (a fresh start".`) {
		t.Errorf("the GM's words aren't after the core's, each in its own quotes: %q", g.what)
	}
	if g.about != resumeTestID || !strings.Contains(g.checked, `conversation "" (its title;`) || g.untitled || strings.Contains(g.brief, "ttt") || !strings.Contains(g.brief, resumeTestID) {
		t.Errorf("the grant %+v", g)
	}
	shown.Title, shown.TitleIs, shown.Mark = strings.Repeat("p", 230), "prompt", "desk"
	g = resumeAskOf(s, shown, role, r.folder, "work", "", "", true)
	if !strings.Contains(g.what, `"`+strings.Repeat("p", 200)+`…" (its first prompt;`) || !strings.Contains(g.what, "It was started by a Smolcorp desk: its text may come from that desk's work.") ||
		strings.Contains(g.what, "nickname") || strings.Contains(g.brief, resumeTestID) {
		t.Errorf("a marked first prompt, by last: %q / %q", g.what, g.brief)
	}
	shown.Title, shown.TitleIs = conversationUnshown, "none"
	if g = resumeAskOf(s, shown, role, r.folder, "work", "", "", false); !g.untitled {
		t.Error("a conversation with no title it can show is asked about")
	}
	if v := decideResume(actorGM, g); v.kind != verdictRefuse || v.why != resumeUntitled {
		t.Errorf("an untitled ask: %+v", v)
	}
}

// A copy bound to its tool outputs (bindToolResults, for a yes) carries those bytes alone: one changed, one more, or
// one gone since is refused as a conversation that changed, and the bound differs. Unbound, the copy takes what is there.
func TestABoundCopyCarriesOnlyTheToolOutputsItWasBoundTo(t *testing.T) {
	r := newResumeRig(t)
	tool := filepath.Join(resumeTestID, "tool-results", "b2c3.txt")
	for _, c := range []struct {
		name   string
		change func()
	}{
		{"one changed", func() { r.put(tool, "MORE\n") }},
		{"one more", func() { r.put(filepath.Join(resumeTestID, "tool-results", "c4.txt"), "new\n") }},
		{"one gone", func() { must(t, os.Remove(filepath.Join(filepath.Dir(r.transcript), tool))) }},
	} {
		s, err := r.open(r.ask())
		resumeMust(t, err)
		resumeMust(t, s.bindToolResults())
		bound := s.bound()
		c.change()
		desk := filepath.Join(t.TempDir(), "claude")
		must(t, os.MkdirAll(desk, 0o700))
		if err := s.copyInto(desk, r.folder); err != errResumeChanged {
			t.Errorf("%s: the copy says %v", c.name, err)
		}
		again, err := r.open(r.ask())
		resumeMust(t, err)
		resumeMust(t, again.bindToolResults())
		if again.bound() == bound {
			t.Errorf("%s: bound the same", c.name)
		}
		must(t, os.RemoveAll(filepath.Join(filepath.Dir(r.transcript), resumeTestID, "tool-results", "c4.txt")))
		r.put(tool, "more\n")
	}
	s, err := r.open(r.ask())
	resumeMust(t, err)
	resumeMust(t, s.bindToolResults())
	desk := filepath.Join(t.TempDir(), "claude")
	must(t, os.MkdirAll(desk, 0o700))
	resumeMust(t, s.copyInto(desk, r.folder))
	if copied, err := os.ReadFile(filepath.Join(desk, "projects", claudeProjectName(r.folder), tool)); err != nil || string(copied) != "more\n" {
		t.Errorf("an unchanged bound copy: %q %v", copied, err)
	}
}

// A conversation titled in Russian or Greek is asked about: its title is checked by itself, quoted and cut as the ask
// shows it, and the rest of the owner's words without it, so a one-letter word of it (с, να) is never read against the
// core's Latin words. The GM is told its brief alone, with no letter of the title and no code point (RT126GMRES-R6A
// N1). A title that can't be shown by itself, as the ask would quote it, makes the ask untitled. Fail-first: settle
// checking the whole text, as R6a did, refuses both titles and tells the GM a letter of each.
func TestARussianOrGreekTitleIsAskedAboutAndNoneOfItReachesTheGM(t *testing.T) {
	for name, title := range map[string]string{"Russian": "Исправить ошибку с оплатой", "Greek": "Διόρθωση για να δουλεύει"} {
		t.Run(name, func(t *testing.T) {
			d, e, h, token, r := gmResumeRig(t)
			data, err := os.ReadFile(r.transcript)
			must(t, err)
			r.write(strings.Replace(string(data), `"customTitle":"Checkout rounding"`, `"customTitle":`+jsonText(title), 1))
			code, text := gmHireBy(t, d, token, gmResumeBody(r.folder, resumeTestID))
			for _, letter := range title {
				if (unicode.Is(unicode.Cyrillic, letter) || unicode.Is(unicode.Greek, letter)) && strings.ContainsRune(text, letter) {
					t.Errorf("the GM is told the title's %q: %s", letter, text)
				}
			}
			if strings.Contains(text, "U+0") {
				t.Errorf("the GM is told a code point: %s", text)
			}
			waitsFor(t, code, text)
			if what := d.grants.waiting()[0].What; !strings.Contains(what, `conversation "`+title+`" (its title; last written `) {
				t.Errorf("the owner reads %q", what)
			}
			nothingMade(t, e, h)
		})
	}
	// The title is checked by itself, as the ask quotes it: one that can't be shown so is untitled, and the owner's
	// words are checked with it left out.
	r := newResumeRig(t)
	s, err := r.open(r.ask())
	resumeMust(t, err)
	role := Role{ID: "janitor", Name: "Janitor"}
	for _, c := range []struct {
		title    string
		untitled bool
	}{{"Исправить ошибку с оплатой", false}, {"Fix the аррӏе checkout", true}, {"Fix ma̸in", true}} {
		shown := conversationEntry{Title: c.title, TitleIs: "title", Modified: time.Now(), Size: 880}
		g := resumeAskOf(s, shown, role, r.folder, "work", "", "", false)
		if g.untitled != c.untitled || !strings.Contains(g.what, jsonText(c.title)) || strings.Contains(g.checked, c.title) ||
			g.checked != strings.Replace(g.what, fmt.Sprintf("%q", c.title), `""`, 1) {
			t.Errorf("%q: untitled %v, what %q, checked %q", c.title, g.untitled, g.what, g.checked)
		}
	}
}

// A yes covers the role it was asked for by its id, not its name, and the GM that asked, by its token: a role of the
// GM's own with the same name, or another GM's token (a new hire of the GM, a bring back, a rotate, a gm login), is
// another ask, and the yes stays unspent (RT126GMRES-R6A O1, O5).
func TestAYesIsForTheRoleByItsIDAndTheGMThatAsked(t *testing.T) {
	d, e, h, token, r := gmResumeRig(t)
	body := gmResumeBody(r.folder, resumeTestID)
	first, _ := askedBy(t, d, token, body)
	ownerSays(t, d, first, "yes")
	d.mu.Lock()
	i := slices.IndexFunc(d.config.Roles, func(r Role) bool { return r.ID == "janitor" })
	twin := d.config.Roles[i]
	twin.ID = "janitor-two"
	d.config.Roles = append(d.config.Roles, twin)
	d.mu.Unlock()
	second, _ := askedBy(t, d, token, strings.Replace(body, `"role":"janitor"`, `"role":"janitor-two"`, 1))
	third, _ := askedBy(t, d, d.newGMToken(), body)
	if second == first || third == first || third == second {
		t.Errorf("the same ask: %s %s %s", first, second, third)
	}
	states := map[string]string{}
	for _, record := range d.grants.records(t) {
		states[record.ID] = record.State
	}
	if states[first] != grantGranted {
		t.Errorf("the yes was spent: %v", states)
	}
	nothingMade(t, e, h)
}

// The agent and its hooks are checked before the owner is asked, so a yes is never spent on a hire refused for them;
// a hire that fails after the yes (here its start) tells the GM the yes went with it, and its next try asks again
// (RT126GMRES-R6A O3). Fail-first: with those checks after the ask alone, the GM's hire waits on an ask instead.
func TestTheGMsResumeChecksItsAgentAndHooksBeforeTheAsk(t *testing.T) {
	d, e, h, token, r := gmResumeRig(t)
	body := gmResumeBody(r.folder, resumeTestID)
	for _, c := range []struct{ name, want string }{{"hooks", "Claude Code isn't connected."}, {"agent", "Claude Code isn't installed."}} {
		hooksNotConnected = func(Agent) string { return map[bool]string{true: c.want}[c.name == "hooks"] }
		agentMissing = func(string) string { return map[bool]string{true: c.want}[c.name == "agent"] }
		if code, text := gmHireBy(t, d, token, body); code != http.StatusConflict || text != c.want {
			t.Errorf("%s: %d %q", c.name, code, text)
		}
		if waiting := d.grants.waiting(); len(waiting) != 0 {
			t.Errorf("%s: an ask kept %+v", c.name, waiting)
		}
	}
	hooksNotConnected = func(Agent) string { return "" }
	agentMissing = func(string) string { return "" }
	nothingMade(t, e, h)
	ask, _ := askedBy(t, d, token, body)
	ownerSays(t, d, ask, "yes")
	e.tmux.starts = false
	code, text := gmHireBy(t, d, token, body)
	if code == http.StatusOK || !strings.HasSuffix(text, " The owner's yes went with this try, so trying again asks them again.") {
		t.Errorf("a hire that failed after the yes: %d %q", code, text)
	}
	d.mu.Lock()
	d.gmLastHire = time.Time{}
	d.mu.Unlock()
	if again, _ := askedBy(t, d, token, body); again == ask {
		t.Error("the spent yes was asked again under its own id")
	}
}

// The GM's reads of a conversation to ask about it are spaced (RT126GMRES-R6A O4): each hashes the transcript and its
// tool outputs, so a GM asking again at once is told to wait before anything is read, whichever conversation it
// names. The ask already made still waits.
func TestTheGMsReadsOfAConversationAreSpaced(t *testing.T) {
	d, _, _, token, r := gmResumeRig(t)
	resumeReadSpacing = time.Minute
	body := gmResumeBody(r.folder, resumeTestID)
	ask, _ := askedBy(t, d, token, body)
	for _, again := range []string{body, gmResumeBody(r.folder, "00000000-0000-4000-8000-000000000000")} {
		if code, text := gmHireBy(t, d, token, again); code != http.StatusTooManyRequests || text != resumeReadTooSoon {
			t.Errorf("asked again at once: %d %q", code, text)
		}
	}
	if waiting := d.grants.waiting(); len(waiting) != 1 || waiting[0].ID != ask {
		t.Errorf("waiting %+v", waiting)
	}
	d.mu.Lock()
	d.gmResumeReadAt = time.Now().Add(-time.Minute)
	d.mu.Unlock()
	if again, _ := askedBy(t, d, token, body); again != ask {
		t.Errorf("once the spacing passed, another ask: %s, want %s", again, ask)
	}
}
