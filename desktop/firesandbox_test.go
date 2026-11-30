//go:build !windows

package desktop

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// FXFIRESANDBOX: the office's « YOU'RE FIRED » key (and the phone's, the same page) sends POST /act?action=fire for
// the desk's session. A sandboxed desk's socket is deskSocketPath's (a file named s in a folder of its own), not
// named smolcorp-…, so engineHireAt didn't know it: the fire closed its tab by its pane, with no « /exit », its row
// left as it was and nothing cleaned up. engineHireAt now knows a desk's socket by deskSocketID's rule, for the row
// of that same id that records it.

// sandboxedForFire is a deck whose engine starts its desks in their sandbox through a stand-in start-only runner (its
// socket folder made new, a server checked at pid 5151), one desk hired there under nickname, and its session s1
// in the deck on its tab, as the office shows it.
func sandboxedForFire(t *testing.T, nickname string) (d *Deck, r *engineRig, hire Hire, tab string) {
	t.Helper()
	d, r, _ = engineDeck(t)
	deskSockets(t)
	r.o.Sandbox = func(*deskSandbox) tmuxStarter {
		return func(args []string) (string, int, error) {
			if err := makeDeskSocketFolder(args[1]); err != nil {
				return "", 0, err
			}
			staleSocketAt(t, args[1])
			r.tmux.up = true
			return "%1 4242 " + args[1], 5151, nil
		}
	}
	hire, err := runManagedHire(r.request("janitor"), r.o)
	if err != nil {
		t.Fatal(err)
	}
	if err := updateRegistry(func(f *registryFile) { f.hires[0].Nickname = nickname }); err != nil {
		t.Fatal(err)
	}
	hire.Nickname = nickname
	if hire.TmuxSocket != deskSocketPath(hire.ID, 0) || deskSocketID(hire.TmuxSocket, 0) != hire.ID {
		t.Fatalf("not a sandboxed desk's socket: %q", hire.TmuxSocket)
	}
	tab = "tmux:%1@" + hire.TmuxSocket
	d.mu.Lock()
	d.config.HiringEnabled = true
	d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "session_id": "s1", "cwd": hire.Worktree.storedOnly()},
		Claude, tab, "", 200)
	d.mu.Unlock()
	return d, r, hire, tab
}

// officeFire is the office's fire key on session s1, through the real route, from the office's own window.
func officeFire(t *testing.T, d *Deck, r *engineRig, force string) (int, string) {
	t.Helper()
	d.mu.Lock()
	d.engine = r.o
	d.mu.Unlock()
	target := "/act?action=fire&session=s1"
	if force != "" {
		target += "&force=" + force
	}
	w := serve(t, d, call{method: "POST", target: target + "&t=" + d.access.WindowKey, host: "localhost:7710", from: thisComputer})
	return w.Code, w.Body.String()
}

// firedAndCleanedUp checks what the engine's fire leaves of a sandboxed desk: its row fired and on record, its
// worktree removed, its sandbox let go with its socket folder, its tab's session pruned.
func firedAndCleanedUp(t *testing.T, d *Deck, hire Hire, tab string, listed *[]*deskSandbox) {
	t.Helper()
	if row := registered(t)[0]; row.State != "fired" || !claudeListed(hire.ID) {
		t.Errorf("its row isn't fired and on record: %+v", row)
	}
	if _, err := os.Stat(hire.Worktree.storedOnly()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("its worktree wasn't removed: %v", err)
	}
	if _, kept := deskSandboxOf(hire.ID); kept || len(*listed) != 1 {
		t.Errorf("its sandbox wasn't let go: kept %v, listed %d", kept, len(*listed))
	}
	if _, err := os.Lstat(filepath.Dir(hire.TmuxSocket)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("its socket folder stayed: %v", err)
	}
	d.mu.Lock()
	pruned := !slices.ContainsFunc(d.sessions.All(), func(s *Session) bool { return s.Tab == tab })
	d.mu.Unlock()
	if !pruned {
		t.Error("its tab's session wasn't pruned")
	}
}

func TestTheOfficesFireOfASandboxedDeskGoesThroughTheEngineFire(t *testing.T) {
	d, r, hire, tab := sandboxedForFire(t, "Rex")
	if got, ok := engineHireAt(hire.TmuxSocket); !ok || got.ID != hire.ID {
		t.Fatalf("engineHireAt(%q) = %q %v", hire.TmuxSocket, got.ID, ok)
	}
	windowShows(r, pane(t, "idle-empty"), true)
	pasted := exitingPane(r, "0", true)
	stillClock(r)
	listed := stopListed(t)
	if status, message := officeFire(t, d, r, ""); status != http.StatusNoContent {
		t.Fatalf("the office's fire: %d %q", status, message)
	}
	// « /exit » and Return typed into its own pane, on its own socket, and its session ended by itself.
	if !slices.Equal(*pasted, []string{"/exit"}) || !r.tmux.ran("send-keys") || r.tmux.up {
		t.Errorf("pasted %q, up %v, tmux %q", *pasted, r.tmux.up, verbs(r))
	}
	for _, a := range r.tmux.asked {
		if len(a) < 2 || a[0] != "-S" || a[1] != hire.TmuxSocket {
			t.Errorf("a call not on the desk's own socket: %q", a)
		}
	}
	firedAndCleanedUp(t, d, hire, tab, listed)
}

