package desktop

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// "Remember this General Manager" (1.26.6) end to end: `smolcorp gm login`'s own ask (internal/gm's AskForGM) against
// the real core, whose reader is the rig's fake facts (gmremember_test.go). What the login says of itself is what the
// core's claimsOf reads, and equal to a read of the same login; a remembered login comes in through it without a code.

// askedAt is a server for the real client, in front of the rig's deck, keeping each ask's query as the core got it.
type askedAt struct {
	*httptest.Server
	mu      sync.Mutex
	queries []url.Values
}

func serveTheClient(t *testing.T, r *rmbRig) *askedAt {
	t.Helper()
	// The program on the other end of the client's connection is this test: said to be outside any sandbox, as the
	// owner's terminal is, rather than read.
	saved := askingProgram
	askingProgram = func(*http.Request) askAsker { return askAsker{sandbox: sandboxOutside, login: r.login} }
	t.Cleanup(func() { askingProgram = saved })
	at := &askedAt{}
	core := &router{deck: r.d}
	at.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && req.URL.Path == terminalAskPath {
			at.mu.Lock()
			at.queries = append(at.queries, req.URL.Query())
			at.mu.Unlock()
		}
		core.ServeHTTP(w, req)
	}))
	t.Cleanup(at.Close)
	return at
}

// loginsGiven is the token the GM a login starts gets, given being what AskForGM returned it, with start on a Mac: off
// a Mac the token itself; on one never that, but its start id, and the token the core hands a descendant of the login
// (loginsToken).
func loginsGiven(t *testing.T, d *Deck, given string) string {
	t.Helper()
	if !gmHandOverHere {
		return given
	}
	return loginsToken(t, d, map[string]any{"startID": given})
}

// lastAsk is the query of the last ask the core got.
func (at *askedAt) lastAsk(t *testing.T) url.Values {
	t.Helper()
	at.mu.Lock()
	defer at.mu.Unlock()
	if len(at.queries) == 0 {
		t.Fatal("no ask")
	}
	return at.queries[len(at.queries)-1]
}

// loginSaidNo is `smolcorp gm login -- argv…` asking through at, with CLAUDE_CONFIG_DIR configDir (unset for ""),
// shown in the window and answered no there: what the window showed, and what the login printed.
func (r *rmbRig) loginSaidNo(at *askedAt, configDir string, argv []string) (map[string]any, string) {
	r.t.Helper()
	vars := map[string]string{}
	if configDir != "" {
		vars["CLAUDE_CONFIG_DIR"] = configDir
	}
	var said strings.Builder
	done := make(chan error, 1)
	go func() {
		_, err := gm.AskForGM(cliEnv(at.Server, vars), r.facts.folder, argv, &said, gmHandOverHere)
		done <- err
	}()
	var shown map[string]any
	for until := time.Now().Add(10 * time.Second); shown == nil && time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
		if asks := shownAsks(r.t, r.d); len(asks) == 1 {
			shown = asks[0]
		}
	}
	if shown == nil {
		r.t.Fatalf("the login's ask isn't shown")
	}
	if w := answerAsk(r.t, r.d, r.windowNow(), shown["id"].(string), shown["code"].(string), "deny"); w.Code != http.StatusOK {
		r.t.Fatalf("the window's no: %d %s", w.Code, w.Body)
	}
	if err := <-done; err == nil || !strings.Contains(err.Error(), "you said no") {
		r.t.Fatalf("the login after a no: %v", err)
	}
	return shown, said.String()
}

