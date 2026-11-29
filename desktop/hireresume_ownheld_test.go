//go:build !windows

package desktop

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Bring back and Hand back go on from a desk's own session, which the core checks as its own (resumeAsk.Own). No call
// held when that session ended runs again on any Claude Code (FXREALROWS): one older than the one Smolcorp read may
// not honour CLAUDE_CODE_DISABLE_DEFERRED_TOOL_RESUME (2.1.326 has no such switch, and the Studio saw 2.1.323 run a
// held call with it set), so both paths ask the version as an owner's pick does, and a call held by its marker
// (hook_deferred_tool) is refused in a desk's own session whatever the version. A call with no answer at its end and no
// marker is let through for a desk (one stopped mid-call): Claude Code runs again only a held one.

// heldRow is a 2.1.332-shaped hook_deferred_tool row holding call id, its id where Claude Code reads it first (the
// script's) when script.
func heldRow(session, id string, script bool) string {
	attachment := map[string]any{"type": "hook_deferred_tool", "toolUseID": id, "toolName": "Bash",
		"toolInput": map[string]any{"command": "touch held"}, "hookName": "PreToolUse:Bash", "hookEvent": "PreToolUse", "permissionMode": "default"}
	if script {
		attachment["toolUseID"] = ""
		attachment["script"] = map[string]any{"toolUseID": id, "input": "{}", "output": ""}
	}
	return realRowFor(session, map[string]any{"type": "attachment", "attachment": attachment})
}

// heldCall is a Bash call id in session, with no answer after it.
func heldCall(session, id string) string {
	return realRowFor(session, map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{
		map[string]any{"type": "tool_use", "id": id, "name": "Bash", "input": map[string]any{"command": "touch held"}}}}})
}

// heldAnswer is the result of call id in session.
func heldAnswer(session, id string) string {
	return realRowFor(session, map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
		map[string]any{"type": "tool_result", "tool_use_id": id, "content": "ok"}}}})
}

// A desk's own session is checked on the installed Claude Code as an owner's pick is, and a call held by its marker
// refuses it, whatever the version, with its own words; the owner's pick keeps the mid-call words. The controls: a held
// call answered later, and a call unanswered at the end with no marker, go on for a desk.
func TestADesksOwnSessionGoesOnOnlyOnAClaudeCodeThatKeepsItsHeldCall(t *testing.T) {
	r := newResumeRig(t)
	base := r.Text
	own := r.ask()
	own.Own = true
	for version, want := range map[string]string{
		"2.1.331 (Claude Code)": "Update Claude Code to 2.1.332 or later to keep a conversation",
		"2.1.323 (Claude Code)": "Update Claude Code to 2.1.332 or later to keep a conversation",
		"":                      "Smolcorp couldn't tell which Claude Code is installed",
		"2.2.0 (Claude Code)":   "Smolcorp hasn't checked keeping a conversation with Claude Code 2.2.0",
	} {
		resumeClaude(t, version)
		if _, err := r.open(own); err == nil || !strings.HasPrefix(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", version, err, want)
		}
	}
	resumeClaude(t, "2.1.332 (Claude Code)")
	if _, err := r.open(own); err != nil {
		t.Fatalf("control, on 2.1.332: %v", err)
	}
	for name, c := range map[string]struct {
		rows      string
		desk, you string // "" for none
	}{
		"held":                            {heldCall(resumeTestID, "toolu_H1") + heldRow(resumeTestID, "toolu_H1", false), resumeOwnHeld, resumeMidCall},
		"held, its id the script's":       {heldCall(resumeTestID, "toolu_H2") + heldRow(resumeTestID, "toolu_H2", true), resumeOwnHeld, resumeMidCall},
		"held, its marker alone":          {heldRow(resumeTestID, "toolu_H3", false), resumeOwnHeld, resumeMidCall},
		"control: held, then answered":    {heldCall(resumeTestID, "toolu_H4") + heldRow(resumeTestID, "toolu_H4", false) + heldAnswer(resumeTestID, "toolu_H4"), "", ""},
		"control: unanswered, no marker":  {heldCall(resumeTestID, "toolu_H5"), "", resumeMidCall},
		"control: nothing held or called": {"", "", ""},
	} {
		r.write(base + c.rows)
		for _, ask := range []struct {
			a    resumeAsk
			want string
		}{{own, c.desk}, {r.ask(), c.you}} {
			_, err := r.open(ask.a)
			if got := ""; err != nil {
				got = err.Error()
				if got != ask.want {
					t.Errorf("%s, own %v: err = %q, want %q", name, ask.a.Own, got, ask.want)
				}
			} else if ask.want != "" {
				t.Errorf("%s, own %v: went on, want %q", name, ask.a.Own, ask.want)
			}
		}
	}
}

