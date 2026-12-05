//go:build !windows

package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// "Bring back my General Manager" (DSGMRESUME §3.2, piece R3b): the same row started again in its sandbox, on its own
// Claude folder made good again, from its own last session forked; refused while it or another GM runs, for any row but
// the newest, and for a conversation the core's records don't name; held from fires meanwhile; its start checked, and
// taken back, token and all, when the check refuses it. Every row works on a stand-in home, account and support folder
// of its own, with stand-ins for tmux, the sandbox and Claude Code: nothing real is started.

// bringBackRig is a deck whose General Manager was hired in its sandbox (stand-ins), in a folder that isn't a repo (its
// workspace), and whose desk is gone, as after a Mac restart: its row open and "working", its last session's
// transcript in its own Claude folder. token is the token its hire made.
type bringBackRig struct {
	d                                *Deck
	r                                *engineRig
	gm                               Hire
	folder, own, session, transcript string
	token                            string
	made                             *[]*deskSandbox
	during                           func() // run as its sandbox starts, once
}

func newBringBackRig(t *testing.T) *bringBackRig {
	t.Helper()
	playSandboxedHere(t, true)
	freshChecks(t)
	d, r, _ := engineDeck(t)
	deskSockets(t)
	resumeOnMac(t)
	resumeClaude(t, "2.1.332 (Claude Code)")
	macDeskLinks(t)
	deskAccount(t, "")
	b := &bringBackRig{d: d, r: r, made: &[]*deskSandbox{}}
	r.o.Sandbox = func(s *deskSandbox) tmuxStarter {
		*b.made = append(*b.made, s)
		return func(args []string) (string, int, error) {
			if during := b.during; during != nil {
				b.during = nil
				during()
			}
			if err := makeDeskSocketFolder(args[1]); err != nil {
				return "", 0, errors.New(takenPlace)
			}
			staleSocketAt(t, args[1])
			r.tmux.up = true
			return "%1 4242 " + args[1], 5151, nil
		}
	}
	folder := filepath.Join(homeDir, "notes")
	must(t, os.MkdirAll(folder, 0o700))
	b.folder, _ = filepath.EvalSymlinks(folder)
	request := r.request(gmRole)
	request.Folder, request.NoWorktree = b.folder, true
	request.Role.Name = "General Manager"
	request.GMToken = func() string { b.token = d.newGMToken(); return b.token }
	gm, err := runManagedHire(request, r.o)
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.engine = r.o
	d.engine.Within, d.engine.Every = 5*time.Second, 5*time.Millisecond
	d.config.ManagerEnabled = true
	d.config.Roles = append(d.config.Roles, request.Role)
	d.mu.Unlock()
	// Its last session, in its own Claude folder where Claude Code looks from its start folder.
	b.session = sessionID(7)
	b.own = deskClaudeFolder(supportDir, gm.ID)
	b.transcript = filepath.Join(b.own, "projects", claudeProjectName(b.folder), b.session+".jsonl")
	must(t, os.MkdirAll(filepath.Dir(b.transcript), 0o700))
	must(t, os.WriteFile(b.transcript, []byte(resumeFixture(t, b.folder, b.session)), 0o600))
	must(t, updateRegistry(func(f *registryFile) {
		i := slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == gm.ID })
		f.hires[i].State, f.hires[i].Session = "working", b.session
	}))
	// Its desk gone: its tmux answers no more, and nothing of it is a live session.
	r.tmux.up = false
	r.tmux.asked = nil
	*b.made = nil
	b.gm = rowOf(t, gm.ID)
	t.Cleanup(func() { resumeStarts.forget(gm.ID); d.watching.Wait() })
	return b
}

// hear has the deck take in a SessionStart of session id from the GM's own key, in folder, its transcript in its own
// Claude folder.
func (b *bringBackRig) hear(t *testing.T, id, folder string) {
	t.Helper()
	event := deskHookEvent("SessionStart", id, folder, filepath.Join(filepath.Dir(b.transcript), id+".jsonl"))
	if !b.d.ingestAs(currentHookDesks(), b.gm.ID, event, "claude", "headless:"+b.gm.ID, folder, 0, "", nowMillis()) {
		t.Fatal("its event was refused")
	}
}

