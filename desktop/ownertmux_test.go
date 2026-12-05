//go:build !windows

package desktop

import (
	"bytes"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// FXTMUXHAND: `smolcorp tmux`, the bundled tmux for the owner's own sessions. Each row builds the call (or runs it
// through the stand-in guarded tmux, tmuxGateStandIn, which logs its guard, its environment's names and its words),
// with tmux's own folder (desksTmuxBase and $TMUX_TMPDIR both), the desks' socket folder, the support folder and the
// home folder all short temporary ones, and a sandboxed desk ab12 recorded with its server at 4242.

// ownerTmuxRig points `smolcorp tmux` at the stand-in, and gives it, its log, and tmux's own folder as tmux would
// make it for -L.
func ownerTmuxRig(t *testing.T) (program, log, folder string) {
	t.Helper()
	shortSupport(t)
	deskSockets(t)
	program, log = tmuxGateStandIn(t)
	savedTmux, savedSandbox, savedBase := bundledTmux, inASandbox, desksTmuxBase
	bundledTmux = func() string { return program }
	inASandbox = func() (bool, bool) { return false, true }
	t.Cleanup(func() { bundledTmux, inASandbox, desksTmuxBase = savedTmux, savedSandbox, savedBase })
	base, err := os.MkdirTemp("", "ot")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })
	desksTmuxBase = base
	t.Setenv("TMUX_TMPDIR", base)
	t.Setenv("HOME", filepath.Join(base, "home"))
	for _, name := range append([]string{"TMUX", "XDG_CONFIG_HOME"}, ownerTmuxRefusedKeys...) {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	writeRegistryHires(t, Hire{ID: "ab12", State: "working", TmuxSocket: deskSocketPath("ab12", 0), TmuxServer: 4242, Sandboxed: true})
	return program, log, filepath.Join(physical(base), "tmux-"+strconv.Itoa(os.Getuid()))
}

// callWords is args[from:to], or nil when args is too short for it: a row reads a call's words without a panic.
func callWords(args []string, from, to int) []string {
	if from < 0 || from > to || to > len(args) {
		return nil
	}
	return args[from:to]
}

// envNamed is env's entries for name.
func envNamed(env []string, name string) []string {
	return slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return !strings.HasPrefix(kv, name+"=") })
}

// ownerTmuxConfIn is tmux's own start files with home as HOME and xdg as XDG_CONFIG_HOME ("": not set), as a start
// sources them.
func ownerTmuxConfIn(home, xdg string) []string {
	files := []string{"/etc/tmux.conf", filepath.Join(home, ".tmux.conf")}
	if xdg != "" {
		files = append(files, filepath.Join(xdg, "tmux", "tmux.conf"))
	}
	return append(files, filepath.Join(home, ".config", "tmux", "tmux.conf"))
}

