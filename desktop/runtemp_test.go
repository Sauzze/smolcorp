package desktop

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// FXRUNTEMP: a temp folder of its own for each Claude Code session started with `smolcorp run`. Stand-ins only: the
// core's route and sweep on a test's support folder, the launcher's ask against a stand-in app.

// runTempTestID is a launcher's id as newID makes it.
func runTempTestID(n int) string {
	return strings.ToUpper(strings.Repeat("ab", 14)) + strconv.Itoa(1000+n)
}

// The route makes a session's own folder, 0700, from this computer with the hook key alone, and answers its path. It
// refuses another query, a bad id, an id whose folder is there (a link planted there included, never followed), a
// run-temp that isn't Smolcorp's own folder (left as it is), and more folders than runTempMost.
func TestTheLauncherTempRouteMakesASessionsOwnFolderAndRefusesTheRest(t *testing.T) {
	d := newTestDeck(t)
	key := map[string]string{hookKeyHeader: d.access.HookKey}
	ask := func(method, target, from string, headers map[string]string) *httptest.ResponseRecorder {
		t.Helper()
		return serve(t, d, call{method: method, target: target, host: "127.0.0.1:7710", from: from, headers: headers, bare: true})
	}
	id := runTempTestID(1)
	for _, c := range []struct {
		row, method, target, from string
		headers                   map[string]string
		want                      int
	}{
		{"no key", http.MethodPost, runTempPath + "?id=" + id, thisComputer, nil, http.StatusUnauthorized},
		{"a wrong key", http.MethodPost, runTempPath + "?id=" + id, thisComputer, map[string]string{hookKeyHeader: "not-the-key"}, http.StatusUnauthorized},
		{"the check-only key", http.MethodPost, runTempPath + "?id=" + id, thisComputer, map[string]string{hookKeyHeader: d.access.SelftestKey}, http.StatusUnauthorized},
		{"off this computer", http.MethodPost, runTempPath + "?id=" + id, "192.168.1.20:50000", key, http.StatusNotFound},
		{"a GET", http.MethodGet, runTempPath + "?id=" + id, thisComputer, key, http.StatusNotFound},
		{"no id", http.MethodPost, runTempPath, thisComputer, key, http.StatusBadRequest},
		{"an id in lower case", http.MethodPost, runTempPath + "?id=" + strings.ToLower(id), thisComputer, key, http.StatusBadRequest},
		{"an id that goes up", http.MethodPost, runTempPath + "?id=..", thisComputer, key, http.StatusBadRequest},
		{"an id with a slash", http.MethodPost, runTempPath + "?id=" + id[:16] + "%2F" + id[17:], thisComputer, key, http.StatusBadRequest},
		{"the id twice", http.MethodPost, runTempPath + "?id=" + id + "&id=" + id, thisComputer, key, http.StatusBadRequest},
		{"the id in another case", http.MethodPost, runTempPath + "?ID=" + id, thisComputer, key, http.StatusBadRequest},
		{"the id beside its other case", http.MethodPost, runTempPath + "?id=" + id + "&Id=" + id, thisComputer, key, http.StatusBadRequest},
		{"another word", http.MethodPost, runTempPath + "?id=" + id + "&x=1", thisComputer, key, http.StatusBadRequest},
	} {
		if got := ask(c.method, c.target, c.from, c.headers).Code; got != c.want {
			t.Errorf("%s: %d, want %d", c.row, got, c.want)
		}
	}
	if _, err := os.Lstat(filepath.Join(supportDir, runTempFolder, id)); !os.IsNotExist(err) {
		t.Fatalf("a refused ask made the folder: %v", err)
	}

	answer := ask(http.MethodPost, runTempPath+"?id="+id, thisComputer, key)
	var got struct{ Folder string }
	if answer.Code != http.StatusOK || json.Unmarshal(answer.Body.Bytes(), &got) != nil || got.Folder != runTempOf(supportDir, id) {
		t.Fatalf("the ask: %d %q, want %q", answer.Code, answer.Body.String(), runTempOf(supportDir, id))
	}
	if info, err := os.Lstat(got.Folder); err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		t.Errorf("its folder: %v %v", info, err)
	}
	// No reuse: the same id again, its folder there.
	if got := ask(http.MethodPost, runTempPath+"?id="+id, thisComputer, key).Code; got != http.StatusConflict {
		t.Errorf("the same id again: %d", got)
	}
	if runtime.GOOS != "windows" {
		// A link planted at an id's place: refused, never followed.
		elsewhere := t.TempDir()
		planted := runTempTestID(2)
		if err := os.Symlink(elsewhere, filepath.Join(supportDir, runTempFolder, planted)); err != nil {
			t.Fatal(err)
		}
		if got := ask(http.MethodPost, runTempPath+"?id="+planted, thisComputer, key).Code; got != http.StatusConflict {
			t.Errorf("a link at its place: %d", got)
		}
		if info, err := os.Lstat(filepath.Join(supportDir, runTempFolder, planted)); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("the link isn't left as it was: %v %v", info, err)
		}
		if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
			t.Errorf("the link was followed: %v", entries)
		}
	}
	// More than runTempMost: refused until some go. The most is one past what's there: the planted link counts off
	// Windows, and Windows has no row of it (FXCIPORT).
	there, err := os.ReadDir(filepath.Join(supportDir, runTempFolder))
	if err != nil {
		t.Fatal(err)
	}
	swap(t, &runTempMost, len(there)+1)
	if got := ask(http.MethodPost, runTempPath+"?id="+runTempTestID(3), thisComputer, key).Code; got != http.StatusOK {
		t.Errorf("the third folder: %d", got)
	}
	if got := ask(http.MethodPost, runTempPath+"?id="+runTempTestID(4), thisComputer, key).Code; got != http.StatusServiceUnavailable {
		t.Errorf("past the most: %d", got)
	}
	swap(t, &runTempMost, 512)

	// run-temp that isn't Smolcorp's own folder: a file, or a link to another folder. Left as it is, nothing made.
	temps := filepath.Join(supportDir, runTempFolder)
	if err := os.RemoveAll(temps); err != nil {
		t.Fatal(err)
	}
	writeFile(t, temps, "standin")
	if got := ask(http.MethodPost, runTempPath+"?id="+runTempTestID(5), thisComputer, key).Code; got != http.StatusInternalServerError {
		t.Errorf("run-temp a file: %d", got)
	}
	if data, err := os.ReadFile(temps); err != nil || string(data) != "standin" {
		t.Errorf("the file isn't left as it was: %q %v", data, err)
	}
	if runtime.GOOS != "windows" {
		elsewhere := t.TempDir()
		if err := os.Remove(temps); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(elsewhere, temps); err != nil {
			t.Fatal(err)
		}
		if got := ask(http.MethodPost, runTempPath+"?id="+runTempTestID(6), thisComputer, key).Code; got != http.StatusInternalServerError {
			t.Errorf("run-temp a link: %d", got)
		}
		if entries, _ := os.ReadDir(elsewhere); len(entries) != 0 {
			t.Errorf("the link was followed: %v", entries)
		}
		if info, err := os.Lstat(temps); err != nil || info.Mode()&os.ModeSymlink == 0 {
			t.Errorf("the link isn't left as it was: %v %v", info, err)
		}
	}
}

