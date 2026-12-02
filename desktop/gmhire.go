package desktop

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// POST /setup/gm/hire, for the GM and the setup page (the route table gates the callers): the Mac's hire, through
// the same hire path as the office (hireWith), and only into a fenced way, never a plain terminal, which has no guard.
// With `engine: "t3"`, into T3 Code through Setup's own lane (hireFromSetupSheetIntoT3), as the Mac's route does.
// The request is the fixture Tests/fixtures/frontdesk/hire.json.

// gmHireCantHonour is the 400 for a field the Go path can't honour yet (an API key, no worktree, answers): on a Mac,
// as the app's own words.
func gmHireCantHonour(field string, macApp bool) string {
	if macApp {
		return "The General Manager's hire can't honour \"" + field + "\" yet: leave it out."
	}
	return "Smolcorp on Linux and Windows can't honour \"" + field + "\" in a hire yet: leave it out."
}

// hiresOpenThroughMacApp is whether a hire would open through the Mac app now, read as hireWith reads it.
func (d *Deck) hiresOpenThroughMacApp() bool {
	terminals, _ := hireWays()
	d.mu.Lock()
	chosen := d.config.HireTerminal
	d.mu.Unlock()
	return underMacApp(hireTerminal(chosen, terminals))
}

// gmHireFolder checks the folder asked for as Setup's sheet checks it (checkedSetupFolder, the Mac's
// BriefRoutes.checkedFolder, which the Mac's route uses too): a folder that's there, inside your home folder
// but not the home folder itself, nor ~/Library or a hidden folder at its top. A folder further down a hidden
// one (~/Projects/.team/app) is a project's, as on the Mac. "" is none, which is the folder for new hires.
func gmHireFolder(given any) (folder string, why string) {
	text, ok := given.(string)
	if given != nil && !ok {
		return "", "The folder is text."
	}
	if strings.TrimSpace(text) == "" {
		return "", ""
	}
	folder, _, why = checkedSetupFolder(text, homeDir)
	return folder, why
}