func TestTheOfficesForcedFireOfABusySandboxedDeskGoesThroughTheEngineFire(t *testing.T) {
	d, r, hire, tab := sandboxedForFire(t, "Rex")
	windowShows(r, pane(t, "busy-1"), true)
	stillClock(r)
	listed := stopListed(t)
	// Without force, the engine fire's own refusal: nothing typed, nothing ended, nothing closed.
	if status, message := officeFire(t, d, r, ""); status != http.StatusConflict || message != "Rex is working right now. Wait until it is done, or fire with force." {
		t.Fatalf("without force: %d %q", status, message)
	}
	if r.tmux.ran("kill-server") || r.tmux.ran("send-keys") || !r.tmux.up || !isOpen(registered(t)[0]) {
		t.Fatalf("a refused fire changed something: %q %+v", verbs(r), registered(t)[0])
	}
	if status, message := officeFire(t, d, r, "1"); status != http.StatusNoContent {
		t.Fatalf("force=1: %d %q", status, message)
	}
	if !r.tmux.ran("kill-server") || r.tmux.up {
		t.Errorf("its session wasn't ended: %q", verbs(r))
	}
	firedAndCleanedUp(t, d, hire, tab, listed)
}

// What engineHireAt never takes for a sandboxed desk's: a desk-shaped socket naming another id than its row's, one
// its row doesn't record, one of a test copy on another port, and a desk-shaped socket no row records. None is
// handled by the fire, and nothing is typed or ended.
func TestADeskShapedSocketThatIsntThatDesksOwnIsNoEngineHires(t *testing.T) {
	d, r, hire, _ := sandboxedForFire(t, "Rex")
	d.mu.Lock()
	d.engine = r.o
	d.mu.Unlock()
	r.tmux.asked = nil
	notTaken := func(name, socket string) {
		t.Helper()
		if got, ok := engineHireAt(socket); ok {
			t.Errorf("%s: %q taken for %q", name, socket, got.ID)
		}
		if status, message, handled := d.fireTab("tmux:%1@"+socket, false); handled {
			t.Errorf("%s: fired: %d %q", name, status, message)
		}
	}
	set := func(socket string) {
		t.Helper()
		if err := updateRegistry(func(f *registryFile) { f.hires[0].TmuxSocket = socket }); err != nil {
			t.Fatal(err)
		}
	}
	other := "zz99zz99zz99"
	// Its row records another desk's socket: the socket's id isn't the row's.
	set(deskSocketPath(other, 0))
	notTaken("another id", deskSocketPath(other, 0))
	// Its own desk's socket, which its row doesn't record.
	set(filepath.Join(t.TempDir(), "elsewhere"))
	notTaken("not recorded", deskSocketPath(hire.ID, 0))
	// A test copy's desk, on port 7811, seen from the app (no test port).
	set(deskSocketPath(hire.ID, 7811))
	notTaken("a test copy's", deskSocketPath(hire.ID, 7811))
	// From a test copy on 7822, another copy's on 7811; and that copy's own, which is its.
	saved := Port
	t.Cleanup(func() { Port = saved })
	Port = 7822
	notTaken("another port's", deskSocketPath(hire.ID, 7811))
	Port = 7811
	if got, ok := engineHireAt(deskSocketPath(hire.ID, 7811)); !ok || got.ID != hire.ID {
		t.Errorf("a test copy's own desk: %q %v", got.ID, ok)
	}
	Port = saved
	// A desk-shaped socket no row records.
	set(hire.TmuxSocket)
	notTaken("no row", deskSocketPath(other, 0))
	if r.tmux.ran("set-buffer") || r.tmux.ran("send-keys") || r.tmux.ran("kill-server") || !r.tmux.up || !isOpen(registered(t)[0]) {
		t.Errorf("tmux was asked %q, row %+v", verbs(r), registered(t)[0])
	}
}

