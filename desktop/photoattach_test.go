package desktop

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// The image paste and its Return (IMG3b, the image drop's design §5.4 steps 2–5, §8.8 and §8.12), against a stand-in
// pane that plays Claude Code's screens: this test program run as `tmux` (fakePaneMain), its box kept in a file. No
// agent, no terminal, no tmux server.

// fakePaneArgument makes this test program a stand-in tmux driving one Claude Code pane (TestMain).
const fakePaneArgument = "smolcorp-test-fake-pane"

// fakePaneState is the stand-in pane, between its calls: Claude Code's input box, and what it does with a paste.
type fakePaneState struct {
	Box string // what's in the box
	// Reading are the paths of the image read under way, Open how many more reads of the screen it lasts; Takes says
	// how it ends: "attach" (placeholders), "refuse" (the paths typed back), "partial" (the first image's placeholder,
	// then the last one's path typed back: one image, its placeholder and its path), "short" (every image's placeholder
	// but the last's), "never" (« Pasting… » on and on), "quiet" (on and on, the plain footer showing: « Pasting… »
	// not drawn) or "confirm" (on and on, « Pasting… » hidden by the exit confirm above it). Early draws the placeholders so many reads of the screen before the read ends, « Pasting… » under
	// them but on the last of those reads.
	Reading []string
	Open    int
	Takes   string
	ReadFor int
	// ThenReadFor is ReadFor from the end of the next read on: the read after it takes so many looks.
	ThenReadFor int
	Early       int
	// EarlyAt are reads of the screen into a read (1 the first) that show its placeholders with nothing under them, the
	// read still open; the others show its empty box over « Pasting… ».
	EarlyAt []int
	// MenuAfter puts a menu in place of the box after so many reads into a read (asked meanwhile).
	MenuAfter, Reads int
	Bracketed        bool   // the agent asked for bracketed paste
	Menu, Bang       bool   // a menu where the box was; Claude Code's « ! » mode
	Keeps            bool   // a Return sends nothing
	Tears, Torn      bool   // the first look after a read ends shows its box half drawn, as a capture mid-redraw can
	NoFooter         bool   // nothing under the box: a screen half drawn
	FooterGoes       bool   // NoFooter from the end of the next read on
	ShellGoes        bool   // Shell from the end of the next read on: the agent leaves once its images attached
	Width            int    // the box's lines wrap at so many columns, where a space is
	Shell            bool   // the agent has left: its shell is in front in the pane
	Footer           string // a footer of its own, such as the exit confirm, in place of « ? for shortcuts »
	Looks            int    // how many times the screen was read
	HoldAfter        int    // the box becomes Hold once the screen was read so many times
	Hold             string
	FailWords        bool   // a paste that isn't image paths goes in, and tmux then fails
	FailLoad         bool   // loading words that aren't image paths into a buffer fails: nothing of them goes in
	BracketGoes      bool   // the agent turns bracketed paste off at the end of the next read
	Suggest          string // Claude Code's faint suggestion, in an empty box
	KeepIn           string // the target's own temp folder, where a read keeps its copy, as 2.1.332 does
	Images           int
	Calls            []string // every call but the screen's, in order
	Sent             []string // what each Return sent
	Dropped          []string // a Return during a read: dropped, as Claude Code drops it (§2), with what the box held
	Cut              []string // a paste during a read
	Buffers          map[string]string
}

// imagePane is a stand-in pane: its state file, as tmux is told it, the folder first on PATH, and how many times its
// rows' time limits are stretched (measure).
type imagePane struct {
	state, dir string
	slow       int
}

// fakePaneDelay is how long the stand-in tmux sleeps before each of its calls: the rows run against a stand-in made
// slower on purpose (SMOLCORP_TEST_PANE_DELAY, such as 200ms), as a loaded Mac or the race detector makes it.
var fakePaneDelay, _ = time.ParseDuration(os.Getenv("SMOLCORP_TEST_PANE_DELAY"))

// paneCallBudget is what one call of the stand-in may take for the rows' time limits as written: a call takes about
// a third of that on an idle Mac without the race detector.
const paneCallBudget = 50 * time.Millisecond

// newImagePane makes the stand-in `tmux` first on PATH, its box empty, bracketed paste asked for, an image read
// attaching after three looks.
func newImagePane(t *testing.T) *imagePane {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in tmux is a shell script")
	}
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := &imagePane{state: filepath.Join(dir, "pane.json"), dir: dir}
	p.change(t, func(s *fakePaneState) { s.Bracketed, s.Takes, s.ReadFor = true, "attach", 3 })
	script := fmt.Sprintf("#!/bin/sh\n%s%sexec '%s' %s '%s' \"$@\"\n", fakePaneSleep(), fakePaneNoExitSleep, program, fakePaneArgument, p.state)
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	p.measure(t)
	return p
}

// fakePaneNoExitSleep is the stand-in script's line that keeps a call of a race-built test program short
// (FXIMGRACE2). The race detector sleeps a whole second as a program ends, to catch races in its last moments
// (atexit_sleep_ms, 1000 unless GORACE says otherwise), so every call of the stand-in took over a second under -race.
// The stand-in has no goroutine of its own left to race by then, and a race it hits on the way is still reported and
// still fails the call. Any GORACE options the run was given are kept: this one goes last, so it's the one that counts.
// A program built without the race detector never reads GORACE.
const fakePaneNoExitSleep = "GORACE=\"${GORACE:+$GORACE }atexit_sleep_ms=0\"\nexport GORACE\n"

// fakePaneSleep is the stand-in script's sleep before each call (fakePaneDelay), none without one.
func fakePaneSleep() string {
	if fakePaneDelay <= 0 {
		return ""
	}
	return fmt.Sprintf("sleep %.3f\n", fakePaneDelay.Seconds())
}

// measure sets how many times the rows' time limits are stretched: the slowest of three calls of the stand-in, twice
// over, against paneCallBudget, and never under 1. The race detector, a loaded Mac or fakePaneDelay make every call
// slower, and with it every read a send makes, so the limits grow with what they wait for (FXIMGRACE). A first call
// goes before, uncounted: the Mac looks over a program new on disk at its first start, which takes far longer.
func (p *imagePane) measure(t *testing.T) {
	t.Helper()
	var slowest time.Duration
	for i := range 4 {
		start := time.Now()
		out, err := exec.Command(filepath.Join(p.dir, "tmux"), "display-message", "-p", "#{pane_id}").Output()
		if err != nil || strings.TrimSpace(string(out)) != "%1" {
			t.Fatalf("the stand-in: %q %v", out, err)
		}
		if i > 0 {
			slowest = max(slowest, time.Since(start))
		}
	}
	p.slow = max(1, int((2*slowest+paneCallBudget-1)/paneCallBudget))
	t.Logf("the stand-in's slowest call took %v: time limits ×%d", slowest, p.slow)
}

