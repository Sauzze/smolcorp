package desktop

import (
	"errors"
	"log"
	"net/http"
	"regexp"
	"strings"
	"time"
)

// The image paste and its Return, for a Claude Code desk in a tmux pane (IMG3b, the image drop's design §5.4 steps
// 2–5). Claude Code turns a bracketed paste of image paths into [Image #N] placeholders once it has read every file,
// and while it reads it drops any Return it is sent (§2). So the send goes in steps, each a short job on the key worker
// under the send's « sending » mark, and no Return goes while a read can be open:
//  1. the box is read with its escapes (a faint suggestion isn't words): only an empty box, not asking, with no image
//     already opening, is pasted into;
//  2. one bracketed paste of the paths alone, each "<path>" on its own line;
//  3. the box is read every imageLookEvery until it shows exactly as many placeholders as images, the same on two
//     reads with nothing opening (attached); anything else seen twice (not attached); a menu (asked); or imageAttachWait
//     passes (late, an empty box included, with or without « Pasting… »: never taken as not attached);
//  4. attached: Smolcorp's copies deleted and the look after the attach made; then the words as a text paste, whose
//     Return Claude Code holds itself, and Return;
//  5. the box is read again until it is empty (sent, or queued while it works) for up to imageConfirmWait.
//
// What the screen reads are worth: a desk can draw its own box, so they decide only what stays inside that desk (a
// « sent » for its own message, an early delete of its own inbox files). Paths, the inbox, the class and the caller
// come from the core's records alone.

var (
	// imageAttachWait is how long a send waits for its images' placeholders: a first image's read on a busy Mac
	// included. imageLookEvery is how often the box is read meanwhile, imageConfirmWait how long the box is watched
	// for the message to go once Return went. Variables for the tests.
	imageAttachWait  = 10 * time.Second
	imageLookEvery   = 100 * time.Millisecond
	imageConfirmWait = 2 * time.Second
)

const (
	photoBoxHeld      = "Its input box has something in it. Open its terminal and send or clear it, then try again."
	photoStillOpening = "An image is still opening in this desk. Try again in a moment."
	photoNoBox        = "Its input box isn't showing, so nothing was sent: open its terminal to see why, then try again."
	photoNoPaste      = "This desk's terminal isn't taking a paste now, so nothing was sent. Look at the desk, then try again."
	photoNotAttached  = "The image didn't attach, so nothing was sent. What went in is still in its input box: open its terminal and clear it."
	photoLate         = "The desk took too long to open the image. Nothing was sent."
	photoOpenToClear  = "Open its terminal to send or clear it."
	// photoWordsUntyped: the images attached, and the terminal didn't take the words' paste, so none went in.
	photoWordsUntyped = "Its images went into its input box, and your words couldn't be pasted after them, so nothing was sent. Open its terminal to send or clear the box."
	// photoAskedFirst: the images attached, and the desk asked before the words were typed, so they never were. The
	// window's says where to answer as windowAnswerFirst does.
	photoAskedFirst       = "Its images went into its input box, then it asked you something, so nothing else was typed or sent. Answer it on the deck, then open its terminal to send or clear the box."
	windowPhotoAskedFirst = "Its images went into its input box, then it asked you something, so nothing else was typed or sent. Answer it above, then open its terminal to send or clear the box."
	// photoWordsBehind: the images were pasted, then something came in front of the desk's agent in its terminal
	// (agentAway's errDeskBehind), so the words and Return weren't sent; the images may be in its box (boxLeftHeld).
	photoWordsBehind = "Its images went into its input box, then something came in front of it in its terminal, so your words weren't sent. Open its terminal to send or clear the box."
)

// behindAfterPaste is a send's answer once its images were pasted: a desk with something in front of its agent
// (deskNotInFront, which says nothing was sent) is told its images went into its box all the same (FXSENDLOOKR1, O1).
func behindAfterPaste(status int, why string) (int, string) {
	if why == deskNotInFront {
		return status, photoWordsBehind
	}
	return status, why
}

// imagesNotSent is what's said when the images attached, and the message didn't go: typed, not sent, and how to see to it.
func (from textFrom) imagesNotSent() string { return from.typedNotSent() + " " + photoOpenToClear }

// askedFirst is what's said when the images attached and the desk asked before the words: where to answer, as
// answerFirst says it.
func (from textFrom) askedFirst() string {
	if from == textFromWindow {
		return windowPhotoAskedFirst
	}
	return photoAskedFirst
}

// boxKind is what a read of a desk's input box found.
type boxKind int

