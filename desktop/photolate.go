package desktop

import (
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"time"
)

// The late mark and the stop (IMG3d, the image drop's design §5.4 steps 1 and 7). A send with images can end while
// Claude Code's read may still be open, or with something of the send's left in the desk's box: Late, Asked meanwhile,
// Stopped, Not attached, a paste tmux couldn't confirm, and typed but not sent. Then the desk keeps a late mark
// (d.boxHeld) as its « sending » mark clears, so the read is never finished into and nothing is sent with what it left:
//   - every way that types or presses into the desk reads its box first (boxFirst), each read one short job on the key
//     worker: inTab's funnel through toAgent (the keys, Send and Accept included, the buttons, dictation, typeText),
//     the mic's start, a queued effort (it waits), mail's typer (it waits with words) and a new send with images;
//   - the mark drops only on two clear reads at least boxClearApart apart: an empty box, nothing opening, and no footer
//     that can hide « Pasting… » (the exit confirm). Anything else refuses with words, but a menu on its screen, which
//     each way meets as it does today (a menu's keys answer it; typing is refused by its own check): one only the hook
//     says lets only Interrupt, Reject and the picks through;
//   - Interrupt and Reject always go: no text and no Return into the box;
//   - after Late, Asked, Stopped or an unconfirmed paste the files are kept, and the late watch reads the box every
//     lateWatchEvery for lateWatchFor: the read seen over (two clear reads, or two of placeholders with nothing
//     opening) deletes them, and the look after the attach is made once placeholders were seen. Otherwise the 30-minute
//     sweep does.
//
// The mark ends by the box-clear rule, or the desk's end or fire. It lives in memory: a quit loses it.
//
// The stop: Interrupt or Reject on a desk a send has sets the send's stop. Its wait ends at its next look, with no text
// and no Return, « You stopped it, so nothing was sent. », and the key waits up to stopWait for the desk to be given
// back, then goes, past the late mark. A stop once the words' job began changes nothing: they go, or are typed.
//
// The screen reads are the desk's word about itself: each decides only what stays inside that desk.

var (
	// boxClearApart is how far apart two clear reads drop a late mark, boxClearWait how long a way into the desk waits
	// for the second once it saw the first. lateWatchEvery and lateWatchFor are the late watch's. stopWait is how long
	// a stop's key waits for the send it stopped to give the desk back. Variables for the tests.
	boxClearApart  = time.Second
	boxClearWait   = 1200 * time.Millisecond
	lateWatchEvery = time.Second
	lateWatchFor   = time.Minute
	stopWait       = time.Second
)

const (
	photoLateOpening    = "An image from your last message is still opening in this desk. Try again in a moment."
	photoLateHeld       = "An image from your last message reached its input box and wasn't sent. Open its terminal to send or clear it."
	photoStopped        = "You stopped it, so nothing was sent."
	mailWaitsALateImage = "waiting: an image from your last message is in its box"
)

// photoLateAsking is photoLateHeld where only its hook says it asks, and the box may be empty: interrupt, which ends
// that, is said too (RT126IMG3DR1 O3).
const photoLateAsking = "It may still be asking you something, and an image from your last message may be in its input box: interrupt it with esc, or open its terminal to answer it."

// errBoxLateHeld is a job for a tab a send left a late mark on after its way in read the box (inTabPast).
var errBoxLateHeld = errors.New("a send with images left this desk's box held")

// lateMark is a desk's box left held by a send: whose desk (for mail, as a sending mark), its agent, the send's images
// while they are kept for the watch (nil once they went), whether placeholders were seen, and when the first of the
// clear reads, and of the reads of placeholders, in a row now was taken (zero: none). With d.mu.
type lateMark struct {
	desk              sendingMark
	agent             Agent
	kept              *photoSending
	placed            bool
	clearAt, placedAt time.Time
}

// boxPass is what a job into a tab was let past: minds, a way that types or presses into the box, and late, the
// late mark its read let it go on under (a menu's), nil for none. A mark a send leaves meanwhile stops it.
type boxPass struct {
	minds bool
	late  *lateMark
}

