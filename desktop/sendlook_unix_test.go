//go:build !windows

package desktop

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/guard"
)

// FXSENDLOOK's rows on a pane (sendlook_test.go says why). A send into a desk's start pane whose own process still
// runs, with something else in front, is refused with words, and the desk stays; one whose process has ended, or a
// pane that isn't a desk's, is dropped as before. And a desk started as the core starts one, from a native install's
// link, takes a text, a key and a dictation, in a real tmux pane.

// sendLookMark beside a program named for a version makes this test program, started as it, the stand-in Claude Code
// (sendLookStandIn): never any other program of that name.
const sendLookMark = "sendlook-standin"

// Files beside the stand-in: sendLookScreen makes it draw Claude Code's box, as the image rows' stand-in pane plays it
// (fakePaneState); sendLookFront, when it says a moment (sendLookFronts), has it put a shell job in front of itself
// then; sendLookKeepIn names the folder an image read keeps its copy in, as 2.1.332 does.
const (
	sendLookScreen = "sendlook-screen"
	sendLookFront  = "front"
	sendLookKeepIn = "keepin"
)

// The moments the stand-in puts a job in front of itself (sendLookFront): at once, its screen then the job's
// ("gone", as less draws its own) or still its box ("drawn", a screen not yet redrawn); once an image read begins,
// the job's screen ("reading"); or once a read has attached, its box still showing the placeholders ("attached").
const (
	frontGone     = "gone"
	frontDrawn    = "drawn"
	frontReading  = "reading"
	frontAttached = "attached"
)

func init() {
	if len(os.Args) == 0 || !claudeVersionWord.MatchString(filepath.Base(os.Args[0])) {
		return
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(os.Args[0]), sendLookMark)); err == nil {
		os.Exit(sendLookStandIn(filepath.Dir(os.Args[0])))
	}
}

// sendLookPane is the stand-in Claude Code's own state: the box as the image rows' stand-in plays it, whether a job is
// in front of it, and what it last drew.
type sendLookPane struct {
	folder string
	mu     sync.Mutex
	state  fakePaneState
	screen bool
	front  bool
	ended  bool // the job in front has ended
	gone   bool
	drawn  string
	input  string
	paste  *strings.Builder
}

