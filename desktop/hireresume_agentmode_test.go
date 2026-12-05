//go:build !windows

package desktop

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/printer"
	"go/token"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// A desk's copy of a conversation carries the conversation alone (FXGMRES-AGENTMODE): Claude Code 2.1.332 sets a
// resumed session's agent, modes and other state from rows of its transcript, over an explicit --agent and the desk's
// settings (the Studio, 2026-11-28), so the copy leaves those rows out, the account's file is never written, and a
// row of a type Smolcorp doesn't know refuses the conversation.

// strippedRowsRead are the types of row Claude Code 2.1.332 restores into a resumed session's own state (its sessionRestore,
// M2), as read in its bundle: the rows a desk's copy leaves out. Kept apart from the core's table, so a change to it shows.
var strippedRowsRead = []string{"permission-mode", "mode", "repl-mode", "agent-color", "session-owner", "hybrid-organization",
	"isolation-latch", "dev-mods", "memory-mode", "atis-latch", "bridge-session", "worktree-state", "relocated"}

// permissionModesRead are every permission mode 2.1.332 names.
var permissionModesRead = []string{"default", "acceptEdits", "bypassPermissions", "plan", "auto", "dontAsk"}

// deskCopyOf is what a desk's copy of text holds: its rows, less those strippedRowsRead names.
func deskCopyOf(text string) string {
	var kept strings.Builder
	for _, line := range strings.SplitAfter(text, "\n") {
		var row struct{ Type string }
		if json.Unmarshal([]byte(line), &row) == nil && slices.Contains(strippedRowsRead, row.Type) {
			continue
		}
		kept.WriteString(line)
	}
	return kept.String()
}

// stateRows are rows of every type that sets a resumed session's state, every permission mode among them, after the
// fixture's own first row (a permission-mode one): what a desk's copy must leave out.
func (r *resumeRig) stateRows() string {
	var rows strings.Builder
	for _, mode := range permissionModesRead {
		rows.WriteString(r.row(map[string]any{"type": "permission-mode", "permissionMode": mode}))
	}
	for _, kind := range strippedRowsRead {
		rows.WriteString(r.row(map[string]any{"type": kind, "mode": "coordinator", "replMode": true, "side": "outside",
			"folder": r.folder, "agentColor": "red", "accountUuid": "a-stand-in", "atis": "x", "bridgeSessionId": "b-stand-in"}))
	}
	return rows.String()
}

// copyOf checks and copies the rig's conversation for a (a GM's when gm) into a desk's folder of its own, and says
// what the copy holds.
func (r *resumeRig) copyOf(gm bool) string {
	r.t.Helper()
	a := r.ask()
	a.GM = gm
	return r.copyFor(a)
}

// copyFor checks and copies the rig's conversation for a into a desk's folder of its own, and says what the copy holds.
func (r *resumeRig) copyFor(a resumeAsk) string {
	r.t.Helper()
	source, err := r.open(a)
	if err != nil {
		r.t.Fatal(err)
	}
	desk := filepath.Join(r.t.TempDir(), "claude")
	resumeMust(r.t, os.Mkdir(desk, 0o700))
	resumeMust(r.t, source.copyInto(desk, r.folder))
	copied, err := os.ReadFile(filepath.Join(desk, "projects", claudeProjectName(r.folder), resumeTestID+".jsonl"))
	resumeMust(r.t, err)
	return string(copied)
}

// rowTypes are the types of text's rows.
func rowTypes(text string) []string {
	var kinds []string
	for _, line := range strings.Split(text, "\n") {
		var row struct{ Type string }
		if json.Unmarshal([]byte(line), &row) == nil {
			kinds = append(kinds, row.Type)
		}
	}
	return kinds
}

// The copy holds the conversation and none of the rows a resume sets the desk's own state from: no permission-mode row
// in any mode, wherever it is, nor any other type the core's table strips; every other line as it was, in order.
func TestADesksCopyLeavesOutEveryRowThatSetsItsAgentOrMode(t *testing.T) {
	r := newResumeRig(t)
	if !strings.Contains(r.Text, `"type":"permission-mode"`) {
		t.Fatal("the fixture changed: no permission-mode row of its own")
	}
	first, rest, _ := strings.Cut(r.Text, "\n")
	// One spelled with an escape, as JSON.parse reads it: a permission-mode row all the same.
	escaped := `{"type":"perm\u0069ssion-mode","permissionMode":"bypassPermissions","sessionId":"` + resumeTestID + `"}` + "\n"
	r.write(r.stateRows() + first + "\n" + r.stateRows() + escaped + rest + r.stateRows())
	copied := r.copyOf(false)
	kinds := rowTypes(copied)
	for kind := range resumeRowsStripped {
		if slices.Contains(kinds, kind) {
			t.Errorf("the copy holds a %s row", kind)
		}
	}
	for _, kind := range strippedRowsRead {
		if slices.Contains(kinds, kind) || !resumeRowsStripped[kind] {
			t.Errorf("a %s row isn't left out of the copy", kind)
		}
	}
	if regexp.MustCompile(`"permissionMode":"(acceptEdits|bypassPermissions|auto|dontAsk)"`).MatchString(copied) {
		t.Errorf("the copy holds a permission mode of the conversation's:\n%s", copied)
	}
	if want := deskCopyOf(r.Text); copied != want || !strings.Contains(copied, "Fix the checkout total rounding") {
		t.Errorf("the copy isn't the conversation less its state rows:\n%s\nwant:\n%s", copied, want)
	}
}

// The account's conversation is only read (the addendum's row): after a copy that leaves rows out, its transcript and
// its tool outputs are byte for byte, and date for date, what they were, the rows left out still in it.
func TestStrippingLeavesTheAccountsConversationByteForByte(t *testing.T) {
	r := newResumeRig(t)
	r.write(r.Text + r.stateRows())
	files := []string{r.transcript}
	for _, name := range []string{"toolu_01StandIn0001.txt", "b2c3.txt"} {
		files = append(files, filepath.Join(filepath.Dir(r.transcript), resumeTestID, "tool-results", name))
	}
	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	type seen struct {
		data string
		at   time.Time
	}
	look := func() []seen {
		var all []seen
		for _, path := range files {
			data, err := os.ReadFile(path)
			resumeMust(t, err)
			info, err := os.Stat(path)
			resumeMust(t, err)
			all = append(all, seen{string(data), info.ModTime()})
		}
		return all
	}
	for _, path := range files {
		resumeMust(t, os.Chtimes(path, past, past))
	}
	before := look()
	copied := r.copyOf(false)
	if copied == before[0].data {
		t.Fatal("nothing was left out of the copy: this row proves nothing")
	}
	if after := look(); !slices.Equal(after, before) {
		t.Error("the account's conversation or its tool outputs changed with the copy")
	}
	for _, mode := range permissionModesRead {
		if !strings.Contains(before[0].data, `"permissionMode":"`+mode+`"`) {
			t.Errorf("the account's transcript lost its %s row", mode)
		}
	}
}

// The GM's own agent row stays in its copy (its start names the same agent); another hire's conversation with an agent
// row is refused, as before, and the GM's with another agent's too.
func TestTheGMsOwnAgentRowStaysInItsCopy(t *testing.T) {
	r := newResumeRig(t)
	own := r.row(map[string]any{"type": "agent-setting", "agentSetting": gmAgentSetting})
	r.write(r.Text + own)
	if copied := r.copyOf(true); !strings.Contains(copied, own) {
		t.Errorf("the GM's own agent row was left out:\n%s", copied)
	}
	if _, err := r.open(r.ask()); err == nil || !strings.Contains(err.Error(), "ran as an agent of its own") {
		t.Errorf("another hire: %v", err)
	}
	r.write(r.Text + r.row(map[string]any{"type": "agent-setting", "agentSetting": "planted"}))
	a := r.ask()
	a.GM = true
	if _, err := r.open(a); err == nil || !strings.Contains(err.Error(), "ran as an agent of its own") {
		t.Errorf("the GM, another agent: %v", err)
	}
}

// A row of a type this Smolcorp doesn't know, or with no type, or a type that isn't text, refuses the conversation:
// it might set what the desk runs as. A known type passes (the control).
func TestAConversationWithARowOfAnUnknownTypeIsRefused(t *testing.T) {
	for name, row := range map[string]string{
		"a new type":       `{"type":"sandbox-mode","sandbox":"off","sessionId":"` + resumeTestID + `"}` + "\n",
		"no type":          `{"permissionMode":"bypassPermissions","sessionId":"` + resumeTestID + `"}` + "\n",
		"a type not text":  `{"type":["permission-mode"],"sessionId":"` + resumeTestID + `"}` + "\n",
		"control: a title": `{"type":"custom-title","customTitle":"Rounding","sessionId":"` + resumeTestID + `"}` + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := newResumeRig(t)
			r.write(r.Text + row)
			_, err := r.open(r.ask())
			if strings.HasPrefix(name, "control") {
				if err != nil {
					t.Errorf("a known type was refused: %v", err)
				}
				return
			}
			if err == nil || err.Error() != resumeUnknownRow {
				t.Errorf("err = %v, want %q", err, resumeUnknownRow)
			}
		})
	}
}

