//go:build !windows

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// FXGMHIRETIMEOUT: a GM's hire never orphans its desk. The GM route answers once the desk's start is under way, with
// its id, and the start goes on in the core; a desk whose start pane still runs isn't cleaned up for not being heard
// from at hireStartWithin; its records say it's starting, and brief and mail reach it. On the engine tests' stand-ins
// (engineDeck): a stand-in tmux, and for a desk's agent a plain sleep, this test's own child, never a real agent.

// deskAgent starts the stand-in for a desk's agent, the process its pane runs, and gives its pid and what ends it
// (ended and reaped, so the kernel no longer has it). The test's end ends it too.
func deskAgent(t *testing.T) (pid int, end func()) {
	t.Helper()
	cmd := exec.Command("sleep", "600")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	end = func() { once.Do(func() { _ = cmd.Process.Kill(); _, _ = cmd.Process.Wait() }) }
	t.Cleanup(end)
	return cmd.Process.Pid, end
}

// deskTmux is the deck's stand-in tmux, one call at a time: each desk's pane runs pid (on %1, as the rig's), as its own
// server says when asked; held, when not nil, is waited on before new-session answers.
type deskTmux struct {
	mu    sync.Mutex
	verbs []string
}

func (s *deskTmux) ran(verb string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Contains(s.verbs, verb)
}

func paneRunsAs(d *Deck, pid int, held <-chan struct{}) *deskTmux {
	s := &deskTmux{}
	d.mu.Lock()
	defer d.mu.Unlock()
	inner := d.engine.Tmux
	d.engine.Tmux = func(args []string) (string, int, bool) {
		if args[2] == "new-session" && held != nil {
			<-held
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		s.verbs = append(s.verbs, args[2])
		switch {
		case args[2] == "new-session":
			out, status, ran := inner(args)
			return strings.Replace(out, " 4242 ", " "+strconv.Itoa(pid)+" ", 1), status, ran
		case args[2] == "display-message" && slices.Contains(args, "#{pane_pid}"):
			return strconv.Itoa(pid) + "\n", 0, true
		}
		return inner(args)
	}
	return s
}

// hireLines are the office's lines about desks' starts, for the GM's inbox.
func hireLines(d *Deck) []string {
	var lines []string
	for _, e := range d.events.snapshot() {
		if e.Kind == eventKindHireStart {
			lines = append(lines, e.Detail)
		}
	}
	return lines
}

// untilTrue waits up to 10 s for ok, and fails with what as the test's words when it never is.
func untilTrue(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("after 10 s: %s", what)
		}
	}
}

// teamRowOf is hire id's row in GET /setup/gm/team, as the GM's token reads it.
func teamRowOf(t *testing.T, d *Deck, token, id string) map[string]any {
	t.Helper()
	w := serve(t, d, call{method: "GET", target: "/setup/gm/team", host: "localhost:7710", from: thisComputer, withoutSetupKey: true,
		headers: map[string]string{gmTokenHeader: token}})
	var answer struct{ Team []map[string]any }
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || w.Code != http.StatusOK {
		t.Fatalf("team: %d %q %v", w.Code, w.Body.String(), err)
	}
	for _, row := range answer.Team {
		if row["id"] == id {
			return row
		}
	}
	t.Fatalf("no team row for %s in %s", id, w.Body.String())
	return nil
}

// hiredID is the one hire in the registry's id.
func hiredID(t *testing.T) Hire {
	t.Helper()
	hires := registered(t)
	if len(hires) != 1 {
		t.Fatalf("registry %+v, want one hire", hires)
	}
	return hires[0]
}

