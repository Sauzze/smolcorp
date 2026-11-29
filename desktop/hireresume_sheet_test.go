//go:build !windows

package desktop

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// An employee hired from Setup's hire sheet, keeping a conversation of the owner's (DSGMRESUME, piece R5): only the
// owner's page names one, it is checked and held open before anything is made, and it goes through the engine alone,
// in the folder itself or in a worktree of its own. Every row works on a stand-in home, with the 2.1.332-shaped
// fixture, and starts nothing.

// sheetConversation is the fixture had in folder, in the default account's projects folder, with one tool output;
// keeping a conversation is on, on Claude Code 2.1.332.
func sheetConversation(t *testing.T, folder string) *resumeRig {
	t.Helper()
	resumeOnMac(t)
	resumeClaude(t, "2.1.332 (Claude Code)")
	macDeskLinks(t)
	deskAccount(t, "")
	r := &resumeRig{t: t, account: filepath.Join(homeDir, ".claude"), folder: folder}
	r.transcript = filepath.Join(r.account, "projects", claudeProjectName(folder), resumeTestID+".jsonl")
	r.write(resumeFixture(t, folder, resumeTestID))
	r.put(filepath.Join(resumeTestID, "tool-results", "toolu_01StandIn0001.txt"), "checkout.js\n")
	return r
}

// sheetHire is POST /setup/hire with body, from the page, or with token as the GM's.
func sheetHire(t *testing.T, d *Deck, target, token, body string) (int, string) {
	t.Helper()
	c := call{method: "POST", target: target, host: "localhost:7710", from: thisComputer, body: body, headers: map[string]string{setupHeader: "1"}}
	if token != "" {
		c.host, c.withoutSetupKey, c.headers[gmTokenHeader] = "localhost", true, token
	}
	w := serve(t, d, c)
	return w.Code, strings.TrimSpace(w.Body.String())
}

// sheetWatchHeld holds the deck's watch of a hire at its first pause, until let go (or the row ends), so a row can look
// at what its start made before the watch decides.
func sheetWatchHeld(t *testing.T, d *Deck) (letGo func()) {
	t.Helper()
	gate := make(chan struct{})
	var once sync.Once
	letGo = func() { once.Do(func() { close(gate) }) }
	d.engine.HeardFrom = func(Hire) bool { return true }
	d.engine.Pause = func(time.Duration) { <-gate }
	t.Cleanup(func() { letGo(); d.watching.Wait() })
	return letGo
}

