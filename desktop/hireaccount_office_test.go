//go:build !windows

package desktop

import (
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// Hire on and the hires themselves, on the engine tests' stand-ins: the office's hire, which can't name an account,
// goes on the one chosen in Settings with more than one; every other way in names its own, as before.

const hireOnAsk = "Say which Claude account to hire on: default, work, or choose one under Settings › Hires and roles › Hire on."

// officeHireQueries are the office's hires (its /act): a role's on the ground floor, Anyone's, and a role's upstairs.
var officeHireQueries = map[string]url.Values{
	"a role's": {"role": {"janitor"}},
	"Anyone's": {},
	"upstairs": {"role": {"janitor"}, "floor": {"1"}, "desk": {"0"}},
}

// With two accounts and none chosen under Hire on, the office's hire asks as before, and says where to choose one.
func TestWithNoHireOnTheOfficesHireSaysWhereToChooseAnAccount(t *testing.T) {
	d, r, h, _ := gmHireDeck(t)
	twoAccounts(t, d)
	for name, query := range officeHireQueries {
		if code, text := d.Perform("hire", "", query); code != http.StatusBadRequest || text != hireOnAsk {
			t.Errorf("%s: %d %q, want 400 %q", name, code, text, hireOnAsk)
		}
	}
	nothingMade(t, r, h)
}

// With Hire on chosen, the office's hire goes on it: a role's through the engine, on the ground floor and upstairs,
// on that account's own Claude folder; Anyone's, and a role's on a floor with a folder of its own, the plain way,
// with that folder given to the launcher.
func TestTheOfficesHireGoesOnTheHireOnAccount(t *testing.T) {
	for _, name := range []string{"a role's", "upstairs"} {
		stopDecksOf(t)
		d, r, _, _ := gmHireDeck(t)
		work := twoAccounts(t, d)
		d.config.HireAccount = "work"
		if code, text := d.Perform("hire", "", officeHireQueries[name]); code != http.StatusNoContent {
			t.Fatalf("%s: %d %q", name, code, text)
		}
		d.watching.Wait()
		got := registered(t)
		if len(got) != 1 || got[0].Role != "janitor" || got[0].Account != "work" {
			t.Fatalf("%s: registry %+v", name, got)
		}
		if script := r.script(got[0]); !strings.Contains(script, "export "+secureStorageEnvironment+"="+shellQuoted(work)+"\n") {
			t.Errorf("%s: not started on the work account's folder:\n%s", name, script)
		}
	}
	for _, name := range []string{"Anyone's", "the floor's own folder"} {
		stopDecksOf(t)
		d, r, h, _ := gmHireDeck(t)
		work := twoAccounts(t, d)
		d.config.HireAccount = "work"
		query := officeHireQueries["Anyone's"]
		if name == "the floor's own folder" {
			d.config.FloorRules = checkedFloorRules([]FloorRule{{r.repo, 1, false}})
			query = officeHireQueries["upstairs"]
		}
		code, text := d.Perform("hire", "", query)
		d.watching.Wait()
		given := ""
		for _, command := range append(slices.Clone(h.windows), h.tmux...) {
			if folder := flagAfter(command, "--claude-config"); folder != "" {
				given = folder
			}
		}
		if code != http.StatusNoContent || given != work || len(registered(t)) != 0 {
			t.Errorf("%s: %d %q, the launcher given %q, want %q (%q %q)", name, code, text, given, work, h.windows, h.tmux)
		}
	}
}

// Hire on names an account that's gone (its folder removed, here): the office's hire is refused in words that name
// the setting, and nothing is made.
func TestAHireOnAccountThatsGoneIsRefusedByName(t *testing.T) {
	d, r, h, _ := gmHireDeck(t)
	work := twoAccounts(t, d)
	test := claudeFolder(t, filepath.Join(homeDir, ".claude-test"), ".claude.json")
	d.mu.Lock()
	d.config.ClaudeProfiles = []claudeProfile{{Name: "work", Dir: work}, {Name: "test", Dir: test}}
	d.config.HireAccount = "test"
	d.mu.Unlock()
	if err := os.RemoveAll(test); err != nil {
		t.Fatal(err)
	}
	want := "The account set in Settings › Hires and roles › Hire on (test) isn't there any more. Choose another there, or hire from Settings."
	for name, query := range officeHireQueries {
		if code, text := d.Perform("hire", "", query); code != http.StatusConflict || text != want {
			t.Errorf("%s: %d %q, want 409 %q", name, code, text, want)
		}
	}
	nothingMade(t, r, h)
}

// Every way in that names an account keeps its own, whatever Hire on says: Setup's sheet, on another account, and
// the GM route, which still has to name one (and Start here's, which asks as before).
func TestAHireThatNamesAnAccountKeepsItsOwnOverHireOn(t *testing.T) {
	d, r, h, token := gmHireDeck(t)
	work := twoAccounts(t, d)
	d.config.HireAccount = "work"
	// The GM route and Start here's, none named: asked which, in the words they had, and nothing made.
	if code, text := postGMHire(t, d, asGMCaller, token, `{"role":"janitor"}`); code != http.StatusBadRequest || text != askWhichAccount {
		t.Errorf("the GM's route: %d %q, want 400 %q", code, text, askWhichAccount)
	}
	if code, text := pageCall(t, d, "POST", "/setup/hire/gm"); code != http.StatusBadRequest || text != askWhichAccount {
		t.Errorf("Start here's: %d %q, want 400 %q", code, text, askWhichAccount)
	}
	nothingMade(t, r, h)
	// Hire on at the default from here on: Setup's sheet on work goes on work, its own folder.
	d.mu.Lock()
	d.config.HireAccount = claudeDefaultName
	d.mu.Unlock()
	w := serve(t, d, call{method: "POST", target: "/setup/hire", host: "localhost:7710", from: thisComputer,
		body: `{"role":"janitor","folder":` + jsonText(r.repo) + `,"account":"work"}`, headers: map[string]string{setupHeader: "1"}})
	d.watching.Wait()
	got := registered(t)
	if w.Code >= 300 || len(got) != 1 || got[0].Account != "work" {
		t.Fatalf("Setup's sheet on work: %d %s, registry %+v", w.Code, w.Body, got)
	}
	if script := r.script(got[0]); !strings.Contains(script, "export "+secureStorageEnvironment+"="+shellQuoted(work)+"\n") {
		t.Errorf("Setup's sheet on work isn't on work's folder:\n%s", script)
	}
	// The GM route on work, with Hire on at the default: on work.
	d.mu.Lock()
	d.lastHire, d.gmLastHire = time.Time{}, time.Time{}
	d.mu.Unlock()
	if code, text := postGMHire(t, d, asGMCaller, token, `{"role":"janitor","account":"work"}`); code != http.StatusOK {
		t.Fatalf("the GM's hire on work: %d %q", code, text)
	}
	if got := registered(t); len(got) != 2 || got[1].Account != "work" {
		t.Errorf("the GM's hire on work: registry %+v", got)
	}
}

// With one account and nothing kept under Hire on, nothing is asked: the office's hire goes on it, as before. With
// one kept that isn't there (a hand-edited config.json, or the second account's folder gone), it's refused, never
// swapped for the default, in words that point where the account is added rather than at Hire on, hidden then.
func TestWithOneAccountHireOnIsAskedOnlyWhenOneIsKept(t *testing.T) {
	d, r, h := engineDeck(t)
	d.engine.HeardFrom = func(Hire) bool { return true }
	d.config.HireAccount = "work"
	want := "The account set in Hire on (work) isn't there any more. Add it again under Settings › General › Claude accounts, or hire from Settings."
	if status, text := d.Perform("hire", "", url.Values{"role": {"janitor"}}); status != http.StatusConflict || text != want {
		t.Errorf("work kept, one account: %d %q, want 409 %q", status, text, want)
	}
	nothingMade(t, r, h)
	d.config.HireAccount = ""
	status, text := d.Perform("hire", "", url.Values{"role": {"janitor"}})
	d.watching.Wait()
	if got := registered(t); status != http.StatusNoContent || len(got) != 1 || got[0].Account != "" && got[0].Account != claudeDefaultName {
		t.Fatalf("none kept, one account: %d %q, registry %+v", status, text, got)
	}
}

// The cold review's P1: Hire on at work, then work's folder goes, leaving only the default. The office's hire is
// refused, and nothing is hired on the default in its place.
func TestAHireOnAccountGoneLeavingOneIsRefusedNotSwapped(t *testing.T) {
	d, r, h, _ := gmHireDeck(t)
	work := twoAccounts(t, d)
	d.mu.Lock()
	d.config.HireAccount = "work"
	d.mu.Unlock()
	if err := os.RemoveAll(work); err != nil {
		t.Fatal(err)
	}
	want := "The account set in Hire on (work) isn't there any more. Add it again under Settings › General › Claude accounts, or hire from Settings."
	for name, query := range officeHireQueries {
		if code, text := d.Perform("hire", "", query); code != http.StatusConflict || text != want {
			t.Errorf("%s: %d %q, want 409 %q", name, code, text, want)
		}
	}
	d.watching.Wait()
	nothingMade(t, r, h)
}

// A kept value that isn't an account's name (config.json edited by hand: a path, a long string) isn't repeated in
// the refusal, with two accounts or one.
func TestAGoneHireOnIsNamedOnlyWhenItsAName(t *testing.T) {
	d, r, h, _ := gmHireDeck(t)
	work := twoAccounts(t, d)
	for _, value := range []string{work, "../.claude-work", "work\x00", strings.Repeat("w", 5000), "a b"} {
		d.mu.Lock()
		d.config.HireAccount = value
		d.mu.Unlock()
		want := "The account set in Settings › Hires and roles › Hire on isn't there any more. Choose another there, or hire from Settings."
		if code, text := d.Perform("hire", "", url.Values{"role": {"janitor"}}); code != http.StatusConflict || text != want {
			t.Errorf("%.20q: %d %.200q, want 409 %q", value, code, text, want)
		}
	}
	d.mu.Lock()
	d.config.ClaudeProfiles = nil
	d.config.HireAccount = work
	d.mu.Unlock()
	want := "The account set in Hire on isn't there any more. Add it again under Settings › General › Claude accounts, or hire from Settings."
	if code, text := d.Perform("hire", "", url.Values{"role": {"janitor"}}); code != http.StatusConflict || text != want {
		t.Errorf("a path, one account: %d %q, want 409 %q", code, text, want)
	}
	nothingMade(t, r, h)
}
