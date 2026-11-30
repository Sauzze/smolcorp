//go:build !windows

package desktop

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// Rows of photolauncher_test.go that play a Mac's image drop where its checks are Unix's (photo_unix_test.go says which, and
// why Windows runs none of them): FXCIPORT moved them here.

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