// gmHire answers POST /setup/gm/hire.
func (d *Deck) gmHire(w http.ResponseWriter, r *request) {
	reply := writeStatus(w)
	var body map[string]any
	_ = json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body)
	role, _ := body["role"].(string)
	// One GM per office, before anything is made, as /setup/hire/gm does.
	if status, text, refused := gmHireRefusal(role, r.caller, readRegistry(registryPath(), false).gmIsHired()); refused {
		reply(status, text)
		return
	}
	if role == "" {
		reply(http.StatusBadRequest, "Say which role to hire.")
		return
	}
	// A role that isn't there is said first, before anything else is looked at, as the Mac's hireRequest.
	d.mu.Lock()
	var hired Role
	i := slices.IndexFunc(d.config.Roles, func(r Role) bool { return r.ID == role })
	if i >= 0 {
		hired = d.config.Roles[i]
	}
	d.mu.Unlock()
	if i < 0 {
		reply(http.StatusNotFound, "That role isn't there any more. Pick another.")
		return
	}
	// The task, as the Mac's BriefRoutes.hireRequest reads it: text of at most 8000 characters, into the brief
	// as BriefContext.task (briefTask); left out or null is none.
	task, isText := body["task"].(string)
	if body["task"] != nil && !isText {
		reply(http.StatusBadRequest, "The task is text.")
		return
	}
	if utf8.RuneCountInString(task) > briefTaskLimit {
		reply(http.StatusBadRequest, "The task is at most 8000 characters.")
		return
	}
	// Where it works, in the Mac's words: a terminal (left out or "terminal") or T3 Code ("t3"), nothing else.
	t3, known := checkedHireEngine(body["engine"])
	if !known {
		reply(http.StatusBadRequest, hireEngineRefusal)
		return
	}
	// What the Go path can't honour yet is refused, never dropped: what's left out, null or already so is fine.
	set := func(field string, already ...any) bool {
		v := body[field]
		return v != nil && !slices.Contains(already, v)
	}
	floor, isNumber := body["floor"].(float64)
	answers, isList := body["answers"].([]any)
	for _, f := range []struct {
		field string
		bad   bool
	}{{"apiKey", set("apiKey", false)}, {"worktree", set("worktree", true)}, // a hire is always in a worktree of its own
		{"answers", set("answers") && (!isList || len(answers) > 0)}} {
		if f.bad {
			reply(http.StatusBadRequest, gmHireCantHonour(f.field, d.hiresOpenThroughMacApp()))
			return
		}
	}
	// The model and the nickname, honoured by every way the route hires (the tmux engine, the launcher, under the Mac
	// app), each checked as setup's sheet checks it (the Mac's BriefRoutes.hireRequest). Left out, null or "" is the
	// role's own model, and no nickname.
	model, isText := body["model"].(string)
	if model = strings.Trim(model, " \t"); body["model"] != nil && !isText || !hireModelAllowed(model) {
		reply(http.StatusBadRequest, hireModelRefusal)
		return
	}
	nickname, isText := body["nickname"].(string)
	if nickname = trimSwiftSpace(nickname); body["nickname"] != nil && !isText || !hireNicknameAllowed(nickname) {
		reply(http.StatusBadRequest, hireNicknameRefusal)
		return
	}
	if set("floor") && (!isNumber || floor != float64(int(floor)) || floor < 0 || floor >= floorCount) {
		reply(http.StatusBadRequest, "The floor is 0 to 5.")
		return
	}
	given := body["folder"]
	if text, isText := given.(string); given == nil || isText && strings.TrimSpace(text) == "" {
		// Left out (or only spaces): the folder for new hires, checked like any other. With none set, hireWith says so (setupHireNeedsFolder).
		d.mu.Lock()
		given = d.config.HireFolder
		d.mu.Unlock()
		if _, ok := existingFolder(given.(string)); !ok {
			given = nil
		}
	}
	folder, why := gmHireFolder(given)
	if why != "" {
		reply(http.StatusBadRequest, why)
		return
	}
	// A GM held to one project hires into the folder its scope checked, as the gate handed it on: resolved again
	// here, it is still that folder and still held, or nothing is made. The hire's place checks it once more where
	// it is made (prepareHire), and is made in it as resolved there (FXGMSCOPEPIN).
	if s := r.heldTo; s != nil {
		text, _ := given.(string)
		if real, held := s.place(folder); !held || real != folder || folder != text {
			reply(http.StatusForbidden, "This General Manager "+s.hiresOnly())
			return
		}
	}
	// The account, as the Mac's: one of your Claude accounts by name, as text. Left out (or "") is the only one,
	// and with more than one saved hireWith asks which; a GM held to one project has its own account filled in
	// (gmScopeRefusal).
	named, isName := body["account"].(string)
	if body["account"] != nil && !isName {
		reply(http.StatusBadRequest, "The account is a name, as text.")
		return
	}
	named = strings.Trim(named, " \t")
	// A conversation to carry on (gmhireresume.go), read by the one key the hire reads: a body that names it in any
	// other spelling encoding/json would take for it ("Resume", "reſume") is refused, never read as a fresh hire.
	if body["resume"] == nil && namesResume(body) {
		reply(http.StatusBadRequest, `Name the conversation to keep as "resume".`)
		return
	}
	if t3 && body["resume"] != nil {
		reply(http.StatusConflict, resumeHireRefusal(hired, true, false))
		return
	}
	asker, by := actorOf(r.caller), ""
	if r.caller == callerGM {
		by = gmTokenTag(r.Header.Get(gmTokenHeader))
	}
	source, grant, status, why := d.gmHireResume(asker, by, body["resume"], hired, folder, named, nickname)
	if status != 0 {
		reply(status, why)
		return
	}
	if t3 {
		defer source.Close()
		// T3 Code works on its own account: what was named is kept for its own refusal, as setup's hire does.
		d.gmHireIntoT3(w, setupHire{Role: role, Folder: folder, Floor: int(floor), Answers: []string{}, Worktree: true, T3: true,
			Account: named, Task: briefTask(task), Model: model, Nickname: nickname, byGM: true, gmToken: r.caller == callerGM})
		return
	}
	seat := -1
	// Where it works, as this hire alone set it (hireSpec.placed): an owner's hire made meanwhile doesn't change it.
	var place hiredPlace
	asked := verdict{kind: verdictRefuse} // until the owner is asked (hireSpec.asked)
	// The hire is the core's from here, never this request's (FXGMHIRETIMEOUT): it runs in the deck's own watching group,
	// and this request only waits for what to answer. A GM that hangs up, or a client that stops waiting, neither stops
	// it half made nor leaves it unwatched: it goes on to its start and its watch, or refuses and takes back what it made,
	// and the GM's inbox says a refusal nobody was answered (tellHire). hireWith closes the conversation it carries on.
	started, finished := make(chan Hire, 1), make(chan struct{})
	var outcome struct {
		sync.Mutex
		left   bool // the request stopped waiting
		status int
		text   string
	}
	spec := hireSpec{roleID: role, floor: int(floor), fromSetup: true, folder: folder, fenced: true, seat: &seat,
		account: named, task: briefTask(task), model: model, nickname: nickname, held: r.heldTo, placed: &place,
		resume: source, grant: grant, asker: asker, asked: &asked, answered: func(h Hire) {
			select {
			case started <- h:
			default: // said once: a second start of the same request has nobody waiting
			}
		}}
	d.watching.Add(1)
	go func() {
		defer d.watching.Done()
		status, text := d.hireWith(spec)
		outcome.Lock()
		defer outcome.Unlock()
		if outcome.left {
			if status != http.StatusNoContent {
				d.tellHire(folder, "The General Manager's "+hired.Name+" hire didn't go ahead: "+text)
			}
			return
		}
		outcome.status, outcome.text = status, text
		close(finished)
	}()
	// What to answer: the hire's own answer when it ends in time, else, once its start is under way (its checks, its
	// worktree and its start ticket done), its id and "starting", gmHireAnswerWait later at most.
	var hire Hire
	early := false
	select {
	case <-finished:
	case hire = <-started:
		select {
		case <-finished:
		case <-time.After(gmHireAnswerWait):
			early = true
		case <-r.Context().Done():
		}
	case <-r.Context().Done():
	}
	outcome.Lock()
	ended := outcome.status != 0
	outcome.left = !ended
	status, text := outcome.status, outcome.text
	outcome.Unlock()
	if !ended && !early {
		return // nobody is waiting for the answer any more
	}
	if !ended {
		writeJSON(w, http.StatusOK, gmHireAnswer(seat, int(floor), hire.ID, hiredPlaceOf(hire)))
		return
	}
	if hire.ID == "" {
		select {
		case hire = <-started:
		default:
		}
	}
	if status != http.StatusNoContent {
		// Waiting for the owner: the GM is told the ask's id and its brief, never what the owner is shown.
		if asked.kind == verdictAskOwner {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": text, "waitsForOwner": true, "ask": asked.ask, "brief": asked.brief})
			return
		}
		// A yes is used once, and this try used it: the next asks the owner again (RT126GMRES-R6A O3). Never said to the
		// owner's own page, which gave no yes: its pick is its act (RT126GMRES-R6B O2).
		if grant != nil && asked.allowed() && asker.kind() != "page" {
			text += " The owner's yes went with this try, so trying again asks them again."
		}
		reply(status, text)
		return
	}
	writeJSON(w, http.StatusOK, gmHireAnswer(seat, int(floor), hire.ID, place))
}

