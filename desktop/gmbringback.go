//go:build !windows

package desktop

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// "Bring back my General Manager" (DSGMRESUME §3.2, piece R3b): after a Mac restart or a crash, a hired GM's desk is
// gone, and its row stays open. Setup's button starts the same row again, in its sandbox, held from every fire,
// restart or second bring back meanwhile, once what its last run left there is ended. It keeps its own Claude folder,
// its core-made parts made again in place (refillDeskClaude), goes on from its last session forked, never as itself,
// with a first message that says so, and gets new keys and a new token: the dead desk's stops working at once. Only
// for the newest open GM row, and never while another GM, hired or started by hand, is live, as the token is one for
// every GM. Its start is checked at its first SessionStart (resumeStarts), as a hire keeping a conversation is.
// Smolcorp never brings it back by itself: only the owner's click does.

// broughtBackWords open a brought-back GM's first message (§3.2 step 8): its introduction follows, as at its hire.
const broughtBackWords = "Smolcorp started you again after a restart. Your conversation is above."

// gmStillRunning is a bring back refused because the GM's desk is live, or can't be told not to be.
const gmStillRunning = "Your General Manager is still running."

// gmHiredMeanwhile refuses a bring back while a hire of the gm role is under way (claimGMHire): that hire makes the GM.
const gmHiredMeanwhile = "A General Manager is being hired right now, so the old one wasn't brought back."

// gmBringBacks is the last bring back's outcome, for Setup's row until the next try: its GM, whether it runs, what was
// said of it ("" once it came back), whether it came back (back: its check passed, and only then), and whether its
// row was closed meanwhile (letGo), which Setup still says once that GM is gone (FXBRINGBACKWAIT R1 N1).
var gmBringBacks = struct {
	sync.Mutex
	id, said             string
	running, back, letGo bool
}{}

// noteBringBack keeps what Setup's row says of GM id's bring back, not come back.
func noteBringBack(id, said string, running bool) { noteBringBackAs(id, said, running, false, false) }

func noteBringBackAs(id, said string, running, back, letGo bool) {
	gmBringBacks.Lock()
	gmBringBacks.id, gmBringBacks.said, gmBringBacks.running, gmBringBacks.back, gmBringBacks.letGo = id, said, running, back, letGo
	gmBringBacks.Unlock()
}

// bringBackKept is whether GM id's bring back runs with its start kept while its window runs (Setup's row then has
// the core's words).
func bringBackKept(id string) bool {
	gmBringBacks.Lock()
	defer gmBringBacks.Unlock()
	return gmBringBacks.id == id && gmBringBacks.running && gmBringBacks.said != ""
}

// bringBackUnchecked starts the mark on a GM's row while its bring back's check hasn't passed (Hire.BringBack): the
// session it went on from follows. bringBackStopped marks one a quit took back.
const (
	bringBackUnchecked = "unchecked "
	bringBackStopped   = "stopped"
	// bringBackCrashed is why one the last run left unchecked was taken back as the core started again.
	bringBackCrashed = "Smolcorp stopped before its first words were checked"
	// bringBackStoppedNow is why one was taken back by Setup's "Stop it now".
	bringBackStoppedNow = "you stopped it before its first words were checked"
)

// markBringBack writes mark on GM id's row (Hire.BringBack) while it's open: a row someone else closed is theirs.
func markBringBack(id, mark string) {
	_ = updateRegistry(func(f *registryFile) {
		if i := slices.IndexFunc(f.hires, func(r Hire) bool { return r.ID == id }); i >= 0 && isOpen(f.hires[i]) {
			f.hires[i].BringBack = mark
		}
	})
}

