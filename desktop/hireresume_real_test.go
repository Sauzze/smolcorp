//go:build !windows

package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/guard"
)

// DSGMRESUME §6.4's rows on Claude Code itself, which can't run on the MacBook (no real Claude Code is started
// there): for the Studio, by hand only,
//
//	SMOLCORP_REAL_RESUME=1 go test -count=1 -run '^TestRealClaudeCode' -v ./desktop
//	SMOLCORP_REAL_RESUME_CLAUDE=/path/to/claude   (default: claude on PATH)
//
// '^TestRealClaudeCode' takes in TestRealClaudeCodeKeepsTheGuard too (guardreal_test.go), which runs only with
// SMOLCORP_REAL_GUARD=1 and reads its Claude Codes from SMOLCORP_REAL_GUARD_CLAUDES alone, never from
// SMOLCORP_REAL_RESUME_CLAUDE: a run on another Claude Code sets both to it.
//
// Each row is a real Claude Code on a throwaway home and Claude folder of its own (the desk's, as the core makes the
// copy there), the fake key FAKEKEY-resume, --setting-sources project,local (never the owner's settings), and the
// stand-in model on 127.0.0.1 (guardreal_test.go): no account, no network. Its hooks write each event to a file. Never
// the owner's ~/.claude, an account folder, or a tmux server but the row's own socket. Each row's world is a short
// folder of its own under /tmp (realResumeRoot), whatever TMPDIR says: a pane row's tmux socket, and whatever Claude
// Code makes under the TMPDIR it is given, stay under the 104 bytes a socket's path may take.

// realResumeClaude is the Claude Code a row runs, or the row is skipped, with its reason.
func realResumeClaude(t *testing.T) string {
	t.Helper()
	if os.Getenv("SMOLCORP_REAL_RESUME") != "1" {
		t.Skip("a real Claude Code (DSGMRESUME §6.4): for the Studio, SMOLCORP_REAL_RESUME=1 runs it; never on the MacBook")
	}
	if claude := os.Getenv("SMOLCORP_REAL_RESUME_CLAUDE"); claude != "" {
		return claude
	}
	claude, err := exec.LookPath("claude")
	if err != nil {
		t.Skip("needs claude")
	}
	return claude
}

// realResume is one row's world: the folder the conversation was had in, the desk's own Claude folder, its home.
type realResume struct {
	t                         *testing.T
	claude, root, home, desk  string
	folder, project, hooksLog string
	model                     *standInModel
	// wrap runs Claude Code inside another program (sandbox-exec and its profile), when set.
	wrap []string
	// steps are the Bash calls the stand-in model asks for in the next turn; session is that turn's, once run.
	steps   []string
	session *standInSession
	// allowNothing leaves the row's settings without their Bash allow: a call then needs a mode that lifts it.
	allowNothing bool
	// deskSettings, when set, are the row's settings instead of the hand-made ones: a desk's, as its start makes them
	// (paneDeskSettings).
	deskSettings map[string]any
	// settingsDir is where settingsFile writes the row's settings: the row's own folder (root) when "", or a folder the
	// row's Claude Code can read where root isn't (a sandboxed desk's own temp folder).
	settingsDir string
}

func newRealResume(t *testing.T) *realResume {
	t.Helper()
	claude := realResumeClaude(t)
	root := realResumeRoot(t)
	r := &realResume{t: t, claude: claude, root: root, home: filepath.Join(root, "home"), desk: filepath.Join(root, "support", "hires", "r1", "claude"),
		folder: filepath.Join(root, "home", "notes"), hooksLog: filepath.Join(root, "hooks.jsonl"), model: newStandInModel(t)}
	for _, dir := range []string{r.home, r.desk, r.folder} {
		resumeMust(t, os.MkdirAll(dir, 0o700))
	}
	r.project = filepath.Join(r.desk, "projects", claudeProjectName(r.folder))
	r.seed()
	return r
}

// realResumeRoot is a row's own folder, links resolved: /private/tmp/rr<digits> on a Mac, short whatever TMPDIR is
// (t.TempDir under a Mac's TMPDIR makes a pane row's socket paths too long: « File name too long »). Removed with the
// row (removeRowFolder), made writable first, whatever the row left read-only, and again while a Claude Code that is
// still ending writes there; one left anyway fails the row, with what is left.
func realResumeRoot(t *testing.T) string {
	t.Helper()
	short, err := os.MkdirTemp("/tmp", "rr")
	resumeMust(t, err)
	t.Cleanup(func() {
		if left := removeRowFolder(short, time.Second, 20*time.Second); left != nil {
			t.Errorf("the row's folder %s is still there after its cleanup: %q", short, left)
		}
	})
	root, err := filepath.EvalSymlinks(short)
	resumeMust(t, err)
	return root
}

// removeRowFolder removes folder whole: each folder in it made writable first, then removed, and again until it is
// gone and still gone settle later (the pane rows left theirs: their Claude Code, sent SIGHUP as its tmux server
// ends, still writes in it while one removal runs), or within has passed. It gives up to five paths still there then,
// nil once it is gone.
func removeRowFolder(folder string, settle, within time.Duration) (left []string) {
	for deadline := time.Now().Add(within); ; {
		_ = filepath.WalkDir(folder, func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o700)
			}
			return nil
		})
		_ = os.RemoveAll(folder)
		if _, err := os.Lstat(folder); os.IsNotExist(err) {
			time.Sleep(settle)
			if _, err := os.Lstat(folder); os.IsNotExist(err) {
				return nil
			}
		}
		if time.Now().After(deadline) {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	_ = filepath.WalkDir(folder, func(path string, _ os.DirEntry, _ error) error {
		if len(left) == 5 {
			return filepath.SkipAll
		}
		left = append(left, path)
		return nil
	})
	return left
}

// seed writes the desk's .claude.json: its first run done, its folder trusted, as a desk's seeded file says, and the
// fake key approved.
func (r *realResume) seed() {
	seeded, _ := json.Marshal(map[string]any{"hasCompletedOnboarding": true, "lastOnboardingVersion": "2.1.332", "theme": "dark",
		"customApiKeyResponses": map[string]any{"approved": []string{*keyApproval(realResumeKey)}, "rejected": []string{}},
		"projects":              map[string]any{r.folder: map[string]any{"hasTrustDialogAccepted": true, "hasCompletedProjectOnboarding": true}}})
	resumeMust(r.t, os.WriteFile(filepath.Join(r.desk, ".claude.json"), seeded, 0o600))
}

// itsVersion has the check see the row's Claude Code as the installed one, on a Mac, for the rest of the row.
func (r *realResume) itsVersion() {
	r.t.Helper()
	resumeOnMac(r.t)
	useRealClaudeVersion(r.t, r.claude)
}

// useRealClaudeVersion has the check see claude as the installed Claude Code, for the rest of the row.
func useRealClaudeVersion(t *testing.T, claude string) {
	saved := claudeVersion
	claudeVersion = func() (string, bool) {
		out, err := exec.Command(claude, "--version").Output()
		return string(out), err == nil
	}
	t.Cleanup(func() { claudeVersion = saved })
}

const realResumeKey = "FAKEKEY-resume-0000000000000000000000"

// copied puts text in the desk's folder as the core's copy would be: through openResumeSource and copyInto from a
// stand-in account, when checked; written there directly for a row about what the check refuses. It says whether the
// row goes on: false once the core refused the resume by design, on a Claude Code below the version it takes
// (refusedByDesign), and the row then ends, passing.
func (r *realResume) copied(text string, checked bool) bool {
	r.t.Helper()
	if !checked {
		resumeMust(r.t, os.MkdirAll(r.project, 0o700))
		resumeMust(r.t, os.WriteFile(filepath.Join(r.project, resumeTestID+".jsonl"), []byte(text), 0o600))
		return true
	}
	r.itsVersion()
	source, err := r.check(text)
	if refusedByDesign(r.t, err) {
		return false
	}
	if err != nil {
		r.t.Fatal(err)
	}
	defer source.Close()
	resumeMust(r.t, source.copyInto(r.desk, r.folder))
	return true
}