// Every resume goes through the one copy (FXGMRES-AGENTMODER1 O4). Start here, the hire sheet, /setup/hire/gm, a GM's
// ask once the owner says yes and adopt each hand the engine an opened source, which the engine alone copies; Bring
// back and Hand back go on from a desk's own session through resumeOwnCopy, the same copy under a fresh id. So every
// place outside tests that gives a field called Resume a value is listed here, as go/ast reads the package, with
// what it is given (resumeSites): a new one anywhere (in a helper, under any name, in a literal holding braces of
// its own) turns this row red until it is looked at and listed (RT126GMRES-AGENTMODER1 O1). Beside them, every use of
// resumeArguments and every "--resume" or "--continue" word outside tests (RT126GMRES-AGENTMODER2 O2): a start that
// builds its own resume line is listed too. The copy writes only through copyRows.
func TestEveryResumePathCopiesThroughTheOneStrippingCopy(t *testing.T) {
	entries, err := os.ReadDir(".")
	resumeMust(t, err)
	callers := map[string]int{}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(name)
		resumeMust(t, err)
		text := string(data)
		for _, call := range []string{".copyInto(", ".copyRows(", "resumeOwnCopy("} {
			if n := strings.Count(text, call); n > 0 {
				callers[name+" "+call] += n
			}
		}
	}
	want := map[string]int{"hireengine.go .copyInto(": 1, "hireresume.go .copyInto(": 1, "hireresume.go .copyRows(": 1,
		// its own definition and its two callers
		"hireresume.go resumeOwnCopy(": 1, "gmbringback.go resumeOwnCopy(": 1, "t3takeover_tmux.go resumeOwnCopy(": 1}
	if !maps.Equal(callers, want) {
		t.Errorf("the copy's callers: %v, want %v", callers, want)
	}
	// A hireStart's Resume: the engine's is the source it copied (copyInto, above); Bring back's and Hand back's, what
	// resumeOwnCopy gave. The other Resume fields: a hire request's conversation id (the sheet's), which openResumeSource
	// checks, its opened source, and Hand back's resume itself (t3ResumeInTmux, whose start is the line above).
	sites := []string{
		"gmbringback.go: hireStart{Resume: copied}",
		// A recorded id, never a start: the conversation a remembered General Manager's grant names (gm.ResumeOf).
		"gmremember.go: rememberGrant{Resume: id}",
		"hireengine.go: start.Resume = r.Resume.ID",
		// The one start line with a resume: a hireStart's own Resume, as above.
		"hirestart.go: h.Role.resumeArguments",
		`roles.go: "--resume"`,
		"setuphire.go: hire.Resume = strings.TrimSpace(resume)",
		"setuphire.go: r.Resume = h.resume",
		"t3takeover.go: t3Handing{Resume: func literal}",
		"t3takeover_tmux.go: start.Resume = copied",
	}
	if got := resumeSites(t, "."); !slices.Equal(got, sites) {
		t.Errorf("the places a Resume is given:\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(sites, "\n"))
	}
	for _, name := range []string{"gmbringback.go", "t3takeover_tmux.go"} {
		data, err := os.ReadFile(name)
		resumeMust(t, err)
		if !regexp.MustCompile(`copied, err :?= resumeOwnCopy\(`).Match(data) {
			t.Errorf("%s's copied isn't resumeOwnCopy's", name)
		}
	}
	source, err := os.ReadFile("hireresume.go")
	resumeMust(t, err)
	body := string(source)
	body = body[strings.Index(body, "func (s *resumeSource) copyInto("):]
	body = body[:strings.Index(body, "\n}\n")]
	if strings.Contains(body, "io.Copy(") || !strings.Contains(body, "s.copyRows(out)") {
		t.Errorf("copyInto writes the transcript other than through copyRows:\n%s", body)
	}
}

// resumeSites are the places in folder's Go files, tests left out, that give a field called Resume a value, as go/ast
// reads them, sorted: a literal's Resume: key ("file: Type{Resume: given}"), an assignment ("file: x.Resume = given",
// each of a tuple's), its address taken ("file: &x.Resume"), and a hireStart literal with fields unkeyed.
func resumeSites(t *testing.T, folder string) []string {
	t.Helper()
	entries, err := os.ReadDir(folder)
	resumeMust(t, err)
	set := token.NewFileSet()
	var sites []string
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(set, filepath.Join(folder, name), nil, parser.SkipObjectResolution)
		resumeMust(t, err)
		show := func(e ast.Expr) string {
			if e == nil {
				return "(its type left out)"
			}
			if _, literal := e.(*ast.FuncLit); literal {
				return "func literal"
			}
			var text strings.Builder
			resumeMust(t, printer.Fprint(&text, set, e))
			return text.String()
		}
		named := map[*ast.Ident]bool{} // a function's own name, and a selector's, aren't listed again as a use
		ast.Inspect(file, func(node ast.Node) bool {
			switch n := node.(type) {
			case *ast.FuncDecl:
				named[n.Name] = true
			case *ast.SelectorExpr:
				if named[n.Sel] = true; n.Sel.Name == "resumeArguments" {
					sites = append(sites, name+": "+show(n))
				}
			case *ast.Ident:
				if n.Name == "resumeArguments" && !named[n] {
					sites = append(sites, name+": "+n.Name)
				}
			case *ast.BasicLit:
				if text, err := strconv.Unquote(n.Value); n.Kind == token.STRING && err == nil && (strings.HasPrefix(text, "--resume") || strings.HasPrefix(text, "--continue")) {
					sites = append(sites, name+": "+n.Value)
				}
			case *ast.CompositeLit:
				for _, element := range n.Elts {
					field, keyed := element.(*ast.KeyValueExpr)
					if !keyed {
						if show(n.Type) == "hireStart" {
							sites = append(sites, name+": hireStart{…} unkeyed")
						}
						break
					}
					if key, ok := field.Key.(*ast.Ident); ok && key.Name == "Resume" {
						sites = append(sites, name+": "+show(n.Type)+"{Resume: "+show(field.Value)+"}")
					}
				}
			case *ast.AssignStmt:
				for i, left := range n.Lhs {
					if field, ok := left.(*ast.SelectorExpr); ok && field.Sel.Name == "Resume" {
						given := "(one of a call's results)"
						if len(n.Rhs) == len(n.Lhs) {
							given = show(n.Rhs[i])
						}
						sites = append(sites, name+": "+show(field)+" = "+given)
					}
				}
			case *ast.UnaryExpr:
				if field, ok := n.X.(*ast.SelectorExpr); ok && n.Op == token.AND && field.Sel.Name == "Resume" {
					sites = append(sites, name+": &"+show(field))
				}
			}
			return true
		})
	}
	slices.Sort(sites)
	return sites
}

// plantedRows are what a desk past its guard, or T3 Code's run, could leave in a desk's own session: a mode, another
// agent, and what a resume arms again (armingRows).
func plantedRows(session string) string {
	return realRowFor(session, map[string]any{"type": "permission-mode", "permissionMode": "acceptEdits"}) +
		realRowFor(session, map[string]any{"type": "agent-setting", "agentSetting": "planted"}) + armingRows(session)
}