// wait is limit stretched as the stand-in is slow (measure). Every limit a row must not run out is stretched so; one
// it must run out, with nothing to see before, is left as it is (its row's time stays short).
func (p *imagePane) wait(limit time.Duration) time.Duration { return limit * time.Duration(p.slow) }

// waitFor waits for done up to 2 s, stretched as the stand-in is slow; false (the row failed) if it never came.
func (p *imagePane) waitFor(t *testing.T, what string, done func() bool) bool {
	t.Helper()
	for deadline := time.Now().Add(p.wait(2 * time.Second)); !done(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Errorf("%s: not seen", what)
			return false
		}
	}
	return true
}

// whenReading runs then once the stand-in's read is under way, from a goroutine that never touches t. stop ends it if
// it hasn't run then yet, and waits for it; the row's end does too (t.Cleanup), so it never outlives the row.
func (p *imagePane) whenReading(t *testing.T, then func()) (stop func()) {
	quit, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		for {
			reading := false
			if withPaneLocked(p.state, func(s *fakePaneState) { reading = s.Reading != nil }) == nil && reading {
				then()
				return
			}
			select {
			case <-quit:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	var once sync.Once
	stop = func() {
		once.Do(func() { close(quit) })
		<-finished
	}
	t.Cleanup(stop)
	return stop
}

// alongside runs send in a goroutine of its own and gives what it said: the row reads it with wait. The row's end
// waits for it too (t.Cleanup), so it never touches t once the row is over.
func alongside(t *testing.T, send func() (int, string)) (wait func() (int, string)) {
	type answer struct {
		status int
		says   string
	}
	done := make(chan answer, 1)
	var got answer
	var once sync.Once
	go func() {
		// Sent even if send ends its goroutine (a t.Fatal in a helper): the row's end never hangs on it.
		var sent answer
		defer func() { done <- sent }()
		sent.status, sent.says = send()
	}()
	wait = func() (int, string) {
		once.Do(func() { got = <-done })
		return got.status, got.says
	}
	t.Cleanup(func() { wait() })
	return wait
}

// withPaneLocked runs change on the pane's state, read and written back under its lock (a folder made alone).
func withPaneLocked(path string, change func(*fakePaneState)) error {
	lock := path + ".lock"
	for deadline := time.Now().Add(5 * time.Second); os.Mkdir(lock, 0o700) != nil; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			return fmt.Errorf("the pane's lock")
		}
	}
	defer os.Remove(lock)
	var s fakePaneState
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
	}
	change(&s)
	data, _ := json.Marshal(s)
	if err := os.WriteFile(path+".new", data, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".new", path)
}

func (p *imagePane) change(t *testing.T, change func(*fakePaneState)) {
	t.Helper()
	if err := withPaneLocked(p.state, change); err != nil {
		t.Fatal(err)
	}
}

