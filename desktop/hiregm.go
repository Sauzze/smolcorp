package desktop

import (
	"net/http"
	"slices"
	"sync"
)

// One General Manager per office (T602 part C3-gm). Setup's hire of the GM
// refuses while a GM is working, as the Mac's FrontDesk.gmRefusal: nothing is
// ever fired for it, the owner fires the old one first. That holds for every
// route that hires a GM.

// gmWorking is Setup's refusal while a GM is working (FrontDesk.gmRefusal).
// T722's two texts for the GM's token are secondGMRefusal and
// onlyOwnerHiresGMRefusal, chosen by gmHireRefusal (frontdeskmail.go, T726).
const gmWorking = "A General Manager is already working. Fire it first, then hire another."

// gmHired is a GM that is neither fired nor failed.
func gmHired(h Hire) bool { return h.Role == gmRole && isOpen(h) }

// gmWorkingRefusal is why Setup may not hire a GM now, or nil, as the Mac's
// gmRefusal: a GM hired and not fired or failed, that is still starting or
// whose session is alive (sessionAlive). One whose session is gone doesn't block.
func gmWorkingRefusal(hires []Hire, sessionAlive func(Hire) bool) error {
	for _, h := range hires {
		if gmHired(h) && (h.State == "starting" || sessionAlive(h)) {
			return &hireRefusal{Status: http.StatusConflict, Message: gmWorking}
		}
	}
	return nil
}

// officeHires are the registry's hires.
func officeHires() []Hire {
	frontDeskMu.Lock()
	defer frontDeskMu.Unlock()
	return readRegistry(registryPath(), false).hires
}

// gmRefusal is the answer to a hire of the gm role by whichever route, or nil
// to go on, as the Mac's claimGMHire: one General Manager at a time. Called
// with d.mu held; it is let go while tmux is asked, so what is read of the
// sessions is copied first. A GM being brought back counts as working from its
// hold on, though its tmux doesn't answer yet (RT126GMRES-R3B N2): one token
// for every GM.
func (d *Deck) gmRefusal() error {
	hires := officeHires()
	launched, live := d.launchedAndLive(hires)
	options, testPort := d.engine, testCopyPort()
	d.mu.Unlock() // tmux is asked without the lock
	defer d.mu.Lock()
	return gmWorkingRefusal(hires, func(h Hire) bool {
		return beingBroughtBack(h.ID) || slices.ContainsFunc(live, func(s liveSession) bool { return works(s, h) }) || launched[h.ID] ||
			hireSessionUp(h, testPort, options)
	})
}

// claimGMHire is gmRefusal, then, for a hire it lets go on, that hire's claim on the one General Manager
// (firing.gmHires), taken in the same hold of firing in which no bring back is found under way: a bring back that
// held its GM first refuses the hire, and one that comes after the claim is refused by it (bringBackGM), so the two
// never both go ahead, whatever the hire's git, ports and place take before its row is written (RT126GMRES-INT N1).
// The caller lets the claim go once its hire is done (release), with d.mu held or not. Called with d.mu held.
func (d *Deck) claimGMHire() (release func(), err error) {
	if err := d.gmRefusal(); err != nil {
		return nil, err
	}
	firing.Lock()
	defer firing.Unlock()
	if len(firing.bringingBack) > 0 {
		return nil, &hireRefusal{Status: http.StatusConflict, Message: gmWorking}
	}
	firing.gmHires++
	var once sync.Once
	return func() { once.Do(func() { firing.Lock(); firing.gmHires--; firing.Unlock() }) }, nil
}

// gmHireUnderWay is whether a hire of the gm role holds its claim now (claimGMHire). Said with firing held.
func gmHireUnderWay() bool { return firing.gmHires > 0 }

// launchedAndLive are the hires of hires whose launcher is connected, and the live sessions, as read now, for a look
// at which desks are live made once the lock is let go. The caller holds d.mu.
func (d *Deck) launchedAndLive(hires []Hire) (map[string]bool, []liveSession) {
	// A hire the launcher engine made counts as working while its launcher is connected.
	launched := map[string]bool{}
	for _, tab := range d.launchers {
		if tab.hireID != "" {
			launched[tab.hireID] = true
		} else if tab.office {
			// One that connected again lost its hire id: it counts for the hire whose worktree it works in.
			// (hiresWorkingIn reads only the registry given; officeHires took frontDeskMu before, never d.mu.)
			for _, h := range hiresWorkingIn(hires, tab.folder) {
				launched[h.ID] = true
			}
		}
	}
	var live []liveSession
	for _, s := range d.sessions.All() {
		live = append(live, liveSession{ID: s.ID, Folder: s.Folder, Project: s.Project})
	}
	return launched, live
}
