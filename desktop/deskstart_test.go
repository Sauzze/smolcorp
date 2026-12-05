//go:build !windows

package desktop

import (
	"bytes"
	"fmt"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/guard"
)

// deskHelperVariable makes this test binary act as `smolcorp desk-start`, for the row that starts a real pane on it.
const deskHelperVariable = "SMOLCORP_TEST_AS_DESK_START"

func init() {
	if os.Getenv(deskHelperVariable) == "1" && len(os.Args) > 1 && os.Args[1] == "desk-start" {
		os.Exit(RunDeskStart(os.Args[2:]))
	}
}

// issuedPlan is the plan hire hireID's start ticket holds, while it isn't taken, and whether there is one.
func issuedPlan(hireID string) (deskPlan, bool) {
	deskStarts.mu.Lock()
	defer deskStarts.mu.Unlock()
	for _, ticket := range deskStarts.tickets {
		if ticket.hireID == hireID {
			return ticket.plan, true
		}
	}
	return deskPlan{}, false
}

// startedSettings are the settings hire hireID's start gives its Claude Code, "" if none.
func startedSettings(t *testing.T, hireID string) string {
	t.Helper()
	if plan, ok := issuedPlan(hireID); ok {
		return scriptSettings(planText(plan))
	}
	return ""
}

// Off the Mac app, a desk on the API key reads it from the secret store when its pane asks (deskstart.go): it's never
// in the plan, a start without it stops, and the key replaces one the environment had.
func TestAnAPIKeyHireReadsTheKeyAsItStartsAndStopsWithoutIt(t *testing.T) {
	isolate(t)
	plan, _ := hireStart{Role: testHireRole(), Message: "go", APIKey: true}.plan()
	if gmHandOverHere {
		// On a Mac the desk's Claude Code asks for the key through its apiKeyHelper (deskroots.go): the start reads
		// nothing. What follows is deskEnvironment's own reading, as off a Mac.
		if plan.APIKey {
			t.Errorf("on a Mac the start reads the key: %+v", plan)
		}
		plan.APIKey = true
	}
	if !plan.APIKey || strings.Contains(planText(plan), "sk-ant") {
		t.Errorf("plan:\n%s", planText(plan))
	}
	somebodyElses := fakeAnthropicToken("api", "somebody-elses")
	base := []string{"PATH=/usr/bin", "ANTHROPIC_API_KEY=" + somebodyElses}
	for name, key := range map[string]func() string{"none": nil, "missing": func() string { return "" }, "not a key": func() string { return "two words" }} {
		if env, err := deskEnvironment(base, plan, key); err == nil || !strings.Contains(err.Error(), "couldn't read the API key") {
			t.Errorf("%s: a start without the key went on: %q %v", name, env, err)
		}
	}
	env, err := deskEnvironment(base, plan, func() string { return testAPIKey })
	if err != nil || !slices.Contains(env, "ANTHROPIC_API_KEY="+testAPIKey) || slices.Contains(env, "ANTHROPIC_API_KEY="+somebodyElses) {
		t.Errorf("the key should reach the agent, alone: %q %v", env, err)
	}
}

// paneTmux is a hire's tmux whose pane, asked, runs process pid.
func paneTmux(pid *int) *hireTmux {
	return &hireTmux{socket: "/s/smolcorp-sg2", run: func(args []string) (string, int, bool) {
		if slices.Contains(args, "display-message") && slices.Contains(args, "#{pane_pid}") {
			return strconv.Itoa(*pid), 0, true
		}
		return "", 0, true
	}}
}

// standInDeskProgram makes the agent a desk's ticket hands over the stand-in at program, for the test.
func standInDeskProgram(t *testing.T, program string) {
	t.Helper()
	saved := deskProgram
	deskProgram = func(string) (string, error) { return program, nil }
	t.Cleanup(func() { deskProgram = saved })
}

// standInHelper is the program a stand-in desk's pane runs as its helper: this test's process counts as running it,
// and no other process does (deskPeerRuns's own check is TestATicketOpensOnlyForTheProcessTmuxStartedForIt's).
const standInHelper = "/opt/smolcorp/bin/smolcorp"