// A start: nothing at the socket yet, so the call is told "off", for itself alone. It reads no start file (-f
// /dev/null), and its first commands take the guard variable out of the new server's environment, then source the
// owner's start files (tmux's own, or the -f ones given), then run the owner's commands. The server gets the owner's
// environment, as hireEnvironment leaves it: no TMUX. -L is made a -S in tmux's own folder, made 0700.
func TestSmolcorpTmuxStartsTheOwnersServerWithOffTakenOut(t *testing.T) {
	program, log, folder := ownerTmuxRig(t)
	t.Setenv("TMUX", "/elsewhere/default,1,0") // a terminal inside another tmux: -L wins, and TMUX isn't passed on
	t.Setenv("OWNER_THING", "kept")
	home := os.Getenv("HOME")
	xdg := filepath.Join(home, "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	words := []string{"-L", "wonder", "new-session", "-A", "-s", "gm", "-c", "/x", "cmd"}
	call, err := ownerTmuxCommand(words, os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	call.run.done()
	socket := filepath.Join(folder, "wonder")
	conf := ownerTmuxConfIn(home, xdg)
	want := append(append([]string{program, "-f", os.DevNull, "-S", socket, "start-server", ";", "set-environment", "-gu", tmuxGuardVariable, ";",
		"source-file", "-q"}, conf...), ";", "new-session", "-A", "-s", "gm", "-c", "/x", "cmd")
	if !call.start || !slices.Equal(call.run.cmd.Args, want) {
		t.Errorf("start %v, words %q\nwant %q", call.start, call.run.cmd.Args, want)
	}
	if got := envNamed(call.run.cmd.Env, tmuxGuardVariable); !slices.Equal(got, []string{tmuxGuardVariable + "=off"}) {
		t.Errorf("the start's guard is %q", got)
	}
	if !slices.Contains(call.run.cmd.Env, "OWNER_THING=kept") || len(envNamed(call.run.cmd.Env, "TMUX")) != 0 {
		t.Errorf("the start's environment is %q", call.run.cmd.Env)
	}
	if info, err := os.Lstat(folder); err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Errorf("tmux's own folder: %v %v", info, err)
	}
	// Run through the stand-in: what reached it.
	if status := runOwnerTmux(words, nil, &bytes.Buffer{}, &bytes.Buffer{}); status != 0 {
		t.Fatalf("status %d", status)
	}
	runs := tmuxGateRuns(t, log, 0)
	wantArgs := "-f /dev/null -S " + socket + " start-server ; set-environment -gu " + tmuxGuardVariable + " ; source-file -q " +
		strings.Join(conf, " ") + " ; new-session -A -s gm -c /x cmd"
	if len(runs) != 1 || runs[0].guard != "off" || runs[0].args != wantArgs || !slices.Contains(runs[0].env, "OWNER_THING") || slices.Contains(runs[0].env, "TMUX") {
		t.Errorf("runs %+v\nwant args %q", runs, wantArgs)
	}
	// The -f files given are the ones sourced, from this folder, each once; no XDG_CONFIG_HOME, no path of it.
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	call, err = ownerTmuxCommand([]string{"-L", "given", "-f", "my.conf", "-f/etc/b.conf", "-fmy.conf", "new"}, os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	call.run.done()
	if want := []string{"source-file", "-q", filepath.Join(here, "my.conf"), "/etc/b.conf", ";", "new"}; !slices.Equal(callWords(call.run.cmd.Args, len(call.run.cmd.Args)-6, len(call.run.cmd.Args)), want) ||
		slices.Contains(callWords(call.run.cmd.Args, 1, 5), "my.conf") {
		t.Errorf("the -f files: %q", call.run.cmd.Args)
	}
	t.Setenv("XDG_CONFIG_HOME", "")
	os.Unsetenv("XDG_CONFIG_HOME")
	if call, err = ownerTmuxCommand([]string{"-L", "noxdg", "new"}, os.Getenv); err != nil || !slices.Equal(callWords(call.run.cmd.Args, 13, 16), ownerTmuxConfIn(home, "")) {
		t.Errorf("no XDG_CONFIG_HOME: %q %v", call.run.cmd.Args, err)
	}
	// A start file source-file would read as a pattern, or tmux as the end of a command: refused, nothing run.
	for _, file := range []string{"a*.conf", "b?.conf", "c[1].conf", `d\.conf`, "e.conf;"} {
		if _, err := ownerTmuxCommand([]string{"-L", "bad", "-f", file, "new"}, os.Getenv); err == nil || !strings.Contains(err.Error(), "start file") {
			t.Errorf("-f %q: %v", file, err)
		}
	}
	// With no -L or -S, $TMUX's server, as tmux takes it, when it's in tmux's own folder.
	t.Setenv("TMUX", filepath.Join(folder, "outer")+",1,0")
	if call, err := ownerTmuxCommand([]string{"ls"}, os.Getenv); err != nil || !slices.Equal(callWords(call.run.cmd.Args, 4, 5), []string{filepath.Join(folder, "outer")}) {
		t.Errorf("$TMUX's: %v %v", call.run.cmd, err)
	}
	// Bare, it's tmux's default command, a new session, on the default socket.
	t.Setenv("TMUX", "")
	call, err = ownerTmuxCommand(nil, os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	call.run.done()
	if want := []string{"-S", filepath.Join(folder, "default"), "start-server"}; !call.start || !slices.Equal(callWords(call.run.cmd.Args, 3, 6), want) || call.run.cmd.Args[len(call.run.cmd.Args)-1] != "new-session" {
		t.Errorf("bare: %q", call.run.cmd.Args)
	}
	// What goes wrong at the start is said as smolcorp tmux's (RT126TMUXHAND O3).
	bundledTmux = func() string { return filepath.Join(folder, "no-tmux-here") }
	var errOut bytes.Buffer
	if status := runOwnerTmux([]string{"-L", "gone", "new"}, nil, &bytes.Buffer{}, &errOut); status != 1 || !strings.HasPrefix(errOut.String(), "smolcorp tmux: tmux didn't start:") {
		t.Errorf("no tmux to start: %d %q", status, errOut.String())
	}
}

// Any call with something at the socket (a server, a file) is told "unchecked:" and the sandboxed desks' servers,
// through the one helper: its environment clean but for TERM, -f /dev/null first. A new session on a running server
// too, and an attach, which tmux counts a start (RT126TMUXHAND O2). A link at the socket is refused. A dead socket
// nobody listens on is a start again.
func TestSmolcorpTmuxTalksToARunningServerUnchecked(t *testing.T) {
	program, log, folder := ownerTmuxRig(t)
	if !ownSocketFolder(folder) {
		t.Fatal("tmux's folder")
	}
	t.Setenv("TERM", "xterm-ghostty")
	socket := filepath.Join(folder, "wonder")
	listenAt(t, socket)
	for _, words := range [][]string{{"-L", "wonder", "attach", "-t", "gm"}, {"-L", "wonder", "new-session", "-A", "-s", "gm"}, {"-S", socket, "ls"}} {
		call, err := ownerTmuxCommand(words, os.Getenv)
		if err != nil {
			t.Fatal(err)
		}
		call.run.done()
		want := append([]string{program, "-f", os.DevNull, "-S", socket}, words[2:]...)
		if call.start || !slices.Equal(call.run.cmd.Args, want) {
			t.Errorf("%q: start %v, words %q", words, call.start, call.run.cmd.Args)
		}
		wantEnv := []string{tmuxClientEnvironment[0], tmuxClientEnvironment[2], "TERM=xterm-ghostty", tmuxGuardVariable + "=unchecked:4242"}
		if !slices.Equal(slices.Sorted(slices.Values(call.run.cmd.Env)), slices.Sorted(slices.Values(wantEnv))) {
			t.Errorf("%q: environment %q", words, call.run.cmd.Env)
		}
	}
	if status := runOwnerTmux([]string{"-L", "wonder", "attach", "-t", "gm"}, nil, &bytes.Buffer{}, &bytes.Buffer{}); status != 0 {
		t.Fatalf("status %d", status)
	}
	if runs := tmuxGateRuns(t, log, 0); len(runs) != 1 || runs[0].guard != "unchecked:4242" || runs[0].args != "-f /dev/null -S "+socket+" attach -t gm" ||
		!slices.Equal(runs[0].env, []string{"LANG", "PATH", tmuxGuardVariable, "TERM"}) {
		t.Errorf("runs %+v", runs)
	}
	// A link at the socket, even to a socket in the same folder: refused, nothing run.
	link := filepath.Join(folder, "link")
	if err := os.Symlink(socket, link); err != nil {
		t.Fatal(err)
	}
	for _, words := range [][]string{{"-L", "link", "new-session"}, {"-S", link, "attach"}} {
		if _, err := ownerTmuxCommand(words, os.Getenv); err == nil || !strings.Contains(err.Error(), "is a link") {
			t.Errorf("%q: %v", words, err)
		}
	}
	// A dead socket: a start, which tmux replaces.
	dead := filepath.Join(folder, "dead")
	ln, err := net.Listen("unix", dead)
	if err != nil {
		t.Fatal(err)
	}
	ln.(*net.UnixListener).SetUnlinkOnClose(false)
	ln.Close()
	if call, err := ownerTmuxCommand([]string{"-L", "dead", "new-session"}, os.Getenv); err != nil || !call.start {
		t.Errorf("a dead socket: start %v, %v", call.start, err)
	}
}

// Smolcorp's own sockets are refused, nothing run: a sandboxed desk's (as written, by a link, through $TMUX), anything
// in the desks' socket folder or the support folder, a plain hire's or the team grid's (smolcorp-…, in any case, and
// with ſ for s as a Mac's volume folds it: RT126TMUXHANDR1 O2).
func TestSmolcorpTmuxRefusesSmolcorpsSockets(t *testing.T) {
	_, log, folder := ownerTmuxRig(t)
	desk := deskSocketPath("ab12", 0)
	listenIn(t, desk)
	link := filepath.Join(t.TempDir(), "to-desk")
	if err := os.Symlink(filepath.Dir(desk), link); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		words []string
		tmux  string
	}{
		"a desk's socket":                   {words: []string{"-S", desk, "attach"}},
		"a desk's socket, its folder cased": {words: []string{"-S", filepath.Join(deskSocketParent(), "AB12", "s"), "attach"}},
		"a link to a desk's folder":         {words: []string{"-S", filepath.Join(link, "s"), "attach"}},
		"the desks' socket folder":          {words: []string{"-S" + filepath.Join(deskSocketParent(), "mine"), "new-session"}},
		"the support folder":                {words: []string{"-S", filepath.Join(supportDir, "mine"), "new-session"}},
		"a plain hire's":                    {words: []string{"-L", "smolcorp-cd34", "attach"}},
		"the team grid's":                   {words: []string{"-uL", "smolcorp-team", "attach"}},
		"$TMUX naming a desk's":             {words: []string{"attach"}, tmux: desk + ",4242,0"},
		"a hire's, cased":                   {words: []string{"-S", filepath.Join(folder, "SMOLCORP-ab99"), "attach"}},
		"a hire's, with ſ":                  {words: []string{"-S", filepath.Join(folder, "ſmolcorp-ab99"), "attach"}},
		"a hire's, with ſ, new":             {words: []string{"-S", filepath.Join(folder, "ſmolcorp-ab98"), "new-session"}},
		"$TMUX naming a hire's, with ſ":     {words: []string{"attach"}, tmux: filepath.Join(folder, "ſmolcorp-ab99") + ",4242,0"},
	}
	if !namesFold {
		delete(cases, "a desk's socket, its folder cased")
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Setenv("TMUX", c.tmux)
			if _, err := ownerTmuxCommand(c.words, os.Getenv); err == nil {
				t.Errorf("%q: not refused", c.words)
			}
			var errOut bytes.Buffer
			if status := runOwnerTmux(c.words, nil, &bytes.Buffer{}, &errOut); status != 1 || !strings.Contains(errOut.String(), "smolcorp tmux: ") {
				t.Errorf("%q: status %d, %q", c.words, status, errOut.String())
			}
		})
	}
	// The owner's own -S in tmux's own folder is taken.
	if _, err := ownerTmuxCommand([]string{"-S", filepath.Join(folder, "mine"), "new-session"}, os.Getenv); err != nil {
		t.Errorf("the owner's own socket: %v", err)
	}
	if runs := tmuxGateRuns(t, log, 0); len(runs) != 0 {
		t.Errorf("a refused call ran: %+v", runs)
	}
}

