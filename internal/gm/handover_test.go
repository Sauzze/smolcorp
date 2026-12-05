package gm

import (
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The GM's token by handover (handover.go), against a stand-in core on a socket of the test's own and a stand-in app:
// fake tokens only, and nothing is ever started.

const (
	fakeHandedToken = "fake-handed-token-0123456789-abcdefghijkl"
	fakeNewerToken  = "fake-newer-token-0123456789-abcdefghijklm"
	fakeStartID     = "fake-start-7"
)

// standInCore listens on a socket of the test's own and answers each line it's sent with answer's words, a line
// ending added (answer gives "" to close without one, and nil to say nothing at all). It returns the socket and the
// lines it was sent.
type standInCore struct {
	socket string
	mu     sync.Mutex
	lines  []string
}

func newStandInCore(t *testing.T, answer func(n int, line string) *string) *standInCore {
	t.Helper()
	// A socket's path is short: t.TempDir's may be too long for one.
	dir, err := os.MkdirTemp("", "gmh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	c := &standInCore{socket: filepath.Join(dir, "s")}
	listener, err := net.Listen("unix", c.socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			buf := make([]byte, 512)
			n, _ := conn.Read(buf)
			line := string(buf[:n])
			c.mu.Lock()
			c.lines = append(c.lines, line)
			count := len(c.lines)
			c.mu.Unlock()
			said := answer(count, line)
			if said == nil {
				// Says nothing, and keeps the connection open until the test ends.
				t.Cleanup(func() { conn.Close() })
				continue
			}
			if *said != "" {
				conn.Write([]byte(*said + "\n"))
			}
			conn.Close()
		}
	}()
	return c
}

func (c *standInCore) sent() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.lines)
}

func says(s string) *string { return &s }

// useCore puts the stand-in core where cmd/smolcorp puts the real one on a Mac.
func useCore(t *testing.T, core *standInCore) {
	t.Helper()
	saved := TokenFromCore
	TokenFromCore = func(port int, startID string) (string, error) { return AskCoreAt(core.socket, port, startID) }
	t.Cleanup(func() { TokenFromCore = saved })
}

// appPort is the port the stand-in app listens on: the one its environment names, where the token goes.
func appPort(app *fakeApp) string {
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(app.srv.URL, "http://"))
	return port
}

// tokensSent is each token the app was sent, in order, by its calls: not by the look after a 401 at which app answers
// (isGoApp's /setup/state, which sends none).
func tokensSent(app *fakeApp) []string {
	app.mu.Lock()
	defer app.mu.Unlock()
	var sent []string
	for _, r := range app.reqs {
		if r.Path != "/setup/state" {
			sent = append(sent, r.Header.Get(tokenHeader))
		}
	}
	return sent
}

// noToken fails the row if any output holds a token.
func noToken(t *testing.T, outputs ...string) {
	t.Helper()
	for _, out := range outputs {
		for _, token := range []string{fakeHandedToken, fakeNewerToken, fakeToken, fakeLoginToken} {
			if strings.Contains(out, token) {
				t.Errorf("a token was printed: %q", out)
			}
		}
	}
}

// On a Mac a GM with no token in its environment asks the core, by its marker, and sends the token in its header.
func TestOnAMacTheGMAsksTheCoreForItsTokenAndSendsItInItsHeader(t *testing.T) {
	core := newStandInCore(t, func(int, string) *string { return says(fakeHandedToken) })
	useCore(t, core)
	app := newFakeApp(t, serve(teamAnswer(t), 200))
	code, out, errOut := runGM(app.env(t, map[string]string{startEnv: fakeStartID}), "team")
	if code != exitOK {
		t.Fatalf("exit %d %q", code, errOut)
	}
	if sent := core.sent(); !slices.Equal(sent, []string{"gm " + appPort(app) + " " + fakeStartID + "\n"}) {
		t.Errorf("the core was sent %q", sent)
	}
	if sent := tokensSent(app); !slices.Equal(sent, []string{fakeHandedToken}) {
		t.Errorf("the app was sent %q", sent)
	}
	noToken(t, out, errOut)
	// No marker (a hired GM from before the update): the line names none, and the core walks the parents alone.
	if code, _, errOut := runGM(app.env(t, nil), "team"); code != exitOK || len(core.sent()) != 2 || core.sent()[1] != "gm "+appPort(app)+" \n" {
		t.Errorf("no marker: %d %q, sent %q", code, errOut, core.sent())
	}
	// A token in the environment (Linux, Windows, or a Mac GM from before the update) goes first: nothing is asked.
	if code, _, errOut := runGM(app.env(t, withToken()), "team"); code != exitOK || len(core.sent()) != 2 || tokensSent(app)[2] != fakeToken {
		t.Errorf("the environment's token: %d %q, asked %d times", code, errOut, len(core.sent()))
	}
}