// A session's folder goes once its launcher's connection ends and it doesn't come back within runTempGrace, however
// young; while it's connected, never. One made and never claimed goes after runTempUnclaimed, while the core runs
// (RT126IMGDR4 O3). One the core finds from before its start goes once the core has run runTempUnclaimed and the
// folder is that old, never younger. A name that isn't a launcher's id stays, and a link at an id's place goes as a
// link, never followed.
func TestASessionsTempFolderGoesWhenItsLauncherDoesntComeBack(t *testing.T) {
	d := newTestDeck(t) // its rounds don't sweep (isolate): each sweep here is at a time of the row's own
	start := time.Now()
	d.runTemps.started = start
	there := func(id string) bool {
		_, err := os.Lstat(runTempOf(supportDir, id))
		return err == nil
	}
	plant := func(id string) {
		t.Helper()
		if _, err := makeRunTemp(supportDir, id); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(runTempOf(supportDir, id), "claude-501", "-p", "s", "images", "1.png"), "standin")
	}
	connect := func(id string) *launcherTab {
		t.Helper()
		tab := d.launcherConnected(id, Claude, t.TempDir(), "", "")
		if tab == nil {
			t.Fatalf("%s didn't connect", id)
		}
		d.noteLauncherWords(id, tab, url.Values{"id": {id}, "temp": {"own"}})
		return tab
	}

	// Made by this core, and never claimed: kept 10 minutes, then taken away.
	unclaimed := runTempTestID(1)
	plant(unclaimed)
	d.runTemps.noteMade(unclaimed, start)
	d.sweepRunTempsAt(start.Add(runTempUnclaimed - time.Second))
	if !there(unclaimed) {
		t.Error("a folder made 10 minutes ago less a second went")
	}
	d.sweepRunTempsAt(start.Add(runTempUnclaimed))
	if there(unclaimed) {
		t.Error("a folder no launcher claimed in 10 minutes is still there")
	}

	// Claimed, connected: kept whatever its age. Its launcher gone: kept for the grace, then taken away, young as it is.
	session := runTempTestID(2)
	plant(session)
	d.runTemps.noteMade(session, start)
	tab := connect(session)
	d.sweepRunTempsAt(start.Add(time.Hour))
	if !there(session) {
		t.Fatal("a connected session's folder went")
	}
	ended := start.Add(time.Hour)
	d.runTemps.noteEnded(session, ended) // as launcherGone notes it, at the time of this row
	d.mu.Lock()
	delete(d.launchers, session)
	d.mu.Unlock()
	d.sweepRunTempsAt(ended.Add(runTempGrace - time.Second))
	if !there(session) {
		t.Error("a session's folder went within its launcher's grace")
	}
	// Back within the grace: kept; gone again, then taken away after the grace.
	tab = connect(session)
	d.sweepRunTempsAt(ended.Add(runTempGrace + time.Minute))
	if !there(session) {
		t.Error("a session whose launcher came back lost its folder")
	}
	d.launcherGone(session, tab)
	d.runTemps.noteEnded(session, ended.Add(time.Hour))
	d.sweepRunTempsAt(ended.Add(time.Hour + runTempGrace))
	if there(session) {
		t.Error("a session's folder is still there past its launcher's grace")
	}

	// From before the core's start, no launcher back: kept while the core is younger than 10 minutes, and while the
	// folder is; then taken away.
	before := runTempTestID(3)
	plant(before)
	old := start.Add(-time.Hour)
	if err := os.Chtimes(runTempOf(supportDir, before), old, old); err != nil {
		t.Fatal(err)
	}
	d.sweepRunTempsAt(start.Add(runTempUnclaimed - time.Second))
	if !there(before) {
		t.Error("a folder from before the start went before the core had run 10 minutes")
	}
	d.sweepRunTempsAt(start.Add(runTempUnclaimed))
	if there(before) {
		t.Error("an old folder no launcher came back for is still there")
	}
	younger := runTempTestID(5)
	plant(younger)
	if err := os.Chtimes(runTempOf(supportDir, younger), start.Add(5*time.Minute), start.Add(5*time.Minute)); err != nil {
		t.Fatal(err)
	}
	d.sweepRunTempsAt(start.Add(runTempUnclaimed + time.Minute))
	if !there(younger) {
		t.Error("a folder younger than 10 minutes went")
	}
	// A launcher from before the start, back: its folder is kept, then goes after the grace once it's gone.
	back := runTempTestID(6)
	plant(back)
	if err := os.Chtimes(runTempOf(supportDir, back), old, old); err != nil {
		t.Fatal(err)
	}
	tab = connect(back)
	d.sweepRunTempsAt(start.Add(time.Hour))
	if !there(back) {
		t.Error("a session that came back after the start lost its folder")
	}
	// RT126RUNTEMP O2: its connect claimed it, so its end is noted, and it goes after the grace, not 10 minutes on.
	d.launcherGone(back, tab)
	gone := time.Now()
	d.sweepRunTempsAt(gone.Add(runTempGrace - time.Second))
	if !there(back) {
		t.Error("a session that came back after the start lost its folder within its grace")
	}
	d.sweepRunTempsAt(gone.Add(runTempGrace + time.Second))
	if there(back) {
		t.Error("a session that came back after the start kept its folder past its grace once gone")
	}

	// A launcher connected with that id, though it didn't say temp=own (the book doesn't know it): its folder stays.
	unsaid := runTempTestID(8)
	plant(unsaid)
	if err := os.Chtimes(runTempOf(supportDir, unsaid), old, old); err != nil {
		t.Fatal(err)
	}
	if d.launcherConnected(unsaid, Claude, t.TempDir(), "", "") == nil {
		t.Fatal("no connect")
	}
	d.sweepRunTempsAt(start.Add(time.Hour))
	if !there(unsaid) {
		t.Error("the folder of a launcher still connected went")
	}

	// Not a launcher's id: left alone, whatever its age. A link at an id's place: removed as a link.
	writeFile(t, filepath.Join(supportDir, runTempFolder, "notes", "x"), "standin")
	if err := os.Chtimes(filepath.Join(supportDir, runTempFolder, "notes"), old, old); err != nil {
		t.Fatal(err)
	}
	var target string
	if runtime.GOOS != "windows" {
		target = t.TempDir()
		writeFile(t, filepath.Join(target, "kept"), "standin")
		link := runTempOf(supportDir, runTempTestID(7))
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	d.sweepRunTempsAt(start.Add(2 * time.Hour))
	if _, err := os.Stat(filepath.Join(supportDir, runTempFolder, "notes", "x")); err != nil {
		t.Errorf("a name that isn't an id went: %v", err)
	}
	if target != "" {
		if _, err := os.Lstat(runTempOf(supportDir, runTempTestID(7))); !os.IsNotExist(err) {
			t.Errorf("the link at an id's place is still there: %v", err)
		}
		if _, err := os.Stat(filepath.Join(target, "kept")); err != nil {
			t.Errorf("the sweep followed the link: %v", err)
		}
	}
	_ = tab
}

