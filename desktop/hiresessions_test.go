//go:build !windows

package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The core's records of each desk's conversations (DSGMRESUME §3.3, piece R1b): what a desk's own hook key names goes
// in its row, its last session from its own Claude folder alone and never the one it was resumed from; nothing a desk
// names more pushes an id out (RT126GMRESUMEDR1 N4); sessions.json's desks are merged in at the start; and the
// records keep every such conversation from being carried into a desk as the owner's. Every row works on a stand-in
// home and support folder of its own.

// sessionRow is a hire's row for these tests: a developer working in folder, with its own Claude folder made.
func sessionRow(t *testing.T, id, folder, state string) Hire {
	t.Helper()
	h := Hire{ID: id, Name: "Developer", Role: "developer", Folder: keptPath(folder), State: state}
	must(t, updateRegistry(func(f *registryFile) { f.hires = append(f.hires, h) }))
	must(t, os.MkdirAll(deskClaudeFolder(supportDir, id), 0o700))
	return h
}

// rowOf is hire id's row as the registry holds it now.
func rowOf(t *testing.T, id string) Hire {
	t.Helper()
	hires := registered(t)
	i := slices.IndexFunc(hires, func(h Hire) bool { return h.ID == id })
	if i < 0 {
		t.Fatalf("no row %s", id)
	}
	return hires[i]
}

// sessionID is the n-th made-up conversation id.
func sessionID(n int) string { return fmt.Sprintf("%08x-0000-4000-8000-%012x", n, n) }

// hookEvent is a Claude Code hook event of session id in folder, its transcript at transcript.
func deskHookEvent(name, id, folder, transcript string) map[string]any {
	return map[string]any{"hook_event_name": name, "session_id": id, "cwd": folder, "transcript_path": transcript}
}

// What a desk's own key names goes in its row: every id (Sessions), wherever its transcript is; its last session
// (Session) from a SessionStart whose transcript is in its own Claude folder alone, following a /clear, never the one
// it was resumed from. The owner's key, a launcher's, and an id that isn't a conversation's, write nothing; nor can
// the registry's edit route; a fired row keeps hearing.
func TestADesksOwnKeyKeepsItsSessionsInItsRow(t *testing.T) {
	d := newTestDeck(t)
	folder := filepath.Join(homeDir, "api")
	must(t, os.MkdirAll(folder, 0o700))
	sessionRow(t, "h1", folder, "working")
	resumed := sessionID(99)
	must(t, updateRegistry(func(f *registryFile) { f.hires[0].ResumedFrom = resumed }))
	own := func(id string) string {
		return filepath.Join(deskClaudeFolder(supportDir, "h1"), "projects", claudeProjectName(folder), id+".jsonl")
	}
	account := func(id string) string {
		return filepath.Join(homeDir, ".claude", "projects", claudeProjectName(folder), id+".jsonl")
	}
	send := func(desk string, event map[string]any) {
		t.Helper()
		if !d.ingestAs(currentHookDesks(), desk, event, "claude", "headless:h1-run", folder, 0, "", nowMillis()) {
			t.Fatalf("the event was refused: %v", event)
		}
	}
	want := func(step, session string, sessions ...string) {
		t.Helper()
		row := rowOf(t, "h1")
		if row.Session != session || !slices.Equal(deskSessions(row), sessions) || row.ResumedFrom != resumed {
			t.Errorf("%s: session %q sessions %q resumedFrom %q, want %q %q", step, row.Session, row.Sessions, row.ResumedFrom, session, sessions)
		}
	}
	a, b, c, e := sessionID(1), sessionID(2), sessionID(3), sessionID(5)
	send("h1", deskHookEvent("SessionStart", a, folder, own(a)))
	want("its first start", a, a)
	send("h1", deskHookEvent("PreToolUse", a, folder, own(a)))
	want("again, the same", a, a)
	send("h1", deskHookEvent("SessionStart", b, folder, account(b)))
	want("a start whose transcript is in the account's folder", a, a, b)
	send("h1", deskHookEvent("UserPromptSubmit", e, folder, own(e)))
	want("not a start", a, a, b, e)
	send("h1", deskHookEvent("SessionStart", c, folder, own(c)))
	want("after a /clear", c, a, b, e, c)
	send("h1", deskHookEvent("SessionStart", resumed, folder, own(resumed)))
	want("the one it was resumed from", c, a, b, e, c, resumed)
	send("h1", deskHookEvent("SessionStart", "s-1", folder, own("s-1")))
	want("not a conversation's id", c, a, b, e, c, resumed)
	// The owner's own key: no desk's row.
	send("", deskHookEvent("SessionStart", sessionID(4), folder, account(sessionID(4))))
	want("the owner's key", c, a, b, e, c, resumed)
	// A launcher's own key names no row.
	noteDeskSession(deskSessionNote{Desk: "launcher:h1", ID: sessionID(6), Own: true, Start: true})
	want("a launcher's key", c, a, b, e, c, resumed)
	// None of the three from the registry's edit route.
	for _, field := range []string{"session", "sessions", "resumedFrom"} {
		body, _ := json.Marshal(map[string]any{"id": "h1", field: sessionID(7)})
		if _, refused := editHire(registryPath(), body, func(Hire) deskLook { return deskLook{} }); refused == nil || refused.status != http.StatusBadRequest {
			t.Errorf("the edit route took %s: %+v", field, refused)
		}
	}
	want("after the edits", c, a, b, e, c, resumed)
	// A fired row keeps hearing: its desk's ids stay known.
	must(t, updateRegistry(func(f *registryFile) { f.hires[0].State = "fired" }))
	f := sessionID(8)
	send("h1", deskHookEvent("SessionStart", f, folder, own(f)))
	want("fired", f, a, b, e, c, resumed, f)
}

