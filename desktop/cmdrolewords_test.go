package desktop

import (
	"encoding/json"
	"maps"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// npmStart is a shipped role's start on its own instructions through an agent npm installed as a .cmd script, as the
// launcher readies it for cmd.exe (FXCMDROLEWORDS): what its agent is to be given, the role's arguments with the
// message's lines made spaces, as cmd.exe can carry them (want), what forCmd let through (ready, after /c and the
// script, or err), and the role's own words, each to come through whole.
type npmStart struct {
	name  string
	agent Agent
	words []string
	want  []string
	ready []string
	err   error
}

// npmLineBreaks are the message's line breaks, each run of them one space through cmd.exe.
var npmLineBreaks = regexp.MustCompile(`[\r\n]+`)

// npmStartsOfShippedRoles are every shipped role's starts through script, run by shell, on each of agents that takes a
// first message, as hows says: from a terminal, at a pinned desk, into the folder for hires, and on a project the office
// picked (picked). Each role's setup is the shipped one, its agent changed.
func npmStartsOfShippedRoles(t *testing.T, shell string, script func(Agent) string, agents []Agent, picked bool, hows ...roleStart) []npmStart {
	t.Helper()
	folder := filepath.Join(homeDir, "Projects", "Ada Lovelace web")
	var starts []npmStart
	for _, agent := range agents {
		roles := slices.Clone(shippedRoles)
		for i := range roles {
			roles[i].Agent = string(agent)
		}
		config, err := json.Marshal(map[string]any{"roles": roles})
		if err != nil {
			t.Fatal(err)
		}
		writeFile(t, configFile, string(config))
		type how struct {
			name string
			run  launcherRun
		}
		var runs []how
		for _, h := range hows {
			runs = append(runs, map[roleStart]how{
				startedHere:            {"from a terminal", launcherRun{}},
				hiredAtPinnedDesk:      {"at a pinned desk", launcherRun{hire: "a-token", pinned: true}},
				hiredIntoGeneralFolder: {"into the folder for hires", launcherRun{hire: "a-token"}},
			}[h])
		}
		if picked {
			runs = append(runs, how{"on a picked project", launcherRun{hire: "a-token", project: "web", branch: "hire/ada-web"}})
		}
		for _, role := range shippedRoles {
			for _, h := range runs {
				run := h.run
				run.role = role.ID
				found, err := run.roleStartArguments(folder, "", "")
				if err != nil {
					t.Fatalf("%s on %s %s: %v", role.ID, agent, h.name, err)
				}
				start := npmStart{name: role.ID + " on " + string(agent) + " " + h.name, agent: agent,
					words: append(slices.Clone(role.Questions), role.Instructions)}
				for _, arg := range found[1:] {
					start.want = append(start.want, npmLineBreaks.ReplaceAllString(arg, " "))
				}
				program := script(agent)
				ready, err := run.forItsCmd(found[0], shell, append([]string{"/c", program}, found[1:]...), nil)
				start.err = err
				if err == nil {
					if len(ready) < 2 || ready[0] != "/c" || ready[1] != program {
						t.Fatalf("%s: cmd.exe is handed %q, not /c and the script first", start.name, ready)
					}
					start.ready = ready[2:]
				}
				starts = append(starts, start)
			}
		}
	}
	return starts
}

// Builder's and Issue sorter's own questions quote words, which cmd.exe acts on, and forCmd refused them: on Windows an
// npm-installed agent couldn't start either on its own instructions (FXCMDROLEWORDS). Every shipped role, on each agent
// that takes a first message and each way a launcher starts it, now starts there, its agent handed the role's words
// byte for byte; only the message's line breaks are spaces, as cmd.exe ends a command at one. The real cmd.exe's half
// is TestTheShippedRolesOwnWordsComeThroughARealCmdExeAsTheyWere (Windows).
func TestEveryShippedRoleStartsThroughAnNpmScriptWithItsOwnWords(t *testing.T) {
	isolate(t)
	shell := `C:\Windows\System32\cmd.exe`
	script := func(agent Agent) string { return `C:\Users\Ada Lovelace\AppData\Roaming\npm\` + string(agent) + ".cmd" }
	starts := npmStartsOfShippedRoles(t, shell, script, []Agent{Claude, Codex, Gemini, OpenCode}, true,
		startedHere, hiredAtPinnedDesk, hiredIntoGeneralFolder)
	if want := len(shippedRoles) * 4 * 4; len(starts) != want {
		t.Fatalf("%d starts were made, want %d", len(starts), want)
	}
	acted := map[string]bool{}
	for _, start := range starts {
		if start.err != nil {
			t.Errorf("%s is refused: %v", start.name, start.err)
			continue
		}
		if !slices.Equal(start.ready, start.want) {
			t.Errorf("%s: its agent is handed\n%q\nwant\n%q", start.name, start.ready, start.want)
		}
		message := strings.Join(start.ready, "\x00")
		for _, words := range start.words {
			if !strings.Contains(message, words) {
				t.Errorf("%s: its agent isn't handed %q whole", start.name, words)
			}
			if strings.ContainsAny(words, `"%&|<>^`) {
				acted[strings.Fields(start.name)[0]] = true // its id
			}
		}
	}
	// The two the fix is for are among them, quotes and all: a row that met none would prove nothing.
	for _, id := range []string{"builder", "issue-sorter"} {
		if !acted[id] {
			t.Errorf("%s's own words hold nothing cmd.exe acts on any more: this row no longer checks what it was for", id)
		}
	}
	t.Logf("shipped roles whose own words hold a character cmd.exe acts on: %q", slices.Sorted(maps.Keys(acted)))
}

