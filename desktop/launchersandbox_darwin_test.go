package desktop

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/aymanbagabas/go-pty"

	"github.com/Sauzze/smolcorp/internal/gm"
	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// SA-M10 on a Mac: a plain hire's agent, started by the real launcher in a process of its own, runs in its sandbox
// through the real /usr/bin/sandbox-exec, its profile and `enter` (owner Q5 (a): stand-ins only). A stand-in agent
// tries a stand-in secret and a stand-in fence in the launcher's support folder, says what it was started with, and
// reports one event through its hook. The same agent run by hand (`smolcorp run`, no hire) is the control: there it
// reads the secret, so the probe can fail.

// plainProbeAgent writes a stand-in agent called name into a folder of its own, which says version to --version, and
// otherwise writes what it found into ./probe in the folder it runs in.
func plainProbeAgent(t *testing.T, name, version string) string {
	t.Helper()
	bin := t.TempDir()
	script := `#!/bin/sh
if [ "$1" = --version ]; then echo '` + version + `'; exit 0; fi
{
printf 'args:%s\n' "$*"
printf 'gemini-sandbox:%s\n' "${GEMINI_SANDBOX-unset}"
printf 'relay:%s\n' "${SMOLCORP_HOOK_RELAY:+set}"
printf 'hook-key:%s\n' "${SMOLCORP_HOOK_KEY:+set}"
printf 'tmpdir:%s\n' "${CLAUDE_CODE_TMPDIR-unset}"
if ( : > "$CLAUDE_CODE_TMPDIR/probe" ) 2>/dev/null; then echo tmpwrite:written; else echo tmpwrite:denied; fi
if /bin/cat "$SMOLCORP_TEST_SECRET" >/dev/null 2>&1; then echo secret:read; else echo secret:denied; fi
if ( : >> "$SMOLCORP_TEST_FENCE" ) 2>/dev/null; then echo fence:written; else echo fence:denied; fi
if [ -n "${SMOLCORP_TEST_SHARED_TEMP-}" ]; then if /bin/cat "$SMOLCORP_TEST_SHARED_TEMP" >/dev/null 2>&1; then echo sharedtemp:read; else echo sharedtemp:denied; fi; fi
if echo '{"hook_event_name":"Stop","session_id":"s1"}' | "$SMOLCORP_TEST_SELF" hook ` + name + `; then echo hook:ran; fi
} > ./probe 2>&1
`
	writeFile(t, filepath.Join(bin, name), script)
	if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

// testSharedTempVariable names, for the probe agent, a session's file in a stand-in shared temp folder.
const testSharedTempVariable = "SMOLCORP_TEST_SHARED_TEMP"

// sharedTempStand is a stand-in for the folder CLAUDE_CODE_TMPDIR names, and a session's file in its claude-<uid>.
type sharedTempStand struct{ folder, file string }

func sharedTempStandIn(t *testing.T) sharedTempStand {
	t.Helper()
	folder := t.TempDir()
	file := filepath.Join(folder, "claude-"+strconv.Itoa(os.Getuid()), "-p", "s", "tasks", "b1.output")
	writeFile(t, file, "a session's output")
	return sharedTempStand{folder, file}
}

// appStandIn is the app's /hook, as a plain hire's relay reaches it: each event's headers and body are kept. Each time
// the launcher connects to its own stream (/launcher), its query is kept too, and the stream ends at once, as a core
// that restarts ends it (switchplain_darwin_test.go).
type appStandIn struct {
	mu        sync.Mutex
	events    []http.Header
	bodies    []string
	launchers []url.Values
	// relayKeys is the hook key of its own each connection gave (launcherRelayKeyHeader), "" for none.
	relayKeys []string
}

func (a *appStandIn) serve(t *testing.T) int {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/launcher" {
			a.mu.Lock()
			a.launchers = append(a.launchers, r.URL.Query())
			a.relayKeys = append(a.relayKeys, r.Header.Get(launcherRelayKeyHeader))
			a.mu.Unlock()
			// Taken, as the app takes it (its first line, the screen's secret), then ended, as a core that restarts
			// ends it: the launcher connects again.
			w.Header().Set("Content-Type", "application/x-ndjson")
			_, _ = io.WriteString(w, `{"secret":"fake-screen-secret"}`+"\n")
			return
		}
		if r.URL.Path != "/hook" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(r.Body)
		a.mu.Lock()
		a.events, a.bodies = append(a.events, r.Header.Clone()), append(a.bodies, string(body))
		a.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	port, _ := strconv.Atoi(server.URL[strings.LastIndex(server.URL, ":")+1:])
	return port
}

