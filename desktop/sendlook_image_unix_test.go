//go:build !windows

package desktop

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// FXSENDLOOKR1: the image drop under FXSENDLOOK's fix 2, and a sandboxed desk's socket. A native install's desk, in a
// real tmux pane, takes an image as the image rows judge it (the paste, its placeholder, then the words and Return).
// With a shell job put in front of its Claude Code at the moment each of the image drop's three looks runs, the send
// is refused with words, nothing reaches the job, and the desk stays: before the paste, « nothing was sent »; once
// the images were pasted, that they went into its box (O1). A desk on a socket shaped as a sandboxed desk's is told
// apart by deskPaneRuns's own branch for it (O3).

// nativePlace is where Anthropic's installer puts Claude Code 2.1.332, under a home.
var nativePlace = filepath.Join(".local", "share", "claude", "versions", "2.1.332")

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

// putInFront has the stand-in in folder put a shell job in front of itself at moment (sendLookFronts); at once for
// gone and drawn, waited for until it's there and its screen drawn.
func putInFront(t *testing.T, folder, moment string) {
	t.Helper()
	writeFile(t, filepath.Join(folder, sendLookFront), moment)
	if moment == frontGone || moment == frontDrawn {
		untilHolds(t, "the job in front", func() bool { return fileExists(filepath.Join(folder, "front-ready")) })
		time.Sleep(150 * time.Millisecond)
	}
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

// readIn is what file beside the stand-in holds ("" for none).
func readIn(folder, file string) string {
	data, _ := os.ReadFile(filepath.Join(folder, file))
	return string(data)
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

// startSandboxShapedDesk is a native install's desk on a socket shaped as a sandboxed desk's, its row as its start
// writes it (sendLookDeskOptions.sandboxed), with deskPaneRuns's sandboxed branch said to see it run.
func startSandboxShapedDesk(t *testing.T) (r *sendLookDesk, folder string) {
	t.Helper()
	r, heard := startSendLookStandIn(t, nativePlace, sendLookDeskOptions{id: "sb01", sandboxed: true}, nil)
	pane, _, _ := strings.Cut(strings.TrimPrefix(r.tab, "tmux:"), "@")
	if runs, known := deskPaneRuns(r.socket, pane); !runs || !known || deskSocketID(r.socket, 0) != "sb01" {
		t.Fatalf("deskPaneRuns(%s, %s): runs %v, known %v", r.socket, pane, runs, known)
	}
	return r, filepath.Dir(heard)
}

// O3: a sandboxed desk's start pane whose process lives, a shell job in front: the office's text and a key are refused
// with the words, nothing reaches the job, and the desk stays.
func TestASandboxedDesksStartPaneWithAShellInFrontIsRefusedAndKept(t *testing.T) {
	r, folder := startSandboxShapedDesk(t)
	putInFront(t, folder, frontDrawn)
	if status, message := r.d.TypeWindowText("SENDLOOK-TEXT", "claude-1", nil); status != http.StatusConflict || message != deskNotInFront {
		t.Errorf("the office's text: %d %q", status, message)
	}
	if status, message := r.d.Perform("down", "claude-1", url.Values{}); status != http.StatusConflict || message != deskNotInFront {
		t.Errorf("a key: %d %q", status, message)
	}
	if typed, heard := readIn(folder, "front-heard"), heardNow(filepath.Join(folder, "heard")); typed != "" || heard != "" {
		t.Errorf("the job in front was given %q, the stand-in %q", typed, heard)
	}
	if !hasSession(r.d, "claude-1") {
		t.Error("a send dropped a sandboxed desk whose start pane's own process still runs")
	}
}

// O3: a sandboxed desk's native install in front takes the office's text, and stays.
func TestASandboxedDesksNativeInstallTakesText(t *testing.T) {
	r, folder := startSandboxShapedDesk(t)
	if status, message := r.d.TypeWindowText("SENDLOOK-TEXT", "claude-1", nil); status != http.StatusNoContent {
		t.Fatalf("the office's text: %d %q", status, message)
	}
	if got := heardNow(filepath.Join(folder, "heard")); !strings.Contains(got, "SENDLOOK-TEXT") || !strings.Contains(got, "\r") {
		t.Errorf("the text and its Return didn't land: %q", got)
	}
	if !hasSession(r.d, "claude-1") {
		t.Error("the text dropped the desk")
	}
}
