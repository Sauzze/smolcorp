package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// FXGMFIREGONE: on Windows, Setup's Fire… with force takes a General Manager whose window Smolcorp can't reach off the
// team (fireUnreachedHire): a launcher's row with no window connected under its id, as every such row is after a restart
// of the core, and a row in a window of its own. It's marked fired as the registry's edit marks it, its token goes as at
// any GM's fire, and nothing is looked at, typed, stopped or removed. Started from FXROMAINB4Y1264R1's stand-in proof,
// which found Setup's fire refused with force too. No build tag: the rows set gmFireUnreachedHere themselves (on, or
// off for the Mac's and Linux's way) on every system, so TestTheUnreachedGMFireIsWindowsAlone checks its value as built,
// and gmfiregone_window_test.go a Mac's and Linux's own-window fire with it (FXGMFIREGONER1 B1). The rows are written
// straight into the registry of the Windows-path rig (newWinRig), with no launcher connected under their ids.

// goneGMRow is an open General Manager's row with no window connected: a launcher's (viaLauncher) or one of its own.
func goneGMRow(id, nickname string, viaLauncher bool) Hire {
	return Hire{ID: id, Name: "General Manager", Nickname: nickname, Role: gmRole, State: "working", Folder: keptPath(homeDir), ViaLauncher: viaLauncher}
}

// goneRig is newWinRig with gmFireUnreachedHere set to here and rows added to its registry.
func goneRig(t *testing.T, here bool, rows ...func() Hire) *winRig {
	t.Helper()
	swap(t, &gmFireUnreachedHere, here)
	w := newWinRig(t)
	var hires []Hire
	for _, row := range rows {
		hires = append(hires, row()) // made once the rig's home is set
	}
	if err := updateRegistry(func(f *registryFile) { f.hires = append(f.hires, hires...) }); err != nil {
		t.Fatal(err)
	}
	return w
}

func goneState(t *testing.T, id string) string {
	t.Helper()
	for _, h := range winRegistry(t) {
		if h.ID == id {
			return h.State
		}
	}
	return ""
}

// goneToken is whether the deck still holds a GM token, and what a GM route answers the rig's token: 400 for the empty
// body while it works, 401 once it doesn't.
func goneToken(t *testing.T, w *winRig) (kept bool, code int) {
	t.Helper()
	w.d.mu.Lock()
	kept = w.d.gmToken != ""
	w.d.mu.Unlock()
	r := serve(t, w.d, call{method: "POST", target: "/setup/gm/nickname", host: "localhost", from: thisComputer, body: `{}`,
		withoutSetupKey: true, headers: map[string]string{setupHeader: "1", gmTokenHeader: w.token}})
	w.d.watching.Wait()
	return kept, r.Code
}

// goneFired is a 200's note, or "" for any other answer.
func goneFired(status int, text string) string {
	var answer struct {
		OK   bool   `json:"ok"`
		Note string `json:"note"`
	}
	if status != http.StatusOK || json.Unmarshal([]byte(text), &answer) != nil || !answer.OK {
		return ""
	}
	return answer.Note
}

// The demo's two looks (demooffice.go): Setup's state and the demo's own route both say whether a GM is hired.
func goneDemoSeesAGM(t *testing.T, w *winRig) bool {
	t.Helper()
	answer, _, _ := w.d.demoAnswer("")
	return answer["gmHired"] == true || readRegistry(registryPath(), false).gmIsHired()
}

