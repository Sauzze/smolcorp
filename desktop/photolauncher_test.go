package desktop

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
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

// §5.4 step 6 and §8.10: the launcher reads its own box, pastes the quoted paths alone as one bracketed paste, and says
// attached only once its screen shows exactly their placeholders, twice; then the words go as today's text and Return,
// and « sent » only once a look reads its box empty. Smolcorp's copies go at the attach, the look after it finds the
// session's own copy, and the desk is given back. Images alone go the same way. A Claude Code that kept no copy in the
// session's own folder gets the elsewhere mark.
func TestImagesGoThroughTheLaunchersOwnScreenBeforeTheirWords(t *testing.T) {
	d, _, a := imageLauncherDesk(t)
	ids := []string{stagedIDOf(t, stageThrough(t, d, "", testPNG(t))), stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))}
	if status, says := sayThrough(t, d, withPhotos("what's wrong here?", ids...)); status != http.StatusNoContent {
		t.Fatalf("%d %q", status, says)
	}
	s := a.now()
	paths := sentPaths(t, a)
	if len(paths) != 2 || !slices.ContainsFunc(paths, func(p string) bool { return strings.Contains(p, "smolcorp-photo-") }) {
		t.Errorf("pasted %q", paths)
	}
	if !reflect.DeepEqual(s.Sent, []string{"[Image #1] [Image #2] what's wrong here?"}) || len(s.Dropped) != 0 || len(s.Cut) != 0 || returns(a) != 1 {
		t.Errorf("sent %q, dropped %q, cut %q, %d returns", s.Sent, s.Dropped, s.Cut, returns(a))
	}
	if n := filesThere(paths); n != 0 {
		t.Errorf("%d of Smolcorp's copies left", n)
	}
	usedUp(t, d, ids...)
	noSending(t, d)
	d.mu.Lock()
	elsewhere, left := d.photoElsewhere["s1"], len(d.looks)+len(d.lookPasted)+len(d.lookBoxes)
	d.mu.Unlock()
	if elsewhere || launcherBoxHeld(d) || left != 0 {
		t.Errorf("elsewhere %v, late %v, %d asks left", elsewhere, launcherBoxHeld(d), left)
	}
	returnsForgotten(d)
	// Images alone; and a Claude Code that keeps its copy elsewhere is marked.
	// The look allows a second's slack for a file's time: the copies already there go first.
	if err := os.RemoveAll(filepath.Join(runTempOf(supportDir, "L1"), "claude-"+strconv.Itoa(os.Getuid()))); err != nil {
		t.Fatal(err)
	}
	a.set(t, func(s *fakePaneState) { s.KeepIn = "" })
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	if status, says := sayThrough(t, d, withPhotos("", id)); status != http.StatusNoContent {
		t.Fatalf("alone: %d %q", status, says)
	}
	d.mu.Lock()
	elsewhere = d.photoElsewhere["s1"]
	d.mu.Unlock()
	if s := a.now(); s.Sent[len(s.Sent)-1] != "[Image #3]" || !elsewhere {
		t.Errorf("alone: sent %q, elsewhere %v", s.Sent, elsewhere)
	}
}