const (
	boxGone  boxKind = iota // no box: a shell, Claude Code's « ! » mode, a screen half drawn
	boxMenu                 // a question or a menu where the box was
	boxEmpty                // nothing typed: empty, or Claude Code's suggestion
	boxHolds                // something in it
)

// boxRead is a read of a desk's input box: its kind, what it holds (plain text, its lines joined), how many images'
// placeholders that is when it is nothing else, and whether the footer says an image is opening. hides is a footer that
// can stand where « Pasting… » would (the exit confirm, cc@60280846), and bare a box with nothing under it (boxGone):
// either may hide a read still open (IMG3d). hookOnly is a menu only the hook says, its screen showing none
// (lookAtBox): it may have been put away, or answered, over what a send left in the box (RT126IMG3D N1).
type boxRead struct {
	kind     boxKind
	text     string
	images   int
	pasting  bool
	hides    bool
	bare     bool
	hookOnly bool
}

// pastingHiders are what a footer says that can stand above « Pasting… »: Claude Code's exit confirm (« Press Ctrl-C
// again to exit »). The Studio's recorded screens may add others.
var pastingHiders = []string{"again to exit"}

// imagePlaceholders is a box of placeholders alone, Claude Code's [Image #N] for each image it read, one space apart;
// imagePlaceholder is one of them (the GM ledger takes them out, ownerPrompt).
var (
	imagePlaceholders = regexp.MustCompile(`^\[Image #[0-9]+\]( \[Image #[0-9]+\])*$`)
	imagePlaceholder  = regexp.MustCompile(`\[Image #[0-9]+\]`)
)

// readBox reads a capture taken with its escapes as the image send takes it: by the window's structure
// (paneBottomOf), never its words, with the footer's « Pasting… » and a box with no footer read as one half drawn.
func readBox(capture string) boxRead {
	text, styles, ok := paneUnstyle(capture)
	if !ok {
		styles = nil
	}
	return readBoxStyled(text, styles)
}

// readBoxStyled is readBox of a screen's text and its runes' styles (nil: not known), as a launcher reads its own.
func readBoxStyled(text string, styles []paneCell) boxRead {
	b := paneBottomOf(text)
	if paneAsking(b) {
		return boxRead{kind: boxMenu}
	}
	if !b.hasBox {
		return boxRead{kind: boxGone}
	}
	read, footer := boxRead{kind: boxHolds}, false
	for _, line := range b.footer {
		footer = footer || !paneBlank(line)
		read.pasting = read.pasting || strings.Contains(line, "Pasting…")
		for _, hider := range pastingHiders {
			read.hides = read.hides || strings.Contains(strings.ToLower(line), hider)
		}
	}
	if !footer {
		return boxRead{kind: boxGone, bare: true}
	}
	first, _ := paneAfterSelector(b.box[0])
	lines := append([]string{first}, b.box[1:]...)
	for i := range lines {
		lines[i] = paneTrim(lines[i])
	}
	read.text = strings.Join(lines, "\n")
	switch {
	case paneOnlySuggested(b, styles), len(b.box) == 1 && (first == "" || paneTryPlaceholder(first)):
		read.kind, read.text = boxEmpty, ""
	case imagePlaceholders.MatchString(strings.Join(lines, " ")):
		// A narrow box wraps its placeholders onto lines of their own, broken where a space was (RT126IMG3B O5).
		read.images = strings.Count(read.text, "[Image #")
	}
	return read
}

// lookAtBox reads aim's input box as one job under mark (inTabAs), asking read as a menu. Whether the agent is still in
// front is asked by the jobs that type, each in its own job (toAgent's rule), and here only when no box shows: a shell
// in front is then the agent gone (410), never « no box » (RT126IMG3BR1 O3).
func (d *Deck) lookAtBox(mark *sendingMark, aim typeAim, session string) (boxRead, int, string) {
	var read boxRead
	status, why := d.inTabAs(mark, aim.name, func(t Tab) error {
		if _, ok := t.(*launcherTab); ok {
			// A launcher's window: its own read of its screen, one word (IMG3c).
			_, id, _ := splitTab(aim.name)
			var err error
			read, err = d.lookAtLauncherBox(id, launcherBoxWait)
			return err
		}
		pane, ok := paneOf(t)
		if !ok || pane.kind != "tmux" {
			return errUnsupported
		}
		capture, err := pane.styledScreen()
		if err != nil {
			return err
		}
		read = readBox(capture)
		if read.kind == boxGone && !read.bare {
			if err := pane.agentAway(aim.agent); err != nil {
				return err
			}
		}
		return nil
	})
	if status >= http.StatusBadRequest {
		return boxRead{}, status, why
	}
	if d.deskState(session) == Asking && read.kind != boxMenu {
		read = boxRead{kind: boxMenu, hookOnly: true}
	}
	return read, 0, ""
}