// Two launcher GM rows left from before a restart: without force each is refused, saying what force does; the GM's
// token, a tool's key and a phone never get past; with force from the page each is marked fired, the token goes only
// with the last, and then the demo no longer sees a GM and the update's line is no longer a step.
func TestSetupsForceTakesALauncherGMWithNoWindowOffTheTeam(t *testing.T) {
	ada := func() Hire { return goneGMRow("gmgone000001", "Ada", true) }
	bea := func() Hire { return goneGMRow("gmgone000002", "Bea", true) }
	w := goneRig(t, true, ada, bea)
	// The update's note, written after both rows were hired: they're "from before", so the update's line is a step.
	if err := writeKeysChanged(filepath.Join(supportDir, recordsRotatedFile), &updateNote{At: time.Now().UnixMilli()}); err != nil {
		t.Fatal(err)
	}
	if c := w.d.updateCheck(time.Now()); c == nil || c.Status != checkTodo {
		t.Fatalf("before: the update's line is %+v, want a step", c)
	}

	// 1. Without force: nothing changes, and the answer says what force does.
	for _, h := range []Hire{ada(), bea()} {
		status, text := w.post("/setup/gm/fire", map[string]any{"id": h.ID}, winAsPage)
		t.Logf("fire %s without force: %d %q", h.ID, status, text)
		if status != http.StatusConflict || text != unreachedRefusal(h) || goneState(t, h.ID) != "working" {
			t.Errorf("fire %s without force: %d %q, row %q", h.ID, status, text, goneState(t, h.ID))
		}
	}
	if _, text := w.post("/setup/gm/fire", map[string]any{"id": ada().ID}, winAsPage); text != "Couldn't reach Ada's window, so nothing was changed. "+
		"Fire again with force to take Ada off the team: its token then stops working, unless another General Manager is still hired. "+
		"If its window is still open, close it there." {
		t.Errorf("the words: %q", text)
	}

	// 2. Only the owner's page: the GM's token (and so MCP, which uses it) is refused as ever, a tool's key and a phone
	// never reach the route.
	if status, text := w.post("/setup/gm/fire", map[string]any{"id": ada().ID, "force": true}, winAsGM); status != http.StatusConflict || text != gmFireNotSelf {
		t.Errorf("the GM's token: %d %q", status, text)
	}
	body := `{"id":"` + ada().ID + `","force":true}`
	tool := serve(t, w.d, call{method: "POST", target: "/setup/gm/fire", host: "localhost", from: thisComputer, body: body, asTool: true, headers: map[string]string{setupHeader: "1"}})
	phone := serve(t, w.d, call{method: "POST", target: "/setup/gm/fire", host: "192.168.1.5:7710", from: "192.168.1.20:52000", body: body, headers: map[string]string{setupHeader: "1"}})
	w.d.watching.Wait()
	t.Logf("with force: a tool's key %d, a phone %d", tool.Code, phone.Code)
	if tool.Code/100 != 4 || phone.Code/100 != 4 || goneState(t, ada().ID) != "working" {
		t.Errorf("a tool's key %d %q, a phone %d %q, row %q", tool.Code, tool.Body, phone.Code, phone.Body, goneState(t, ada().ID))
	}
	if kept, code := goneToken(t, w); !kept || code != http.StatusBadRequest {
		t.Fatalf("before force: token kept %v, a GM route answers %d", kept, code)
	}
	// Mail waiting for Ada fails at her fire, as at any GM's (afterGMFire); Bea's waits until hers (FXGMFIREGONER1 N5).
	for _, h := range []Hire{ada(), bea()} {
		if _, err := w.d.mail.add(mailRequest{From: mailFromGM, To: h.Nickname, Text: "hello", ID: "mail-" + h.ID, IDGiven: true,
			Resolve: func() (mailDest, *mailError) { return mailDest{ID: h.ID, Name: h.Nickname}, nil }}); err != nil {
			t.Fatal(err)
		}
	}
	mailTo := func(h Hire) mailMessage { m, _ := w.d.mail.get("mail-" + h.ID); return m }

	// 3. With force, from the page: each is marked fired; the token works after the first, and the note says so; it's
	// gone after the last. Each one's mail fails at its fire.
	for i, h := range []Hire{ada(), bea()} {
		if m := mailTo(h); m.State != mailQueued {
			t.Errorf("before %s's fire, its mail: %+v", h.ID, m)
		}
		status, text := w.post("/setup/gm/fire", map[string]any{"id": h.ID, "force": true}, winAsPage)
		kept, code := goneToken(t, w)
		last := i == 1
		t.Logf("fire %s with force: %d %q, row %q; token kept %v, a GM route answers %d; demo sees a GM %v", h.ID, status, text, goneState(t, h.ID), kept, code, goneDemoSeesAGM(t, w))
		want := h.Nickname + " is marked fired. If its window is still open, close it: Smolcorp couldn't reach it to close it."
		if !last {
			want += " Its token still works while Bea is hired, so close its window now."
		}
		if goneFired(status, text) != want || goneState(t, h.ID) != "fired" {
			t.Fatalf("fire %s with force: %d %q, row %q\nwant the note %q", h.ID, status, text, goneState(t, h.ID), want)
		}
		if m := mailTo(h); m.State != mailFailed || m.Note != h.Nickname+" is gone." {
			t.Errorf("after %s's fire, its mail: %+v", h.ID, m)
		}
		if m := mailTo(bea()); !last && m.State != mailQueued {
			t.Errorf("after %s's fire, Bea's mail: %+v", h.ID, m)
		}
		if kept == last || (code == http.StatusUnauthorized) != last || goneDemoSeesAGM(t, w) == last {
			t.Errorf("after %s: token kept %v, GM route %d, demo sees a GM %v", h.ID, kept, code, goneDemoSeesAGM(t, w))
		}
	}
	// Nothing was ever opened or started for them.
	if len(w.opened) != 0 {
		t.Errorf("windows opened: %q", w.opened)
	}
	// The update's line is a plain note now, not a step.
	if c := w.d.updateCheck(time.Now()); c == nil || c.Status != checkInfo {
		t.Errorf("after: the update's line is %+v, want a plain note", c)
	} else {
		t.Logf("the update's line after: %q", c.Status)
	}
	// Fired again: today's answer.
	if status, text := w.post("/setup/gm/fire", map[string]any{"id": bea().ID, "force": true}, winAsPage); status != http.StatusConflict || text != "Bea is already gone." {
		t.Errorf("fired again: %d %q", status, text)
	}
}

