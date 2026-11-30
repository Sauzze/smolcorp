package desktop

import (
	"bytes"
	"context"
	"log"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// FXRUNTEMP on a Mac, the whole way: `smolcorp run claude`, the real launcher in a process of its own, against the
// app (a test deck on a port of its own, with its hook key), its terminal holding a CLAUDE_CODE_TMPDIR of the owner's.
// Before its stand-in Claude Code starts, the launcher has the app make the session's own folder in run-temp; the
// agent starts with CLAUDE_CODE_TMPDIR set to it, the owner's value replaced, and writes there; the launcher says
// temp=own and its config at its connect, which the app keeps on its tab; and once it has ended, the app takes the
// folder away. Another agent asks for nothing, and an ask the app refuses starts Claude Code as before, without
// temp=own: with no CLAUDE_CODE_TMPDIR at all, as a Claude Code session's variable `smolcorp run` never passes on
// (claudeenv.Scrub), so Claude Code's own default.

// runTempAgent writes a stand-in agent called name into a folder of its own: it writes down the CLAUDE_CODE_TMPDIR it
// was started with and whether it could write there, in ./probe, then waits for ./go (ten seconds at most), so its
// launcher is still connected while the row looks at it.
func runTempAgent(t *testing.T, name string) string {
	t.Helper()
	bin := t.TempDir()
	writeFile(t, filepath.Join(bin, name), `#!/bin/sh
[ "$1" = --version ] && { echo '2.1.400 (Claude Code)'; exit 0; }
{
printf 'tmpdir:%s\n' "${CLAUDE_CODE_TMPDIR-unset}"
if ( : > "$CLAUDE_CODE_TMPDIR/probe" ) 2>/dev/null; then echo tmpwrite:written; else echo tmpwrite:denied; fi
} > ./probe.part && /bin/mv ./probe.part ./probe
i=0
while [ ! -e ./go ] && [ $i -lt 100 ]; do /bin/sleep 0.1; i=$((i+1)); done
`)
	if err := os.Chmod(filepath.Join(bin, name), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestOnAMacASessionStartedWithSmolcorpRunGetsItsOwnTempFolderFromTheApp(t *testing.T) {
	swap(t, &runTempGrace, 100*time.Millisecond)
	d := newTestDeck(t)
	server := httptest.NewServer(&router{deck: d})
	defer server.Close()
	port := server.URL[strings.LastIndex(server.URL, ":")+1:]
	mine := t.TempDir() // a CLAUDE_CODE_TMPDIR in the owner's terminal, which the session's replaces

	type started struct {
		probe map[string]string
		tab   *launcherTab
		id    string
	}
	run := func(agent string) started {
		t.Helper()
		bin, folder := runTempAgent(t, agent), t.TempDir()
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^$")
		cmd.Env = append(os.Environ(), launcherStandInVariable+`=["`+agent+`"]`, launcherStandInKeyVariable+"="+d.access.HookKey,
			"SMOLCORP_PORT="+port, "PATH="+bin+":/usr/bin:/bin", deskTempEnvironment+"="+mine)
		cmd.Dir = folder
		resolved, err := filepath.EvalSymlinks(folder) // as the launcher names its folder
		if err != nil {
			t.Fatal(err)
		}
		var out strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &out
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		var s started
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) && (s.tab == nil || s.probe == nil) {
			d.mu.Lock()
			for id, tab := range d.launchers {
				if at, _ := filepath.EvalSymlinks(tab.folder); tab.agent == Agent(agent) && at == resolved {
					s.tab, s.id = tab, id
				}
			}
			d.mu.Unlock()
			if text, err := os.ReadFile(filepath.Join(folder, "probe")); err == nil {
				s.probe = map[string]string{}
				for _, line := range strings.Split(strings.TrimSpace(string(text)), "\n") {
					if key, value, ok := strings.Cut(line, ":"); ok {
						s.probe[key] = value
					}
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
		writeFile(t, filepath.Join(folder, "go"), "")
		_ = cmd.Wait()
		if s.tab == nil || s.probe == nil {
			t.Fatalf("%s: its launcher connected %v, its agent wrote %v; the launcher said %q", agent, s.tab != nil, s.probe, out.String())
		}
		return s
	}

	// Claude Code: its own folder, the owner's value replaced, said at its connect.
	s := run("claude")
	own := runTempOf(supportDir, s.id)
	if s.probe["tmpdir"] != own || s.probe["tmpwrite"] != "written" {
		t.Errorf("its CLAUDE_CODE_TMPDIR %q (written %q), want %q", s.probe["tmpdir"], s.probe["tmpwrite"], own)
	}
	d.mu.Lock()
	said := s.tab.said
	d.mu.Unlock()
	if !said.tempOwn || !said.configSaid || said.claudeConfig != "" || said.flagSettings {
		t.Errorf("what its launcher said: %+v", said)
	}
	// Gone once it ended and didn't come back.
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Lstat(own); os.IsNotExist(err) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("its folder is still there after it ended")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Another agent: nothing asked, nothing set.
	s = run("gemini")
	if s.probe["tmpdir"] != "unset" {
		t.Errorf("Gemini CLI's CLAUDE_CODE_TMPDIR: %q, want none", s.probe["tmpdir"])
	}
	if _, err := os.Lstat(runTempOf(supportDir, s.id)); !os.IsNotExist(err) {
		t.Errorf("a folder was made for Gemini CLI: %v", err)
	}

	// An ask the app refuses (run-temp isn't its own folder): Claude Code starts as before, without temp=own.
	temps := filepath.Join(supportDir, runTempFolder)
	if err := os.RemoveAll(temps); err != nil {
		t.Fatal(err)
	}
	writeFile(t, temps, "standin")
	s = run("claude")
	d.mu.Lock()
	said = s.tab.said
	d.mu.Unlock()
	if s.probe["tmpdir"] != "unset" || said.tempOwn {
		t.Errorf("refused: its CLAUDE_CODE_TMPDIR %q, temp=own %v; want none, and no", s.probe["tmpdir"], said.tempOwn)
	}
}

// RT126RUNTEMP O1: a session whose scratchpad holds a read-only tree (Go's module cache, say) has it taken away with the
// rest once its launcher is gone; and one that can't be taken away (here a file you made unchangeable) is tried again
// at each sweep and said once, not each minute.
func TestARunTempFolderThatWontGoIsTriedAgainAndSaidOnce(t *testing.T) {
	d := newTestDeck(t)
	start := time.Now()
	d.runTemps.started = start
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	planted := func(n int) string {
		t.Helper()
		id := runTempTestID(n)
		if _, err := makeRunTemp(supportDir, id); err != nil {
			t.Fatal(err)
		}
		d.runTemps.noteMade(id, start)
		d.runTemps.noteConnected(id)
		d.runTemps.noteEnded(id, start)
		return id
	}
	there := func(id string) bool {
		_, err := os.Lstat(runTempOf(supportDir, id))
		return err == nil
	}

	readOnly := planted(1)
	modules := filepath.Join(runTempOf(supportDir, readOnly), "claude-501", "go", "pkg", "mod", "example.com", "m@v1.0.0")
	writeFile(t, filepath.Join(modules, "go.mod"), "module example.com/m\n")
	must0(t, os.Chmod(filepath.Join(modules, "go.mod"), 0o444))
	for dir := modules; dir != runTempOf(supportDir, readOnly); dir = filepath.Dir(dir) {
		must0(t, os.Chmod(dir, 0o555))
	}
	stuck := planted(2)
	locked := filepath.Join(runTempOf(supportDir, stuck), "kept")
	writeFile(t, locked, "standin")
	must0(t, syscall.Chflags(locked, 0x2)) // UF_IMMUTABLE: unlinking it fails
	t.Cleanup(func() { syscall.Chflags(locked, 0) })

	for i := range 3 {
		d.sweepRunTempsAt(start.Add(runTempGrace + time.Duration(i)*runTempSweepEvery))
	}
	if there(readOnly) {
		t.Error("a read-only tree kept its session's folder")
	}
	if !there(stuck) {
		t.Fatal("the stand-in's unchangeable file went: the row proves nothing")
	}
	if n := strings.Count(logged.String(), "session "+stuck+"'s temp folder wasn't taken away"); n != 1 {
		t.Errorf("said %d times over three sweeps: %q", n, logged.String())
	}
	must0(t, syscall.Chflags(locked, 0))
	d.sweepRunTempsAt(start.Add(runTempGrace + 3*runTempSweepEvery))
	if there(stuck) {
		t.Error("not tried again once it could go")
	}
}