// The GM's token never names a conversation (RT126GMRESUMED B1): on Setup's hire, any resume it sends, whatever its
// value or spelling, is refused before anything is read or made; on Start here's GM hire its resume is refused too, and
// every GM's hire of a GM is. The same hire without one goes ahead: the refusal is the conversation's.
func TestOnlyTheOwnersPageBringsAConversationIntoAHire(t *testing.T) {
	d, e, h, token := gmHireDeck(t)
	r := sheetConversation(t, e.repo)
	before := r.sum()
	for _, resume := range []string{`"` + resumeTestID + `"`, `""`, `1`, `{}`} {
		code, text := sheetHire(t, d, "/setup/hire", token, `{"role":"janitor","folder":`+jsonText(e.repo)+`,"resume":`+resume+`}`)
		if code != http.StatusForbidden || text != resumeOwnersOnly {
			t.Errorf("the GM's resume %s: %d %q, want 403 %q", resume, code, text, resumeOwnersOnly)
		}
	}
	// The gate reads the map the hire reads (RT126GMRES-R5 B1): a second spelling of resume beside it, which a
	// case-blind struct would take for the field, is a field sent twice; any spelling alone is the GM naming a
	// conversation. Neither reaches the account's conversations. The escaped keys are JSON escapes, a backslash and a u.
	id := `"` + resumeTestID + `"`
	for _, c := range []struct {
		name, fields string
		status       int
		want         string
	}{
		{"resume, then Resume null", `"resume":` + id + `,"Resume":null`, http.StatusBadRequest, sendFieldsOnce},
		{"Resume null, then resume", `"Resume":null,"resume":` + id, http.StatusBadRequest, sendFieldsOnce},
		{"resume, then a long ſ for its s", `"resume":` + id + `,"reſume":null`, http.StatusBadRequest, sendFieldsOnce},
		{"resume, then a long ſ, escaped", `"resume":` + id + `,"re\u017fume":null`, http.StatusBadRequest, sendFieldsOnce},
		{"a long ſ for its s alone", `"reſume":` + id, http.StatusForbidden, resumeOwnersOnly},
		{"a long ſ alone, escaped", `"re\u017fume":` + id, http.StatusForbidden, resumeOwnersOnly},
		{"Resume alone", `"Resume":` + id, http.StatusForbidden, resumeOwnersOnly},
		{"RESUME alone", `"RESUME":` + id, http.StatusForbidden, resumeOwnersOnly},
		{"resume escaped", `"\u0072esume":` + id, http.StatusForbidden, resumeOwnersOnly},
		{"resume null", `"resume":null`, http.StatusForbidden, resumeOwnersOnly},
	} {
		code, text := sheetHire(t, d, "/setup/hire", token, `{"role":"janitor","folder":`+jsonText(e.repo)+`,`+c.fields+`}`)
		if code != c.status || text != c.want {
			t.Errorf("the GM's %s: %d %q, want %d %q", c.name, code, text, c.status, c.want)
		}
	}
	// Start here's GM hire (piece R2) reads ?resume= once, for its gate and its hire alike: the GM's resume is refused
	// first, in any spelling the core folds to it (RT126GMRES-INTR1 O4, as the sheet's body); a first resume left empty
	// is no conversation, and the GM's hire of a GM is refused as ever.
	for _, c := range []struct {
		query  string
		status int
	}{
		{"resume=" + resumeTestID, http.StatusForbidden},
		{"Resume=" + resumeTestID, http.StatusForbidden},
		{"resume=&resume=" + resumeTestID, http.StatusConflict},
	} {
		code, text := sheetHire(t, d, "/setup/hire/gm?"+c.query, token, "")
		if c.status == http.StatusForbidden && (code != c.status || text != resumeOwnersOnly) ||
			c.status == http.StatusConflict && (code != c.status || text != onlyOwnerHiresGMRefusal && text != secondGMRefusal) {
			t.Errorf("the GM's %s on Start here's hire: %d %q", c.query, code, text)
		}
	}
	// The page's own conversation under a spelling the hire doesn't read is refused, never a fresh start unasked
	// (RT126GMRES-INT O3).
	for _, fields := range []string{`"Resume":` + id, `"reſume":` + id, `"RESUME":null`} {
		code, text := sheetHire(t, d, "/setup/hire", "", `{"role":"janitor","folder":`+jsonText(e.repo)+`,`+fields+`}`)
		if code != http.StatusBadRequest || text != resumeSpelledOtherwise {
			t.Errorf("the page's %s: %d %q, want 400 %q", fields, code, text, resumeSpelledOtherwise)
		}
	}
	d.watching.Wait()
	nothingMade(t, e, h)
	if r.sum() != before {
		t.Error("the account's transcript changed")
	}
	if code, text := sheetHire(t, d, "/setup/hire", token, `{"role":"janitor","folder":`+jsonText(e.repo)+`}`); code != http.StatusOK {
		t.Errorf("the GM's hire with no conversation: %d %q", code, text)
	}
	d.watching.Wait()
}

// What the sheet's request says of a conversation, before anything is opened: none, or an id on a Claude Code hire in
// a terminal on a Claude account; a resume into T3 Code, on another agent or on the API key is refused in words.
func TestSetupsHireSheetTakesAConversationOnlyWhereOneCanBeKept(t *testing.T) {
	isolate(t)
	folder := filepath.Join(homeDir, "Projects", "app")
	must(t, os.MkdirAll(folder, 0o755))
	roles := []Role{{ID: "janitor", Name: "Janitor", Agent: "claude"}, {ID: "coder", Name: "Coder", Agent: "codex"}}
	for _, c := range []struct {
		body   string
		status int
		why    string
		resume string
	}{
		{`{"role":"janitor","folder":"~/Projects/app","resume":" ` + resumeTestID + ` "}`, 0, "", resumeTestID},
		{`{"role":"janitor","folder":"~/Projects/app","resume":""}`, 0, "", ""},
		{`{"role":"janitor","folder":"~/Projects/app","resume":null}`, 0, "", ""},
		{`{"role":"janitor","folder":"~/Projects/app","resume":7}`, 400, "The conversation to keep is named by its id.", ""},
		{`{"role":"janitor","folder":"~/Projects/app","engine":"t3","resume":"` + resumeTestID + `"}`, 409, "A hire in T3 Code can't keep a conversation yet: start fresh.", ""},
		{`{"role":"coder","folder":"~/Projects/app","resume":"` + resumeTestID + `"}`, 409, "Only a Claude Code hire can keep a conversation.", ""},
		{`{"role":"janitor","folder":"~/Projects/app","apiKey":true,"resume":"` + resumeTestID + `"}`, 409, "A hire on the API key can't keep a conversation yet: start fresh.", ""},
	} {
		hire, status, why := setupHireRequest([]byte(c.body), roles, nil, homeDir)
		if status != c.status || why != c.why || status == 0 && hire.Resume != c.resume {
			t.Errorf("%s: %d %q, resume %q; want %d %q, %q", c.body, status, why, hire.Resume, c.status, c.why, c.resume)
		}
		if hire.resume != nil {
			t.Errorf("%s: a conversation was opened by the request's check", c.body)
		}
	}
}

