//go:build !windows

package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// FXBRINGBACKWAIT: a brought-back GM whose start pane still runs isn't stopped for not being heard from in its first
// wait, as a hire isn't (FXGMHIRETIMEOUT): it's kept starting, Setup's row says so, and it's back once its check
// passes. A check that refuses it stops it at once, its pane running or not; a pane that has exited is stopped as
// before; and one kept past hireStartKeptMost is stopped, in words that say its window ran. On the bring back's
// stand-ins (newBringBackRig), its pane's process a plain sleep (deskAgent), never a real agent.

// paneRuns has the bring back's stand-ins start the GM's pane on pid, as its own tmux says when asked, and gives the
// tmux verbs asked from then on, one call at a time (the watch asks while the row looks).
func (b *bringBackRig) paneRuns(pid int) *deskTmux {
	s := &deskTmux{}
	d := b.d
	d.mu.Lock()
	defer d.mu.Unlock()
	sandbox, inner := d.engine.Sandbox, d.engine.Tmux
	d.engine.Sandbox = func(box *deskSandbox) tmuxStarter {
		start := sandbox(box)
		return func(args []string) (string, int, error) {
			out, server, err := start(args)
			return strings.Replace(out, " 4242 ", " "+strconv.Itoa(pid)+" ", 1), server, err
		}
	}
	d.engine.Tmux = func(args []string) (string, int, bool) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.verbs = append(s.verbs, args[2])
		if args[2] == "display-message" && slices.Contains(args, "#{pane_pid}") {
			return strconv.Itoa(pid) + "\n", 0, true
		}
		return inner(args)
	}
	return s
}

// waits sets the bring back's waits: within for its first, kept for how long past it a running start may be kept (0:
// hireStartKeptMost), and, when pause isn't nil, a fake clock that pause moves on.
func (b *bringBackRig) waits(within, kept time.Duration, now func() time.Time, pause func(time.Duration)) {
	d := b.d
	d.mu.Lock()
	defer d.mu.Unlock()
	d.engine.Within, d.engine.KeptMost = within, kept
	if pause != nil {
		d.engine.Now, d.engine.Pause = now, pause
	}
}

// setupSaid is what Setup's bring back row says now, and whether a bring back runs.
func (b *bringBackRig) setupSaid() (string, bool) {
	offer := b.d.gmBringBackOffer()
	said, _ := offer["said"].(string)
	return said, offer["running"] == true
}

func (b *bringBackRig) tokenWorks(token string) bool {
	b.d.mu.Lock()
	defer b.d.mu.Unlock()
	return b.d.isGMToken(token)
}

func (b *bringBackRig) gmToken() string {
	b.d.mu.Lock()
	defer b.d.mu.Unlock()
	return b.d.gmToken
}

// takenBack checks GM b.gm was stopped as undoBringBack stops it: its tmux ended, its token taken away, its row open
// with its last session as it was, nothing holding it, and Setup's row offering it again with words that say want.
func (b *bringBackRig) takenBack(t *testing.T, tmux *deskTmux, token, want string) {
	t.Helper()
	row := rowOf(t, b.gm.ID)
	if !isOpen(row) || row.Session != b.session || !tmux.ran("kill-server") || b.tokenWorks(token) || b.held() {
		t.Errorf("not taken back: %+v, ended %v, token works %v, held %v", row, tmux.ran("kill-server"), b.tokenWorks(token), b.held())
	}
	b.r.tmux.up = false
	offer := b.d.gmBringBackOffer()
	if said, _ := offer["said"].(string); !strings.Contains(said, "didn't come back: "+want) || offer["offer"] == nil || offer["running"] != false {
		t.Errorf("Setup's row: %v, want it to say %q", offer, want)
	}
}