// §5.4 step 2 on the launcher's screen: only an empty box, not asking, nothing opening, taking a bracketed paste, is
// pasted into. Otherwise nothing is written, the images go back, the desk is given back.
func TestTheLaunchersBoxIsReadBeforeAnythingIsPasted(t *testing.T) {
	d, _, a := imageLauncherDesk(t)
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	for _, c := range []struct {
		what string
		set  func(*fakePaneState)
		says string
	}{
		{"a draft", func(s *fakePaneState) { s.Box = "half a thought" }, photoBoxHeld},
		{"an image opening", func(s *fakePaneState) { s.Reading, s.Takes = []string{`"/x.png"`}, "never" }, photoStillOpening},
		{"the exit confirm", func(s *fakePaneState) { s.Footer = "  Press Ctrl-C again to exit" }, photoStillOpening},
		{"a menu", func(s *fakePaneState) { s.Menu = true }, windowAnswerFirst},
		{"« ! » mode", func(s *fakePaneState) { s.Bang = true }, photoNoBox},
		{"no footer", func(s *fakePaneState) { s.NoFooter = true }, photoNoBox},
		{"no bracketed paste", func(s *fakePaneState) { s.Bracketed = false }, photoNoPaste},
	} {
		a.set(t, func(s *fakePaneState) { *s = fakePaneState{Takes: "attach", ReadFor: 3, Bracketed: true}; c.set(s) })
		if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusConflict || says != c.says {
			t.Errorf("%s: %d %q", c.what, status, says)
		}
		a.mu.Lock()
		written := a.writes
		a.mu.Unlock()
		if len(written) != 0 {
			t.Errorf("%s: written %q", c.what, written)
		}
		stillStaged(t, d, id)
		noSending(t, d)
	}
	// The hook says it asks once the send is past its gates (typeTarget refuses a desk asking before): the launcher
	// can't see it, so the core asks first, in the paste's own job. Nothing pasted, nothing settled: busy.
	a.set(t, func(s *fakePaneState) { *s = fakePaneState{Takes: "attach", ReadFor: 3, Bracketed: true} })
	aim := typeAim{name: "launcher:L1", agent: Claude}
	sending, status, why := d.putStagedFor(officeWindowID, "s1", aim, []string{id})
	if status != 0 {
		t.Fatalf("staged: %d %q", status, why)
	}
	asksAt(d, "launcher:L1", 30)
	if status, says, busy := d.sendImages(textFromWindow, aim, sending, "look", d.photosBack); status != http.StatusConflict || says != windowAnswerFirst || !busy {
		t.Errorf("the hook asking: %d %q, busy %v", status, says, busy)
	}
	if a.mu.Lock(); len(a.writes) != 0 {
		t.Errorf("the hook asking: written %q", a.writes)
	}
	a.mu.Unlock()
	d.photosBack(sending)
	stillStaged(t, d, id)
	noSending(t, d)
}

// §5.4 step 4 and §8.8 on the launcher's screen: a path typed back is not attached (no words, no Return, Smolcorp's
// copy deleted, the box left to the late mark, which keeps plain words out); a read that never ends, with « Pasting… »,
// with the plain footer, or under the exit confirm, is late (504), never not attached, its copy kept.
func TestALauncherReadThatDoesntAttachIsNeverSent(t *testing.T) {
	d, _, a := imageLauncherDesk(t)
	a.change(func(s *fakePaneState) { s.Takes = "refuse" })
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusConflict || says != photoNotAttached {
		t.Errorf("typed back: %d %q", status, says)
	}
	paths := sentPaths(t, a)
	if s := a.now(); returns(a) != 0 || len(s.Sent) != 0 || strings.Contains(s.Box, "look") || filesThere(paths) != 0 || !launcherBoxHeld(d) {
		t.Errorf("typed back: box %q, %d returns, %d files, late %v", s.Box, returns(a), filesThere(paths), launcherBoxHeld(d))
	}
	usedUp(t, d, id)
	if status, says := sayThrough(t, d, `{"text":"and now?"}`); status != http.StatusConflict || says != photoLateHeld {
		t.Errorf("plain words after: %d %q", status, says)
	}
	if returns(a) != 0 {
		t.Error("plain words went into the held box")
	}
	for _, takes := range []string{"never", "quiet", "confirm"} {
		d.mu.Lock()
		delete(d.boxHeld, "launcher:L1")
		d.mu.Unlock()
		a.set(t, func(s *fakePaneState) { *s = fakePaneState{Takes: takes, ReadFor: 3, Bracketed: true} })
		a.mu.Lock()
		a.writes = nil
		a.mu.Unlock()
		id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
		if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusGatewayTimeout || says != photoLate {
			t.Errorf("%s: %d %q", takes, status, says)
		}
		if paths := sentPaths(t, a); returns(a) != 0 || filesThere(paths) != 1 || !launcherBoxHeld(d) {
			t.Errorf("%s: %d returns, %d files, late %v", takes, returns(a), filesThere(paths), launcherBoxHeld(d))
		}
	}
}

