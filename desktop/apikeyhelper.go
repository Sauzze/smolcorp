package desktop

import (
	"fmt"
	"io"
	"os"
	"strings"
	"unicode"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// `smolcorp api-key-helper` is the apiKeyHelper of a desk on the owner's API key, on a Mac (DSGMKEYSENV §2): its
// sealed settings name it, Claude Code runs it, and reads the key from its standard output. It asks the core for this
// desk's API key (gm.KeyFromCore's `api`), which the core reads from the Mac app at each ask and answers only to
// Smolcorp's own program running under that desk. The key is kept nowhere: not in a file, not in an environment.
//
// Standard output carries the key and a line end, and nothing else, ever: anything there would be sent as a key. A
// refusal prints nothing there, says why on stderr in one line, and exits 1. Off a Mac it asks nothing. It sends the
// key to no port of Smolcorp's, so there is no connection to check the core holds (gm.CoreHolds): the desk's sealed
// settings pin where Claude Code sends it (hiresettings.go).

// apiKeyHelperNotHere is what it says off a Mac.
const apiKeyHelperNotHere = "smolcorp api-key-helper: not on this computer: it is for a desk on your API key, on a Mac."

// RunAPIKeyHelper is `smolcorp api-key-helper`.
func RunAPIKeyHelper(args []string) int {
	return runAPIKeyHelper(args, os.Getenv, Port, os.Stdout, os.Stderr)
}

func runAPIKeyHelper(args []string, getenv func(string) string, port int, stdout, stderr io.Writer) int {
	ask := gm.KeyFromCore
	if ask == nil {
		fmt.Fprintln(stderr, apiKeyHelperNotHere)
		return 1
	}
	if len(args) > 0 {
		fmt.Fprintln(stderr, "smolcorp api-key-helper takes no arguments.")
		return 1
	}
	key, err := ask(port, gm.KindAPI, strings.TrimSpace(getenv(hookStartEnvironment)))
	if err != nil {
		fmt.Fprintln(stderr, "smolcorp api-key-helper: "+apiKeyHelperLine(err.Error()))
		return 1
	}
	if !isHireKeyText(key) {
		fmt.Fprintln(stderr, "smolcorp api-key-helper: Smolcorp's answer isn't an API key.")
		return 1
	}
	if _, err := io.WriteString(stdout, key+"\n"); err != nil {
		return 1
	}
	return 0
}

// apiKeyHelperLine is a reason on one line, its control characters spaces.
func apiKeyHelperLine(s string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
}