// A token the core doesn't take (401: it restarted, or the token is from before the update) is asked for again once,
// and the call is made again once with the new one: never more.
func TestOnAMacATokenTheCoreDoesntTakeIsAskedForAgainOnce(t *testing.T) {
	core := newStandInCore(t, func(n int, _ string) *string {
		if n == 1 {
			return says(fakeHandedToken)
		}
		return says(fakeNewerToken)
	})
	useCore(t, core)
	app := newFakeApp(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(tokenHeader) != fakeNewerToken {
			serve([]byte(`{"error":"not the token"}`), http.StatusUnauthorized)(w, r)
			return
		}
		serve(teamAnswer(t), 200)(w, r)
	})
	code, out, errOut := runGM(app.env(t, nil), "team")
	if code != exitOK || len(core.sent()) != 2 || !slices.Equal(tokensSent(app), []string{fakeHandedToken, fakeNewerToken}) {
		t.Errorf("exit %d %q: asked %d times, sent %q", code, errOut, len(core.sent()), tokensSent(app))
	}
	noToken(t, out, errOut)
	// The cut-over: a token left in the environment from before the update is refused, and the handover takes over.
	before := len(tokensSent(app))
	code, out, errOut = runGM(app.env(t, withToken()), "team")
	if code != exitOK || !slices.Equal(tokensSent(app)[before:], []string{fakeToken, fakeNewerToken}) {
		t.Errorf("from the environment: exit %d %q, sent %q", code, errOut, tokensSent(app)[before:])
	}
	noToken(t, out, errOut)
	// An app that never takes it: one more ask and one more call, then the refusal is said, never with the token,
	// though the app's own words echo it.
	never := newFakeApp(t, func(w http.ResponseWriter, r *http.Request) {
		serve([]byte(`{"error":"not the token: `+r.Header.Get(tokenHeader)+`"}`), http.StatusUnauthorized)(w, r)
	})
	asked := len(core.sent())
	code, out, errOut = runGM(never.env(t, nil), "team")
	if code != exitApp || len(core.sent())-asked != 2 || len(tokensSent(never)) != 2 {
		t.Errorf("never taken: exit %d, asked %d, called %d", code, len(core.sent())-asked, len(tokensSent(never)))
	}
	noToken(t, out, errOut)
}

