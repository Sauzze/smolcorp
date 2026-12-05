//go:build darwin

package desktop

// rememberLive turns the Mac's store for a remembered General Manager on (the Mac app's Keychain item, through the
// bridge: gmremembermacstore.go). On since the final combine of "Remember this General Manager" gave the Mac its
// reader of the asker (gmremembermac.go) beside Setup's row, the office's line and their Forget, with Remember off
// while a hire can reach the local databases (rememberDatabaseOpen). A variable for the rows; one pins it on as it ships.
var rememberLive = true

// rememberStoreOf is the store under the Mac app h, once rememberLive: without the app there is none.
func rememberStoreOf(h hostBridge) rememberStore {
	if !rememberLive || h == nil {
		return noRememberStore{}
	}
	return newMacRememberStore(h)
}

// rememberDeskStopped is whether a desk this core didn't start is known stopped now, by the reaper's look
// (deskStoppedNow), for the database rule (desksCarriedOpen). A variable, for the rows.
var rememberDeskStopped = deskStoppedNow