// A real deck: the sweep runs as it starts and on its rounds, and a launcher that ends has its folder taken away once
// the grace is over, without anyone calling the sweep. run-temp that is a link is never swept through.
func TestADecksRoundsTakeAwayASessionsFolderOnceItsLauncherIsGone(t *testing.T) {
	swap(t, &runTempGrace, 50*time.Millisecond)
	d := newTestDeck(t)
	id := runTempTestID(1)
	key := map[string]string{hookKeyHeader: d.access.HookKey}
	if got := serve(t, d, call{method: http.MethodPost, target: runTempPath + "?id=" + id, host: "127.0.0.1:7710", from: thisComputer, headers: key, bare: true}).Code; got != http.StatusOK {
		t.Fatalf("the ask: %d", got)
	}
	tab := d.launcherConnected(id, Claude, t.TempDir(), "", "")
	d.noteLauncherWords(id, tab, url.Values{"id": {id}, "temp": {"own"}})
	d.launcherGone(id, tab)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Lstat(runTempOf(supportDir, id)); os.IsNotExist(err) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Error("the folder of a launcher gone for good is still there")
}

// The words a launcher says at its connect are read once from its query, each by its own name alone: a word given
// twice, or beside a spelling in another case, isn't said; flagsettings is said in any spelling. A hire's launcher
// never has temp=own. They're kept on its tab, set again at each connect.
func TestALaunchersWordsAreReadOnceFromItsQuery(t *testing.T) {
	for _, c := range []struct {
		row   string
		query url.Values
		hired bool
		want  launcherWords
	}{
		{"a session's", url.Values{"temp": {"own"}, "cc": {"2.1.332"}, "config": {""}}, false, launcherWords{tempOwn: true, claudeVersion: "2.1.332", configSaid: true}},
		{"another account", url.Values{"temp": {"own"}, "config": {"/Users/ada/.claude-work"}}, false, launcherWords{tempOwn: true, claudeConfig: "/Users/ada/.claude-work", configSaid: true}},
		{"nothing said", url.Values{"id": {"x"}}, false, launcherWords{}},
		{"a hire's", url.Values{"temp": {"own"}, "cc": {"2.1.332"}}, true, launcherWords{claudeVersion: "2.1.332"}},
		{"temp twice", url.Values{"temp": {"own", "own"}}, false, launcherWords{}},
		{"Temp", url.Values{"Temp": {"own"}}, false, launcherWords{}},
		{"temp beside TEMP", url.Values{"temp": {"own"}, "TEMP": {"own"}}, false, launcherWords{}},
		{"another temp", url.Values{"temp": {"shared"}}, false, launcherWords{}},
		{"cc not a version", url.Values{"cc": {"2.1.332 (Claude Code)"}}, false, launcherWords{}},
		{"cc twice", url.Values{"cc": {"2.1.332", "2.1.400"}}, false, launcherWords{}},
		{"config beside Config", url.Values{"config": {""}, "Config": {"/x"}}, false, launcherWords{}},
		{"flagsettings", url.Values{"flagsettings": {"1"}}, false, launcherWords{flagSettings: true}},
		{"FlagSettings", url.Values{"FlagSettings": {""}}, false, launcherWords{flagSettings: true}},
		{"flagſettings", url.Values{"flagſettings": {"x"}}, false, launcherWords{flagSettings: true}},
		// takes=images (IMG2c): said once, by its name, exactly; a plain hire's launcher says it too.
		{"takes=images", url.Values{"takes": {"images"}}, false, launcherWords{takesImages: true}},
		{"a hire's takes=images", url.Values{"takes": {"images"}}, true, launcherWords{takesImages: true}},
		{"Takes", url.Values{"Takes": {"images"}}, false, launcherWords{}},
		{"takes twice", url.Values{"takes": {"images", "images"}}, false, launcherWords{}},
		{"takes beside TAKES", url.Values{"takes": {"images"}, "TAKES": {"images"}}, false, launcherWords{}},
		{"takes something else", url.Values{"takes": {"Images"}}, false, launcherWords{}},
	} {
		if got := launcherWordsOf(c.query, c.hired); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.row, got, c.want)
		}
	}
	// On the tab, set again at each connect: a reconnect that says less keeps less.
	d := newTestDeck(t)
	id := runTempTestID(1)
	tab := d.launcherConnected(id, Claude, t.TempDir(), "", "")
	d.noteLauncherWords(id, tab, url.Values{"id": {id}, "temp": {"own"}, "cc": {"2.1.332"}, "config": {""}, "flagsettings": {"1"}})
	d.mu.Lock()
	said := tab.said
	d.mu.Unlock()
	if !said.tempOwn || said.claudeVersion != "2.1.332" || !said.configSaid || !said.flagSettings {
		t.Errorf("the tab's words: %+v", said)
	}
	d.launcherGone(id, tab)
	tab = d.launcherConnected(id, Claude, t.TempDir(), "", "")
	d.noteLauncherWords(id, tab, url.Values{"id": {id}})
	d.mu.Lock()
	said = tab.said
	d.mu.Unlock()
	if said != (launcherWords{}) {
		t.Errorf("a reconnect that said nothing kept %+v", said)
	}
	// A hire's launcher can't say it.
	hired := runTempTestID(2)
	tab = d.launcherConnected(hired, Claude, t.TempDir(), "", "")
	d.noteLauncherWords(hired, tab, url.Values{"id": {hired}, "hire": {strings.Repeat("AB", 16)}, "temp": {"own"}})
	d.mu.Lock()
	said = tab.said
	d.mu.Unlock()
	if said.tempOwn {
		t.Error("a hire's launcher has temp=own")
	}
}

