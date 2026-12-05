package desktop

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
)

// TestEchoArgsForCmdLine stands in for an agent: run as one, it prints the
// arguments it was given, after its own "--", and ends there. TestMain
// answers for it first (echoArgs), so no temp folder is made per start; the
// scripts still name it, so nothing else runs if TestMain ever doesn't.
func TestEchoArgsForCmdLine(t *testing.T) {
	if os.Getenv(echoArgsVariable) != "1" {
		return
	}
	os.Exit(echoArgs(os.Args))
}

func TestARoleMessageComesThroughCmdExeAsItWas(t *testing.T) {
	// An agent npm installed is a .cmd script that hands %* on to its program,
	// here this test itself, under a folder with a space, as a user's can be.
	shim := filepath.Join(t.TempDir(), "Jean Dupont", "agent.cmd")
	writeFile(t, shim, "@echo off\r\n\"%SMOLCORP_TEST_BINARY%\" -test.run=TestEchoArgsForCmdLine -- %*\r\n")
	shell := os.Getenv("ComSpec")
	if shell == "" {
		shell = `C:\Windows\System32\cmd.exe`
	}
	want := []string{"--model=opus", "--effort=high", "--",
		`Review "the changes" & say 100% ^ done, with spaces; (and) <more> | here!`, `ends with a backslash \`}
	cmd := exec.Command(shell)
	cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: cmdLine(shell, shim, want)}
	cmd.Env = append(os.Environ(), "SMOLCORP_ECHO_ARGS=1", "SMOLCORP_TEST_BINARY="+os.Args[0])
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("cmd.exe running the script: %v\n%s", err, out)
	}
	var got []string
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("the agent printed %q: %v", out, err)
	}
	if !slices.Equal(got, want) {
		t.Errorf("through cmd.exe, the agent was given\n%q\nwant\n%q", got, want)
	}
}

// exeLine quotes each argument as Windows' own syscall.EscapeArg does.
func TestExeLineQuotesAsSyscallDoes(t *testing.T) {
	for arg := range exeLineCases {
		if got, want := exeLine("claude", []string{arg}), "claude "+syscall.EscapeArg(arg); got != want {
			t.Errorf("%q: %q, want %q", arg, got, want)
		}
	}
}

// Every shipped role on its own instructions, on each agent that takes a first message, as a launcher hires it, comes
// through a real cmd.exe and npm's kind of script with its words byte for byte: Builder's and Issue sorter's quoted
// words among them, which forCmd refused until FXCMDROLEWORDS. Windows CI's row for 1.26.6.
func TestTheShippedRolesOwnWordsComeThroughARealCmdExeAsTheyWere(t *testing.T) {
	isolate(t)
	folder := filepath.Join(t.TempDir(), "Ada Lovelace", "npm")
	shims := map[Agent]string{}
	script := func(agent Agent) string {
		if shims[agent] == "" {
			shims[agent] = filepath.Join(folder, string(agent)+".cmd")
			writeFile(t, shims[agent], "@echo off\r\n\"%SMOLCORP_TEST_BINARY%\" -test.run=TestEchoArgsForCmdLine -- %*\r\n")
		}
		return shims[agent]
	}
	shell := os.Getenv("ComSpec")
	if shell == "" {
		shell = `C:\Windows\System32\cmd.exe`
	}
	starts := npmStartsOfShippedRoles(t, shell, script, []Agent{Claude, Codex, Gemini, OpenCode}, false, hiredIntoGeneralFolder)
	starts = append(starts, npmStartsOfShippedRoles(t, shell, script, []Agent{Claude}, true, startedHere, hiredAtPinnedDesk)...)
	for _, start := range starts {
		if start.err != nil {
			t.Errorf("%s is refused: %v", start.name, start.err)
			continue
		}
		cmd := exec.Command(shell)
		cmd.SysProcAttr = &syscall.SysProcAttr{CmdLine: cmdLine(shell, script(start.agent), start.ready)}
		cmd.Env = append(os.Environ(), "SMOLCORP_ECHO_ARGS=1", "SMOLCORP_TEST_BINARY="+os.Args[0])
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: cmd.exe running the script: %v\n%s", start.name, err, out)
		}
		var got []string
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatalf("%s: the agent printed %q: %v", start.name, out, err)
		}
		if !slices.Equal(got, start.want) {
			t.Errorf("%s: through cmd.exe, the agent was given\n%q\nwant\n%q", start.name, got, start.want)
		}
		for _, words := range start.words {
			if !slices.ContainsFunc(got, func(arg string) bool { return strings.Contains(arg, words) }) {
				t.Errorf("%s: the agent wasn't given %q whole", start.name, words)
			}
		}
	}
}
