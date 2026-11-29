package desktop

import (
	"net/http"
	"os"
	"runtime"
	"testing"
)

// A process tree as ps shows it: pid → parent, tty and program.
type fakeTree map[int]struct {
	parent       int
	tty, program string
}

func (f fakeTree) process(pid int) (int, string, string, bool) {
	p, ok := f[pid]
	return p.parent, p.tty, p.program, ok
}

// On a Mac, the hook names Terminal, iTerm2, Ghostty and other: tabs by its tty, as report.sh does.
func TestTheHookNamesAMacTerminalsTabAsReportSh(t *testing.T) {
	// The hook (99) runs under claude (50), in a shell (40) on ttys003, in a login (30), under Terminal (20).
	inTerminal := fakeTree{
		99: {50, "??", "/usr/bin/sh"},
		50: {40, "ttys003", "claude"},
		40: {30, "ttys003", "-zsh"},
		30: {20, "ttys003", "login"},
		20: {1, "??", "/System/Applications/Utilities/Terminal.app/Contents/MacOS/Terminal"},
	}
	elsewhere := fakeTree{99: {50, "??", "sh"}, 50: {40, "ttys007", "claude"}, 40: {1, "??", "/Applications/Other.app/Contents/MacOS/Other"}}
	noTTY := fakeTree{99: {50, "??", "sh"}, 50: {1, "??", "claude"}}
	event := []byte(`{"hook_event_name":"Stop","session_id":"abc-123"}`)
	for _, c := range []struct {
		name  string
		agent Agent
		env   map[string]string
		tree  fakeTree
		tab   string
		send  bool
	}{
		{"Terminal", Claude, map[string]string{"TERM_PROGRAM": "Apple_Terminal"}, inTerminal, "tty:/dev/ttys003", true},
		{"Terminal, its variable dropped", Claude, nil, inTerminal, "tty:/dev/ttys003", true},
		{"iTerm2", Claude, map[string]string{"TERM_PROGRAM": "iTerm.app", "ITERM_SESSION_ID": "w0t1p0:AB12-CD34"}, elsewhere, "iterm:AB12-CD34", true},
		{"iTerm2, a session id of another shape", Claude, map[string]string{"ITERM_SESSION_ID": "w0t1p0:AB\r\nX-Other: 1"}, elsewhere, "other:/dev/ttys007", true},
		{"Ghostty", Gemini, map[string]string{"TERM_PROGRAM": "ghostty"}, elsewhere, "ghostty:/dev/ttys007", true},
		{"another terminal", Claude, map[string]string{"TERM_PROGRAM": "vscode"}, elsewhere, "other:/dev/ttys007", true},
		{"no TERM_PROGRAM, no Terminal up the tree", Claude, nil, elsewhere, "other:/dev/ttys007", true},
		{"tmux inside Terminal, tmux first", Claude, map[string]string{"TERM_PROGRAM": "Apple_Terminal", "TMUX_PANE": "%3", "TMUX": "/tmp/tmux-501/default,123,0"}, inTerminal, "tmux:%3@/tmp/tmux-501/default", true},
		{"tmux with no socket", Claude, map[string]string{"TMUX_PANE": "%3"}, inTerminal, "other:/dev/ttys003", true},
		{"tmux, a pane of another shape", Claude, map[string]string{"TMUX_PANE": "%3\nX", "TMUX": "/tmp/s,1,0"}, inTerminal, "other:/dev/ttys003", true},
		{"WezTerm", Claude, map[string]string{"WEZTERM_PANE": "4", "WEZTERM_UNIX_SOCKET": "/tmp/wez"}, elsewhere, "wezterm:4@/tmp/wez", true},
		{"kitty", Claude, map[string]string{"KITTY_WINDOW_ID": "2", "KITTY_LISTEN_ON": "unix:/tmp/kitty"}, elsewhere, "kitty:2@unix:/tmp/kitty", true},
		{"kitty, a socket with a line break", Claude, map[string]string{"KITTY_WINDOW_ID": "2", "KITTY_LISTEN_ON": "unix:/tmp/k\n"}, elsewhere, "other:/dev/ttys007", true},
		{"the launcher's session, first", Claude, map[string]string{"SMOLCORP_SESSION": "s1", "TERM_PROGRAM": "Apple_Terminal"}, inTerminal, "launcher:s1", true},
		{"no tty: nothing sent", Claude, nil, noTTY, "", false},
		{"no tty, headless", Claude, map[string]string{"SMOLCORP_HEADLESS": "1"}, noTTY, "headless:abc-123", true},
		{"no tty, Gemini says headless: nothing sent", Gemini, map[string]string{"SMOLCORP_HEADLESS": "1"}, noTTY, "", false},
		{"no tty, OpenCode: found by its folder", OpenCode, nil, noTTY, "", true},
		{"Codex: found by its folder", Codex, map[string]string{"TERM_PROGRAM": "Apple_Terminal"}, inTerminal, "", true},
		{"Codex with a stale SMOLCORP_SESSION: found by its folder", Codex, map[string]string{"SMOLCORP_SESSION": "other-desk"}, inTerminal, "", true},
	} {
		env := func(name string) string { return c.env[name] }
		tab, _, send := macHookTab(c.agent, event, env, c.tree.process, 99)
		if tab != c.tab || send != c.send {
			t.Errorf("%s: tab %q, send %v; want %q, %v", c.name, tab, send, c.tab, c.send)
		}
	}
	if _, tty, _ := macHookTab(Claude, event, func(string) string { return "" }, inTerminal.process, 99); tty != "/dev/ttys003" {
		t.Errorf("the tty is %q", tty)
	}
}

