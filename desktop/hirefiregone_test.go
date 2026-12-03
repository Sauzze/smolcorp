package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// FXHIREFIREGONE: on Windows, Setup's Fire… with force takes a team hire in a launcher's window off the team when no
// window is connected under its id, as every such row is after a restart of the core (fireUnreachedHire, as
// FXGMFIREGONE does for a General Manager). It's marked fired as the registry's edit marks it, mail waiting for it
// fails, and nothing is looked at, typed, stopped or removed; no token changes. The GM's token, a tool's key and a
// phone get today's answers. The rows use gmfiregone_test.go's rig: no build tag, the gate set by each row, and
// gmfiregone_window_test.go's team row (not on Windows) proves the gate as built.

// goneTeamRow is an open team hire's row in a launcher's window, with its worktree made on disk and no window
// connected.
func goneTeamRow(t *testing.T, id, nickname string) func() Hire {
	return func() Hire {
		tree := filepath.Join(homeDir, "proj-"+strings.ToLower(nickname)+"-wt")
		if err := os.MkdirAll(tree, 0o755); err != nil {
			t.Fatal(err)
		}
		return Hire{ID: id, Name: "Janitor", Nickname: nickname, Role: "janitor", State: "working", Folder: keptPath(homeDir),
			Worktree: keptPath(tree), ViaLauncher: true}
	}
}

// The GM token as the deck holds it.
func goneHeldToken(w *winRig) string {
	w.d.mu.Lock()
	defer w.d.mu.Unlock()
	return w.d.gmToken
}

// A team launcher row left from before a restart, with an open GM row beside it: without force refused, saying what
// force does; the GM's own fire, a tool's key and a phone get today's answers; with force from the page it's marked
// fired with the note, its mail fails, and the GM's token and row are left as they were, with no word of a token.
func TestSetupsForceTakesATeamHireWithNoWindowOffTheTeam(t *testing.T) {
	rex := goneTeamRow(t, "teamgone0002", "Rex")
	ada := func() Hire { return goneGMRow("gmgone000010", "Ada", true) }
	w := goneRig(t, true, rex, ada)
	token := goneHeldToken(w)

	// 1. Without force: today's refusal, then what force does; nothing changes.
	status, text := w.post("/setup/gm/fire", map[string]any{"id": rex().ID}, winAsPage)
	t.Logf("without force: %d %q", status, text)
	if status != http.StatusConflict || text != "Couldn't reach Rex's window, so nothing was changed. Fire again with force to take Rex off the team. "+
		"If its window is still open, close it there." || text != unreachedRefusal(rex()) || goneState(t, rex().ID) != "working" {
		t.Errorf("without force: %d %q, row %q", status, text, goneState(t, rex().ID))
	}

	// 2. The GM's own fire of a team hire is refused, with force too, and sends it to the owner (FXGMFIREWORDS); a tool's
	// key and a phone never reach the route.
	status, text = w.post("/setup/gm/fire", map[string]any{"id": rex().ID, "force": true}, winAsGM)
	t.Logf("the GM's token, with force: %d %q", status, text)
	if status != http.StatusConflict || text != "Couldn't reach Rex's window, so nothing was changed. Ask the owner to fire it with force from Setup." || goneState(t, rex().ID) != "working" {
		t.Errorf("the GM's token: %d %q, row %q", status, text, goneState(t, rex().ID))
	}
	body := `{"id":"` + rex().ID + `","force":true}`
	tool := serve(t, w.d, call{method: "POST", target: "/setup/gm/fire", host: "localhost", from: thisComputer, body: body, asTool: true, headers: map[string]string{setupHeader: "1"}})
	phone := serve(t, w.d, call{method: "POST", target: "/setup/gm/fire", host: "192.168.1.5:7710", from: "192.168.1.20:52000", body: body, headers: map[string]string{setupHeader: "1"}})
	w.d.watching.Wait()
	t.Logf("with force: a tool's key %d, a phone %d", tool.Code, phone.Code)
	if tool.Code/100 != 4 || phone.Code/100 != 4 || goneState(t, rex().ID) != "working" {
		t.Errorf("a tool's key %d %q, a phone %d %q, row %q", tool.Code, tool.Body, phone.Code, phone.Body, goneState(t, rex().ID))
	}

	// 3. With force, from the page: marked fired, with the note and no token line though a GM is hired; its mail fails.
	if _, err := w.d.mail.add(mailRequest{From: mailFromGM, To: "Rex", Text: "hello", ID: "mail-rex", IDGiven: true,
		Resolve: func() (mailDest, *mailError) { return mailDest{ID: rex().ID, Name: "Rex"}, nil }}); err != nil {
		t.Fatal(err)
	}
	status, text = w.post("/setup/gm/fire", map[string]any{"id": rex().ID, "force": true}, winAsPage)
	kept, code := goneToken(t, w)
	t.Logf("with force: %d %q, row %q; token kept %v, a GM route answers %d", status, text, goneState(t, rex().ID), kept, code)
	if goneFired(status, text) != "Rex is marked fired. If its window is still open, close it: Smolcorp couldn't reach it to close it." || goneState(t, rex().ID) != "fired" {
		t.Fatalf("with force: %d %q, row %q", status, text, goneState(t, rex().ID))
	}
	if m, _ := w.d.mail.get("mail-rex"); m.State != mailFailed || m.Note != "Rex is gone." {
		t.Errorf("after the fire, its mail: %+v", m)
	}
	if goneHeldToken(w) != token || !kept || code != http.StatusBadRequest || goneState(t, ada().ID) != "working" {
		t.Errorf("the GM: token the same %v, GM route %d, row %q", goneHeldToken(w) == token, code, goneState(t, ada().ID))
	}
	if len(w.opened) != 0 {
		t.Errorf("windows opened: %q", w.opened)
	}
	// Fired again: today's answer.
	if status, text := w.post("/setup/gm/fire", map[string]any{"id": rex().ID, "force": true}, winAsPage); status != http.StatusConflict || text != "Rex is already gone." {
		t.Errorf("fired again: %d %q", status, text)
	}
}

