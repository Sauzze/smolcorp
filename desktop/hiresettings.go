package desktop

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Sauzze/smolcorp/internal/disclaim"
	"github.com/Sauzze/smolcorp/internal/guard"
)

// A manager hire's own Claude Code settings, ported from the Mac's HireSettings.swift:
// made for that hire alone and written to a file in its own folder that it can read and never write, sealed by its
// hash (settingsfile.go, SETTINGSFILE1), which its Claude Code is started with (--settings <file>): never the
// settings themselves in its command line, and never a file a hire could change (SANDBOX-PLAN §3.4, SG1).
// Settings given there rank above the account's, the project's and the local ones,
// which are merged under them. They hold
//
//   - deny rules for the plain forms of what the guard refuses (push, deploy, publish…),
//     for reading .env files and Claude's session transcripts, and for editing Claude's
//     settings and this app's files;
//   - the guard (`smolcorp guard`) as a PreToolUse hook before every tool call, with the
//     core's copy of the owner's guard in its own command line (--groups), and with the
//     settings file and its seal (--settings, --sum), which it checks before every call and,
//     as a PostToolUse and PostToolUseFailure hook (--after), after it;
//   - the guard as a ConfigChange hook (`smolcorp guard --config`), which refuses every
//     reload of the account's, the project's or the local settings during the session;
//   - every one of this app's hooks run without a shell (command and args), and with
//     onFailure "block": a guard that times out, is killed or fails refuses the call;
//   - pinned keys a lower file could otherwise loosen: the permission mode, always set,
//     bypass mode switched off, an empty shell prefix and a fixed shell, and
//     disableAllHooks:false;
//   - auto mode, where the account allows it;
//   - Claude Code's own sandbox switched off ("sandbox":{"enabled":false}): a desk runs inside Smolcorp's
//     sandbox, where Claude Code's can't start one of its own (SANDBOX-PLAN §A4.3), and a project's settings,
//     which rank below these, can't switch it back on;
//   - the GM's only: Claude Code's own memory switched off (claudeMemoryOff, with its start's claudeMemoryStart), so
//     the GM keeps no notes but Smolcorp's.
//
// Deny rules only see the start of a command, so they stop the plain forms; the guard
// sees the rest. A deny rule beats an allow, so the hire's own STATUS.md, which it must
// write, is never covered by a rule: the support folder is denied piece by piece, never
// as a whole. The GM's file is the same with its own guard profile; a hire never gets
// the GM's token, and the rules below keep it out of the token, the setup key, the hook
// key, other hires' folders and the app's state.
//
// The tmux engine names the file in the desk's start (hirestart.go); the Windows
// launcher gets its name with the hire's start environment (hirestartenv.go). A desk is
// started only on a Claude Code that takes onFailure (claudeVersionRefusal).

// hireGuardFile is the app's guard rules file, in the support folder.
const hireGuardFile = "hire-guard.json"

// hireSettingsFile is the name of a desk's settings file in its own folder (settingsfile.go).
const hireSettingsFile = "settings.json"

// hireKnownFolders are the folders the app makes in its support folder, besides
// hires: denied even when absent, so one made later is covered too.
var hireKnownFolders = []string{"briefs", "recaps"}

// guardGroup is one group the guard refuses, as `smolcorp guard --print` says it.
type guardGroup struct {
	Name     string   `json:"name"`
	On       bool     `json:"on"`
	Commands []string `json:"commands"`
}

// claudeProfile is a Claude Code account's config folder (CLAUDE_CONFIG_DIR).
type claudeProfile struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
}

// guardProfile chooses whose guard rules a file carries: a hire's, or the GM's own.
type guardProfile string

const (
	guardHire guardProfile = "hire"
	guardGM   guardProfile = "gm"
)

// arguments are the words after `guard` that choose it. A hire's has none.
func (p guardProfile) arguments() []string {
	if p == guardGM {
		return []string{"--profile", "gm"}
	}
	return nil
}

