package desktop

import (
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// The late mark and the stop (IMG3d, the image drop's design §5.4 steps 1 and 7, §8.8's stop and §8.9), against the
// stand-in pane of photoattach_test.go: this test program run as `tmux`. No agent, no terminal, no tmux server.

// lateOnPane leaves s1's desk under a late mark: a send of one image whose read never ends (Late, 504), its copy kept.
func lateOnPane(t *testing.T, d *Deck, pane *imagePane) []string {
	t.Helper()
	pane.change(t, func(s *fakePaneState) { s.Takes = "never" })
	saved := imageAttachWait
	imageAttachWait = 300 * time.Millisecond
	defer func() { imageAttachWait = saved }()
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusGatewayTimeout || says != photoLate {
		t.Fatalf("late: %d %q", status, says)
	}
	if !lateMarked(d) {
		t.Fatal("no late mark")
	}
	return ids
}

// lateMarked is whether s1's desk has a late mark.
func lateMarked(d *Deck) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.boxHeld[paneTab()] != nil
}

// readEnds makes the stand-in's read end at its next look, attaching as Claude Code does.
func readEnds(t *testing.T, pane *imagePane) {
	t.Helper()
	pane.change(t, func(s *fakePaneState) { s.Takes, s.Open = "attach", 0 })
}

// plainSay is plain words sent to s1 through the router, as the window.
func plainSay(t *testing.T, d *Deck, words string) (int, string) {
	t.Helper()
	returnsForgotten(d)
	return sayThrough(t, d, `{"text":"`+words+`"}`)
}

// §8.9: a 504, then plain words: nothing is typed while the image still opens, nor while its placeholders sit in the
// box; once the box reads clear twice, boxClearApart apart, the mark drops and the words go.
func TestALateSendHoldsItsBoxUntilItReadsClear(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	lateOnPane(t, d, pane)
	calls := len(pane.now(t).Calls)
	if status, says := plainSay(t, d, "next"); status != http.StatusConflict || says != photoLateOpening {
		t.Errorf("« Pasting… »: %d %q", status, says)
	}
	// A new send with images is the same way in: refused, nothing pasted, its images still staged.
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("again", ids...)); status != http.StatusConflict || says != photoLateOpening {
		t.Errorf("images, « Pasting… »: %d %q", status, says)
	}
	stillStaged(t, d, ids...)
	readEnds(t, pane)
	if status, says := plainSay(t, d, "next"); status != http.StatusConflict || says != photoLateHeld {
		t.Errorf("its placeholders: %d %q", status, says)
	}
	if status, says := sayThrough(t, d, withPhotos("again", ids...)); status != http.StatusConflict || says != photoLateHeld {
		t.Errorf("images, its placeholders: %d %q", status, says)
	}
	stillStaged(t, d, ids...)
	if s := pane.now(t); len(s.Calls) != calls || !lateMarked(d) {
		t.Errorf("typed %q, marked %v", s.Calls[calls:], lateMarked(d))
	}
	// You clear it in its terminal.
	pane.change(t, func(s *fakePaneState) { s.Box = "" })
	start := time.Now()
	if status, says := plainSay(t, d, "next"); status != http.StatusNoContent {
		t.Fatalf("clear: %d %q", status, says)
	}
	if took := time.Since(start); took < boxClearApart {
		t.Errorf("dropped after %v, before two reads %v apart", took, boxClearApart)
	}
	if s := pane.now(t); !slices.Equal(s.Sent, []string{"next"}) || lateMarked(d) {
		t.Errorf("sent %q, marked %v", s.Sent, lateMarked(d))
	}
}

