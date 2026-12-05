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
	"testing"
	"time"
)

// A desk's other keys by handover (handover.go's kinds, DSGMKEYSENV §3): against the stand-in core of handover_test.go
// and a stand-in app, fake keys only, and nothing is ever started.

const (
	fakeHandedSendKey = "fake-handed-send-key-0123456789-abcdefgh"
	fakeNewerSendKey  = "fake-newer-send-key-0123456789-abcdefghij"
)

// fakeLongAPIKey is a fake API key longer than any token: 200 characters.
var fakeLongAPIKey = "fake-api-key-" + strings.Repeat("k", 187)

// useKeyCore puts the stand-in core where cmd/smolcorp puts the real one on a Mac, for every kind.
func useKeyCore(t *testing.T, core *standInCore) {
	t.Helper()
	saved := KeyFromCore
	KeyFromCore = func(port int, kind, startID string) (string, error) { return AskCore(core.socket, kind, port, startID) }
	t.Cleanup(func() { KeyFromCore = saved })
}

// hireKeysSent is each send key the app was sent, in order, by its calls.
func hireKeysSent(app *fakeApp) []string {
	app.mu.Lock()
	defer app.mu.Unlock()
	var sent []string
	for _, r := range app.reqs {
		if r.Path != "/setup/state" {
			sent = append(sent, r.Header.Get(hireHeader))
		}
	}
	return sent
}

// noKey fails the row if any output holds a key, a token or a send key.
func noKey(t *testing.T, outputs ...string) {
	t.Helper()
	noToken(t, outputs...)
	for _, out := range outputs {
		for _, key := range []string{fakeHandedSendKey, fakeNewerSendKey, fakeHireKey, fakeLongAPIKey} {
			if strings.Contains(out, key) {
				t.Errorf("a key was printed: %q", out)
			}
		}
	}
}

// L2: each kind goes on the wire as `<kind> <port> <startID>`; an API key may be longer than any other key; a hook never
// waits more than about a second; a kind this smolcorp doesn't know isn't asked for.
func TestADesksKeysAreAskedForByKindEachWithItsBound(t *testing.T) {
	core := newStandInCore(t, func(int, string) *string { return says(fakeHandedSendKey) })
	for _, kind := range []string{KindHire, KindHook, KindAPI} {
		if key, err := AskCore(core.socket, kind, 7710, fakeStartID); key != fakeHandedSendKey || err != nil {
			t.Errorf("%s: %q %v", kind, key, err)
		}
	}
	if key, err := AskCore(core.socket, KindHook, 7710, ""); key != fakeHandedSendKey || err != nil {
		t.Errorf("hook with no marker: %q %v", key, err)
	}
	want := []string{"hire 7710 " + fakeStartID + "\n", "hook 7710 " + fakeStartID + "\n", "api 7710 " + fakeStartID + "\n", "hook 7710 \n"}
	if sent := core.sent(); !slices.Equal(sent, want) {
		t.Errorf("the core was sent %q, want %q", sent, want)
	}
	if _, err := AskCore(core.socket, "token", 7710, fakeStartID); err == nil || len(core.sent()) != len(want) {
		t.Errorf("an unknown kind: %v, the core was sent %q", err, core.sent())
	}

	// The lengths: a 108-character key (an API key's usual length) passes every kind; a 200-character one only
	// api, and is never said in the refusal; a 513-character one none.
	for _, c := range []struct {
		key   string
		kinds map[string]bool
	}{
		{"fake-" + strings.Repeat("a", 103), map[string]bool{KindHire: true, KindHook: true, KindAPI: true}},
		{fakeLongAPIKey, map[string]bool{KindHire: false, KindHook: false, KindAPI: true}},
		{"fake-" + strings.Repeat("b", 508), map[string]bool{KindHire: false, KindHook: false, KindAPI: false}},
	} {
		long := newStandInCore(t, func(int, string) *string { return says(c.key) })
		for kind, ok := range c.kinds {
			key, err := AskCore(long.socket, kind, 7710, "")
			if ok != (err == nil) || ok && key != c.key {
				t.Errorf("%s, a %d-character key: taken %v (%v)", kind, len(c.key), err == nil, err)
			}
			if err != nil && strings.Contains(err.Error(), c.key[:40]) {
				t.Errorf("%s: the refusal says the key: %v", kind, err)
			}
		}
	}

	// A silent core: the hook gives up within about a second, while the others keep their wait.
	silent := newStandInCore(t, func(int, string) *string { return nil })
	began := time.Now()
	if _, err := AskCore(silent.socket, KindHook, 7710, fakeStartID); err == nil || !strings.Contains(err.Error(), "didn't answer the ask for this desk's hook key") {
		t.Errorf("a silent core, for the hook: %v", err)
	}
	if took := time.Since(began); took > 1800*time.Millisecond {
		t.Errorf("the hook waited %v for a silent core", took)
	}
	// A refusal is said in the core's words, an older core as "update Smolcorp", and no core as "is it running?".
	for _, c := range []struct{ answer, want string }{
		{"Refused: this program isn't running under that desk.", "didn't give this smolcorp this desk's API key: Refused: this program isn't running under that desk."},
		{`{"error":"This desk's start ticket isn't Smolcorp's"}`, "update Smolcorp"},
	} {
		refusing := newStandInCore(t, func(int, string) *string { return says(c.answer) })
		if _, err := AskCore(refusing.socket, KindAPI, 7710, ""); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%q: %v", c.answer, err)
		}
	}
	if _, err := AskCore("", KindHire, 7710, ""); err == nil || !strings.Contains(err.Error(), "to get this hire's send key: is it running?") {
		t.Errorf("no core: %v", err)
	}
}