// takeBackBringBacksLeft takes back, as the core starts and before it takes in any event, a bring back the last run
// left unchecked (Hire.BringBack: a crash, FXBRINGBACKWAIT R1 N2): no check is armed for it any more, so a start that
// passed none would be taken in. Its desk is ended and its row's last session put back (undoBringBack), and the GM's
// token, kept from the last run and made by that bring back (nothing else could make one while it held), stops
// working. Setup's row says so, as it says of one a quit took back, until the next try.
func (d *Deck) takeBackBringBacksLeft(o engineOptions) {
	for _, h := range readRegistry(registryPath(), false).hires {
		if !isOpen(h) || h.BringBack == "" {
			continue
		}
		why, left := bringBackQuit, ""
		if was, unchecked := strings.CutPrefix(h.BringBack, bringBackUnchecked); unchecked {
			why, left = bringBackCrashed, d.undoBringBack(h, o, "", was)
			d.mu.Lock()
			if d.gmCheck() != "" {
				d.gmToken = ""
				d.gmTokenChanged()
			}
			d.mu.Unlock()
		}
		markBringBack(h.ID, "")
		noteBringBack(h.ID, alsoSaid(calledHire(h)+" didn't come back: "+why+". Its conversation is kept: press Bring back again, or fire it.", left), false)
	}
}

// stopBringBackNow is POST /setup/gm/bring-back?stop=1, Setup's "Stop it now" while a bring back runs (FXBRINGBACKWAIT
// R1 N3): its check is refused in the owner's words, and its watch takes it back at its next look, as for any
// refusal. 409 when none is waiting for its check: it came back already, or none runs.
func (d *Deck) stopBringBackNow() (int, any) {
	gmBringBacks.Lock()
	id := gmBringBacks.id
	gmBringBacks.Unlock()
	if id == "" || !beingBroughtBack(id) || !resumeStarts.stop(id, bringBackStoppedNow) {
		return http.StatusConflict, "No General Manager is waiting to be checked as it comes back, so there was nothing to stop."
	}
	return http.StatusOK, map[string]any{"ok": true}
}

// bringBackHere is whether this system has Bring back at all: a Mac, whose desks start in their sandbox and whose
// hires can go on from a conversation. Its refusals past this one still offer the row on Setup, with their words
// (gmBringBackOffer), so the start's dead-desk sweep leaves every hired GM's row to it here (deskMayHaveEnded).
func bringBackHere() bool { return desksSandboxedHere && resumeOnThisSystem }

// bringBack is a GM that may be brought back, and what its start needs, from the deck's settings as held when asked.
type bringBack struct {
	h        Hire
	role     Role
	account  string // its account's config folder, "" for ~/.claude's
	profiles []claudeProfile
	o        engineOptions
}

