//go:build darwin

package main

import (
	"fmt"
	"os"

	"github.com/Sauzze/smolcorp/desktop"
	"github.com/Sauzze/smolcorp/internal/gm"
)

// On a Mac a desk's keys are in no environment: each `smolcorp gm` and `smolcorp mcp` the GM runs asks the core for the
// GM's token, and a hire's `smolcorp gm send`, a desk's `smolcorp hook` and `smolcorp api-key-helper` ask for that
// desk's send, hook and API key, on the core's desk-start socket (internal/gm's handover.go). A token or key handed
// over for one of Smolcorp's ports is sent only on a connection the core holds the other end of (gm.CoreHolds).
// internal/gm can't import desktop, so they are put there here.
func init() {
	gm.KeyFromCore = desktop.KeyFromCore
	gm.TokenFromCore, gm.CoreHolds = desktop.GMTokenFromCore, desktop.CoreHoldsConn
}

// On the Mac the app is Smolcorp.app, and this program is the command inside
// it (gm, hook, guard): starting a second app from here would fight the first.
func runApp() int {
	fmt.Fprintln(os.Stderr, "On a Mac, Smolcorp is the app: open Smolcorp.app. This command is for `smolcorp gm`, `smolcorp hook` and the rest (smolcorp help).")
	return 2
}

func runServer() int { return runApp() }

// runCore is the app's engine, which Smolcorp.app starts itself, with its
// bridge's token: refused to anyone else.
func runCore(args []string) int { return desktop.RunCore(args, os.Stdin, os.Stdout, os.Stderr) }
