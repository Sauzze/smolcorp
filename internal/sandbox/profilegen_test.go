package sandbox

import (
	"testing"
)

// IMG1 (the image drop's design §3, §3.4, §8.6): a Mac desk's own inbox, <Support>/hires/<OwnID>/inbox, which it reads
// and can't change, and which no other desk reaches; and the profile's first line, `; smolcorp-profile <gen>`, which
// says from the profile's own lines whether it holds what the images need: Claude Code's shared temp folder denied
// whole, the desk's own temp folder and its inbox.

func TestOnAMacADeskReadsItsOwnInboxAndChangesNothingThere(t *testing.T) {
	for _, s := range setups() {
		p := mustNew(t, s.pl)
		for _, c := range []struct {
			at   string
			op   Op
			want Verdict
		}{
			// Its own: listed and read, the folder and what's in it.
			{"$S/hires/$ID/inbox", Read, Allow},
			{"$S/hires/$ID/inbox/smolcorp-photo-0123456789abcdef0123456789abcdef.png", Read, Allow},
			// …and nothing made, written, linked, moved or removed there, nor the folder itself.
			{"$S/hires/$ID/inbox/smolcorp-photo-0123456789abcdef0123456789abcdef.png", Write, Deny},
			{"$S/hires/$ID/inbox/planted.png", Write, Deny},
			{"$S/hires/$ID/inbox/planted.png", Link, Deny},
			{"$S/hires/$ID/inbox/smolcorp-photo-0123456789abcdef0123456789abcdef.png", Move, Deny},
			{"$S/hires/$ID/inbox", Write, Deny},
			{"$S/hires/$ID/inbox", Move, Deny},
			{"$S/hires/$ID/inbox", Link, Deny},
			// Another desk's, and a name beside its own, are the support folder's.
			{"$S/hires/h2/inbox", Read, Deny},
			{"$S/hires/h2/inbox/smolcorp-photo-0123456789abcdef0123456789abcdef.png", Read, Deny},
			{"$S/hires/$ID/inboxx", Read, Deny},
			{"$S/hires/$ID/inbox2/a.png", Read, Deny},
		} {
			if got, rule := p.Decide(s.path(c.at), c.op); got != c.want {
				t.Errorf("%s: %s %s = %v (%s), want %v", s.name, c.op, c.at, got, rule.Row, c.want)
			}
		}
		if _, rule := p.Decide(s.path("$S/hires/$ID/inbox/a.png"), Read); rule.Row != rowInbox {
			t.Errorf("%s: its inbox is read by %q", s.name, rule.Row)
		}
	}
	// Off a Mac there is no inbox row: a desk's inbox is the support folder's, denied (no desk starts in a sandbox
	// there yet; images are refused there, §3).
	linux := hirePlaces(realSupport)
	linux.GOOS, linux.ReapMark = "linux", ""
	if got, rule := mustNew(t, linux).Decide(realSupport+"/hires/h1/inbox/a.png", Read); got != Deny || rule.Row == rowInbox {
		t.Errorf("a Linux desk's own inbox: %v (%s)", got, rule.Row)
	}
}

// The core reads a generation only from the line it writes, as it writes it: a profile from before the line (its
// header first) is generation 0; anything else is no generation, never a number guessed from it.
func TestAProfilesGenerationIsReadOnlyFromTheLineTheCoreWrites(t *testing.T) {
	for _, c := range []struct {
		head string
		gen  int
		ok   bool
	}{
		{"; smolcorp-profile 1\n;; A desk's sandbox", 1, true},
		{"; smolcorp-profile 0\n", 0, true},
		{"; smolcorp-profile 12\n", 12, true},
		{";; A desk's sandbox (Smolcorp, SANDBOX-PLAN Appendix A), made from its Policy at its start.\n(version 1)\n", 0, true},
		{"; smolcorp-profile 1", 0, false},
		{"; smolcorp-profile 01\n", 0, false},
		{"; smolcorp-profile 1 \n", 0, false},
		{";  smolcorp-profile 1\n", 0, false},
		{"; Smolcorp-Profile 1\n", 0, false},
		{"; smolcorp-profile +1\n", 0, false},
		{"; smolcorp-profile -1\n", 0, false},
		{"; smolcorp-profile 99999\n", 0, false},
		{"; smolcorp-profile ١\n", 0, false},
		{"; smolcorp-profile \n", 0, false},
		{"; smolcorp-profile 1\r\n", 0, false},
		{"(version 1)\n(allow default)\n", 0, false},
		{"\n; smolcorp-profile 1\n", 0, false},
		{"", 0, false},
	} {
		if gen, ok := ProfileGeneration([]byte(c.head)); gen != c.gen || ok != c.ok {
			t.Errorf("%q: %d %v, want %d %v", c.head, gen, ok, c.gen, c.ok)
		}
	}
}