// sendLookStandIn is the stand-in Claude Code a desk's pane runs: its terminal raw, with the bracketed paste asked for
// as Claude Code asks it, and every byte it is given written to heard beside it, as it is. With sendLookScreen beside
// it, it draws Claude Code's box and plays a paste and a Return as the image rows' stand-in pane does (pane.json
// beside it says how it went). At the moment sendLookFront names, a shell job goes in front of it, a cat that writes
// every byte it is given to front-heard: whatever the desk's terminal gets then is that job's, never the agent's.
func sendLookStandIn(folder string) int {
	stty := exec.Command("stty", "raw", "-echo")
	stty.Stdin = os.Stdin
	if stty.Run() != nil {
		return 1
	}
	// Behind a job, its reads and writes of its terminal neither stop it nor end it.
	signal.Ignore(syscall.SIGTTIN, syscall.SIGTTOU)
	_, _ = os.Stdout.WriteString("\x1b[?2004hthe stand-in is up\r\n")
	heard, err := os.OpenFile(filepath.Join(folder, "heard"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return 1
	}
	keepIn, _ := os.ReadFile(filepath.Join(folder, sendLookKeepIn))
	p := &sendLookPane{folder: folder, screen: fileExists(filepath.Join(folder, sendLookScreen)),
		state: fakePaneState{Bracketed: true, Takes: "attach", ReadFor: 3, KeepIn: string(keepIn)}}
	p.mu.Lock()
	p.tick()
	p.mu.Unlock()
	if os.WriteFile(filepath.Join(folder, "ready"), nil, 0o600) != nil {
		return 1
	}
	go func() {
		for range time.Tick(40 * time.Millisecond) {
			p.mu.Lock()
			p.tick()
			p.mu.Unlock()
		}
	}()
	buffer := make([]byte, 4096)
	for {
		n, err := os.Stdin.Read(buffer)
		if n > 0 {
			_, _ = heard.Write(buffer[:n])
			p.mu.Lock()
			p.took(string(buffer[:n]))
			p.mu.Unlock()
		}
		if err != nil {
			// Behind a live job, a read fails at once (EIO) until that job ends: its terminal isn't the stand-in's to read
			// then. Anything else (its terminal hung up: EOF; a read failing with nothing in front) ends it, so it
			// never outlives its pane (RT126SENDLOOKR1 O2). Its tmux server's end hangs up the job too.
			p.mu.Lock()
			behind := p.front && !p.ended
			p.mu.Unlock()
			if errors.Is(err, io.EOF) || !behind {
				return 0
			}
			time.Sleep(40 * time.Millisecond)
		}
	}
}

// took plays what the terminal gave: a bracketed paste is pasted, a Return is Return, anything else is left out. The
// next look (tick) draws it.
func (p *sendLookPane) took(text string) {
	const begin, end = "\x1b[200~", "\x1b[201~"
	p.input += text
	for p.input != "" {
		if p.paste != nil {
			i := strings.Index(p.input, end)
			if i < 0 {
				return
			}
			p.paste.WriteString(p.input[:i])
			p.input = p.input[i+len(end):]
			pasted := strings.ReplaceAll(p.paste.String(), "\r", "\n")
			p.paste = nil
			p.state.paste(pasted)
			continue
		}
		switch {
		case strings.HasPrefix(p.input, begin):
			p.paste, p.input = &strings.Builder{}, p.input[len(begin):]
		case strings.HasPrefix(begin, p.input):
			return // the paste's start, cut in two
		case p.input[0] == '\r':
			p.state.enter()
			p.input = p.input[1:]
		default:
			p.input = p.input[1:]
		}
	}
}

// tick is one look at its own screen, as the image rows' stand-in has one per capture: a read moves on, and a job goes
// in front at its moment.
func (p *sendLookPane) tick() {
	moment, _ := os.ReadFile(filepath.Join(p.folder, sendLookFront))
	reading := p.state.Reading != nil
	screen := p.state.screen()
	if !p.front {
		switch m := string(moment); {
		case m == frontGone, m == frontReading && p.state.Reading != nil:
			p.gone = true
			p.inFront()
		case m == frontDrawn, m == frontAttached && reading && p.state.Reading == nil:
			p.inFront()
		}
	}
	p.draw(screen)
}

// draw puts screen on the terminal in one write, line over line, never a cleared screen between; less's own screen
// once a job that draws one is in front. pane.json says the box's state.
func (p *sendLookPane) draw(screen string) {
	if p.gone {
		screen = "README.md\n\nA notes file, read with less.\n(END)\n"
	}
	if p.screen && screen != p.drawn {
		p.drawn = screen
		var out strings.Builder
		out.WriteString("\x1b[H")
		for _, line := range strings.Split(strings.TrimSuffix(screen, "\n"), "\n") {
			out.WriteString(line + "\x1b[K\r\n")
		}
		out.WriteString("\x1b[J")
		_, _ = os.Stdout.WriteString(out.String())
	}
	data, _ := json.Marshal(p.state)
	if os.WriteFile(filepath.Join(p.folder, "pane.json.new"), data, 0o600) == nil {
		_ = os.Rename(filepath.Join(p.folder, "pane.json.new"), filepath.Join(p.folder, "pane.json"))
	}
}

// inFront puts a shell job in front of the stand-in on its terminal: its own process group, the terminal's foreground
// one, a cat under the shell keeping every byte the terminal gives in front-heard.
func (p *sendLookPane) inFront() {
	job := exec.Command("/bin/sh", "-c", "cat > "+shellQuoted(filepath.Join(p.folder, "front-heard"))+"; :")
	job.Stdin, job.Stdout, job.Stderr = os.Stdin, os.Stdout, os.Stderr
	job.SysProcAttr = &syscall.SysProcAttr{Setpgid: true, Foreground: true, Ctty: 0}
	if job.Start() == nil {
		p.front = true
		_ = os.WriteFile(filepath.Join(p.folder, "front-ready"), []byte(strconv.Itoa(job.Process.Pid)), 0o600)
		go func() {
			_ = job.Wait()
			p.mu.Lock()
			p.ended = true
			p.mu.Unlock()
		}()
	}
}

// The ways in a send goes to a desk: the office's words, and a key.
var sendLookWays = []struct {
	name string
	send func(d *Deck, id string) (int, string)
}{
	{"the office's text", func(d *Deck, id string) (int, string) { return d.TypeWindowText("fix the login bug", id, nil) }},
	{"a key", func(d *Deck, id string) (int, string) { return d.Perform("down", id, url.Values{}) }},
	{"Return", func(d *Deck, id string) (int, string) { return d.Perform("accept", id, url.Values{}) }},
}

// paneDeskDeck is a deck whose rounds are stopped, with session p1 on pane %1 of a desk's socket (an older desk's:
// smolcorp-cd34 in the hires' socket folder), and the stand-in tmux and ps of fakePane showing running there. With a
// desk, its row is in the registry, as its start wrote it.
func paneDeskDeck(t *testing.T, desk *Hire, running string) (d *Deck, typed func() string) {
	t.Helper()
	_, typed = fakePane(t, running)
	program, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal(err)
	}
	socket := ""
	d = newTestDeckAfter(t, func() {
		folder, err := os.MkdirTemp("", "sl")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(folder) })
		savedBundled, savedPath, savedFolder := bundledTmux, tmuxPath, hireSocketFolder
		t.Cleanup(func() { bundledTmux, tmuxPath, hireSocketFolder = savedBundled, savedPath, savedFolder })
		bundledTmux = func() string { return program }
		tmuxPath = func() string { return program }
		hireSocketFolder = func() string { return physical(folder) }
		socket = filepath.Join(physical(folder), hireSocketPrefix+"cd34")
		if desk != nil {
			desk.ID, desk.Name, desk.State, desk.TmuxSocket, desk.TmuxProgram = "cd34", "Ada", "working", socket, program
			writeRegistryHires(t, *desk)
		}
	})
	stopDecksOf(t)
	d.mu.Lock()
	d.sessions.Apply(map[string]any{"hook_event_name": "SessionStart", "source": "startup", "session_id": "p1", "cwd": "/work/api"},
		Claude, "tmux:%1@"+socket, "", nowMillis())
	d.mu.Unlock()
	return d, typed
}

