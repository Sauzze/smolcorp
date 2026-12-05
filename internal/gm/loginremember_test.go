package gm

import (
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
)

// "Remember this General Manager" (1.26.6), the login's side: what `smolcorp gm login` says of itself on its ask, as
// the core's claimsOf reads it (desktop/gmremember.go), and what it says when the core lets it in without a click.
// Against a stand-in for the app; nothing is started (stubStart).

// Made-up conversations, in a conversation's shape.
const (
	loginConversation = "3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b"
	otherConversation = "0c1d2e3f-4a5b-4c6d-8e7f-3f2a1b4c5d6e"
)

// askSent is the raw query of the one ask app was sent.
func askSent(t *testing.T, app *fakeApp) string {
	t.Helper()
	asks := app.callsTo(http.MethodPost, terminalAskPath)
	if len(asks) != 1 {
		t.Fatalf("%d asks", len(asks))
	}
	return asks[0].RawQuery
}

// loginAsks is the query `smolcorp gm login` words sends, with vars in its environment, the owner allowing it.
func loginAsks(t *testing.T, vars map[string]string, words ...string) string {
	t.Helper()
	app := newFakeApp(t, allowing(fakeLoginToken, nil))
	if code, _, errOut := runGM(app.env(t, vars), append([]string{"login"}, words...)...); code != exitOK {
		t.Fatalf("%q: exit %d %q", words, code, errOut)
	}
	return askSent(t, app)
}

// The exact query of each login: argv, one value per word of the command, in order; resume only when the command goes
// on with exactly one conversation, by the core's rule; configDir always, the login's own CLAUDE_CONFIG_DIR or empty;
// the folder as before. Nothing else.
func TestALoginSaysWhatItStartsOnItsAsk(t *testing.T) {
	stubStart(t)
	self, _ := os.Executable()
	here, _ := os.Getwd()
	ada := map[string]string{claudeConfigDirEnv: "/work/claude-ada"}
	sent := func(configDir, resume string, argv ...string) url.Values {
		q := url.Values{"kind": {AskGM}, "folder": {here}, "argv": append([]string{self}, argv...), "configDir": {configDir}}
		if resume != "" {
			q.Set("resume", resume)
		}
		return q
	}
	for _, row := range []struct {
		name  string
		vars  map[string]string
		words []string
		want  url.Values
	}{
		{"--resume <id>", nil, []string{"--resume", loginConversation, "--model", "opus"},
			sent("", loginConversation, "--resume", loginConversation, "--model", "opus")},
		{"-r <id>, CLAUDE_CONFIG_DIR set", ada, []string{"-r", loginConversation},
			sent("/work/claude-ada", loginConversation, "-r", loginConversation)},
		{"no resume", ada, []string{"--model", "opus"}, sent("/work/claude-ada", "", "--model", "opus")},
		{"two resumes", nil, []string{"--resume", loginConversation, "-r", otherConversation},
			sent("", "", "--resume", loginConversation, "-r", otherConversation)},
		{"the same one twice", nil, []string{"--resume", loginConversation, "--resume", loginConversation},
			sent("", "", "--resume", loginConversation, "--resume", loginConversation)},
		{"--continue beside it", nil, []string{"--resume", loginConversation, "--continue"},
			sent("", "", "--resume", loginConversation, "--continue")},
		{"--fork-session= beside it", nil, []string{"--resume", loginConversation, "--fork-session=true"},
			sent("", "", "--resume", loginConversation, "--fork-session=true")},
		{"--resume= beside it", nil, []string{"--resume", loginConversation, "--resume=" + otherConversation},
			sent("", "", "--resume", loginConversation, "--resume="+otherConversation)},
		{"--session-id beside it", nil, []string{"-r", loginConversation, "--session-id", otherConversation},
			sent("", "", "-r", loginConversation, "--session-id", otherConversation)},
		{"a cluster holding c", nil, []string{"-r", loginConversation, "-vc"}, sent("", "", "-r", loginConversation, "-vc")},
		{"an id out of shape", nil, []string{"--resume", "not-a-conversation"}, sent("", "", "--resume", "not-a-conversation")},
		{"--resume last, with no id", nil, []string{"--resume"}, sent("", "", "--resume")},
		{"words with a space, and empty", nil, []string{"--append-system-prompt", "be brief", "", "-r", loginConversation},
			sent("", loginConversation, "--append-system-prompt", "be brief", "", "-r", loginConversation)},
	} {
		got := loginAsks(t, row.vars, append([]string{"--", self}, row.words...)...)
		if got != row.want.Encode() {
			t.Errorf("%s: sent %s\nwant %s", row.name, got, row.want.Encode())
		}
	}
}