// A GM row in a window of its own (no launcher, no tmux): without force refused, saying so; with force marked fired,
// saying to close its window. With a launcher GM still open the token stays, and the note says it still works there
// (FXGMFIREGONER1 N4); it goes with that one, whose note says nothing of a token.
func TestSetupsForceTakesAGMInAWindowOfItsOwnOffTheTeam(t *testing.T) {
	cy := func() Hire { return goneGMRow("gmgone000003", "Cy", false) }
	dee := func() Hire { return goneGMRow("gmgone000004", "Dee", true) }
	w := goneRig(t, true, cy, dee)
	status, text := w.post("/setup/gm/fire", map[string]any{"id": cy().ID}, winAsPage)
	t.Logf("fire Cy without force: %d %q", status, text)
	if status != http.StatusConflict || text != unreachedRefusal(cy()) || goneState(t, cy().ID) != "working" {
		t.Errorf("without force: %d %q, row %q", status, text, goneState(t, cy().ID))
	}
	// A start under way is still refused, as the registry's edit refuses it.
	done := deskStarting(cy().ID)
	status, text = w.post("/setup/gm/fire", map[string]any{"id": cy().ID, "force": true}, winAsPage)
	done()
	if status != http.StatusConflict || text != "Cy is still starting, so it wasn't marked fired: try again in a moment, or fire Cy once it's up." || goneState(t, cy().ID) != "working" {
		t.Errorf("while it starts: %d %q, row %q", status, text, goneState(t, cy().ID))
	}
	status, text = w.post("/setup/gm/fire", map[string]any{"id": cy().ID, "force": true}, winAsPage)
	kept, code := goneToken(t, w)
	t.Logf("fire Cy with force: %d %q, row %q; token kept %v, a GM route answers %d", status, text, goneState(t, cy().ID), kept, code)
	if goneFired(status, text) != "Cy is marked fired. If its window is still open, close it: Smolcorp couldn't reach it to close it. "+
		"Its token still works while Dee is hired, so close its window now." || goneState(t, cy().ID) != "fired" {
		t.Fatalf("with force: %d %q, row %q", status, text, goneState(t, cy().ID))
	}
	if !kept || code != http.StatusBadRequest || !goneDemoSeesAGM(t, w) {
		t.Errorf("Dee is still hired: token kept %v, GM route %d, demo sees a GM %v", kept, code, goneDemoSeesAGM(t, w))
	}
	status, text = w.post("/setup/gm/fire", map[string]any{"id": dee().ID, "force": true}, winAsPage)
	kept, code = goneToken(t, w)
	t.Logf("fire Dee with force: %d %q; token kept %v, a GM route answers %d", status, text, kept, code)
	if goneFired(status, text) != "Dee is marked fired. If its window is still open, close it: Smolcorp couldn't reach it to close it." ||
		goneState(t, dee().ID) != "fired" || kept || code != http.StatusUnauthorized || goneDemoSeesAGM(t, w) {
		t.Errorf("the last: %d %q, token kept %v, GM route %d, demo sees a GM %v", status, text, kept, code, goneDemoSeesAGM(t, w))
	}
}

