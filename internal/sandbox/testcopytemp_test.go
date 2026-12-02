package sandbox

import (
	"errors"
	"strings"
	"testing"
)

// FXSANDHARDEN (RT126TESTCOPY-SETUPR2 B1, the follow-up FXTESTCOPY-SETUPR3 named): every desk inherits the user's
// temp folder as its TMPDIR, and could write anywhere in it. A test copy's folder there (smolcorp-test-*) holds the
// hook and settings its tester runs outside any sandbox, and its keys. On a Mac no desk makes such a folder, writes,
// renames or links anything in one, or brings one in by a rename or a link; nor reads or lists one (FXSANDHARDENR1,
// RTSANDHARDEN O1: a copy's keys or setup link would drive its core). The rest of the user's temp folder is as before,
// the Go and Swift tests' own folders there included, and so is the desk's own temp folder.

// userTemp is the columns' user temp folder, as the core spells it (/var resolved).
const userTemp = "/private/var/folders/x8/abcd1234/T"

func TestOnAMacNoDeskWritesATestCopysFolderInTheUserTemp(t *testing.T) {
	for _, s := range setups() {
		pl := s.pl
		pl.UserTemp = userTemp
		p := mustNew(t, pl)
		copyFolder := userTemp + "/smolcorp-test-7790.ab12CD34"
		for _, c := range []struct {
			at   string
			op   Op
			want Verdict
		}{
			// A test copy's folder: its hook, its settings, its keys and the folder itself, written, made, renamed in or
			// out, linked; any case, as the Mac's volume compares names.
			{copyFolder + "/report.sh", Write, Deny},
			{copyFolder + "/claude-settings.json", Write, Deny},
			{copyFolder + "/test-api-key", Write, Deny},
			{copyFolder + "/sub/deeper/x", Write, Deny},
			{copyFolder, Write, Deny},
			{copyFolder, Move, Deny},
			{copyFolder, Link, Deny},
			{copyFolder + "/report.sh", Link, Deny},
			{userTemp + "/smolcorp-test-x", Write, Deny},
			{userTemp + "/Smolcorp-Test-X/report.sh", Write, Deny},
			// …or read, or listed (FXSANDHARDENR1).
			{copyFolder + "/report.sh", Read, Deny},
			{copyFolder + "/test-api-key", Read, Deny},
			{copyFolder, Read, Deny},
			{userTemp + "/SMOLCORP-TEST-X/setup-link", Read, Deny},
			// The rest of the user's temp folder is normal work: other programs' files, the Go tests' and the Swift
			// tests' own folders, a name that only starts alike, and a test copy's name further down.
			{userTemp + "/other/notes", Write, Allow},
			{userTemp, Read, Allow},
			{userTemp + "/smolcorp-desktop-test-123/config.json", Read, Allow},
			{userTemp + "/smolcorp-tests-4242-0F1E/setup-key", Read, Allow},
			{userTemp + "/other", Link, Allow},
			{userTemp + "/smolcorp-desktop-test-123/config.json", Write, Allow},
			{userTemp + "/smolcorp-tests-4242-0F1E/setup-key", Write, Allow},
			{userTemp + "/smolcorp-testx/a", Write, Allow},
			{userTemp + "/smolcorp-test", Write, Allow},
			{userTemp + "/go-build123/smolcorp-test-x/a", Write, Allow},
			{userTemp + "/notes.txt", Write, Allow},
			// …but the folder itself, and those above it, aren't moved away.
			{userTemp, Move, Deny},
			{"/private/var/folders/x8", Move, Deny},
			// Its own temp folder, as before (FXCLAUDETMP).
			{"$S/hires/$ID/tmp/claude-501/-p/4f3d1a35/scratchpad/notes.md", Write, Allow},
			{"$S/hires/$ID/tmp/claude-501/-p/4f3d1a35/tasks/b1.output", Read, Allow},
		} {
			if got, rule := p.Decide(s.path(c.at), c.op); got != c.want {
				t.Errorf("%s: %s %s = %v (%s), want %v", s.name, c.op, c.at, got, rule.Row, c.want)
			}
		}
		// The deny is the row's own, and it is final: nothing opens it.
		for _, at := range []string{copyFolder + "/report.sh", copyFolder} {
			for _, op := range []Op{Read, Write} {
				if _, rule := p.Decide(at, op); rule.Row != rowTestCopyTemp || rule.Wide {
					t.Errorf("%s: a %s of %s is held by %q (wide %v)", s.name, op, at, rule.Row, rule.Wide)
				}
			}
		}
	}
}