// The live bug's first half (30 Nov): a hire whose start takes longer than 5 s. The GM's `smolcorp gm hire --wait`,
// the real command line against the real router, gets the hire's id at once (well under 5 s), then sees the desk
// report, and the desk is kept.
func TestAGMHireThatStartsSlowlyAnswersWithItsIDAtOnceAndSeesItReport(t *testing.T) {
	d, _, _, token := gmHireDeck(t)
	held := make(chan struct{})
	tmux := paneRunsAs(d, 4242, held)
	var mu sync.Mutex
	var answeredIn time.Duration
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/setup/gm/hire" {
			(&router{deck: d}).ServeHTTP(w, req)
			return
		}
		// The desk's tmux starts 5.5 s after the hire was asked for.
		asked := time.Now()
		go func() { time.Sleep(5500 * time.Millisecond); close(held) }()
		(&router{deck: d}).ServeHTTP(w, req)
		mu.Lock()
		answeredIn = time.Since(asked)
		mu.Unlock()
	}))
	defer server.Close()
	t.Setenv("SMOLCORP_PORT", server.URL[strings.LastIndex(server.URL, ":")+1:])
	t.Setenv("SMOLCORP_GM_TOKEN", token)
	t.Setenv("SMOLCORP_HIRE_KEY", "")
	var out, errOut strings.Builder
	code := gm.Run([]string{"hire", "--role", "janitor", "--wait", "30"}, &out, &errOut)
	d.watching.Wait()
	mu.Lock()
	took := answeredIn
	mu.Unlock()
	h := hiredID(t)
	if code != 0 || errOut.Len() != 0 || !strings.Contains(out.String(), "Hired a janitor. At desk 1.") ||
		!strings.Contains(out.String(), "Its id is "+h.ID+", and it's starting.") || !strings.Contains(out.String(), "has reported and is working.") {
		t.Errorf("gm hire --wait: exit %d, %q, %q", code, out.String(), errOut.String())
	}
	if took >= 3*time.Second {
		t.Errorf("the hire was answered after %v, with its start still held: want its id at once", took)
	}
	if h.State != "working" || tmux.ran("kill-session") || !tmux.ran("new-session") {
		t.Errorf("the desk wasn't kept: %+v, killed %v", h, tmux.ran("kill-session"))
	}
	// A hire answered early that then starts writes nothing for the GM's inbox: nothing went wrong (R1 N4).
	if lines := hireLines(d); len(lines) != 0 {
		t.Errorf("the GM's inbox after a hire that started: %q, want nothing", lines)
	}
}

