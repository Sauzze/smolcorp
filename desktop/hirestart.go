package desktop

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/Sauzze/smolcorp/internal/guard"
)

// A hire's start (Phase 6 T602, with T704 and T705; SG2): what a hire's tmux
// pane starts, its agent in its worktree with its own environment. The engine
// builds a hireStart after making the worktree; its plan goes to the pane only
// through its start ticket (deskstart.go), never through a file or a shell.
// The .claude.json editor (pre-trust, the API-key approval) is claudejson.go.
//
// A hire never acts as the GM: its start unsets any SMOLCORP_GM_TOKEN, and
// hireEnvironment (hire.go) strips it from the hire's tmux too. Only the GM's
// start is the GM's (GMToken, made new at its hire), and a GM never has a send
// key. On a Mac a start puts no key in the desk's environment: only markers
// (its start id), and its pane's process becomes its root as it takes its
// ticket; each key is handed over when the desk asks for it (gmhandover.go,
// deskroots.go). Elsewhere the GM's token, a hire's send key, a desk's hook key
// and the API key go in its environment, as before.

// shellQuoted is text as one word to a shell, whatever it holds.
func shellQuoted(text string) string { return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'" }

// testCopySources keeps the account's user settings out of a test copy's Claude Code.
const testCopySources = "--setting-sources=project,local"

// hireKeyEnvironment is the variable a hire signs its mail with (the CLI reads
// it, and with it set never reads a token file).
const hireKeyEnvironment = "SMOLCORP_HIRE_KEY"

// hireStart is everything one hire's start holds.
type hireStart struct {
	Role    Role
	Message string // the first message
	// ConfigDir is the Claude account's config folder. With none, DefaultAccount
	// says ~/.claude's account, which clears any CLAUDE_CONFIG_DIR left over from
	// the terminal; with neither, no account was named and the start says nothing.
	ConfigDir      string
	DefaultAccount bool
	CLIDir         string // the folder holding the app's own `smolcorp`, put on this agent's PATH
	Ports          string // "4100-4103"; "" for an unmanaged hire
	SendKey        string // the hire's own send key
	HookKey        string // the desk's own hook key, made for this start (hookkeys.go)
	GMToken        string // the GM's token, for the gm role's start only
	GMStart        string // its start id, on a Mac its marker in place of the token (gmhandover.go): made by plan
	// StartID is the start's id on a Mac, every marker's value and its root's (deskroots.go): made by plan.
	StartID string
	APIKey  bool // run on the API key in the secret store, never written down
	// Under the Mac app, the API key itself, read through the bridge for this hire alone (hireapikey.go). On a Mac it
	// is only checked: the desk's Claude Code asks for the key through its apiKeyHelper. Elsewhere "" reads the
	// secret store when the pane asks.
	KeyText string
	// Settings are the hire's own Claude Code settings file and its seal (writeHireSettings), for Claude Code only.
	Settings sealedSettings
	// Resume is a Claude Code session to go on with, by its id alone, never a path: `--resume <id>`, then the first
	// message when there is one (a hire keeping a conversation, hireresume.go), and none for Hand back (t3takeover.go).
	// Fork starts a session of its own from it (`--fork-session`), never under the id it goes on from.
	Resume string
	Fork   bool
	// The General Manager's plugin folder (gmPluginFolder), for the gm role on Claude Code only, and the program its
	// tools run, "" when there's none: the tools are then left without it, and the GM is told (gmIntroduction).
	GMPlugin, GMCLI string
	// DeskClaude is the desk's own Claude folder (deskclaude.go), made for this start: its CLAUDE_CONFIG_DIR, with
	// the account's sign-in found through CLAUDE_SECURESTORAGE_CONFIG_DIR (ConfigDir, "" for ~/.claude's). "" for
	// none: the account's own folder, as before SA-X8.
	DeskClaude string
	// DeskTemp is the desk's own temp folder (desktemp.go), made for this start: its Claude Code's CLAUDE_CODE_TMPDIR,
	// so its images, background output and scratchpad are kept apart from every other session's. "" for none.
	DeskTemp string
	// A test copy: both set, and the port not one a real Smolcorp owns.
	TestPort       int
	TestSupportDir string
}

// envChange is one change to the desk's environment, in order: Value set, or the name unset.
type envChange struct {
	Name, Value string
	Unset       bool
}

// deskPlan is a desk's start as the engine knows it when it starts the pane: which agent, its words, and its
// environment's changes. The program is found, and checked, only when the pane asks.
type deskPlan struct {
	Agent   string
	Words   []string
	Changes []envChange
	// PathFirst is put first on the agent's PATH: the folder of the app's own smolcorp.
	PathFirst string
	// APIKey reads the API key from the secret store when the pane asks: the start stops without it.
	APIKey bool
	// Settings are the agent's settings file, checked against its seal just before it starts (Claude Code's alone).
	Settings sealedSettings
	// GMStart is the GM's start id on a Mac, and GMCheck its token's hash: its pane's process becomes the GM's root
	// as it takes its ticket, while the token is still that one (gmhandover.go).
	GMStart, GMCheck string
	// StartID is the start's id on a Mac, and SendKey and HookKey the keys it was given: its pane's process becomes
	// the desk's root as it takes its ticket, and the keys are kept for its asks (deskroots.go), never in its
	// environment.
	StartID, SendKey, HookKey string
	// APIKeyHelper is set, on a Mac, for a start on the API key, whose sealed settings name its apiKeyHelper
	// (hireSettingsOptions.APIKeyHelper): its root is then the one the API key is handed to (deskroots.go).
	APIKeyHelper bool
}

// deskToolEnvironment is set on every desk Smolcorp starts, whatever its agent, after its own variables: tools
// that would write where Smolcorp's sandbox refuses them, told not to (SANDBOX-PLAN §A4.3). Claude Code's auto-update
// writes over the Claude Code Smolcorp checked. Later pieces add theirs after these.
//
// HUSKY=0 is left out on purpose (RT126SAT1 B1): husky's hook runner reads it too, so it would skip the project's own
// pre-commit, commit-msg and pre-push hooks at every desk's commit. husky's install, which npm runs as a project's
// prepare, only prints an error when the shared git config is refused, and npm carries on (owner, Q2: "husky-style
// hook installs fail in hires"). A HUSKY the owner's terminal has passes through as it was.
var deskToolEnvironment = []envChange{{Name: "DISABLE_AUTOUPDATER", Value: "1"}}

// realSmolcorpPorts are the ports of the real Smolcorps: a test copy never takes one.
var realSmolcorpPorts = []int{7710, 7720, 7730}

// agentOrClaude is the agent a program names, and Claude for one that isn't
// known, as the Mac does. An ACP agent ("acp:gemini", known or not) is never read as Claude: it is returned as it
// is, so every check that asks "is this Claude Code?" says no to it, and the fence's account, hooks and T3 Code
// checks agree with hireWith's refusal of it.
func agentOrClaude(program string) Agent {
	if agent := Agent(program); slices.Contains(agents, agent) || agent.IsACP() {
		return agent
	}
	return Claude
}

// testCopyPort is the port of a test copy of Smolcorp, or 0 for the office's own.
func testCopyPort() int {
	if Port != portFromEnvironment("") {
		return Port
	}
	return 0
}

// testCopyRefusal is why a test copy won't hire program, or nil (T721). Claude
// on the default account, or on none named, would use the real office's login:
// refused before anything is made. Another agent is refused too, as the Mac's
// Deck.testCopyRefusal: it reports through its own hooks, to the real office.
func testCopyRefusal(testPort int, program, configDir string) error {
	if testPort == 0 {
		return nil
	}
	if agentOrClaude(program) != Claude {
		return &hireRefusal{Status: 409, Message: testCopyOnlyClaude}
	}
	if configDir == "" {
		return &hireRefusal{Status: 409, Message: "This is a test copy of Smolcorp, so it never hires Claude on the default account: that is the real office's login. Hire from the real Smolcorp."}
	}
	// A Mac's test copy hires on a named account, as the Mac's Swift engine does (Deck.testCopyAccountRefusal):
	// its trust goes in that account's own .claude.json, and its hire reports through its settings file.
	if runtime.GOOS == "darwin" {
		return nil
	}
	return &hireRefusal{Status: 409, Message: "A test copy's hires on a named account aren't set up yet, so none is started."}
}

// testCopyOnlyClaude is the Mac's TestCopy.Refused.hiring, word for word.
const testCopyOnlyClaude = "This is a test copy of Smolcorp: only Claude Code hires here, because another agent would report to the real one."

// sendKeyFor is the send key hire hireID's start holds, made now by
// newSendKey (T726) against its registry row, so the hire must be written down
// first. The GM never has one (with a key and its token it would be taken for
// a hire, T713): "" with no error.
func sendKeyFor(role Role, hireID string) (string, error) {
	if role.ID == gmRole {
		return "", nil
	}
	return newSendKey(registryPath(), hireID)
}

// plan is the desk's start, handed to its pane by its ticket (deskstart.go), or why there isn't one (when in
// doubt, refuse). Nothing of it is written down, and no shell runs it.
func (h hireStart) plan() (deskPlan, error) {
	agent := agentOrClaude(h.Role.Agent)
	if agent.IsACP() {
		// Hiring an ACP agent is A5's: its start isn't one that execs its name.
		return deskPlan{}, errors.New(acpNotHiredYet)
	}
	claude := agent == Claude
	// On a Mac, one id for the start: every marker's, and its root's.
	if gmHandOverHere && h.StartID == "" && (h.GMToken != "" || h.SendKey != "" || h.HookKey != "" || h.APIKey) {
		h.StartID = cmp.Or(h.GMStart, newGMStartID())
	}
	if h.GMToken != "" && gmHandOverHere && h.GMStart == "" {
		h.GMStart = h.StartID
	}
	secrets, err := h.environmentChanges()
	if err != nil {
		return deskPlan{}, err
	}
	var words []string
	// Its settings by their sealed file alone (settingsfile.go): never the settings themselves.
	if claude && h.Settings != (sealedSettings{}) {
		if h.Settings.Path == "" || strings.HasPrefix(h.Settings.Path, "{") || len(h.Settings.Sum) != len(guard.SettingsSumBlank) {
			return deskPlan{}, errors.New("a desk's settings go to its Claude Code only as their sealed file")
		}
		words = append(words, "--settings="+h.Settings.Path)
	}
	// A test copy's hire doesn't load the account's own settings (the real app's hooks are in them):
	// its settings file reports to the copy.
	if claude && h.TestPort != 0 {
		words = append(words, testCopySources)
	}
	// The GM's rules, skills and tools: its plugin, and its agent as the session's (GMPlugin.Launch.arguments).
	if claude && h.GMPlugin != "" {
		words = append(words, "--plugin-dir="+h.GMPlugin, "--agent="+gmPluginName+":"+gmPluginAgent)
	}
	if claude && h.Resume != "" {
		// A path would have Claude Code load that file and write the session's turns back into it (DSGMRESUME §1.2).
		if !t3SessionShape.MatchString(h.Resume) {
			return deskPlan{}, errors.New("a desk goes on with a conversation by its id alone")
		}
		words = append(words, h.Role.resumeArguments(h.Resume, h.Fork, h.Message)...)
	} else if h.Fork {
		return deskPlan{}, errors.New("a desk starts a session of its own only from one it goes on with")
	} else {
		words = append(words, h.Role.arguments(h.Message)...)
	}
	changes := []envChange{{Name: "SMOLCORP_GM_TOKEN", Unset: true}}
	if claude {
		if h.DeskClaude != "" {
			// Its own folder, on the account named: never one the terminal's environment would pick.
			if h.ConfigDir == "" && !h.DefaultAccount {
				return deskPlan{}, errors.New("a desk's own Claude folder needs its account named")
			}
			changes = append(changes, envChange{Name: "CLAUDE_CONFIG_DIR", Value: h.DeskClaude},
				envChange{Name: secureStorageEnvironment, Value: h.ConfigDir})
		} else if h.ConfigDir != "" {
			changes = append(changes, envChange{Name: "CLAUDE_CONFIG_DIR", Value: h.ConfigDir})
		} else if h.DefaultAccount {
			changes = append(changes, envChange{Name: "CLAUDE_CONFIG_DIR", Unset: true})
		}
		// Its own temp folder, never the shared one, nor one the terminal's environment names (FXCLAUDETMP).
		if h.DeskTemp != "" {
			changes = append(changes, envChange{Name: deskTempEnvironment, Value: h.DeskTemp})
		}
	}
	// Where the plugin's tools find the program, and nothing, if there is none, even from the terminal's.
	if claude && h.GMPlugin != "" {
		changes = append(changes, envChange{Name: gmCLIEnvironment, Value: h.GMCLI, Unset: h.GMCLI == ""})
	}
	// The GM's Claude Code starts with its own memory off, whatever Smolcorp inherited (claudeMemoryStart).
	if claude && h.Role.ID == gmRole {
		changes = append(changes, claudeMemoryStart...)
	}
	// A resumed Claude Code never runs again by itself a call held when its session ended (hireresume.go).
	if claude && h.Resume != "" {
		changes = append(changes, envChange{Name: deferredToolResumeOff, Value: "1"})
	}
	plan := deskPlan{Agent: string(agent), Words: words, Changes: slices.Concat(changes, secrets, deskToolEnvironment), PathFirst: h.CLIDir,
		APIKey: h.APIKey && h.KeyText == "" && !gmHandOverHere}
	if h.GMToken != "" && gmHandOverHere {
		plan.GMStart, plan.GMCheck = h.GMStart, hashKey(h.GMToken)
	}
	if gmHandOverHere {
		plan.StartID, plan.SendKey, plan.HookKey, plan.APIKeyHelper = h.StartID, h.SendKey, h.HookKey, h.APIKey
	}
	if claude {
		plan.Settings = h.Settings
	}
	return plan, nil
}

// environmentChanges are the hire's own variables: its ports, its send key, a test copy's port and folder (T704),
// and its own hook key (X10). Elsewhere than a Mac, the API key is read from the secret store when the pane asks
// (deskPlan.APIKey), so the start stops rather than fall back to the subscription. On a Mac, the send and hook keys'
// markers in their place, and a desk on the API-key account has none of Anthropic's key variables: its Claude Code
// asks for the key through its apiKeyHelper (hiresettings.go).
func (h hireStart) environmentChanges() ([]envChange, error) {
	var changes []envChange
	set := func(name, value string) { changes = append(changes, envChange{Name: name, Value: value}) }
	if h.GMPlugin != "" && h.Role.ID != gmRole {
		return nil, errors.New("only the General Manager starts with its plugin")
	}
	if h.GMToken != "" {
		if h.Role.ID != gmRole || h.SendKey != "" {
			return nil, errors.New("only the General Manager's start holds its token, and never with a send key")
		}
		// On a Mac its marker alone: any program, a desk's too, can read a process's environment there, so the
		// token is handed over when the GM asks (gmhandover.go). Elsewhere the token, as before.
		if !gmHandOverHere {
			set("SMOLCORP_GM_TOKEN", h.GMToken)
		} else if gmStartIDShaped(h.GMStart) {
			set(gmStartEnvironment, h.GMStart)
		} else {
			return nil, errors.New("the General Manager's start has no start id")
		}
	}
	if h.Ports != "" {
		set("SMOLCORP_HIRE_PORTS", h.Ports)
	}
	if h.SendKey != "" && !gmHandOverHere {
		set(hireKeyEnvironment, h.SendKey)
	} else if h.SendKey != "" {
		set(hireStartEnvironment, h.StartID)
	}
	if h.TestPort != 0 || h.TestSupportDir != "" {
		if h.TestPort <= 0 || h.TestPort > 65535 || h.TestSupportDir == "" {
			return nil, errors.New("a test copy's hire needs both its port and its support folder")
		}
		for _, live := range realSmolcorpPorts {
			if h.TestPort == live {
				return nil, fmt.Errorf("a test copy never uses port %d", live)
			}
		}
		set("SMOLCORP_PORT", strconv.Itoa(h.TestPort))
		set("SMOLCORP_TEST_SUPPORT_DIR", h.TestSupportDir)
	}
	if h.KeyText != "" {
		if !h.APIKey || !isHireKeyText(h.KeyText) {
			return nil, errors.New("only a hire on the API-key account is given a key, and only one that is a key")
		}
		if !gmHandOverHere {
			set("ANTHROPIC_API_KEY", h.KeyText)
		}
	}
	if h.APIKey && gmHandOverHere {
		// Either of these would go before its apiKeyHelper.
		changes = append(changes, envChange{Name: "ANTHROPIC_API_KEY", Unset: true}, envChange{Name: "ANTHROPIC_AUTH_TOKEN", Unset: true})
	}
	if h.HookKey != "" && !gmHandOverHere {
		set(hookKeyEnvironment, h.HookKey)
	} else if h.HookKey != "" {
		set(hookStartEnvironment, h.StartID)
	}
	if gmHandOverHere && (h.SendKey != "" || h.HookKey != "") && !gmStartIDShaped(h.StartID) {
		return nil, errors.New("a desk's start has no start id")
	}
	return changes, nil
}

// The General Manager's plugin for Claude Code (GMPlugin.swift): its rules (an agent), its skills and its tools
// (the `smolcorp mcp` server), bundled in Smolcorp.app at Resources/gm/plugin and loaded by the GM's start line.
// Its playbook is a file the GM keeps in its own folder, never in Smolcorp's support folder.
const (
	// gmPluginName is the plugin's name in its manifest, and gmPluginAgent the agent that is the GM's rules.
	gmPluginName  = "smolcorp-gm"
	gmPluginAgent = "general-manager"
	// gmCLIEnvironment is where the plugin's tools find the command line program (its .mcp.json).
	gmCLIEnvironment = "SMOLCORP_CLI"
)

// gmPluginFolder is the GM's plugin bundled beside cli, Smolcorp.app's Resources/gm/plugin beside its bin folder,
// or "" when it isn't there: a build run from the source folder, and Linux and Windows, whose packages don't ship it.
func gmPluginFolder(cli string) string {
	if cli == "" {
		return ""
	}
	plugin := filepath.Join(filepath.Dir(filepath.Dir(cli)), "gm", "plugin")
	if _, err := os.Stat(filepath.Join(plugin, ".claude-plugin", "plugin.json")); err != nil {
		return ""
	}
	return plugin
}

// gmIntroduction is what the GM is told besides its brief: its role, its folder, and its tool (Deck.gmIntroduction),
// that its tools aren't there when its plugin is loaded without the program they run, and where its memory is read
// (gmMemorySentence): one fixed sentence, never what memory holds (MEM4). A GM with a workspace (gmWorkspace,
// FXGMROOT) is told it reads the folder it starts in and writes in its workspace and its plans folder there, and to
// say so as it introduces itself.
func gmIntroduction(folder, workspace, plans string, toolsMissing bool) string {
	folder = shownInWords(folder) // on one line, whatever its name (FXPICKEDPROJECTR2, B1)
	text := "You are the General Manager of this team. Your folder is " + folder + ". Your tool for the team is the command `smolcorp gm`; " +
		"it is already set up to reach Smolcorp, so don't look for a token or a key. " + gmMemorySentence
	if workspace != "" {
		text += " " + gmWorkspaceWords(folder, workspace, plans)
	}
	if toolsMissing {
		text += " The `smolcorp` tools are not available in this copy of Smolcorp: say so to the owner, and use the command `smolcorp gm` only if it is on your PATH."
	}
	return text
}

// gmProjectSentence is how a GM with a workspace starts a new project, which its sandbox can't make (gmproject.go).
const gmProjectSentence = "To start a new project, ask Smolcorp: `smolcorp gm project new <name>`, or `smolcorp gm project new <name> --clone <https address>` for a clone."

// gmWorkspaceWords are a GM's start words on where it writes, when it has a workspace (FXGMROOT): its sandbox lets it
// read folder and write only in workspace and in plans, the folder there where Claude Code keeps its plan files, and
// it tells the owner both, plainly, as it introduces itself (FXGMROOTR1, the owner's ruling: the owner knows where
// plans live).
func gmWorkspaceWords(folder, workspace, plans string) string {
	folder, workspace, plans = shownInWords(folder), shownInWords(workspace), shownInWords(plans) // FXPICKEDPROJECTR2, B1
	return "You read the projects in " + folder + " and don't change them: your hires change the code. " +
		"Your workspace is " + workspace + ": your notes, your briefs, your playbook and your other files go there. " +
		"Your sandbox refuses every other write in " + folder + ", except your plan files, which Claude Code keeps in " + plans + ". " +
		gmProjectSentence + " " +
		"When you introduce yourself to the owner, say so plainly: \"I read your projects; hires change the code; my own notes go in " + workspace +
		", and my plans in " + plans + ".\""
}

// oneLine keeps a role's name on the comment line it goes in.
func startOneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// resumeScriptPrefix starts the name of a start script that resumes a hire handed back from T3 Code
// (t3ResumeInTmux): one left behind is that hire's, never a new hire's (removeLeftStartScripts).
const resumeScriptPrefix = "hire-resume-"