// bringBackOf is GM id's bring back ("" for the newest open GM row), or why there's none (§3.2 steps 1 and 2): its
// status and words, with the GM and the options as far as they were found. Nothing is changed, and tmux is asked only
// whether another GM's desk is live.
func (d *Deck) bringBackOf(id string) (bringBack, int, string) {
	var b bringBack
	refuse := func(status int, why string) (bringBack, int, string) { return b, status, why }
	d.mu.Lock()
	o := d.engine
	o.SandboxOff, o.DatabaseOptIn = d.config.SandboxOff, d.config.LocalDatabaseAsksPassword
	o.Worktrees = d.worktreesFolder(o.Worktrees)
	if o.HeardFrom == nil {
		o.HeardFrom = d.hireHeardFrom
	}
	roles, saved, byHand := slices.Clone(d.config.Roles), slices.Clone(d.config.ClaudeProfiles), d.byHandGMSession()
	d.mu.Unlock()
	b.o = o
	hires := officeHires()
	h := gmOf(hires)
	if h.ID == "" || id != "" && h.ID != id {
		// Only the newest open GM row: the one whose token a GM uses now (gmOf), never an older one.
		return refuse(http.StatusNotFound, "There's no General Manager to bring back.")
	}
	b.h = h
	name := calledHire(h)
	fireAndHire := " Fire it and hire your General Manager again."
	switch {
	case !bringBackHere():
		return refuse(http.StatusConflict, "Bringing back your General Manager works only on a Mac for now."+fireAndHire)
	case o.SandboxOff:
		return refuse(http.StatusConflict, sandboxOffToRestart)
	case recordsHeldOnly():
		return refuse(http.StatusConflict, recordsHeldAnswer)
	case byHand != "":
		return refuse(http.StatusConflict, "Your General Manager started by hand is running. Quit it in Terminal (/exit) first.")
	case h.Engine == t3Engine || h.T3Session != "":
		return refuse(http.StatusConflict, name+" runs in T3 Code, so Smolcorp can't bring it back here."+fireAndHire)
	case h.Account == apiKeyAccountName:
		return refuse(http.StatusConflict, name+" works on the API key, which Smolcorp can't hand it again here."+fireAndHire)
	case !onOwnTmux(h):
		return refuse(http.StatusConflict, name+" wasn't started in a tmux of Smolcorp's own, so it can't be brought back."+fireAndHire)
	}
	role := Role{ID: gmRole, Name: h.Name, Agent: string(Claude)}
	if i := slices.IndexFunc(roles, func(r Role) bool { return r.ID == gmRole }); i >= 0 {
		role = roles[i]
	}
	if agentOrClaude(role.Agent) != Claude {
		return refuse(http.StatusConflict, "Your General Manager's role isn't a Claude Code one any more."+fireAndHire)
	}
	role.Model = cmpOr(h.Model, role.Model)
	account := ""
	if h.Account != "" && h.Account != claudeDefaultName {
		found, ok := claudeAccountNamed(h.Account, claudeAccountList(saved))
		if !ok {
			return refuse(http.StatusConflict, name+"'s Claude account, "+h.Account+", isn't in Setup's list any more."+fireAndHire)
		}
		if found.Name != claudeDefaultName {
			account = found.Dir
		}
	}
	// A test copy brings back only its own GM, on a named account: never the real office's login (T721).
	if err := testCopyRefusal(testCopyPort(), string(Claude), account); err != nil {
		var refused *hireRefusal
		errors.As(err, &refused)
		return refuse(refused.Status, refused.Message)
	}
	// One token for every GM: another open GM row's desk still live would lose it to this one (§3.2 step 2).
	live := d.deskLive(o)
	for _, other := range hires {
		if other.ID != h.ID && gmHired(other) && live(other) {
			return refuse(http.StatusConflict, "Another General Manager is still running: fire it first.")
		}
	}
	b.role, b.account, b.profiles = role, account, claudeDenyProfiles(saved)
	return b, 0, ""
}

// deskLive is whether a desk is live, or can't be told not to be, as the GM hire's refusal asks it (gmRefusal): its
// start is under way here (startUnderWay: a hire between writing its row and starting its tmux, RT126GMRES-R3B N1), a
// live session works in its place, its launcher is connected, or its own tmux answers or can't be asked. Never
// called with the deck's lock held: tmux is asked.
func (d *Deck) deskLive(o engineOptions) func(Hire) bool {
	hires := officeHires()
	d.mu.Lock()
	launched, live := d.launchedAndLive(hires)
	d.mu.Unlock()
	testPort := testCopyPort()
	return func(h Hire) bool {
		return startUnderWay(h.ID) || slices.ContainsFunc(live, func(s liveSession) bool { return works(s, h) }) || launched[h.ID] ||
			hireSessionUp(h, testPort, o)
	}
}