// hasSession is whether session id is still on its desk.
func hasSession(d *Deck, id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.sessions.Get(id) != nil
}

// sentInto says whether anything was typed or pressed into the stand-in's pane: tmux's own looks aren't.
func sentInto(typed string) bool {
	return strings.Contains(typed, "send-keys") || strings.Contains(typed, "paste-buffer") || strings.Contains(typed, "load-buffer")
}

// A desk's start pane whose own process still runs, with Claude Code not seen in front of it: the send is refused
// with words, nothing is typed or pressed, and the desk stays. Its own process not taken for Claude Code, or another
// job in front of it.
func TestASendIntoADeskWhoseStartPaneStillRunsIsRefusedAndKeepsIt(t *testing.T) {
	for _, shows := range []string{
		"/Users/ada/tools/2.1.332 --settings=/s/x.json -- go\n",
		"/Users/ada/.local/share/claude/versions/2.1.332 --settings=/s/x.json -- go\nless README.md\n",
	} {
		for _, way := range sendLookWays {
			t.Run(way.name+"/"+strings.Fields(shows)[0], func(t *testing.T) {
				d, typed := paneDeskDeck(t, runningDesk(), shows)
				if status, message := way.send(d, "p1"); status != http.StatusConflict || message != deskNotInFront {
					t.Errorf("%d %q, want %d %q", status, message, http.StatusConflict, deskNotInFront)
				}
				if !hasSession(d, "p1") {
					t.Error("a send dropped a desk whose start pane's own process still runs")
				}
				if sentInto(typed()) {
					t.Errorf("something went into the pane: %q", typed())
				}
			})
		}
	}
}