// hireRefusal is why a hire can't be started: the status and words the front desk gives.
type hireRefusal struct {
	Status  int
	Message string
	// keyTaken: a fire refused while the records' key can't be read, once the hire's session was ended and its send
	// key taken away for the run (heldFire).
	keyTaken bool
	// once: for a refusal of the installed Claude Code (claudeResumeVersionRefusal), what has to happen before asking
	// again will work, as the end of « …again once Claude Code is updated ».
	once string
}

func (r *hireRefusal) Error() string { return r.Message }

var errGuardMissing = &hireRefusal{Status: 409, Message: "This copy of Smolcorp has no smolcorp command inside it, so a hire can't be guarded, and Smolcorp won't start one unguarded. Install a build of Smolcorp that includes it."}

// guardRunner runs `tool arguments`: its status and output, ok false if it couldn't be run.
type guardRunner func(tool string, arguments []string) (status int, output string, ok bool)

func runGuardTool(tool string, arguments []string) (int, string, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var out bytes.Buffer
	command := disclaim.Cmd(exec.CommandContext(ctx, tool, arguments...))
	command.Stdout = &out
	if err := command.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode(), out.String(), true
		}
		return 0, "", false
	}
	return 0, out.String(), true
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	return runtime.GOOS == "windows" || info.Mode()&0o111 != 0
}

// hireFolder is the hire's own folder in the support folder, where its settings, brief and status go.
func hireFolder(support, hireID string) string {
	return filepath.Join(support, "hires", hireID)
}

// guardGroups is the groups in force, as the guard itself reads them, from held (the
// core's copy, as --groups gives it) and what the rules file adds: the app and the hook
// never disagree. Nil if it can't be run or says something we can't read.
func guardGroups(tool, rules, held string, profile guardProfile, run guardRunner) []guardGroup {
	arguments := append([]string{"guard", "--print"}, profile.arguments()...)
	status, output, ok := run(tool, append(arguments, "--groups", held, "--rules", rules))
	if !ok || status != 0 {
		return nil
	}
	var answer struct {
		Groups []struct {
			Name     string   `json:"name"`
			On       *bool    `json:"on"`
			Commands []string `json:"commands"`
		} `json:"groups"`
	}
	if json.Unmarshal([]byte(output), &answer) != nil || answer.Groups == nil {
		return nil
	}
	groups := make([]guardGroup, 0, len(answer.Groups))
	for _, g := range answer.Groups {
		// A group that doesn't say whether it is on is refused, not read as off: the Mac does the same.
		if g.On == nil {
			return nil
		}
		groups = append(groups, guardGroup{Name: g.Name, On: *g.On, Commands: g.Commands})
	}
	return groups
}

// smolcorpHook is one of this app's hooks, run without a shell: the tool and its
// arguments as they are, so no shell start file, BASH_ENV or shell prefix wraps it, and
// a failure (a timeout, a kill, a crash) blocks what the event guards (SANDBOX-PLAN
// §3.4). timeout 0 leaves Claude Code's own.
func smolcorpHook(tool string, arguments []string, timeout int) map[string]any {
	hook := map[string]any{"type": "command", "command": tool, "args": arguments, "onFailure": "block"}
	if timeout > 0 {
		hook["timeout"] = timeout
	}
	return hook
}

// guardHook is the PreToolUse hook: `guard`, its profile, the core's copy of the
// groups (held) and the rules file, which only adds to them; with the settings file
// (file, "" for none), its name and the blank its seal is put in (settingsfile.go); with
// a Linux desk's kept copy (kept, "" for none), its folder (keptWords).
func guardHook(tool, rules, held string, profile guardProfile, file, kept string) map[string]any {
	arguments := append(append([]string{"guard"}, profile.arguments()...), "--groups", held, "--rules", rules)
	return smolcorpHook(tool, append(append(arguments, settingsWords(file)...), keptWords(kept)...), 10)
}

// keptWords are the guard's words naming the folder of a Linux desk's kept copy (--held: L1GUARD1, the release gate's
// item 4b), none for a desk that keeps none.
func keptWords(kept string) []string {
	if kept == "" {
		return nil
	}
	return []string{"--held", kept}
}

