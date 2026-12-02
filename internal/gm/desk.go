package gm

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
	"unicode"
)

// The most text a task or a brief may hold, and a file for either.
const (
	maxTaskChars = 8000
	maxTextFile  = 1 << 20
)

// T3HireRefusal is a hire into T3 Code asked for by the General Manager, refused: only the owner hires there, from
// Setup. The app answers it to the GM's token (desktop's gmT3HireRefusal), and `gm hire --t3` says it without asking.
const T3HireRefusal = "The General Manager can't hire into T3 Code. Only you can, from Setup in Smolcorp's window."

// HireOptions is what `gm hire` asks for. Empty fields are left out of the request.
type HireOptions struct {
	Role, Folder, Account, Model, Nickname, Task string
	// Resume is a conversation of the owner's for the hire to carry on, by its id, or "last": the owner is asked first.
	Resume   string
	Floor    int // -1: not given
	Worktree bool
	APIKey   bool
}

// body is the request as POST /setup/gm/hire takes it.
func (o HireOptions) body() map[string]any {
	m := map[string]any{"role": o.Role}
	for k, v := range map[string]string{"folder": o.Folder, "account": o.Account, "model": o.Model, "nickname": o.Nickname, "task": o.Task,
		"resume": o.Resume} {
		if v != "" {
			m[k] = v
		}
	}
	if o.Floor >= 0 {
		m["floor"] = o.Floor
	}
	if o.Worktree {
		m["worktree"] = true
	}
	if o.APIKey {
		m["apiKey"] = true
	}
	return m
}

// Hire asks the app to hire, waiting hireTimeout for its answer; raw is its answer as served. An answer that doesn't
// come in time never says the hire failed: its desk may still be starting.
func Hire(c *Client, o HireOptions) ([]byte, error) {
	raw, err := c.postWithin("/setup/gm/hire", nil, o.body(), hireTimeout)
	if errors.Is(err, context.DeadlineExceeded) {
		return nil, &Error{Code: exitApp, Cause: err, Msg: fmt.Sprintf("%s didn't answer the hire in %d seconds, so its desk may still be starting: "+
			"look at `smolcorp gm team` before you hire again.", appName, int(hireTimeout/time.Second))}
	}
	return raw, err
}

// The wait for the owner's OK to a hire that carries on one of their conversations (`gm hire --resume … --wait S`):
// at most resumeWaitMost, asking again every resumeWaitEvery, which is longer than a hire's cooldown, so a retry is
// never refused for it. Without --wait, the command answers at once. Vars, for the tests.
var (
	resumeWaitMost  = 90 * time.Second
	resumeWaitEvery = 10 * time.Second
	resumeSleep     = time.Sleep
)

// ownersAsk is the ask a refused hire waits on (its id and what the GM is told of it), when the app says it waits for
// the owner's OK.
func ownersAsk(err error) (id, brief string, waits bool) {
	var e *Error
	var a struct {
		Waits bool   `json:"waitsForOwner"`
		Ask   string `json:"ask"`
		Brief string `json:"brief"`
	}
	if !errors.As(err, &e) || e.Status != 403 || json.Unmarshal(e.Answer, &a) != nil || !a.Waits {
		return "", "", false
	}
	return a.Ask, a.Brief, true
}

// hireWaiting is Hire for a hire that may wait for the owner's OK: asked again every resumeWaitEvery while the app says
// it waits, for wait at most, then said in words that name the ask, so the GM can run the same command again. waited is
// how long it waited.
func hireWaiting(c *Client, o HireOptions, wait time.Duration) (raw []byte, waited time.Duration, err error) {
	for ; ; waited += resumeWaitEvery {
		raw, err := Hire(c, o)
		id, brief, waits := ownersAsk(err)
		if !waits {
			return raw, waited, err
		}
		if waited+resumeWaitEvery > wait {
			return nil, waited, &Error{Code: exitApp, Status: 403, Msg: fmt.Sprintf("Waiting for the owner's OK in Setup or on their phone (ask %s): %s "+
				"Run the same command again once they've answered.", oneLine(id), oneLine(brief))}
		}
		resumeSleep(resumeWaitEvery)
	}
}