// Inside a desk it doesn't run: a hire's key, a desk's hook key or the GM's token in its environment, or this process
// in a sandbox, or that not told.
func TestSmolcorpTmuxRefusesInsideADesk(t *testing.T) {
	_, log, _ := ownerTmuxRig(t)
	for _, name := range ownerTmuxRefusedKeys {
		getenv := func(asked string) string {
			if asked == name {
				return "fake-key"
			}
			return os.Getenv(asked)
		}
		if _, err := ownerTmuxCommand([]string{"-L", "wonder", "new-session"}, getenv); err == nil || !strings.Contains(err.Error(), "$"+name+" is set") {
			t.Errorf("with %s: %v", name, err)
		}
	}
	for _, answer := range [][2]bool{{true, true}, {false, false}} {
		inASandbox = func() (bool, bool) { return answer[0], answer[1] }
		if _, err := ownerTmuxCommand([]string{"-L", "wonder", "new-session"}, os.Getenv); err == nil {
			t.Errorf("sandboxed %v, told %v: not refused", answer[0], answer[1])
		}
	}
	inASandbox = func() (bool, bool) { return false, true }
	t.Setenv(hireKeyEnvironment, "fake-key")
	if status := runOwnerTmux([]string{"-L", "wonder", "new-session"}, nil, &bytes.Buffer{}, &bytes.Buffer{}); status != 1 {
		t.Errorf("status %d", status)
	}
	if runs := tmuxGateRuns(t, log, 0); len(runs) != 0 {
		t.Errorf("a refused call ran: %+v", runs)
	}
}