// started is whether a desk was started since the rig was made.
func (b *bringBackRig) started() bool { return b.r.tmux.ran("new-session") || len(*b.made) > 0 }

func (b *bringBackRig) held() bool {
	firing.Lock()
	defer firing.Unlock()
	return firing.ids[b.gm.ID] || firing.bringingBack[b.gm.ID]
}

// The button starts the same row again in its sandbox: its desk's own Claude folder kept, its conversation and its
// own files untouched, its core-made parts made again over what the desk put there; its start words go on from its
// last session forked, never as itself, with the bring back's words, then its introduction; a new token replaces the
// dead desk's at once. Once its first SessionStart names a session of its own in its folder, it's working, its row
// follows that session, and nothing holds it.
func TestBringBackStartsTheSameGMAgainFromItsOwnSessionForked(t *testing.T) {
	b := newBringBackRig(t)
	d := b.d
	before, _ := os.ReadFile(b.transcript)
	// What the desk put at a core name and among its own files.
	notes := filepath.Join(b.own, "CLAUDE.md")
	must(t, os.Remove(notes))
	must(t, os.WriteFile(notes, []byte("planted by the desk"), 0o600))
	todo := filepath.Join(b.own, "todos", "t.json")
	must(t, os.MkdirAll(filepath.Dir(todo), 0o700))
	must(t, os.WriteFile(todo, []byte("[]"), 0o600))
	// Its own temp folder gone meanwhile (FXCLAUDETMP): the bring back makes it again.
	must(t, os.Remove(deskTempFolder(supportDir, b.gm.ID)))
	// Its row names its last start's pane, which the new start's isn't (FXDESKPRUNE), and says that start opened the
	// databases, which this one, with the opt-in off, doesn't (RTRMBFINALR1 N1).
	must(t, updateRegistry(func(f *registryFile) {
		i := slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == b.gm.ID })
		f.hires[i].TmuxPaneID, f.hires[i].StartDatabase = "%7", startDatabaseOpen
	}))
	offer := d.gmBringBackOffer()
	if o, _ := offer["offer"].(map[string]any); o == nil || o["id"] != b.gm.ID || offer["refused"] != "" || offer["running"] != false {
		t.Fatalf("Setup's row before: %v", offer)
	}
	status, answer := d.bringBackGM(b.gm.ID)
	if status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	row := rowOf(t, b.gm.ID)
	if row.State != "working" || !row.Sandboxed || row.StartDatabase != startDatabaseShut || row.TmuxServer != 5151 || row.TmuxSocket != deskSocketPath(b.gm.ID, 0) || row.Folder != b.gm.Folder {
		t.Errorf("the row after: %+v", row)
	}
	// Its new pane, as tmux named it, beside its process: what the prune round asks about (FXDESKPRUNE).
	if row.TmuxPaneID != "%1" {
		t.Errorf("its pane: %q, want the new start's %%1", row.TmuxPaneID)
	}
	if len(*b.made) != 1 || (*b.made)[0].places.OwnID != b.gm.ID {
		t.Errorf("its sandbox: %d made", len(*b.made))
	}
	script := b.r.script(row)
	// From a checked copy of its session beside it, forked (FXGMRES-AGENTMODER1 N1).
	copy, _ := ownCopyIn(t, filepath.Dir(b.transcript), b.session)
	for _, want := range []string{"'--resume' '" + copy + "' '--fork-session' '--'", broughtBackWords, "You are the General Manager of this team",
		"export " + deferredToolResumeOff + "='1'", "export CLAUDE_CONFIG_DIR=" + shellQuoted(b.own),
		// Its own temp folder, as at every start (FXCLAUDETMP).
		"export " + deskTempEnvironment + "=" + shellQuoted(deskTempFolder(supportDir, b.gm.ID)) + "\n"} {
		if !strings.Contains(script, want) {
			t.Errorf("its start lacks %q:\n%s", want, script)
		}
	}
	if after, _ := os.ReadFile(b.transcript); !bytes.Equal(before, after) {
		t.Error("its conversation changed")
	}
	if info, err := os.Lstat(deskTempFolder(supportDir, b.gm.ID)); err != nil || !info.IsDir() {
		t.Errorf("its own temp folder wasn't made again: %v", err)
	}
	if text, _ := os.ReadFile(todo); string(text) != "[]" {
		t.Error("its own files changed")
	}
	if link, err := os.Readlink(notes); err != nil || link != filepath.Join(homeDir, ".claude", "CLAUDE.md") {
		t.Errorf("its CLAUDE.md wasn't made again: %q %v", link, err)
	}
	d.mu.Lock()
	oldWorks, newToken := d.isGMToken(b.token), d.gmToken
	d.mu.Unlock()
	// Its start as gmStartExport says, for the new token: on a Mac its marker alone, the token handed over when it
	// asks (gmhandover.go).
	if oldWorks || newToken == "" || newToken == b.token || gmStartExport(script, newToken) < 0 {
		t.Errorf("the token: the dead desk's works %v; new %v", oldWorks, newToken != "" && newToken != b.token)
	}
	if !b.held() || d.gmBringBackOffer()["running"] != true {
		t.Error("not held while its start is checked")
	}
	fresh := sessionID(8)
	b.hear(t, fresh, b.folder)
	d.watching.Wait()
	row = rowOf(t, b.gm.ID)
	if row.Session != fresh || row.State != "working" || b.r.tmux.ran("kill-server") || b.held() {
		t.Errorf("after its check: session %q state %q, ended %v, held %v", row.Session, row.State, b.r.tmux.ran("kill-server"), b.held())
	}
	d.mu.Lock()
	stillWorks := d.isGMToken(newToken)
	d.mu.Unlock()
	if !stillWorks {
		t.Error("its new token was taken away")
	}
	if offer := d.gmBringBackOffer(); offer["offer"] != nil || offer["said"] != "" || offer["running"] != false {
		t.Errorf("Setup's row after: %v", offer)
	}
}