// The live case on a brought-back GM: its pane runs, and its first SessionStart isn't heard in its first wait. It's
// kept, still held and "working" at its desk, with its token, and Setup's row says it's kept starting. Its check then
// passes, late: it's back as any bring back is, and the office has its session.
func TestABroughtBackGMWhoseWindowRunsIsKeptStartingUntilItsCheckPasses(t *testing.T) {
	b := newBringBackRig(t)
	d := b.d
	pid, _ := deskAgent(t)
	tmux := b.paneRuns(pid)
	b.waits(50*time.Millisecond, 30*time.Second, nil, nil)
	if status, answer := d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	token := b.gmToken()
	untilTrue(t, "Setup's row never said it was kept", func() bool {
		said, _ := b.setupSaid()
		return strings.Contains(said, "hasn't come back in 0 seconds, but its window still runs: Smolcorp keeps it starting")
	})
	row := rowOf(t, b.gm.ID)
	d.mu.Lock()
	ownTmux := hireOwnTmux(row, testCopyPort(), d.engine.Tmux)
	d.mu.Unlock()
	if !startPaneRuns(row, ownTmux) {
		t.Fatalf("its window doesn't run: %+v", row)
	}
	if said, running := b.setupSaid(); !running || !isOpen(row) || row.State != "working" || tmux.ran("kill-server") || tmux.ran("kill-session") ||
		!b.held() || !b.tokenWorks(token) {
		t.Fatalf("kept: Setup's row %q running %v, row %+v, ended %v, held %v, token works %v", said, running, row,
			tmux.ran("kill-server"), b.held(), b.tokenWorks(token))
	}
	fresh := sessionID(8)
	b.hear(t, fresh, b.folder)
	d.watching.Wait()
	row = rowOf(t, b.gm.ID)
	if row.Session != fresh || row.State != "working" || tmux.ran("kill-server") || b.held() || !b.tokenWorks(token) {
		t.Errorf("after its check: session %q state %q, ended %v, held %v, token works %v", row.Session, row.State,
			tmux.ran("kill-server"), b.held(), b.tokenWorks(token))
	}
	if offer := d.gmBringBackOffer(); offer["offer"] != nil || offer["said"] != "" || offer["running"] != false || offer["back"] != true {
		t.Errorf("Setup's row after: %v", offer)
	}
	d.mu.Lock()
	inOffice := slices.ContainsFunc(d.sessions.All(), func(s *Session) bool { return s.ID == fresh && s.reportedBy == b.gm.ID })
	d.mu.Unlock()
	if !inOffice {
		t.Error("the office doesn't have its session")
	}
}

// A check that refuses its first SessionStart (here it names the session it went on from) stops it at once, though
// its window runs: before its first wait has run out, and while it's kept. Never at that wait's end.
func TestABroughtBackGMItsCheckRefusesIsStoppedAtOnceThoughItsWindowRuns(t *testing.T) {
	for _, c := range []struct {
		name   string
		within time.Duration
		kept   bool
	}{
		{"before its first wait ran out", 8 * time.Second, false},
		{"while it's kept", 4 * time.Second, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBringBackRig(t)
			d := b.d
			pid, _ := deskAgent(t)
			tmux := b.paneRuns(pid)
			b.waits(c.within, 30*time.Second, nil, nil)
			if status, answer := d.bringBackGM(b.gm.ID); status != 200 {
				t.Fatalf("%d %v", status, answer)
			}
			token := b.gmToken()
			if c.kept {
				untilTrue(t, "Setup's row never said it was kept", func() bool {
					said, _ := b.setupSaid()
					return strings.Contains(said, "Smolcorp keeps it starting")
				})
			}
			heard := time.Now()
			b.hear(t, b.session, b.folder)
			d.watching.Wait()
			if took := time.Since(heard); took > 2500*time.Millisecond {
				t.Errorf("stopped %v after its check refused it, want at once (its wait is %v)", took, c.within)
			}
			b.takenBack(t, tmux, token, "Claude Code didn't start this conversation as Smolcorp expects")
		})
	}
}