// L3: a hire with its marker and no key asks the core for its send key and sends it in its header, never the GM's
// token; a key the app doesn't take is asked for once more and the call made once more; a key left in the environment
// from before the update goes first, and the handover takes over at its 401.
func TestOnAMacAHireAsksTheCoreForItsSendKey(t *testing.T) {
	core := newStandInCore(t, func(n int, _ string) *string {
		if n == 1 {
			return says(fakeHandedSendKey)
		}
		return says(fakeNewerSendKey)
	})
	useKeyCore(t, core)
	gmAsked := 0
	saved := TokenFromCore
	TokenFromCore = func(int, string) (string, error) { gmAsked++; return fakeHandedToken, nil }
	t.Cleanup(func() { TokenFromCore = saved })
	send := []string{"send", "gm", "--text", "Review done.", "--id", "h-001"}
	marker := map[string]string{hireStartEnv: fakeStartID}

	takes := func(keys ...string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if !slices.Contains(keys, r.Header.Get(hireHeader)) {
				serve([]byte(`{"error":"not the key: `+r.Header.Get(hireHeader)+`"}`), http.StatusUnauthorized)(w, r)
				return
			}
			serve(fixtureField(t, "send.json", "answer"), 200)(w, r)
		}
	}
	app := newFakeApp(t, takes(fakeHandedSendKey))
	code, out, errOut := runGM(app.env(t, marker), send...)
	if code != exitOK || !slices.Equal(core.sent(), []string{"hire " + appPort(app) + " " + fakeStartID + "\n"}) || !slices.Equal(hireKeysSent(app), []string{fakeHandedSendKey}) {
		t.Errorf("the marker alone: exit %d %q, asked %q, sent %q", code, errOut, core.sent(), hireKeysSent(app))
	}
	if h := app.reqs[0].Header; h.Get(tokenHeader) != "" || gmAsked != 0 {
		t.Errorf("a hire sent a GM token %q, or asked for one %d times", h.Get(tokenHeader), gmAsked)
	}
	noKey(t, out, errOut)

	// Not taken (401): one more ask, one more call, with the newer key.
	fresh := newStandInCore(t, func(n int, _ string) *string {
		if n == 1 {
			return says(fakeHandedSendKey)
		}
		return says(fakeNewerSendKey)
	})
	useKeyCore(t, fresh)
	app = newFakeApp(t, takes(fakeNewerSendKey))
	code, out, errOut = runGM(app.env(t, marker), send...)
	if code != exitOK || len(fresh.sent()) != 2 || !slices.Equal(hireKeysSent(app), []string{fakeHandedSendKey, fakeNewerSendKey}) {
		t.Errorf("a 401: exit %d %q: asked %d times, sent %q", code, errOut, len(fresh.sent()), hireKeysSent(app))
	}
	noKey(t, out, errOut)

	// The cut-over: a key in the environment from before goes first; at its 401 the handover takes over.
	app = newFakeApp(t, takes(fakeNewerSendKey))
	asked := len(fresh.sent())
	code, out, errOut = runGM(app.env(t, map[string]string{hireKeyEnv: fakeHireKey}), send...)
	if code != exitOK || len(fresh.sent())-asked != 1 || !slices.Equal(hireKeysSent(app), []string{fakeHireKey, fakeNewerSendKey}) {
		t.Errorf("from the environment: exit %d %q, asked %d, sent %q", code, errOut, len(fresh.sent())-asked, hireKeysSent(app))
	}
	noKey(t, out, errOut)

	// An app that never takes it: exactly two asks and two calls, then the refusal, never with a key though the
	// app's words echo it.
	never := newFakeApp(t, takes())
	asked = len(fresh.sent())
	code, out, errOut = runGM(never.env(t, marker), send...)
	if code != exitApp || len(fresh.sent())-asked != 2 || len(hireKeysSent(never)) != 2 {
		t.Errorf("never taken: exit %d %q, asked %d, called %d", code, errOut, len(fresh.sent())-asked, len(hireKeysSent(never)))
	}
	noKey(t, out, errOut)

	// A refusal from the core: said, and nothing is sent.
	refusing := newStandInCore(t, func(int, string) *string { return says("Refused: this program isn't running under a hire.") })
	useKeyCore(t, refusing)
	app = newFakeApp(t, takes(fakeHandedSendKey))
	if code, _, errOut := runGM(app.env(t, marker), send...); code != exitApp || !strings.Contains(errOut, "isn't running under a hire") || len(app.reqs) != 0 {
		t.Errorf("refused: exit %d %q, %d requests", code, errOut, len(app.reqs))
	}
}

