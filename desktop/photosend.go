package desktop

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"unicode"
)

// Sending a message with images (IMG3a, the image drop's design §5.3 and §5.4 step 1). POST /talk/say and POST /dictate
// take "photos", the ids staging gave (photostage.go), beside text. The body is decoded once, and that one decode feeds
// every gate and the typing. Each id must be staged for this desk, by this caller, within its wait; the phone sends
// images over Tailscale only. Every check the card makes is made again before anything is typed (putStaged), and a
// refusal there answers with the card's words and leaves the ids staged. Each path the desk will be told is checked
// as Claude Code will read it. Then the desk is taken for the send (its « sending » mark): nothing else types into it
// meanwhile, and mail waits.
//
// A send settles each image it was given exactly once: pasted (photosUsed), refused before anything was typed
// (photosBack), or, held by the paste hold with its words (holdPhotos true from the 202), let go (holdPhotos false).
//
// The paste itself, the wait for its placeholders, the words and Return are photoattach.go's (§5.4 steps 2–5), for a
// desk in a tmux pane; a launcher's window reads its box, pastes and waits on its own screen (photolauncher.go).
//
// Mail typing into a hire, and a fire ending one, claim its desk for that while (claimDesk): a send with images to that
// desk is refused with the claim's own words, and a send with images that has the desk keeps mail waiting and the fire
// refused. Each takes its own mark first, then looks for the other's, under one lock each, so of two that start
// together at least one sees the other.

const (
	photoStillSending = "Still sending your last message to this desk."
	// photoSendGone is an id that isn't staged for this send any more: the page never marks a used one, so it says how
	// to start again (RT126IMG4 « A used id »).
	photoSendGone     = "An image in this message isn't waiting to be sent any more: take it out, then drop it in again."
	photosNotAList    = "Send photos as a list of the ids the images were given."
	photoWithSend     = "Images go only with Send: take them out to type without sending."
	photoDeskChanged  = "This desk changed while your message was on its way, so nothing was sent: try again."
	photoPathUnsafe   = "Smolcorp's folder on this Mac has a name Claude Code would read wrong, so nothing was sent."
	photoSendNotYet   = "This version of Smolcorp doesn't send images to this desk's terminal, so nothing was sent: take them out to send your words."
	sendOneObject     = "Send one object, with nothing after it."
	mailWaitsASending = "waiting: a message is being sent"
)

// photoMailTyping and photoBeingFired are a send refused while a claim has the desk (claimDesk, RT126IMG3AR1 O2, O3).
const (
	photoMailTyping = "A message from your team is being typed into this desk: send yours again in a moment."
	photoBeingFired = "This desk is being fired, so nothing was sent."
)

// errStillSending is a job for a tab another send has taken (inTabAs).
var errStillSending = errors.New("a message with images is being sent to this desk")

// sayBody is a /talk/say or /dictate body, decoded once: the words, Send or not (nil: not said), and the images'
// ids, with named whether the body has photos at all.
type sayBody struct {
	text   string
	send   *bool
	photos []string
	named  bool
}

// sayBodyOf reads body once and decodes it once. A body with anything after its object, which the decode would leave
// unread (RT126IMG3A O6), is refused, and so is one that names a field twice, in any case or escape
// (namesAFieldTwice, RT126SETUPHIRECASE), or has a key that is photos only by case or folding, alone or not, so no
// gate reads one spelling while the typing reads another. photos, when given, is a list of at most photosPerMessage
// texts. Anything else reads as today's decodeJSON reads it.
func sayBodyOf(body io.Reader) (sayBody, int, string) {
	data, err := io.ReadAll(body)
	if err != nil {
		data = nil
	}
	if trailsItsValue(data) {
		return sayBody{}, http.StatusBadRequest, sendOneObject
	}
	if namesAFieldTwice(data) {
		return sayBody{}, http.StatusBadRequest, sendFieldsOnce
	}
	given := decodeJSON(bytes.NewReader(data))
	for key := range given {
		if key != "photos" && foldedName(key) == foldedName("photos") {
			return sayBody{}, http.StatusBadRequest, photoFieldNamed
		}
	}
	said := sayBody{text: stringValue(given["text"])}
	if value, ok := given["send"].(bool); ok {
		said.send = &value
	}
	raw, named := given["photos"]
	if !named {
		return said, 0, ""
	}
	list, ok := raw.([]any)
	if !ok {
		return sayBody{}, http.StatusBadRequest, photosNotAList
	}
	if len(list) > photosPerMessage {
		return sayBody{}, http.StatusBadRequest, photoTooMany
	}
	for _, item := range list {
		id, ok := item.(string)
		if !ok {
			return sayBody{}, http.StatusBadRequest, photosNotAList
		}
		said.photos = append(said.photos, id)
	}
	said.named = true
	return said, 0, ""
}