// A team launcher row with no window under its id, while its start waits or a window that may be its own (started with
// its role, or none) connected again in its worktree without its id: force is refused as the registry's edit refuses
// it, and nothing changes. A window started with another role there can't be its own, and doesn't stop it.
func TestSetupsForceLeavesATeamHireWhoseWindowMayStillConnect(t *testing.T) {
	rex := goneTeamRow(t, "teamgone0003", "Rex")
	w := goneRig(t, true, rex)
	w.d.mu.Lock()
	w.d.hires["gone-waiting"] = &pendingHire{desk: -1, at: time.Now(), hireID: rex().ID}
	w.d.mu.Unlock()
	status, text := w.post("/setup/gm/fire", map[string]any{"id": rex().ID, "force": true}, winAsPage)
	t.Logf("its start waits: %d %q", status, text)
	if status != http.StatusConflict || text != "Rex is still starting, so it wasn't marked fired: try again in a moment, or fire Rex once it's up." || goneState(t, rex().ID) != "working" {
		t.Errorf("its start waits: %d %q, row %q", status, text, goneState(t, rex().ID))
	}
	w.d.mu.Lock()
	delete(w.d.hires, "gone-waiting")
	w.d.mu.Unlock()
	idless := func(role string) (int, string) {
		w.d.mu.Lock()
		w.d.launchers["L-gone-idless"] = &launcherTab{office: true, folder: rex().Worktree.storedOnly(), role: role, desk: -1}
		w.d.mu.Unlock()
		defer func() {
			w.d.mu.Lock()
			delete(w.d.launchers, "L-gone-idless")
			w.d.mu.Unlock()
		}()
		return w.post("/setup/gm/fire", map[string]any{"id": rex().ID, "force": true}, winAsPage)
	}
	for _, role := range []string{"janitor", ""} {
		status, text = idless(role)
		t.Logf("a window without its id, role %q, in its worktree: %d %q", role, status, text)
		if status != http.StatusConflict || text != "Smolcorp can't tell whether Rex's window is still running, so it wasn't marked fired. "+
			"A window connected again in its worktree without its id, and Smolcorp can't end that: close it there, then try again." || goneState(t, rex().ID) != "working" {
			t.Errorf("a window without its id, role %q: %d %q, row %q", role, status, text, goneState(t, rex().ID))
		}
	}
	status, text = idless("coder")
	t.Logf("a coder's window without its id in its worktree: %d %q", status, text)
	if goneFired(status, text) != "Rex is marked fired. If its window is still open, close it: Smolcorp couldn't reach it to close it." || goneState(t, rex().ID) != "fired" {
		t.Errorf("a coder's window without its id: %d %q, row %q", status, text, goneState(t, rex().ID))
	}
}

// A team hire whose launcher's window is connected is fired as before, with or without force: the window is looked at
// and stopped, and a busy one needs force.
func TestSetupsForceOnATeamHireWhoseWindowIsConnectedFiresItAsBefore(t *testing.T) {
	w := goneRig(t, true)
	w.shows = PaneBusy
	h := w.hire("janitor")
	status, text := w.post("/setup/gm/fire", map[string]any{"id": h.ID}, winAsPage)
	if stops, _, _ := w.launchers[h.ID].seen(); status != http.StatusConflict || !strings.HasSuffix(text, " is working right now. Wait until it is done, or fire with force.") || stops != 0 || goneState(t, h.ID) != "working" {
		t.Errorf("busy, without force: %d %q, stops %d, row %q", status, text, stops, goneState(t, h.ID))
	}
	status, text = w.post("/setup/gm/fire", map[string]any{"id": h.ID, "force": true}, winAsPage)
	stops, typed, pasted := w.launchers[h.ID].seen()
	t.Logf("busy, with force: %d %q, stops %d, row %q", status, text, stops, goneState(t, h.ID))
	if status != http.StatusNoContent || stops != 1 || len(typed)+len(pasted) != 0 || goneState(t, h.ID) != "fired" {
		t.Errorf("busy, with force: %d %q, stops %d, typed %q %q, row %q", status, text, stops, typed, pasted, goneState(t, h.ID))
	}
}

