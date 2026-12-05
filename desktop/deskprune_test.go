//go:build !windows

package desktop

import (
	"bytes"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// FXDESKPRUNE: the 10-second round dropped a live desk the first time its tmux exited with a status, for any reason (a
// failed connect under heavy swap). Now a pane is gone at two looks in a row, a desk's start pane only once its own
// agent has ended too, the guard's refusals are no answer about a pane, and each drop is logged with what tmux said.
// R1: a sandboxed desk's row is found as tmuxFor finds it, the agent speaks only for its start pane, and a guard's
// refusal leaves it to that agent. R2: Hand back's and a restart's rows keep the pane their start made. R3: a restart
// clears an earlier mark, and a failed one keeps the earlier pane.

// The sockets a rig's sessions are on.
const (
	ownersTmux    = "an owner's tmux"
	olderDesk     = "an older desk's socket"
	sandboxedDesk = "a sandboxed desk's socket"
)

// deskKinds are the sockets a desk's own tmux is on: every desk row runs on both.
var deskKinds = []string{olderDesk, sandboxedDesk}

// deskServer is the server pid a sandboxed rig's row records: its guard is told it.
const deskServer = 5151

// pruneRig is a deck whose rounds are stopped, with session s-N on the Nth pane given, all on socket, and a stand-in
// tmux that answers each look with the status in its file: 0 shows the pane asked for, any other is said on stderr
// and exited with. guards has the guard each look was told, one per line.
type pruneRig struct {
	d      *Deck
	status string
	guards string
	socket string
}

// newPruneRig is the rig on socket kind; on a desk's, its row records desk's pane pid, its start and its pane id.
func newPruneRig(t *testing.T, kind string, desk *Hire, panes ...string) *pruneRig {
	t.Helper()
	if len(panes) == 0 {
		panes = []string{"%1"}
	}
	r := &pruneRig{}
	d := newTestDeckAfter(t, func() {
		parent := deskSockets(t)
		bin := t.TempDir()
		program := filepath.Join(bin, "tmux")
		r.status, r.guards = filepath.Join(bin, "status"), filepath.Join(bin, "guards")
		script := "#!/bin/sh\necho \"$" + tmuxGuardVariable + "\" >> '" + r.guards + "'\n" +
			"p=; while [ $# -gt 0 ]; do [ \"$1\" = -t ] && p=$2; shift; done\n" +
			"s=$(cat '" + r.status + "')\n[ \"$s\" = 0 ] && { echo \"$p\"; exit 0; }\n" +
			"echo 'no server running on the socket' >&2\necho 'a second line' >&2\nexit \"$s\"\n"
		if err := os.WriteFile(program, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		folder, err := os.MkdirTemp("", "dp")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(folder) })
		savedBundled, savedPath, savedFolder := bundledTmux, tmuxPath, hireSocketFolder
		t.Cleanup(func() { bundledTmux, tmuxPath, hireSocketFolder = savedBundled, savedPath, savedFolder })
		bundledTmux = func() string { return program }
		tmuxPath = func() string { return program }
		hireSocketFolder = func() string { return physical(folder) }
		switch kind {
		case ownersTmux:
			r.socket = filepath.Join(physical(folder), "default")
		case olderDesk:
			r.socket = filepath.Join(physical(folder), hireSocketPrefix+"cd34")
		case sandboxedDesk:
			r.socket = filepath.Join(parent, "cd34", deskSocketFile)
			desk.TmuxServer = deskServer
		}
		if desk != nil {
			desk.ID, desk.Name, desk.State, desk.TmuxSocket, desk.TmuxProgram = "cd34", "Ada", "working", r.socket, program
			writeRegistryHires(t, *desk)
		}
	})
	stopDecksOf(t)
	r.d = d
	r.answer(t, "0")
	d.mu.Lock()
	for i, pane := range panes {
		d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "session_id": "s-" + strconv.Itoa(i+1), "cwd": t.TempDir()},
			Claude, "tmux:"+pane+"@"+r.socket, "", nowMillis())
	}
	d.mu.Unlock()
	return r
}

// answer makes the stand-in's next looks exit with status.
func (r *pruneRig) answer(t *testing.T, status string) {
	t.Helper()
	if err := os.WriteFile(r.status, []byte(status), 0o600); err != nil {
		t.Fatal(err)
	}
}