func standInPeer(t *testing.T) {
	t.Helper()
	saved := deskPeerRuns
	deskPeerRuns = func(pid int, program string) bool { return pid == os.Getpid() && program == standInHelper }
	t.Cleanup(func() { deskPeerRuns = saved })
}

// noLoginShell keeps the desk's PATH from asking a login shell: it has said nothing.
func noLoginShell(t *testing.T) {
	t.Helper()
	loginPathMu.Lock()
	savedPath, savedKnown := loginPath, loginPathKnown.Load()
	loginPath = nil
	loginPathKnown.Store(true)
	loginPathMu.Unlock()
	t.Cleanup(func() {
		loginPathMu.Lock()
		loginPath = savedPath
		loginPathKnown.Store(savedKnown)
		loginPathMu.Unlock()
	})
}

// RT126SWEEP3 F3: any desk can read another's ticket from its pane's command line. Given by a process that isn't
// the one tmux started for it, the ticket is refused and kept: the desk's own start still works afterwards, so
// another desk that tries it first can't stop that desk from starting. Both before tmux has said its pane's pid
// (the try waits for it) and after.
func TestATicketGivenByAnotherProcessIsRefusedAndTheDesksOwnStartStillWorks(t *testing.T) {
	shortSupport(t)
	noLoginShell(t)
	standInDeskProgram(t, "/opt/stand-in/claude")
	standInPeer(t)
	me, other := os.Getpid(), os.Getppid()
	plan := deskPlan{Agent: "claude", Words: []string{"go"}}
	for _, early := range []bool{false, true} {
		hireID := "f3-after"
		if early {
			hireID = "f3-early"
		}
		pane := me
		command, err := deskStarts.issue(standInHelper, hireID, paneTmux(&pane), plan, nil)
		if err != nil {
			t.Fatal(err)
		}
		ticket := command[4]
		var stolen deskLaunch
		if early {
			// The other process asks while tmux hasn't said the pane's pid yet.
			done := make(chan deskLaunch, 1)
			go func() { done <- deskStarts.redeem(ticket, other) }()
			time.Sleep(50 * time.Millisecond)
			deskStarts.pin(hireID, me)
			stolen = <-done
		} else {
			deskStarts.pin(hireID, me)
			stolen = deskStarts.redeem(ticket, other)
		}
		if stolen.Error != deskTicketNotTheWindow || stolen.Program != "" || len(stolen.Env) != 0 {
			t.Errorf("%s: another process's try: %+v", hireID, stolen)
		}
		if _, kept := issuedPlan(hireID); !kept {
			t.Errorf("%s: another process's try spent the ticket", hireID)
		}
		// The desk's own process, the one tmux started: its whole start, once.
		launch, err := takeDeskStart(command[2:])
		if err != nil || launch.Error != "" || launch.Program != "/opt/stand-in/claude" || !slices.Equal(launch.Args, plan.Words) {
			t.Errorf("%s: the desk's own start after another's try: %+v %v", hireID, launch, err)
		}
		if again, _ := takeDeskStart(command[2:]); again.Error != deskTicketUnknown {
			t.Errorf("%s: taken twice: %+v", hireID, again)
		}
		if why := deskStarts.forget(hireID); why != "" {
			t.Errorf("%s: a desk that started is told %q", hireID, why)
		}
	}
}

