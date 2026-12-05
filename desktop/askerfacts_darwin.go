//go:build darwin

package desktop

import "net/http"

// askerFactsHere is what macOS says of the program that asked (gmremembermac.go has the rules): the one process
// holding the asking connection, bound to its run by its audit token. Nothing for a request with no connection behind
// it, or a build without cgo, which can't ask macOS (askerfacts_nocgo_darwin.go).
func askerFactsHere(r *http.Request, asker askAsker) askerFacts {
	if r == nil {
		return askerFacts{}
	}
	look, ok := askerMacLookOf(r)
	if !ok {
		return askerFacts{}
	}
	return askerFactsFromMac(look, asker.sandbox)
}

// askerMacLookOf is how macOS is asked about r's asker: a variable, for the rows' stand-ins.
var askerMacLookOf = askerMacLookHere

// launcherStartedAt: a desk's processes are named by the reap on a Mac (deskreap.go), not here.
func launcherStartedAt(int) int64 { return 0 }