// Bring back on an older Claude Code, or on a session that stopped on a held call, is refused before anything starts,
// with the words and how to start fresh for that desk; its session is left as it was.
func TestBringBackOnAnOlderClaudeCodeOrAHeldCallIsRefused(t *testing.T) {
	b := newBringBackRig(t)
	kept := keptAsItWas(t, b.transcript)
	const fresh = " To start fresh, fire General Manager and hire your General Manager again."
	resumeClaude(t, "2.1.323 (Claude Code)")
	noteBringBack("", "", false)
	t.Cleanup(func() { noteBringBack("", "", false) })
	status, answer := b.d.bringBackGM(b.gm.ID)
	if said, _ := answer.(string); status != http.StatusConflict || said != "Update Claude Code to 2.1.332 or later to keep a conversation, or start fresh."+fresh {
		t.Errorf("an older Claude Code: %d %v", status, answer)
	}
	if b.started() || b.held() {
		t.Error("an older Claude Code: a desk was started, or the GM is still held")
	}
	// Refused before its bring back is under way, as the other refusals are: Setup's row was never told of one.
	gmBringBacks.Lock()
	noted := gmBringBacks.id
	gmBringBacks.Unlock()
	if noted != "" {
		t.Errorf("an older Claude Code was found only once %s's bring back was under way", noted)
	}
	kept()

	resumeClaude(t, "2.1.332 (Claude Code)")
	data, err := os.ReadFile(b.transcript)
	resumeMust(t, err)
	resumeMust(t, os.WriteFile(b.transcript, append(data, heldCall(b.session, "toolu_H1")+heldRow(b.session, "toolu_H1", false)...), 0o600))
	kept = keptAsItWas(t, b.transcript)
	status, answer = b.d.bringBackGM(b.gm.ID)
	if said, _ := answer.(string); status != http.StatusConflict || said != resumeOwnHeld+fresh {
		t.Errorf("a held call: %d %v", status, answer)
	}
	if b.started() || b.held() {
		t.Error("a held call: a desk was started, or the GM is still held")
	}
	if entries, _ := os.ReadDir(filepath.Dir(b.transcript)); len(entries) != 1 {
		t.Errorf("a copy was left beside its session: %v", entries)
	}
	kept()

	// A held call the scan of its session lets through, its answer a row the copy leaves out: the check of the written
	// copy refuses it (RT126REALROWS N1), with the same words, and no copy is left.
	resumeMust(t, os.WriteFile(b.transcript, append(data, heldRow(b.session, "toolu_H2", false)+
		realRowFor(b.session, map[string]any{"type": "queue-operation", "operation": "enqueue", "tool_use_id": "toolu_H2"})...), 0o600))
	kept = keptAsItWas(t, b.transcript)
	status, answer = b.d.bringBackGM(b.gm.ID)
	if said, _ := answer.(string); status != http.StatusConflict || said != resumeOwnHeld+fresh {
		t.Errorf("a held call only the copy holds: %d %v", status, answer)
	}
	if b.started() || b.held() {
		t.Error("a held call only the copy holds: a desk was started, or the GM is still held")
	}
	if entries, _ := os.ReadDir(filepath.Dir(b.transcript)); len(entries) != 1 {
		t.Errorf("a held call only the copy holds: a copy was left beside its session: %v", entries)
	}
	kept()
}