// tmux's own words: its options read as tmux's getopt reads them, -L and -S taken out, -c refused; and which commands
// may start a server.
func TestSmolcorpTmuxReadsTmuxsWords(t *testing.T) {
	for _, c := range []struct {
		words               []string
		flags               []string
		label, path, refuse string
		files, commands     []string
	}{
		{words: []string{"-2u", "-L", "a", "attach"}, flags: []string{"-2", "-u"}, label: "a", commands: []string{"attach"}},
		{words: []string{"-La", "-f", "/c", "-uf/d", "new"}, flags: []string{"-u"}, label: "a", files: []string{"/c", "/d"}, commands: []string{"new"}},
		{words: []string{"-S/x/s", "--", "-L", "b"}, path: "/x/s", commands: []string{"-L", "b"}},
		{words: []string{"-c", "ls"}, refuse: "-c runs a shell"},
		{words: []string{"-L", "a", "-S", "/x"}, refuse: "not both"},
		{words: []string{"-x"}, refuse: "no -x"},
		{words: []string{"-:"}, refuse: "no -:"},
		{words: []string{"-L"}, refuse: "needs a value"},
	} {
		flags, label, path, files, commands, err := ownerTmuxWords(c.words)
		if c.refuse != "" {
			if err == nil || !strings.Contains(err.Error(), c.refuse) {
				t.Errorf("%q: %v", c.words, err)
			}
			continue
		}
		if err != nil || !slices.Equal(flags, c.flags) || label != c.label || path != c.path || !slices.Equal(files, c.files) || !slices.Equal(commands, c.commands) {
			t.Errorf("%q: %q %q %q %q %q %v", c.words, flags, label, path, files, commands, err)
		}
	}
	// tmux 3.8's starts (CMD_STARTSERVER): new-session, start-server, attach-session, list-keys, list-commands, by name,
	// alias or a start of one name only; never a start of more than one (ne, new-, list-), nor a command that isn't one.
	starts := map[string]bool{"": true, "new": true, "new-s": true, "new-session -d": true, "start": true, "start-server": true,
		"st": true, "ls ; new -d": true, "ls; new-session": true, "has -t a \\; new": false, "new-w": false, "ne": false, "new-": false,
		"attach": true, "a": true, "at": true, "attach-session -t x": true, "ls ; attach": true, "lsk": true, "list-k": true,
		"lscm": true, "list-c": false, "list-co": true, "list-": false, "kill-server": false, "kill-s": false, "has": false,
		"show": false, "sta": true, "neww": false, "newp": false, "source": false, "nonsense": false}
	for words, want := range starts {
		if got := startsAServer(strings.Fields(words)); got != want {
			t.Errorf("%q starts a server: %v, want %v", words, got, want)
		}
	}
}