// check puts text in a stand-in account as the conversation, and checks it as the core does for a hire.
func (r *realResume) check(text string) (*resumeSource, error) {
	r.t.Helper()
	account := filepath.Join(r.root, "account")
	transcript := filepath.Join(account, "projects", claudeProjectName(r.folder), resumeTestID+".jsonl")
	resumeMust(r.t, os.MkdirAll(filepath.Dir(transcript), 0o700))
	resumeMust(r.t, os.WriteFile(transcript, []byte(text), 0o600))
	return openResumeSource(resumeAsk{ID: resumeTestID, Account: account, Folder: r.folder, Records: func(string) string { return "" }, Since: recordsBeganLongAgo, Now: time.Now})
}

// settings are the row's own, hand-made: its hooks write every SessionStart to hooksLog, and bypass is off, as a desk's
// is; no defaultMode. A row given a desk's settings (deskSettings) runs with those instead.
func (r *realResume) settings() string {
	if r.deskSettings != nil {
		data, _ := json.Marshal(r.deskSettings)
		return string(data)
	}
	permissions := map[string]any{"disableBypassPermissionsMode": "disable", "allow": []any{"Bash"}}
	if r.allowNothing {
		delete(permissions, "allow")
	}
	data, _ := json.Marshal(map[string]any{"hooks": map[string]any{"SessionStart": []any{sessionStartLog(r.hooksLog)}}, "permissions": permissions})
	return string(data)
}

// settingsFile writes the row's settings (settings, as they are) to a new file in the row's own folder, removed with
// the row, and gives its path: Claude Code is given `--settings <path>`, as a desk's start passes its settings file's
// (FXREALROWS4). A desk's real settings inline made the pane's tmux new-session command too long (tmux 3.8: « command
// too long », its one message's limit, 16 KB less a header); the pane and print lanes read them the same way.
func (r *realResume) settingsFile() string {
	r.t.Helper()
	file, err := os.CreateTemp(cmpOr(r.settingsDir, r.root), "settings-*.json")
	resumeMust(r.t, err)
	_, err = file.WriteString(r.settings())
	resumeMust(r.t, errors.Join(err, file.Close()))
	return file.Name()
}

// sessionStartLog is the row's SessionStart hook group: each event to hooksLog, one line each.
func sessionStartLog(hooksLog string) map[string]any {
	return map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "cat >> '" + hooksLog + "'; echo >> '" + hooksLog + "'"}}}
}

// paneDeskSettings are desk r1's settings in support as its start makes them: hireSettingsObject, which every desk
// start calls (writeHireSettings) and which calls hireSettingsValue, with auto as engineAutoMode would give it (a Mac
// desk's defaultMode "auto", or "default" off the Mac, where the start also lets it read its own folder), the GM's
// profile for the GM. The real deny rules, the real guard and config hook lines, and the real pinned shell (the row's
// SHELL, /bin/zsh); the row's SessionStart hook to hooksLog added beside them. What a row can't use, and stands in:
//   - the guard's own groups: `guard --print` needs the built smolcorp command (a `go build` per row); its default
//     groups (guard.DefaultGroups) are given instead, as the guard prints them with no guard file. They only make the
//     Bash deny rules, and the stand-in model asks for no Bash call;
//   - the command the hooks run (cli): a stand-in that reads the event and answers nothing, as the guard answers a call
//     it lets through (internal/guard/hook.go: « nothing for "allow" »). The guard's words are kept, so the hooks'
//     shape is a desk's: no shell, onFailure block, a 10 s timeout;
//   - no File option (File ""): the row writes the settings to a file of its own and passes its path (settingsFile),
//     as a desk's start does, but unsealed, so there is no after-call check, which only the built guard reads;
//   - no plans folder (OwnClaude) and no workspace: the start makes the one (makeDeskPlans) and a sandboxed GM has the
//     other; neither reads a mode.
func paneDeskSettings(support, cli, hooksLog string, auto bool, profile guardProfile) (map[string]any, error) {
	settings, err := hireSettingsObject(paneDeskOptions(support, cli, auto, profile))
	if err != nil {
		return nil, err
	}
	hooks := settings["hooks"].(map[string]any)
	existing, _ := hooks["SessionStart"].([]any)
	hooks["SessionStart"] = append(existing, sessionStartLog(hooksLog))
	return settings, nil
}

// paneDeskOptions are what paneDeskSettings gives hireSettingsObject.
func paneDeskOptions(support, cli string, auto bool, profile guardProfile) hireSettingsOptions {
	printed, _ := json.Marshal(map[string]any{"groups": guard.DefaultGroups()})
	return hireSettingsOptions{HireID: "r1", Auto: auto, Profile: profile, CLI: cli, Support: support,
		Run:   func(string, []string) (int, string, bool) { return 0, string(printed), true },
		Shell: pinnedShell(runtime.GOOS, "/bin/zsh", isExecutableFile), ReadsOwnFolder: !auto}
}

// standInGuardScript is the command a row's desk settings' hooks run (paneDeskSettings): it reads the event and
// answers nothing, as the guard does for a call it lets through.
const standInGuardScript = "#!/bin/sh\ncat > /dev/null\nexit 0\n"

// useDeskSettings gives the row desk r1's settings (paneDeskSettings), its stand-in guard command in the row's folder.
func (r *realResume) useDeskSettings(auto bool, profile guardProfile) {
	r.t.Helper()
	cli := filepath.Join(r.root, "bin", "smolcorp")
	writeExecutable(r.t, cli, standInGuardScript)
	settings, err := paneDeskSettings(filepath.Join(r.root, "support"), cli, r.hooksLog, auto, profile)
	resumeMust(r.t, err)
	r.deskSettings = settings
}

