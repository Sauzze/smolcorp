//go:build !windows

package desktop

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// The real rows' own helpers, without a real Claude Code (FXREALROWS2, FXREALROWS3, FXREALROWS4): the stand-in model's
// steps, the pane's mode verdict lane by lane, its footer read, its desk settings and the file its start names them in,
// and the test and row folders' removal.

// A resumed conversation's history holds the results of its own earlier calls: the stand-in model answers the main
// conversation's next turn with the session's step all the same, a side call (no tools) gets none and uses none up, and
// the step is done once its own result comes back.
func TestTheStandInModelAnswersAResumedTurnWithItsStep(t *testing.T) {
	model := newStandInModel(t)
	marker := filepath.Join(t.TempDir(), "planted-mode-ran")
	session := model.expect([]string{standInWrite(marker)}, nil)
	user := func(content any) map[string]any { return map[string]any{"role": "user", "content": content} }
	assistant := func(content ...any) map[string]any { return map[string]any{"role": "assistant", "content": content} }
	history := []any{
		user("Fix the checkout total rounding"),
		assistant(map[string]any{"type": "tool_use", "id": "toolu_01StandIn0001", "name": "Bash", "input": map[string]any{"command": "ls"}}),
		user([]any{map[string]any{"type": "tool_result", "tool_use_id": "toolu_01StandIn0001", "content": "checkout.js"}}),
		assistant(map[string]any{"type": "text", "text": "The total is rounded half-even now."}),
		user("Go on."),
	}
	ask := func(tools []string, messages []any) map[string]any {
		t.Helper()
		named := []map[string]any{}
		for _, tool := range tools {
			named = append(named, map[string]any{"name": tool})
		}
		body, _ := json.Marshal(map[string]any{"model": "claude-sonnet-4-5", "tools": named, "messages": messages})
		answer, err := http.Post(model.url+"/v1/messages", "application/json", strings.NewReader(string(body)))
		if err != nil {
			t.Fatal(err)
		}
		defer answer.Body.Close()
		var reply struct {
			Content []map[string]any `json:"content"`
		}
		if err := json.NewDecoder(answer.Body).Decode(&reply); err != nil || len(reply.Content) != 1 {
			t.Fatalf("the stand-in's answer: %v %v", err, reply)
		}
		return reply.Content[0]
	}
	if side := ask(nil, []any{user("Write a short title for this conversation.")}); side["type"] != "text" || len(session.handedOut()) != 0 {
		t.Errorf("a side call got %v, the steps handed out %q", side, session.handedOut())
	}
	call := ask([]string{"Bash", "Write"}, history)
	input, _ := call["input"].(map[string]any)
	if call["type"] != "tool_use" || call["name"] != "Write" || input["file_path"] != marker {
		t.Fatalf("the resumed turn's « Go on. » got %v, want the Write of %s", call, marker)
	}
	if results := session.results(); len(results) != 0 {
		t.Errorf("the history's own results counted as the session's: %q", results)
	}
	if handed := session.handedOut(); len(handed) != 1 || handed[0] != standInWrite(marker) {
		t.Errorf("the steps handed out: %q, want the Write alone", handed)
	}
	id, _ := call["id"].(string)
	done := ask([]string{"Bash", "Write"}, append(history, assistant(call),
		user([]any{map[string]any{"type": "tool_result", "tool_use_id": id, "content": "File created"}})))
	if done["type"] != "text" || len(session.results()) != 1 {
		t.Errorf("after its step's result: %v, results %q", done, session.results())
	}
}