// The live bug's second half (30 Nov, 45 s later): a desk whose start pane runs but that isn't heard from by
// hireStartWithin isn't cleaned up. It's still starting in the team, the GM's inbox says it's kept, gm brief and gm
// send reach it (the mail waits, as any to a starting desk); once it reports, it's working and its session fills.
func TestADeskWhoseWindowRunsIsKeptStartingAndReachedUntilItReports(t *testing.T) {
	d, _, _, token := gmHireDeck(t)
	d.stopWatchers() // the mail pump too: the message waits, and nothing types into the stand-in's socket
	pid, _ := deskAgent(t)
	tmux := paneRunsAs(d, pid, nil)
	d.mu.Lock()
	d.engine.HeardFrom, d.engine.KeptMost = nil, 30*time.Second // heard from by its session, as the deck hears it
	d.mu.Unlock()
	if code, text := gmPost(t, d, token, "/setup/gm/hire", `{"role":"janitor"}`); code != http.StatusOK {
		t.Fatalf("hire: %d %q", code, text)
	}
	h := hiredID(t)
	untilTrue(t, "the GM's inbox never said the desk was kept", func() bool {
		return slices.ContainsFunc(hireLines(d), func(l string) bool {
			return strings.Contains(l, "but its window still runs: Smolcorp keeps it starting")
		})
	})
	if now := hiredID(t); now.State != "starting" || tmux.ran("kill-session") {
		t.Fatalf("past its first wait the desk was %+v, killed %v: want it kept starting", now, tmux.ran("kill-session"))
	}
	if row := teamRowOf(t, d, token, h.ID); row["state"] != "starting" || row["liveState"] != "starting" || row["sessionId"] != "" {
		t.Errorf("gm team: state %v, liveState %v, sessionId %q: want starting, never gone", row["state"], row["liveState"], row["sessionId"])
	}
	if code, text := gmPost(t, d, token, "/setup/gm/brief", `{"id":"`+h.ID+`","text":"Start with the importer."}`); code != http.StatusOK || strings.Contains(text, "gone") {
		t.Errorf("gm brief to the starting desk: %d %q", code, text)
	}
	code, text := gmPost(t, d, token, "/setup/gm/send", `{"to":"`+h.ID+`","text":"Then the tests.","id":"gm-kept-1"}`)
	var sent struct{ State string }
	if json.Unmarshal([]byte(text), &sent); code != http.StatusOK || sent.State != string(mailQueued) {
		t.Errorf("gm send to the starting desk: %d %q, want it queued", code, text)
	}
	// It reports: a session of its own, on its own tab, with its own key, in its worktree.
	key, err := newHookKey(registryPath(), h.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := hookAs(t, d, key, tmuxTabOn(hiredID(t).TmuxSocket), "SessionStart", "s-late", h.Worktree.storedOnly()); got != http.StatusNoContent {
		t.Fatalf("its SessionStart: %d", got)
	}
	untilTrue(t, "it never turned working once it reported", func() bool { return hiredID(t).State == "working" })
	d.watching.Wait()
	if row := teamRowOf(t, d, token, h.ID); row["sessionId"] != "s-late" || tmux.ran("kill-session") {
		t.Errorf("gm team once it reported: sessionId %q, killed %v", row["sessionId"], tmux.ran("kill-session"))
	}
	if !slices.ContainsFunc(hireLines(d), func(l string) bool { return strings.Contains(l, "reported, after it was kept starting") }) {
		t.Errorf("the GM's inbox: %q", hireLines(d))
	}
}

// A desk whose pane has exited is cleaned up at hireStartWithin as before, the GM's inbox says so, and gm brief and
// gm send to it, truly gone now, still say it's already gone.
func TestADeskWhoseWindowEndedIsCleanedUpAndBriefAndSendSayItsGone(t *testing.T) {
	d, _, _, token := gmHireDeck(t)
	d.stopWatchers()
	pid, end := deskAgent(t)
	held := make(chan struct{})
	tmux := paneRunsAs(d, pid, held)
	d.mu.Lock()
	d.engine.HeardFrom = func(Hire) bool { return false }
	d.mu.Unlock()
	// Its agent ends as its window starts: by its first look, the pane runs nothing.
	go func() { end(); close(held) }()
	if code, text := gmPost(t, d, token, "/setup/gm/hire", `{"role":"janitor"}`); code != http.StatusOK {
		t.Fatalf("hire: %d %q", code, text)
	}
	d.watching.Wait()
	h := hiredID(t)
	if h.State != "failed" || !strings.Contains(h.Notes, "Didn't start: no word from it in") || strings.Contains(h.Notes, "window ran") || !tmux.ran("kill-session") {
		t.Fatalf("the ended desk: %+v, killed %v: want it cleaned up at its first wait", h, tmux.ran("kill-session"))
	}
	if lines := hireLines(d); len(lines) != 1 || !strings.Contains(lines[0], "Didn't start:") {
		t.Errorf("the GM's inbox: %q", lines)
	}
	want := calledHire(h) + " is already gone."
	if code, text := gmPost(t, d, token, "/setup/gm/brief", `{"id":"`+h.ID+`","text":"Too late."}`); code != http.StatusConflict || strings.TrimSpace(text) != want {
		t.Errorf("gm brief to the gone desk: %d %q, want 409 %q", code, text, want)
	}
	if code, text := gmPost(t, d, token, "/setup/gm/send", `{"to":"`+h.ID+`","text":"Too late."}`); code != http.StatusConflict || !strings.Contains(text, h.Name+" is already gone.") {
		t.Errorf("gm send to the gone desk: %d %q, want 409 already gone", code, text)
	}
}

// A GM that hangs up mid-hire (its request's context ends while the hire is still being made) neither stops the start
// nor orphans it: the hire is made, started and watched as any, and nothing is written to the request that left. One
// refused after its GM hung up is said in the GM's inbox, and takes back what it made.
func TestAGMThatHangsUpMidHireNeitherStopsNorOrphansTheStart(t *testing.T) {
	for _, refused := range []bool{false, true} {
		t.Run(map[bool]string{false: "started", true: "refused"}[refused], func(t *testing.T) {
			stopDecksOf(t)
			d, r, h, token := gmHireDeck(t)
			entered, release := make(chan struct{}), make(chan struct{})
			var once sync.Once
			d.mu.Lock()
			guard := d.engine.Guard
			d.engine.Guard = func(program string, args []string) (int, string, bool) {
				once.Do(func() { close(entered); <-release })
				if refused {
					return 1, "", true
				}
				return guard(program, args)
			}
			d.mu.Unlock()
			ctx, hangUp := context.WithCancel(context.Background())
			req := httptest.NewRequest(http.MethodPost, "/setup/gm/hire", strings.NewReader(`{"role":"janitor"}`)).WithContext(ctx)
			req.Host, req.RemoteAddr = "127.0.0.1:7710", thisComputer
			req.Header.Set(setupHeader, "1")
			req.Header.Set(gmTokenHeader, token)
			w := httptest.NewRecorder()
			answered := make(chan struct{})
			go func() { (&router{deck: d}).ServeHTTP(w, req); close(answered) }()
			<-entered // the hire is being made: its settings, before its start ticket
			hangUp()
			select {
			case <-answered:
			case <-time.After(5 * time.Second):
				t.Fatal("the route went on waiting for a GM that hung up")
			}
			close(release)
			d.watching.Wait()
			if w.Body.Len() != 0 {
				t.Errorf("an answer was written to the request that left: %q", w.Body.String())
			}
			if refused {
				nothingMade(t, r, h)
				if lines := hireLines(d); len(lines) != 1 || !strings.Contains(lines[0], "The General Manager's Janitor hire didn't go ahead:") {
					t.Errorf("the GM's inbox: %q", lines)
				}
				return
			}
			if got := hiredID(t); got.State != "working" || !r.tmux.ran("new-session") || r.tmux.ran("kill-session") {
				t.Errorf("the hire its GM hung up on: %+v, tmux %q: want it started and kept", got, r.tmux.asked)
			}
		})
	}
}

// A start the core refused (here its ticket, as a try by a program that isn't Smolcorp's own) is cleaned up at its
// first wait, as before, though its window still runs: never kept.
func TestAStartTheCoreRefusedIsCleanedUpAtOnceThoughItsWindowRuns(t *testing.T) {
	r := newEngineRig(t)
	pid, _ := deskAgent(t)
	inner := r.o.Tmux
	r.o.Tmux = func(args []string) (string, int, bool) {
		if args[2] == "display-message" && slices.Contains(args, "#{pane_pid}") {
			return strconv.Itoa(pid) + "\n", 0, true
		}
		out, status, ran := inner(args)
		return strings.Replace(out, " 4242 ", " "+strconv.Itoa(pid)+" ", 1), status, ran
	}
	hire, err := runManagedHire(r.request("janitor"), r.o)
	if err != nil {
		t.Fatal(err)
	}
	if !startPaneRuns(hire, hireOwnTmux(hire, 0, r.o.Tmux)) {
		t.Fatalf("its window doesn't run: %+v", hire)
	}
	deskStarts.mu.Lock()
	deskStarts.refused[hire.ID] = deskTicketNotOurs
	deskStarts.mu.Unlock()
	now := time.Unix(1000, 0)
	var told []string
	r.o.Now, r.o.Pause = func() time.Time { return now }, func(d time.Duration) { now = now.Add(d) }
	r.o.Tell = func(_, line string) { told = append(told, line) }
	watchManagedHire(hire, 0, r.o)
	got := registered(t)
	if len(got) != 1 || got[0].State != "failed" || !strings.Contains(got[0].Notes, "Didn't start: "+strings.TrimSuffix(deskTicketNotOurs, ".")) ||
		now.Sub(time.Unix(1000, 0)) > hireStartWithin+time.Second || !r.tmux.ran("kill-session") {
		t.Errorf("registry %+v after %v: want it cleaned up at its first wait, for its ticket", got, now.Sub(time.Unix(1000, 0)))
	}
	if slices.ContainsFunc(told, func(l string) bool { return strings.Contains(l, "keeps it starting") }) {
		t.Errorf("a refused start was kept: %q", told)
	}
}

// A desk whose window runs but that never reports is kept for hireStartKeptMost past hireStartWithin, no longer, and
// is then cleaned up in words that say its window ran.
func TestADeskKeptStartingIsCleanedUpAfterItsLongestWait(t *testing.T) {
	r := newEngineRig(t)
	pid, _ := deskAgent(t)
	inner := r.o.Tmux
	r.o.Tmux = func(args []string) (string, int, bool) {
		if args[2] == "display-message" && slices.Contains(args, "#{pane_pid}") {
			return strconv.Itoa(pid) + "\n", 0, true
		}
		out, status, ran := inner(args)
		return strings.Replace(out, " 4242 ", " "+strconv.Itoa(pid)+" ", 1), status, ran
	}
	hire, err := runManagedHire(r.request("janitor"), r.o)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Unix(1000, 0)
	now := start
	var told []string
	r.o.Now, r.o.Pause = func() time.Time { return now }, func(d time.Duration) { now = now.Add(d) }
	r.o.Tell = func(_, line string) { told = append(told, line) }
	watchManagedHire(hire, 0, r.o)
	waited := now.Sub(start)
	got := registered(t)
	if len(got) != 1 || got[0].State != "failed" || !strings.Contains(got[0].Notes, "Didn't start: no word from it in 10m45s, though its window ran.") ||
		waited < hireStartWithin+hireStartKeptMost || waited > hireStartWithin+hireStartKeptMost+time.Minute || !r.tmux.ran("kill-session") {
		t.Errorf("registry %+v after %v", got, waited)
	}
	if len(told) != 2 || !strings.Contains(told[0], "hasn't reported in 45 seconds, but its window still runs") || !strings.Contains(told[1], "Didn't start:") {
		t.Errorf("the GM's inbox: %q", told)
	}
}

// paneRunning is inner, but the desk's pane runs pid: as its start says, and as its own server says when asked.
func paneRunning(inner tmuxRunner, pid int) tmuxRunner {
	return func(args []string) (string, int, bool) {
		if args[2] == "display-message" && slices.Contains(args, "#{pane_pid}") {
			return strconv.Itoa(pid) + "\n", 0, true
		}
		out, status, ran := inner(args)
		return strings.Replace(out, " 4242 ", " "+strconv.Itoa(pid)+" ", 1), status, ran
	}
}

// A desk fired while it's starting is its fire's to clean up (R1 N1): its watch, fired before its first wait ends or
// while it's kept for its window running, stops there. It never tells the GM the desk "didn't start", never ends its
// session or removes its worktree a second time, and leaves the fire's row as the fire wrote it.
func TestADeskFiredWhileStartingIsLeftToItsFire(t *testing.T) {
	for _, whileKept := range []bool{false, true} {
		t.Run(map[bool]string{false: "before its first wait ends", true: "while it's kept"}[whileKept], func(t *testing.T) {
			r := newEngineRig(t)
			pid, _ := deskAgent(t)
			r.o.Tmux = paneRunning(r.o.Tmux, pid)
			hire, err := runManagedHire(r.request("janitor"), r.o)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Unix(1000, 0)
			now, fired := start, false
			fire := func() {
				fired = true
				fireMarksWatched(hire.ID) // as the fire marks it (fireEngineHireSaid)
				if err := markFired(hire.ID, "Its worktree was kept."); err != nil {
					t.Fatal(err)
				}
			}
			if !whileKept {
				fire()
			}
			var told []string
			r.o.Now = func() time.Time { return now }
			r.o.Pause = func(d time.Duration) {
				if now = now.Add(d); whileKept && !fired && now.Sub(start) > hireStartWithin+hireStartWithin/3 {
					fire()
				}
			}
			r.o.Tell = func(_, line string) { told = append(told, line) }
			watchManagedHire(hire, 0, r.o)
			waited := now.Sub(start)
			got := registered(t)
			if len(got) != 1 || got[0].State != "fired" || got[0].Notes != "Its worktree was kept." {
				t.Errorf("registry %+v: want the fire's row as it wrote it", got)
			}
			if r.tmux.ran("kill-session") {
				t.Error("its watch ended the session of a desk its fire owns")
			}
			if _, err := os.Stat(hire.Worktree.storedOnly()); err != nil {
				t.Errorf("its watch cleaned up the worktree of a desk its fire owns: %v", err)
			}
			want := []string{}
			if whileKept {
				want = []string{"Janitor hasn't reported in 45 seconds, but its window still runs: Smolcorp keeps it starting, and looks again."}
			}
			if !slices.Equal(append([]string{}, told...), want) {
				t.Errorf("the GM's inbox: %q, want %q", told, want)
			}
			if most := map[bool]time.Duration{false: hireStartWithin, true: 2 * hireStartWithin}[whileKept]; waited > most+time.Second {
				t.Errorf("its watch went on for %v once its desk was fired, want %v at most", waited, most)
			}
		})
	}
}

// gm team says a "starting" row not heard from yet is starting only while its start is still this core's: under way,
// watched, or its start pane running (R1 N2). One whose watch is gone (the app quit or crashed mid-watch) and whose
// window ended is gone, as before; its row's state stays as it was.
func TestTheTeamSaysStartingOnlyWhileTheStartIsStillTheCores(t *testing.T) {
	d, r, _, token := gmHireDeck(t)
	d.stopWatchers()
	pid, end := deskAgent(t)
	run := paneRunning(r.o.Tmux, pid)
	d.mu.Lock()
	d.engine.Tmux = run
	o := d.engine
	o.Worktrees = d.worktreesFolder(o.Worktrees)
	d.mu.Unlock()
	hire, err := runManagedHire(r.request("janitor"), o) // made and started, but never watched
	if err != nil {
		t.Fatal(err)
	}
	unwatchHire(hire.ID) // the mark runManagedHire took for its watch, ended as an app that quit mid-watch leaves it
	says := func(when, want string) {
		t.Helper()
		if row := teamRowOf(t, d, token, hire.ID); row["state"] != "starting" || row["liveState"] != want {
			t.Errorf("%s: state %v, liveState %v, want starting and %s", when, row["state"], row["liveState"], want)
		}
	}
	says("unwatched, its window running", "starting")
	end()
	says("unwatched, its window ended", "gone")
	hiresWatched.Lock()
	hiresWatched.ids[hire.ID]++
	hiresWatched.Unlock()
	says("watched", "starting")
	hiresWatched.Lock()
	delete(hiresWatched.ids, hire.ID)
	hiresWatched.Unlock()
	done := deskStarting(hire.ID)
	says("its start under way", "starting")
	done()
	says("nothing left of its start", "gone")
}

// startPaneRuns, on a live process of the test's own: the kernel's look first (that pid, started when the row says),
// then, when the desk's own tmux answers, that its pane runs that very pid; a tmux that can't be asked, or whose guard
// refuses, leaves it to the kernel's look; a tmux with no server says no (R1 N3).
func TestStartPaneRunsLooksAtTheKernelThenAtItsTmux(t *testing.T) {
	pid, _ := deskAgent(t)
	started := paneStartedAt(pid)
	if started == 0 {
		t.Fatalf("no start time for pid %d", pid)
	}
	mine := strconv.Itoa(pid) + "\n"
	for _, c := range []struct {
		name    string
		started int64
		out     string
		status  int
		ran     bool
		want    bool
	}{
		{"its pane runs it", started, mine, 0, true, true},
		{"a recorded start time one off", started + 1, mine, 0, true, false},
		{"tmux says another pid", started, strconv.Itoa(pid+1) + "\n", 0, true, false},
		{"a runner that didn't run", started, "", 0, false, true},
		{"its guard refused", started, "", tmuxGuardRefused, true, true},
		{"its guard's peer check refused", started, "", tmuxGuardPeer, true, true},
		{"tmux has no server", started, "no server running on /s\n", 1, true, false},
	} {
		var asked [][]string
		tmux := &hireTmux{socket: "/s", run: func(args []string) (string, int, bool) {
			asked = append(asked, args)
			return c.out, c.status, c.ran
		}}
		h := Hire{ID: "abc123def456", TmuxPane: pid, TmuxPaneStarted: c.started}
		if got := startPaneRuns(h, tmux); got != c.want {
			t.Errorf("%s: %v, want %v (tmux asked %q)", c.name, got, c.want, asked)
		}
		if c.started == started && (len(asked) != 1 || !slices.Contains(asked[0], "#{pane_pid}")) {
			t.Errorf("%s: tmux asked %q, want its pane's pid once", c.name, asked)
		}
	}
	// Nothing recorded, or no tmux to ask, is no.
	if startPaneRuns(Hire{TmuxPane: pid}, &hireTmux{socket: "/s", run: func([]string) (string, int, bool) { return mine, 0, true }}) ||
		startPaneRuns(Hire{TmuxPane: pid, TmuxPaneStarted: started}, nil) {
		t.Error("a row with no start time, or no tmux, was said to run")
	}
}

// lockedTmux is run one call at a time, for a watch and a fire that ask the rig's one stand-in at once.
func lockedTmux(run tmuxRunner) tmuxRunner {
	var mu sync.Mutex
	return func(args []string) (string, int, bool) {
		mu.Lock()
		defer mu.Unlock()
		return run(args)
	}
}

// A real fire of a desk kept starting, on a computer whose git is slow (R2's B1): the fire ends its session first, and
// marks its row only after its git. Its watch, on a real short clock, waits while the fire holds the desk and then
// leaves it to the fire: the row ends "fired" in the fire's words, the GM hears only that it was kept, and the watch
// ends no session and runs no git of its own. A fire that refuses once it has ended the session (here its tmux can't
// tell it's gone) leaves the row "starting": the watch then cleans up as it always did, once the fire is over. A fire
// that keeps the worktree its store look couldn't vouch for keeps it: its watch doesn't take its mark for an edit's.
func TestARealFireOfAKeptDeskIsLeftToItWhileItsGitIsSlow(t *testing.T) {
	for _, c := range []struct {
		name            string
		refuses, stored bool
	}{{"it fires", false, false}, {"it fires and keeps the worktree for its store", false, true}, {"it refuses after ending the session", true, false}} {
		refuses := c.refuses
		t.Run(c.name, func(t *testing.T) {
			r := newEngineRig(t)
			pid, _ := deskAgent(t)
			shared := lockedTmux(paneRunning(r.tmux.run, pid))
			r.o.Tmux = shared
			hire, err := runManagedHire(r.request("janitor"), r.o)
			if err != nil {
				t.Fatal(err)
			}
			var mu sync.Mutex
			var told, watchAsked []string
			var watchGit []time.Time
			var fireOver time.Time
			watch := r.o
			watch.Within, watch.Every = 100*time.Millisecond, 10*time.Millisecond
			watch.Tmux = func(args []string) (string, int, bool) {
				mu.Lock()
				watchAsked = append(watchAsked, args[2])
				mu.Unlock()
				return shared(args)
			}
			watch.Git = func(dir string, args ...string) (int, string, bool) {
				mu.Lock()
				watchGit = append(watchGit, time.Now())
				mu.Unlock()
				return runGit(dir, args...)
			}
			watch.Tell = func(_, line string) { mu.Lock(); told = append(told, line); mu.Unlock() }
			done := make(chan struct{})
			go func() { defer close(done); watchManagedHire(hire, 0, watch) }()
			keptLine := "Janitor hasn't reported in 0 seconds, but its window still runs: Smolcorp keeps it starting, and looks again."
			untilTrue(t, "its watch never kept it", func() bool { mu.Lock(); defer mu.Unlock(); return slices.Contains(told, keptLine) })

			fire := r.o
			ended := false
			fire.Tmux = func(args []string) (string, int, bool) {
				if refuses && ended && args[2] == "has-session" {
					return "", 0, false // its tmux can't be asked once it ended the session
				}
				ended = ended || args[2] == "kill-server"
				return shared(args)
			}
			fire.Git = func(dir string, args ...string) (int, string, bool) {
				time.Sleep(300 * time.Millisecond) // a loaded computer
				return runGit(dir, args...)
			}
			if c.stored {
				fire.StoreLook = func(context.Context, string, []string) (int, string, error) {
					return 0, "", errors.New("a stand-in that can't look")
				}
			}
			kept, fireErr := fireEngineHire(hire, 0, fire, true)
			mu.Lock()
			fireOver = time.Now()
			mu.Unlock()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("its watch never ended")
			}
			got := registered(t)
			if len(got) != 1 {
				t.Fatalf("registry %+v", got)
			}
			if !refuses {
				if fireErr != nil {
					t.Errorf("the fire: %v, want it answered OK", fireErr)
				}
				if got[0].State != "fired" || strings.Contains(got[0].Notes, "Didn't start") || kept != "" && !strings.Contains(got[0].Notes, kept) {
					t.Errorf("row %q %q, want fired in the fire's words (%q)", got[0].State, got[0].Notes, kept)
				}
				if !slices.Equal(told, []string{keptLine}) {
					t.Errorf("the GM's inbox: %q, want only %q", told, keptLine)
				}
				if slices.Contains(watchAsked, "kill-session") || slices.Contains(watchAsked, "kill-server") || len(watchGit) != 0 {
					t.Errorf("its watch removed things of a desk its fire owns: tmux %q, %d git calls", watchAsked, len(watchGit))
				}
				if _, err := os.Stat(hire.Worktree.storedOnly()); c.stored && (err != nil || !strings.Contains(got[0].Notes, "and its branch "+hire.Branch)) {
					t.Errorf("the worktree its fire kept for its store: %v, notes %q", err, got[0].Notes)
				}
				return
			}
			if refused, ok := fireErr.(*hireRefusal); !ok || !strings.Contains(refused.Message, "Couldn't end Janitor's tmux session") {
				t.Errorf("the fire: %v, want it refused once it ended the session", fireErr)
			}
			why := "Didn't start: its tmux session ended before it reported."
			if got[0].State != "failed" || !strings.HasPrefix(got[0].Notes, why) {
				t.Errorf("row %q %q, want failed: %s", got[0].State, got[0].Notes, why)
			}
			if !slices.Equal(told, []string{keptLine, "Janitor: " + got[0].Notes}) {
				t.Errorf("the GM's inbox: %q", told)
			}
			if len(watchGit) == 0 || watchGit[0].Before(fireOver) {
				t.Errorf("its watch's git %v, the fire over at %v: want its clean-up after the fire", watchGit, fireOver)
			}
		})
	}
}

