package desktop

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// FXGMPANE: a hired General Manager's window, as Claude Code 2.1.332 draws it in an 80-column pane when it runs as
// the GM's agent (--agent=smolcorp-gm:general-manager): the agent's name sits in the box's top rule
// (« ──…── smolcorp-gm:general-manager ─ »), so no box was found and both its fire and an image to it were refused
// as a window that can't be told. The captures are a test copy's GM window, taken with their escapes
// (`capture-pane -p -e`), never edited.

// gmPane loads one of those captures.
func gmPane(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "claude-2.1.332-gm-"+name+".txt"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// gmPaneTopRule is the box's top rule in the captures, the agent's name in it.
const gmPaneTopRule = " smolcorp-gm:general-manager ─"

// A GM's window, as each reader reads it: the fire's state (ReadStyledPaneState, through windowRefusal's words) and
// the image drop's look at its box (readBox). Narrow is the window after a detach, 80x23, idle; the suggestion is
// Claude Code's grey « check if the background sleep finished », which isn't typed.
func TestAHiredGMsWindowIsReadByTheFireAndTheImageDrop(t *testing.T) {
	gm := Hire{Name: "General Manager", Role: gmRole}
	for _, c := range []struct {
		name    string
		state   PaneState
		refusal string
		box     boxKind
	}{
		{"narrow", PaneIdle, "", boxEmpty},
		{"suggestion", PaneIdle, "", boxEmpty},
		{"busy", PaneBusy, "General Manager is working right now. Wait until it is done, or fire with force.", boxEmpty},
		{"question", PaneMenu, "General Manager is waiting for an answer in its window. Answer it there first; nothing was sent.", boxMenu},
	} {
		screen := gmPane(t, c.name)
		if !strings.Contains(paneText(screen), gmPaneTopRule) {
			t.Fatalf("%s: the capture has no named top rule", c.name)
		}
		if got := ReadStyledPaneState(screen); got != c.state {
			t.Errorf("%s: the fire reads %v, want %v", c.name, got, c.state)
		}
		if got := windowRefusal(gm, screen, true, false); got != c.refusal {
			t.Errorf("%s: the fire says %q, want %q", c.name, got, c.refusal)
		}
		read := readBox(screen)
		if read.kind != c.box || read.text != "" || read.images != 0 || read.pasting || read.hides || read.bare {
			t.Errorf("%s: the drop reads %+v, want kind %v and nothing in it", c.name, read, c.box)
		}
	}
	// A busy desk's window gives the drop the same read: an empty box, which it pastes into as before.
	if read := readBox(pane(t, "busy-1")); read.kind != boxEmpty {
		t.Errorf("a busy desk: %+v", read)
	}
}

// Only the GM's own agent name, on the box's top rule alone, followed by ─ alone, makes a rule: any other shape stays
// a window that can't be told. The fire refuses it with « Couldn't tell… » and the drop sees no box (photoNoBox).
func TestAWindowShapedLikeAGMsButNotOneStaysUntold(t *testing.T) {
	idle := gmPane(t, "narrow")
	top := strings.Repeat("─", 50) + gmPaneTopRule
	plain := strings.Repeat("─", 80)
	for name, screen := range map[string]string{
		"another agent's name":     strings.Replace(idle, "smolcorp-gm:general-manager", "smolcorp-gm:general-helper0", 1),
		"words after the rule":     strings.Replace(idle, gmPaneTopRule, " smolcorp-gm:general-manager ─ x", 1),
		"no ─ after the name":      strings.Replace(idle, gmPaneTopRule, " smolcorp-gm:general-manager  ", 1),
		"─ ─ after the name":       strings.Replace(idle, gmPaneTopRule, " smolcorp-gm:general-manager ─ ─", 1),
		"two spaces before":        strings.Replace(idle, gmPaneTopRule, "  smolcorp-gm:general-manager ─", 1),
		"a short run before":       "old output\n" + strings.Repeat("─", 19) + gmPaneTopRule + "\n❯ \n" + plain + "\n" + paneAuto,
		"the named rule under it":  "old output\n" + plain + "\n❯ \n" + top + "\n" + paneAuto,
		"the named rule, no lower": "old output\n" + top + "\n❯ \n" + paneAuto,
	} {
		if got := ReadStyledPaneState(screen); got != PaneUnknown {
			t.Errorf("%s: the fire reads %v", name, got)
		}
		const want = "Couldn't tell what General Manager's window holds, so nothing was sent. Look at it, or fire with force."
		if got := windowRefusal(Hire{Name: "General Manager", Role: gmRole}, screen, true, false); got != want {
			t.Errorf("%s: the fire says %q", name, got)
		}
		if read := readBox(screen); read.kind != boxGone {
			t.Errorf("%s: the drop reads %+v", name, read)
		}
	}
	// The same window with its named rule made plain reads as a desk's always did: idle.
	if got := ReadStyledPaneState(strings.Replace(idle, top, plain, 1)); got != PaneIdle {
		t.Errorf("the plain rule: %v", got)
	}
}

// FXGMPANER1: the office's answer-pick reads the screen as plain text (talkMenuOn) and finds the GM's input box under
// its named rule: waiting when idle or showing a suggestion, working when busy. So a pick after the GM's question was
// dealt with in its terminal is told the choice is gone. A rule naming another agent is still nothing it can make out.
func TestTheOfficePickFindsAHiredGMsInputBox(t *testing.T) {
	question := &talkAsking{Kind: "question", Questions: []talkQuestion{{Question: "Which colour do you prefer?"}}}
	for name, want := range map[string]talkMenu{"narrow": talkBoxWaits, "suggestion": talkBoxWaits, "busy": talkBoxWorks} {
		if got := talkMenuOn(screenEnd(paneText(gmPane(t, name)), talkScreenLines), question); got != want {
			t.Errorf("%s: the pick reads %v, want %v", name, got, want)
		}
	}
	other := strings.Replace(paneText(gmPane(t, "narrow")), "smolcorp-gm:general-manager", "smolcorp-gm:general-helper0", 1)
	if got := talkMenuOn(screenEnd(other, talkScreenLines), question); got != talkCantTell {
		t.Errorf("another agent's name: the pick reads %v", got)
	}
}

// A GM brought back or resumed starts as its agent too (--agent before --resume), so its window has the same named
// rule the readers know.
func TestAResumedGMStartsAsTheAgentItsWindowIsReadBy(t *testing.T) {
	gm := Role{ID: gmRole, Name: "General Manager", Agent: "claude"}
	for _, fork := range []bool{false, true} {
		plan, err := hireStart{Role: gm, Message: "m", GMToken: testGMToken, GMPlugin: "/p", GMCLI: "/c",
			Resume: "0b1c2d3e-0000-4000-8000-000000000001", Fork: fork}.plan()
		if err != nil {
			t.Fatal(err)
		}
		agent, resume := slices.Index(plan.Words, "--agent="+gmAgentSetting), slices.Index(plan.Words, "--resume")
		if agent < 0 || resume < agent {
			t.Errorf("fork %v: %q", fork, plan.Words)
		}
	}
	if !strings.Contains(paneText(gmPane(t, "narrow")), " "+gmAgentSetting+" ─") {
		t.Error("the captures' rule doesn't name the GM's agent setting")
	}
}