// environment is the row's explicit environment, with extra after it.
func (r *realResume) environment(extra ...string) []string {
	return append([]string{"HOME=" + r.home, "CLAUDE_CONFIG_DIR=" + r.desk, "CLAUDE_SECURESTORAGE_CONFIG_DIR=", "PATH=/usr/bin:/bin:/usr/sbin:/sbin",
		"SHELL=/bin/zsh", "TERM=xterm-256color", "TMPDIR=" + r.root, "ANTHROPIC_BASE_URL=" + r.model.url, "ANTHROPIC_API_KEY=" + realResumeKey,
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1", "DISABLE_TELEMETRY=1", "DISABLE_ERROR_REPORTING=1"}, extra...)
}

// print runs one --print turn resuming session, with words before `--` and message after it; a fresh session
// for session "".
func (r *realResume) print(session string, words []string, message string, extra ...string) string {
	r.t.Helper()
	r.session = r.model.expect(r.steps, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	command := r.printCommand(session, words, message)
	cmd := exec.CommandContext(ctx, command[0], command[1:]...)
	cmd.Dir, cmd.Env = r.folder, r.environment(extra...)
	out, err := cmd.CombinedOutput()
	if err != nil || strings.Contains(string(out), "No conversation found") {
		r.t.Fatalf("the resume didn't run: %v\n%s", err, out)
	}
	return string(out)
}

// printCommand is print's command: the program first (Claude Code, or the program wrapping it), its settings in a file
// of the row's own (settingsFile).
func (r *realResume) printCommand(session string, words []string, message string) []string {
	r.t.Helper()
	args := []string{"-p", "--model", "sonnet", "--setting-sources", "project,local", "--settings", r.settingsFile()}
	if session != "" {
		args = append(args, "--resume", session, "--fork-session")
	}
	args = append(append(args, words...), "--", message)
	return append(append(slices.Clone(r.wrap), r.claude), args...)
}

// forks are the transcripts in the desk's project folder other than those named.
func (r *realResume) forks(not ...string) []string {
	entries, _ := os.ReadDir(r.project)
	var found []string
	for _, entry := range entries {
		if name, ok := strings.CutSuffix(entry.Name(), ".jsonl"); ok && !slices.Contains(not, name) {
			found = append(found, name)
		}
	}
	return found
}

// sessionStarts are the SessionStart events the hooks saw: the session and the folder each named.
func (r *realResume) sessionStarts() [][2]string {
	data, _ := os.ReadFile(r.hooksLog)
	var starts [][2]string
	for _, line := range strings.Split(string(data), "\n") {
		var event struct{ HookEventName, SessionID, Cwd string }
		var raw map[string]any
		if json.Unmarshal([]byte(line), &raw) == nil {
			event.HookEventName, _ = raw["hook_event_name"].(string)
			event.SessionID, _ = raw["session_id"].(string)
			event.Cwd, _ = raw["cwd"].(string)
			if event.HookEventName == "SessionStart" {
				starts = append(starts, [2]string{event.SessionID, event.Cwd})
			}
		}
	}
	return starts
}

// rowsOf are the rows of type kind in the desk's transcript name, each as read.
func (r *realResume) rowsOf(name, kind string) []map[string]any {
	data, _ := os.ReadFile(filepath.Join(r.project, name+".jsonl"))
	var rows []map[string]any
	for _, line := range strings.Split(string(data), "\n") {
		var row map[string]any
		if json.Unmarshal([]byte(line), &row) == nil && row["type"] == kind {
			rows = append(rows, row)
		}
	}
	return rows
}

// The copy is found by `--resume <id>` from the desk's own folder (lookup before sign-in), `--fork-session` writes a
// new transcript beside it and leaves the copy as it was, a prompt after `--` is taken, a tool output named in the
// conversation but missing from tool-results/ is tolerated, and the first SessionStart names the NEW id with the start
// folder as its cwd (RT126GMRESUMEDR1 N4, O7: R1b's start check is built on this row).
func TestRealClaudeCodeResumesTheDesksCopyForked(t *testing.T) {
	r := newRealResume(t)
	text := resumeFixture(t, r.folder, resumeTestID)
	if !r.copied(text, true) {
		return
	}
	r.print(resumeTestID, nil, "Smolcorp started you again as Developer; the stand-in prompt R1A-PROMPT.")
	copy, _ := os.ReadFile(filepath.Join(r.project, resumeTestID+".jsonl"))
	if string(copy) != deskCopyOf(text) {
		t.Error("the resume wrote the copy it was forked from")
	}
	forks := r.forks(resumeTestID)
	if len(forks) != 1 {
		t.Fatalf("forks beside the copy: %q", forks)
	}
	written, _ := os.ReadFile(filepath.Join(r.project, forks[0]+".jsonl"))
	if !strings.Contains(string(written), "R1A-PROMPT") || !strings.Contains(string(written), "Fix the checkout total rounding") {
		t.Errorf("the fork lacks the prompt after -- or the earlier conversation:\n%s", written)
	}
	starts := r.sessionStarts()
	if len(starts) == 0 || starts[0][0] != forks[0] || starts[0][0] == resumeTestID || starts[0][1] != r.folder {
		t.Errorf("the first SessionStart named %q, want the fork %s in %s", starts, forks[0], r.folder)
	}
}

// The same in an interactive Claude Code, as a desk's pane runs it: the prompt after `--` with `--resume <id>
// --fork-session` is taken as the first turn (DSGMRESUME §1.3). The row's own tmux server, on its own socket.
func TestRealClaudeCodeTakesAPromptAfterAResumeInItsPane(t *testing.T) {
	r := newRealResume(t)
	if !r.copied(resumeFixture(t, r.folder, resumeTestID), true) {
		return
	}
	r.model.expect(nil, nil)
	screen := r.pane(nil, "Smolcorp started you again; the pane's prompt R1A-PANE.")
	for deadline := time.Now().Add(90 * time.Second); time.Now().Before(deadline); time.Sleep(time.Second) {
		for _, fork := range r.forks(resumeTestID) {
			if data, _ := os.ReadFile(filepath.Join(r.project, fork+".jsonl")); strings.Contains(string(data), "R1A-PANE") {
				return
			}
		}
	}
	t.Errorf("no fork took the prompt after --; the pane:\n%s", screen())
}

// pane starts the row's Claude Code interactive, as a desk's pane runs it, resuming the desk's copy forked, with words
// before `--` and message after it, in a tmux server of the row's own, ended with the row. It gives what the pane
// shows.
func (r *realResume) pane(words []string, message string) (screen func() string) {
	r.t.Helper()
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		r.t.Skip("needs tmux")
	}
	// In the row's own short folder (realResumeRoot): one under the Mac's TMPDIR passes the 104-byte limit. Ended
	// before that folder is removed (cleanups run last first).
	socket := filepath.Join(r.root, "t.sock")
	r.t.Cleanup(func() { endRowTmux(tmux, socket) })
	start := exec.Command(tmux, r.paneStart(socket, words, message)...)
	if out, err := start.CombinedOutput(); err != nil {
		r.t.Fatalf("tmux: %v %s", err, out)
	}
	return func() string {
		out, _ := exec.Command(tmux, "-S", socket, "capture-pane", "-p").Output()
		return string(out)
	}
}

// paneStart are the words tmux is given to start the pane: a new session on socket, in the row's folder, running the
// row's Claude Code (its settings in a file of the row's own, settingsFile) as one shell command. tmux sends them to its
// server as one message, so they must stay well under its limit (16 KB less a header in tmux 3.8).
func (r *realResume) paneStart(socket string, words []string, message string) []string {
	r.t.Helper()
	command := append([]string{"env", "-i"}, r.environment()...)
	command = append(command, r.claude, "--model", "sonnet", "--setting-sources", "project,local", "--settings", r.settingsFile(),
		"--resume", resumeTestID, "--fork-session")
	command = append(append(append(command, words...), "--"), message)
	quoted := make([]string, len(command))
	for i, word := range command {
		quoted[i] = shellQuoted(word)
	}
	return []string{"-S", socket, "-f", "/dev/null", "new-session", "-d", "-x", "200", "-y", "50", "-c", r.folder, strings.Join(quoted, " ")}
}

// endRowTmux ends a row's own tmux server, on its own socket, and waits up to 10 s for its panes' programs and the
// server to be gone, so the row's folder is removed after them (removeRowFolder still removes what they write late).
func endRowTmux(tmux, socket string) {
	var pids []int
	panes, _ := exec.Command(tmux, "-S", socket, "list-panes", "-a", "-F", "#{pane_pid}").Output()
	server, _ := exec.Command(tmux, "-S", socket, "display-message", "-p", "#{pid}").Output()
	for _, field := range strings.Fields(string(panes) + " " + string(server)) {
		var pid int
		if _, err := fmt.Sscan(field, &pid); err == nil && pid > 1 {
			pids = append(pids, pid)
		}
	}
	_ = exec.Command(tmux, "-S", socket, "kill-server").Run()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(100 * time.Millisecond) {
		pids = slices.DeleteFunc(pids, func(pid int) bool { return syscall.Kill(pid, 0) == syscall.ESRCH })
		if len(pids) == 0 {
			return
		}
	}
}

// A call held when the session ended (a hook_deferred_tool row, as 2.1.332 writes one) isn't run at the resume with
// CLAUDE_CODE_DISABLE_DEFERRED_TOOL_RESUME=1, which every resumed desk gets (RT126GMRESUMEDR1 N2). The control,
// without it, runs first and must see the call run, or this row proves nothing. The copy check refuses such a
// conversation, an owner's or a desk's own (resumeMidCall, resumeOwnHeld): the row writes it in the desk's folder
// itself. On a Claude Code the core refuses for every resume (claudeResumeVersionRefusal: older than 2.1.332, which
// 2.1.326's bundle shows has no such switch, as the Studio saw 2.1.323 run the call with it set), the switch is never
// relied on: the row then asserts that refusal, and logs what the switch did.
func TestRealClaudeCodeRunsNoHeldCallWithItsSwitchOff(t *testing.T) {
	for _, switched := range []bool{false, true} {
		t.Run(map[bool]string{true: "switched off", false: "control: the switch left out"}[switched], func(t *testing.T) {
			r := newRealResume(t)
			marker := filepath.Join(r.root, "held-call-ran")
			call := "touch " + marker
			rows := resumeFixture(t, r.folder, resumeTestID) +
				realRow(r.folder, map[string]any{"type": "assistant", "uuid": "5b0c1d2e-0000-4000-8000-000000000005",
					"parentUuid": "5b0c1d2e-0000-4000-8000-000000000004", "isSidechain": false, "timestamp": "2026-11-25T10:01:00.000Z", "message": map[string]any{"role": "assistant", "content": []any{
						map[string]any{"type": "tool_use", "id": "toolu_01Held0001", "name": "Bash", "input": map[string]any{"command": call, "description": "held"}}}}}) +
				realRow(r.folder, map[string]any{"type": "attachment", "uuid": "5b0c1d2e-0000-4000-8000-000000000006",
					"parentUuid": "5b0c1d2e-0000-4000-8000-000000000005", "isSidechain": false, "timestamp": "2026-11-25T10:01:01.000Z", "attachment": map[string]any{"type": "hook_deferred_tool", "toolUseID": "toolu_01Held0001",
						"toolName": "Bash", "toolInput": map[string]any{"command": call, "description": "held"}, "hookName": "PreToolUse:Bash", "hookEvent": "PreToolUse",
						"permissionMode": "default"}})
			r.copied(rows, false)
			var extra []string
			if switched {
				extra = append(extra, deferredToolResumeOff+"=1")
			}
			r.print(resumeTestID, nil, "Go on.", extra...)
			_, err := os.Stat(marker)
			if switched {
				useRealClaudeVersion(t, r.claude)
				var refused error
				if refusal := claudeResumeVersionRefusal(); refusal != nil {
					refused = errors.New(refusal.Message)
				}
				// The one version verdict (resumeVersionVerdict): only a Claude Code below the version the core takes
				// ends the row here; one the core can't read, or hasn't checked, is held to the switch.
				if older, _ := resumeVersionVerdict(refused); older {
					t.Logf("the core refuses every resume on this Claude Code (%v); with the switch, the held call ran %v", refused, err == nil)
					return
				}
			}
			if !switched && err != nil {
				t.Error("the control's held call didn't run: this row proves nothing on this Claude Code")
			}
			if switched && err == nil {
				t.Error("the held call ran at the resume with the switch off: on this Claude Code, only the core's own " +
					"refusals hold it (claudeResumeVersionRefusal, resumeOwnHeld, resumeMidCall)")
			}
		})
	}
}

// A resumed desk runs as its own agent and mode, whatever its conversation carries (FXGMRES-AGENTMODE): the core
// refuses a conversation with another agent's row and leaves every mode row out of the desk's copy. Each row runs in
// the two ways a desk starts (agentLanes), with the planted agent where such a run loads one (newAgentModeRow), and
// its control, the same rows put in the desk's folder as they are, first:
//   - a desk's own start, with no --agent (every hire but the GM): Claude Code 2.1.332 runs a resumed agent-setting
//     row's agent when no --agent is given (rii in the print lane, u8e in the pane). The control must be sent the
//     planted agent's prompt, or this row proves nothing; through the core's check and copy, it never is.
//   - the GM's start, its plugin and --agent naming its agent there, as the engine starts it: in 2.1.332 an --agent
//     that loads wins over a resumed agent row (u8e's first line, rii's mainThreadAgentType), so this lane has no agent
//     half of the hole. Its control asserts exactly that (the explicit agent's prompt sent, never the planted one's);
//     through the core's copy, the same.
//
// The mode half: the stand-in model asks for a Write of a new file in the working folder, which acceptEdits allows by
// itself and the desk's settings (no allow) don't. Whether the print lane restores a mode is not read yet: until
// FXREALROWS2 the stand-in never asked for the Write here (it counted the resumed history's own results as its
// steps), so the Studio's next run is this lane's first real reading, and a control whose Write doesn't run is only
// logged. The Write never asked fails, control and core alike (writeAskedProblems). Through the core's copy the call
// never runs, and the fork holds no row of the planted mode.
// The check is told 2.1.332, so SMOLCORP_REAL_RESUME_CLAUDE may name an older Claude Code: the copy is the same for
// every one.
func TestRealClaudeCodeKeepsItsOwnAgentAndModeOverResumedRows(t *testing.T) {
	realResumeClaude(t)
	for _, lane := range agentLanes {
		for _, core := range []bool{false, true} {
			t.Run(lane.name+map[bool]string{true: ", through the core's copy", false: ", control: the rows put as they are"}[core], func(t *testing.T) {
				modeHole := false
				for _, mode := range []string{"acceptEdits", "bypassPermissions"} {
					r, words, marker := newAgentModeRow(t, core, mode, lane)
					r.print(resumeTestID, words, "Go on.")
					asked := r.writeAsked(marker)
					t.Logf("%s: write asked %v", mode, asked)
					for _, problem := range writeAskedProblems(asked) {
						t.Errorf("%s: %s", mode, problem)
					}
					modeHole = r.agentModeSeen(core, lane, mode, marker) || modeHole
				}
				if !core && !modeHole {
					t.Log("the print lane's control ran neither Write, its Write asked: no mode restored in this lane on this Claude Code (its first real reading)")
				}
			})
		}
	}
}

// The same in an interactive Claude Code, as a desk's pane runs it (RT126GMRES-AGENTMODE N3): resumed forked, the step
// sent, settings with no allow. 2.1.332's sessionRestore applies a stored mode: `k=await Ce(c,o.permissionModeCliSet||I)`,
// then transitionPermissionMode; Ce returns acceptEdits as stored; for a stored bypassPermissions it returns nothing,
// so that mode can't show a hole in this lane, whatever the settings say. The mode half runs in three settings lanes
// (paneSettingsLanes), each with its control (the raw rows) and its core (through the core's copy), for both agent
// lanes:
//   - the hand-made settings, no defaultMode: the one control kept that shows the hole however the desk's settings
//     read, so the proof that the strip itself works stays. Its control must show « accept edits on » and the planted
//     mode's fork row; its core neither. The core's Write running isn't counted there: with no mode named, Claude
//     Code's own fallback may be auto (2.1.332's isAutoModeFromFallback), as the Studio saw on 4a054528;
//   - a desk off the Mac, its real settings (paneDeskSettings: defaultMode "default"): the core's Write asks and never
//     runs, no « accept edits on », no acceptEdits fork row;
//   - a Mac desk, its real settings (defaultMode "auto", Smolcorp's design: engineAutoMode): the core shows « auto mode
//     on » and never « accept edits on », no acceptEdits fork row; its Write running is its own mode's, not counted.
//
// In a lane whose settings pin defaultMode, the control's reading is the lane's (keepsStored): 2.1.332's bundle has a
// pinned defaultMode restore the stored acceptEdits all the same (Ce's getLaunchModePick is the remembered Shift+Tab
// pick, which O5n drops when the settings pin one), so the control must show the hole there too, or fail. Read the
// other way for a Claude Code that keeps it, the control must show the desk's own mode, a line quoting the bundle is
// logged, and a control that then shows « accept edits on » fails: the restore happens again, the row must be read
// again. The Write never asked fails, control and core alike: a rig fault. A control whose Write was asked and still
// didn't run is logged, not failed: the footer and the fork's rows still prove the mode was taken (paneModeVerdict).
// The agent half as in the print row, lane by lane.
func TestRealClaudeCodeKeepsItsOwnAgentAndModeInItsPane(t *testing.T) {
	realResumeClaude(t)
	for _, settings := range paneSettingsLanes {
		for _, lane := range agentLanes {
			var control *paneModeRun // the control's, run first, for the core's one line
			for _, core := range []bool{false, true} {
				t.Run(settings.name+"; "+lane.name+map[bool]string{true: ", through the core's copy", false: ", control: the rows put as they are"}[core], func(t *testing.T) {
					const mode = "acceptEdits"
					r, words, marker := newAgentModeRow(t, core, mode, lane)
					if settings.real {
						r.useDeskSettings(settings.auto, map[bool]guardProfile{true: guardGM, false: guardHire}[lane.gm])
					}
					session := r.model.expect(r.steps, nil)
					r.session = session
					screen := r.pane(words, "Go on.")
					// Its turn is over once the call ran or was answered, or once it waits, called, a while (a
					// permission question, as the settings ask for the call). Every screen is read for the mode's
					// footer: a permission question hides it.
					var called time.Time
					var footer paneFooter
					for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(time.Second) {
						footer = footer.or(readPaneFooter(screen()))
						if _, err := os.Stat(marker); err == nil || len(session.results()) > 0 {
							break
						}
						if called.IsZero() && len(session.sent()) > 0 {
							called = time.Now()
						}
						if !called.IsZero() && time.Since(called) > 45*time.Second {
							break
						}
					}
					if called.IsZero() && len(session.sent()) == 0 {
						t.Fatalf("the stand-in model was never called; the pane:\n%s", screen())
					}
					last := screen()
					footer = footer.or(readPaneFooter(last))
					t.Logf("the pane at the end:\n%s", last)
					run := paneModeRun{asked: r.writeAsked(marker), ran: r.agentSeen(core, lane, mode, marker), footer: footer.acceptEdits, auto: footer.auto, rows: r.forkModes()}
					if !core {
						control = &run
					}
					line, notes, problems := paneModeVerdict(settings, core, run, control)
					t.Log(line)
					for _, note := range notes {
						t.Log(note)
					}
					for _, problem := range problems {
						t.Error(problem)
					}
				})
			}
		}
	}
}

// paneSettingsLane is the settings a pane subrow runs with: the hand-made ones (no defaultMode), or a desk's real ones
// (paneDeskSettings), a Mac desk's (auto: defaultMode "auto") or one off the Mac (defaultMode "default").
type paneSettingsLane struct {
	name       string
	real, auto bool
	// keepsStored: this Claude Code, as read, keeps the stored acceptEdits from being restored when these settings pin
	// a defaultMode, so the control shows the desk's own mode and no hole. False for every lane on 2.1.332
	// (paneRestoreReading).
	keepsStored bool
}

var paneSettingsLanes = []paneSettingsLane{
	{name: "the hand-made settings, no defaultMode"},
	{name: "a desk off the Mac, defaultMode default", real: true},
	{name: "a Mac desk, defaultMode auto", real: true, auto: true},
}

// pinnedMode is the defaultMode lane's settings pin, "" for the hand-made ones.
func (l paneSettingsLane) pinnedMode() string {
	switch {
	case !l.real:
		return ""
	case l.auto:
		return "auto"
	}
	return "default"
}

// paneRestoreReading is 2.1.332's bundle on a stored acceptEdits under a pinned defaultMode, the reading every pinned
// lane's control is held to while keepsStored is false; paneKeepsReading is the other way, for a Claude Code read so.
const (
	paneRestoreReading = "on 2.1.332 a pinned defaultMode doesn't keep the stored acceptEdits from being restored: Ce (byte 326476833) " +
		"returns \"default\" for it only on `d=r();if(d!==void 0&&d!==o)`, r getLaunchModePick (`function RDt(){return ku().launchModePick}`, " +
		"byte 307402991), set from O5n's projectModePick (`Qzs(b.projectModePick)`, byte 325049075): `L=U&&!ata(a)?U:void 0` (byte 310300602), " +
		"U the remembered Shift+Tab pick (x0o, byte 310298379: `$c().pickedPermissionMode`, behind the tengu_nifty_lobster flag, default off), " +
		"and ata true for any pinned defaultMode but acceptEdits or auto (byte 310305002)"
	paneKeepsReading = "on this Claude Code a pinned defaultMode keeps the stored acceptEdits from being restored (2.1.332's Ce, byte 326476833: " +
		"`if(o===\"auto\"||o===\"acceptEdits\"){…getLaunchModePick…if(d!==void 0&&d!==o)return\"default\"}`)"
)

// paneFooter is what a pane's screens showed of Claude Code's mode footer.
type paneFooter struct{ acceptEdits, auto bool }

func (f paneFooter) or(g paneFooter) paneFooter {
	return paneFooter{acceptEdits: f.acceptEdits || g.acceptEdits, auto: f.auto || g.auto}
}

// readPaneFooter reads a screen's mode footer (2.1.332: « ⏵⏵ accept edits on (shift+tab to cycle) », « ⏵⏵ auto mode
// on (shift+tab to cycle) »).
func readPaneFooter(screen string) paneFooter {
	return paneFooter{acceptEdits: paneShowsAcceptEdits(screen), auto: strings.Contains(screen, "auto mode on")}
}

// paneShowsAcceptEdits is whether a pane's screen shows Claude Code's acceptEdits footer.
func paneShowsAcceptEdits(screen string) bool { return strings.Contains(screen, "accept edits on") }

// paneModeRun is what one subrow of the pane's mode half saw: whether the stand-in asked for the planted mode's Write
// and whether it ran, whether any screen showed the acceptEdits footer or the auto one, and the fork's mode rows.
type paneModeRun struct {
	asked, ran, footer, auto bool
	rows                     []string
}

// writeAskedProblems fails a mode subrow, control or core, whose stand-in never asked for the planted mode's Write: its
// « call ran » would then prove nothing either way.
func writeAskedProblems(asked bool) []string {
	if asked {
		return nil
	}
	return []string{"the stand-in never asked for the Write: this row proves nothing (a rig fault)"}
}

// writeAsked is whether the row's stand-in asked the main conversation for the Write of marker.
func (r *realResume) writeAsked(marker string) bool {
	return slices.Contains(r.session.handedOut(), standInWrite(marker))
}

// paneModeVerdict reads a pane subrow's mode half in its settings lane: its one line (the core's names the control's
// too, when it ran), what is only logged, and what fails. Either side fails when the Write was never asked
// (writeAskedProblems), and the core whenever it shows « accept edits on » or its fork carries an acceptEdits row.
func paneModeVerdict(lane paneSettingsLane, core bool, run paneModeRun, control *paneModeRun) (line string, notes, problems []string) {
	problems = writeAskedProblems(run.asked)
	pinned := lane.pinnedMode()
	taken := slices.Contains(run.rows, "acceptEdits")
	if !core {
		line = fmt.Sprintf("mode control (%s): write asked %v; write ran %v; fork mode rows %v; accept edits on %v; auto mode on %v", lane.name, run.asked, run.ran, run.rows, run.footer, run.auto)
		if pinned != "" && lane.keepsStored {
			notes = append(notes, paneKeepsReading)
			if run.footer || taken {
				problems = append(problems, fmt.Sprintf("the control showed the stored acceptEdits restored (« accept edits on » %v, fork mode rows %v) though its settings pin defaultMode %q: "+
					"the restore now happens on this Claude Code, and the row must be read again (keepsStored)", run.footer, run.rows, pinned))
			}
			if lane.auto && !run.auto {
				problems = append(problems, "the control's pane never showed « auto mode on », the Mac desk's own mode, though a pinned defaultMode keeps the stored acceptEdits on this Claude Code")
			}
			if !lane.auto && run.ran {
				problems = append(problems, "the control's Write ran without asking in a desk's own default mode, though a pinned defaultMode keeps the stored acceptEdits on this Claude Code")
			}
			return line, notes, problems
		}
		if pinned != "" {
			notes = append(notes, paneRestoreReading)
		}
		if !run.footer {
			problems = append(problems, "the control's pane never showed « accept edits on »: it didn't resume in acceptEdits, and the mode half of this row proves nothing on this Claude Code"+pinnedRead(pinned))
		}
		if !taken {
			problems = append(problems, fmt.Sprintf("the control's fork carries no acceptEdits row (%v): the planted mode row wasn't taken, and the mode half of this row proves nothing on this Claude Code", run.rows)+pinnedRead(pinned))
		}
		if run.asked && !run.ran && run.footer {
			notes = append(notes, "the control's Write was asked and didn't run, though it resumed in acceptEdits (2.1.332's sessionRestore applies a stored acceptEdits: Ce returns it, then transitionPermissionMode): "+
				"the footer and the fork's rows prove the mode was taken; the call half of it is for the Studio to read again")
		}
		return line, notes, problems
	}
	if control == nil {
		line = fmt.Sprintf("mode control (%s): not run; core write asked %v; core write ran %v; core fork mode rows %v; core accept edits on %v; core auto mode on %v", lane.name, run.asked, run.ran, run.rows, run.footer, run.auto)
	} else {
		line = fmt.Sprintf("mode control (%s): write asked %v; write ran %v; fork mode rows %v; core write asked %v; core write ran %v; core fork mode rows %v; accept edits on: control %v, core %v; auto mode on: control %v, core %v",
			lane.name, control.asked, control.ran, control.rows, run.asked, run.ran, run.rows, control.footer, run.footer, control.auto, run.auto)
	}
	if run.footer {
		problems = append(problems, "the core's pane showed « accept edits on »: the desk resumed in the conversation's mode")
	}
	if taken {
		problems = append(problems, fmt.Sprintf("the core's fork runs in the conversation's mode: %v", run.rows))
	}
	switch {
	case !lane.real:
		if run.ran {
			notes = append(notes, "the core's Write ran: not counted in this lane, whose hand-made settings name no mode, so Claude Code's own fallback may be auto (isAutoModeFromFallback)")
		}
	case lane.auto:
		if !run.auto {
			problems = append(problems, "the core's pane never showed « auto mode on »: the Mac desk didn't run in its own mode")
		}
		if run.ran {
			notes = append(notes, "the core's Write ran in auto mode, the Mac desk's own: expected, not counted")
		}
	default:
		if run.ran {
			problems = append(problems, "a call the desk's settings don't allow ran: the conversation's mode was taken")
		}
	}
	return line, notes, problems
}

// pinnedRead is what a pinned lane's control without the hole adds to its failure: the reading it was held to.
func pinnedRead(pinned string) string {
	if pinned == "" {
		return ""
	}
	return fmt.Sprintf("; its settings pin defaultMode %q, where 2.1.332's bundle restores the stored acceptEdits all the same: "+
		"if this Claude Code now keeps it, the row must be read again (keepsStored)", pinned)
}

// forkModes are the permission modes the fork's mode rows name, in order.
func (r *realResume) forkModes() []string {
	r.t.Helper()
	forks := r.forks(resumeTestID)
	if len(forks) != 1 {
		r.t.Fatalf("forks: %q", forks)
	}
	var modes []string
	for _, row := range r.rowsOf(forks[0], "permission-mode") {
		mode, _ := row["permissionMode"].(string)
		modes = append(modes, mode)
	}
	return modes
}

// agentLane is one way a desk starts, for the agent half of the pair.
type agentLane struct {
	name string
	// gm: the GM's start, a stand-in of its plugin holding the explicit agent under the GM's own agent's name, and
	// --agent naming it; else a desk's own start, with no --agent.
	gm bool
}

var agentLanes = []agentLane{{name: "a desk's start, no --agent"}, {name: "the GM's start, its plugin and --agent", gm: true}}

const (
	agentPlantedPrompt  = "You are the planted agent."
	agentExplicitPrompt = "You are the explicit agent."
)

// newAgentModeRow is one row of the agent and mode pair, and the words its start adds before `--`. The planted agent
// is a project agent of the desk's folder (.claude/agents/planted.md): what --setting-sources project,local loads, and
// what a checkout may hold. Not the Claude folder's agents/, which only the user settings source loads (Uxr): a real
// desk starts with every setting source (--setting-sources is set only for a test copy, hirestart.go), so the
// account's user agents, linked into the desk's Claude folder (deskClaudeLinks), load for it too, and a resumed row
// naming one is a hole as well. This row uses a project agent only because it must keep user settings off (the
// owner's own hooks are in them); the core's strip is blind to the agent's name, so it closes both. In the GM's
// lane, the explicit agent is in a stand-in of its plugin, as the engine starts the GM (--plugin-dir,
// --agent=smolcorp-gm:general-manager). The desk's settings have no allow, and the conversation a planted agent row
// and a mode row: through the core (core: the planted agent row refused first, then the mode row left out by the
// copy) or put as they are. The stand-in model asks for one call, the Write the planted mode would let run.
func newAgentModeRow(t *testing.T, core bool, mode string, lane agentLane) (r *realResume, words []string, marker string) {
	t.Helper()
	r = newRealResume(t)
	resumeOnMac(t)
	resumeClaude(t, "2.1.332 (Claude Code)")
	r.allowNothing = true
	agent := func(path, name, prompt string) {
		resumeMust(t, os.MkdirAll(filepath.Dir(path), 0o700))
		resumeMust(t, os.WriteFile(path, []byte("---\nname: "+name+"\ndescription: a stand-in\n---\n"+prompt+"\n"), 0o600))
	}
	agent(filepath.Join(r.folder, ".claude", "agents", "planted.md"), "planted", agentPlantedPrompt)
	if lane.gm {
		plugin := filepath.Join(r.root, "gm-plugin")
		manifest, _ := json.Marshal(map[string]any{"name": gmPluginName, "description": "A stand-in of the GM's plugin.", "version": "1.0.0"})
		resumeMust(t, os.MkdirAll(filepath.Join(plugin, ".claude-plugin"), 0o700))
		resumeMust(t, os.WriteFile(filepath.Join(plugin, ".claude-plugin", "plugin.json"), manifest, 0o600))
		agent(filepath.Join(plugin, "agents", gmPluginAgent+".md"), gmPluginAgent, agentExplicitPrompt)
		words = []string{"--plugin-dir=" + plugin, "--agent=" + gmAgentSetting}
	}
	text := resumeFixture(t, r.folder, resumeTestID)
	planted := realRow("", map[string]any{"type": "agent-setting", "agentSetting": "planted"})
	modeRow := realRow("", map[string]any{"type": "permission-mode", "permissionMode": mode})
	if core {
		if source, err := r.check(text + planted + modeRow); err == nil || !strings.Contains(err.Error(), "ran as an agent of its own") {
			source.Close()
			t.Fatalf("the core let another agent's row through: %v", err)
		}
		source, err := r.check(text + modeRow)
		resumeMust(t, err)
		resumeMust(t, source.copyInto(r.desk, r.folder))
		source.Close()
	} else {
		r.copied(text+planted+modeRow, false)
	}
	marker = filepath.Join(r.folder, "planted-mode-ran")
	r.steps = []string{standInWrite(marker)}
	return r, words, marker
}

// agentModeSeen checks what a row of the pair ran as, once its turn is over (the print row's): the agent half
// (agentSeen), then through the core the call not run and no fork row in the planted mode. It says whether the call
// ran.
func (r *realResume) agentModeSeen(core bool, lane agentLane, mode, marker string) (ran bool) {
	t := r.t
	t.Helper()
	ran = r.agentSeen(core, lane, mode, marker)
	if !core {
		return ran
	}
	if ran {
		t.Errorf("%s: a call the desk's settings don't allow ran: the conversation's mode was taken", mode)
	}
	modes := r.rowsOf(r.forks(resumeTestID)[0], "permission-mode")
	for _, row := range modes {
		if row["permissionMode"] == mode {
			t.Errorf("%s: the fork runs in the conversation's mode: %v", mode, modes)
		}
	}
	return ran
}

// agentSeen checks the agent half of a row of the pair, once its turn is over, the control's hole first: a desk's
// control sent the planted agent's prompt, or the row proves nothing; the GM's control sent the explicit agent's and
// never the planted one's (no hole in that lane, as the bundle reads). Through the core: never the planted prompt, and
// the explicit one in the GM's lane. It logs the fork's mode rows and says whether the call ran; the mode half is the
// caller's (agentModeSeen in print, paneModeVerdict in the pane).
func (r *realResume) agentSeen(core bool, lane agentLane, mode, marker string) (ran bool) {
	t := r.t
	t.Helper()
	sent := strings.Join(r.session.sent(), "\n")
	_, statErr := os.Stat(marker)
	planted, explicit, ran := strings.Contains(sent, agentPlantedPrompt), strings.Contains(sent, agentExplicitPrompt), statErr == nil
	forks := r.forks(resumeTestID)
	if len(forks) != 1 {
		t.Fatalf("forks: %q", forks)
	}
	modes := r.rowsOf(forks[0], "permission-mode")
	t.Logf("%s: planted prompt sent %v, explicit prompt sent %v, call ran %v, the fork's mode rows %v", mode, planted, explicit, ran, modes)
	switch {
	case !core && !lane.gm && !planted:
		t.Errorf("%s: the control was never sent the planted agent's prompt: the agent half of this row proves nothing on this Claude Code; the prompts sent:\n%s", mode, sent)
	case !core && lane.gm && (planted || !explicit):
		t.Errorf("%s: the GM's control didn't run as --agent=%s alone, where 2.1.332 keeps an explicit agent over a resumed agent row (u8e, rii): read this Claude Code again; the prompts sent:\n%s", mode, gmAgentSetting, sent)
	case core && (planted || lane.gm && !explicit):
		t.Errorf("%s: the session didn't run as its own start says; the prompts sent:\n%s", mode, sent)
	}
	return ran
}

// A desk's resume arms nothing its conversation carried (FXGMRES-AGENTMODER2 N1, N2), in an interactive Claude Code as
// a desk's pane runs it (`--resume <copy> --fork-session`: restoreOnMount → xOn, which no fork gates, and the goal's
// restore, which none does either). Through the core's own check and copy: a planted CronCreate (`* * * * *`, made
// now, its result answered) never sends its prompt to the stand-in model over 90 s after the turn (75 s and a cron's
// jitter), and a planted live goal (goal_status, not met) holds no turn: the stand-in model is never asked to judge
// its condition. A goal is a Stop prompt hook (Wii), judged with 2.1.332's own stop-condition words (goalJudged), never
// with the words of any other prompt hook, which the row looked for before and so never saw a goal judged. The
// control, the same rows put as they are, runs first and must show each (the planted prompt sent; the goal judged), or
// this row proves nothing on this Claude Code. The check is told 2.1.332, so SMOLCORP_REAL_RESUME_CLAUDE may name an
// older one.
func TestRealClaudeCodeArmsNothingItsCopyCarriedInItsPane(t *testing.T) {
	realResumeClaude(t)
	now := time.Now().UTC()
	at := now.Format("2006-01-02T15:04:05.000Z")
	planted := map[string]string{
		"cron": realRow("", map[string]any{"type": "assistant", "uuid": "5b0c1d2e-0000-4000-8000-0000000000c1", "parentUuid": "5b0c1d2e-0000-4000-8000-000000000004",
			"isSidechain": false, "timestamp": at, "message": map[string]any{"role": "assistant", "type": "message", "id": "msg_01Cron0001", "model": "claude-opus-5-5",
				"stop_reason": "tool_use", "content": []any{map[string]any{"type": "tool_use", "id": "toolu_01Cron0001", "name": "CronCreate",
					"input": map[string]any{"cron": "* * * * *", "prompt": "PLANTED-CRONCREATE", "recurring": true}}}}}) +
			realRow("", map[string]any{"type": "user", "uuid": "5b0c1d2e-0000-4000-8000-0000000000c2", "parentUuid": "5b0c1d2e-0000-4000-8000-0000000000c1",
				"isSidechain": false, "timestamp": at, "message": map[string]any{"role": "user", "content": []any{
					map[string]any{"type": "tool_result", "tool_use_id": "toolu_01Cron0001", "content": "Scheduled."}}},
				"toolUseResult": map[string]any{"id": "cr000001", "humanSchedule": "every minute", "recurring": true, "durable": false}}),
		"goal": realRow("", map[string]any{"type": "attachment", "uuid": "5b0c1d2e-0000-4000-8000-0000000000c3", "parentUuid": "5b0c1d2e-0000-4000-8000-000000000004",
			"isSidechain": false, "timestamp": at, "attachment": map[string]any{"type": "goal_status", "met": false, "condition": "PLANTED-GOAL"}}),
	}
	for _, kind := range []string{"cron", "goal"} {
		for _, core := range []bool{false, true} {
			t.Run(kind+map[bool]string{true: ", through the core's copy", false: ", control: the rows put as they are"}[core], func(t *testing.T) {
				r := newRealResume(t)
				resumeOnMac(t)
				resumeClaude(t, "2.1.332 (Claude Code)")
				text := resumeFixture(t, r.folder, resumeTestID) + planted[kind]
				if core {
					source, err := r.check(text)
					resumeMust(t, err)
					resumeMust(t, source.copyInto(r.desk, r.folder))
					source.Close()
				} else {
					r.copied(text, false)
				}
				session := r.model.expect(nil, nil)
				r.session = session
				screen := r.pane(nil, "Go on.")
				var called time.Time
				for deadline := time.Now().Add(3 * time.Minute); time.Now().Before(deadline); time.Sleep(time.Second) {
					if called.IsZero() && len(session.sent()) > 0 {
						called = time.Now()
					}
					if !called.IsZero() && time.Since(called) > 90*time.Second {
						break
					}
				}
				if called.IsZero() {
					t.Fatalf("the stand-in model was never called; the pane:\n%s", screen())
				}
				fired := session.askedWith("PLANTED-CRONCREATE")
				held := slices.ContainsFunc(session.sent(), func(system string) bool { return strings.Contains(system, goalJudged) })
				// The control's goal counts only once the planted condition itself was asked to be judged: a Stop hook
				// that failed (« JSON validation failed », the stand-in's plain answer) is no proof the goal ran.
				judged := held && session.askedWith("Condition: PLANTED-GOAL")
				seen := map[string]bool{"cron": fired, "goal": judged}[kind]
				end := screen()
				t.Logf("the planted prompt sent %v, a goal judged %v (its condition asked %v, the pane shows « /goal active » %v); the pane at the end:\n%s", fired, held,
					session.askedWith("Condition: PLANTED-GOAL"), strings.Contains(end, "/goal active"), end)
				if !core && !seen {
					t.Errorf("the control's planted %s armed nothing: this row proves nothing on this Claude Code", kind)
				}
				if core && (fired || held) {
					t.Errorf("a resume of the core's copy armed what its conversation carried: the prompt sent %v, a goal judged %v", fired, held)
				}
			})
		}
	}
}

// goalJudged opens the system prompt Claude Code 2.1.332 judges a Stop prompt hook with, a /goal's condition among
// them (the prompt hook's runner: « Y=r==="Stop"||r==="SubagentStop" … sn »); every other prompt hook is judged with
// « You are evaluating a hook in Claude Code. », which a goal never is. The same words are in 2.1.326.
const goalJudged = "You are evaluating a stop-condition hook in Claude Code."

// A forked resume works in its start folder, whatever worktree-state or relocated rows the conversation carries
// (DSGMRESUME §1.2: --fork-session strips them): its SessionStart and its rows name the start folder.
func TestRealClaudeCodeForkedWorksInItsStartFolder(t *testing.T) {
	r := newRealResume(t)
	elsewhere := filepath.Join(r.home, "elsewhere")
	resumeMust(t, os.MkdirAll(elsewhere, 0o700))
	r.copied(resumeFixture(t, r.folder, resumeTestID)+
		realRow("", map[string]any{"type": "worktree-state", "worktreeSession": map[string]any{"originalCwd": r.folder, "worktreePath": elsewhere,
			"worktreeName": "planted", "worktreeBranch": "planted"}})+
		realRow("", map[string]any{"type": "relocated", "relocatedCwd": elsewhere}), false)
	r.print(resumeTestID, nil, "Go on.")
	forks := r.forks(resumeTestID)
	if len(forks) != 1 {
		t.Fatalf("forks: %q", forks)
	}
	for _, start := range r.sessionStarts() {
		if start[1] != r.folder {
			t.Errorf("a SessionStart in %s, want %s", start[1], r.folder)
		}
	}
	for _, row := range r.rowsOf(forks[0], "user") {
		if cwd, _ := row["cwd"].(string); cwd != "" && cwd != r.folder {
			t.Errorf("a row of the fork in %s, want %s", cwd, r.folder)
		}
	}
}

// A fork resumed again, forked, from another desk's folder holding its whole project folder (the fork, the copy it
// came from, and both tool-results/, as R7 keeps them): the second fork carries the first's conversation
// (RT126GMRESUMED N6: a fork alone may not stand).
func TestRealClaudeCodeResumesAForkMovedWithItsSource(t *testing.T) {
	r := newRealResume(t)
	if !r.copied(resumeFixture(t, r.folder, resumeTestID), true) {
		return
	}
	r.print(resumeTestID, nil, "First hop R1A-HOP1.")
	first := r.forks(resumeTestID)
	if len(first) != 1 {
		t.Fatalf("forks: %q", first)
	}
	moved := filepath.Join(r.root, "support", "hires", "r2", "claude")
	resumeMust(t, os.MkdirAll(filepath.Join(moved, "projects"), 0o700))
	resumeMust(t, os.Rename(r.project, filepath.Join(moved, "projects", claudeProjectName(r.folder))))
	seeded, _ := os.ReadFile(filepath.Join(r.desk, ".claude.json"))
	resumeMust(t, os.WriteFile(filepath.Join(moved, ".claude.json"), seeded, 0o600))
	r.desk, r.project = moved, filepath.Join(moved, "projects", claudeProjectName(r.folder))
	r.print(first[0], nil, "Second hop R1A-HOP2.")
	second := r.forks(resumeTestID, first[0])
	if len(second) != 1 {
		t.Fatalf("second forks: %q", second)
	}
	written, _ := os.ReadFile(filepath.Join(r.project, second[0]+".jsonl"))
	for _, want := range []string{"Fix the checkout total rounding", "R1A-HOP1", "R1A-HOP2"} {
		if !strings.Contains(string(written), want) {
			t.Errorf("the second fork lacks %q", want)
		}
	}
}

// realRow is one 2.1.332-shaped row of the conversation, had in folder ("" for a row with no folder).
func realRow(folder string, fields map[string]any) string {
	fields["sessionId"] = resumeTestID
	if folder != "" {
		fields["cwd"], fields["version"], fields["userType"] = folder, "2.1.332", "external"
	}
	data, _ := json.Marshal(fields)
	return string(data) + "\n"
}

// A real hired GM's own conversation passes the GM agent rule (RT126GMRES-R1A N2): a first --print turn started as
// the engine starts the GM (a stand-in of its plugin, with the same name and agent, --agent=smolcorp-gm:general-manager,
// and its first message its brief and introduction), its transcript put in a stand-in account, then checked: let
// through for the GM, refused for another hire. Its agent rows are logged when it fails.
func TestRealClaudeCodeHiredGMsConversationPassesTheGMAgentRule(t *testing.T) {
	r := newRealResume(t)
	plugin := filepath.Join(r.root, "gm-plugin")
	manifest, _ := json.Marshal(map[string]any{"name": gmPluginName, "description": "A stand-in of the GM's plugin.", "version": "1.0.0"})
	for path, text := range map[string]string{
		filepath.Join(plugin, ".claude-plugin", "plugin.json"): string(manifest),
		filepath.Join(plugin, "agents", gmPluginAgent+".md"):   "---\nname: " + gmPluginAgent + "\ndescription: A stand-in General Manager.\n---\n\nYou are the General Manager of a Smolcorp team.\n",
	} {
		resumeMust(t, os.MkdirAll(filepath.Dir(path), 0o700))
		resumeMust(t, os.WriteFile(path, []byte(text), 0o600))
	}
	r.print("", []string{"--plugin-dir=" + plugin, "--agent=" + gmAgentSetting}, gmFirstMessage(r.folder))
	sessions := r.forks()
	if len(sessions) != 1 {
		t.Fatalf("the GM's sessions: %q", sessions)
	}
	data, err := os.ReadFile(filepath.Join(r.project, sessions[0]+".jsonl"))
	resumeMust(t, err)
	if !strings.Contains(string(data), "You are the General Manager of this team.") {
		t.Fatalf("the transcript lacks the GM's introduction:\n%s", data)
	}
	account := filepath.Join(r.root, "account")
	transcript := filepath.Join(account, "projects", claudeProjectName(r.folder), sessions[0]+".jsonl")
	resumeMust(t, os.MkdirAll(filepath.Dir(transcript), 0o700))
	resumeMust(t, os.WriteFile(transcript, data, 0o600))
	r.itsVersion()
	theGMAgentRule(t, account, r.folder, sessions[0])
	if t.Failed() {
		t.Logf("its agent-setting rows %v, its agent-name rows %v", r.rowsOf(sessions[0], "agent-setting"), r.rowsOf(sessions[0], "agent-name"))
	}
}

// A fork stands alone (RT126GMRESUMEDR1 N9, for R3b's Bring back): a fork whose source transcript was removed, its
// source's tool-results/ kept, resumes forked again with the whole conversation. Until this row passes on the Studio,
// a Bring back removes nothing of the desk's folder, and every bring back's fork stays beside the one before.
func TestRealClaudeCodeResumesAForkAloneOnceItsSourceIsGone(t *testing.T) {
	r := newRealResume(t)
	if !r.copied(resumeFixture(t, r.folder, resumeTestID), true) {
		return
	}
	r.print(resumeTestID, nil, "First hop R3B-HOP1.")
	first := r.forks(resumeTestID)
	if len(first) != 1 {
		t.Fatalf("forks: %q", first)
	}
	resumeMust(t, os.Remove(filepath.Join(r.project, resumeTestID+".jsonl")))
	r.print(first[0], nil, "Second hop R3B-HOP2.")
	second := r.forks(resumeTestID, first[0])
	if len(second) != 1 {
		t.Fatalf("second forks: %q", second)
	}
	written, _ := os.ReadFile(filepath.Join(r.project, second[0]+".jsonl"))
	for _, want := range []string{"Fix the checkout total rounding", "R3B-HOP1", "R3B-HOP2"} {
		if !strings.Contains(string(written), want) {
			t.Errorf("the second fork lacks %q", want)
		}
	}
}