// RT126GMRESUMEDR1 N4: a desk can't push an id out of its row by naming many more. Ids whose transcript was in its own
// Claude folder stop at the first 256; one reported anywhere else still goes in, up to 1,024 in all; nothing is ever
// taken out.
func TestADeskCantPushAnIdOutOfItsRecords(t *testing.T) {
	isolate(t)
	sessionRow(t, "h1", filepath.Join(homeDir, "api"), "working")
	planted := sessionID(0xfacade)
	noteDeskSession(deskSessionNote{Desk: "h1", ID: planted})
	for n := range 300 {
		noteDeskSession(deskSessionNote{Desk: "h1", ID: sessionID(n), Own: true})
	}
	kept := deskSessions(rowOf(t, "h1"))
	if len(kept) != deskSessionsMost || kept[0] != planted || !slices.Contains(kept, sessionID(0)) ||
		!slices.Contains(kept, sessionID(254)) || slices.Contains(kept, sessionID(255)) {
		t.Fatalf("after 300 of its own: %d ids, first %q", len(kept), kept[0])
	}
	for n := range deskSessionsKeptMost {
		noteDeskSession(deskSessionNote{Desk: "h1", ID: sessionID(200000 + n), Account: true})
	}
	row := rowOf(t, "h1")
	kept = deskSessions(row)
	if len(kept) != deskSessionsKeptMost || kept[0] != planted || !slices.Contains(kept, sessionID(200000)) ||
		slices.Contains(kept, sessionID(200000+deskSessionsKeptMost-1)) {
		t.Errorf("after many reported elsewhere: %d ids", len(kept))
	}
	if !hireNamesSession(row, strings.ToUpper(planted)) || !hireNamesSession(row, sessionID(0)) {
		t.Error("the records lost an id")
	}
	// RT126GMRES-R1B O1: ids named with no transcript the core takes stop at the first 64, so a desk naming many can't
	// stop its later ones from an account's folder being kept.
	sessionRow(t, "h2", filepath.Join(homeDir, "api"), "working")
	for n := range 100 {
		noteDeskSession(deskSessionNote{Desk: "h2", ID: sessionID(300000 + n)})
	}
	if kept := deskSessions(rowOf(t, "h2")); len(kept) != deskSessionsUnplacedMost || kept[0] != sessionID(300000) {
		t.Fatalf("after 100 with no transcript: %d ids", len(kept))
	}
	later := sessionID(0x1a7e)
	noteDeskSession(deskSessionNote{Desk: "h2", ID: later, Account: true})
	if kept := deskSessions(rowOf(t, "h2")); len(kept) != deskSessionsUnplacedMost+1 || kept[len(kept)-1] != later {
		t.Errorf("an id from an account's folder after them: %d ids", len(kept))
	}
}

// RT126GMRES-R1B B1: a session heard on the window of a hire the office made is in the records, whichever key sent
// it, its launcher's own (a sandboxed plain hire) or your hooks (one with the sandbox off), and still once it has
// ended: in its plain hire's row when it has one, else in the registry's list. A launcher of your own isn't a hire's,
// and nothing of its sessions is kept.
func TestAnOfficeHiresWindowKeepsItsConversationsInTheRecords(t *testing.T) {
	d := newTestDeck(t)
	folder := filepath.Join(homeDir, "hires")
	must(t, os.MkdirAll(folder, 0o700))
	// A plain hire with a worktree of its own is on record in its own file (plainhireend.go), never in a registry row
	// (RT126GMRES-R1BR1 N2): its ids go in the list. An engine hire's window has its hire's row.
	plain, engine := "plain-0123456789ab", "h-window"
	must(t, keepPlainHire(Hire{ID: plain, Name: "Developer", Role: "developer", Folder: keptPath(folder), Worktree: keptPath(folder), State: "working"}))
	must(t, updateRegistry(func(f *registryFile) {
		f.hires = append(f.hires, Hire{ID: engine, Name: "Developer", Role: "developer", Folder: keptPath(folder), State: "working"})
	}))
	d.mu.Lock()
	d.launchers["L1"] = &launcherTab{agent: Claude, folder: folder, office: true, hired: true, hookHash: hashKey("stand-in-1"), gone: make(chan struct{})}
	d.launchers["L2"] = &launcherTab{agent: Claude, folder: folder, office: true, hired: true, sandboxOff: true, gone: make(chan struct{})}
	d.launchers["L3"] = &launcherTab{agent: Claude, folder: folder, office: true, hired: true, plainDesk: plain, hookHash: hashKey("stand-in-3"), gone: make(chan struct{})}
	d.launchers["L4"] = &launcherTab{agent: Claude, folder: folder, gone: make(chan struct{})}
	d.launchers["L5"] = &launcherTab{agent: Claude, folder: folder, office: true, hireID: engine, gone: make(chan struct{})}
	d.mu.Unlock()
	for _, c := range []struct {
		name, desk, tab string
		n               int
		row, listed     bool
	}{
		{"a sandboxed plain hire, its launcher's key", "launcher:L1", "launcher:L1", 0xbad1, false, true},
		{"a plain hire with the sandbox off, your hooks", "", "launcher:L2", 0xbad2, false, true},
		{"a plain hire on record, its launcher's key", "launcher:L3", "launcher:L3", 0xbad3, false, true},
		{"an engine hire's window, your hooks", "", "launcher:L5", 0xbad5, true, false},
		{"a launcher of your own", "", "launcher:L4", 0x0e4, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			id := sessionID(c.n)
			tr := filepath.Join(homeDir, ".claude", "projects", claudeProjectName(folder), id+".jsonl")
			for _, event := range []string{"SessionStart", "UserPromptSubmit", "SessionEnd"} {
				if !d.ingestAs(currentHookDesks(), c.desk, deskHookEvent(event, id, folder, tr), "claude", c.tab, folder, 0, "", nowMillis()) {
					t.Fatalf("%s was refused", event)
				}
			}
			d.mu.Lock()
			live, refusal := d.sessions.Get(id), d.resumeRecordsRefusal(id)
			d.mu.Unlock()
			if live != nil {
				t.Fatal("its session didn't end: this row proves nothing")
			}
			kept := c.row || c.listed
			if want := "a Smolcorp desk's"; kept && !strings.Contains(refusal, want) || !kept && refusal != "" {
				t.Errorf("once ended: %q", refusal)
			}
			if got := slices.Contains(deskSessions(rowOf(t, engine)), id); got != c.row {
				t.Errorf("in the engine hire's row: %v", got)
			}
			listed := slices.ContainsFunc(heardSessions(readRegistry(registryPath(), false)), func(s heardSession) bool {
				return s.ID == id && s.By == launcherDesk(strings.TrimPrefix(c.tab, "launcher:"))
			})
			if listed != c.listed {
				t.Errorf("in the registry's list: %v", listed)
			}
		})
	}
}

