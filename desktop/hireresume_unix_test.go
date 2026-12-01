//go:build !windows

package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A hire that carries on a conversation (DSGMRESUME, piece R1a): the check of one open transcript, the copy into the
// desk's own Claude folder, and the start words. Every row works on a stand-in home folder of its own, with a
// transcript shaped as Claude Code 2.1.332 writes one (testdata/claude-2.1.332-resume.jsonl), and starts nothing.

const resumeTestID = "8c1f2a3b-4c5d-4e6f-8a9b-0c1d2e3f4a5b"

// resumeRig is a stand-in account folder with one conversation in it, had in folder.
type resumeRig struct {
	t                *testing.T
	account, folder  string
	transcript, Text string
}

// newResumeRig makes the folder the conversation was had in, and the account's copy of the fixture for it, with its
// tool-results folder holding two outputs. The installed Claude Code is 2.1.332, and keeping a conversation is on.
func newResumeRig(t *testing.T) *resumeRig {
	t.Helper()
	isolate(t)
	resumeOnMac(t)
	resumeClaude(t, "2.1.332 (Claude Code)")
	folder := filepath.Join(homeDir, "Clients", "acme notes")
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	folder, _ = filepath.EvalSymlinks(folder)
	r := &resumeRig{t: t, account: filepath.Join(homeDir, ".claude"), folder: folder}
	r.transcript = filepath.Join(r.account, "projects", claudeProjectName(folder), resumeTestID+".jsonl")
	r.write(resumeFixture(t, folder, resumeTestID))
	for name, text := range map[string]string{"toolu_01StandIn0001.txt": "checkout.js\nrounding.js\n", "b2c3.txt": "more\n"} {
		r.put(filepath.Join(resumeTestID, "tool-results", name), text)
	}
	return r
}

// resumeFixture is the 2.1.332-shaped transcript, had in folder under id.
func resumeFixture(t *testing.T, folder, id string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "claude-2.1.332-resume.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	quoted, _ := json.Marshal(folder)
	saved, _ := json.Marshal(filepath.Join(folder, ".stand-in", id, "tool-results", "toolu_01StandIn0001.txt"))
	return strings.NewReplacer("@SESSION@", id, `"@FOLDER@"`, string(quoted), `"@TOOLRESULT@"`, string(saved)).Replace(string(data))
}

func resumeOnMac(t *testing.T) {
	t.Helper()
	saved := resumeOnThisSystem
	resumeOnThisSystem = true
	t.Cleanup(func() { resumeOnThisSystem = saved })
}

func resumeClaude(t *testing.T, version string) {
	t.Helper()
	saved := claudeVersion
	claudeVersion = func() (string, bool) { return version, version != "" }
	t.Cleanup(func() { claudeVersion = saved })
}

// write puts text as the conversation's transcript.
func (r *resumeRig) write(text string) {
	r.t.Helper()
	r.Text = text
	r.put(resumeTestID+".jsonl", text)
}

