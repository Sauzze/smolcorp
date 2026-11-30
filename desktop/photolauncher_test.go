package desktop

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// The image paste into a launcher's window (IMG3c, the image drop's design §5.4 step 6, §8.10): the real launcher's
// command loop (followWith) and screen, fed by the deck, with Claude Code behind it played by the stand-in pane's
// rules (fakePaneState) in this process. No agent, no terminal, no tmux.

// launcherAgent is Claude Code behind a fake launcher: what the launcher writes reaches it, and its screen is drawn
// into the launcher's every few milliseconds, each draw a look that moves a read on (fakePaneState.screen), or, for a
// timed read, the time since it opened (timedRead).
type launcherAgent struct {
	mu     sync.Mutex
	s      fakePaneState
	writes []string
	draws  int
	// opened is when the read under way opened; timed moves a read on by time rather than by draws, and early counts
	// the draws that showed its placeholders before it ended.
	opened time.Time
	timed  *timedRead
	early  int
	// slow is how many times the rows' time limits are stretched (measure).
	slow int
}

// timedRead is a read the launcher's own looks meet in turn, whatever the draws: its placeholders drawn with nothing
// under them from `from` to `to` looks of the launcher (every) after it opened, its empty box over « Pasting… » the rest
// of the time, and its end at `end`. A window narrower than a look is met by one look at most (RT126IMG3C N1).
type timedRead struct {
	every         time.Duration
	from, to, end float64
}

// move sets s for a draw since the read opened.
func (r timedRead) move(s *fakePaneState, since time.Duration) (early bool) {
	looks := float64(since) / float64(r.every)
	switch {
	case looks >= r.end:
		s.endRead()
	case looks >= r.from && looks < r.to:
		s.EarlyAt = []int{s.Reads + 1}
		return true
	default:
		s.EarlyAt = nil
	}
	return false
}

func (a *launcherAgent) change(change func(*fakePaneState)) {
	a.mu.Lock()
	defer a.mu.Unlock()
	change(&a.s)
}

// set is change, then two draws, so the launcher's screen shows it.
func (a *launcherAgent) set(t *testing.T, change func(*fakePaneState)) {
	t.Helper()
	a.mu.Lock()
	change(&a.s)
	since := a.draws
	a.mu.Unlock()
	a.waitFor(t, "two draws", func() bool {
		a.mu.Lock()
		defer a.mu.Unlock()
		return a.draws >= since+2
	})
}

// wait is a time limit stretched as the launcher is slow.
func (a *launcherAgent) wait(limit time.Duration) time.Duration { return limit * time.Duration(a.slow) }

// waitFor waits for done up to 2 s, stretched as the launcher is slow; false (the row failed) if it never came.
func (a *launcherAgent) waitFor(t *testing.T, what string, done func() bool) bool {
	t.Helper()
	for deadline := time.Now().Add(a.wait(2 * time.Second)); !done(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Errorf("%s: not seen", what)
			return false
		}
	}
	return true
}

// last is what the launcher wrote last, once it is want or a second passed, stretched as the launcher is slow.
func (a *launcherAgent) last(want string) string {
	for deadline := time.Now().Add(a.wait(time.Second)); ; time.Sleep(5 * time.Millisecond) {
		a.mu.Lock()
		last := ""
		if len(a.writes) > 0 {
			last = a.writes[len(a.writes)-1]
		}
		a.mu.Unlock()
		if last == want || time.Now().After(deadline) {
			return last
		}
	}
}

func (a *launcherAgent) now() fakePaneState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.s
}

// launcherLookBudget is what one look at a launcher's box may take for the rows' time limits as written: a look takes
// far less on an idle Mac without the race detector.
const launcherLookBudget = 20 * time.Millisecond

// measure sets how many times the rows' time limits are stretched: the slowest of three looks at L1's box (the app's
// command down the launcher's stream, its answer back through the route), twice over, against launcherLookBudget, and
// never under 1, as the stand-in pane's (FXIMGRACE). The race detector, a loaded Mac or fakeLauncherDelay make every
// look slower, and with it every read a send makes. A first look goes before, uncounted.
func (a *launcherAgent) measure(t *testing.T, d *Deck) {
	t.Helper()
	saved := launcherBoxWait
	launcherBoxWait = time.Minute
	defer func() { launcherBoxWait = saved }()
	var slowest time.Duration
	for i := range 4 {
		start := time.Now()
		read, status, why := d.lookAtBox(nil, typeAim{name: "launcher:L1", agent: Claude}, "s1")
		if status != 0 || read.kind != boxEmpty {
			t.Fatalf("a look at the launcher: %+v %d %q", read, status, why)
		}
		if i > 0 {
			slowest = max(slowest, time.Since(start))
		}
	}
	a.slow = max(1, int((2*slowest+launcherLookBudget-1)/launcherLookBudget))
	t.Logf("the launcher's slowest look took %v: time limits ×%d", slowest, a.slow)
}