// The registry's list keeps the first ids, each window's up to its share, so one window naming many can't stop
// another's from being kept: 64 while their transcripts were in no account's folder, 256 in all, 4,096 for every window.
// An id kept already isn't kept twice, whatever its case.
func TestAWindowCantFillTheRecordsListForAnother(t *testing.T) {
	isolate(t)
	for n := range 100 {
		noteHeardSession(heardNote{By: "launcher:A", ID: sessionID(n)})
	}
	for n := range 300 {
		noteHeardSession(heardNote{By: "launcher:A", ID: sessionID(1000 + n), Account: true})
	}
	noteHeardSession(heardNote{By: "launcher:A", ID: strings.ToUpper(sessionID(0)), Account: true})
	noteHeardSession(heardNote{By: "launcher:B", ID: sessionID(0xb0b)})
	noteHeardSession(heardNote{By: "launcher:B", ID: "s-1"})
	list := heardSessions(readRegistry(registryPath(), false))
	byA := slices.DeleteFunc(slices.Clone(list), func(s heardSession) bool { return s.By != "launcher:A" })
	if len(byA) != deskSessionsMost || byA[0].ID != sessionID(0) || byA[deskSessionsUnplacedMost-1].ID != sessionID(deskSessionsUnplacedMost-1) ||
		byA[deskSessionsUnplacedMost].ID != sessionID(1000) {
		t.Fatalf("window A: %d ids", len(byA))
	}
	if last := list[len(list)-1]; len(list) != deskSessionsMost+1 || last != (heardSession{ID: sessionID(0xb0b), By: "launcher:B"}) {
		t.Errorf("window B after A: %d ids, last %+v", len(list), last)
	}
	full := make([]heardSession, heardSessionsMost)
	for i := range full {
		full[i] = heardSession{ID: sessionID(5000 + i), By: "launcher:x" + strconv.Itoa(i%64)}
	}
	if (heardNote{By: "launcher:C", ID: sessionID(1), Account: true}).take(heardListFrom(full)) != heardFull ||
		(heardNote{By: "launcher:C", ID: sessionID(1), Account: true}).take(heardListFrom(full[1:])) != heardTaken {
		t.Error("the list's whole cap")
	}
	// The conversations from before the records have a share of their own beside the windows'.
	if (heardNote{By: heardBeforeRecords, ID: sessionID(1)}).take(heardListFrom(full)) != heardTaken ||
		(heardNote{By: "launcher:C", ID: sessionID(1), Account: true}).take(heardListFrom(append(slices.Clone(full[1:]),
			heardSession{ID: sessionID(2), By: heardBeforeRecords}))) != heardTaken {
		t.Error("the share from before the records")
	}
}

// heardListFrom is list as the registry's list reads it.
func heardListFrom(list []heardSession) heardList {
	read := heardList{list: list, ids: map[string]bool{}}
	for _, s := range list {
		read.ids[strings.ToLower(s.ID)] = true
	}
	return read
}

// RT126GMRES-R1B B1: a hire in T3 Code's own Claude Code, heard through your hooks, is never a desk, and its
// conversation is kept in that hire's row, so a later list of its worktree never offers it as yours.
func TestAT3HiresOwnConversationIsKeptInItsRow(t *testing.T) {
	d, home := t3Deck(t, Hire{ID: t3DeskTestID})
	worktree := t3DeskHire(home, t3DeskTestID).Worktree.storedOnly()
	id := sessionID(0x73)
	hookOn(d, id, "SessionStart", worktree, "", worktree, 10)
	hookOn(d, id, "Stop", filepath.Join(worktree, "src"), "", "", 11)
	if knownSession(d, id) {
		t.Fatal("the hire's own session is a session")
	}
	if got := deskSessions(rowOf(t, t3DeskTestID)); !slices.Equal(got, []string{id}) {
		t.Errorf("its row: %q", got)
	}
	d.mu.Lock()
	refusal := d.resumeRecordsRefusal(id)
	d.mu.Unlock()
	if !strings.Contains(refusal, "a Smolcorp desk's") {
		t.Errorf("its conversation: %q", refusal)
	}
	// Someone else's session elsewhere is no hire's.
	other := sessionID(0x74)
	hookOn(d, other, "SessionStart", filepath.Join(home, "repo"), "", filepath.Join(home, "repo"), 12)
	if got := deskSessions(rowOf(t, t3DeskTestID)); !slices.Equal(got, []string{id}) {
		t.Errorf("its row after another's: %q", got)
	}
}