// shellInFront makes the pane's agent gone: tmux names the pane's tty and process, and a stand-in `ps` shows its shell
// alone in front there.
func (p *imagePane) shellInFront(t *testing.T) {
	t.Helper()
	program, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\n%sexec '%s' %s '%s' ps \"$@\"\n", fakePaneNoExitSleep, program, fakePaneArgument, p.state)
	if err := os.WriteFile(filepath.Join(p.dir, "ps"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	p.change(t, func(s *fakePaneState) { s.Shell = true })
}

func (p *imagePane) now(t *testing.T) fakePaneState {
	t.Helper()
	var s fakePaneState
	p.change(t, func(state *fakePaneState) { s = *state })
	return s
}

// fakePaneMain is the stand-in tmux's one call, args as the core gives them (-f /dev/null -S <socket> first).
func fakePaneMain(state string, args []string) int {
	for len(args) >= 2 && (args[0] == "-f" || args[0] == "-S") {
		args = args[2:]
	}
	if len(args) == 0 {
		return 1
	}
	input, _ := io.ReadAll(os.Stdin)
	out, failed := "", false
	err := withPaneLocked(state, func(s *fakePaneState) {
		if s.Buffers == nil {
			s.Buffers = map[string]string{}
		}
		buffer := func(words []string) string {
			if i := slices.Index(words, "-b"); i >= 0 && i+1 < len(words) {
				return words[i+1]
			}
			return ""
		}
		switch args[0] {
		case "capture-pane":
			out = s.screen()
			return
		case "display-message":
			// Its pane is there; what's in front of it isn't said, so it's unknown (commandTab.runs), unless its
			// shell is.
			switch format := args[len(args)-1]; {
			case strings.Contains(format, "#{pane_id}"):
				out = "%1"
			case s.Shell && strings.Contains(format, "#{pane_tty}"):
				out = "/dev/ttys990 4242"
			}
			return
		case "ps":
			// The stand-in ps of shellInFront: the pane's shell, in front.
			out = "4242 1 4242 4242 -zsh"
			return
		case "load-buffer":
			if s.FailLoad && slices.ContainsFunc(strings.Split(string(input), "\n"), func(line string) bool { return !imagePathLine.MatchString(line) }) {
				failed = true
				break
			}
			s.Buffers[buffer(args)] = string(input)
		case "paste-buffer":
			text := s.Buffers[buffer(args)]
			s.paste(text)
			failed = s.FailWords && s.Reading == nil
		case "if-shell":
			name := buffer(strings.Fields(args[len(args)-2]))
			if s.Bracketed {
				s.paste(s.Buffers[name])
				out = "pasted"
			} else {
				out = "not-taken"
			}
			delete(s.Buffers, name)
		case "send-keys":
			if args[len(args)-1] == "Enter" {
				s.enter()
			}
		}
		s.Calls = append(s.Calls, strings.Join(args, " "))
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if failed {
		return 1
	}
	if out != "" {
		fmt.Println(out)
	}
	return 0
}

// imagePathLine is a line Claude Code's paste reads as an image's path: a quoted or bare absolute path to a picture.
var imagePathLine = regexp.MustCompile(`^"?/[^"]*\.(png|jpe?g|gif|webp)"?$`)

// paste is a paste into the pane: during a read, it cuts in (§2); paths alone open a read; anything else is typed.
func (s *fakePaneState) paste(text string) {
	if s.Reading != nil {
		s.Cut = append(s.Cut, text)
		return
	}
	lines := strings.Split(text, "\n")
	if !slices.ContainsFunc(lines, func(line string) bool { return !imagePathLine.MatchString(line) }) {
		s.Reading, s.Open, s.Reads = lines, s.ReadFor, 0
		return
	}
	s.Box += text
}

// enter is Return: dropped while a read is open, as Claude Code drops it; otherwise the box is sent, unless it keeps.
func (s *fakePaneState) enter() {
	switch {
	case s.Reading != nil:
		s.Dropped = append(s.Dropped, s.Box)
	case s.Menu, s.Keeps:
	default:
		s.Sent = append(s.Sent, strings.TrimSpace(s.Box))
		s.Box = ""
	}
}

// screen is the pane as capture-pane -p -e gives it; each look moves a read on.
func (s *fakePaneState) screen() string {
	if s.Looks++; s.HoldAfter > 0 && s.Looks >= s.HoldAfter {
		s.Box, s.HoldAfter = s.Hold, 0
	}
	if s.Reading != nil {
		s.Reads++
		if s.MenuAfter > 0 && s.Reads >= s.MenuAfter {
			s.Menu = true
		}
		if s.Takes != "never" && s.Takes != "quiet" && s.Takes != "confirm" {
			if s.Open--; s.Open <= 0 {
				s.endRead()
			}
		}
	}
	at := s.Reading != nil && slices.Contains(s.EarlyAt, s.Reads)
	early := s.Reading != nil && s.Takes == "attach" && (s.Open <= s.Early || at)
	if s.Menu {
		return "Bash command\n  touch x\nDo you want to proceed?\n❯ 1. Yes\n  2. No\n\nEsc to cancel\n"
	}
	rule := strings.Repeat("─", 40)
	shown := s.Box
	if early {
		shown += placeholdersAfter(s.Images, len(s.Reading))
	}
	if s.Torn {
		shown, s.Torn = shown[:len(shown)/2], false
	}
	if s.Width > 0 {
		shown = wrappedAt(shown, s.Width)
	}
	box := "❯\u00a0" + strings.ReplaceAll(shown, "\n", "\n  ")
	switch {
	case s.Bang:
		box = "! ls"
	case s.Box == "" && s.Suggest != "":
		box += "\x1b[2m" + s.Suggest + "\x1b[0m"
	}
	footer := "  ? for shortcuts\n"
	if s.Footer != "" {
		footer = s.Footer + "\n"
	}
	switch {
	case s.Reading != nil && s.Takes == "quiet":
	case s.Reading != nil && s.Takes == "confirm":
		footer = "  Press Ctrl-C again to exit\n"
	case s.Reading != nil && !(early && (s.Open == 1 || at)):
		footer = "  Pasting…\n"
	}
	if s.NoFooter {
		footer = ""
	}
	return "● Done.\n\n" + rule + "\n" + box + "\n" + rule + "\n" + footer
}

// placeholdersAfter are n placeholders, as Claude Code draws them after the had-th image.
func placeholdersAfter(had, n int) string {
	var drawn strings.Builder
	for i := range n {
		drawn.WriteString("[Image #" + strconv.Itoa(had+i+1) + "] ")
	}
	return drawn.String()
}

// wrappedAt is text as a box width columns wide shows it: each line broken where a space is.
func wrappedAt(text string, width int) string {
	var lines []string
	for _, paragraph := range strings.Split(text, "\n") {
		line := ""
		for _, word := range strings.Fields(paragraph) {
			switch {
			case line == "":
				line = word
			case len([]rune(line))+1+len([]rune(word)) > width:
				lines, line = append(lines, line), word
			default:
				line += " " + word
			}
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n")
}

// endRead ends an image read as Takes says: each image a placeholder, its copy kept in KeepIn; or the paths typed back;
// or some of each.
func (s *fakePaneState) endRead() {
	switch last := len(s.Reading) - 1; s.Takes {
	case "refuse":
		s.Box += strings.Join(s.Reading, " ")
	case "partial":
		s.attach(1)
		s.Box += s.Reading[last]
	case "short":
		s.attach(last)
	default:
		s.attach(len(s.Reading))
	}
	s.Reading, s.Torn = nil, s.Tears
	if s.ThenReadFor > 0 {
		s.ReadFor, s.ThenReadFor = s.ThenReadFor, 0
	}
	s.NoFooter = s.NoFooter || s.FooterGoes
	s.Shell = s.Shell || s.ShellGoes
	s.Bracketed = s.Bracketed && !s.BracketGoes
}

// attach is n images read: a placeholder each, its copy kept in KeepIn.
func (s *fakePaneState) attach(n int) {
	for range n {
		s.Images++
		s.Box += "[Image #" + strconv.Itoa(s.Images) + "] "
		if s.KeepIn != "" {
			copy := filepath.Join(s.KeepIn, "claude-"+strconv.Itoa(os.Getuid()), "-work-api", "s1", "images", strconv.Itoa(s.Images)+".png")
			_ = os.MkdirAll(filepath.Dir(copy), 0o700)
			_ = os.WriteFile(copy, []byte("png"), 0o600)
		}
	}
}

// imagePaneDesk is a deck whose s1 is engine hire hire01's desk in its sandbox, in the stand-in pane of a tmux of its own
// (its socket in the support folder), a profile that lets it take images; as the GM with gm. Waits are short, the
// limits a row must not run out stretched as the stand-in is slow (imagePane.wait).
func imagePaneDesk(t *testing.T, gm bool) (*Deck, *imagePane) {
	t.Helper()
	imagesOn(t)
	pane := newImagePane(t)
	saved, settle, wait, every, confirm := host, phoneTextSettle, imageAttachWait, imageLookEvery, imageConfirmWait
	host, phoneTextSettle, imageAttachWait, imageLookEvery, imageConfirmWait = nil, time.Millisecond, pane.wait(3*time.Second), 20*time.Millisecond, pane.wait(time.Second)
	apart, clearWait, watchEvery, watchFor, stop := boxClearApart, boxClearWait, lateWatchEvery, lateWatchFor, stopWait
	boxClearApart, boxClearWait, lateWatchEvery, lateWatchFor, stopWait = 80*time.Millisecond, pane.wait(200*time.Millisecond), 40*time.Millisecond, pane.wait(time.Second), pane.wait(time.Second)
	t.Cleanup(func() {
		host, phoneTextSettle, imageAttachWait, imageLookEvery, imageConfirmWait = saved, settle, wait, every, confirm
		boxClearApart, boxClearWait, lateWatchEvery, lateWatchFor, stopWait = apart, clearWait, watchEvery, watchFor, stop
	})
	d := newTestDeck(t)
	role := ""
	if gm {
		role = gmRole
	}
	socket := filepath.Join(supportDir, hireSocketPrefix+"pane")
	stagingRegistry(t, Hire{ID: "hire01", Name: "ada", Role: role, Folder: keptPath("/work/api"), State: "working", Sandboxed: true, TmuxSocket: socket})
	// Generation 2 since FXSTARTBELOW, stacked after IMG3b: at 1 the desk is told to restart before it takes images.
	deskProfileAt(t, "hire01", "; smolcorp-profile 2\n")
	pane.change(t, func(s *fakePaneState) { s.KeepIn = deskTempFolder(supportDir, "hire01") })
	d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "s1", "cwd": "/work/api"}, "claude", paneTab(), "", 20)
	return d, pane
}

func paneTab() string { return "tmux:%1@" + filepath.Join(supportDir, hireSocketPrefix+"pane") }

// stagedOnPane stages n images for s1 through the router, as the window, and gives their ids.
func stagedOnPane(t *testing.T, d *Deck, n int) []string {
	t.Helper()
	var ids []string
	for range n {
		ids = append(ids, stagedIDOf(t, stageThrough(t, d, "", testPNG(t))))
	}
	return ids
}

// inboxOf are the files in hire01's inbox.
func inboxOf(t *testing.T) []string {
	t.Helper()
	names, _ := filepath.Glob(filepath.Join(hireFolder(supportDir, "hire01"), "inbox", "*"))
	return names
}

// forgetSent deletes what d's desks were given, and its records.
func forgetSent(d *Deck) {
	d.mu.Lock()
	sent := d.photoSent
	d.photoSent = nil
	d.mu.Unlock()
	removeSent(supportDir, sent)
}

// returnsForgotten lets the next Return go at once: claimReturn holds one back within returnRepeat of the last.
func returnsForgotten(d *Deck) {
	d.mu.Lock()
	clear(d.lastReturn)
	d.mu.Unlock()
}

// pressed are the Returns the pane was sent, whatever came of them.
func pressed(s fakePaneState) int {
	return len(slices.DeleteFunc(slices.Clone(s.Calls), func(c string) bool { return !strings.HasPrefix(c, "send-keys") }))
}

// usedUp fails unless no id is staged any more.
func usedUp(t *testing.T, d *Deck, ids ...string) {
	t.Helper()
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, id := range ids {
		if d.staged[id] != nil {
			t.Errorf("%s is still staged", id)
		}
	}
}

// §5.4 steps 2–5 and §8.8: the images' paths go first, alone, as one bracketed paste, each quoted on its own line; no
// Return goes until the box shows exactly their placeholders, twice; then the words and Return; and « sent » only once
// the box is empty. Smolcorp's copies go at the attach, the look after it finds the desk's own copy, and the desk is
// given back. Images alone go the same way.
func TestImagesAttachBeforeTheirWordsAndTheirReturn(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	// A look mid-redraw, the box half drawn once, is never taken for the read's end: two equal looks are.
	pane.change(t, func(s *fakePaneState) { s.ReadFor, s.Tears = 6, true })
	ids := stagedOnPane(t, d, 2)
	if status, says := sayThrough(t, d, withPhotos("what's wrong here?", ids...)); status != http.StatusNoContent {
		t.Fatalf("sent: %d %q", status, says)
	}
	s := pane.now(t)
	if !slices.Equal(s.Sent, []string{"[Image #1] [Image #2] what's wrong here?"}) || len(s.Dropped) != 0 || len(s.Cut) != 0 {
		t.Errorf("sent %q, dropped %q, cut %q", s.Sent, s.Dropped, s.Cut)
	}
	// The paths, alone and bracketed: tmux's own check of the flag, each path quoted on its line, the inbox's.
	var pastes []string
	for _, call := range s.Calls {
		if strings.HasPrefix(call, "if-shell -F") || strings.HasPrefix(call, "paste-buffer") {
			pastes = append(pastes, call)
		}
	}
	if len(pastes) != 2 || !strings.HasPrefix(pastes[0], "if-shell -F -t %1 #{bracket_paste_flag} paste-buffer -p -r") ||
		!strings.HasPrefix(pastes[1], "paste-buffer -p -d") || pressed(s) != 1 || !strings.HasPrefix(s.Calls[len(s.Calls)-1], "send-keys") {
		t.Errorf("calls %q", s.Calls)
	}
	if left := inboxOf(t); len(left) != 0 {
		t.Errorf("left in its inbox: %v", left)
	}
	usedUp(t, d, ids...)
	if photo := d.photoTaking("s1", deskTyping{OK: true}, Claude); !photo.OK {
		t.Errorf("the look after the attach: %+v", photo)
	}
	noSending(t, d)
	// Images alone: the placeholder, then Return.
	returnsForgotten(d)
	ids = stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("", ids...)); status != http.StatusNoContent {
		t.Fatalf("alone: %d %q", status, says)
	}
	if s := pane.now(t); !slices.Equal(s.Sent[1:], []string{"[Image #3]"}) || len(s.Dropped) != 0 {
		t.Errorf("alone: sent %q, dropped %q", s.Sent, s.Dropped)
	}
	noSending(t, d)
}

// What a paste of the paths looks like, as the core loads it: each quoted path on its own line, its inbox's.
func TestTheImagesPasteIsTheirQuotedPathsOneALine(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.change(t, func(s *fakePaneState) { s.Takes = "never" })
	imageAttachWait = 300 * time.Millisecond
	ids := stagedOnPane(t, d, 2)
	_, _ = sayThrough(t, d, withPhotos("", ids...))
	s := pane.now(t)
	inbox := filepath.Join(hireFolder(supportDir, "hire01"), "inbox")
	if len(s.Reading) != 2 {
		t.Fatalf("read %q", s.Reading)
	}
	for _, line := range s.Reading {
		path, ok := strings.CutPrefix(line, `"`+inbox+string(filepath.Separator)+photoPrefix)
		if !ok || !strings.HasSuffix(path, `.png"`) {
			t.Errorf("a line %q", line)
		}
	}
}

// §5.4 step 2 and §8.8: the box is read first, with its escapes. Something in it, an image still opening, a menu, no
// box (Claude Code's « ! » mode), or a terminal that won't take a bracketed paste: refused, nothing typed, the images
// still staged. Claude Code's faint suggestion is no words: the images go.
func TestABoxThatIsntEmptyIsNeverPastedInto(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	ids := stagedOnPane(t, d, 1)
	for what, c := range map[string]struct {
		set  func(*fakePaneState)
		want string
	}{
		"a draft":         {func(s *fakePaneState) { s.Box = "half a thought" }, photoBoxHeld},
		"an image opens":  {func(s *fakePaneState) { s.Reading, s.Takes = []string{"/x.png"}, "never" }, photoStillOpening},
		"a menu":          {func(s *fakePaneState) { s.Menu = true }, windowAnswerFirst},
		"its « ! » mode":  {func(s *fakePaneState) { s.Bang = true }, photoNoBox},
		"no bracket flag": {func(s *fakePaneState) { s.Bracketed = false }, photoNoPaste},
	} {
		pane.change(t, func(s *fakePaneState) {
			*s = fakePaneState{Bracketed: true, Takes: "attach", ReadFor: 3, KeepIn: s.KeepIn}
			c.set(s)
		})
		if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusConflict || says != c.want {
			t.Errorf("%s: %d %q, want %q", what, status, says, c.want)
		}
		s := pane.now(t)
		if len(s.Sent)+len(s.Dropped)+pressed(s) != 0 || slices.ContainsFunc(s.Calls, func(c string) bool { return !strings.HasPrefix(c, "if-shell") && !strings.HasPrefix(c, "load-buffer") }) {
			t.Errorf("%s: typed %q", what, s.Calls)
		}
		if what != "no bracket flag" && len(s.Calls) != 0 {
			t.Errorf("%s: pasted %q", what, s.Calls)
		}
		stillStaged(t, d, ids...)
		if left := inboxOf(t); len(left) != 0 {
			t.Errorf("%s: left in its inbox %v", what, left)
		}
		noSending(t, d)
	}
	pane.change(t, func(s *fakePaneState) {
		*s = fakePaneState{Bracketed: true, Takes: "attach", ReadFor: 3, KeepIn: s.KeepIn, Suggest: "run the tests"}
	})
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusNoContent {
		t.Errorf("a suggestion: %d %q", status, says)
	}
}

// §5.4 step 3 and §8.8: a path typed back (a read refused) is not attached: no words, no Return, Smolcorp's copy
// deleted at once, and the words say how to clear the box.
func TestAPathTypedBackIsNeverSent(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.change(t, func(s *fakePaneState) { s.Takes = "refuse" })
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusConflict || says != photoNotAttached {
		t.Fatalf("%d %q", status, says)
	}
	s := pane.now(t)
	if pressed(s) != 0 || len(s.Sent) != 0 || strings.Contains(s.Box, "look") {
		t.Errorf("typed or pressed: %q, box %q", s.Calls, s.Box)
	}
	if left := inboxOf(t); len(left) != 0 {
		t.Errorf("left in its inbox: %v", left)
	}
	usedUp(t, d, ids...)
	noSending(t, d)
}

// §5.4 step 3 and §8.8: an image still opening at the end of the wait, « Pasting… », an empty box over the plain
// footer with no « Pasting… » drawn, or one under the exit confirm, is late (504), never not attached: no words, no
// Return, Smolcorp's copy kept for the read that may still be open (RT126IMG3D N2). A wait that read the box less
// than twice can't tell late from not attached: the row then fails as too slow, never passes (RT126IMGRACE N1).
func TestALateReadIsNeverTakenAsNotAttached(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	imageAttachWait = pane.wait(400 * time.Millisecond)
	// The late watch holds off, so every read the stand-in counts in its read is the wait's.
	lateWatchEvery = time.Hour
	for _, takes := range []string{"never", "quiet", "confirm"} {
		pane.change(t, func(s *fakePaneState) {
			*s = fakePaneState{Bracketed: true, Takes: takes, KeepIn: s.KeepIn}
		})
		ids := stagedOnPane(t, d, 1)
		if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusGatewayTimeout || says != photoLate {
			t.Errorf("%s: %d %q", takes, status, says)
		}
		s := pane.now(t)
		if pressed(s) != 0 || len(s.Cut) != 0 {
			t.Errorf("%s: pressed or typed %q", takes, s.Calls)
		}
		if s.Reads < 2 {
			t.Errorf("%s: the wait read the box %d of the 2 times it needs: too slow to prove a late read is never taken as not attached", takes, s.Reads)
		}
		if kept := inboxOf(t); len(kept) != 1 {
			t.Errorf("%s: kept %v", takes, kept)
		}
		usedUp(t, d, ids...)
		forgetSent(d)
		noSending(t, d)
	}
}

// §5.4 step 3 and §8.8: the desk asking meanwhile, by its screen or its hook, ends the wait: nothing pressed, the
// words say to answer it, and Smolcorp's copy is kept (the read may be open behind the menu).
func TestADeskAskingMidWaitIsPressedNothing(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.change(t, func(s *fakePaneState) { s.Takes, s.MenuAfter = "never", 3 })
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusConflict || says != windowAnswerFirst {
		t.Errorf("a menu: %d %q", status, says)
	}
	if s := pane.now(t); pressed(s) != 0 || len(s.Cut) != 0 {
		t.Errorf("a menu: %q", s.Calls)
	}
	if kept := inboxOf(t); len(kept) != 1 {
		t.Errorf("a menu: kept %v", kept)
	}
	// By its hook, while the screen still shows the read.
	forgetSent(d)
	pane.change(t, func(s *fakePaneState) { *s = fakePaneState{Bracketed: true, Takes: "never", KeepIn: s.KeepIn} })
	ids = stagedOnPane(t, d, 1)
	stop := pane.whenReading(t, func() { asksAt(d, paneTab(), 30) })
	status, says := sayThrough(t, d, withPhotos("look", ids...))
	stop()
	if status != http.StatusConflict || says != windowAnswerFirst {
		t.Errorf("its hook: %d %q", status, says)
	}
	if s := pane.now(t); pressed(s) != 0 {
		t.Errorf("its hook: %q", s.Calls)
	}
	noSending(t, d)
}

// §5.4 step 5 and §8.8: the box still holding the message after Return is typed, not sent, with how to see to it;
// the owner's text that is itself an image's path opens a read its Return falls into: typed, not sent, nothing more.
func TestTheConfirmReadSaysTypedNotSentWhileTheBoxHoldsThem(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.change(t, func(s *fakePaneState) { s.Keeps = true })
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusConflict || says != textFromWindow.imagesNotSent() {
		t.Errorf("kept: %d %q", status, says)
	}
	if s := pane.now(t); len(s.Sent) != 0 || pressed(s) != 1 {
		t.Errorf("kept: sent %q, %q", s.Sent, s.Calls)
	}
	// Once the image attached, the words' own read takes long.
	pane.change(t, func(s *fakePaneState) {
		*s = fakePaneState{Bracketed: true, Takes: "attach", ReadFor: 2, ThenReadFor: 1000, KeepIn: s.KeepIn}
	})
	ids = stagedOnPane(t, d, 1)
	words := "/Users/ada/Desktop/shot.png"
	if status, says := sayThrough(t, d, withPhotos(words, ids...)); status != http.StatusConflict || says != textFromWindow.imagesNotSent() {
		t.Errorf("its text a path: %d %q", status, says)
	}
	if s := pane.now(t); len(s.Sent) != 0 || len(s.Dropped) != 1 || pressed(s) != 1 {
		t.Errorf("its text a path: sent %q, dropped %q, %q", s.Sent, s.Dropped, s.Calls)
	}
	noSending(t, d)
}

// §5.4 step 1 and §8.8: the « sending » mark holds through the whole wait: another key, another send and mail stay
// out; the key worker is never held for more than one read meanwhile; and the desk is given back at the end.
func TestTheSendingMarkHoldsTheDeskThroughTheWait(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.change(t, func(s *fakePaneState) { s.Takes = "never" })
	imageAttachWait = pane.wait(1500 * time.Millisecond)
	ids := stagedOnPane(t, d, 1)
	other := stagedOnPane(t, d, 1)
	sent := alongside(t, func() (int, string) { return sayThrough(t, d, withPhotos("look", ids...)) })
	if !pane.waitFor(t, "the paste", func() bool { return pane.now(t).Reading != nil }) {
		t.FailNow()
	}
	if status, says := d.pressTo(paneTab(), Claude, press(Enter)); status != http.StatusConflict || says != photoStillSending {
		t.Errorf("a key: %d %q", status, says)
	}
	if status, says := sayThrough(t, d, withPhotos("again", other...)); status != http.StatusConflict || says != photoStillSending {
		t.Errorf("another send: %d %q", status, says)
	}
	stillStaged(t, d, other...)
	waits := d.mailTypeIn(func(Hire, string, func() bool) mailResult { return mailResult{Outcome: mailSent} })
	if got := waits(Hire{ID: "hire01", Name: "ada", Folder: keptPath("/work/api")}, "hi", func() bool { return true }); got.Outcome != mailWaiting {
		t.Errorf("mail: %+v", got)
	}
	// The key worker runs another desk's job between two reads.
	start := time.Now()
	if status, _ := d.inTab("tmux:%2@"+filepath.Join(supportDir, hireSocketPrefix+"pane"), func(Tab) error { return nil }); status != http.StatusNoContent || time.Since(start) > pane.wait(500*time.Millisecond) {
		t.Errorf("the key worker held: %d after %v", status, time.Since(start))
	}
	sent()
	if s := pane.now(t); pressed(s) != 0 {
		t.Errorf("pressed %q", s.Calls)
	}
	noSending(t, d)
}

// §5.4 « The GM ledger » and §8.12: a message with images to the GM, from a caller the ledger keeps out, then its
// prompt as Claude Code submits it, "[Image #1] fix this": no « terminal » line. Images alone, likewise. A prompt
// the core didn't type still is one.
func TestAPromptWithImagesToTheGMIsNeverItsTerminals(t *testing.T) {
	d, pane := imagePaneDesk(t, true)
	for _, words := range []string{"fix this login page", ""} {
		ids := stagedOnPane(t, d, 1)
		if status, says := d.typeMessage(textFromWindow, officeWindowID, sayBody{text: words, photos: ids, named: true}, "s1"); status != http.StatusNoContent {
			t.Fatalf("%q: %d %q", words, status, says)
		}
		s := pane.now(t)
		prompt := s.Sent[len(s.Sent)-1]
		if !strings.HasPrefix(prompt, "[Image #") || !strings.HasSuffix(prompt, strings.TrimSpace(" "+words)) {
			t.Fatalf("%q: sent %q", words, prompt)
		}
		promptIn(t, d, "s1", paneTab(), prompt)
		returnsForgotten(d)
	}
	promptIn(t, d, "s1", paneTab(), "[Image #3] and keep the old one")
	var terminal []string
	for _, line := range d.owner.all() {
		if line.Source == ownerViaTerminal {
			terminal = append(terminal, line.Text)
		}
	}
	if !slices.Equal(terminal, []string{"[Image #3] and keep the old one"}) {
		t.Errorf("the terminal's lines: %q", terminal)
	}
	if got := ownerPrompt("[Image #1] [Image #12]\u00a0 fix\n this [Image #2]"); got != "fix this" {
		t.Errorf("as compared: %q", got)
	}
	// From a caller the owner's tap lets in, the words typed with images and not sent are kept, as words alone are.
	d.heardOwner(textFromWindow, true, "s1", "keep the header", http.StatusConflict, textFromWindow.imagesNotSent())
	if lines := d.owner.all(); lines[len(lines)-1].Text != "keep the header" || lines[len(lines)-1].Source != ownerViaSmolcorp {
		t.Errorf("typed with images, not sent: %+v", lines[len(lines)-1])
	}
}

// RT126IMG3A O7: the look after the attach compares with what was there just before the paste, not when the images
// were staged: a copy from before (another send's, or one made while this one was held) isn't taken for this one's.
func TestTheLookAfterTheAttachComparesWithJustBeforeThePaste(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.change(t, func(s *fakePaneState) { s.KeepIn = "" }) // this Claude Code keeps its copy elsewhere
	ids := stagedOnPane(t, d, 1)
	aim, _, why := d.typeTarget(textFromWindow, "s1")
	if why != "" {
		t.Fatal(why)
	}
	sending, _, why := d.putStagedFor(officeWindowID, "s1", aim, ids)
	if why != "" {
		t.Fatal(why)
	}
	// Staged an hour ago, and held since; a copy kept half an hour ago, by another send.
	sending.look.since = time.Now().Add(-time.Hour)
	old := filepath.Join(deskTempFolder(supportDir, "hire01"), "claude-"+strconv.Itoa(os.Getuid()), "-work-api", "s0", "images", "1.png")
	must0(t, os.MkdirAll(filepath.Dir(old), 0o700))
	must0(t, os.WriteFile(old, []byte("png"), 0o600))
	ago := time.Now().Add(-30 * time.Minute)
	must0(t, os.Chtimes(old, ago, ago))
	if status, says, _ := d.sendImages(textFromWindow, aim, sending, "look", d.photosBack); status != http.StatusNoContent {
		t.Fatalf("%d %q", status, says)
	}
	if photo := d.photoTaking("s1", deskTyping{OK: true}, Claude); photo.Why != photoElsewhere {
		t.Errorf("an older copy taken for this one: %+v", photo)
	}
}

// RT126IMG3A O8: a path with any of JavaScript's spaces before a "/" or a "'" is refused: never typed back.
func TestAPathWithAnySpaceBeforeASplitIsRefused(t *testing.T) {
	for _, space := range []string{" ", "\u00a0", "\u2007", "\u3000", "\ufeff", "\u202f", "\t"} {
		for _, split := range []string{"/", "'"} {
			if unpastablePath("/Users/ada/Smolcorp"+space+split+"hires/x.png") == "" {
				t.Errorf("%q before %q", space, split)
			}
		}
	}
	if why := unpastablePath("/Users/ada/Library/Application Support/Smolcorp/hires/x/inbox/smolcorp-photo-ab.png"); why != "" {
		t.Errorf("the Mac's own: %s", why)
	}
}

// RT126IMG3AR1 O3: a fire, whose « /exit » goes into the desk's box, never runs during a send with images there, and
// a send that comes while a fire ends the desk is refused with its own words, its images staged.
func TestAFireAndASendWithImagesKeepEachOtherOut(t *testing.T) {
	d, _ := imagePaneDesk(t, false)
	ids := stagedOnPane(t, d, 1)
	h := Hire{ID: "hire01", Name: "ada", Folder: keptPath("/work/api"), TmuxSocket: filepath.Join(supportDir, hireSocketPrefix+"pane")}
	mark, ok := d.markSending(paneTab(), photoSending{session: "s1", hire: "hire01"})
	if !ok {
		t.Fatal("not taken")
	}
	if status, says, handled := d.fireTab(paneTab(), true); !handled || status != http.StatusConflict || says != photoStillSending {
		t.Errorf("the tmux fire: %d %q", status, says)
	}
	if _, _, err := d.fireTmuxHire(h, true, false); err == nil || err.Error() != photoStillSending {
		t.Errorf("the GM's fire: %v", err)
	}
	if _, err := d.fireLauncherHire(h, launcherEngineOptions{}, true); err == nil || err.Error() != photoStillSending {
		t.Errorf("a launcher hire's fire: %v", err)
	}
	d.clearSending(paneTab(), mark)
	release, free := d.claimDesk(h, photoBeingFired)
	if !free {
		t.Fatal("not free")
	}
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusConflict || says != photoBeingFired {
		t.Errorf("a send during the fire: %d %q", status, says)
	}
	stillStaged(t, d, ids...)
	release()
	d.mu.Lock()
	claims := len(d.deskClaims)
	d.mu.Unlock()
	if claims != 0 {
		t.Errorf("%d claims left", claims)
	}
}

// RT126IMG3AR1 O4: plain words the paste hold held, whose desk a send with images has as the hold ends, wait, as a
// held send with images does, and go once the desk is given back.
func TestHeldWordsWaitForASendWithImages(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	holdOn(t, d, "run-img-o4", time.Now().Add(10*time.Minute))
	if status, says := d.TypeWindowText("and the footer too", "s1", nil); status != http.StatusAccepted || says != heldWords {
		t.Fatalf("held: %d %q", status, says)
	}
	mark, ok := d.markSending(paneTab(), photoSending{session: "s1"})
	if !ok {
		t.Fatal("not taken")
	}
	holdOff(t, d)
	if _, _, _, waiting, notes := d.hold.state(time.Now()); waiting != 1 || len(notes) != 0 {
		t.Fatalf("the desk taken: %d waiting, notes %+v", waiting, notes)
	}
	d.clearSending(paneTab(), mark)
	d.hold.look(time.Now())
	if _, _, _, waiting, notes := d.hold.state(time.Now()); waiting != 0 || len(notes) != 0 {
		t.Errorf("given back: %d waiting, notes %+v", waiting, notes)
	}
	if s := pane.now(t); !slices.Equal(s.Sent, []string{"and the footer too"}) {
		t.Errorf("sent %q", s.Sent)
	}
}

// RT126IMG3B N1: a read that attaches some images and not others is not attached: a placeholder and a path typed back
// (one image or two), or a placeholder short. No words, no Return, Smolcorp's copies deleted (the read is over).
func TestAReadThatAttachesOnlySomeIsNeverSent(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	for _, c := range []struct {
		takes   string
		images  int
		pathEnd bool
	}{{"partial", 1, true}, {"partial", 2, true}, {"short", 2, false}} {
		what := fmt.Sprintf("%s of %d", c.takes, c.images)
		pane.change(t, func(s *fakePaneState) {
			*s = fakePaneState{Bracketed: true, Takes: c.takes, ReadFor: 3, KeepIn: s.KeepIn}
		})
		ids := stagedOnPane(t, d, c.images)
		if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusConflict || says != photoNotAttached {
			t.Errorf("%s: %d %q", what, status, says)
		}
		s := pane.now(t)
		if !strings.HasPrefix(s.Box, "[Image #1] ") || strings.HasSuffix(s.Box, `.png"`) != c.pathEnd || strings.Count(s.Box, "[Image #") != 1 {
			t.Errorf("%s: the stand-in's box %q", what, s.Box)
		}
		if pressed(s) != 0 || len(s.Sent) != 0 || strings.Contains(s.Box, "look") {
			t.Errorf("%s: typed or pressed %q", what, s.Calls)
		}
		if left := inboxOf(t); len(left) != 0 {
			t.Errorf("%s: left in its inbox %v", what, left)
		}
		usedUp(t, d, ids...)
		noSending(t, d)
	}
}

// RT126IMG3B N1: placeholders drawn before the read is over, « Pasting… » under them on two reads and then a read with
// nothing under them, while a Return would still be dropped: waited for until two reads agree with nothing opening.
// Nothing cut into the read, no Return dropped, sent once.
func TestPlaceholdersDrawnBeforeTheReadEndsAreWaitedFor(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.change(t, func(s *fakePaneState) { s.ReadFor, s.Early = 6, 3 })
	ids := stagedOnPane(t, d, 2)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusNoContent {
		t.Fatalf("%d %q", status, says)
	}
	s := pane.now(t)
	if !slices.Equal(s.Sent, []string{"[Image #1] [Image #2] look"}) || len(s.Dropped) != 0 || len(s.Cut) != 0 || pressed(s) != 1 {
		t.Errorf("sent %q, dropped %q, cut %q, %q", s.Sent, s.Dropped, s.Cut, s.Calls)
	}
	noSending(t, d)
}

// RT126IMG3B N2: a box with nothing under it is one half drawn: before the send it is no box (nothing pasted, the
// images still staged), and in the wait its placeholders never count as attached (nothing pressed). IMG3d
// (RT126IMG3BR1 O4): in the wait it may hide a read still open, so it is late, never not attached: Smolcorp's copy is
// kept.
func TestABoxWithNoFooterIsNeverTakenAsReady(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.change(t, func(s *fakePaneState) { s.NoFooter = true })
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusConflict || says != photoNoBox {
		t.Errorf("before: %d %q", status, says)
	}
	if s := pane.now(t); len(s.Calls) != 0 {
		t.Errorf("before: %q", s.Calls)
	}
	stillStaged(t, d, ids...)
	noSending(t, d)
	pane.change(t, func(s *fakePaneState) { s.NoFooter, s.FooterGoes = false, true })
	imageAttachWait = pane.wait(500 * time.Millisecond)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusGatewayTimeout || says != photoLate {
		t.Errorf("in the wait: %d %q", status, says)
	}
	if kept := inboxOf(t); len(kept) != 1 {
		t.Errorf("in the wait: kept %v", kept)
	}
	if s := pane.now(t); pressed(s) != 0 || len(s.Sent) != 0 || !strings.HasPrefix(s.Box, "[Image #1]") || strings.Contains(s.Box, "look") {
		t.Errorf("in the wait: box %q, %q", s.Box, s.Calls)
	}
	noSending(t, d)
}

// RT126IMG3B O2: the agent gone between the box's read and the paste: asked in the paste's own job, nothing pasted,
// the images given back.
func TestThePasteIsNeverIntoAPaneItsAgentLeft(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.shellInFront(t)
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusGone {
		t.Errorf("%d %q", status, says)
	}
	if s := pane.now(t); len(s.Calls) != 0 || s.Reading != nil {
		t.Errorf("pasted %q", s.Calls)
	}
	stillStaged(t, d, ids...)
	noSending(t, d)
}

// RT126IMG3B O3: a held send whose desk shows a menu once the hold ends, its hook not saying so yet, waits as it does
// for a desk its hook says asks: still held, its images its own, and it goes once the menu is answered.
func TestAHeldSendSeenAskingWaits(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	ids := stagedOnPane(t, d, 1)
	holdOn(t, d, "run-img-3b-o3", time.Now().Add(10*time.Minute))
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusAccepted || says != heldWords {
		t.Fatalf("held: %d %q", status, says)
	}
	pane.change(t, func(s *fakePaneState) { s.Menu = true })
	holdOff(t, d)
	d.mu.Lock()
	photo := d.staged[ids[0]]
	owned := photo != nil && photo.owned()
	d.mu.Unlock()
	if _, _, _, waiting, notes := d.hold.state(time.Now()); !owned || waiting != 1 || len(notes) != 0 {
		t.Fatalf("asking: owned %v, %d waiting, notes %+v", owned, waiting, notes)
	}
	if s := pane.now(t); len(s.Calls) != 0 {
		t.Errorf("asking: %q", s.Calls)
	}
	pane.change(t, func(s *fakePaneState) { s.Menu = false })
	d.hold.look(time.Now())
	if _, _, _, waiting, notes := d.hold.state(time.Now()); waiting != 0 || len(notes) != 0 {
		t.Errorf("answered: %d waiting, notes %+v", waiting, notes)
	}
	if s := pane.now(t); !slices.Equal(s.Sent, []string{"[Image #1] look"}) {
		t.Errorf("answered: sent %q", s.Sent)
	}
	noSending(t, d)
}

// RT126IMG3B O5: placeholders a narrow box wraps onto lines of their own still count, and the message goes.
func TestPlaceholdersWrappedInANarrowBoxAttach(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.change(t, func(s *fakePaneState) { s.Width = 24 })
	ids := stagedOnPane(t, d, 4)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusNoContent {
		t.Fatalf("%d %q", status, says)
	}
	if s := pane.now(t); !slices.Equal(s.Sent, []string{"[Image #1] [Image #2] [Image #3] [Image #4] look"}) {
		t.Errorf("sent %q", s.Sent)
	}
	rule := strings.Repeat("─", 40)
	if read := readBox(rule + "\n❯\u00a0[Image #1] [Image #2]\n  [Image #3]\n" + rule + "\n  ? for shortcuts\n"); read.images != 3 {
		t.Errorf("wrapped: %+v", read)
	}
}

// RT126IMG3B O8 (and O1's k6): the desk asking once the images attached, before the words: nothing of them typed, no
// Return, the send's own words (not « typed, not sent »), and the words not kept as the owner's.
func TestADeskAskingBeforeTheWordsHasThemNeverTyped(t *testing.T) {
	d, pane := imagePaneDesk(t, true)
	aim, _, why := d.typeTarget(textFromWindow, "s1")
	if why != "" {
		t.Fatal(why)
	}
	mark, ok := d.markSending(paneTab(), photoSending{session: "s1", hire: "hire01"})
	if !ok {
		t.Fatal("not taken")
	}
	asksAt(d, paneTab(), 30)
	status, says := d.sendAfterAttach(textFromWindow, aim, mark, photoSending{session: "s1", hire: "hire01"}, "keep the header")
	d.clearSending(paneTab(), mark)
	if status != http.StatusConflict || says != windowPhotoAskedFirst {
		t.Errorf("%d %q", status, says)
	}
	if s := pane.now(t); len(s.Calls) != 0 {
		t.Errorf("typed %q", s.Calls)
	}
	before := len(d.owner.all())
	d.heardOwner(textFromWindow, true, "s1", "keep the header", status, says)
	if lines := d.owner.all(); len(lines) != before {
		t.Errorf("kept as heard: %+v", lines[len(lines)-1])
	}
	// The phone's says where it answers (RT126IMG3BR2 O3).
	if mark, ok = d.markSending(paneTab(), photoSending{session: "s1", hire: "hire01"}); !ok {
		t.Fatal("not taken again")
	}
	status, says = d.sendAfterAttach(textFromPhone, aim, mark, photoSending{session: "s1", hire: "hire01"}, "keep the header")
	d.clearSending(paneTab(), mark)
	if status != http.StatusConflict || says != photoAskedFirst {
		t.Errorf("the phone: %d %q", status, says)
	}
}

// RT126IMG3BR1 N1: the desk asking once the images attached, the owner answers it and, as the send's words tell them,
// types the same words after the placeholders in its terminal: that prompt is kept, once, as the terminal's. The words
// the core never typed are never noted as its own.
func TestTheOwnersWordsAfterAnAskedFirstSendAreKeptFromItsTerminal(t *testing.T) {
	d, _ := imagePaneDesk(t, true)
	aim, _, why := d.typeTarget(textFromWindow, "s1")
	if why != "" {
		t.Fatal(why)
	}
	mark, ok := d.markSending(paneTab(), photoSending{session: "s1", hire: "hire01"})
	if !ok {
		t.Fatal("not taken")
	}
	asksAt(d, paneTab(), 30)
	status, says := d.sendAfterAttach(textFromWindow, aim, mark, photoSending{session: "s1", hire: "hire01"}, "keep the header")
	d.clearSending(paneTab(), mark)
	if status != http.StatusConflict || says != windowPhotoAskedFirst {
		t.Fatalf("%d %q", status, says)
	}
	d.heardOwner(textFromWindow, true, "s1", "keep the header", status, says)
	before := len(d.owner.all())
	promptIn(t, d, "s1", paneTab(), "[Image #1] keep the header")
	lines := d.owner.all()
	if len(lines) != before+1 || lines[len(lines)-1].Text != "[Image #1] keep the header" || lines[len(lines)-1].Source != ownerViaTerminal {
		t.Errorf("kept %d of the terminal's prompt: %+v", len(lines)-before, lines)
	}
}

// RT126IMG3BR1 O1 (k14): an empty box between two reads of the placeholders, the read still open, breaks the pair: only
// two reads in a row count. Nothing cut into the read, no Return dropped, sent once.
func TestAnEmptyBoxBetweenTwoReadsBreaksThePair(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.change(t, func(s *fakePaneState) { s.ReadFor, s.EarlyAt = 6, []int{1, 3} })
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusNoContent {
		t.Fatalf("%d %q", status, says)
	}
	s := pane.now(t)
	if !slices.Equal(s.Sent, []string{"[Image #1] look"}) || len(s.Dropped) != 0 || len(s.Cut) != 0 || pressed(s) != 1 {
		t.Errorf("sent %q, dropped %q, cut %q, %q", s.Sent, s.Dropped, s.Cut, s.Calls)
	}
	noSending(t, d)
}

// RT126IMG3BR1 O1 (k18): the agent gone once the images attached, its shell in front: the words' own job asks, and
// neither the words nor Return go into the shell.
func TestTheWordsAreNeverTypedIntoAPaneItsAgentLeftAfterTheAttach(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.shellInFront(t)
	pane.change(t, func(s *fakePaneState) { s.Shell, s.ShellGoes = false, true })
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusGone {
		t.Errorf("%d %q", status, says)
	}
	s := pane.now(t)
	if !s.Shell || s.Box != "[Image #1] " || pressed(s) != 0 || len(s.Sent) != 0 {
		t.Errorf("shell %v, box %q, sent %q, %q", s.Shell, s.Box, s.Sent, s.Calls)
	}
	if left := inboxOf(t); len(left) != 0 {
		t.Errorf("left in its inbox: %v", left)
	}
	usedUp(t, d, ids...)
	noSending(t, d)
}