// put writes a file in the conversation's project folder of the account.
func (r *resumeRig) put(name, text string) {
	r.t.Helper()
	path := filepath.Join(filepath.Dir(r.transcript), name)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// recordsBeganLongAgo is when the records began, for the rows whose conversations are dated in the past: long before.
var recordsBeganLongAgo = time.Now().AddDate(-1, 0, 0)

// recordsBeganAt marks the records as begun at, for the rows that date their conversations before the deck started.
func recordsBeganAt(t *testing.T, at time.Time) {
	t.Helper()
	must(t, updateRegistry(func(f *registryFile) {
		if f.rest == nil {
			f.rest = map[string]json.RawMessage{}
		}
		f.rest[heardSessionsSinceField], _ = json.Marshal(at.UnixMilli())
		delete(f.rest, recordsAheadField)
	}))
}

// ask is the hire's ask for the conversation, nothing in the records.
func (r *resumeRig) ask() resumeAsk {
	return resumeAsk{ID: resumeTestID, Folder: r.folder, Records: func(string) string { return "" }, Since: recordsBeganLongAgo, Now: time.Now}
}

// open checks the conversation for a.
func (r *resumeRig) open(a resumeAsk) (*resumeSource, error) {
	r.t.Helper()
	var source *resumeSource
	var err error
	returnsAtOnce(r.t, "the check", func() { source, err = openResumeSource(a) })
	if err == nil {
		r.t.Cleanup(source.Close)
	}
	return source, err
}

// sum is the conversation's transcript's hash, to show the account's file is never written.
func (r *resumeRig) sum() [32]byte {
	r.t.Helper()
	data, err := os.ReadFile(r.transcript)
	if err != nil {
		r.t.Fatal(err)
	}
	return sha256.Sum256(data)
}

// row is one more line of the 2.1.332 shape, in this conversation.
func (r *resumeRig) row(fields map[string]any) string {
	fields["sessionId"] = resumeTestID
	data, _ := json.Marshal(fields)
	return string(data) + "\n"
}

func TestClaudeProjectNameIsClaudeCodesOwn(t *testing.T) {
	for folder, want := range map[string]string{
		"/Users/ada/Projects/acme notes": "-Users-ada-Projects-acme-notes",
		"/Users/ada/café":                "-Users-ada-caf-",
		"/Users/ada/🚀":                   "-Users-ada---", // a character past the BMP is two units in JavaScript
		"/a/b.c_d":                       "-a-b-c-d",
		"/" + strings.Repeat("x", 199):   "-" + strings.Repeat("x", 199),
		"/" + strings.Repeat("x", 200):   "", // Claude Code would add a hash: refused
		"":                               "",
	} {
		if got := claudeProjectName(folder); got != want {
			t.Errorf("%q: %q, want %q", folder, got, want)
		}
	}
}

// The check reads one open file, and the copy copies only what the check read: a Claude Code still writing the
// conversation after the check adds nothing to the copy, a last line still being written isn't copied, and the
// account's file is never written. Its tool outputs go beside the copy, every file 0600, and subagents aren't copied.
func TestAConversationIsCheckedAndCopiedFromOneOpenFile(t *testing.T) {
	r := newResumeRig(t)
	r.put(filepath.Join(resumeTestID, "subagents", "agent-a1.jsonl"), "{}\n")
	torn := `{"type":"ai-title","aiTitle":"half` // a line still being written: no newline yet
	r.write(r.Text + torn)
	before := r.sum()
	source, err := r.open(r.ask())
	if err != nil {
		t.Fatal(err)
	}
	// Written after the check: never copied.
	file, err := os.OpenFile(r.transcript, os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := file.WriteString(`written","sessionId":"` + resumeTestID + "\"}\n{\"type\":\"user\",\"message\":{\"content\":\"a key pasted later\"}}\n"); err != nil {
		t.Fatal(err)
	}
	file.Close()
	after := r.sum()
	desk := deskClaudeFolder(supportDir, "a1b2c3d4e5f6")
	if err := os.MkdirAll(desk, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := source.copyInto(desk, r.folder); err != nil {
		t.Fatal(err)
	}
	place := filepath.Join(desk, "projects", claudeProjectName(r.folder))
	copied, err := os.ReadFile(filepath.Join(place, resumeTestID+".jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if want := deskCopyOf(strings.TrimSuffix(r.Text, torn)); string(copied) != want {
		t.Errorf("the copy holds %d bytes, want the %d the check read:\n%s", len(copied), len(want), copied)
	}
	for _, name := range []string{"toolu_01StandIn0001.txt", "b2c3.txt"} {
		info, err := os.Lstat(filepath.Join(place, resumeTestID, "tool-results", name))
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0o600 {
			t.Errorf("tool output %s: %v %v", name, info, err)
		}
	}
	if info, err := os.Lstat(filepath.Join(place, resumeTestID+".jsonl")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("the copy's mode: %v %v", info, err)
	}
	if _, err := os.Lstat(filepath.Join(place, resumeTestID, "subagents")); err == nil {
		t.Error("its subagents' transcripts were copied")
	}
	if r.sum() != after || before == after {
		t.Error("the account's transcript was written by the check or the copy")
	}
	// Copied once: a second copy over the first is refused, never written through.
	if err := source.copyInto(desk, r.folder); err == nil {
		t.Error("a second copy went over the first")
	}
}

// The copy is what the check read, byte for byte (RT126GMRES-R1A N1): the account's transcript rewritten in place
// since its check, the same file, is refused, and nothing of it is left in the desk's folder, whether the rewrite is
// longer (an agent row put first), of the same length, or shorter.
func TestACopyOfAConversationRewrittenSinceItsCheckIsRefused(t *testing.T) {
	for _, c := range []struct {
		name    string
		rewrite func(r *resumeRig, good string) string // "" leaves it as checked
		want    string                                 // "" copies it
	}{
		{name: "control: as it was checked"},
		{name: "an agent row put first", rewrite: func(r *resumeRig, good string) string {
			return r.row(map[string]any{"type": "agent-setting", "agentSetting": "reviewer"}) + good
		}, want: "changed while Smolcorp copied it"},
		{name: "the same length, a word changed", rewrite: func(_ *resumeRig, good string) string {
			return strings.Replace(good, "rounding", "ROUNDING", 1)
		}, want: "changed while Smolcorp copied it"},
		{name: "shorter", rewrite: func(_ *resumeRig, good string) string { return good[:len(good)/2] }, want: "changed while Smolcorp copied it"},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newResumeRig(t)
			if !strings.Contains(r.Text, "rounding") {
				t.Fatal("the fixture changed: no word to change")
			}
			source, err := r.open(r.ask())
			if err != nil {
				t.Fatal(err)
			}
			checked, err := os.Lstat(r.transcript)
			if err != nil {
				t.Fatal(err)
			}
			if c.rewrite != nil {
				file, err := os.OpenFile(r.transcript, os.O_WRONLY|os.O_TRUNC, 0)
				if err != nil {
					t.Fatal(err)
				}
				_, err = file.WriteString(c.rewrite(r, r.Text))
				file.Close()
				resumeMust(t, err)
				if now, err := os.Lstat(r.transcript); err != nil || !os.SameFile(now, checked) {
					t.Fatalf("not rewritten in place: %v", err)
				}
			}
			desk := filepath.Join(t.TempDir(), "claude")
			resumeMust(t, os.Mkdir(desk, 0o700))
			err = source.copyInto(desk, r.folder)
			place := filepath.Join(desk, "projects", claudeProjectName(r.folder))
			copied, readErr := os.ReadFile(filepath.Join(place, resumeTestID+".jsonl"))
			if c.want == "" {
				if err != nil || string(copied) != deskCopyOf(r.Text) {
					t.Errorf("not copied as checked: %v %v", err, readErr)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
			if _, refused := err.(*hireRefusal); !refused {
				t.Errorf("not a hire's refusal: %T", err)
			}
			if readErr == nil {
				t.Errorf("the desk's folder holds a copy of what wasn't checked (%d bytes)", len(copied))
			}
			if _, err := os.Lstat(filepath.Join(place, resumeTestID)); err == nil {
				t.Error("its tool outputs were copied after the transcript was refused")
			}
		})
	}
}

// An id in capitals is the same conversation, in Claude Code's own lower case: the records are asked, and the copy
// named, by that (RT126GMRES-R1A O2).
func TestAConversationsIDIsTakenInLowerCase(t *testing.T) {
	r := newResumeRig(t)
	a := r.ask()
	a.ID = strings.ToUpper(resumeTestID)
	var asked string
	a.Records = func(id string) string { asked = id; return "" }
	source, err := r.open(a)
	if err != nil {
		t.Fatal(err)
	}
	if source.ID != resumeTestID || asked != resumeTestID {
		t.Errorf("the source's id %q, the records asked for %q, want %q", source.ID, asked, resumeTestID)
	}
}

// gmFirstMessage is a hired GM's first message as the engine writes it: its brief, then its introduction
// (hireengine.go, gmIntroduction).
func gmFirstMessage(folder string) string {
	return "Run this team for the owner: split the goal into tasks and hire one agent per task.\n\n" + gmIntroduction(folder, "", "", false)
}

// theGMAgentRule checks conversation id, had in folder on account, for the GM and for a hire: a hired GM's own
// conversation is let through for the GM, and refused for any other hire, whose start would take the GM's agent
// (RT126GMRES-R1A N2). The installed Claude Code and the system are the caller's.
func theGMAgentRule(t *testing.T, account, folder, id string) {
	t.Helper()
	for _, problem := range gmAgentRuleProblems(account, folder, id) {
		t.Error(problem)
	}
}

// gmAgentRuleProblems are what fails theGMAgentRule. On a Claude Code older than the core takes (claudeVersion, as the
// caller has it read: below claudeResumeLeast), the core refuses every resume first, with its version refusal, for the
// GM and for every other hire: that refusal, exactly, is then the outcome wanted for both, stricter than the agent
// rule. From that version on, the GM is let through and another hire refused as an agent of its own.
func gmAgentRuleProblems(account, folder, id string) []string {
	var problems []string
	for _, gm := range []bool{true, false} {
		source, err := openResumeSource(resumeAsk{ID: id, Account: account, Folder: folder, GM: gm, Records: func(string) string { return "" }, Since: recordsBeganLongAgo, Now: time.Now})
		source.Close()
		who := map[bool]string{true: "for the GM", false: "for another hire"}[gm]
		older, problem := resumeVersionVerdict(err)
		switch {
		case older && problem != "":
			problems = append(problems, fmt.Sprintf("a hired GM's own conversation, %s, %s", who, problem))
		case older:
		case gm && err != nil:
			problems = append(problems, fmt.Sprintf("a hired GM's own conversation, for the GM: %v", err))
		case !gm && (err == nil || !strings.Contains(err.Error(), "agent of its own")):
			problems = append(problems, fmt.Sprintf("a hired GM's own conversation, for another hire: %v, want refused as an agent of its own", err))
		}
	}
	return problems
}

// resumeVersionVerdict reads the core's answer to a resume (err, from openResumeSource) against the installed Claude
// Code, as the caller has claudeVersion read (a real row: r.itsVersion or useRealClaudeVersion, the binary's own
// --version). older is whether that Claude Code is below claudeResumeLeast: the core then refuses every resume first,
// so its version refusal, exactly, is the outcome wanted, and problem says what else came (no refusal, another one).
// An unreadable version, or one at or past the least, is not older: the caller's own assertions hold (problem "").
// One helper for the GM agent rule and every real row that resumes through the core (FXREALROWS2R1).
func resumeVersionVerdict(err error) (older bool, problem string) {
	text, ok := claudeVersion()
	if !ok || !versionNumbers.MatchString(text) || claudeVersionAtLeast(text, claudeResumeLeast) {
		return false, ""
	}
	want := claudeResumeVersionRefusal().Message
	if err == nil || err.Error() != want {
		return true, fmt.Sprintf("on a Claude Code the core doesn't take: %v, want refused with « %s »", err, want)
	}
	return true, ""
}

// refusedByDesign is resumeVersionVerdict for a real row: on an older Claude Code, the exact version refusal is logged
// as the outcome wanted and the row ends there, passing (true); anything else there fails it. From the least on, or
// with a version it can't read, false: the row goes on with its own assertions.
func refusedByDesign(t *testing.T, err error) bool {
	t.Helper()
	older, problem := resumeVersionVerdict(err)
	if problem != "" {
		t.Fatal(problem)
	}
	if older {
		t.Logf("the core refused this resume by design on this Claude Code, as it does every resume below the version it takes: « %v »", err)
	}
	return older
}

// The one version verdict (FXREALROWS2R1): below the version the core takes, its exact version refusal passes, and
// another refusal or none fails; an unreadable version, or 2.1.332, is the strict branch, whatever came.
func TestTheResumeVersionVerdictWantsTheExactRefusalBelowTheLeast(t *testing.T) {
	isolate(t)
	resumeClaude(t, "2.1.323 (Claude Code)")
	exact := errors.New(claudeResumeVersionRefusal().Message)
	other := errors.New("That isn't a Claude Code conversation's id.")
	for _, row := range []struct {
		name    string
		version string
		err     error
		older   bool
		fails   bool
	}{
		{"older, its exact refusal", "2.1.323 (Claude Code)", exact, true, false},
		{"older, another refusal", "2.1.323 (Claude Code)", other, true, true},
		{"older, no refusal", "2.1.323 (Claude Code)", nil, true, true},
		{"an unreadable version", "Claude Code", exact, false, false},
		{"no version at all", "", nil, false, false},
		{"the least itself", "2.1.332 (Claude Code)", other, false, false},
	} {
		resumeClaude(t, row.version)
		older, problem := resumeVersionVerdict(row.err)
		if older != row.older || (problem != "") != row.fails {
			t.Errorf("%s: older %v, problem %q", row.name, older, problem)
		}
	}
}

// The GM agent rule's outcome follows the installed Claude Code (FXREALROWS2): below the version the core takes, its
// version refusal, exactly, for the GM and another hire; any other refusal there fails, and from that version on the
// agent rule holds as before.
func TestTheGMAgentRuleWantsTheVersionRefusalOnAnOlderClaudeCode(t *testing.T) {
	r := newResumeRig(t)
	r.write(r.row(map[string]any{"type": "user", "cwd": r.folder, "version": "2.1.332", "message": map[string]any{"role": "user", "content": gmFirstMessage(r.folder)}}) +
		r.row(map[string]any{"type": "assistant", "cwd": r.folder, "version": "2.1.332", "message": map[string]any{"role": "assistant",
			"content": []any{map[string]any{"type": "text", "text": "I'm your General Manager."}}}}) +
		r.row(map[string]any{"type": "agent-setting", "agentSetting": gmAgentSetting}))
	resumeClaude(t, "2.1.323 (Claude Code)")
	if problems := gmAgentRuleProblems(r.account, r.folder, resumeTestID); len(problems) > 0 {
		t.Errorf("on 2.1.323, the version refusal for both: %q", problems)
	}
	if problems := gmAgentRuleProblems(r.account, r.folder, "not-an-id"); len(problems) != 2 || !strings.Contains(problems[0], "want refused with « Update Claude Code to 2.1.332 or later") {
		t.Errorf("on 2.1.323, another refusal must fail for both: %q", problems)
	}
	resumeClaude(t, "2.1.332 (Claude Code)")
	if problems := gmAgentRuleProblems(r.account, r.folder, resumeTestID); len(problems) > 0 {
		t.Errorf("on 2.1.332: %q", problems)
	}
	r.write(r.Text + r.row(map[string]any{"type": "agent-setting", "agentSetting": "planted"}))
	if problems := gmAgentRuleProblems(r.account, r.folder, resumeTestID); len(problems) != 1 || !strings.Contains(problems[0], "for the GM") {
		t.Errorf("on 2.1.332, another agent's row is refused for the GM and that fails the rule: %q", problems)
	}
}

// A hired GM's own conversation, as 2.1.332 writes one for the GM's start (--agent=smolcorp-gm:general-manager:
// agent-setting holds the agent's type, read from the program), passes the GM agent rule; the Studio row
// TestRealClaudeCodeHiredGMsConversationPassesTheGMAgentRule proves the same on a real one.
func TestAHiredGMsOwnConversationPassesTheGMAgentRule(t *testing.T) {
	r := newResumeRig(t)
	r.write(r.row(map[string]any{"type": "user", "cwd": r.folder, "version": "2.1.332", "message": map[string]any{"role": "user", "content": gmFirstMessage(r.folder)}}) +
		r.row(map[string]any{"type": "assistant", "cwd": r.folder, "version": "2.1.332", "message": map[string]any{"role": "assistant",
			"content": []any{map[string]any{"type": "text", "text": "I'm your General Manager."}}}}) +
		r.row(map[string]any{"type": "agent-setting", "agentSetting": gmAgentSetting}))
	theGMAgentRule(t, r.account, r.folder, resumeTestID)
}

// Every rule of the check, each refusing with nothing open and nothing copied, and the controls it lets through.
func TestAConversationIsRefusedByEachRuleOfItsCheck(t *testing.T) {
	r := newResumeRig(t)
	good := r.Text
	callID := "toolu_01Held0001"
	call := r.row(map[string]any{"type": "assistant", "cwd": r.folder, "message": map[string]any{"role": "assistant",
		"content": []any{map[string]any{"type": "tool_use", "id": callID, "name": "Bash", "input": map[string]any{"command": "touch x"}}}}})
	answer := r.row(map[string]any{"type": "user", "cwd": r.folder, "message": map[string]any{"role": "user",
		"content": []any{map[string]any{"type": "tool_result", "tool_use_id": callID, "content": "done"}}}})
	held := r.row(map[string]any{"type": "attachment", "attachment": map[string]any{"type": "hook_deferred_tool", "toolUseID": callID,
		"toolName": "Bash", "toolInput": map[string]any{"command": "touch x"}, "hookName": "PreToolUse:Bash", "hookEvent": "PreToolUse", "permissionMode": "auto"}})
	heldByScript := r.row(map[string]any{"type": "attachment", "attachment": map[string]any{"type": "hook_deferred_tool", "toolUseID": "toolu_other",
		"script": map[string]any{"toolUseID": callID}}})
	flow := r.row(map[string]any{"type": "data-flow-records", "records": []any{map[string]any{"tool_use_id": callID}}})
	padding := r.row(map[string]any{"type": "user", "cwd": r.folder, "message": map[string]any{"role": "user", "content": strings.Repeat("x", resumeHeldTail)}})
	// Rows spelled with JSON escapes, as JSON.parse reads them the same: the check must read each line's fields, never
	// look for the plain spelling first (RT126GMRES-R1A N3).
	escapedAgent := strings.Replace(r.row(map[string]any{"type": "agent-setting", "agentSetting": "reviewer"}), `"agent-setting"`, `"agent\u002dsetting"`, 1)
	escapedHeld := strings.ReplaceAll(strings.Replace(held, `"hook_deferred_tool"`, `"hook\u005fdeferred\u005ftool"`, 1), `"attachment"`, `"\u0061ttachment"`)
	escapedCall := strings.Replace(call, `"tool_use"`, `"tool\u005fuse"`, 1)
	deep := strings.Repeat(`{"a":`, 10_001) + "1" + strings.Repeat("}", 10_001) + "\n" // nested deeper than Go reads; JavaScript may read it
	long := r.row(map[string]any{"type": "user", "cwd": r.folder, "message": map[string]any{"role": "user", "content": strings.Repeat("y", len(good))}})
	for _, c := range []struct {
		name   string
		text   string // the transcript; "" keeps the fixture
		ask    func(*resumeAsk)
		before func()
		want   string // "" lets it through
	}{
		{name: "control: the fixture", want: ""},
		{name: "an id that isn't one", ask: func(a *resumeAsk) { a.ID = "../" + resumeTestID }, want: "isn't a Claude Code conversation's id"},
		{name: "a path for an id", ask: func(a *resumeAsk) { a.ID = r.transcript }, want: "isn't a Claude Code conversation's id"},
		{name: "not on a Mac", before: func() { resumeOnThisSystem = false }, want: "only on a Mac"},
		{name: "an older Claude Code", before: func() { claudeVersion = func() (string, bool) { return "2.1.331 (Claude Code)", true } }, want: "Update Claude Code to 2.1.332"},
		{name: "a Claude Code nobody checked", before: func() { claudeVersion = func() (string, bool) { return "2.2.0 (Claude Code)", true } }, want: "hasn't checked keeping a conversation with Claude Code 2.2.0"},
		{name: "control: a later 2.1", before: func() { claudeVersion = func() (string, bool) { return "2.1.340 (Claude Code)", true } }, want: ""},
		{name: "no Claude Code version", before: func() { claudeVersion = func() (string, bool) { return "", false } }, want: "couldn't tell which Claude Code"},
		{name: "in the core's records", ask: func(a *resumeAsk) {
			a.Records = func(string) string { return "That conversation is a Smolcorp desk's, not yours." }
		}, want: "a Smolcorp desk's"},
		{name: "another folder", ask: func(a *resumeAsk) { a.Folder = filepath.Join(r.folder, "sub") }, want: "found no conversation"},
		{name: "a folder too long", ask: func(a *resumeAsk) { a.Folder = "/" + strings.Repeat("x", 220) }, want: "too long"},
		{name: "another account", ask: func(a *resumeAsk) { a.Account = filepath.Join(homeDir, "accounts", "work") }, want: "found no conversation"},
		{name: "dated ahead", before: func() {
			future := time.Now().Add(time.Hour)
			_ = os.Chtimes(r.transcript, future, future)
		}, want: "dated ahead"},
		{name: "too big", before: func() { resumeTranscriptMost = int64(len(good)) - 1 }, want: "too big"},
		{name: "its first folder another", text: strings.Replace(good, `"cwd":"`+r.folder+`"`, `"cwd":"`+homeDir+`"`, 1), want: "you had in"},
		{name: "no folder in its start", text: strings.ReplaceAll(good, `"cwd":"`+r.folder+`",`, ""), want: "you had in"},
		{name: "another session's id in its start", text: strings.Replace(good, `"sessionId":"`+resumeTestID+`"`, `"sessionId":"0f0f0f0f-0f0f-4f0f-8f0f-0f0f0f0f0f0f"`, 1), want: "names another conversation"},
		{name: "a session's id that isn't text", text: strings.Replace(good, `"sessionId":"`+resumeTestID+`"`, `"sessionId":7`, 1), want: "names another conversation"},
		{name: "an agent of its own, for a hire", text: good + r.row(map[string]any{"type": "agent-setting", "agentSetting": "reviewer"}), want: "agent of its own"},
		{name: "the GM's agent, for a hire", text: good + r.row(map[string]any{"type": "agent-setting", "agentSetting": gmAgentSetting}), want: "agent of its own"},
		{name: "control: the GM's agent, for the GM", text: good + r.row(map[string]any{"type": "agent-setting", "agentSetting": gmAgentSetting}) +
			r.row(map[string]any{"type": "agent-name", "agentName": gmAgentSetting}), ask: func(a *resumeAsk) { a.GM = true }, want: ""},
		{name: "another agent, for the GM", text: good + r.row(map[string]any{"type": "agent-setting", "agentSetting": "smolcorp-gm:other"}), ask: func(a *resumeAsk) { a.GM = true }, want: "agent of its own"},
		{name: "an agent's name", text: good + r.row(map[string]any{"type": "agent-name", "agentName": "Ada"}), want: "agent of its own"},
		{name: "an agent row spelled with an escape", text: good + escapedAgent, want: "agent of its own"},
		{name: "a held call spelled with escapes", text: good + call + answer + escapedHeld, want: "middle of a tool call"},
		{name: "a call with no answer spelled with an escape", text: good + escapedCall, want: "middle of a tool call"},
		{name: "an agent row behind a field of another case", text: good + strings.Replace(r.row(map[string]any{"type": "agent-setting", "agentSetting": "reviewer"}), `"agent-setting"}`, `"agent-setting","Type":"user"}`, 1), want: "agent of its own"},
		{name: "an agent row past its first MiB", text: good + padding + r.row(map[string]any{"type": "agent-setting", "agentSetting": "reviewer"}), want: "agent of its own"},
		{name: "a call held when it ended", text: good + call + answer + held, want: "middle of a tool call"},
		{name: "a call held by its script's id", text: good + call + answer + heldByScript, want: "middle of a tool call"},
		{name: "control: a held call answered after", text: good + call + held + answer, want: ""},
		{name: "a held call named only by a data-flow row", text: good + call + answer + held + flow, want: "middle of a tool call"},
		{name: "a call with no answer", text: good + call, want: "middle of a tool call"},
		{name: "control: an answered call", text: good + call + answer, want: ""},
		{name: "control: a call with no answer before its last MiB", text: good + call + padding, want: ""},
		{name: "control: a line it can't read", text: good + "not json\n", want: ""},
		{name: "a row too deep to read", text: good + deep, want: "couldn't read a line"},
		{name: "a row torn in its middle", text: good + `{"type":"agent-setting","agentSet` + "\n" + answer, want: "couldn't read a line"},
		{name: "a line past its cap", before: func() { resumeLineMost = int64(len(good)) }, text: good + long, want: "line too long"},
		{name: "control: a last line past its cap, still being written", before: func() { resumeLineMost = int64(len(good)) }, text: good + strings.TrimSuffix(long, "\n"), want: ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			version, cap, onMac, line := claudeVersion, resumeTranscriptMost, resumeOnThisSystem, resumeLineMost
			defer func() {
				claudeVersion, resumeTranscriptMost, resumeOnThisSystem, resumeLineMost = version, cap, onMac, line
			}()
			text := good
			if c.text != "" {
				text = c.text
			}
			r.write(text)
			if c.before != nil {
				c.before()
			}
			a := r.ask()
			if c.ask != nil {
				c.ask(&a)
			}
			source, err := r.open(a)
			switch {
			case c.want == "" && err != nil:
				t.Errorf("refused: %v", err)
			case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
				t.Errorf("err = %v, want %q", err, c.want)
			case c.want != "" && source != nil:
				t.Error("a refusal left its source")
			}
			if _, refused := err.(*hireRefusal); err != nil && !refused {
				t.Errorf("not a hire's refusal: %T %v", err, err)
			}
		})
	}
}

// The source itself: a link, a second name, a FIFO or a folder at its name is refused, and a FIFO never holds it.
func TestAConversationThatIsntAPlainFileIsRefusedAtOnce(t *testing.T) {
	r := newResumeRig(t)
	elsewhere := filepath.Join(homeDir, "elsewhere.jsonl")
	if err := os.WriteFile(elsewhere, []byte(r.Text), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		make func()
	}{
		{"a link", func() { must(t, os.Symlink(elsewhere, r.transcript)) }},
		{"a second name", func() { must(t, os.Link(elsewhere, r.transcript)) }},
		{"a FIFO", func() { fifoAt(t, r.transcript) }},
		{"a folder", func() { must(t, os.Mkdir(r.transcript, 0o700)) }},
		{"its project folder a link", func() {
			project := filepath.Dir(r.transcript)
			must(t, os.Rename(project, project+".real"))
			must(t, os.Symlink(project+".real", project))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_ = os.RemoveAll(filepath.Dir(r.transcript))
			_ = os.RemoveAll(filepath.Dir(r.transcript) + ".real")
			r.write(r.Text)
			_ = os.Remove(r.transcript)
			c.make()
			if _, err := r.open(r.ask()); err == nil || !strings.Contains(err.Error(), "isn't a plain file") {
				t.Errorf("err = %v", err)
			}
		})
	}
}

// Its tool outputs: a folder, a link, a FIFO or a device among them refuses the copy, without waiting; so do more
// outputs or more bytes than the caps. Nothing is copied that the reader didn't open.
func TestAConversationsToolOutputsAreCopiedOnlyAsPlainFiles(t *testing.T) {
	r := newResumeRig(t)
	results := filepath.Join(filepath.Dir(r.transcript), resumeTestID, "tool-results")
	secret := filepath.Join(homeDir, "secret.txt")
	must(t, os.WriteFile(secret, []byte("not the conversation's"), 0o600))
	for _, c := range []struct {
		name   string
		make   func()
		before func()
		want   bool // copied
	}{
		{name: "control: plain files", want: true},
		{name: "control: none at all", make: func() { must(t, os.RemoveAll(filepath.Dir(results))) }, want: true},
		{name: "a link", make: func() { must(t, os.Symlink(secret, filepath.Join(results, "toolu_link.txt"))) }},
		{name: "a second name", make: func() { must(t, os.Link(secret, filepath.Join(results, "toolu_hard.txt"))) }},
		{name: "a FIFO", make: func() { fifoAt(t, filepath.Join(results, "toolu_fifo.txt")) }},
		{name: "a folder", make: func() { must(t, os.Mkdir(filepath.Join(results, "deeper"), 0o700)) }},
		{name: "the folder a link", make: func() {
			must(t, os.Rename(results, results+".real"))
			must(t, os.Symlink(results+".real", results))
		}},
		{name: "its id's folder a link", make: func() {
			id := filepath.Dir(results)
			must(t, os.Rename(id, id+".real"))
			must(t, os.Symlink(id+".real", id))
		}},
		{name: "too many", before: func() { resumeToolResultsMost = 1 }},
		{name: "too many bytes", before: func() { resumeToolResultsBytesMost = 20 }},
	} {
		t.Run(c.name, func(t *testing.T) {
			most, bytesMost := resumeToolResultsMost, resumeToolResultsBytesMost
			defer func() { resumeToolResultsMost, resumeToolResultsBytesMost = most, bytesMost }()
			id := filepath.Dir(results)
			for _, gone := range []string{id, id + ".real", results + ".real"} {
				_ = os.RemoveAll(gone)
			}
			for name, text := range map[string]string{"toolu_01StandIn0001.txt": "checkout.js\nrounding.js\n", "b2c3.txt": "more\n"} {
				r.put(filepath.Join(resumeTestID, "tool-results", name), text)
			}
			if c.make != nil {
				c.make()
			}
			if c.before != nil {
				c.before()
			}
			source, err := r.open(r.ask())
			if err != nil {
				t.Fatal(err)
			}
			desk := filepath.Join(t.TempDir(), "claude")
			must(t, os.Mkdir(desk, 0o700))
			returnsAtOnce(t, "the copy", func() { err = source.copyInto(desk, r.folder) })
			if (err == nil) != c.want {
				t.Fatalf("err = %v, want copied %v", err, c.want)
			}
			copied, _ := os.ReadDir(filepath.Join(desk, "projects", claudeProjectName(r.folder), resumeTestID, "tool-results"))
			for _, entry := range copied {
				if data, _ := os.ReadFile(filepath.Join(desk, "projects", claudeProjectName(r.folder), resumeTestID, "tool-results", entry.Name())); bytes.Contains(data, []byte("not the conversation's")) {
					t.Errorf("%s copied what a link or a second name leads to", entry.Name())
				}
			}
		})
	}
}

func resumeMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// The start words: `--resume <id> --fork-session`, then the first message after `--`, and the held-call switch off,
// for a resumed start alone. Hand back's resume is as it was, with the switch. A path or a fork with no resume is
// never a start.
func TestAResumedStartForksWithItsMessageAndNoHeldCall(t *testing.T) {
	isolate(t)
	role := Role{ID: "developer", Name: "Developer", Agent: "claude", Model: "sonnet", Effort: "high"}
	plan, err := hireStart{Role: role, Resume: resumeTestID, Fork: true, Message: "-Smolcorp started you again", DefaultAccount: true}.plan()
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--model=sonnet", "--effort=high", "--resume", resumeTestID, "--fork-session", "--", "-Smolcorp started you again"}
	if strings.Join(plan.Words, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("words %q, want %q", plan.Words, want)
	}
	if !containsChange(plan.Changes, envChange{Name: deferredToolResumeOff, Value: "1"}) {
		t.Errorf("no %s=1 in %+v", deferredToolResumeOff, plan.Changes)
	}
	handBack, err := hireStart{Role: role, Resume: resumeTestID, DefaultAccount: true}.plan()
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(handBack.Words, " "); got != "--model=sonnet --effort=high --resume "+resumeTestID {
		t.Errorf("Hand back's words: %s", got)
	}
	fresh, err := hireStart{Role: role, Message: "go", DefaultAccount: true}.plan()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(fresh.Words, " "), "--resume") || strings.Contains(strings.Join(fresh.Words, " "), "--fork-session") ||
		containsChange(fresh.Changes, envChange{Name: deferredToolResumeOff, Value: "1"}) {
		t.Errorf("a fresh start resumes: %q %+v", fresh.Words, fresh.Changes)
	}
	for _, bad := range []hireStart{
		{Role: role, Resume: "/Users/ada/.claude/projects/-x/" + resumeTestID + ".jsonl", Fork: true, DefaultAccount: true},
		{Role: role, Resume: "--dangerously-skip-permissions", DefaultAccount: true},
		{Role: role, Fork: true, Message: "go", DefaultAccount: true},
	} {
		if plan, err := bad.plan(); err == nil {
			t.Errorf("%+v planned: %q", bad, plan.Words)
		}
	}
}

func containsChange(changes []envChange, want envChange) bool {
	for _, c := range changes {
		if c == want {
			return true
		}
	}
	return false
}

// resumeEngineRig is an engine rig whose hire works in place in the conversation's folder (not a repo).
func resumeEngineRig(t *testing.T) (*engineRig, *resumeRig) {
	t.Helper()
	e := newEngineRig(t)
	resumeOnMac(t)
	resumeClaude(t, "2.1.332 (Claude Code)")
	folder := filepath.Join(homeDir, "notes")
	must(t, os.MkdirAll(folder, 0o700))
	folder, _ = filepath.EvalSymlinks(folder)
	r := &resumeRig{t: t, account: filepath.Join(homeDir, ".claude"), folder: folder}
	r.transcript = filepath.Join(r.account, "projects", claudeProjectName(folder), resumeTestID+".jsonl")
	r.write(resumeFixture(t, folder, resumeTestID))
	r.put(filepath.Join(resumeTestID, "tool-results", "toolu_01StandIn0001.txt"), "checkout.js\n")
	return e, r
}

// An engine hire keeping a conversation: the copy in its own Claude folder, where Claude Code looks from its start
// folder, its start words resuming it forked with its first message opened by the resume's words, and the account's
// file as it was. The GM's own agent rows go through for the GM.
func TestAnEngineHireKeepingAConversationStartsFromItsCopy(t *testing.T) {
	for _, roleID := range []string{"janitor", gmRole} {
		t.Run(roleID, func(t *testing.T) {
			e, r := resumeEngineRig(t)
			macDeskLinks(t)
			deskAccount(t, "")
			if roleID == gmRole {
				r.write(r.Text + r.row(map[string]any{"type": "agent-setting", "agentSetting": gmAgentSetting}))
			}
			before := r.sum()
			a := r.ask()
			a.GM = roleID == gmRole
			source, err := r.open(a)
			if err != nil {
				t.Fatal(err)
			}
			request := e.request(roleID)
			request.Folder, request.NoWorktree, request.Resume = r.folder, true, source
			var typed string
			request.StartTyped = func(message string) { typed = message }
			hire, err := runManagedHire(request, e.o)
			if err != nil {
				t.Fatal(err)
			}
			if source.file != nil {
				t.Error("the engine kept the conversation open")
			}
			copied, err := os.ReadFile(filepath.Join(deskClaudeFolder(supportDir, hire.ID), "projects", claudeProjectName(r.folder), resumeTestID+".jsonl"))
			if err != nil || string(copied) != deskCopyOf(r.Text) {
				t.Errorf("the copy: %v\n%s", err, copied)
			}
			if _, err := os.Lstat(filepath.Join(deskClaudeFolder(supportDir, hire.ID), "projects", claudeProjectName(r.folder), resumeTestID, "tool-results", "toolu_01StandIn0001.txt")); err != nil {
				t.Errorf("its tool output: %v", err)
			}
			script := e.script(hire)
			opening := "Smolcorp started you again as " + request.Role.Name + ", in " + r.folder + "; your earlier conversation is above."
			if !strings.Contains(script, "'--resume' '"+resumeTestID+"' '--fork-session' '--' '"+opening+"\n\n") ||
				!strings.Contains(script, "export "+deferredToolResumeOff+"='1'\n") {
				t.Errorf("the start:\n%s", script)
			}
			if !strings.HasPrefix(typed, opening) {
				t.Errorf("its start message as typed: %q", typed)
			}
			if r.sum() != before {
				t.Error("the account's transcript changed")
			}
		})
	}
}

// Refused before anything is made, or with what was made taken away: a hire in a worktree of a folder the conversation
// wasn't had in, a conversation checked for another folder or another role, a hire on the API key, an agent that isn't Claude Code,
// and the launcher's. Each lets the conversation go.
func TestAnEngineHireThatCantKeepAConversationLeavesNothing(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(e *engineRig, r *resumeRig, request *engineRequest)
		want   string
	}{
		{"a worktree of another folder", func(e *engineRig, _ *resumeRig, request *engineRequest) {
			request.Folder, request.NoWorktree = e.repo, false
		}, "you had in"},
		{"another folder", func(e *engineRig, r *resumeRig, request *engineRequest) {
			other := filepath.Join(homeDir, "other")
			must(t, os.MkdirAll(other, 0o700))
			request.Folder = other
		}, "you had in"},
		{"checked for the GM", func(_ *engineRig, _ *resumeRig, request *engineRequest) { request.Resume.GM = true }, "another role"},
		{"on the API key", func(_ *engineRig, _ *resumeRig, request *engineRequest) { request.APIKey = true }, "API key"},
		{"not Claude Code", func(_ *engineRig, _ *resumeRig, request *engineRequest) { request.Role.Agent = string(Codex) }, "Only a Claude Code hire"},
		{"its copy refused", func(_ *engineRig, r *resumeRig, _ *engineRequest) {
			fifoAt(t, filepath.Join(filepath.Dir(r.transcript), resumeTestID, "tool-results", "toolu_fifo.txt"))
		}, "tool outputs"},
	} {
		t.Run(c.name, func(t *testing.T) {
			e, r := resumeEngineRig(t)
			macDeskLinks(t)
			deskAccount(t, "")
			source, err := r.open(r.ask())
			if err != nil {
				t.Fatal(err)
			}
			request := e.request("janitor")
			request.Folder, request.NoWorktree, request.Resume = r.folder, true, source
			c.change(e, r, &request)
			var hireErr error
			returnsAtOnce(t, "the hire", func() { _, hireErr = runManagedHire(request, e.o) })
			if hireErr == nil || !strings.Contains(hireErr.Error(), c.want) {
				t.Fatalf("err = %v, want %q", hireErr, c.want)
			}
			if source.file != nil {
				t.Error("the conversation was kept open")
			}
			if e.tmux.ran("new-session") || len(registered(t)) != 0 {
				t.Errorf("a refused hire started or stayed: tmux %q, registry %+v", e.tmux.asked, registered(t))
			}
			if left, _ := os.ReadDir(filepath.Join(supportDir, "hires")); len(left) != 0 {
				t.Errorf("the hires folder holds %v", left)
			}
		})
	}
	t.Run("the launcher", func(t *testing.T) {
		_, r := resumeEngineRig(t)
		source, err := r.open(r.ask())
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := runLauncherHire(engineRequest{Role: Role{ID: "janitor", Agent: "claude"}, Folder: r.folder, Resume: source}, launcherEngineOptions{}); err == nil ||
			!strings.Contains(err.Error(), "launcher can't keep a conversation") {
			t.Errorf("err = %v", err)
		}
		if source.file != nil {
			t.Error("the conversation was kept open")
		}
	})
}

// The core's records, never the text: the GM started by hand's conversation, one a desk reported (live or dropped),
// one a hire's row names (Take over's session or its copy, a fired hire's too), and one still open.
func TestTheCoresRecordsKeepADesksConversationOut(t *testing.T) {
	d := newTestDeck(t)
	other := "0f0f0f0f-0f0f-4f0f-8f0f-0f0f0f0f0f0f"
	fired := Hire{ID: "f1", Role: "developer", State: "fired", T3Session: "11111111-1111-4111-8111-111111111111"}
	copied := Hire{ID: "f2", Role: "developer", State: "working", T3Transcript: "/Users/ada/.claude/projects/-x/22222222-2222-4222-8222-222222222222.jsonl"}
	must(t, updateRegistry(func(f *registryFile) { f.hires = append(f.hires, fired, copied) }))
	d.mu.Lock()
	defer d.mu.Unlock()
	d.sessions.byID["33333333-3333-4333-8333-333333333333"] = &Session{ID: "33333333-3333-4333-8333-333333333333", reportedBy: "h1"}
	d.sessions.dropped["44444444-4444-4444-8444-444444444444"] = droppedSession{session: &Session{ID: "44444444-4444-4444-8444-444444444444", reportedBy: "h1"}}
	d.sessions.byID["55555555-5555-4555-8555-555555555555"] = &Session{ID: "55555555-5555-4555-8555-555555555555", Folder: "/Users/ada/api"}
	d.gmHand.remembered = "66666666-6666-4666-8666-666666666666"
	for id, want := range map[string]string{
		"11111111-1111-4111-8111-111111111111": "a Smolcorp desk's",
		"22222222-2222-4222-8222-222222222222": "a Smolcorp desk's",
		"33333333-3333-4333-8333-333333333333": "a Smolcorp desk's",
		"44444444-4444-4444-8444-444444444444": "a Smolcorp desk's",
		"55555555-5555-4555-8555-555555555555": "still open (in /Users/ada/api)",
		"66666666-6666-4666-8666-666666666666": "started by hand's",
		other:                                  "",
	} {
		if got := d.resumeRecordsRefusal(id); want == "" && got != "" || !strings.Contains(got, want) {
			t.Errorf("%s: %q, want %q", id, got, want)
		}
	}
}
