package desktop

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// RunCore is Smolcorp.app's engine, behind its `engine` switch: the deck's
// server, as Linux runs it, started by the Mac app as its child and never by
// hand. It has no tray and no window: the app shows its pages, and does what
// only macOS can for it over the host bridge (hostbridge.go).
//
//	smolcorp core --port N --support DIR --bridge DIR/SOCKET
//
// The bridge's token is the first line on its standard input, which only the
// app holds: never on the command line or in the environment, which other
// processes of yours can read (ps -E -ww). It is never exported, so nothing
// this engine starts has it. It is sent only to the app that started this
// engine, its parent, checked by the socket's pid at each request (see
// socketBridge); the app serves this engine's pid alone, token or not.
// Without the app's socket and token it doesn't start: it is never a second
// app of its own.
//
// The app talks to it on its standard input and output, which nothing else
// can reach: a line of JSON each way. The first line out says it's ready;
// the app then asks for the office window's key and for setup sessions, and
// does what its menus ask (shellOps). Lines with no id are the menu's state,
// sent whenever it changes, for the count beside the app's icon. When the app
// goes, its input ends, and so does the engine.
func RunCore(args []string, in io.Reader, out, errs io.Writer) int {
	unsetAgentPlacesNotWhole()
	input := bufio.NewReaderSize(in, 4096)
	token, err := readBridgeToken(input, coreTokenWait)
	if err != nil {
		fmt.Fprintf(errs, "%s (%v)\n", coreRefusal, err)
		return 2
	}
	options, err := parseCoreOptions(args, token)
	if err != nil {
		fmt.Fprintf(errs, "%s (%v)\n", coreRefusal, err)
		return 2
	}
	// Only ever the app that started it: the token goes to no other process.
	bridge := &socketBridge{path: options.bridge, token: options.token, parent: os.Getppid}
	if _, err := ask(bridge, bridgeRequest{Action: "hello"}); err != nil {
		fmt.Fprintf(errs, "%s (the app's bridge: %v)\n", coreRefusal, err)
		return 2
	}

	useSupportDir(options.support)
	Port = options.port
	// The folder's instance lock is the app's: it takes it before it asks the Keychain anything or starts this
	// engine (InstanceLock, KeychainGate), so a second Smolcorp.app on this folder never gets that far. Found
	// free, no app holds it for this engine, and it doesn't start.
	if held, err := appHoldsInstance(); !held {
		fmt.Fprintf(errs, "%s (the support folder's instance lock isn't held: %v)\n", coreRefusal, err)
		return 2
	}
	recordPid()
	defer forgetPid()
	// The office on 7710 says so in its folder, its port alone, as every office does (officeproof.go): a command naming
	// this folder for another port then sends nothing there. A test copy's core (another port) writes none. A first
	// record it can't write stops it (RT126CLISUPPORTR3 O1).
	if err := recordOfficeProof(true); err != nil {
		fmt.Fprintln(errs, "smolcorp core:", err)
		return 1
	}
	host = bridge
	// Hires' windows open in Terminal, iTerm2 or Ghostty, through the app.
	useMacOpeners(bridge)
	// What a clone left in the support folder when the last run stopped in the middle of one (gmproject.go).
	clearProjectStaging()
	deck := NewDeck()
	// The other Claude accounts you confirmed, whose entries the Swift engine may have written (HOOKREFRESH1).
	deck.refreshAccountHooks()
	// As Run does, and as the Swift engine did at each launch (Hooks.refresh, Hooks.watchOpenCode): the agents
	// already connected follow this copy of the program and this version's events, and OpenCode's plugin
	// follows an OpenCode update. A test copy refreshes none: they're the real Smolcorp's (leavesAgentsAlone).
	refreshHooks()
	watchOpenCode()
	// An earlier version's copy of report.sh, which an account connected then may still run, runs the app's (SA-X11).
	pointReportScriptAtTheApp()
	failed := make(chan error, 1)
	go func() { failed <- Serve(deck) }()
	if err := waitUntilServing(Port, failed, coreStartWait); err != nil {
		fmt.Fprintf(errs, "smolcorp core: can't serve on port %d: %v\n", Port, err)
		return coreFailedStatus(err)
	}
	// The start is over: a Keychain request from now on waits as long as any other (bridgeKeychainWait).
	coreStarted.Store(true)
	// Stopped by the app (SIGTERM) or smolcorp quit: the portable office stops, as on quit.
	stopPortableOnSignal(deck)
	lines := make(chan []byte)
	go func() {
		scanner := bufio.NewScanner(input)
		scanner.Buffer(make([]byte, 4096), 64<<10)
		for scanner.Scan() {
			lines <- append([]byte(nil), scanner.Bytes()...)
		}
		close(lines)
	}()
	return serveShell(deck, lines, out, failed)
}