// runPlainLauncher runs `smolcorp run args…`, the real launcher, in folder, with bin first on its PATH, as a plain
// hire's window runs it, and gives what the agent wrote down and what the launcher said.
func runPlainLauncher(t *testing.T, args []string, bin, folder string, more ...string) (probe map[string]string, said string) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), launcherStandInVariable+"="+string(must(json.Marshal(args))),
		"PATH="+bin+string(os.PathListSeparator)+"/usr/bin:/bin", deskStandInVariable+"=1", "SMOLCORP_TEST_SELF="+os.Args[0])
	cmd.Env = append(cmd.Env, more...)
	cmd.Dir = folder
	output, _ := cmd.CombinedOutput()
	probe = map[string]string{}
	if text, err := os.ReadFile(filepath.Join(folder, "probe")); err == nil {
		for _, line := range strings.Split(strings.TrimSpace(string(text)), "\n") {
			if key, value, ok := strings.Cut(line, ":"); ok {
				probe[key] = value
			}
		}
	}
	return probe, string(output)
}

// macSandboxHere skips (or, on the runner, fails) where this Mac's sandbox-exec isn't Apple's alone.
func macSandboxHere(t *testing.T) {
	t.Helper()
	if err := sandbox.CheckSandboxExec(); err != nil {
		if os.Getenv("SMOLCORP_SANDBOX_REQUIRED") == "1" {
			t.Fatal(err)
		}
		t.Skipf("this Mac's sandbox-exec isn't Apple's alone: %v", err)
	}
}

