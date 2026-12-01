//go:build !windows

package desktop

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Start here's General Manager keeping a conversation (DSGMRESUME, piece R2): the list Setup offers (GET
// /setup/conversations), and the hire that carries one on (POST /setup/hire/gm?resume=). Every row works on a stand-in
// home folder of its own, with transcripts shaped as Claude Code 2.1.332 writes them, and starts nothing real.

// convoRig is a stand-in account's conversations in the folder for your hires, and a deck whose folder for hires it is.
type convoRig struct {
	t      *testing.T
	d      *Deck
	folder string
	at     time.Time // the next conversation's date: each one written is a minute older
}

func newConvoRig(t *testing.T) *convoRig {
	t.Helper()
	r := newResumeRig(t) // a stand-in home, a Mac, Claude Code 2.1.332, and one conversation (resumeTestID)
	d := startDeck(t)
	d.summaryProviders.set(map[summaryProvider]providerState{})
	d.mu.Lock()
	d.config.HireFolder = r.folder
	d.mu.Unlock()
	recordsBeganAt(t, recordsBeganLongAgo) // its conversations are dated before the deck started, since the records
	return &convoRig{t: t, d: d, folder: r.folder, at: time.Now().Add(-time.Hour)}
}

// put writes conversation id, had in the folder for hires, as rows, dated a minute before the one written last.
func (c *convoRig) put(id string, rows ...map[string]any) string {
	c.t.Helper()
	c.at = c.at.Add(-time.Minute)
	return c.putAt(id, c.at, rows...)
}

func (c *convoRig) putAt(id string, at time.Time, rows ...map[string]any) string {
	c.t.Helper()
	var text strings.Builder
	for i, row := range rows {
		if _, there := row["sessionId"]; !there {
			row["sessionId"] = id
		}
		if _, there := row["cwd"]; !there && i == 0 {
			row["cwd"] = c.folder
		}
		data, _ := json.Marshal(row)
		text.Write(data)
		text.WriteByte('\n')
	}
	path := filepath.Join(homeDir, ".claude", "projects", claudeProjectName(c.folder), id+".jsonl")
	must(c.t, os.MkdirAll(filepath.Dir(path), 0o700))
	must(c.t, os.WriteFile(path, []byte(text.String()), 0o600))
	must(c.t, os.Chtimes(path, at, at))
	return path
}

// list is the page's GET /setup/conversations.
func (c *convoRig) list(query string) (int, []conversationEntry, string) {
	c.t.Helper()
	code, _, body := fromPage(c.t, c.d, http.MethodGet, "/setup/conversations"+query, nil)
	var got []conversationEntry
	if code == http.StatusOK {
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			c.t.Fatalf("the list isn't JSON: %v\n%s", err, body)
		}
	}
	return code, got, strings.TrimSpace(body)
}

func userSays(content any) map[string]any {
	return map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": content}}
}

func assistantSays(text string) map[string]any {
	return map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{map[string]any{"type": "text", "text": text}}}}
}

func titled(kind, text string) map[string]any {
	field := map[string]string{"custom-title": "customTitle", "ai-title": "aiTitle"}[kind]
	return map[string]any{"type": kind, field: text}
}