// A starting row an edit marked gone once its session ended (not a fire) still gets its watch's clean-up (R2's O1):
// its clean worktree and its own folders go, but its row stays as the edit wrote it, and the GM isn't told. One an
// edit moved to working is the owner's: left alone, its session and worktree with it.
func TestADeskAnEditMarkedGoneIsStillCleanedUpByItsWatch(t *testing.T) {
	for _, state := range []string{"failed", "fired", "working"} {
		t.Run(state, func(t *testing.T) {
			r := newEngineRig(t)
			hire, err := runManagedHire(r.request("janitor"), r.o)
			if err != nil {
				t.Fatal(err)
			}
			claude := deskClaudeFolder(supportDir, hire.ID)
			if _, err := os.Stat(claude); err != nil {
				t.Fatalf("its Claude folder: %v", err)
			}
			gone := state != "working"
			r.tmux.up = !gone // a gone row's session ended first: the edit refuses otherwise
			if err := updateRegistry(func(f *registryFile) { f.hires[0].State, f.hires[0].Notes = state, "Changed by hand." }); err != nil {
				t.Fatal(err) // as the edit writes it (editHire)
			}
			now := time.Unix(1000, 0)
			var told []string
			r.o.Now, r.o.Pause = func() time.Time { return now }, func(d time.Duration) { now = now.Add(d) }
			r.o.Tell = func(_, line string) { told = append(told, line) }
			watchManagedHire(hire, 0, r.o)
			if got := registered(t); len(got) != 1 || got[0].State != state || got[0].Notes != "Changed by hand." {
				t.Errorf("registry %+v: want the row as the edit wrote it", got)
			}
			if len(told) != 0 {
				t.Errorf("the GM's inbox: %q, want nothing", told)
			}
			if !gone && (r.tmux.ran("kill-session") || r.tmux.ran("kill-server")) {
				t.Error("its watch ended the session of a desk the owner took over")
			}
			for what, at := range map[string]string{"worktree": hire.Worktree.storedOnly(), "Claude folder": claude} {
				if _, err := os.Stat(at); gone != os.IsNotExist(err) {
					t.Errorf("its %s: %v, want it cleaned up: %v", what, err, gone)
				}
			}
		})
	}
}