// look is one prune round, with the stand-in exiting status, and whether s-1 is still there after it.
func (r *pruneRig) look(t *testing.T, status string) bool {
	t.Helper()
	r.answer(t, status)
	r.d.pruneClosedTabs()
	return r.has("s-1")
}

// has is whether session id is still there.
func (r *pruneRig) has(id string) bool {
	r.d.mu.Lock()
	defer r.d.mu.Unlock()
	return r.d.sessions.Get(id) != nil
}

// toldTheDesksServer fails the test unless every look the stand-in got was told the server the row records, on a
// sandboxed desk's socket: its guard was really set.
func (r *pruneRig) toldTheDesksServer(t *testing.T, kind string) {
	t.Helper()
	if kind != sandboxedDesk {
		return
	}
	told, _ := os.ReadFile(r.guards)
	lines := strings.Fields(string(told))
	if len(lines) == 0 {
		t.Fatal("tmux was never asked")
	}
	for _, line := range lines {
		if line != strconv.Itoa(deskServer) {
			t.Fatalf("a look was told guard %q, not the desk's server %d", line, deskServer)
		}
	}
}

// runningDesk is a desk whose recorded start pane %1 runs this test's own process, started when the kernel says.
func runningDesk() *Hire {
	self := os.Getpid()
	return &Hire{TmuxPane: self, TmuxPaneStarted: processStartedAt(self), TmuxPaneID: "%1"}
}

func TestATmuxThatFailsOnceDropsNothing(t *testing.T) {
	r := newPruneRig(t, ownersTmux, nil)
	if !r.look(t, "1") {
		t.Fatal("dropped at the first failed look")
	}
	if !r.look(t, "0") || !r.look(t, "1") {
		t.Fatal("dropped though the pane was back between two failed looks")
	}
	if r.look(t, "1") {
		t.Error("kept though its tmux said twice in a row that the pane is gone")
	}
}

func TestADeskWhoseAgentStillRunsKeepsItsSessionThoughItsTmuxSaysNo(t *testing.T) {
	for _, kind := range deskKinds {
		t.Run(kind, func(t *testing.T) {
			r := newPruneRig(t, kind, runningDesk())
			for i := range 3 {
				if !r.look(t, "1") {
					t.Fatalf("dropped at look %d though the desk's own agent still runs", i+1)
				}
			}
			r.toldTheDesksServer(t, kind)
		})
	}
}

// endedDesks are desks whose start pane %1 no longer runs what their start made, and what the kernel says of a pid's
// start for each (nil: the real one).
func endedDesks(t *testing.T) []struct {
	name      string
	desk      Hire
	startedAt func(int) int64
} {
	ended := exec.Command("/usr/bin/true")
	if err := ended.Run(); err != nil {
		t.Fatal(err)
	}
	self := os.Getpid()
	started := processStartedAt(self)
	return []struct {
		name      string
		desk      Hire
		startedAt func(int) int64
	}{
		{name: "its pane's process gone", desk: Hire{TmuxPane: ended.Process.Pid, TmuxPaneStarted: started, TmuxPaneID: "%1"},
			startedAt: func(int) int64 { return started }},
		{name: "its pid another process's now", desk: Hire{TmuxPane: self, TmuxPaneStarted: started + 1, TmuxPaneID: "%1"}},
		{name: "no start recorded, none read here", desk: Hire{TmuxPane: self, TmuxPaneID: "%1"}, startedAt: func(int) int64 { return 0 }},
	}
}

func TestADeskWhoseAgentEndedIsDroppedAtTheSecondLook(t *testing.T) {
	for _, kind := range deskKinds {
		for _, c := range endedDesks(t) {
			t.Run(kind+"/"+c.name, func(t *testing.T) {
				r := newPruneRig(t, kind, &c.desk)
				if c.startedAt != nil {
					saved := paneStartedAt
					t.Cleanup(func() { paneStartedAt = saved })
					paneStartedAt = c.startedAt
				}
				if !r.look(t, "1") {
					t.Fatal("dropped at the first look")
				}
				if r.look(t, "1") {
					t.Error("kept at the second look though its agent's process isn't the one its start made")
				}
				r.toldTheDesksServer(t, kind)
			})
		}
	}
}