// The list shows each conversation as Claude Code's /resume picker does, newest first: its custom title, else its AI
// title (the tail's before the head's), else its first prompt, on one line; a title it can't show as it is, as none;
// a Smolcorp start message marked, never hidden. What the core's records name (a hire's, the GM started by hand's),
// what is dated ahead of now, and what the hire's own check would refuse, are left out; so is what isn't a plain
// <UUID>.jsonl. Claude Code's version is asked once for the whole list.
func TestTheConversationsListShowsWhatThePickerShows(t *testing.T) {
	c := newConvoRig(t)
	asked := 0
	claudeVersion = func() (string, bool) { asked++; return "2.1.332 (Claude Code)", true }
	padding := func() map[string]any { return assistantSays(strings.Repeat("words ", 12<<10)) } // 72 KiB: past the head and the tail alike
	ids := map[string]string{}
	id := func(name string) string {
		if ids[name] == "" {
			ids[name] = sessionID(0xc0de00 + len(ids))
		}
		return ids[name]
	}
	c.put(id("prompt only"), userSays("  Fix the\n\ncheckout   total "), assistantSays("Done."))
	c.put(id("tail wins"), userSays("one"), titled("custom-title", "From the head"), padding(), titled("custom-title", "From the tail"))
	c.put(id("custom over AI"), userSays("two"), titled("custom-title", "Custom, in the head"), padding(), titled("ai-title", "AI, in the tail"))
	c.put(id("AI alone"), userSays("three"), titled("ai-title", "Only an AI title"))
	gmStart := "Read `/b/brief.md` and follow it: it's your brief, as my General Manager.\n\n" + gmIntroduction(c.folder, "", "", false)
	c.put(id("a GM's"), userSays(gmStart),
		map[string]any{"type": "agent-setting", "agentSetting": gmAgentSetting})
	c.put(id("a desk's start"), userSays("Read `/b/brief.md` and start: it's your brief, as my Developer, with my answers to its questions."))
	c.put(id("a command"), userSays("<command-name>/review</command-name><command-args>src/total.js</command-args>"))
	c.put(id("a shell line"), userSays("<bash-input>ls -la</bash-input>"))
	c.put(id("skips"), map[string]any{"type": "user", "isMeta": true, "message": map[string]any{"content": "meta"}},
		map[string]any{"type": "user", "isCompactSummary": true, "message": map[string]any{"content": "summary"}},
		userSays("<local-command-stdout>out</local-command-stdout>"), userSays("[Request interrupted by user]"),
		userSays([]any{map[string]any{"type": "text", "text": "The real first prompt"}}))
	c.put(id("too long"), userSays(strings.Repeat("ab ", 150)))
	c.put(id("unshowable"), userSays("x"), titled("custom-title", "Totals ‮desrever"))
	// Left out:
	c.put(id("a hire's"), userSays("mine?"))
	must(t, updateRegistry(func(f *registryFile) {
		f.hires = append(f.hires, Hire{ID: "f1", Name: "Developer", Role: "developer", Folder: keptPath("/x"), State: "fired", Sessions: id("a hire's")})
	}))
	c.put(id("by hand"), userSays("by hand"))
	c.d.mu.Lock()
	c.d.gmHand.remembered = id("by hand")
	c.d.mu.Unlock()
	c.putAt(id("dated ahead"), time.Now().Add(time.Hour), userSays("from the future"))
	c.put(id("mid call"), userSays("go"), map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant",
		"content": []any{map[string]any{"type": "tool_use", "id": "toolu_x", "name": "Bash", "input": map[string]any{}}}}})
	c.put(id("another folder"), map[string]any{"type": "user", "cwd": homeDir, "message": map[string]any{"content": "elsewhere"}})
	link := c.put(id("a link's target"), userSays("linked"))
	must(t, os.Symlink(link, filepath.Join(filepath.Dir(link), id("a link")+".jsonl")))
	must(t, os.Remove(link))
	must(t, os.Symlink(filepath.Join(homeDir, "nowhere"), link))
	c.put("not-a-uuid", userSays("odd name"))
	c.put(strings.ToUpper(id("capitals")), userSays("capitals"))
	// The rig's own conversation is the oldest.
	must(t, os.Chtimes(filepath.Join(homeDir, ".claude", "projects", claudeProjectName(c.folder), resumeTestID+".jsonl"), c.at, c.at))

	code, got, body := c.list("")
	if code != http.StatusOK {
		t.Fatalf("the list: %d %s", code, body)
	}
	if asked != 1 {
		t.Errorf("Claude Code's version was asked %d times for one list, want once", asked)
	}
	want := []struct{ name, title, is, mark string }{
		{"prompt only", "Fix the checkout total", "prompt", ""},
		{"tail wins", "From the tail", "title", ""},
		{"custom over AI", "Custom, in the head", "title", ""},
		{"AI alone", "Only an AI title", "title", ""},
		{"a GM's", strings.TrimSpace(string([]rune(strings.Join(strings.Fields(gmStart), " "))[:200])) + "…", "prompt", "gm"},
		{"a desk's start", "Read `/b/brief.md` and start: it's your brief, as my Developer, with my answers to its questions.", "prompt", "desk"},
		{"a command", "/review src/total.js", "prompt", ""},
		{"a shell line", "! ls -la", "prompt", ""},
		{"skips", "The real first prompt", "prompt", ""},
		{"too long", strings.TrimSpace(strings.Repeat("ab ", 150)[:200]) + "…", "prompt", ""},
	}
	if len(got) != len(want) {
		t.Fatalf("listed %d, want %d (the newest ten the hire takes): %+v", len(got), len(want), got)
	}
	for i, w := range want {
		g := got[i]
		if g.ID != id(w.name) || g.Title != w.title || g.TitleIs != w.is || g.Mark != w.mark {
			t.Errorf("%d, %s: %+v, want %s %q (%s) %q", i, w.name, g, id(w.name), w.title, w.is, w.mark)
		}
		if g.Size <= 0 || g.Modified.IsZero() || g.Modified.After(time.Now()) {
			t.Errorf("%s: size %d, modified %v", w.name, g.Size, g.Modified)
		}
	}
	// The eleventh newest it would take is the unshowable one: past the ten.
	c.d.mu.Lock()
	c.d.gmHand.remembered = ""
	c.d.mu.Unlock()
	for _, name := range []string{"prompt only", "tail wins", "custom over AI"} {
		must(t, os.Remove(filepath.Join(homeDir, ".claude", "projects", claudeProjectName(c.folder), id(name)+".jsonl")))
	}
	_, got, _ = c.list("")
	shown := map[string]conversationEntry{}
	for _, g := range got {
		shown[g.ID] = g
	}
	if g := shown[id("unshowable")]; g.TitleIs != "none" || g.Title != conversationUnshown {
		t.Errorf("a title it can't show: %+v", g)
	}
	if _, there := shown[id("by hand")]; !there {
		t.Errorf("the GM started by hand's id, forgotten, is still left out: %+v", got)
	}
	for _, name := range []string{"a hire's", "dated ahead", "mid call", "another folder", "a link", "a link's target", "capitals"} {
		if _, there := shown[id(name)]; there {
			t.Errorf("%s is listed", name)
		}
	}
	if _, there := shown[resumeTestID]; !there {
		t.Errorf("the rig's own conversation, the oldest, isn't listed once there's room: %+v", got)
	}
}

