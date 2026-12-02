//go:build windows

package desktop

import "net/http"

// restartInSandbox: no desk starts in a sandbox on Windows in 1.26, so there's none to restart one in (SA-X14).
func (d *Deck) restartInSandbox(string) (int, any) { return http.StatusConflict, noSandboxToRestart }

// onOwnTmux: no desk runs on a tmux server of its own here.
func onOwnTmux(Hire) bool { return false }

// hireTreeTurned: no desk starts in a sandbox here, so a hire's worktree isn't checked as a start checks it on a Mac
// (deskTreeWords).
func hireTreeTurned(Hire) bool { return false }

// bringBackGM: no desk starts in a sandbox on Windows in 1.26, so a General Manager isn't brought back here
// (DSGMRESUME §6.2): fire it and hire it again.
func (d *Deck) bringBackGM(string) (int, any) {
	return http.StatusConflict, "Bringing back your General Manager works only on a Mac for now. Fire it and hire your General Manager again."
}

// gmBringBackOffer: none here.
func (d *Deck) gmBringBackOffer() map[string]any {
	return map[string]any{"offer": nil, "refused": "", "running": false, "said": "", "back": false}
}

// stopBringBackNow, bringBackKept, takeBackBringBacksLeft: no bring back runs here, so none is stopped, kept or left.
func (d *Deck) stopBringBackNow() (int, any) {
	return http.StatusConflict, "No General Manager is being brought back here."
}
func bringBackKept(string) bool                        { return false }
func (d *Deck) takeBackBringBacksLeft(o engineOptions) {}
