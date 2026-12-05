package desktop

import (
	"errors"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// What the hire engine shares between the tmux way (hireengine.go, hirefire.go;
// Linux and the Mac-like systems) and the launcher way (hirelauncher.go; the
// Windows beta): the request, the registry's small changes, the words a fire
// refuses in. They build on every OS, so the launcher way is tested everywhere.

// hireStartWithin is how long a hire has to be heard from, as the Mac's.
const hireStartWithin = 45 * time.Second

// plainHireID is whether an id is only a-z, 0-9 and -, up to 64: a name a
// socket, a recap or a folder can take.
func plainHireID(hireID string) bool {
	if hireID == "" || len(hireID) > 64 {
		return false
	}
	for _, r := range hireID {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') {
			return false
		}
	}
	return true
}

// engineRequest is one hire.
type engineRequest struct {
	Role   Role
	How    roleStart
	Folder string
	// Picked: the project the office picked for it in the folder for hires, by its name there (hirepick.go), which
	// it is told it works on (FXPICKEDPROJECT); "" for none picked.
	Picked string
	// The account: a config folder, the default account, or neither (none named).
	ConfigDir      string
	DefaultAccount bool
	APIKey         bool
	// MCPServers are the account's MCP servers the owner ticked for desks, by name: only these go in the desk's own
	// Claude folder (deskclaude.go, SANDBOX-PLAN N5). nil for none.
	MCPServers []string
	// Under the Mac app, the API key read through the bridge for this hire alone (hireapikey.go); "" elsewhere.
	// Its tail is approved and it goes in the start script; the core doesn't keep it after the hire (see hireapikey.go).
	APIKeyText string
	// The port of a test copy, 0 for the office's own.
	TestPort int
	// GMToken makes the General Manager's token, new at its hire (the Deck's
	// newGMToken); asked only for the gm role, after the hire is written down.
	GMToken func() string
	// StartTyped is told the GM's start message, as it goes to the agent: the core's own words, never the owner's
	// (ownerwords.go). nil for any other hire.
	StartTyped func(message string)
	// For its brief: the desk it was hired at on the ground floor (nil for none
	// or upstairs), the answers to its role's questions (nil when it asks them
	// itself) and the task whoever hired wrote for it ("" for none).
	Desk    *int
	Answers []string
	Task    string
	// Setup's own hire (POST /setup/hire, setuphire.go) may say more: the
	// nickname, kept in the registry and naming its worktree and branch; no
	// worktree of its own (the manager off and none asked for, or the GM, as
	// the Mac's); the account it works on, by name, for the registry; and the
	// Claude accounts whose settings and transcripts its fence denies.
	Nickname    string
	NoWorktree  bool
	AccountName string
	Profiles    []claudeProfile
	// Answered is told the hire's row once its start is under way: its checks, its worktree and its start ticket done,
	// its tmux not yet started. The GM route answers then (gmhire.go, FXGMHIRETIMEOUT). nil for none.
	Answered func(Hire)
	// Scope: the project a General Manager is held to (gmscope.go), kept in its registry row; "" for none.
	Scope string
	// ScopeRoles: the roles a GM held to a demo's project may hire, kept in its registry row; nil for any other.
	ScopeRoles string
	// Held: the scope of the GM whose route asked for this hire, when it is held to one: the place is made only in
	// a folder it still holds (prepareHire). nil for any other.
	Held *gmScope
	// Resume: a conversation of the owner's the hire carries on, checked and held open (openResumeSource), copied
	// into its own Claude folder and resumed there, forked (hireresume.go). The engine closes it. nil for none.
	Resume *resumeSource
}

// engineAutoMode is whether an engine hire's settings put it in auto mode: on
// a Mac, as the Mac's HireSettings.forHire always does, so a Mac hire's fence
// is the same file whichever engine starts it. Linux and Windows keep theirs.
const engineAutoMode = runtime.GOOS == "darwin"