// gmBringBackOffer is GET /setup/gm/bring-back, Setup's row: the GM that can be brought back now ({id, name}, null
// for none), why it can't when the newest GM's desk is gone but something else stands in the way, whether a bring
// back runs, and what the last one said.
func (d *Deck) gmBringBackOffer() map[string]any {
	gmBringBacks.Lock()
	last, said, running, back, letGo := gmBringBacks.id, gmBringBacks.said, gmBringBacks.running, gmBringBacks.back, gmBringBacks.letGo
	gmBringBacks.Unlock()
	answer := map[string]any{"offer": nil, "refused": "", "running": running, "said": "", "back": false}
	b, status, why := d.bringBackOf("")
	h := b.h
	if status == http.StatusNotFound {
		// No GM to offer: the last bring back's outcome still, and its words if its row was closed meanwhile
		// (FXBRINGBACKWAIT R1 N1). The page says it's back only when back is true.
		answer["back"] = back
		if letGo {
			answer["said"] = said
		}
		return answer
	}
	if last == h.ID {
		answer["said"], answer["back"] = said, back
	}
	if running {
		return answer
	}
	// A live GM is no one to bring back. Its desk is asked as the click's own check asks it (§3.2 step 4).
	if d.deskLive(b.o)(h) {
		return answer
	}
	answer["offer"] = map[string]any{"id": h.ID, "name": calledHire(h)}
	answer["refused"] = why
	return answer
}

// bringBackGM is POST /setup/gm/bring-back?id=, the page's alone: GM id brought back (§3.2), the refusals first,
// then held, its desk checked gone, what its last run left ended, and its start. 200 once its Claude Code is started;
// its first SessionStart is checked after (watchBroughtBack), and Setup's row says how that went.
func (d *Deck) bringBackGM(id string) (int, any) {
	if id == "" {
		return http.StatusBadRequest, "Name the General Manager to bring back."
	}
	asked, status, why := d.bringBackOf(id)
	if status != 0 {
		return status, why
	}
	// It goes on from its own session only on a Claude Code that keeps a held call from running again (FXREALROWS):
	// an older one is refused, with what to do for this desk.
	resumeRefusal := claudeResumeVersionRefusal()
	if resumeRefusal != nil {
		resumeRefusal.Message += bringBackFresh(calledHire(asked.h))
	}
	for _, refusal := range []*hireRefusal{claudeVersionRefusal(), resumeRefusal, ownSealRefusal()} {
		if refusal != nil {
			return refusal.Status, refusal.Message
		}
	}
	// Held from fires, Take over, a restart in its sandbox and a second bring back until its start is checked
	// (§3.2 step 3): each is refused, and told why.
	// A hire of the gm role that holds its claim (claimGMHire) refuses it in the same hold: it would make a GM token of
	// its own once its row is written (RT126GMRES-INT N1).
	firing.Lock()
	bringing, busy, hiring := firing.bringingBack[id], firing.ids[id] || firing.takingOver[id], gmHireUnderWay()
	if !busy && !hiring {
		firing.ids[id], firing.bringingBack[id] = true, true
	}
	firing.Unlock()
	if bringing {
		return http.StatusConflict, "Your General Manager is being brought back right now."
	}
	if busy {
		return http.StatusConflict, "Your General Manager is being fired right now, so it wasn't brought back."
	}
	if hiring {
		return http.StatusConflict, gmHiredMeanwhile
	}
	release := func() { firing.Lock(); delete(firing.ids, id); delete(firing.bringingBack, id); firing.Unlock() }
	held := true
	defer func() {
		if held {
			release()
		}
	}()
	// Read again once it's held: a fire that finished meanwhile is seen.
	b, status, why := d.bringBackOf(id)
	if status != 0 {
		return status, why
	}
	// Its desk gone, checked, before anything of its sandbox is ended (§3.2 step 4): a live GM is never reaped.
	if d.deskLive(b.o)(b.h) {
		return http.StatusConflict, gmStillRunning
	}
	noteBringBack(id, "", true)
	since := nowMillis()
	resumed, token, err := d.bringBackDesk(b)
	if err != nil {
		status, answer := t3Answer(err)
		noteBringBack(id, answer.(string), false)
		return status, answer
	}
	h := b.h
	if t3SaveOpen(id, func(r *Hire) {
		r.TmuxSocket, r.TmuxProgram, r.TmuxServer, r.Sandboxed = resumed.Socket, resumed.Program, resumed.Server, resumed.Sandboxed
		r.StartDatabase = resumed.Database
		// Its new pane's process and pane, as a restart's and Hand back's: what the prune round asks about (FXDESKPRUNE).
		// An earlier Unguarded mark was about the earlier pane, so it goes, as at a restart and Hand back
		// (RT126GMRES-STACK N1): the new pane is looked at again.
		r.TmuxPane, r.TmuxPaneStarted, r.TmuxPaneID, r.State = resumed.Pane, resumed.PaneStarted, resumed.PaneID, "working"
		r.Unguarded = ""
		// Unchecked until its watch says otherwise: a crash meanwhile is taken back at the next start (FXBRINGBACKWAIT R1).
		r.BringBack = bringBackUnchecked + b.h.Session
	}) != nil {
		// Its start can't be reached by a fire without its row: stopped again, its token taken away.
		h.TmuxSocket = resumed.Socket
		said := alsoSaid(calledHire(h)+" couldn't be brought back: the registry couldn't be written.", d.undoBringBack(h, b.o, token, b.h.Session))
		noteBringBack(id, said, false)
		return http.StatusInternalServerError, said
	}
	h, _ = registryHire(id)
	held = false // the watch lets it go once its start is checked
	d.watching.Add(1)
	go func() {
		defer d.watching.Done()
		defer release()
		d.watchBroughtBack(h, b.h.Session, token, since, b.o)
	}()
	defer func() { d.mu.Lock(); d.changed(); d.mu.Unlock() }()
	return http.StatusOK, map[string]any{"ok": true, "name": calledHire(h)}
}

