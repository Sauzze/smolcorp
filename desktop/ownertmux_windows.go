package desktop

import (
	"fmt"
	"io"
	"os"
)

// RunTmux is `smolcorp tmux`: Smolcorp has no tmux on Windows.
func RunTmux([]string) int {
	fmt.Fprintln(os.Stderr, "smolcorp tmux: on Windows Smolcorp has no tmux.")
	return 1
}

// StartLoginInTmux is `smolcorp gm login --tmux`: Smolcorp has no tmux on Windows.
func StartLoginInTmux(_ string, _ []string, _, errOut io.Writer) int {
	fmt.Fprintln(errOut, "smolcorp gm: on Windows Smolcorp has no tmux: run login in a window of its own.")
	return 1
}
