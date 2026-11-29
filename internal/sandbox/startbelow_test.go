package sandbox

import (
	"slices"
	"strings"
	"testing"
)

// FXSTARTBELOW (RT126IMG2CR1 N1): a hire into <repo>/sub with a worktree starts in <tree>/sub, below its place. On a
// Mac that folder and each folder up to its place can't be moved, removed or made by the desk, each held itself, as its
// place and the folders above it are: what's in them stays the desk's.

// startBelowPlaces is the hire column's desk, started two folders below its place, spelled by name and as a link in
// its repo resolves (Places.Starts).
func startBelowPlaces() Places {
	pl := hirePlaces(realSupport)
	pl.ClaudeTemps = []string{claudeTemp}
	pl.Starts = []string{pl.Root + "/sub/deeper", pl.Root + "/linked/to"}
	return pl
}

func TestOnAMacWhereADeskStartsBelowItsPlaceCantBeMoved(t *testing.T) {
	pl := startBelowPlaces()
	p := mustNew(t, pl)
	root := pl.Root
	for _, c := range []struct {
		at   string
		op   Op
		want Verdict
		row  string
	}{
		// Where it starts, and each folder up to its place: not moved, removed, linked or made again.
		{root + "/sub/deeper", Move, Deny, rowStartBelow},
		{root + "/sub", Move, Deny, rowStartBelow},
		{root + "/sub", Link, Deny, rowStartBelow},
		{root + "/linked/to", Move, Deny, rowStartBelow},
		{root + "/linked", Move, Deny, rowStartBelow},
		// …its place, by its own row as before.
		{root, Move, Deny, rowPlaceAbove},
		// What's in them stays the desk's to write, move and remove, its project settings excepted (fences and hooks).
		{root + "/sub/deeper/notes.md", Write, Allow, ""},
		{root + "/sub/deeper/notes.md", Move, Allow, ""},
		{root + "/sub/deeper/build", Move, Allow, ""},
		{root + "/sub/other", Move, Allow, ""},
		{root + "/sub2", Write, Allow, ""},
		{root + "/sub/deeper/.claude", Move, Deny, "a .claude folder can't be made, moved or removed"},
	} {
		got, rule := p.Decide(c.at, c.op)
		// A Move or a Link of a held folder is said by the hold its deny brings (denyAbove), the same deny.
		if got != c.want || c.row != "" && rule.Row != c.row && !(c.row == rowStartBelow && rule.Row == rowAbove) {
			t.Errorf("%s %s = %v (%s), want %v (%s)", c.op, strings.TrimPrefix(c.at, root), got, rule.Row, c.want, c.row)
		}
		// …and only the start's rows hold them: with no start below its place, each is the desk's (RT126IMG2CR1 N1).
		if c.row == rowStartBelow {
			plain := startBelowPlaces()
			plain.Starts = nil
			if got, rule := mustNew(t, plain).Decide(c.at, c.op); got != Allow {
				t.Errorf("with no start below its place, %s %s = %v (%s)", c.op, strings.TrimPrefix(c.at, root), got, rule.Row)
			}
		}
	}
	for _, folder := range []string{"/sub/deeper", "/sub", "/linked/to", "/linked"} {
		if !slices.ContainsFunc(p.Rules(), func(r Rule) bool { return r.Row == rowStartBelow && r.Path == root+folder && r.Write == Deny }) {
			t.Errorf("no row of the start's holds %s", folder)
		}
	}
	// A start that isn't below its place holds nothing: its place, a folder elsewhere, a spelling that isn't whole.
	for _, start := range []string{root, root + "/", hires, home + "/elsewhere", "relative/sub", ""} {
		pl := hirePlaces(realSupport)
		pl.Starts = []string{start}
		for _, r := range mustNew(t, pl).Rules() {
			if r.Row == rowStartBelow {
				t.Errorf("a start at %q holds %s", start, r.Path)
			}
		}
	}
	// Off a Mac a desk's view has no such row.
	linux := startBelowPlaces()
	linux.GOOS, linux.ReapMark = "linux", ""
	for _, r := range mustNew(t, linux).Rules() {
		if r.Row == rowStartBelow {
			t.Errorf("a Linux desk holds %s", r.Path)
		}
	}
}

// The profile's text: one write deny of each folder itself, from where the desk starts up to its place, none of its
// place again, and none of what's below where it starts. Its generation's line says 2 with or without one.
func TestAMacProfileHoldsWhereItsDeskStartsBelowItsPlace(t *testing.T) {
	pl := startBelowPlaces()
	p, svc := mustNew(t, pl), goldenServices(pl)
	profile, err := p.Profile(svc)
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"/sub/deeper", "/sub", "/linked/to", "/linked"} {
		line := `(deny file-write* file-link (literal "` + pl.Root + folder + `")) ; ` + rowStartBelow
		if strings.Count(profile, "\n"+line+"\n") != 1 {
			t.Errorf("the profile has %d lines %s", strings.Count(profile, "\n"+line+"\n"), line)
		}
	}
	if n := strings.Count(profile, "; "+rowStartBelow+"\n"); n != 4 {
		t.Errorf("%d lines of the start's row, want 4", n)
	}
	if strings.Contains(profile, `(literal "`+pl.Root+`")) ; `+rowStartBelow) {
		t.Error("its place is held by the start's row too")
	}
	if !strings.HasPrefix(profile, "; smolcorp-profile 2\n") {
		t.Errorf("the profile starts %q", strings.SplitN(profile, "\n", 2)[0])
	}
	// Without its start's rows the rest of the profile is what it was: they only add final denies.
	without := profileWithout(t, p, svc, func(r Rule) bool { return r.Row == rowStartBelow })
	plain := hirePlaces(realSupport)
	plain.ClaudeTemps = pl.ClaudeTemps
	if before, err := mustNew(t, plain).Profile(goldenServices(plain)); err != nil || without != before {
		t.Errorf("without its start's rows the profile differs from one with no start below its place (%v)", err)
	}
}