// attachImages is §5.4 steps 2–5 for a send that holds mark on a tmux pane: see the top of this file. settle gives the
// images back while nothing was pasted; once their paste went, they are used (photosUsed), deleted once attached or
// once their read is known over, and kept (to the late watch or the sweep) while it may still be open, the box then
// left to the late mark (boxLeftHeld). asked is a desk seen asking before anything was pasted: nothing settled, the
// caller's to give back or keep held, as for a desk the hook says asks (RT126IMG3B O3).
func (d *Deck) attachImages(from textFrom, aim typeAim, mark *sendingMark, sending photoSending, words string, settle func(photoSending)) (status int, why string, asked bool) {
	// A late mark an earlier send left is settled first: two clear reads (§5.4 step 7).
	if _, status, why := d.boxFirst(mark, aim.name); status != 0 {
		settle(sending)
		return status, why, false
	}
	before, status, why := d.lookAtBox(mark, aim, sending.session)
	if status == 0 {
		switch before.kind {
		case boxMenu:
			return http.StatusConflict, from.answerFirst(), true
		case boxGone:
			status, why = http.StatusConflict, photoNoBox
		case boxHolds:
			status, why = http.StatusConflict, photoBoxHeld
		}
		if before.pasting || before.hides && before.kind == boxEmpty {
			status, why = http.StatusConflict, photoStillOpening
		}
	}
	if status == 0 && d.stopped(mark) {
		status, why = http.StatusConflict, photoStopped
	}
	if status != 0 {
		settle(sending)
		return status, why, false
	}
	// The look after the attach compares with now, just before the paste: never with a send held for long, or another
	// send's (RT126IMG3A O7).
	sending.look = sending.look.again()
	quoted := make([]string, len(sending.paths))
	for i, path := range sending.paths {
		quoted[i] = `"` + path + `"`
	}
	paths := strings.Join(quoted, "\n")
	var result pasteResult
	var failure error
	tried := false
	status, why = d.inTabAs(mark, aim.name, func(t Tab) error {
		pane, ok := paneOf(t)
		if !ok {
			return errUnsupported
		}
		// Asked in the paste's own job: the agent may have left since the box was read (RT126IMG3B O2).
		if err := pane.agentAway(aim.agent); err != nil {
			return err
		}
		tried = true
		// The paths are the core's: a prompt they end up in is never the owner's terminal line.
		d.coreTypes(aim.name, paths)
		// Bracketed even for one image, so it reaches Claude Code as a paste, never as keys.
		result, failure = pane.phoneText(paths, true)
		return failure
	})
	switch {
	case !tried, result == pasteNotTaken:
		settle(sending)
		if !tried {
			return status, why, false
		}
		return http.StatusConflict, photoNoPaste, false
	case result != pasteDone:
		// tmux may have pasted before it failed: the read may be open.
		d.photosUsed(sending)
		d.boxLeftHeld(aim.name, sending)
		if failed, said, ok := phoneTextFailure(failure); ok {
			return failed, said, false
		}
		if status < http.StatusBadRequest {
			status, why = http.StatusBadGateway, pasteUnsaid
		}
		return status, why, false
	}
	d.photosUsed(sending)
	switch status, why = d.waitForAttach(from, aim, mark, sending); {
	case status == 0:
	case why == photoNotAttached:
		// The read is over: what was given goes now.
		d.photosGone(sending)
		d.boxLeftHeld(aim.name, sending)
		return status, why, false
	default:
		d.boxLeftHeld(aim.name, sending)
		status, why = behindAfterPaste(status, why)
		return status, why, false
	}
	d.photosGone(sending)
	d.lookAfterAttach(sending.look)
	status, why = d.sendAfterAttach(from, aim, mark, sending, words)
	return status, why, false
}

// waitForAttach is step 3: 0 once the box shows exactly the images' placeholders on two reads in a row, with nothing
// opening; otherwise why the send ends, nothing pressed. One read is one job: the key worker is free between them.
func (d *Deck) waitForAttach(from textFrom, aim typeAim, mark *sendingMark, sending photoSending) (int, string) {
	deadline := time.Now().Add(imageAttachWait)
	var last *boxRead
	for time.Now().Before(deadline) {
		time.Sleep(imageLookEvery)
		// Your stop ends the wait: no text, no Return (§5.4 step 1).
		if d.stopped(mark) {
			return http.StatusConflict, photoStopped
		}
		read, status, why := d.lookAtBox(mark, aim, sending.session)
		switch {
		case status != 0:
			return status, why
		case read.kind == boxMenu:
			return http.StatusConflict, from.answerFirst()
		case read.kind == boxEmpty, read.bare:
			// Opening, or a footer above « Pasting… » hides it, or a box with no footer may: waited for, never taken
			// as not attached (RT126IMG3BR1 O4).
			last = nil
			continue
		}
		if settled, attached := read.settles(last, len(sending.paths)); attached {
			return 0, ""
		} else if settled {
			return http.StatusConflict, photoNotAttached
		}
		last = &read
	}
	return http.StatusGatewayTimeout, photoLate
}