// RT126GMRES-R1B O5: the folder a desk names at its resumed start is resolved only while its check waits for that
// SessionStart, and only when it isn't the folder checked as written; the deck asks before it takes its lock.
func TestAResumedStartsFolderIsResolvedOnlyWhileItsCheckWaits(t *testing.T) {
	isolate(t)
	resumeClaude(t, "2.1.332 (Claude Code)")
	folder := filepath.Join(homeDir, "notes")
	must(t, os.MkdirAll(folder, 0o700))
	folder, _ = filepath.EvalSymlinks(folder)
	link := filepath.Join(homeDir, "notes-link")
	must(t, os.Symlink(folder, link))
	if got := resumeStarts.placeFor("h1", "SessionStart", link); got != "" {
		t.Errorf("no check: %q", got)
	}
	resumeStarts.arm("h1", folder, sessionID(1))
	t.Cleanup(func() { resumeStarts.forget("h1") })
	for _, c := range []struct{ event, cwd, want string }{
		{"SessionStart", link, folder},
		{"SessionStart", folder, ""},
		{"PreToolUse", link, ""},
		{"SessionStart", "notes", ""},
	} {
		if got := resumeStarts.placeFor("h1", c.event, c.cwd); got != c.want {
			t.Errorf("%s in %s: %q, want %q", c.event, c.cwd, got, c.want)
		}
	}
	resumeStarts.heardAt("h1", "SessionStart", sessionID(2), link, folder, true)
	if passed, _ := resumeStarts.verdict("h1"); !passed {
		t.Error("its start through a link, resolved before")
	}
	if got := resumeStarts.placeFor("h1", "SessionStart", link); got != "" {
		t.Errorf("once answered: %q", got)
	}
}

// The ids desks reported before their rows kept them (sessions.json's desk, reportedBy) are merged into those rows at
// the start, as kept ids: once in effect (an id already there is left), a launcher's and an id that isn't a
// conversation's left out, and a row whose own ids are full still takes them.
func TestSessionsADeskReportedAreMergedFromSessionsJSONAtTheStart(t *testing.T) {
	folder := ""
	a, b := sessionID(1), sessionID(2)
	d := newTestDeckAfter(t, func() {
		folder = filepath.Join(homeDir, "api")
		sessionRow(t, "h1", folder, "fired")
		sessionRow(t, "h2", folder, "working")
		saved := savedDeck{SavedAt: nowMillis(), Sessions: []savedSession{
			{ID: a, Agent: "claude", Desk: "h1", Tab: "headless:gone"},
			{ID: sessionID(3), Agent: "claude", Desk: "launcher:l1", Tab: "headless:gone"},
			{ID: "s-1", Agent: "claude", Desk: "h1", Tab: "headless:gone"},
			{ID: sessionID(4), Agent: "claude", Tab: "headless:gone"},
			{ID: b, Agent: "claude", Desk: "nobody", Tab: "headless:gone"},
		}}
		data, _ := json.Marshal(saved)
		must(t, os.WriteFile(sessionsFile, data, 0o600))
	})
	_ = d
	if got := deskSessions(rowOf(t, "h1")); !slices.Equal(got, []string{a}) {
		t.Errorf("h1 after the start: %q", got)
	}
	if got := deskSessions(rowOf(t, "h2")); len(got) != 0 {
		t.Errorf("h2 after the start: %q", got)
	}
	mergeReportedSessions([]savedSession{{ID: a, Desk: "h1"}})
	if got := deskSessions(rowOf(t, "h1")); !slices.Equal(got, []string{a}) {
		t.Errorf("merged again: %q", got)
	}
	for n := range deskSessionsMost {
		noteDeskSession(deskSessionNote{Desk: "h2", ID: sessionID(1000 + n), Own: true})
	}
	mergeReportedSessions([]savedSession{{ID: b, Desk: "h2"}})
	if got := deskSessions(rowOf(t, "h2")); len(got) != deskSessionsMost+1 || got[deskSessionsMost] != b {
		t.Errorf("a full row: %d ids", len(got))
	}
}