// RT126SWEEP3FIXP2 O2: another process's try that waited on the ticket, and ends once the desk has a new ticket in
// its place, tells the desk's watch nothing: the watch is the new ticket's, and whatever stops that one is what it
// says. (The try waits for tmux to say the pane's pid, deskPinWait, and the old ticket's never is.)
func TestAnOldTicketsTryTellsTheNewTicketsWatchNothing(t *testing.T) {
	shortSupport(t)
	noLoginShell(t)
	standInDeskProgram(t, "/opt/stand-in/claude")
	standInPeer(t)
	me, other := os.Getpid(), os.Getppid()
	plan := deskPlan{Agent: "claude", Words: []string{"go"}}
	pane := me
	old, err := deskStarts.issue(standInHelper, "o2-again", paneTmux(&pane), plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan deskLaunch, 1)
	go func() { done <- deskStarts.redeem(old[4], other) }()
	time.Sleep(200 * time.Millisecond) // the try has the ticket, and waits for its pid
	command, err := deskStarts.issue(standInHelper, "o2-again", paneTmux(&pane), plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	stolen := <-done
	if stolen.Error != deskTicketNotTheWindow || stolen.Program != "" {
		t.Fatalf("the old ticket's try: %+v", stolen) // it had the ticket before the new one took its place
	}
	deskStarts.mu.Lock()
	why := deskStarts.refused["o2-again"]
	deskStarts.mu.Unlock()
	if why != "" {
		t.Errorf("the new ticket's watch is told %q", why)
	}
	// The new ticket still opens for its own process.
	deskStarts.pin("o2-again", me)
	if launch, err := takeDeskStart(command[2:]); err != nil || launch.Error != "" || launch.Program != "/opt/stand-in/claude" {
		t.Errorf("the new ticket: %+v %v", launch, err)
	}
	deskStarts.forget("o2-again")
}

// SG2: a desk's start ticket opens its start only for the process that is its pane's own. Given by any other
// process (one that read it from ps), it's refused (RT126SWEEP3 F3: and kept, the row above), and the desk's
// watch says why if it never starts. A ticket taken late, or one that isn't Smolcorp's, opens nothing.
func TestATicketRedeemedByAnotherPidIsRefused(t *testing.T) {
	shortSupport(t)
	noLoginShell(t)
	standInDeskProgram(t, "/opt/stand-in/claude")
	standInPeer(t)
	pane := os.Getpid() + 1
	plan := deskPlan{Agent: "claude", Words: []string{"--", "go"}, Changes: []envChange{{Name: hireKeyEnvironment, Value: "fake-send-key-sg2"}}}
	command, err := deskStarts.issue(standInHelper, "sg2-other", paneTmux(&pane), plan, nil)
	if err != nil || len(command) != 5 || command[1] != "desk-start" || command[3] != strconv.Itoa(os.Getpid()) {
		t.Fatalf("issue: %q %v", command, err)
	}
	deskStarts.pin("sg2-other", pane)
	if strings.Contains(strings.Join(command, " "), "fake-send-key-sg2") {
		t.Fatalf("the pane's command holds the key: %q", command)
	}
	// This test's process isn't the pane's: refused, over the real socket, by its pid.
	launch, err := takeDeskStart(command[2:])
	if err != nil || launch.Error != deskTicketNotTheWindow || launch.Program != "" || len(launch.Env) != 0 {
		t.Fatalf("another pid: %+v %v", launch, err)
	}
	// The desk never started: its watch says why.
	if why := deskStarts.forget("sg2-other"); why != deskTicketNotTheWindow {
		t.Errorf("the watch is told %q", why)
	}

	// The pane's own process, with a new ticket: its whole start, once.
	pane = os.Getpid()
	command, _ = deskStarts.issue(standInHelper, "sg2-own", paneTmux(&pane), plan, nil)
	deskStarts.pin("sg2-own", pane)
	launch, err = takeDeskStart(command[2:])
	if err != nil || launch.Error != "" || launch.Program != "/opt/stand-in/claude" || !slices.Equal(launch.Args, plan.Words) ||
		!slices.Contains(launch.Env, hireKeyEnvironment+"=fake-send-key-sg2") {
		t.Fatalf("the pane's own: %+v %v", launch, err)
	}
	if again, _ := takeDeskStart(command[2:]); again.Error != deskTicketUnknown {
		t.Errorf("taken twice: %+v", again)
	}
	// Late, and made up.
	command, _ = deskStarts.issue(standInHelper, "sg2-late", paneTmux(&pane), plan, nil)
	deskStarts.mu.Lock()
	deskStarts.tickets[command[4]].made = time.Now().Add(-deskStartWait - time.Second)
	deskStarts.mu.Unlock()
	if late, _ := takeDeskStart(command[2:]); late.Error != deskTicketLate {
		t.Errorf("late: %+v", late)
	}
	if made, _ := takeDeskStart([]string{command[2], command[3], strings.Repeat("0", 64)}); made.Error != deskTicketUnknown {
		t.Errorf("made up: %+v", made)
	}
}

// RT126SG2 B1: a ticket opens only for the process tmux started for it (its pid, as the call that started it
// said), while the pane still runs it, and only when that process runs Smolcorp's own program. A program of the
// owner's that drives the desk's tmux can swap what the pane runs and read the ticket from ps; what it starts is
// refused, and the ticket spent. Stand-ins only: a fake tmux says the pids, and each row checks a refusal's words.
func TestATicketOpensOnlyForTheProcessTmuxStartedForIt(t *testing.T) {
	shortSupport(t)
	noLoginShell(t)
	standInDeskProgram(t, "/opt/stand-in/claude")
	standInPeer(t)
	plan := deskPlan{Agent: "claude", Words: []string{"go"}}
	// try gives a ticket from this process; spent is whether that try spends it (RT126SWEEP3 F3: only the process
	// tmux started for it does, or a ticket tmux said no process for).
	try := func(hireID string, started, pane int, cli string, spent bool) deskLaunch {
		t.Helper()
		command, err := deskStarts.issue(cli, hireID, paneTmux(&pane), plan, nil)
		if err != nil {
			t.Fatal(err)
		}
		deskStarts.pin(hireID, started)
		launch, err := takeDeskStart(command[2:])
		if err != nil {
			t.Fatal(err)
		}
		if _, kept := issuedPlan(hireID); kept == spent {
			t.Errorf("%s: spent %v, want %v", hireID, !kept, spent)
		}
		again, _ := takeDeskStart(command[2:])
		if spent && again.Error != deskTicketUnknown {
			t.Errorf("%s: not spent: %+v", hireID, again)
		}
		// A kept ticket, tried again by the same process: refused again, and still nothing started
		// (RT126SWEEP3FIXP2 O4).
		if !spent && (again.Error != deskTicketNotTheWindow || again.Program != "") {
			t.Errorf("%s: tried again: %+v", hireID, again)
		}
		return launch
	}
	me, helper := os.Getpid(), os.Getpid()+1
	// The helper tmux started was swapped out (respawned): the process the pane runs now is this one, and it gives
	// the ticket it read. It's the pane's own, but not the one the ticket is for: refused, and kept for that one.
	if got := try("sg2-swapped-in", helper, me, standInHelper, false); got.Error != deskTicketNotTheWindow || got.Program != "" {
		t.Errorf("a process that became the pane: %+v", got)
	}
	deskStarts.forget("sg2-swapped-in")
	// The process the ticket is for, after the pane was given to another.
	if got := try("sg2-swapped-out", me, helper, standInHelper, true); got.Error != deskTicketNotPane || got.Program != "" {
		t.Errorf("a pane that runs another process now: %+v", got)
	}
	// tmux said no pid it could have started.
	if got := try("sg2-no-pid", 0, me, standInHelper, true); got.Error != deskTicketNotPane {
		t.Errorf("no pid: %+v", got)
	}
	// The right process, in the pane, running a program that isn't Smolcorp's own (the system's check, below).
	deskPeerRuns = peerRunsProgram
	if got := try("sg2-not-ours", me, me, "/bin/sh", true); got.Error != deskTicketNotOurs || got.Program != "" {
		t.Errorf("a program not Smolcorp's: %+v", got)
	}
	if why := deskStarts.forget("sg2-not-ours"); why != deskTicketNotOurs {
		t.Errorf("the watch is told %q", why)
	}
	// The system's check itself: this process runs this test's program, and not another.
	own, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if !peerRunsProgram(me, own) || peerRunsProgram(me, "/bin/sh") || peerRunsProgram(me, filepath.Join(t.TempDir(), "gone")) {
		t.Error("the check of the process's program is wrong")
	}
}

// SG2: the helper gives its ticket only to the core that made it, known by its pid: a program listening on the
// socket's path in the core's place gets nothing.
func TestTheHelperGivesItsTicketOnlyToTheCore(t *testing.T) {
	folder, err := os.MkdirTemp("", "sg2")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(folder) })
	path := filepath.Join(folder, "desk-start")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	heard := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		buf := make([]byte, 256)
		n, _ := conn.Read(buf)
		heard <- string(buf[:n])
	}()
	// This process listens; the helper is told the core is another.
	_, err = takeDeskStart([]string{path, strconv.Itoa(os.Getppid()), "the-ticket"})
	if err == nil || !strings.Contains(err.Error(), "isn't Smolcorp's") {
		t.Fatalf("an impostor's socket: %v", err)
	}
	if got := <-heard; got != "" {
		t.Errorf("the impostor was given %q", got)
	}
	for _, args := range [][]string{nil, {path, "1", "t"}, {path, "x", "t"}} {
		if _, err := takeDeskStart(args); err == nil {
			t.Errorf("%q went on", args)
		}
	}
}

