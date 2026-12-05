//go:build !windows && !darwin

package desktop

import "net/http"

// askerFactsHere: on Linux nothing is read, as no General Manager's login is taken there (gmremember.go).
func askerFactsHere(*http.Request, askAsker) askerFacts { return askerFacts{} }

// rememberStoreHere: none on Linux, which takes no General Manager's login (design §5).
func rememberStoreHere(hostBridge) rememberStore { return noRememberStore{} }

// launcherStartedAt: nothing here asks when a desk's process started.
func launcherStartedAt(int) int64 { return 0 }