// A pane that has exited is stopped at its first wait, as before: never kept (on a fake clock).
func TestABroughtBackGMWhosePaneExitedIsStoppedAtItsFirstWait(t *testing.T) {
	b := newBringBackRig(t)
	pid, end := deskAgent(t)
	tmux := b.paneRuns(pid)
	start := time.Unix(1000, 0)
	now := start
	b.waits(5*time.Second, 0, func() time.Time { return now }, func(d time.Duration) {
		end() // its pane's process exits during its first wait
		now = now.Add(d)
	})
	if status, answer := b.d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	token := b.gmToken()
	b.d.watching.Wait()
	if waited := now.Sub(start); waited > 6*time.Second {
		t.Errorf("stopped after %v: kept, though its pane had exited", waited)
	}
	b.takenBack(t, tmux, token, "no word from it in 5 seconds. ")
}

// A row someone else closed meanwhile (a fire is held off; here as the owner's reset of the records or a removal would
// leave it: failed, its session theirs) is theirs, as a fired hire's is its fire's (FXGMHIRETIMEOUT R1 N1): never
// kept, before its first wait has run out or while it's kept, and its row isn't written. What the bring back started
// and gave out is still taken back. Setup's GET says, in its own words, that it was let go meanwhile, never that it's
// back (FXBRINGBACKWAIT R1 N1). On a fake clock.
func TestABroughtBackGMWhoseRowWasClosedMeanwhileIsLeftToWhoeverClosedIt(t *testing.T) {
	for _, c := range []struct {
		name     string
		closedAt time.Duration
	}{
		{"before its first wait ran out", 2 * time.Second},
		{"while it's kept", 5*time.Second + 2*time.Second},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBringBackRig(t)
			pid, _ := deskAgent(t)
			tmux := b.paneRuns(pid)
			start := time.Unix(1000, 0)
			now, closed := start, false
			b.waits(5*time.Second, 0, func() time.Time { return now }, func(d time.Duration) {
				if now = now.Add(d); !closed && now.Sub(start) >= c.closedAt {
					closed = true
					// The watch's own goroutine: Error, never Fatal.
					if err := updateRegistry(func(f *registryFile) {
						i := slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == b.gm.ID })
						f.hires[i].State, f.hires[i].Notes, f.hires[i].Session = "failed", "closed by the owner", "s-closer"
					}); err != nil {
						t.Error(err)
					}
				}
			})
			if status, answer := b.d.bringBackGM(b.gm.ID); status != 200 {
				t.Fatalf("%d %v", status, answer)
			}
			token := b.gmToken()
			b.d.watching.Wait()
			if !closed {
				t.Fatal("its row was never closed")
			}
			if waited := now.Sub(start); waited > c.closedAt+5*time.Second+time.Second {
				t.Errorf("stopped after %v: kept, though its row was closed at %v", waited, c.closedAt)
			}
			row := rowOf(t, b.gm.ID)
			if row.State != "failed" || row.Notes != "closed by the owner" || row.Session != "s-closer" {
				t.Errorf("its row was written after it was closed: %+v", row)
			}
			if !tmux.ran("kill-server") || b.tokenWorks(token) || b.held() {
				t.Errorf("what it started wasn't taken back: ended %v, token works %v, held %v", tmux.ran("kill-server"), b.tokenWorks(token), b.held())
			}
			offer := b.d.gmBringBackOffer()
			if said, _ := offer["said"].(string); said != "General Manager was let go meanwhile, so it wasn't brought back." ||
				offer["back"] != false || offer["running"] != false || offer["offer"] != nil {
				t.Errorf("Setup's GET after its row was closed: %v; want it let go, not back", offer)
			}
		})
	}
}

