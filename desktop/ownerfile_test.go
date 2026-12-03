package desktop

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The owner's board's list file (OB3): the setting, the reading and the owner's Done, as OB3's brief and OB-CONTRACT
// §1 and §3 say.

// ownerListWrites gives each list written a time of its own, so a look sees it changed whatever its size.
var ownerListWrites atomic.Int64

// writeOwnerList writes the list file at path whole, as its keeper does: list as JSON, or as it is when it's bytes.
func writeOwnerList(t *testing.T, path string, list any) []byte {
	t.Helper()
	data, isBytes := list.([]byte)
	if !isBytes {
		data = []byte(mustJSON(t, list))
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	stamp := time.Now().Add(time.Duration(ownerListWrites.Add(1)) * time.Second)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	return data
}

// listItem is a list item as its keeper writes it, changed by change.
func listItem(id string, since time.Time, change func(map[string]any)) map[string]any {
	item := map[string]any{"id": id, "kind": "look", "project": "Tardi", "title": "Title of " + id, "detail": "", "since": since.Format(time.RFC3339)}
	if change != nil {
		change(item)
	}
	return item
}

// setOwnerList is the page's POST /setup/owner-list?file=.
func setOwnerList(t *testing.T, d *Deck, who caller, gm, hire, file string) *httptest.ResponseRecorder {
	t.Helper()
	return askBoard(t, d, who, gm, hire, "POST", "/setup/owner-list?file="+url.QueryEscape(file), "")
}

// listRig is ownerDeck with a list file in the home folder set as the page sets it, the deck's rounds stopped so each
// look is the row's own; look steps the clock on by step first.
func listRig(t *testing.T, list any) (d *Deck, gm, hire, path string, look func(step time.Duration) bool) {
	t.Helper()
	d, gm, hire = ownerDeck(t)
	d.rounds.stop()
	path = filepath.Join(homeDir, "Projects", "_lists", "OWNER-TODO.json")
	writeOwnerList(t, path, list)
	if w := setOwnerList(t, d, callerPage, gm, hire, path); w.Code != http.StatusNoContent {
		t.Fatalf("the page's setting: %d %s", w.Code, w.Body)
	}
	at := time.Now()
	look = func(step time.Duration) bool {
		at = at.Add(step)
		return d.ownerList.look(at)
	}
	return d, gm, hire, path, look
}

// shownIDs are the ids of the board's cards, as the snapshot gives them.
func shownIDs(d *Deck) []string {
	var ids []string
	for _, c := range d.ownerBoardShown().Cards {
		ids = append(ids, c.ID)
	}
	return ids
}

// logsTo sends the log to a buffer for the row.
func logsTo(t *testing.T) *lockedBuffer {
	logged, saved := &lockedBuffer{}, log.Writer()
	log.SetOutput(logged)
	t.Cleanup(func() { log.SetOutput(saved) })
	return logged
}

// The setting: the page alone reads and sets it, never the GM, a hire, a tool, an MCP key or a night job; a relative
// path, one outside home, a link out of home, a folder and a file that isn't .json are each refused with a sentence.
func TestTheListFileSettingIsThePagesAloneAndChecked(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	good := filepath.Join(homeDir, "Projects", "list.json")
	writeOwnerList(t, good, map[string]any{"by": "ada", "items": []any{listItem("one", time.Now(), nil)}})
	kept := func() string {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.config.OwnerListFile
	}
	for _, method := range []string{"GET", "POST"} {
		for _, who := range allCallers {
			if got := routeAllows(who, method, "/setup/owner-list"); got != (who == callerPage) {
				t.Errorf("%s by %s: routeAllows = %v", method, who.name(), got)
			}
			if who == callerPage {
				continue
			}
			w := askBoard(t, d, who, gm, hire, method, "/setup/owner-list?file="+url.QueryEscape(good), "")
			if who == callerNobody && w.Code != http.StatusUnauthorized || who != callerNobody && (w.Code != http.StatusForbidden || w.Body.Len() == 0) ||
				strings.Contains(w.Body.String(), good) {
				t.Errorf("%s by %s: %d %q", method, who.name(), w.Code, w.Body)
			}
		}
		for _, a := range []actor{mcpActor("claude-desktop"), nightActor("nightly-tests")} {
			if got := d.decide(a, action{route: &routeAsk{method: method, path: "/setup/owner-list"}}); got.allowed() {
				t.Errorf("%s by %s: let in", method, a)
			}
		}
	}
	if kept() != "" || len(d.ownerBoardShown().Cards) != 0 {
		t.Fatalf("a refused caller set it: %q", kept())
	}
	outside := filepath.Join(t.TempDir(), "list.json")
	writeOwnerList(t, outside, map[string]any{"by": "ada", "items": []any{}})
	text := filepath.Join(homeDir, "list.txt")
	writeOwnerList(t, text, map[string]any{"by": "ada", "items": []any{}})
	folder := filepath.Join(homeDir, "Folder.json")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	full := "Write the list's file as a full path, starting with /."
	cases := []struct{ name, file, said string }{
		{"a relative path", filepath.Join("Projects", "list.json"), full},
		{"a path from ~", "~/Projects/list.json", full},
		{"a path that isn't clean", strings.Join([]string{homeDir, "Projects", "..", "Projects", "list.json"}, string(filepath.Separator)), full},
		{"a path outside the home folder", outside, "The list's file must be in your home folder."},
		{"the home folder", homeDir, "The list's file must be in your home folder."},
		{"a folder", folder, "The list's file must be a plain file, not a folder."},
		{"a file that isn't .json", text, "The list's file must be a .json file."},
		{"no file there", filepath.Join(homeDir, "none.json"), "There's no file there."},
	}
	if os.Symlink(outside, filepath.Join(homeDir, "out.json")) == nil && os.Symlink(text, filepath.Join(homeDir, "text.json")) == nil {
		cases = append(cases,
			struct{ name, file, said string }{"a link out of the home folder", filepath.Join(homeDir, "out.json"), "That file's links lead out of your home folder."},
			struct{ name, file, said string }{"a link to a file that isn't .json", filepath.Join(homeDir, "text.json"), "The list's file must be a .json file."})
	} else {
		t.Log("no symbolic links here: the two link cases aren't run")
	}
	for _, c := range cases {
		if w := setOwnerList(t, d, callerPage, gm, hire, c.file); w.Code != http.StatusBadRequest || w.Body.String() != c.said {
			t.Errorf("%s: %d %q, want 400 %q", c.name, w.Code, w.Body, c.said)
		}
		if kept() != "" {
			t.Fatalf("%s was kept", c.name)
		}
	}
	// The page sets one that checks, reads it back, and turns it off again.
	if w := setOwnerList(t, d, callerPage, gm, hire, good); w.Code != http.StatusNoContent || kept() != good || !slices.Equal(shownIDs(d), []string{"file:one"}) {
		t.Fatalf("the page's own: %d %q, kept %q, shown %v", w.Code, w.Body, kept(), shownIDs(d))
	}
	w := askBoard(t, d, callerPage, gm, hire, "GET", "/setup/owner-list", "")
	if got := decoded(t, w); w.Code != http.StatusOK || got["file"] != good || got["by"] != "ada" || got["cards"] != 1.0 || got["problem"] != "" {
		t.Errorf("the page's read: %d %v", w.Code, got)
	}
	if loadConfig().OwnerListFile != good {
		t.Errorf("config.json holds %q", loadConfig().OwnerListFile)
	}
	if w := setOwnerList(t, d, callerPage, gm, hire, ""); w.Code != http.StatusNoContent || kept() != "" || len(shownIDs(d)) != 0 {
		t.Errorf("turned off: %d, kept %q, shown %v", w.Code, kept(), shownIDs(d))
	}
}

// Reading: the good items show, as file cards by the keeper, oldest first among the board's own and counted with them;
// each item that fails one of §1's checks is left out, a log line naming its id; other fields are ignored.
func TestAListFilesGoodItemsShowAndEachBadOneIsLeftOut(t *testing.T) {
	logged := logsTo(t)
	d, gm, hire := ownerDeck(t) // first: the deck's start gives the row its own home folder
	d.rounds.stop()
	base := time.Now().UTC().Truncate(time.Second).Add(-10 * time.Hour)
	at := func(hours float64) time.Time { return base.Add(time.Duration(hours * float64(time.Hour))) }
	notes := filepath.Join(homeDir, "Notes", "plan.md")
	writeOwnerList(t, notes, []byte("the plan"))
	long := func(n int) string { return strings.Repeat("é", n) }
	set := func(key string, value any) func(map[string]any) { return func(it map[string]any) { it[key] = value } }
	items := []any{
		listItem("t-relic", at(5.5).In(time.FixedZone("CET", 3600)), func(it map[string]any) {
			it["kind"], it["project"], it["detail"], it["extra"] = "decide", "  Tardi  ", "Line one\nLine two", "ignored"
		}),
		listItem("notes.v2", at(3), set("page", notes)),
		listItem("web_1", at(8), set("page", "https://example.com/pr/12")),
	}
	bad := map[string]func(map[string]any){
		"kind-urgent":      set("kind", "urgent"),
		"kind-none":        set("kind", ""),
		"project-blank":    set("project", "   "),
		"project-41":       set("project", long(41)),
		"title-121":        set("title", long(121)),
		"detail-601":       set("detail", long(601)),
		"title-control":    set("title", "a\x07b"),
		"title-line":       set("title", "a\nb"),
		"project-mark":     set("project", "a\u200bb"),
		"title-override":   set("title", "a\u202eb"),
		"detail-separator": set("detail", "a\u2028b"),
		"page-http":        set("page", "http://example.com/"),
		"page-local":       set("page", "https://192.168.1.20/"),
		"page-outside":     set("page", filepath.Join(t.TempDir(), "x.md")),
		"page-script":      set("page", filepath.Join(homeDir, "run.sh")),
		"since-words":      set("since", "yesterday"),
		"since-no-zone":    set("since", "2026-12-01T05:00:00"),
		"since-none":       func(it map[string]any) { delete(it, "since") },
		"title-number":     set("title", 12),
	}
	for id, change := range bad {
		items = append(items, listItem(id, at(1), change))
	}
	for _, id := range []string{"Upper", "", "a/b", strings.Repeat("a", 65), "t-relic"} {
		items = append(items, listItem(id, at(1), nil))
	}
	items = append(items, "not an item")
	path := filepath.Join(homeDir, "Projects", "_lists", "OWNER-TODO.json")
	writeOwnerList(t, path, map[string]any{"by": "ada", "note": "kept by hand", "updated": "today", "items": items})
	if w := setOwnerList(t, d, callerPage, gm, hire, path); w.Code != http.StatusNoContent {
		t.Fatalf("the page's setting: %d %s", w.Code, w.Body)
	}
	stream := d.attachAs(officeWindowID, "Mozilla/5.0")
	t.Cleanup(func() { d.detach(stream) })
	mine := ownerPut(t, d, gm, "The GM's own")
	want := []ownerCard{
		{ID: "file:notes.v2", ownerAsk: ownerAsk{Kind: "look", Project: "Tardi", Title: "Title of notes.v2", Page: notes}, Since: at(3).Format(time.RFC3339), By: "ada", Source: "file"},
		{ID: "file:t-relic", ownerAsk: ownerAsk{Kind: "decide", Project: "Tardi", Title: "Title of t-relic", Detail: "Line one\nLine two"}, Since: at(5.5).Format(time.RFC3339), By: "ada", Source: "file"},
		{ID: "file:web_1", ownerAsk: ownerAsk{Kind: "look", Project: "Tardi", Title: "Title of web_1", Page: "https://example.com/pr/12"}, Since: at(8).Format(time.RFC3339), By: "ada", Source: "file"},
		mine,
	}
	var state struct {
		Board ownerBoardView `json:"ownerBoard"`
	}
	if err := json.Unmarshal([]byte(latestSnapshot(t, stream)), &state); err != nil || !slices.Equal(state.Board.Cards, want) || state.Board.Count != 4 {
		t.Errorf("the snapshot's board: %+v (%v), want %+v", state.Board, err, want)
	}
	// The page's GET is the board shown; the GM's holds its own card alone, never the list's (RTOB3 O1).
	if page := pageBoard(t, d, gm, hire); !slices.Equal(page.Cards, want) || page.Count != 4 {
		t.Errorf("the page's GET /setup/gm/owner: %+v", page)
	}
	if cards, _ := boardList(t, d, gm); !slices.Equal(cards, []ownerCard{mine}) {
		t.Errorf("the GM's GET /setup/gm/owner: %+v", cards)
	}
	if got := decoded(t, askBoard(t, d, callerPage, gm, hire, "GET", "/setup/owner-list", "")); got["cards"] != 3.0 || got["by"] != "ada" || got["problem"] != "" {
		t.Errorf("the setting's read: %v", got)
	}
	said := logged.String()
	for id := range bad {
		if strings.Count(said, `(id "`+id+`")`) != 1 {
			t.Errorf("no line, or more than one, names %q: %s", id, said)
		}
	}
	// An id is named by its first 64 characters (RTOB3 O8).
	for _, id := range []string{"Upper", "a/b", strings.Repeat("a", 64) + "…", "t-relic"} {
		if strings.Count(said, `(id "`+id+`")`) != 1 {
			t.Errorf("no line, or more than one, names %q: %s", id, said)
		}
	}
	if strings.Count(said, `(id "")`) != 2 || strings.Contains(said, `"notes.v2"`) || strings.Contains(said, `"web_1"`) {
		t.Errorf("the log: %s", said)
	}
}

// A list is read when it changes and only then, never more than every 5 s; a 300 KB file, a file with no keeper and a
// missing file show no cards, each logged once until it changes; and the file is never written.
func TestAListFileIsReadWhenItChangesAndNeverWritten(t *testing.T) {
	logged := logsTo(t)
	since := time.Now().UTC().Add(-time.Hour)
	one := map[string]any{"by": "ada", "items": []any{listItem("one", since, nil)}}
	d, _, _, path, look := listRig(t, one)
	if !slices.Equal(shownIDs(d), []string{"file:one"}) {
		t.Fatalf("at the start: %v", shownIDs(d))
	}
	// Each open of the list is counted (ownerBeforeOpen runs between its checks and its open): RTOB3 O4's M06.
	var opens atomic.Int32
	saved := ownerBeforeOpen
	t.Cleanup(func() { ownerBeforeOpen = saved })
	ownerBeforeOpen = func(file string) {
		if filepath.Base(file) == "OWNER-TODO.json" {
			opens.Add(1)
		}
	}
	two := map[string]any{"by": "ada", "items": []any{listItem("one", since, nil), listItem("two", since, nil)}}
	written := writeOwnerList(t, path, two)
	if look(time.Second) || !slices.Equal(shownIDs(d), []string{"file:one"}) || opens.Load() != 0 {
		t.Errorf("looked at again within 5 s: %v, %d opens", shownIDs(d), opens.Load())
	}
	if !look(ownerListEvery) || !slices.Equal(shownIDs(d), []string{"file:one", "file:two"}) || opens.Load() != 1 {
		t.Errorf("a changed file 5 s on: %v, %d opens", shownIDs(d), opens.Load())
	}
	if look(ownerListEvery) || look(ownerListEvery) || opens.Load() != 1 {
		t.Errorf("a file that didn't change: changed the cards, or opened again (%d opens)", opens.Load())
	}
	problem := func() string {
		d.ownerList.mu.Lock()
		defer d.ownerList.mu.Unlock()
		return d.ownerList.problem
	}
	for _, c := range []struct {
		name string
		list any
		said string
	}{
		{"a 300 KB file", map[string]any{"by": "ada", "note": strings.Repeat("x", 300<<10), "items": []any{listItem("one", since, nil)}}, "it's over 256 KB"},
		{"a file with no keeper", map[string]any{"items": []any{listItem("one", since, nil)}}, "The list's by is 1 to 40 characters"},
		{"a file that isn't JSON", []byte(`{"by": "ada", "items": [`), "It couldn't be read"},
		{"a missing file", nil, "There's no file there."},
	} {
		if c.list == nil {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		} else {
			written = writeOwnerList(t, path, c.list)
		}
		lines := strings.Count(logged.String(), "shows no cards")
		look(ownerListEvery)
		look(ownerListEvery)
		look(ownerListEvery)
		if len(shownIDs(d)) != 0 || !strings.Contains(problem(), c.said) || strings.Count(logged.String(), "shows no cards") != lines+1 {
			t.Errorf("%s: shown %v, problem %q, %d log lines (were %d)", c.name, shownIDs(d), problem(), strings.Count(logged.String(), "shows no cards"), lines)
		}
		// Back as it was: its cards show again.
		written = writeOwnerList(t, path, two)
		if !look(ownerListEvery) || len(shownIDs(d)) != 2 || problem() != "" {
			t.Errorf("after %s, a good file again: %v %q", c.name, shownIDs(d), problem())
		}
	}
	// Never written: read again, its bytes, time and mode are the keeper's, and nothing else is in its folder.
	written = writeOwnerList(t, path, one)
	keeper, err := os.Stat(path)
	if err != nil || !look(ownerListEvery) || !slices.Equal(shownIDs(d), []string{"file:one"}) {
		t.Fatalf("the last read: %v %v", err, shownIDs(d))
	}
	look(ownerListEvery)
	now, _ := os.Stat(path)
	data, _ := os.ReadFile(path)
	if string(data) != string(written) || !now.ModTime().Equal(keeper.ModTime()) || now.Mode() != keeper.Mode() {
		t.Errorf("the file was written: %q, %v %v (were %v %v)", data, now.ModTime(), now.Mode(), keeper.ModTime(), keeper.Mode())
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 || entries[0].Name() != "OWNER-TODO.json" {
		t.Errorf("the folder holds %v", entries)
	}
}

// The deck's own rounds look at the file: a change reaches the office's window in the next snapshot, by itself.
func TestAChangedListFileReachesTheOfficeByItself(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	path := filepath.Join(homeDir, "list.json")
	since := time.Now().UTC().Add(-time.Hour)
	writeOwnerList(t, path, map[string]any{"by": "ada", "items": []any{listItem("one", since, nil)}})
	if w := setOwnerList(t, d, callerPage, gm, hire, path); w.Code != http.StatusNoContent {
		t.Fatalf("set: %d %s", w.Code, w.Body)
	}
	stream := d.attachAs(officeWindowID, "Mozilla/5.0")
	t.Cleanup(func() { d.detach(stream) })
	writeOwnerList(t, path, map[string]any{"by": "ada", "items": []any{listItem("one", since, nil), listItem("later", since, withField("title", "Came later"))}})
	for deadline := time.After(3 * ownerListEvery); ; {
		select {
		case m := <-stream.messages:
			if strings.Contains(string(m), `"ownerBoard"`) && strings.Contains(string(m), "Came later") {
				return
			}
		case <-deadline:
			t.Fatalf("no snapshot with the change in %v: %v", 3*ownerListEvery, shownIDs(d))
		}
	}
}

// withField sets an item's key to value.
func withField(key string, value any) func(map[string]any) {
	return func(item map[string]any) { item[key] = value }
}

// Done on a file card: the window's or the page's adds one line to OWNER-TODO.done.jsonl beside the list (0600) and
// hides the card at once, with no event for the GM; the GM's own is refused. The card stays hidden while the keeper
// keeps its since, and shows again with a new one. A link at the done file's name is never written through.
func TestTheOwnersDoneOnAListCardGoesToItsKeeper(t *testing.T) {
	since := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	list := func(change func(map[string]any)) map[string]any {
		return map[string]any{"by": "ada", "items": []any{listItem("a", since, change), listItem("b", since, nil), listItem("c", since, nil)}}
	}
	d, gm, hire, path, look := listRig(t, list(nil))
	written := writeOwnerList(t, path, list(nil))
	look(ownerListEvery)
	doneFile := filepath.Join(filepath.Dir(path), "OWNER-TODO.done.jsonl")
	line := regexp.MustCompile(`^\{"id":"([a-z]+)","done_at":"(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\dZ)","by":"owner"\}$`)
	lines := func() []string {
		t.Helper()
		data, err := os.ReadFile(doneFile)
		if err != nil {
			return nil
		}
		var ids []string
		for _, l := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
			m := line.FindStringSubmatch(l)
			if m == nil {
				t.Fatalf("a line that isn't one: %q", l)
			}
			if at, err := time.Parse(time.RFC3339, m[2]); err != nil || time.Since(at) > time.Minute || time.Since(at) < -time.Second {
				t.Errorf("done_at %q", m[2])
			}
			ids = append(ids, m[1])
		}
		return ids
	}
	stream := d.attachAs(officeWindowID, "Mozilla/5.0")
	t.Cleanup(func() { d.detach(stream) })
	w := askOffice(t, d, "/owner/done?id=file:a", d.access.WindowKey, "", nil)
	var card ownerCard
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &card) != nil || card.ID != "file:a" || card.Source != "file" {
		t.Fatalf("the window's done: %d %s", w.Code, w.Body)
	}
	if got := lines(); !slices.Equal(got, []string{"a"}) {
		t.Errorf("the done file's lines: %v", got)
	}
	if info, err := os.Stat(doneFile); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the done file: %v %v", info, err)
	}
	if got := latestSnapshot(t, stream); strings.Contains(got, "file:a") || !strings.Contains(got, "file:b") {
		t.Errorf("the snapshot after the done: %s", got)
	}
	if w := askOffice(t, d, "/owner/done?id=file:a", d.access.WindowKey, "", nil); w.Code != http.StatusNotFound || len(lines()) != 1 {
		t.Errorf("done again: %d, %v", w.Code, lines())
	}
	if w := askBoard(t, d, callerPage, gm, hire, "POST", "/setup/gm/owner/done", `{"id":"file:b"}`); w.Code != http.StatusOK || !slices.Equal(lines(), []string{"a", "b"}) {
		t.Errorf("Setup's done: %d %s, %v", w.Code, w.Body, lines())
	}
	if w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/done", `{"id":"file:c"}`); w.Code != http.StatusForbidden || w.Body.String() != ownerListNotTheGM ||
		len(lines()) != 2 || !slices.Equal(shownIDs(d), []string{"file:c"}) {
		t.Errorf("the GM's done: %d %q, %v, shown %v", w.Code, w.Body, lines(), shownIDs(d))
	}
	// The keeper rewrites its list: a with the same since (and a new title) stays hidden; b asked again, with a since
	// after its done line, shows.
	again := time.Now().UTC().Truncate(time.Second).Add(time.Second)
	written = writeOwnerList(t, path, map[string]any{"by": "ada", "items": []any{
		listItem("a", since, withField("title", "Asked again, same time")), listItem("b", again, nil), listItem("c", since, nil)}})
	if !look(ownerListEvery) || !slices.Equal(shownIDs(d), []string{"file:c", "file:b"}) {
		t.Errorf("after the keeper's rewrite: %v", shownIDs(d))
	}
	// A link at the done file's name: never written through, and the card stays.
	if err := os.Remove(doneFile); err != nil {
		t.Fatal(err)
	}
	elsewhere := filepath.Join(homeDir, "elsewhere.jsonl")
	if err := os.WriteFile(elsewhere, []byte("mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if os.Symlink(elsewhere, doneFile) == nil {
		w := askOffice(t, d, "/owner/done?id=file:c", d.access.WindowKey, "", nil)
		data, _ := os.ReadFile(elsewhere)
		if w.Code != http.StatusInternalServerError || w.Body.String() != "Smolcorp couldn't tell ada's list it's done, so the card stays. Its log says why." ||
			string(data) != "mine\n" || !slices.Contains(shownIDs(d), "file:c") || strings.Contains(w.Body.String(), homeDir) {
			t.Errorf("through a link: %d %q, the other file %q, shown %v", w.Code, w.Body, data, shownIDs(d))
		}
	} else {
		t.Log("no symbolic links here: the link case isn't run")
	}
	// No event for the GM, and the list itself as its keeper wrote it.
	if events := ownerEvents(d); len(events) != 0 {
		t.Errorf("the GM heard of a file card: %+v", events)
	}
	if data, _ := os.ReadFile(path); string(data) != string(written) {
		t.Errorf("the list was written: %s", data)
	}
}