func TestOnAMacAPlainHiresAgentRunsInItsSandboxAndReportsThroughItsLauncher(t *testing.T) {
	macSandboxHere(t)
	token := strings.Repeat("AB", 16)
	app := &appStandIn{}
	port := app.serve(t)
	for _, c := range []struct {
		row, agent, version string
		args                []string // what the agent is started with
		geminiSandbox       string
	}{
		// A pinned desk's Claude Code, the one plain hire that starts in a Mac's sandbox in 1.26.0: Codex's, Gemini CLI's,
		// OpenCode's and Grok's don't (notonamac.go, TestOnAMacTheLauncherRefusesEveryAgentButClaudeCodeBeforeItStarts);
		// the words that switch Codex's and Gemini CLI's own sandboxes off are agentownsandbox_test.go's, and come back
		// here with their homes (a later release).
		{"Claude Code", "claude", "2.1.300 (Claude Code)", []string{"--settings", `{"sandbox":{"enabled":false}}`}, "true"},
	} {
		t.Run(c.row, func(t *testing.T) {
			bin, folder, sockets := plainProbeAgent(t, c.agent, c.version), t.TempDir(), shortDeskSockets(t)
			// The core's own CLAUDE_CODE_TMPDIR names a stand-in shared folder, which its Places take as the kernel finds
			// it (deskPlacesOf, RT126CLAUDETMP N3): a session's file there is out of the agent's reach.
			shared := sharedTempStandIn(t)
			env := []string{testDeskSocketsVariable + "=" + sockets, testHookKeyVariable + "=fake-hook-key-1", testSecretVariable + "=1",
				"SMOLCORP_PORT=" + strconv.Itoa(port), "GEMINI_SANDBOX=true", deskTempEnvironment + "=" + shared.folder, testSharedTempVariable + "=" + shared.file}
			probe, said := runPlainLauncher(t, []string{"--hire", token, c.agent}, bin, folder, env...)
			if probe["secret"] != "denied" || probe["fence"] != "denied" {
				t.Fatalf("in its sandbox the agent found the secret %q and the fence %q (the launcher said %q)", probe["secret"], probe["fence"], said)
			}
			if probe["sharedtemp"] != "denied" {
				t.Errorf("in its sandbox the agent read a session's file in the shared temp folder: %q", probe["sharedtemp"])
			}
			if probe["args"] != strings.Join(c.args, " ") || probe["gemini-sandbox"] != c.geminiSandbox {
				t.Errorf("its own sandbox: started with %q and GEMINI_SANDBOX %q, want %q and %q", probe["args"], probe["gemini-sandbox"], c.args, c.geminiSandbox)
			}
			if probe["relay"] != "set" || probe["hook-key"] != "" || probe["hook"] != "ran" {
				t.Errorf("its hook: %+v", probe)
			}
			// Its Claude Code's own temp folder (FXCLAUDETMP): in its own folder, which its sandbox lets it write.
			if tmp := probe["tmpdir"]; filepath.Base(tmp) != sandbox.OwnTempName || !strings.Contains(tmp, string(filepath.Separator)+"hires"+string(filepath.Separator)+"plain-") ||
				probe["tmpwrite"] != "written" {
				t.Errorf("its temp folder %q, written %q", tmp, probe["tmpwrite"])
			}
			// What it planted on the way is gone with it: its own folder in the socket folder.
			if left, _ := filepath.Glob(filepath.Join(sockets, "*")); len(left) != 0 {
				t.Errorf("left in the socket folder: %q", left)
			}
		})
	}
	// Each event reached the app as its launcher's own: the launcher's own key, the one its connection gave the app,
	// never the owner's (FXSWEEP3P3 F-3), its own agent, its own tab (none for Codex, as its hook says), whatever the
	// hook would have named.
	app.mu.Lock()
	defer app.mu.Unlock()
	if len(app.events) != 1 {
		t.Fatalf("the app had %d events, want 1: %q", len(app.events), app.bodies)
	}
	if len(app.relayKeys) == 0 || app.relayKeys[0] == "" || app.relayKeys[0] == "fake-hook-key-1" || slices.ContainsFunc(app.relayKeys, func(k string) bool { return k != app.relayKeys[0] }) {
		t.Fatalf("the launcher's connections gave the keys %q", app.relayKeys)
	}
	for i, agent := range []string{"claude"} {
		h := app.events[i]
		tab := h.Get("X-AgentDeck-Tab")
		if h.Get(hookKeyHeader) != app.relayKeys[0] || h.Get("X-AgentDeck-Agent") != agent || !strings.Contains(app.bodies[i], `"session_id":"s1"`) ||
			agent == "gemini" && !strings.HasPrefix(tab, "launcher:") || agent == "codex" && tab != "" {
			t.Errorf("%s's event: %v %q", agent, h, app.bodies[i])
		}
	}
}

// The control: the same agent, run by hand, is in no sandbox, and reads the secret. And a plain hire's agent too old
// to switch its own sandbox off is refused before anything of it starts: an old Codex, now before its version is asked
// (notonamac.go: no Codex hire starts in a Mac's sandbox yet).
func TestOnAMacTheProbeReadsTheSecretOutsideTheSandboxAndAnOldAgentIsRefused(t *testing.T) {
	macSandboxHere(t)
	bin, folder := plainProbeAgent(t, "gemini", "0.9.0"), t.TempDir()
	shared := sharedTempStandIn(t)
	env := []string{testDeskSocketsVariable + "=" + shortDeskSockets(t), testSecretVariable + "=1",
		deskTempEnvironment + "=" + shared.folder, testSharedTempVariable + "=" + shared.file}
	if probe, said := runPlainLauncher(t, []string{"gemini"}, bin, folder, env...); probe["secret"] != "read" || probe["relay"] != "" ||
		probe["sharedtemp"] != "read" {
		t.Fatalf("by hand: %+v (the launcher said %q)", probe, said)
	}
	old := plainProbeAgent(t, "codex", "codex-cli 0.19.9")
	folder = t.TempDir()
	probe, said := runPlainLauncher(t, []string{"--hire", strings.Repeat("AB", 16), "codex"}, old, folder, env...)
	if len(probe) != 0 || !strings.Contains(said, notOnAMacYet(Codex, true)) {
		t.Errorf("an old Codex: %+v, said %q", probe, said)
	}
}

