package desktop

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// realAskTailnet is Tailscale's look as the app does it, before the tests put a stand-in for it: for a test that
// points it at a stand-in `tailscale` of its own.
var realAskTailnet = askTailnet

// TestMain points every path the package keeps its state in at a fresh
// temporary folder before any test runs, so a test that forgets isolate(t)
// still can't touch the real app's files (on a Mac that folder is the Mac
// app's own, Application Support/AgentDeck). It removes the folders after.
func TestMain(m *testing.M) {
	// The npm script rows' stand-in agent (launcher_cmd_windows_test.go), run once per start: answered before
	// runWithTempSupport makes its folders, and the one this program's load made removed, so a start leaves none
	// behind (RTCMDROLEWORDS O4).
	if os.Getenv(echoArgsVariable) == "1" {
		removeTempTree(supportDir)
		os.Exit(echoArgs(os.Args))
	}
	// Another program of the owner's, listening on this computer's own address at the office's port (listenloopback_test.go).
	if address := os.Getenv(loopbackTakerVariable); address != "" {
		os.Exit(loopbackTaker(address))
	}
	// The image send's stand-in tmux, one Claude Code pane kept in a file (photoattach_test.go).
	if len(os.Args) > 2 && os.Args[1] == fakePaneArgument {
		os.Exit(fakePaneMain(os.Args[2], os.Args[3:]))
	}
	// A desk's stand-in agent, started by the launcher stand-in below in its own terminal (voicewin_test.go): first,
	// as it inherits the launcher's variables.
	if len(os.Args) == 3 && os.Args[1] == voiceAgentArgument {
		os.Exit(voiceAgentStandIn(os.Args[2]))
	}
	// The dictation rows' stand-in claude (hostdictation_tmux_test.go): a cat, every byte it's given written out as it is.
	if len(os.Args) == 2 && os.Args[1] == dictationCatArgument {
		if _, err := io.Copy(os.Stdout, os.Stdin); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	// One command of smolcorp's, as cmd/smolcorp's main runs it, for the walk over every command (clisupport_unix_test.go).
	if walk := os.Getenv(cliWalkVariable); walk != "" && cliWalk != nil {
		os.Exit(cliWalk(walk))
	}
	// A row's stand-in for Smolcorp: this test program again, run as far as RunApp's first step (memory_test.go).
	if part := os.Getenv(memoryStandInVariable); part != "" {
		if part == "silent" { // one that never answers, as a window that never opens, and makes no folder to leave
			time.Sleep(time.Hour)
			os.Exit(1)
		}
		os.Exit(runWithTempSupport(func() int { return memoryStandIn(part) }))
	}
	// `smolcorp sandbox enter` and `smolcorp hook` inside a plain hire's sandbox, started by the real launcher below
	// (launchersandbox_darwin_test.go): the launcher's own variable reaches them too, so they're told apart first.
	if os.Getenv(deskStandInVariable) != "" && len(os.Args) > 1 && (os.Args[1] == "sandbox" || os.Args[1] == "hook") {
		os.Exit(deskStandIn(os.Args[1:]))
	}
	// `smolcorp run` itself, the real launcher, in a process of its own (plainenv_test.go).
	if args := os.Getenv(launcherStandInVariable); args != "" {
		os.Exit(runWithTempSupport(func() int {
			if !wireLauncherStandIn() {
				return 3
			}
			return launcherStandIn(args)
		}))
	}
	// A sandboxed desk's start on a Mac, end to end: this program as its three stand-ins (desksandbox_standin_test.go).
	if os.Getenv(deskStandInVariable) != "" && len(os.Args) > 1 {
		os.Exit(deskStandIn(os.Args[1:]))
	}
	// A desk's run in its sandbox on a Mac (deskrun_darwin_test.go): this program as `smolcorp sandbox enter`, then as
	// the probe it becomes.
	if deskRunStandIn != nil && os.Getenv(deskRunStandInVariable) != "" && len(os.Args) > 1 {
		os.Exit(deskRunStandIn(os.Args[1:]))
	}
	os.Exit(runWithTempSupport(m.Run))
}

// cliWalkVariable makes this test program one command of smolcorp's, as cmd/smolcorp's main runs it (TestMain): its
// support folder decided first, then its command. It holds as JSON the office's folder as the run finds it, and the
// command's words. cliWalk runs it, where the walk runs (clisupport_unix_test.go).
const cliWalkVariable = "SMOLCORP_TEST_CLI_WALK"

var cliWalk func(encoded string) int

// echoArgsVariable set to 1 makes this test program a stand-in agent (TestMain): echoArgs.
const echoArgsVariable = "SMOLCORP_ECHO_ARGS"

// echoArgs prints, as JSON, the arguments after the test program's own "--" in args, all of them if there's none.
func echoArgs(args []string) int {
	if i := slices.Index(args, "--"); i >= 0 {
		args = args[i+1:]
	}
	if err := json.NewEncoder(os.Stdout).Encode(args); err != nil {
		return 1
	}
	return 0
}

// dictationCatArgument makes this test program a cat (TestMain), for the dictation rows' pane.
const dictationCatArgument = "smolcorp-dictation-cat"

// deskRunStandIn is set by deskrun_darwin_test.go, on a Mac only.
var deskRunStandIn func(args []string) int

const deskRunStandInVariable = "SMOLCORP_TEST_DESKRUN_STANDIN"

func runWithTempSupport(run func() int) int {
	realSupport := supportDir // already a temp folder: makeSupportDir sees a test binary
	root, err := os.MkdirTemp("", "smolcorp-desktop-main-")
	if err != nil {
		println("can't make a temp folder:", err.Error())
		return 1
	}
	defer removeTempTree(root)
	defer removeTempTree(realSupport)

	supportDir = filepath.Join(root, "support")
	homeDir = filepath.Join(root, "home")
	for _, dir := range []string{supportDir, homeDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			println("can't make a temp folder:", err.Error())
			return 1
		}
	}
	phonesFile = filepath.Join(supportDir, "phones.json")
	configFile = filepath.Join(supportDir, "config.json")
	hookKeyFile = filepath.Join(supportDir, "hook-key")
	sessionsFile = filepath.Join(supportDir, "sessions.json")
	setupKeyFile = filepath.Join(supportDir, "setup-key")
	windowKeyFile = filepath.Join(supportDir, "window-key")

	// No test inherits a test copy's folder from whatever ran it (a hire's start script sets this): a test
	// that wants one sets its own.
	os.Unsetenv(testSupportVariable)
	// Anything that asks the system for the home or config folder lands here too.
	os.Setenv("HOME", homeDir)
	os.Setenv("USERPROFILE", homeDir)
	os.Setenv("XDG_CONFIG_HOME", filepath.Join(homeDir, ".config"))
	os.Setenv("APPDATA", filepath.Join(homeDir, "AppData"))
	// Tailscale's command line is never run by a test: no Tailscale here, unless a test puts in its own.
	// The tmux that came with Smolcorp is looked for beside the real program: a test binary has none, and
	// a test that wants one gives its own (hirebundledtmux_test.go).
	bundledTmux = func() string { return "" }
	askTailnet = func() (tailnetAnswer, bool) { return tailnetAnswer{}, false }
	// Nor is one looked for along PATH, or in the places it is usually put: a test that wants one points
	// tailnetCandidates at its own stand-in (withStandInTailscale).
	tailnetLookPath = func(string) (string, error) { return "", exec.ErrNotFound }
	tailnetCandidates = nil
	// No test runs the claude installed here to learn its version: a stand-in new enough (claudeversion.go).
	claudeVersion = func() (string, bool) { return "2.1.323 (Claude Code)", true }
	// Nor is a stand-in claude refused for its signature (agentcheck.go): the rows that check the refusal put the
	// real check back, on stand-ins of their own.
	agentSignatureCheck = func(string) error { return nil }
	// Nor is the claude installed here asked whether a desk is signed in (desksignin.go): the rows that check it name a
	// stand-in of their own.
	deskSignInFind = func() string { return "" }
	return run()
}

// removeTempTree removes a test folder whole, its read-only folders made writable first: a `go build` a row runs
// under the temp HOME (guardreal_test.go, talkpick_real_test.go) puts its module cache in <root>/home/go/pkg/mod,
// which Go makes read-only, and os.RemoveAll alone left every such tree in TMPDIR (FXREALROWS2).
func removeTempTree(root string) {
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	_ = os.RemoveAll(root)
}