// ps itself, as the hook reads this test's own process: its parent, its tty (?? for none) and its program.
func TestPsReadsAProcess(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("the Mac's ps")
	}
	parent, tty, program, ok := psProcess(os.Getpid())
	if !ok || parent != os.Getppid() || tty == "" || program == "" {
		t.Fatalf("ps read %d %q %q %v", parent, tty, program, ok)
	}
}

// The macOS 27 case (FXHOOKTTY27): ps can't run in a desk's sandbox, so the hook finds no tty. A desk Smolcorp
// started, with a hook key of its own, is still named by its tmux pane, with no ps at all; any other session, or a
// desk's whose variables are of another shape, is named as before: with no tty, nothing is sent.
func TestADesksHookNamesItsTmuxTabWithNoPs(t *testing.T) {
	calls := 0
	noPs := func(int) (int, string, string, bool) { calls++; return 0, "", "", false }
	event := []byte(`{"hook_event_name":"SessionStart","session_id":"abc-123"}`)
	desk := map[string]string{hookKeyEnvironment: "hook-fake", "TMUX": "/tmp/smolcorp-tmux/hire-h1,123,0", "TMUX_PANE": "%1"}
	with := func(changes ...string) func(string) string {
		env := map[string]string{}
		for name, value := range desk {
			env[name] = value
		}
		for i := 0; i+1 < len(changes); i += 2 {
			env[changes[i]] = changes[i+1]
		}
		return func(name string) string { return env[name] }
	}
	const deskTab = "tmux:%1@/tmp/smolcorp-tmux/hire-h1"

	for _, agent := range []Agent{Claude, Gemini, OpenCode} {
		calls = 0
		if tab, tty, send := macHookTab(agent, event, with(), noPs, 99); tab != deskTab || tty != "" || !send || calls != 0 {
			t.Errorf("%s, a desk's hook: tab %q, tty %q, send %v, ps called %d times", agent, tab, tty, send, calls)
		}
	}

	// As before: ps is tried, fails, and nothing is sent.
	for _, c := range []struct {
		name string
		env  func(string) string
	}{
		{"no desk key (the owner's session, a GM started by hand)", with(hookKeyEnvironment, "")},
		{"a blank desk key", with(hookKeyEnvironment, " \t")},
		{"a pane of another shape", with("TMUX_PANE", "%x")},
		{"no pane", with("TMUX_PANE", "")},
		{"a pane with a line break", with("TMUX_PANE", "%1\nX-Other: 1")},
		{"no TMUX", with("TMUX", "")},
		{"no socket before the comma", with("TMUX", ",123,0")},
		{"a socket with a control character", with("TMUX", "/tmp/s\x01,123,0")},
		{"a socket with a line break", with("TMUX", "/tmp/s\r\nX-AgentDeck-Tab: tmux:%2@/tmp/b,123,0")},
	} {
		calls = 0
		if tab, tty, send := macHookTab(Claude, event, c.env, noPs, 99); tab != "" || tty != "" || send || calls == 0 {
			t.Errorf("%s: tab %q, tty %q, send %v, ps called %d times", c.name, tab, tty, send, calls)
		}
	}
	// The others as before, a desk key or not: the launcher's session first, Codex by its folder, a headless run by
	// its session ID.
	for _, c := range []struct {
		name  string
		agent Agent
		env   func(string) string
		tab   string
	}{
		{"the launcher's session", Claude, with("SMOLCORP_SESSION", "s1"), "launcher:s1"},
		{"Codex", Codex, with(), ""},
		{"a headless run", Claude, with("SMOLCORP_HEADLESS", "1"), "headless:abc-123"},
	} {
		if tab, _, send := macHookTab(c.agent, event, c.env, noPs, 99); tab != c.tab || !send {
			t.Errorf("%s: tab %q, send %v; want %q", c.name, tab, send, c.tab)
		}
	}

	// Where ps runs (macOS 26), a desk is still its tmux tab; a session without a desk key still has its tty.
	inTmux := fakeTree{99: {50, "??", "sh"}, 50: {40, "ttys003", "claude"}, 40: {1, "??", "tmux"}}
	if tab, _, send := macHookTab(Claude, event, with(), inTmux.process, 99); tab != deskTab || !send {
		t.Errorf("a desk where ps runs: tab %q, send %v", tab, send)
	}
	if tab, tty, send := macHookTab(Claude, event, with(hookKeyEnvironment, ""), inTmux.process, 99); tab != deskTab || tty != "/dev/ttys003" || !send {
		t.Errorf("no desk key where ps runs: tab %q, tty %q, send %v", tab, tty, send)
	}
}

