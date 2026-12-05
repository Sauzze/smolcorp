package desktop

import (
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Take over in T3 Code, and Hand back (EXPERIMENTAL, T795 on the Go core): a Claude Code hire Smolcorp runs in a
// tmux session of its own goes on, the same session, in T3 Code, and later comes back to its tmux session.
//
// Take over: the hire's Claude Code is stopped as a fire stops it (only when its window is idle with nothing
// typed, and seen gone), and nothing may hold its session or work in its worktree after. Its fence goes on the
// worktree, as a hire into T3 Code's does (t3desk.go), before T3 Code hears of the folder; the worktree becomes
// a T3 project of its own; then THAT session is imported with T3 Code's internal import (t3internal.go), as the
// thread T3 Code names after it, import:claudeAgent:<session>. From then on it's a T3 desk, the lane's rules and
// all (t3desks.go): no keys, no fire, mail through T3 Code, Let go from its card.
//
// Hand back: T3 Code's hold is released with its internal Force stop, and its project removed (so no thread of
// T3 Code's is left that could open the session again); then the hard check, read from the system and nothing
// run: no process names the session or works in the worktree, and its transcript isn't being written. Only then
// does the fence come off the worktree, and the hire's Claude Code is resumed, `claude --resume <session>`, in its
// own tmux session with its own settings (its fence) in its command line. Any check that fails refuses, and says why.
//
// Two writers lose turns silently (S794), so each side starts only once the other is seen gone: Take over stops
// the hire before T3 Code is told, Hand back looks before it resumes. A step that fails after the hire was
// stopped hands it back at once; the registry keeps the session (t3Session) until it's resumed, so Hand back is
// offered until it is.

const (
	// t3ImportedThread is how T3 Code names the thread of a Claude Code session it imported: this, then the session.
	t3ImportedThread = "import:claudeAgent:"
	// t3QuietFor is how long a session's transcript must stay as it is before it's resumed.
	t3QuietFor    = time.Second
	t3TakeOverTag = "EXPERIMENTAL"
)

// t3TakeOverVersions are the t3 versions whose internal calls Take over was read and tried on (S794: v0.1.8's
// source and its install). Any other is refused, by name.
var t3TakeOverVersions = []string{"v0.1.8"}

// t3SessionShape is a Claude Code session id as T3 Code resumes one.
var t3SessionShape = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// t3Session is a hire's Claude Code session: its id and its transcript, as its hooks said.
type t3Session struct{ ID, Transcript string }

// t3NamesSession is whether a command line names session anywhere (claude --resume <id>, a tail of its file…).
func t3NamesSession(args []string, session string) bool {
	return session != "" && slices.ContainsFunc(args, func(arg string) bool { return strings.Contains(arg, session) })
}

// t3TakeOverGate is why nothing can be taken over or handed back now, in one sentence, or "".
func t3TakeOverGate(on bool, status t3Status) string {
	switch {
	case !on:
		return "T3 Code is off in Settings: turn it on to take a hire over in T3 Code."
	case status.State == t3None || status.State == "":
		return "Install T3 Code and its t3 command to take a hire over in T3 Code (t3.codes)."
	case status.State == t3AppOnlyIs:
		return "Taking a hire over in T3 Code needs its t3 command: in T3 Code, open Settings → About and install it."
	case status.Version == "":
		return "Smolcorp couldn't read t3's version, so it won't take a hire over in T3 Code."
	case !slices.Contains(t3TakeOverVersions, status.Version):
		return "Take over uses T3 Code's internal calls, tried on t3 " + strings.Join(t3TakeOverVersions, ", ") + " only, and this is t3 " + status.Version + ", so Smolcorp won't use them."
	}
	return ""
}

// t3TakeOverRefusal is why hire h can't be taken over, whatever's installed, or "". session is its Claude Code
// session as its hooks said; home, your home folder (T3 Code's agent works on ~/.claude's account).
func t3TakeOverRefusal(h Hire, session t3Session, home string, testCopy bool) string {
	name := calledHire(h)
	switch {
	case testCopy:
		return "A test copy doesn't take hires over in T3 Code: that's your real T3 Code."
	case !isOpen(h):
		return name + " is already gone."
	case h.Engine == t3Engine:
		return name + " already runs in T3 Code."
	case h.T3Session != "":
		return name + " is waiting to be handed back from T3 Code: hand it back first."
	case h.Role == gmRole:
		return "The General Manager isn't taken over in T3 Code."
	// T3 Code's agent works on your Claude sign-in, and Hand back resumes on the default account: an API-key hire
	// would come back on your subscription (RMSY S1).
	case h.Account == apiKeyAccountName:
		return name + " works on the API-key account, and T3 Code's agent works on your Claude account, so it can't take this session over."
	case h.ViaLauncher:
		return name + " runs in a window of Smolcorp's launcher: Take over reaches only a hire in a tmux session of its own, for now."
	case h.TmuxSocket == "" || !strings.HasPrefix(filepath.Base(h.TmuxSocket), hireSocketPrefix):
		return "Only a hire Smolcorp runs in a tmux session of its own can be taken over in T3 Code, and " + name + " isn't one."
	case h.Worktree.none():
		return name + " has no worktree of its own, and in T3 Code its fence stays on one, so it can't be taken over."
	// Where the hire's session started: its folder is the project (as the Mac's registry), so the
	// session's folder is the worktree plus the folder's place in the project (storedStart). Compared as stored.
	case plainPath(filepath.Clean(h.storedStart())) != plainPath(filepath.Clean(h.Worktree.storedOnly())):
		return name + " works in a folder inside its worktree, and T3 Code takes over only a session started at a project's top."
	case session.ID == "":
		return "Smolcorp hasn't heard from " + name + "'s Claude Code yet, so it doesn't know which session to hand over."
	case !t3SessionShape.MatchString(session.ID):
		return name + "'s session id isn't one T3 Code resumes, so it can't be taken over."
	case !t3OnDefaultAccount(h, session, home):
		return name + " works on another Claude account, and T3 Code's agent works on your default one, so it can't take this session over."
	// Hand back goes on only from a checked copy in the desk's own Claude folder (FXGMRES-AGENTMODER1 N2): one hired
	// before SA-X8 has none, so it would come back to nothing (RT126GMRES-AGENTMODER1 N3).
	case !t3HasOwnClaude(h):
		return name + " was hired before Smolcorp gave each hire a Claude folder of its own, and Hand back goes on only from a session there, so it can't be taken over: fire it and hire it again first."
	}
	return ""
}

// t3HasOwnClaude is whether hire h has a Claude folder of its own (SA-X8), where Hand back's resume goes on.
func t3HasOwnClaude(h Hire) bool {
	_, own := deskOwnClaude(h.ID)
	return own
}

// t3LetGoUnresumed is whether hire h, taken over, was let go from T3 Code by a Hand back that couldn't resume it, as it
// has no Claude folder of its own (t3NoOwnClaude, a desk taken over before Take over refused those, or one whose own
// folder went missing): that Hand back's own mark (T3LetGo) says so, and nothing else does. A Take over stopped part
// way leaves its session, its transcript, Take over's copy, and no engine or thread on record, which a look at those
// fields alone could take for let go once the desk's own folder is gone (RT126GMRES-AGENTMODER3 N1): it waits for
// Hand back. Nothing of T3 Code's is on record any more (no engine, no thread). Its fire goes ahead, as any stopped
// desk's; Hand back has nothing more to do for it, until its own folder is back.
func t3LetGoUnresumed(h Hire) bool {
	return h.T3Session != "" && h.T3LetGo && h.Engine == "" && h.T3Thread == "" && !t3HasOwnClaude(h)
}

// t3TakingOver is whether a Take over holds hire id right now (firing.takingOver): Setup's fire and the registry edit
// refuse it then (t3BeingTakenOver).
func t3TakingOver(id string) bool {
	firing.Lock()
	defer firing.Unlock()
	return firing.takingOver[id]
}

// t3LetGoCopyKept are the words a let-go desk's fire adds (t3LetGoUnresumed) when Take over's copy is on record: it is
// taken away only from a desk with its own Claude folder there (t3TakeOversCopy), and a let-go desk has none, so it
// stays in ~/.claude, and the owner is told where. "" when there's no copy on record.
func t3LetGoCopyKept(h Hire) string {
	if !h.T3Copied || h.T3Transcript == "" {
		return ""
	}
	return "Take over's copy of " + calledHire(h) + "'s session stays in ~/.claude (" + shownInWords(filepath.Clean(h.T3Transcript)) +
		"): Smolcorp takes it away only while the desk's own Claude folder is there. Remove it yourself if you don't need it."
}

// t3NoOwnClaude is a resume refused because the desk has no Claude folder of its own (one hired before SA-X8), as Hand
// back says it. Take over refuses such a desk now (t3TakeOverRefusal); one taken over before is let go from T3 Code by
// Hand back, which then says this (t3LetGoWords), and its fire goes ahead (t3LetGoUnresumed).
const t3NoOwnClaude = "it has no Claude folder of its own, and Smolcorp checks a session it goes on with only there. " +
	"Fire it (its conversation stays in ~/.claude) and hire it again."

// errT3NoOwnClaude is t3NoOwnClaude as the resume's error, which Hand back knows.
var errT3NoOwnClaude = errors.New(t3NoOwnClaude)

// t3StartFresh is what to do for a hire Hand back can't go on from its session for: fire it and hire it again.
const t3StartFresh = " To start fresh, fire it and hire it again."

// errT3HeldCall is a resume refused because its session stopped on a call held for an answer (resumeOwnHeld): handing
// it back again finds the same call, so Hand back says to start fresh, and not to retry.
var errT3HeldCall = errors.New(resumeOwnHeld + t3StartFresh)

// t3LetGoWords are Hand back's words for hire h, let go from T3 Code but not resumed (t3LetGoUnresumed).
func t3LetGoWords(h Hire) string {
	return "T3 Code let go of " + calledHire(h) + ", but it wasn't resumed: " + t3NoOwnClaude
}

// t3OnDefaultAccount is whether session's transcript is the default account's: in ~/.claude/projects/<folder>/<id>.jsonl,
// the only place T3 Code's import looks in, or in hire h's own Claude folder (SA-X8) when h works on the default
// account, from where Take over copies it there (t3CopyIn).
func t3OnDefaultAccount(h Hire, session t3Session, home string) bool {
	transcript := filepath.Clean(session.Transcript)
	if session.Transcript == "" || home == "" || filepath.Base(transcript) != session.ID+".jsonl" {
		return false
	}
	if filepath.Dir(filepath.Dir(transcript)) == t3OwnersProjects(home) {
		return true
	}
	return t3InOwnClaude(h, transcript) && (h.Account == "" || h.Account == claudeDefaultName)
}

// t3OwnersProjects is where the default account keeps its sessions' transcripts, one folder per project.
func t3OwnersProjects(home string) string {
	return filepath.Join(filepath.Clean(home), ".claude", "projects")
}

// t3InOwnClaude is whether transcript is in hire h's own Claude folder (SA-X8), as Claude Code lays one out there:
// hires/<id>/claude/projects/<folder>/<name>.jsonl, the folder one plain name.
func t3InOwnClaude(h Hire, transcript string) bool {
	place := transcriptPlace(transcript)
	_, own := deskOwnClaude(h.ID)
	return own && isDeskClaudePlace(place) && filepath.Base(filepath.Dir(place)) == h.ID && oneName(filepath.Base(filepath.Dir(transcript)))
}

// t3OwnersCopy is where Take over copies a transcript from a desk's own Claude folder: the same project's folder and
// name, in ~/.claude/projects, where T3 Code's import finds it and its agent goes on writing it.
func t3OwnersCopy(home, transcript string) string {
	transcript = filepath.Clean(transcript)
	return filepath.Join(t3OwnersProjects(home), filepath.Base(filepath.Dir(transcript)), filepath.Base(transcript))
}

// errT3Copy is a transcript Take over or Hand back didn't copy, with the reason as the answer says it.
type errT3Copy string

func (e errT3Copy) Error() string { return string(e) }

// t3CopyIn copies the transcript at from, a desk's own (read through the core's reader: no link, one name, a plain
// file), to to in your ~/.claude, never over a file that's there.
func t3CopyIn(from, to string) error {
	source, _, err := openTranscript(from)
	if err != nil {
		return errT3Copy("it isn't a plain file of the desk's own")
	}
	defer source.Close()
	if os.MkdirAll(filepath.Dir(to), 0o700) != nil {
		return errT3Copy("its folder in ~/.claude couldn't be made")
	}
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errT3Copy("a file is already there, or it couldn't be written")
	}
	_, err = io.Copy(out, source)
	if closed := out.Close(); err == nil {
		err = closed
	}
	if err != nil {
		_ = os.Remove(to)
		return errT3Copy("it couldn't be written")
	}
	return nil
}

