package desktop

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// FXHOOKSENDDROP (1.26.2): the events /hook refuses, and the sends that get no answer, are shown on the desk's row and
// in the self-test, as the hook's own drops are (hookdrop.go). Display only.

// refusalsOf is desk's count for reason, as the core holds it.
func refusalsOf(d *Deck, desk, reason string) int { return hookDropsOf(d, desk)[reason] }

// lastAgo is the "last N s ago" a row ends a new reason's words with, made fixed so a row can compare them whole.
var lastAgo = regexp.MustCompile(`last \d+ (s|min|h) ago`)

func withoutClock(text string) string { return lastAgo.ReplaceAllString(text, "last _") }

// A desk's own key on another desk's tab: 403, as before, and counted for the key's desk alone, never the one its
// event names. The owner's sessions' key refused the same way counts for no desk.
func TestARefusedEventIsCountedForTheDeskWhoseKeySentIt(t *testing.T) {
	d, keys, sockets := keyedOffice(t)
	managerOn(d)
	beaTab := tmuxTabOn(sockets["bbb222"])
	work := filepath.Join(filepath.Dir(sockets["aaa111"]), "wt-bbb222")
	if got := hookAs(t, d, keys["aaa111"], beaTab, "SessionStart", "s-forged", work); got != http.StatusForbidden {
		t.Fatalf("Ann on Bea's tab: %d", got)
	}
	if got := hookAs(t, d, d.access.HookKey, beaTab, "SessionStart", "s-owner", work); got != http.StatusForbidden {
		t.Fatalf("the owner's key on Bea's tab: %d", got)
	}
	if got := hookDropsOf(d, "aaa111"); len(got) != 1 || got[dropRefused] != 1 {
		t.Errorf("Ann's counts: %v", got)
	}
	if got := hookDropsOf(d, "bbb222"); len(got) != 0 {
		t.Errorf("Bea, whose tab was named, was counted: %v", got)
	}
	// The owner's key is no desk's: its refusal is counted for nobody, not even under no name.
	d.mu.Lock()
	counted := slices.Sorted(maps.Keys(d.hookDrops))
	d.mu.Unlock()
	if !slices.Equal(counted, []string{"aaa111"}) {
		t.Errorf("desks counted: %q, want Ann's alone", counted)
	}
	if text, _ := teamDropText(t, d, "aaa111"); withoutClock(text) != "hook events refused as not its desk: 1 (other in tmux, last _)" {
		t.Errorf("Ann's row: %q", text)
	}
	if text, found := teamDropText(t, d, "bbb222"); found {
		t.Errorf("Bea's row: %q", text)
	}
	// Her own event still lands, and isn't counted.
	if got := hookAs(t, d, keys["aaa111"], tmuxTabOn(sockets["aaa111"]), "SessionStart", "s-ann", work); got != http.StatusNoContent {
		t.Fatalf("Ann on her own tab: %d", got)
	}
	if got := refusalsOf(d, "aaa111", dropRefused); got != 1 {
		t.Errorf("Ann's own event counted: %d", got)
	}
}