// The owner's sheet, a folder used in place: the core's records keep a desk's conversation out, then the owner's own
// is copied into the hire's own Claude folder, resumed forked, its row naming it, its start checked in that folder.
func TestSetupsHireSheetKeepsAConversationInItsFolder(t *testing.T) {
	d, e, _ := engineDeck(t)
	letGo := sheetWatchHeld(t, d)
	folder := filepath.Join(homeDir, "notes")
	must(t, os.MkdirAll(folder, 0o700))
	folder = physical(folder)
	r := sheetConversation(t, folder)
	before := r.sum()
	body := `{"role":"janitor","folder":` + jsonText(folder) + `,"resume":"` + resumeTestID + `"}`
	// A fired desk's row that reported it: refused by the records, nothing made, no cooldown spent.
	must(t, updateRegistry(func(f *registryFile) {
		f.hires = append(f.hires, Hire{ID: "f1", Role: "developer", State: "fired", Sessions: resumeTestID})
	}))
	if code, text := sheetHire(t, d, "/setup/hire", "", body); code != http.StatusConflict || !strings.Contains(text, "a Smolcorp desk's") {
		t.Fatalf("a desk's conversation: %d %q", code, text)
	}
	if e.tmux.ran("new-session") || len(registered(t)) != 1 {
		t.Fatalf("a refused conversation made a hire: %q %+v", e.tmux.asked, registered(t))
	}
	must(t, updateRegistry(func(f *registryFile) { f.hires = nil }))
	code, text := sheetHire(t, d, "/setup/hire", "", body)
	if code != http.StatusOK {
		t.Fatalf("the owner's hire keeping it: %d %q", code, text)
	}
	got := registered(t)
	if len(got) != 1 || got[0].ResumedFrom != resumeTestID || !got[0].Worktree.none() {
		t.Fatalf("registry %+v", got)
	}
	hire := got[0]
	own := filepath.Join(deskClaudeFolder(supportDir, hire.ID), "projects", claudeProjectName(folder))
	if copied, err := os.ReadFile(filepath.Join(own, resumeTestID+".jsonl")); err != nil || string(copied) != deskCopyOf(r.Text) {
		t.Errorf("the copy: %v", err)
	}
	if script := e.script(hire); !strings.Contains(script, "'--resume' '"+resumeTestID+"' '--fork-session' '--' 'Smolcorp started you again as Janitor, in "+folder+"; your earlier conversation is above.\n\n") ||
		strings.Contains(script, "You now work in") {
		t.Errorf("the start:\n%s", script)
	}
	// Its first SessionStart, its own session in that very folder: it counts as working.
	resumeStarts.heard(hire.ID, "SessionStart", sessionID(2), folder, true)
	letGo()
	d.watching.Wait()
	if row := rowOf(t, hire.ID); row.State != "working" {
		t.Errorf("after a good start: %q %q", row.State, row.Notes)
	}
	if r.sum() != before {
		t.Error("the account's transcript changed")
	}
}