// A team hire on its own tmux server, or in a window of its own, is never taken this way: with the gate on, Setup's
// force gets the same answer as with it off, and its row ends the same.
func TestSetupsForceOnATeamHireNotInALaunchersWindowIsAsBeforeWithTheGateOn(t *testing.T) {
	for _, kind := range []string{"tmux", "own window"} {
		answers := map[bool][3]any{}
		for _, here := range []bool{false, true} {
			row := func() Hire {
				h := Hire{ID: "teamgone0004", Name: "Janitor", Nickname: "Rex", Role: "janitor", State: "working", Folder: keptPath(homeDir)}
				if kind == "tmux" {
					h.TmuxSocket = filepath.Join(homeDir, "stand-in-tmux-socket")
				}
				return h
			}
			w := goneRig(t, here, row)
			status, text := w.post("/setup/gm/fire", map[string]any{"id": row().ID, "force": true}, winAsPage)
			t.Logf("%s, gate %v, with force: %d %q, row %q", kind, here, status, text, goneState(t, row().ID))
			if text == unreachedRefusal(row()) || goneFired(status, text) == unreachedFired(row(), nil) {
				t.Errorf("%s, gate %v: %d %q", kind, here, status, text)
			}
			answers[here] = [3]any{status, text, goneState(t, row().ID)}
			stopDecksOf(t)
		}
		if answers[true] != answers[false] {
			t.Errorf("%s: with the gate on %v, off %v", kind, answers[true], answers[false])
		}
	}
}

// goneAnswer is a 200's JSON answer, or nil for any other.
func goneAnswer(status int, text string) map[string]any {
	var answer map[string]any
	if status != http.StatusOK || json.Unmarshal([]byte(text), &answer) != nil {
		return nil
	}
	return answer
}

// RTHIREFIREGONE N1: force with "Remove its worktree too" marks a team launcher row with no window fired, as without
// it, but its window may still be at work in its worktree, so the worktree stays and the answer says so (kept, as the
// own-window fire's), with the worktree and its branch for the page to name. Without the removal asked, or with no
// worktree, there's no kept.
func TestSetupsForceKeepsATeamHiresWorktreeItWasAskedToRemoveAndSaysSo(t *testing.T) {
	rex := func() Hire { h := goneTeamRow(t, "teamgone0006", "Rex")(); h.Branch = "hire/rex"; return h }
	bo := goneTeamRow(t, "teamgone0007", "Bo")
	cy := func() Hire {
		return Hire{ID: "teamgone0008", Name: "Janitor", Nickname: "Cy", Role: "janitor", State: "working", Folder: keptPath(homeDir), ViaLauncher: true}
	}
	w := goneRig(t, true, rex, bo, cy)
	status, text := w.post("/setup/gm/fire", map[string]any{"id": rex().ID, "force": true, "removeWorktree": true}, winAsPage)
	_, err := os.Stat(rex().Worktree.storedOnly())
	t.Logf("with force and removeWorktree: %d %s, row %q, worktree on disk %v", status, text, goneState(t, rex().ID), err == nil)
	answer := goneAnswer(status, text)
	if answer == nil || answer["note"] != "Rex is marked fired. If its window is still open, close it: Smolcorp couldn't reach it to close it." ||
		answer["kept"] != "Its window may still be at work in it, so remove it yourself once it's closed." ||
		answer["worktree"] != rex().Worktree.storedOnly() || answer["branch"] != "hire/rex" || goneState(t, rex().ID) != "fired" || err != nil {
		t.Errorf("with force and removeWorktree: %d %s, row %q, worktree %v", status, text, goneState(t, rex().ID), err)
	}
	for _, c := range []struct {
		row  Hire
		body map[string]any
	}{
		{bo(), map[string]any{"id": bo().ID, "force": true}},
		{cy(), map[string]any{"id": cy().ID, "force": true, "removeWorktree": true}},
	} {
		status, text := w.post("/setup/gm/fire", c.body, winAsPage)
		t.Logf("%s, %v: %d %s", c.row.Nickname, c.body, status, text)
		if answer := goneAnswer(status, text); answer == nil || answer["kept"] != nil || answer["worktree"] != nil || goneState(t, c.row.ID) != "fired" {
			t.Errorf("%s: %d %s, row %q", c.row.Nickname, status, text, goneState(t, c.row.ID))
		}
	}
	if _, err := os.Stat(bo().Worktree.storedOnly()); err != nil {
		t.Errorf("Bo's worktree: %v", err)
	}
}