// A core without the handover says "update Smolcorp", a refusal is said in the core's words, and nothing hangs.
func TestOnAMacACoreWithoutTheHandoverSaysUpdateNeverHangs(t *testing.T) {
	saved := handoverWait
	handoverWait = 300 * time.Millisecond
	t.Cleanup(func() { handoverWait = saved })
	app := newFakeApp(t, serve(teamAnswer(t), 200))
	for name, c := range map[string]struct {
		answer func(int, string) *string
		want   string
	}{
		// An older core takes the line for a desk's start ticket it doesn't know (desktop's deskTicketUnknown).
		"an older core": {func(int, string) *string {
			return says(`{"error":"This desk's start ticket isn't Smolcorp's, or was used already: nothing was started. Hire again."}`)
		}, "update Smolcorp"},
		"an older core's long answer": {func(int, string) *string { return says("{" + strings.Repeat("x", 5000) + "}") }, "update Smolcorp"},
		"no answer":                   {func(int, string) *string { return says("") }, "If this goes on, update Smolcorp"},
		"silence":                     {func(int, string) *string { return nil }, "If this goes on, update Smolcorp"},
		"a refusal": {func(int, string) *string {
			return says("Refused: this program isn't running under the General Manager.")
		}, "isn't running under the General Manager"},
		// A word with no space is no reason (every refusal has one), and never said: it may be a short key.
		"a short word": {func(int, string) *string { return says("refused") }, "its answer isn't one"},
		// The core's own refusal: its words, without its "no: ".
		"the core's refusal": {func(int, string) *string {
			return says("no: this program wasn't started by the General Manager, so it isn't given its token.")
		}, "the General Manager's token: this program wasn't started by the General Manager"},
	} {
		useCore(t, newStandInCore(t, c.answer))
		began := time.Now()
		code, out, errOut := runGM(app.env(t, nil), "team")
		if code != exitApp || !strings.Contains(errOut, c.want) || time.Since(began) > 5*time.Second {
			t.Errorf("%s: exit %d %q after %v", name, code, errOut, time.Since(began))
		}
		noToken(t, out, errOut)
	}
	TokenFromCore = func(port int, _ string) (string, error) {
		return AskCoreAt(filepath.Join(t.TempDir(), "none"), port, "")
	}
	// Nothing on the socket, nothing on the port: Smolcorp isn't running.
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	_, nobody, _ := net.SplitHostPort(closed.Addr().String())
	if code, _, errOut := runGM(app.env(t, map[string]string{portEnv: nobody}), "team"); code != exitApp || !strings.Contains(errOut, "is it running?") {
		t.Errorf("no core: %d %q", code, errOut)
	}
	// Nothing on the socket, something on the port: a GM started by hand after Smolcorp started again (RTGMHANDR3 O-I).
	if code, _, errOut := runGM(app.env(t, nil), "team"); code != exitApp || strings.Contains(errOut, "is it running?") ||
		!strings.Contains(errOut, "log in again with smolcorp gm login") {
		t.Errorf("the port answers, the socket doesn't: %d %q", code, errOut)
	}
	if len(app.reqs) != 0 {
		t.Errorf("%d requests without a token", len(app.reqs))
	}
}

// `smolcorp mcp` asks once at its start, keeps the token for every call, and asks again only on "not the token".
func TestOnAMacSmolcorpMCPAsksForTheTokenOnceAtItsStart(t *testing.T) {
	handing := func(n int, _ string) *string {
		if n == 1 {
			return says(fakeHandedToken)
		}
		return says(fakeNewerToken)
	}
	calls := 0
	app := newFakeApp(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if calls == 3 && r.Header.Get(tokenHeader) == fakeHandedToken {
			serve([]byte(`{"error":"not the token"}`), http.StatusUnauthorized)(w, r)
			return
		}
		serve([]byte(`{"app":"Smolcorp","version":"1.26","api":2}`), 200)(w, r)
	})
	env := app.env(t, map[string]string{startEnv: fakeStartID})
	first := newStandInCore(t, handing)
	useCore(t, first)
	if got := session(t, env, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`); len(got) != 1 || !slices.Equal(first.sent(), []string{"gm " + appPort(app) + " " + fakeStartID + "\n"}) || len(app.reqs) != 0 {
		t.Fatalf("at its start, before any call: %v, sent %q, %d requests", got, first.sent(), len(app.reqs))
	}
	core := newStandInCore(t, handing)
	useCore(t, core)
	version := func(id string) string {
		return `{"jsonrpc":"2.0","id":` + id + `,"method":"tools/call","params":{"name":"version","arguments":{}}}`
	}
	got := session(t, env, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, version("2"), version("3"), version("4"), version("5"))
	if len(core.sent()) != 2 {
		t.Errorf("asked %d times for a start and four calls, one of them refused; want 2", len(core.sent()))
	}
	if want := []string{fakeHandedToken, fakeHandedToken, fakeHandedToken, fakeNewerToken, fakeNewerToken}; !slices.Equal(tokensSent(app), want) {
		t.Errorf("sent %q, want %q", tokensSent(app), want)
	}
	for _, answer := range got[1:] {
		if text, isErr := toolResult(t, answer); isErr {
			t.Errorf("a call failed: %q", text)
		} else {
			noToken(t, text)
		}
	}
	// A hire's mcp, and one with a token in its environment, ask nothing.
	asked := len(core.sent())
	session(t, app.env(t, map[string]string{hireKeyEnv: "fake-hire-key-89"}), `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	session(t, app.env(t, withToken()), `{"jsonrpc":"2.0","id":1,"method":"initialize"}`)
	if len(core.sent()) != asked {
		t.Errorf("a hire's or an environment's mcp asked the core")
	}
}

