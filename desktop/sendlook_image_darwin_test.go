package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// FXSENDLOOKR1's image rows, on a Mac only: the image drop pastes its paths as several lines, which tmux pastes only
// while it can read the pane's #{bracket_paste_flag} (tmux 3.7 and later, as the Mac's own tmux is). A Linux runner's
// tmux is older, so the paste is never taken there, and images are a Mac's alone in 1.26 (imagesHere). The O3 rows stay
// in sendlook_image_unix_test.go. FXCIPORT moved these here.

// sendLookImageDesk is a native install's desk as TestADeskOnANativeInstallTakesTextKeysAndDictation starts it, made a
// desk that takes images as imagePaneDesk makes its own: engine hire hire01 in its sandbox, a profile that lets it take
// them, its session s1 in /work/api, the core alone, imagePaneDesk's short waits. Its stand-in draws Claude Code's box.
// The stand-in's folder.
func sendLookImageDesk(t *testing.T) (r *sendLookDesk, folder string) {
	t.Helper()
	imagesOn(t)
	saved, settle, wait, every, confirm := host, phoneTextSettle, imageAttachWait, imageLookEvery, imageConfirmWait
	host, phoneTextSettle, imageAttachWait, imageLookEvery, imageConfirmWait = nil, time.Millisecond, 3*time.Second, 20*time.Millisecond, time.Second
	apart, clearWait, watchEvery, watchFor, stop := boxClearApart, boxClearWait, lateWatchEvery, lateWatchFor, stopWait
	boxClearApart, boxClearWait, lateWatchEvery, lateWatchFor, stopWait = 80*time.Millisecond, 200*time.Millisecond, 40*time.Millisecond, time.Second, time.Second
	t.Cleanup(func() {
		host, phoneTextSettle, imageAttachWait, imageLookEvery, imageConfirmWait = saved, settle, wait, every, confirm
		boxClearApart, boxClearWait, lateWatchEvery, lateWatchFor, stopWait = apart, clearWait, watchEvery, watchFor, stop
	})
	r, heard := startSendLookStandIn(t, nativePlace, sendLookDeskOptions{id: "hire01", session: "s1", cwd: "/work/api", noMac: true,
		// Generation 2 since FXSTARTBELOW: at 1 the desk is told to restart before it takes images (imagePaneDesk).
		before: func(string) { deskProfileAt(t, "hire01", "; smolcorp-profile 2\n") },
		row:    func(h *Hire) { h.Name, h.Folder, h.Sandboxed = "ada", keptPath("/work/api"), true },
	}, func(folder, support string) {
		writeFile(t, filepath.Join(folder, sendLookScreen), "")
		writeFile(t, filepath.Join(folder, sendLookKeepIn), deskTempFolder(support, "hire01"))
	})
	folder = filepath.Dir(heard)
	untilHolds(t, "the stand-in's box drawn", func() bool { return strings.Contains(r.screen(), "? for shortcuts") })
	return r, folder
}

// standInState is how the stand-in's box went (pane.json beside it), once it has been quiet a little.
func standInState(t *testing.T, folder string) fakePaneState {
	t.Helper()
	time.Sleep(300 * time.Millisecond)
	var s fakePaneState
	data, err := os.ReadFile(filepath.Join(folder, "pane.json"))
	if err != nil || json.Unmarshal(data, &s) != nil {
		t.Fatalf("the stand-in's state: %v", err)
	}
	return s
}

// An image sent through the office's image drop into a native install's desk lands: its path pasted alone, bracketed,
// its placeholder in the box, then the words and Return, sent once the box shows empty; and the desk stays.
func TestAnImageLandsInANativeInstallsDesk(t *testing.T) {
	r, folder := sendLookImageDesk(t)
	ids := stagedOnPane(t, r.d, 1)
	if status, says := sayThrough(t, r.d, withPhotos("look", ids...)); status != http.StatusNoContent {
		t.Fatalf("sent: %d %q; the pane:\n%s", status, says, r.screen())
	}
	s := standInState(t, folder)
	if !slices.Equal(s.Sent, []string{"[Image #1] look"}) || len(s.Dropped) != 0 || len(s.Cut) != 0 || s.Images != 1 {
		t.Errorf("sent %q, dropped %q, cut %q, images %d", s.Sent, s.Dropped, s.Cut, s.Images)
	}
	if heard := readIn(folder, "heard"); !strings.HasPrefix(heard, "\x1b[200~\"/") || !strings.Contains(heard, ".png\"\x1b[201~") {
		t.Errorf("the path's paste: %q", heard)
	}
	if !hasSession(r.d, "s1") {
		t.Error("the image dropped the desk")
	}
	usedUp(t, r.d, ids...)
	noSending(t, r.d)
}