// settles is whether read, a box that isn't empty, ends a wait for images placeholders after last (the read before it,
// nil for none): the same twice in a row with nothing opening, and attached when it is exactly their placeholders.
// Neither under a footer that can hide « Pasting… » (RT126IMG3D O6). A pane's wait and a launcher's (waitForImages).
func (read boxRead) settles(last *boxRead, images int) (settled, attached bool) {
	if last == nil || *last != read || read.pasting || read.hides {
		return false, false
	}
	return true, read.images == images
}

// sendAfterAttach is steps 4 and 5 once the images attached: the words as today's text paste, then Return (claimed as
// any Return of the phone's text is), then the box watched until it's empty. Anything else: typed, not sent, the box
// left to the late mark.
func (d *Deck) sendAfterAttach(from textFrom, aim typeAim, mark *sendingMark, sending photoSending, words string) (int, string) {
	id := sending.session
	var notSent, asked, stop, untyped bool
	var failure error
	status, why := d.inTabAs(mark, aim.name, func(t Tab) error {
		pane, ok := paneOf(t)
		if _, launcher := t.(*launcherTab); !ok && !launcher {
			return errUnsupported
		}
		// A launcher is its agent's own process: it is there while its window is.
		if ok {
			if err := pane.agentAway(aim.agent); err != nil {
				return err
			}
		}
		if d.deskState(id) == Asking {
			notSent, asked = true, true
			return nil
		}
		// Stopped before the words: none typed, no Return. Once they are, the stop changes nothing (§5.4 step 1).
		if d.stopped(mark) {
			notSent, stop = true, true
			return nil
		}
		// Noted only once they will be typed: words never typed are the owner's to type in its terminal, and that
		// prompt is then theirs (RT126IMG3BR1 N1).
		d.coreTypes(aim.name, words)
		if words != "" {
			// A text paste: Claude Code holds a Return sent during it, and presses it itself.
			result, err := d.phoneText(aim.name, t, aim.agent, words, isPhoneLines(words), func() SessionState { return d.deskState(id) })
			if err != nil || result != pasteDone {
				// Not taken, refused before the terminal was asked (a failure with no error), or failed short of the
				// paste (load-buffer, say: an error that isn't errPasteFailed): none of it went in (RT126IMG3DR1 O4).
				notSent, failure = true, err
				untyped = result == pasteNotTaken || result == pasteFailed && !errors.Is(err, errPasteFailed)
				return nil
			}
			time.Sleep(phoneTextSettle)
		}
		if !d.claimReturn(id) {
			notSent = true
			return nil
		}
		if err := t.Press(press(Enter)); err != nil {
			d.mu.Lock()
			delete(d.lastReturn, id)
			d.mu.Unlock()
			notSent, failure = true, err
		}
		return nil
	})
	if status >= http.StatusBadRequest || notSent {
		d.boxLeftHeld(aim.name, sending)
		if failed, said, ok := phoneTextFailure(failure); ok {
			return failed, said
		}
		if status >= http.StatusBadRequest {
			return behindAfterPaste(status, why)
		}
		switch {
		case asked:
			// Nothing of the owner's typed: not « typed, not sent », and not kept as heard (heardOwner).
			return http.StatusConflict, from.askedFirst()
		case stop:
			return http.StatusConflict, photoStopped
		case untyped:
			// Not taken: nothing of the words went in (RT126IMG3BR2 O2).
			return http.StatusConflict, photoWordsUntyped
		}
		return http.StatusConflict, from.imagesNotSent()
	}
	// Sent only once its box is seen empty: its Return may have gone into a read the words began (§5.4 step 5).
	for deadline := time.Now().Add(imageConfirmWait); time.Now().Before(deadline); {
		time.Sleep(imageLookEvery)
		read, status, _ := d.lookAtBox(mark, aim, id)
		if status != 0 || read.kind == boxMenu {
			break
		}
		if read.kind == boxEmpty && !read.pasting {
			return http.StatusNoContent, ""
		}
	}
	log.Printf("photo: %s's images attached, and its box didn't empty after Return", id)
	d.boxLeftHeld(aim.name, sending)
	return http.StatusConflict, from.imagesNotSent()
}