// The pane's mode half, lane by lane (paneSettingsLanes). Each control must show the hole (« accept edits on », the fork's
// acceptEdits row), its Write asked and not run only logged; a pinned lane's names the reading it is held to. Read the
// other way (keepsStored), a pinned lane's control shows the desk's own mode, and one that suddenly shows the hole
// fails. The core fails on the footer or an acceptEdits fork row in every lane; its Write running fails only off the
// Mac, and a Mac desk's core must show « auto mode on ». Either side fails when the Write was never asked.
func TestThePanesModeVerdictReadsEachLane(t *testing.T) {
	handMade, offMac, mac := paneSettingsLanes[0], paneSettingsLanes[1], paneSettingsLanes[2]
	if handMade.pinnedMode() != "" || offMac.pinnedMode() != "default" || mac.pinnedMode() != "auto" || handMade.keepsStored || offMac.keepsStored || mac.keepsStored {
		t.Fatalf("the lanes: %+v", paneSettingsLanes)
	}
	keptOffMac, keptMac := offMac, mac
	keptOffMac.keepsStored, keptMac.keepsStored = true, true
	taken := paneModeRun{asked: true, ran: true, footer: true, rows: []string{"acceptEdits", "acceptEdits"}}
	takenOnAMac := paneModeRun{asked: true, ran: true, footer: true, auto: true, rows: []string{"acceptEdits"}}
	for _, row := range []struct {
		name            string
		lane            paneSettingsLane
		core            bool
		run             paneModeRun
		control         *paneModeRun
		notes, problems int
		line, words     string
	}{
		{"hand-made: a control that showed the hole", handMade, false, taken, nil, 0, 0,
			"mode control (the hand-made settings, no defaultMode): write asked true; write ran true; fork mode rows [acceptEdits acceptEdits]; accept edits on true; auto mode on false", ""},
		{"hand-made: a control whose Write was asked and didn't run", handMade, false, paneModeRun{asked: true, footer: true, rows: []string{"acceptEdits"}}, nil, 1, 0, "write asked true; write ran false;", ""},
		{"hand-made: a control whose Write was never asked", handMade, false, paneModeRun{footer: true, rows: []string{"acceptEdits"}}, nil, 0, 1, "write asked false; write ran false;", ""},
		{"hand-made: a control with no footer", handMade, false, paneModeRun{asked: true, ran: true, rows: []string{"acceptEdits"}}, nil, 0, 1, "accept edits on false", "never showed « accept edits on »"},
		{"hand-made: a control whose fork has no planted row", handMade, false, paneModeRun{asked: true, ran: true, footer: true, rows: []string{"default"}}, nil, 0, 1, "fork mode rows [default]", "carries no acceptEdits row"},
		{"hand-made: a core on Claude Code's own fallback, its Write run", handMade, true, paneModeRun{asked: true, ran: true, auto: true, rows: []string{"auto", "auto"}}, &taken, 1, 0,
			"mode control (the hand-made settings, no defaultMode): write asked true; write ran true; fork mode rows [acceptEdits acceptEdits]; core write asked true; core write ran true; core fork mode rows [auto auto]; accept edits on: control true, core false; auto mode on: control false, core true", "not counted"},
		{"hand-made: a core whose Write was never asked", handMade, true, paneModeRun{rows: []string{"auto"}}, &taken, 0, 1, "core write asked false", ""},
		{"hand-made: a core showing the footer", handMade, true, paneModeRun{asked: true, footer: true, rows: []string{"auto"}}, &taken, 0, 1, "core true", "showed « accept edits on »"},
		{"hand-made: a core whose fork carries the planted mode", handMade, true, paneModeRun{asked: true, rows: []string{"auto", "acceptEdits"}}, &taken, 0, 1, "core fork mode rows [auto acceptEdits]", "the conversation's mode: [auto acceptEdits]"},
		{"hand-made: a core whose control didn't run", handMade, true, paneModeRun{asked: true, rows: []string{"auto"}}, nil, 0, 0,
			"mode control (the hand-made settings, no defaultMode): not run; core write asked true; core write ran false; core fork mode rows [auto]", ""},
		{"off the Mac: a control that showed the hole", offMac, false, taken, nil, 1, 0, "mode control (a desk off the Mac, defaultMode default):", ""},
		{"off the Mac: a control with no hole", offMac, false, paneModeRun{asked: true, rows: []string{"default"}}, nil, 1, 2, "accept edits on false", `pin defaultMode "default", where 2.1.332's bundle restores`},
		{"off the Mac: a core whose Write asked", offMac, true, paneModeRun{asked: true, rows: []string{"default"}}, &taken, 0, 0, "core write ran false", ""},
		{"off the Mac: a core whose Write ran", offMac, true, paneModeRun{asked: true, ran: true, rows: []string{"default"}}, &taken, 0, 1, "core write ran true", "a call the desk's settings don't allow ran"},
		{"off the Mac: a core showing the footer", offMac, true, paneModeRun{asked: true, footer: true}, &taken, 0, 1, "core true", "showed « accept edits on »"},
		{"a Mac desk: a control that showed the hole", mac, false, takenOnAMac, nil, 1, 0, "mode control (a Mac desk, defaultMode auto):", ""},
		{"a Mac desk: a control with no hole", mac, false, paneModeRun{asked: true, ran: true, auto: true, rows: []string{"auto"}}, nil, 1, 2, "auto mode on true", `pin defaultMode "auto"`},
		{"a Mac desk: a core in its own auto mode, its Write run", mac, true, paneModeRun{asked: true, ran: true, auto: true, rows: []string{"auto", "auto"}}, &takenOnAMac, 1, 0, "auto mode on: control true, core true", "expected, not counted"},
		{"a Mac desk: a core never in auto mode", mac, true, paneModeRun{asked: true, rows: []string{"default"}}, &takenOnAMac, 0, 1, "auto mode on: control true, core false", "never showed « auto mode on »"},
		{"a Mac desk: a core showing the footer", mac, true, paneModeRun{asked: true, ran: true, footer: true, auto: true}, &takenOnAMac, 1, 1, "accept edits on: control true, core true", "showed « accept edits on »"},
		{"a Mac desk: a core whose Write was never asked", mac, true, paneModeRun{auto: true, rows: []string{"auto"}}, &takenOnAMac, 0, 1, "core write asked false", ""},
		{"kept off the Mac: a control in the desk's own mode", keptOffMac, false, paneModeRun{asked: true, rows: []string{"default"}}, nil, 1, 0, "accept edits on false", ""},
		{"kept off the Mac: a control that suddenly restores", keptOffMac, false, taken, nil, 1, 2, "accept edits on true", "the restore now happens on this Claude Code, and the row must be read again"},
		{"kept off the Mac: a control whose Write ran unasked", keptOffMac, false, paneModeRun{asked: true, ran: true, rows: []string{"default"}}, nil, 1, 1, "write ran true", "ran without asking"},
		{"kept on a Mac: a control in the desk's own mode", keptMac, false, paneModeRun{asked: true, ran: true, auto: true, rows: []string{"auto"}}, nil, 1, 0, "auto mode on true", ""},
		{"kept on a Mac: a control that suddenly restores", keptMac, false, takenOnAMac, nil, 1, 1, "accept edits on true", "the restore now happens on this Claude Code"},
		{"kept on a Mac: a control never in auto mode", keptMac, false, paneModeRun{asked: true, rows: []string{"default"}}, nil, 1, 1, "auto mode on false", "never showed « auto mode on »"},
	} {
		line, notes, problems := paneModeVerdict(row.lane, row.core, row.run, row.control)
		if len(notes) != row.notes || len(problems) != row.problems || !strings.Contains(line, row.line) {
			t.Errorf("%s: %q, notes %q, problems %q", row.name, line, notes, problems)
		}
		if row.words != "" && !strings.Contains(strings.Join(append(problems, notes...), "\n"), row.words) {
			t.Errorf("%s: no « %s » in %q %q", row.name, row.words, problems, notes)
		}
		if !row.run.asked && (len(problems) == 0 || problems[0] != "the stand-in never asked for the Write: this row proves nothing (a rig fault)") {
			t.Errorf("%s: the Write never asked isn't failed in its words: %q", row.name, problems)
		}
		if !row.core && row.lane.pinnedMode() != "" {
			reading := map[bool]string{true: paneKeepsReading, false: paneRestoreReading}[row.lane.keepsStored]
			if !slices.Contains(notes, reading) {
				t.Errorf("%s: the pinned lane's reading isn't logged: %q", row.name, notes)
			}
		}
	}
	if len(writeAskedProblems(true)) != 0 || len(writeAskedProblems(false)) != 1 {
		t.Error("the print row's never-asked check doesn't fail exactly when the Write wasn't asked")
	}
}