// The owner's sheet, a subfolder of a repo with a worktree of its own (DSGMRESUME §2.2): the conversation is looked up
// where it was had, in the checkout; the copy goes under the worktree's own place, where the desk starts; its first
// message says where it works now and on which branch; and its start is checked there.
func TestSetupsHireSheetKeepsAConversationInAWorktreeOfItsOwn(t *testing.T) {
	d, e, _ := engineDeck(t)
	letGo := sheetWatchHeld(t, d)
	repo := homeRepo(t)
	asked := filepath.Join(repo, "sub")
	r := sheetConversation(t, asked)
	before := r.sum()
	code, text := sheetHire(t, d, "/setup/hire", "", `{"role":"janitor","folder":`+jsonText(asked)+`,"worktree":true,"resume":"`+resumeTestID+`"}`)
	if code != http.StatusOK {
		t.Fatalf("the hire: %d %q", code, text)
	}
	got := registered(t)
	if len(got) != 1 || got[0].Worktree.none() || got[0].ResumedFrom != resumeTestID {
		t.Fatalf("registry %+v", got)
	}
	hire := got[0]
	start := filepath.Join(hire.Worktree.storedOnly(), "sub")
	projects := filepath.Join(deskClaudeFolder(supportDir, hire.ID), "projects")
	if copied, err := os.ReadFile(filepath.Join(projects, claudeProjectName(start), resumeTestID+".jsonl")); err != nil || string(copied) != deskCopyOf(r.Text) {
		t.Errorf("no copy where the desk starts, %s: %v", start, err)
	}
	if _, err := os.Lstat(filepath.Join(projects, claudeProjectName(asked))); err == nil {
		t.Error("a copy under the checkout's own place")
	}
	if _, err := os.Lstat(filepath.Join(projects, claudeProjectName(start), resumeTestID, "tool-results", "toolu_01StandIn0001.txt")); err != nil {
		t.Errorf("its tool output: %v", err)
	}
	words := "You now work in " + start + ", on branch " + hire.Branch + ", a worktree of " + repo + ". Paths under " + repo +
		" in your conversation above are the main checkout: make your changes here instead. /rewind can't restore files of the conversation above."
	if script := e.script(hire); !strings.Contains(script, "'--resume' '"+resumeTestID+"' '--fork-session' '--' 'Smolcorp started you again as Janitor, in "+start+
		"; your earlier conversation is above. "+strings.ReplaceAll(words, "'", `'\''`)+"\n\n") {
		t.Errorf("the start:\n%s", script)
	}
	// Its start is checked in the worktree: a SessionStart there, its own, passes it.
	resumeStarts.heard(hire.ID, "SessionStart", sessionID(2), start, true)
	if passed, why := resumeStarts.verdict(hire.ID); !passed {
		t.Errorf("a start in its worktree refused: %q", why)
	}
	letGo()
	d.watching.Wait()
	if row := rowOf(t, hire.ID); row.State != "working" {
		t.Errorf("after a good start: %q %q", row.State, row.Notes)
	}
	if r.sum() != before {
		t.Error("the account's transcript changed")
	}
}

// A conversation on a hire that would open the old way (no tmux here) is refused, not dropped: the hire would start
// fresh. Nothing is opened or made, and no cooldown is spent.
func TestAConversationOnAHireThatWouldOpenTheOldWayIsRefused(t *testing.T) {
	d, e, h := engineDeck(t)
	folder := filepath.Join(homeDir, "notes")
	must(t, os.MkdirAll(folder, 0o700))
	folder = physical(folder)
	r := sheetConversation(t, folder)
	tmuxPath = func() string { return "" }
	source, err := r.open(r.ask())
	if err != nil {
		t.Fatal(err)
	}
	status, _, why := d.hireFromSetupSheet(setupHire{Role: "janitor", Folder: folder, Answers: []string{}, Resume: resumeTestID, resume: source})
	if status != http.StatusConflict || why != resumeNeedsEngine {
		t.Errorf("%d %q, want 409 %q", status, why, resumeNeedsEngine)
	}
	if len(h.windows)+len(h.tmux) != 0 || e.tmux.ran("new-session") || len(registered(t)) != 0 {
		t.Errorf("it opened: windows %q tmux %q, registry %+v", h.windows, h.tmux, registered(t))
	}
	d.mu.Lock()
	spent := !d.lastHire.IsZero()
	d.mu.Unlock()
	if spent {
		t.Error("the cooldown was spent")
	}
}