// The rows' records keep a desk's conversation out of a hire, whatever its case: its last session, the one it was
// resumed from, and any its key named, a fired row's too. A conversation no row names is left to the other checks.
func TestTheRowsRecordsKeepTheirDesksConversationsOut(t *testing.T) {
	d := newTestDeck(t)
	must(t, updateRegistry(func(f *registryFile) {
		f.hires = append(f.hires,
			Hire{ID: "f1", Name: "Developer", Role: "developer", Folder: keptPath("/x"), State: "fired", Session: sessionID(1)},
			Hire{ID: "f2", Name: "Developer", Role: "developer", Folder: keptPath("/x"), State: "working", ResumedFrom: sessionID(2)},
			Hire{ID: "f3", Name: "Developer", Role: "developer", Folder: keptPath("/x"), State: "failed", Sessions: sessionID(9) + "," + sessionID(0xabcdef)})
	}))
	d.mu.Lock()
	defer d.mu.Unlock()
	for id, want := range map[string]string{
		sessionID(1):                         "a Smolcorp desk's",
		sessionID(2):                         "a Smolcorp desk's",
		sessionID(0xabcdef):                  "a Smolcorp desk's",
		strings.ToUpper(sessionID(0xabcdef)): "a Smolcorp desk's",
		sessionID(4):                         "",
	} {
		if got := d.resumeRecordsRefusal(id); want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}

// The start check of a resumed desk (DSGMRESUME §3.3), as the deck hears its events: its first SessionStart passes
// only with a session of its own, its transcript in its own Claude folder, working in the folder checked; the id it
// was resumed from refuses it at any event; other events before change nothing; once answered, nothing changes it.
func TestAResumedStartIsCheckedAtItsFirstSessionStart(t *testing.T) {
	isolate(t)
	resumeClaude(t, "2.1.332 (Claude Code)")
	folder := filepath.Join(homeDir, "notes")
	must(t, os.MkdirAll(folder, 0o700))
	folder, _ = filepath.EvalSymlinks(folder)
	link := filepath.Join(homeDir, "notes-link")
	must(t, os.Symlink(folder, link))
	from, fresh := sessionID(1), sessionID(2)
	words := "Claude Code didn't start this conversation as Smolcorp expects (version 2.1.332). Start fresh, or tell Smolcorp's makers"
	type heard struct {
		event, id, cwd string
		own            bool
	}
	for _, c := range []struct {
		name   string
		events []heard
		passed bool
		why    string
	}{
		{"its own session in the folder", []heard{{"SessionStart", fresh, folder, true}}, true, ""},
		{"through a link to it", []heard{{"SessionStart", fresh, link, true}}, true, ""},
		{"other events first", []heard{{"Notification", fresh, folder, true}, {"SessionStart", fresh, folder, true}}, true, ""},
		{"only other events", []heard{{"UserPromptSubmit", fresh, folder, true}}, false, ""},
		{"the id it was resumed from", []heard{{"SessionStart", from, folder, true}}, false, words},
		{"that id in capitals", []heard{{"SessionStart", strings.ToUpper(from), folder, true}}, false, words},
		{"that id before its start", []heard{{"PreToolUse", from, folder, true}, {"SessionStart", fresh, folder, true}}, false, words},
		{"another folder", []heard{{"SessionStart", fresh, homeDir, true}}, false, words},
		{"a folder that isn't a path", []heard{{"SessionStart", fresh, "notes", true}}, false, words},
		{"a transcript elsewhere", []heard{{"SessionStart", fresh, folder, false}}, false, words},
		{"no id", []heard{{"SessionStart", "", folder, true}}, false, words},
		{"answered, then the id it was from", []heard{{"SessionStart", fresh, folder, true}, {"PreToolUse", from, folder, true}}, true, ""},
		{"refused, then a good start", []heard{{"SessionStart", fresh, homeDir, true}, {"SessionStart", fresh, folder, true}}, false, words},
	} {
		t.Run(c.name, func(t *testing.T) {
			resumeStarts.arm("h1", folder, from)
			t.Cleanup(func() { resumeStarts.forget("h1") })
			for _, e := range c.events {
				resumeStarts.heard("h1", e.event, e.id, e.cwd, e.own)
				resumeStarts.heard("h2", "SessionStart", from, homeDir, false) // another desk's: not this check's
			}
			if passed, why := resumeStarts.verdict("h1"); passed != c.passed || why != c.why {
				t.Errorf("passed %v %q, want %v %q", passed, why, c.passed, c.why)
			}
		})
	}
	if passed, why := resumeStarts.verdict("h2"); !passed || why != "" {
		t.Errorf("a desk with no check: %v %q", passed, why)
	}
}

// A hire keeping a conversation, through the engine and its watch, the deck hearing its desk's own key: its row saves
// where it came from before its start, and its watch counts it working only once its first SessionStart passed the
// check (DSGMRESUME §3.3). One naming the conversation it was resumed from, working in another folder, or keeping its
// transcript elsewhere is stopped at once and fails with the check's words; one whose check never answers isn't
// working, whatever else is heard in its folder, and fails with them at the wait's end, unless its tmux session ended.
// Its row never takes the id it was resumed from as its session.
func TestAResumedHiresStartIsCheckedBeforeItCountsAsWorking(t *testing.T) {
	fresh := sessionID(2)
	refused := "Didn't start: Claude Code didn't start this conversation as Smolcorp expects (version 2.1.332). Start fresh, or tell Smolcorp's makers."
	for _, c := range []struct {
		name string
		// event is the desk's first SessionStart, from its folder and its own Claude folder; nil for none.
		event   func(folder, own, account string) map[string]any
		session string
		want    string
		// ended: its tmux session ends after it was heard from (RT126GMRES-R1BR1 O4′).
		ended bool
	}{
		{"its own session", func(folder, own, _ string) map[string]any {
			return deskHookEvent("SessionStart", fresh, folder, filepath.Join(own, fresh+".jsonl"))
		}, fresh, "", false},
		{"the id it was resumed from", func(folder, own, _ string) map[string]any {
			return deskHookEvent("SessionStart", resumeTestID, folder, filepath.Join(own, resumeTestID+".jsonl"))
		}, "", refused, false},
		{"another folder", func(_, own, _ string) map[string]any {
			return deskHookEvent("SessionStart", fresh, homeDir, filepath.Join(own, fresh+".jsonl"))
		}, fresh, refused, false},
		{"its transcript in the account's folder", func(folder, _, account string) map[string]any {
			return deskHookEvent("SessionStart", fresh, folder, filepath.Join(account, fresh+".jsonl"))
		}, "", refused, false},
		// RT126GMRES-R1B O3: heard from, but never a SessionStart that passed: the check's words, at the wait's end.
		{"never checked", nil, "", refused, false},
		// Heard from, then its tmux session ended: that, not the check's words.
		{"ended after it was heard from", nil, "", "Didn't start: its tmux session ended before it reported.", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, r := resumeEngineRig(t)
			macDeskLinks(t)
			deskAccount(t, "")
			d := startDeck(t)
			d.summaryProviders.set(map[summaryProvider]providerState{})
			source, err := r.open(r.ask())
			if err != nil {
				t.Fatal(err)
			}
			request := e.request("janitor")
			request.Folder, request.NoWorktree, request.Resume = r.folder, true, source
			hire, err := runManagedHire(request, e.o)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { resumeStarts.forget(hire.ID) })
			if row := rowOf(t, hire.ID); row.ResumedFrom != resumeTestID || row.State != "starting" {
				t.Errorf("before its start's answer: %+v", row)
			}
			if passed, why := resumeStarts.verdict(hire.ID); passed || why != "" {
				t.Errorf("its check isn't waiting: %v %q", passed, why)
			}
			own := filepath.Join(deskClaudeFolder(supportDir, hire.ID), "projects", claudeProjectName(r.folder))
			e.o.HeardFrom = d.hireHeardFrom
			if c.event != nil {
				if !d.ingestAs(currentHookDesks(), hire.ID, c.event(r.folder, own, filepath.Dir(r.transcript)), "claude", "headless:"+hire.ID, r.folder, 0, "", nowMillis()) {
					t.Fatal("its event was refused")
				}
			} else {
				// Its desk heard from in its folder, but never with a SessionStart: its check never answers.
				if !d.ingestAs(currentHookDesks(), hire.ID, deskHookEvent("UserPromptSubmit", fresh, r.folder, filepath.Join(own, fresh+".jsonl")), "claude", "headless:"+hire.ID, r.folder, 0, "", nowMillis()) {
					t.Fatal("its event was refused")
				}
				if !d.hireHeardFrom(hire) {
					t.Fatal("the session in its folder isn't heard from: this row proves nothing")
				}
			}
			e.tmux.up = !c.ended
			now := time.Unix(1000, 0)
			e.o.Now = func() time.Time { return now }
			e.o.Pause = func(d time.Duration) { now = now.Add(d) }
			watchManagedHire(hire, 0, e.o)
			row := rowOf(t, hire.ID)
			switch {
			case c.want == "" && (row.State != "working" || e.tmux.ran("kill-session")):
				t.Errorf("not working: %+v, killed %v", row, e.tmux.ran("kill-session"))
			case c.want != "" && (row.State != "failed" || row.Notes != c.want || e.tmux.ran("kill-session") == c.ended):
				t.Errorf("not stopped as it should be: %q %q, killed %v", row.State, row.Notes, e.tmux.ran("kill-session"))
			}
			if c.want == refused && c.event != nil && now.Sub(time.Unix(1000, 0)) > time.Second {
				t.Errorf("stopped only after %v", now.Sub(time.Unix(1000, 0)))
			}
			if row.Session != c.session || row.ResumedFrom != resumeTestID {
				t.Errorf("its records: session %q resumedFrom %q", row.Session, row.ResumedFrom)
			}
			resumeStarts.mu.Lock()
			left := resumeStarts.byDesk[hire.ID]
			resumeStarts.mu.Unlock()
			if left != nil {
				t.Error("its check was kept after its watch")
			}
		})
	}
}