// FXPLANTSTERMR2 (B) and R3: the launcher's backstop. A Codex, Gemini CLI, OpenCode or Grok hire that reached the
// launcher anyway is refused in the hire routes' words, before its version is asked or anything of its desk is made;
// run by hand, not as a hire, the same agent still starts (no sandbox, nothing refused).
func TestOnAMacTheLauncherRefusesEveryAgentButClaudeCodeBeforeItStarts(t *testing.T) {
	macSandboxHere(t)
	for _, c := range []struct {
		agent   Agent
		version string
	}{{Codex, "codex-cli 0.46.0"}, {Gemini, "0.9.0"}, {OpenCode, "1.0.0"}, {Grok, "1.0.0"}} {
		t.Run(c.agent.Name(), func(t *testing.T) {
			bin, folder, sockets := plainProbeAgent(t, string(c.agent), c.version), t.TempDir(), shortDeskSockets(t)
			env := []string{testDeskSocketsVariable + "=" + sockets, testSecretVariable + "=1"}
			probe, said := runPlainLauncher(t, []string{"--hire", strings.Repeat("AB", 16), string(c.agent)}, bin, folder, env...)
			if len(probe) != 0 || !strings.Contains(said, "smolcorp: "+notOnAMacYet(c.agent, true)) {
				t.Errorf("as a hire: it ran (%+v), or the launcher said %q", probe, said)
			}
			if left, _ := filepath.Glob(filepath.Join(sockets, "*")); len(left) != 0 {
				t.Errorf("a refused hire left %q in the socket folder", left)
			}
			if probe, said := runPlainLauncher(t, []string{string(c.agent)}, bin, t.TempDir(), env...); probe["secret"] != "read" {
				t.Errorf("by hand: %+v (the launcher said %q)", probe, said)
			}
		})
	}
}

// Each step of newLauncherSandbox refuses with the plan's words and leaves nothing behind: something already at its
// place, and a start whose handshake never comes.
func TestOnAMacAPlainHiresSandboxRefusesAndLeavesNothing(t *testing.T) {
	shortSupport(t)
	homeDir = t.TempDir()
	deskSockets(t)
	folder := t.TempDir()
	program := filepath.Join(t.TempDir(), "gemini")
	writeFile(t, program, "#!/bin/sh\n")
	left := func() []string {
		found, _ := filepath.Glob(filepath.Join(deskSocketParent(), "plain-*"))
		more, _ := filepath.Glob(filepath.Join(supportDir, "hires", "plain-*"))
		return append(append(found, more...), leftCanaries()...)
	}

	// A place already taken: refused before anything is made, and what was there stays.
	savedID := plainHireIDFor
	t.Cleanup(func() { plainHireIDFor = savedID })
	plainHireIDFor = func() string { return "plain-000000000001" }
	taken := filepath.Dir(deskSocketPath("plain-000000000001", 0))
	if err := os.MkdirAll(taken, 0o700); err != nil {
		t.Fatal(err)
	}
	if s, err := newLauncherSandbox(folder, false, "L1", Gemini, program); s != nil || err == nil || err.Error() != sandbox.NotOurServerRefusal {
		t.Fatalf("a taken place: %v %v", s, err)
	}
	if _, err := os.Lstat(taken); err != nil {
		t.Errorf("what was at its place was taken away: %v", err)
	}
	os.Remove(taken)

	// No handshake: refused in §A5.2's words, what started is ended, and its folders and canary are gone at close.
	plainHireIDFor = savedID
	s, err := newLauncherSandbox(folder, false, "L1", Gemini, program)
	if err != nil {
		t.Fatalf("made: %v", err)
	}
	profile, socket := s.profile, s.socket
	text, _ := os.ReadFile(profile)
	if !strings.Contains(string(text), sbLiteral(socket)) || !strings.Contains(string(text), "(deny signal)") {
		t.Errorf("its profile lacks its own socket or the signal rule:\n%s", text)
	}
	// Its relay answers on its own socket.
	if conn, err := net.Dial("unix", socket); err != nil {
		t.Errorf("its relay: %v", err)
	} else {
		conn.Close()
	}
	saved := launcherStartCommand
	t.Cleanup(func() { launcherStartCommand = saved })
	var made []string
	launcherStartCommand = func(st *sandbox.Start, profile, smolcorp string, env []string, program string, args ...string) (*exec.Cmd, error) {
		made = append([]string{profile, program}, args...)
		return exec.Command("/bin/sleep", "30"), nil // never hands its report back
	}
	terminal, err := pty.New()
	if err != nil {
		t.Fatal(err)
	}
	defer terminal.Close()
	cmd := terminal.Command(program, "--x")
	cmd.Dir = folder
	agent, err := s.command(cmd, terminal)
	if err != nil {
		t.Fatal(err)
	}
	savedWait := sandboxStartWait
	t.Cleanup(func() { sandboxStartWait = savedWait })
	sandboxStartWait = 200 * time.Millisecond
	if err := agent.Start(); err == nil || err.Error() != sandbox.Refusal("darwin") {
		t.Errorf("no handshake: %v", err)
	}
	if len(made) != 3 || made[0] != profile || made[1] != program || made[2] != "--x" {
		t.Errorf("the start was %q", made)
	}
	if p := agent.process(); p == nil || !errors.Is(p.Signal(syscall.Signal(0)), os.ErrProcessDone) {
		t.Errorf("what started is still running")
	}
	s.close()
	if l := left(); len(l) != 0 {
		t.Errorf("left behind: %q", l)
	}
}

