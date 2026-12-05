//go:build !darwin

package desktop

// rememberStoreOf is this system's own store (rememberStoreHere): the Mac app's is a Mac's alone.
func rememberStoreOf(h hostBridge) rememberStore { return rememberStoreHere(h) }

// rememberDeskStopped: the database rule is a Mac's alone (rememberMindsTheDatabase), so no desk is known stopped here.
// A variable, for the rows.
var rememberDeskStopped = func(Hire) bool { return false }