// startLookEvery is how often `gm hire --wait S` asks the app whether the desk it hired has reported. A var, for the
// tests (which stub resumeSleep, the wait between looks).
var startLookEvery = 2 * time.Second

// waitHeardFrom is the rest of `gm hire --wait S` once the app has answered with the hire's id: the team asked every
// startLookEvery, for wait at most, until that desk is heard from (working, or a session of its own), fails, or the
// wait runs out, when it is said to be still starting, never failed (FXGMHIRETIMEOUT). A look the app doesn't answer
// is looked again, within the same wait: the hire was made (R1). An answer with no id (an app that answers once the
// desk has started) has nothing to wait for. quiet says nothing on stdout (--json).
func waitHeardFrom(c *Client, raw []byte, wait time.Duration, quiet bool, stdout io.Writer) error {
	var a struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(raw, &a) != nil || a.ID == "" {
		return nil
	}
	say := func(format string, args ...any) {
		if !quiet {
			fmt.Fprintf(stdout, format+"\n", args...)
		}
	}
	name := oneLine(a.ID)
	for waited := time.Duration(0); ; waited += startLookEvery {
		t, _, err := Team(c)
		if err == nil {
			i := slices.IndexFunc(t.Team, func(m Member) bool { return m.ID == a.ID })
			if i < 0 {
				return &Error{Code: exitApp, Msg: fmt.Sprintf("%s didn't start, and %s took back what it made for it: `smolcorp gm inbox` says why.", oneLine(a.ID), appName)}
			}
			m := t.Team[i]
			name = m.displayName()
			switch {
			case m.State == "working" || m.SessionID != "":
				say("%s has reported and is working.", name)
				return nil
			case m.State == "failed" || m.State == "fired":
				return &Error{Code: exitApp, Msg: fmt.Sprintf("%s didn't start: it's %s. %s", name, oneLine(m.State), oneLine(m.Notes))}
			}
		}
		if waited+startLookEvery > wait {
			unanswered := ""
			var refused *Error
			switch {
			case errors.As(err, &refused) && refused.Status >= 400 && refused.Status < 500:
				// Answered, but refused: in its own words (R2's O4).
				words := refused.Msg
				if refused.Reason != "" {
					words = truncate(oneLine(refused.Reason), 300)
				}
				unanswered = " (" + appName + " refused the last look: " + strings.TrimSuffix(words, ".") + ")"
			case err != nil:
				unanswered = " (" + appName + " didn't answer the last look)"
			}
			say("%s is still starting after %d seconds%s: `smolcorp gm team` shows when it reports.", name, int(wait/time.Second), unanswered)
			return nil
		}
		resumeSleep(startLookEvery)
	}
}

// startingNote is " Its id is ID, and it's starting." from the hire's answer, when it says so.
func startingNote(raw []byte) string {
	var a struct{ ID, State string }
	if json.Unmarshal(raw, &a) != nil || a.ID == "" || a.State != "starting" {
		return ""
	}
	return " Its id is " + oneLine(a.ID) + ", and it's starting."
}

// resolveHire turns what was typed into a hire's id: an id as it is, else the
// one team member whose nickname or name is that (any case).
func resolveHire(c *Client, ref string) (string, error) {
	t, _, err := Team(c)
	if err != nil {
		return "", err
	}
	var byName []Member
	for _, m := range t.Team {
		if m.ID == ref {
			return m.ID, nil
		}
		if strings.EqualFold(m.Nickname, ref) || strings.EqualFold(m.Name, ref) {
			byName = append(byName, m)
		}
	}
	switch len(byName) {
	case 1:
		return byName[0].ID, nil
	case 0:
		// Not on the team list: a `live:<session>` id is the app's to judge.
		if strings.HasPrefix(ref, "live:") {
			return ref, nil
		}
		return "", &Error{Code: exitApp, Msg: fmt.Sprintf("nobody on the team is called %q; see `smolcorp gm team`.", oneLine(ref))}
	}
	return "", &Error{Code: exitApp, Msg: fmt.Sprintf("%d people are called %q; use an id from `smolcorp gm team --json`.", len(byName), oneLine(ref))}
}