// Kept past its longest wait, hireStartKeptMost past its first (on a fake clock), it's stopped, in words that say its
// window ran. While kept, Setup's row and a fire's refusal say how long it may be kept (FXBRINGBACKWAIT R1 N3).
func TestABroughtBackGMKeptPastItsLongestWaitIsStoppedSayingItsWindowRan(t *testing.T) {
	b := newBringBackRig(t)
	pid, _ := deskAgent(t)
	tmux := b.paneRuns(pid)
	start := time.Unix(1000, 0)
	now := start
	var keptSaid, fireSaid string
	b.waits(hireStartWithin, 0, func() time.Time { return now }, func(d time.Duration) {
		if now = now.Add(d); keptSaid == "" && now.Sub(start) > hireStartWithin+time.Minute {
			keptSaid, _ = b.setupSaid()
			firing.Lock()
			fireSaid = beingFiredAlready(b.gm)
			firing.Unlock()
		}
	})
	b.d.mu.Lock()
	b.d.engine.Every = time.Second
	b.d.mu.Unlock()
	if status, answer := b.d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	token := b.gmToken()
	b.d.watching.Wait()
	if waited := now.Sub(start); waited != hireStartWithin+hireStartKeptMost {
		t.Errorf("stopped after %v, want %v", waited, hireStartWithin+hireStartKeptMost)
	}
	if want := "General Manager hasn't come back in 45 seconds, but its window still runs: Smolcorp keeps it starting for up to 10 " +
		"more minutes, and looks again. It can't be fired until then."; keptSaid != want {
		t.Errorf("Setup's row while kept: %q, want %q", keptSaid, want)
	}
	if !strings.Contains(fireSaid, "so it wasn't fired: try again in a few minutes (at most 10)") {
		t.Errorf("a fire's refusal while it's kept: %q", fireSaid)
	}
	b.takenBack(t, tmux, token, "no word from it in 10m45s, though its window ran.")
}

// FXBRINGBACKWAIT R1 N2: a clean stop of the core (waitForHires) takes back a bring back whose check hasn't passed,
// within hireStopWait, during its first wait and while it's kept: its tmux ended, its token dead, its row's session
// put back, and its row marked so the next start's Setup says it was stopped at quit and can be brought back again.
func TestABringBackWhoseCheckHasntPassedIsTakenBackAtACleanStop(t *testing.T) {
	for _, c := range []struct {
		name   string
		within time.Duration
		kept   bool
	}{
		{"during its first wait", 8 * time.Second, false},
		{"while it's kept", 50 * time.Millisecond, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBringBackRig(t)
			d := b.d
			pid, _ := deskAgent(t)
			tmux := b.paneRuns(pid)
			b.waits(c.within, 30*time.Second, nil, nil)
			if status, answer := d.bringBackGM(b.gm.ID); status != 200 {
				t.Fatalf("%d %v", status, answer)
			}
			token := b.gmToken()
			if row := rowOf(t, b.gm.ID); row.BringBack != bringBackUnchecked+b.session {
				t.Errorf("its row while unchecked: %q, want it marked", row.BringBack)
			}
			if c.kept {
				untilTrue(t, "Setup's row never said it was kept", func() bool {
					said, _ := b.setupSaid()
					return strings.Contains(said, "Smolcorp keeps it starting")
				})
			}
			stopped := time.Now()
			if !d.waitForHires(hireStopWait) {
				t.Fatalf("its watch still ran %v after the stop began", hireStopWait)
			}
			if took := time.Since(stopped); took > 2500*time.Millisecond {
				t.Errorf("taken back %v after the stop began, want at its next look", took)
			}
			b.takenBack(t, tmux, token, bringBackQuit+".")
			if row := rowOf(t, b.gm.ID); row.BringBack != bringBackStopped {
				t.Errorf("its row after the stop: %q, want %q", row.BringBack, bringBackStopped)
			}
			// The next start: Setup says it was stopped at quit, and the mark goes.
			noteBringBack("", "", false)
			d.takeBackBringBacksLeft(d.engine)
			if said, running := b.setupSaid(); said != "General Manager didn't come back: "+bringBackQuit+
				". Its conversation is kept: press Bring back again, or fire it." || running {
				t.Errorf("Setup's next row: %q, running %v", said, running)
			}
			if row := rowOf(t, b.gm.ID); row.BringBack != "" || !isOpen(row) || row.Session != b.session {
				t.Errorf("its row at the next start: %+v", row)
			}
		})
	}
}