// unsetAgentPlacesNotWhole unsets, before anything of the core reads them, each variable that moves an agent's place
// (sandbox.AgentPlaceVariables) whose value isn't a whole path, an empty one too (FXAGENTHOMEMACR2,
// RT126AGENTHOMEMACR1 B1). A desk's sandbox holds only whole paths, while git and the sign-in CLIs read a relative one
// from the folder they run in, the temp folder, which desks can write in: `XDG_CONFIG_HOME=rel` had the core's reads
// carry the ignore file of a config a desk wrote at $TMPDIR/rel/git/config. The Mac app passes none such either
// (GoCore.environment).
//
// A whole path spelled with a `.` or `..` in it, or a doubled `/` (sandbox.AgentPlaceUnclean), is unset too, and its
// name kept in agentPlacesDropped, as is each name the Mac app says it dropped so (agentPlacesDroppedVariable): no
// desk's profile can hold where it leads, so every desk's start is refused in the variable's words, while the owner's
// own agents still read it (FXAGENTHOMEMACR3, RT126AGENTHOMEMACR2 B1).
func unsetAgentPlacesNotWhole() {
	dropped := strings.Split(os.Getenv(agentPlacesDroppedVariable), ",")
	agentPlacesDropped = nil
	for _, name := range sandbox.AgentPlaceVariables() {
		value, set := os.LookupEnv(name)
		if set && (!filepath.IsAbs(value) || sandbox.AgentPlaceUnclean(value)) {
			os.Unsetenv(name)
		}
		if (set && sandbox.AgentPlaceUnclean(value)) || slices.Contains(dropped, name) {
			agentPlacesDropped = append(agentPlacesDropped, name)
		}
	}
}

// appHoldsInstance is whether the support folder's instance lock is held, as the app holds it from before it
// starts this engine: a shared lock can't be had then. Nothing is created and nothing is kept.
func appHoldsInstance() (bool, error) {
	file, err := os.Open(instanceFile())
	if err != nil {
		return false, err
	}
	defer file.Close()
	switch err := syscall.Flock(int(file.Fd()), syscall.LOCK_SH|syscall.LOCK_NB); err {
	case syscall.EWOULDBLOCK:
		return true, nil
	case nil:
		return false, errors.New("nobody holds it")
	default:
		return false, err
	}
}

// coreTokenWait is how long the app has to give the token, so a core started
// by hand in a terminal says what it is rather than waiting on its input.
var coreTokenWait = 5 * time.Second

// bridgeTokenMost is the longest token line read: the app's is 64 characters.
const bridgeTokenMost = 256

// readBridgeToken reads the token, the first line the app writes on the
// engine's input, before anything else is read from it.
func readBridgeToken(input *bufio.Reader, wait time.Duration) (string, error) {
	type read struct {
		line string
		err  error
	}
	got := make(chan read, 1)
	go func() {
		var line []byte
		for {
			b, err := input.ReadByte()
			if err != nil {
				got <- read{err: err}
				return
			}
			if b == '\n' {
				got <- read{line: string(line)}
				return
			}
			if line = append(line, b); len(line) > bridgeTokenMost {
				got <- read{err: errors.New("too long")}
				return
			}
		}
	}()
	select {
	case r := <-got:
		if r.err != nil {
			return "", errors.New("no bridge token")
		}
		return strings.TrimSuffix(r.line, "\r"), nil
	case <-time.After(wait):
		return "", errors.New("no bridge token")
	}
}

// coreRefusal is what the engine says to anyone but the app.
const coreRefusal = "smolcorp core is Smolcorp.app's engine, started by the app itself: open Smolcorp.app instead"

// corePortInUse is the status the engine ends with when the port is taken: Smolcorp's own earlier copy, or another
// app's. It is EADDRINUSE as macOS numbers it, and the app (GoCore.portInUseStatus) reads it to say so in its menu
// and try again, as the Swift engine's server did.
const corePortInUse = 48

// coreLoopbackTaken is the status the engine ends with when another program holds its port on this Mac's own address
// (listen.go's loopbackTaken): the app (GoCore.loopbackTakenStatus) says that in its menu, and tries again.
const coreLoopbackTaken = 4

// coreFailedStatus is the status the engine ends with when it couldn't serve: coreLoopbackTaken for its port taken on
// this Mac's own address, corePortInUse for a port that's taken, 1 for anything else.
func coreFailedStatus(err error) int {
	var loopback *loopbackTakenError
	switch {
	case errors.As(err, &loopback):
		return coreLoopbackTaken
	case errors.Is(err, syscall.EADDRINUSE):
		return corePortInUse
	}
	return 1
}