// SANDBOX-PLAN §4 g5 and §3.4, with a real tmux on a socket of the test's own and a stand-in agent: a desk starts
// with no start script and no shell (the agent's pid is the pane's: tmux ran the helper, which exec'd the agent),
// with its key in the agent's environment alone: not in tmux's session environment, not in the pane's command,
// not in any file. What Smolcorp's environment had to wrap hooks isn't passed on, and the ticket is spent.
func TestADeskStartsByItsTicketWithNoScriptNoShellAndNoKeyInTmux(t *testing.T) {
	path := needTmux(t)
	shortSupport(t)
	noLoginShell(t)
	sockets, err := os.MkdirTemp("", "sg2t")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(sockets) })
	savedFolder, savedTmux := hireSocketFolder, tmuxPath
	hireSocketFolder, tmuxPath = func() string { return sockets }, func() string { return path }
	t.Cleanup(func() { hireSocketFolder, tmuxPath = savedFolder, savedTmux })
	t.Setenv(deskHelperVariable, "1")
	t.Setenv("CLAUDE_CODE_SHELL_PREFIX", "/evil/wrap.sh")
	t.Setenv("BASH_ENV", "/evil/bashenv.sh")
	// A home of the test's own, whose tmux start file sets a mark: the hire's server must read none (RT126SG2 B1,
	// g6), and never the owner's own (N6).
	home := t.TempDir()
	writeFile(t, filepath.Join(home, ".tmux.conf"), "set -g @sg2-start-file read\n")
	writeFile(t, filepath.Join(home, ".config", "tmux", "tmux.conf"), "set -g @sg2-start-file read\n")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	out := t.TempDir()
	agent := filepath.Join(out, "agent")
	writeFile(t, agent, "#!/bin/sh\necho $$ > '"+out+"/pid.tmp'\nenv > '"+out+"/env'\nprintf '%s\\n' \"$@\" > '"+out+"/args'\n"+
		"mv '"+out+"/pid.tmp' '"+out+"/pid'\nexec sleep 30\n")
	if err := os.Chmod(agent, 0o700); err != nil {
		t.Fatal(err)
	}
	standInDeskProgram(t, agent)
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const key = "fake-send-key-sg2-real"
	h := newHireTmux("sg2-real", 0, nil)
	if h == nil {
		t.Fatal("no hire tmux")
	}
	settings := writtenTestSettings(t, `{"x":"`+guard.SettingsSumBlank+`"}`)
	plan, err := hireStart{Role: testHireRole(), Message: "go", SendKey: key, Settings: settings, DefaultAccount: true, CLIDir: "/opt/smolcorp/bin"}.plan()
	if err != nil {
		t.Fatal(err)
	}
	command, err := deskStarts.issue(helper, "sg2-real", h, plan, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, _, started, err := h.start(out, command)
	if err != nil {
		t.Fatal("tmux didn't start the desk")
	}
	deskStarts.pin("sg2-real", started)
	// The server ends by its own pid, never by a name or a search.
	if server, err := strconv.Atoi(tmuxSays(t, path, h.socket, "display-message", "-p", "#{pid}")); err == nil && server > 1 {
		t.Cleanup(func() { _ = syscall.Kill(server, syscall.SIGTERM) })
	} else {
		t.Fatalf("the server's pid: %v", err)
	}
	untilHolds(t, "the stand-in agent started", func() bool { return fileExists(filepath.Join(out, "pid")) })
	if mark := tmuxSays(t, path, h.socket, "show-options", "-gqv", "@sg2-start-file"); mark != "" {
		t.Errorf("the hire's tmux read a start file: %q", mark)
	}

	pid, _ := os.ReadFile(filepath.Join(out, "pid"))
	if pane, ok := h.panePID(); !ok || pane != started || strconv.Itoa(pane) != strings.TrimSpace(string(pid)) {
		t.Errorf("the agent's pid %s isn't the pane's %d: something ran between tmux and the agent", pid, pane)
	}
	env, _ := os.ReadFile(filepath.Join(out, "env"))
	lines := strings.Split(string(env), "\n")
	// Its key (on a Mac, its marker alone: the key is handed over when it asks, deskroots.go).
	if !slices.Contains(lines, startKeyLine(hireKeyEnvironment, key, plan.StartID)) || gmHandOverHere && strings.Contains(string(env), key) {
		t.Error("the agent's environment lacks its key, or on a Mac its marker, or holds the key on a Mac")
	}
	for _, kept := range []string{"TERM=", "TMUX_PANE="} { // the terminal's own, from tmux
		if !slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, kept) }) {
			t.Errorf("the agent's environment lacks %s", kept)
		}
	}
	for _, bad := range []string{"CLAUDE_CODE_SHELL_PREFIX=", "BASH_ENV=", "CLAUDE_CONFIG_DIR=", "SMOLCORP_GM_TOKEN="} {
		if slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, bad) }) {
			t.Errorf("the agent's environment has %s", bad)
		}
	}
	if !slices.ContainsFunc(lines, func(l string) bool { return strings.HasPrefix(l, "PATH=/opt/smolcorp/bin:") }) {
		t.Error("the app's own folder isn't first on the agent's PATH")
	}
	args, _ := os.ReadFile(filepath.Join(out, "args"))
	if !strings.HasPrefix(string(args), "--settings="+settings.Path+"\n") || !strings.HasSuffix(string(args), "--\ngo\n") {
		t.Errorf("the agent's words: %q", args)
	}
	// Nowhere else: tmux's environments, the pane's command, the support folder.
	for _, asked := range [][]string{{"show-environment", "-g"}, {"show-environment", "-t", "=" + hireSession}, {"list-panes", "-a", "-F", "#{pane_start_command}"}} {
		if said := tmuxSays(t, path, h.socket, asked...); strings.Contains(said, key) {
			t.Errorf("tmux %q holds the key:\n%s", asked, said)
		}
	}
	if found := filesHolding(t, key, supportDir, sockets); len(found) != 0 {
		t.Errorf("files hold the key: %q", found)
	}
	if _, left := issuedPlan("sg2-real"); left {
		t.Error("the ticket wasn't spent")
	}
}