// A clean stop after its check passed leaves it alone: back, its token working, its desk running.
func TestABringBackWhoseCheckPassedIsLeftAloneAtACleanStop(t *testing.T) {
	b := newBringBackRig(t)
	d := b.d
	pid, _ := deskAgent(t)
	tmux := b.paneRuns(pid)
	b.waits(8*time.Second, 30*time.Second, nil, nil)
	if status, answer := d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	token := b.gmToken()
	fresh := sessionID(8)
	b.hear(t, fresh, b.folder)
	d.watching.Wait()
	if !d.waitForHires(hireStopWait) {
		t.Fatal("waitForHires didn't return")
	}
	row := rowOf(t, b.gm.ID)
	if row.Session != fresh || row.BringBack != "" || !isOpen(row) || tmux.ran("kill-server") || !b.tokenWorks(token) {
		t.Errorf("after a stop, back: %+v, ended %v, token works %v", row, tmux.ran("kill-server"), b.tokenWorks(token))
	}
	if offer := d.gmBringBackOffer(); offer["back"] != true || offer["said"] != "" {
		t.Errorf("Setup's row: %v", offer)
	}
}

// A bring back whose watch starts once a clean stop has begun (its start was under way) is taken back at once.
func TestABringBackStartedDuringACleanStopIsTakenBackAtOnce(t *testing.T) {
	b := newBringBackRig(t)
	d := b.d
	pid, _ := deskAgent(t)
	tmux := b.paneRuns(pid)
	b.waits(8*time.Second, 30*time.Second, nil, nil)
	d.mu.Lock()
	d.stopping = true
	d.mu.Unlock()
	asked := time.Now()
	if status, answer := d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	token := b.gmToken()
	d.watching.Wait()
	if took := time.Since(asked); took > 2500*time.Millisecond {
		t.Errorf("a bring back started during a stop ran %v, want it taken back at once", took)
	}
	b.takenBack(t, tmux, token, bringBackQuit+".")
}

// A crash leaves its row marked unchecked, its desk running and its token kept: the next start takes it back before
// it takes in any event (its desk ended, the token restored from the last run dead, its row's session put back), and
// Setup's row says so. NewDeck runs it before restoreSessions.
func TestABringBackACrashLeftUncheckedIsTakenBackAtTheNextStart(t *testing.T) {
	b := newBringBackRig(t)
	d := b.d
	pid, _ := deskAgent(t)
	tmux := b.paneRuns(pid)
	b.waits(8*time.Second, 30*time.Second, nil, nil)
	if status, answer := d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	token := b.gmToken()
	left := rowOf(t, b.gm.ID)
	left.Session = sessionID(9) // as an unchecked start could have left it
	// Its watch is let go here only so the test can stand in for a crash: the row as the crash left it, the token as
	// the next start restores it (its verifier alone), and nothing in memory.
	b.hear(t, sessionID(8), b.folder)
	d.watching.Wait()
	must(t, updateRegistry(func(f *registryFile) {
		i := slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == b.gm.ID })
		f.hires[i] = left
	}))
	d.mu.Lock()
	d.gmVerifier, d.gmToken = d.gmCheck(), ""
	d.mu.Unlock()
	noteBringBack("", "", false)
	if !strings.HasPrefix(left.BringBack, bringBackUnchecked) || tmux.ran("kill-server") || !b.tokenWorks(token) {
		t.Fatalf("before the next start: mark %q, ended %v, token works %v", left.BringBack, tmux.ran("kill-server"), b.tokenWorks(token))
	}
	d.takeBackBringBacksLeft(d.engine)
	row := rowOf(t, b.gm.ID)
	if row.BringBack != "" || !isOpen(row) || row.Session != b.session || !tmux.ran("kill-server") || b.tokenWorks(token) {
		t.Errorf("at the next start: %+v, ended %v, token works %v", row, tmux.ran("kill-server"), b.tokenWorks(token))
	}
	if said, _ := b.setupSaid(); !strings.HasPrefix(said, "General Manager didn't come back: "+bringBackCrashed+
		". Its conversation is kept: press Bring back again, or fire it.") {
		t.Errorf("Setup's row: %q", said)
	}
	source, err := os.ReadFile("deck.go")
	if err != nil {
		t.Fatal(err)
	}
	text := string(source)
	at, restore := strings.Index(text, "\td.takeBackBringBacksLeft(d.engine)\n"), strings.Index(text, "\td.restoreSessions()\n")
	if at < 0 || restore < 0 || at > restore || !strings.Contains(text[:at], "func NewDeck() *Deck {") {
		t.Error("NewDeck doesn't take back a bring back left unchecked before it restores its sessions")
	}
}