// Over any of the core's caps (64 words, 4096 bytes a word or a CLAUDE_CONFIG_DIR, 16 KiB in all), a login says
// nothing of itself: kind and folder only, as before, and the core gives a plain click. At the caps it still says it.
func TestALoginOverTheCapsSaysNothingOfItself(t *testing.T) {
	stubStart(t)
	self, _ := os.Executable()
	here, _ := os.Getwd()
	plain := url.Values{"kind": {AskGM}, "folder": {here}}.Encode()
	words := func(n int, word string) []string { return slices.Repeat([]string{word}, n) }
	long := strings.Repeat("x", claimArgMost)
	for _, row := range []struct {
		name    string
		vars    map[string]string
		command []string
		says    bool
	}{
		{"64 words", nil, append([]string{self}, words(63, "x")...), true},
		{"65 words", nil, append([]string{self}, words(64, "x")...), false},
		{"a word of 4096 bytes", nil, []string{self, long}, true},
		{"a word of 4097 bytes", nil, []string{self, long + "x"}, false},
		{"16 KiB in all", nil, []string{self, long, long, long, long[:claimArgMost-len(self)]}, true},
		{"16 KiB and a byte in all", nil, []string{self, long, long, long, long[:claimArgMost-len(self)+1]}, false},
		{"CLAUDE_CONFIG_DIR of 4097 bytes", map[string]string{claudeConfigDirEnv: "/" + long}, []string{self}, false},
		{"its bytes counted in all", map[string]string{claudeConfigDirEnv: "/"}, []string{self, long, long, long, long[:claimArgMost-len(self)]}, false},
		{"a resume id counted in all", nil, []string{self, "-r", loginConversation, long, long, long, long[:claimArgMost-len(self)-2-len(loginConversation)]}, false},
	} {
		got := loginAsks(t, row.vars, append([]string{"--"}, row.command...)...)
		if says := got != plain; says != row.says || !says && strings.Contains(got, "argv") {
			t.Errorf("%s: sent %.200s…, says of itself %v, want %v", row.name, got, says, row.says)
		}
	}
}

// A tool's ask (smolcorp demo, status and desks) says nothing of itself, whatever its environment holds.
func TestAToolsAskSaysNothingOfItself(t *testing.T) {
	app := newFakeApp(t, allowing(fakeLoginToken, nil))
	var said strings.Builder
	env := app.env(t, map[string]string{claudeConfigDirEnv: "/work/claude-ada"})
	if key, err := AskForKey(env, AskTool, "/work/wonder", &said); err != nil || key != fakeLoginToken {
		t.Fatalf("the tool's ask: %v", err)
	}
	if got, want := askSent(t, app), (url.Values{"kind": {AskTool}, "folder": {"/work/wonder"}}).Encode(); got != want {
		t.Errorf("sent %s, want %s", got, want)
	}
}

// --tmux hands the session the same command, and the login there, `gm login -- command…`, sends what the same login
// in this terminal sends: never --tmux nor the session's name.
func TestALoginInTmuxSaysWhatTheSameLoginHereSays(t *testing.T) {
	stubStart(t)
	self, _ := os.Executable()
	var handed []string
	saved := LoginInTmux
	LoginInTmux = func(_ string, command []string, _, _ io.Writer) int {
		handed = command
		return 0
	}
	t.Cleanup(func() { LoginInTmux = saved })
	command := []string{self, "--resume", loginConversation, "--model", "opus"}
	none := newFakeApp(t, allowing(fakeLoginToken, nil))
	if code, _, errOut := runGM(none.env(t, nil), append([]string{"login", "--tmux", "s", "--"}, command...)...); code != exitOK || len(none.reqs) != 0 {
		t.Fatalf("--tmux: exit %d %q, %d requests", code, errOut, len(none.reqs))
	}
	if !slices.Equal(handed, command) {
		t.Fatalf("the session was handed %q", handed)
	}
	inTmux := loginAsks(t, nil, append([]string{"--"}, handed...)...)
	if here := loginAsks(t, nil, append([]string{"--"}, command...)...); inTmux != here {
		t.Errorf("the login in tmux sent %s\nthe same login here %s", inTmux, here)
	}
	if query, _ := url.ParseQuery(inTmux); !slices.Equal(query["argv"], command) || query.Get("resume") != loginConversation {
		t.Errorf("the login in tmux sent %v", query)
	}
}