// imageLauncherDesk is stageDeck's: s1 a `smolcorp run` session in launcher L1's window that takes images, its Claude
// Code played by a launcherAgent whose reads attach after three draws and keep their copy in its own temp folder.
// Waits are short, those a row must not run out stretched as the launcher is slow (measure).
func imageLauncherDesk(t *testing.T) (*Deck, *fakeLauncher, *launcherAgent) {
	t.Helper()
	d, f := stageDeck(t)
	a := &launcherAgent{s: fakePaneState{Bracketed: true, Takes: "attach", ReadFor: 3, KeepIn: runTempOf(supportDir, "L1")}, slow: 1}
	f.mu.Lock()
	f.react = func(_ *fakeLauncher, write string) {
		a.change(func(s *fakePaneState) {
			reading := s.Reading != nil
			switch {
			case strings.HasPrefix(write, pasteStart):
				s.paste(strings.TrimSuffix(strings.TrimPrefix(write, pasteStart), pasteEnd))
			case write == keyBytes[Enter]:
				s.enter()
			case write == keyBytes[Escape]:
			default:
				s.paste(write)
			}
			if !reading && s.Reading != nil {
				a.opened = time.Now()
			}
		})
		a.mu.Lock()
		a.writes = append(a.writes, write)
		a.mu.Unlock()
	}
	f.mu.Unlock()
	done := make(chan struct{})
	drawn := make(chan struct{})
	go func() {
		defer close(drawn)
		for {
			a.mu.Lock()
			if a.timed != nil && a.s.Reading != nil && a.timed.move(&a.s, time.Since(a.opened)) {
				a.early++
			}
			mode := "\x1b[?2004l"
			if a.s.Bracketed {
				mode = "\x1b[?2004h"
			}
			capture := a.s.screen()
			a.mu.Unlock()
			f.show(mode, capture)
			a.mu.Lock()
			a.draws++
			a.mu.Unlock()
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
			}
		}
	}()
	t.Cleanup(func() { close(done); <-drawn })
	a.set(t, func(*fakePaneState) {})
	a.measure(t, d)
	swap(t, &imageAttachWait, a.wait(2*time.Second))
	swap(t, &imageLookEvery, 20*time.Millisecond)
	swap(t, &imageConfirmWait, a.wait(time.Second))
	swap(t, &launcherBoxWait, a.wait(time.Second))
	swap(t, &boxClearApart, 80*time.Millisecond)
	swap(t, &boxClearWait, a.wait(200*time.Millisecond))
	swap(t, &lateWatchEvery, 40*time.Millisecond)
	swap(t, &lateWatchFor, a.wait(time.Second))
	// The deck stops before anything swapped above is put back (cleanups run last first): a late watch a row leaves
	// running reads boxClearApart and launcherBoxWait on the deck's rounds until they stop, and stopDeck waits for
	// them (FXIMGRACE3: it read them as they were put back). Its stop at the test's end then does nothing.
	t.Cleanup(func() { stopDeck(d) })
	return d, f, a
}

// sentPaths are the paths the launcher was given to paste, from its first write.
func sentPaths(t *testing.T, a *launcherAgent) []string {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if len(a.writes) == 0 || !strings.HasPrefix(a.writes[0], pasteStart) {
		t.Fatalf("no paste first: %q", a.writes)
	}
	var paths []string
	for _, line := range strings.Split(strings.TrimSuffix(strings.TrimPrefix(a.writes[0], pasteStart), pasteEnd), "\n") {
		paths = append(paths, strings.Trim(line, `"`))
	}
	return paths
}

// filesThere are how many of paths are on disk.
func filesThere(paths []string) int {
	n := 0
	for _, path := range paths {
		if _, err := os.Lstat(path); err == nil {
			n++
		}
	}
	return n
}

// launcherBoxHeld is whether L1's box keeps a late mark.
func launcherBoxHeld(d *Deck) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.boxHeld["launcher:L1"] != nil
}

// returns are the Returns the launcher wrote.
func returns(a *launcherAgent) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(a.writes), func(w string) bool { return w != keyBytes[Enter] }))
}