// allowingStart answers a GM's ask as a Mac's core with the handover does once the owner clicks Allow: the start's id,
// no key; with key, as an older one does.
func allowingStart(key string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.Write([]byte(`{"ticket":"fake-ticket","code":"` + fakeAskCode + `","where":"Smolcorp's Settings"}`))
			return
		}
		if key != "" {
			w.Write([]byte(`{"state":"allowed","key":"` + key + `"}`))
			return
		}
		w.Write([]byte(`{"state":"allowed","startID":"` + fakeStartID + `"}`))
	}
}

// allowingNoHandover answers a GM's ask as a Mac's core does once the owner clicks Allow, where it couldn't tell the
// login's process: no start id, no key, and why.
func allowingNoHandover(why string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodPost {
			w.Write([]byte(`{"ticket":"fake-ticket","code":"` + fakeAskCode + `","where":"Smolcorp's Settings"}`))
			return
		}
		w.Write([]byte(`{"state":"allowed","handover":"no","why":"` + why + `"}`))
	}
}

// On a Mac the login's GM gets its marker and never a token: not the app's (there is none), and not one this terminal
// had. An older app's answer, a key, starts nothing. A GM's environment, by its marker too, can't log in again.
func TestOnAMacLoginGivesTheGMOnlyItsMarker(t *testing.T) {
	start := stubStart(t)
	saved := TokenFromCore
	TokenFromCore = func(int, string) (string, error) { t.Error("the login asked the core"); return "", nil }
	t.Cleanup(func() { TokenFromCore = saved })
	t.Setenv(tokenEnv, fakeToken) // this terminal's, from somewhere: never the GM's
	t.Setenv(startEnv, "an-older-start")
	self, _ := os.Executable()
	app := newFakeApp(t, allowingStart(""))
	code, out, errOut := runGM(app.env(t, nil), "login", "--", self)
	if code != exitOK || start.calledTimes != 1 {
		t.Fatalf("exit %d %q, %v", code, errOut, start)
	}
	var given []string
	for _, entry := range start.env {
		if strings.HasPrefix(entry, "SMOLCORP_GM_") {
			given = append(given, entry)
		}
	}
	if !slices.Equal(given, []string{startEnv + "=" + fakeStartID}) {
		t.Errorf("the GM's environment has %q, want only its marker", given)
	}
	noToken(t, out, errOut)
	older := newFakeApp(t, allowingStart(fakeLoginToken))
	if code, out, errOut := runGM(older.env(t, nil), "login", "--", self); code != exitApp || !strings.Contains(errOut, "update Smolcorp") || start.calledTimes != 1 {
		t.Errorf("an older app: exit %d %q, started %d", code, errOut, start.calledTimes)
	} else {
		noToken(t, out, errOut)
	}
	// A current app that couldn't tell the login's process says why, and that's said, not "update Smolcorp".
	untold := newFakeApp(t, allowingNoHandover("Smolcorp couldn't tell which program asked, so it won't hand that General Manager its token."))
	if code, out, errOut := runGM(untold.env(t, nil), "login", "--", self); code != exitApp || !strings.Contains(errOut, "couldn't tell which program asked") ||
		strings.Contains(errOut, "update Smolcorp") || start.calledTimes != 1 {
		t.Errorf("a login its app couldn't tell: exit %d %q, started %d", code, errOut, start.calledTimes)
	} else {
		noToken(t, out, errOut)
	}
	none := newFakeApp(t, allowingStart(""))
	for _, words := range [][]string{{"login", "--", self}, {"login", "--tmux", "gm"}} {
		if code, _, errOut := runGM(none.env(t, map[string]string{startEnv: fakeStartID}), words...); code != exitUsage || !strings.Contains(errOut, "$"+startEnv+" is set already") {
			t.Errorf("%q in a GM: %d %q", words, code, errOut)
		}
	}
	if len(none.reqs) != 0 || start.calledTimes != 1 {
		t.Errorf("a GM's login asked or started: %d requests, started %d", len(none.reqs), start.calledTimes)
	}
}