// When the core settles the ask by the General Manager it remembers ("remembered": true), the login says so, shows no
// code, and takes its key as after a click. Without it ("remembered" missing or false), the code and where to look,
// as before.
func TestARememberedLoginSaysSoAndShowsNoCode(t *testing.T) {
	start := stubStart(t)
	self, _ := os.Executable()
	for _, row := range []struct {
		name, remembered string
		toldSo           bool
	}{
		{"remembered", `,"remembered":true`, true},
		{"no remembered", ``, false},
		{"remembered false", `,"remembered":false`, false},
	} {
		start.calledTimes = 0
		app := newFakeApp(t, func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				w.Write([]byte(`{"ticket":"fake-ticket","code":"` + fakeAskCode + `","where":"Smolcorp's Settings"` + row.remembered + `}`))
				return
			}
			w.Write([]byte(`{"state":"allowed","key":"` + fakeLoginToken + `"}`))
		})
		code, out, errOut := runGM(app.env(t, nil), "login", "--", self, "-r", loginConversation)
		if code != exitOK || start.calledTimes != 1 || !slices.Contains(start.env, tokenEnv+"="+fakeLoginToken) {
			t.Errorf("%s: exit %d %q, %+v", row.name, code, errOut, start)
		}
		if strings.Contains(out+errOut, fakeLoginToken) {
			t.Errorf("%s: the token was printed", row.name)
		}
		said := strings.SplitAfterN(out, "\n", 2)[0]
		if row.toldSo {
			if said != "Smolcorp remembers this General Manager: let in without a click (Forget it in Setup).\n" ||
				strings.Contains(out, fakeAskCode) || strings.Contains(out, "Check that") || strings.Contains(out, "Smolcorp's Settings") {
				t.Errorf("%s: said %q", row.name, out)
			}
		} else if said != "Smolcorp asks you in Smolcorp's Settings.\n" || !strings.Contains(out, "Check that it shows this code: "+fakeAskCode) ||
			strings.Contains(out, "remembers") {
			t.Errorf("%s: said %q", row.name, out)
		}
	}
}

// A remembered login says Smolcorp remembers it only once the answer lets it in: on a Mac with the GM's start id, off
// a Mac with the key. One a Mac's core answers "no" (by hand switched off, or the token changed, before its process
// became the GM's root) says only why, and so does an older app's key on a Mac, which starts nothing: the grant may be
// gone already, and nothing was let in (RT1266R2 O-A1). A login let in by a click on a Mac says nothing of it, only the
// code to check, though its answer brings a start id too (RT1266R3 O1).
func TestARememberedLoginSaysSoOnlyOnceItsLetIn(t *testing.T) {
	start := stubStart(t)
	self, _ := os.Executable()
	saved := TokenFromCore
	t.Cleanup(func() { TokenFromCore = saved })
	const off = "Turn on Allow a General Manager started by hand in Smolcorp's Settings, Hires and roles, then run smolcorp gm login again."
	for _, row := range []struct {
		name, answer string
		mac          bool
		clicked      bool   // the core answers the ask without remembered: the owner clicks Allow
		given        string // what the GM starts with; "" when nothing starts
		says         string // what it says on stderr then
	}{
		{"a Mac, its start id", `{"state":"allowed","startID":"` + fakeStartID + `"}`, true, false, startEnv + "=" + fakeStartID, ""},
		{"off a Mac, the key", `{"state":"allowed","key":"` + fakeLoginToken + `"}`, false, false, tokenEnv + "=" + fakeLoginToken, ""},
		{"a Mac, the core's no", `{"state":"allowed","handover":"no","why":"` + off + `"}`, true, false, "", "smolcorp gm: " + off + "\n"},
		{"a Mac, an older app's key", `{"state":"allowed","key":"` + fakeLoginToken + `"}`, true, false, "", "update Smolcorp"},
		{"a Mac, a click", `{"state":"allowed","startID":"` + fakeStartID + `"}`, true, true, startEnv + "=" + fakeStartID, ""},
	} {
		TokenFromCore = nil
		if row.mac {
			TokenFromCore = func(int, string) (string, error) { t.Errorf("%s: the login asked the core", row.name); return "", nil }
		}
		start.calledTimes, start.env = 0, nil
		app := newFakeApp(t, func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.Method == http.MethodPost {
				remembered := `,"remembered":true`
				if row.clicked {
					remembered = ""
				}
				w.Write([]byte(`{"ticket":"fake-ticket","code":"` + fakeAskCode + `","where":"Smolcorp's Settings"` + remembered + `}`))
				return
			}
			w.Write([]byte(row.answer))
		})
		code, out, errOut := runGM(app.env(t, nil), "login", "--", self, "-r", loginConversation)
		noToken(t, out, errOut)
		if row.given != "" {
			if code != exitOK || start.calledTimes != 1 || !slices.Contains(start.env, row.given) {
				t.Errorf("%s: exit %d %q, %v", row.name, code, errOut, start)
			}
			if row.clicked {
				if !strings.HasPrefix(out, "Smolcorp asks you in Smolcorp's Settings.\n") ||
					!strings.Contains(out, "Check that it shows this code: "+fakeAskCode) || strings.Contains(out, "remembers") {
					t.Errorf("%s: said %q", row.name, out)
				}
				continue
			}
			if !strings.HasPrefix(out, "Smolcorp remembers this General Manager: let in without a click (Forget it in Setup).\n") ||
				strings.Count(out, "remembers") != 1 || strings.Contains(out, fakeAskCode) {
				t.Errorf("%s: said %q", row.name, out)
			}
			continue
		}
		if code != exitApp || start.calledTimes != 0 || !strings.Contains(errOut, row.says) {
			t.Errorf("%s: exit %d %q, started %d", row.name, code, errOut, start.calledTimes)
		}
		if out != "" || strings.Contains(errOut, "remembers") {
			t.Errorf("%s: said %q, then %q", row.name, out, errOut)
		}
	}
}