// Hand back's resume on an older Claude Code, or on a session that stopped on a held call, starts nothing, with the
// words and how to start fresh; the control, the same desk on 2.1.332 with the call answered, goes on.
func TestHandBackOnAnOlderClaudeCodeOrAHeldCallIsRefused(t *testing.T) {
	d, r, hire := hiredForFire(t, "")
	r.tmux.up = false
	_ = os.Remove(hire.TmuxSocket)
	started := func() int {
		n := 0
		for _, asked := range r.tmux.asked {
			if asked[2] == "new-session" {
				n++
			}
		}
		return n
	}
	before := started()
	transcript := handBackSession(t, hire, heldCall(t3TakeOverSession, "toolu_H1")+heldRow(t3TakeOverSession, "toolu_H1", false))
	kept := keptAsItWas(t, transcript)
	resumeClaude(t, "2.1.323 (Claude Code)")
	if _, err := d.t3ResumeInTmux(hire, t3TakeOverSession, nil); err == nil ||
		err.Error() != "Update Claude Code to 2.1.332 or later to keep a conversation, or start fresh."+t3StartFresh {
		t.Errorf("an older Claude Code: err = %v", err)
	}
	resumeClaude(t, "2.1.332 (Claude Code)")
	if _, err := d.t3ResumeInTmux(hire, t3TakeOverSession, nil); !errors.Is(err, errT3HeldCall) || err.Error() != resumeOwnHeld+t3StartFresh {
		t.Errorf("a held call: err = %v", err)
	}
	if started() != before {
		t.Error("a desk was started")
	}
	if entries, _ := os.ReadDir(filepath.Dir(transcript)); len(entries) != 1 {
		t.Errorf("a copy was left beside its session: %v", entries)
	}
	kept()

	// A held call the scan of its session lets through, its answer a row the copy leaves out: the check of the written
	// copy refuses it (RT126REALROWS N1), with the same words, and no copy is left.
	transcript = handBackSession(t, hire, heldRow(t3TakeOverSession, "toolu_H2", false)+
		realRowFor(t3TakeOverSession, map[string]any{"type": "queue-operation", "operation": "enqueue", "tool_use_id": "toolu_H2"}))
	if _, err := d.t3ResumeInTmux(hire, t3TakeOverSession, nil); !errors.Is(err, errT3HeldCall) {
		t.Errorf("a held call only the copy holds: err = %v", err)
	}
	if entries, _ := os.ReadDir(filepath.Dir(transcript)); started() != before || len(entries) != 1 {
		t.Errorf("a held call only the copy holds: %d starts, beside its session %v", started()-before, entries)
	}

	handBackSession(t, hire, heldCall(t3TakeOverSession, "toolu_H1")+heldRow(t3TakeOverSession, "toolu_H1", false)+heldAnswer(t3TakeOverSession, "toolu_H1"))
	if _, err := d.t3ResumeInTmux(hire, t3TakeOverSession, nil); err != nil || started() != before+1 {
		t.Errorf("control, its held call answered: err = %v, %d starts", err, started()-before)
	}
}

// Hand back says a held call's refusal as it is, conflict, and never to hand it back again: the same call is found
// again. Any other failed resume still offers a retry (TestT3HandBackThatCantResumeSaysSoAndOffersItAgain).
func TestT3HandBackOnAHeldCallSaysToStartFresh(t *testing.T) {
	k := newT3TakeOverRig(t)
	h := k.takenOver()
	k.resumed = errT3HeldCall
	_, err := t3HandBack(h, k.ways())
	refused := refusalOf(t, err)
	if refused.Status != http.StatusConflict || refused.Message != "Ada's session is free, but it wasn't resumed: "+resumeOwnHeld+t3StartFresh {
		t.Errorf("%d %q", refused.Status, refused.Message)
	}
	if k.saved.Engine != "" || k.saved.T3Session != t3TakeOverSession {
		t.Errorf("%+v", k.saved)
	}
}