// A key no desk has (401) is shown, as a claim only, on the open desk whose recorded tmux socket its tab names; a tab
// naming no desk's socket, another kind of tab (even a launcher's whose relay has a key of its own), or a desk's socket
// through a link counts for no desk.
func TestAnUnknownKeyNamingADesksSocketIsShownAsAClaim(t *testing.T) {
	d, keys, sockets := keyedOffice(t)
	managerOn(d)
	// A sandboxed plain hire's launcher, its relay holding a key of its own: its tab is a desk to /hook (launcherDesk).
	d.mu.Lock()
	d.launchers["L-own"] = &launcherTab{agent: Claude, folder: "/proj", hookHash: hashKey("relay-key-fake")}
	d.mu.Unlock()
	if got := hookAs(t, d, "relay-key-fake", "launcher:L-own", "SessionStart", "s-relay", "/proj"); got == http.StatusUnauthorized || got == http.StatusForbidden {
		t.Fatalf("the relay's own key on its own tab: %d", got)
	}
	annTab := tmuxTabOn(sockets["aaa111"])
	if got := hookAs(t, d, "hook-made-up", annTab, "SessionStart", "s-claim", "/proj"); got != http.StatusUnauthorized {
		t.Fatalf("a made-up key on Ann's tab: %d", got)
	}
	if got := hookAs(t, d, "", annTab, "UserPromptSubmit", "s-claim", "/proj"); got != http.StatusUnauthorized {
		t.Fatalf("no key on Ann's tab: %d", got)
	}
	if got := hookDropsOf(d, "aaa111"); len(got) != 1 || got[dropKeyRefused] != 2 {
		t.Errorf("Ann's counts: %v", got)
	}
	want := "a hook naming this desk's window was refused: its key wasn't accepted (2, last _)"
	if text, _ := teamDropText(t, d, "aaa111"); withoutClock(text) != want {
		t.Errorf("Ann's row: %q", text)
	}

	// No desk's socket, a launcher's tab, Cy's socket (a desk with no key), and Bea's socket through a link.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Dir(sockets["bbb222"]), link); err != nil {
		t.Fatal(err)
	}
	for name, tab := range map[string]string{
		"no desk's socket": tmuxTabOn(filepath.Join(t.TempDir(), "default")),
		"a launcher's tab": "launcher:l1",
		"a relay's tab":    "launcher:L-own",
		"a desk with none": tmuxTabOn(sockets["ccc333"]),
		"through a link":   tmuxTabOn(filepath.Join(link, filepath.Base(sockets["bbb222"]))),
		"no tab":           "",
	} {
		if got := hookAs(t, d, "hook-made-up", tab, "SessionStart", "s-x", "/proj"); got != http.StatusUnauthorized {
			t.Errorf("%s: %d", name, got)
		}
	}
	d.mu.Lock()
	desks := slices.Sorted(maps.Keys(d.hookDrops))
	d.mu.Unlock()
	if !slices.Equal(desks, []string{"aaa111"}) || refusalsOf(d, "aaa111", dropKeyRefused) != 2 {
		t.Errorf("desks counted: %v, Ann's claims %d, want Ann's 2 alone", desks, refusalsOf(d, "aaa111", dropKeyRefused))
	}
	// Nothing was taken from the refused events, and Ann's own key still works.
	if d.sessions.Get("s-claim") != nil || d.sessions.Get("s-x") != nil {
		t.Error("a refused event made a session")
	}
	if got := hookAs(t, d, keys["aaa111"], annTab, "SessionStart", "s-ann", "/proj"); got != http.StatusNoContent {
		t.Errorf("Ann's own event: %d", got)
	}
}

// The caps, as the hook's own notes: a count stops at hookDropMost, and a desk new at hookDropDesks makes room.
func TestRefusalCountsKeepTheCaps(t *testing.T) {
	d, keys, sockets := keyedOffice(t)
	d.mu.Lock()
	d.hookDrops = map[string]map[string]*hookDropCount{"aaa111": {dropKeyRefused: {count: hookDropMost - 1}}}
	d.mu.Unlock()
	for range 3 {
		hookAs(t, d, "hook-made-up", tmuxTabOn(sockets["aaa111"]), "SessionStart", "s1", "/proj")
	}
	if got := refusalsOf(d, "aaa111", dropKeyRefused); got != hookDropMost {
		t.Errorf("Ann's count past the cap: %d", got)
	}
	// Desks let go since, up to the cap: Bea's refusal makes room by dropping them.
	for i := range hookDropDesks - 1 {
		d.noteHookDrop("gone"+strconv.Itoa(i), dropRefused, "claude", "tmux", everyDeskOpen)
	}
	if got := hookAs(t, d, keys["bbb222"], tmuxTabOn(sockets["aaa111"]), "SessionStart", "s2", "/proj"); got != http.StatusForbidden {
		t.Fatalf("Bea on Ann's tab: %d", got)
	}
	d.mu.Lock()
	desks := slices.Sorted(maps.Keys(d.hookDrops))
	d.mu.Unlock()
	if !slices.Equal(desks, []string{"aaa111", "bbb222"}) {
		t.Errorf("desks counted at the cap: %d (%v...)", len(desks), desks[:min(3, len(desks))])
	}
}