// hireSocketPrefix starts every hire's tmux socket we make (hiretmux.go), and ownsHireSocket checks for it. Here,
// for every system: Take over (t3takeover.go) refuses a hire without one, on Windows too.
const hireSocketPrefix = "smolcorp-"

// hireBrief writes an engine hire's brief in its own folder in Smolcorp's, hires/<id>/, with or without a worktree:
// its status files go beside it, where it may write (a GM in a folder that isn't a repo keeps its TEAM-BOARD there).
// Never in Smolcorp's briefs folder, which holds other desks' briefs and which every desk's fence keeps it from
// changing. Nil for a role on its own instructions, or an agent that takes no first message (Grok).
func hireBrief(r engineRequest, place hirePlace, hireID string, now time.Time) (*briefMade, error) {
	if Agent(r.Role.Agent) == Grok {
		return nil, nil
	}
	managed := hireFolder(supportDir, hireID)
	return makeBrief(briefRequest{role: r.Role, library: editableBriefs(bundledBriefs(), briefTemplatesDir()), folder: place.Folder,
		pinned: r.How == hiredAtPinnedDesk, picked: r.pickedIn(place), desk: r.Desk, answers: r.Answers, task: r.Task, managed: managed, date: now,
		kept: briefsKeptDir(), write: true})
}

// engineBrief is an engine hire's first message and its brief's path: to read
// the brief it was just written, or, for a role on its own instructions, the
// role's own first message ("" for the path).
func engineBrief(r engineRequest, place hirePlace, hireID string, now time.Time) (message, brief string, err error) {
	message = r.Role.firstMessageIn(place.Folder, r.How, r.pickedIn(place))
	if r.Answers != nil {
		message = r.Role.firstMessageAnswered(place.Folder, r.Answers)
	}
	made, err := hireBrief(r, place, hireID, now)
	if err != nil {
		return "", "", err
	}
	if made != nil {
		message, brief = made.firstMessage, made.names.brief
	}
	// Placed in a General Manager's own folder (hiregmfolder.go): told so, in its first message.
	if placedInGMFolder(place.Note) {
		message += deskStartWords(gmFolderHireLine)
	}
	// Where its work is, and how its owner looks at it (FXCOREWORKTREES126, item 8).
	message += deskStartWords(hireWorkWords(place.Worktree, place.Branch))
	return message, brief, nil
}

// hireBoardLine is what each hire Smolcorp starts from 1.26.6 on with its own send key is told of the owner's board
// (FXHIREBOARDLINE): when something waits on the owner, it proposes a card, with a kind the board takes, and tells the
// GM; it never puts one up. Its own words, whatever its brief or role, so a brief you edited or a role on its own
// instructions hears it too: a launcher hire handed no message hears it from its launcher (roleStartArguments). Only
// the starts that hold a send key say it (the engine's, the launcher's, a sandbox restart): a hire in T3 Code or a plain
// terminal has none, so it couldn't propose. Not told (FXHIREBOARDLINER1, N3): a desk already running at the update,
// which carries on in its conversation; a Grok hire, which gets no first message; and a desk Hand back resumes, unless
// its conversation was told before. The example's words go to the guard as a command's, so they're plain, in
// straight single quotes; and none of cmd.exe's " % & | < > ^ is in it, or an agent npm installed on Windows wouldn't
// start (forCmd). A refused card is fixed as the refusal says, as the GM's are (FXHIREBOARDLINER1, N1); one that still
// can't go (across the sandbox, AQ10, say) is said in the hire's terminal instead.
const hireBoardLine = "When something waits on the owner (a signature, a decision, a page to look at, something to install), " +
	"propose it for the owner's board and tell the GM; never put it up yourself. For example: " +
	"`smolcorp gm owner propose --kind sign --project shop --title 'Sign the hosting contract'`, " +
	"then `smolcorp gm send gm --text 'Proposed a card: sign the hosting contract'`. " +
	"The kind is sign, look, decide, install, run, write, sign-in, tidy or other; add --detail and --page if they help. " +
	"If it's refused, fix what the refusal says; if it still can't go, say what waits on the owner in your terminal, " +
	"and in your status file if you keep one."