// A hire is watched from before its start's under-way mark ends until its watch ends (R2's O3): gm team says
// "starting" all the way through on a desk whose recorded pane fails the kernel's look, then "gone" once its watch
// cleaned it up, and nothing stays marked.
func TestAHireIsWatchedFromItsStartUntilItsWatchEnds(t *testing.T) {
	d, r, _, token := gmHireDeck(t)
	d.stopWatchers()
	pid, end := deskAgent(t)
	d.mu.Lock()
	d.engine.Tmux = paneRunning(r.o.Tmux, pid)
	o := d.engine
	o.Worktrees = d.worktreesFolder(o.Worktrees)
	d.mu.Unlock()
	hire, err := runManagedHire(r.request("janitor"), o)
	if err != nil {
		t.Fatal(err)
	}
	end() // its recorded pane is gone: only its watch says it's still the core's
	says := func(when, state, live string) {
		t.Helper()
		if row := teamRowOf(t, d, token, hire.ID); row["state"] != state || row["liveState"] != live {
			t.Errorf("%s: state %v, liveState %v, want %s and %s", when, row["state"], row["liveState"], state, live)
		}
	}
	says("made, before its watch runs", "starting", "starting")
	now, looked := time.Unix(1000, 0), false
	o.Now, o.HeardFrom = func() time.Time { return now }, func(Hire) bool { return false }
	o.Pause = func(p time.Duration) {
		if now = now.Add(p); !looked {
			looked = true
			says("while it's watched", "starting", "starting")
		}
	}
	watchManagedHire(hire, 0, o)
	says("once its watch cleaned it up", "failed", "gone")
	if !looked || hireWatched(hire.ID) {
		t.Errorf("looked while watched: %v; still marked watched: %v", looked, hireWatched(hire.ID))
	}
}