// What is shown says no key, hash, session id, tab or path: fixed words and counts alone.
func TestRefusalWordsHoldNothingSecret(t *testing.T) {
	d, keys, sockets := keyedOffice(t)
	managerOn(d)
	hookAs(t, d, keys["aaa111"], tmuxTabOn(sockets["bbb222"]), "SessionStart", "s-secret-id", "/proj/secret-folder")
	hookAs(t, d, "hook-made-up-key", tmuxTabOn(sockets["aaa111"]), "SessionStart", "s-secret-id", "/proj/secret-folder")
	d.noteHookDrop("aaa111", dropSendFailed, "claude", "tmux", everyDeskOpen)
	row, _ := teamDropText(t, d, "aaa111")
	check := d.hookDropCheck()
	if check == nil || check.Status != checkInfo {
		t.Fatalf("the self-test's line: %+v", check)
	}
	want := "hook events dropped: 1 (send failed: timeout or office unreachable, claude in tmux, last _); " +
		"hook events refused as not its desk: 1 (other in tmux, last _); " +
		"a hook naming this desk's window was refused: its key wasn't accepted (1, last _)"
	if withoutClock(row) != want || withoutClock(check.Detail) != "Desk aaa111: "+want+"." {
		t.Errorf("the words:\n row  %q\n test %q", row, check.Detail)
	}
	for _, text := range []string{row, check.Detail} {
		for _, secret := range []string{keys["aaa111"], hashKey(keys["aaa111"]), "hook-made-up-key", hashKey("hook-made-up-key"),
			"s-secret-id", "secret-folder", sockets["aaa111"], sockets["bbb222"], filepath.Dir(sockets["aaa111"]), "%1", "/"} {
			if strings.Contains(text, secret) {
				t.Errorf("%q shows %q", text, secret)
			}
		}
	}
}

// silentOffice is an app that answers /hook with status (0: never, until the hook gives up), and counts the notes
// posted to /hook/dropped, with their key and reason: each answered after noteAfter (0: at once), and counted only if
// the hook is still waiting for it then.
func silentOffice(t *testing.T, status int, noteAfter time.Duration) (port int, notes func() []string) {
	t.Helper()
	var mu sync.Mutex
	var got []string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Its body read first: only then does the server hear the hook hang up.
		io.Copy(io.Discard, r.Body)
		switch r.URL.Path {
		case hookDroppedPath:
			if noteAfter > 0 {
				select {
				case <-r.Context().Done():
					return
				case <-time.After(noteAfter):
				}
			}
			mu.Lock()
			got = append(got, r.Header.Get(hookKeyHeader)+" "+r.Header.Get(hookDropReasonHeader))
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		case "/hook":
			if status == 0 {
				select {
				case <-r.Context().Done():
				case <-time.After(4 * hookTimeout):
				}
				return
			}
			w.WriteHeader(status)
		}
	}))
	t.Cleanup(server.Close)
	address, _ := url.Parse(server.URL)
	port, _ = strconv.Atoi(address.Port())
	return port, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(got) }
}