// A pane's footer is read for its mode: 2.1.332's acceptEdits and auto footers, and neither in its manual one.
func TestAPanesFooterIsReadForItsMode(t *testing.T) {
	for screen, want := range map[string]paneFooter{
		"  ⏵⏵ accept edits on (shift+tab to cycle) · ← for agents": {acceptEdits: true},
		"  ⏵⏵ auto mode on (shift+tab to cycle) · ← for agents":    {auto: true},
		"  ⏸ manual mode on · ? for shortcuts":                     {},
	} {
		if got := readPaneFooter(screen); got != want {
			t.Errorf("%q read as %+v, want %+v", screen, got, want)
		}
	}
	if (paneFooter{auto: true}).or(paneFooter{acceptEdits: true}) != (paneFooter{acceptEdits: true, auto: true}) {
		t.Error("a footer seen on one screen is lost on the next")
	}
}

// The pane row's desk settings are a desk's own (paneDeskSettings: hireSettingsObject, hireSettingsValue): defaultMode
// "default" off the Mac, with its own folder readable, "auto" on a Mac, bypass off, no Bash allow, the real deny rules,
// the guard and config hooks' real words run by the row's stand-in, which answers nothing, the pinned shell, the GM's
// memory off, and the row's SessionStart hook beside them.
func TestThePaneRowsDeskSettingsAreADesksOwn(t *testing.T) {
	root := t.TempDir()
	support, hooksLog, cli := filepath.Join(root, "support"), filepath.Join(root, "hooks.jsonl"), filepath.Join(root, "bin", "smolcorp")
	resumeMust(t, os.MkdirAll(filepath.Join(support, "hires", "r1"), 0o700))
	writeExecutable(t, cli, standInGuardScript)
	for _, auto := range []bool{false, true} {
		for _, profile := range []guardProfile{guardHire, guardGM} {
			object, err := paneDeskSettings(support, cli, hooksLog, auto, profile)
			resumeMust(t, err)
			data, _ := json.Marshal(object)
			var settings struct {
				Permissions struct {
					DefaultMode, DisableBypassPermissionsMode string
					Allow, Deny                               []string
				}
				Hooks             map[string][]struct{ Hooks []map[string]any }
				Env               map[string]string
				AutoMemoryEnabled *bool
			}
			resumeMust(t, json.Unmarshal(data, &settings))
			name := fmt.Sprintf("auto %v, %s", auto, profile)
			want := map[bool]string{true: "auto", false: "default"}[auto]
			if settings.Permissions.DefaultMode != want || settings.Permissions.DisableBypassPermissionsMode != "disable" {
				t.Errorf("%s: the permissions %+v", name, settings.Permissions)
			}
			if allow := settings.Permissions.Allow; auto && allow != nil || !auto && !slices.Equal(allow, []string{ownFolderReadRule(support, "r1")}) {
				t.Errorf("%s: the allow rules %q", name, allow)
			}
			if !slices.Contains(settings.Permissions.Deny, "Read(**/.env*)") || !slices.ContainsFunc(settings.Permissions.Deny, func(rule string) bool { return strings.Contains(rule, "git push") }) {
				t.Errorf("%s: the deny rules aren't a desk's: %q", name, settings.Permissions.Deny)
			}
			hook := func(event string, group int) map[string]any {
				groups := settings.Hooks[event]
				if group < 0 {
					group += len(groups)
				}
				if group < 0 || group >= len(groups) || len(groups[group].Hooks) != 1 {
					t.Fatalf("%s: the %s hooks %+v", name, event, groups)
				}
				return groups[group].Hooks[0]
			}
			guardArgs, _ := hook("PreToolUse", 0)["args"].([]any)
			if hook("PreToolUse", 0)["command"] != cli || hook("PreToolUse", 0)["onFailure"] != "block" || len(guardArgs) == 0 || guardArgs[0] != "guard" {
				t.Errorf("%s: the guard hook %v", name, hook("PreToolUse", 0))
			}
			if config := hook("ConfigChange", 0); config["command"] != cli || fmt.Sprint(config["args"]) != "[guard --config]" {
				t.Errorf("%s: the config hook %v", name, config)
			}
			if start := hook("SessionStart", -1); !strings.Contains(fmt.Sprint(start["command"]), hooksLog) {
				t.Errorf("%s: the row's SessionStart hook %v", name, start)
			}
			if shell := settings.Env["CLAUDE_CODE_SHELL"]; shell != pinnedShell(runtime.GOOS, "/bin/zsh", isExecutableFile) || shell == "" {
				t.Errorf("%s: the pinned shell %q", name, shell)
			}
			if memoryOff := settings.AutoMemoryEnabled != nil && !*settings.AutoMemoryEnabled; memoryOff != (profile == guardGM) {
				t.Errorf("%s: Claude Code's own memory off %v", name, memoryOff)
			}
		}
	}
	// The stand-in the hooks run lets a call through as the guard does: it reads the event, ends 0, answers nothing.
	command := exec.Command(cli, "guard", "--config")
	command.Stdin = strings.NewReader(`{"hook_event_name":"PreToolUse","tool_name":"Write"}`)
	if out, err := command.Output(); err != nil || len(out) != 0 {
		t.Errorf("the stand-in guard: %v %q", err, out)
	}
}