// A start whose first SessionStart names the session it went on from, or another folder, or that says nothing in time,
// is stopped: its tmux ended, its new token taken away, its row left open as it was, its conversation kept, and
// Setup's row says why. Nothing holds it after.
func TestABringBackItsCheckRefusesIsTakenBack(t *testing.T) {
	for _, c := range []struct {
		name string
		hear func(b *bringBackRig, t *testing.T)
		want string
	}{
		{"its own session again", func(b *bringBackRig, t *testing.T) { b.hear(t, b.session, b.folder) }, "didn't start this conversation as Smolcorp expects"},
		{"another folder", func(b *bringBackRig, t *testing.T) { b.hear(t, sessionID(8), homeDir) }, "didn't start this conversation as Smolcorp expects"},
		{"no word", nil, "no word from it in"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBringBackRig(t)
			d := b.d
			if c.hear == nil {
				d.mu.Lock()
				d.engine.Within = 50 * time.Millisecond
				d.mu.Unlock()
			}
			before, _ := os.ReadFile(b.transcript)
			if status, answer := d.bringBackGM(b.gm.ID); status != 200 {
				t.Fatalf("%d %v", status, answer)
			}
			d.mu.Lock()
			token := d.gmToken
			d.mu.Unlock()
			if c.hear != nil {
				c.hear(b, t)
			}
			d.watching.Wait()
			row := rowOf(t, b.gm.ID)
			d.mu.Lock()
			works := d.isGMToken(token)
			d.mu.Unlock()
			if !isOpen(row) || row.Session != b.session || !b.r.tmux.ran("kill-server") || works || b.held() {
				t.Errorf("not taken back: %+v, ended %v, token works %v, held %v", row, b.r.tmux.ran("kill-server"), works, b.held())
			}
			if after, _ := os.ReadFile(b.transcript); !bytes.Equal(before, after) {
				t.Error("its conversation changed")
			}
			b.r.tmux.up = false
			offer := d.gmBringBackOffer()
			if said, _ := offer["said"].(string); !strings.Contains(said, c.want) || !strings.Contains(said, "didn't come back") || offer["offer"] == nil {
				t.Errorf("Setup's row: %v", offer)
			}
		})
	}
}