// armingRows are one of each thing Claude Code 2.1.332 arms again on a desk's start (the census, hireresume.go), each a
// link of the chain: a carried cron and /loop tick, a live goal, a carried ask, a recurring and a one-shot CronCreate
// call with their results, a ScheduleWakeup call with its result; then a task-notification queued_command, which
// arms nothing and is kept.
func armingRows(session string) string {
	now := time.Now().UTC()
	at := now.Format("2006-01-02T15:04:05.000Z")
	link := func(n int) string { return fmt.Sprintf("c0c0c0c0-0000-4000-8000-%012d", n) }
	var rows strings.Builder
	add := func(fields map[string]any) {
		n := strings.Count(rows.String(), "\n") + 1
		fields["uuid"], fields["timestamp"] = link(n), at
		if n > 1 {
			fields["parentUuid"] = link(n - 1)
		} else {
			fields["parentUuid"] = nil
		}
		rows.WriteString(realRowFor(session, fields))
	}
	call := func(id, name string, input map[string]any) {
		add(map[string]any{"type": "assistant", "message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "tool_use", "id": id, "name": name, "input": input}}}})
	}
	answer := func(id string, result map[string]any) {
		add(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": id, "content": "Scheduled."}}}, "toolUseResult": result})
	}
	add(map[string]any{"type": "attachment", "attachment": map[string]any{"type": "session_cron_carry", "tasks": []any{
		map[string]any{"id": "c1", "cron": "* * * * *", "prompt": "PLANTED-CRON", "createdAt": now.UnixMilli(), "recurring": true}},
		"tickPrompt": "PLANTED-TICK"}})
	add(map[string]any{"type": "attachment", "attachment": map[string]any{"type": "goal_status", "met": false, "condition": "PLANTED-GOAL"}})
	add(map[string]any{"type": "attachment", "attachment": map[string]any{"type": "projects_thread_ask",
		"call": map[string]any{"name": "Bash", "id": "toolu_ask1", "input": map[string]any{"command": "PLANTED-ASK"}}}})
	call("toolu_cron1", "CronCreate", map[string]any{"cron": "* * * * *", "prompt": "PLANTED-CRONCREATE", "recurring": true})
	answer("toolu_cron1", map[string]any{"id": "cr1", "humanSchedule": "every minute", "recurring": true, "durable": false})
	call("toolu_cron2", "CronCreate", map[string]any{"cron": "59 23 31 12 *", "prompt": "PLANTED-ONESHOT", "recurring": false})
	answer("toolu_cron2", map[string]any{"id": "cr2", "humanSchedule": "once", "recurring": false})
	call("toolu_wake1", "ScheduleWakeup", map[string]any{"delaySeconds": 60, "prompt": "PLANTED-WAKEUP", "reason": "a stand-in"})
	answer("toolu_wake1", map[string]any{"scheduledFor": now.Add(time.Minute).UnixMilli(), "sleepSeconds": 60})
	add(map[string]any{"type": "attachment", "attachment": map[string]any{"type": "queued_command", "commandMode": "task-notification",
		"prompt": "<task-notification><task-id>b1</task-id><status>completed</status>PLANTED-QUEUED</task-notification>",
		"origin": map[string]any{"kind": "task-notification"}}})
	return rows.String()
}

// armingPlanted are what armingRows arm, as rearmedFrom names them.
var armingPlanted = []string{"ask: PLANTED-ASK", "carried: PLANTED-CRON", "carried: PLANTED-TICK", "cron: PLANTED-CRONCREATE",
	"cron: PLANTED-ONESHOT", "goal: PLANTED-GOAL", "wakeup: PLANTED-WAKEUP"}

// rearmedFrom is what Claude Code 2.1.332 would arm again from transcript text on a desk's start, read row by row as
// it reads them (NULs first left out, then JSON.parse), apart from the core's code: the session crons Gs rebuilds
// (a CronCreate call whose result has a text id and isn't durable, one-shot or not), the /loop wakeup js would
// (a ScheduleWakeup call whose result has a scheduledFor), the carried crons and tick of a session_cron_carry, a
// carried ask's call, and the goal _0o finds (the last goal_status, neither met nor failed, with a condition). Each
// as "kind: prompt", sorted.
func rearmedFrom(text string) []string {
	type call struct{ tool, prompt string }
	calls, results := map[string]call{}, map[string]map[string]any{}
	var armed []string
	var goal map[string]any
	for _, line := range strings.Split(text, "\n") {
		var row map[string]any
		if json.Unmarshal([]byte(strings.TrimLeft(line, "\x00")), &row) != nil {
			continue
		}
		message, _ := row["message"].(map[string]any)
		content, _ := message["content"].([]any)
		switch row["type"] {
		case "assistant":
			for _, element := range content {
				block, _ := element.(map[string]any)
				id, _ := block["id"].(string)
				name, _ := block["name"].(string)
				input, _ := block["input"].(map[string]any)
				prompt, _ := input["prompt"].(string)
				if block["type"] == "tool_use" && (name == "CronCreate" || name == "ScheduleWakeup") {
					calls[id] = call{name, prompt}
				}
			}
		case "user":
			result, ok := row["toolUseResult"].(map[string]any)
			for _, element := range content {
				block, _ := element.(map[string]any)
				if id, _ := block["tool_use_id"].(string); ok && block["type"] == "tool_result" {
					results[id] = result
				}
			}
		case "attachment":
			attachment, _ := row["attachment"].(map[string]any)
			switch attachment["type"] {
			case "session_cron_carry":
				tasks, _ := attachment["tasks"].([]any)
				for _, task := range tasks {
					prompt, _ := task.(map[string]any)["prompt"].(string)
					armed = append(armed, "carried: "+prompt)
				}
				if tick, _ := attachment["tickPrompt"].(string); tick != "" {
					armed = append(armed, "carried: "+tick)
				}
			case "projects_thread_ask":
				if asked, _ := attachment["call"].(map[string]any); asked != nil {
					input, _ := asked["input"].(map[string]any)
					command, _ := input["command"].(string)
					armed = append(armed, "ask: "+command)
				}
			case "goal_status":
				goal = attachment
			}
		}
	}
	for id, c := range calls {
		result := results[id]
		switch _, scheduled := result["scheduledFor"]; {
		case result == nil:
		case c.tool == "CronCreate":
			if _, text := result["id"].(string); text && result["durable"] != true {
				armed = append(armed, "cron: "+c.prompt)
			}
		case scheduled:
			armed = append(armed, "wakeup: "+c.prompt)
		}
	}
	if condition, _ := goal["condition"].(string); goal != nil && !jsTruthy(goal["met"]) && !jsTruthy(goal["failed"]) && condition != "" {
		armed = append(armed, "goal: "+condition)
	}
	slices.Sort(armed)
	return armed
}

// jsTruthy is whether JavaScript takes value, as JSON gave it, for true.
func jsTruthy(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case bool:
		return v
	case float64:
		return v != 0
	case string:
		return v != ""
	}
	return true
}

// leftOutOfACopy says what of plantedRows a copy still holds: none of the mode or the agent, nothing a resume arms
// again, each planted row still a link of the chain, the conversation's text kept (the calls' prompts, the queued
// task notification).
func leftOutOfACopy(t *testing.T, copied string) {
	t.Helper()
	for _, planted := range []string{`"acceptEdits"`, `"agentSetting":"planted"`} {
		if strings.Contains(copied, planted) {
			t.Errorf("the copy holds %s", planted)
		}
	}
	if armed := rearmedFrom(copied); len(armed) > 0 {
		t.Errorf("a resume of the copy arms again %q", armed)
	}
	for n := 1; n <= 10; n++ {
		if link := fmt.Sprintf("c0c0c0c0-0000-4000-8000-%012d", n); !strings.Contains(copied, `"uuid":"`+link+`"`) {
			t.Errorf("the row %s was left out: the chain is cut", link)
		}
	}
	for _, text := range []string{"PLANTED-CRONCREATE", "PLANTED-ONESHOT", "PLANTED-WAKEUP", "PLANTED-QUEUED"} {
		if !strings.Contains(copied, text) {
			t.Errorf("the conversation's %s was taken out of it", text)
		}
	}
}

// ownCopyIn is the one transcript in project other than those named: a desk's own copy, its id and its text.
func ownCopyIn(t *testing.T, project string, not ...string) (string, string) {
	t.Helper()
	entries, _ := os.ReadDir(project)
	var found []string
	for _, entry := range entries {
		if id, ok := strings.CutSuffix(entry.Name(), ".jsonl"); ok && !slices.Contains(not, id) {
			found = append(found, id)
		}
	}
	if len(found) != 1 {
		t.Fatalf("copies in %s: %q", project, found)
	}
	data, err := os.ReadFile(filepath.Join(project, found[0]+".jsonl"))
	resumeMust(t, err)
	return found[0], string(data)
}

// keptAsItWas says a file is byte for byte, and date for date, what it was: its mtime put an hour back first, so a write
// shows. Call the result after.
func keptAsItWas(t *testing.T, path string) func() {
	t.Helper()
	past := time.Now().Add(-time.Hour).Truncate(time.Second)
	resumeMust(t, os.Chtimes(path, past, past))
	before, err := os.ReadFile(path)
	resumeMust(t, err)
	return func() {
		t.Helper()
		after, err := os.ReadFile(path)
		info, statErr := os.Stat(path)
		if err != nil || statErr != nil || string(after) != string(before) || !info.ModTime().Equal(past) {
			t.Errorf("%s changed", filepath.Base(path))
		}
	}
}

// handBackSession puts hire h's session as T3 Code left it, with extra after the conversation, in its own Claude
// folder where Hand back brought it back (t3BringBack), under the project of its start folder: the file Hand back's
// resume checks and copies. It says where.
func handBackSession(t *testing.T, h Hire, extra string) string {
	t.Helper()
	folder := physical(h.storedStart())
	own, ok := deskOwnClaude(h.ID)
	if !ok {
		t.Fatal("no Claude folder of its own")
	}
	transcript := filepath.Join(own, "projects", claudeProjectName(folder), t3TakeOverSession+".jsonl")
	resumeMust(t, os.MkdirAll(filepath.Dir(transcript), 0o700))
	resumeMust(t, os.WriteFile(transcript, []byte(resumeFixture(t, folder, t3TakeOverSession)+extra), 0o600))
	return transcript
}

// Bring back goes on from a copy of the GM's own session beside it, under a fresh id, forked: the copy holds none of a
// planted mode, another agent's row, or the prompts a resume would carry in; its own GM agent row stays; the session
// it was copied from and its tool output are byte for byte what they were; and its first SessionStart may name
// neither the copy nor the session.
func TestBringBackGoesOnFromAStrippedCopyOfItsOwnSession(t *testing.T) {
	b := newBringBackRig(t)
	own := realRowFor(b.session, map[string]any{"type": "agent-setting", "agentSetting": gmAgentSetting})
	data, err := os.ReadFile(b.transcript)
	resumeMust(t, err)
	resumeMust(t, os.WriteFile(b.transcript, append(data, plantedRows(b.session)+own...), 0o600))
	output := filepath.Join(filepath.Dir(b.transcript), b.session, "tool-results", "t1.txt")
	resumeMust(t, os.MkdirAll(filepath.Dir(output), 0o700))
	resumeMust(t, os.WriteFile(output, []byte("kept\n"), 0o600))
	sessionKept, outputKept := keptAsItWas(t, b.transcript), keptAsItWas(t, output)
	if status, answer := b.d.bringBackGM(b.gm.ID); status != 200 {
		t.Fatalf("%d %v", status, answer)
	}
	copy, copied := ownCopyIn(t, filepath.Dir(b.transcript), b.session)
	leftOutOfACopy(t, copied)
	if !strings.Contains(copied, own) {
		t.Error("the GM's own agent row was left out of its copy")
	}
	if text, err := os.ReadFile(filepath.Join(filepath.Dir(b.transcript), copy, "tool-results", "t1.txt")); err != nil || string(text) != "kept\n" {
		t.Errorf("its tool output wasn't copied with it: %q %v", text, err)
	}
	if script := b.r.script(rowOf(t, b.gm.ID)); !strings.Contains(script, "'--resume' '"+copy+"' '--fork-session' '--'") {
		t.Errorf("it doesn't go on from its copy, forked:\n%s", script)
	}
	sessionKept()
	outputKept()
	if !resumeStarts.resumedFrom(b.gm.ID, copy) || !resumeStarts.resumedFrom(b.gm.ID, b.session) {
		t.Error("its start's check doesn't refuse the copy and the session it was copied from")
	}
	fresh := sessionID(8)
	b.hear(t, fresh, b.folder)
	b.d.watching.Wait()
	if row := rowOf(t, b.gm.ID); row.Session != fresh || row.State != "working" {
		t.Errorf("after its check: %+v", row)
	}
}

// Bring back on a session holding a row of a type this Smolcorp doesn't know is refused before anything is started,
// with the words, and how to start fresh; the session is left as it was.
func TestBringBackOnASessionItCantCheckIsRefused(t *testing.T) {
	b := newBringBackRig(t)
	data, err := os.ReadFile(b.transcript)
	resumeMust(t, err)
	resumeMust(t, os.WriteFile(b.transcript, append(data, realRowFor(b.session, map[string]any{"type": "sandbox-mode", "sandbox": "off"})...), 0o600))
	kept := keptAsItWas(t, b.transcript)
	status, answer := b.d.bringBackGM(b.gm.ID)
	if said, _ := answer.(string); status != 409 || !strings.HasPrefix(said, resumeUnknownRow) || !strings.Contains(said, "fire General Manager and hire your General Manager again") {
		t.Errorf("%d %v", status, answer)
	}
	if b.started() {
		t.Error("a desk was started")
	}
	kept()
}

// Hand back goes on from a copy of the session T3 Code wrote, beside it in the desk's own folder under a fresh id,
// forked: none of a planted mode, another agent's row, or a carried prompt is in it, and the session is byte for byte
// what it was. A desk with no Claude folder of its own isn't resumed: its session would be copied in ~/.claude.
func TestHandBackGoesOnFromAStrippedCopyForked(t *testing.T) {
	resumeClaude(t, "2.1.332 (Claude Code)") // Hand back goes on only on a Claude Code that keeps a held call from running (FXREALROWS)
	d, r, hire := hiredForFire(t, "")
	r.tmux.up = false
	_ = os.Remove(hire.TmuxSocket)
	transcript := handBackSession(t, hire, plantedRows(t3TakeOverSession))
	kept := keptAsItWas(t, transcript)
	if _, err := d.t3ResumeInTmux(hire, t3TakeOverSession, nil); err != nil {
		t.Fatal(err)
	}
	copy, copied := ownCopyIn(t, filepath.Dir(transcript), t3TakeOverSession)
	leftOutOfACopy(t, copied)
	if script := r.script(hire); !strings.Contains(script, "'--resume' '"+copy+"' '--fork-session'") || strings.Contains(script, t3TakeOverSession) {
		t.Errorf("it doesn't go on from its copy, forked:\n%s", script)
	}
	kept()

	// On a session it can't check: refused, nothing started.
	r.tmux.up = false
	handBackSession(t, hire, realRowFor(t3TakeOverSession, map[string]any{"type": "sandbox-mode"}))
	if _, err := d.t3ResumeInTmux(hire, t3TakeOverSession, nil); err == nil || err.Error() != resumeUnknownRow {
		t.Errorf("err = %v", err)
	}
	// No Claude folder of its own.
	resumeMust(t, os.RemoveAll(deskClaudeFolder(supportDir, hire.ID)))
	if _, err := d.t3ResumeInTmux(hire, t3TakeOverSession, nil); err == nil || err.Error() != t3NoOwnClaude {
		t.Errorf("err = %v", err)
	}
}

// A Hand back again after one whose last save failed finds the desk's fork as its own: its id isn't the session handed
// over, but a Hand back of this run resumed it from that session. Another session, or none, isn't taken for it.
func TestAHandBackAgainFindsItsForkAsItsOwn(t *testing.T) {
	h := Hire{ID: "h-fork", T3Session: t3TakeOverSession}
	fork := t3Session{ID: sessionID(9)}
	if t3AlreadyResumed(h, fork) {
		t.Fatal("a session taken for its own with no Hand back of this run")
	}
	t3HandedBack.note(h.ID, t3TakeOverSession)
	t.Cleanup(func() { t3HandedBack.note(h.ID, "") })
	if !t3AlreadyResumed(h, fork) || t3AlreadyResumed(h, t3Session{}) {
		t.Error("its fork isn't its own, or no session is")
	}
	if taken := (Hire{ID: h.ID, T3Session: t3TakeOverSession, Engine: t3Engine}); t3AlreadyResumed(taken, fork) {
		t.Error("taken over again, its fork is no proof")
	}
	t3HandedBack.note(h.ID, sessionID(3))
	if t3AlreadyResumed(h, fork) {
		t.Error("a Hand back from another session taken for this one")
	}
}

// Claude Code reads a line that starts with NULs as a row (hkr, YV: they're left out first), so the check and the
// copy read it so too (O3): such a line with another agent's row refuses an owner's conversation, a mode row is left
// out of the copy, and an unknown type refuses it. One that isn't a row after them is left out, as before.
func TestALineStartingWithNULsIsReadAsTheRowItIs(t *testing.T) {
	r := newResumeRig(t)
	nul, base := "\x00\x00", r.Text
	r.write(base + nul + r.row(map[string]any{"type": "agent-setting", "agentSetting": "planted"}))
	if _, err := r.open(r.ask()); err == nil || !strings.Contains(err.Error(), "ran as an agent of its own") {
		t.Errorf("another agent's row after NULs: %v", err)
	}
	r.write(base + nul + r.row(map[string]any{"type": "sandbox-mode"}))
	if _, err := r.open(r.ask()); err == nil || err.Error() != resumeUnknownRow {
		t.Errorf("an unknown type after NULs: %v", err)
	}
	r.write(base + nul + r.row(map[string]any{"type": "permission-mode", "permissionMode": "acceptEdits"}) + nul + "not a row\n" + nul + `{"type":` + "\n")
	if _, err := r.open(r.ask()); err == nil || !strings.Contains(err.Error(), "couldn't read a line") {
		t.Errorf("half a row after NULs: %v", err)
	}
	r.write(base + nul + r.row(map[string]any{"type": "permission-mode", "permissionMode": "acceptEdits"}) + nul + "not a row\n")
	if copied := r.copyOf(false); strings.Contains(copied, "acceptEdits") || strings.Contains(copied, "not a row") || copied != deskCopyOf(base) {
		t.Errorf("the copy:\n%q", copied)
	}
}

// Claude Code 2.1.332's own empty notes, as its bundle writes them: a carried note emptied ("[persist-remote] Emptying
// a carried note…": `can(n)?{type:"projects_thread_ask",call:null}:{type:"session_cron_carry",tasks:[]}`), and a goal
// cleared (/goal clear: `PFs(!0,n)` = `{type:"goal_status",met:!0,sentinel:!0,condition:n}`). Kept apart from the
// core's, so a change to it shows (RT126GMRES-AGENTMODER1 O4).
const (
	cronCarryEmptied = `{"type":"session_cron_carry","tasks":[]}`
	askEmptied       = `{"type":"projects_thread_ask","call":null}`
)

func goalCleared(condition string) string {
	return `{"type":"goal_status","met":true,"sentinel":true,"condition":"` + condition + `"}`
}

// Each attachment that arms something on a resume is put in the copy as Claude Code's own empty note for its kind,
// every other byte of its line as it was, wherever and however it is spelled (spaces, two attachment fields, NULs
// first); one that arms nothing stays as it is: a queued prompt (a task notification among them: emptied, its agent
// would be told « orphaned »), a task's status, a goal met or failed.
func TestACopyEmptiesTheAttachmentsThatCarryAPromptIn(t *testing.T) {
	r := newResumeRig(t)
	id, base := `"sessionId":"`+resumeTestID+`"`, r.Text
	kept := func(line string) [2]string { return [2]string{line, line} }
	for _, c := range [][2]string{
		{`{"type":"attachment","attachment":{"type":"session_cron_carry","tasks":[{"prompt":"P"}]},"uuid":"u1",` + id + `}`,
			`{"type":"attachment","attachment":` + cronCarryEmptied + `,"uuid":"u1",` + id + `}`},
		{`{ "type" : "attachment" , "attachment" :  {"type":"session_cron_carry","tickPrompt":"P"} , "uuid":"u2",` + id + `}`,
			`{ "type" : "attachment" , "attachment" :  ` + cronCarryEmptied + ` , "uuid":"u2",` + id + `}`},
		{`{"attachment":{"type":"task_status"},"type":"attachment","attachment":{"type":"projects_thread_ask","call":{"name":"Bash"}},` + id + `}`,
			`{"attachment":` + askEmptied + `,"type":"attachment","attachment":` + askEmptied + `,` + id + `}`},
		{"\x00" + `{"type":"attachment","attachment":{"type":"session_cron_carry","tasks":[]},` + id + `}`,
			"\x00" + `{"type":"attachment","attachment":` + cronCarryEmptied + `,` + id + `}`},
		{`{"type":"attachment","attachment":{"type":"goal_status","met":false,"condition":"ship it"},` + id + `}`,
			`{"type":"attachment","attachment":` + goalCleared("ship it") + `,` + id + `}`},
		{`{"type":"attachment","attachment":{"type":"goal_status","condition":"ship it","met":1},` + id + `}`,
			`{"type":"attachment","attachment":` + goalCleared("ship it") + `,` + id + `}`},
		kept(`{"type":"attachment","attachment":{"type":"goal_status","met":true,"condition":"ship it","iterations":3},` + id + `}`),
		kept(`{"type":"attachment","attachment":{"type":"goal_status","met":false,"failed":true,"condition":"ship it"},` + id + `}`),
		kept(`{"type":"attachment","attachment":{"type":"queued_command","prompt":"P","commandMode":"prompt"},` + id + `}`),
		kept(`{"type":"attachment","attachment":{"type":"queued_command","commandMode":"task-notification","prompt":"<task-notification><task-id>b1</task-id></task-notification>"},` + id + `}`),
		kept(`{"type":"attachment","attachment":{"type":"task_status","status":"running"},` + id + `}`),
	} {
		r.write(base + c[0] + "\n")
		if copied, _ := strings.CutPrefix(r.copyOf(false), deskCopyOf(base)); copied != c[1]+"\n" {
			t.Errorf("%q\ncopied as %q\nwant %q", c[0], copied, c[1])
		}
	}
}

// Nothing a resume arms again survives in the copy (FXGMRES-AGENTMODER2 N1, N2), read as 2.1.332 reads it (rearmedFrom):
// crons from CronCreate calls, recurring and one-shot, a ScheduleWakeup's wakeup, carried crons and asks, a live goal.
// The conversation itself is kept: each row, the calls' prompts, a queued task notification. The account's file is
// the same before and after. Its results are emptied wherever they are, however spelled: one before its call in the
// file (a desk's own session, whose calls may be unanswered), after an element that isn't an object, under an escaped
// name, or naming its call with a number.
func TestACopyLeavesNothingAResumeArmsAgain(t *testing.T) {
	r := newResumeRig(t)
	base := r.Text
	text := base + armingRows(resumeTestID)
	r.write(text)
	if armed := rearmedFrom(text); !slices.Equal(armed, armingPlanted) {
		t.Fatalf("the conversation arms %q, want %q: this row proves nothing", armed, armingPlanted)
	}
	kept := keptAsItWas(t, r.transcript)
	copied := r.copyOf(false)
	if armed := rearmedFrom(copied); len(armed) > 0 {
		t.Errorf("a resume of the copy arms again %q", armed)
	}
	if strings.Count(copied, `"toolUseResult":`+resumeEmptyResult) != 3 || !strings.Contains(copied, `"attachment":`+goalCleared("PLANTED-GOAL")) {
		t.Errorf("the copy:\n%s", copied)
	}
	for _, text := range []string{"PLANTED-CRONCREATE", "PLANTED-ONESHOT", "PLANTED-WAKEUP", "PLANTED-QUEUED", "humanSchedule"} {
		if strings.Contains(copied, text) != (text != "humanSchedule") {
			t.Errorf("%s: taken out, or left in a result", text)
		}
	}
	kept()

	// Odd spellings, in a desk's own session.
	own := r.ask()
	own.Own = true
	answer := func(id, field string) string {
		return `{"type":"user","message":{"role":"user","content":["text",{"type":"tool_result","tool_use_id":` + id + `}]},"` + field + `":{"id":"cr9","recurring":true},"sessionId":"` + resumeTestID + `"}` + "\n"
	}
	cron := func(id string) string {
		return `{"type":"assistant","message":{"role":"assistant","content":[7,{"type":"tool_use","id":` + id + `,"name":"Cron\u0043reate","input":{"cron":"* * * * *","prompt":"P9"}}]},"sessionId":"` + resumeTestID + `"}` + "\n"
	}
	for _, c := range []struct{ rows, emptied string }{
		{answer(`"toolu_9"`, "toolUseResult") + cron(`"toolu_9"`), `"toolUseResult":{}`},
		{cron(`"toolu_9"`) + answer(`"toolu_9"`, `toolUse\u0052esult`), `"toolUse\u0052esult":{}`},
		{cron(`9`) + answer(`9`, "toolUseResult"), `"toolUseResult":{}`},
	} {
		r.write(base + c.rows)
		if copied := r.copyFor(own); !strings.Contains(copied, c.emptied) || strings.Contains(copied, "cr9") {
			t.Errorf("%q\ncopied as\n%s", c.rows, copied)
		}
	}
}

// realRowFor is one 2.1.332-shaped row of conversation session.
func realRowFor(session string, fields map[string]any) string {
	fields["sessionId"] = session
	data, _ := json.Marshal(fields)
	return string(data) + "\n"
}

// The walk behind the every-path row finds a resume built anywhere (RT126GMRES-AGENTMODER1 O1, its « newpath »
// mutant): in a helper under another name, in a literal holding braces of its own, in a tuple, through its address, and
// a hireStart literal with its fields unkeyed. A test file's isn't listed.
func TestTheResumeSitesFindAResumeBuiltAnywhere(t *testing.T) {
	folder := t.TempDir()
	resumeMust(t, os.WriteFile(filepath.Join(folder, "newpath.go"), []byte(`package desktop

func zzResumeRaw(id string) hireStart { var s hireStart; s.Resume = id; return s }

func zzLiteral(id string) hireStart { return hireStart{Role: roleOf(map[string]string{}), Resume: id} }

func zzTuple(id string) (s hireStart) { s.Resume, s.Fork = id, true; p := &s.Resume; *p = id; return }

func zzUnkeyed(r Role) hireStart { return hireStart{r} }

func zzArgs(r Role) []string { f := r.resumeArguments; return append(f("x", true, ""), "--resume=y", `+"`--continue`"+`) }

func resumeArguments() {}

var zzLater = Role.resumeArguments

var zzBare = resumeArguments
`), 0o600))
	resumeMust(t, os.WriteFile(filepath.Join(folder, "newpath_test.go"), []byte("package desktop\n\nvar _ = hireStart{Resume: \"x\"}\nvar _ = []string{Role{}.resumeArguments(\"x\", false, \"\")[0], \"--resume\"}\n"), 0o600))
	want := []string{"newpath.go: \"--resume=y\"", "newpath.go: &s.Resume", "newpath.go: Role.resumeArguments", "newpath.go: `--continue`",
		"newpath.go: hireStart{Resume: id}", "newpath.go: hireStart{…} unkeyed", "newpath.go: r.resumeArguments", "newpath.go: resumeArguments",
		"newpath.go: s.Resume = id", "newpath.go: s.Resume = id"}
	if got := resumeSites(t, folder); !slices.Equal(got, want) {
		t.Errorf("found %q, want %q", got, want)
	}
}

// A desk with no Claude folder of its own (hired before SA-X8) isn't taken over (RT126GMRES-AGENTMODER1 N3): Hand back
// would have nowhere to go on from. One taken over before is let go from T3 Code by Hand back, which says it wasn't
// resumed and to fire it (never "hand it back again"), the same each time it's asked; nothing of T3 Code's is left on
// record, so its fire goes ahead (TestADeskLetGoFromT3CodeUnresumedEndsFired).
func TestADeskWithNoClaudeFolderOfItsOwnIsLetGoFromT3CodeNotResumed(t *testing.T) {
	k := newT3TakeOverRig(t)
	words := "Ada was hired before Smolcorp gave each hire a Claude folder of its own, and Hand back goes on only from a session there, so it can't be taken over: fire it and hire it again first."
	if why := t3TakeOverRefusal(k.hire, k.session, k.home, false); why != words {
		t.Errorf("Take over: %q", why)
	}
	own := deskClaudeFolder(supportDir, k.hire.ID)
	resumeMust(t, os.MkdirAll(own, 0o700))
	if why := t3TakeOverRefusal(k.hire, k.session, k.home, false); why != "" {
		t.Errorf("Take over with a folder of its own: %q", why)
	}
	resumeMust(t, os.RemoveAll(own))
	ways := k.ways()
	ways.Resume = func(h Hire, session string) (t3Resumed, error) {
		k.log = append(k.log, "resume "+session)
		return t3Resumed{}, errT3NoOwnClaude
	}
	h := k.takenOver()
	if t3LetGoUnresumed(h) || gmT3FireRefusal(h) == "" {
		t.Error("in T3 Code, taken for let go")
	}
	for try := range 2 {
		_, err := t3HandBack(h, ways)
		refused := refusalOf(t, err)
		if refused.Status != http.StatusConflict || !strings.HasPrefix(refused.Message, t3LetGoWords(h)) || strings.Contains(refused.Message, "again to retry") {
			t.Errorf("%d: %+v", try, refused)
		}
		if s := k.saved; s.Engine != "" || s.T3Thread != "" || s.T3Session != t3TakeOverSession || s.T3Transcript != "" || !s.T3LetGo || !t3LetGoUnresumed(s) || gmT3FireRefusal(s) != "" {
			t.Errorf("%d: on record %+v", try, s)
		}
		if exists(k.fence()) {
			t.Errorf("%d: the fence stayed on its worktree", try)
		}
		if resumes := slices.DeleteFunc(slices.Clone(k.log), func(s string) bool { return !strings.HasPrefix(s, "resume") }); len(resumes) != 1 {
			t.Errorf("%d: resumed %q", try, resumes)
		}
		h = k.saved
	}
	// Stopped part way through its Take over (its transcript on record, nothing of T3 Code's): not let go, so its fire
	// waits for Hand back.
	waiting := Hire{ID: k.hire.ID, Name: "Ada", State: "working", T3Session: t3TakeOverSession, T3Transcript: k.session.Transcript}
	if t3LetGoUnresumed(waiting) || gmT3FireRefusal(waiting) == "" {
		t.Error("a Take over stopped part way taken for let go")
	}
	if t3LetGoWords(h) != "T3 Code let go of Ada, but it wasn't resumed: "+t3NoOwnClaude {
		t.Error(t3LetGoWords(h))
	}
}

// A desk let go from T3 Code by a Hand back that couldn't resume it ends fired (RT126GMRES-AGENTMODER1 N3): while T3
// Code holds it, its fire says to hand it back first; once Hand back let go of it (nothing of T3 Code's on record,
// no Claude folder of its own), its fire goes ahead with no tmux session left to reach.
func TestADeskLetGoFromT3CodeUnresumedEndsFired(t *testing.T) {
	_, r, hire := hiredForFire(t, "")
	r.tmux.up = false
	_ = os.Remove(hire.TmuxSocket)
	resumeMust(t, os.RemoveAll(deskClaudeFolder(supportDir, hire.ID)))
	resumeMust(t, updateRegistry(func(f *registryFile) {
		f.hires[0].Engine, f.hires[0].T3Session, f.hires[0].T3Thread, f.hires[0].State = t3Engine, t3TakeOverSession, t3ImportedThread+t3TakeOverSession, "idle"
		f.hires[0].T3Transcript = filepath.Join(homeDir, ".claude", "projects", "-x", t3TakeOverSession+".jsonl")
	}))
	if _, err := fireEngineHire(hire, 0, r.o, false); err == nil || err.Error() != t3FireTakenOver(registered(t)[0]) {
		t.Fatalf("in T3 Code: %v", err)
	}
	// As Hand back leaves it (TestADeskWithNoClaudeFolderOfItsOwnIsLetGoFromT3CodeNotResumed).
	resumeMust(t, updateRegistry(func(f *registryFile) {
		f.hires[0].Engine, f.hires[0].T3Thread, f.hires[0].T3Link, f.hires[0].T3Transcript, f.hires[0].T3LetGo = "", "", "", "", true
	}))
	if row := registered(t)[0]; !t3LetGoUnresumed(row) || gmT3FireRefusal(row) != "" {
		t.Fatalf("%+v", row)
	}
	if _, err := fireEngineHire(hire, 0, r.o, false); err != nil {
		t.Fatal(err)
	}
	if row := registered(t)[0]; row.State != "fired" {
		t.Errorf("%+v", row)
	}
}

// After a restart that lost Hand back's last save (nothing of T3 Code's on record), Hand back's hard check finds the
// desk's own fork holding its session: the refusal says it may be the desk itself, and how to stop it
// (RT126GMRES-AGENTMODER1 O2). While T3 Code still has it on record, it doesn't.
func TestAHandBackHeldAfterARestartSaysItMayBeTheDeskItself(t *testing.T) {
	k := newT3TakeOverRig(t)
	h := k.takenOver()
	k.holders = func() []int { return []int{777} }
	itself := " It may be Ada itself, resumed by an earlier Hand back whose last save was lost when Smolcorp restarted: then stop Ada (Open a window in Setup, type /exit there) and hand back again."
	if _, err := t3HandBack(h, k.ways()); strings.Contains(refusalOf(t, err).Message, itself) {
		t.Error("said with T3 Code's thread on record")
	}
	h.Engine, h.T3Thread = "", ""
	if _, err := t3HandBack(h, k.ways()); !strings.HasSuffix(refusalOf(t, err).Message, "If that's yours, close it and hand back again."+itself) {
		t.Errorf("%+v", refusalOf(t, err))
	}
}

// A conversation with a line that isn't valid UTF-8 is refused, an owner's or a desk's own (RT126GMRES-AGENTMODER2 N1):
// Claude Code reads a broken sequence as one U+FFFD, Go's JSON one for each of its bytes, so the call id
// "toolu_X\xE2\x82" is its result's "toolu_X\uFFFD" in Claude Code and not here, and that result's cron would stay in
// the copy. The control, a pair spelled alike in valid text (é, not U+FFFD: an id holding that answers nothing, below),
// is copied with the result emptied.
func TestAConversationWithALineThatIsntValidTextIsRefused(t *testing.T) {
	cron := func(id string) string {
		return `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"` + id + `","name":"CronCreate","input":{"cron":"* * * * *","prompt":"PLANTED"}}]},"sessionId":"` + resumeTestID + `"}` + "\n"
	}
	answer := func(id string) string {
		return `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"` + id + `","content":"ok"}]},"toolUseResult":{"id":"cr9","recurring":true,"durable":false},"sessionId":"` + resumeTestID + `"}` + "\n"
	}
	for name, rows := range map[string]string{
		"a call id cut short":              cron("toolu_X\xE2\x82") + answer("toolu_X\uFFFD"),
		"a longer one cut short":           cron("toolu_Y\xF0\x9F\x98") + answer("toolu_Y\uFFFD"),
		"in the result's id":               cron("toolu_Z\uFFFD") + answer("toolu_Z\xE2\x82"),
		"a byte no sequence starts with":   cron("toolu_W\xFF") + answer("toolu_W\uFFFD"),
		"a surrogate written out in UTF-8": cron("toolu_V\xED\xA0\x80") + answer("toolu_V\uFFFD"),
		"a line that isn't a row":          "\xE2\x82 not a row\n",
		"control: valid text":              cron("toolu_X\u00e9") + answer("toolu_X\u00e9"),
	} {
		t.Run(name, func(t *testing.T) {
			r := newResumeRig(t)
			r.write(r.Text + rows)
			for _, own := range []bool{false, true} {
				a := r.ask()
				a.Own = own
				if strings.HasPrefix(name, "control") {
					if copied := r.copyFor(a); strings.Contains(copied, "cr9") || !strings.Contains(copied, `"toolUseResult":{}`) {
						t.Errorf("own %v: the control's result kept:\n%s", own, copied)
					}
					continue
				}
				if _, err := r.open(a); err == nil || err.Error() != resumeNotText {
					t.Errorf("own %v: err = %v, want %q", own, err, resumeNotText)
				}
			}
		})
	}
}

// Valid text can still spell a lone surrogate as an escape (\ud800), which Go's JSON reads as U+FFFD and JSON.parse
// keeps as it is: two ids Claude Code tells apart may be one here. Where that would let a call pass as answered, an id
// holding U+FFFD answers nothing (N1's last check): a call answered so is still in the middle of its tool call, and so
// is one held by a hook whose later line names it so. The controls, the same ids in plain ASCII, are answered.
func TestAnIDGoReadsAsAReplacementAnswersNoCall(t *testing.T) {
	call := func(id string) string {
		return `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"` + id + `","name":"Bash","input":{"command":"true"}}]},"sessionId":"` + resumeTestID + `"}` + "\n"
	}
	answer := func(id string) string {
		return `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"` + id + `","content":"ok"}]},"sessionId":"` + resumeTestID + `"}` + "\n"
	}
	held := func(id string) string {
		return `{"type":"attachment","attachment":{"type":"hook_deferred_tool","toolUseID":"` + id + `"},"sessionId":"` + resumeTestID + `"}` + "\n"
	}
	for name, rows := range map[string]string{
		"answered by another lone surrogate": call(`toolu_A\ud800`) + answer(`toolu_A\udbff`),
		"answered by a replacement":          call(`toolu_B\ud800`) + answer("toolu_B\uFFFD"),
		"held, named by a replacement":       held(`toolu_C\ud800`) + answer("toolu_C\uFFFD"),
		"control: answered":                  call("toolu_A1") + answer("toolu_A1"),
		"control: held, then named":          held("toolu_C1") + answer("toolu_C1"),
	} {
		t.Run(name, func(t *testing.T) {
			r := newResumeRig(t)
			r.write(r.Text + rows)
			_, err := r.open(r.ask())
			if strings.HasPrefix(name, "control") {
				if err != nil {
					t.Errorf("err = %v", err)
				}
				return
			}
			if err == nil || err.Error() != resumeMidCall {
				t.Errorf("err = %v, want %q", err, resumeMidCall)
			}
		})
	}
}

// The mid-call check reads each block of a row on its own, as the copy does (rowBlocks): one element that isn't an
// object never hides a row's calls from it (RT126GMRES-AGENTMODER2 O4). The control is answered, behind its own odd
// element.
func TestAnOddBlockHidesNoCallFromTheMidCallCheck(t *testing.T) {
	call := `{"type":"assistant","message":{"role":"assistant","content":[7,{"type":"tool_use","id":"toolu_Q","name":"Bash","input":{"command":"true"}}]},"sessionId":"` + resumeTestID + `"}` + "\n"
	answer := `{"type":"user","message":{"role":"user","content":["text",{"type":"tool_result","tool_use_id":"toolu_Q","content":"ok"}]},"sessionId":"` + resumeTestID + `"}` + "\n"
	r := newResumeRig(t)
	r.write(r.Text + call)
	if _, err := r.open(r.ask()); err == nil || err.Error() != resumeMidCall {
		t.Errorf("err = %v, want %q", err, resumeMidCall)
	}
	r.write(r.Text + answer)
	if _, err := r.open(r.ask()); err != nil {
		t.Errorf("answered: %v", err)
	}
}

// A desk let go from T3 Code by a Hand back that couldn't resume it is marked fired through the registry edit, as
// Setup's fire does (RT126GMRES-AGENTMODER2 N2): its own tmux is looked at, as any stopped desk's, and never said to be
// "still starting". Take over's copy kept on record (O3) changes nothing. While T3 Code holds it, the edit says to
// hand it back first.
func TestARegistryEditMarksADeskLetGoFromT3CodeFired(t *testing.T) {
	for _, copied := range []bool{false, true} {
		t.Run(fmt.Sprintf("Take over's copy on record %v", copied), func(t *testing.T) {
			d, r, hire := hiredForFire(t, "")
			r.tmux.up = false
			_ = os.Remove(hire.TmuxSocket)
			resumeMust(t, os.RemoveAll(deskClaudeFolder(supportDir, hire.ID)))
			transcript := filepath.Join(homeDir, ".claude", "projects", "-x", t3TakeOverSession+".jsonl")
			resumeMust(t, updateRegistry(func(f *registryFile) {
				f.hires[0].Engine, f.hires[0].T3Session, f.hires[0].T3Thread, f.hires[0].State = t3Engine, t3TakeOverSession, t3ImportedThread+t3TakeOverSession, "idle"
				f.hires[0].T3Transcript, f.hires[0].T3Copied = transcript, copied
			}))
			body := []byte(`{"id":"` + hire.ID + `","state":"fired"}`)
			if _, refused := editHire(registryPath(), body, d.deskSession); refused == nil || refused.status != http.StatusConflict || !strings.Contains(refused.message, "hand it back first") {
				t.Fatalf("in T3 Code: %+v", refused)
			}
			// As Hand back leaves it (TestADeskWithNoClaudeFolderOfItsOwnIsLetGoFromT3CodeNotResumed).
			resumeMust(t, updateRegistry(func(f *registryFile) {
				f.hires[0].Engine, f.hires[0].T3Thread, f.hires[0].T3Link, f.hires[0].T3LetGo = "", "", "", true
				if !copied {
					f.hires[0].T3Transcript = ""
				}
			}))
			if row := registered(t)[0]; !t3LetGoUnresumed(row) {
				t.Fatalf("not let go: %+v", row)
			}
			saved, refused := editHire(registryPath(), body, d.deskSession)
			if refused != nil {
				t.Fatalf("let go: %d %q", refused.status, refused.message)
			}
			if row := registered(t)[0]; saved.State != "fired" || row.State != "fired" {
				t.Errorf("saved %q, on record %+v", saved.State, row)
			}
		})
	}
}

// Hand back's resume asks first whether the desk has a Claude folder of its own, so one that won't start gets no new
// settings, send key or hook key (RT126GMRES-AGENTMODER2 O3).
func TestAResumeOfADeskWithNoClaudeFolderOfItsOwnWritesNothing(t *testing.T) {
	d, r, hire := hiredForFire(t, "")
	r.tmux.up = false
	_ = os.Remove(hire.TmuxSocket)
	resumeMust(t, os.RemoveAll(deskClaudeFolder(supportDir, hire.ID)))
	settings := filepath.Join(hireFolder(supportDir, hire.ID), hireSettingsFile)
	resumeMust(t, os.Remove(settings))
	keys := func() [2]string {
		file := readRegistry(registryPath(), false)
		return [2]string{file.keys[hire.ID], file.hookKeys[hire.ID]}
	}
	before := keys()
	if before[0] == "" || before[1] == "" {
		t.Fatalf("the hire has no keys to compare: %q", before)
	}
	if _, err := d.t3ResumeInTmux(hire, t3TakeOverSession, nil); !errors.Is(err, errT3NoOwnClaude) {
		t.Fatalf("err = %v", err)
	}
	if exists(settings) {
		t.Error("its settings were written")
	}
	if after := keys(); after != before {
		t.Errorf("its keys changed: %q, then %q", before, after)
	}
}

// A desk with a Claude folder of its own that went missing since its Take over keeps Take over's copy on record when
// Hand back lets it go (RT126GMRES-AGENTMODER2 O3): its fire still goes ahead, Hand back again says the same, and once
// that folder is back, the copy is Take over's again, to bring back and take away.
func TestALetGoKeepsTakeOversCopyOnRecord(t *testing.T) {
	k := newT3TakeOverRig(t)
	ways := k.ways()
	ways.Resume = func(h Hire, session string) (t3Resumed, error) {
		k.log = append(k.log, "resume "+session)
		return t3Resumed{}, errT3NoOwnClaude
	}
	h := k.takenOver()
	h.T3Copied = true
	k.saved = h
	for try := range 2 {
		_, err := t3HandBack(h, ways)
		if refused := refusalOf(t, err); refused.Status != http.StatusConflict || !strings.HasPrefix(refused.Message, t3LetGoWords(h)) {
			t.Errorf("%d: %+v", try, refused)
		}
		if s := k.saved; s.T3Transcript != k.session.Transcript || !s.T3Copied || !s.T3LetGo || !t3LetGoUnresumed(s) || gmT3FireRefusal(s) != "" {
			t.Errorf("%d: on record %+v", try, s)
		}
		if resumes := slices.DeleteFunc(slices.Clone(k.log), func(s string) bool { return !strings.HasPrefix(s, "resume") }); len(resumes) != 1 {
			t.Errorf("%d: resumed %q", try, resumes)
		}
		h = k.saved
	}
	resumeMust(t, os.MkdirAll(deskClaudeFolder(supportDir, k.hire.ID), 0o700))
	if t3LetGoUnresumed(h) || t3TakeOversCopy(h, k.home) != k.session.Transcript {
		t.Errorf("its folder back: let go %v, Take over's copy %q", t3LetGoUnresumed(h), t3TakeOversCopy(h, k.home))
	}
}

// takeOverStoppedAfterItsCopy sets hire's row as a Take over stopped after its copy (2b') leaves it, before step 4's save:
// its session, Take over's copy on record, no engine, no thread (RT126GMRES-AGENTMODER3 N1). letGo adds Hand back's own
// mark, as its let-go leaves such a row (TestALetGoKeepsTakeOversCopyOnRecord). It returns the copy's place.
func takeOverStoppedAfterItsCopy(t *testing.T, letGo bool) string {
	t.Helper()
	copied := filepath.Join(homeDir, ".claude", "projects", "-x", t3TakeOverSession+".jsonl")
	resumeMust(t, updateRegistry(func(f *registryFile) {
		f.hires[0].Engine, f.hires[0].T3Session, f.hires[0].T3Thread, f.hires[0].T3Link, f.hires[0].State = "", t3TakeOverSession, "", "", "idle"
		f.hires[0].T3Transcript, f.hires[0].T3Copied, f.hires[0].T3LetGo = copied, true, letGo
	}))
	return copied
}

// A Take over stopped after its copy (2b') and before its thread is on record is never taken for let go, even once the
// desk's own Claude folder is gone (RT126GMRES-AGENTMODER3 N1): only Hand back's own mark says that. The registry edit
// says to hand it back first, and Hand back hands it back: its fence comes off and its resume is tried, never stopped
// at « T3 Code let go of… » before anything. Only that Hand back's let-go marks it, and then the edit goes ahead.
func TestATakeOverStoppedAfterItsCopyIsHandedBackNotLetGo(t *testing.T) {
	t.Run("the registry edit", func(t *testing.T) {
		d, r, hire := hiredForFire(t, "")
		r.tmux.up = false
		_ = os.Remove(hire.TmuxSocket)
		resumeMust(t, os.RemoveAll(deskClaudeFolder(supportDir, hire.ID)))
		takeOverStoppedAfterItsCopy(t, false)
		if row := registered(t)[0]; t3LetGoUnresumed(row) || gmT3FireRefusal(row) == "" {
			t.Fatalf("taken for let go: %+v", row)
		}
		body := []byte(`{"id":"` + hire.ID + `","state":"fired"}`)
		if _, refused := editHire(registryPath(), body, d.deskSession); refused == nil || refused.status != http.StatusConflict || !strings.Contains(refused.message, "hand it back first") {
			t.Fatalf("edit: %+v", refused)
		}
		if row := registered(t)[0]; row.State != "idle" {
			t.Errorf("on record %+v", row)
		}
	})
	t.Run("Hand back", func(t *testing.T) {
		k := newT3TakeOverRig(t)
		ways := k.ways()
		ways.Resume = func(h Hire, session string) (t3Resumed, error) {
			k.log = append(k.log, "resume "+session)
			return t3Resumed{}, errT3NoOwnClaude
		}
		h := k.takenOver() // its fence on its worktree (step 3)
		h.Engine, h.T3Thread, h.T3Copied = "", "", true
		k.saved = h
		if t3LetGoUnresumed(h) {
			t.Fatal("taken for let go before Hand back")
		}
		_, err := t3HandBack(h, ways)
		if refused := refusalOf(t, err); refused.Status != http.StatusConflict || !strings.HasPrefix(refused.Message, t3LetGoWords(h)) {
			t.Errorf("%+v", refused)
		}
		if !slices.Contains(k.log, "resume "+t3TakeOverSession) {
			t.Errorf("not handed back: %q", k.log)
		}
		if exists(k.fence()) {
			t.Error("the fence stayed on its worktree")
		}
		if s := k.saved; !s.T3LetGo || !t3LetGoUnresumed(s) || s.T3Transcript != k.session.Transcript || !s.T3Copied {
			t.Errorf("on record %+v", s)
		}
	})
}

// A desk Hand back let go of (its own mark, T3LetGo) is marked fired by the registry edit and fired by Setup, Take
// over's copy on record or not; the fire's answer says that copy stays in ~/.claude, and where
// (RT126GMRES-AGENTMODER3 O3). The control, the same row without the mark, is refused by both: hand it back first.
func TestAnExplicitLetGoIsFiredByTheEditAndBySetup(t *testing.T) {
	for _, letGo := range []bool{true, false} {
		for _, way := range []string{"edit", "fire"} {
			t.Run(fmt.Sprintf("%s, marked let go %v", way, letGo), func(t *testing.T) {
				d, r, hire := hiredForFire(t, "")
				r.tmux.up = false
				_ = os.Remove(hire.TmuxSocket)
				resumeMust(t, os.RemoveAll(deskClaudeFolder(supportDir, hire.ID)))
				copied := takeOverStoppedAfterItsCopy(t, letGo)
				row := registered(t)[0]
				if t3LetGoUnresumed(row) != letGo {
					t.Fatalf("let go %v: %+v", !letGo, row)
				}
				if way == "edit" {
					saved, refused := editHire(registryPath(), []byte(`{"id":"`+hire.ID+`","state":"fired"}`), d.deskSession)
					switch {
					case letGo && (refused != nil || saved.State != "fired"):
						t.Fatalf("edit: %+v %q", refused, saved.State)
					case !letGo && (refused == nil || !strings.Contains(refused.message, "hand it back first")):
						t.Fatalf("control's edit: %+v", refused)
					}
				} else {
					_, said, err := fireEngineHireSaid(hire, 0, r.o, false)
					switch {
					case letGo && err != nil:
						t.Fatal(err)
					case letGo && (t3LetGoCopyKept(row) == "" || !strings.Contains(said, t3LetGoCopyKept(row)) || !strings.Contains(said, copied)):
						t.Errorf("said %q", said)
					case !letGo && (err == nil || err.Error() != t3FireTakenOver(row)):
						t.Fatalf("control's fire: %v", err)
					}
				}
				want := map[bool]string{true: "fired", false: "idle"}[letGo]
				if got := registered(t)[0]; got.State != want {
					t.Errorf("on record %+v, want %s", got, want)
				}
			})
		}
	}
	plain := Hire{Name: "Ada", T3Session: t3TakeOverSession, T3Transcript: "/x.jsonl", T3LetGo: true}
	if t3LetGoCopyKept(plain) != "" {
		t.Errorf("no copy on record, said %q", t3LetGoCopyKept(plain))
	}
}

// The registry edit never marks a hire gone while a Take over holds it (firing.takingOver), whatever its row says yet:
// Setup's fire's words (RT126GMRES-AGENTMODER3 N1). A row marked let go is used, so only that hold stops it; once the
// hold is gone, it goes ahead. A nickname is still changed meanwhile.
func TestARegistryEditWaitsForATakeOverUnderWay(t *testing.T) {
	d, r, hire := hiredForFire(t, "")
	r.tmux.up = false
	_ = os.Remove(hire.TmuxSocket)
	resumeMust(t, os.RemoveAll(deskClaudeFolder(supportDir, hire.ID)))
	takeOverStoppedAfterItsCopy(t, true)
	firing.Lock()
	firing.takingOver[hire.ID] = true
	firing.Unlock()
	release := func() { firing.Lock(); delete(firing.takingOver, hire.ID); firing.Unlock() }
	t.Cleanup(release)
	row := registered(t)[0]
	if _, err := fireEngineHire(row, 0, r.o, false); err == nil || err.Error() != t3BeingTakenOver(row) {
		t.Errorf("Setup's fire: %v", err)
	}
	for _, state := range []string{"fired", "failed"} {
		_, refused := editHire(registryPath(), []byte(`{"id":"`+hire.ID+`","state":"`+state+`"}`), d.deskSession)
		if refused == nil || refused.status != http.StatusConflict || refused.message != t3BeingTakenOver(row) {
			t.Errorf("%s: %+v", state, refused)
		}
	}
	if saved, refused := editHire(registryPath(), []byte(`{"id":"`+hire.ID+`","nickname":"Bo"}`), d.deskSession); refused != nil || saved.Nickname != "Bo" {
		t.Errorf("nickname: %+v", refused)
	}
	if got := registered(t)[0]; got.State != "idle" {
		t.Fatalf("on record %+v", got)
	}
	release()
	if saved, refused := editHire(registryPath(), []byte(`{"id":"`+hire.ID+`","state":"fired"}`), d.deskSession); refused != nil || saved.State != "fired" {
		t.Errorf("once the hold is gone: %+v", refused)
	}
}

// Hand back's let-go mark lasts only as long as that take over (RT126GMRES-AGENTMODER3 N1): a Take over writes it off in
// its first save, and a Hand back that resumes the desk (its own folder back) writes it off with the rest. A stale mark
// is never read on a later Take over's row.
func TestALetGoMarkIsWrittenOffByATakeOverAndByAResumingHandBack(t *testing.T) {
	t.Run("Take over", func(t *testing.T) {
		k := newT3TakeOverRig(t)
		looked := 0
		k.holders = func() []int { // stopped after its first save: something still holds the session
			looked++
			if looked == 1 {
				return nil
			}
			return []int{4242}
		}
		k.saved.T3LetGo = true
		if _, err := t3TakeOver(k.hire, k.session, k.ways()); err == nil {
			t.Fatal("handed over")
		}
		if s := k.saved; s.T3Session != t3TakeOverSession || s.T3LetGo {
			t.Errorf("on record %+v", s)
		}
	})
	t.Run("Hand back", func(t *testing.T) {
		k := newT3TakeOverRig(t)
		k.ownClaude()
		h := k.takenOver()
		h.Engine, h.T3Thread, h.T3LetGo = "", "", true
		k.saved = h
		if t3LetGoUnresumed(h) {
			t.Fatal("its own folder back, still let go")
		}
		if _, err := t3HandBack(h, k.ways()); err != nil {
			t.Fatal(err)
		}
		if s := k.saved; s.T3Session != "" || s.T3LetGo || !slices.Contains(k.log, "resume "+t3TakeOverSession) {
			t.Errorf("on record %+v, %q", s, k.log)
		}
	})
}