// hireBoardWords are hireBoardLine for role's hire, and "" for the General Manager's, which keeps the board itself.
func hireBoardWords(role Role) string {
	if role.ID == gmRole {
		return ""
	}
	return hireBoardLine
}

// pickedIn is the project the office picked for this hire, with the branch of its own worktree of it in place, or
// the zero value for none picked.
func (r engineRequest) pickedIn(place hirePlace) pickedStart {
	if r.Picked == "" {
		return pickedStart{}
	}
	return pickedStart{project: r.Picked, branch: place.Branch}
}

// briefDesk is the desk a hire's brief is named for: one held on the ground floor, or none.
func briefDesk(held, floor int) *int {
	if floor > 0 || held < 0 {
		return nil
	}
	return &held
}

// takenPorts are the port ranges of hires still working.
func takenPorts() []string {
	var taken []string
	frontDeskMu.Lock()
	defer frontDeskMu.Unlock()
	for _, h := range readRegistry(registryPath(), false).hires {
		if h.Ports != "" && h.State != "fired" && h.State != "failed" {
			taken = append(taken, h.Ports)
		}
	}
	return taken
}

// updateRegistry changes the registry under its lock. What a hire it made gone left in its place is listed once the
// lock is let go, and waited for: a fire goes on once it's held for you (registryFile.saveAsking).
func updateRegistry(change func(*registryFile)) error {
	asked, err := func() ([]string, error) {
		frontDeskMu.Lock()
		defer frontDeskMu.Unlock()
		file := readRegistry(registryPath(), true)
		change(&file)
		return file.saveAsking(registryPath())
	}()
	waitClaudeListed(asked)
	return err
}

// hireIsOpen is whether hire id is in the registry, neither fired nor failed.
func hireIsOpen(id string) bool {
	return slices.ContainsFunc(officeHires(), func(h Hire) bool { return h.ID == id && isOpen(h) })
}

// forgetHire takes hire id's row and its keys' hashes out of the registry:
// for a hire that was refused before it started, so nothing is left of it.
func forgetHire(id string) {
	_ = updateRegistry(func(f *registryFile) {
		f.hires = slices.DeleteFunc(f.hires, func(h Hire) bool { return h.ID == id })
		delete(f.keys, id)
		delete(f.hookKeys, id)
	})
}

// failHire marks hire id failed, with its notes, whatever open state it is in by now: a hire whose start
// failed after its agent was up (its window didn't open) may already have been marked working, and the
// answer has told the owner it wasn't hired. Failed is final: setHire only moves a "starting" row, so no
// watcher brings a failed one back. One already fired or failed is left as it is.
func failHire(id, notes string) {
	_ = updateRegistry(func(f *registryFile) {
		if i := slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == id && isOpen(h) }); i >= 0 {
			f.hires[i].State, f.hires[i].Notes = "failed", notes
		}
	})
}

// setHire gives hire id a state and its notes, only while it is still
// "starting": a hire the owner fired or changed meanwhile, or one that failed, is left as it is. It says whether it
// moved the row.
func setHire(id, state, notes string) (moved bool) {
	err := updateRegistry(func(f *registryFile) {
		if i := slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == id && h.State == "starting" }); i >= 0 {
			f.hires[i].State, f.hires[i].Notes, moved = state, notes, true
		}
	})
	return moved && err == nil
}

// hireHeardFrom is whether a Claude session has started in the hire's folder
// since it was hired: a hook has posted.
func (d *Deck) hireHeardFrom(h Hire) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	folder := physical(h.storedPlace()) // where it works: its worktree if it has one, compared as its row keeps it
	return slices.ContainsFunc(d.sessions.All(), func(s *Session) bool {
		where := physical(s.Folder)
		return s.Agent == Claude && s.StartedAt >= h.Started && (where == folder || strings.HasPrefix(where, folder+string(filepath.Separator)))
	})
}