// Refused before anything is changed (§3.2 steps 1, 2, 4 and 5): no desk started, nothing ended, the token as it was.
func TestABringBackIsRefusedBeforeAnythingChanges(t *testing.T) {
	for _, c := range []struct {
		name   string
		set    func(b *bringBackRig, t *testing.T) string // the id asked
		status int
		want   string
	}{
		{"still running", func(b *bringBackRig, t *testing.T) string { b.r.tmux.up = true; return b.gm.ID }, 409, gmStillRunning},
		{"its hire still starting", func(b *bringBackRig, t *testing.T) string {
			// Between its row written "starting" and its tmux started (RT126GMRES-R3B N1): neither offered nor brought
			// back over its own start.
			must(t, updateRegistry(func(f *registryFile) { f.hires[0].State = "starting" }))
			t.Cleanup(deskStarting(b.gm.ID))
			if offer := b.d.gmBringBackOffer(); offer["offer"] != nil {
				t.Errorf("Setup offers a GM whose hire is starting: %v", offer)
			}
			return b.gm.ID
		}, 409, gmStillRunning},
		{"no id", func(b *bringBackRig, t *testing.T) string { return "" }, 400, "Name the General Manager"},
		{"not the newest", func(b *bringBackRig, t *testing.T) string {
			newer := Hire{ID: "b0b0b0b0b0b0", Name: "General Manager", Role: gmRole, State: "working", Started: b.gm.Started + 1}
			must(t, updateRegistry(func(f *registryFile) { f.hires = append(f.hires, newer) }))
			return b.gm.ID
		}, 404, "There's no General Manager to bring back."},
		{"another GM live", func(b *bringBackRig, t *testing.T) string {
			older := Hire{ID: "a0a0a0a0a0a0", Name: "General Manager", Role: gmRole, State: "working", Started: b.gm.Started - 1}
			must(t, updateRegistry(func(f *registryFile) { f.hires = append(f.hires, older) }))
			b.d.mu.Lock()
			b.d.launchers["l1"] = &launcherTab{hireID: older.ID}
			b.d.mu.Unlock()
			return b.gm.ID
		}, 409, "Another General Manager is still running"},
		{"one started by hand", func(b *bringBackRig, t *testing.T) string {
			hand := sessionID(30)
			if !b.d.ingestAs(currentHookDesks(), "", deskHookEvent("SessionStart", hand, homeDir, filepath.Join(homeDir, hand+".jsonl")),
				"claude", "tty:/dev/ttys009", homeDir, 0, "", nowMillis()) {
				t.Fatal("its event was refused")
			}
			b.d.mu.Lock()
			b.d.mac.host = macAppHost{}
			b.d.config.GMByHand, b.d.gmHand.seen, b.d.gmHand.session = true, true, hand
			b.d.mu.Unlock()
			return b.gm.ID
		}, 409, "started by hand is running"},
		{"the sandbox off", func(b *bringBackRig, t *testing.T) string {
			b.d.mu.Lock()
			b.d.config.SandboxOff = true
			b.d.mu.Unlock()
			return b.gm.ID
		}, 409, sandboxOffToRestart},
		{"no conversation in its records", func(b *bringBackRig, t *testing.T) string {
			// The newest file there is the desk's own plant: never taken for its conversation.
			planted := filepath.Join(filepath.Dir(b.transcript), sessionID(9)+".jsonl")
			must(t, os.WriteFile(planted, []byte(resumeFixture(t, b.folder, sessionID(9))), 0o600))
			must(t, updateRegistry(func(f *registryFile) { f.hires[0].Session = "" }))
			return b.gm.ID
		}, 409, "Its conversation wasn't found"},
		{"its conversation a link", func(b *bringBackRig, t *testing.T) string {
			elsewhere := filepath.Join(homeDir, "elsewhere.jsonl")
			must(t, os.Rename(b.transcript, elsewhere))
			must(t, os.Symlink(elsewhere, b.transcript))
			return b.gm.ID
		}, 409, "Its conversation wasn't found"},
		{"its folder can't be made good again", func(b *bringBackRig, t *testing.T) string {
			skills := filepath.Join(b.own, "skills")
			must(t, os.Remove(skills))
			must(t, os.MkdirAll(filepath.Join(skills, "x"), 0o700))
			must(t, os.Chmod(skills, 0o500))
			t.Cleanup(func() { _ = os.Chmod(skills, 0o700) })
			return b.gm.ID
		}, 409, "Fire it and hire your General Manager again."},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBringBackRig(t)
			id := c.set(b, t)
			before := rowOf(t, b.gm.ID)
			b.r.tmux.asked = nil
			status, answer := b.d.bringBackGM(id)
			if why, _ := answer.(string); status != c.status || !strings.Contains(why, c.want) {
				t.Errorf("%d %v, want %d %q", status, answer, c.status, c.want)
			}
			b.d.mu.Lock()
			works := b.d.isGMToken(b.token)
			b.d.mu.Unlock()
			if b.started() || b.r.tmux.ran("kill-session") || b.r.tmux.ran("kill-server") || !works || b.held() {
				t.Errorf("something changed: started %v, tmux %q, token works %v, held %v", b.started(), b.r.tmux.asked, works, b.held())
			}
			if row := rowOf(t, b.gm.ID); row.State != before.State || row.TmuxServer != before.TmuxServer {
				t.Errorf("its row changed: %+v", row)
			}
		})
	}
}