// `smolcorp gm login --tmux gm`: the login, in a new detached session on the owner's default server, in this folder,
// through `smolcorp tmux` (a start here: nothing at the socket); where to see its code is said. A name tmux would
// read as a target is refused, nothing run.
func TestGMLoginInTmuxStartsTheLoginInASessionOfYours(t *testing.T) {
	_, log, folder := ownerTmuxRig(t)
	self, err := executable()
	if err != nil {
		t.Fatal(err)
	}
	here, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if status := StartLoginInTmux("gm", []string{"claude", "--model", "opus"}, &out, &errOut); status != 0 {
		t.Fatalf("status %d: %s", status, errOut.String())
	}
	want := "-f /dev/null -S " + filepath.Join(folder, "default") + " start-server ; set-environment -gu " + tmuxGuardVariable +
		" ; source-file -q " + strings.Join(ownerTmuxConfIn(os.Getenv("HOME"), ""), " ") +
		" ; new-session -d -s gm -c " + here + " -- " + self + " gm login -- claude --model opus"
	if runs := tmuxGateRuns(t, log, 0); len(runs) != 1 || runs[0].guard != "off" || runs[0].args != want {
		t.Errorf("runs %+v\nwant %q", runs, want)
	}
	if !strings.Contains(out.String(), "smolcorp tmux attach -t gm") {
		t.Errorf("said %q", out.String())
	}
	for _, bad := range []string{"a:b", "a.b", "-t", "", "a b"} {
		if status := StartLoginInTmux(bad, []string{"claude"}, &bytes.Buffer{}, &bytes.Buffer{}); status != 2 {
			t.Errorf("%q: status %d", bad, status)
		}
	}
	if runs := tmuxGateRuns(t, log, 0); len(runs) != 1 {
		t.Errorf("a refused name ran: %+v", runs[1:])
	}
}