// A launcher row with no window under its id, while its start waits or a window that may be its own connected again in
// its folder without its id: force is refused as the registry's edit refuses it, and nothing changes. A team hire's
// window there can't be the GM's, and doesn't stop it.
func TestSetupsForceLeavesAnUnreachedGMWhoseWindowMayStillConnect(t *testing.T) {
	ada := func() Hire { return goneGMRow("gmgone000005", "Ada", true) }
	w := goneRig(t, true, ada)
	w.d.mu.Lock()
	w.d.hires["gone-waiting"] = &pendingHire{desk: -1, at: time.Now(), hireID: ada().ID}
	w.d.mu.Unlock()
	status, text := w.post("/setup/gm/fire", map[string]any{"id": ada().ID, "force": true}, winAsPage)
	t.Logf("its start waits: %d %q", status, text)
	if status != http.StatusConflict || text != "Ada is still starting, so it wasn't marked fired: try again in a moment, or fire Ada once it's up." {
		t.Errorf("its start waits: %d %q", status, text)
	}
	w.d.mu.Lock()
	delete(w.d.hires, "gone-waiting")
	w.d.mu.Unlock()
	// A window connected again without its id that may be Ada's: started as a GM, or with no role, in her folder or
	// under it (FXGMFIREGONER1 N1).
	idless := func(role, folder string) (int, string) {
		w.d.mu.Lock()
		w.d.launchers["L-gone-idless"] = &launcherTab{office: true, folder: folder, role: role, desk: -1}
		w.d.mu.Unlock()
		defer func() {
			w.d.mu.Lock()
			delete(w.d.launchers, "L-gone-idless")
			w.d.mu.Unlock()
		}()
		return w.post("/setup/gm/fire", map[string]any{"id": ada().ID, "force": true}, winAsPage)
	}
	under := filepath.Join(homeDir, "proj-janitor-wt") // a team hire's worktree under it
	if err := os.MkdirAll(under, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ role, folder string }{{"", homeDir}, {gmRole, homeDir}, {"", under}, {gmRole, under}} {
		status, text = idless(c.role, c.folder)
		t.Logf("a window without its id, role %q in %s: %d %q", c.role, c.folder, status, text)
		if status != http.StatusConflict || text != "Smolcorp can't tell whether Ada's window is still running, so it wasn't marked fired. "+
			"A window connected again in its folder without its id, and it may be this General Manager's: close it there, then try again." {
			t.Errorf("a window without its id, role %q in %s: %d %q", c.role, c.folder, status, text)
		}
		if kept, code := goneToken(t, w); goneState(t, ada().ID) != "working" || !kept || code != http.StatusBadRequest {
			t.Errorf("row %q, token kept %v, GM route %d", goneState(t, ada().ID), kept, code)
		}
	}
	// A team hire's window under her folder (its worktree) can't be hers: it no longer stops her force.
	status, text = idless("janitor", under)
	t.Logf("a janitor's window without its id under her folder: %d %q", status, text)
	if goneFired(status, text) != "Ada is marked fired. If its window is still open, close it: Smolcorp couldn't reach it to close it." || goneState(t, ada().ID) != "fired" {
		t.Errorf("a janitor's window without its id: %d %q, row %q", status, text, goneState(t, ada().ID))
	}
}