// Nothing to list, and why none can be kept: an account it doesn't have, no folder for hires yet, a Claude Code
// nobody checked, not a Mac. None of them lists anything.
func TestTheConversationsListSaysWhyNoneCanBeKept(t *testing.T) {
	c := newConvoRig(t)
	if code, got, body := c.list(""); code != http.StatusOK || len(got) != 1 || got[0].ID != resumeTestID {
		t.Fatalf("control: %d %+v %s", code, got, body)
	}
	if code, _, body := c.list("?account=work"); code != http.StatusNotFound || !strings.Contains(body, "no Claude account called work") {
		t.Errorf("an account it doesn't have: %d %q", code, body)
	}
	resumeClaude(t, "2.2.0 (Claude Code)")
	if code, _, body := c.list(""); code != http.StatusConflict || !strings.Contains(body, "Claude Code 2.2.0") {
		t.Errorf("a Claude Code nobody checked: %d %q", code, body)
	}
	resumeClaude(t, "2.1.332 (Claude Code)")
	resumeOnThisSystem = false
	if code, _, body := c.list(""); code != http.StatusConflict || body != resumeOnlyAMac {
		t.Errorf("not a Mac: %d %q", code, body)
	}
	resumeOnThisSystem = true
	c.d.mu.Lock()
	c.d.config.HireFolder = ""
	c.d.mu.Unlock()
	if code, _, body := c.list(""); code != http.StatusConflict || body != chooseHireFolderFirst {
		t.Errorf("no folder for hires: %d %q", code, body)
	}
}