// §5.4 step 7 wired for launchers: a late read holds the box. Plain words meanwhile are refused (« still opening »
// while it reads, « reached its box » once its placeholders show); the late watch deletes the kept copy once two reads
// show the placeholders, and makes the look after the attach; once the box reads clear twice, plain words go.
func TestALateLauncherReadHoldsItsBoxUntilItReadsClear(t *testing.T) {
	d, f, a := imageLauncherDesk(t)
	a.change(func(s *fakePaneState) { s.Takes = "never" })
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusGatewayTimeout || says != photoLate {
		t.Fatalf("%d %q", status, says)
	}
	paths := sentPaths(t, a)
	if status, says := sayThrough(t, d, `{"text":"and now?"}`); status != http.StatusConflict || says != photoLateOpening {
		t.Errorf("while it reads: %d %q", status, says)
	}
	a.change(func(s *fakePaneState) { s.endRead() })
	if !a.waitFor(t, "the copy deleted once its placeholders showed", func() bool { return filesThere(paths) == 0 }) {
		t.FailNow()
	}
	if status, says := sayThrough(t, d, `{"text":"and now?"}`); status != http.StatusConflict || says != photoLateHeld {
		t.Errorf("placeholders left: %d %q", status, says)
	}
	if returns(a) != 0 {
		t.Error("something was sent from the held box")
	}
	a.set(t, func(s *fakePaneState) { s.Box = "" })
	if status, says := sayThrough(t, d, `{"text":"and now?"}`); status != http.StatusNoContent {
		t.Errorf("cleared: %d %q", status, says)
	}
	if launcherBoxHeld(d) {
		t.Error("the mark stayed")
	}
	a.waitFor(t, "the words", func() bool { return slices.Contains(f.written(), pasted("and now?")) })
}

// RT126IMG3C N2: under a late mark, a launcher's box with no footer may hide a read still open: it never reads clear, so
// the mark stays and plain words are refused, nothing written. Once its footer is back and it reads clear twice, they go.
func TestALateMarkHoldsOverALaunchersBoxWithNoFooter(t *testing.T) {
	d, f, a := imageLauncherDesk(t)
	a.change(func(s *fakePaneState) { s.Takes = "never" })
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusGatewayTimeout || says != photoLate {
		t.Fatalf("%d %q", status, says)
	}
	a.set(t, func(s *fakePaneState) { *s = fakePaneState{Bracketed: true, NoFooter: true} })
	for range 3 {
		if status, says := sayThrough(t, d, `{"text":"and now?"}`); status != http.StatusConflict || says != photoNoBox {
			t.Errorf("no footer: %d %q", status, says)
		}
		time.Sleep(boxClearApart)
	}
	if !launcherBoxHeld(d) || returns(a) != 0 || slices.Contains(f.written(), pasted("and now?")) {
		t.Errorf("no footer: late %v, %d returns, written %q", launcherBoxHeld(d), returns(a), f.written())
	}
	a.set(t, func(s *fakePaneState) { s.NoFooter = false })
	if status, says := sayThrough(t, d, `{"text":"and now?"}`); status != http.StatusNoContent || launcherBoxHeld(d) {
		t.Errorf("its footer back: %d %q, late %v", status, says, launcherBoxHeld(d))
	}
	a.waitFor(t, "the words", func() bool { return slices.Contains(f.written(), pasted("and now?")) })
}

// RT126IMG3C O3: a launcher gone once the paths went down its stream may have pasted them: 502, nothing more sent,
// the images used.
func TestALauncherGoneAfterThePasteSaysItDidntSayItTookThem(t *testing.T) {
	d, f, a := imageLauncherDesk(t)
	a.change(func(s *fakePaneState) { s.Takes = "never" })
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	sent := alongside(t, func() (int, string) { return sayThrough(t, d, withPhotos("look", id)) })
	if !a.waitFor(t, "the paste", func() bool { return a.now().Reading != nil }) {
		t.FailNow()
	}
	d.launcherGone("L1", f.tab)
	if status, says := sent(); status != http.StatusBadGateway || says != pasteUnsaid {
		t.Errorf("%d %q", status, says)
	}
	if returns(a) != 0 || len(a.now().Cut) != 0 {
		t.Errorf("%d returns, cut %q", returns(a), a.now().Cut)
	}
	usedUp(t, d, id)
	noSending(t, d)
	// Its own wait ends with the read, so nothing of the row is left running.
	a.change(func(s *fakePaneState) { s.endRead() })
	a.waitFor(t, "the launcher's own answer", func() bool { return f.pasteAnswers() == 1 })
}