// RT126TMUXHANDR1 O1: a start whose start file has a line tmux can't read ends with 1, though the login's session is
// made. So on a start that ends with 1, the login asks for its session (has-session, unchecked), and when it's there,
// says so and where to look, with 0. Here a stand-in for tmux (around the logging one) ends each new-session with 1, and
// answers has-session as told. Not there: 1, nothing said of where to look. On a server already running (something at
// the socket), 1 is tmux's own refusal: 1, and the session isn't asked for.
func TestGMLoginInTmuxGoesOnPastABrokenStartFile(t *testing.T) {
	standIn, log, folder := ownerTmuxRig(t)
	dir := t.TempDir()
	answer := filepath.Join(dir, "has-session")
	program := filepath.Join(dir, "tmux")
	script := "#!/bin/sh\n'" + standIn + "' \"$@\" || exit $?\n" +
		"case \"$*\" in\n*new-session*) exit 1 ;;\n*has-session*) exit $(/bin/cat '" + answer + "') ;;\nesac\nexit 0\n"
	if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	bundledTmux = func() string { return program }
	login := func() (int, string, string) {
		var out, errOut bytes.Buffer
		status := StartLoginInTmux("gm", []string{"claude"}, &out, &errOut)
		return status, out.String(), errOut.String()
	}
	if err := os.WriteFile(answer, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, out, errOut := login(); status != 0 || !strings.Contains(out, "smolcorp tmux attach -t gm") || !strings.Contains(errOut, "started session gm all the same") {
		t.Errorf("session there: status %d, said %q %q", status, out, errOut)
	}
	runs := tmuxGateRuns(t, log, 0)
	if len(runs) != 2 || runs[0].guard != "off" || !strings.HasPrefix(runs[1].guard, "unchecked:") || runs[1].args != "-f /dev/null -S "+filepath.Join(folder, "default")+" has-session -t =gm" {
		t.Errorf("runs %+v", runs)
	}
	if err := os.WriteFile(answer, []byte("1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if status, out, _ := login(); status != 1 || strings.Contains(out, "attach") {
		t.Errorf("no session: status %d, said %q", status, out)
	}
	if runs := tmuxGateRuns(t, log, 2); len(runs) != 2 || runs[0].guard != "off" || !strings.Contains(runs[1].args, "has-session") {
		t.Errorf("runs %+v", runs)
	}
	// A server already there: the call is no start, and its 1 is tmux's own.
	if err := os.WriteFile(answer, []byte("0"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "default"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if status, out, _ := login(); status != 1 || strings.Contains(out, "attach") {
		t.Errorf("a running server: status %d, said %q", status, out)
	}
	if runs := tmuxGateRuns(t, log, 4); len(runs) != 1 || runs[0].guard == "off" || strings.Contains(runs[0].args, "has-session") {
		t.Errorf("runs %+v", runs)
	}
}

// RT126TMUXHANDR1 B1: a start sources the start files the bundled tmux itself reads, in its order: ownerTmuxConf is
// the TMUX_CONF built into the guarded tmux under test (SMOLCORP_TEST_TMUX, or this checkout's build), read out of the
// program as text (each of its slices, all alike). The build's sysconfdir is /etc, so /usr/local/etc, which a desk may
// write, is never sourced.
func TestSmolcorpTmuxSourcesTheStartFilesTheBundledTmuxReads(t *testing.T) {
	tmux := raceTmux(t)
	program, err := os.ReadFile(tmux)
	if err != nil {
		t.Fatal(err)
	}
	var confs []string
	for _, text := range bytes.Split(program, []byte{0}) {
		if bytes.Contains(text, []byte("tmux.conf:")) && bytes.Contains(text, []byte(":~/.tmux.conf")) {
			confs = append(confs, string(text))
		}
	}
	if len(confs) == 0 || slices.ContainsFunc(confs, func(conf string) bool { return conf != confs[0] }) {
		t.Fatalf("the program's TMUX_CONF: %q", confs)
	}
	if built := strings.Split(confs[0], ":"); !slices.Equal(ownerTmuxConf, built) {
		t.Errorf("smolcorp tmux sources %q, the bundled tmux reads %q", ownerTmuxConf, built)
	}
	files, err := ownerTmuxStartFiles(nil, []string{"HOME=/Users/ada"})
	if want := []string{"/etc/tmux.conf", "/Users/ada/.tmux.conf", "/Users/ada/.config/tmux/tmux.conf"}; err != nil || !slices.Equal(files, want) {
		t.Errorf("a start sources %q (%v), want %q", files, err, want)
	}
}

// RT126TMUXHAND B1: `smolcorp tmux` uses tmux's own folder alone, which no desk can write. A socket anywhere else, given
// with -S or found in $TMUX, is refused for a start and for an attach, nothing run: here, a temporary folder stands for
// a desk's place, where the desk holds tmux's start lock (<socket>.lock) and has put a link at the socket to a listener
// of its own (the stand-in for its server, which only notes a connection). No call is told "off", none reaches the
// listener. Your TMUX_TMPDIR has to name the folder tmux's own is in, as Smolcorp keeps it: elsewhere, or relative,
// refused; a link to the same folder taken.
func TestSmolcorpTmuxUsesTmuxsOwnFolderAlone(t *testing.T) {
	_, log, folder := ownerTmuxRig(t)
	place, err := os.MkdirTemp("", "pj")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(place) })
	server := filepath.Join(place, "srv")
	ln, err := net.Listen("unix", server)
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	reached := make(chan bool, 8)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conn.Close()
			reached <- true
		}
	}()
	sock := filepath.Join(place, "gm.sock")
	lock, err := os.OpenFile(sock+".lock", os.O_WRONLY|os.O_CREATE, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		words []string
		tmux  string
	}{
		{words: []string{"-S", sock, "new-session", "-d", "-s", "gm", "/bin/sleep 5"}},
		{words: []string{"-S", filepath.Join(place, "fresh"), "new-session"}},
		{words: []string{"-S", sock, "attach", "-t", "gm"}},
		{words: []string{"-S", server, "ls"}},
		{words: []string{"-S", filepath.Join(folder, "..", "x"), "new"}},
		{words: []string{"new-session"}, tmux: sock + ",1,0"},
		{words: []string{"attach"}, tmux: server + ",1,0"},
	} {
		t.Setenv("TMUX", c.tmux)
		if call, err := ownerTmuxCommand(c.words, os.Getenv); err == nil || !strings.Contains(err.Error(), ownerTmuxOnly) {
			t.Errorf("%q (TMUX %q): start %v, %v", c.words, c.tmux, call.start, err)
		}
		var errOut bytes.Buffer
		if status := runOwnerTmux(c.words, nil, &bytes.Buffer{}, &errOut); status != 1 || !strings.Contains(errOut.String(), "smolcorp tmux: ") {
			t.Errorf("%q: status %d, %q", c.words, status, errOut.String())
		}
	}
	t.Setenv("TMUX", "")
	// The desk puts its link at the socket and lets go of the lock, as tmux's wait would have it.
	if err := os.Symlink(server, sock); err != nil {
		t.Fatal(err)
	}
	syscall.Flock(int(lock.Fd()), syscall.LOCK_UN)
	if call, err := ownerTmuxCommand([]string{"-S", sock, "new-session"}, os.Getenv); err == nil {
		t.Errorf("the link: start %v", call.start)
	}
	select {
	case <-reached:
		t.Errorf("a call reached the desk's stand-in server")
	case <-time.After(300 * time.Millisecond):
	}
	// TMUX_TMPDIR: another folder (a desk's place), a relative one, a list: refused. A link to the folder tmux's own is
	// in: the same folder, taken.
	for _, tmpdir := range []string{place, "relative", desksTmuxBase + ":" + place} {
		t.Setenv("TMUX_TMPDIR", tmpdir)
		if _, err := ownerTmuxCommand([]string{"-L", "own", "new-session"}, os.Getenv); err == nil || !strings.Contains(err.Error(), "TMUX_TMPDIR") {
			t.Errorf("TMUX_TMPDIR %q: %v", tmpdir, err)
		}
	}
	linked := filepath.Join(place, "to-base")
	if err := os.Symlink(desksTmuxBase, linked); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMUX_TMPDIR", linked)
	if call, err := ownerTmuxCommand([]string{"-L", "own", "new-session"}, os.Getenv); err != nil || !call.start || !slices.Equal(callWords(call.run.cmd.Args, 4, 5), []string{filepath.Join(folder, "own")}) {
		t.Errorf("TMUX_TMPDIR a link to tmux's own folder's: %v %v", call.run.cmd, err)
	}
	if runs := tmuxGateRuns(t, log, 0); len(runs) != 0 {
		t.Errorf("a refused call ran: %+v", runs)
	}
}