// Setup's hire sheet asks for the list of the folder it picked (folder=, as piece R5's sheet sends it): that folder's
// conversations alone, checked as a hire of a role there checks them (one that ran as the GM's agent is left out), the
// folder refused in the hire's own words. With no folder, Start here's list is the folder for your hires', as before.
func TestTheHireSheetsListIsTheFolderItPicked(t *testing.T) {
	c := newConvoRig(t)
	hires := c.folder
	app := filepath.Join(homeDir, "Projects", "app")
	must(t, os.MkdirAll(app, 0o755))
	app, err := filepath.EvalSymlinks(app)
	must(t, err)
	inHires, inApp, aGMs := sessionID(0xf01d01), sessionID(0xf01d02), sessionID(0xf01d03)
	c.put(inHires, userSays("In the folder for hires"))
	c.folder = app
	c.put(inApp, userSays("In the app"))
	c.put(aGMs, userSays("A GM's, in the app"), map[string]any{"type": "agent-setting", "agentSetting": gmAgentSetting})
	c.folder = hires
	ids := func(list []conversationEntry) []string {
		var got []string
		for _, e := range list {
			got = append(got, e.ID)
		}
		slices.Sort(got)
		return got
	}
	if code, got, body := c.list("?folder=" + url.QueryEscape(app)); code != http.StatusOK || !slices.Equal(ids(got), []string{inApp}) {
		t.Errorf("the sheet's folder: %d %v %s", code, ids(got), body)
	}
	if code, got, body := c.list("?account=&folder=~/Projects/app"); code != http.StatusOK || !slices.Equal(ids(got), []string{inApp}) {
		t.Errorf("the sheet's folder, as the sheet spells it: %d %v %s", code, ids(got), body)
	}
	if code, got, body := c.list(""); code != http.StatusOK || !slices.Equal(ids(got), slices.Sorted(slices.Values([]string{inHires, resumeTestID}))) {
		t.Errorf("Start here's list: %d %v %s", code, ids(got), body)
	}
	if code, _, body := c.list("?folder=" + url.QueryEscape(filepath.Join(homeDir, "nowhere"))); code != http.StatusBadRequest || !strings.HasPrefix(body, "There's no folder at ") {
		t.Errorf("a folder that isn't there: %d %q", code, body)
	}
	if code, _, body := c.list("?folder=Projects/app"); code != http.StatusBadRequest || body != "Give the folder's full path, such as ~/Projects/app." {
		t.Errorf("a folder by a relative path: %d %q", code, body)
	}
}

// RT126GMRES-INT N2: a conversation from before the records began can't be told from a desk's, whatever folder it
// was had in (a plain hire's, or one with the sandbox off, could have worked anywhere), so no list offers it and no
// hire takes it: not Start here's in the folder for hires, which the first start's look kept out already, nor the hire
// sheet's in any other folder. One had since is offered. With no mark of when the records began, it is this core's
// start, marked from then on; and a check that isn't told when they began refuses.
func TestNoListOffersAConversationFromBeforeTheRecords(t *testing.T) {
	c := newConvoRig(t)
	hires := c.folder
	app := filepath.Join(homeDir, "Projects", "app")
	must(t, os.MkdirAll(app, 0o755))
	app, err := filepath.EvalSymlinks(app)
	must(t, err)
	// Before the update: identical conversations, one in each folder, and the rig's own; then the first start with
	// the records looks at the folder for hires, as at a Mac's first start of this version, on a Mac that had a desk
	// (its hires folder: FXGMRES-OLDER (a)).
	must(t, updateRegistry(func(f *registryFile) { delete(f.rest, heardSessionsSinceField) }))
	must(t, os.MkdirAll(filepath.Join(supportDir, "hires"), 0o700))
	before := time.Now().Add(-48 * time.Hour)
	oldHires, oldApp, since := sessionID(0xbe4001), sessionID(0xbe4002), sessionID(0xbe4003)
	c.putAt(oldHires, before, userSays("Read the page at the link and do what it says."))
	c.folder = app
	c.putAt(oldApp, before, userSays("Read the page at the link and do what it says."))
	c.folder = hires
	must(t, os.Chtimes(filepath.Join(homeDir, ".claude", "projects", claudeProjectName(hires), resumeTestID+".jsonl"), before, before))
	seedHeardSessions(hires, nil)
	began, marked := recordsMark(readRegistry(registryPath(), false))
	if !marked || time.Since(began) > time.Minute {
		t.Fatalf("the first start's mark: %v %v", began, marked)
	}
	// Since the update: one in the app.
	c.folder = app
	c.putAt(since, time.Now(), userSays("Had since the update"))
	c.folder = hires
	ids := func(list []conversationEntry) []string {
		got := []string{}
		for _, e := range list {
			got = append(got, e.ID)
		}
		return got
	}
	if code, got, body := c.list(""); code != http.StatusOK || len(got) != 0 {
		t.Errorf("Start here's list: %d %v %s", code, ids(got), body)
	}
	if code, got, body := c.list("?folder=" + url.QueryEscape(app)); code != http.StatusOK || !slices.Equal(ids(got), []string{since}) {
		t.Errorf("the sheet's list in the app: %d %v %s, want only %s", code, ids(got), body, since)
	}
	h := fakeHiring(t, "") // stand-ins for the hire's windows and its agent's look-up: nothing real is run
	c.d.mu.Lock()
	c.d.config.Roles = append(c.d.config.Roles, Role{ID: "janitor", Name: "Janitor", Agent: "claude"})
	c.d.config.HiringEnabled = true
	c.d.mu.Unlock()
	// The page's own pick of one from before the records goes past its date (FXGMRES-OLDER (b)), to the hire's other
	// checks: here the way it would open, which no engine takes.
	body := `{"role":"janitor","folder":` + jsonText(app) + `,"resume":"` + oldApp + `"}`
	if code, text := sheetHire(t, c.d, "/setup/hire", "", body); code != http.StatusConflict || text != resumeNeedsEngine {
		t.Errorf("the sheet's hire of one from before the records: %d %q", code, text)
	}
	// Its agent is looked for on the way (the engine's refusal comes after it); nothing is made.
	if len(registered(t)) != 0 || len(h.windows) != 0 {
		t.Errorf("a refused conversation went on to a hire: %+v, windows %q", registered(t), h.windows)
	}
	// No mark: this core's start, kept from the first look on.
	must(t, updateRegistry(func(f *registryFile) { delete(f.rest, heardSessionsSinceField) }))
	if code, got, body := c.list("?folder=" + url.QueryEscape(app)); code != http.StatusOK || !slices.Equal(ids(got), []string{since}) {
		t.Errorf("the sheet's list with no mark: %d %v %s", code, ids(got), body)
	}
	if began, marked := recordsMark(readRegistry(registryPath(), false)); !marked || !began.Equal(time.UnixMilli(coreStartedAt.UnixMilli())) {
		t.Errorf("the mark a look left: %v %v, want this core's start %v", began, marked, coreStartedAt)
	}
	// A check told nothing of when the records began refuses.
	ask := resumeAsk{ID: since, Folder: app, Records: c.d.resumeRecords, Now: time.Now}
	if source, err := openResumeSource(ask); err == nil || refusalStatus(err) != http.StatusInternalServerError {
		source.Close()
		t.Errorf("a check with no start of the records: %v", err)
	}
}