// A send that gets no answer is said: a desk's hook posts one send-failed note with its own key, and waits for it
// only a short while (hookNoAnswerNoteTimeout), as it goes to the app that just didn't answer; an answer, whatever it
// is, is the app's to count, so no note. A sandboxed plain hire's hook (its relay, no key) writes the one stderr line;
// the owner's own sessions' hook says nothing, the app being quit their usual state.
func TestTheHookSaysWhenItsSendGetsNoAnswer(t *testing.T) {
	for _, name := range []string{hookRelayEnvironment, "SMOLCORP_HEADLESS", "CLAUDE_PROJECT_DIR", "GEMINI_PROJECT_DIR", "SMOLCORP_PARENT_FOLDER",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		t.Setenv(name, "")
	}
	t.Setenv(testSupportVariable, t.TempDir())
	t.Setenv(hookKeyEnvironment, "desk-key-fake")
	tab := func(Agent, []byte) (string, string, bool) { return "tmux:%1@/stand-in/socket", "", true }
	run := func(port int) (string, string, time.Duration) {
		var stderr strings.Builder
		start := time.Now()
		reason := runHook("claude", port, []byte(`{"hook_event_name":"Stop","session_id":"s1"}`), tab, &stderr)
		return reason, stderr.String(), time.Since(start)
	}
	// The most the hook may take: the send's wait and the note's, and a little for the rest.
	most := hookTimeout + hookNoAnswerNoteTimeout + 500*time.Millisecond

	// The note answered at once, a little late (an app slow, not stuck: the short wait still hears it), and never.
	for _, c := range []struct {
		name      string
		noteAfter time.Duration
		noted     bool
	}{{"at once", 0, true}, {"after 300 ms", 300 * time.Millisecond, true}, {"never", 4 * hookTimeout, false}} {
		port, notes := silentOffice(t, 0, c.noteAfter)
		reason, stderr, took := run(port)
		want := []string{}
		if c.noted {
			want = []string{"desk-key-fake " + dropSendFailed}
		}
		if reason != dropSendFailed || stderr != "" || !slices.Equal(notes(), want) {
			t.Errorf("an office that never answers, its note answered %s: %q, stderr %q, notes %q", c.name, reason, stderr, notes())
		}
		if took > most {
			t.Errorf("its note answered %s, the hook took %v, past %v", c.name, took, most)
		}
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError, http.StatusNoContent} {
		port, notes := silentOffice(t, status, 0)
		if reason, stderr, _ := run(port); reason != "" || stderr != "" || len(notes()) != 0 {
			t.Errorf("an office answering %d: %q, stderr %q, notes %q", status, reason, stderr, notes())
		}
	}

	// A sandboxed plain hire's hook, its relay gone: the stderr line, and no note.
	dir, err := os.MkdirTemp("", "hr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv(hookKeyEnvironment, "")
	t.Setenv(hookRelayEnvironment, filepath.Join(dir, "s"))
	port, notes := silentOffice(t, 0, 0)
	if reason, stderr, _ := run(port); reason != dropSendFailed || stderr != "smolcorp hook: event dropped (send-failed)\n" || len(notes()) != 0 {
		t.Errorf("a relay with no answer: %q, stderr %q, notes %q", reason, stderr, notes())
	}

	// The owner's own sessions' hook (the key file, no desk key), the app not running: nothing on stderr, no note,
	// and the hook exits 0 as ever.
	owner := t.TempDir()
	if err := os.WriteFile(filepath.Join(owner, "hook-key"), []byte("owner-key-fake\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(testSupportVariable, owner)
	t.Setenv(hookRelayEnvironment, "")
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := listener.Addr().(*net.TCPAddr).Port
	listener.Close()
	if reason, stderr, _ := run(closed); reason != dropSendFailed || stderr != "" {
		t.Errorf("the owner's hook, the app quit: %q, stderr %q", reason, stderr)
	}
	t.Setenv("SMOLCORP_SESSION", "L9")
	t.Setenv(summaryRunVariable, "")
	stdin, stderrWas := os.Stdin, os.Stderr
	t.Cleanup(func() { os.Stdin, os.Stderr = stdin, stderrWas })
	in, out, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	go func() { _, _ = io.WriteString(out, `{"hook_event_name":"Stop","session_id":"s1"}`); out.Close() }()
	written, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	os.Stdin, os.Stderr = in, written
	code := RunHook([]string{"--port", strconv.Itoa(closed), "claude"})
	os.Stdin, os.Stderr = stdin, stderrWas
	written.Close()
	if said, err := os.ReadFile(written.Name()); code != 0 || err != nil || len(said) != 0 {
		t.Errorf("the owner's hook, the app quit: exit %d, stderr %q", code, said)
	}
}

// The counts are only shown (owner, FXHOOKSENDDROP): anything on the computer can post to /hook, so nothing decides by
// them. Only the words' own makers, the team's row and the self-test read them; the prune, the start watch, the
// team's state, Bring back, restarts and the fire never do. And a desk with large counts is on the team as with none.
func TestHookRefusalCountsAreOnlyShown(t *testing.T) {
	readers := map[string][]string{
		"hookdrop.go:noteHookDrop":     {"hookDropSeq", "hookDrops"},
		"hookdrop.go:makeHookDropRoom": {"hookDrops"},
		"hookdrop.go:hookDropText":     {"hookDropTextOf", "hookDrops"},
		"hookdrop.go:hookDropCheck":    {"hookDropTextOf", "hookDrops"},
		"frontdesk.go:team":            {"hookDropText"},
		"selftest.go:selfTest":         {"hookDropCheck"},
	}
	watched := []string{"hookDrops", "hookDropSeq", "hookDropText", "hookDropTextOf", "hookDropCheck"}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string][]string{}
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, file, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if id, ok := n.(*ast.Ident); ok && slices.Contains(watched, id.Name) {
					site := file + ":" + fn.Name.Name
					if !slices.Contains(found[site], id.Name) {
						found[site] = append(found[site], id.Name)
					}
				}
				return true
			})
		}
	}
	for site := range found {
		slices.Sort(found[site])
	}
	if !maps.EqualFunc(found, readers, slices.Equal) {
		t.Errorf("the counts are read by %v, want only %v", found, readers)
	}

	// The team, and who the office pairs with each desk, as with no counts.
	d, keys, sockets := keyedOffice(t)
	managerOn(d)
	work := filepath.Join(filepath.Dir(sockets["aaa111"]), "wt-aaa111")
	if got := hookAs(t, d, keys["aaa111"], tmuxTabOn(sockets["aaa111"]), "SessionStart", "s-ann", work); got != http.StatusNoContent {
		t.Fatalf("Ann's own event: %d", got)
	}
	// The team's rows, but for the counts' own words and the clock's.
	team := func() []map[string]any {
		answer := serve(t, d, call{method: "GET", target: "/setup/gm/team", host: "127.0.0.1:7710", from: thisComputer})
		var got struct {
			Team []map[string]any `json:"team"`
		}
		if answer.Code != http.StatusOK || json.Unmarshal(answer.Body.Bytes(), &got) != nil || len(got.Team) == 0 {
			t.Fatalf("the team: %d %s", answer.Code, answer.Body.String())
		}
		for _, row := range got.Team {
			delete(row, "hookDropped")
			delete(row, "idleFor")
		}
		return got.Team
	}
	before, live := team(), d.frontDeskLive()
	for _, reason := range []string{dropRefused, dropKeyRefused, dropSendFailed} {
		d.mu.Lock()
		if d.hookDrops == nil {
			d.hookDrops = map[string]map[string]*hookDropCount{}
		}
		if d.hookDrops["aaa111"] == nil {
			d.hookDrops["aaa111"] = map[string]*hookDropCount{}
		}
		d.hookDrops["aaa111"][reason] = &hookDropCount{count: hookDropMost, agent: "claude", tabKind: "tmux", at: time.Now()}
		d.mu.Unlock()
	}
	if text, _ := teamDropText(t, d, "aaa111"); text == "" {
		t.Fatal("Ann's counts aren't shown")
	}
	if after := team(); !reflect.DeepEqual(after, before) {
		t.Errorf("the team changed with Ann's counts:\n%v\n%v", before, after)
	}
	if got := d.frontDeskLive(); !reflect.DeepEqual(got, live) {
		t.Errorf("the live sessions changed with Ann's counts: %+v, was %+v", got, live)
	}
	if c := d.hookDropCheck(); c == nil || c.Status != checkInfo {
		t.Errorf("the self-test's line is more than a note: %+v", c)
	}
}