// A shell job in front of a native desk's Claude Code at the moment each of the image drop's looks runs: the send is
// refused with words, nothing reaches the job, and the desk stays. Before the paste, nothing went: the image is given
// back. Once its path was pasted, the words say it went into the box.
func TestAnImageIntoADeskWithAShellInFrontIsRefusedAtEachLookAndKeepsIt(t *testing.T) {
	for _, c := range []struct {
		moment, look, says string
		pasted             bool
		// next is what the desk's next send is told under the late mark the paste left (boxFirst's read of its box):
		// its job's screen, no box, is the agent behind; its placeholders still showing are a box that holds them.
		next string
	}{
		{frontGone, "lookAtBox before the paste (its screen not a box)", deskNotInFront, false, ""},
		{frontDrawn, "attachImages' paste job (its box still drawn)", deskNotInFront, false, ""},
		{frontReading, "lookAtBox in the wait for the attach", photoWordsBehind, true, deskNotInFront},
		{frontAttached, "sendAfterAttach before the words", photoWordsBehind, true, photoLateHeld},
	} {
		t.Run(c.moment, func(t *testing.T) {
			r, folder := sendLookImageDesk(t)
			ids := stagedOnPane(t, r.d, 1)
			putInFront(t, folder, c.moment)
			if status, says := sayThrough(t, r.d, withPhotos("look", ids...)); status != http.StatusConflict || says != c.says {
				t.Errorf("%s: %d %q, want %d %q; the pane:\n%s", c.look, status, says, http.StatusConflict, c.says, r.screen())
			}
			if !fileExists(filepath.Join(folder, "front-ready")) {
				t.Fatalf("%s: no job went in front", c.look)
			}
			if !hasSession(r.d, "s1") {
				t.Errorf("%s: the send dropped a desk whose start pane's own process still runs", c.look)
			}
			s := standInState(t, folder)
			if typed := readIn(folder, "front-heard"); typed != "" || len(s.Sent) != 0 {
				t.Errorf("%s: the job in front was given %q, the stand-in sent %q", c.look, typed, s.Sent)
			}
			heard := readIn(folder, "heard")
			if c.pasted {
				// The path's paste alone: no words, no Return.
				if !strings.HasPrefix(heard, "\x1b[200~\"/") || !strings.HasSuffix(heard, ".png\"\x1b[201~") || strings.Contains(heard, "look") {
					t.Errorf("%s: the stand-in heard %q", c.look, heard)
				}
				usedUp(t, r.d, ids...)
				// Its box is left to the late mark (boxLeftHeld): the next send to it reads the box first, and is held
				// there, nothing typed (RT126SENDLOOKR1 N1).
				if r.d.lateHeld(r.tab) == nil {
					t.Fatalf("%s: its box isn't left to the late mark", c.look)
				}
				if status, says := plainSay(t, r.d, "next"); status != http.StatusConflict || says != c.next {
					t.Errorf("%s: the next send: %d %q, want %d %q", c.look, status, says, http.StatusConflict, c.next)
				}
				if r.d.lateHeld(r.tab) == nil {
					t.Errorf("%s: the next send dropped the late mark", c.look)
				}
				if typed, after, s := readIn(folder, "front-heard"), readIn(folder, "heard"), standInState(t, folder); typed != "" || after != heard || len(s.Sent) != 0 {
					t.Errorf("%s: the next send reached the job (%q) or the stand-in (%q), sent %q", c.look, typed, strings.TrimPrefix(after, heard), s.Sent)
				}
			} else {
				if heard != "" {
					t.Errorf("%s: the stand-in heard %q", c.look, heard)
				}
				stillStaged(t, r.d, ids...)
			}
			noSending(t, r.d)
		})
	}
}