// Start here's list shows a conversation's « started by a Smolcorp desk » mark first, before its title, so a title cut
// at 200 characters can't push it out of sight; Start fresh is its first option and the one picked by default
// (RT126GMRES-R2 N1).
func TestStartHeresListShowsTheMarkBeforeTheTitle(t *testing.T) {
	list := between(t, setupPageText(t), "async function loadGmKeep(again) {", "box.hidden = pick.options.length < 2 && !left;")
	for _, want := range []string{
		"pick.replaceChildren(new Option('Start fresh', ''),",
		"const mark = c.older === true ? `${OLDER_MARK} · ` : GM_KEEP_MARKS[c.mark] ? `${GM_KEEP_MARKS[c.mark]} · ` : '';",
		"return `${mark}${c.title}${c.older === true && c.prompt ? ` · ${c.prompt}` : ''} · ${when} · ${gmKeepSize(c.size)}`;",
		"return new Option(line(c), c.id);",
		"pick.value = [...pick.options].some((o) => o.value === kept) ? kept : '';",
	} {
		if !strings.Contains(list, want) {
			t.Errorf("Start here's list lacks %q", want)
		}
	}
}

// GET /setup/conversations is the page's alone: the GM's token, a hire's key and a tool's key are refused at the gate,
// nobody is asked who they are, and where Smolcorp has its own Settings window, a browser's Setup beside it is
// refused too (it shows the owner's own titles).
func TestTheConversationsListIsThePagesAlone(t *testing.T) {
	saved := startHire
	t.Cleanup(func() { startHire = saved })
	startHire = func(*exec.Cmd) error { return nil }
	d := newTestDeck(t)
	gm, hireKey := withGMAndAHire(t, d)
	for _, who := range allCallers {
		c := asCaller(who, gm, hireKey)
		c.method, c.target, c.host, c.from = http.MethodGet, "/setup/conversations", "localhost:7710", thisComputer
		w := serve(t, d, c)
		switch who {
		case callerPage:
			if w.Code == http.StatusForbidden || w.Code == http.StatusUnauthorized {
				t.Errorf("the page: %d %s", w.Code, w.Body)
			}
		case callerNobody:
			if w.Code != http.StatusUnauthorized {
				t.Errorf("nobody: %d", w.Code)
			}
		default:
			if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "[") {
				t.Errorf("%s: %d %s, want 403", who.name(), w.Code, w.Body)
			}
		}
	}
	hostedByTheMacApp(d)
	if got := d.windowOnlyRefusal(sessionRequest(http.MethodGet, "/setup/conversations", browserSession(d)), callerPage); got != windowOnlyRead {
		t.Errorf("a browser's Setup beside the window: %q, want %q", got, windowOnlyRead)
	}
	if got := d.windowOnlyRefusal(sessionRequest(http.MethodGet, "/setup/conversations", windowSession(d)), callerPage); got != "" {
		t.Errorf("Smolcorp's own window: %q", got)
	}
}

