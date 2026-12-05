//go:build !windows

package desktop

import (
	"os"
	"path/filepath"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// HandoverSocket is where a `smolcorp` asks the core serving port for a key by handover (internal/gm's handover.go,
// DSGMTOKENENV §3.2, DSGMKEYSENV §3.1): the GM's token, a hire's send key, a desk's hook key or its API key. It is that
// core's desk-start socket (deskStartSocket), in the folder supportFor names for port. When that path is too long for a
// socket (a test copy deep in a worktree), the core listens in tmux's folder under its own pid, which this process
// can't know: the one such socket there, if there is only one. Nothing in the folder is read: the core answers only
// Smolcorp's own program running under the desk whose key it is.
//
// "" when there's none, and for any port but the office's own, unless supportFor decided a test copy's folder for that
// very port: the office's core is never asked for a key this run would then send to another port. An office on a
// port of its own, not yet proved there, gets nothing, as officeKeyRefusal sends it no key (RTGMHAND B1). Nor does a
// socket that is a link: the core listens on its own path, never a link, and a link in a test copy's folder may lead
// to the office's socket, for a key this run would send to the copy's port (RTGMHANDR1 O-C). The core's own port
// check is what holds; this one only saves the ask.
func HandoverSocket(port int) string {
	dir, test, err := supportFor(port, os.Getenv)
	if err != nil || !test && port != portFromEnvironment("") {
		return ""
	}
	path := filepath.Join(dir, "desk-start")
	if len(path) > maxSocketPath {
		found, _ := filepath.Glob(filepath.Join(hireSocketFolder(), "smolcorp.desk-start.*"))
		if len(found) != 1 {
			return ""
		}
		path = found[0]
	}
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return ""
	}
	return path
}

// GMHandoverSocket is HandoverSocket, by its first name.
func GMHandoverSocket(port int) string { return HandoverSocket(port) }

// KeyFromCore is a key of kind from the core serving port, by handover, the desk's startID given (or ""): what
// cmd/smolcorp puts in gm.KeyFromCore on a Mac. The line names port, where the key will go, and that core hands it
// over only for its own (deskstart.go's handOver).
func KeyFromCore(port int, kind, startID string) (string, error) {
	return gm.AskCore(HandoverSocket(port), kind, port, startID)
}

// GMTokenFromCore is the GM's token from the core serving port, by handover, the GM's startID given (or ""): what
// cmd/smolcorp puts in gm.TokenFromCore on a Mac.
func GMTokenFromCore(port int, startID string) (string, error) {
	return KeyFromCore(port, gm.KindGM, startID)
}