// hiredPlace is where a hire works, for whoever hired it: the folder it started in, and the branch of its own
// worktree when it has one (then the folder is that worktree, not the one it was asked to work in).
// Note is gmFolderLine for a hire placed in a General Manager's own folder (hiregmfolder.go), else "".
type hiredPlace struct{ WorksIn, Branch, Note string }

// hiredPlaceOf is where hire h works, as its row keeps it: also what the GM route answers of a hire whose start is
// under way (FXGMHIRETIMEOUT).
func hiredPlaceOf(h Hire) hiredPlace {
	p := hiredPlace{WorksIn: h.storedStart()}
	if placedInGMFolder(h.Notes) {
		p.Note = gmFolderLine
	}
	if !h.Worktree.none() {
		p.Branch = h.Branch
	}
	return p
}

// hiredInto is what the Mac's Deck.open keeps of a hire that started, with the lock held: the folder it
// started in, first among setup's recent ones (Config.noteHire), and, for a hire in a worktree of its own,
// its nickname on its desk, which the office names by that folder's name (Deck.nicknamed).
func (d *Deck) hiredInto(h Hire) {
	folder := h.storedStart() // its folder's name, for the recent folders and its desk: nothing is done there
	d.lastPlace = hiredPlaceOf(h)
	d.config.noteHireFolder(folder)
	if name := firstRunes(trimSwiftSpace(h.Nickname), nicknameLimit); !h.Worktree.none() && name != "" {
		team := maps.Clone(d.config.Layout.Room.Team)
		if team == nil {
			team = map[string]TeamMember{}
		}
		member, known := team[lastPart(folder)]
		if !known {
			member = TeamMember{}.checked()
		}
		member.Name = name
		team[lastPart(folder)] = member
		d.config.Layout.Room.Team = team
	}
	d.config.save()
	d.changed()
}

// calledHire is what a fire's answers call a hire: its nickname, else its
// name, never its role (T722).
func calledHire(h Hire) string {
	if h.Nickname != "" {
		return h.Nickname
	}
	return h.Name
}

// firing is the hires being fired right now, so two fires of one can't both go ahead; and the hires being taken
// over in T3 Code right now (t3takeover.go), so a fire and a Take over of one never run at once (RM5c2 N1).
// restarting are the hires being restarted in their sandbox (sandboxrestart.go, SA-X14): each is in ids too, so
// every fire and Take over refuses it, and is told it's a restart, not a fire. bringingBack are the GMs being brought
// back (gmbringback.go), in ids too, held so until their start is checked. gmHires is how many hires of the gm role
// are under way (claimGMHire), from their one-GM check until their hire is done, its row written or taken away: a
// bring back is refused while there is one, and such a hire while a bring back holds (RT126GMRES-INT N1).
var firing = struct {
	sync.Mutex
	ids          map[string]bool
	takingOver   map[string]bool
	restarting   map[string]bool
	bringingBack map[string]bool
	gmHires      int
}{ids: map[string]bool{}, takingOver: map[string]bool{}, restarting: map[string]bool{}, bringingBack: map[string]bool{}}

// beingBroughtBack is whether GM id is held by a bring back now (firing.bringingBack), until its start is checked.
func beingBroughtBack(id string) bool {
	firing.Lock()
	defer firing.Unlock()
	return firing.bringingBack[id]
}

// beingFiredAlready is a fire's refusal while h is held (firing.ids[h.ID]), by another fire, by a restart in its
// sandbox or by a bring back. Said with firing held.
func beingFiredAlready(h Hire) string {
	if firing.restarting[h.ID] {
		return calledHire(h) + " is being restarted in its sandbox right now, so it wasn't fired: try again once that's done."
	}
	if firing.bringingBack[h.ID] && bringBackKept(h.ID) {
		// Kept while its window runs, for up to hireStartKeptMost more (FXBRINGBACKWAIT R1 N3).
		return calledHire(h) + " is being brought back right now, its start kept while its window runs, so it wasn't fired: " +
			"try again in a few minutes (at most 10), or stop the bring back on Setup."
	}
	if firing.bringingBack[h.ID] {
		return calledHire(h) + " is being brought back right now, so it wasn't fired: try again once that's done."
	}
	return calledHire(h) + " is being fired already."
}