// settingsWords are the guard's words naming the settings file and its seal, none without a file.
func settingsWords(file string) []string {
	if file == "" {
		return nil
	}
	return []string{"--settings", file, "--sum", guard.SettingsSumBlank}
}

// configHook is the ConfigChange hook: `guard --config`, which refuses a reload of the
// account's, the project's and the local settings.
func configHook(tool string) map[string]any {
	return smolcorpHook(tool, []string{"guard", "--config"}, 10)
}

// pinnedShell is the shell a desk's Bash tool runs, pinned in its settings so a
// project's settings can't name another (CLAUDE_CODE_SHELL, then SHELL, come first
// in Claude Code's choice): yours when it is the system's bash or zsh, else the
// system's of the same name as yours (a Homebrew zsh gets /bin/zsh), else the
// system's bash, else its zsh. "" off Mac and Linux, and when none is there.
func pinnedShell(goos, yours string, exists func(string) bool) string {
	if goos != "darwin" && goos != "linux" {
		return ""
	}
	system := []string{"/bin/bash", "/bin/zsh", "/usr/bin/bash", "/usr/bin/zsh"}
	if slices.Contains(system, yours) && exists(yours) {
		return yours
	}
	if name := filepath.Base(yours); name == "bash" || name == "zsh" {
		for _, shell := range system {
			if filepath.Base(shell) == name && exists(shell) {
				return shell
			}
		}
	}
	for _, shell := range system {
		if exists(shell) {
			return shell
		}
	}
	return ""
}

// hireCommandRules are the deny rules the groups in force give: each command with its
// words, each alternative (eas build, eas submit…), plain and through npx. A rule that
// needs an option, its words anywhere or a remote host is the guard's alone: a deny
// rule can't say it.
func hireCommandRules(groups []guardGroup) []string {
	var rules []string
	seen := map[string]bool{}
	for _, group := range groups {
		if !group.On {
			continue
		}
		for _, rule := range group.Commands {
			words := strings.Fields(rule)
			skip := len(words) == 0
			for _, word := range words {
				if word == "..." || strings.HasPrefix(word, "@") || strings.HasPrefix(word, "-") {
					skip = true
				}
			}
			if skip {
				continue
			}
			forms := []string{""}
			for _, word := range words {
				var next []string
				for _, start := range forms {
					for _, alternative := range strings.Split(word, "|") {
						if alternative == "" {
							continue
						}
						if start == "" {
							next = append(next, alternative)
						} else {
							next = append(next, start+" "+alternative)
						}
					}
				}
				forms = next
			}
			for _, form := range forms {
				for _, rule := range []string{"Bash(" + form + ":*)", "Bash(npx " + form + ":*)"} {
					if !seen[rule] {
						seen[rule] = true
						rules = append(rules, rule)
					}
				}
			}
		}
	}
	return rules
}

// absoluteRulePath is a path as Claude Code's rules write an absolute one: // then the
// path. On Windows Claude Code makes a path POSIX before matching it, C:\Users\ana
// becoming /c/Users/ana (its permissions docs), so the drive is a folder of its own,
// in lower case: //c/Users/ana. A rule that kept C: would never match.
func absoluteRulePath(path string) string {
	if len(path) >= 2 && path[1] == ':' && ('A' <= path[0] && path[0] <= 'Z' || 'a' <= path[0] && path[0] <= 'z') {
		path = "/" + strings.ToLower(path[:1]) + path[2:]
	}
	path = filepath.ToSlash(path)
	return "//" + strings.TrimPrefix(path, "/")
}

// ownFolderReadRule is the one allow rule the settings of a hire in default mode hold: Read of everything in its own
// folder, hires/<hireID>/, as the deny rules write the support folder.
func ownFolderReadRule(support, hireID string) string {
	return "Read(" + absoluteRulePath(support) + "/hires/" + hireID + "/**)"
}