// §8.9 and RT126IMGDR2 O1: the exit confirm over an empty box can hide « Pasting… »: the mark stays. One clear read then
// a held box keeps it too. Only two clear reads with no such footer drop it.
func TestAFooterThatCanHidePastingKeepsTheMark(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	lateOnPane(t, d, pane)
	pane.change(t, func(s *fakePaneState) { s.Reading, s.Footer = nil, "  Press Ctrl-C again to exit" })
	if status, says := plainSay(t, d, "next"); status != http.StatusConflict || says != photoLateOpening || !lateMarked(d) {
		t.Errorf("the exit confirm: %d %q, marked %v", status, says, lateMarked(d))
	}
	pane.change(t, func(s *fakePaneState) { s.Footer, s.HoldAfter, s.Hold = "", s.Looks+2, "[Image #1] " })
	if status, says := plainSay(t, d, "next"); status != http.StatusConflict || says != photoLateHeld || !lateMarked(d) {
		t.Errorf("clear, then held: %d %q, marked %v", status, says, lateMarked(d))
	}
	pane.change(t, func(s *fakePaneState) { s.Box = "" })
	if status, says := plainSay(t, d, "next"); status != http.StatusNoContent || lateMarked(d) {
		t.Errorf("clear twice: %d %q, marked %v", status, says, lateMarked(d))
	}
	if s := pane.now(t); !slices.Equal(s.Sent, []string{"next"}) {
		t.Errorf("sent %q", s.Sent)
	}
	// Step 2 too: an empty box under the exit confirm is an image still opening, nothing pasted.
	pane.change(t, func(s *fakePaneState) { s.Footer = "  Press Ctrl-C again to exit" })
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusConflict || says != photoStillOpening {
		t.Errorf("step 2: %d %q", status, says)
	}
	stillStaged(t, d, ids...)
}

// §5.4 step 7 and §8.9: the late watch deletes a late send's copy only once two reads, boxClearApart apart, show the
// read over (placeholders with nothing opening), and makes the look after the attach then; the mark stays while they
// sit in the box. A watch past lateWatchFor leaves the copy to the sweep.
func TestTheLateWatchDeletesOnlyOnceTheReadIsSeenOver(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	lateWatchFor = 0
	lateOnPane(t, d, pane)
	d.mu.Lock()
	late := d.boxHeld[paneTab()]
	d.mu.Unlock()
	readEnds(t, pane)
	if read, status, _ := d.readLate(nil, paneTab(), late); status != 0 || read.images != 1 {
		t.Fatalf("one read: %d %+v", status, read)
	}
	if kept := inboxOf(t); len(kept) != 1 {
		t.Errorf("after one read: kept %v", kept)
	}
	time.Sleep(boxClearApart)
	if _, status, _ := d.readLate(nil, paneTab(), late); status != 0 {
		t.Fatalf("two reads: %d", status)
	}
	if kept := inboxOf(t); len(kept) != 0 || !lateMarked(d) {
		t.Errorf("after two reads: kept %v, marked %v", kept, lateMarked(d))
	}
	if photo := d.photoTaking("s1", deskTyping{OK: true}, Claude); !photo.OK {
		t.Errorf("the look after the attach: %+v", photo)
	}
	// The watch itself: once the read ends, it does the same by itself.
	pane.change(t, func(s *fakePaneState) { s.Box = "" })
	if status, says := plainSay(t, d, "x"); status != http.StatusNoContent {
		t.Fatalf("cleared: %d %q", status, says)
	}
	lateWatchFor = pane.wait(3 * time.Second)
	lateOnPane(t, d, pane)
	readEnds(t, pane)
	pane.waitFor(t, "the watch's delete", func() bool { return len(inboxOf(t)) == 0 })
	// Past its time, it reads no more: the copy is left to the sweep.
	pane.change(t, func(s *fakePaneState) { s.Box = "" })
	if status, says := plainSay(t, d, "y"); status != http.StatusNoContent {
		t.Fatalf("cleared again: %d %q", status, says)
	}
	// The watch's time stays short, the time around it stretched: a watch past its time has ended before the read
	// does, and one that went on has the reads to delete (RT126IMGRACE N2).
	lateWatchFor = 100 * time.Millisecond
	lateOnPane(t, d, pane)
	time.Sleep(pane.wait(200 * time.Millisecond))
	readEnds(t, pane)
	time.Sleep(pane.wait(300 * time.Millisecond))
	if kept := inboxOf(t); len(kept) != 1 {
		t.Errorf("past its time: kept %v", kept)
	}
}

