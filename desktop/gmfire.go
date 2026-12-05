package desktop

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"runtime"
	"strings"
)

// POST /setup/gm/fire, as the Mac's Deck.fire(body:): {id, force?, removeWorktree?}. Found by registry id only; ended only by the office's fire
// (fireEngineHire or fireLauncherHire), whose refusals are the answers; nothing is typed, even with force. On Windows,
// Setup's fire of a General Manager or a team hire whose window can't be reached only marks it fired, with force
// (fireUnreachedHire).

const (
	gmFireNoHire  = "There's no hire with that id."
	gmFireNotSelf = "The GM can't fire itself. Ask the owner to fire it from Setup."
)

// gmAsked is a GM route's JSON body; the route table has already let only the GM or the page in.
func gmAsked(r *request) (asked map[string]any) {
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	_ = json.Unmarshal(raw, &asked)
	return asked
}

func hireByID(id string) (Hire, bool) {
	for _, h := range readRegistry(registryPath(), false).hires {
		if h.ID == id {
			return h, true
		}
	}
	return Hire{}, false
}

func (rt *router) gmFire(w http.ResponseWriter, r *request) {
	d, refuse := rt.deck, writeStatus(w)
	asked := gmAsked(r)
	id, _ := asked["id"].(string)
	d.mu.Lock()
	hiring, options := d.config.HiringEnabled, d.launcherEngine
	d.mu.Unlock()
	h, found := hireByID(id)
	status, message := 0, ""
	switch { // the GM's own token never fires the GM; the Mac has no such refusal, and the owner (the page) may
	case id == "":
		status, message = http.StatusBadRequest, "Send {id, force, removeWorktree}."
	case !hiring:
		status, message = http.StatusForbidden, hiringOff
	case !found:
		status, message = http.StatusNotFound, d.notAHire(id)
	case r.caller == callerGM && h.Role == gmRole:
		status, message = http.StatusConflict, gmFireNotSelf
	case gmT3FireRefusal(h) != "": // nothing is asked of it: no tmux or launcher is reached
		status, message = http.StatusConflict, gmT3FireRefusal(h)
	}
	if status != 0 {
		refuse(status, message)
		return
	}
	force := asked["force"] == true
	options.KeepWorktree = asked["removeWorktree"] != true // as the Mac: kept unless asked to remove
	launcher, _ := d.launcherOf(h.ID)
	unreached := gmFireUnreachedHere && launcher == "" && unreachedHire(h)
	if unreached && r.caller == callerPage {
		d.fireUnreachedHire(w, h, force, asked["removeWorktree"] == true)
		return
	}
	var kept, note string
	var err error
	if h.ViaLauncher {
		if kept, err = d.fireLauncherHire(h, options, force); err == nil {
			note = heldFireNote(h)
		}
	} else {
		kept, note, err = d.fireTmuxHire(h, force, options.KeepWorktree)
	}
	if err != nil {
		var refused *hireRefusal
		if errors.As(err, &refused) && refused.Status == http.StatusOK { // its row already said gone: only its session was ended (gonedesk.go)
			d.afterGMFire(h, launcher)
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "note": refused.Message})
		} else if errors.As(err, &refused) {
			message := refused.Message
			if unreached && r.caller == callerGM && h.ViaLauncher && message == windowUnreached(h) { // FXGMFIREWORDS: only the owner's force takes it
				message += " Ask the owner to fire it with force from Setup."
			}
			refuse(refused.Status, message)
		} else {
			refuse(http.StatusInternalServerError, err.Error())
		}
		return
	}
	d.afterGMFire(h, launcher)
	if note != "" { // marked fired with no window closed (hirefire_window.go): 200, saying so, and why a worktree stayed
		answer := map[string]any{"ok": true, "note": note}
		if kept != "" {
			answer["kept"], answer["worktree"], answer["branch"] = kept, h.Worktree.storedOnly(), h.Branch
		}
		writeJSON(w, http.StatusOK, answer)
		return
	}
	if kept != "" && asked["removeWorktree"] == true { // fire.json: 200 only when removal was asked and the worktree had to stay
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "kept": kept, "worktree": h.Worktree.storedOnly(), "branch": h.Branch})
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// gmFireUnreachedHere is whether Setup's Fire… takes an open hire whose window Smolcorp can't reach off the team with
// force: on Windows, where a launcher's window loses its hire's id whenever the core restarts (a General Manager's,
// FXGMFIREGONE, and a team hire's, FXHIREFIREGONE), and a General Manager's window of its own (no launcher, no tmux)
// can never be reached, so none could be fired at all. On a Mac and on Linux such a row is fired as before. Tests
// switch it.
var gmFireUnreachedHere = runtime.GOOS == "windows"