// boxLeftHeld is a send that ended while Claude Code's read may still be open, or with something of the send's left
// in tab's box: the desk gets its late mark, set before the send's « sending » mark clears. While the send's files are
// still on record the read may be open: they're kept, and the late watch looks for the read's end.
func (d *Deck) boxLeftHeld(tab string, sending photoSending) {
	names := map[string]bool{}
	for _, path := range sending.paths {
		names[filepath.Base(path)] = true
	}
	d.mu.Lock()
	s := d.sessions.Get(sending.session)
	if s == nil {
		// The desk has ended: its files go with it (forgetEndedPhotos).
		d.mu.Unlock()
		return
	}
	late := &lateMark{desk: sendingMark{session: sending.session, hire: sending.hire}, agent: s.Agent}
	for _, sent := range d.photoSent {
		if sent.session == sending.session && names[sent.name] {
			kept := sending
			late.kept = &kept
			break
		}
	}
	if d.boxHeld == nil {
		d.boxHeld = map[string]*lateMark{}
	}
	d.boxHeld[tab] = late
	// The watch's pace and time are read here, by the send that leaves the mark, never by the watch: it runs on the
	// deck's rounds, which nobody waits for until the deck stops, and keeps to what it was started with (FXIMGRACE3).
	every, span := lateWatchEvery, lateWatchFor
	d.mu.Unlock()
	if late.kept != nil {
		d.rounds.run(func() { d.watchLate(tab, late, every, span) })
	}
}

// lateOn is tab's late mark, nil for none; a mark whose desk has ended goes. With d.mu.
func (d *Deck) lateOn(tab string) *lateMark {
	late := d.boxHeld[tab]
	if late != nil && d.sessions.Get(late.desk.session) == nil {
		delete(d.boxHeld, tab)
		return nil
	}
	return late
}

// lateHeld is lateOn without the lock.
func (d *Deck) lateHeld(tab string) *lateMark {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.lateOn(tab)
}

// readLate is one read of the box of tab, which late holds, for mark's send (nil: none) as one job: kept on late, and
// the mark dropped on the second clear read boxClearApart after the first, the send's kept files deleted once the read
// is seen over. A tab or agent gone drops it too. What was read, or why nothing was.
func (d *Deck) readLate(mark *sendingMark, tab string, late *lateMark) (boxRead, int, string) {
	read, status, why := d.lookAtBox(mark, typeAim{name: tab, agent: late.agent}, late.desk.session)
	now := time.Now()
	d.mu.Lock()
	if d.boxHeld[tab] != late {
		d.mu.Unlock()
		return read, status, why
	}
	if status == http.StatusGone || status == http.StatusNotFound {
		delete(d.boxHeld, tab)
		d.mu.Unlock()
		return read, status, why
	}
	if status != 0 {
		d.mu.Unlock()
		return read, status, why
	}
	clean := read.readsClear()
	placed := read.images > 0 && !read.pasting && !read.hides
	since := func(on bool, at time.Time) time.Time {
		switch {
		case !on:
			return time.Time{}
		case at.IsZero():
			return now
		}
		return at
	}
	late.clearAt, late.placedAt = since(clean, late.clearAt), since(placed, late.placedAt)
	late.placed = late.placed || placed
	over := clean && now.Sub(late.clearAt) >= boxClearApart
	files := late.kept
	if !over && !(placed && now.Sub(late.placedAt) >= boxClearApart) {
		files = nil
	}
	if files != nil {
		late.kept = nil
	}
	look := late.placed
	if over {
		delete(d.boxHeld, tab)
		// A new effort that waited for the box goes now (applyQueuedEffort).
		for _, s := range d.sessions.All() {
			if s.Tab == tab && s.PendingEffort != "" {
				d.changed()
				break
			}
		}
	}
	d.mu.Unlock()
	if files != nil {
		d.photosGone(*files)
		// Looked at only once its placeholders were seen: a read that never attached kept no copy anywhere.
		if look {
			d.lookAfterAttach(files.look)
		} else {
			log.Printf("photo: %s's box cleared with no image seen in it: its images were deleted", late.desk.session)
		}
	}
	return read, 0, ""
}

// readsClear is a read the box-clear rule counts: an empty box with its footer, nothing opening, and no footer that can hide
// « Pasting… ».
func (read boxRead) readsClear() bool { return read.kind == boxEmpty && !read.pasting && !read.hides }