// §5.4 step 7 and §8.9: mail under the late mark waits with its words, never failed or dropped, and goes once the box
// reads clear.
func TestMailUnderALateMarkWaitsThenGoes(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	lateOnPane(t, d, pane)
	typed := 0
	mail := d.mailTypeIn(func(Hire, string, func() bool) mailResult { typed++; return mailResult{Outcome: mailSent} })
	h := Hire{ID: "hire01", Name: "ada", Folder: keptPath("/work/api")}
	if got := mail(h, "hi", func() bool { return true }); got.Outcome != mailWaiting || got.Note != mailWaitsALateImage || typed != 0 {
		t.Errorf("held: %+v, typed %d", got, typed)
	}
	readEnds(t, pane)
	if got := mail(h, "hi", func() bool { return true }); got.Outcome != mailWaiting || got.Note != mailWaitsALateImage || typed != 0 {
		t.Errorf("its placeholders: %+v, typed %d", got, typed)
	}
	pane.change(t, func(s *fakePaneState) { s.Box = "" })
	if got := mail(h, "hi", func() bool { return true }); got.Outcome != mailSent || typed != 1 || lateMarked(d) {
		t.Errorf("clear: %+v, typed %d, marked %v", got, typed, lateMarked(d))
	}
	d.mu.Lock()
	claims := len(d.deskClaims)
	d.mu.Unlock()
	if claims != 0 {
		t.Errorf("%d claims left", claims)
	}
}

// §5.4 step 7 and §8.9: under the mark, Interrupt and Reject always go, with no text and no Return; Send, Up, a button
// and the mic's start are refused while the box holds what the send left; a menu's keys go while it asks, the mark
// kept; and a queued effort waits for the box, then goes once the mark drops.
func TestKeysUnderTheLateMark(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	lateOnPane(t, d, pane)
	readEnds(t, pane)
	for _, action := range []string{"esc", "reject"} {
		if status, says := d.Perform(action, "s1", url.Values{}); status != http.StatusNoContent {
			t.Errorf("%s: %d %q", action, status, says)
		}
	}
	escapes := pane.now(t).Calls
	if n := len(slices.DeleteFunc(slices.Clone(escapes), func(c string) bool { return !strings.HasSuffix(c, "Escape") })); n != 2 {
		t.Errorf("escapes %q", escapes)
	}
	for _, action := range []string{"send", "accept", "up", "mic"} {
		returnsForgotten(d)
		if status, says := d.Perform(action, "s1", url.Values{"phase": {"down"}}); status != http.StatusConflict || says != photoLateHeld {
			t.Errorf("%s: %d %q", action, status, says)
		}
	}
	if status, _ := d.Perform("effort", "s1", url.Values{"level": {"high"}}); status >= http.StatusBadRequest {
		t.Fatalf("effort: %d", status)
	}
	// Typed, if at all, from a round of its own: given time to.
	time.Sleep(pane.wait(200 * time.Millisecond))
	d.mu.Lock()
	pending := d.sessions.Get("s1").PendingEffort
	d.mu.Unlock()
	if pending != "high" {
		t.Errorf("the effort: pending %q", pending)
	}
	if s := pane.now(t); len(s.Calls) != len(escapes) || len(s.Sent) != 0 {
		t.Errorf("typed or pressed %q", s.Calls[len(escapes):])
	}
	pane.change(t, func(s *fakePaneState) { s.Menu = true })
	for _, action := range []string{"down", "accept"} {
		returnsForgotten(d)
		if status, says := d.Perform(action, "s1", url.Values{}); status != http.StatusNoContent || !lateMarked(d) {
			t.Errorf("a menu's %s: %d %q, marked %v", action, status, says, lateMarked(d))
		}
	}
	pane.change(t, func(s *fakePaneState) { s.Menu, s.Box = false, "" })
	if status, says := plainSay(t, d, "go on"); status != http.StatusNoContent {
		t.Fatalf("clear: %d %q", status, says)
	}
	pane.waitFor(t, "the effort", func() bool {
		return slices.ContainsFunc(pane.now(t).Calls, func(c string) bool { return strings.Contains(c, "/effort high") })
	})
}