// unreachedHire is whether h, with no launcher connected under its id, is one fireUnreachedHire takes: still open,
// neither in T3 Code nor taken over there, and in a launcher's window, or a General Manager in a window of its own.
// A team hire in a window of its own or in tmux is fired as before.
func unreachedHire(h Hire) bool {
	return isOpen(h) && h.Engine == "" && h.T3Session == "" && (h.ViaLauncher || h.Role == gmRole && h.TmuxSocket == "")
}

// unreachedRefusal is the fire's answer without force for such a hire: nothing changed, and what force does.
func unreachedRefusal(h Hire) string {
	token := ""
	if h.Role == gmRole {
		token = ": its token then stops working, unless another General Manager is still hired"
	}
	return "Couldn't reach " + calledHire(h) + "'s window, so nothing was changed. Fire again with force to take " +
		calledHire(h) + " off the team" + token + ". If its window is still open, close it there."
}

// unreachedKept is why the worktree of a hire fireUnreachedHire marked fired stayed, though its removal was asked
// (RTHIREFIREGONE N1): its window wasn't closed, as the own-window fire's (ownWindowKept).
const unreachedKept = "Its window may still be at work in it, so remove it yourself once it's closed."

// unreachedFired is the fire's note once force has marked such a hire fired. others are the General Managers still
// hired when h is one: the token they share then works on in h's window, if it still runs (FXGMFIREGONER1 N4), until
// all of them are gone, so all are named (RTGMFIREGONER1 N1).
func unreachedFired(h Hire, others []string) string {
	note := calledHire(h) + " is marked fired. If its window is still open, close it: Smolcorp couldn't reach it to close it."
	if len(others) > 0 {
		verb := " are"
		if len(others) == 1 {
			verb = " is"
		}
		note += " Its token still works while " + andList(others) + verb + " hired, so close its window now."
	}
	return note
}

// fireUnreachedHire is Setup's fire of hire h, which unreachedHire takes, from the page alone. Smolcorp stops nothing
// it can't see: nothing is looked at, typed, stopped or removed, with or without force. Without force nothing changes,
// and the answer says what force does. With force its row is marked fired as the registry's edit marks it (editHire):
// refused while its start is under way, while a launcher is connected under its id, or while a window that may be its
// own (started with its role, or none) connected again without its id in its worktree or folder (goneWhileRunning,
// idlessWindowIn). A General Manager's window of its own is never seen from here, so the owner's force stands for that
// look. Then what any fire does once a hire is gone (afterGMFire): mail waiting for it fails, and a General Manager's
// token goes, taken away, or replaced by a new one while a General Manager started by hand is allowed, once no other
// is hired; while one is, the note says the token still works. Its worktree, inbox and temp folder stay as they are,
// and no recap is written: it may still be at work. A worktree whose removal was asked stays too, and the answer says
// so (kept), as the own-window fire's does.
func (d *Deck) fireUnreachedHire(w http.ResponseWriter, h Hire, force, removeWorktree bool) {
	refuse := writeStatus(w)
	if !force {
		refuse(http.StatusConflict, unreachedRefusal(h))
		return
	}
	firing.Lock()
	if firing.ids[h.ID] {
		firing.Unlock()
		refuse(http.StatusConflict, beingFiredAlready(h))
		return
	}
	firing.ids[h.ID] = true
	firing.Unlock()
	defer func() { firing.Lock(); delete(firing.ids, h.ID); firing.Unlock() }()
	look := d.deskSession
	if !h.ViaLauncher {
		look = func(h Hire) deskLook {
			if startUnderWay(h.ID) {
				return deskLook{known: true, starting: true}
			}
			return deskLook{what: "window", known: true}
		}
	}
	body, _ := json.Marshal(map[string]string{"id": h.ID, "state": "fired"})
	if _, refused := editHire(registryPath(), body, look); refused != nil {
		refuse(refused.status, refused.message)
		return
	}
	d.afterGMFire(h, "")
	var others []string
	for _, o := range officeHires() { // h is fired now: the others, as clearFiredGMToken keeps the token for
		if h.Role == gmRole && gmHired(o) {
			others = append(others, calledHire(o))
		}
	}
	answer := map[string]any{"ok": true, "note": unreachedFired(h, others)}
	if removeWorktree && !h.Worktree.none() {
		answer["kept"], answer["worktree"], answer["branch"] = unreachedKept, h.Worktree.storedOnly(), h.Branch
	}
	writeJSON(w, http.StatusOK, answer)
}