// The start's link check passes over run-temp whole (RT126IMGDR4 O1, RT126CLAUDETMP B1's reasoning): a desk starts
// beside sessions' scratch trees bigger than the check looks through. A second name of the setup key planted there
// is still found where the key's own name is walked. Without the pass-over, the same tree refuses every start.
func TestTheLinkCheckPassesOverTheSessionsTempFolders(t *testing.T) {
	tr := newLinkTree(t)
	pl, pol := tr.places(), tr.policy(t)
	temps := filepath.Join(tr.support, runTempFolder)
	tree := filepath.Join(temps, runTempTestID(1), "claude-501", "-p", "s", "scratchpad", "tree")
	for i := range 1200 {
		writeFile(t, filepath.Join(tree, strconv.Itoa(i)), "standin")
	}
	swap(t, &linkCheckMost, 1000)
	if _, err := checkLinks(pol, pl); err != nil {
		t.Fatalf("a session's temp folder refused the start: %v", err)
	}
	if runtime.GOOS != "windows" { // Windows tells a file's links only of an open file: checkLinks' own rows
		key := filepath.Join(filepath.Dir(tree), "key")
		if err := os.Link(filepath.Join(tr.support, "setup-key"), key); err != nil {
			t.Fatal(err)
		}
		if _, err := checkLinks(pol, pl); err == nil || strings.Contains(err.Error(), "more than") {
			t.Errorf("the key's second name in a session's temp folder: %v", err)
		}
		if err := os.Remove(key); err != nil {
			t.Fatal(err)
		}
	}
	// The pass-over is the reason: the same tree one name off refuses the start.
	if err := os.Rename(temps, temps+"x"); err != nil {
		t.Fatal(err)
	}
	if _, err := checkLinks(pol, pl); err == nil || !strings.Contains(err.Error(), "more than 1000") || !strings.Contains(err.Error(), "scratchpad") {
		t.Errorf("one name off: %v", err)
	}
}