// RT126IMG3C N1: placeholders drawn on one of the launcher's own looks while the read is still open, then its empty box
// over « Pasting… », then the read's end: only two looks in a row count, so nothing is cut into the read and no Return
// dropped, and it's sent once.
func TestPlaceholdersOnALaunchersScreenBeforeItsReadEndsAreWaitedFor(t *testing.T) {
	d, _, a := imageLauncherDesk(t)
	every := a.wait(60 * time.Millisecond)
	swap(t, &imageLookEvery, every)
	a.change(func(s *fakePaneState) { s.ReadFor = 1 << 30 })
	a.mu.Lock()
	// From 0.9 to 1.85 looks (RT126IMG3CR1 O1): the launcher's first look, due at 1, still lands in it when it comes up
	// to 0.85 of a look late (a stall on a loaded machine), and its second, at least a look after the first, never
	// does: so the right code meets the placeholders on one look at most, and a mutant that takes one look is met.
	a.timed = &timedRead{every: every, from: 0.9, to: 1.85, end: 3.5}
	a.mu.Unlock()
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusNoContent {
		t.Fatalf("%d %q", status, says)
	}
	s := a.now()
	if !slices.Equal(s.Sent, []string{"[Image #1] look"}) || len(s.Dropped) != 0 || len(s.Cut) != 0 || returns(a) != 1 {
		t.Errorf("sent %q, dropped %q, cut %q, %d returns", s.Sent, s.Dropped, s.Cut, returns(a))
	}
	if a.mu.Lock(); a.early == 0 {
		t.Error("no placeholders were drawn before the read ended")
	}
	a.mu.Unlock()
	noSending(t, d)
}

// §5.4 step 1 on a launcher: your Interrupt mid-wait ends the launcher's wait (stopImages) with no words and no Return;
// the Escape follows once the desk is given back. The hook saying it asks mid-wait ends it too, as asked. Both keep
// the copy and the mark.
func TestAStopOrAnAskEndsTheLaunchersWait(t *testing.T) {
	d, _, a := imageLauncherDesk(t)
	for _, c := range []struct {
		what string
		stop func()
		says string
	}{
		{"esc", func() {
			if status, says := d.Perform("esc", "s1", url.Values{}); status != http.StatusNoContent {
				t.Errorf("esc: %d %q", status, says)
			}
		}, photoStopped},
		{"asked", func() { asksAt(d, "launcher:L1", 300) }, windowAnswerFirst},
	} {
		d.mu.Lock()
		delete(d.boxHeld, "launcher:L1")
		d.mu.Unlock()
		a.set(t, func(s *fakePaneState) { *s = fakePaneState{Takes: "never", ReadFor: 3, Bracketed: true} })
		a.mu.Lock()
		a.writes = nil
		a.mu.Unlock()
		id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
		sent := alongside(t, func() (int, string) { return sayThrough(t, d, withPhotos("look", id)) })
		if !a.waitFor(t, c.what+": the paste", func() bool { return a.now().Reading != nil }) {
			t.FailNow()
		}
		start := time.Now()
		c.stop()
		status, says := sent()
		if status != http.StatusConflict || says != c.says || time.Since(start) > a.wait(time.Second) {
			t.Errorf("%s: %d %q after %v", c.what, status, says, time.Since(start))
		}
		paths := sentPaths(t, a)
		if returns(a) != 0 || strings.Contains(a.now().Box, "look") || filesThere(paths) != 1 || !launcherBoxHeld(d) {
			t.Errorf("%s: %d returns, box %q, %d files, late %v", c.what, returns(a), a.now().Box, filesThere(paths), launcherBoxHeld(d))
		}
		if last := a.last(keyBytes[Escape]); c.what == "esc" && last != keyBytes[Escape] {
			t.Errorf("the Escape isn't last: %q", last)
		}
		usedUp(t, d, id)
		noSending(t, d)
		d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "s1", "cwd": "/work/api"}, "claude", "launcher:L1", "", 200)
	}
}

// §5.4 step 5 on a launcher: a box that keeps the message after Return is typed, not sent, and left to the late mark.
func TestTheConfirmReadOfALauncherSaysTypedNotSent(t *testing.T) {
	d, _, a := imageLauncherDesk(t)
	a.change(func(s *fakePaneState) { s.Keeps = true })
	id := stagedIDOf(t, stageThrough(t, d, "", testPNG(t)))
	if status, says := sayThrough(t, d, withPhotos("look", id)); status != http.StatusConflict || says != textFromWindow.imagesNotSent() {
		t.Errorf("%d %q", status, says)
	}
	if !launcherBoxHeld(d) || returns(a) != 1 {
		t.Errorf("late %v, %d returns", launcherBoxHeld(d), returns(a))
	}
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