// bringBackFresh is what to do for GM name when it can't be brought back from its own session: fire it and hire again.
func bringBackFresh(name string) string {
	return " To start fresh, fire " + name + " and hire your General Manager again."
}

// bringBackDesk ends what GM b.h's last run left in its sandbox and starts it again there, in the same place, on its
// kept Claude folder made good again, going on from a checked copy of its own last session, forked (§3.2 steps 3 and
// 5 to 8; resumeOwnCopy). Its new token is the GM's from its start on; a refusal after it takes it away again. The
// error is the owner's words.
func (d *Deck) bringBackDesk(b bringBack) (t3Resumed, string, error) {
	h, o := b.h, b.o.withDefaults()
	name := calledHire(h)
	refuse := func(status int, why string) (t3Resumed, string, error) {
		return t3Resumed{}, "", t3Refused(status, why)
	}
	if !o.sandboxing() {
		return refuse(http.StatusConflict, sandboxOffToRestart)
	}
	// What its last run left in its sandbox, which may hold its old token, is ended first (§3.2 step 3).
	if why := deskStopped(h, o); why != "" {
		return refuse(http.StatusConflict, why+". Fire "+name+" to end it, then hire your General Manager again.")
	}
	testPort := testCopyPort()
	tmux, err := o.deskTmux(h.ID, testPort)
	if err != nil {
		return refuse(http.StatusConflict, err.Error())
	}
	at := deskAtOf(h, tmux.socket, b.profiles, o)
	folder, checked, words := deskStartFolder(h, at)
	if words != "" {
		return refuse(http.StatusConflict, words)
	}
	own, real := deskClaudeFolder(supportDir, h.ID), physical(folder)
	session := broughtBackSession(h, own, real)
	if session == "" {
		return refuse(http.StatusConflict, "Its conversation wasn't found: fire it (Smolcorp keeps its conversation) and hire your "+
			"General Manager again, keeping it.")
	}
	trusted, err := deskTrusted(h, folder, checked, at)
	if err != nil {
		return refuse(http.StatusConflict, err.Error())
	}
	// Its Claude folder kept, its core-made parts made again in place, whatever the desk put at their names (R3a). One
	// it can't make good again stays refused (RT126GMRES-R3A O2).
	if err := refillDeskClaude(own, deskClaude{Account: b.account, Trusted: trusted}); err != nil {
		var refused *hireRefusal
		if errors.As(err, &refused) && refused.Status != http.StatusInternalServerError {
			return refuse(refused.Status, refused.Message)
		}
		return refuse(http.StatusConflict, "Smolcorp couldn't make "+name+"'s own Claude folder good again, so it wasn't brought back. "+
			"Fire it and hire your General Manager again.")
	}
	if why := deskSignInRefusal(own, b.account, false); why != "" {
		return refuse(http.StatusConflict, why)
	}
	// Its session as the desk left it, which the desk could write: checked, and copied beside it under a fresh id,
	// less what would set its agent or modes, as a hire's conversation is (FXGMRES-AGENTMODER1 N1). That copy is what
	// it goes on from, forked: it comes back as its start line and settings say.
	copied, err := resumeOwnCopy(own, real, session, true)
	if err != nil {
		var refused *hireRefusal
		if !errors.As(err, &refused) {
			return refuse(http.StatusInternalServerError, "Smolcorp couldn't copy its conversation, so it wasn't brought back.")
		}
		return refuse(refused.Status, refused.Message+bringBackFresh(name))
	}
	if makeStartPlans(folder, checked, h.ID) != nil {
		return refuse(http.StatusInternalServerError, "Smolcorp couldn't make its plans folder.")
	}
	// Its own temp folder (FXCLAUDETMP), as at every start: the one its earlier start had, as Hand back keeps it.
	temp, err := makeDeskTemp(supportDir, h.ID)
	if err != nil {
		return refuse(http.StatusInternalServerError, err.Error()+".")
	}
	workspace := gmWorkspace(true, h.ID, h.Repo, h.Worktree.storedOnly())
	settings, err := writeHireSettings(hireSettingsOptions{HireID: h.ID, Auto: engineAutoMode, Profile: guardGM, CLI: o.CLI,
		Support: supportDir, ReportPort: testPort, Profiles: b.profiles, Run: o.Guard, IsExec: o.IsExec, OwnClaude: true,
		Kept: deskKeptFolder(runtime.GOOS, tmux.sandboxed, h.ID), Workspace: workspace, ReadsOwnFolder: !engineAutoMode})
	if err != nil {
		return refuse(http.StatusInternalServerError, "Its settings, its fence, couldn't be made.")
	}
	hookKey, err := newHookKey(registryPath(), h.ID)
	if err != nil {
		return refuse(http.StatusInternalServerError, "Its hook key couldn't be made.")
	}
	// A new token, kept before it is given: the dead desk's stops working now (§3.2 step 7).
	token := d.newGMToken()
	if token == "" {
		return refuse(http.StatusInternalServerError, "Couldn't make the General Manager's token.")
	}
	failed := func(status int, why string) (t3Resumed, string, error) {
		stopped := h
		stopped.TmuxSocket = tmux.socket
		return refuse(status, alsoSaid(why, d.undoBringBack(stopped, o, token, h.Session)))
	}
	start := hireStart{Role: b.role, ConfigDir: b.account, DefaultAccount: b.account == "", Settings: settings, CLIDir: filepath.Dir(o.CLI),
		Ports: h.Ports, HookKey: hookKey, GMToken: token, DeskClaude: own, DeskTemp: temp,
		Resume: copied, Fork: true}
	isExec := o.IsExec
	if isExec == nil {
		isExec = isExecutableFile
	}
	if start.GMPlugin = gmPluginFolder(o.CLI); start.GMPlugin != "" && isExec(o.CLI) {
		start.GMCLI = o.CLI
	}
	plans := ""
	if workspace != "" {
		plans = filepath.Join(folder, filepath.FromSlash(deskPlansFor(h.ID)))
	}
	start.Message = broughtBackWords + "\n\n" + gmIntroduction(folder, workspace, plans, start.GMPlugin != "" && start.GMCLI == "") +
		deskStartWords(deskBranchWords(runtime.GOOS, tmux.sandboxed, true, h.Branch))
	if testPort != 0 {
		start.TestPort, start.TestSupportDir = testPort, supportDir
	}
	plan, err := start.plan()
	if err != nil {
		return failed(http.StatusInternalServerError, err.Error())
	}
	if err := os.MkdirAll(hireFolder(supportDir, h.ID), 0o700); err != nil {
		return failed(http.StatusInternalServerError, "Its own folder couldn't be made.")
	}
	defer deskStarting(h.ID)()
	if err := o.sandboxDesk(tmux, at); err != nil {
		return failed(http.StatusConflict, err.Error())
	}
	// Checked at its first SessionStart: a session of its own, never the one it goes on from (its copy, or the session
	// copied), in this folder (§3.3).
	resumeStarts.arm(h.ID, real, copied, session)
	command, err := deskStarts.issue(o.CLI, h.ID, tmux, plan, o.Key)
	if err != nil {
		return failed(http.StatusInternalServerError, err.Error())
	}
	paneID, socket, started, err := tmux.start(folder, command)
	if err != nil {
		_, words := tmuxStartRefusal(err)
		return failed(http.StatusInternalServerError, words)
	}
	deskStarts.pin(h.ID, started)
	return t3Resumed{Socket: socket, Program: tmux.program, Server: tmux.server, Pane: started, PaneStarted: paneStartedAt(started),
		PaneID: paneID, Sandboxed: startedInSandbox(tmux),
		Database: startDatabaseOf(h.ID, startedInSandbox(tmux))}, token, nil
}

