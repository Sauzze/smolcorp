package desktop

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// FXHIREBOARDLINE: a hire that can write to the GM is told, in its first message, to propose a card for what waits on
// the owner and tell the GM, never to put one up; and the GM's rules say to put a card up for what a hire says waits,
// proposed or not. These rows keep both lines from dropping, and the hire's line true to the command it names.

func TestAHiresBoardLineNamesTheRealCommandFlagsAndKinds(t *testing.T) {
	line := hireBoardLine
	for _, want := range []string{
		"When something waits on the owner (a signature, a decision, a page to look at, something to install), ",
		"propose it for the owner's board and tell the GM; never put it up yourself.",
		"`smolcorp gm owner propose --kind sign --project shop --title 'Sign the hosting contract'`",
		"`smolcorp gm send gm --text ",
		"If it's refused, fix what the refusal says; if it still can't go, say what waits on the owner in your terminal, " +
			"and in your status file if you keep one.",
	} {
		if !strings.Contains(line, want) {
			t.Errorf("the hire's board line lacks %q:\n%s", want, line)
		}
	}
	// Every kind the board takes, in its order, and only those.
	kinds := "The kind is " + strings.Join(ownerKinds[:len(ownerKinds)-1], ", ") + " or " + ownerKinds[len(ownerKinds)-1] + ";"
	if !strings.Contains(line, kinds) {
		t.Errorf("the hire's board line doesn't list the board's kinds as %q:\n%s", kinds, line)
	}
	// Its example is a card the board takes.
	if _, why := (ownerAsk{Kind: "sign", Project: "shop", Title: "Sign the hosting contract"}).checked(); why != "" {
		t.Errorf("the example's card is refused: %s", why)
	}
	// Its flags are the command's own, as the CLI's help says them.
	var help, errs bytes.Buffer
	if code := gm.Run([]string{"help"}, &help, &errs); code != 0 ||
		!strings.Contains(help.String(), "owner propose --kind K --project P --title T [--detail D] [--page P]") {
		t.Fatalf("the CLI's help (%d) doesn't say propose's flags:\n%s", code, help.String())
	}
	for _, word := range strings.Fields(line) {
		word = strings.Trim(word, "`;,.")
		if strings.HasPrefix(word, "--") && !strings.Contains(" --kind --project --title --detail --page --text ", " "+word+" ") {
			t.Errorf("the hire's board line names a flag the command doesn't take: %s", word)
		}
	}
	// Plain words, which the guard reads as a command's, and none of the signs cmd.exe acts on: a start whose message
	// held one would be refused for an agent npm installed on Windows (forCmd).
	for _, r := range line {
		if r > unicode.MaxASCII || unicode.IsControl(r) {
			t.Errorf("the hire's board line holds %q, not plain ASCII", r)
		}
	}
	if _, err := forCmd([]string{"/c", "claude", line}); err != nil {
		t.Errorf("cmd.exe would refuse the hire's board line: %v", err)
	}
}

func TestOnlyAHireIsToldOfTheBoardNotTheGM(t *testing.T) {
	if got := hireBoardWords(Role{ID: gmRole, Name: "General Manager"}); got != "" {
		t.Errorf("the General Manager is told a hire's board line: %q", got)
	}
	for _, id := range []string{"janitor", "minimanager", "reviewer"} {
		if got := hireBoardWords(Role{ID: id}); got != hireBoardLine {
			t.Errorf("%s's hire isn't told the board line: %q", id, got)
		}
	}
}

func TestTheGMsRulesSayToPutUpACardForWhatAHireSaysWaits(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "Resources", "gm", "plugin", "agents", "general-manager.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, board, ok := strings.Cut(string(data), "\n## The owner's board\n")
	if !ok {
		t.Fatal("the GM's rules have no board section")
	}
	board, _, _ = strings.Cut(board, "\n## ")
	mustSay(t, "general-manager.md's board section", board,
		"- Hires only propose (`smolcorp gm owner propose`).",
		"- When a hire tells you something waits on the owner, put a card up even if it didn't propose one.")
}