// hireDenyRules is every deny rule for hire hireID. others are the names of the other
// hires' folders under <support>/hires, entries what sits in the support folder now (a
// folder named here is denied whole, except hires, which is denied hire by hire so this
// hire's own STATUS.md stays writable; hireKnownFolders are listed too when absent). system
// is Go's name for the system the hire runs on.
func hireDenyRules(hireID string, groups []guardGroup, support string, profiles []claudeProfile, others, entries []string, system string) []string {
	rules := hireCommandRules(groups)
	// Claude Code's Edit rules cover every tool that changes a file (Write too); a Write(path) rule never matches and warns at every start.
	both := func(pattern string) { rules = append(rules, "Edit("+pattern+")") }

	// The hire's secrets and Claude's own settings, wherever they are.
	rules = append(rules, "Read(**/.env*)", "Read(//**/.env*)")
	both("**/.env*")
	both("//**/.env*")
	both("~/.claude*/settings*.json")
	both("~/.claude*.json")
	both("**/.claude/settings*.json")
	both("//**/.claude/settings*.json")
	rules = append(rules, "Read(~/.claude*/projects/**)")
	for _, profile := range profiles {
		dir := filepath.Clean(profile.Dir)
		if !filepath.IsAbs(dir) {
			continue
		}
		both(absoluteRulePath(dir) + "/settings*.json")
		rules = append(rules, "Read("+absoluteRulePath(dir)+"/projects/**)")
	}

	// This app's folder, piece by piece: never a rule that would cover the hire's own STATUS.md.
	root := absoluteRulePath(support)
	// The secrets of both engines a Mac may run (the Swift app's gm-session and hook-header, the Go
	// engine's hook-key and window-key), in the order the Mac's fence has always had (the fixtures,
	// Tests/fixtures/frontdesk): one file either way.
	// Then the owner's grant record (grants.go): its key's name, kept off the disk, and the fixed name it was
	// written through before writePrivate took a random one, as one may be left there (grants.jsonl itself is a
	// *.jsonl); the paired phones' seal's key (access.go: phones.json itself is a *.json); and which Claude Code the
	// owner has (agentcheck.go: one a hire wrote "npm" in would let an unsigned Claude Code start after a signed one,
	// at the next start), and its old fixed name too, whether or not they are there yet.
	for _, pattern := range []string{"*.json", "*.sh", "*.md", "*.log", "*.jsonl", "gm-token", "gm-session", "setup-key", "hook-header", "hook-key", "window-key", "token", "grants-key", "grants.jsonl.tmp", phoneSealName, claudeInstallName, claudeInstallTemp} {
		both(root + "/" + pattern)
	}
	has := func(list []string, name string) bool {
		for _, item := range list {
			if item == name {
				return true
			}
		}
		return false
	}
	// An entry is denied as a file and as a folder: a /** rule alone doesn't match a file.
	for _, entry := range entries {
		if entry != "hires" && entry != keptGMTokenName && entry != keptGMTokenTemp && !strings.HasPrefix(entry, ".") && !strings.Contains(entry, "/") {
			if file := "Edit(" + root + "/" + entry + ")"; !has(rules, file) {
				rules = append(rules, file)
			}
			both(root + "/" + entry + "/**")
		}
	}
	// The folders the app is known to make, listed even when absent now.
	for _, name := range hireKnownFolders {
		if !has(entries, name) {
			both(root + "/" + name + "/**")
		}
	}
	// Which Claude Code the owner has, and its old fixed name, as folders too, listed even when absent now: a folder a
	// hire left in its place would stop "signed" from ever reaching the disk (RT126SG2F B1). One at the old name no
	// longer stops it (writePrivate writes through a random name now), and is fenced all the same.
	for _, name := range []string{claudeInstallName, claudeInstallTemp} {
		if !has(entries, name) {
			both(root + "/" + name + "/**")
		}
	}
	both(root + "/hires/*.sh")
	// Every hire's folder, by file type and not by name: a hire started after this file
	// was written is covered too. STATUS.md is .md, so it stays writable; a brief is never a
	// hire's to change, its own included (the core appends to it), so BRIEF*.md isn't.
	for _, pattern := range []string{"*.json", "*.sh", "*.jsonl", "*.log", "settings*", "BRIEF*.md"} {
		both(root + "/hires/*/" + pattern)
	}
	// Every desk's own Claude folder (deskclaude.go), by pattern too, this hire's own included: its transcripts, prompt
	// history, todos and .claude.json, which Claude Code reads and writes itself, never through a tool (RT126SAX8 F1).
	// Its plans are kept out of it (deskPlansDirectory). The support folder is written short, as an account folder kept
	// elsewhere is (claudeStoreFolder).
	// Read is denied there name by name, all but the skills and plugins the core puts there (deskClaudeReadable), whose
	// files a desk's skills read through it (X8SKILLS1); each name as a file and as a folder. Edit stays denied whole.
	desks := root
	if short, ok := claudeStoreFolder(support); ok {
		desks = short
	}
	forms := []string{desks}
	// From ~, the rules hold only for a desk whose HOME is the owner's (Claude Code roots ~ there): the support folder in
	// full beside them, which every other rule of the folder names (RT126SAX8R2 R2-b).
	if strings.HasPrefix(desks, "~") {
		forms = append(forms, root)
	}
	for _, form := range forms {
		folder := form + "/hires/*/" + deskClaudeName
		both(folder + "/**")
		for _, name := range deskClaudeOthers {
			rules = append(rules, "Read("+folder+"/"+name+")", "Read("+folder+"/"+name+"/**)")
		}
	}
	for _, other := range others {
		if other != hireID && !strings.Contains(other, "/") && !strings.HasPrefix(other, ".") {
			both(root + "/hires/" + other + "/**")
		}
	}
	// Nothing secret or app-state can be read either.
	for _, name := range []string{"gm-token", "gm-session", "setup-key", "hook-header", "hook-key", "window-key", "token", hireGuardFile, "phones.json", "sessions.json", "config.json", "registry.json", "grants-key", "grants.jsonl", "grants.jsonl.tmp", phoneSealName, claudeInstallName, claudeInstallTemp} {
		rules = append(rules, "Read("+root+"/"+name+")")
	}
	// The GM's memory (memory.go): only the core writes it, and the GM reads it through the core's routes alone. As a
	// file and as a folder, whether or not it is there yet.
	for _, rule := range []string{"Edit(" + root + "/" + memoryFolder + ")", "Edit(" + root + "/" + memoryFolder + "/**)", "Read(" + root + "/" + memoryFolder + "/**)"} {
		if !has(rules, rule) {
			rules = append(rules, rule)
		}
	}
	// The GM's token, kept in a file on a computer whose secret store can't keep it (gmtokenstore.go), and the fixed
	// name an older Smolcorp wrote it through: on Linux and Windows always, whether or not it is there yet, since a GM
	// hired after this hire makes it. A Mac never keeps it there, so its fence is unchanged. So is the push key
	// (pushkey.go), which signs every notification, and its old fixed name.
	if system != "darwin" {
		for _, name := range []string{keptGMTokenName, keptGMTokenTemp, keptPushKeyName, keptPushKeyName + ".tmp"} {
			rules = append(rules, "Edit("+root+"/"+name+")", "Read("+root+"/"+name+")")
		}
	}
	return rules
}