// §5.4 step 1 and §8.8: Interrupt during the wait stops the send: « You stopped it », no words, no Return; the key
// waits for the desk to be given back, and its Escape goes then. Smolcorp's copy is kept, the box left to the mark.
func TestAStopEndsTheWaitWithNothingSent(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.change(t, func(s *fakePaneState) { s.Takes = "never" })
	ids := stagedOnPane(t, d, 1)
	sent := alongside(t, func() (int, string) { return sayThrough(t, d, withPhotos("look", ids...)) })
	if !pane.waitFor(t, "the paste", func() bool { return pane.now(t).Reading != nil }) {
		t.FailNow()
	}
	start := time.Now()
	if status, says := d.Perform("esc", "s1", url.Values{}); status != http.StatusNoContent {
		t.Errorf("esc: %d %q", status, says)
	}
	noSending(t, d)
	status, says := sent()
	if status != http.StatusConflict || says != photoStopped || time.Since(start) > stopWait {
		t.Errorf("the send: %d %q after %v", status, says, time.Since(start))
	}
	s := pane.now(t)
	if last := s.Calls[len(s.Calls)-1]; !strings.HasSuffix(last, "Escape") || pressed(s) != 1 || strings.Contains(s.Box, "look") || len(s.Cut) != 0 {
		t.Errorf("calls %q, box %q, cut %q", s.Calls, s.Box, s.Cut)
	}
	if kept := inboxOf(t); len(kept) != 1 || !lateMarked(d) {
		t.Errorf("kept %v, marked %v", kept, lateMarked(d))
	}
	usedUp(t, d, ids...)
}

// RT126IMG3BR1 O3: no box where its agent was, and its shell in front: the agent has gone (410, its session ended),
// never « no box ». Nothing pasted, the images still staged.
func TestAShellWhereTheBoxWasIsTheAgentGone(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	pane.shellInFront(t)
	pane.change(t, func(s *fakePaneState) { s.Bang = true })
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusGone {
		t.Errorf("%d %q", status, says)
	}
	if s := pane.now(t); len(s.Calls) != 0 {
		t.Errorf("pasted %q", s.Calls)
	}
	stillStaged(t, d, ids...)
}

// RT126IMG3BR1 O2: a held send that finds a menu its hook doesn't say yet waits with one read and no mark: a fire's
// claim then isn't what it meets.
func TestAHeldSendSeenAskingWaitsWithoutTheDesk(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	aim, _, why := d.typeTarget(textFromWindow, "s1")
	if why != "" {
		t.Fatal(why)
	}
	ids := stagedOnPane(t, d, 1)
	sending, _, why := d.putStagedFor(officeWindowID, "s1", aim, ids)
	if why != "" {
		t.Fatal(why)
	}
	pane.change(t, func(s *fakePaneState) { s.Menu = true })
	release, _ := d.claimToFire(Hire{ID: "hire01"})
	defer release()
	if status, says, wait := d.sendHeld(textFromWindow, aim, sending, "look"); status != http.StatusConflict || says != windowAnswerFirst || !wait {
		t.Errorf("%d %q %v", status, says, wait)
	}
	noSending(t, d)
}

// RT126IMG3BR2 O2: the words' paste not taken once the images attached: nothing of them went in, so not « typed, not
// sent »; kept as heard, as the core noted them.
func TestWordsTheTerminalDidntTakeAreNeverCalledTyped(t *testing.T) {
	d, pane := imagePaneDesk(t, true)
	pane.change(t, func(s *fakePaneState) { s.BracketGoes = true })
	ids := stagedOnPane(t, d, 1)
	words := "two\nlines"
	status, says := d.typeMessage(textFromWindow, officeWindowID, sayBody{text: words, photos: ids, named: true}, "s1")
	if status != http.StatusConflict || says != photoWordsUntyped {
		t.Fatalf("%d %q", status, says)
	}
	if s := pane.now(t); strings.Contains(s.Box, "lines") || pressed(s) != 0 {
		t.Errorf("typed %q, box %q", s.Calls, s.Box)
	}
	before := len(d.owner.all())
	d.heardOwner(textFromWindow, true, "s1", words, status, says)
	if lines := d.owner.all(); len(lines) != before+1 {
		t.Errorf("heard %d", len(lines)-before)
	}
}