// L6 (internal/gm's sites): the marker alone makes a hire, as the key does: no key asked for in the app's window (by
// itself or in tmux), no GM command, no status or desks, no GM token asked for at mcp's start; owner propose, a
// hire's, goes through with the handed key.
func TestOnAMacAHiresMarkerAloneMakesItAHire(t *testing.T) {
	core := newStandInCore(t, func(int, string) *string { return says(fakeHandedSendKey) })
	useKeyCore(t, core)
	gmAsked := 0
	saved, savedLogin := TokenFromCore, LoginInTmux
	TokenFromCore = func(int, string) (string, error) { gmAsked++; return fakeHandedToken, nil }
	LoginInTmux = func(string, []string, io.Writer, io.Writer) int { t.Error("a hire's login --tmux started"); return 0 }
	t.Cleanup(func() { TokenFromCore, LoginInTmux = saved, savedLogin })
	marker := map[string]string{hireStartEnv: fakeStartID}
	app := newFakeApp(t, serve(teamAnswer(t), 200))

	if _, err := AskForKey(app.env(t, marker), AskTool, "/w", io.Discard); err == nil || !strings.Contains(err.Error(), "a hire can't ask for a key") {
		t.Errorf("AskForKey: %v", err)
	}
	start := stubStart(t)
	self, _ := os.Executable()
	if code, _, errOut := runGM(app.env(t, marker), "login", "--", self); code != exitApp || !strings.Contains(errOut, "a hire can't ask for a key") || start.calledTimes != 0 {
		t.Errorf("login: %d %q, started %d", code, errOut, start.calledTimes)
	}
	if code, _, errOut := runGM(app.env(t, marker), "login", "--tmux", "s1"); code != exitApp || !strings.Contains(errOut, "a hire can't ask for a key") {
		t.Errorf("login --tmux: %d %q", code, errOut)
	}
	if code, _, errOut := runGM(app.env(t, marker), "team"); code != exitApp || !strings.Contains(errOut, "this command is for the GM") {
		t.Errorf("team: %d %q", code, errOut)
	}
	for _, cmd := range []string{"status", "desks"} {
		var out, errOut strings.Builder
		if code := runPeople(cmd, nil, app.env(t, marker), &out, &errOut); code != exitApp || !strings.Contains(errOut.String(), "not for a hire") {
			t.Errorf("%s: %d %q", cmd, code, errOut.String())
		}
	}
	env := app.env(t, marker)
	if err := serveMCP(env, strings.NewReader(""), io.Discard); err != nil {
		t.Errorf("mcp: %v", err)
	}
	if len(app.reqs) != 0 || gmAsked != 0 || len(core.sent()) != 0 {
		t.Errorf("a hire's refused commands: %d requests, the GM's token asked %d times, the core asked %q", len(app.reqs), gmAsked, core.sent())
	}

	owner, _ := ownerApp(t)
	code, out, errOut := runGM(owner.env(t, marker), "owner", "propose", "--kind", "look", "--project", "Docs", "--title", "New guide")
	if code != exitOK || len(owner.reqs) != 1 || owner.reqs[0].Header.Get(hireHeader) != fakeHandedSendKey || owner.reqs[0].Header.Get(tokenHeader) != "" {
		t.Errorf("owner propose with the marker: %d %q %q, %d requests", code, out, errOut, len(owner.reqs))
	}
	noKey(t, out, errOut)
}