// t3TakeOversCopy is the copy Take over made of hire h's transcript (t3CopyIn), "" when it made none: h.T3Transcript in
// ~/.claude/projects, for a hire with a Claude folder of its own, and only when the registry says Take over made it
// (T3Copied). Where a transcript is never says so on its own: a desk given its own folder later (a restart that makes
// it anew, SA-X14) while its session is still on ~/.claude must never have that transcript moved (RT126SAX9R2 F2).
// So that copy can be taken away (t3DropCopy) only while the desk's own folder is there. With that folder gone, Hand
// back lets the desk go (t3LetGoUnresumed), and its fire can't take the copy away: it stays in ~/.claude, on record,
// and the fire's answer says so, with where (t3LetGoCopyKept). Only a Hand back once that folder is back takes it
// away (RT126GMRES-AGENTMODER3 O3).
func t3TakeOversCopy(h Hire, home string) string {
	_, ok := deskOwnClaude(h.ID)
	copied := filepath.Clean(h.T3Transcript)
	if !ok || !h.T3Copied || h.T3Transcript == "" || home == "" || filepath.Dir(filepath.Dir(copied)) != t3OwnersProjects(home) || !oneName(filepath.Base(filepath.Dir(copied))) {
		return ""
	}
	return copied
}

// t3BringBack puts the session T3 Code wrote back in hire h's own Claude folder, where its resume finds it: only when
// Take over made a copy (t3TakeOversCopy). The desk wrote its folder, links too: it's written through an os.Root of it,
// under a new name first, then renamed over the old transcript, so a link there is replaced, never followed out of it.
// The copy stays until the resume has run and its save is written (t3DropCopy): a Hand back again after a resume that
// failed finds it, quiet, and brings it back again over the same file (RT126SAX9 B1).
func t3BringBack(h Hire, home string) error {
	own, _ := deskOwnClaude(h.ID)
	copied := t3TakeOversCopy(h, home)
	if copied == "" {
		return nil
	}
	project, name := filepath.Base(filepath.Dir(copied)), filepath.Base(copied)
	source, _, err := openHireFile(t3OwnersProjects(home), copied)
	if err != nil {
		return errT3Copy("the session T3 Code wrote isn't a plain file in ~/.claude")
	}
	defer source.Close()
	root, err := os.OpenRoot(own)
	if err != nil {
		return errT3Copy("its own Claude folder couldn't be opened")
	}
	defer root.Close()
	folder := filepath.Join("projects", project)
	temp := filepath.Join(folder, "."+name+".handback")
	_ = root.Remove(temp)
	if root.MkdirAll(folder, 0o700) != nil {
		return errT3Copy("its project's folder in its own Claude folder couldn't be made")
	}
	out, err := root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errT3Copy("its own Claude folder couldn't be written")
	}
	_, err = io.Copy(out, source)
	if closed := out.Close(); err == nil {
		err = closed
	}
	if err == nil {
		err = root.Rename(temp, filepath.Join(folder, name))
	}
	if err != nil {
		_ = root.Remove(temp)
		return errT3Copy("its own Claude folder couldn't be written")
	}
	return nil
}