// windowRefusal is why a window showing screen (captured with its escapes;
// readable false: it couldn't be looked at) may not be ended, or "". A question or a menu, or a window that
// can't be looked at, is never skipped; force skips the rest. The tmux fire
// types "/exit" into an idle window, so its refusals say nothing was sent, as
// the Mac's.
func windowRefusal(h Hire, screen string, readable, force bool) string {
	return refusalOfState(h, ReadStyledPaneState(screen), readable, force, "sent")
}

// stateRefusal is windowRefusal for a window already read as state (a
// launcher sends only that). The launcher's fire types nothing: nothing was ended.
func stateRefusal(h Hire, state PaneState, readable, force bool) string {
	return refusalOfState(h, state, readable, force, "ended")
}

func refusalOfState(h Hire, state PaneState, readable, force bool, nothing string) string {
	name := calledHire(h)
	if !readable {
		return "Couldn't tell what " + name + "'s window holds, so nothing was " + nothing + ". Look at it first."
	}
	switch {
	case state == PaneMenu:
		return name + " is waiting for an answer in its window. Answer it there first; nothing was " + nothing + "."
	case force || state == PaneIdle:
		return ""
	case state == PaneDraft:
		return name + " has something typed in its window that isn't sent yet. Send or clear it, or fire with force."
	case state == PaneBusy:
		return name + " is working right now. Wait until it is done, or fire with force."
	}
	return "Couldn't tell what " + name + "'s window holds, so nothing was " + nothing + ". Look at it, or fire with force."
}

// firedWorktreeKept is why a fire left a worktree, as the Mac's HireFire.finish says it.
const firedWorktreeKept = "It holds changes nobody committed (new files count too), or git wouldn't remove it."

// firedKept is why a fire left h's worktree, in the fire's answer (firedWorktreeKept's form). When the repo's own git
// config sets a hook (a hook.* key: git's hooks by config), that is said as the cause (RT126SAX7STACK F3): the fire's
// look at the tree is a read, and a read is refused on such a config whatever the tree holds (gitRepoConfig), so
// "changes" would be a guess. The hire was made all the same (FXGITSTATECFGR1's decision 2). git nil is runGit.
func firedKept(git gitRunner, h Hire) string {
	if hireTreeMoved(h) {
		return movedTreeKept(h.Worktree.storedOnly())
	}
	if why := repoHookWords(git, h.Repo); why != "" {
		return "Y" + why[1:] + ", so it couldn't tell whether anything uncommitted is in it. Look at it, then remove it and its branch yourself."
	}
	return firedWorktreeKept
}

// movedTreeKept is why a fire or a clean-up left a hire's worktree that was moved or replaced since its hire
// (hireTreeMoved), in firedWorktreeKept's form: no git ran there and nothing was removed (FXGMHIRENOGIT126R6).
func movedTreeKept(worktree string) string {
	return "It was moved or replaced, so Smolcorp left it alone. To remove it yourself, delete what's at " + worktree +
		" (only the link, if it's a link), then run git worktree prune in your own checkout."
}

// treeKeptWhy is a clean-up's words for a hire's worktree it kept: movedTreeKept's for one moved or replaced since its
// hire, else usual.
func treeKeptWhy(h Hire, usual string) string {
	if hireTreeMoved(h) {
		kept := movedTreeKept(h.Worktree.storedOnly())
		return strings.ToLower(kept[:1]) + kept[1:]
	}
	return usual
}

// repoHookWords is the cause, in the owner's words, when the config of repo (the owner's checkout) sets a hook: the
// fire's look at a hire's worktree is refused for it (firedKept, uncommittedRefusal). "" when it sets none.
func repoHookWords(git gitRunner, repo string) string {
	if rule := repoHookRule(git, repo); rule != "" {
		return "your repo's git config sets a hook (" + rule + "), and Smolcorp doesn't look into a hire's worktree with git while one is set"
	}
	return ""
}