// heldShapes are the ways a transcript can hold a held call that the scan of the source lets through and the copy
// still holds, as Claude Code reads the copy (RT126REALROWS N1), each after a marker holding call id, and the control
// that answers it: the line that answers it on the source is left out of the copy, or emptied in it, or Claude Code
// takes another id than the attachment's own.
func heldShapes(session, id string) map[string]struct {
	rows string
	held bool
} {
	marker := heldRow(session, id, false)
	answers := `"tool_use_id":"` + id + `"`
	return map[string]struct {
		rows string
		held bool
	}{
		"a line that isn't a row naming the call": {marker + "not a row: " + answers + "\n", true},
		"a stripped queue-operation row naming the call": {marker +
			realRowFor(session, map[string]any{"type": "queue-operation", "operation": "enqueue", "tool_use_id": id}), true},
		"an emptied session_cron_carry naming the call": {marker + realRowFor(session, map[string]any{"type": "attachment",
			"attachment": map[string]any{"type": "session_cron_carry", "tasks": []any{map[string]any{"tool_use_id": id, "prompt": "go on"}}}}), true},
		"script.toolUseID empty, a user row answering toolUseID": {realRowFor(session, map[string]any{"type": "attachment",
			"attachment": map[string]any{"type": "hook_deferred_tool", "toolUseID": id, "toolName": "Bash", "hookEvent": "PreToolUse",
				"script": map[string]any{"toolUseID": "", "input": "{}", "output": ""}}}) + heldAnswer(session, id), true},
		"control: a kept user row answering it": {marker + heldAnswer(session, id), false},
	}
}

// A held call in the copy is refused on every path, as Claude Code 2.1.332 reads the copy (fml), whatever the switch
// (RT126REALROWS N1): the scan of the source lets each shape through, so only the check of the written copy stands
// between it and a run. For a desk's own session (Bring back, Hand back: resumeOwnCopy) the call is there too, which
// a desk may leave unanswered; for the owner's pick the marker alone, as the call unanswered refuses it already.
// Each held shape is refused with its path's words and no copy left; the control goes on, its copy kept.
func TestAHeldCallInTheCopyIsRefusedOnEveryPath(t *testing.T) {
	r := newResumeRig(t)
	base := r.Text
	place := filepath.Dir(r.transcript)
	for name, c := range heldShapes(resumeTestID, "toolu_C1") {
		// A desk's own session.
		r.write(base + heldCall(resumeTestID, "toolu_C1") + c.rows)
		own := r.ask()
		own.Own = true
		if _, err := r.open(own); err != nil {
			t.Fatalf("%s: the scan of a desk's own session refused it, so this row proves nothing: %v", name, err)
		}
		before, _ := os.ReadDir(place)
		copied, err := resumeOwnCopy(r.account, r.folder, resumeTestID, false)
		after, _ := os.ReadDir(place)
		switch {
		case c.held && (err == nil || err.Error() != resumeOwnHeld || len(after) != len(before)):
			t.Errorf("%s, a desk's own: %v, %d entries beside its session, were %d", name, err, len(after), len(before))
		case !c.held && (err != nil || len(after) != len(before)+2): // the copy and its tool-results folder
			t.Errorf("%s, a desk's own: %v, %d entries beside its session, were %d", name, err, len(after), len(before))
		}
		if copied != "" {
			resumeMust(t, os.RemoveAll(filepath.Join(place, copied+".jsonl")))
			resumeMust(t, os.RemoveAll(filepath.Join(place, copied)))
		}

		// The owner's pick.
		r.write(base + c.rows)
		source, err := r.open(r.ask())
		if err != nil {
			t.Fatalf("%s: the scan of the owner's pick refused it, so this row proves nothing: %v", name, err)
		}
		desk := filepath.Join(t.TempDir(), "desk")
		resumeMust(t, os.MkdirAll(desk, 0o700))
		err = source.copyInto(desk, r.folder)
		_, kept := os.Lstat(filepath.Join(desk, "projects", claudeProjectName(r.folder), resumeTestID+".jsonl"))
		_, tools := os.Lstat(filepath.Join(desk, "projects", claudeProjectName(r.folder), resumeTestID))
		switch {
		case c.held && (err == nil || err.Error() != resumeMidCall || kept == nil || tools == nil):
			t.Errorf("%s, the owner's pick: %v, copy kept %v, tool outputs copied %v", name, err, kept == nil, tools == nil)
		case !c.held && (err != nil || kept != nil):
			t.Errorf("%s, the owner's pick: %v, copy kept %v", name, err, kept == nil)
		}
	}
}

