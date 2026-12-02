package gm

import (
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// FXGMHIRETIMEOUT: `gm hire` gets the hire's id as soon as its start is under way, and with --wait S asks the team
// until that desk reports, fails, or S runs out; a desk still starting is never reported as failed, nor is a hire whose
// answer didn't come in time.

const startingAnswer = `{"ok":true,"desk":0,"session":null,"id":"abc123def456","state":"starting","worksIn":"/w/app-hires/janitor","branch":"hire/abc123def456/janitor"}`

// unansweredLook, as a row of startApp's, is a look at the team the app answers with a 503; refusedLook, one it
// refuses with a 409 in its own words.
const (
	unansweredLook = "!"
	refusedLook    = "?"
)

// startApp answers the hire with startingAnswer, and each look at the team with the next of rows (the last again
// once they run out): the hire's row as the team serves it, "" for none, or unansweredLook.
func startApp(t *testing.T, rows ...string) (*fakeApp, func() int) {
	t.Helper()
	var mu sync.Mutex
	looks := 0
	app := newFakeApp(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/setup/gm/hire" {
			w.Write([]byte(startingAnswer))
			return
		}
		mu.Lock()
		row := rows[min(looks, len(rows)-1)]
		looks++
		mu.Unlock()
		if row == unansweredLook {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		if row == refusedLook {
			w.WriteHeader(http.StatusConflict)
			w.Write([]byte(`{"error":"The team can't be read while its records are held."}`))
			return
		}
		team := `{"at":1,"team":[` + row + `],"contacts":[]}`
		w.Write([]byte(team))
	})
	return app, func() int { mu.Lock(); defer mu.Unlock(); return looks }
}

func janitorRow(state, session, notes string) string {
	return `{"id":"abc123def456","name":"Janitor","registered":true,"state":"` + state + `","liveState":"` + state +
		`","sessionId":"` + session + `","notes":"` + notes + `"}`
}

func TestHireSaysItsIDAndWithWaitSeesItReport(t *testing.T) {
	slept := sleepsSeen(t)
	app, looks := startApp(t, janitorRow("starting", "", ""), janitorRow("starting", "", ""), janitorRow("working", "s1", ""))
	code, out, errOut := runGM(app.env(t, withToken()), "hire", "--role", "janitor", "--wait", "30")
	if code != exitOK || errOut != "" || !strings.Contains(out, "Hired a janitor. At desk 1. Works in /w/app-hires/janitor") ||
		!strings.Contains(out, "Its id is abc123def456, and it's starting.\n") || !strings.HasSuffix(out, "Janitor has reported and is working.\n") {
		t.Errorf("exit %d %q %q", code, out, errOut)
	}
	if looks() != 3 || !slices.Equal(slept(), []time.Duration{startLookEvery, startLookEvery}) {
		t.Errorf("%d looks, slept %v", looks(), slept())
	}
	// Without --wait it answers at once, with the id, and never looks at the team.
	app, looks = startApp(t, janitorRow("starting", "", ""))
	if code, out, _ := runGM(app.env(t, withToken()), "hire", "--role", "janitor"); code != exitOK || !strings.Contains(out, "Its id is abc123def456") || looks() != 0 {
		t.Errorf("no --wait: exit %d %q, %d looks", code, out, looks())
	}
}

// A desk still starting when the wait runs out is said to be starting, exit 0, never failed.
func TestHireWaitNeverCallsAStartingDeskFailed(t *testing.T) {
	slept := sleepsSeen(t)
	app, looks := startApp(t, janitorRow("starting", "", ""))
	code, out, errOut := runGM(app.env(t, withToken()), "hire", "--role", "janitor", "--wait", "5")
	if code != exitOK || errOut != "" || !strings.HasSuffix(out, "Janitor is still starting after 5 seconds: `smolcorp gm team` shows when it reports.\n") {
		t.Errorf("exit %d %q %q", code, out, errOut)
	}
	if looks() != 3 || len(slept()) != 2 { // at 0, 2 and 4 s
		t.Errorf("%d looks, slept %v: want the wait bounded by its 5 s", looks(), slept())
	}
}

