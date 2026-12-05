//go:build darwin && cgo

package desktop

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// initialEnviron is this test program's environment as it started, before TestMain or any row changed it.
var initialEnviron = os.Environ()

// This test program's own process, read through the real calls, with no window and no prompt: it holds a loopback
// connection to itself, so it is the one holder; its token names it, the same run twice; its words and starting
// environment are the kernel's, byte for byte; its folder is the kernel's; it is checked by its token against a
// requirement it meets and ones it doesn't; and, being ad hoc (Go's linker signs a test program so) and no login, it
// is read false as a whole and named no smolcorp program.
func TestOnAMacTheReaderReadsItsOwnProcessThroughTheRealCalls(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		server, err := listener.Accept()
		if err == nil {
			accepted <- server
		}
		close(accepted)
	}()
	client, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	server := <-accepted
	if server == nil {
		t.Fatal("no connection accepted")
	}
	defer server.Close()
	r := httptest.NewRequest(http.MethodPost, terminalAskPath, nil)
	r.RemoteAddr = client.LocalAddr().String()
	r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, server.LocalAddr()))
	look, ok := askerMacLookHere(r)
	if !ok {
		t.Fatal("no look at a loopback connection")
	}
	pid := os.Getpid()

	if holder, ok := look.holder(); !ok || holder != pid {
		t.Errorf("the holder: %d %v, want this process %d", holder, ok, pid)
	}
	run, ok := look.run(pid)
	again, okAgain := look.run(pid)
	if !ok || !okAgain || run.pid() != pid || again != run {
		t.Errorf("the run: %v %v, read again %v %v", run, ok, again, okAgain)
	}
	raw, ok := look.args(pid)
	words, env, parsed := procArgsOf(raw)
	if !ok || !parsed || !slices.Equal(words, os.Args) {
		t.Errorf("the words: read %v, parsed %v, %q, want %q", ok, parsed, words, os.Args)
	}
	if !slices.Equal(env, initialEnviron) {
		// Not printed: it's this machine's own environment.
		t.Errorf("the starting environment: %d entries read, %d as this program started", len(env), len(initialEnviron))
	}
	wd, _ := os.Getwd()
	real, _ := filepath.EvalSymlinks(wd)
	if folder, ok := look.cwd(pid); !ok || folder != real {
		t.Errorf("the folder: %q %v, want %q", folder, ok, real)
	}
	if look.holds(pid) != 1 {
		t.Error("this process doesn't hold its own connection")
	}
	if in := look.sandboxed(run); in != 0 && in != 1 {
		t.Errorf("macOS didn't say whether this process is in a sandbox: %d", in)
	}
	team, identifier, ok := look.own()
	if !ok || team != "" || identifier == "" || !macIdentifierShaped(identifier) {
		t.Fatalf("this ad hoc program's own signature: team %q, identifier %q, read %v", team, identifier, ok)
	}
	if meets, status := look.signed(run, `identifier "`+identifier+`"`, ""); !meets || status&csValid == 0 {
		t.Errorf("its own run doesn't meet its own identifier: %v %#x", meets, status)
	}
	for _, c := range []struct{ requirement, team string }{
		{`identifier "io.example.not-this"`, ""},
		{`identifier "` + identifier + `"`, macTeam},
		{`anchor apple generic and identifier "` + identifier + `"`, ""},
	} {
		if meets, _ := look.signed(run, c.requirement, c.team); meets {
			t.Errorf("%q, team %q: met", c.requirement, c.team)
		}
	}
	if cli := macCLIIdentity(look, run); cli != "" {
		t.Errorf("an ad hoc Smolcorp named %q", cli)
	}
	if f := askerFactsFromMac(look, sandboxOutside); f.read {
		t.Errorf("a test program, no login, read %+v", f)
	}
	if f := askerFactsHere(r, askAsker{sandbox: sandboxOutside}); f.read {
		t.Errorf("askerFactsHere of a test program, no login, read %+v", f)
	}
}

// The real reader's folder is macOS's alone, never the ask's own word: a login from another folder that says it is in
// the remembered one gets a click. A request with no connection behind it reads nothing.
func TestOnAMacTheRealReaderTakesTheFolderFromMacOSAlone(t *testing.T) {
	r, s := macRig(t)
	askerFactsOf = askerFactsHere
	saved := askerMacLookOf
	askerMacLookOf = func(*http.Request) (askerMacLook, bool) {
		s.reads = 0
		return s.look(), true
	}
	t.Cleanup(func() { askerMacLookOf = saved })
	r.remember("30")
	r.restart()
	if in, _, said := r.letIn(nil); !in {
		t.Fatalf("the same login after a restart: a click %v", said)
	}
	r.fresh()
	s.folder = "/work/other"
	if in, _, said := r.letIn(nil); in || r.shown(said)["claimsDiffer"] != true {
		t.Errorf("another folder saying it's the remembered one: let in %v, the window shows %v", in, r.shown(said))
	}
	askerMacLookOf = saved
	if f := askerFactsHere(nil, askAsker{sandbox: sandboxOutside}); f.read {
		t.Errorf("no request: read %+v", f)
	}
	if f := askerFactsHere(httptest.NewRequest(http.MethodPost, terminalAskPath, nil), askAsker{sandbox: sandboxOutside}); f.read {
		t.Errorf("no connection: read %+v", f)
	}
}

// The login a GM's root is made of is read through the real calls with its run, its audit token's pidversion, as
// the asker's facts are (askerFactsFromMac), so a grant is bound to that run alone (letInRemembered, RT1266COMB O1).
func TestOnAMacTheLoginIsReadWithItsRun(t *testing.T) {
	pid := os.Getpid()
	token, ok := askToken(pid)
	if !ok {
		t.Fatal("this process's audit token couldn't be read")
	}
	login := askLogin(pid, func() bool { return true })
	if login.pid != pid || login.started <= 0 || login.run != token[7] || login.run == 0 {
		t.Errorf("this process's login: %+v, its pidversion %d", login, token[7])
	}
	if got := askLogin(pid, func() bool { return false }); got != (gmRoot{}) {
		t.Errorf("a login that let the connection go: %+v", got)
	}
}