// A resumed start refused after its check was armed (its tmux session didn't start) leaves no check behind, and a
// hire keeping no conversation never has one.
func TestAResumedStartRefusedLeavesNoCheck(t *testing.T) {
	e, r := resumeEngineRig(t)
	macDeskLinks(t)
	deskAccount(t, "")
	source, err := r.open(r.ask())
	if err != nil {
		t.Fatal(err)
	}
	request := e.request("janitor")
	request.Folder, request.NoWorktree, request.Resume = r.folder, true, source
	e.tmux.starts = false
	checks := func() int {
		resumeStarts.mu.Lock()
		defer resumeStarts.mu.Unlock()
		return len(resumeStarts.byDesk)
	}
	before := checks()
	if _, err := runManagedHire(request, e.o); err == nil || !e.tmux.ran("new-session") {
		t.Fatalf("the hire: %v, tmux asked %q", err, e.tmux.asked)
	}
	if left := checks(); left != before {
		t.Errorf("%d checks left, %d before", left, before)
	}
	e.tmux.starts = true
	plain := e.request("janitor")
	plain.Folder, plain.NoWorktree = r.folder, true
	hire, err := runManagedHire(plain, e.o)
	if err != nil {
		t.Fatal(err)
	}
	if passed, why := resumeStarts.verdict(hire.ID); !passed || why != "" || rowOf(t, hire.ID).ResumedFrom != "" || checks() != before {
		t.Errorf("a fresh hire: %v %q %+v", passed, why, rowOf(t, hire.ID))
	}
}

// writeTranscript puts a stand-in transcript of conversation id had in folder on account, as Claude Code keeps it.
func writeTranscript(t *testing.T, account, folder, id string) string {
	t.Helper()
	dir := filepath.Join(account, "projects", claudeProjectName(folder))
	must(t, os.MkdirAll(dir, 0o700))
	path := filepath.Join(dir, id+".jsonl")
	must(t, os.WriteFile(path, []byte("{}\n"), 0o600))
	return path
}