// trailsItsValue is whether data has more after its first JSON value than white space. Data whose first value doesn't
// decode is left to the decode, which reads it as no fields at all.
func trailsItsValue(data []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(data))
	var first json.RawMessage
	if decoder.Decode(&first) != nil {
		return false
	}
	_, err := decoder.Token()
	return err != io.EOF
}

// typeMessage is a /talk/say or /dictate body typed into session id's desk for caller (r.phoneID): words alone as
// typeText types them, or with images (typeWithImages).
func (d *Deck) typeMessage(from textFrom, caller string, body sayBody, id string) (int, string) {
	if len(body.photos) == 0 {
		return d.typeText(from, body.text, id, body.send)
	}
	return d.typeWithImages(from, caller, body, id)
}

// typeWithImages is a message with images: the words' rules as typeText's (none is needed with images), Send only,
// the desk as typeTarget aims, its images put where it reads them with every check of the card's again (putStaged),
// from the same tab, at paths Claude Code reads whole; then held by the paste hold, or sent (sendImages).
func (d *Deck) typeWithImages(from textFrom, caller string, body sayBody, id string) (int, string) {
	if !photoOn {
		return http.StatusNotFound, notInThisVersion
	}
	d.mu.Lock()
	on := d.config.PhoneMicEnabled
	d.mu.Unlock()
	if from == textFromPhone && !on {
		return http.StatusForbidden, phoneTextOff
	}
	words := ""
	if flattenedPhoneText(body.text) != "" {
		var ok bool
		if words, ok = preparedPhoneText(body.text); !ok {
			return http.StatusBadRequest, phoneTextRefusal(body.text)
		}
		if runsInShell(words) {
			return http.StatusBadRequest, noBangPrompt
		}
	}
	// Type only would leave the images in its box unsent, where the next send with images is refused (§6).
	if body.send != nil && !*body.send {
		return http.StatusBadRequest, photoWithSend
	}
	aim, status, why := d.typeTarget(from, id)
	if why != "" {
		return status, why
	}
	if isPhoneLines(words) && !takesLinesAtAll(aim.name) {
		return http.StatusConflict, noLines
	}
	sending, status, why := d.putStagedFor(caller, id, aim, body.photos)
	if why != "" {
		return status, why
	}
	// Once the hold ends: everything checked again, then sent; while the desk asks, or another send or mail has it,
	// tried again later.
	again := func() (bool, string) {
		status, message, wait := d.sendHeld(from, aim, sending, words)
		if wait {
			return true, ""
		}
		if status >= http.StatusBadRequest {
			return false, message
		}
		return false, ""
	}
	if says := d.hold.held(&heldTyping{desk: aim.name, name: d.holdDeskName(id), try: again}); says != "" {
		d.holdPhotos(sending, true)
		return http.StatusAccepted, says
	}
	defer d.hold.end()
	status, why, busy := d.sendImages(from, aim, sending, words, d.photosBack)
	if busy {
		d.photosBack(sending)
	}
	return status, why
}

// putStagedFor is putStaged for session id's desk as aim aims at it, or the status and sentence that refuse it, the
// images given back: the tab the place was read from must be the one the words go to (RT126IMG2A O6), and each path
// one Claude Code reads whole.
func (d *Deck) putStagedFor(caller, id string, aim typeAim, ids []string) (photoSending, int, string) {
	sending, status, why := d.putStaged(caller, id, aim.agent, ids)
	if why == photoNotStaged {
		why = photoSendGone
	}
	if why != "" {
		return photoSending{}, status, why
	}
	if sending.tab != aim.name {
		d.photosBack(sending)
		return photoSending{}, http.StatusConflict, photoDeskChanged
	}
	for _, path := range sending.paths {
		if why := unpastablePath(path); why != "" {
			log.Printf("photo: an image for %s isn't sent: its path %s", id, why)
			d.photosBack(sending)
			return photoSending{}, http.StatusInternalServerError, photoPathUnsafe
		}
	}
	return sending, 0, ""
}