// repoHookRule is the rule (gitRuleOf's) of the first hook the config of repo, the owner's checkout, sets by config,
// "" for none or when git couldn't say: read as hirePushRemote reads the remotes, the config alone.
func repoHookRule(git gitRunner, repo string) string {
	if git == nil {
		git = runGit
	}
	if repo == "" {
		return ""
	}
	status, out, ok := git(repo, "config", "-z", "--get-regexp", `^hook\.`)
	if !ok || status != 0 {
		return ""
	}
	record, _, _ := strings.Cut(out, "\x00")
	key, _, _ := strings.Cut(record, "\n")
	if rule, section := gitRuleOf(key); section == "hook" {
		return rule
	}
	return ""
}

// firedKeptNote is the registry's note of a fired hire whose worktree was kept (the Mac's afterColon), for why it was
// (firedWorktreeKept, firedKept).
func firedKeptNote(worktree, kept string) string {
	return "Its worktree " + worktree + " was kept: " + strings.ToLower(kept[:1]) + kept[1:]
}

// firedButHeld is what a fire answers while the records' key can't be read (records.go's recordsHeldOnly), for a hire
// the saved registry lists (heldFire): the hire's session or window (what; "" when none was found to close) was
// ended, as a fire ends it, and its send key taken away for this run, so a hire that misbehaves, or what it left
// running, stops now; but the fire isn't saved, since it would last only until the restart, and its worktree isn't
// removed (RT126SK1R4 follow-up 2, RT126SK1F B2).
func firedButHeld(h Hire, what string) string {
	said := "Smolcorp ended " + calledHire(h) + "'s " + what + " and took its key away for now"
	if what == "" {
		said = "Smolcorp found no window of " + calledHire(h) + "'s to close, so it took its key away for now"
	}
	said += ", but can't save the fire: it can't read the key that seals its records from your login keychain. So " +
		calledHire(h) + " is still on your team"
	if !h.Worktree.none() {
		said += ", its worktree kept at " + h.Worktree.storedOnly()
	}
	return said + ", and its key works again after the restart: unlock the keychain, restart Smolcorp, then fire it again."
}

// firedForGoodWhileHeld is what a fire says of a hire hired while the records' key can't be read, fired in full
// (heldFire): its row was never saved, so the fire lasts.
func firedForGoodWhileHeld(h Hire) string {
	return calledHire(h) + " was hired while Smolcorp couldn't read the key that seals its records, so it was never " +
		"saved: it's fired for good, and won't be back after the restart."
}

// savedHire is whether the registry file lists the hire id, or is there but can't be read (the hire may be in it).
// Nothing is written while the records' key can't be read, so the file is the team the restart after the owner
// unlocks the keychain brings back: a hire it doesn't list was hired in this run (RT126SK1F B2).
func savedHire(id string) bool {
	data, err := os.ReadFile(registryPath())
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	f, ok := parseRegistry(data)
	return !ok || slices.ContainsFunc(f.hires, func(h Hire) bool { return h.ID == id })
}

// heldFire is a fire while the records' key can't be read, once the hire's session or window (what) was ended: nil
// any other time, and for a hire hired in this run, whose row lasts only until the restart anyway, so its fire goes
// ahead in full and lasts (firedForGoodWhileHeld). For a hire the saved registry lists, its send key is taken out of
// the registry the core holds, with nothing written, so neither it nor anything it left running can send as it in
// this run; the refusal says so, and that the restart brings it back, its key working again (RT126SK1F B2). The
// caller fails its waiting mail (Deck.failHeldMail).
func heldFire(h Hire, what string) *hireRefusal {
	if !recordsHeldOnly() || !savedHire(h.ID) {
		return nil
	}
	frontDeskMu.Lock()
	f := readRegistry(registryPath(), false)
	delete(f.keys, h.ID)
	holdRegistry(registryPath(), f)
	frontDeskMu.Unlock()
	return &hireRefusal{Status: http.StatusConflict, Message: firedButHeld(h, what), keyTaken: true}
}