// Fire fires the hire; the app answers 204, or 200 with {kept, worktree, branch} when it was asked to remove the
// worktree and left it, and with {note} when it marked the hire fired with no window closed (firedNote). A refusal comes back whole, the app's words as it wrote them (the unsaved files it lists,
// the question it sees), not cut to one line.
func Fire(c *Client, id string, force, removeWorktree bool) ([]byte, error) {
	body := map[string]any{"id": id}
	if force {
		body["force"] = true
	}
	if removeWorktree {
		body["removeWorktree"] = true
	}
	raw, err := c.Post("/setup/gm/fire", nil, body)
	var e *Error
	if errors.As(err, &e) && e.Status != 0 && e.Reason != "" {
		return nil, &Error{Code: e.Code, Status: e.Status, Msg: plainText(e.Reason), Reason: e.Reason}
	}
	return raw, err
}

// keptNote is " Its worktree and branch were kept: why." from a fire's answer, when the app says it left them.
func keptNote(raw []byte) string {
	var a struct {
		Kept, Worktree, Branch string
	}
	if json.Unmarshal(raw, &a) != nil || a.Kept == "" {
		return ""
	}
	where := ""
	if a.Worktree != "" {
		where = " (" + oneLine(a.Worktree) + ")"
	}
	return fmt.Sprintf(" Its worktree%s and branch were kept, not removed: %s", where, afterColon(oneLine(strings.TrimSuffix(a.Kept, ".")+".")))
}

// firedNote is what the app says of a fire that closed no window ("Rex is marked fired, but…"), or "".
func firedNote(raw []byte) string {
	var a struct{ Note string }
	if json.Unmarshal(raw, &a) != nil {
		return ""
	}
	return oneLine(a.Note)
}

// afterColon lowers the first letter of a reason that follows a colon ("It holds…" reads "it holds…"),
// unless the word is an acronym ("API…") or starts with a capital for good.
// The pronoun stays: "I can't…", "I'm…" and "I’ll…" are kept as written.
func afterColon(reason string) string {
	word, _, _ := strings.Cut(reason, " ")
	if word == "I" || strings.HasPrefix(word, "I'") || strings.HasPrefix(word, "I\u2019") {
		return reason
	}
	r := []rune(reason)
	if len(r) == 0 || !unicode.IsUpper(r[0]) || (len(r) > 1 && unicode.IsUpper(r[1])) {
		return reason
	}
	r[0] = unicode.ToLower(r[0])
	return string(r)
}

// Brief adds text to the end of the working hire's brief; the app mails the hire to read it.
// A refusal comes back whole, as the app wrote it.
func Brief(c *Client, id, text string) ([]byte, error) {
	raw, err := c.Post("/setup/gm/brief", nil, map[string]any{"id": id, "text": text})
	var e *Error
	if errors.As(err, &e) && e.Status != 0 && e.Reason != "" {
		return nil, &Error{Code: e.Code, Status: e.Status, Msg: plainText(e.Reason), Reason: e.Reason}
	}
	return raw, err
}

// briefNote is what the app says when the hire could not be mailed (the part is in the brief all the same).
func briefNote(raw []byte) string {
	var a struct {
		Note string `json:"note"`
	}
	if json.Unmarshal(raw, &a) != nil || a.Note == "" {
		return ""
	}
	return " " + oneLine(a.Note)
}

// plainText is s without control characters but line ends, so an answer can't drive the terminal.
func plainText(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' || !unicode.IsControl(r) {
			return r
		}
		return -1
	}, s)
}