func TestTheTmuxGuardsRefusalIsNoAnswerAboutAPane(t *testing.T) {
	for _, status := range []string{"97", "98"} {
		t.Run(status, func(t *testing.T) {
			r := newPruneRig(t, ownersTmux, nil)
			for i := range 3 {
				if !r.look(t, status) {
					t.Fatalf("dropped at look %d on the guard's exit %s", i+1, status)
				}
			}
		})
	}
}

// R1 O2: on a desk's start pane, a guard's refusal is "tmux can't say", and the desk's agent decides.
func TestADesksGuardRefusalLeavesItToItsAgent(t *testing.T) {
	for _, kind := range deskKinds {
		for _, status := range []string{"97", "98"} {
			t.Run(kind+"/"+status+"/its agent runs", func(t *testing.T) {
				r := newPruneRig(t, kind, runningDesk())
				for i := range 3 {
					if !r.look(t, status) {
						t.Fatalf("dropped at look %d though its agent runs", i+1)
					}
				}
				r.toldTheDesksServer(t, kind)
			})
			t.Run(kind+"/"+status+"/its agent gone", func(t *testing.T) {
				desk := runningDesk()
				desk.TmuxPaneStarted++
				r := newPruneRig(t, kind, desk)
				var logged bytes.Buffer
				log.SetOutput(&logged)
				t.Cleanup(func() { log.SetOutput(os.Stderr) })
				if !r.look(t, status) {
					t.Fatal("dropped at the first look")
				}
				if r.look(t, status) {
					t.Fatal("kept at the second look though its agent has ended")
				}
				if !strings.Contains(logged.String(), "tmux's guard refused, exit "+status) {
					t.Errorf("logged %q", logged.String())
				}
				r.toldTheDesksServer(t, kind)
			})
		}
	}
}

// R1 N1: the desk's agent speaks for its start pane alone; another pane on its socket goes as any pane does.
func TestAnotherPaneOnADesksSocketIsDroppedWhileItsAgentRuns(t *testing.T) {
	for _, kind := range deskKinds {
		t.Run(kind, func(t *testing.T) {
			r := newPruneRig(t, kind, runningDesk(), "%1", "%2")
			r.look(t, "1")
			if !r.has("s-1") || !r.has("s-2") {
				t.Fatal("dropped at the first look")
			}
			r.look(t, "1")
			if !r.has("s-1") {
				t.Error("the desk's start pane was dropped though its agent runs")
			}
			if r.has("s-2") {
				t.Error("a closed second pane was kept for the desk's agent")
			}
			r.toldTheDesksServer(t, kind)
		})
		// A guard's refusal on it is "can't say", with nothing to tell by: kept.
		t.Run(kind+"/its guard refuses", func(t *testing.T) {
			r := newPruneRig(t, kind, runningDesk(), "%1", "%2")
			for range 3 {
				r.look(t, "98")
			}
			if !r.has("s-1") || !r.has("s-2") {
				t.Error("dropped on its guard's refusals")
			}
			r.toldTheDesksServer(t, kind)
		})
	}
}

// R1 N1: a desk started before rows recorded its pane. A sandboxed desk's server is new at its start, so its start
// pane is %0; an older desk's can't be told, and goes at two looks.
func TestADeskWhoseStartPaneWasntRecordedIsAskedOnlyWhereItsKnown(t *testing.T) {
	for _, kind := range deskKinds {
		t.Run(kind, func(t *testing.T) {
			desk := runningDesk()
			desk.TmuxPaneID = ""
			r := newPruneRig(t, kind, desk, "%0", "%2")
			r.look(t, "1")
			r.look(t, "1")
			if r.has("s-1") != (kind == sandboxedDesk) {
				t.Errorf("its first pane kept: %v", r.has("s-1"))
			}
			if r.has("s-2") {
				t.Error("a closed second pane was kept for the desk's agent")
			}
			r.toldTheDesksServer(t, kind)
		})
	}
}

func TestADroppedPaneIsLoggedWithWhatItsTmuxSaid(t *testing.T) {
	r := newPruneRig(t, ownersTmux, nil)
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	r.look(t, "1")
	if logged.Len() != 0 {
		t.Fatalf("logged at the first look: %q", logged.String())
	}
	if r.look(t, "3") {
		t.Fatal("kept")
	}
	lines := strings.Split(strings.TrimSpace(logged.String()), "\n")
	if len(lines) != 1 || !strings.Contains(lines[0], "%1 on "+r.socket) || !strings.Contains(lines[0], "tmux exited 3") ||
		!strings.Contains(lines[0], "no server running on the socket") || strings.Contains(lines[0], "a second line") {
		t.Errorf("logged %q", logged.String())
	}
}