// The pass-over is run-temp at the top of a support folder, the core's or another, and nothing else.
func TestTheLinkCheckPassesOverRunTempAlone(t *testing.T) {
	base := t.TempDir()
	support, other := filepath.Join(base, "support"), filepath.Join(base, "test-copy")
	for _, c := range []struct {
		folder string
		want   bool
	}{
		{filepath.Join(support, runTempFolder), true}, {filepath.Join(other, runTempFolder), true},
		{filepath.Join(support, runTempFolder, runTempTestID(1)), false}, {filepath.Join(support, "hires", runTempFolder), false},
		{filepath.Join(support, runTempFolder+"x"), false}, {filepath.Join(base, runTempFolder), false}, {support, false},
		{filepath.Join(base, "elsewhere", runTempFolder), false},
	} {
		if got := runTempSkipped([]string{support, other, ""}, c.folder); got != c.want {
			t.Errorf("%s: %v, want %v", c.folder, got, c.want)
		}
	}
}

// The launcher of a session with no hire, for Claude Code: it asks before its agent starts, sets CLAUDE_CODE_TMPDIR
// over any value it inherited (RT126CLAUDETMP O3), and says temp=own, its config and --settings. An ask that fails,
// or an answer that names another folder, starts it as today, without temp=own. Nothing is asked without the hook
// key, nor off a Mac, nor for a hire; a plain hire says its version alone, an engine hire nothing.
func TestTheLaunchersAskSetsItsOwnTempFolderOverAnyOther(t *testing.T) {
	swap(t, &runTempAsks, true)
	support := t.TempDir()
	id := runTempTestID(1)
	var asked atomic.Int32
	answer := func(w http.ResponseWriter, folder string) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"folder": folder})
	}
	mode := "ok"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		if r.Method != http.MethodPost || r.URL.Path != runTempPath || r.Header.Get(hookKeyHeader) != "fake-hook-key" || r.URL.Query().Get("id") != id {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch mode {
		case "ok":
			folder, err := makeRunTemp(support, id)
			if err != nil {
				w.WriteHeader(http.StatusConflict)
				return
			}
			answer(w, folder)
		case "refused":
			w.WriteHeader(http.StatusInternalServerError)
		case "another folder": // a folder of the owner's, 0700, but not one named for the session in a run-temp
			folder := filepath.Join(t.TempDir(), "other")
			if os.Mkdir(folder, 0o700) != nil {
				w.WriteHeader(http.StatusTeapot)
				return
			}
			answer(w, folder)
		case "a link":
			link := filepath.Join(t.TempDir(), runTempFolder, id)
			if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil || os.Symlink(t.TempDir(), link) != nil {
				w.WriteHeader(http.StatusTeapot)
				return
			}
			answer(w, link)
		case "not 0700":
			folder := filepath.Join(t.TempDir(), runTempFolder, id)
			if err := os.MkdirAll(folder, 0o755); err != nil || os.Chmod(folder, 0o755) != nil {
				w.WriteHeader(http.StatusTeapot)
				return
			}
			answer(w, folder)
		}
	}))
	defer server.Close()
	mine := filepath.Join(t.TempDir(), "mine")
	env := []string{"PATH=/usr/bin", deskTempEnvironment + "=" + mine, "CLAUDE_CONFIG_DIR=/Users/ada/.claude-work"}
	tmpdirs := func(env []string) []string {
		var got []string
		for _, entry := range env {
			if value, ok := strings.CutPrefix(entry, deskTempEnvironment+"="); ok {
				got = append(got, value)
			}
		}
		return got
	}

	run := &launcherRun{}
	got, words := run.runSession(env, id, "/no/claude", []string{"--model", "opus", "--settings=/x.json"}, server.URL, "fake-hook-key")
	if want := []string{runTempOf(support, id)}; !slices.Equal(tmpdirs(got), want) {
		t.Errorf("its CLAUDE_CODE_TMPDIR: %q, want %q alone", tmpdirs(got), want)
	}
	if words.Get("temp") != "own" || words.Get("config") != "/Users/ada/.claude-work" || words.Get("flagsettings") != "1" || words.Has("cc") {
		t.Errorf("its words: %v", words)
	}
	if !slices.Contains(env, deskTempEnvironment+"="+mine) {
		t.Error("the launcher's own environment was changed")
	}
	// No --settings, ~/.claude: config said empty, no flagsettings.
	got, words = run.runSession([]string{"PATH=/usr/bin"}, runTempTestID(9), "/no/claude", []string{"--settingsx"}, server.URL, "fake-hook-key")
	if !words.Has("config") || words.Get("config") != "" || words.Has("flagsettings") || words.Has("temp") || len(tmpdirs(got)) != 0 {
		t.Errorf("another id refused, ~/.claude: %v, %q", words, tmpdirs(got))
	}

	for _, m := range []string{"refused", "another folder", "a link", "not 0700"} {
		if runtime.GOOS == "windows" && m != "refused" && m != "another folder" {
			continue
		}
		mode = m
		got, words = run.runSession(env, id, "/no/claude", nil, server.URL, "fake-hook-key")
		if !slices.Equal(tmpdirs(got), []string{mine}) || words.Has("temp") {
			t.Errorf("%s: its CLAUDE_CODE_TMPDIR %q and words %v, want %q as it was and no temp=own", m, tmpdirs(got), words, mine)
		}
	}

	mode = "ok"
	before := asked.Load()
	for _, c := range []struct {
		row  string
		run  *launcherRun
		key  string
		asks bool
	}{
		{"no hook key", &launcherRun{}, " ", true},
		{"a plain hire", &launcherRun{hire: strings.Repeat("AB", 16)}, "fake-hook-key", true},
		{"an engine hire", &launcherRun{hire: strings.Repeat("AB", 16), hireID: "h1"}, "fake-hook-key", true},
		{"off a Mac", &launcherRun{}, "fake-hook-key", false},
	} {
		swap(t, &runTempAsks, c.asks)
		got, words = c.run.runSession(env, runTempTestID(8), "/no/claude", nil, server.URL, c.key)
		if !slices.Equal(tmpdirs(got), []string{mine}) || words.Has("temp") {
			t.Errorf("%s: %q, %v", c.row, tmpdirs(got), words)
		}
		if c.run.hire != "" && (words.Has("config") || words.Has("flagsettings")) {
			t.Errorf("%s says a session's words: %v", c.row, words)
		}
	}
	if n := asked.Load(); n != before {
		t.Errorf("%d asks without the key, for a hire or off a Mac", n-before)
	}
}