// What the app didn't write itself is still refused before cmd.exe is handed it, beside a shipped role's own words or
// in place of them: a folder's name, a role of your own quoting the same words, a shipped role whose words you changed
// in setup, and an engine hire's message, even one that quotes the role's own words, or makes them up from pieces of
// them (FXCMDROLEWORDSR1). The role's own message passes, an engine hire's on no brief included. An agent started
// without cmd.exe, or with no role, is handed its arguments as they are.
func TestCmdIsStillNeverHandedWhatItWouldActOnBesideARolesOwnWords(t *testing.T) {
	isolate(t)
	builder := shippedRoles[slices.IndexFunc(shippedRoles, func(r Role) bool { return r.ID == "builder" })]
	sorter := shippedRoles[slices.IndexFunc(shippedRoles, func(r Role) bool { return r.ID == "issue-sorter" })]
	mine := Role{ID: "mine", Name: "Mine", Agent: "claude", Instructions: builder.Questions[1]}
	edited := builder
	edited.Instructions = `Build it, and say "ready" when it's done.`
	config, err := json.Marshal(map[string]any{"roles": []Role{edited, sorter, mine}})
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, configFile, string(config))
	// Issue sorter's first question set where its third has a space: taking the first out, as forCmd does, makes the
	// third whole, which a message the role didn't make must not be let through by.
	space := strings.Index(sorter.Questions[2], " ")
	straddle := sorter.Questions[2][:space] + sorter.Questions[0] + sorter.Questions[2][space+1:]
	shell, script := `C:\Windows\System32\cmd.exe`, `C:\Users\Ada\AppData\Roaming\npm\claude.cmd`
	for _, c := range []struct {
		name, role, folder string
		startEnv           *hireStartEnv
		refused            bool
	}{
		{"a folder whose name has & in it, beside Builder's own words", "builder", filepath.Join(homeDir, "Ada & Co"), nil, true},
		{"a role of your own quoting Builder's words", "mine", filepath.Join(homeDir, "web"), nil, true},
		{"Builder with your own instructions", "builder", filepath.Join(homeDir, "web"), nil, true},
		{"an engine hire's message", "builder", filepath.Join(homeDir, "web"), &hireStartEnv{Message: `Read "BRIEF.md" & follow it.`}, true},
		{"an engine hire's message quoting Builder's own question", "builder", filepath.Join(homeDir, "web"),
			&hireStartEnv{Message: "Read BRIEF.md first, then answer: " + builder.Questions[1]}, true},
		{"an engine hire's message making up Issue sorter's question from two of its own", "issue-sorter", filepath.Join(homeDir, "web"),
			&hireStartEnv{Message: straddle}, true},
		{"Issue sorter's own message", "issue-sorter", filepath.Join(homeDir, "web"), nil, false},
		{"Issue sorter's own message, for an engine hire with no brief", "issue-sorter", filepath.Join(homeDir, "web"), &hireStartEnv{}, false},
	} {
		run := &launcherRun{role: c.role}
		message := ""
		if c.startEnv != nil {
			message = c.startEnv.Message
		}
		found, err := run.roleStartArguments(c.folder, message, "")
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		args := append([]string{"/c", script}, found[1:]...)
		ready, err := run.forItsCmd(found[0], shell, slices.Clone(args), c.startEnv)
		if c.refused && err == nil {
			t.Errorf("%s goes to cmd.exe as %q", c.name, ready)
		}
		if !c.refused && err != nil {
			t.Errorf("%s is refused: %v", c.name, err)
		}
		// Started as itself, not through cmd.exe (the program started is the agent named), the same arguments are
		// handed on untouched, even shaped as cmd.exe's.
		if ready, err := run.forItsCmd(script, script, slices.Clone(args), c.startEnv); err != nil || !slices.Equal(ready, args) {
			t.Errorf("%s, started without cmd.exe, is handed %q, %v", c.name, ready, err)
		}
	}
	// `smolcorp run claude …` with no role, through npm's script: what the owner typed is handed on untouched, as it was
	// before roles reached cmd.exe at all.
	typed := []string{"/c", script, "--", `fix "it" & say 100% ^ done | <here>`}
	if ready, err := (&launcherRun{}).forItsCmd("claude", shell, slices.Clone(typed), nil); err != nil || !slices.Equal(ready, typed) {
		t.Errorf("a run with no role, through cmd.exe, is handed %q, %v", ready, err)
	}
}

// forCmd lets the shipped roles' own words through on the text alone, and cmdLine is what makes them safe on cmd.exe:
// only a " is known to come through a real one as it was. Each shipped question and instructions hold no other
// character cmd.exe acts on, no ! (taken by delayed expansion), no % and no line break (FXCMDROLEWORDSR1).
func TestTheShippedRolesOwnWordsHoldNothingCmdExeActsOnButAQuote(t *testing.T) {
	for _, role := range shippedRoles {
		for _, words := range append(slices.Clone(role.Questions), role.Instructions) {
			if i := strings.IndexAny(words, "!%\r\n&|<>^"); i >= 0 {
				t.Errorf("%s's own words hold %q, which cmd.exe may act on: %q. Before it ships, a Windows run of "+
					"TestTheShippedRolesOwnWordsComeThroughARealCmdExeAsTheyWere must show it comes through a real cmd.exe "+
					"and npm's script as it was, and this row must then allow it", role.ID, words[i:i+1], words)
			}
		}
	}
}