// --tmux hands the login only its session and command: the login in the session asks, and gives the GM its marker
// alone, as above.
func TestOnAMacLoginInTmuxHandsOverNoKey(t *testing.T) {
	stubStart(t)
	saved, savedLogin := TokenFromCore, LoginInTmux
	TokenFromCore = func(int, string) (string, error) { return fakeHandedToken, nil }
	var handed [][]string
	LoginInTmux = func(session string, command []string, stdout, stderr io.Writer) int {
		handed = append(handed, append([]string{session}, command...))
		return 0
	}
	t.Cleanup(func() { TokenFromCore, LoginInTmux = saved, savedLogin })
	app := newFakeApp(t, allowingStart(""))
	if code, out, errOut := runGM(app.env(t, nil), "login", "--tmux", "gm", "--", "claude"); code != exitOK || len(handed) != 1 || !slices.Equal(handed[0], []string{"gm", "claude"}) {
		t.Errorf("exit %d %q, handed %q", code, errOut, handed)
	} else {
		noToken(t, out, errOut)
	}
	if len(app.reqs) != 0 {
		t.Errorf("the outer login asked the app: %d requests", len(app.reqs))
	}
}

// Linux and Windows (TokenFromCore unset): the token is the environment's alone, as before, and no core is asked.
func TestOnLinuxAndWindowsTheTokenIsStillTheEnvironments(t *testing.T) {
	saved := TokenFromCore
	TokenFromCore = nil
	t.Cleanup(func() { TokenFromCore = saved })
	app := newFakeApp(t, serve([]byte(`{"error":"not the token"}`), http.StatusUnauthorized))
	if code, _, _ := runGM(app.env(t, withToken()), "team"); code != exitApp || !slices.Equal(tokensSent(app), []string{fakeToken}) {
		t.Errorf("exit %d, sent %q: want the environment's token once, no retry", code, tokensSent(app))
	}
	if code, _, errOut := runGM(app.env(t, map[string]string{startEnv: fakeStartID}), "team"); code != exitApp || !strings.Contains(errOut, "no GM token") {
		t.Errorf("a marker alone: %d %q", code, errOut)
	}
	start := stubStart(t)
	self, _ := os.Executable()
	login := newFakeApp(t, allowing(fakeLoginToken, nil))
	if code, _, errOut := runGM(login.env(t, nil), "login", "--", self); code != exitOK {
		t.Fatalf("login: %d %q", code, errOut)
	}
	if !slices.Contains(start.env, tokenEnv+"="+fakeLoginToken) || slices.ContainsFunc(start.env, func(e string) bool { return strings.HasPrefix(e, startEnv+"=") }) {
		t.Errorf("the GM's environment lacks its token, or has a marker: %v", start)
	}
}