// claudeMemoryEnv is the variable that switches Claude Code's own memory off, claudeMemoryOff the GM's settings'
// keys that do it, and claudeMemoryStart the GM's start environment's part (MEM4b, FXMEM4bR1 B1). All are Claude
// Code's own, read from its strings at 2.1.314 (the floor, claudeversion.go) and 2.1.325, never the owner's ~/.claude.
//
// autoMemoryEnabled is the setting, and CLAUDE_CODE_DISABLE_AUTO_MEMORY comes before it: 1, true, yes or on switch
// memory off; 0, false, no or off switch it on whatever autoMemoryEnabled says. Claude Code reads the variable from
// its own environment: the one it started with, with each settings file's env assigned over it in turn (the
// account's, under SA-X8 the copy in the desk's own Claude folder; the project's; the local one; these; then managed
// settings, an organization's). But two launch modes keep a file's env from being assigned at all:
//   - CLAUDE_CODE_REMOTE_TOOLS_PIN_STORED_LOGIN on withholds every file's env but managed settings', these included;
//   - CLAUDE_CODE_ENTRYPOINT claude-desktop, claude-desktop-3p or local-agent, or CLAUDE_CODE_ENVIRONMENT_KIND byoc,
//     drops every file's env key that the start environment already has.
//
// Smolcorp sets none of the three, so a GM would have them only by inheriting them from whatever started Smolcorp
// (Claude Code's desktop app puts the entrypoint in its sessions' environment). So the GM's start sets the variable
// to 1 over any 0 it inherited, and takes the three out, and its settings set both keys besides: the start's 1 holds
// in every mode, and the settings' keys hold if a later Claude Code reads the setting first. An owner's settings, a
// project's or a terminal that sets the variable to 0 can't switch the GM's memory back on; only managed settings can.
const claudeMemoryEnv = "CLAUDE_CODE_DISABLE_AUTO_MEMORY"