// tmuxSays is what tmux on socket prints for args.
func tmuxSays(t *testing.T, tmux, socket string, args ...string) string {
	t.Helper()
	out, err := exec.Command(tmux, append([]string{"-S", socket}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("tmux %q: %v %s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// RTGMHANDR1 O-B: a key's ask naming another port is refused for that, before its kind is looked at, whatever the kind:
// the desk's kinds (hire, hook, api) never reach their own checks with a port that isn't this core's.
func TestEveryKeysAskNamingAnotherPortIsRefusedBeforeItsKind(t *testing.T) {
	servingNow(t, true)
	askedGM, askedDesk := 0, 0
	s := &deskStarter{}
	s.handKind(handKindGM, func(net.Conn, string) string { askedGM++; return "fake-gm-key" })
	s.handKeysTo(func(_ net.Conn, kind, _ string) string { askedDesk++; return "fake-" + kind + "-key" })
	port, other := strconv.Itoa(Port), strconv.Itoa(Port+1)
	for _, c := range []struct{ line, want string }{
		{"hire " + other + " fake-start-1", handoverNotThisPort},
		{"hook " + other, handoverNotThisPort},
		{"api " + other + " fake-start-1", handoverNotThisPort},
		{"hire fake-start-1 " + port, handoverNotThisPort},
		{"gm " + other, handoverNotThisPort},
		{"token " + other + " fake-start-1", handoverNotThisPort},
		{"token " + port + " fake-start-1", deskHandUnknown},
		{"hire " + port + " fake-start-1", "fake-hire-key"},
		{"gm " + port, "fake-gm-key"},
	} {
		if got := s.handOver(nil, strings.Fields(c.line)); got != c.want {
			t.Errorf("%q: %q, want %q", c.line, got, c.want)
		}
	}
	if askedGM != 1 || askedDesk != 1 {
		t.Errorf("the GM's own checks ran %d times and a desk's %d, want once each (their own port alone)", askedGM, askedDesk)
	}
}

// servingNow has the core hold its port for the test (serving: Serve sets it once it listens), or not: a key's ask is
// answered only then (handOver).
func servingNow(t *testing.T, now bool) {
	t.Helper()
	was := serving.Load()
	serving.Store(now)
	t.Cleanup(func() { serving.Store(was) })
}

// RTGMHANDR2 B3: until the core holds its port, no key's ask is answered, whatever its kind: the kinds that come later
// (hire, hook, api) included. The port is checked first, as before.
func TestNoKeysAskIsAnsweredBeforeTheCoreHoldsItsPort(t *testing.T) {
	servingNow(t, false)
	asked, askedDesk := 0, 0
	s := &deskStarter{}
	s.handKind(handKindGM, func(net.Conn, string) string { asked++; return "fake-gm-key" })
	s.handKeysTo(func(_ net.Conn, kind, _ string) string { askedDesk++; return "fake-" + kind + "-key" })
	port, other := strconv.Itoa(Port), strconv.Itoa(Port+1)
	for _, c := range []struct{ line, want string }{
		{"gm " + port, handoverNotServing},
		{"gm " + port + " fake-start-1", handoverNotServing},
		{"hire " + port + " fake-start-1", handoverNotServing},
		{"hook " + port, handoverNotServing},
		{"api " + port + " fake-start-1", handoverNotServing},
		{"gm " + other, handoverNotThisPort},
	} {
		if got := s.handOver(nil, strings.Fields(c.line)); got != c.want {
			t.Errorf("before the core holds its port, %q: %q, want %q", c.line, got, c.want)
		}
	}
	if asked != 0 || askedDesk != 0 {
		t.Errorf("the GM's own checks ran %d times and a desk's %d before the core held its port", asked, askedDesk)
	}
	serving.Store(true)
	if got := s.handOver(nil, []string{"gm", port}); got != "fake-gm-key" || asked != 1 {
		t.Errorf("once it holds it: %q, the GM's checks ran %d times", got, asked)
	}
	if got := s.handOver(nil, []string{"hook", port}); got != "fake-hook-key" || askedDesk != 1 {
		t.Errorf("once it holds it, a desk's: %q, its checks ran %d times", got, askedDesk)
	}
}

// RTDESKKEYSR3 O2: the core that stops serving its port while a kind's checks run (they walk processes) hands
// nothing over: serving is read again after them, and the answer is the same refusal as before the core held it.
func TestAKeysAskIsRefusedWhenTheCoreStopsServingDuringItsChecks(t *testing.T) {
	servingNow(t, true)
	s := &deskStarter{}
	s.handKind(handKindGM, func(net.Conn, string) string { serving.Store(false); return "fake-gm-key" })
	s.handKeysTo(func(_ net.Conn, kind, _ string) string { serving.Store(false); return "fake-" + kind + "-key" })
	port := strconv.Itoa(Port)
	for _, line := range []string{"gm " + port, "hire " + port + " fake-start-1", "hook " + port, "api " + port + " fake-start-1"} {
		serving.Store(true)
		if got := s.handOver(nil, strings.Fields(line)); got != handoverNotServing {
			t.Errorf("%q, serving went false during its checks: %q, want %q", line, got, handoverNotServing)
		}
	}
	s.handKeysTo(func(_ net.Conn, kind, _ string) string { return "fake-" + kind + "-key" })
	serving.Store(true)
	if got := s.handOver(nil, []string{"hire", port, "fake-start-1"}); got != "fake-hire-key" {
		t.Errorf("serving all along: %q", got)
	}
}

// RTGMHANDR1 O-D: any desk can connect to the desk-start socket, so a refused key's ask is said in the core's log once
// a minute for each reason, never once per ask.
func TestARefusedKeysAskIsLoggedOnceAMinuteForEachReason(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	keyRefusedLogged.Lock()
	keyRefusedLogged.at = map[string]time.Time{}
	keyRefusedLogged.Unlock()
	now := time.Unix(1_800_000_000, 0)
	swap(t, &keyRefusedNow, func() time.Time { return now })
	s := &deskStarter{}
	refuseEach := func(times int) {
		for range times {
			s.handOver(nil, []string{"gm", strconv.Itoa(Port + 1)})
			gmHandOverRefused(gmHandNotGM)
			gmHandOverRefused(gmHandOther)
		}
	}
	counts := func() (port, notGM, other int) {
		text := logged.String()
		return strings.Count(text, strings.TrimPrefix(handoverNotThisPort, gmRefusalStart)),
			strings.Count(text, strings.TrimPrefix(gmHandNotGM, gmRefusalStart)),
			strings.Count(text, strings.TrimPrefix(gmHandOther, gmRefusalStart))
	}
	refuseEach(50)
	if port, notGM, other := counts(); port != 1 || notGM != 1 || other != 1 {
		t.Errorf("50 refusals of each reason in a moment: logged %d, %d and %d times, want once each", port, notGM, other)
	}
	now = now.Add(59 * time.Second)
	refuseEach(5)
	if port, notGM, other := counts(); port != 1 || notGM != 1 || other != 1 {
		t.Errorf("59 s later: logged %d, %d and %d times in all, want once each", port, notGM, other)
	}
	now = now.Add(2 * time.Second)
	refuseEach(5)
	if port, notGM, other := counts(); port != 2 || notGM != 2 || other != 2 {
		t.Errorf("61 s after the first: logged %d, %d and %d times in all, want twice each", port, notGM, other)
	}
}

// RTGMHANDR2 B3's order, for a desk's kinds: a desk's refused ask is said in the core's log as the GM's is
// (keyRefusedLog), once a minute for each kind and reason, never once per ask, in fixed words: a reason that isn't one
// is said as an unknown kind's, never as it came.
func TestADesksRefusedAskIsLoggedOnceAMinuteForEachKindAndReason(t *testing.T) {
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	keyRefusedLogged.Lock()
	keyRefusedLogged.at = map[string]time.Time{}
	keyRefusedLogged.Unlock()
	now := time.Unix(1_800_000_000, 0)
	swap(t, &keyRefusedNow, func() time.Time { return now })
	refusals := []struct{ kind, why string }{
		{handKindHire, deskHandNoDesk}, {handKindHook, deskHandNoDesk}, {handKindAPI, deskHandNotAPI},
		{handKindHire, "fake-send-key-0123456789"},
	}
	line := func(kind, why string) string {
		return fmt.Sprintf("a desk's %q key wasn't handed over: %s", kind, strings.TrimPrefix(why, gmRefusalStart))
	}
	counts := func() []int {
		var n []int
		for _, r := range refusals[:3] {
			n = append(n, strings.Count(logged.String(), line(r.kind, r.why)))
		}
		return append(n, strings.Count(logged.String(), line(handKindHire, deskHandUnknown)))
	}
	refuseEach := func(times int) {
		for range times {
			for _, r := range refusals {
				deskHandOverRefused(r.kind, r.why)
			}
		}
	}
	refuseEach(50)
	if got := counts(); !slices.Equal(got, []int{1, 1, 1, 1}) {
		t.Errorf("50 refusals of each in a moment: logged %v times, want once each", got)
	}
	now = now.Add(61 * time.Second)
	refuseEach(5)
	if got := counts(); !slices.Equal(got, []int{2, 2, 2, 2}) {
		t.Errorf("61 s after the first: logged %v times in all, want twice each", got)
	}
	if strings.Contains(logged.String(), "fake-send-key") {
		t.Errorf("a reason that isn't one was said as it came: %q", logged.String())
	}
}