// sendHeld is a send the paste hold held, once the hold ended: the phone's switch, the desk aimed at again, from the
// same tab, with every check of the card's again, then sent. wait keeps it held, to be tried again, its images still
// its own: while the desk asks, or another send or mail has the desk (RT126IMG3A O5). Any other refusal lets its
// images go (holdPhotos false), as does a send that doesn't paste them.
func (d *Deck) sendHeld(from textFrom, was typeAim, sending photoSending, words string) (status int, why string, wait bool) {
	letGo := func(sending photoSending) { d.holdPhotos(sending, false) }
	// Phone text turned off while it waited: nothing of the phone's is typed then, its words' rule (RT126IMG3A N3).
	d.mu.Lock()
	on := d.config.PhoneMicEnabled
	d.mu.Unlock()
	if from == textFromPhone && !on {
		letGo(sending)
		return http.StatusForbidden, phoneTextOff, false
	}
	aim, status, why := d.typeTarget(from, sending.session)
	if status == http.StatusConflict && why == from.answerFirst() {
		return status, why, true
	}
	if why == "" && aim.name != was.name {
		status, why = http.StatusConflict, photoDeskChanged
	}
	if why == "" {
		var target imageTarget
		if target, status, why = d.photoPlaceOf(sending.session, aim.agent); why == "" && (target.tab != aim.name || target.photoPlace != sending.place) {
			status, why = http.StatusConflict, photoDeskChanged
		}
	}
	if why != "" {
		letGo(sending)
		return status, why, false
	}
	// A menu on its screen the hook doesn't say yet: waited for with one read and no mark, so a fire is never refused
	// for a send that only waits (RT126IMG3BR1 O2).
	if read, status, _ := d.lookAtBox(nil, aim, sending.session); status == 0 && read.kind == boxMenu {
		return http.StatusConflict, from.answerFirst(), true
	}
	status, why, busy := d.sendImages(from, aim, sending, words, letGo)
	return status, why, busy
}

// sendImages is a send with images once every gate passed: the desk taken for it, its « sending » mark, from the first
// thing typed to the last look, cleared on every way out. settle gives the images back if they weren't pasted: photosBack
// for a send answered now, holdPhotos false for one the hold held. busy is a desk another send, mail or a fire has, or
// one seen asking before anything was pasted: nothing typed and nothing settled, the caller's to settle or keep held.
//
// A tmux pane's send is attachImages' (§5.4 steps 2–5), each step a job through d.inTabAs(mark, aim.name, …). A
// launcher's window does steps 2–4 on its own screen (attachLauncherImages, IMG3c). Any other tab types nothing, and
// the images go back.
func (d *Deck) sendImages(from textFrom, aim typeAim, sending photoSending, words string, settle func(photoSending)) (status int, why string, busy bool) {
	mark, why := d.markSendingSaid(aim.name, sending)
	if mark == nil {
		return http.StatusConflict, why, true
	}
	defer d.clearSending(aim.name, mark)
	// A desk seen asking before the paste is a busy one: a held send waits for it, as for a desk the hook says asks.
	switch kind, _, _ := splitTab(aim.name); kind {
	case "tmux":
		return d.attachImages(from, aim, mark, sending, words, settle)
	case "launcher":
		return d.attachLauncherImages(from, aim, mark, sending, words, settle)
	}
	settle(sending)
	return http.StatusConflict, photoSendNotYet, false
}

// sendingMark is a desk taken by a send with images: its session, and its engine hire's id if it is one, for mail;
// stop, set by your Interrupt or Reject (stopSending), with d.mu.
type sendingMark struct {
	session, hire string
	stop          bool
}

// markSending takes tab for sending, if no other send has it and no claim is on its desk: markSendingSaid.
func (d *Deck) markSending(tab string, sending photoSending) (*sendingMark, bool) {
	mark, _ := d.markSendingSaid(tab, sending)
	return mark, mark != nil
}

// markSendingSaid takes tab for sending, or says why not: another send has it, or mail typed into its desk or a fire
// ending it claims it (claimDesk, RT126IMG3A N2), each in its own words. The mark is taken, and the claims read, in one
// lock take; claimDesk claims first and reads the marks after.
func (d *Deck) markSendingSaid(tab string, sending photoSending) (*sendingMark, string) {
	d.mu.Lock()
	if d.sending[tab] != nil {
		d.mu.Unlock()
		return nil, photoStillSending
	}
	if d.sending == nil {
		d.sending = map[string]*sendingMark{}
	}
	mark := &sendingMark{session: sending.session, hire: sending.hire}
	d.sending[tab] = mark
	place, claims := d.markPlace(mark), maps.Clone(d.deskClaims)
	d.mu.Unlock()
	for h, words := range claims {
		if markHas(mark, place, *h) {
			d.clearSending(tab, mark)
			return nil, words
		}
	}
	return mark, ""
}

// clearSending gives tab back, if mark still has it. A new effort that waited for the desk goes then (applyQueuedEffort).
func (d *Deck) clearSending(tab string, mark *sendingMark) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.sending[tab] != mark {
		return
	}
	delete(d.sending, tab)
	for _, s := range d.sessions.All() {
		if s.Tab == tab && s.PendingEffort != "" {
			d.changed()
			return
		}
	}
}