// coreStartWait is how long the server has to start listening.
var coreStartWait = 10 * time.Second

type coreOptions struct {
	port            int
	support, bridge string
	token           string
}

// parseCoreOptions checks what the app gave: a port of its own, a private
// support folder, its socket inside it, and a token long enough to guess at.
func parseCoreOptions(args []string, token string) (coreOptions, error) {
	flags := flag.NewFlagSet("core", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var o coreOptions
	flags.IntVar(&o.port, "port", 0, "")
	flags.StringVar(&o.support, "support", "", "")
	flags.StringVar(&o.bridge, "bridge", "", "")
	if err := flags.Parse(args); err != nil {
		return o, err
	}
	if flags.NArg() > 0 {
		return o, fmt.Errorf("unexpected %q", flags.Arg(0))
	}
	if len(token) < 32 {
		return o, errors.New("no bridge token")
	}
	o.token = token
	if o.port < 1024 || o.port > 65535 {
		return o, errors.New("no port")
	}
	if !filepath.IsAbs(o.support) || !filepath.IsAbs(o.bridge) {
		return o, errors.New("the support folder and the bridge must be full paths")
	}
	o.support, o.bridge = filepath.Clean(o.support), filepath.Clean(o.bridge)
	if filepath.Dir(o.bridge) != o.support {
		return o, errors.New("the bridge must be in the support folder")
	}
	folder, err := os.Stat(o.support)
	if err != nil || !folder.IsDir() {
		return o, errors.New("no support folder")
	}
	if folder.Mode().Perm()&0o077 != 0 {
		return o, errors.New("the support folder must be yours alone (0700)")
	}
	socket, err := os.Lstat(o.bridge)
	if err != nil || socket.Mode()&os.ModeSocket == 0 {
		return o, errors.New("no bridge socket")
	}
	if socket.Mode().Perm()&0o077 != 0 {
		return o, errors.New("the bridge socket must be yours alone (0600)")
	}
	return o, nil
}

// waitUntilServing waits for the port to take connections, or the server to fail.
func waitUntilServing(port int, failed <-chan error, wait time.Duration) error {
	address := net.JoinHostPort("127.0.0.1", fmt.Sprint(port))
	for deadline := time.Now().Add(wait); time.Now().Before(deadline); {
		select {
		case err := <-failed:
			return err
		default:
		}
		if conn, err := net.DialTimeout("tcp", address, 200*time.Millisecond); err == nil {
			conn.Close()
			// A server that failed to listen says so at once: the port may be another's.
			select {
			case err := <-failed:
				return err
			case <-time.After(100 * time.Millisecond):
				return nil
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	return errors.New("it didn't start in time")
}

// shellRequest is one line from the app, and shellAnswer the line back.
type shellRequest struct {
	ID   int    `json:"id"`
	Op   string `json:"op"`
	Then string `json:"then,omitempty"`
	// office-ontop: the office's window on top, or not.
	On *bool `json:"on,omitempty"`
}

type shellAnswer struct {
	ID    int    `json:"id,omitempty"`
	Ready bool   `json:"ready,omitempty"`
	Port  int    `json:"port,omitempty"`
	Error string `json:"error,omitempty"`
	// office: the office window's own key, as the browser's office reads it (Access.WindowKey).
	Key string `json:"key,omitempty"`
	// setup-session: a page session for the Settings window, and its cookie's name (said when ready too).
	Session string `json:"session,omitempty"`
	Cookie  string `json:"cookie,omitempty"`
	// setup-link: a link to setup that works once, for the browser. viewer-link: the portable office's link, key
	// and all, for the menu's Copy viewer link.
	Link string `json:"link,omitempty"`
	// menu, and every line with no id: what the app's menu bar menu shows (menustate.go).
	Menu *menuState `json:"menu,omitempty"`
	// unpair-all: refused, in Setup's words, for the app to show (RT126SK1F nit 4); "" when it was done.
	Refused string `json:"refused,omitempty"`
}

// shellOps is every op the app may ask, as Tests/fixtures/shell/ops.json lists them for both sides.
var shellOps = []string{"office", "setup-session", "setup-link", "menu", "guide-again", "unpair-all",
	"portable-start", "portable-stop", "viewer-link", "office-ontop"}

// menuPushGap is the least time between two of the menu's states sent unasked: a deck that changes at each
// event mustn't flood the app. A variable, for the tests.
var menuPushGap = 250 * time.Millisecond

// serveShell says it's ready, then answers the app until its input ends or the server fails, and sends the
// menu's state whenever it changes meanwhile.
func serveShell(deck *Deck, lines <-chan []byte, out io.Writer, failed <-chan error) int {
	encoder := json.NewEncoder(out)
	var writing sync.Mutex
	done := false
	send := func(a shellAnswer) error {
		writing.Lock()
		defer writing.Unlock()
		if done {
			return io.ErrClosedPipe
		}
		return encoder.Encode(a)
	}
	// Nothing is written once this returns.
	defer func() {
		writing.Lock()
		done = true
		writing.Unlock()
	}()
	if send(shellAnswer{Ready: true, Port: Port, Cookie: setupCookie()}) != nil {
		return 1
	}
	stopPushing := pushMenu(deck, send)
	defer stopPushing()
	for {
		select {
		case err := <-failed:
			fmt.Fprintf(os.Stderr, "smolcorp core: the server stopped: %v\n", err)
			return 1
		case line, open := <-lines:
			if !open {
				// The app has gone: the engine goes with it, as on quit.
				deck.portable.Stop(viewerQuitWait)
				deck.waitForHires(hireStopWait)
				// The GM's token's last change, while the app may still answer (gmtokenstore.go).
				deck.gmKept.flush(gmTokenFlushWait)
				return 0
			}
			if send(answerShell(deck, line)) != nil {
				return 1
			}
		}
	}
}

func answerShell(deck *Deck, line []byte) shellAnswer {
	var request shellRequest
	if err := json.Unmarshal(line, &request); err != nil {
		return shellAnswer{Error: "not a request"}
	}
	answer := shellAnswer{ID: request.ID}
	switch request.Op {
	case "office":
		deck.mu.Lock()
		answer.Key = deck.access.WindowKey
		deck.mu.Unlock()
	case "setup-session":
		answer.Session, answer.Cookie = deck.newSetupSession(""), setupCookie()
	case "setup-link":
		// Only what the app's menus open setup at.
		switch request.Then {
		case "", "pair", "unpair", "viewer", "guide":
			answer.Link = deck.shellSetupLink(request.Then)
		default:
			answer.Error = "unknown page"
		}
	// The menu bar menu's, as the tray's on Windows and Linux.
	case "menu":
		state := deck.menuState()
		answer.Menu = &state
	// Show Me Around Again: the guide on, saved; the app then opens Settings on it.
	case "guide-again":
		deck.guideAgain()
	// Unpair All Phones…, once you've said yes in the app: as setup's Unpair all. The office window's own key isn't a
	// phone's, so its window goes on.
	case "unpair-all":
		// Refused while the records' key can't be read, as setup's Unpair all is: the phones would be back at the
		// restart (records.go's refusedWhileHeld).
		if recordsHeldOnly() {
			answer.Refused = recordsHeldAnswer
			break
		}
		deck.mu.Lock()
		deck.unpair("")
		deck.mu.Unlock()
	case "portable-start":
		deck.portable.Start()
	case "portable-stop":
		deck.portable.Stop(0)
	case "viewer-link":
		if answer.Link = deck.portable.Link(); answer.Link == "" {
			answer.Error = "no link"
		}
	// Always on Top, from the menu: as setup's switch.
	case "office-ontop":
		h := deck.macHost()
		if request.On == nil || h == nil {
			answer.Error = "on or off, under the app"
		} else if err := deck.keepOfficeOnTop(h, *request.On); err != nil {
			answer.Error = err.Error()
		}
	default:
		answer.Error = "unknown op"
	}
	return answer
}

// pushMenu sends the menu's state whenever the deck or the portable office changes: at once, then at most every
// menuPushGap, and only when it differs from what was sent last. The app shows how many sessions wait on you
// beside its icon, and a dot while the portable office is on. stop ends it.
func pushMenu(deck *Deck, send func(shellAnswer) error) (stop func()) {
	poke := make(chan struct{}, 1)
	changed := func() {
		select {
		case poke <- struct{}{}:
		default:
		}
	}
	deck.mu.Lock()
	deck.OnChange = changed
	deck.mu.Unlock()
	deck.portable.mu.Lock()
	deck.portable.onChange = changed
	deck.portable.mu.Unlock()
	done, gap := make(chan struct{}), menuPushGap
	go func() {
		var last *menuState
		for {
			select {
			case <-done:
				return
			case <-poke:
			}
			state := deck.menuState()
			if last == nil || state != *last {
				if send(shellAnswer{Menu: &state}) != nil {
					return
				}
				last = &state
			}
			select {
			case <-done:
				return
			case <-time.After(gap):
			}
		}
	}()
	changed()
	return func() { close(done) }
}