// R1 N1: a desk's start, and Hand back's resume, record the pane they made beside its process.
func TestADesksStartRecordsItsPaneBesideItsProcess(t *testing.T) {
	t.Run("start", func(t *testing.T) {
		r := newEngineRig(t)
		if _, err := runManagedHire(r.request("janitor"), r.o); err != nil {
			t.Fatal(err)
		}
		if got := registered(t); len(got) != 1 || got[0].TmuxPane != 4242 || got[0].TmuxPaneID != "%1" {
			t.Fatalf("rows %+v", got)
		}
	})
	t.Run("Hand back", func(t *testing.T) {
		d, r, _, _ := sandboxedForHandBack(t)
		row := registered(t)[0]
		windowShows(r, pane(t, "idle-empty"), true)
		d.engine.Tmux = r.o.Tmux
		if err := d.t3StopInTmux(row); err != nil {
			t.Fatal(err)
		}
		handBackSession(t, row, "")
		if resumed, err := d.t3ResumeInTmux(row, t3TakeOverSession, nil); err != nil || resumed.PaneID != "%1" {
			t.Fatalf("%+v %v", resumed, err)
		}
	})
	// R2 N1: what Hand back's resume says goes into the row Hand back saves, not the earlier start's.
	t.Run("Hand back's row", func(t *testing.T) {
		k := newT3TakeOverRig(t)
		k.hire.TmuxPane, k.hire.TmuxPaneStarted, k.hire.TmuxPaneID = 4242, 1, "%7" // the earlier start's
		k.hire.StartDatabase = startDatabaseOpen                                   // so is what it did with the databases
		h := k.takenOver()
		self := os.Getpid()
		ways := k.ways()
		ways.Resume = func(Hire, string) (t3Resumed, error) {
			return t3Resumed{Socket: k.hire.TmuxSocket, Pane: self, PaneStarted: processStartedAt(self), PaneID: "%0",
				Sandboxed: true, Database: startDatabaseShut}, nil
		}
		if _, err := t3HandBack(h, ways); err != nil {
			t.Fatal(err)
		}
		if s := k.saved; s.TmuxPane != self || s.TmuxPaneStarted != processStartedAt(self) || s.TmuxPaneID != "%0" ||
			s.StartDatabase != startDatabaseShut {
			t.Errorf("the row after Hand back: pane %d started %d id %q, the databases %q", s.TmuxPane, s.TmuxPaneStarted,
				s.TmuxPaneID, s.StartDatabase)
		}
	})
}

// R2 O1: Restart in the sandbox records the pane its restart made. A restarted desk whose new pane runs another pid
// than the earlier start's keeps its agent check (deskPaneRuns finds that pane) and isn't marked unguarded.
func TestARestartInTheSandboxRecordsItsNewPane(t *testing.T) {
	d, _, old, _ := oldDeskRig(t)
	freshGitPlants(t)
	self := os.Getpid()
	if old.TmuxPane != 4242 || old.TmuxPaneID != "%1" || self == 4242 {
		t.Fatalf("the earlier start: pane %d id %q; this test runs as %d", old.TmuxPane, old.TmuxPaneID, self)
	}
	restartRunsAs(d, self)
	if status, answer := d.restartInSandbox(old.ID); status != http.StatusOK {
		t.Fatalf("%d %v", status, answer)
	}
	row := registered(t)[0]
	if !row.Sandboxed || row.TmuxPane != self || row.TmuxPaneStarted == 0 || row.TmuxPaneStarted != processStartedAt(self) || row.TmuxPaneID != "%0" || row.Unguarded != "" {
		t.Errorf("the row after its restart: pane %d started %d id %q sandboxed %v unguarded %q", row.TmuxPane, row.TmuxPaneStarted, row.TmuxPaneID, row.Sandboxed, row.Unguarded)
	}
	if runs, known := deskPaneRuns(row.TmuxSocket, "%0"); !runs || !known {
		t.Errorf("its new pane: runs %v, known %v", runs, known)
	}
	// The prune round's respawn look, its tmux saying the restart's pane pid: nothing is marked.
	markRespawned(paneSays(self))
	if row = registered(t)[0]; row.Unguarded != "" {
		t.Errorf("a restarted desk was marked: %q", row.Unguarded)
	}
}