func TestTheDocsSayWhatAHireIsToldOfTheBoard(t *testing.T) {
	readme := repoText(t, "docs", "manager", "README.md") // its lines joined, as the docs wrap them
	mustSay(t, "docs/manager/README.md", readme,
		"Each employee Smolcorp starts from 1.26.6 on with its own key is told, in its first message, to propose a card and tell the GM when something waits on you, and never to put one up itself.",
		"A desk already running when you update, a Grok employee (it gets no first message) and a desk handed back from T3 Code aren't told; a handed-back desk knows only if it was told before.",
		"When an employee only tells the GM, the GM puts the card up all the same.")
	team := repoText(t, "docs", "team.md")
	mustSay(t, "docs/team.md", team,
		"**What waits on you.** Each hire started from 1.26.6 on with its own key to write to the General Manager",
		"it proposes a card for [your board](office.md#your-board-waiting-on-you) with `smolcorp gm owner propose` and tells the General Manager, and never puts one up itself.",
		"The General Manager is told to put a card up for whatever a hire tells it waits on you, even with no proposal.",
		"A hire in T3 Code or in a plain terminal has no key to propose with, so it isn't told.",
		"Nor is a desk already running when you update, a Grok hire (it gets no first message), or a desk handed back from T3 Code, unless it was told before.")
}

// FXHIREBOARDLINER1 (RTHIREBOARDLINE's N2): an agent npm installed on Windows starts through `cmd.exe /c`, whose line
// is at most cmdLongest characters, the message escaped twice for npm's .cmd script (cmdLine). The board line's share
// of that line is measured for each shipped role's hire, on a brief (its words, where its work is) and on its role's
// own instructions, in a long worktree under a home folder whose name has a space, with a desk's settings file, as
// its launcher starts it; the whole line must stay well under the limit.
func TestTheBoardLineLeavesAnNpmLaunchersCmdLineWellUnderItsLimit(t *testing.T) {
	const (
		shell   = `C:\WINDOWS\system32\cmd.exe`
		home    = `C:\Users\Alexandra Montgomery-Whitfield`
		hireID  = "0a1b2c3d4e5f"
		support = home + `\AppData\Roaming\SauzzeDeck Pro`
		repo    = home + `\Documents\Clients\Northwind Logistics Platform\northwind-logistics-platform-web`
	)
	script := home + `\AppData\Roaming\npm\claude.cmd`
	settings := support + `\hires\` + hireID + `\` + hireSettingsFile
	brief := support + `\hires\` + hireID + `\BRIEF.md`
	longest, share := 0, 0
	for _, role := range shippedRoles {
		if role.ID == gmRole || Agent(role.Agent) != Claude {
			continue
		}
		name := hireWorktreeName(role.ID, hireID)
		tree, branch := repo+`-hires\`+name, hireBranch(hireID, name)
		briefMessage := "Read `" + brief + "` and follow it: it's your brief, as my " + role.Name + ". As it says, your " +
			"first reply must only ask me its questions, all together; wait for my answers before you read code or run commands." +
			deskStartWords(hireWorkWords(tree, branch))
		// Each is readied as its launcher readies it (forItsCmd): an engine hire's brief is handed as its message, so
		// it's checked as any other text, while a hire on its role's own instructions may hold that role's shipped
		// words (shippedRoleWords), so Builder and Issue sorter are measured too (RTCMDROLEWORDS, on the board line's N2).
		messages := map[string]struct {
			text     string
			startEnv *hireStartEnv
		}{
			"a brief":              {briefMessage, &hireStartEnv{Message: briefMessage}},
			"its own instructions": {role.firstMessageIn(tree, hiredIntoGeneralFolder, pickedStart{}), nil},
		}
		run := &launcherRun{role: role.ID}
		for on, m := range messages {
			line := func(message string) (int, error) {
				args := append([]string{"/c", script, "--settings=" + settings}, role.arguments(message)...)
				ready, err := run.forItsCmd(role.Agent, shell, args, m.startEnv)
				if err != nil {
					return 0, err
				}
				return len(cmdLine(shell, ready[1], ready[2:])), nil
			}
			message := m.text
			without, err := line(message)
			if err != nil {
				t.Errorf("%s's hire on %s: cmd.exe would refuse its start even without the board line: %v", role.ID, on, err)
				continue
			}
			with, err := line(message + deskStartWords(hireBoardWords(role)))
			if err != nil {
				t.Errorf("%s's hire on %s: cmd.exe would refuse its start for the board line: %v", role.ID, on, err)
				continue
			}
			if with > longest {
				longest = with
			}
			if with-without > share {
				share = with - without
			}
			if with > cmdLongest/2 {
				t.Errorf("%s's hire on %s: its npm start line is %d characters (%d of them the board line), over half of cmd.exe's %d",
					role.ID, on, with, with-without, cmdLongest)
			}
		}
	}
	if longest == 0 {
		t.Fatal("no shipped role's hire was measured")
	}
	t.Logf("the board line takes %d characters of an npm start line; the longest line is %d of cmd.exe's %d", share, longest, cmdLongest)
}