// A sandboxed desk whose row already says fired is the engine fire's too, as an unsandboxed one's (GMEDIT1,
// gonedesk.go): its session, still running, is ended, its sandbox let go with its socket folder (SA-M6) and its row
// kept; once it's gone, it's said to be.
func TestTheOfficesFireOfASandboxedDeskMarkedGoneIsTheEngineFires(t *testing.T) {
	d, r, hire, _ := sandboxedForFire(t, "Rex")
	windowShows(r, pane(t, "idle-empty"), true)
	stillClock(r)
	listed := stopListed(t)
	if _, kept := deskSandboxOf(hire.ID); !kept {
		t.Fatal("no sandbox kept for the desk")
	}
	markedGoneByAnotherProgram(t)
	gone := registered(t)[0]
	if got, ok := engineHireAt(hire.TmuxSocket); !ok || got.ID != hire.ID {
		t.Fatalf("a desk marked fired: %q %v", got.ID, ok)
	}
	if status, message := officeFire(t, d, r, ""); status != http.StatusOK || message != goneStoppedNote(gone, "tmux session") {
		t.Fatalf("the office's fire: %d %q", status, message)
	}
	if r.tmux.up || !r.tmux.ran("kill-server") {
		t.Errorf("its session wasn't ended: %q", verbs(r))
	}
	if row := registered(t)[0]; row.State != "fired" || row.Notes != "by another program" {
		t.Errorf("its row changed: %+v", row)
	}
	if _, kept := deskSandboxOf(hire.ID); kept || len(*listed) != 1 {
		t.Errorf("its sandbox wasn't let go: kept %v, listed %d", kept, len(*listed))
	}
	if _, err := os.Lstat(filepath.Dir(hire.TmuxSocket)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("its socket folder stayed: %v", err)
	}
	// Its tab's session went with the fire. Again, on its tab: still the engine fire's, with nothing left to end.
	if status, message, handled := d.fireTab("tmux:%1@"+hire.TmuxSocket, false); !handled || status != http.StatusConflict || message != "Rex is already gone." {
		t.Errorf("again: %d %q %v", status, message, handled)
	}
}

// The GM's fire (/setup/gm/fire) goes through fireTmuxHire, as before; what follows it (afterGMFire) now prunes a
// sandboxed desk's tab too: ownTmuxTab reads the row once it says fired, and finds it by its desk's socket.
func TestTheGMsFireOfASandboxedDeskPrunesItsTab(t *testing.T) {
	d, r, hire, tab := sandboxedForFire(t, "Rex")
	windowShows(r, pane(t, "idle-empty"), true)
	exitingPane(r, "0", true)
	stillClock(r)
	listed := stopListed(t)
	d.mu.Lock()
	d.engine = r.o
	d.mu.Unlock()
	if _, _, err := d.fireTmuxHire(hire, false, false); err != nil {
		t.Fatal(err)
	}
	if !ownTmuxTab(hire, hire.TmuxSocket) || ownTmuxTab(Hire{ID: "zz99zz99zz99"}, hire.TmuxSocket) {
		t.Error("ownTmuxTab doesn't know the desk's own socket alone")
	}
	d.afterGMFire(hire, "")
	firedAndCleanedUp(t, d, hire, tab, listed)
}

// Unchanged: an engine hire on a smolcorp-… socket is still the engine fire's, from the office's key; a session on
// a tmux of your own is not (the deck closes it by its pane, as before).
func TestTheOfficesFireOfAnUnsandboxedHireAndOfYourOwnTmuxAreAsBefore(t *testing.T) {
	d, r, hire := hiredForFire(t, "Rex")
	if deskSocketID(hire.TmuxSocket, 0) != "" || !isHireSocket(hire, 0) {
		t.Fatalf("not an unsandboxed engine hire: %q", hire.TmuxSocket)
	}
	if got, ok := engineHireAt(hire.TmuxSocket); !ok || got.ID != hire.ID {
		t.Fatalf("engineHireAt(%q) = %q %v", hire.TmuxSocket, got.ID, ok)
	}
	d.mu.Lock()
	d.config.HiringEnabled = true
	d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "session_id": "s1", "cwd": hire.Worktree.storedOnly()},
		Claude, "tmux:%1@"+hire.TmuxSocket, "", 200)
	d.mu.Unlock()
	windowShows(r, pane(t, "idle-empty"), true)
	pasted := exitingPane(r, "0", true)
	if status, message := officeFire(t, d, r, ""); status != http.StatusNoContent {
		t.Fatalf("the office's fire: %d %q", status, message)
	}
	if !slices.Equal(*pasted, []string{"/exit"}) || registered(t)[0].State != "fired" {
		t.Errorf("pasted %q, row %+v", *pasted, registered(t)[0])
	}
	if _, err := os.Stat(hire.Worktree.storedOnly()); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("its worktree wasn't removed: %v", err)
	}
	// Your own tmux, at its usual place: no hire's, so the fire leaves it to the deck's Close.
	own := filepath.Join(t.TempDir(), "tmux-1000", "default")
	if got, ok := engineHireAt(own); ok {
		t.Errorf("your own tmux taken for %q", got.ID)
	}
	if status, message, handled := d.fireTab("tmux:%3@"+own, false); handled {
		t.Errorf("your own tmux's session was fired: %d %q", status, message)
	}
}
