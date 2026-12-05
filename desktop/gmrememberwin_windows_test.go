//go:build windows

package desktop

import (
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"syscall"
	"testing"

	"golang.org/x/sys/windows"
)

// The real Windows calls behind "Remember this General Manager" (askerfacts_windows.go), on the Windows CI: each
// one against what Windows, or Go's runtime, says by another way. The rules on top of them run on every computer
// (gmrememberwin_test.go).

// Over a real loopback connection, the asker is this test: its command line read through the held handle
// (NtQueryInformationProcess) is GetCommandLine's, and goArgs splits it into this test's own os.Args; its program
// (QueryFullProcessImageName) is this test's; its start (GetProcessTimes) is the process list's; its parents are
// walked; the TCP row read again still names it; and its own program, hashed, is the build it counts as its own.
// Its command line isn't a login's, so nothing of it is read as one.
func TestOnWindowsTheAskersOwnReadsAgreeWithWindows(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	type seen struct {
		looked               bool
		pid                  uint32
		line                 string
		lineOK, same, walked bool
		image, cli           string
		started, listed      int64
		ancestors            int
		facts                askerFacts
	}
	got := make(chan seen, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var s seen
		askerLookOf(r, func(look askerWinLook) {
			s.looked, s.pid = true, look.pid
			s.line, s.lineOK = look.commandLine()
			s.image, s.started = look.image(), look.started()
			list := look.processes()
			s.listed = list[look.pid].created
			stamps, walked := ancestorsOf(look.pid, s.started, list)
			s.ancestors, s.walked = len(stamps), walked
			s.cli = cliIdentity(s.image, look.own, look.hash, look.build)
			s.same = look.same()
		})
		s.facts = askerFactsHere(r, askAsker{})
		got <- s
	}))
	defer server.Close()
	response, err := server.Client().Get(server.URL + "/terminal/ask")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	s := <-got
	want := windows.UTF16PtrToString(windows.GetCommandLine())
	switch {
	case !s.looked:
		t.Fatal("Windows' tables named no process holding the connection")
	case s.pid != uint32(os.Getpid()):
		t.Errorf("the asker is %d, want this test, %d", s.pid, os.Getpid())
	case !s.lineOK || s.line != want:
		t.Errorf("its command line read %q (%v), GetCommandLine says %q", s.line, s.lineOK, want)
	}
	if args := goArgs(s.line); !slices.Equal(args, os.Args) {
		t.Errorf("its command line splits into %q, Go's runtime gave it %q", args, os.Args)
	}
	if !strings.EqualFold(s.image, self) {
		t.Errorf("its program read %q, want %q", s.image, self)
	}
	if s.started <= 0 || s.started != s.listed || !s.walked || s.ancestors == 0 || !s.same {
		t.Errorf("started %d, listed %d, walked %v over %d parents, the row the same %v", s.started, s.listed, s.walked, s.ancestors, s.same)
	}
	if sum, ok := hashFileBounded(ownProgram()); !ok || s.cli != ownProgram()+cliMark+sum {
		t.Errorf("its identity %q, its own program's SHA-256 %q", s.cli, sum)
	}
	if s.facts.read || s.facts.argv != nil {
		t.Errorf("a test's command line read as a login's: %+v", s.facts)
	}
}

// goArgsEchoVariable makes this test program print the os.Args Go's runtime gave it, as JSON, and end
// (TestEchoOwnArgsForGoArgs).
const goArgsEchoVariable = "SMOLCORP_ECHO_OWN_ARGS"

func TestEchoOwnArgsForGoArgs(t *testing.T) {
	if os.Getenv(goArgsEchoVariable) != "1" {
		return
	}
	_ = json.NewEncoder(os.Stdout).Encode(os.Args)
	os.Exit(0)
}

