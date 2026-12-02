package desktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// FXSANDHARDEN on a Mac: a desk's real start names the core's user temp folder (its TMPDIR, as launchd spells it:
// through /var's link, with a trailing slash) resolved in its Places, so its profile denies it reading or writing a
// test copy's folder there (sandbox.TestCopyTempTail), with one final line. The start's link check doesn't walk that
// folder (every program's temp files: linkCheckSkipped), and the desk's own temp folder is as before. The rig keeps
// its repos in the temp folder (stopSigning), so this is the test's own TMPDIR: only the Policy is asked about it,
// and nothing is written there by this row.
func TestOnAMacADesksStartKeepsItOutOfATestCopysFolderInTheUserTemp(t *testing.T) {
	spelled := os.Getenv("TMPDIR")
	if !filepath.IsAbs(spelled) {
		spelled = os.TempDir()
		t.Setenv("TMPDIR", spelled)
	}
	temp := physical(spelled)
	t.Logf("TMPDIR %s, resolved %s", spelled, temp)
	_, _, hire, _ := sandboxedForHandBack(t)
	s, ok := deskSandboxOf(hire.ID)
	if !ok {
		t.Fatal("no sandbox kept")
	}
	if s.places.UserTemp != temp {
		t.Fatalf("its Places name the user temp folder %q, want %q", s.places.UserTemp, temp)
	}
	const row = "a test copy's folder in the user's temp folder"
	hook := filepath.Join(temp, "smolcorp-test-7790.ab12cd34", "report.sh")
	for _, op := range []sandbox.Op{sandbox.Write, sandbox.Read} {
		if v, rule := s.policy.Decide(hook, op); v != sandbox.Deny || rule.Row != row {
			t.Errorf("a %s of a test copy's hook: %v (%s)", op, v, rule.Row)
		}
	}
	for _, at := range []string{filepath.Join(temp, "other", "notes"), filepath.Join(temp, "smolcorp-desktop-test-1", "x"),
		filepath.Join(hireFolder(physical(supportDir), hire.ID), sandbox.OwnTempName, "notes.md")} {
		if v, rule := s.policy.Decide(at, sandbox.Write); v != sandbox.Allow {
			t.Errorf("a write to %s: %v (%s)", at, v, rule.Row)
		}
	}
	data, err := os.ReadFile(deskProfileFor(t, s, hire.TmuxSocket))
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasSuffix(line, " ; "+row) {
			lines = append(lines, line)
		}
	}
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "(deny file-read-data file-read-xattr file-write* file-link (regex ") || !strings.Contains(lines[0], "/smolcorp-test-[^/]*(/.*)?$") {
		t.Errorf("its profile's lines for the row: %q", lines)
	}
	// The link check walks nothing in the user temp folder from it or from above it: a look there reaches no deeper than
	// the folder itself (the rig's repos are in it, so the folders above their places are looked at, each alone).
	looks, _ := linkLooks(s.policy, s.places)
	for _, l := range looks {
		if !inside(l.path, temp) {
			continue
		}
		rel, _ := filepath.Rel(l.path, temp)
		levels := 0
		if rel != "." {
			levels = strings.Count(rel, string(filepath.Separator)) + 1
		}
		if l.depth < 0 || l.depth > levels {
			t.Errorf("the start's link check walks %s to depth %d, through the user temp folder", l.path, l.depth)
		}
	}
}
