package desktop

import (
	"net/http"
	"strings"
	"time"
)

// The image paste into a launcher's window (IMG3c, the image drop's design §5.4 step 6): Mac plain hires in their
// sandbox, and every Claude Code session started with `smolcorp run`, the GM by hand included. The launcher holds the
// screen, so it reads its box, pastes the paths and waits for their placeholders there, by attachImages' rules, and
// answers one word (pasteImages, launcherlook.go), never the screen's text. The rest is attachImages' order: the look
// noted again just before the paste, the images used once pasted, deleted with the look after the attach once
// attached, then the words and Return as today's text into the launcher, and a look at its box that confirms. A late
// mark reads its box by its look's word (lookAtBox), as it reads a pane's.
//
// What its answers are worth: the launcher runs as the session's own process, so its word about its screen is that
// session's word about itself, and decides only what stays inside that desk. Paths, the class and the caller come from
// the core's records. Only a process with the hook key connects as a launcher; desks don't hold it.

// attachLauncherImages is attachImages for a send that holds mark on a launcher's window: the same outcomes, words and
// settling (attachImages).
func (d *Deck) attachLauncherImages(from textFrom, aim typeAim, mark *sendingMark, sending photoSending, words string, settle func(photoSending)) (status int, why string, asked bool) {
	if _, status, why := d.boxFirst(mark, aim.name); status != 0 {
		settle(sending)
		return status, why, false
	}
	if d.stopped(mark) {
		settle(sending)
		return http.StatusConflict, photoStopped, false
	}
	sending.look = sending.look.again()
	quoted := make([]string, len(sending.paths))
	for i, path := range sending.paths {
		quoted[i] = `"` + path + `"`
	}
	paths := strings.Join(quoted, "\n")
	var ask *launcherAsk
	status, why = d.inTabAs(mark, aim.name, func(t Tab) error {
		if _, ok := t.(*launcherTab); !ok {
			return errUnsupported
		}
		// The launcher can't see the hook: a desk it says asks is asked about first, nothing pasted.
		if d.deskState(sending.session) == Asking {
			asked = true
			return nil
		}
		d.coreTypes(aim.name, paths)
		_, id, _ := splitTab(aim.name)
		var err error
		ask, err = d.pasteImagesIntoLauncher(id, len(sending.paths), paths)
		return err
	})
	switch {
	case asked:
		return http.StatusConflict, from.answerFirst(), true
	case ask == nil:
		// Nothing reached the launcher.
		settle(sending)
		if status < http.StatusBadRequest {
			status, why = http.StatusBadGateway, pasteUnsaid
		}
		return status, why, false
	}
	word := d.waitForLauncherImages(ask, mark, sending.session)
	ask.done()
	// Nothing pasted: the images go back.
	refused := ""
	switch word {
	case imagesBoxBusy:
		refused = photoBoxHeld
	case imagesPasting:
		refused = photoStillOpening
	case imagesNoBox:
		refused = photoNoBox
	case imagesNotTaken, "":
		refused = photoNoPaste
	case imagesAsking:
		return http.StatusConflict, from.answerFirst(), true
	}
	if refused != "" {
		settle(sending)
		return http.StatusConflict, refused, false
	}
	d.photosUsed(sending)
	switch word {
	case imagesAttached:
		d.photosGone(sending)
		d.lookAfterAttach(sending.look)
		status, why = d.sendAfterAttach(from, aim, mark, sending, words)
		return status, why, false
	case imagesNotAttached:
		// The read is over: what was given goes now.
		d.photosGone(sending)
		status, why = http.StatusConflict, photoNotAttached
	case imagesAsked:
		status, why = http.StatusConflict, from.answerFirst()
	case imagesStopped:
		status, why = http.StatusConflict, photoStopped
	case launcherWentAway:
		// It went after the paths went down its stream: they may have landed.
		status, why = http.StatusBadGateway, pasteUnsaid
	default:
		status, why = http.StatusGatewayTimeout, photoLate
	}
	d.boxLeftHeld(aim.name, sending)
	return status, why, false
}

// launcherWentAway is waitForLauncherImages' word for a launcher gone before it answered.
const launcherWentAway = "gone"

// waitForLauncherImages waits for the launcher's word on ask, off the key worker. Your stop, or the hook saying the desk
// asks (which the launcher can't see), ends its wait (stopImages): the hook's ask then answers asked. No word by the
// launcher's own wait and a margin is late.
func (d *Deck) waitForLauncherImages(ask *launcherAsk, mark *sendingMark, session string) string {
	deadline := time.Now().Add(imageAttachWait + launcherPasteWait)
	stopped, asking := false, false
	for {
		select {
		case <-ask.answered:
			word, _ := ask.said()
			if word == imagesStopped && asking {
				return imagesAsked
			}
			return word
		case <-ask.tab.gone:
			return launcherWentAway
		case <-time.After(imageLookEvery):
		}
		if time.Now().After(deadline) {
			return imagesLate
		}
		if !stopped && (d.stopped(mark) || d.deskState(session) == Asking) {
			stopped, asking = true, !d.stopped(mark)
			_ = ask.tab.send(launcherCommand{StopImages: ask.number})
		}
	}
}