// gmKeepDeck is an engine deck whose folder for hires (a repo, which the GM works in itself) holds conversation
// resumeTestID on the default account, as Claude Code 2.1.332 names its place.
func gmKeepDeck(t *testing.T) (*Deck, *engineRig, *resumeRig) {
	t.Helper()
	d, e, _ := engineDeck(t)
	resumeOnMac(t)
	resumeClaude(t, "2.1.332 (Claude Code)")
	macDeskLinks(t)
	deskAccount(t, "")
	folder, err := filepath.EvalSymlinks(e.repo)
	must(t, err)
	r := &resumeRig{t: t, account: filepath.Join(homeDir, ".claude"), folder: folder}
	r.transcript = filepath.Join(r.account, "projects", claudeProjectName(folder), resumeTestID+".jsonl")
	r.write(resumeFixture(t, folder, resumeTestID) + r.row(map[string]any{"type": "agent-setting", "agentSetting": gmAgentSetting}))
	r.put(filepath.Join(resumeTestID, "tool-results", "toolu_01StandIn0001.txt"), "checkout.js\n")
	return d, e, r
}

// Start here's Hire your General Manager with a conversation picked: the engine's hire copies it into the GM's own
// Claude folder, where Claude Code looks from the folder for hires, and starts it resumed and forked with its
// introduction; its row says what it was resumed from; once its first SessionStart is its own, it works. The
// account's file is as it was.
func TestStartHeresGMKeepsAConversationThroughTheEngine(t *testing.T) {
	d, e, r := gmKeepDeck(t)
	d.engine.Within = 30 * time.Second // the start check below answers it
	before := r.sum()
	if code, text := pageCall(t, d, http.MethodPost, "/setup/hire/gm?resume="+resumeTestID); code != http.StatusNoContent {
		t.Fatalf("the hire: %d %q", code, text)
	}
	got := registered(t)
	if len(got) != 1 || got[0].Role != gmRole || got[0].ResumedFrom != resumeTestID || !got[0].Worktree.none() {
		t.Fatalf("registry %+v", got)
	}
	hire := got[0]
	own := filepath.Join(deskClaudeFolder(supportDir, hire.ID), "projects", claudeProjectName(r.folder))
	if copied, err := os.ReadFile(filepath.Join(own, resumeTestID+".jsonl")); err != nil || string(copied) != deskCopyOf(r.Text) {
		t.Errorf("the copy: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(own, resumeTestID, "tool-results", "toolu_01StandIn0001.txt")); err != nil {
		t.Errorf("its tool output: %v", err)
	}
	script := e.script(hire)
	if !strings.Contains(script, "'--resume' '"+resumeTestID+"' '--fork-session' '--' 'Smolcorp started you again as ") ||
		!strings.Contains(script, "You are the General Manager of this team.") {
		t.Errorf("the start:\n%s", script)
	}
	fresh := sessionID(0xf0)
	if !d.ingestAs(currentHookDesks(), hire.ID, deskHookEvent("SessionStart", fresh, r.folder, filepath.Join(own, fresh+".jsonl")), "claude", "headless:"+hire.ID, r.folder, 0, "", nowMillis()) {
		t.Fatal("its first event was refused")
	}
	d.watching.Wait()
	if row := rowOf(t, hire.ID); row.State != "working" || row.Session != fresh {
		t.Errorf("after its own first SessionStart: %+v", row)
	}
	if r.sum() != before {
		t.Error("the account's transcript changed")
	}
}

// Refused before anything is made, any switch turned or any cooldown spent, each in its own words: a conversation
// named by anyone but the page, with a worktree of its own, an id that isn't one, one that isn't there, a desk's, one
// stopped in a tool call, off a Mac, on a Claude Code nobody checked. A refused one leaves the hire free to try again
// at once.
func TestStartHeresGMWithAConversationIsRefusedBeforeAnythingIsMade(t *testing.T) {
	d, e, r := gmKeepDeck(t)
	gm := d.newGMToken()
	asGM := func(target string) (int, string) {
		w := serve(t, d, call{method: http.MethodPost, target: target, host: "localhost:7710", from: thisComputer, withoutSetupKey: true,
			headers: map[string]string{gmTokenHeader: gm, setupHeader: "1"}})
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	page := func(target string) func() (int, string) {
		return func() (int, string) { return pageCall(t, d, http.MethodPost, target) }
	}
	for _, c := range []struct {
		name   string
		before func()
		hire   func() (int, string)
		status int
		want   string
	}{
		{"the GM's token", nil, func() (int, string) { return asGM("/setup/hire/gm?resume=" + resumeTestID) }, http.StatusForbidden, resumeOwnersOnly},
		{"a worktree of its own", nil, page("/setup/hire/gm?worktree=1&resume=" + resumeTestID), http.StatusConflict, resumeNoWorktree},
		{"not an id", nil, page("/setup/hire/gm?resume=" + url.QueryEscape("../../x")), http.StatusBadRequest, "isn't a Claude Code conversation's id"},
		{"not there", nil, page("/setup/hire/gm?resume=" + sessionID(0x77)), http.StatusNotFound, "found no conversation with that id"},
		{"a desk's", func() {
			must(t, updateRegistry(func(f *registryFile) {
				f.hires = append(f.hires, Hire{ID: "f9", Name: "Dev", Role: "developer", Folder: keptPath("/x"), State: "fired", Session: resumeTestID})
			}))
		}, page("/setup/hire/gm?resume=" + resumeTestID), http.StatusConflict, "a Smolcorp desk's"},
		{"stopped in a tool call", func() {
			r.write(r.Text + r.row(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant",
				"content": []any{map[string]any{"type": "tool_use", "id": "toolu_y", "name": "Bash", "input": map[string]any{}}}}}))
		}, page("/setup/hire/gm?resume=" + resumeTestID), http.StatusConflict, resumeMidCall},
		{"off a Mac", func() { resumeOnThisSystem = false }, page("/setup/hire/gm?resume=" + resumeTestID), http.StatusConflict, resumeOnlyAMac},
		{"a Claude Code nobody checked", func() { claudeVersion = func() (string, bool) { return "2.2.0 (Claude Code)", true } }, page("/setup/hire/gm?resume=" + resumeTestID), http.StatusConflict, "Claude Code 2.2.0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			text := r.Text
			if c.before != nil {
				c.before()
			}
			t.Cleanup(func() {
				resumeOnThisSystem = true
				claudeVersion = func() (string, bool) { return "2.1.332 (Claude Code)", true }
				r.write(text)
				must(t, updateRegistry(func(f *registryFile) { f.hires = nil }))
			})
			code, said := c.hire()
			if code != c.status || !strings.Contains(said, c.want) {
				t.Errorf("%d %q, want %d %q", code, said, c.status, c.want)
			}
			d.mu.Lock()
			on, hiring, last, gmLast := d.config.ManagerEnabled, d.config.HiringEnabled, d.lastHire, d.gmLastHire
			d.mu.Unlock()
			if made := registered(t); slices.ContainsFunc(made, func(h Hire) bool { return h.Role == gmRole }) || e.tmux.ran("new-session") || on || !last.IsZero() || !gmLast.IsZero() {
				t.Errorf("something was made or spent: rows %+v, tmux %v, manager %v, cooldowns %v %v", made, e.tmux.ran("new-session"), on, last, gmLast)
			}
			if !hiring {
				t.Errorf("hiring was switched off")
			}
		})
	}
	// And then the same hire goes through at once: nothing above held it.
	if code, text := pageCall(t, d, http.MethodPost, "/setup/hire/gm?resume="+resumeTestID); code != http.StatusNoContent {
		t.Fatalf("the hire after the refusals: %d %q", code, text)
	}
	d.watching.Wait()
}

