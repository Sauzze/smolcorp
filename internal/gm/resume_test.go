package gm

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// `gm hire --resume`: a hire carrying on one of the owner's conversations, which the app puts to the owner first
// (DSGMRESUME §2.3, piece R6a). The command answers at once with the ask's id, or asks again for up to --wait seconds
// (90 at most), every 10, longer than a hire's cooldown; the MCP tool never waits.

const waitingAnswer = `{"error":"This waits for the owner's OK: Hire Janitor in /x from the owner's conversation c1.","waitsForOwner":true,` +
	`"ask":"g0123456789abcdef","brief":"Hire Janitor in /x from the owner's conversation c1."}`

// resumeApp answers each hire with the next of answers (the last again once they run out), and keeps each body.
func resumeApp(t *testing.T, answers ...func(http.ResponseWriter)) (*fakeApp, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var bodies []string
	app := newFakeApp(t, func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		n := len(bodies)
		bodies = append(bodies, string(data))
		mu.Unlock()
		answers[min(n, len(answers)-1)](w)
	})
	return app, func() []string { mu.Lock(); defer mu.Unlock(); return slices.Clone(bodies) }
}

func waits(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusForbidden)
	w.Write([]byte(waitingAnswer))
}

func hired(w http.ResponseWriter) { w.Write([]byte(`{"ok":true,"desk":2,"session":null}`)) }

// sleepsSeen stubs the wait between asks, and says each one asked for.
func sleepsSeen(t *testing.T) func() []time.Duration {
	t.Helper()
	var slept []time.Duration
	saved := resumeSleep
	resumeSleep = func(d time.Duration) { slept = append(slept, d) }
	t.Cleanup(func() { resumeSleep = saved })
	return func() []time.Duration { return slept }
}

func TestHireResumeAnswersAtOnceWithTheAskItWaitsOn(t *testing.T) {
	slept := sleepsSeen(t)
	app, bodies := resumeApp(t, waits)
	for _, args := range [][]string{{"hire", "--role", "janitor", "--resume", "c1"}, {"hire", "--role", "janitor", "--resume", "c1", "--json"}} {
		code, out, errOut := runGM(app.env(t, withToken()), args...)
		want := "smolcorp gm: Waiting for the owner's OK in Setup or on their phone (ask g0123456789abcdef): " +
			"Hire Janitor in /x from the owner's conversation c1. Run the same command again once they've answered.\n"
		if code != exitApp || out != "" || errOut != want {
			t.Errorf("%v: exit %d %q %q", args, code, out, errOut)
		}
	}
	var body map[string]any
	if got := bodies(); len(got) != 2 || json.Unmarshal([]byte(got[0]), &body) != nil || body["resume"] != "c1" || len(slept()) != 0 {
		t.Errorf("bodies %q, slept %v", got, slept())
	}
}

func TestHireResumeWaitsForTheOwnersYesAndGoesThrough(t *testing.T) {
	slept := sleepsSeen(t)
	app, bodies := resumeApp(t, waits, waits, hired)
	code, out, errOut := runGM(app.env(t, withToken()), "hire", "--role", "janitor", "--resume", "last", "--wait", "30")
	if code != exitOK || !strings.Contains(out, "Hired a janitor. At desk 3.") || errOut != "" {
		t.Errorf("exit %d %q %q", code, out, errOut)
	}
	if got := bodies(); len(got) != 3 || got[0] != got[2] || !strings.Contains(got[0], `"resume":"last"`) {
		t.Errorf("bodies %q", got)
	}
	if got := slept(); !slices.Equal(got, []time.Duration{10 * time.Second, 10 * time.Second}) {
		t.Errorf("slept %v", got)
	}
}

func TestHireResumeStopsWaitingAtItsWaitOrAtTheOwnersNo(t *testing.T) {
	slept := sleepsSeen(t)
	app, bodies := resumeApp(t, waits)
	code, _, errOut := runGM(app.env(t, withToken()), "hire", "--role", "janitor", "--resume", "c1", "--wait", "25")
	if code != exitApp || !strings.Contains(errOut, "(ask g0123456789abcdef)") || len(bodies()) != 3 || len(slept()) != 2 {
		t.Errorf("exit %d %q, %d asks, slept %v", code, errOut, len(bodies()), slept())
	}
	no := "The owner said no to this: Hire Janitor in /x from the owner's conversation c1."
	app, bodies = resumeApp(t, func(w http.ResponseWriter) { w.WriteHeader(http.StatusForbidden); w.Write([]byte(no)) })
	code, _, errOut = runGM(app.env(t, withToken()), "hire", "--role", "janitor", "--resume", "c1", "--wait", "90")
	if code != exitApp || !strings.Contains(errOut, no) || len(bodies()) != 1 {
		t.Errorf("a no: exit %d %q, %d asks", code, errOut, len(bodies()))
	}
}

func TestHireResumesWaitIsBounded(t *testing.T) {
	app, bodies := resumeApp(t, hired)
	for _, args := range [][]string{{"--wait", "91", "--resume", "c1"}, {"--wait", "-1", "--resume", "c1"}, {"--wait", "91"}} {
		if code, _, errOut := runGM(app.env(t, withToken()), append([]string{"hire", "--role", "janitor"}, args...)...); code != exitUsage ||
			!strings.Contains(errOut, "--wait") {
			t.Errorf("%v: exit %d %q", args, code, errOut)
		}
	}
	if len(bodies()) != 0 {
		t.Errorf("asked %q", bodies())
	}
}

// The MCP tool's resume is gm hire's --resume, run with --json, which never waits.
func TestTheMCPHireToolCarriesResume(t *testing.T) {
	for _, tool := range mcpTools() {
		if tool.Name != "hire" {
			continue
		}
		if _, ok := tool.Props["resume"]; !ok {
			t.Error("the hire tool has no resume")
		}
		argv, err := tool.Args(map[string]any{"role": "janitor", "resume": "last"})
		if err != nil || !slices.Contains(argv, "--resume") || argv[slices.Index(argv, "--resume")+1] != "last" || slices.Contains(argv, "--wait") {
			t.Errorf("argv %q %v", argv, err)
		}
		return
	}
	t.Fatal("no hire tool")
}
