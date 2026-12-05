package desktop

import (
	"strings"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// A desk's markers (DSGMKEYSENV §3.4). On a Mac a desk's keys are in no environment: each `smolcorp` a desk runs asks
// the core for the one it needs (internal/gm's handover.go, gm.KeyFromCore). Each marker takes the place of the key
// it is named after and holds the desk's start's id (its startID). A marker is no key: the core never trusts it, and
// walks the asker's parents whatever it says.
const (
	// hireStartEnvironment is a hire's, in place of its send key (hireKeyEnvironment).
	hireStartEnvironment = "SMOLCORP_HIRE_START"
	// hookStartEnvironment is every desk's the core starts, the hired GM's included, in place of its hook key
	// (hookKeyEnvironment).
	hookStartEnvironment = "SMOLCORP_HOOK_START"
)

// isHireEnvironment is whether getenv is a hire's: its send key, or its marker. A polite check, as internal/gm's
// isHire: the fence is the key the routes ask for.
func isHireEnvironment(getenv func(string) string) bool {
	return strings.TrimSpace(getenv(hireKeyEnvironment)) != "" || strings.TrimSpace(getenv(hireStartEnvironment)) != ""
}

// deskHook is whether a hook runs in a desk the core started: with its own hook key, or, where the core hands a desk
// its keys (gm.KeyFromCore, on a Mac), with either marker. The owner's own sessions, and a GM started by hand
// (SMOLCORP_GM_START alone), are no desk's: their hook key is the support folder's.
func deskHook(getenv func(string) string) bool {
	if strings.TrimSpace(getenv(hookKeyEnvironment)) != "" {
		return true
	}
	return gm.KeyFromCore != nil && deskStartID(getenv) != ""
}

// deskStartID is the startID a desk's markers give, or "". Every marker of a desk holds the same one.
func deskStartID(getenv func(string) string) string {
	if id := strings.TrimSpace(getenv(hookStartEnvironment)); id != "" {
		return id
	}
	return strings.TrimSpace(getenv(hireStartEnvironment))
}
