package sandbox

import (
	"errors"
	"testing"
)

// FXCLAUDETMP (RT126IMGDR1's B1 and O1): Claude Code keeps every session's pasted images, background commands' output
// and scratchpad in claude-<uid> in /tmp, or in its CLAUDE_CODE_TMPDIR. On a Mac a desk reads, writes and connects to
// nothing there, whose session it is (the owner's, the GM by hand's, a desk's from before); it keeps its own in its
// own temp folder, which no other desk reaches, and whose folder itself it can't move, remove, link or chmod.

// claudeTemp is the columns' shared temp folder, as the core spells it (/tmp resolved).
const claudeTemp = "/private/tmp/claude-501"

func TestOnAMacADeskReachesNoSessionsSharedTempFilesOnlyItsOwn(t *testing.T) {
	for _, s := range setups() {
		pl := s.pl
		pl.ClaudeTemps = []string{claudeTemp, home + "/tmp/claude-501"}
		p := mustNew(t, pl)
		for _, c := range []struct {
			at   string
			op   Op
			want Verdict
		}{
			// The shared folder, whole: listed, read, written, its sockets, and the folder itself; and where the core's
			// own CLAUDE_CODE_TMPDIR puts it.
			{claudeTemp, Read, Deny},
			{claudeTemp + "/-Users-ada-Projects-app-hires-h2/4f3d1a35/images/1.png", Read, Deny},
			{claudeTemp + "/-Users-ada-Projects-app/4f3d1a35/tasks/b1.output", Read, Deny},
			{claudeTemp + "/-Users-ada-Projects-app/4f3d1a35/scratchpad/notes.md", Write, Deny},
			{claudeTemp + "/-Users-ada-Projects-app/4f3d1a35/scratchpad", Link, Deny},
			{claudeTemp + "/x.sock", Connect, Deny},
			{claudeTemp, Move, Deny},
			{home + "/tmp/claude-501/p/s/images/2.png", Read, Deny},
			// …beside it, normal work, as before.
			{"/private/tmp/claude-5010/x", Read, Allow},
			{"/private/tmp/x", Write, Allow},
			{home + "/tmp/notes", Write, Allow},
			// Its own temp folder: all below it is its own.
			{"$S/hires/$ID/tmp/claude-501/-p/4f3d1a35/scratchpad/notes.md", Write, Allow},
			{"$S/hires/$ID/tmp/claude-501/-p/4f3d1a35/tasks/b1.output", Read, Allow},
			{"$S/hires/$ID/tmp/claude-501", Write, Allow},
			{"$S/hires/$ID/tmp/claude-501", Link, Allow},
			{"$S/hires/$ID/tmp", Read, Allow},
			// …but the folder itself is the core's.
			{"$S/hires/$ID/tmp", Write, Deny},
			{"$S/hires/$ID/tmp", Move, Deny},
			{"$S/hires/$ID/tmp", Link, Deny},
			// Another desk's, and a name beside its own, are the support folder's.
			{"$S/hires/h2/tmp/claude-501/-p/s/images/1.png", Read, Deny},
			{"$S/hires/h2/tmp", Read, Deny},
			{"$S/hires/$ID/tmp2", Read, Deny},
			{"$S/hires/$ID/tmpx/a", Write, Deny},
		} {
			if got, rule := p.Decide(s.path(c.at), c.op); got != c.want {
				t.Errorf("%s: %s %s = %v (%s), want %v", s.name, c.op, c.at, got, rule.Row, c.want)
			}
		}
		// The deny is the shared folder's own row.
		if _, rule := p.Decide(claudeTemp+"/a/b/images/1.png", Read); rule.Row != rowClaudeTemp {
			t.Errorf("%s: the shared folder is held by %q", s.name, rule.Row)
		}
	}
}

// Off a Mac the shared folder gets no row (no desk starts in a sandbox there yet; a Linux view has a /tmp of its own),
// and a Mac's Places without it are as before: normal work there.
func TestTheSharedTempFolderIsAMacRowAndOnlyWhenNamed(t *testing.T) {
	pl := hirePlaces(realSupport)
	p := mustNew(t, pl)
	if got, _ := p.Decide(claudeTemp+"/p/s/images/1.png", Read); got != Allow {
		t.Errorf("with no shared temp folder named, a read there is %v", got)
	}
	linux := pl
	linux.GOOS, linux.ClaudeTemps, linux.ReapMark = "linux", []string{"/tmp/claude-501"}, ""
	lp := mustNew(t, linux)
	if got, _ := lp.Decide("/tmp/claude-501/p/s/images/1.png", Read); got != Allow {
		t.Errorf("a Linux desk's shared temp folder is %v", got)
	}
}

// A desk whose place, or a place it needs, is in the shared folder isn't given a profile that denies it its work.
func TestADeskPlacedInTheSharedTempFolderIsRefused(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*Places)
		want error
	}{
		{"its place inside it", func(p *Places) { p.ClaudeTemps = []string{home + "/Projects"} }, ErrClaudeTemp},
		{"it is its place", func(p *Places) { p.ClaudeTemps = []string{hires + "/h1"} }, ErrClaudeTemp},
		{"its sockets inside it", func(p *Places) { p.ClaudeTemps = []string{"/private/tmp"} }, ErrClaudeTemp},
		{"the home folder inside it", func(p *Places) { p.ClaudeTemps = []string{"/Users"} }, ErrClaudeTemp},
		// RT126CLAUDETMP O5: an account folder, and an install root of the programs it runs.
		{"an account folder inside it", func(p *Places) { p.ClaudeTemps = []string{home + "/.claude-work"} }, ErrClaudeTemp},
		{"an install root inside it", func(p *Places) { p.ClaudeTemps = []string{"/opt/homebrew/Cellar"} }, ErrClaudeTemp},
		{"its checkout inside it", func(p *Places) { p.ClaudeTemps = []string{repo} }, ErrClaudeTemp},
		{"not whole", func(p *Places) { p.ClaudeTemps = []string{"tmp/claude-501"} }, ErrNotWhole},
		{"beside them all", func(p *Places) { p.ClaudeTemps = []string{claudeTemp, home + "/tmp/claude-501"} }, nil},
	} {
		pl := hirePlaces(realSupport)
		c.edit(&pl)
		if _, err := New(pl); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}