// goArgs splits a command line into the very words Go's runtime gives a program started with it (RTRMBWIN O5): this
// test program, started with each line as its whole command line (odd quoting, backslashes, runs of quotes, a quoted
// name running into a word), prints its os.Args, and goArgs of the line must be them. The reader rests on this: the
// smolcorp program is Go, so these are the words its login runs with. Each line starts its own run with
// -test.run and "--" straight after the program's word, so the program runs only the echo and reads no odd word as
// a flag: the odd words all come after the "--" (RTRMBCOMBINE O2).
func TestOnWindowsGoArgsIsWhatGoGivesAProgram(t *testing.T) {
	run := "-test.run=^TestEchoOwnArgsForGoArgs$"
	echo := " " + run + " --"
	// The program's word is one of these only, each with the name Go gives the program written out by hand. They're
	// checked first, on their own, before any child starts: a word that would run into the echo's would make the
	// program run every test, so the row stops there.
	programs := []struct{ word, name string }{
		{`smolcorp`, `smolcorp`},
		{`"smolcorp-cli.exe"`, `smolcorp-cli.exe`},
		{`"C:\Program Files\Smolcorp\smolcorp-cli.exe"`, `C:\Program Files\Smolcorp\smolcorp-cli.exe`},
		{`"C:\Smolcorp\smolcorp-cli.exe"gm`, `C:\Smolcorp\smolcorp-cli.exegm`},
		{`"a ""quoted"""`, `a "quoted"`},
		{`x\"y`, `x"y`},
	}
	for _, p := range programs {
		if words := goArgs(p.word + echo); !slices.Equal(words, []string{p.name, run, "--"}) {
			t.Fatalf("the program's word %s reads %q, not %q with the echo's words apart: no program is started", p.word, words, p.name)
		}
	}
	at := func(program int, odd string) string { return programs[program].word + echo + odd }
	lines := []string{at(2, " gm login -- claude")}
	for program := range programs {
		lines = append(lines, at(program, ""))
	}
	for _, row := range winCommandLines {
		lines = append(lines, at(1, " "+row.line))
	}
	for _, odd := range []string{`"a""b c"`, `"a"""b"`, `""""`, `a\\"b c"`, `a\\\"b`, `"\\"`, `" "`, `""`, "\t\"x y\"\t",
		`a"b"c`, `"a\b\"`, `\\server\share\`, `"say ""hi"""`, `"""a"""`} {
		lines = append(lines, at(0, " "+odd), at(0, " gm login -- claude --name "+odd+" --resume "+rmbID))
	}
	for _, line := range lines {
		cmd := exec.Command(os.Args[0])
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: line}
		cmd.Env = append(os.Environ(), goArgsEchoVariable+"=1")
		out, err := cmd.Output()
		if err != nil {
			t.Errorf("%q: the program started with it: %v\n%s", line, err, out)
			continue
		}
		var given []string
		if err := json.Unmarshal(out, &given); err != nil {
			t.Errorf("%q: the program printed %q: %v", line, out, err)
			continue
		}
		if got := goArgs(line); !slices.Equal(got, given) {
			t.Errorf("%q: goArgs %q, Go gave the program %q", line, got, given)
		}
	}
}

// A desk's launcher is stamped by the process holding its connection to this app, and that process's start as
// GetProcessTimes says it, which is the process list's.
func TestOnWindowsADesksLauncherIsStampedAsTheListSaysIt(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	conn, err := net.Dial("tcp", listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	accepted, err := listener.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer accepted.Close()
	tab := &launcherTab{office: true}
	tab.connected(conn.LocalAddr().String(), listener.Addr().String())
	pid, started := tab.stamp()
	listed := processesListed()[uint32(os.Getpid())].created
	if pid != os.Getpid() || started <= 0 || started != listed || launcherStartedAt(pid) != listed {
		t.Errorf("stamped %d at %d, this test is %d, listed at %d", pid, started, os.Getpid(), listed)
	}
}

// Credential Manager, for real, under a name of the test's own (never smolcorp-gm:remembered-gm): nothing kept reads
// none, a remove of none is done, the grant is kept and read back whole, and removed. As this version ships the store
// is on (rememberLive, since RMB-UI), and a test binary's own store is still none at all.
func TestOnWindowsCredentialManagerKeepsAndForgetsTheGrant(t *testing.T) {
	if !rememberLive {
		t.Error("Windows' store for a remembered General Manager is off as this version ships: RMB-UI turned it on")
	}
	if _, none := rememberStoreHere(nil).(noRememberStore); !none {
		t.Error("a test binary reaches the real store")
	}
	turnOn(t, &rememberLive)
	if _, none := rememberStoreHere(nil).(noRememberStore); !none {
		t.Error("with the store on, a test binary reaches the real store")
	}
	store := credentialRememberStore("smolcorp-gm-test-"+randomKey()[:12], rememberAccount)
	t.Cleanup(func() { _ = store.remove() })
	if g, err := store.read(); g != nil || err != nil {
		t.Errorf("nothing kept reads %v %v", g, err)
	}
	if err := store.remove(); err != nil {
		t.Errorf("a remove of none: %v", err)
	}
	g := rememberGrant{V: 1, ID: "kept", Argv: []string{"claude", "--resume", rmbID}, Resume: rmbID, Folder: `C:\work\wonder`, Generation: 2}
	if err := store.write(g); err != nil {
		t.Fatal(err)
	}
	if got, err := store.read(); err != nil || got == nil || got.ID != "kept" || !slices.Equal(got.Argv, g.Argv) || got.Generation != 2 {
		t.Errorf("read back %+v %v", got, err)
	}
	if err := store.remove(); err != nil {
		t.Errorf("remove: %v", err)
	}
	if got, err := store.read(); got != nil || err != nil {
		t.Errorf("after the remove: %v %v", got, err)
	}
}