var claudeMemoryStart = []envChange{
	{Name: claudeMemoryEnv, Value: "1"},
	{Name: "CLAUDE_CODE_REMOTE_TOOLS_PIN_STORED_LOGIN", Unset: true},
	{Name: "CLAUDE_CODE_ENTRYPOINT", Unset: true},
	{Name: "CLAUDE_CODE_ENVIRONMENT_KIND", Unset: true},
}

func claudeMemoryOff(settings, env map[string]any) {
	settings["autoMemoryEnabled"] = false
	env[claudeMemoryEnv] = "1"
}

// hireSettingsValue is the settings' content. Auto mode goes in as the default mode,
// where Claude Code lets the account have it; otherwise the default mode is pinned too.
// guard and config are the PreToolUse and ConfigChange hooks; shell the pinned shell.
// reporting is only for a test copy's hire: the hooks that make it report to the
// copy, after the guard (T704); nil for a real install's, which reports through the
// account's own settings to the default port. profile is whose they are: the GM's
// have Claude Code's own memory off.
func hireSettingsValue(deny []string, guard, config map[string]any, shell string, auto bool, reporting map[string]any, profile guardProfile) map[string]any {
	permissions := map[string]any{"deny": deny, "defaultMode": "default", "disableBypassPermissionsMode": "disable"}
	if auto {
		permissions["defaultMode"] = "auto"
	}
	// Hooks stay on: these settings sit above the project's and local settings, so a checkout can't turn the guard off.
	hooks := map[string]any{
		"PreToolUse":   []any{map[string]any{"matcher": "*", "hooks": []any{guard}}},
		"ConfigChange": []any{map[string]any{"hooks": []any{config}}},
	}
	for event, groups := range reporting {
		existing, _ := hooks[event].([]any)
		hooks[event] = append(existing, groups.([]any)...)
	}
	// No prefix wraps a command, and the Bash tool's shell is the one named here.
	env := map[string]any{"CLAUDE_CODE_SHELL_PREFIX": "", "CLAUDE_CODE_SHELL": shell}
	// Claude Code's own sandbox is off: Smolcorp's sandbox is the desk's, and Claude Code's can't nest in it.
	sandbox := map[string]any{"enabled": false}
	settings := map[string]any{"permissions": permissions, "disableAllHooks": false, "hooks": hooks, "env": env, "sandbox": sandbox}
	// The GM's one memory is Smolcorp's (memory.go), which the owner keeps entry by entry: Claude Code's own is off.
	if profile == guardGM {
		claudeMemoryOff(settings, env)
	}
	return settings
}

// reportingHooks are a test copy's hire's hooks: Claude's usual events, running
// the app's own hook command aimed at the copy's port, never the default one.
func reportingHooks(cli string, port int) map[string]any {
	hooks := map[string]any{}
	for _, event := range entriesFor(Claude).events {
		hook := smolcorpHook(cli, []string{"hook", "--port", strconv.Itoa(port)}, 0)
		hook["async"] = true
		hooks[event] = []any{map[string]any{"hooks": []any{hook}}}
	}
	return hooks
}