// A desk's start pane whose own process has ended (or whose pid is another's now, or whose start can't be read): as
// before, the send drops it, « That agent has ended. », and nothing goes to the shell left there.
func TestASendIntoADeskWhoseStartPaneEndedDropsItAsBefore(t *testing.T) {
	for _, c := range endedDesks(t) {
		for _, way := range sendLookWays {
			t.Run(c.name+"/"+way.name, func(t *testing.T) {
				d, typed := paneDeskDeck(t, &c.desk, "bash\n")
				if c.startedAt != nil {
					saved := paneStartedAt
					t.Cleanup(func() { paneStartedAt = saved })
					paneStartedAt = c.startedAt
				}
				if status, message := way.send(d, "p1"); status != http.StatusGone || message != "That agent has ended." {
					t.Errorf("%d %q", status, message)
				}
				if hasSession(d, "p1") {
					t.Error("kept, though its desk's process has ended")
				}
				if sentInto(typed()) {
					t.Errorf("something went to the shell: %q", typed())
				}
			})
		}
	}
}

// A pane that isn't a desk's start pane (no row on its socket, another pane of the desk's, or a session in your own
// tmux) is dropped as before, with a shell in front, or a program merely named for a version.
func TestASendIntoAPaneThatIsntADesksStartPaneDropsItAsBefore(t *testing.T) {
	otherPane := runningDesk()
	otherPane.TmuxPaneID = "%7"
	for _, c := range []struct {
		name string
		desk *Hire
	}{{"no row", nil}, {"another pane on the desk's socket", otherPane}} {
		for _, shows := range []string{"bash\n", "/opt/tools/2.1.332\n", "/tmp/x/versions/2.1.332\n"} {
			for _, way := range sendLookWays {
				t.Run(c.name+"/"+strings.TrimSpace(shows)+"/"+way.name, func(t *testing.T) {
					var desk *Hire
					if c.desk != nil {
						copied := *c.desk
						desk = &copied
					}
					d, typed := paneDeskDeck(t, desk, shows)
					if status, message := way.send(d, "p1"); status != http.StatusGone || message != "That agent has ended." {
						t.Errorf("%d %q", status, message)
					}
					if hasSession(d, "p1") || sentInto(typed()) {
						t.Errorf("kept %v, sent %q", hasSession(d, "p1"), typed())
					}
				})
			}
		}
	}
	// Your own tmux, a shell in front: the office's text as the keys are (TestKeysGoToAPaneOnlyWhileItsAgentRunsThere).
	_, typed := fakePane(t, "bash\n")
	d := paneDeck(t)
	if status, message := d.TypeWindowText("fix the login bug", "p1", nil); status != http.StatusGone || message != "That agent has ended." {
		t.Errorf("your own tmux: %d %q", status, message)
	}
	if hasSession(d, "p1") || sentInto(typed()) {
		t.Errorf("your own tmux: kept %v, sent %q", hasSession(d, "p1"), typed())
	}
}

// A native install's Claude Code in front is the agent, on any pane: its keys go, and it stays, with no desk's row to
// say so.
func TestANativeInstallsClaudeCodeTakesItsKeysOnAnyPane(t *testing.T) {
	for _, shows := range []string{
		"/Users/ada/.local/share/claude/versions/2.1.332 --settings=/s/x.json -- go\n",
		"-zsh\n/home/ada/.local/share/claude/versions/2.1.4 --resume\n",
	} {
		d, typed := paneDeskDeck(t, nil, shows)
		if status, message := d.Perform("down", "p1", url.Values{}); status != http.StatusNoContent || !strings.Contains(typed(), "Down") {
			t.Errorf("%q: %d %q, typed %q", shows, status, message, typed())
		}
		if !hasSession(d, "p1") {
			t.Errorf("%q: a live Claude Code was taken as ended", shows)
		}
	}
}