// A GM whose launcher's window is connected is fired as before, with or without force: the window is looked at and
// stopped, and a busy one needs force.
func TestSetupsForceOnAGMWhoseWindowIsConnectedFiresItAsBefore(t *testing.T) {
	w := goneRig(t, true)
	w.shows = PaneBusy
	gm := w.hire("gm")
	status, text := w.post("/setup/gm/fire", map[string]any{"id": gm.ID}, winAsPage)
	if stops, _, _ := w.launchers[gm.ID].seen(); status != http.StatusConflict || !strings.HasSuffix(text, " is working right now. Wait until it is done, or fire with force.") || stops != 0 || goneState(t, gm.ID) != "working" {
		t.Errorf("busy, without force: %d %q, stops %d, row %q", status, text, stops, goneState(t, gm.ID))
	}
	status, text = w.post("/setup/gm/fire", map[string]any{"id": gm.ID, "force": true}, winAsPage)
	stops, typed, pasted := w.launchers[gm.ID].seen()
	w.d.mu.Lock()
	kept := w.d.gmToken != ""
	w.d.mu.Unlock()
	t.Logf("busy, with force: %d %q, stops %d, row %q, token kept %v", status, text, stops, goneState(t, gm.ID), kept)
	if status != http.StatusNoContent || stops != 1 || len(typed)+len(pasted) != 0 || goneState(t, gm.ID) != "fired" || kept {
		t.Errorf("busy, with force: %d %q, stops %d, typed %q %q, row %q, token kept %v", status, text, stops, typed, pasted, goneState(t, gm.ID), kept)
	}
}

// On a Mac and on Linux (gmFireUnreachedHere off), a launcher GM row and a launcher team row with no window are refused
// with force as before (on Windows the team row is taken too since FXHIREFIREGONE: hirefiregone_test.go).
func TestSetupsForceOnAnUnreachedRowIsRefusedAsBeforeElsewhereAndForTheTeam(t *testing.T) {
	ada := func() Hire { return goneGMRow("gmgone000006", "Ada", true) }
	w := goneRig(t, false, ada)
	status, text := w.post("/setup/gm/fire", map[string]any{"id": ada().ID, "force": true}, winAsPage)
	t.Logf("a Mac or Linux, with force: %d %q", status, text)
	if status != http.StatusConflict || text != "Couldn't reach Ada's window, so nothing was changed." || goneState(t, ada().ID) != "working" {
		t.Errorf("a Mac or Linux: %d %q, row %q", status, text, goneState(t, ada().ID))
	}
	stopDecksOf(t)
	janitor := func() Hire {
		return Hire{ID: "teamgone0001", Name: "Janitor", Role: "janitor", State: "working", Folder: keptPath(homeDir), ViaLauncher: true}
	}
	w = goneRig(t, false, janitor)
	status, text = w.post("/setup/gm/fire", map[string]any{"id": janitor().ID, "force": true}, winAsPage)
	t.Logf("a team row on a Mac or Linux, with force: %d %q", status, text)
	if status != http.StatusConflict || text != "Couldn't reach Janitor's window, so nothing was changed." || goneState(t, janitor().ID) != "working" {
		t.Errorf("a team row: %d %q, row %q", status, text, goneState(t, janitor().ID))
	}
}

// RTGMFIREGONER1 N1: with three GM rows open, each one's note names every other still hired, who keep the token
// working in its window; the last names none.
func TestSetupsForceNamesEveryOtherGMWhoKeepsTheToken(t *testing.T) {
	rows := []func() Hire{
		func() Hire { return goneGMRow("gmgone000011", "Ada", true) },
		func() Hire { return goneGMRow("gmgone000012", "Bea", true) },
		func() Hire { return goneGMRow("gmgone000013", "Cy", false) },
	}
	w := goneRig(t, true, rows...)
	for i, line := range []string{" Its token still works while Bea and Cy are hired, so close its window now.", " Its token still works while Cy is hired, so close its window now.", ""} {
		h := rows[i]()
		status, text := w.post("/setup/gm/fire", map[string]any{"id": h.ID, "force": true}, winAsPage)
		t.Logf("fire %s with force: %d %q", h.Nickname, status, text)
		if want := h.Nickname + " is marked fired. If its window is still open, close it: Smolcorp couldn't reach it to close it." + line; goneFired(status, text) != want {
			t.Errorf("fire %s: %d %q\nwant the note %q", h.Nickname, status, text, want)
		}
	}
}