// Where a hire may carry a conversation: in the folder it was had in itself, or in a worktree made from it, at the
// same place in it; never another place, a General Manager's own folder, or a start outside its worktree.
func TestAHiresPlaceMustBeWhereItsConversationWasHad(t *testing.T) {
	const repo, tree = "/Users/ada/app", "/Users/ada/.smolcorp/worktrees/app-1/janitor-abc123"
	for _, c := range []struct {
		name, had string
		place     hirePlace
		want      string
	}{
		{"in the folder", "/Users/ada/notes", hirePlace{Folder: "/Users/ada/notes", Resolved: "/Users/ada/notes"}, ""},
		{"in another folder", "/Users/ada/notes", hirePlace{Folder: "/Users/ada/other", Resolved: "/Users/ada/other"}, "you had in /Users/ada/other itself"},
		{"its worktree, at its top", repo, hirePlace{Folder: tree, Worktree: tree, Repo: repo}, ""},
		{"its worktree, in a subfolder", repo + "/sub", hirePlace{Folder: tree + "/sub", Worktree: tree, Repo: repo}, ""},
		{"its worktree, had at the top", repo, hirePlace{Folder: tree + "/sub", Worktree: tree, Repo: repo}, "you had in " + repo + "/sub itself"},
		{"its worktree, had in the worktree", tree, hirePlace{Folder: tree, Worktree: tree, Repo: repo}, "you had in " + repo + " itself"},
		{"a start outside its worktree", repo, hirePlace{Folder: "/Users/ada", Worktree: tree, Repo: repo}, "couldn't tell where in its worktree"},
		{"a General Manager's own folder", "/Users/ada/gm", hirePlace{Folder: "/Users/ada/gm", Resolved: "/Users/ada/gm", Note: gmFolderLine}, "a General Manager's own"},
	} {
		source := &resumeSource{ID: resumeTestID, Folder: c.had}
		if got := source.placeRefusal(c.place); c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	if got := resumeStartFolder(hirePlace{Folder: tree + "/sub", Worktree: tree, Repo: repo}); got != tree+"/sub" {
		t.Errorf("a worktree's start folder: %q", got)
	}
	if got := resumeStartFolder(hirePlace{Folder: "/Users/ada/notes", Resolved: "/Users/ada/notes"}); got != "/Users/ada/notes" {
		t.Errorf("a folder's start folder: %q", got)
	}
}

// The sheet's "Keep a conversation" (DSGMRESUME §2.1, RT126GMRESUMEDR1 O4): listed by the core for the folder and the
// account picked, each conversation put in the list as text (an Option's text, never markup), the sentence of what
// goes with it beside the list, and the one picked sent as resume only while this hire could keep it.
func TestTheHireSheetOffersTheOwnersConversationsAsText(t *testing.T) {
	page := setupPageText(t)
	if row := between(t, page, `<div id="hs-resume-row" hidden>`, `</div>`); !strings.Contains(row, `<select id="hs-resume"`) || !strings.Contains(row, `id="hs-resume-note"`) {
		t.Errorf("the sheet's row: %s", row)
	}
	list := between(t, page, "let conversationsAsked = 0;", "$('hs-apikey').addEventListener('change', listConversations);")
	for _, want := range []string{
		"fetch(`/setup/conversations?account=${encodeURIComponent(account)}&folder=${encodeURIComponent(folder)}&older=1`",
		"new Option(conversationLine(c), c.id)",
		// Start fresh is the list's first option, picked by default (RT126GMRES-R5 O2); the mark comes before the title.
		"$('hs-resume').replaceChildren(new Option('Start fresh', ''));",
		"return [c.older ? OLDER_MARK : c.mark ? 'Started by a Smolcorp desk' : '', String(c.title || 'A conversation with no title'),",
		"if (asked !== conversationsAsked || !Array.isArray(found)) return;",
		"Everything in that conversation, including anything you pasted or it read, goes to ${name}, who reads all of it.",
		"$('hs-resume-note').textContent = said;",
		"onMac() && (!hiring.agent || hiring.agent === 'claude') && !hireIntoT3()",
		"$('hs-folder').addEventListener('change', listConversations);",
		"$('hs-account').addEventListener('change', listConversations);",
	} {
		if !strings.Contains(list, want) {
			t.Errorf("the list lacks %q", want)
		}
	}
	if strings.Contains(list, "innerHTML") || strings.Contains(list, "markdown(") {
		t.Error("a conversation's title is put in the page as markup")
	}
	if send := between(t, page, "$('hs-hire').onclick = async () => {", "load();\n  };"); !strings.Contains(send, "kept = keptConversation()") ||
		!strings.Contains(send, "...(kept ? { resume: kept } : {}),") {
		t.Error("the sheet doesn't send the conversation picked")
	}
}