// readText reads a file for --task-file or --file; "-" is standard input.
func readText(path string, stdin io.Reader) (string, error) {
	var r io.Reader = stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			var pe *os.PathError
			if errors.As(err, &pe) {
				err = pe.Err
			}
			return "", fmt.Errorf("can't read %s: %v", path, err)
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, maxTextFile+1))
	if err != nil {
		return "", fmt.Errorf("can't read %s: %v", path, err)
	}
	if len(data) > maxTextFile {
		return "", fmt.Errorf("%s is longer than 1 MB", path)
	}
	return strings.TrimSpace(string(data)), nil
}

// runDesk is `gm hire`, `gm brief` and `gm fire`. The hire's name comes first
// for brief and fire (`gm fire ada --force`), so flags may follow it.
func runDesk(cmd string, args []string, env Env, stdout, stderr io.Writer) int {
	var ref string
	if cmd != "hire" && len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		ref, args = args[0], args[1:]
	}
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	asJSON := fs.Bool("json", false, "the JSON as served")
	o := HireOptions{Floor: -1}
	var taskFile, text, file string
	var force, removeWorktree, t3 bool
	var wait int
	switch cmd {
	case "hire":
		fs.StringVar(&o.Role, "role", "", "the role to hire")
		fs.StringVar(&o.Folder, "folder", "", "the folder to hire into")
		fs.StringVar(&o.Account, "account", "", "the Claude account")
		fs.StringVar(&o.Model, "model", "", "the model")
		fs.StringVar(&o.Nickname, "nickname", "", "a nickname")
		fs.IntVar(&o.Floor, "floor", -1, "the floor, 0 to 5")
		fs.BoolVar(&o.Worktree, "worktree", false, "a worktree of its own")
		fs.BoolVar(&o.APIKey, "api-key", false, "on the API-key account")
		// Not offered: only the owner hires into T3 Code, from Setup. Still read, so an old script's --t3 gets the
		// app's own plain refusal here, with no request (FXSWEEP3P3R1 N1).
		fs.BoolVar(&t3, "t3", false, "refused")
		fs.StringVar(&o.Task, "task", "", "what to do")
		fs.StringVar(&taskFile, "task-file", "", "a file with what to do (- for standard input)")
		fs.StringVar(&o.Resume, "resume", "", "a conversation of the owner's to carry on: its id, or last")
		fs.IntVar(&wait, "wait", 0, "seconds to wait for the owner's OK")
	case "brief":
		fs.StringVar(&text, "text", "", "the brief")
		fs.StringVar(&file, "file", "", "a file with the brief (- for standard input)")
	case "fire":
		fs.BoolVar(&force, "force", false, "fire even with unsaved changes")
		fs.BoolVar(&removeWorktree, "remove-worktree", false, "delete its worktree")
	}
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return exitOK
		}
		return usageError(stderr, err.Error())
	}
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if fs.NArg() > 0 {
		return usageError(stderr, fmt.Sprintf("%s takes no argument %q", cmd, fs.Arg(0)))
	}
	if cmd != "hire" && strings.TrimSpace(ref) == "" {
		return usageError(stderr, fmt.Sprintf("%s needs the hire: an id, a name or a nickname", cmd))
	}
	switch cmd {
	case "hire":
		if t3 {
			return finish(&Error{Code: exitApp, Msg: T3HireRefusal}, stderr)
		}
		if strings.TrimSpace(o.Role) == "" {
			return usageError(stderr, "hire needs --role")
		}
		if o.Floor < -1 || o.Floor > 5 {
			return usageError(stderr, "--floor is 0 to 5")
		}
		if o.Task != "" && taskFile != "" {
			return usageError(stderr, "give --task or --task-file, not both")
		}
		if taskFile != "" {
			t, err := readText(taskFile, os.Stdin)
			if err != nil {
				return usageError(stderr, err.Error())
			}
			o.Task = t
		}
		if len([]rune(o.Task)) > maxTaskChars {
			return usageError(stderr, fmt.Sprintf("the task is at most %d characters", maxTaskChars))
		}
		if wait < 0 || time.Duration(wait)*time.Second > resumeWaitMost {
			return usageError(stderr, fmt.Sprintf("--wait is 0 to %d seconds", int(resumeWaitMost/time.Second)))
		}
	case "brief":
		// By the flags given, as send decides (RTGUARDTEXT B1): --text "" --file P is no brief from P. PowerShell
		// passes an array's items as words of their own, so --text '','--file','P' runs as just that line.
		if given["text"] == given["file"] {
			return usageError(stderr, "brief needs --text or --file, one of them")
		}
		if file != "" {
			t, err := readText(file, os.Stdin)
			if err != nil {
				return usageError(stderr, err.Error())
			}
			text = t
		}
		if strings.TrimSpace(text) == "" {
			return usageError(stderr, "the brief is empty")
		}
	}
	c, err := NewClient(env)
	if err != nil {
		return finish(err, stderr)
	}
	if cmd == "brief" {
		id, err := resolveHire(c, ref)
		if err != nil {
			return finish(err, stderr)
		}
		raw, err := Brief(c, id, text)
		return finish(show(err, *asJSON, stdout, raw, func() error {
			_, err := fmt.Fprintf(stdout, "Added to %s's brief.%s\n", oneLine(ref), briefNote(raw))
			return err
		}), stderr)
	}
	if cmd == "hire" {
		raw, waited, err := hireWaiting(c, o, time.Duration(wait)*time.Second)
		code := finish(show(err, *asJSON, stdout, raw, func() error {
			_, err := fmt.Fprintf(stdout, "Hired a %s.%s%s%s\n", oneLine(o.Role), deskNote(raw), worksNote(raw), startingNote(raw))
			return err
		}), stderr)
		// --wait: then until the desk reports, with what's left of the wait (FXGMHIRETIMEOUT).
		if code != exitOK || wait == 0 {
			return code
		}
		return finish(waitHeardFrom(c, raw, time.Duration(wait)*time.Second-waited, *asJSON, stdout), stderr)
	}
	id, err := resolveHire(c, ref)
	if err != nil {
		return finish(err, stderr)
	}
	raw, err := Fire(c, id, force, removeWorktree)
	if note := firedNote(raw); err == nil && !*asJSON && note != "" {
		fmt.Fprintf(stdout, "%s%s\n", note, keptNote(raw))
	} else if err == nil && !*asJSON {
		fmt.Fprintf(stdout, "Fired %s.%s\n", oneLine(ref), keptNote(raw))
	} else if err == nil && len(strings.TrimSpace(string(raw))) > 0 {
		err = prettyJSON(stdout, raw)
	} else if err == nil {
		fmt.Fprintln(stdout, `{"ok": true}`)
	}
	return finish(err, stderr)
}

// worksNote is " Works in /path/repo-hires/name (a worktree of its own on branch hire/id/name, not the project folder
// itself)." from the hire's answer, when it says where the hire works.
func worksNote(raw []byte) string {
	var a struct {
		WorksIn string `json:"worksIn"`
		Branch  string `json:"branch"`
	}
	if json.Unmarshal(raw, &a) != nil || a.WorksIn == "" {
		return ""
	}
	if a.Branch == "" {
		return " Works in " + oneLine(a.WorksIn) + "."
	}
	return fmt.Sprintf(" Works in %s (a worktree of its own on branch %s, not the project folder itself).", oneLine(a.WorksIn), oneLine(a.Branch))
}

// deskNote is " At desk 3." from the hire's answer, when it names one.
func deskNote(raw []byte) string {
	var a struct {
		Desk  *int `json:"desk"`
		Floor *int `json:"floor"`
	}
	if json.Unmarshal(raw, &a) != nil || a.Desk == nil {
		return ""
	}
	return fmt.Sprintf(" At desk %d.", *a.Desk+1)
}