// §5.4 step 6: a look's box is one word, never the box's text: empty, pasting, held (with how many placeholders when
// that's all it holds), footer, or none; the core reads it back as the box a pane's read gives.
func TestALaunchersBoxIsOneWord(t *testing.T) {
	d, _, a := imageLauncherDesk(t)
	for _, c := range []struct {
		what  string
		set   func(*fakePaneState)
		word  string
		count int
		read  boxRead
	}{
		{"empty", func(*fakePaneState) {}, "empty", 0, boxRead{kind: boxEmpty}},
		{"a faint suggestion", func(s *fakePaneState) { s.Suggest = "try this secret plan" }, "empty", 0, boxRead{kind: boxEmpty}},
		{"pasting", func(s *fakePaneState) { s.Reading, s.Takes = []string{`"/x.png"`}, "never" }, "pasting", 0, boxRead{kind: boxEmpty, pasting: true}},
		{"a draft", func(s *fakePaneState) { s.Box = "a secret plan" }, "held", 0, boxRead{kind: boxHolds}},
		{"placeholders", func(s *fakePaneState) { s.Box = "[Image #1] [Image #2] " }, "held", 2, boxRead{kind: boxHolds, images: 2}},
		{"the exit confirm", func(s *fakePaneState) { s.Footer = "  Press Ctrl-C again to exit" }, "footer", 0, boxRead{kind: boxEmpty, hides: true}},
		{"« ! » mode", func(s *fakePaneState) { s.Bang = true }, "none", 0, boxRead{kind: boxGone}},
		{"a menu", func(s *fakePaneState) { s.Menu = true }, "none", 0, boxRead{kind: boxMenu}},
		// RT126IMG3C N2: a box with no footer may hide a read still open, so it is never empty; placeholders under the
		// exit confirm may have « Pasting… » hidden under it, so they are never counted as placed.
		{"no footer", func(s *fakePaneState) { s.NoFooter = true }, "none", 0, boxRead{kind: boxGone}},
		{"placeholders under the exit confirm", func(s *fakePaneState) {
			s.Box, s.Footer = "[Image #1] [Image #2] ", "  Press Ctrl-C again to exit"
		}, "held", 0, boxRead{kind: boxHolds}},
	} {
		a.set(t, func(s *fakePaneState) { *s = fakePaneState{Bracketed: true}; c.set(s) })
		answer := newLauncherScreenAnswer(t, a)
		data, _ := json.Marshal(answer)
		if answer.Box != c.word || answer.Images != c.count || strings.Contains(string(data), "secret") {
			t.Errorf("%s: %s", c.what, data)
		}
		read, status, why := d.lookAtBox(nil, typeAim{name: "launcher:L1", agent: Claude}, "s1")
		if status != 0 || read != c.read {
			t.Errorf("%s: the core read %+v (%d %q), want %+v", c.what, read, status, why, c.read)
		}
	}
	// An older launcher's answer, which names no box, and an unknown screen, read as no box.
	if read := launcherBox(PaneIdle, screenAnswer{}); read != (boxRead{kind: boxGone}) {
		t.Errorf("no word: %+v", read)
	}
	if read := launcherBox(PaneUnknown, screenAnswer{Box: "empty"}); read != (boxRead{kind: boxGone}) {
		t.Errorf("unknown: %+v", read)
	}
}

// newLauncherScreenAnswer is the answer a's launcher's screen gives a look now.
func newLauncherScreenAnswer(t *testing.T, a *launcherAgent) screenAnswer {
	t.Helper()
	a.mu.Lock()
	capture := a.s.screen()
	a.mu.Unlock()
	screen := newLauncherScreen(60, 200, true, westernCP)
	screen.Write([]byte("\x1b[?2004h\x1b[2J\x1b[H" + ptyOutput(capture)))
	return screen.answer("1", "")
}

// §5.4 step 6: a session's launcher and a plain hire's say takes=images at each connect; an engine hire's says nothing.
func TestALaunchersClaudeCodeSaysItTakesImages(t *testing.T) {
	swap(t, &runTempAsks, false)
	for _, c := range []struct {
		what  string
		run   *launcherRun
		takes bool
	}{
		{"a session", &launcherRun{}, true},
		{"a plain hire", &launcherRun{hire: strings.Repeat("AB", 16)}, true},
		{"an engine hire", &launcherRun{hire: strings.Repeat("AB", 16), hireID: "h1"}, false},
	} {
		_, words := c.run.runSession([]string{"PATH=/usr/bin"}, runTempTestID(7), "/no/claude", nil, "http://127.0.0.1:1", "")
		if got := words.Get("takes") == "images"; got != c.takes || launcherWordsOf(words, c.run.hire != "").takesImages != c.takes {
			t.Errorf("%s: %v", c.what, words)
		}
	}
}