// failHeldMail fails the waiting mail of h, whose fire err refused while the records' key can't be read once its key
// was taken away (heldFire), as a fire fails it: nothing is sent it in this run.
func (d *Deck) failHeldMail(h Hire, err error) {
	var refused *hireRefusal
	if errors.As(err, &refused) && refused.keyTaken && d.mail != nil {
		d.mail.failTo(h.ID)
	}
}

// heldFireNote is what a fire that went ahead says besides: that it lasts, for a hire hired while the records' key
// can't be read (heldFire); "" otherwise.
func heldFireNote(h Hire) string {
	if recordsHeldOnly() && !savedHire(h.ID) {
		return firedForGoodWhileHeld(h)
	}
	return ""
}

// uncommittedRefusal is why a hire's worktree may not be left, or "": git
// lists changes nobody committed (as the Mac's fireRefusal), or can't say (and why, when the repo's config sets a
// hook: repoHookWords). On a Mac, a tree moved or replaced since its hire (hireTreeMoved) gets no git: its fire goes
// ahead and keeps it, so nothing in it is lost (FXGMHIRENOGIT126R6).
func uncommittedRefusal(h Hire, git gitRunner) string {
	tree, err := h.checkedTree()
	if err != nil {
		return ""
	}
	status, out, ok := git(physical(tree), "status", "--porcelain")
	if !ok || status != 0 {
		if why := repoHookWords(git, h.Repo); why != "" {
			return "Couldn't tell whether " + calledHire(h) + "'s worktree has unsaved work: " + why + ". Fire again with force to go ahead."
		}
		return "Couldn't tell whether " + calledHire(h) + "'s worktree has unsaved work. Fire again with force to go ahead."
	}
	if strings.TrimSpace(out) == "" {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	shown := strings.Join(lines[:min(len(lines), 10)], ", ")
	if len(lines) > 10 {
		shown += ", and " + strconv.Itoa(len(lines)-10) + " more"
	}
	return calledHire(h) + " has changes that aren't committed: " + shown + ". Commit them, or fire with force."
}

// markFired makes hire id fired, whatever it was doing (starting or working);
// one already fired or failed is left as it is. Unlike setHire, which only
// moves a hire still starting, a fire ends a working hire too. The notes are
// the owner's: they stay as the registry holds them now (read under its
// lock, not the copy read when the fire began), and a kept line, if given, goes
// before them, as the Mac's. An error when the registry couldn't be written.
func markFired(id, keptLine string) error {
	return updateRegistry(func(f *registryFile) {
		if i := slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == id && h.State != "fired" && h.State != "failed" }); i >= 0 {
			f.hires[i].State = "fired"
			if keptLine != "" {
				note := keptLine
				if f.hires[i].Notes != "" {
					note += "\n" + f.hires[i].Notes
				}
				f.hires[i].Notes = firstRunes(note, longestNotes)
			}
		}
	})
}

// clearFiredGMToken takes the token away after a GM was fired, unless another
// GM is open by now: one hired the moment this one was marked fired has its row
// written before its token is made (runManagedHire), and both that token and
// this look happen under d.mu, so its token is never the one taken away.
func (d *Deck) clearFiredGMToken() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !slices.ContainsFunc(officeHires(), gmHired) {
		d.gmToken = ""
		d.gmTokenChanged()
	}
}

// startScriptNotRun is what a hire says when its start script was taken away at the next start.
const startScriptNotRun = "Didn't start: Smolcorp stopped before it could, so its start script was taken away."

// resumeScriptNotRun is what a hire handed back from T3 Code says when its resume's start script was taken away.
const resumeScriptNotRun = "Wasn't resumed after Hand back: Smolcorp stopped before it could, so its start script was taken away. Its worktree and session were kept."

