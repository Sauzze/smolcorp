package desktop

import (
	"net/http"
	"os"
)

// A test copy's own Setup as its Settings window (FXTESTCOPY-SETUP). A Mac test copy never shows a window of its own
// (the app's TestCopy.mayComeForward), so its Setup in a browser only looks (routes.go's windowOnlyRefusal), and a
// tester driving it over HTTP could never confirm an account, turn Hire on, answer a terminal's ask or send a picture
// from the office. Started with SMOLCORP_TEST_SETUP=1, a test copy lets one session stand for that window: the one
// its own setup link opens, the link the app writes to the copy's folder as it opens (TestCopy.leaveSetupLink, the
// first link the app asks this run). Only that session: another browser, a session opened another way, a later link,
// or the same link again (which ends that session, setuplink.go) stays a browser beside the window. From it, Setup's
// "the office" hands back the office's link for a browser (a token good once, swapped for the browser office's key,
// as the tray's Show Office off a Mac), so the office's own send, /talk/photo included, goes the real way, and every
// office check that keeps a browser from what only the app's window does stays.
//
// The flag counts in a test copy alone: testCopyPort, the core's one signal, which testCopyRefusal relies on too.
// It is asked in one place, as the app's first link is made (shellSetupLink): no link is marked elsewhere, so in the
// office's own (Smolcorp's own port) no session is ever the copy's, set or not, and every session but the window's
// only looks.

// testSetupVariable turns it on, at the core's start.
const testSetupVariable = "SMOLCORP_TEST_SETUP"

// testSetupAsked is the flag as the core read it at its start. A variable, for the tests.
var testSetupAsked = os.Getenv(testSetupVariable) == "1"

// testSetupOn is whether the flag counts here: asked, in a test copy.
func testSetupOn() bool { return testSetupAsked && testCopyPort() != 0 }

// testSetupLine is what the copy's own Setup says at its top, so nobody takes it for the real office's.
const testSetupLine = "This is a test copy started with SMOLCORP_TEST_SETUP=1: this Setup acts as its Settings window, " +
	"and changes things here, in this copy only."

// shellSetupLink is the app's setup-link op (core_darwin.go): setupLink, and, in a test copy under the flag, the first
// link with no page asked this run is the copy's own (the one the app writes to setup-link in its folder, which
// scripts/test-copy.sh takes off the disk at once).
func (d *Deck) shellSetupLink(then string) string {
	d.mu.Lock()
	token := d.access.NewSetupToken()
	if then == "" && testSetupOn() && !d.access.testWindowLinkMade {
		d.access.testWindowLink, d.access.testWindowLinkMade = token, true
	}
	d.mu.Unlock()
	return setupAddress("o="+token, then)
}

// testWindowPage is whether the request carries the session a test copy's own link opened under the flag, never
// the app's real window's (which a test copy never shows) nor a browser's.
func (d *Deck) testWindowPage(r *http.Request) bool {
	cookie, err := r.Cookie(setupCookie())
	if err != nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	s := d.access.setupSessionOf(cookie.Value)
	return s != nil && s.testWindow
}

// testOfficeLink is the office for the copy's own Setup: a token good once, which GET /office?o= swaps for the key
// of the office in a browser on this computer, never the app's window's.
func (d *Deck) testOfficeLink() string {
	d.mu.Lock()
	token := d.access.NewOfficeToken()
	d.mu.Unlock()
	return localBase() + "/office?o=" + token
}