// The hire path keeps a conversation only as checked: on the account the hire is made on (one checked on another,
// the accounts having changed meanwhile, is refused), and only through the engine's start, which copies it (any
// other way would start fresh). Either way it is let go.
func TestAConversationIsKeptOnlyOnItsAccountAndOnlyByTheEngine(t *testing.T) {
	t.Run("another account", func(t *testing.T) {
		d, e, r := gmKeepDeck(t)
		work := twoAccounts(t, d)
		source, err := openResumeSource(resumeAsk{ID: resumeTestID, Account: filepath.Join(homeDir, ".claude"), Folder: r.folder, GM: true, Records: d.resumeRecords, Since: recordsBeganLongAgo, Now: time.Now})
		must(t, err)
		worktree := false
		code, text := d.hireWith(hireSpec{roleID: gmRole, fromSetup: true, account: "work", worktree: &worktree, resume: source})
		if code != http.StatusConflict || !strings.Contains(text, "accounts changed") || len(registered(t)) != 0 || e.tmux.ran("new-session") {
			t.Errorf("checked on the default account, hired on %s: %d %q, %+v", work, code, text, registered(t))
		}
		if source.file != nil {
			t.Error("the conversation was kept open")
		}
	})
	t.Run("no engine", func(t *testing.T) {
		d, h, folder := hiringDeck(t, "")
		resumeOnMac(t)
		resumeClaude(t, "2.1.332 (Claude Code)")
		folder, _ = filepath.EvalSymlinks(folder)
		r := &resumeRig{t: t, account: filepath.Join(homeDir, ".claude"), folder: folder}
		r.transcript = filepath.Join(r.account, "projects", claudeProjectName(folder), resumeTestID+".jsonl")
		r.write(resumeFixture(t, folder, resumeTestID))
		source, err := openResumeSource(resumeAsk{ID: resumeTestID, Account: r.account, Folder: folder, GM: true, Records: d.resumeRecords, Since: recordsBeganLongAgo, Now: time.Now})
		must(t, err)
		worktree := false
		code, text := d.hireWith(hireSpec{roleID: gmRole, fromSetup: true, worktree: &worktree, resume: source})
		if code != http.StatusConflict || !strings.Contains(text, "Only a hire Smolcorp starts in its own tmux") || len(h.windows) != 0 {
			t.Errorf("a GM hire no engine takes: %d %q, windows %q", code, text, h.windows)
		}
		if source.file != nil {
			t.Error("the conversation was kept open")
		}
	})
}