// A Claude Code's version is the name Anthropic's installer gives its file, claude/versions/<version>, found through
// the link on PATH; any other install says none.
func TestAClaudeCodesVersionIsItsInstalledFilesName(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the installer's links: unix")
	}
	home := t.TempDir()
	installed := filepath.Join(home, ".local", "share", "claude", "versions", "2.1.332")
	writeFile(t, installed, "standin")
	link := filepath.Join(home, ".local", "bin", "claude")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil || os.Symlink(installed, link) != nil {
		t.Fatal("no link")
	}
	npm := filepath.Join(home, "lib", "node_modules", "@anthropic-ai", "claude-code", "cli.js")
	writeFile(t, npm, "standin")
	elsewhere := filepath.Join(home, "versions", "2.1.332")
	writeFile(t, elsewhere, "standin")
	notAVersion := filepath.Join(home, ".local", "share", "claude", "versions", "latest")
	writeFile(t, notAVersion, "standin")
	for program, want := range map[string]string{link: "2.1.332", installed: "2.1.332", npm: "", elsewhere: "", notAVersion: "", filepath.Join(home, "missing"): ""} {
		if got := claudeVersionOfProgram(program); got != want {
			t.Errorf("%s: %q, want %q", strings.TrimPrefix(program, home), got, want)
		}
	}
}