// RT126GMRES-R1BR1 N1: at the first start with the records, every conversation in the folder for hires on each
// account (a plain hire's from before the records, which neither its row nor the list kept) goes in the list, as
// spelled and as resolved, so none is offered as yours; one in a project in that folder doesn't. Only once: a later
// start leaves the list as it is.
func TestTheFolderForHiresConversationsFromBeforeTheRecordsAreKeptOnce(t *testing.T) {
	folder, work := "", ""
	written, resolved, second, yours, later := sessionID(0xbef1), sessionID(0xbef2), sessionID(0xbef3), sessionID(0x0e1), sessionID(0x1a7)
	d := newTestDeckAfter(t, func() {
		// A Mac that had a desk (its hires folder): one that never had one marks the records always instead
		// (FXGMRES-OLDER (a), TestAMacThatNeverHadADeskKeepsTheOwnersEarlierConversations).
		must(t, os.MkdirAll(filepath.Join(supportDir, "hires"), 0o700))
		folder, work = filepath.Join(homeDir, "hires"), filepath.Join(homeDir, ".claude-work")
		must(t, os.MkdirAll(filepath.Join(folder, "api"), 0o700))
		must(t, os.MkdirAll(work, 0o700))
		writeTranscript(t, filepath.Join(homeDir, ".claude"), folder, written)
		writeTranscript(t, filepath.Join(homeDir, ".claude"), physical(folder), resolved)
		writeTranscript(t, work, physical(folder), second)
		writeTranscript(t, filepath.Join(homeDir, ".claude"), filepath.Join(folder, "api"), yours)
		config, _ := json.Marshal(map[string]any{"hireFolder": folder, "claudeProfiles": []claudeProfile{{Name: "work", Dir: work}}})
		must(t, os.WriteFile(configFile, config, 0o600))
	})
	if folder == physical(folder) {
		t.Log("the stand-in home folder has no link on its way: both spellings are one")
	}
	refusal := func(id string) string {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.resumeRecordsRefusal(id)
	}
	for _, id := range []string{written, resolved, second} {
		if got := refusal(id); !strings.Contains(got, "a Smolcorp desk's") {
			t.Errorf("%s from before the records: %q", id, got)
		}
	}
	if got := refusal(yours); got != "" {
		t.Errorf("yours in a project in the folder for hires: %q", got)
	}
	f := readRegistry(registryPath(), false)
	if _, marked := f.rest[heardSessionsSinceField]; !marked {
		t.Error("the list isn't marked filled")
	}
	if list := heardSessions(f); len(list) != 3 || slices.ContainsFunc(list, func(s heardSession) bool { return s.By != heardBeforeRecords }) {
		t.Errorf("the list: %+v", list)
	}
	writeTranscript(t, filepath.Join(homeDir, ".claude"), folder, later)
	seedHeardSessions(folder, nil)
	if got := refusal(later); got != "" {
		t.Errorf("filled again at a later start: %q", got)
	}
}

// A start that finds no conversation in the folder for hires writes nothing, and isn't marked: a later one looks again.
func TestAStartWithNoConversationFromBeforeTheRecordsWritesNothing(t *testing.T) {
	isolate(t)
	must(t, os.MkdirAll(filepath.Join(supportDir, "hires"), 0o700)) // a Mac that had a desk (FXGMRES-OLDER (a))
	folder := filepath.Join(homeDir, "hires")
	must(t, os.MkdirAll(folder, 0o700))
	seedHeardSessions(folder, nil)
	seedHeardSessions("", nil)
	if _, err := os.Stat(registryPath()); !os.IsNotExist(err) {
		t.Fatalf("the registry was written: %v", err)
	}
	id := sessionID(0xbef4)
	writeTranscript(t, filepath.Join(homeDir, ".claude"), folder, id)
	seedHeardSessions(folder, nil)
	if !heardListOf(readRegistry(registryPath(), false)).has(id) {
		t.Error("a later start's look")
	}
}