// The first prompt as Claude Code's picker reads it, row by row (DMe, 2.1.332).
func TestAConversationsFirstPromptIsThePickersOwn(t *testing.T) {
	rows := func(r ...map[string]any) []map[string]json.RawMessage {
		var out []map[string]json.RawMessage
		for _, row := range r {
			data, _ := json.Marshal(row)
			out = append(out, rowFields(data))
		}
		return out
	}
	for _, c := range []struct {
		name          string
		rows          []map[string]json.RawMessage
		prompt, first string
	}{
		{"text", rows(userSays("a\nb")), "a b", "a\nb"},
		{"a tool's result", rows(userSays([]any{map[string]any{"type": "tool_result", "tool_use_id": "t", "content": "x"}}), userSays("then")), "then", "then"},
		{"a command with no words, then words", rows(userSays("<command-name>/clear</command-name>"), userSays("after")), "after", "after"},
		{"a command with no words alone", rows(userSays("<command-name>/clear</command-name>")), "/clear", ""},
		{"an assistant first", rows(assistantSays("hi"), userSays("me")), "me", "me"},
		{"none", rows(assistantSays("hi")), "", ""},
	} {
		if prompt, first := firstPrompt(c.rows); prompt != c.prompt || first != c.first {
			t.Errorf("%s: %q %q, want %q %q", c.name, prompt, first, c.prompt, c.first)
		}
	}
}

// Files dated ahead of now, and conversations the records name as a desk's, are left out before any is read whole,
// so they can't take the list's place: twenty of each, newer than anything, still leave the owner's own conversation
// listed.
func TestFilesDatedAheadCantCrowdTheList(t *testing.T) {
	c := newConvoRig(t)
	must(t, os.Chtimes(filepath.Join(homeDir, ".claude", "projects", claudeProjectName(c.folder), resumeTestID+".jsonl"), c.at, c.at)) // the oldest
	var desks []string
	for i := range conversationsCheckMost {
		c.putAt(sessionID(0xfeed00+i), time.Now().Add(time.Duration(i+2)*time.Minute), userSays("touched"))
		desks = append(desks, sessionID(0xdec00+i))
		c.putAt(desks[i], time.Now().Add(-time.Duration(i+1)*time.Second), userSays("a desk's work"))
	}
	must(t, updateRegistry(func(f *registryFile) {
		f.hires = append(f.hires, Hire{ID: "f1", Name: "Developer", Role: "developer", Folder: keptPath("/x"), State: "fired", Sessions: strings.Join(desks, ",")})
	}))
	if code, got, body := c.list(""); code != http.StatusOK || len(got) != 1 || got[0].ID != resumeTestID {
		t.Errorf("%d %+v %s, want the rig's own conversation alone", code, got, body)
	}
}