// RTGMHAND B1: the line names the port the token will go to, $SMOLCORP_PORT's, and the core refuses any port but its
// own. Whatever listens on a port a process under the GM names gets no token: the core's words are said, and nothing
// is sent there. A core serving that very port (a test copy's) hands it over.
func TestOnAMacTheLineNamesThePortTheTokenWillGoTo(t *testing.T) {
	coreOn := func(own string) *standInCore {
		return newStandInCore(t, func(_ int, line string) *string {
			if words := strings.Fields(line); len(words) >= 2 && words[0] == "gm" && words[1] == own {
				return says(fakeHandedToken)
			}
			return says("no: the ask doesn't name the port this Smolcorp serves, so no key is handed over.")
		})
	}
	listening := newFakeApp(t, serve(teamAnswer(t), 200))
	office := coreOn("7710")
	useCore(t, office)
	code, out, errOut := runGM(listening.env(t, map[string]string{startEnv: fakeStartID}), "team")
	if code != exitApp || !strings.Contains(errOut, "token: the ask doesn't name the port") || len(listening.reqs) != 0 {
		t.Errorf("aimed at port %s: exit %d %q, %d requests there", appPort(listening), code, errOut, len(listening.reqs))
	}
	if sent := office.sent(); !slices.Equal(sent, []string{"gm " + appPort(listening) + " " + fakeStartID + "\n"}) {
		t.Errorf("the core was sent %q", sent)
	}
	noToken(t, out, errOut)
	useCore(t, coreOn(appPort(listening)))
	if code, out, errOut := runGM(listening.env(t, nil), "team"); code != exitOK || !slices.Equal(tokensSent(listening), []string{fakeHandedToken}) {
		t.Errorf("the core serving that port: exit %d %q, sent %q", code, errOut, tokensSent(listening))
	} else {
		noToken(t, out, errOut)
	}
}

// RTGMHANDR2 N2: on a Mac a client holding the GM's token sends nothing on a connection whose other end the core
// doesn't hold (CoreHolds), and says why: `smolcorp gm`, and `smolcorp mcp`'s token, held since its start. Where the
// core holds it, the token goes as before. Without CoreHolds (Linux, Windows) nothing is checked.
func TestOnAMacTheTokenGoesOnlyOnAConnectionTheCoreHolds(t *testing.T) {
	core := newStandInCore(t, func(int, string) *string { return says(fakeHandedToken) })
	useCore(t, core)
	app := newFakeApp(t, serve(teamAnswer(t), 200))
	held := errors.New("fake: another program holds the other end")
	why, checked := held, 0
	saved := CoreHolds
	CoreHolds = func(net.Conn, string) error { checked++; return why }
	t.Cleanup(func() { CoreHolds = saved })
	env := app.env(t, map[string]string{startEnv: fakeStartID})
	refused := "nothing was sent to http://127.0.0.1:" + appPort(app) + ": " + held.Error()
	requests := func() int {
		app.mu.Lock()
		defer app.mu.Unlock()
		return len(app.reqs)
	}

	code, out, errOut := runGM(env, "team")
	if code == exitOK || checked == 0 || requests() != 0 || !strings.Contains(errOut, refused) {
		t.Errorf("smolcorp gm team, the connection not the core's: exit %d %q; checked %d times; the app was sent %d requests", code, errOut, checked, requests())
	}
	noToken(t, out, errOut)

	call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"version","arguments":{}}}`
	got := session(t, env, `{"jsonrpc":"2.0","id":1,"method":"initialize"}`, call)
	if text, isErr := toolResult(t, got[1]); !isErr || !strings.Contains(text, refused) || requests() != 0 {
		t.Errorf("smolcorp mcp's held token, the connection not the core's: error %v %q; the app was sent %d requests", isErr, text, requests())
	} else {
		noToken(t, text)
	}

	why = nil
	if code, _, errOut := runGM(env, "team"); code != exitOK || !slices.Equal(tokensSent(app), []string{fakeHandedToken}) {
		t.Errorf("the core's own connection: exit %d %q, sent %q", code, errOut, tokensSent(app))
	}
	CoreHolds, checked = nil, 0
	if code, _, errOut := runGM(env, "team"); code != exitOK || len(tokensSent(app)) != 2 {
		t.Errorf("no check here: exit %d %q, sent %q", code, errOut, tokensSent(app))
	}
}