// sendLookDesk is a desk started as the core starts one, in a real tmux server of its own: its ticket, then
// `smolcorp desk-start` (this test program) exec'ing the program deskProgram found, in the pane tmux made. Its row is
// in the registry as its start wrote it, and its session, idle, is on the deck, under the stand-in Mac app, which can
// dictate (unless noMac).
type sendLookDesk struct {
	d      *Deck
	mac    *macStandIn
	tab    string
	tmux   string
	socket string
	// program is what the desk's pane runs: what deskProgram found.
	program string
	// session is its session's id.
	session string
}

// sendLookDeskOptions are how a row's desk starts: find is deskProgram as the row has it; start is the hire's start,
// given the support folder; env sets the row's environment for the desk, given its home, before anything starts.
type sendLookDeskOptions struct {
	find  func() (string, error)
	start func(support string) hireStart
	env   func(home string)
	home  string
	// ready is whether the pane's agent is up, from what it shows.
	ready func(screen string) bool
	// id is the desk's hire id ("sl-real" when ""), session and cwd its session's id and folder ("claude-1" and home).
	id, session, cwd string
	// noMac is the core alone, with no stand-in Mac app, as the image drop's rows run (imagePaneDesk).
	noMac bool
	// sandboxed shapes the desk's socket as a sandboxed desk's (<deskSocketParent>/<id>/s), its row saying so with its
	// server, its program the resolved tmux (a sandboxed desk's tmux is never a link: recordedDeskTmux). tmux runs the
	// program itself: a sandboxed desk's start goes through the sandbox's start-only runner, which isn't here
	// (hiretmux.go:487-489), and deskPaneRuns reads only the socket's name and the row (hiretmux.go:596-612).
	sandboxed bool
	// before runs before the desk starts, once the support folder is set: the image drop's profile, say.
	before func(support string)
	// row changes the desk's row as its start wrote it, before it is put in the registry.
	row func(*Hire)
}

func startSendLookDesk(t *testing.T, o sendLookDeskOptions) *sendLookDesk {
	t.Helper()
	id, session, cwd := cmp.Or(o.id, "sl-real"), cmp.Or(o.session, "claude-1"), cmp.Or(o.cwd, o.home)
	tmux := needTmux(t)
	r := &sendLookDesk{tmux: tmux, session: session}
	if !o.noMac {
		r.mac = withMac(t)
		r.mac.facts.Dictation.Available, r.mac.facts.Dictation.Allowed = true, true
	}
	r.d = newTestDeckAfter(t, func() {
		// Short: a socket's path has a length limit. The system's temporary folder, never /tmp itself.
		support, err := os.MkdirTemp("", "sls")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { removeSendLookSupport(t, support) })
		supportDir = support
		sockets, err := os.MkdirTemp("", "slt")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(sockets) })
		noLoginShell(t)
		savedFolder, savedTmux, savedProgram, savedParent := hireSocketFolder, tmuxPath, deskProgram, deskSocketParent
		t.Cleanup(func() {
			hireSocketFolder, tmuxPath, deskProgram, deskSocketParent = savedFolder, savedTmux, savedProgram, savedParent
		})
		hireSocketFolder, tmuxPath = func() string { return physical(sockets) }, func() string { return tmux }
		parent := filepath.Join(physical(sockets), "p")
		deskSocketParent = func() string { return parent }
		t.Setenv(deskHelperVariable, "1")
		if o.before != nil {
			o.before(support)
		}
		if o.env != nil {
			o.env(o.home)
		}
		var found error
		if r.program, found = o.find(); found != nil || r.program == "" {
			t.Fatalf("deskProgram: %q %v", r.program, found)
		}
		deskProgram = func(string) (string, error) { return o.find() }
		// Its tmux as a row records it, a regular file (recordableTmux): never a link, which the core won't run for it.
		recorded, err := filepath.EvalSymlinks(tmux)
		if err != nil {
			t.Fatal(err)
		}
		row := Hire{ID: id, Name: "Ada", State: "working", TmuxProgram: recorded}
		var pane string
		var started int
		if o.sandboxed {
			pane, started = r.startSandboxShaped(t, id, o.home, &row)
		} else {
			pane, started = r.startAsTheCore(t, id, o.home, o.start(support))
		}
		r.tab = "tmux:" + pane + "@" + r.socket
		for deadline := time.Now().Add(90 * time.Second); !o.ready(r.screen()); time.Sleep(100 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("the desk's agent isn't up; the pane:\n%s", r.screen())
			}
		}
		row.TmuxSocket, row.TmuxPane, row.TmuxPaneStarted, row.TmuxPaneID = r.socket, started, processStartedAt(started), pane
		if o.row != nil {
			o.row(&row)
		}
		writeRegistryHires(t, row)
	})
	d := r.d
	if r.mac != nil {
		d.macFactsNow()
	}
	d.mu.Lock()
	d.config.DictationEnabled, d.config.DictationForClaude = true, true
	d.sessions.Apply(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": session, "cwd": cwd}, Claude, r.tab, "", 100)
	d.sessions.Apply(map[string]any{"hook_event_name": "Stop", "session_id": session, "cwd": cwd}, Claude, r.tab, "", 101)
	if r.mac != nil {
		d.mac.abilities, d.mac.abilitiesFor = map[string]tabAbilities{r.tab: {Keys: true, Text: true, Fire: true}}, r.tab
	}
	d.mu.Unlock()
	return r
}