// L8 (internal/gm's part): with no handover (Linux and Windows), a hire's key is its environment's as before: sent,
// with no ask and no retry; a marker alone gets no key and sends nothing, never the GM's token.
func TestOnLinuxAndWindowsAHiresKeyIsStillTheEnvironments(t *testing.T) {
	saved, savedToken := KeyFromCore, TokenFromCore
	KeyFromCore, TokenFromCore = nil, nil
	t.Cleanup(func() { KeyFromCore, TokenFromCore = saved, savedToken })
	send := []string{"send", "gm", "--text", "x"}
	app := newFakeApp(t, serve([]byte(`{"error":"not the key"}`), http.StatusUnauthorized))
	if code, _, _ := runGM(app.env(t, map[string]string{hireKeyEnv: fakeHireKey}), send...); code != exitApp || !slices.Equal(hireKeysSent(app), []string{fakeHireKey}) {
		t.Errorf("exit %d, sent %q: want the environment's key once, no retry", code, hireKeysSent(app))
	}
	ok := newFakeApp(t, serve(fixtureField(t, "send.json", "answer"), 200))
	code, out, errOut := runGM(ok.env(t, map[string]string{hireStartEnv: fakeStartID, tokenEnv: fakeToken}), send...)
	if code != exitApp || !strings.Contains(errOut, "no send key") || len(ok.reqs) != 0 {
		t.Errorf("a marker alone: %d %q, %d requests", code, errOut, len(ok.reqs))
	}
	noKey(t, out, errOut)
	var e *Error
	if _, err := NewSendClient(ok.env(t, map[string]string{hireStartEnv: fakeStartID})); !errors.As(err, &e) || e.Code != exitApp {
		t.Errorf("NewSendClient with a marker alone: %v", err)
	}
}

