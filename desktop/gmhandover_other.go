//go:build !darwin

package desktop

// gmHandOverHere: off a Mac the GM's token still goes in its environment (the owner's ruling, Mac only in this
// release), so nothing here hands it over and no root is kept (gmhandover.go).
const gmHandOverHere = false

func (d *Deck) wireGMHandOver() {}

// gmPaneNow: no root off a Mac.
var gmPaneNow = func() (int, int64, bool) { return 0, 0, false }

func (d *Deck) rootByHand(gmRoot, string) (string, string) { return "", "" }

// deskProcStarted: no desk's root off a Mac.
var deskProcStarted = func(int) (int64, bool) { return 0, false }