// The copy is read as Claude Code reads it, line by line (fml, Ece): only its last MiB, the first line dropped when
// cut; the last marker; the script's id when there and not null, else the attachment's; and an answer only from a
// line that isn't a data-flow-records row. Where Claude Code would read nothing (a marker line that isn't JSON, an id
// that isn't text), it is taken as held.
func TestACopysHeldCallIsReadAsClaudeCodeReadsIt(t *testing.T) {
	marker := func(attachment string) string {
		return `{"type":"attachment","attachment":` + attachment + `,"sessionId":"s"}` + "\n"
	}
	answer := func(id string) string {
		return `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"` + id + `","content":"ok"}]}}` + "\n"
	}
	far := strings.Repeat(`{"type":"system","content":"`+strings.Repeat("x", 1000)+`"}`+"\n", 1100) // more than 1 MiB
	for name, c := range map[string]struct {
		text string
		held bool
	}{
		"no marker":                                    {answer("a"), false},
		"a marker":                                     {marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`), true},
		"a marker, answered":                           {marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`) + answer("a"), false},
		"answered before it":                           {answer("a") + marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`), true},
		"answered by a data-flow-records row":          {marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`) + `{"type":"data-flow-records","tool_use_id":"a"}` + "\n", true},
		"answered by a line that isn't JSON":           {marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`) + `{"tool_use_id":"a"` + "\n", true},
		"answered, white space around":                 {marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`) + "\u00a0 " + strings.TrimSuffix(answer("a"), "\n") + "\r\n", false},
		"the script's id first":                        {marker(`{"type":"hook_deferred_tool","toolUseID":"a","script":{"toolUseID":"b"}}`) + answer("a"), true},
		"the script's id, answered":                    {marker(`{"type":"hook_deferred_tool","toolUseID":"a","script":{"toolUseID":"b"}}`) + answer("b"), false},
		"the script's id null: its own":                {marker(`{"type":"hook_deferred_tool","toolUseID":"a","script":{"toolUseID":null}}`) + answer("a"), false},
		"a script that isn't an object":                {marker(`{"type":"hook_deferred_tool","toolUseID":"a","script":"b"}`) + answer("a"), false},
		"an id that isn't text":                        {marker(`{"type":"hook_deferred_tool","toolUseID":7}`) + `{"tool_use_id":"7"}` + "\n" + `{"tool_use_id":""}` + "\n", true},
		"no id at all":                                 {marker(`{"type":"hook_deferred_tool"}`) + `{"tool_use_id":"undefined"}` + "\n" + `{"tool_use_id":""}` + "\n", true},
		"an id with U+FFFD":                            {marker(`{"type":"hook_deferred_tool","toolUseID":"a\ud800"}`) + answer("a\uFFFD"), true},
		"the last marker is the one":                   {marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`) + marker(`{"type":"hook_deferred_tool","toolUseID":"b"}`) + answer("a"), true},
		"an escaped kind isn't found by text":          {marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`) + answer("a") + marker(`{"type":"hook_deferred\u005ftool","toolUseID":"b"}`), false},
		"an escaped kind, its word unquoted elsewhere": {marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`) + answer("a") + `{"type":"attachment","note":"a hook_deferred_tool","attachment":{"type":"hook_deferred\u005ftool","toolUseID":"b"}}` + "\n", false},
		"a marker line that isn't JSON":                {marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`) + answer("a") + `{"type":"hook_deferred_tool"` + "\n", true},
		"a marker's text in another row":               {marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`) + answer("a") + `{"type":"user","note":"hook_deferred_tool"}` + "\n" + `{"type":"system","x":"\"hook_deferred_tool\""}` + "\n", false},
		"past the last MiB":                            {marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`) + far, false},
		"its line cut at the last MiB's start":         {`{"pad":"` + strings.Repeat("x", resumeHeldTail) + `",` + strings.TrimPrefix(marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`), "{"), false},
		"control: the same line, not cut":              {`{"pad":"x",` + strings.TrimPrefix(marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`), "{"), true},
		"control: within the last MiB":                 {far + marker(`{"type":"hook_deferred_tool","toolUseID":"a"}`), true},
	} {
		path := filepath.Join(t.TempDir(), "copy.jsonl")
		resumeMust(t, os.WriteFile(path, []byte(c.text), 0o600))
		file, err := os.Open(path)
		resumeMust(t, err)
		held, err := copyHoldsHeldCall(file)
		file.Close()
		if err != nil || held != c.held {
			t.Errorf("%s: held %v, %v; want %v", name, held, err, c.held)
		}
	}
}