// gmHireAnswerWait is how long the GM route waits, once a hire's start is under way, for its tmux and its window
// before it answers with the hire's id and "starting" (FXGMHIRETIMEOUT): a start that ends in this time is answered
// as it ended, a refusal as a refusal.
const gmHireAnswerWait = time.Second

// gmHireAnswer is the GM route's answer to a hire made, or whose start is under way: the desk (upstairs, the floor, as
// the Mac's), and, from the engine, the hire's id and "starting", which its row stays until it reports (`smolcorp gm
// hire --wait` waits for that). Where it works is said, so nobody assumes it is the folder asked for: with a worktree of
// its own, that is the worktree (on a Mac in ~/.smolcorp/worktrees, on its branch), not the folder given.
func gmHireAnswer(seat, floor int, id string, place hiredPlace) map[string]any {
	answer := map[string]any{"ok": true, "desk": seat, "session": nil}
	if floor > 0 {
		answer = map[string]any{"ok": true, "desk": nil, "floor": floor, "session": nil}
	}
	if id != "" {
		answer["id"], answer["state"] = id, "starting"
	}
	if place.WorksIn != "" {
		answer["worksIn"] = place.WorksIn
		if place.Branch != "" {
			answer["branch"] = place.Branch
		}
	}
	// Placed in a General Manager's own folder: no git ran there, and none will (hiregmfolder.go).
	if place.Note != "" {
		answer["note"] = place.Note
	}
	return answer
}

// eventKindHireStart is the office's line about a desk's start that whoever asked for it may not have been told: a GM
// route's refusal nobody was answered, a desk kept starting past hireStartWithin, its first word after that, or one
// cleaned up for never starting. The GM reads it in its inbox (FXGMHIRETIMEOUT).
const eventKindHireStart = "hirestart"

// tellHire writes line in the office's record, for the GM's inbox.
func (d *Deck) tellHire(folder, line string) {
	d.events.append(eventEntry{At: time.Now().UnixMilli(), Kind: eventKindHireStart, Folder: folder, Detail: cutEventDetail(line)})
}

// gmHireIntoT3 is the route's hire into T3 Code: Setup's own lane, which refuses as the Mac does (the role, hiring
// off, the hooks, the cooldown, the lane) before anything is made, with the answer of any setup hire. With no
// folder for new hires, the route's own refusal, as for a hire in a terminal.
func (d *Deck) gmHireIntoT3(w http.ResponseWriter, h setupHire) {
	if h.Folder == "" {
		writeStatus(w)(http.StatusConflict, setupHireNeedsFolder)
		return
	}
	d.mu.Lock()
	roles := slices.Clone(d.config.Roles)
	d.mu.Unlock()
	status, answer, why := d.hireFromSetupSheetIntoT3(h, roles)
	if answer == nil {
		writeStatus(w)(status, why)
		return
	}
	writeJSON(w, status, answer)
}