// pageBoard is GET /setup/gm/owner as the page, decoded.
func pageBoard(t *testing.T, d *Deck, gm, hire string) ownerBoardView {
	t.Helper()
	var got ownerBoardView
	if w := askBoard(t, d, callerPage, gm, hire, "GET", "/setup/gm/owner", ""); w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil {
		t.Fatalf("the page's GET /setup/gm/owner: %d %s", w.Code, w.Body)
	}
	return got
}

// The snapshot and the page's GET carry the board's 50 oldest cards, the store's and the list's together, and count
// them all (RTOB3 N2): 50 cards of the store's and 60 items give 50 cards, the 30 oldest items then the store's 20
// oldest, and a count of 110, with no item left out. The GM's GET holds its 50 alone.
func TestTheSnapshotCarriesTheBoardsFiftyOldestAndCountsThemAll(t *testing.T) {
	logged := logsTo(t)
	now := time.Now().UTC().Truncate(time.Second)
	var items []any
	for i := range 60 {
		at := now.Add(-2*time.Hour + time.Duration(i)*time.Second)
		if i >= 30 {
			at = now.Add(time.Hour + time.Duration(i)*time.Second)
		}
		items = append(items, listItem(fmt.Sprintf("item-%02d", i), at, nil))
	}
	d, gm, hire, _, _ := listRig(t, map[string]any{"by": "ada", "items": items})
	for i := range ownerBoardMost {
		if _, err := d.ownerBoard.put(ownerAsk{Kind: "look", Project: "Tardi", Title: fmt.Sprintf("Card %02d", i)}, "gm", "", now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	stream := d.attachAs(officeWindowID, "Mozilla/5.0")
	t.Cleanup(func() { d.detach(stream) })
	d.Refresh()
	var state struct {
		Board ownerBoardView `json:"ownerBoard"`
	}
	if err := json.Unmarshal([]byte(latestSnapshot(t, stream)), &state); err != nil {
		t.Fatal(err)
	}
	for _, got := range []struct {
		name  string
		board ownerBoardView
	}{{"the snapshot", state.Board}, {"the page's GET", pageBoard(t, d, gm, hire)}} {
		var ids []string
		for _, c := range got.board.Cards {
			if c.Source == "file" {
				ids = append(ids, strings.TrimPrefix(c.ID, ownerListPrefix+"item-"))
			} else {
				ids = append(ids, c.Title)
			}
		}
		var want []string
		for i := range 30 {
			want = append(want, fmt.Sprintf("%02d", i))
		}
		for i := range 20 {
			want = append(want, fmt.Sprintf("Card %02d", i))
		}
		if !slices.Equal(ids, want) || got.board.Count != 110 {
			t.Errorf("%s: count %d, cards %v", got.name, got.board.Count, ids)
		}
	}
	if cards, _ := boardList(t, d, gm); len(cards) != ownerBoardMost || slices.ContainsFunc(cards, func(c ownerCard) bool { return c.Source == "file" }) {
		t.Errorf("the GM's GET: %d cards, file cards among them: %v", len(cards), cards)
	}
	if said := logged.String(); strings.Contains(said, "leaves out") {
		t.Errorf("an item was left out: %s", said)
	}
}

// Done is what the list's done file says (RTOB3 O5): a card is hidden while OWNER-TODO.done.jsonl holds a line with
// its id and a done_at at or after its since, read past lines that aren't one, from its last 256 KB alone. So a
// restart keeps it hidden; an item dropped and listed again with the same since stays hidden (RTOB3 O4's M24, as O5
// leaves it); a since after the line shows it again.
func TestAListCardIsDoneWhileItsDoneFileSaysSo(t *testing.T) {
	since := time.Now().UTC().Truncate(time.Second).Add(-2 * time.Hour)
	list := func(ids ...string) map[string]any {
		var items []any
		for _, id := range ids {
			items = append(items, listItem(id, since, nil))
		}
		return map[string]any{"by": "ada", "items": items}
	}
	d, _, _, path, look := listRig(t, list("a", "b", "c", "d", "e"))
	doneFile := filepath.Join(filepath.Dir(path), "OWNER-TODO.done.jsonl")
	stamp := func(at time.Time) string { return at.Format(time.RFC3339) }
	// e's line is more than 256 KB from the end, so it's never read; then a line that isn't JSON, a's with a time
	// that isn't one, b's with an id in capitals, c's from before its since, an empty line, an array, and d's at its
	// since exactly, with no line break after it.
	lines := `{"id":"e","done_at":"` + stamp(since.Add(time.Hour)) + `","by":"owner"}` + "\n" +
		strings.Repeat(`{"id":"x","note":"a line past 256 KB from the end"}`+"\n", ownerListMost/40) +
		"not a line at all\n" +
		`{"id":"a","done_at":"yesterday","by":"owner"}` + "\n" +
		`{"id":"B","done_at":"` + stamp(time.Now()) + `","by":"owner"}` + "\n" +
		`{"id":"c","done_at":"` + stamp(since.Add(-time.Hour)) + `","by":"owner"}` + "\n\n[1,2]\n" +
		`{"id":"d","done_at":"` + stamp(since) + `","by":"its keeper"}`
	if err := os.WriteFile(doneFile, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	if !look(ownerListEvery) || !slices.Equal(shownIDs(d), []string{"file:a", "file:b", "file:c", "file:e"}) {
		t.Fatalf("with the keeper's done file: %v", shownIDs(d))
	}
	if code, said := d.ownerTakeDown("file:a", true); code != http.StatusOK || !slices.Equal(shownIDs(d), []string{"file:b", "file:c", "file:e"}) {
		t.Fatalf("the owner's done: %d %v, shown %v", code, said, shownIDs(d))
	}
	// A restart: a list made new, as the deck's start makes it, and looked at.
	d.ownerList = newOwnerFileList(path)
	if !look(ownerListEvery) || !slices.Equal(shownIDs(d), []string{"file:b", "file:c", "file:e"}) {
		t.Errorf("after a restart: %v", shownIDs(d))
	}
	// a dropped by its keeper, then listed again with the same since: still done. Then asked again later: shown.
	writeOwnerList(t, path, list("b", "c", "d", "e"))
	look(ownerListEvery)
	writeOwnerList(t, path, list("a", "b", "c", "d", "e"))
	if look(ownerListEvery) || !slices.Equal(shownIDs(d), []string{"file:b", "file:c", "file:e"}) {
		t.Errorf("a listed again with the same since: %v", shownIDs(d))
	}
	later := list("b", "c", "d", "e")
	later["items"] = append(later["items"].([]any), listItem("a", time.Now().UTC().Truncate(time.Second).Add(time.Second), nil))
	writeOwnerList(t, path, later)
	if !look(ownerListEvery) || !slices.Equal(shownIDs(d), []string{"file:b", "file:c", "file:e", "file:a"}) {
		t.Errorf("a asked again after its done: %v", shownIDs(d))
	}
	// The owner's line came after a line break, since d's had none: d's line is whole, and d still hidden.
	if data, _ := os.ReadFile(doneFile); !strings.HasPrefix(string(data), lines+"\n"+`{"id":"a","done_at":"`) || strings.Count(string(data), "\n") != strings.Count(lines, "\n")+2 {
		t.Errorf("the done file's end: %q", string(data)[max(0, len(data)-200):])
	}
}

// No lock the deck's waits on is held while the list or its done file is read or written (RTOB3 N1). With the
// office's window attached (its snapshot takes the board), a read held up, as a file still downloading holds it,
// then a Done's line held up, each leave Refresh, the deck's lock and the window's snapshot free meanwhile.
func TestAListsReadOrDoneLeavesTheDeckFree(t *testing.T) {
	since := time.Now().UTC().Add(-time.Hour)
	d, _, _, path, look := listRig(t, map[string]any{"by": "ada", "items": []any{listItem("one", since, nil)}})
	stream := d.attachAs(officeWindowID, "Mozilla/5.0")
	t.Cleanup(func() { d.detach(stream) })
	saved := ownerBeforeOpen
	t.Cleanup(func() { ownerBeforeOpen = saved })
	entered := make(chan string, 1)
	holdAt := func(name string) func() {
		gate, once := make(chan struct{}), &sync.Once{}
		ownerBeforeOpen = func(file string) {
			if filepath.Base(file) == name {
				entered <- name
				<-gate
			}
		}
		release := func() { once.Do(func() { close(gate) }) }
		t.Cleanup(release)
		return release
	}
	free := func(stage string) {
		t.Helper()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: never reached its file", stage)
		}
		refreshed := make(chan struct{})
		go func() { d.Refresh(); close(refreshed) }()
		select {
		case <-refreshed:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: Refresh waits on the list's file", stage)
		}
		if got := latestSnapshot(t, stream); !strings.Contains(got, `"ownerBoard"`) || !strings.Contains(got, "file:one") {
			t.Errorf("%s: the window's snapshot meanwhile: %s", stage, got)
		}
	}
	release := holdAt("OWNER-TODO.json")
	writeOwnerList(t, path, map[string]any{"by": "ada", "items": []any{listItem("one", since, nil), listItem("two", since, nil)}})
	looked := make(chan bool, 1)
	go func() { looked <- look(ownerListEvery) }()
	free("a read")
	release()
	if changed := <-looked; !changed || !slices.Equal(shownIDs(d), []string{"file:one", "file:two"}) {
		t.Errorf("the read let go: %v %v", changed, shownIDs(d))
	}
	release = holdAt("OWNER-TODO.done.jsonl")
	done := make(chan int, 1)
	go func() { code, _ := d.ownerTakeDown("file:one", true); done <- code }()
	free("a done")
	release()
	if code := <-done; code != http.StatusOK || !slices.Equal(shownIDs(d), []string{"file:two"}) {
		t.Errorf("the done let go: %d %v", code, shownIDs(d))
	}
}

// The setting is refused (409) while the records' key can't be read, as every setting off the held lists is
// (records_heldconfig.go), and nothing is kept (RTOB3 O4's M22).
func TestTheListFileSettingWaitsForTheRecordsKey(t *testing.T) {
	_, mac, _, _ := macDeck(t)
	mac.recordLook = "unreadable"
	held := restart(t)
	path := filepath.Join(homeDir, "list.json")
	writeOwnerList(t, path, map[string]any{"by": "ada", "items": []any{listItem("one", time.Now(), nil)}})
	code, _, body := fromPage(t, held, http.MethodPost, "/setup/owner-list?file="+url.QueryEscape(path), nil)
	held.mu.Lock()
	kept := held.config.OwnerListFile
	held.mu.Unlock()
	if code != http.StatusConflict || !strings.Contains(body, recordsHeldAnswer) || kept != "" || loadConfig().OwnerListFile != "" || len(held.ownerList.shown()) != 0 {
		t.Errorf("while the key can't be read: %d %q, kept %q, file %q, shown %v", code, body, kept, loadConfig().OwnerListFile, held.ownerList.shown())
	}
}