// removeSendLookSupport removes a row's support folder once its deck has stopped, as isolate's is: a hire's listing
// still under way is waited for, and the photos folder, which a staged image leaves unlisted (0300: photo.go), is
// listed again, with every other folder in it made the owner's to change first. A folder still there is the row's
// failure: none is ever left in TMPDIR (RT126SENDLOOKR2 B1).
func removeSendLookSupport(t *testing.T, support string) {
	t.Helper()
	claudeWorkers.Wait()
	_ = unlistPhotos(filepath.Join(support, photosFolder), false)
	_ = filepath.WalkDir(support, func(path string, entry os.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			_ = os.Chmod(path, 0o700)
		}
		return nil
	})
	if err := os.RemoveAll(support); err != nil || fileExists(support) {
		t.Errorf("the row's support folder %s is left: %v", support, err)
	}
}

// startAsTheCore starts desk id as the core does: its ticket, tmux's pane running `smolcorp desk-start` (this test
// program), which execs the program deskProgram finds. Its pane, and the pid its start made.
func (r *sendLookDesk) startAsTheCore(t *testing.T, id, home string, start hireStart) (pane string, started int) {
	t.Helper()
	helper, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := newHireTmux(id, 0, nil)
	if h == nil {
		t.Fatal("no hire tmux")
	}
	r.socket = h.socket
	plan, err := start.plan()
	if err != nil {
		t.Fatal(err)
	}
	command, err := deskStarts.issue(helper, id, h, plan, func() string { return sendLookKey })
	if err != nil {
		t.Fatal(err)
	}
	if pane, _, started, err = h.start(home, command); err != nil {
		t.Fatal("tmux didn't start the desk")
	}
	deskStarts.pin(id, started)
	r.endsWithTheRow(t)
	return pane, started
}

