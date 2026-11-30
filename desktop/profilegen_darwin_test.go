package desktop

import (
	"os"
	"strings"
	"testing"

	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// IMG1 on a Mac: a managed hire's start writes its real profile (deskSandbox.prepareProfile, from the Places its start
// made) at generation 2 (FXSTARTBELOW), its first line, which the core reads back from the desk's own sandbox.sb; and the profile
// holds the shared temp folder's deny, its own temp folder and its inbox. Its start set CLAUDE_CODE_TMPDIR to that
// temp folder (TestEveryEngineStartGivesClaudeCodeItsOwnTempFolder; the source row lists every such start).
func TestOnAMacADesksStartWritesItsProfileAtTheInboxGeneration(t *testing.T) {
	_, _, hire, _ := sandboxedForHandBack(t)
	s, ok := deskSandboxOf(hire.ID)
	if !ok {
		t.Fatal("no sandbox kept")
	}
	if len(s.places.ClaudeTemps) == 0 {
		t.Fatal("its Places name no shared temp folder")
	}
	profile := deskProfileFor(t, s, hire.TmuxSocket)
	if gen, ok := deskProfileGeneration(supportDir, hire.ID); !ok || gen != sandbox.ProfileGenStartBelow {
		t.Errorf("its profile's generation: %d %v", gen, ok)
	}
	data, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal(err)
	}
	text, own := string(data), physical(hireFolder(supportDir, hire.ID))
	for _, want := range []string{"; Claude Code's shared temp folder, whole\n", `(subpath "` + own + "/" + sandbox.OwnTempName + `")) ; its own temp folder` + "\n",
		`(allow file-read-data file-read-xattr (subpath "` + own + "/" + sandbox.InboxName + `")) ; its inbox`} {
		if !strings.Contains(text, want) {
			t.Errorf("its profile has no %q", want)
		}
	}
}