// FXBRINGBACKWAIT R1 O1: a start its own key reported a session from since it began, but whose check hasn't passed,
// isn't slow to start: it isn't kept, and ends at its first wait in its check's words, its window running.
func TestABroughtBackGMHeardFromButUncheckedEndsAtItsFirstWait(t *testing.T) {
	b := newBringBackRig(t)
	d := b.d
	pid, _ := deskAgent(t)
	tmux := b.paneRuns(pid)
	b.waits(2*time.Second, 30*time.Second, nil, nil)
	if status, answer := d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	token := b.gmToken()
	fresh := sessionID(8)
	event := deskHookEvent("PreToolUse", fresh, b.folder, filepath.Join(filepath.Dir(b.transcript), fresh+".jsonl"))
	if !d.ingestAs(currentHookDesks(), b.gm.ID, event, "claude", "headless:"+b.gm.ID, b.folder, 0, "", nowMillis()) {
		t.Fatal("its event was refused")
	}
	asked := time.Now()
	d.watching.Wait()
	if took := time.Since(asked); took > 4*time.Second {
		t.Errorf("stopped %v later: kept, though it was heard from", took)
	}
	b.takenBack(t, tmux, token, "Claude Code didn't start this conversation as Smolcorp expects")
}

// FXBRINGBACKWAIT R1 N3: Setup's "Stop it now" (POST /setup/gm/bring-back?stop=1, the page's) takes back a bring
// back kept starting at once, as a refusal does; with none waiting, it's refused.
func TestSetupsStopItNowTakesBackABringBackKeptStarting(t *testing.T) {
	b := newBringBackRig(t)
	d := b.d
	pid, _ := deskAgent(t)
	tmux := b.paneRuns(pid)
	b.waits(50*time.Millisecond, 30*time.Second, nil, nil)
	if status, answer := d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	token := b.gmToken()
	untilTrue(t, "Setup's row never said it was kept", func() bool {
		said, _ := b.setupSaid()
		return strings.Contains(said, "Smolcorp keeps it starting")
	})
	stop := call{method: "POST", target: "/setup/gm/bring-back?stop=1", host: "localhost:7710", from: thisComputer,
		headers: map[string]string{setupHeader: "1"}}
	asked := time.Now()
	if w := serve(t, d, stop); w.Code != 200 {
		t.Fatalf("Stop it now: %d %s", w.Code, w.Body)
	}
	d.watching.Wait()
	if took := time.Since(asked); took > 2500*time.Millisecond {
		t.Errorf("taken back %v after Stop it now", took)
	}
	b.takenBack(t, tmux, token, bringBackStoppedNow+".")
	if w := serve(t, d, stop); w.Code != 409 {
		t.Errorf("Stop it now with none running: %d %s", w.Code, w.Body)
	}
}

// The page says a GM is back only when the core says so (back), and offers "Stop it now" while its start is kept.
func TestSetupSaysABringBackIsBackOnlyWhenTheCoreSaysSo(t *testing.T) {
	data, err := os.ReadFile("../Resources/web/setup.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	for _, want := range []string{
		"if (gmBringBack && gmBringBack.back === true && !gmBringBack.running) {",
		`<button class="btn" id="gm-bring-back-stop" hidden>Stop it now</button>`,
		"$('gm-bring-back-stop').hidden = !b.running || !b.said;",
		"fetch('/setup/gm/bring-back?stop=1', { method: 'POST', headers: setupHeaders(true) })",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("setup.html lacks %q", want)
		}
	}
	if strings.Contains(page, "!gmBringBack.offer && !gmBringBack.running && !gmBringBack.said") {
		t.Error("the page still takes a row that says nothing for a GM that's back")
	}
}