// Through the core: an event a desk's hook names with no ps, so with no X-AgentDeck-TTY (hookAs sends none), lands
// as its own, and its hire is heard from. Its key on another desk's tab is refused, and a made-up key is no key.
func TestADesksEventWithNoTTYIsHeardFromAsItsOwn(t *testing.T) {
	d, keys, sockets := keyedOffice(t)
	failingPs := func(int) (int, string, string, bool) { return 0, "", "", false }
	tabOf := func(key, socket string) string {
		env := map[string]string{hookKeyEnvironment: key, "TMUX": socket + ",123,0", "TMUX_PANE": "%1"}
		tab, tty, send := macHookTab(Claude, nil, func(name string) string { return env[name] }, failingPs, 99)
		if !send || tty != "" {
			t.Fatalf("not sent with no ps: %q %q %v", tab, tty, send)
		}
		return tab
	}
	hire := func(id string) Hire {
		for _, h := range readRegistry(registryPath(), false).hires {
			if h.ID == id {
				return h
			}
		}
		t.Fatalf("no hire %s", id)
		return Hire{}
	}
	ann, bea := hire("aaa111"), hire("bbb222")
	annWork, beaWork := ann.storedPlace(), bea.storedPlace()
	// Hired just now, as a real start keeps it (RT126HOOKTTY27 N1): "heard from" counts sessions since then only.
	ann.Started = nowMillis()

	if d.hireHeardFrom(ann) {
		t.Fatal("Ann heard from before any event")
	}
	annTab := tabOf(keys["aaa111"], sockets["aaa111"])
	if annTab != tmuxTabOn(sockets["aaa111"]) {
		t.Fatalf("Ann's tab: %q", annTab)
	}
	if got := hookAs(t, d, keys["aaa111"], annTab, "SessionStart", "s-ann", annWork); got != http.StatusNoContent {
		t.Fatalf("Ann's own event: %d", got)
	}
	if !d.hireHeardFrom(ann) {
		t.Error("Ann's event came in, but she isn't heard from")
	}
	// Hired again a minute after that event: the event is from before, so not heard from.
	later := ann
	later.Started = nowMillis() + 60_000
	if d.hireHeardFrom(later) {
		t.Error("Ann's start a minute after her event, and still heard from")
	}
	if s := d.sessions.Get("s-ann"); s == nil || s.Tab != annTab {
		t.Errorf("Ann's session: %+v", s)
	}

	// Ann's key, with Bea's tmux tab: refused, and Bea isn't heard from.
	if got := hookAs(t, d, keys["aaa111"], tabOf(keys["aaa111"], sockets["bbb222"]), "SessionStart", "s-forged", beaWork); got != http.StatusForbidden || d.sessions.Get("s-forged") != nil {
		t.Errorf("Ann's key on Bea's tab: %d", got)
	}
	if d.hireHeardFrom(bea) {
		t.Error("Bea heard from by Ann's key")
	}
	// A made-up key, on Ann's tab: no key.
	if got := hookAs(t, d, "hook-made-up", tabOf("hook-made-up", sockets["aaa111"]), "SessionStart", "s-made-up", annWork); got != http.StatusUnauthorized {
		t.Errorf("a made-up key: %d", got)
	}
}