// notAHire is a fire's answer for an id no hire has (FXGMNICK). A team row's "live:<session>" id names a session no
// hire works in, of any state: one the owner started by hand. That says what it is and how it stops, by the name the
// office gives it; the office's fire only where it can end that session's terminal (officeEnds). Any other id, and a
// session a hire fired or failed still works in, is gmFireNoHire.
func (d *Deck) notAHire(id string) string {
	session, live := strings.CutPrefix(id, "live:")
	if !live || session == "" {
		return gmFireNoHire
	}
	var found *liveSession
	for _, l := range d.frontDeskLive() {
		if l.ID == session {
			found = &l
		}
	}
	if found == nil {
		return gmFireNoHire
	}
	file := readRegistry(registryPath(), false)
	for _, h := range file.hires {
		if deskWorks(*found, h, file.hookKeys) {
			return gmFireNoHire
		}
	}
	d.mu.Lock()
	name := cmpOr(officeName(d.config.Layout.Room.Team, found.Project), lastPart(found.Project))
	ends := false
	if s := d.sessions.Get(session); s != nil {
		ends = d.officeEnds(s.Tab)
	}
	d.mu.Unlock()
	if name == "" {
		name = "That desk"
	}
	if ends {
		return name + " is a session you started yourself, not a hire, so the General Manager can't fire it. To stop it, quit it in its own window, or hold its desk in the office and fire it."
	}
	return name + " is a session you started yourself, not a hire, so the General Manager can't fire it. To stop it, quit it in its own window."
}

// officeEnds is whether the office's fire on a desk can end the session in tab, with the lock held: a launcher's window
// still connected, on every system; under the Mac app, any other tab the app says it can close (as the office shows
// its fire, addMacControls: a Terminal, iTerm2 or Ghostty tab too); elsewhere a tmux, WezTerm or kitty pane, away from
// Windows (where nothing tells what is in front of a pane, so Close leaves it). Any other terminal, the office answers
// that it can't.
func (d *Deck) officeEnds(tab string) bool {
	kind, id, _ := splitTab(tab)
	if kind == "launcher" {
		_, connected := d.launchers[id]
		return connected
	}
	if d.mac.host != nil {
		return d.mac.abilities[tab].Fire
	}
	switch kind {
	case "tmux", "wezterm", "kitty":
		return runtime.GOOS != "windows"
	}
	return false
}

// afterGMFire is what the office's fire does once a hire is gone (GM token stops, waiting mail fails, tab goes); launcher is taken before the fire.
func (d *Deck) afterGMFire(h Hire, launcher string) {
	if h.Role == gmRole {
		d.clearFiredGMToken()
		d.dropRemembered() // gmremember.go
	}
	if d.mail != nil {
		d.mail.failTo(h.ID)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	for token, pending := range d.hires {
		if pending.hireID == h.ID {
			delete(d.hires, token)
		}
	}
	if d.sessions.Prune(func(tab string) bool {
		kind, id, socket := splitTab(tab)
		return !(kind == "launcher" && launcher != "" && id == launcher || kind == "tmux" && ownTmuxTab(h, socket))
	}, nowMillis()) {
		d.changed()
	}
}
