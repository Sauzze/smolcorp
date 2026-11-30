package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// hookDropsOf is what the core counted of desk's dropped events, by reason.
func hookDropsOf(d *Deck, desk string) map[string]int {
	d.mu.Lock()
	defer d.mu.Unlock()
	counts := map[string]int{}
	for reason, c := range d.hookDrops[desk] {
		counts[reason] = c.count
	}
	return counts
}

// teamDropText is the hookDropped words on hire id's row of GET /setup/gm/team, as the page reads it.
func teamDropText(t *testing.T, d *Deck, id string) (string, bool) {
	t.Helper()
	answer := serve(t, d, call{method: "GET", target: "/setup/gm/team", host: "127.0.0.1:7710", from: thisComputer})
	var team struct {
		Team []map[string]any `json:"team"`
	}
	if answer.Code != http.StatusOK || json.Unmarshal(answer.Body.Bytes(), &team) != nil {
		t.Fatalf("the team: %d %s", answer.Code, answer.Body.String())
	}
	for _, row := range team.Team {
		if row["id"] == id {
			text, found := row["hookDropped"].(string)
			return text, found
		}
	}
	t.Fatalf("no row for %s", id)
	return "", false
}

// The hook, through a real connection to the core's router: each event it drops before sending it says why. A desk's
// hook, with its key, posts a note, counted for that desk alone and shown on its team row and in the self-test; any
// other hook writes one line to its stderr. An event it can send is still sent.
func TestTheHookSaysWhyItDroppedAnEvent(t *testing.T) {
	d, keys, sockets := keyedOffice(t)
	managerOn(d) // GET /setup/gm/team answers with the manager on
	server := httptest.NewServer(&router{deck: d})
	t.Cleanup(server.Close)
	address, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(address.Port())
	annWork := ""
	for _, h := range readRegistry(registryPath(), false).hires {
		if h.ID == "aaa111" {
			annWork = h.storedPlace()
		}
	}
	for _, name := range []string{hookRelayEnvironment, "SMOLCORP_HEADLESS", "CLAUDE_PROJECT_DIR", "GEMINI_PROJECT_DIR", "SMOLCORP_PARENT_FOLDER",
		"CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX", "CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		t.Setenv(name, "")
	}
	// Never the real app's key file: a test copy's support folder of its own, empty.
	t.Setenv(testSupportVariable, t.TempDir())
	t.Setenv(hookKeyEnvironment, keys["aaa111"])
	noTab := func(Agent, []byte) (string, string, bool) { return "", "", false }
	annTab := func(Agent, []byte) (string, string, bool) { return tmuxTabOn(sockets["aaa111"]), "", true }
	event := func(id string) []byte {
		return []byte(fmt.Sprintf(`{"hook_event_name":"SessionStart","session_id":%q,"cwd":%q}`, id, annWork))
	}
	run := func(tabOf func(Agent, []byte) (string, string, bool), id string) (string, string) {
		var stderr strings.Builder
		reason := runHook("claude", port, event(id), tabOf, &stderr)
		return reason, stderr.String()
	}

	// No tab to name (macOS 27's sandbox, where ps can't run): a note, no stderr.
	if reason, stderr := run(noTab, "s-none"); reason != dropNoTab || stderr != "" {
		t.Fatalf("no tab: %q, stderr %q", reason, stderr)
	}
	if got := hookDropsOf(d, "aaa111"); got[dropNoTab] != 1 || len(got) != 1 {
		t.Fatalf("Ann's drops: %v", got)
	}
	if text, _ := teamDropText(t, d, "aaa111"); text != "hook events dropped: 1 (no-tab, claude in none)" {
		t.Errorf("Ann's row: %q", text)
	}
	if text, found := teamDropText(t, d, "bbb222"); found {
		t.Errorf("Bea's row, who dropped nothing: %q", text)
	}
	if c := d.hookDropCheck(); c == nil || c.Status != checkInfo || c.Detail != "Desk aaa111: hook events dropped: 1 (no-tab, claude in none)." {
		t.Errorf("the self-test's line: %+v", c)
	}
	if d.sessions.Get("s-none") != nil {
		t.Error("a dropped event made a session")
	}

	// Asked to be headless, with no session id to believe.
	t.Setenv("SMOLCORP_HEADLESS", "1")
	if reason, _ := run(noTab, "s headless"); reason != dropHeadlessID {
		t.Errorf("a headless run with no id: %q", reason)
	}
	t.Setenv("SMOLCORP_HEADLESS", "")

	// A header Go's client wouldn't send: a line break in the folder the agent names.
	t.Setenv("CLAUDE_PROJECT_DIR", "/work\r\nX-AgentDeck-Tab: tmux:%9@/elsewhere")
	if reason, _ := run(annTab, "s-bad"); reason != dropBadHeader || d.sessions.Get("s-bad") != nil {
		t.Errorf("a bad header: %q, session %v", reason, d.sessions.Get("s-bad"))
	}
	t.Setenv("CLAUDE_PROJECT_DIR", "")
	if got := hookDropsOf(d, "aaa111"); got[dropNoTab] != 1 || got[dropHeadlessID] != 1 || got[dropBadHeader] != 1 {
		t.Errorf("Ann's drops: %v", got)
	}
	if text, _ := teamDropText(t, d, "aaa111"); text != "hook events dropped: 3: 1 (no-tab, claude in none), 1 (headless-id, claude in none), 1 (bad-header, claude in tmux)" {
		t.Errorf("Ann's row: %q", text)
	}

	// An event it can send is sent, as before, and is no drop.
	if reason, stderr := run(annTab, "s-ok"); reason != "" || stderr != "" || d.sessions.Get("s-ok") == nil {
		t.Errorf("Ann's own event: %q %q, session %v", reason, stderr, d.sessions.Get("s-ok"))
	}

	// No key at all (none from its start, no file): one line on stderr, nothing sent, nothing counted.
	t.Setenv(hookKeyEnvironment, "")
	if reason, stderr := run(annTab, "s-nokey"); reason != dropNoKey || stderr != "smolcorp hook: event dropped (no-key)\n" {
		t.Errorf("no key: %q, stderr %q", reason, stderr)
	}
	// The owner's sessions' key, from its file: its note would be refused, so stderr only.
	owner := t.TempDir()
	if err := os.WriteFile(filepath.Join(owner, "hook-key"), []byte(d.access.HookKey+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(testSupportVariable, owner)
	if reason, stderr := run(noTab, "s-owner"); reason != dropNoTab || stderr != "smolcorp hook: event dropped (no-tab)\n" {
		t.Errorf("the owner's key: %q, stderr %q", reason, stderr)
	}
	d.mu.Lock()
	desks := len(d.hookDrops)
	d.mu.Unlock()
	if got := hookDropsOf(d, "aaa111"); desks != 1 || len(got) != 3 || got[dropNoKey] != 0 {
		t.Errorf("counted beyond Ann's own notes: %d desks, Ann %v", desks, got)
	}
}

// The note's route, through the core's router: a desk's own key alone, counted for that desk alone; a word from its
// lists only, no body; the owner's sessions' key, any other key, a phone and a GET are refused, and count nothing.
func TestADroppedNoteCountsOnlyForItsOwnDesk(t *testing.T) {
	d, keys, _ := keyedOffice(t)
	note := func(from string, headers map[string]string, body string) int {
		all := map[string]string{hookDropReasonHeader: dropNoTab, "X-AgentDeck-Agent": "claude", hookDropTabHeader: "none"}
		for name, value := range headers {
			if value == "" {
				delete(all, name)
			} else {
				all[name] = value
			}
		}
		host := "127.0.0.1:7710"
		if from != thisComputer {
			host = deckOnWiFi
		}
		return serve(t, d, call{method: "POST", target: hookDroppedPath, host: host, from: from, headers: all, body: body, bare: true}).Code
	}
	ann := map[string]string{hookKeyHeader: keys["aaa111"]}
	with := func(extra map[string]string) map[string]string {
		all := map[string]string{hookKeyHeader: keys["aaa111"]}
		for name, value := range extra {
			all[name] = value
		}
		return all
	}
	if got := note(thisComputer, ann, ""); got != http.StatusNoContent {
		t.Fatalf("Ann's note: %d", got)
	}
	if got := note(thisComputer, map[string]string{hookKeyHeader: keys["bbb222"], hookDropReasonHeader: dropBadHeader}, ""); got != http.StatusNoContent {
		t.Fatalf("Bea's note: %d", got)
	}
	for name, c := range map[string]struct {
		from    string
		headers map[string]string
		body    string
		want    int
	}{
		"the owner's sessions' key": {thisComputer, map[string]string{hookKeyHeader: d.access.HookKey}, "", http.StatusForbidden},
		"a made-up key":             {thisComputer, map[string]string{hookKeyHeader: "hook-made-up"}, "", http.StatusUnauthorized},
		"no key":                    {thisComputer, map[string]string{}, "", http.StatusUnauthorized},
		"a tool's key":              {thisComputer, map[string]string{hookKeyHeader: d.access.SetupKey, setupKeyHeader: d.access.SetupKey}, "", http.StatusUnauthorized},
		"from a phone":              {aPhone, ann, "", http.StatusNotFound},
		"free text for a reason":    {thisComputer, with(map[string]string{hookDropReasonHeader: "ps said no"}), "", http.StatusBadRequest},
		"no reason":                 {thisComputer, with(map[string]string{hookDropReasonHeader: ""}), "", http.StatusBadRequest},
		"an agent not on the list":  {thisComputer, with(map[string]string{"X-AgentDeck-Agent": "bash"}), "", http.StatusBadRequest},
		"a whole tab":               {thisComputer, with(map[string]string{hookDropTabHeader: "tmux:%1@/elsewhere"}), "", http.StatusBadRequest},
		"an event in its body":      {thisComputer, ann, `{"session_id":"s1"}`, http.StatusBadRequest},
	} {
		if got := note(c.from, c.headers, c.body); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
	// A header twice, as a line break in a variable would make it.
	r := httptest.NewRequest(http.MethodPost, hookDroppedPath, nil)
	r.Host, r.RemoteAddr = "127.0.0.1:7710", thisComputer
	r.Header.Set(hookKeyHeader, keys["aaa111"])
	r.Header.Add(hookDropReasonHeader, dropNoTab)
	r.Header.Add(hookDropReasonHeader, dropNoKey)
	r.Header.Set("X-AgentDeck-Agent", "claude")
	r.Header.Set(hookDropTabHeader, "none")
	w := httptest.NewRecorder()
	(&router{deck: d}).ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Errorf("a reason twice: %d", w.Code)
	}
	// A GET is no note.
	get := serve(t, d, call{method: "GET", target: hookDroppedPath, host: "127.0.0.1:7710", from: thisComputer, headers: ann})
	if get.Code != http.StatusNotFound {
		t.Errorf("a GET: %d", get.Code)
	}
	if got := hookDropsOf(d, "aaa111"); len(got) != 1 || got[dropNoTab] != 1 {
		t.Errorf("Ann's drops: %v", got)
	}
	if got := hookDropsOf(d, "bbb222"); len(got) != 1 || got[dropBadHeader] != 1 {
		t.Errorf("Bea's drops: %v", got)
	}
	d.mu.Lock()
	desks := len(d.hookDrops)
	d.mu.Unlock()
	if desks != 2 {
		t.Errorf("%d desks counted, want Ann and Bea alone", desks)
	}

	// Capped: a count stops at hookDropMost, and no more than hookDropDesks desks are counted.
	for range hookDropMost + 5 {
		d.noteHookDrop("aaa111", dropNoTab, "claude", "none", everyDeskOpen)
	}
	if got := hookDropsOf(d, "aaa111")[dropNoTab]; got != hookDropMost {
		t.Errorf("Ann's count past the cap: %d", got)
	}
	for i := range hookDropDesks + 10 {
		d.noteHookDrop(fmt.Sprintf("desk%d", i), dropNoTab, "claude", "none", everyDeskOpen)
	}
	d.mu.Lock()
	desks = len(d.hookDrops)
	d.mu.Unlock()
	if desks != hookDropDesks {
		t.Errorf("%d desks counted, past the cap of %d", desks, hookDropDesks)
	}
}

// everyDeskOpen is noteHookDrop's open for a row whose desks are all still open.
func everyDeskOpen(string) bool { return true }

// The cap of desks counted frees its slots (RT126HOOK1261 O1): a new desk past it drops the counts of desks let go
// (no longer open in the registry), and with every desk still open, those of the one heard from longest ago.
func TestTheDeskCapMakesRoomForANewDesk(t *testing.T) {
	d, keys, _ := keyedOffice(t)
	note := func(desk string) int {
		headers := map[string]string{hookKeyHeader: keys[desk], hookDropReasonHeader: dropNoTab, "X-AgentDeck-Agent": "claude", hookDropTabHeader: "none"}
		return serve(t, d, call{method: "POST", target: hookDroppedPath, host: "127.0.0.1:7710", from: thisComputer, headers: headers, bare: true}).Code
	}
	counted := func() int {
		d.mu.Lock()
		defer d.mu.Unlock()
		return len(d.hookDrops)
	}
	if got := note("aaa111"); got != http.StatusNoContent {
		t.Fatalf("Ann's note: %d", got)
	}
	// Desks let go since their notes, up to the cap.
	for i := range hookDropDesks - 1 {
		d.noteHookDrop(fmt.Sprintf("gone%d", i), dropNoTab, "claude", "none", everyDeskOpen)
	}
	if got := counted(); got != hookDropDesks {
		t.Fatalf("%d desks counted, want the cap", got)
	}
	if got := note("bbb222"); got != http.StatusNoContent {
		t.Fatalf("Bea's note at the cap: %d", got)
	}
	if got := hookDropsOf(d, "bbb222"); got[dropNoTab] != 1 {
		t.Errorf("Bea's drops at the cap: %v", got)
	}
	if got := hookDropsOf(d, "aaa111"); got[dropNoTab] != 1 {
		t.Errorf("Ann, still open, lost her count: %v", got)
	}
	if got := counted(); got != 2 {
		t.Errorf("%d desks counted, want Ann and Bea alone: the desks let go stayed", got)
	}

	// Every desk open: the one heard from longest ago makes room, here Bea, as Ann has just been heard from again.
	for i := range hookDropDesks - 2 {
		d.noteHookDrop(fmt.Sprintf("open%d", i), dropNoTab, "claude", "none", everyDeskOpen)
	}
	d.noteHookDrop("aaa111", dropNoTab, "claude", "none", everyDeskOpen)
	d.noteHookDrop("late", dropNoTab, "claude", "none", everyDeskOpen)
	if got := counted(); got != hookDropDesks {
		t.Errorf("%d desks counted, want the cap", got)
	}
	if got := hookDropsOf(d, "late"); got[dropNoTab] != 1 {
		t.Errorf("the late desk's drops: %v", got)
	}
	if got := hookDropsOf(d, "bbb222"); len(got) != 0 {
		t.Errorf("Bea, heard from longest ago, kept her slot: %v", got)
	}
	if got := hookDropsOf(d, "aaa111"); got[dropNoTab] != 2 {
		t.Errorf("Ann, heard from last, lost her slot: %v", got)
	}
	if got := hookDropsOf(d, "open0"); got[dropNoTab] != 1 {
		t.Errorf("a desk heard from after Bea lost its slot: %v", got)
	}
}

// A headless run's agent is found up the process tree with no ps: the kernel's own answer, read in the hook's
// process (agentParent).
func TestAHeadlessRunsAgentIsFoundWithNoPs(t *testing.T) {
	parent, name, ok := agentParent(os.Getpid())
	if !ok || parent != os.Getppid() {
		t.Fatalf("this test's own parent: %d %q %v, want %d", parent, name, ok, os.Getppid())
	}
	if base := filepath.Base(os.Args[0]); !strings.HasPrefix(base, name) || name == "" {
		t.Errorf("this test's own name: %q, from %q", name, base)
	}
	if _, _, ok := agentParent(1 << 30); ok {
		t.Error("a pid no process has was read")
	}
	if pid := headlessAgentPID(); pid <= 1 {
		t.Errorf("the agent's pid is %d", pid)
	}
}