// R3 N1: a desk marked before its restart (as 1.26.0's restart marked some) loses the mark with its new pane, so a
// respawn of that new pane is marked again.
func TestARestartClearsAnEarlierMarkAndARespawnMarksItAgain(t *testing.T) {
	d, _, old, _ := oldDeskRig(t)
	freshGitPlants(t)
	self := os.Getpid()
	if err := updateRegistry(func(f *registryFile) {
		for i := range f.hires {
			if f.hires[i].ID == old.ID {
				f.hires[i].Unguarded = "marked before"
			}
		}
	}); err != nil || registered(t)[0].Unguarded != "marked before" {
		t.Fatalf("not marked: %v", err)
	}
	restartRunsAs(d, self)
	if status, answer := d.restartInSandbox(old.ID); status != http.StatusOK {
		t.Fatalf("%d %v", status, answer)
	}
	if row := registered(t)[0]; row.Unguarded != "" || row.TmuxPane != self {
		t.Errorf("after its restart: pane %d, unguarded %q", row.TmuxPane, row.Unguarded)
	}
	// Its tmux says another pid than the restart's: something restarted the pane, and the row says so.
	markRespawned(paneSays(4343))
	if row := registered(t)[0]; !strings.Contains(row.Unguarded, "pid 4343, not "+strconv.Itoa(self)) {
		t.Errorf("a respawn after the restart wasn't marked: %q", row.Unguarded)
	}
}

// restartRunsAs makes a restart's new server start its first pane %0 running pid (this test's own process, so it
// runs, with its start), not the rig's 4242 on %1.
func restartRunsAs(d *Deck, pid int) {
	starter := d.engine.Sandbox
	d.engine.Sandbox = func(s *deskSandbox) tmuxStarter {
		start := starter(s)
		return func(args []string) (string, int, error) {
			out, server, err := start(args)
			return strings.Replace(out, "%1 4242 ", "%0 "+strconv.Itoa(pid)+" ", 1), server, err
		}
	}
}

// paneSays is a tmux for markRespawned whose pane runs pid.
func paneSays(pid int) tmuxRunner {
	return func(args []string) (string, int, bool) {
		if slices.Contains(args, "display-message") && slices.Contains(args, "#{pane_pid}") {
			return strconv.Itoa(pid) + "\n", 0, true
		}
		return "", 0, true
	}
}

// R1 O1: a guard's refusal of has-session is "tmux couldn't say" wherever a desk's session is looked at. The start
// watch waits on to its 45 s, and takes a desk heard from as started.
func TestAGuardsRefusalAtTheStartWatchIsNoEnd(t *testing.T) {
	for _, status := range []int{tmuxGuardRefused, tmuxGuardPeer} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			r := newRecorder()
			h, _ := fakeHireTmux(t, r, 0)
			r.status = status
			c := &clock{at: time.Unix(1000, 0)}
			started, reason := waitForStart(h.alive, func() bool { return false }, hireStartWithin, 5*time.Second, c.now, c.pause)
			if started || reason != "no word from it in 45 seconds" || c.at != time.Unix(1045, 0) {
				t.Errorf("started %v %q at %v", started, reason, c.at.Unix())
			}
			if started, _ := waitForStart(h.alive, func() bool { return true }, hireStartWithin, time.Second, c.now, c.pause); !started {
				t.Error("a desk heard from was failed on its guard's refusal")
			}
		})
	}
}

// R1 O1: the fire refuses as for a tmux it can't reach, rather than reaping blind.
func TestAFireWhoseTmuxGuardRefusesChangesNothing(t *testing.T) {
	for _, status := range []int{tmuxGuardRefused, tmuxGuardPeer} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			_, r, hire := hiredForFire(t, "")
			engine := r.o.Tmux
			r.o.Tmux = func(args []string) (string, int, bool) {
				if args[2] == "has-session" {
					return "", status, true
				}
				return engine(args)
			}
			if _, err := fireEngineHire(hire, 0, r.o, false); err == nil || err.Error() != "Couldn't reach Janitor's tmux session, so nothing was changed." {
				t.Fatalf("err = %v", err)
			}
			if _, err := os.Stat(hire.Worktree.storedOnly()); err != nil || registered(t)[0].State != "starting" || !r.tmux.up || r.tmux.ran("kill-server") {
				t.Error("something changed")
			}
		})
	}
}