// RT126IMG3BR2 O4: the words are noted as the core's before they are typed: a paste that went in and then failed
// leaves them noted, so their prompt is never the terminal's.
func TestTheWordsAreNotedBeforeTheyAreTyped(t *testing.T) {
	d, pane := imagePaneDesk(t, true)
	aim, _, why := d.typeTarget(textFromWindow, "s1")
	if why != "" {
		t.Fatal(why)
	}
	pane.change(t, func(s *fakePaneState) { s.FailWords, s.Box = true, "[Image #1] " })
	mark, ok := d.markSending(paneTab(), photoSending{session: "s1", hire: "hire01"})
	if !ok {
		t.Fatal("not taken")
	}
	status, says := d.sendAfterAttach(textFromWindow, aim, mark, photoSending{session: "s1", hire: "hire01"}, "keep the header")
	d.clearSending(paneTab(), mark)
	if status < http.StatusBadRequest || !strings.Contains(pane.now(t).Box, "keep the header") {
		t.Fatalf("%d %q, box %q", status, says, pane.now(t).Box)
	}
	before := len(d.owner.all())
	promptIn(t, d, "s1", paneTab(), "[Image #1] keep the header")
	if lines := d.owner.all(); len(lines) != before {
		t.Errorf("kept as the terminal's: %+v", lines[before:])
	}
}

// §5.4 step 7: the mark ends with its desk.
func TestALateMarkEndsWithItsDesk(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	lateOnPane(t, d, pane)
	d.Ingest(map[string]any{"hook_event_name": "SessionEnd", "session_id": "s1", "cwd": "/work/api"}, "claude", paneTab(), "", 20)
	if late := d.lateHeld(paneTab()); late != nil || lateMarked(d) {
		t.Errorf("still marked after its desk ended: %+v", late)
	}
}

// §5.4 step 1: a stop that comes once the images attached, before the words' job: none of them typed, no Return,
// « You stopped it », the box left to the mark.
func TestAStopBeforeTheWordsTypesNone(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	aim, _, why := d.typeTarget(textFromWindow, "s1")
	if why != "" {
		t.Fatal(why)
	}
	pane.change(t, func(s *fakePaneState) { s.Box = "[Image #1] " })
	mark, ok := d.markSending(paneTab(), photoSending{session: "s1", hire: "hire01"})
	if !ok {
		t.Fatal("not taken")
	}
	d.mu.Lock()
	mark.stop = true
	d.mu.Unlock()
	status, says := d.sendAfterAttach(textFromWindow, aim, mark, photoSending{session: "s1", hire: "hire01"}, "look")
	d.clearSending(paneTab(), mark)
	if status != http.StatusConflict || says != photoStopped {
		t.Errorf("%d %q", status, says)
	}
	if s := pane.now(t); len(s.Calls) != 0 || strings.Contains(s.Box, "look") || !lateMarked(d) {
		t.Errorf("typed %q, box %q, marked %v", s.Calls, s.Box, lateMarked(d))
	}
}

