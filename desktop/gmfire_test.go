//go:build !windows

package desktop

import (
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The GM's fire and brief routes, on a hire made on a stand-in tmux (hirefire_test.go's way: /setup/gm/hire is PR1).
type gmRig struct {
	d     *Deck
	r     *engineRig
	hire  Hire
	token string
	setup int // tmux commands made before the route's (the hire's own start)
}

func newGMRig(t *testing.T, nickname string) *gmRig {
	t.Helper()
	d, r, hire := hiredForFire(t, nickname)
	managerOn(d)
	windowShows(r, pane(t, "idle-empty"), true)
	d.engine = r.o
	return &gmRig{d: d, r: r, hire: hire, token: d.newGMToken(), setup: len(r.tmux.asked)}
}

func (g *gmRig) post(t *testing.T, asGM bool, path string, body map[string]any) *httptest.ResponseRecorder {
	t.Helper()
	data, _ := json.Marshal(body)
	c := call{method: "POST", target: path, host: "localhost:7755", from: thisComputer, body: string(data), headers: map[string]string{setupHeader: "1"}}
	if asGM {
		c.withoutSetupKey, c.headers[gmTokenHeader] = true, g.token
	}
	return serve(t, g.d, c)
}

func (g *gmRig) with(extra map[string]any) map[string]any {
	body := map[string]any{"id": g.hire.ID}
	maps.Copy(body, extra)
	return body
}

func (g *gmRig) fire(t *testing.T, asGM bool, extra map[string]any) *httptest.ResponseRecorder {
	return g.post(t, asGM, "/setup/gm/fire", g.with(extra))
}

func (g *gmRig) asked() [][]string { return g.r.tmux.asked[g.setup:] }

func (g *gmRig) typed() bool {
	return g.r.tmux.ran("send-keys") || g.r.tmux.ran("paste-buffer") || g.r.tmux.ran("load-buffer")
}

func (g *gmRig) showing(t *testing.T, window string) {
	windowShows(g.r, pane(t, window), true)
	g.d.engine = g.r.o
}

func (g *gmRig) changeRow(change func(*Hire)) {
	updateRegistry(func(f *registryFile) { change(&f.hires[0]) })
}

func decodedFixture(t *testing.T, name string) (f map[string]any) {
	json.Unmarshal(frontDeskFixture(t, name), &f)
	return f
}

type gmRow struct {
	setup   func(*gmRig)
	request map[string]any
	status  int
}

// gmRefusals runs the rows of a fixture's refusals, then the extra rows, each on a fresh hire named Rex; check sees every answer.
func gmRefusals(t *testing.T, fixture, path string, rows []gmRow, check func(i int, g *gmRig, w *httptest.ResponseRecorder)) {
	t.Helper()
	refusals, _ := decodedFixture(t, fixture)["refusals"].([]any)
	if len(refusals) > len(rows) {
		t.Fatalf("%s has %d refusals, the test knows %d", fixture, len(refusals), len(rows))
	}
	for i, row := range rows {
		stopDecksOf(t)
		g := newGMRig(t, "Rex")
		request, status := row.request, row.status
		if i < len(refusals) {
			fixed := refusals[i].(map[string]any)
			request, status = fixed["request"].(map[string]any), int(fixed["status"].(float64))
			if request["id"] == "abcdef123456" {
				request["id"] = g.hire.ID
			}
		} else if request["id"] == nil {
			request = g.with(request)
		}
		if row.setup != nil {
			row.setup(g)
		}
		w := g.post(t, true, path, request)
		if w.Code != status || g.typed() {
			t.Errorf("row %d: %d %q, want %d (typed %v)", i, w.Code, w.Body, status, g.typed())
		}
		check(i, g, w)
	}
}

func TestAGMFireRefusesEveryRowOfFireJSONWithItsStatusAndNeverTypes(t *testing.T) {
	dirty := func(g *gmRig) {
		os.WriteFile(filepath.Join(g.hire.Worktree.storedOnly(), "new.txt"), []byte("x"), 0o644)
	}
	rows := []gmRow{{}, {}, {setup: dirty}, {setup: func(g *gmRig) { g.showing(t, "permission-menu") }}, {setup: func(g *gmRig) { g.r.tmux.up = false; markFired(g.hire.ID, "") }}, // one still running is ended (gonedesk_unix_test.go)
		{request: map[string]any{"id": "live:s1"}, status: 404},
		{setup: func(g *gmRig) { g.d.mu.Lock(); g.d.config.HiringEnabled = false; g.d.mu.Unlock() }, status: 403}}
	gmRefusals(t, "fire.json", "/setup/gm/fire", rows, func(i int, g *gmRig, w *httptest.ResponseRecorder) {
		if i >= 2 && i < 5 && (!strings.HasPrefix(w.Body.String(), "Rex ") || strings.Contains(w.Body.String(), "janitor")) ||
			i == 2 && !strings.Contains(w.Body.String(), "new.txt") || (i == 3 || i == 6) && (g.r.tmux.ran("kill-server") || !g.r.tmux.up) {
			t.Errorf("row %d: %q, tmux %q", i, w.Body, g.asked())
		}
	})
}