// With a real guarded tmux (SMOLCORP_TEST_TMUX, or this checkout's build): a start through `smolcorp tmux` leaves no
// SMOLCORP_TMUX_SERVER in the server's environment, in its first pane's, nor in anything the owner's start file starts
// (RT126TMUXHAND N1): its home is a temporary one, whose .tmux.conf runs a run-shell job and makes a session of its own,
// each writing its environment down, and a later call (unchecked) talks to it. The server is ended with kill-server.
func TestSmolcorpTmuxsOffNeverReachesTheServer(t *testing.T) {
	tmux := raceTmux(t)
	_, _, folder := ownerTmuxRig(t)
	bundledTmux = func() string { return tmux }
	home := os.Getenv("HOME")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", "/bin/sh")
	paneEnv, jobEnv, confPaneEnv := filepath.Join(home, "pane-env"), filepath.Join(home, "job-env"), filepath.Join(home, "conf-pane-env")
	conf := "run-shell '/usr/bin/env > " + jobEnv + "'\n" +
		"new-session -d -s fromconf '/usr/bin/env > " + confPaneEnv + "; exec /bin/sleep 60'\n"
	if err := os.WriteFile(filepath.Join(home, ".tmux.conf"), []byte(conf), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(words ...string) (string, int) {
		var out, errOut bytes.Buffer
		status := runOwnerTmux(words, nil, &out, &errOut)
		return out.String() + errOut.String(), status
	}
	if said, status := run("-L", "own", "new-session", "-d", "-s", "gm", "/usr/bin/env > "+paneEnv+"; exec /bin/sleep 60"); status != 0 {
		t.Fatalf("the start: %d %s", status, said) // tmux's own words: no environment
	}
	t.Cleanup(func() { run("-L", "own", "kill-server") })
	// Only the guard's lines are ever printed: the rest is this test's own environment.
	guardLines := func(text string) []string {
		return slices.DeleteFunc(strings.Split(text, "\n"), func(line string) bool { return !strings.Contains(line, tmuxGuardVariable) })
	}
	said, status := run("-L", "own", "show-environment", "-g")
	if status != 0 || strings.Contains(said, tmuxGuardVariable+"=") {
		t.Errorf("the server's environment (status %d) has %q", status, guardLines(said))
	}
	if said, status := run("-L", "own", "has-session", "-t", "=fromconf"); status != 0 {
		t.Errorf("the start file's session isn't there (%d): %s", status, said)
	}
	for _, file := range []string{paneEnv, jobEnv, confPaneEnv} {
		var data []byte
		for i := 0; i < 50 && len(data) == 0; i++ {
			if data, _ = os.ReadFile(file); len(data) == 0 {
				time.Sleep(100 * time.Millisecond)
			}
		}
		if len(data) == 0 {
			t.Errorf("nothing written to %s (socket %s)", file, filepath.Join(folder, "own"))
		} else if strings.Contains(string(data), tmuxGuardVariable) {
			t.Errorf("%s has the guard: %q", filepath.Base(file), guardLines(string(data)))
		}
	}
}

// --tmux, for "Remember this General Manager" (1.26.6): the session runs `smolcorp gm login -- command…`, the command
// word for word, so the login there says of itself what the same login here would.
func TestTheLoginInTmuxRunsTheCommandWordForWord(t *testing.T) {
	command := []string{"claude", "--resume", "3f2a1b4c-5d6e-4f70-8a9b-0c1d2e3f4a5b", "--append-system-prompt", "be brief", ""}
	words := loginInTmuxWords("s", "/work/wonder", "/work/bin/smolcorp", command)
	login := slices.Index(words, "login")
	if login < 0 || !slices.Equal(words[login-2:login+2], []string{"/work/bin/smolcorp", "gm", "login", "--"}) || !slices.Equal(words[login+2:], command) {
		t.Errorf("the session runs %q", words)
	}
}