// undoBringBack takes back a bring back of GM h that started, or may have (§3.2's undo): its ticket and its check go,
// its tmux is ended, what it left in its sandbox is ended, and its new token stops working; the GM row stays open with
// no token in use, so the next bring back makes another. Its Claude folder keeps its conversation, and the core-made
// parts made again (RT126GMRES-R3A O4): nothing of the folder is put back as it was. Its row's last session is put back
// to was, the one it went on from: one its refused start named isn't what the next bring back goes on from. A row
// someone else closed meanwhile is left as they left it. It says what it couldn't end, "" for nothing.
func (d *Deck) undoBringBack(h Hire, o engineOptions, token, was string) string {
	deskStarts.forget(h.ID)
	resumeStarts.forget(h.ID)
	if tmux := hireOwnTmux(h, testCopyPort(), o.Tmux); tmux != nil {
		tmux.end()
		tmux.endServer()
	}
	d.clearGMTokenIf(token)
	// The sessions its start reported are over with it: the office doesn't keep them at its desk, nor take them for a
	// live GM there.
	d.mu.Lock()
	for _, s := range d.sessions.All() {
		if s.reportedBy == h.ID {
			d.sessions.end(s.ID, nowMillis())
		}
	}
	d.mu.Unlock()
	_ = updateRegistry(func(f *registryFile) {
		if i := slices.IndexFunc(f.hires, func(r Hire) bool { return r.ID == h.ID }); i >= 0 && isOpen(f.hires[i]) {
			f.hires[i].Session, f.hires[i].BringBack = was, ""
		}
	})
	if why := deskStopped(h, o); why != "" {
		return why + ". Fire " + calledHire(h) + " to end it."
	}
	return ""
}