// RTHIREFIREGONE N2: a team launcher row with no worktree is looked for in its folder, so the refusal says "its
// folder" when a window that may be its own connected again there without its id.
func TestSetupsForceOnATeamHireWithNoWorktreeSaysItsFolder(t *testing.T) {
	bo := func() Hire {
		folder := filepath.Join(homeDir, "plain-folder")
		if err := os.MkdirAll(folder, 0o755); err != nil {
			t.Fatal(err)
		}
		return Hire{ID: "teamgone0009", Name: "Janitor", Nickname: "Bo", Role: "janitor", State: "working", Folder: keptPath(folder), ViaLauncher: true}
	}
	w := goneRig(t, true, bo)
	w.d.mu.Lock()
	w.d.launchers["L-gone-folder"] = &launcherTab{office: true, folder: bo().Folder.storedOnly(), role: "janitor", desk: -1}
	w.d.mu.Unlock()
	status, text := w.post("/setup/gm/fire", map[string]any{"id": bo().ID, "force": true}, winAsPage)
	t.Logf("no worktree, a window without its id in its folder: %d %q", status, text)
	if status != http.StatusConflict || text != "Smolcorp can't tell whether Bo's window is still running, so it wasn't marked fired. "+
		"A window connected again in its folder without its id, and Smolcorp can't end that: close it there, then try again." || goneState(t, bo().ID) != "working" {
		t.Errorf("no worktree: %d %q, row %q", status, text, goneState(t, bo().ID))
	}
}

// FXGMFIREWORDS: on Windows, the GM's own fire of a team launcher row with no window is refused as before, with or
// without force, and its answer adds who can take it off the team. No power changes: the row stays as it was. The
// page's refusal keeps its own force sentence, a team hire in tmux keeps its words, and with the gate off (a Mac or
// Linux) the GM's answer is as before.
func TestTheGMsFireOfATeamHireWithNoWindowSaysToAskTheOwner(t *testing.T) {
	rex := goneTeamRow(t, "teamgone0010", "Rex")
	tmux := func() Hire {
		return Hire{ID: "teamgone0011", Name: "Janitor", Nickname: "Ty", Role: "janitor", State: "working", Folder: keptPath(homeDir),
			TmuxSocket: filepath.Join(homeDir, "stand-in-tmux-socket")}
	}
	const ask = " Ask the owner to fire it with force from Setup."
	for _, here := range []bool{true, false} {
		w := goneRig(t, here, rex, tmux)
		for _, force := range []bool{false, true} {
			status, text := w.post("/setup/gm/fire", map[string]any{"id": rex().ID, "force": force}, winAsGM)
			want := "Couldn't reach Rex's window, so nothing was changed."
			if here {
				want += ask
			}
			t.Logf("gate %v, the GM's token, force %v: %d %q", here, force, status, text)
			if status != http.StatusConflict || text != want || goneState(t, rex().ID) != "working" {
				t.Errorf("gate %v, force %v: %d %q, row %q", here, force, status, text, goneState(t, rex().ID))
			}
		}
		status, text := w.post("/setup/gm/fire", map[string]any{"id": tmux().ID, "force": true}, winAsGM)
		t.Logf("gate %v, the GM's token on a tmux row: %d %q", here, status, text)
		if status != http.StatusConflict || strings.Contains(text, ask) || goneState(t, tmux().ID) != "working" {
			t.Errorf("gate %v, a tmux row: %d %q", here, status, text)
		}
		if here {
			status, text = w.post("/setup/gm/fire", map[string]any{"id": rex().ID}, winAsPage)
			if status != http.StatusConflict || text != unreachedRefusal(rex()) || strings.Contains(text, ask) {
				t.Errorf("the page, without force: %d %q", status, text)
			}
			// Only that refusal gains the sentence: one for a fire already under way keeps its own words.
			firing.Lock()
			firing.ids[rex().ID] = true
			firing.Unlock()
			status, text = w.post("/setup/gm/fire", map[string]any{"id": rex().ID, "force": true}, winAsGM)
			firing.Lock()
			delete(firing.ids, rex().ID)
			firing.Unlock()
			t.Logf("the GM's token while a fire is under way: %d %q", status, text)
			if status != http.StatusConflict || text != beingFiredAlready(rex()) || goneState(t, rex().ID) != "working" {
				t.Errorf("while a fire is under way: %d %q", status, text)
			}
		}
		stopDecksOf(t)
	}
}
