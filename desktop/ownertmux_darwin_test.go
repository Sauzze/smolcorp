//go:build darwin && cgo

package desktop

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// ownerTmuxSandboxChild is set for this test program run again inside a sandbox, to say what it sees there.
const ownerTmuxSandboxChild = "SMOLCORP_TEST_OWNERTMUX_SANDBOXED"

// macOS tells `smolcorp tmux` whether it runs in a sandbox: here, outside any, it says no; the same test program run
// again in sandbox-exec (a profile that allows everything, so it is a sandbox and nothing more) says yes.
func TestThisProcessSandboxedSaysSo(t *testing.T) {
	sandboxed, known := thisProcessSandboxed()
	if os.Getenv(ownerTmuxSandboxChild) == "1" {
		if sandboxed && known {
			os.Stdout.WriteString("child: sandboxed\n")
		}
		return
	}
	if sandboxed || !known {
		t.Fatalf("the test itself: sandboxed %v, told %v", sandboxed, known)
	}
	cmd := exec.Command("/usr/bin/sandbox-exec", "-p", "(version 1)(allow default)", os.Args[0], "-test.run", "^TestThisProcessSandboxedSaysSo$", "-test.v")
	cmd.Env = append(os.Environ(), ownerTmuxSandboxChild+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "child: sandboxed") {
		t.Errorf("in sandbox-exec: %v\n%s", err, out)
	}
}