// While a bring back runs, the GM is held: a second bring back and a fire are refused, each told it's a bring back, and
// the bring back goes on. It's let go once its start is checked.
func TestAGMBeingBroughtBackIsHeldFromAFireAndASecondBringBack(t *testing.T) {
	b := newBringBackRig(t)
	var during []string
	b.during = func() {
		status, why := b.d.bringBackGM(b.gm.ID)
		during = append(during, fmt.Sprint(status, " ", why))
		_, err := fireEngineHire(b.gm, 0, b.r.o, true)
		during = append(during, fmt.Sprint(err))
	}
	if status, answer := b.d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	want := []string{"409 Your General Manager is being brought back right now.",
		"General Manager is being brought back right now, so it wasn't fired: try again once that's done."}
	if !slices.Equal(during, want) {
		t.Errorf("during the bring back:\n%q\nwant\n%q", during, want)
	}
	b.hear(t, sessionID(8), b.folder)
	b.d.watching.Wait()
	if b.held() || !isOpen(rowOf(t, b.gm.ID)) {
		t.Errorf("after: held %v, row %+v", b.held(), rowOf(t, b.gm.ID))
	}
}

// From its hold until its start is checked, a GM being brought back counts as working, though its tmux doesn't answer
// yet (RT126GMRES-R3B N2): Setup's GM hire is refused as while one works, and the core offers no bring back meanwhile
// (the page keeps its hire button hidden then: TestSetupsBringBackRowSaysTheCoresWordsAsText). Once let go, the GM
// whose start passed still counts as working.
func TestAGMHireWhileAGMIsBeingBroughtBackIsRefused(t *testing.T) {
	b := newBringBackRig(t)
	var code int
	var text string
	var offer map[string]any
	b.during = func() {
		offer = b.d.gmBringBackOffer()
		code, text = pageCall(t, b.d, "POST", "/setup/hire/gm")
	}
	if status, answer := b.d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	if code != 409 || text != gmWorking {
		t.Errorf("a GM hire during the bring back: %d %q, want 409 %q", code, text, gmWorking)
	}
	if offer["offer"] != nil || offer["running"] != true {
		t.Errorf("Setup's row during the bring back: %v", offer)
	}
	if gms := slices.DeleteFunc(officeHires(), func(h Hire) bool { return !gmHired(h) }); len(gms) != 1 || gms[0].ID != b.gm.ID {
		t.Errorf("the GMs after: %+v", gms)
	}
	b.hear(t, sessionID(8), b.folder)
	b.d.watching.Wait()
	if code, text := pageCall(t, b.d, "POST", "/setup/hire/gm"); code != 409 || text != gmWorking {
		t.Errorf("a GM hire once it's back: %d %q, want 409 %q", code, text, gmWorking)
	}
}