// RTGMHAND B1's stand-in, for a hire's send key: the line names the port the key will go to, and a core that acts as
// the real one (it serves 7710 and refuses any other port) hands nothing over for a listener's port. The hire's
// `smolcorp gm send` then says the core's words without its "no: ", and the listener gets no request. A core serving
// that port itself (a test copy's) hands the key over, and it is sent there.
func TestOnAMacAHiresLineNamesThePortItsKeyWillGoTo(t *testing.T) {
	coreOn := func(own string) *standInCore {
		return newStandInCore(t, func(_ int, line string) *string {
			if words := strings.Fields(line); len(words) >= 2 && words[0] == KindHire && words[1] == own {
				return says(fakeHandedSendKey)
			}
			return says("no: the ask doesn't name the port this Smolcorp serves, so no key is handed over.")
		})
	}
	send := []string{"send", "gm", "--text", "Review done.", "--id", "h-001"}
	marker := map[string]string{hireStartEnv: fakeStartID}
	listening := newFakeApp(t, serve(fixtureField(t, "send.json", "answer"), 200))
	office := coreOn("7710")
	useKeyCore(t, office)
	code, out, errOut := runGM(listening.env(t, marker), send...)
	if code != exitApp || !strings.Contains(errOut, "send key: the ask doesn't name the port") || len(listening.reqs) != 0 {
		t.Errorf("aimed at port %s: exit %d %q, %d requests there", appPort(listening), code, errOut, len(listening.reqs))
	}
	if sent := office.sent(); !slices.Equal(sent, []string{"hire " + appPort(listening) + " " + fakeStartID + "\n"}) {
		t.Errorf("the core was sent %q", sent)
	}
	noKey(t, out, errOut)
	useKeyCore(t, coreOn(appPort(listening)))
	if code, out, errOut := runGM(listening.env(t, marker), send...); code != exitOK || !slices.Equal(hireKeysSent(listening), []string{fakeHandedSendKey}) {
		t.Errorf("the core serving that port: exit %d %q, sent %q", code, errOut, hireKeysSent(listening))
	} else {
		noKey(t, out, errOut)
	}
}

// RTDESKKEYS O1: an answer with no space is never a reason (every refusal has one), so it is never said, whatever its
// length: one shorter than any key, or longer than the kind's, may still be a key.
func TestASpacelessAnswerIsNeverSaidWhateverItsLength(t *testing.T) {
	shaped := func(n int) string { return "fake-" + strings.Repeat("Q", n-5) }
	for kind, k := range handoverKinds {
		for _, answer := range []string{"Q", shaped(20), shaped(KeyShortest - 1), shaped(k.longest + 1)} {
			core := newStandInCore(t, func(int, string) *string { return says(answer) })
			key, err := AskCore(core.socket, kind, 7710, fakeStartID)
			want := appName + " didn't give this smolcorp " + k.what + ": its answer isn't one."
			if key != "" || err == nil || err.Error() != want {
				t.Errorf("%s, a %d-character answer with no space: a key %v, %v", kind, len(answer), key != "", err)
			}
		}
		// KeyShortest characters is a key.
		core := newStandInCore(t, func(int, string) *string { return says(shaped(KeyShortest)) })
		if key, err := AskCore(core.socket, kind, 7710, fakeStartID); key != shaped(KeyShortest) || err != nil {
			t.Errorf("%s, a %d-character key: %v", kind, KeyShortest, err)
		}
	}
}