// RTGMFIREGONER1 N2: a GM row already marked fired, with a window that may be its own connected again in its folder
// without its id, is refused in words for a folder, not a worktree.
func TestAFiredGMsFireSaysAWindowThatMayBeItsOwnIsInItsFolder(t *testing.T) {
	ada := func() Hire { h := goneGMRow("gmgone000014", "Ada", true); h.State = "fired"; return h }
	w := goneRig(t, true, ada)
	w.d.mu.Lock()
	w.d.launchers["L-gone-idless"] = &launcherTab{office: true, folder: homeDir, role: gmRole, desk: -1}
	w.d.mu.Unlock()
	status, text := w.post("/setup/gm/fire", map[string]any{"id": ada().ID, "force": true}, winAsPage)
	t.Logf("fired, with a GM's window without its id in its folder: %d %q", status, text)
	if status != http.StatusConflict || text != "Ada is already marked fired, but a window that may be its own connected again in its folder without its id, "+
		"and Smolcorp can't end that: close it there." {
		t.Errorf("%d %q", status, text)
	}
}

// FXGMFIREGONER1 N5: a GM row on its own tmux server, with no launcher, is never taken this way, even with the gate on:
// Setup's force gets the tmux fire's answer, the same as with the gate off, and its row is left as it was.
func TestSetupsForceOnAGMInTmuxIsTheTmuxFireWithTheGateOn(t *testing.T) {
	answers := map[bool][2]any{}
	for _, here := range []bool{false, true} {
		dee := func() Hire {
			h := goneGMRow("gmgone000007", "Dee", false)
			h.TmuxSocket = filepath.Join(homeDir, "stand-in-tmux-socket")
			return h
		}
		w := goneRig(t, here, dee)
		status, text := w.post("/setup/gm/fire", map[string]any{"id": dee().ID, "force": true}, winAsPage)
		t.Logf("gate %v, with force: %d %q, row %q", here, status, text, goneState(t, dee().ID))
		if status == http.StatusOK || text == unreachedRefusal(dee()) || goneState(t, dee().ID) != "working" {
			t.Errorf("gate %v: %d %q, row %q", here, status, text, goneState(t, dee().ID))
		}
		answers[here] = [2]any{status, text}
		stopDecksOf(t)
	}
	if answers[true] != answers[false] {
		t.Errorf("with the gate on %v, off %v", answers[true], answers[false])
	}
}

// FXGMFIREGONER1 B1: every other row here sets the gate; it's on on Windows alone. hirefire_window_test.go's row (not
// on Windows) proves the Mac's and Linux's own-window fire, with the gate as it is.
func TestTheUnreachedGMFireIsWindowsAlone(t *testing.T) {
	if gmFireUnreachedHere != (runtime.GOOS == "windows") {
		t.Errorf("gmFireUnreachedHere is %v on %s", gmFireUnreachedHere, runtime.GOOS)
	}
}

// Setup's row says which window a GM is in: a launcher's row carries viaLauncher, any other none.
func TestTheTeamRowSaysAGMIsInALaunchersWindow(t *testing.T) {
	isolate(t)
	rows := teamRows([]Hire{{ID: "a", Role: gmRole, State: "working", ViaLauncher: true}, {ID: "b", Role: gmRole, State: "working"}}, nil, nil, 0, func(string) string { return "" })
	if rows[0]["viaLauncher"] != true {
		t.Errorf("a launcher's row: %v", rows[0]["viaLauncher"])
	}
	if _, said := rows[1]["viaLauncher"]; said {
		t.Errorf("a row in a window of its own: %v", rows[1]["viaLauncher"])
	}
}