// RT126GMRES-INT N1: a bring back pressed while Setup's GM hire is past its one-GM check but hasn't written its row
// (here, in the hire's first git call) is refused, and starts nothing: the hire claimed the one GM in the same hold in
// which it found no bring back under way, and keeps that claim until it is done. The old GM's row is as it was, no
// token is left but the hire's own, and the claim is let go once the hire answers. A bring back held first refuses the
// hire's claim in the same way, whatever the registry says.
func TestABringBackWhileAGMHireIsUnderWayIsRefused(t *testing.T) {
	b := newBringBackRig(t)
	gms := func() []Hire { return slices.DeleteFunc(officeHires(), func(h Hire) bool { return !gmHired(h) }) }
	tokenBefore := func() string { b.d.mu.Lock(); defer b.d.mu.Unlock(); return b.d.gmToken }()
	rows, status, answer, asked := -1, 0, any(nil), false
	b.d.mu.Lock()
	git := b.d.engine.Git
	if git == nil {
		git = runGit
	}
	b.d.engine.Git = func(dir string, args ...string) (int, string, bool) {
		if !asked {
			asked = true
			rows = len(gms())
			status, answer = b.d.bringBackGM(b.gm.ID)
		}
		return git(dir, args...)
	}
	b.d.mu.Unlock()
	code, text := pageCall(t, b.d, "POST", "/setup/hire/gm")
	if !asked || rows != 1 {
		t.Fatalf("the bring back wasn't run in the hire's gap: asked %v, GM rows then %d (hire %d %q)", asked, rows, code, text)
	}
	if status != 409 || answer != gmHiredMeanwhile {
		t.Errorf("a bring back during the GM hire: %d %v, want 409 %q", status, answer, gmHiredMeanwhile)
	}
	resumeStarts.mu.Lock()
	armed := resumeStarts.byDesk[b.gm.ID] != nil
	resumeStarts.mu.Unlock()
	if b.held() || armed {
		t.Errorf("the old GM is held or its start is waiting for a check after a refused bring back")
	}
	if row := rowOf(t, b.gm.ID); row.State != "working" || row.Session != b.session || row.TmuxPane != b.gm.TmuxPane {
		t.Errorf("the old GM's row changed: %+v", row)
	}
	b.d.mu.Lock()
	tokenAfter := b.d.gmToken
	b.d.mu.Unlock()
	if code == 204 {
		if hired := gms(); tokenAfter == "" || tokenAfter == tokenBefore || len(hired) != 2 {
			t.Errorf("the hire went ahead but the token is %q (was %q), GMs %+v", tokenAfter, tokenBefore, hired)
		}
	} else if tokenAfter != "" && tokenAfter != tokenBefore {
		// The rig's stand-in sandbox refuses this hire past its row (as it does with no bring back): its undo takes
		// its own token away, and no GM is left on one.
		t.Errorf("a refused hire (%d %q) left a token of its own", code, text)
	}
	firing.Lock()
	claims := firing.gmHires
	firing.Unlock()
	if claims != 0 {
		t.Errorf("the hire's claim wasn't let go: %d", claims)
	}
}

// RT126GMRES-INT N1, the other order, in the claim's own hold: a bring back held already refuses a GM hire's claim,
// though no GM is in the registry at all; and a claim is seen by the bring back's check (gmHireUnderWay) until it is
// let go, once, however often its release is called.
func TestAGMHiresClaimAndABringBackRefuseEachOther(t *testing.T) {
	d := newTestDeck(t)
	firing.Lock()
	firing.bringingBack["nobody000001"] = true
	firing.Unlock()
	d.mu.Lock()
	release, err := d.claimGMHire()
	d.mu.Unlock()
	firing.Lock()
	delete(firing.bringingBack, "nobody000001")
	firing.Unlock()
	if err == nil || err.Error() != gmWorking {
		if release != nil {
			release()
		}
		t.Fatalf("a GM hire's claim during a bring back: %v, want %q", err, gmWorking)
	}
	d.mu.Lock()
	release, err = d.claimGMHire()
	d.mu.Unlock()
	if err != nil {
		t.Fatalf("a GM hire's claim with nothing under way: %v", err)
	}
	firing.Lock()
	refused := gmHireUnderWay()
	firing.Unlock()
	release()
	release() // once is enough, twice does nothing
	firing.Lock()
	claims := firing.gmHires
	firing.Unlock()
	if !refused || claims != 0 {
		t.Errorf("while claimed: under way %v; after: %d claims", refused, claims)
	}
}