// hireSettingsOptions are what hireSettingsLine needs from outside, each with a test stand-in.
type hireSettingsOptions struct {
	HireID  string
	Auto    bool
	Profile guardProfile
	CLI     string // the smolcorp command inside the app
	Support string // the app's support folder
	// A test copy's port: its hire's settings then carry hooks that report to it (0 for a real install's).
	ReportPort int
	Profiles   []claudeProfile // the Claude accounts whose settings and transcripts are denied
	Run        guardRunner     // nil: run the real tool
	IsExec     func(string) bool
	// Shell is the shell the Bash tool is pinned to; "" asks pinnedShell.
	Shell string
	// System is Go's name for the system the desk starts on; "" is this one.
	System string
	// OwnClaude is set for a desk whose Claude folder is its own (SA-X8): its plans are pinned outside that folder.
	OwnClaude bool
	// File is where the settings are written (writeHireSettings), named in the guard's words with its seal; ""
	// for settings never written there (T3 Code's fence, the fixtures).
	File string
	// Kept is the folder of the copy a Linux desk's start keeps of the places no mount holds in its view
	// (deskKeptFolder), named in the guard's words before and after each call; "" for a desk that keeps none.
	Kept string
	// Workspace is a GM's workspace when it works in one (gmWorkspace, FXGMROOT), "" for none: a working folder of
	// its own for Claude Code besides the folder it starts in, which it only reads.
	Workspace string
	// ReadsOwnFolder is set for a hire that starts in Claude Code's default mode, a launcher hire (hirelauncher.go)
	// and an engine hire off a Mac (engineAutoMode): it may read its own folder, hires/<its id>/ (its brief, and what
	// the brief has it read there), without being asked.
	ReadsOwnFolder bool
	// APIKeyHelper is set for a desk on the API-key account on a Mac: its Claude Code gets the key from its
	// apiKeyHelper, `smolcorp api-key-helper` (deskroots.go), never from its environment.
	APIKeyHelper bool
}

// hireSettingsText is hire HireID's settings as their file holds them (writeHireSettings): refused if the guard
// can't be run. Each start that uses them has checked Claude Code's version first (claudeVersionRefusal).
func hireSettingsText(o hireSettingsOptions) ([]byte, error) {
	object, err := hireSettingsObject(o)
	if err != nil {
		return nil, err
	}
	var text bytes.Buffer
	encoder := json.NewEncoder(&text)
	encoder.SetEscapeHTML(false)
	if encoder.Encode(object) != nil {
		return nil, &hireRefusal{Status: 500, Message: "Couldn't make the hire's settings, so Smolcorp won't start it unguarded."}
	}
	return text.Bytes(), nil
}