// boxFirst is a way into tab past its late mark, for mark's send (nil: none): with no mark, nothing is read. Otherwise
// the box is read, each read one job: two clear reads boxClearApart apart drop the mark (waited for up to boxClearWait
// once the first is seen), and the way goes on; a menu lets it go on under the mark, to meet the desk's asking as it
// does today, but one only the hook says; anything else refuses it, the mark kept. The mark it goes on under, if any.
func (d *Deck) boxFirst(mark *sendingMark, tab string) (*lateMark, int, string) {
	deadline := time.Now().Add(boxClearWait)
	for {
		late := d.lateHeld(tab)
		if late == nil {
			return nil, 0, ""
		}
		read, status, why := d.readLate(mark, tab, late)
		switch {
		case status != 0:
			return late, status, why
		case d.lateHeld(tab) != late:
			continue // dropped by this read, or another send's since: looked at again
		case read.kind == boxMenu && read.hookOnly:
			// Only the hook says it asks: its menu may be put away or answered, and a Return would send what the
			// send left. Only Interrupt and Reject (stopTo), and the picks, which press into a menu they see, go
			// (RT126IMG3D N1).
			return late, http.StatusConflict, photoLateAsking
		case read.kind == boxMenu:
			return late, 0, ""
		case read.readsClear():
			d.mu.Lock()
			wait := time.Until(late.clearAt.Add(boxClearApart))
			d.mu.Unlock()
			if time.Now().Add(wait).After(deadline) {
				return late, http.StatusConflict, photoLateOpening
			}
			time.Sleep(wait)
		case read.kind == boxGone && !read.bare:
			return late, http.StatusConflict, photoNoBox
		case read.kind == boxHolds && !read.pasting:
			return late, http.StatusConflict, photoLateHeld
		default:
			// « Pasting… », an empty box under a footer that can hide it, or one with no footer at all.
			return late, http.StatusConflict, photoLateOpening
		}
	}
}

// watchLate is the late watch for late, tab's mark, whose send's files are kept: a read every every (lateWatchEvery),
// for up to span (lateWatchFor), as boxLeftHeld read them, until they went or the mark did.
func (d *Deck) watchLate(tab string, late *lateMark, every, span time.Duration) {
	end := time.Now().Add(span)
	for time.Now().Before(end) {
		select {
		case <-d.rounds.stopped:
			return
		case <-time.After(every):
		}
		d.mu.Lock()
		on := d.boxHeld[tab] == late && late.kept != nil
		d.mu.Unlock()
		if !on {
			return
		}
		_, _, _ = d.readLate(nil, tab, late)
	}
}

// lateMailWaits is mail's typer into h's desk under its late mark: whether it waits, its box read first as any way in
// is. It never fails or drops a mail: it waits, with words, for its usual round.
func (d *Deck) lateMailWaits(h Hire) bool {
	type held struct {
		tab   string
		desk  sendingMark
		place *liveSession
	}
	var marks []held
	d.mu.Lock()
	for tab := range d.boxHeld {
		if late := d.lateOn(tab); late != nil {
			desk := late.desk
			marks = append(marks, held{tab, desk, d.markPlace(&desk)})
		}
	}
	d.mu.Unlock()
	for _, m := range marks {
		if !markHas(&m.desk, m.place, h) {
			continue
		}
		if _, status, _ := d.boxFirst(nil, m.tab); status != 0 {
			return true
		}
	}
	return false
}

// lateMarkedHire is whether a late mark holds the box of the hire whose id is id, by its id alone (claimToFire).
func (d *Deck) lateMarkedHire(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	for tab := range d.boxHeld {
		if late := d.lateOn(tab); late != nil && id != "" && late.desk.hire == id {
			return true
		}
	}
	return false
}

// stopSending is Interrupt or Reject on tab while a send has it: the send's stop set, and the desk waited for, up to
// stopWait. false: the send still has it.
func (d *Deck) stopSending(tab string) bool {
	d.mu.Lock()
	mark := d.sending[tab]
	if mark != nil {
		mark.stop = true
	}
	d.mu.Unlock()
	for deadline := time.Now().Add(stopWait); mark != nil; time.Sleep(10 * time.Millisecond) {
		d.mu.Lock()
		taken := d.sending[tab] == mark
		d.mu.Unlock()
		if !taken {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
	return true
}

// stopped is whether mark's send was stopped (stopSending).
func (d *Deck) stopped(mark *sendingMark) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return mark != nil && mark.stop
}