// The command a login starts, from its words after `gm login`, as whoever reads a login's words from the system must
// read them (LoginCommand): a leading --tmux and its session dropped, then one --; claude when nothing is left; a first
// word starting with "-" a usage error. All that follows the first -- is the command, a second -- in it included.
// runLogin starts that command, claims it, or hands it to tmux, and stops at the same usage errors, asking nothing.
func TestTheCommandALoginStartsIsLoginCommands(t *testing.T) {
	start := stubStart(t)
	p, _ := os.Executable()
	var handed []string
	saved := LoginInTmux
	LoginInTmux = func(_ string, command []string, _, _ io.Writer) int {
		handed = command
		return 0
	}
	t.Cleanup(func() { LoginInTmux = saved })
	id := loginConversation
	for _, row := range []struct {
		name        string
		words, want []string // want nil: a usage error
	}{
		{"nothing", nil, []string{"claude"}},
		{"--", []string{"--"}, []string{"claude"}},
		{"--tmux s --", []string{"--tmux", "s", "--"}, []string{"claude"}},
		{"no --", []string{p, "-r", id}, []string{p, "-r", id}},
		{"after --", []string{"--", p, "-r", id}, []string{p, "-r", id}},
		{"--tmux s --, then the command", []string{"--tmux", "s", "--", p, "-r", id}, []string{p, "-r", id}},
		{"--tmux s, no --", []string{"--tmux", "s", p}, []string{p}},
		{"a second -- is the command's", []string{p, "--x", "--", p, "--resume", id}, []string{p, "--x", "--", p, "--resume", id}},
		{"after a first -- too", []string{"--", p, "--x", "--", p, "--resume", id}, []string{p, "--x", "--", p, "--resume", id}},
		{"a first option", []string{"-r", id}, nil},
		{"a first option after --", []string{"--", "--model", "opus"}, nil},
		{"two --", []string{"--", "--", p}, nil},
		{"--tmux with no session", []string{"--tmux"}, nil},
		{"--tmux with an option for a session", []string{"--tmux", "--", p}, nil},
		{"--tmux with an empty session", []string{"--tmux", "", p}, nil},
		{"--tmux after --", []string{"--", "--tmux", "s", p}, nil},
	} {
		got, ok := LoginCommand(row.words)
		if ok != (row.want != nil) || !slices.Equal(got, row.want) {
			t.Errorf("%s: LoginCommand(%q) = %q, %v", row.name, row.words, got, ok)
		}
		if slices.Equal(row.want, []string{"claude"}) {
			continue // a bare login's claude is looked up on this computer's PATH: not here
		}
		app := newFakeApp(t, allowing(fakeLoginToken, nil))
		start.args, start.calledTimes, handed = nil, 0, nil
		code, _, errOut := runGM(app.env(t, nil), append([]string{"login"}, row.words...)...)
		switch {
		case row.want == nil:
			if code != exitUsage || len(app.reqs) != 0 || start.calledTimes != 0 || handed != nil {
				t.Errorf("%s: exit %d %q, %d requests, started %d, handed %q", row.name, code, errOut, len(app.reqs), start.calledTimes, handed)
			}
		case row.words[0] == "--tmux":
			if code != exitOK || !slices.Equal(handed, row.want) || len(app.reqs) != 0 {
				t.Errorf("%s: exit %d %q, handed %q", row.name, code, errOut, handed)
			}
		default:
			query, _ := url.ParseQuery(askSent(t, app))
			if code != exitOK || !slices.Equal(start.args, row.want) || !slices.Equal(query["argv"], row.want) {
				t.Errorf("%s: exit %d %q, started %q, claimed %q", row.name, code, errOut, start.args, query["argv"])
			}
		}
	}
	// What a bare login starts is the caller's own.
	bare, _ := LoginCommand(nil)
	bare[0] = "changed"
	if again, _ := LoginCommand(nil); !slices.Equal(again, []string{"claude"}) {
		t.Errorf("a bare login now starts %q", again)
	}
}