// startSandboxShaped starts desk id's program in a tmux server on a socket shaped as a sandboxed desk's, run by the
// resolved tmux, and says so in its row (sendLookDeskOptions.sandboxed). Its pane, and the pid it runs.
func (r *sendLookDesk) startSandboxShaped(t *testing.T, id, home string, row *Hire) (pane string, started int) {
	t.Helper()
	resolved, err := filepath.EvalSymlinks(r.tmux)
	if err != nil {
		t.Fatal(err)
	}
	r.tmux, r.socket = resolved, filepath.Join(deskSocketParent(), id, deskSocketFile)
	if err := os.MkdirAll(filepath.Dir(r.socket), 0o700); err != nil {
		t.Fatal(err)
	}
	said := tmuxSays(t, r.tmux, r.socket, "-f", os.DevNull, "new-session", "-d", "-P", "-F", "#{pane_id} #{pane_pid}", "-s", hireSession,
		"-c", home, r.program, "--settings=/s/x.json")
	pane, pid, _ := strings.Cut(said, " ")
	if started, err = strconv.Atoi(pid); err != nil || !strings.HasPrefix(pane, "%") {
		t.Fatalf("tmux said %q", said)
	}
	server := r.endsWithTheRow(t)
	if deskSocketID(r.socket, 0) != id {
		t.Fatalf("%s isn't shaped as desk %s's socket", r.socket, id)
	}
	row.Sandboxed, row.TmuxServer, row.TmuxProgram = true, server, r.tmux
	return pane, started
}