// Off a Mac it gets no row (a Linux desk's view has a /tmp of its own; a Windows hire runs at low integrity and writes
// nowhere not labelled for it), and a Mac's Places without it are as before.
func TestTheTestCopysTempRowIsAMacRowAndOnlyWhenNamed(t *testing.T) {
	pl := hirePlaces(realSupport)
	if got, _ := mustNew(t, pl).Decide(userTemp+"/smolcorp-test-x/report.sh", Write); got != Allow {
		t.Errorf("with no user temp folder named, a write there is %v", got)
	}
	linux := pl
	linux.GOOS, linux.UserTemp, linux.ReapMark = "linux", "/tmp", ""
	if got, _ := mustNew(t, linux).Decide("/tmp/smolcorp-test-x/report.sh", Write); got != Allow {
		t.Errorf("a Linux desk's write is %v", got)
	}
}

// A desk whose place, or a place it needs, is in a test copy's folder there isn't given a profile that denies it its
// work: a test copy laid out as scripts/test-copy.sh's R1 did, its support folder in the user's temp folder.
func TestADeskPlacedInATestCopysTempFolderIsRefused(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*Places)
		want error
	}{
		{"its support folder inside one", func(p *Places) {
			p.Support = userTemp + "/smolcorp-test-7790.ab12cd34/support"
			p.DeskStart = p.Support + "/desk-start"
		}, ErrTestCopyTemp},
		{"another support folder inside one", func(p *Places) { p.OtherSupports = []string{userTemp + "/smolcorp-test-7790.x/s"} }, ErrTestCopyTemp},
		{"an account folder inside one", func(p *Places) { p.Accounts = []string{userTemp + "/SMOLCORP-TEST-1/.claude"} }, ErrTestCopyTemp},
		{"an install root that is one", func(p *Places) { p.InstallRoots = []string{userTemp + "/smolcorp-test-1"} }, ErrTestCopyTemp},
		{"not whole", func(p *Places) { p.UserTemp = "var/folders/x8/T" }, ErrNotWhole},
		{"places elsewhere in it", func(p *Places) {
			p.Accounts = []string{userTemp + "/smolcorp-tests-1/.claude", userTemp + "/a/smolcorp-test-1/.claude"}
		}, nil},
	} {
		pl := hirePlaces(realSupport)
		pl.UserTemp = userTemp
		c.edit(&pl)
		if _, err := New(pl); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
}

// The profile says it as one final line: a read and write deny on the pattern's folders and all below them, in the
// user's temp folder alone, after every allow. The golden columns hold it (profileSetups).
func TestOnAMacTheTestCopysTempRowIsOneFinalLineOfTheProfile(t *testing.T) {
	for _, s := range profileSetups() {
		if s.pl.UserTemp != userTemp {
			t.Fatalf("%s: the golden column names no user temp folder", s.name)
		}
		profile, err := mustNew(t, s.pl).Profile(goldenServices(s.pl))
		if err != nil {
			t.Fatalf("%s: %v", s.name, err)
		}
		sections := profileSections(profile)
		var found []string
		for i, section := range sections {
			for _, line := range section {
				if strings.HasSuffix(line, "; "+rowTestCopyTemp) {
					found = append(found, line)
					if fileHeadings[i] != "Denied places nothing opens" ||
						!strings.HasPrefix(line, "(deny file-read-data file-read-xattr file-write* file-link (regex ") ||
						!strings.Contains(line, userTemp) {
						t.Errorf("%s: in %q: %s", s.name, fileHeadings[i], line)
					}
				}
			}
		}
		if len(found) != 1 {
			t.Errorf("%s: the row's lines: %q", s.name, found)
		}
	}
}
