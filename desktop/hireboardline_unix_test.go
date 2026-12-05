//go:build !windows

package desktop

import (
	"net/http"
	"slices"
	"strings"
	"testing"
)

// FXHIREBOARDLINE: the engine's hire is told the board line in its first message, on a brief or on its role's own
// instructions alike, before the words that end the start (its branches, its projects folder); the GM never is.
func TestAnEngineHireIsToldOfTheOwnersBoardAndTheGMIsNot(t *testing.T) {
	r := newEngineRig(t)
	for _, brief := range []*RoleBrief{{Kind: "library", ID: "janitor"}, {Kind: "text", Text: "Tidy."}} {
		var started string
		request := r.request("janitor")
		request.Role.Brief = brief
		request.StartTyped = func(message string) { started = message }
		if _, err := runManagedHire(request, r.o); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(started, "\n\n"+hireBoardLine) {
			t.Errorf("a %s hire's first message lacks the board line:\n%s", brief.Kind, started)
		}
	}
	var started string
	request := r.request(gmRole)
	request.StartTyped = func(message string) { started = message }
	if _, err := runManagedHire(request, r.o); err != nil {
		t.Fatal(err)
	}
	if started == "" || strings.Contains(started, "owner propose") {
		t.Errorf("the GM's first message holds a hire's board line:\n%s", started)
	}
}

// launcherMessage is the first message run's launcher gives its role's agent in folder, handed message: the last of
// its arguments, as the launcher builds them (roleStartArguments).
func launcherMessage(t *testing.T, run *launcherRun, folder, message string) string {
	t.Helper()
	args, err := run.roleStartArguments(folder, message, "")
	if err != nil || len(args) < 2 {
		t.Fatalf("the launcher's arguments for %s: %q %v", run.role, args, err)
	}
	return args[len(args)-1]
}

// FXHIREBOARDLINER1 (RTHIREBOARDLINE's B1): a launcher hire on its role's own instructions is handed no message,
// yet holds a send key; its launcher adds the board line, as a paragraph of its own, after its role's own first
// message, and changes nothing else it hears; a message handed is said as it came. Kills the mutant that drops
// "+ after" in roleArgumentsAfter, and the one that adds after outside its "message == \"\"" test there (a handed
// message, which holds the line already, would be told it twice).
func TestALauncherHireOnItsRolesOwnInstructionsIsToldOfTheBoard(t *testing.T) {
	r := newLRig(t)
	r.launches = false
	var token, hireID string
	r.o.Expect = func(given, id string, env hireStartEnv) {
		token, hireID = given, id
		r.d.expectLauncher(given, id, env)
	}
	request := r.request("janitor")
	request.Role.Brief = &RoleBrief{Kind: "text", Text: "Tidy."}
	if _, _, err := runLauncherHire(request, r.o); err != nil {
		t.Fatal(err)
	}
	env, status := r.d.takeStartEnv(token, hireID)
	if status != http.StatusOK || env.Message != "" || env.Set[hireKeyEnvironment] == "" {
		t.Fatalf("taken %d: message %q, a send key %v", status, env.Message, env.Set[hireKeyEnvironment] != "")
	}
	words := commandWords(r.opened[0])
	at := slices.Index(words, "run")
	if at < 0 {
		t.Fatalf("its window runs %q", words)
	}
	run, err := parseRun(words[at+1:])
	if err != nil || run.hireID != hireID || run.role != "janitor" {
		t.Fatalf("its launcher's arguments %q: %+v %v", words[at+1:], run, err)
	}
	plain := *run
	plain.hireID = "" // the same launch with no key: its role's own first message, untouched
	own := launcherMessage(t, &plain, r.repo, "")
	if got := launcherMessage(t, run, r.repo, env.Message); got != own+"\n\n"+hireBoardLine {
		t.Errorf("its agent's first message isn't its role's own, then the board line as a paragraph:\n%s", got)
	}
	if got := launcherMessage(t, run, r.repo, "Read the brief."); got != "Read the brief." {
		t.Errorf("a handed message isn't given as it was handed: %q", got)
	}
}

// The GM keeps the board: launched the plain way, or by the engine with no message, it isn't told a hire's line.
// Kills the mutant that gives roleStartArguments hireBoardLine for any role.
func TestALaunchedGMIsNotToldAHiresBoardLine(t *testing.T) {
	r := newLRig(t)
	token := strings.Repeat("A", 32)
	plainGM, err := parseRun([]string{"--role", gmRole})
	if err != nil {
		t.Fatal(err)
	}
	engineGM, err := parseRun([]string{"--hire", token, "--hire-id", "0a1b2c3d4e5f", "--role", gmRole})
	if err != nil {
		t.Fatal(err)
	}
	for _, run := range []*launcherRun{plainGM, engineGM} {
		if got := launcherMessage(t, run, r.repo, ""); strings.Contains(got, "owner propose") {
			t.Errorf("a GM launched with %q is told a hire's board line:\n%s", run.hireID, got)
		}
	}
}

// A plain `smolcorp run --hire` has no send key, so it couldn't propose: it isn't told. Kills the mutant that drops
// the "run.hireID != \"\"" test in roleStartArguments.
func TestAPlainRunHireIsNotToldOfTheBoard(t *testing.T) {
	r := newLRig(t)
	token := strings.Repeat("A", 32)
	for _, args := range [][]string{
		{"--hire", token, "--agent", "claude", "--role", "janitor"},
		{"--hire", token, "--pinned", "--agent", "claude", "--role", "janitor"},
	} {
		run, err := parseRun(args)
		if err != nil || run.hireID != "" {
			t.Fatalf("%q: %+v %v", args, run, err)
		}
		if got := launcherMessage(t, run, r.repo, ""); strings.Contains(got, "owner propose") {
			t.Errorf("a plain hire launched with %q is told the board line:\n%s", args, got)
		}
	}
}