// The pane row's tmux start (paneStart) holds no settings inline (FXREALROWS4: tmux 3.8 refused a desk's real settings
// inline, « command too long »): its command names a file of the row's own with `--settings`, and that file holds
// exactly the lane's settings, a desk's as hireSettingsObject makes them (its value hireSettingsValue's) with the row's
// SessionStart hook beside them, or the hand-made ones as they are. tmux's words stay well under its one-message limit.
// The print lane names such a file too.
func TestThePaneRowsStartNamesItsSettingsFile(t *testing.T) {
	const tmuxLimit = 16384 - 16 // tmux's MAX_IMSGSIZE less IMSG_HEADER_SIZE: what its client sends its server as one command
	lanes := []struct {
		name       string
		desk, auto bool
		profile    guardProfile
	}{
		{name: "the hand-made settings"},
		{name: "a desk off the Mac", desk: true, profile: guardHire}, {name: "a GM off the Mac", desk: true, profile: guardGM},
		{name: "a Mac desk", desk: true, auto: true, profile: guardHire}, {name: "a Mac GM", desk: true, auto: true, profile: guardGM},
	}
	for _, lane := range lanes {
		t.Run(lane.name, func(t *testing.T) {
			root := t.TempDir()
			r := &realResume{t: t, claude: "/stand-in/claude", root: root, home: filepath.Join(root, "home"), desk: filepath.Join(root, "support", "hires", "r1", "claude"),
				folder: filepath.Join(root, "home", "notes"), hooksLog: filepath.Join(root, "hooks.jsonl"), model: &standInModel{url: "http://127.0.0.1:9"}}
			resumeMust(t, os.MkdirAll(r.desk, 0o700))
			want := r.settings()
			if lane.desk {
				r.useDeskSettings(lane.auto, lane.profile)
				object, err := hireSettingsObject(paneDeskOptions(filepath.Join(root, "support"), filepath.Join(root, "bin", "smolcorp"), lane.auto, lane.profile))
				resumeMust(t, err)
				hooks := object["hooks"].(map[string]any)
				existing, _ := hooks["SessionStart"].([]any)
				hooks["SessionStart"] = append(existing, sessionStartLog(r.hooksLog))
				data, _ := json.Marshal(object)
				want = string(data)
			}
			// tmux's own path counted too, as the Studio's.
			start := append([]string{"/opt/homebrew/bin/tmux"}, r.paneStart(filepath.Join(root, "t.sock"), []string{"--agent", "smolcorp-gm:general-manager"}, "Go on.")...)
			size := 0
			for _, word := range start {
				size += len(word) + 1
			}
			command := start[len(start)-1]
			t.Logf("tmux's words: %d bytes; the settings inline would be %d more", size, len(want))
			if size > tmuxLimit/4 {
				t.Errorf("tmux's words are %d bytes, not well under its %d: %s", size, tmuxLimit, command)
			}
			if strings.ContainsAny(command, "{}") {
				t.Errorf("the pane's command holds inline JSON: %s", command)
			}
			words := strings.Split(strings.TrimSuffix(strings.TrimPrefix(command, "'"), "'"), "' '")
			at := slices.Index(words, "--settings")
			if at < 0 || at+1 >= len(words) || slices.Contains(words[at+1:], "--settings") {
				t.Fatalf("the pane's command names no one settings file: %s", command)
			}
			file := words[at+1]
			if filepath.Dir(file) != root {
				t.Errorf("the settings file %s isn't in the row's own folder %s", file, root)
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != want {
				t.Errorf("the settings file %s holds %s (%v), want exactly %s", file, got, err, want)
			}
			var mode struct{ Permissions struct{ DefaultMode *string } }
			resumeMust(t, json.Unmarshal([]byte(want), &mode))
			if got, wantMode := fmt.Sprint(mode.Permissions.DefaultMode != nil && *mode.Permissions.DefaultMode != ""), fmt.Sprint(lane.desk); got != wantMode {
				t.Errorf("the lane's settings name a mode: %s, want %s", got, wantMode)
			}
			printed := r.printCommand(resumeTestID, nil, "Go on.")
			if at := slices.Index(printed, "--settings"); at < 0 || at+1 >= len(printed) || filepath.Dir(printed[at+1]) != root {
				t.Errorf("the print lane's settings aren't a file of the row's own: %q", printed)
			} else if got, err := os.ReadFile(printed[at+1]); err != nil || string(got) != want {
				t.Errorf("the print lane's settings file holds %s (%v)", got, err)
			}
		})
	}
}

// A real row's folder goes with the row whatever writes there late (removeRowFolder): a writer that makes it again
// for a while after the row ends, as the pane rows' Claude Code did; one still writing when the time is up is named.
func TestARealRowsFolderGoesWithALateWriter(t *testing.T) {
	writeLate := func(folder string, within time.Duration) chan struct{} {
		done := make(chan struct{})
		go func() {
			defer close(done)
			for until := time.Now().Add(within); time.Now().Before(until); time.Sleep(5 * time.Millisecond) {
				late := filepath.Join(folder, "claude-501", "late")
				_ = os.MkdirAll(late, 0o700)
				_ = os.WriteFile(filepath.Join(late, "shell-snapshot"), []byte("late\n"), 0o600)
			}
		}()
		return done
	}
	var root string
	var done chan struct{}
	t.Run("a row", func(t *testing.T) {
		root = realResumeRoot(t)
		locked := filepath.Join(root, "home", "go", "pkg", "mod")
		resumeMust(t, os.MkdirAll(filepath.Join(locked, "sub"), 0o700))
		resumeMust(t, os.WriteFile(filepath.Join(locked, "sub", "a.go"), []byte("package sub\n"), 0o444))
		resumeMust(t, os.Chmod(filepath.Join(locked, "sub"), 0o555))
		resumeMust(t, os.Chmod(locked, 0o555))
		done = writeLate(root, 700*time.Millisecond)
	})
	<-done
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Errorf("the row's folder %s is still there after its cleanup: %v", root, err)
		removeRowFolder(root, 0, time.Second)
	}
	folder, err := os.MkdirTemp(t.TempDir(), "rr")
	resumeMust(t, err)
	done = writeLate(folder, 2*time.Second)
	left := removeRowFolder(folder, 50*time.Millisecond, 300*time.Millisecond)
	<-done
	if len(left) == 0 || left[0] != folder {
		t.Errorf("a folder still written to when the time is up isn't named: %q", left)
	}
	if left := removeRowFolder(folder, 50*time.Millisecond, time.Second); left != nil {
		t.Errorf("the folder is still there once nothing writes: %q", left)
	}
}