// A start that failed is said with its notes; one taken back points at the inbox.
func TestHireWaitSaysAFailedStartInItsOwnWords(t *testing.T) {
	sleepsSeen(t)
	app, _ := startApp(t, janitorRow("starting", "", ""), janitorRow("failed", "", "Didn't start: its tmux session ended before it reported."))
	code, _, errOut := runGM(app.env(t, withToken()), "hire", "--role", "janitor", "--wait", "30")
	if code != exitApp || errOut != "smolcorp gm: Janitor didn't start: it's failed. Didn't start: its tmux session ended before it reported.\n" {
		t.Errorf("failed: exit %d %q", code, errOut)
	}
	app, _ = startApp(t, "")
	code, _, errOut = runGM(app.env(t, withToken()), "hire", "--role", "janitor", "--wait", "30")
	if code != exitApp || !strings.Contains(errOut, "abc123def456 didn't start, and Smolcorp took back what it made for it: `smolcorp gm inbox` says why.") {
		t.Errorf("taken back: exit %d %q", code, errOut)
	}
}

// A hire whose answer doesn't come in time is never said to have failed: its desk may still be starting.
func TestAHireNotAnsweredInTimeIsNeverSaidToHaveFailed(t *testing.T) {
	saved := hireTimeout
	hireTimeout = 100 * time.Millisecond
	t.Cleanup(func() { hireTimeout = saved })
	app := newFakeApp(t, func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(time.Second)
		w.Write([]byte(startingAnswer))
	})
	code, out, errOut := runGM(app.env(t, withToken()), "hire", "--role", "janitor")
	if code != exitApp || out != "" || !strings.Contains(errOut, "didn't answer the hire in 0 seconds, so its desk may still be starting: look at `smolcorp gm team` before you hire again.") {
		t.Errorf("exit %d %q %q", code, out, errOut)
	}
	// The hire's wait is its own: every other request keeps the usual five seconds.
	if saved <= requestTimeout || saved != 60*time.Second {
		t.Errorf("hire %v, others %v", saved, requestTimeout)
	}
}

// A look at the team the app doesn't answer, after the hire was made, is looked again within the same wait (R1 N5):
// the desk is never said to have failed for it, and a wait whose last look went unanswered ends "still starting",
// exit 0, saying so.
func TestHireWaitLooksAgainWhenALookIsntAnswered(t *testing.T) {
	sleepsSeen(t)
	app, looks := startApp(t, unansweredLook, janitorRow("starting", "", ""), unansweredLook, janitorRow("working", "s1", ""))
	code, out, errOut := runGM(app.env(t, withToken()), "hire", "--role", "janitor", "--wait", "30")
	if code != exitOK || errOut != "" || !strings.HasSuffix(out, "Janitor has reported and is working.\n") || looks() != 4 {
		t.Errorf("looks unanswered, then working: exit %d %q %q, %d looks", code, out, errOut, looks())
	}
	slept := sleepsSeen(t)
	app, looks = startApp(t, janitorRow("starting", "", ""), unansweredLook)
	code, out, errOut = runGM(app.env(t, withToken()), "hire", "--role", "janitor", "--wait", "5")
	if code != exitOK || errOut != "" || !strings.Contains(out, "Its id is abc123def456, and it's starting.\n") ||
		!strings.HasSuffix(out, "Janitor is still starting after 5 seconds (Smolcorp didn't answer the last look): `smolcorp gm team` shows when it reports.\n") {
		t.Errorf("last look unanswered: exit %d %q %q", code, out, errOut)
	}
	if looks() != 3 || len(slept()) != 2 {
		t.Errorf("%d looks, slept %v: want the wait bounded by its 5 s", looks(), slept())
	}
	// Never answered at all: named by its id, still starting.
	app, _ = startApp(t, unansweredLook)
	if code, out, errOut := runGM(app.env(t, withToken()), "hire", "--role", "janitor", "--wait", "3"); code != exitOK || errOut != "" ||
		!strings.HasSuffix(out, "abc123def456 is still starting after 3 seconds (Smolcorp didn't answer the last look): `smolcorp gm team` shows when it reports.\n") {
		t.Errorf("no look answered: exit %d %q %q", code, out, errOut)
	}
}

// A last look the app answered with a refusal is said as one, in its words, not as a look it didn't answer (R2's O4).
func TestHireWaitSaysALastLookRefusedInItsWords(t *testing.T) {
	sleepsSeen(t)
	app, looks := startApp(t, janitorRow("starting", "", ""), refusedLook)
	code, out, errOut := runGM(app.env(t, withToken()), "hire", "--role", "janitor", "--wait", "5")
	if code != exitOK || errOut != "" || !strings.HasSuffix(out, "Janitor is still starting after 5 seconds "+
		"(Smolcorp refused the last look: The team can't be read while its records are held): `smolcorp gm team` shows when it reports.\n") {
		t.Errorf("last look refused: exit %d %q %q", code, out, errOut)
	}
	if looks() != 3 {
		t.Errorf("%d looks, want 3", looks())
	}
}