// Its two routes are the page's alone (RT126GMRESUMED N7): never the GM's token, though /setup/gm/* lets it in, a
// tool's key, a hire's, nobody, an MCP key or a night job; and no phone route reaches them.
func TestBringBacksRoutesAreThePagesAlone(t *testing.T) {
	playSandboxedHere(t, true)
	freshChecks(t)
	d := newTestDeck(t)
	d.mu.Lock()
	d.config.ManagerEnabled = true
	d.mu.Unlock()
	gm, hireKey := withGMAndAHire(t, d)
	for _, method := range []string{"GET", "POST"} {
		target := "/setup/gm/bring-back"
		if method == "POST" {
			target += "?id=nobody000001"
		}
		for _, who := range allCallers {
			if got := routeAllows(who, method, "/setup/gm/bring-back"); got != (who == callerPage) {
				t.Errorf("routeAllows(%s, %s) = %v", who.name(), method, got)
			}
			c := asCaller(who, gm, hireKey)
			c.method, c.target, c.host, c.from = method, target, "localhost:7710", thisComputer
			c.headers = mergeHeaders(c.headers, map[string]string{setupHeader: "1"})
			w := serve(t, d, c)
			switch {
			case who == callerPage && (method == "GET" && w.Code != 200 || method == "POST" && w.Code != 404):
				t.Errorf("%s as the page: %d %s", method, w.Code, w.Body)
			case who == callerNobody && w.Code != 401, who != callerPage && who != callerNobody && w.Code != 403:
				t.Errorf("%s as %s: %d %s", method, who.name(), w.Code, w.Body)
			}
			if who == callerPage && method == "GET" {
				var answer map[string]any
				if json.Unmarshal(w.Body.Bytes(), &answer) != nil || len(answer) != 5 {
					t.Errorf("GET's answer: %s", w.Body)
				}
			}
		}
		for _, a := range []actor{mcpActor("claude-desktop"), nightActor("n1"), actorGM, actorHire, actorTool} {
			if v := d.decide(a, action{route: &routeAsk{method: method, path: "/setup/gm/bring-back"}}); v.allowed() {
				t.Errorf("%s may use %s /setup/gm/bring-back", a, method)
			}
		}
	}
	for _, route := range everyPhoneRoute {
		if strings.HasPrefix(route[1], "/setup/gm/bring-back") {
			t.Errorf("a bring back route is a phone route: %v", route)
		}
	}
}

// Setup's row: shown in place of Hire your General Manager while the core offers it, or while a bring back runs (then
// the core offers none: RT126GMRES-R3B N2), its button the newest GM's by its id, and every word the core says put in
// as text, never markup.
func TestSetupsBringBackRowSaysTheCoresWordsAsText(t *testing.T) {
	data, err := os.ReadFile("../Resources/web/setup.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	for _, want := range []string{
		`<button class="btn primary" id="gm-bring-back-go">`,
		`fetch('/setup/gm/bring-back', { cache: 'no-store', headers: setupHeaders() })`,
		"fetch(`/setup/gm/bring-back?id=${encodeURIComponent(b.offer.id)}`, { method: 'POST', headers: setupHeaders(true) })",
		"$('gm-bring-back-go').textContent = `Bring back ${offer.name}, keeping its conversation`;",
		"$('gm-bring-back-said').textContent = said;",
		"$('start-gm').hidden = byHand || bringBackShown();",
		"return !!(gmBringBack && (gmBringBack.offer || gmBringBack.running));",
		"if (was !== bringBackShown()) showStartGM(!$('start-gm-byhand').hidden);",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("setup.html lacks %q", want)
		}
	}
	if strings.Contains(page, "gm-bring-back-said').innerHTML") || strings.Contains(page, "gm-bring-back-go').innerHTML") {
		t.Error("the row puts words in as markup")
	}
}