// typesInto is whether a job for the send holding mark (nil: none) may go into tab now: when no send has it, or this one.
func (d *Deck) typesInto(mark *sendingMark, tab string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	held := d.sending[tab]
	return held == nil || held == mark
}

// markPlace is where mark's session works, nil once it has gone. With the lock held.
func (d *Deck) markPlace(mark *sendingMark) *liveSession {
	if s := d.sessions.Get(mark.session); s != nil {
		return &liveSession{Folder: s.Folder, Project: s.Project}
	}
	return nil
}

// markHas is whether the desk mark has is the one h works at: its own hire's, or a session working where h does (at
// place), as the pump tells a question (mailDeckAsking). Without the lock: it resolves links on disk.
func markHas(mark *sendingMark, place *liveSession, h Hire) bool {
	return mark.hire != "" && mark.hire == h.ID || place != nil && works(*place, h)
}

// sendingTo is whether a send with images has the desk h works at (markHas).
func (d *Deck) sendingTo(h Hire) bool {
	type marked struct {
		mark  *sendingMark
		place *liveSession
	}
	var marks []marked
	d.mu.Lock()
	for _, mark := range d.sending {
		marks = append(marks, marked{mark, d.markPlace(mark)})
	}
	d.mu.Unlock()
	return slices.ContainsFunc(marks, func(m marked) bool { return markHas(m.mark, m.place, h) })
}

// mailTypeIn is the pump's typing of a hire's message through typeIn (mailTypeIntoHire): the hire's desk claimed for
// it while it types, so no send with images starts there meanwhile (markSending); and while a send with images has
// that desk, or its box is held by one's late mark and doesn't read clear (lateMailWaits), it waits with words, not an
// attempt: never failed or dropped for it.
func (d *Deck) mailTypeIn(typeIn func(Hire, string, func() bool) mailResult) func(Hire, string, func() bool) mailResult {
	return func(h Hire, text string, commit func() bool) mailResult {
		release, free := d.claimDesk(h, photoMailTyping)
		defer release()
		if !free {
			return mailResult{Outcome: mailWaiting, Note: mailWaitsASending}
		}
		if d.lateMailWaits(h) {
			return mailResult{Outcome: mailWaiting, Note: mailWaitsALateImage}
		}
		return typeIn(h, text, commit)
	}
}

// claimDesk claims the desk h works at for mail typed into it, or a fire that ends it (RT126IMG3AR1 O3: its tmux
// « /exit », its window's close), so no send with images starts there meanwhile: one that tries is refused with words.
// free is false while a send with images has that desk already (sendingTo). release ends the claim, on every way out.
func (d *Deck) claimDesk(h Hire, words string) (release func(), free bool) {
	claim := &h
	d.mu.Lock()
	if d.deskClaims == nil {
		d.deskClaims = map[*Hire]string{}
	}
	d.deskClaims[claim] = words
	d.mu.Unlock()
	release = func() {
		d.mu.Lock()
		delete(d.deskClaims, claim)
		d.mu.Unlock()
	}
	return release, !d.sendingTo(h)
}

// claimToFire is claimDesk for a fire of h, by its id alone: only a send to its own desk is waited for, never one to
// another session working where it does.
func (d *Deck) claimToFire(h Hire) (release func(), free bool) {
	return d.claimDesk(Hire{ID: h.ID}, photoBeingFired)
}

// unpastablePath is why Claude Code wouldn't read path whole as one image's, or "": it must be absolute, and hold no
// quote, backslash or control character (the paste quotes it), and no space before "/" or "'", where Claude Code's
// paste splits a line into paths (§5.3: a space before a quote or a drive's "X:\" is covered by the first two). Any
// space JavaScript's \s knows counts, a no-break space included (RT126IMG3A O8): refused, never typed back.
func unpastablePath(path string) string {
	switch {
	case !filepath.IsAbs(path):
		return "isn't absolute"
	case strings.ContainsAny(path, "\"\\"):
		return "holds a quote or a backslash"
	case strings.ContainsFunc(path, func(r rune) bool { return unicode.IsControl(r) || r == '\u2028' || r == '\u2029' }):
		return "holds a control character"
	case spaceBeforeSplit(path):
		return "has a space where Claude Code splits paths"
	}
	return ""
}

// spaceBeforeSplit is whether path has a space before a "/" or a "'": any of JavaScript's \s, which is Go's
// unicode.IsSpace with the byte order mark.
func spaceBeforeSplit(path string) bool {
	previous := 'x'
	for _, r := range path {
		if (r == '/' || r == '\'') && (unicode.IsSpace(previous) || previous == '\ufeff') {
			return true
		}
		previous = r
	}
	return false
}