// RTGMHANDR2 N2, for a hire's send key: on a Mac a hire sends its key only on a connection whose other end the core
// holds (CoreHolds), and says why it sent nothing. Where the core holds it, the key goes as before. Without CoreHolds
// (Linux, Windows) nothing is checked.
func TestOnAMacAHiresSendKeyGoesOnlyOnAConnectionTheCoreHolds(t *testing.T) {
	useKeyCore(t, newStandInCore(t, func(int, string) *string { return says(fakeHandedSendKey) }))
	app := newFakeApp(t, serve(fixtureField(t, "send.json", "answer"), 200))
	held := errors.New("fake: another program holds the other end")
	why, checked := held, 0
	saved := CoreHolds
	CoreHolds = func(net.Conn, string) error { checked++; return why }
	t.Cleanup(func() { CoreHolds = saved })
	env := app.env(t, map[string]string{hireStartEnv: fakeStartID})
	send := []string{"send", "gm", "--text", "Review done.", "--id", "h-001"}
	refused := "nothing was sent to http://127.0.0.1:" + appPort(app) + ": " + held.Error()

	code, out, errOut := runGM(env, send...)
	if code == exitOK || checked == 0 || len(app.reqs) != 0 || !strings.Contains(errOut, refused) {
		t.Errorf("smolcorp gm send, the connection not the core's: exit %d %q; checked %d times; the app was sent %d requests", code, errOut, checked, len(app.reqs))
	}
	noKey(t, out, errOut)

	why = nil
	if code, out, errOut := runGM(env, send...); code != exitOK || !slices.Equal(hireKeysSent(app), []string{fakeHandedSendKey}) {
		t.Errorf("the core's own connection: exit %d %q, sent %q", code, errOut, hireKeysSent(app))
	} else {
		noKey(t, out, errOut)
	}
	CoreHolds, checked = nil, 0
	if code, _, errOut := runGM(env, send...); code != exitOK || len(hireKeysSent(app)) != 2 {
		t.Errorf("no check here: exit %d %q, sent %q", code, errOut, hireKeysSent(app))
	}
}