// t3BroughtBack is hire h's transcript in its own Claude folder when Take over's copy of it (t3TakeOversCopy) is gone
// and the desk's own file is there, a plain file in its folder: a Hand back whose resume failed brought the copy back
// already (4c), and the copy was then removed by hand. Hand back again goes on from the desk's own file, as if brought
// back, instead of refusing every time while Fire waits for it (RT126SAX9R2 F1). "" otherwise.
func t3BroughtBack(h Hire, home string) string {
	copied := t3TakeOversCopy(h, home)
	if copied == "" {
		return ""
	}
	if _, err := os.Lstat(copied); !errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	own, _ := deskOwnClaude(h.ID)
	root, err := os.OpenRoot(own)
	if err != nil {
		return ""
	}
	defer root.Close()
	inOwn := filepath.Join("projects", filepath.Base(filepath.Dir(copied)), filepath.Base(copied))
	if info, err := root.Lstat(inOwn); err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return filepath.Join(own, inOwn)
}

// t3DropCopy takes Take over's copy of hire h's transcript away, once its session is resumed and the registry no
// longer names the copy: the next Take over makes it new (t3CopyIn never writes over a file).
func t3DropCopy(h Hire, home string) {
	if copied := t3TakeOversCopy(h, home); copied != "" {
		_ = os.Remove(copied)
	}
}

// t3Handing is what Take over and Hand back use besides the hire: tests give their own.
type t3Handing struct {
	Machine t3Machine
	Git     gitRunner
	// Call is one call of T3 Code's internal API (t3Call).
	Call func(program, method string, payload map[string]any) (map[string]any, error)
	// NoCalls: Call isn't used, as T3 Code is off or t3 isn't the version Take over was tried on (Hand back's
	// fallback, RM5b S4).
	NoCalls bool
	// Holding is the processes that name session or work in folder (processesHolding); false when it can't look.
	Holding func(folder, session string) ([]int, bool)
	Name    func(int) string
	Stat    func(string) (os.FileInfo, error)
	Pause   func(time.Duration)
	Now     func() time.Time
	// Fence is the hire's fence (t3FenceSettings).
	Fence func() (map[string]any, error)
	// Stop ends the hire's Claude Code (session) in its own tmux, as a fire would without force: an error says why not.
	Stop func(h Hire, session string) error
	// Resume starts `claude --resume <session>` in the hire's own tmux, with its own settings in its command line:
	// where it runs, for the registry.
	Resume func(h Hire, session string) (t3Resumed, error)
	// Save changes hire id's row in the registry: an error when it couldn't be written, or the row is gone or no
	// longer open (fired or failed meanwhile).
	Save func(id string, change func(*Hire)) error
}

// t3SaveMost is how many times the registry is tried right after the stop (RM5b S2).
const t3SaveMost = 3

// t3SaveTries runs save up to t3SaveMost times, a moment apart: whether it was saved.
func t3SaveTries(ways t3Handing, save func() error) bool {
	for try := 1; ; try++ {
		if save() == nil {
			return true
		}
		if try == t3SaveMost {
			return false
		}
		ways.Pause(200 * time.Millisecond)
	}
}

// t3UnsavedAfterStop is what to do when hire h was stopped but the registry couldn't be written, so Hand back
// isn't offered: fire it and hire again. Never a bare claude --resume (RM5b S2), and never a start from a settings
// file: since 1.26 a desk's settings are in its command line alone, and a file in its folder is one a hire could
// have written (SANDBOX-PLAN g2, RT126SG1 B3).
func t3UnsavedAfterStop(h Hire) string {
	return calledHire(h) + " was stopped, but the registry couldn't be written, so nothing went to T3 Code. Fire it and hire again."
}

func t3CantLook(name string) string {
	return "Smolcorp can't see which processes hold " + name + "'s session on this " + t3Here() + ", so nothing was changed: two agents on one session lose turns silently."
}

// t3StillHeld names what still holds a session: up to five processes, by name where it's known.
func t3StillHeld(pids []int, name func(int) string) string {
	var named []string
	for _, pid := range pids[:min(len(pids), 5)] {
		if called := name(pid); called != "" {
			named = append(named, called+", PID "+strconv.Itoa(pid))
		} else {
			named = append(named, "PID "+strconv.Itoa(pid))
		}
	}
	return strings.Join(named, "; ")
}

// t3WaitFree waits up to t3LeaveWithin for nothing to hold session or work in folder: what still does, and
// whether it could look at all.
func t3WaitFree(folder, session string, ways t3Handing) ([]int, bool) {
	end := ways.Now().Add(t3LeaveWithin)
	still, looked := ways.Holding(folder, session)
	for looked && len(still) > 0 && ways.Now().Before(end) {
		ways.Pause(500 * time.Millisecond)
		still, looked = ways.Holding(folder, session)
	}
	return still, looked
}

