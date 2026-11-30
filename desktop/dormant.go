package desktop

import (
	"net/http"
	"strings"
)

// What this version leaves off. Each feature here is built and tested, but nothing in this version uses it yet, so
// it's switched off as a whole and named nowhere an owner or a hire reads: its routes answer 404 with plain words
// (dormantRoute), it starts no timer, and Setup, the office, the phone, the GM's text and the docs don't mention it.
// The code stays for a later version, and its tests run with its switch on (dormant_test.go), so it keeps working.
// Each switch is a var only so those tests can turn it on: nothing else ever sets one.
var (
	// A spend command asks the owner instead of being refused (gates.go's decideShell, grants.go's answers). Off,
	// the guard and the gate service refuse it like any other guarded command, and no ask is ever kept.
	spendAsksOn = false
	// Night jobs (nightshift.go, nightschedule.go, nightstart.go): their routes and the scheduler.
	nightShiftOn = false
	// Company templates and the hire plan made from one (hireplan.go, roles.go's companyTemplates).
	templatesOn = false
	// Floors from other Macs (peers_mac*.go): another Mac's /peer/ routes and Setup's /setup/peers.
	peersOn = false
)

// photoOn is images to a desk (photo.go), from the office window and a paired phone: on since 1.26.2. Off, it's
// dormant as the features above are, and its rows turn it off (turnOff) to pin each gate that would hold then.
var photoOn = true

// resumeAsksOn: the General Manager asks the owner before a hire carries on one of the owner's conversations
// (gmhireresume.go, DSGMRESUME §2.3), and the owner's answer routes are open for those asks. It is on in this version,
// beside the spend asks that stay off: either opens the answer routes, and each makes only its own asks. A var only so
// the dormant rows can turn it off.
var resumeAsksOn = true

// ownerAsksOn is whether any ask is made in this version, so the owner's answer routes are open.
func ownerAsksOn() bool { return spendAsksOn || resumeAsksOn }

// notInThisVersion is what a route of a feature that's off answers, with a 404, as T3 Code's off routes do.
const notInThisVersion = "This isn't in this version of Smolcorp."

// dormantRoute is whether a request's path belongs to a feature that's off. The hire queue runs both a template's
// plan and a night job's hire, so its routes are off only while both are.
func dormantRoute(path string) bool {
	under := func(prefix string) bool { return path == prefix || strings.HasPrefix(path, prefix+"/") }
	switch {
	case !ownerAsksOn() && (path == "/grants/answer" || path == "/setup/grants/answer"):
	case !nightShiftOn && isNightRoute(path):
	case !templatesOn && under("/setup/hire/plan"):
	case !templatesOn && !nightShiftOn && under("/setup/hire/queue"):
	case !peersOn && (under("/peer") || under("/setup/peers")):
	case !photoOn && (path == "/photo" || path == "/talk/photo"):
	default:
		return false
	}
	return true
}

// answerDormant answers a request for a feature that's off.
func answerDormant(w http.ResponseWriter) {
	writeStatus(w)(http.StatusNotFound, notInThisVersion)
}