func TestAForcedGMFireKeepsTheWorktreeWithChangesAndSaysWhy(t *testing.T) {
	g := newGMRig(t, "Rex")
	os.WriteFile(filepath.Join(g.hire.Worktree.storedOnly(), "new.txt"), []byte("x"), 0o644)
	w := g.fire(t, true, map[string]any{"force": true, "removeWorktree": true})
	var got map[string]any
	json.Unmarshal(w.Body.Bytes(), &got)
	if _, err := os.Stat(g.hire.Worktree.storedOnly()); w.Code != http.StatusOK || got["ok"] != true || got["kept"] != firedWorktreeKept ||
		got["worktree"] != g.hire.Worktree.storedOnly() || got["branch"] != g.hire.Branch || err != nil || g.typed() {
		t.Fatalf("%d %q (worktree %v)", w.Code, w.Body, err)
	}
}

// As the Mac and fire.json: a clean worktree stays unless removeWorktree is true, a plain fire is 204 either way,
// and a worktree kept because removal wasn't asked leaves no note in the registry (HireFire.swift:263).
func TestAGMFireKeepsTheCleanWorktreeUnlessAskedToRemoveIt(t *testing.T) {
	for _, c := range []struct {
		extra map[string]any
		dirty bool
		kept  bool
	}{{nil, false, true}, {map[string]any{"removeWorktree": false}, false, true}, {map[string]any{"removeWorktree": true}, false, false},
		{map[string]any{"force": true}, true, true}} {
		stopDecksOf(t)
		g := newGMRig(t, "Rex")
		if c.dirty {
			os.WriteFile(filepath.Join(g.hire.Worktree.storedOnly(), "new.txt"), []byte("x"), 0o644)
		}
		w := g.fire(t, true, c.extra)
		_, err := os.Stat(g.hire.Worktree.storedOnly())
		if w.Code != http.StatusNoContent || w.Body.Len() != 0 || (err == nil) != c.kept || registered(t)[0].State != "fired" || registered(t)[0].Notes != "" {
			t.Errorf("%v: %d %q (worktree %v)", c.extra, w.Code, w.Body, err)
		}
	}
}

func TestAGMFireNeverTypesWithOrWithoutForceAndTouchesOnlyTheHiresOwnSocket(t *testing.T) {
	for _, shown := range []string{"permission-menu", "busy-1", "draft", "idle-empty"} {
		for _, force := range []bool{false, true} {
			stopDecksOf(t)
			g := newGMRig(t, "")
			g.showing(t, shown)
			g.fire(t, true, map[string]any{"force": force})
			for _, a := range g.asked() {
				if a[0] != "-S" || a[1] != g.hire.TmuxSocket || g.typed() {
					t.Errorf("%s, force %v: %q", shown, force, a)
				}
			}
		}
	}
	// Another socket, or a launcher hire with no window: nothing is asked, ended or removed.
	for _, change := range []func(*Hire){func(h *Hire) { h.TmuxSocket = filepath.Join(t.TempDir(), "other") }, func(h *Hire) { h.ViaLauncher = true }} {
		stopDecksOf(t)
		g := newGMRig(t, "Rex")
		g.changeRow(change)
		w := g.fire(t, true, map[string]any{"force": true})
		_, tree := os.Stat(g.hire.Worktree.storedOnly())
		_, repo := os.Stat(g.r.repo) // neither was removed
		if w.Code != http.StatusConflict || !strings.HasPrefix(w.Body.String(), "Couldn't reach Rex's") || len(g.asked()) != 0 || registered(t)[0].State == "fired" || tree != nil || repo != nil {
			t.Errorf("%d %q, tmux %q", w.Code, w.Body, g.asked())
		}
	}
}

func TestTheGMsTokenCantFireTheGMButThePageCan(t *testing.T) {
	g := newGMRig(t, "Boss")
	g.changeRow(func(h *Hire) { h.Role = gmRole })
	if w := g.fire(t, true, map[string]any{"force": true}); w.Code != http.StatusConflict || w.Body.String() != gmFireNotSelf || len(g.asked()) != 0 || registered(t)[0].State == "fired" {
		t.Fatalf("%d %q, tmux %q", w.Code, w.Body, g.asked())
	}
	if w := g.fire(t, false, map[string]any{"removeWorktree": true}); w.Code != http.StatusNoContent || registered(t)[0].State != "fired" || g.d.gmToken != "" {
		t.Fatalf("the page: %d %q, token %q", w.Code, w.Body, g.d.gmToken)
	}
}