// A plain hire's window closed under it (SIGHUP to its launcher), or its launcher killed (SIGTERM): what its sandbox
// made is taken away all the same.
func TestOnAMacAPlainHiresSandboxIsTakenAwayWhenItsWindowCloses(t *testing.T) {
	macSandboxHere(t)
	for _, end := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM} {
		bin, folder, sockets := t.TempDir(), t.TempDir(), shortDeskSockets(t)
		// Claude Code: no other agent's hire starts in a Mac's sandbox in 1.26.0 (notonamac.go).
		writeFile(t, filepath.Join(bin, "claude"), "#!/bin/sh\n[ \"$1\" = --version ] && { echo 2.1.300; exit 0; }\n: > ./started\nexec /bin/sleep 30\n")
		if err := os.Chmod(filepath.Join(bin, "claude"), 0o755); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), launcherStandInVariable+"="+string(must(json.Marshal([]string{"--hire", strings.Repeat("AB", 16), "claude"}))),
			"PATH="+bin+":/usr/bin:/bin", deskStandInVariable+"=1", testDeskSocketsVariable+"="+sockets)
		cmd.Dir = folder
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 100; i++ {
			if _, err := os.Stat(filepath.Join(folder, "started")); err == nil {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		made, _ := filepath.Glob(filepath.Join(sockets, "plain-*"))
		if len(made) != 1 {
			cmd.Process.Kill()
			cmd.Wait()
			t.Fatalf("%v: the agent didn't start in its sandbox: %q", end, made)
		}
		cmd.Process.Signal(end)
		cmd.Wait()
		if left, _ := filepath.Glob(filepath.Join(sockets, "*")); len(left) != 0 {
			t.Errorf("%v: left in the socket folder: %q", end, left)
		}
	}
}

// RTDESKKEYSR1 O6: a plain hire's launcher run inside a desk's pane has that desk's markers and key in its
// environment. Its agent in the sandbox gets none of them, so its hook sends its events through the relay, as before
// markers, never asking the core over a socket the sandbox can't reach.
func TestOnAMacAPlainHiresSandboxDropsADesksMarkersSoItsHookUsesTheRelay(t *testing.T) {
	swap(t, &gm.KeyFromCore, func(int, string, string) (string, error) { return "", nil }) // the core hands desks' keys
	s := &launcherSandbox{socket: "/tmp/p/plain-1/s"}
	env := s.environment([]string{"PATH=/usr/bin", hookKeyEnvironment + "=fake-desk-hook-key", hookStartEnvironment + "=" + testStartID,
		hireStartEnvironment + "=" + testStartID}, nil)
	getenv := func(name string) string {
		for _, entry := range env {
			if key, value, _ := strings.Cut(entry, "="); key == name {
				return value
			}
		}
		return ""
	}
	for _, name := range []string{hookKeyEnvironment, hookStartEnvironment, hireStartEnvironment} {
		if getenv(name) != "" {
			t.Errorf("the agent in its sandbox has %s: %q", name, env)
		}
	}
	if got := hookRelayFor(getenv); got != s.socket {
		t.Errorf("its hook's relay: %q, want %q", got, s.socket)
	}
}