// RT126GMRES-R1BR1 N2: at the list's cap, the ids whose transcript is gone from every account's folder are taken out
// before a new window's conversation is refused, so it is kept; once the list is full of conversations still on
// disk, a new one isn't, and the self-test says so. The look at the accounts' folders is made at most once each
// heardPruneEvery.
func TestAFullRecordsListLetsGoOfGoneConversationsFirst(t *testing.T) {
	d := newTestDeck(t)
	every := heardPruneEvery
	heardPruneEvery = 0
	t.Cleanup(func() { heardPruneEvery = every })
	folder := filepath.Join(homeDir, "hires")
	must(t, os.MkdirAll(folder, 0o700))
	account := filepath.Join(homeDir, ".claude")
	gone := sessionID(0x90e)
	full := make([]heardSession, heardSessionsMost)
	for i := range full {
		id := sessionID(0x10000 + i)
		if i == 7 {
			id = gone
		} else {
			writeTranscript(t, account, folder, id)
		}
		full[i] = heardSession{ID: id, By: "launcher:w" + strconv.Itoa(i%64)}
	}
	must(t, updateRegistry(func(f *registryFile) { setHeardSessions(f, full) }))
	d.mu.Lock()
	d.launchers["L1"] = &launcherTab{agent: Claude, folder: folder, office: true, hired: true, sandboxOff: true, gone: make(chan struct{})}
	d.mu.Unlock()
	hear := func(id string) string {
		t.Helper()
		path := writeTranscript(t, account, folder, id)
		for _, event := range []string{"SessionStart", "UserPromptSubmit", "SessionEnd"} {
			if !d.ingestAs(currentHookDesks(), "", deskHookEvent(event, id, folder, path), "claude", "launcher:L1", folder, 0, "", nowMillis()) {
				t.Fatalf("%s was refused", event)
			}
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		if d.sessions.Get(id) != nil {
			t.Fatal("its session didn't end: this row proves nothing")
		}
		return d.resumeRecordsRefusal(id)
	}
	if got := hear(sessionID(0xf1)); !strings.Contains(got, "a Smolcorp desk's") {
		t.Errorf("at the cap, with one transcript gone: %q", got)
	}
	if heardListOf(readRegistry(registryPath(), false)).has(gone) {
		t.Error("the gone one is still listed")
	}
	if c := heardSessionsCheck(); c == nil || c.ID != "hiresrecords" || !strings.Contains(c.Title, "stopped recording") {
		t.Errorf("full of conversations on disk, the self-test's line: %+v", c)
	}
	if got := hear(sessionID(0xf2)); got != "" {
		t.Errorf("full of conversations on disk, a new one: %q", got)
	}
	// Room again once Claude Code clears a conversation away; the look waits heardPruneEvery between two.
	must(t, os.Remove(filepath.Join(account, "projects", claudeProjectName(folder), sessionID(0x10000)+".jsonl")))
	heardPruneEvery = time.Hour
	if pruneHeardSessions() || heardSessionsCheck() == nil {
		t.Error("looked again before heardPruneEvery")
	}
	heardPruneEvery = 0
	if c := heardSessionsCheck(); c != nil {
		t.Errorf("with room again: %+v", c)
	}
}

// RT126GMRES-R1BR1 O1′: an id counts as an account's, toward a window's share of 256, only while its transcript is a
// plain file there: ids named at made-up account paths stop at 64, and the window's own conversation is still kept
// once its transcript is written. A link in its place counts as none.
func TestAWindowsMadeUpTranscriptsCountAsNone(t *testing.T) {
	isolate(t)
	folder := filepath.Join(homeDir, "hires")
	account := filepath.Join(homeDir, ".claude")
	project := filepath.Join(account, "projects", claudeProjectName(folder))
	must(t, os.MkdirAll(project, 0o700))
	for n := range deskSessionsMost {
		id := sessionID(0x5000 + n)
		noteHeardSession(heardNote{By: "launcher:A", ID: id, Account: true, Path: filepath.Join(project, id+".jsonl")})
	}
	link := sessionID(0x11c)
	must(t, os.Symlink(writeTranscript(t, homeDir, folder, link), filepath.Join(project, link+".jsonl")))
	noteHeardSession(heardNote{By: "launcher:A", ID: link, Account: true, Path: filepath.Join(project, link+".jsonl")})
	list := heardListOf(readRegistry(registryPath(), false))
	if len(list.list) != deskSessionsUnplacedMost || list.has(link) {
		t.Fatalf("made-up account paths: %d ids, the link's kept %v", len(list.list), list.has(link))
	}
	real := sessionID(0x7ea1)
	path := filepath.Join(project, real+".jsonl")
	noteHeardSession(heardNote{By: "launcher:A", ID: real, Account: true, Path: path})
	if heardListOf(readRegistry(registryPath(), false)).has(real) {
		t.Fatal("kept before its transcript was written: this row proves nothing")
	}
	writeTranscript(t, account, folder, real)
	noteHeardSession(heardNote{By: "launcher:A", ID: real, Account: true, Path: path})
	if !heardListOf(readRegistry(registryPath(), false)).has(real) {
		t.Error("its own conversation once written")
	}
}

// RT126GMRES-R1BR1 O2′: a Claude Code session whose hook names no tab, put on an office hire's window by its folder
// alone, isn't kept as a desk's (Claude Code's hooks name their tab: it is likely yours); a Codex one is.
func TestASessionPutOnAHiresWindowByItsFolderIsKeptOnlyForAgentsThatCantNameIt(t *testing.T) {
	d := newTestDeck(t)
	folder := filepath.Join(homeDir, "hires")
	must(t, os.MkdirAll(folder, 0o700))
	d.mu.Lock()
	d.launchers["L1"] = &launcherTab{agent: Claude, folder: folder, office: true, hired: true, sandboxOff: true, gone: make(chan struct{})}
	d.launchers["L2"] = &launcherTab{agent: Codex, folder: folder, office: true, hired: true, sandboxOff: true, gone: make(chan struct{})}
	d.mu.Unlock()
	for _, c := range []struct {
		agent, tab string
		n          int
		kept       bool
	}{{"claude", "launcher:L1", 0xc1, false}, {"codex", "launcher:L2", 0xc2, true}} {
		id := sessionID(c.n)
		if !d.ingestAs(currentHookDesks(), "", deskHookEvent("SessionStart", id, folder, ""), c.agent, "", folder, 0, "", nowMillis()) {
			t.Fatalf("%s: refused", c.agent)
		}
		d.mu.Lock()
		s := d.sessions.Get(id)
		on := s != nil && s.Tab == c.tab
		d.mu.Unlock()
		if !on {
			t.Fatalf("%s: not put on its window by its folder: this row proves nothing", c.agent)
		}
		if got := heardListOf(readRegistry(registryPath(), false)).has(id); got != c.kept {
			t.Errorf("%s: kept %v", c.agent, got)
		}
	}
}