// RT126IMG3DR1 O2: the GM's fire of a hire whose box a send with images left under its late mark types no /exit there,
// even in an idle, empty box (« Pasting… » may be hidden): it ends the hire's server. The same rig without the mark
// types it, so the row can see a paste.
func TestAGMFireUnderALateMarkTypesNoExit(t *testing.T) {
	for _, late := range []bool{false, true} {
		stopDecksOf(t)
		g := newGMRig(t, "Rex")
		pasted := exitingPane(g.r, "0", true)
		g.d.mu.Lock()
		g.d.engine = g.r.o
		if late {
			tab := "tmux:%1@" + g.hire.TmuxSocket
			g.d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "session_id": "s9", "cwd": "/work/api"},
				Claude, tab, "", 20)
			g.d.boxHeld = map[string]*lateMark{tab: {desk: sendingMark{session: "s9", hire: g.hire.ID}, agent: Claude}}
		}
		g.d.mu.Unlock()
		if late != g.d.lateMarkedHire(g.hire.ID) {
			t.Fatalf("late %v: marked %v", late, !late)
		}
		if w := g.fire(t, true, nil); w.Code >= http.StatusBadRequest || registered(t)[0].State != "fired" {
			t.Fatalf("late %v: %d %q", late, w.Code, w.Body)
		}
		if typed := len(*pasted) != 0 || g.r.tmux.ran("send-keys"); typed == late || !g.r.tmux.ran("kill-server") && late {
			t.Errorf("late %v: pasted %q, tmux %q", late, *pasted, verbs(g.r))
		}
	}
}

// gmFireRig is a hired General Manager (Role gmRole) on the stand-in tmux, its window showing window, named as a
// customer's was when its fire was refused (FXGMFIRE).
func gmFireRig(t *testing.T, window string) *gmRig {
	t.Helper()
	g := newGMRig(t, "General Manager")
	g.changeRow(func(h *Hire) { h.Role = gmRole })
	windowShows(g.r, window, true)
	g.d.engine = g.r.o
	return g
}

// gmUnclassified is a window that can be read but not told: neither a box nor a question (PaneUnknown).
const gmUnclassified = "just some text"

// FXGMFIRE: the page's fire of a GM whose window Smolcorp can't tell, without force, is refused with the words a
// customer saw, and nothing is typed or ended: the GM stays hired, with its token.
func TestThePageCantFireAGMWhoseWindowItCantTellWithoutForce(t *testing.T) {
	if ReadStyledPaneState(gmUnclassified) != PaneUnknown {
		t.Fatalf("%q isn't a window that can't be told", gmUnclassified)
	}
	g := gmFireRig(t, gmUnclassified)
	w := g.fire(t, false, nil)
	const want = "Couldn't tell what General Manager's window holds, so nothing was sent. Look at it, or fire with force."
	if w.Code != http.StatusConflict || w.Body.String() != want || g.r.tmux.ran("kill-server") || !g.r.tmux.up || g.typed() ||
		registered(t)[0].State == "fired" || g.d.gmToken == "" {
		t.Errorf("%d %q, tmux %q, state %q, token cleared %v", w.Code, w.Body, g.asked(), registered(t)[0].State, g.d.gmToken == "")
	}
}

// FXGMFIRE: with force, the same fire goes through. Nothing is typed; the stand-in saw its own server ended
// (kill-server on its socket), nothing else ended and no other socket asked; it is marked fired and the GM token stops.
func TestThePageForcesTheFireOfAGMWhoseWindowItCantTell(t *testing.T) {
	g := gmFireRig(t, gmUnclassified)
	w := g.fire(t, false, map[string]any{"force": true})
	ends := 0
	for _, a := range g.asked() {
		if a[0] != "-S" || a[1] != g.hire.TmuxSocket {
			t.Errorf("asked another server: %q", a)
		}
		switch a[2] {
		case "kill-server":
			ends++
		case "kill-session", "kill-window", "kill-pane", "respawn-pane":
			t.Errorf("ended something else: %q", a)
		}
	}
	if w.Code != http.StatusNoContent || ends != 1 || g.typed() || g.r.tmux.up || registered(t)[0].State != "fired" || g.d.gmToken != "" {
		t.Errorf("%d %q, tmux %q, state %q, token cleared %v", w.Code, w.Body, verbs(g.r), registered(t)[0].State, g.d.gmToken == "")
	}
}

// FXGMFIRE: force never passes a question: a GM waiting for an answer in its window is refused, nothing is typed or
// ended, and it stays hired with its token.
func TestThePageCantForceTheFireOfAGMAtAQuestion(t *testing.T) {
	g := gmFireRig(t, pane(t, "permission-menu"))
	w := g.fire(t, false, map[string]any{"force": true})
	const want = "General Manager is waiting for an answer in its window. Answer it there first; nothing was sent."
	if w.Code != http.StatusConflict || w.Body.String() != want || g.r.tmux.ran("kill-server") || !g.r.tmux.up || g.typed() ||
		registered(t)[0].State == "fired" || g.d.gmToken == "" {
		t.Errorf("%d %q, tmux %q, state %q, token cleared %v", w.Code, w.Body, g.asked(), registered(t)[0].State, g.d.gmToken == "")
	}
}