// t3Quiet is whether transcript is there and isn't being written: the same size and time, t3QuietFor apart.
func t3Quiet(transcript string, ways t3Handing) bool {
	before, err := ways.Stat(transcript)
	if err != nil {
		return false
	}
	ways.Pause(t3QuietFor)
	after, err := ways.Stat(transcript)
	return err == nil && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

// t3TreeRefusal is the start of Take over's refusal for why (t3TreeCheck): the rest says what was done.
func t3TreeRefusal(name, why string) string {
	return name + "'s worktree isn't as Smolcorp made it (" + why + "), and in T3 Code your own git runs there, outside any sandbox,"
}

// t3TreeTurnedWords are why hire h, whose worktree failed its check (hireTreeTurned), wasn't done (taken over, handed
// back), and that the step (Take over, Hand back) changed nothing.
func t3TreeTurnedWords(h Hire, done, step string) string {
	return calledHire(h) + "'s worktree, " + shownPath(h.Worktree.storedOnly()) + ", was moved or replaced since it was hired, so it wasn't " +
		done + ", and " + step + " changed nothing."
}

// t3TakeOver takes hire h over in T3 Code, its session being session; it runs git, t3 and T3 Code's internal
// import. The thread T3 Code runs it in, or a refusal. h has passed t3TakeOverRefusal and the gate.
func t3TakeOver(h Hire, session t3Session, ways t3Handing) (string, error) {
	thread, _, err := t3TakeOverSaid(h, session, ways)
	return thread, err
}

// t3TakeOverSaid is t3TakeOver, with what the core's look at a Linux desk's places no mount holds found and did
// (said, deskKept), for Take over's answer.
func t3TakeOverSaid(h Hire, session t3Session, ways t3Handing) (thread, said string, err error) {
	name := calledHire(h)
	// Its worktree as a start checks it, first: before the hooks look, the Stop, or anything at its path. One moved or
	// replaced since its hire (a GM's link to a folder of its own) would have git, the fence and T3 Code act where the
	// link leads (FXGMHIRENOGIT126R7, B1).
	if hireTreeTurned(h) {
		return "", "", t3Refused(http.StatusConflict, t3TreeTurnedWords(h, "taken over", "Take over")+" Fire it, then hire it again.")
	}
	// Every act below is at the tree as the accessor gives it, checked (FXCOREWORKTREES126).
	tree, err := h.checkedTree()
	if err != nil {
		return "", "", t3Refused(http.StatusConflict, t3TreeTurnedWords(h, "taken over", "Take over")+" Fire it, then hire it again.")
	}
	git := ways.Git
	if git == nil {
		git = runGit
	}
	program := t3Program(ways.Machine)
	if program == "" {
		return "", "", t3Refused(http.StatusConflict, "T3 Code's t3 command isn't there, so nothing was changed.")
	}
	fence := filepath.Join(tree, filepath.FromSlash(t3FenceName))
	if _, err := os.Lstat(fence); err == nil {
		return "", "", t3Refused(http.StatusConflict, "This repository keeps its own "+t3FenceName+", so Smolcorp can't put "+name+"'s fence there, and nothing was changed.")
	}
	if t3HooksSwitchedOff(tree, git) {
		return "", "", t3Refused(http.StatusConflict, t3HooksOff)
	}
	if _, looked := ways.Holding(tree, session.ID); !looked {
		return "", "", t3Refused(http.StatusConflict, t3CantLook(name))
	}
	settings, err := ways.Fence()
	if err != nil {
		return "", "", t3Refused(http.StatusInternalServerError, name+"'s fence couldn't be made, so nothing was changed.")
	}
	// 1. Its Claude Code stopped in its tmux, as a fire would without force.
	if err := ways.Stop(h, session.ID); err != nil {
		return "", "", err
	}
	// From here it's on record as taken over: whatever stops part way is handed back, never lost.
	h.T3Session, h.T3Transcript, h.T3Copied, h.T3LetGo = session.ID, session.Transcript, false, false
	if !t3SaveTries(ways, func() error {
		// It leaves its sandbox with its worktree (C6): untagged until Hand back resumes it in one.
		return ways.Save(h.ID, func(r *Hire) {
			r.T3Session, r.T3Transcript, r.T3Copied, r.T3LetGo, r.Sandboxed = session.ID, session.Transcript, false, false, false
		})
	}) {
		return "", "", t3Refused(http.StatusInternalServerError, t3UnsavedAfterStop(h))
	}
	// What step 2b put back, said in every refusal after it, with what Hand back said: no later look finds it again
	// (RT126L1GUARD1FIRE B1).
	wasPutBack := ""
	giveBack := func(status int, why string) (string, string, error) {
		h.Engine = ""
		note, err := t3HandBack(h, ways)
		if err != nil {
			why += " Then handing it back didn't finish either: " + err.Error()
		} else {
			why += " Nothing stayed in T3 Code, and " + name + " was resumed in its tmux session."
		}
		return "", "", t3Refused(status, joinNote(why, joinNote(wasPutBack, note)))
	}
	// 2. Nothing else holds its session, nor works in its worktree.
	if still, looked := t3WaitFree(tree, session.ID, ways); !looked || len(still) > 0 {
		why := t3CantLook(name)
		if looked {
			why = name + " was stopped, but a process still holds its session or works in its worktree (" + t3StillHeld(still, ways.Name) + "), so it wasn't handed to T3 Code."
		}
		return "", "", t3Refused(http.StatusConflict, why+" Hand it back once that's closed.")
	}
	// 2b. A Linux desk's places no mount holds, now that it's stopped (L1GUARD1FIRE): T3 Code's agent is your own
	// Claude Code, which reads its .claude and its git. What its guard stopped it for is put back before T3 Code hears
	// of it, and Take over's answer says what was found; it isn't handed over only when something can't be put back.
	// It comes before 2c's listing, so what is listed and held for you is what T3 Code will read.
	changes, refused := deskKept(h, "handed to T3 Code")
	if refused != "" {
		return giveBack(http.StatusConflict, refused)
	}
	said, wasPutBack = keptSaid(h, changes), keptSaid(h, keptOnce(changes, nil))
	// 2b'. A desk with its own Claude folder (SA-X8) keeps its transcript there, and T3 Code's import looks in ~/.claude
	// alone: it's copied there, never over a file that's there. That copy is the one T3 Code goes on writing, and the
	// one Hand back brings back (t3BringBack), so it goes on record, as Take over's copy (T3Copied), in one save; Hand
	// back takes it away once the desk is resumed.
	if t3InOwnClaude(h, session.Transcript) {
		copied := t3OwnersCopy(ways.Machine.Home, session.Transcript)
		if err := t3CopyIn(session.Transcript, copied); err != nil {
			return giveBack(http.StatusConflict, name+"'s session couldn't be copied where T3 Code looks for it ("+err.Error()+"), so it wasn't handed over.")
		}
		if !t3SaveTries(ways, func() error {
			return ways.Save(h.ID, func(r *Hire) { r.T3Transcript, r.T3Copied = copied, true })
		}) {
			_ = os.Remove(copied)
			return giveBack(http.StatusInternalServerError, "The registry couldn't be written, so "+name+" wasn't handed over.")
		}
		h.T3Transcript, h.T3Copied = copied, true
	}
	// 2c. What it made named .claude or .mcp.json in its worktree is listed and held for you, now that it's stopped,
	// with what other hires left around it: T3 Code's agent is your own Claude Code, which reads them (CLAUDEPLANT1).
	if why := claudeGate(tree, append([]Hire{h}, officeHires()...)); why != "" {
		return giveBack(http.StatusConflict, why)
	}
	// 2d. Its worktree as Smolcorp made it, for your own git there (C6): looked at now that nothing works in it, and
	// after 2b put back what a Linux desk's guard stopped it for, so what T3 Code's git will read is what's checked.
	if why := t3TreeCheck(h); why != "" {
		return giveBack(http.StatusConflict, t3TreeRefusal(name, why)+" so it wasn't handed to T3 Code.")
	}
	// 3. The fence on its worktree, kept out of git, before T3 Code hears of the folder.
	if !t3WriteFence(settings, fence) || !t3Exclude(tree, git) {
		return giveBack(http.StatusInternalServerError, name+"'s fence couldn't be put on its worktree, so it wasn't handed to T3 Code.")
	}
	// 4. The worktree as a T3 project of its own.
	title := calledHire(h) + " · " + h.Branch
	added := ways.Machine.Run(program, []string{"project", "add", tree, "--title", title}, t3Within)
	project := ""
	if added.Ended && added.Code == 0 {
		project = t3AddedProject(added.Output, tree)
	}
	thread = t3ImportedThread + session.ID
	if project == "" {
		// Added but not as asked, or no answer (T3 Code may have added it): taken back as Smolcorp's. Only a project
		// T3 Code refused to add (one already there, someone else's) is left alone. Its thread goes on record first,
		// as below: if the Hand back stops too, the next one still removes the project (RM5c2 S1).
		if !added.Ended || added.Code == 0 {
			h.T3Thread = thread
			if !t3SaveTries(ways, func() error { return ways.Save(h.ID, func(r *Hire) { r.T3Thread = thread }) }) {
				return giveBack(http.StatusBadGateway, "T3 Code didn't add "+name+"'s worktree as its own project ("+t3Said(added)+"), so it wasn't handed over. The registry couldn't be written either: if T3 Code has a project for it, remove \""+title+"\" in T3 Code.")
			}
		}
		return giveBack(http.StatusBadGateway, "T3 Code didn't add "+name+"'s worktree as its own project ("+t3Said(added)+"), so it wasn't handed over.")
	}
	// The project is Smolcorp's: Hand back removes it (it never removes a project it didn't add). Its thread goes
	// on record before T3 Code is asked anything more, and in the last save too: a thread only in memory is a
	// project Hand back wouldn't know to remove (RM5c B1). Not written: handed back at once, from h.
	h.T3Thread = thread
	if !t3SaveTries(ways, func() error { return ways.Save(h.ID, func(r *Hire) { r.T3Thread = thread }) }) {
		return giveBack(http.StatusInternalServerError, "The registry couldn't be written, so "+name+" wasn't handed over.")
	}
	if !t3FenceHolds(fence, settings) {
		return giveBack(http.StatusConflict, name+"'s fence was gone or changed before T3 Code took the session, so it wasn't handed over.")
	}
	// 5. THAT session imported, by T3 Code's internal import, into the project just added.
	if _, err := ways.Call(program, "agentSessions.import", map[string]any{"projectId": project, "expectedWorkspaceRoot": tree}); err != nil {
		return giveBack(http.StatusBadGateway, "T3 Code didn't import "+name+"'s session: "+err.Error()+".")
	}
	shown := t3Show(thread, program, ways.Machine)
	if shown == nil {
		return giveBack(http.StatusBadGateway, "T3 Code didn't show "+name+"'s session as its thread after the import, so it wasn't handed over.")
	}
	if in, _ := shown["projectId"].(string); in != project {
		return giveBack(http.StatusBadGateway, "T3 Code put "+name+"'s session in another project, not its worktree's, so it wasn't handed over.")
	}
	if _, elsewhere := shown["worktreePath"].(string); elsewhere {
		return giveBack(http.StatusBadGateway, "T3 Code gave "+name+"'s session a worktree of its own, not the hire's, so it wasn't handed over.")
	}
	if !t3FenceHolds(fence, settings) {
		return giveBack(http.StatusConflict, name+"'s fence was gone or changed as T3 Code took the session, so it was handed back.")
	}
	link, _ := shown["link"].(string)
	// 6. A T3 desk now: the lane's follow, card and Let go.
	if ways.Save(h.ID, func(r *Hire) { r.Engine, r.T3Thread, r.T3Link, r.State = t3Engine, thread, link, "idle" }) != nil {
		return giveBack(http.StatusInternalServerError, "The registry couldn't be written, so "+name+" wasn't handed over.")
	}
	return thread, said, nil
}

// t3HandBack gives hire h back to its own tmux session: T3 Code's hold released and its project removed (only one
// Take over added, which recorded its thread), the hard check, the fence off, then its session resumed. A note
// when its fence couldn't be taken off, or a refusal. h has T3Session set.
func t3HandBack(h Hire, ways t3Handing) (string, error) {
	name := calledHire(h)
	if t3LetGoUnresumed(h) {
		return "", t3Refused(http.StatusConflict, t3LetGoWords(h))
	}
	// Its worktree as a start checks it, first, as Take over does: the fence is taken off and the session resumed at
	// its path, so one moved or replaced since its hire is left as it is, and so is T3 Code's project for it, which
	// you remove there. This also holds Take over's own undo (giveBack) when the tree turned during it.
	if hireTreeTurned(h) {
		return "", t3Refused(http.StatusConflict, t3TreeTurnedWords(h, "handed back", "Hand back")+
			" If T3 Code has a project \""+name+" · "+h.Branch+"\" for it, remove it there yourself.")
	}
	// Every act below is at the tree as the accessor gives it, checked (FXCOREWORKTREES126).
	tree, err := h.checkedTree()
	if err != nil {
		return "", t3Refused(http.StatusConflict, t3TreeTurnedWords(h, "handed back", "Hand back")+
			" If T3 Code has a project \""+name+" · "+h.Branch+"\" for it, remove it there yourself.")
	}
	session := h.T3Session
	// Nothing of T3 Code's on record already: an earlier Hand back may have resumed it, and Smolcorp restarted before
	// that was saved. Its own Claude Code then holds the session, which the hard check below finds (O2's words).
	resumedBefore := h.Engine == "" && h.T3Thread == ""
	program := t3Program(ways.Machine)
	if program == "" {
		return "", t3Refused(http.StatusConflict, "Handing "+name+" back needs T3 Code's t3 command, to remove its project there, and it isn't there, so nothing was changed: in T3 Code, open Settings → About and install it, then hand back again.")
	}
	if _, looked := ways.Holding(tree, session); !looked {
		return "", t3Refused(http.StatusConflict, t3CantLook(name))
	}
	if h.T3Thread != "" {
		// 1. T3 Code lets go of the session: its own Force stop, while its internal calls may be used (T3 Code on,
		// the version Take over was tried on). When they may not, or its server doesn't answer (its app closed),
		// the project's removal below ends T3 Code's agent for it all the same (T797a), and the hard check after it
		// is the guard (RM5b S4). Only an answer that says part of it is still held stops here.
		if !ways.NoCalls {
			value, err := ways.Call(program, "orchestration.forceStopThread", map[string]any{"threadId": h.T3Thread})
			if outcome, _ := value["outcome"].(string); err == nil && !slices.Contains([]string{"killed", "released", "releasing"}, outcome) {
				return "", t3Refused(http.StatusConflict, "T3 Code stopped only part of what holds "+name+"'s session ("+cmpOr(outcome, "it didn't say")+"), so it wasn't handed back.")
			}
		}
		// 2. Its project removed, so no thread of T3 Code's is left that could open the session again.
		removed := ways.Machine.Run(program, []string{"project", "remove", tree, "--force"}, t3Within)
		if !(removed.Ended && removed.Code == 0) && !t3NoProject(removed) {
			return "", t3Refused(http.StatusBadGateway, "T3 Code didn't remove "+name+"'s project ("+t3Said(removed)+"), so it wasn't handed back: T3 Code could still open its session.")
		}
		// Unwritten, the registry keeps a thread whose project is gone: harmless, as the next Hand back's removal
		// finds no project (t3NoProject), and step 4's save clears it before any resume.
		h.T3Thread = ""
		_ = ways.Save(h.ID, func(r *Hire) { r.T3Thread, r.T3Link = "", "" })
	}
	// 3. The hard check: nothing holds the session or works in the worktree, and nothing writes its transcript.
	still, looked := t3WaitFree(tree, session, ways)
	// Take over's copy gone, the desk's own file there: already brought back, so that's the file looked at (F1).
	transcript, broughtBack := h.T3Transcript, ""
	if looked && len(still) == 0 {
		broughtBack = t3BroughtBack(h, ways.Machine.Home)
	}
	if broughtBack != "" {
		transcript = broughtBack
	}
	switch {
	case !looked:
		return "", t3Refused(http.StatusConflict, t3CantLook(name))
	case len(still) > 0:
		words := "A process still holds " + name + "'s session or works in its worktree (" + t3StillHeld(still, ways.Name) + "), so it wasn't resumed: two agents on one session lose turns silently. If that's yours, close it and hand back again."
		if resumedBefore {
			// RT126GMRES-AGENTMODER1 O2: its own fork can't be told from another holder once this run's note is gone.
			words += " It may be " + name + " itself, resumed by an earlier Hand back whose last save was lost when Smolcorp restarted: then stop " + name + " (Open a window in Setup, type /exit there) and hand back again."
		}
		return "", t3Refused(http.StatusConflict, words)
	case !t3Quiet(transcript, ways):
		return "", t3Refused(http.StatusConflict, name+"'s session is still being written, or its file is gone, so it wasn't resumed.")
	}
	// 4. The fence off the worktree: in its tmux session, its own settings file is its fence.
	fenceNote := ""
	fence := filepath.Join(tree, filepath.FromSlash(t3FenceName))
	if !t3RemoveFence(fence, filepath.Dir(fence)) {
		fenceNote = t3FenceKept(h)
	}
	// 4b. A Linux desk's places no mount holds, before its session is resumed (L1GUARD1FIRE), the fence off first: what
	// its guard stopped it for is put back, and what changed while T3 Code had it (your own Claude Code) is left as it
	// is, and said. When something can't be put back, it isn't resumed.
	changes, refused := deskKept(h, "resumed")
	if refused != "" {
		return "", t3Refused(http.StatusConflict, refused)
	}
	// What it put back is said in a refusal after it too: no later look finds it again (RT126L1GUARD1FIRE B1).
	said := keptSaid(h, changes)
	// 4c. The session T3 Code wrote, back in its own Claude folder (SA-X8), where its resume finds it; unless it's there
	// already and Take over's copy is gone (F1): then it goes on from that file, and the answer says so.
	note := joinNote(said, fenceNote)
	if broughtBack != "" {
		note = joinNote(note, name+"'s session was no longer in ~/.claude, so it went on from the file in its own Claude folder.")
	} else if err := t3BringBack(h, ways.Machine.Home); err != nil {
		return "", t3Refused(http.StatusConflict, joinNote(name+"'s session couldn't be brought back to its own Claude folder ("+err.Error()+"), so it wasn't resumed. Hand it back again to retry.", said))
	}
	if ways.Save(h.ID, func(r *Hire) { r.Engine, r.T3Thread, r.T3Link, r.T3Floor, r.T3Desk = "", "", "", nil, nil }) != nil {
		return "", t3Refused(http.StatusInternalServerError, joinNote("The registry couldn't be written, so "+name+" wasn't resumed.", said))
	}
	// 5. Its session resumed in its own tmux session, with its own settings file: from a checked copy, forked, so under
	// a session of its own (t3ResumeInTmux), which a Hand back again finds as its own (t3AlreadyResumed).
	resumed, err := ways.Resume(h, session)
	if errors.Is(err, errT3NoOwnClaude) {
		// Hired before SA-X8 and taken over before Take over refused such a desk: T3 Code has let go of it, and it is
		// fired from here, its conversation left in ~/.claude. Its own mark says so (T3LetGo, t3LetGoUnresumed): handing
		// it back again only says this again. Unsaved, the next Hand back comes here again. Its transcript is cleared,
		// unless it is Take over's copy (a desk whose own folder went missing since), which stays on record in its own
		// fields (T3Transcript, T3Copied) so it can still be taken away: by a Hand back once that folder is back, which
		// then resumes it (RT126GMRES-AGENTMODER2 O3).
		_ = t3SaveTries(ways, func() error {
			return ways.Save(h.ID, func(r *Hire) {
				r.T3LetGo = true
				if !r.T3Copied {
					r.T3Transcript = ""
				}
			})
		})
		return "", t3Refused(http.StatusConflict, joinNote(t3LetGoWords(h), note))
	}
	if errors.Is(err, errT3HeldCall) {
		return "", t3Refused(http.StatusConflict, joinNote(name+"'s session is free, but it wasn't resumed: "+err.Error(), said))
	}
	if err != nil {
		return "", t3Refused(http.StatusInternalServerError, joinNote(name+"'s session is free, but it couldn't be resumed: "+err.Error()+" Hand it back again to retry.", said))
	}
	t3HandedBack.note(h.ID, session)
	// Its socket as tmux spells it, as the engine keeps it, in the same checked save.
	if !t3SaveTries(ways, func() error {
		return ways.Save(h.ID, func(r *Hire) {
			r.T3Session, r.T3Transcript, r.T3Copied, r.T3LetGo, r.State = "", "", false, false, "working"
			if resumed.Socket != "" {
				// A new server, started by the tmux this system picks now (a sandboxed desk's, the bundled one, with its
				// server's pid as the core checked it: SA-M6): its row says so.
				r.TmuxSocket, r.TmuxProgram, r.TmuxServer, r.Sandboxed = resumed.Socket, resumed.Program, resumed.Server, resumed.Sandboxed
				r.StartDatabase = resumed.Database
				// Its new pane's process, the one this start made: what a respawn is told from (SA-M7).
				r.TmuxPane, r.TmuxPaneStarted, r.TmuxPaneID, r.Unguarded = resumed.Pane, resumed.PaneStarted, resumed.PaneID, ""
			}
		})
	}) {
		// It runs in its tmux; only the registry lags. Hand back again sees its own session there and clears it
		// (handBackFromT3), as nothing else would: Fire waits for Hand back (RM5c N2). Take over's copy stays till then.
		note = strings.TrimSpace(note + " " + t3ResumedUnsaved(name))
	} else {
		t3HandedBack.note(h.ID, "")
		t3DropCopy(h, ways.Machine.Home)
	}
	return note, nil
}

// t3HandedBack are the hires Hand back resumed in this run whose registry still names the session handed over, by
// hire: that session, which their fork goes on from under an id of its own (t3AlreadyResumed).
var t3HandedBack = &t3Resumes{by: map[string]string{}}

type t3Resumes struct {
	mu sync.Mutex
	by map[string]string
}

// note keeps session as the one hire id was resumed from; "" lets it go.
func (r *t3Resumes) note(id, session string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if session == "" {
		delete(r.by, id)
	} else {
		r.by[id] = session
	}
}

// of is the session hire id was resumed from in this run, "" for none.
func (r *t3Resumes) of(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.by[id]
}

// t3BeingTakenOver is a fire of hire h refused while it's being taken over in T3 Code.
func t3BeingTakenOver(h Hire) string {
	return calledHire(h) + " is being taken over in T3 Code right now, so it wasn't fired: try again once that's done."
}

// t3Resumed is where Hand back's resume runs (t3ResumeInTmux): its socket as tmux spells it, the tmux that started
// it, a sandboxed desk's server pid as the core checked it (SA-M6), and its pane's process (SA-M7).
type t3Resumed struct {
	Socket, Program string
	Server          int
	// Pane is the pid of the process tmux started for it, and PaneStarted when that started (processStartedAt); PaneID
	// its pane, as tmux named it.
	Pane        int
	PaneStarted int64
	PaneID      string
	// Sandboxed: resumed in its sandbox, as the engine's start would tag it (SA-X13); Database: whether that start
	// opened the local databases to it, for its row's StartDatabase (startDatabaseOf).
	Sandboxed bool
	Database  string
}

// t3ResumedUnsaved is what Hand back says when the hire was resumed but the registry still has it as handed over.
func t3ResumedUnsaved(name string) string {
	return name + " was resumed in its tmux session, but the registry couldn't be written, so Hand back is still offered: hand it back again to clear that."
}

// t3WindowRefusal is why a hire's window isn't left as it is for Take over, or "": only an idle one is.
func t3WindowRefusal(name string, state PaneState, readable bool) string {
	switch {
	case !readable:
		return "Couldn't tell what " + name + "'s window holds, so nothing was changed. Look at it first."
	case state == PaneIdle:
		return ""
	case state == PaneMenu:
		return name + " is waiting for an answer in its window: answer it there first. Nothing was changed."
	case state == PaneDraft:
		return name + " has something typed in its window that isn't sent: send or clear it first. Nothing was changed."
	case state == PaneBusy:
		return name + " is working right now: take it over once it's done. Nothing was changed."
	}
	return "Couldn't tell what " + name + "'s window holds, so nothing was changed. Look at it first."
}

// MARK: The deck

// t3SessionOf is hire h's Claude Code session: the one session at a tab of its own tmux socket, and its transcript.
// None, or more than one, is none: then nothing says which session is the hire's.
func (d *Deck) t3SessionOf(h Hire) t3Session {
	same := func(a, b string) bool {
		return a != "" && b != "" && filepath.Base(a) == filepath.Base(b) &&
			physical(filepath.Dir(filepath.Clean(a))) == physical(filepath.Dir(filepath.Clean(b)))
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	var found []*Session
	for _, s := range d.sessions.All() {
		if kind, _, socket := splitTab(s.Tab); kind == "tmux" && same(socket, h.TmuxSocket) {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		return t3Session{}
	}
	return t3Session{ID: found[0].ID, Transcript: found[0].Transcript}
}

// t3SaveOpen changes hire id's row in the registry, only while it's open: a row gone, or fired or failed meanwhile
// (a registry edit), is an error and is left as it is, so Take over never goes on with a hire that's gone (RM5b N4).
func t3SaveOpen(id string, change func(*Hire)) error {
	gone := false
	if err := updateRegistry(func(f *registryFile) {
		i := slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == id && isOpen(h) })
		if gone = i < 0; !gone {
			change(&f.hires[i])
		}
	}); err != nil {
		return err
	}
	if gone {
		return errors.New("that hire is gone from the registry")
	}
	return nil
}

// t3Stand's ways, for Take over and Hand back: tests replace them.
var t3HandingStand func(d *Deck, h Hire) t3Handing

// t3HandingFor is the ways for hire h: this computer's, or a test's.
func (d *Deck) t3HandingFor(h Hire) t3Handing {
	if t3HandingStand != nil {
		return t3HandingStand(d, h)
	}
	d.mu.Lock()
	saved := slices.Clone(d.config.ClaudeProfiles)
	d.mu.Unlock()
	machine := newT3Machine()
	return t3Handing{
		Machine: machine, Git: t3Stand.Git,
		Call: func(program, method string, payload map[string]any) (map[string]any, error) {
			return t3Call(machine, program, method, payload)
		},
		Holding: processesHolding, Name: processName, Stat: os.Stat, Pause: time.Sleep, Now: time.Now,
		Fence: func() (map[string]any, error) { return t3FenceSettings(h.ID, claudeDenyProfiles(saved)) },
		// Once it's seen gone, its desk's session ends: T3 Code's agent reports as the same session, and it's never
		// a terminal's desk (isT3HiresOwn). A resumed one comes back later, as a new desk.
		Stop: func(h Hire, session string) error {
			if err := d.t3StopInTmux(h); err != nil {
				return err
			}
			d.mu.Lock()
			d.sessions.end(session, nowMillis())
			d.changed()
			d.mu.Unlock()
			return nil
		},
		Resume: func(h Hire, session string) (t3Resumed, error) {
			return d.t3ResumeInTmux(h, session, claudeDenyProfiles(saved))
		},
		Save: t3SaveOpen,
	}
}

// takeOverIntoT3 is Take over in T3 Code for hire id, from Setup's team row or its desk's card: the gate, the
// refusals, then t3TakeOver, after any hire or let go under way. 200 with its thread, or why not.
func (d *Deck) takeOverIntoT3(id string) (int, any) {
	asked, found := registryHire(id)
	if id == "" || !found {
		return http.StatusNotFound, t3NotOnTeam
	}
	d.mu.Lock()
	on := t3CodeAllowed(d.config)
	d.mu.Unlock()
	ways := d.t3HandingFor(asked)
	if why := t3TakeOverGate(on, t3StatusNow(true, ways.Machine)); why != "" {
		return http.StatusConflict, why
	}
	session := d.t3SessionOf(asked)
	// The desk and the slot are let go by defer, so a panic inside t3TakeOver leaves neither held (FXTO2 N2).
	var thread, said string
	var err error
	func() {
		t3Desk.Lock()
		defer t3Desk.Unlock()
		// The hire held from fires until Take over is done: a fire under way refuses it, and a fire from now on is
		// refused, then reads the registry again and finds it taken over (RM5c2 N1).
		firing.Lock()
		beingFired, restarting := firing.ids[id], firing.restarting[id]
		if !beingFired {
			firing.takingOver[id] = true
		}
		firing.Unlock()
		if !beingFired {
			defer func() {
				firing.Lock()
				delete(firing.takingOver, id)
				firing.Unlock()
			}()
		}
		// Read again once it's this one's turn, so a second click finds it already taken over.
		var hire Hire
		hire, found = registryHire(id)
		switch {
		case !found:
		case restarting:
			err = t3Refused(http.StatusConflict, calledHire(hire)+" is being restarted in its sandbox right now, so it wasn't taken over.")
		case beingFired:
			err = t3Refused(http.StatusConflict, calledHire(hire)+" is being fired right now, so it wasn't taken over.")
		default:
			if why := t3TakeOverRefusal(hire, session, ways.Machine.Home, testCopyPort() != 0); why != "" {
				err = t3Refused(http.StatusConflict, why)
			} else {
				thread, said, err = t3TakeOverSaid(hire, session, ways)
			}
		}
	}()
	d.mu.Lock()
	d.changed()
	d.mu.Unlock()
	if !found {
		return http.StatusNotFound, t3NotOnTeam
	}
	if err != nil {
		return t3Answer(err)
	}
	answer := map[string]any{"ok": true, "thread": thread, "tag": t3TakeOverTag}
	if said != "" {
		answer["note"] = said // what the look at a Linux desk's places no mount holds found and did (L1GUARD1FIRE)
	}
	return http.StatusOK, answer
}

// handBackFromT3 is Hand back for hire id, taken over before: t3HandBack after any hire or let go under way.
func (d *Deck) handBackFromT3(id string) (int, any) {
	asked, found := registryHire(id)
	if id == "" || !found {
		return http.StatusNotFound, t3NotOnTeam
	}
	if t3IsHiring(id) {
		return http.StatusConflict, t3StillHiring(calledHire(asked))
	}
	d.mu.Lock()
	on := t3CodeAllowed(d.config)
	d.mu.Unlock()
	ways := d.t3HandingFor(asked)
	// Not gated as Take over is: a hire taken over is handed back even once T3 Code is off, t3 was updated or its
	// app is closed, without T3 Code's internal calls then (RM5b S4). Without t3 at all, t3HandBack says why.
	// T3 Code off is known without asking t3 (RM5c N3).
	ways.NoCalls = !on || t3TakeOverGate(on, t3StatusNow(true, ways.Machine)) != ""
	t3Desk.Lock()
	hire, found := registryHire(id)
	var note string
	var err error
	switch {
	case !found:
	case hire.T3Session == "":
		err = t3Refused(http.StatusConflict, calledHire(hire)+" wasn't taken over from Smolcorp, so there's nothing to hand back.")
	case !isOpen(hire):
		err = t3Refused(http.StatusConflict, calledHire(hire)+" is already gone.")
	case t3AlreadyResumed(hire, d.t3SessionOf(hire)):
		// Resumed by an earlier Hand back whose last save failed (RM5c N2): its own Claude Code runs that session in
		// its own tmux, so only the registry is behind. Nothing is stopped, removed or resumed.
		// Its server came from the pick of that Hand back, so its row says today's, not the old stopped server's.
		if ways.Save(hire.ID, func(r *Hire) {
			r.T3Session, r.T3Transcript, r.T3Copied, r.T3LetGo, r.State = "", "", false, false, "working"
			if deskSocketID(r.TmuxSocket, testCopyPort()) == "" { // a sandboxed desk keeps its bundled tmux (SA-M6)
				r.TmuxProgram = recordableTmux(tmuxPath())
			}
			r.TmuxPane, r.TmuxPaneStarted, r.TmuxPaneID = 0, 0, "" // that start's pane wasn't kept: none from before is compared with it
		}) != nil {
			err = t3Refused(http.StatusInternalServerError, "The registry couldn't be written, so "+calledHire(hire)+" still shows as handed over.")
		} else {
			t3HandedBack.note(hire.ID, "")
			t3DropCopy(hire, ways.Machine.Home) // the copy that Hand back kept, its last save not written (RT126SAX9 N5)
		}
	default:
		// It goes on from its session only on a Claude Code that keeps a held call from running again (FXREALROWS):
		// asked before T3 Code is told anything, so an older one leaves T3 Code holding the session, nothing stopped
		// (RT126REALROWS O1). Here and not in t3HandBack, whose other caller, Take over's own undo, must still take
		// T3 Code's project and fence away on any version: its resume then meets the same check (t3ResumeInTmux).
		// When to hand it back again is the refusal's own: a Claude Code update, a Smolcorp one, or a version that can
		// be read (RT126REALROWSR1 N1).
		if refusal := claudeResumeVersionRefusal(); refusal != nil {
			err = t3Refused(http.StatusConflict, refusal.Message+t3StartFresh+" Nothing was changed, so T3 Code still has "+
				calledHire(hire)+"'s session: hand it back again once "+refusal.once+".")
			break
		}
		note, err = t3HandBack(hire, ways)
	}
	t3Desk.Unlock()
	d.mu.Lock()
	d.changed()
	d.mu.Unlock()
	if !found {
		return http.StatusNotFound, t3NotOnTeam
	}
	if err != nil {
		return t3Answer(err)
	}
	return http.StatusOK, map[string]any{"ok": true, "note": note}
}

// t3AlreadyResumed is whether hire h, on record as waiting for Hand back, was in fact resumed: nothing of T3 Code's
// is on record (no engine, no thread), and the one session at its own tmux socket, as its hooks say, is the one
// handed over, or the fork a Hand back of this run resumed it as (t3HandedBack: a fork's id is its own, FXGMRES-
// AGENTMODER1 N2). Then it's its own Claude Code that holds it, and Hand back has only the registry left to do.
func t3AlreadyResumed(h Hire, live t3Session) bool {
	return h.T3Session != "" && h.Engine == "" && h.T3Thread == "" && live.ID != "" &&
		(live.ID == h.T3Session || sameSession(h.T3Session)(t3HandedBack.of(h.ID)))
}

// t3Answer is a refusal as a route says it.
func t3Answer(err error) (int, any) {
	var refused *hireRefusal
	if errors.As(err, &refused) {
		return refused.Status, refused.Message
	}
	return http.StatusInternalServerError, err.Error()
}

// t3TakeOverJSON is what a hire's row and card say of Take over: offered (only for a hire in a tmux session of its
// own, with T3 Code on), or Hand back offered, with the tag. nil when neither is.
func t3TakeOverJSON(h Hire, on bool) map[string]any {
	switch {
	case !on || !isOpen(h) || h.Role == gmRole:
		return nil
	case h.T3Session != "":
		return map[string]any{"tag": t3TakeOverTag, "handBack": true}
	case h.Engine == "" && !h.ViaLauncher && h.TmuxSocket != "" && !h.Worktree.none():
		return map[string]any{"tag": t3TakeOverTag, "takeOver": true}
	}
	return nil
}

// takeOverAtDesk is /act?action=takeover or handback from a desk's card in the office's own window: the hire at a
// terminal's desk (takeover), or at a T3 desk (handback). False for a desk with no hire.
func (d *Deck) takeOverAtDesk(action, session string) (int, any, bool) {
	var h Hire
	var ok bool
	if action == "handback" {
		d.mu.Lock()
		h, ok = d.t3HireAtDesk(session)
		d.mu.Unlock()
	} else {
		h, ok = d.hireInSession(session)
	}
	if !ok {
		return 0, nil, false
	}
	if action == "handback" {
		status, answer := d.handBackFromT3(h.ID)
		return status, answer, true
	}
	status, answer := d.takeOverIntoT3(h.ID)
	return status, answer, true
}