// RTGMHANDR3 O-I, for a desk's keys: when Smolcorp answers on its port but not on its own socket, the General Manager
// is told to log in again, and each desk's kind its own next step, never the GM's login: a hire's next start gets a
// new key, a hook's events are dropped until its desk starts again, the API key's desk tries again, then its next start
// reaches Smolcorp (RT1266R1 O-C).
// With nothing on the port either, each says Smolcorp may not be running, as before. No message holds a key.
func TestADesksAskSaysItsOwnNextStepWhenOnlyThePortAnswers(t *testing.T) {
	answering, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer answering.Close()
	go func() {
		for {
			conn, err := answering.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	closed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed.Close()
	port, nobody := answering.Addr().(*net.TCPAddr).Port, closed.Addr().(*net.TCPAddr).Port
	none := filepath.Join(t.TempDir(), "none")
	for kind, next := range map[string]string{
		KindGM:   "log in again with smolcorp gm login",
		KindHire: "the hire's next start gets a new key",
		KindHook: "its events are dropped",
		KindAPI:  "try again; if it still can't reach Smolcorp, fire this hire and hire it again.",
	} {
		key, err := AskCore(none, kind, port, fakeStartID)
		if key != "" || err == nil || !strings.Contains(err.Error(), next) || strings.Contains(err.Error(), "is it running?") ||
			kind != KindGM && (strings.Contains(err.Error(), "log in") || strings.Contains(err.Error(), "gm login") ||
				!strings.Contains(err.Error(), "can't hand over "+handoverKinds[kind].what)) {
			t.Errorf("%s, the port answering, the socket silent: %v", kind, err)
		}
		if key, err := AskCore(none, kind, nobody, fakeStartID); key != "" || err == nil || !strings.Contains(err.Error(), "is it running?") {
			t.Errorf("%s, nothing on the port or the socket: %v", kind, err)
		}
	}

	// A hire's `smolcorp gm send`, its ask finding the socket silent while the app answers on the port: its own words,
	// nothing sent, no key said.
	app := newFakeApp(t, serve(fixtureField(t, "send.json", "answer"), 200))
	saved := KeyFromCore
	KeyFromCore = func(port int, kind, startID string) (string, error) { return AskCore(none, kind, port, startID) }
	t.Cleanup(func() { KeyFromCore = saved })
	code, out, errOut := runGM(app.env(t, map[string]string{hireStartEnv: fakeStartID}), "send", "gm", "--text", "Review done.", "--id", "h-001")
	if code == exitOK || !strings.Contains(errOut, "the hire's next start gets a new key") || strings.Contains(errOut, "log in") || len(app.reqs) != 0 {
		t.Errorf("smolcorp gm send, the socket silent: exit %d %q; the app was sent %d requests", code, errOut, len(app.reqs))
	}
	noKey(t, out, errOut)
}

// Each client that sends a key the core handed over names its kind to the core's check (CoreHolds), so the check's
// refusal says that caller's own next step: the GM's client the GM's, a hire's client a hire's.
func TestEachClientNamesItsKeysKindToTheCoresCheck(t *testing.T) {
	useCore(t, newStandInCore(t, func(int, string) *string { return says(fakeHandedToken) }))
	useKeyCore(t, newStandInCore(t, func(int, string) *string { return says(fakeHandedSendKey) }))
	app := newFakeApp(t, serve(teamAnswer(t), 200))
	var kinds []string
	saved := CoreHolds
	CoreHolds = func(_ net.Conn, kind string) error {
		kinds = append(kinds, kind)
		return errors.New("fake: not the core's, for " + kind)
	}
	t.Cleanup(func() { CoreHolds = saved })

	if code, out, errOut := runGM(app.env(t, nil), "team"); code == exitOK || !slices.Equal(slices.Compact(kinds), []string{KindGM}) ||
		!strings.Contains(errOut, "not the core's, for "+KindGM) {
		t.Errorf("the GM's smolcorp gm team: exit %d %q; checked for %q", code, errOut, kinds)
	} else {
		noKey(t, out, errOut)
	}
	kinds = nil
	if code, out, errOut := runGM(app.env(t, map[string]string{hireStartEnv: fakeStartID}), "send", "gm", "--text", "Review done.", "--id", "h-001"); code == exitOK ||
		!slices.Equal(slices.Compact(kinds), []string{KindHire}) || !strings.Contains(errOut, "not the core's, for "+KindHire) {
		t.Errorf("a hire's smolcorp gm send: exit %d %q; checked for %q", code, errOut, kinds)
	} else {
		noKey(t, out, errOut)
	}
	if len(app.reqs) != 0 {
		t.Errorf("the app was sent %d requests", len(app.reqs))
	}
}

// RTDESKKEYSR3 O3: a core started again where its socket's path is short listens at once, so a hire and a hook are
// told to try again first, and only then that the next start gets a new key; never that they can't reach Smolcorp
// until they start again.
func TestAHireAndAHookAreToldToTryAgainFirst(t *testing.T) {
	for kind, want := range map[string]string{
		KindHire: "If Smolcorp started again since this hire started, try again; if it still can't reach Smolcorp, the hire's next start gets a new key.",
		KindHook: "If Smolcorp started again since this desk started, try again; if its hook still can't reach Smolcorp, its events are dropped until the desk's next start, which gets a new key.",
	} {
		if got := DeskNextStep(kind); got != want {
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
	}
}

// RT1266R1 O-C: a desk on the API key is told to try again first too, as its Claude Code runs its helper again at its
// next ask, and only then to fire its hire and hire it again, since nothing starts a desk on the API key again
// (RT1266R3 O2); so is any other desk. Never that it can't be given the key until it starts again.
func TestADeskOnTheAPIKeyIsToldToTryAgainFirst(t *testing.T) {
	for kind, want := range map[string]string{
		KindAPI:     "If Smolcorp started again since this desk started, try again; if it still can't reach Smolcorp, fire this hire and hire it again.",
		"any other": "If Smolcorp started again since this desk started, try again; if it still can't reach Smolcorp, the desk's next start gets new keys.",
	} {
		if got := DeskNextStep(kind); got != want {
			t.Errorf("%s: %q, want %q", kind, got, want)
		}
	}
	if got, want := handoverSilent(KindAPI), "Smolcorp answers on its port but not on its own socket, so it can't hand over this desk's API key. "+
		"If Smolcorp started again since this desk started, try again; if it still can't reach Smolcorp, fire this hire and hire it again."; got != want {
		t.Errorf("the API key's helper, Smolcorp silent on its own socket: %q, want %q", got, want)
	}
}
