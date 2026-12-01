//go:build !windows

package desktop

import (
	"net/http"
	"testing"
)

// FXGMPANE: the page's fire of a hired GM, its window one of the captures (panegm_test.go), on the stand-in tmux.

// The page's fire of a hired GM whose window is idle goes through, without force: it is fired and its token stops.
// Busy and at a question, it is refused with their words and nothing is typed or ended.
func TestThePageFiresAHiredGMWhoseWindowIsIdle(t *testing.T) {
	for _, name := range []string{"narrow", "suggestion"} {
		stopDecksOf(t)
		g := gmFireRig(t, gmPane(t, name))
		if w := g.fire(t, false, nil); w.Code != http.StatusNoContent || g.typed() || registered(t)[0].State != "fired" || g.d.gmToken != "" {
			t.Errorf("%s: %d %q, tmux %q, state %q", name, w.Code, w.Body, g.asked(), registered(t)[0].State)
		}
	}
	for name, want := range map[string]string{
		"busy":     "General Manager is working right now. Wait until it is done, or fire with force.",
		"question": "General Manager is waiting for an answer in its window. Answer it there first; nothing was sent.",
	} {
		stopDecksOf(t)
		g := gmFireRig(t, gmPane(t, name))
		if w := g.fire(t, false, nil); w.Code != http.StatusConflict || w.Body.String() != want || g.typed() || g.r.tmux.ran("kill-server") ||
			registered(t)[0].State == "fired" || g.d.gmToken == "" {
			t.Errorf("%s: %d %q, tmux %q, state %q", name, w.Code, w.Body, g.asked(), registered(t)[0].State)
		}
	}
}
