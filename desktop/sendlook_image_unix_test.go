//go:build !windows

package desktop

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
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

// readIn is what file beside the stand-in holds ("" for none).
func readIn(folder, file string) string {
	data, _ := os.ReadFile(filepath.Join(folder, file))
	return string(data)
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