// endsWithTheRow has the desk's tmux server end with the row, by its own pid, never by a name or a search; its pid.
func (r *sendLookDesk) endsWithTheRow(t *testing.T) int {
	t.Helper()
	server, err := strconv.Atoi(tmuxSays(t, r.tmux, r.socket, "display-message", "-p", "#{pid}"))
	if err != nil || server <= 1 {
		t.Fatalf("the server's pid: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Kill(server, syscall.SIGTERM) })
	return server
}

// sendLookKey is the fake API key a row's desk is given.
const sendLookKey = "FAKEKEY-sendlook-0000000000000000000"

// screen is what the desk's pane shows.
func (r *sendLookDesk) screen() string {
	out, _ := exec.Command(r.tmux, "-S", r.socket, "capture-pane", "-p").Output()
	return string(out)
}

// sendLookInstall puts the stand-in Claude Code (this test program, linked or copied) at place under home, marked as
// the stand-in, with ~/.local/bin/claude a link to it, as Anthropic's installer links its versions; what it hears is
// in heard beside it.
func sendLookInstall(t *testing.T, home, place string) (link, heard string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(home, place)
	if err := os.MkdirAll(filepath.Dir(program), 0o700); err != nil {
		t.Fatal(err)
	}
	if os.Link(self, program) != nil {
		data, err := os.ReadFile(self)
		if err != nil || os.WriteFile(program, data, 0o700) != nil {
			t.Fatal("the stand-in couldn't be put in place")
		}
	}
	writeFile(t, filepath.Join(filepath.Dir(program), sendLookMark), "")
	link = filepath.Join(home, ".local", "bin", "claude")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil || os.Symlink(program, link) != nil {
		t.Fatal("no link")
	}
	return link, filepath.Join(filepath.Dir(program), "heard")
}

// startSendLookStandIn is a desk on the stand-in installed at place, found as deskProgram finds a program, through the
// link on PATH, its links resolved (programNamed): only the Anthropic signature isn't checked, which the stand-in
// hasn't (the real row checks it: sendlook_real_test.go). o says the rest (its home, find, start, env and ready are
// the stand-in's); prepare is given the stand-in's folder before it starts, for the files beside it.
func startSendLookStandIn(t *testing.T, place string, o sendLookDeskOptions, prepare func(folder, support string)) (r *sendLookDesk, heard string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "slh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	home := physical(dir)
	link, heard := sendLookInstall(t, home, place)
	o.home = home
	o.env = func(home string) {
		t.Setenv("PATH", filepath.Dir(link)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	o.find = func() (string, error) { return programNamed("claude"), nil }
	o.start = func(string) hireStart {
		return hireStart{Role: testHireRole(), Message: "go", SendKey: "fake-send-key-sendlook", DefaultAccount: true, CLIDir: "/opt/smolcorp/bin",
			Settings: writtenTestSettings(t, `{"x":"`+guard.SettingsSumBlank+`"}`)}
	}
	o.ready = func(string) bool { return fileExists(filepath.Join(filepath.Dir(heard), "ready")) }
	before := o.before
	o.before = func(support string) {
		if before != nil {
			before(support)
		}
		if prepare != nil {
			prepare(filepath.Dir(heard), support)
		}
	}
	r = startSendLookDesk(t, o)
	if want := filepath.Join(home, place); r.program != want {
		t.Fatalf("the desk runs %q, not %q its link resolves to", r.program, want)
	}
	time.Sleep(150 * time.Millisecond) // the stand-in in front, its terminal raw
	return r, heard
}

// heardNow is what the stand-in has heard, once it has been quiet a little.
func heardNow(path string) string {
	time.Sleep(400 * time.Millisecond)
	data, _ := os.ReadFile(path)
	return string(data)
}

// A desk started as the core starts one, from ~/.local/bin/claude, a link into ~/.local/share/claude/versions/2.1.332
// as Anthropic's installer makes it: its pane runs that file, by that name, and the office's text, a key and a
// dictation each land, and the desk stays.
func TestADeskOnANativeInstallTakesTextKeysAndDictation(t *testing.T) {
	r, heard := startSendLookStandIn(t, filepath.Join(".local", "share", "claude", "versions", "2.1.332"), sendLookDeskOptions{}, nil)
	pane, _ := paneOf(r.d.tab(r.tab))
	if running, known := pane.runs(Claude); !running || !known {
		t.Fatalf("the desk's Claude Code in front: running %v, known %v; the pane:\n%s", running, known, r.screen())
	}
	if status, message := r.d.TypeWindowText("SENDLOOK-TEXT", "claude-1", nil); status != http.StatusNoContent {
		t.Fatalf("the office's text: %d %q", status, message)
	}
	if got := heardNow(heard); !strings.Contains(got, "SENDLOOK-TEXT") || !strings.Contains(got, "\r") {
		t.Errorf("the text and its Return didn't land: %q", got)
	}
	if !hasSession(r.d, "claude-1") {
		t.Fatal("the text dropped the desk")
	}
	before := heardNow(heard)
	if status, message := r.d.Perform("down", "claude-1", url.Values{}); status != http.StatusNoContent {
		t.Fatalf("a key: %d %q", status, message)
	}
	if got := strings.TrimPrefix(heardNow(heard), before); got != "\x1b[B" && got != "\x1bOB" {
		t.Errorf("the key landed as %q", got)
	}
	if !hasSession(r.d, "claude-1") {
		t.Fatal("the key dropped the desk")
	}
	before = heardNow(heard)
	dictated(t, r.d, r.mac, "claude-1", "SENDLOOK-DICTATED")
	if got := strings.TrimPrefix(heardNow(heard), before); !strings.Contains(got, "SENDLOOK-DICTATED") {
		t.Errorf("the dictation landed as %q", got)
	}
	if !hasSession(r.d, "claude-1") {
		t.Fatal("the dictation dropped the desk")
	}
}

// A desk started the same way on a program merely named for a version, outside claude/versions, isn't taken for
// Claude Code; its start pane's process still runs, so every send is refused with words, nothing lands, and the desk
// stays (the prune's to drop, once that process has ended).
func TestADeskOnAVersionNamedProgramElsewhereIsRefusedAndKept(t *testing.T) {
	r, heard := startSendLookStandIn(t, filepath.Join("tools", "2.1.332"), sendLookDeskOptions{}, nil)
	if status, message := r.d.TypeWindowText("SENDLOOK-TEXT", "claude-1", nil); status != http.StatusConflict || message != deskNotInFront {
		t.Errorf("the office's text: %d %q", status, message)
	}
	if status, message := r.d.Perform("down", "claude-1", url.Values{}); status != http.StatusConflict || message != deskNotInFront {
		t.Errorf("a key: %d %q", status, message)
	}
	dictated(t, r.d, r.mac, "claude-1", "SENDLOOK-DICTATED")
	if got := heardNow(heard); got != "" {
		t.Errorf("something landed: %q", got)
	}
	if !hasSession(r.d, "claude-1") {
		t.Error("a send dropped a desk whose start pane's own process still runs")
	}
}