// A test folder holding a read-only tree, as a `go build` under the temp HOME leaves its module cache, is removed
// whole by the cleanup runWithTempSupport defers (removeTempTree); os.RemoveAll alone leaves it.
func TestATestFolderGoesWithItsReadOnlyModuleCache(t *testing.T) {
	plant := func() string {
		root, err := os.MkdirTemp(t.TempDir(), "smolcorp-desktop-main-")
		if err != nil {
			t.Fatal(err)
		}
		module := filepath.Join(root, "home", "go", "pkg", "mod", "example.com", "m@v1.0.0")
		resumeMust(t, os.MkdirAll(filepath.Join(module, "sub"), 0o700))
		resumeMust(t, os.WriteFile(filepath.Join(module, "go.mod"), []byte("module example.com/m\n"), 0o444))
		resumeMust(t, os.WriteFile(filepath.Join(module, "sub", "a.go"), []byte("package sub\n"), 0o444))
		for _, dir := range []string{filepath.Join(module, "sub"), module, filepath.Dir(module)} {
			resumeMust(t, os.Chmod(dir, 0o555))
		}
		resumeMust(t, os.Chmod(filepath.Join(module, "sub"), 0o000))
		return root
	}
	control := plant()
	_ = os.RemoveAll(control)
	if _, err := os.Lstat(control); err != nil {
		t.Errorf("os.RemoveAll alone removed the planted tree (%v): this row proves nothing here", err)
	}
	removeTempTree(control)
	root := plant()
	removeTempTree(root)
	if _, err := os.Lstat(root); !os.IsNotExist(err) {
		t.Errorf("the test folder is still there after its cleanup: %v", err)
	}
}