// RT126IMG3D N1: under a late mark, a menu only the hook says (put away in its terminal, or answered there or by
// Accept, its hook not caught up) lets nothing that types or presses Return into the box: Send, Accept and a button
// get 409, nothing typed or sent, the mark kept, with words that say it may still ask and that esc goes (RT126IMG3DR1
// O3). Interrupt still goes. A menu on its screen lets its keys go (TestKeysUnderTheLateMark).
func TestAMenuOnlyTheHookSaysLetsNothingIntoAHeldBox(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	layout, err := parseLayout([]byte(`{"rows": [{"buttons": [{"id": "custom-status", "text": "/status"}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	d.config.Layout = layout
	d.mu.Unlock()
	lateOnPane(t, d, pane)
	readEnds(t, pane)
	asksAt(d, paneTab(), 30)
	calls := len(pane.now(t).Calls)
	for _, c := range []struct {
		action string
		query  url.Values
	}{{"send", url.Values{}}, {"accept", url.Values{}}, {"button", url.Values{"button": {"custom-status"}}}} {
		returnsForgotten(d)
		if status, says := d.Perform(c.action, "s1", c.query); status != http.StatusConflict || says != photoLateAsking {
			t.Errorf("%s: %d %q", c.action, status, says)
		}
	}
	if s := pane.now(t); len(s.Calls) != calls || len(s.Sent) != 0 || !lateMarked(d) {
		t.Errorf("typed or pressed %q, sent %q, marked %v", s.Calls[calls:], s.Sent, lateMarked(d))
	}
	if status, says := d.Perform("esc", "s1", url.Values{}); status != http.StatusNoContent {
		t.Errorf("esc: %d %q", status, says)
	}
	if s := pane.now(t); len(s.Calls) != calls+1 || !strings.HasSuffix(s.Calls[calls], "Escape") || len(s.Sent) != 0 {
		t.Errorf("esc: %q, sent %q", s.Calls[calls:], s.Sent)
	}
}

// IMG3D Decision 5 (RT126IMG3D O1): a late read whose placeholders were never seen, its box then read clear twice
// (the read refused, or the box cleared in its terminal): Smolcorp's copy goes, and no look after the attach is made,
// so the desk is never marked as keeping its images elsewhere.
func TestABoxClearedWithNoImageSeenMarksNothingElsewhere(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	// Its own temp folder is there to be looked at, with no image kept in it.
	if err := os.MkdirAll(deskTempFolder(supportDir, "hire01"), 0o700); err != nil {
		t.Fatal(err)
	}
	lateOnPane(t, d, pane)
	pane.change(t, func(s *fakePaneState) { s.Reading, s.Box = nil, "" })
	if status, says := plainSay(t, d, "next"); status != http.StatusNoContent || lateMarked(d) {
		t.Fatalf("clear twice: %d %q, marked %v", status, says, lateMarked(d))
	}
	if kept := inboxOf(t); len(kept) != 0 {
		t.Errorf("kept %v", kept)
	}
	d.mu.Lock()
	elsewhere := d.photoElsewhere["s1"]
	d.mu.Unlock()
	if photo := d.photoTaking("s1", deskTyping{OK: true}, Claude); elsewhere || !photo.OK {
		t.Errorf("marked elsewhere %v: %+v", elsewhere, photo)
	}
}

// §5.4 step 1 (RT126IMG3D O1): a stop that comes after step 2's look, before the paste: nothing pasted, the images
// given back, never used.
func TestAStopBeforeThePastePastesNothing(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	aim, _, why := d.typeTarget(textFromWindow, "s1")
	if why != "" {
		t.Fatal(why)
	}
	ids := stagedOnPane(t, d, 1)
	sending, _, why := d.putStagedFor(officeWindowID, "s1", aim, ids)
	if why != "" {
		t.Fatal(why)
	}
	mark, ok := d.markSending(paneTab(), sending)
	if !ok {
		t.Fatal("not taken")
	}
	d.mu.Lock()
	mark.stop = true
	d.mu.Unlock()
	given := false
	status, says, _ := d.attachImages(textFromWindow, aim, mark, sending, "look", func(photoSending) { given = true })
	d.clearSending(paneTab(), mark)
	if status != http.StatusConflict || says != photoStopped || !given {
		t.Errorf("%d %q, given back %v", status, says, given)
	}
	if s := pane.now(t); len(s.Calls) != 0 || s.Reading != nil {
		t.Errorf("pasted %q", s.Calls)
	}
}

// RT126IMG3D O6: placeholders drawn while the exit confirm stands where « Pasting… » would are never taken as
// attached: the read may still be open, so the send is late, nothing typed or pressed after them, Smolcorp's copy kept.
func TestPlaceholdersUnderTheExitConfirmAreNeverTakenAsAttached(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	imageAttachWait = pane.wait(400 * time.Millisecond)
	pane.change(t, func(s *fakePaneState) { s.Takes, s.HoldAfter, s.Hold = "confirm", s.Looks+3, "[Image #1] " })
	ids := stagedOnPane(t, d, 1)
	if status, says := sayThrough(t, d, withPhotos("look", ids...)); status != http.StatusGatewayTimeout || says != photoLate {
		t.Errorf("%d %q", status, says)
	}
	if s := pane.now(t); pressed(s) != 0 || len(s.Sent) != 0 || strings.Contains(s.Box, "look") || s.Box != "[Image #1] " {
		t.Errorf("box %q, %q", s.Box, s.Calls)
	}
	if kept := inboxOf(t); len(kept) != 1 {
		t.Errorf("kept %v", kept)
	}
}

// RT126IMG3D O7: words refused before the terminal is asked (a failed paste with no error) once the images attached:
// none of them went in, so not « typed, not sent ».
func TestWordsRefusedBeforeThePasteAreNeverCalledTyped(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	aim, _, why := d.typeTarget(textFromWindow, "s1")
	if why != "" {
		t.Fatal(why)
	}
	pane.change(t, func(s *fakePaneState) { s.Box = "[Image #1] " })
	mark, ok := d.markSending(paneTab(), photoSending{session: "s1", hire: "hire01"})
	if !ok {
		t.Fatal("not taken")
	}
	status, says := d.sendAfterAttach(textFromWindow, aim, mark, photoSending{session: "s1", hire: "hire01"}, "look\a")
	d.clearSending(paneTab(), mark)
	if status != http.StatusConflict || says != photoWordsUntyped {
		t.Errorf("%d %q", status, says)
	}
	if s := pane.now(t); len(s.Calls) != 0 || s.Box != "[Image #1] " || !lateMarked(d) {
		t.Errorf("typed %q, box %q, marked %v", s.Calls, s.Box, lateMarked(d))
	}
}

// RT126IMG3DR1 O1: under a late mark, a real menu on the screen while the hook says it asks is answered from the deck:
// Down and Accept go (204), each its key, and the mark stays. Only a menu the hook says and the screen doesn't show is
// held (TestAMenuOnlyTheHookSaysLetsNothingIntoAHeldBox).
func TestARealMenuUnderALateMarkIsAnsweredWhileTheHookSaysItAsks(t *testing.T) {
	d, pane := imagePaneDesk(t, false)
	lateOnPane(t, d, pane)
	readEnds(t, pane)
	asksAt(d, paneTab(), 30)
	pane.change(t, func(s *fakePaneState) { s.Menu = true })
	before := pressed(pane.now(t))
	for _, action := range []string{"down", "accept"} {
		returnsForgotten(d)
		if status, says := d.Perform(action, "s1", url.Values{}); status != http.StatusNoContent || !lateMarked(d) {
			t.Errorf("a menu's %s: %d %q, marked %v", action, status, says, lateMarked(d))
		}
	}
	pane.waitFor(t, "both keys", func() bool { return pressed(pane.now(t)) >= before+2 })
	if s := pane.now(t); len(s.Sent) != 0 {
		t.Errorf("sent %q", s.Sent)
	}
}

// RT126IMG3DR1 O4: the words' buffer couldn't be loaded once the images attached: nothing of them went in, so not
// « typed, not sent », and no Return.
func TestWordsThatCouldntBeLoadedAreNeverCalledTyped(t *testing.T) {
	d, pane := imagePaneDesk(t, true)
	pane.change(t, func(s *fakePaneState) { s.FailLoad = true })
	ids := stagedOnPane(t, d, 1)
	status, says := d.typeMessage(textFromWindow, officeWindowID, sayBody{text: "look", photos: ids, named: true}, "s1")
	if status != http.StatusConflict || says != photoWordsUntyped {
		t.Fatalf("%d %q", status, says)
	}
	if s := pane.now(t); strings.Contains(s.Box, "look") || pressed(s) != 0 || len(s.Sent) != 0 {
		t.Errorf("typed %q, box %q", s.Calls, s.Box)
	}
}