// removeLeftStartScripts takes away every <support>/hires/<id>/hire-*.sh as the core starts. A
// script still there was never run by its hire's shell (it removes itself as the first thing it
// does), and the watcher that would have taken it away went with the core that made it: it may
// still hold the API key, a send key or the GM's token. A hire whose shell hadn't reached it fails
// to start, which is the safe side, and its "starting" row is marked failed. So is a hire handed
// back from T3 Code whose resume's script it was (resumeScriptPrefix, t3ResumeInTmux): its row was
// open already, and its tmux shell had nothing left to run (RMSY N1). Its notes stay, after the reason.
func removeLeftStartScripts() {
	scripts, _ := filepath.Glob(filepath.Join(supportDir, "hires", "*", "hire-*.sh"))
	for _, script := range scripts {
		if os.Remove(script) != nil {
			continue
		}
		id := filepath.Base(filepath.Dir(script))
		if !strings.HasPrefix(filepath.Base(script), resumeScriptPrefix) {
			setHire(id, "failed", startScriptNotRun)
			continue
		}
		// This write's result can't be acted on: the script is gone already, so a failure leaves the row as it was,
		// as setHire does for a plain script (FXTO2 N4).
		_ = updateRegistry(func(f *registryFile) {
			if i := slices.IndexFunc(f.hires, func(h Hire) bool { return h.ID == id && isOpen(h) }); i >= 0 {
				f.hires[i].State = "failed"
				f.hires[i].Notes = firstRunes(strings.Join(slices.DeleteFunc([]string{resumeScriptNotRun, f.hires[i].Notes}, func(s string) bool { return s == "" }), "\n"), longestNotes)
			}
		})
	}
}

// leftCanary is a sandboxed start's canary as sandbox.NewCanary names it, or the file it writes before its rename.
var leftCanary = regexp.MustCompile(`^sandbox-canary-[0-9a-f]{32}(\.new)?$`)

// removeLeftCanaries takes away every canary a sandboxed start left in the support folder as the core starts (RT126SAX3
// nit 2): each start's goes once its server is checked, so one still there is a core's that stopped mid-start. Only
// a file named as a canary, and not a link, goes.
func removeLeftCanaries() {
	entries, _ := os.ReadDir(supportDir)
	for _, e := range entries {
		if e.Type().IsRegular() && leftCanary.MatchString(e.Name()) {
			_ = os.Remove(filepath.Join(supportDir, e.Name()))
		}
	}
}

// hireStopWait is how long a clean stop waits for the hires being watched to finish cleaning.
// A hire that hasn't started by then is left to the next start, which takes its script away.
const hireStopWait = 5 * time.Second

// bringBackQuit is why a bring back whose check hadn't passed was taken back at a clean stop (FXBRINGBACKWAIT R1 N2).
const bringBackQuit = "Smolcorp quit before its first words were checked"

// stopBringBacks has a clean stop take back every GM being brought back whose check hasn't passed: its check is
// refused (resumeStarts.stop), so its watch takes it back (undoBringBack) at its next look, as for any refusal, well
// within hireStopWait. A check that has passed is left alone. A bring back whose watch starts after this is refused
// at its start (d.stopping).
func (d *Deck) stopBringBacks() {
	d.mu.Lock()
	d.stopping = true
	d.mu.Unlock()
	firing.Lock()
	ids := slices.Collect(maps.Keys(firing.bringingBack))
	firing.Unlock()
	for _, id := range ids {
		resumeStarts.stop(id, bringBackQuit)
	}
}

// waitForHires waits up to within for the hires the deck is still watching to finish (the
// watchers clean up a hire that never started, scripts included): on a clean stop, so a hire
// in the middle of cleaning isn't cut off. False when some were still going.
func (d *Deck) waitForHires(within time.Duration) bool {
	d.stopBringBacks()
	done := make(chan struct{})
	go func() {
		d.watching.Wait()
		close(done)
	}()
	select {
	case <-done:
		return true
	case <-time.After(within):
		return false
	}
}
