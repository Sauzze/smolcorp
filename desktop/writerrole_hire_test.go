//go:build !windows

package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
)

// writerHired is the one hire made, a Writer on its library brief, with its
// style notes named in it, started behind the guard every role's hire has.
func writerHired(t *testing.T, how string) {
	t.Helper()
	got := registered(t)
	if len(got) != 1 || got[0].Role != "writer" || got[0].Brief == "" {
		t.Fatalf("%s: registry %+v, want one Writer with its brief", how, got)
	}
	brief, err := os.ReadFile(got[0].Brief)
	if err != nil || !strings.Contains(string(brief), "# Brief: Writer") || !strings.Contains(string(brief), "STYLE.md`") ||
		!strings.Contains(string(brief), "- Publish, post, send, schedule or share anything, or contact anyone.") {
		t.Errorf("%s: the Writer's brief (%v):\n%s", how, err, brief)
	}
	if settings := startedSettings(t, got[0].ID); !strings.Contains(settings, `"args":["guard","--groups",`) {
		t.Errorf("%s: the Writer starts without the guard: %s", how, settings)
	}
}

// The General Manager hires a Writer by its id, as any shipped role, through its own route.
func TestTheGMHiresAWriter(t *testing.T) {
	d, r, _, token := gmHireDeck(t)
	code, text := postGMHire(t, d, asGMCaller, token, `{"role":"writer"}`)
	var answer map[string]any
	if json.Unmarshal([]byte(text), &answer) != nil || code != http.StatusOK || answer["ok"] != true || !r.tmux.ran("new-session") {
		t.Fatalf("the GM's hire of a Writer: %d %q", code, text)
	}
	writerHired(t, "the GM's hire")
}

// Setup's hire sheet hires a Writer with its answers, which reach its brief.
func TestSetupsHireSheetHiresAWriter(t *testing.T) {
	d, _, _ := engineDeck(t)
	d.engine.HeardFrom = func(Hire) bool { return true }
	repo := homeRepo(t)
	body, _ := json.Marshal(map[string]any{"role": "writer", "folder": repo, "worktree": true,
		"answers": []string{"Three captions for the spring course, 200 characters each", "Students, in French, warm and direct", "None yet; drafts in course/"}})
	w := serve(t, d, call{method: "POST", target: "/setup/hire", host: "localhost:7710", from: thisComputer, body: string(body),
		headers: map[string]string{setupHeader: "1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("setup's hire of a Writer: %d %s", w.Code, w.Body)
	}
	d.watching.Wait()
	writerHired(t, "setup's hire")
	brief, _ := os.ReadFile(registered(t)[0].Brief)
	if !strings.Contains(string(brief), "Students, in French, warm and direct") {
		t.Errorf("the answers aren't in the Writer's brief:\n%s", brief)
	}
}