// hireSettingsObject is what hire HireID's settings hold (deny rules, the guard as a
// PreToolUse and a ConfigChange hook, the pinned keys, auto mode), as hireSettingsText
// gives them: refused if the guard can't be run. A hire in T3 Code gets the same, as its worktree's fence (t3desk.go), as
// the Mac's HireSettings.object gives both.
func hireSettingsObject(o hireSettingsOptions) (map[string]any, error) {
	run, isExec := o.Run, o.IsExec
	if run == nil {
		run = runGuardTool
	}
	if isExec == nil {
		isExec = isExecutableFile
	}
	profile := o.Profile
	if profile == "" {
		profile = guardHire
	}
	if o.HireID == "" || strings.ContainsAny(o.HireID, `/\`) || strings.HasPrefix(o.HireID, ".") {
		return nil, &hireRefusal{Status: 400, Message: "That isn't a hire's name, so Smolcorp won't write settings for it."}
	}
	if !isExec(o.CLI) {
		return nil, errGuardMissing
	}
	rules := filepath.Join(o.Support, hireGuardFile)
	held := guard.GroupsArgument(heldGuardGroups(rules))
	groups := guardGroups(o.CLI, rules, held, profile, run)
	if groups == nil {
		return nil, &hireRefusal{Status: 500, Message: "The guard couldn't say which commands a hire is refused, so Smolcorp won't start one unguarded."}
	}
	names := func(dir string) []string {
		var list []string
		entries, _ := os.ReadDir(dir)
		for _, entry := range entries {
			list = append(list, entry.Name())
		}
		return list
	}
	var others []string
	for _, name := range names(filepath.Join(o.Support, "hires")) {
		if name != o.HireID {
			others = append(others, name)
		}
	}
	deny := hireDenyRules(o.HireID, groups, o.Support, o.Profiles, others, names(o.Support), cmpOr(o.System, runtime.GOOS))
	deny = append(deny, photoFenceRules(o.Support, o.Profiles, deny)...)
	var reporting map[string]any
	if o.ReportPort != 0 {
		reporting = reportingHooks(o.CLI, o.ReportPort)
	}
	shell := o.Shell
	if shell == "" {
		shell = pinnedShell(runtime.GOOS, os.Getenv("SHELL"), isExecutableFile)
	}
	// A desk with a kept copy is checked against it after each call too, and the guard then needs the settings file
	// named (SETTINGSFILE1): one without would have no after-call check at all.
	if o.Kept != "" && o.File == "" {
		return nil, &hireRefusal{Status: 500, Message: "This desk's guard couldn't be told what to check after each call, so Smolcorp won't start it unguarded."}
	}
	value := hireSettingsValue(deny, guardHook(o.CLI, rules, held, profile, o.File, o.Kept), configHook(o.CLI), shell, o.Auto, reporting, profile)
	// The guard checks the settings file after each call too, failed ones included, and a Linux desk's kept places.
	if o.File != "" {
		hooks := value["hooks"].(map[string]any)
		words := append(append([]string{"guard", "--after"}, settingsWords(o.File)...), keptWords(o.Kept)...)
		after := map[string]any{"matcher": "*", "hooks": []any{smolcorpHook(o.CLI, words, 10)}}
		for _, event := range []string{"PostToolUse", "PostToolUseFailure"} {
			existing, _ := hooks[event].([]any)
			hooks[event] = append([]any{after}, existing...)
		}
	}
	if o.OwnClaude {
		value["plansDirectory"] = deskPlansFor(o.HireID)
	}
	// Claude Code asks before each write outside the folder it starts in, but not in one it is told is a working
	// folder too (permissions.additionalDirectories): a GM's notes in its workspace are its work, asked about no more
	// than a hire's in its worktree. The fence's denies still hold there.
	if o.Workspace != "" {
		value["permissions"].(map[string]any)["additionalDirectories"] = []any{o.Workspace}
	}
	// A hire in default mode reads its own brief without a question at each Read: its own folder alone, never another
	// hire's, and never to write (no Edit rule is allowed). The denies still beat it there (its settings, its Claude
	// folder's transcripts).
	if o.ReadsOwnFolder {
		value["permissions"].(map[string]any)["allow"] = []any{ownFolderReadRule(o.Support, o.HireID)}
	}
	// A desk on the API-key account, on a Mac: its Claude Code asks Smolcorp for the key (deskroots.go) through the
	// app's own smolcorp, one word to the shell whatever its path holds. Only this desk's: a helper bills the API key
	// in place of the Claude account.
	if o.APIKeyHelper {
		value["apiKeyHelper"] = shellQuoted(o.CLI) + " " + apiKeyHelperCommand
		// The key it hands goes to Anthropic alone: Claude Code sends it where ANTHROPIC_BASE_URL says, and these
		// settings rank above the project's and the local ones, so a checkout's .claude/settings.json can't send it
		// elsewhere (RTDESKKEYS O3). Only a test copy built for the Studio pins its stand-in model (modelstandin.go).
		baseURL, err := apiKeyBaseURL(o.Support)
		if err != nil {
			return nil, err
		}
		value["env"].(map[string]any)["ANTHROPIC_BASE_URL"] = baseURL
	}
	return value, nil
}

// apiKeyHelperCommand is the smolcorp command a desk's apiKeyHelper runs.
const apiKeyHelperCommand = "api-key-helper"

// anthropicBaseURL is Anthropic's own API, where Claude Code sends a key when nothing says otherwise.
const anthropicBaseURL = "https://api.anthropic.com"