// watchBroughtBack waits for brought-back GM h's first SessionStart to pass its check (resumeStarts). Refused, or no
// word in time, it is stopped (undoBringBack), and Setup's row says why; its row stays as it was, open, its desk gone,
// its last session was. No word in time while its start pane still runs and its check has said nothing yet, it's kept
// starting, as a hire is (waitKeepingARunningStart, FXBRINGBACKWAIT): Setup's row says so, and it's stopped only once
// its pane has exited, its check refused it, or hireStartKeptMost has gone by. While kept it stays held and has no
// more than it had in its first wait: its check stays armed, and nothing is sent to it. A row someone else closed
// meanwhile (the owner's reset of the records, say: a fire is held off) isn't kept, and is theirs, as a fired hire's
// is its fire's (FXGMHIRETIMEOUT R1 N1): what this bring back started and gave out is taken back, but its row isn't
// written, and Setup's row says it was let go meanwhile.
//
// FXBRINGBACKWAIT R1: only a start not heard from at all is kept. One its own key reported a session from since it
// began (since, in ms) whose check hasn't passed isn't slow to start: it ends at its first wait, in its check's words.
// A clean stop of the core, or Setup's "Stop it now", refuses its check (resumeStarts.stop): it's taken back as any
// refusal is, and a quit marks its row so the next start's Setup says so.
func (d *Deck) watchBroughtBack(h Hire, was, token string, since float64, o engineOptions) {
	o = o.withDefaults()
	defer resumeStarts.forget(h.ID)
	// Setup's row and the office see how it went, whichever way.
	defer func() { d.mu.Lock(); d.changed(); d.mu.Unlock() }()
	d.mu.Lock()
	stopping := d.stopping
	d.mu.Unlock()
	if stopping {
		resumeStarts.stop(h.ID, bringBackQuit)
	}
	name := calledHire(h)
	stillOurs := func() bool { now, found := hireByID(h.ID); return found && isOpen(now) }
	heardFrom := func() bool {
		d.mu.Lock()
		defer d.mu.Unlock()
		return slices.ContainsFunc(d.sessions.All(), func(s *Session) bool { return s.reportedBy == h.ID && s.StartedAt >= since })
	}
	started, reason, timedOut, _ := waitKeepingARunningStart(h, testCopyPort(), o,
		func() bool { passed, _ := resumeStarts.verdict(h.ID); return passed }, func() bool { return stillOurs() && !heardFrom() },
		func() {
			noteBringBack(h.ID, fmt.Sprintf("%s hasn't come back in %d seconds, but its window still runs: Smolcorp keeps it starting "+
				"for up to %d more minutes, and looks again. It can't be fired until then.", name, int(o.Within.Seconds()),
				int(o.KeptMost.Minutes())), true)
			d.mu.Lock()
			d.changed()
			d.mu.Unlock()
		})
	if started {
		markBringBack(h.ID, "")
		noteBringBackAs(h.ID, "", false, true, false)
		return
	}
	if refused := deskStarts.forget(h.ID); refused != "" {
		reason = strings.TrimSuffix(refused, ".")
	}
	if _, refused := resumeStarts.verdict(h.ID); refused != "" {
		reason = refused
	} else if words, waiting := resumeStarts.unanswered(h.ID); waiting && timedOut && heardFrom() {
		reason = words
	}
	if !stillOurs() {
		left := d.undoBringBack(h, o, token, was)
		noteBringBackAs(h.ID, alsoSaid(name+" was let go meanwhile, so it wasn't brought back.", left), false, false, true)
		return
	}
	left := d.undoBringBack(h, o, token, was)
	if reason == bringBackQuit {
		markBringBack(h.ID, bringBackStopped)
	}
	noteBringBack(h.ID, alsoSaid(name+" didn't come back: "+reason+". Its conversation is kept: press Bring back again, or fire it.", left), false)
}

// broughtBackSession is the session GM h goes on from, by the core's records alone (§3.2 step 5, RT126GMRESUMED N5):
// its last session (Session), else the one its hire was resumed from (ResumedFrom), whichever is first found as a
// plain file, with no link and one name, in its own Claude folder own, under the project folder Claude Code looks in
// from start, its start folder resolved. Never the newest file there: one the desk planted is never chosen. "" for none.
func broughtBackSession(h Hire, own, start string) string {
	project := claudeProjectName(start)
	if project == "" {
		return ""
	}
	projects := filepath.Join(own, "projects")
	for _, id := range []string{h.Session, h.ResumedFrom} {
		if !t3SessionShape.MatchString(id) || strings.ToLower(id) != id {
			continue
		}
		file, info, err := openHireFile(projects, filepath.Join(projects, project, id+".jsonl"))
		if errors.Is(err, fs.ErrNotExist) || err != nil {
			continue
		}
		file.Close()
		if info.Mode().IsRegular() {
			return id
		}
	}
	return ""
}

// alsoSaid is said, then what more there is to say, on one line.
func alsoSaid(said, more string) string { return strings.TrimSpace(said + " " + more) }
