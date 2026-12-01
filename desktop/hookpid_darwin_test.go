//go:build darwin

package desktop

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// claudeLinkStandInVariable makes this test program, run through a link named claude, the stand-in agent of
// TestAHeadlessRunsAgentIsFoundThroughALinkNamedClaude.
const claudeLinkStandInVariable = "SMOLCORP_TEST_CLAUDE_LINK_STANDIN"

// A native Claude Code install runs ~/.local/bin/claude, a link to a file named for its version: its agent is found
// by its argv[0], claude, not by the file the link leads to, as ps's comm found it (RT126HOOK1261 N1). The stand-in
// is this test program, a plain executable, run through a link named claude in the row's own folder; it starts a
// child, as an agent starts its hook.
func TestAHeadlessRunsAgentIsFoundThroughALinkNamedClaude(t *testing.T) {
	if os.Getenv(claudeLinkStandInVariable) != "" {
		claudeLinkStandIn(t)
		return
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "claude")
	if err := os.Symlink(self, link); err != nil {
		t.Fatal(err)
	}
	agent := exec.Command(link, "-test.run=^TestAHeadlessRunsAgentIsFoundThroughALinkNamedClaude$", "-test.count=1")
	agent.Env = append(os.Environ(), claudeLinkStandInVariable+"=1")
	stdin, err := agent.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := agent.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	child := 0
	t.Cleanup(func() {
		// Its stdin closed, the stand-in ends its child and itself; past 10 s, both are killed.
		stdin.Close()
		done := make(chan struct{})
		go func() { agent.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			agent.Process.Kill()
			if child > 1 {
				syscall.Kill(child, syscall.SIGKILL)
			}
			<-done
		}
	})
	lines := bufio.NewScanner(stdout)
	for child == 0 && lines.Scan() {
		child, _ = strconv.Atoi(strings.TrimSpace(lines.Text()))
	}
	if child <= 1 {
		t.Fatalf("the stand-in claude named no child: %v", lines.Err())
	}

	if parent, name, ok := agentParent(child); !ok || parent != agent.Process.Pid {
		t.Errorf("the child's parent: %d %q %v, want the stand-in %d", parent, name, ok, agent.Process.Pid)
	}
	if _, name, ok := agentParent(agent.Process.Pid); !ok || name != "claude" {
		t.Errorf("the stand-in's name: %q %v, want claude (its file is %q)", name, ok, filepath.Base(self))
	}
	if got := nearestAgent(child, agentParent); got != agent.Process.Pid {
		t.Errorf("the agent found from its child: %d, want the stand-in claude %d", got, agent.Process.Pid)
	}

	// An answer that can't be read names nothing, and the kernel's name is used.
	answer := func(argc uint32, rest string) []byte {
		return append(binary.NativeEndian.AppendUint32(nil, argc), rest...)
	}
	for name, args := range map[string][]byte{
		"empty":           nil,
		"no arguments":    answer(0, "/x/claude\x00\x00claude\x00"),
		"no path's end":   answer(1, "/x/claude"),
		"no argv[0]":      answer(1, "/x/claude\x00\x00\x00"),
		"argv[0] unended": answer(1, "/x/claude\x00\x00claude"),
	} {
		if got := argv0Name(args); got != "" {
			t.Errorf("%s: %q", name, got)
		}
	}
	if got := argv0Name(answer(2, "/x/versions/2.1.332\x00\x00\x00/x/bin/claude\x00-p\x00")); got != "claude" {
		t.Errorf("a native install's argv[0]: %q", got)
	}
}

// claudeLinkStandIn is the stand-in claude: it starts a child, says its pid, and once its stdin closes ends it.
func claudeLinkStandIn(t *testing.T) {
	child := exec.Command("/bin/sleep", "60")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	fmt.Println(child.Process.Pid)
	io.Copy(io.Discard, os.Stdin)
	child.Process.Kill()
	child.Wait()
}