// Each login's claims, as the core's claimsOf reads them, are the login's command word for word, its folder and its
// CLAUDE_CONFIG_DIR, and the conversation the core's own resumeOf finds in that command: so the window flags nothing
// against a read of the same login, and offers Remember exactly when the core would. Over the caps the login says
// nothing of itself, and the core reads no claims.
func TestWhatGMLoginSaysIsWhatTheCoreReads(t *testing.T) {
	r := newRememberRig(t)
	at := serveTheClient(t, r)
	const other = "0c1d2e3f-4a5b-4c6d-8e7f-3f2a1b4c5d6e"
	long := strings.Repeat("x", claimArgMost)
	for _, row := range []struct {
		name      string
		configDir string
		argv      []string
		claims    bool
	}{
		{"--resume <id>", "/work/claude-ada", rmbFacts().argv, true},
		{"-r <id>, no CLAUDE_CONFIG_DIR", "", []string{"claude", "-r", rmbID}, true},
		{"no resume", "/work/claude-ada", []string{"claude", "--model", "opus"}, true},
		{"two resumes", "", []string{"claude", "--resume", rmbID, "-r", other}, true},
		{"--continue beside it", "", []string{"claude", "--resume", rmbID, "--continue"}, true},
		{"--resume= beside it", "", []string{"claude", "--resume", rmbID, "--resume=" + other}, true},
		{"a cluster holding r", "", []string{"claude", "--resume", rmbID, "-vr"}, true},
		{"words with a space, and empty", "", []string{"claude", "--append-system-prompt", "be brief", "", "-r", rmbID}, true},
		{"64 words", "", append([]string{"claude"}, slices.Repeat([]string{"x"}, 63)...), true},
		{"65 words", "", append([]string{"claude"}, slices.Repeat([]string{"x"}, 64)...), false},
		{"16 KiB in all", "", []string{"claude", long, long, long, long[len("claude"):]}, true},
		{"and a byte more", "/", []string{"claude", long, long, long, long[len("claude"):]}, false},
	} {
		r.facts = rmbFacts()
		r.facts.argv, r.facts.configDir = row.argv, row.configDir
		shown, _ := r.loginSaidNo(at, row.configDir, row.argv)
		resume, offered := resumeOf(row.argv)
		want := askClaims{folder: r.facts.folder}
		if row.claims {
			want = askClaims{given: true, argv: row.argv, folder: r.facts.folder, resume: resume, configDir: row.configDir}
		}
		if got := claimsOf(at.lastAsk(t)); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: the core read %+v\nwant %+v", row.name, got, want)
		}
		if shown["claimsDiffer"] != false || shown["rememberable"] != (row.claims && offered) {
			t.Errorf("%s: the window shows claimsDiffer %v, rememberable %v", row.name, shown["claimsDiffer"], shown["rememberable"])
		}
	}
}

// A login the owner had Smolcorp remember comes in through `smolcorp gm login`'s own ask: told so, no code printed,
// nothing waiting in the window, and its key a working GM token. A word more, and it's a code and a click again.
func TestARememberedGMComesInThroughGMLoginWithoutACode(t *testing.T) {
	r := newRememberRig(t)
	at := serveTheClient(t, r)
	r.remember("30")
	r.fresh()
	var said strings.Builder
	type login struct {
		token string
		err   error
	}
	done := make(chan login, 1)
	go func() {
		token, err := gm.AskForGM(cliEnv(at.Server, map[string]string{"CLAUDE_CONFIG_DIR": r.facts.configDir}), r.facts.folder, r.facts.argv, &said, gmHandOverHere)
		done <- login{token, err}
	}()
	// Not let in, the login would wait for a click until it gives up, minutes later: fail as soon as its ask shows in
	// the window instead, answering no there so the login ends.
	var got login
wait:
	for until := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		select {
		case got = <-done:
			break wait
		default:
		}
		if asks := shownAsks(t, r.d); len(asks) != 0 {
			answerAsk(t, r.d, r.windowNow(), asks[0]["id"].(string), asks[0]["code"].(string), "deny")
			<-done
			t.Fatalf("the remembered login waits for a click: %v\n%s", asks[0], said.String())
		}
		if time.Now().After(until) {
			t.Fatalf("the remembered login neither came in nor showed in the window\n%s", said.String())
		}
	}
	token, err := got.token, got.err
	if err == nil {
		token = loginsGiven(t, r.d, token)
	}
	if err != nil || !worksAsGM(r.d, token) {
		t.Fatalf("the remembered login: %v, its key works %v\n%s", err, worksAsGM(r.d, token), said.String())
	}
	if said.String() != "Smolcorp remembers this General Manager: let in without a click (Forget it in Setup).\n" {
		t.Errorf("the remembered login printed %q", said.String())
	}
	if asks := shownAsks(t, r.d); len(asks) != 0 {
		t.Errorf("the window shows %v", asks)
	}
	r.fresh()
	shown, printed := r.loginSaidNo(at, r.facts.configDir, append(slices.Clone(r.facts.argv), "--verbose"))
	if !strings.Contains(printed, "Check that it shows this code: "+shown["code"].(string)) || strings.Contains(printed, "remembers") {
		t.Errorf("a word more printed %q", printed)
	}
	if !worksAsGM(r.d, token) {
		t.Error("a word more took the remembered GM's token away")
	}
}
