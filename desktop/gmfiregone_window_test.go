//go:build !windows

package desktop

import (
	"encoding/json"
	"net/http"
	"testing"
)

// FXGMFIREGONER1 B1: on a Mac and on Linux, with gmFireUnreachedHere as the build sets it (never switched here), Setup's
// force on a General Manager in a window of its own with no tab is still the own-window fire (fireOwnWindowHire): it
// looks for its tab, and says none was found and closed. It's never fireUnreachedHire's, which looks at nothing.
func TestSetupsForceOnAGMInAWindowOfItsOwnIsTheOwnWindowFireOffWindows(t *testing.T) {
	_, g, fake := ownWindowHire(t, "", "")
	g.changeRow(func(h *Hire) { h.Role = gmRole })
	g.hire.Role = gmRole
	w := g.fire(t, false, map[string]any{"force": true})
	var said map[string]any
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &said) != nil {
		t.Fatalf("fire with force: %d %q", w.Code, w.Body)
	}
	t.Logf("fire with force: %d %v", w.Code, said)
	if said["note"] != ownWindowNotClosed(g.hire) || said["note"] == unreachedFired(g.hire, nil) {
		t.Errorf("the note: %q, want %q", said["note"], ownWindowNotClosed(g.hire))
	}
	if registered(t)[0].State != "fired" || len(fake.asked) != 0 {
		t.Errorf("row %q, the app was asked %+v", registered(t)[0].State, fake.asked)
	}
}

// FXHIREFIREGONE: on a Mac and on Linux, with the gate as built, Setup's force on a team hire in a launcher's window
// with no window connected under its id is refused as before, and nothing changes. It's never fireUnreachedHire's.
func TestSetupsForceOnATeamLauncherRowWithNoWindowIsRefusedOffWindows(t *testing.T) {
	w := newWinRig(t)
	rex := goneTeamRow(t, "teamgone0005", "Rex")()
	if err := updateRegistry(func(f *registryFile) { f.hires = append(f.hires, rex) }); err != nil {
		t.Fatal(err)
	}
	status, text := w.post("/setup/gm/fire", map[string]any{"id": rex.ID, "force": true}, winAsPage)
	t.Logf("with force: %d %q", status, text)
	if status != http.StatusConflict || text != "Couldn't reach Rex's window, so nothing was changed." || goneState(t, rex.ID) != "working" {
		t.Errorf("with force: %d %q, row %q", status, text, goneState(t, rex.ID))
	}
	// FXGMFIREWORDS: the GM's own fire of it is as before too, with no word of the owner's force.
	status, text = w.post("/setup/gm/fire", map[string]any{"id": rex.ID, "force": true}, winAsGM)
	t.Logf("the GM's token, with force: %d %q", status, text)
	if status != http.StatusConflict || text != "Couldn't reach Rex's window, so nothing was changed." || goneState(t, rex.ID) != "working" {
		t.Errorf("the GM's token: %d %q, row %q", status, text, goneState(t, rex.ID))
	}
}
