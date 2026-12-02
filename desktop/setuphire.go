package desktop

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Sauzze/smolcorp/internal/gm"
	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// POST /setup/hire, setup's own hire sheet, as the Mac's BriefRoutes.hireRequest
// and Deck.hire(as:in:answers:…): {role, folder, answers, floor, worktree,
// model, nickname, account, apiKey, task, engine, scope}, each checked with the Mac's
// words, then hired as the office hires (hireAsWith), at the desk pinned to
// that folder if there's one, or at a free one. Answered with the desk it sits
// at, or, with Auto, the one it's expected to take as its agent reports.
//
// What reaches the hire: a role's Claude Code hire in tmux goes through the
// engine (hireengine.go) with its answers, task, nickname, model, account and
// fence; any other opens the old way, through the launcher, which asks the
// role's questions itself. Into T3 Code (`engine: "t3"`, experimental), the
// T3 Code lane (Deck.hireIntoT3), as the Mac's. On the API-key account
// (hireapikey.go), only a Claude Code role, only while the key is offered, and
// only through the engine.

// setupHire is what setup's hire asks for besides the role, checked.
type setupHire struct {
	Role    string
	Folder  string
	Answers []string
	Floor   int
	// The account by name ("" when there's one, or the role isn't Claude Code's), and its config folder ("" for the default).
	Account   string
	configDir string
	Model     string
	Nickname  string
	Worktree  bool
	Task      string
	// T3: into T3 Code. A named account (Account) or the API-key account (APIKey) is kept for T3 Code's own refusal.
	// Otherwise APIKey is a Claude Code hire on the API-key account.
	T3     bool
	APIKey bool
	// Scope: the GM alone, the project it is held to (gmscope.go), the folder it is hired into; "" for none.
	Scope string
	// ScopeRoles: for a scope that is a demo's project, the roles that demo was registered with (gmscope.go).
	ScopeRoles string
	// byGM: the request came with the GM's token (set by the route, never read from the body), so an ACP role is
	// refused in the fence's sentence (acpHireRefusal).
	byGM bool
	// gmToken: the request came with the GM's token itself (the caller, whichever route), never the page: such a
	// hire is never into T3 Code (FXSWEEP3P3 F-1). Set by the route, never read from the body.
	gmToken bool
	// held: the GM route's hire by a GM held to one project, its scope (hireSpec.held); nil for any other.
	held *gmScope
	// Resume: the id of a conversation of the owner's the hire carries on, picked in setup's sheet ("" for a fresh
	// start), and resume, that conversation checked and held open for the engine's copy (openResumeSource), set by
	// the route for the owner's page alone (DSGMRESUME §2.1). Nothing but the engine carries it (hireWith).
	Resume string
	resume *resumeSource
	// answered: the GM route's hireSpec.answered, for the engine (engineRequest.Answered); nil for any other.
	answered func(Hire)
}

// apply puts what setup asked for into an engine hire's request. Its worktree
// is the Mac's choice: a hire works in a worktree of its own when the manager
// is on or one is asked for; the General Manager only when asked.
func (h *setupHire) apply(r *engineRequest, managerOn bool) {
	r.Answers = h.Answers
	r.Task = h.Task
	r.Nickname = h.Nickname
	r.AccountName = h.Account
	r.Scope, r.ScopeRoles = h.Scope, h.ScopeRoles
	r.Held = h.held
	r.Resume = h.resume
	r.Answered = h.answered
	if h.Model != "" {
		r.Role.Model = h.Model
	}
	if h.configDir != "" {
		r.ConfigDir, r.DefaultAccount = h.configDir, false
	}
	if h.APIKey && !h.T3 {
		r.APIKey, r.AccountName = true, apiKeyAccountName
	}
	if r.Role.ID == gmRole {
		r.NoWorktree = !h.Worktree
	} else {
		r.NoWorktree = !managerOn && !h.Worktree
	}
}

const setupHireModelLongest = 60

// The words a hire's model or nickname is refused in, by every route that takes one (setup's sheet, the GM's).
const (
	hireModelRefusal    = "A model is a name such as claude-sonnet-5-5."
	hireNicknameRefusal = "A nickname is one line of at most 40 characters."
)

// hireModelAllowed is whether model, trimmed already, is one a hire may be given, as the Mac's
// BriefRoutes.hireRequest allows it: at most 60 ASCII letters, digits and - _ . : [ ]. "" is the role's own.
func hireModelAllowed(model string) bool {
	return utf8.RuneCountInString(model) <= setupHireModelLongest && strings.IndexFunc(model, func(r rune) bool {
		return r > 127 || !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_.:[]", r))
	}) < 0
}

// hireNicknameAllowed is whether nickname, trimmed already, is one a hire may be given: one line of at most 40
// characters, with no control character in it (ESC, NUL, TAB, the C1 ones: words that name a hire print it, and an
// escape there would be the terminal's, RT126GMHIRE126 O1). "" is none.
func hireNicknameAllowed(nickname string) bool {
	return utf8.RuneCountInString(nickname) <= longestNickname && strings.IndexFunc(nickname, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}) < 0
}

// sendFieldsOnce is setup's hire refused for a body that names a field twice, in one spelling or two.
const sendFieldsOnce = "Send each field once."

// setupHireFields is a setup hire's body, decoded once: every gate on /setup/hire and the hire itself read this one
// map, by each key as spelled (FXSETUPHIRECASE). A field sent twice, as "role" beside "Role", "ROLE" or a spelling
// with a long ſ for an s, is refused rather than one of them picked: encoding/json takes such keys for one struct
// field, so a gate decoding a struct could check one spelling while the hire read another (RT126GMRES-R5 O1).
func setupHireFields(body []byte) (map[string]any, int, string) {
	// The repeat check reads the whole object on its own and comes first, so a repeat gets sendFieldsOnce whatever
	// json.Unmarshal makes of a name sent twice: Go 1.27 runs encoding/json on v2, which can refuse one
	// (RT126SETUPHIRECASE O3). TestSetupsHireTakesEachFieldOnce pins the sentence.
	if namesAFieldTwice(body) {
		return nil, http.StatusBadRequest, sendFieldsOnce
	}
	var given map[string]any
	if json.Unmarshal(body, &given) != nil || given == nil {
		return nil, http.StatusBadRequest, "Send {role, folder, answers}."
	}
	return given, 0, ""
}

// namesAFieldTwice is whether body, one JSON object and nothing after it, has two keys that are one name to
// strings.EqualFold: the same key twice, or two that differ only in case or by Unicode's simple folding (ſ is s, the
// Kelvin sign is k), as encoding/json matches a key to a field. Keys are read unescaped, as the decode reads them.
// Anything else is false: the decode refuses it on its own, in its own words.
//
// A key holding U+FFFD is left out (RT126SETUPHIRECASE O2): the decode turns every invalid UTF-8 byte into U+FFFD,
// so two different such keys would look like one, and no field of a hire has U+FFFD in its name.
func namesAFieldTwice(body []byte) bool {
	decoder := json.NewDecoder(bytes.NewReader(body))
	if open, err := decoder.Token(); err != nil || open != json.Delim('{') {
		return false
	}
	seen, twice := map[string]bool{}, false
	for decoder.More() {
		token, err := decoder.Token()
		key, isKey := token.(string)
		if err != nil || !isKey {
			return false
		}
		if !strings.ContainsRune(key, utf8.RuneError) {
			folded := foldedName(key)
			twice = twice || seen[folded]
			seen[folded] = true
		}
		var skipped json.RawMessage
		if decoder.Decode(&skipped) != nil {
			return false
		}
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') {
		return false
	}
	_, err := decoder.Token()
	return twice && err == io.EOF
}

// foldedName is name with each letter replaced by the least of the letters Unicode's simple folding takes it to
// (S for each of s, S and ſ), so two names strings.EqualFold holds equal have the same foldedName, and no others do.
func foldedName(name string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		return least
	}, name)
}

// setupHireRequest checks a request's body as the Mac's BriefRoutes.hireRequest:
// the request, or a status and why not.
func setupHireRequest(body []byte, roles []Role, accounts []claudeProfile, home string) (setupHire, int, string) {
	given, status, why := setupHireFields(body)
	if status != 0 {
		return setupHire{}, status, why
	}
	return setupHireRequestOf(given, roles, accounts, home)
}

// setupHireRequestOf is setupHireRequest of a body decoded already (setupHireFields).
func setupHireRequestOf(given map[string]any, roles []Role, accounts []claudeProfile, home string) (setupHire, int, string) {
	id, _ := given["role"].(string)
	if id == "" {
		return setupHire{}, http.StatusBadRequest, "Say which role to hire."
	}
	i := slices.IndexFunc(roles, func(r Role) bool { return r.ID == id })
	if i < 0 {
		return setupHire{}, http.StatusNotFound, "That role isn't there any more. Pick another."
	}
	role := roles[i]
	model, _ := given["model"].(string)
	model = strings.Trim(model, " \t")
	if !hireModelAllowed(model) {
		return setupHire{}, http.StatusBadRequest, hireModelRefusal
	}
	nickname, _ := given["nickname"].(string)
	nickname = trimSwiftSpace(nickname)
	if !hireNicknameAllowed(nickname) {
		return setupHire{}, http.StatusBadRequest, hireNicknameRefusal
	}
	t3, known := checkedHireEngine(given["engine"])
	if !known {
		return setupHire{}, http.StatusBadRequest, hireEngineRefusal
	}
	apiKey, _ := given["apiKey"].(bool)
	worktree, _ := given["worktree"].(bool)
	hire := setupHire{Role: id, Model: model, Nickname: nickname, Worktree: worktree, T3: t3}
	// With more than one Claude account, a hire on Claude Code says which; another agent has none to name.
	// A hire in T3 Code works on T3 Code's own account: what was named is kept, for its own refusal.
	if t3 {
		named, _ := given["account"].(string)
		hire.Account, hire.APIKey = strings.Trim(named, " \t"), apiKey
	} else if agentOrClaude(role.Agent) == Claude {
		named, _ := given["account"].(string)
		named = strings.Trim(named, " \t")
		if !apiKey || named != "" {
			if status, why := claudeAccountRefusal(named, accounts); status != 0 {
				return setupHire{}, status, why
			}
		}
		hire.Account = named
		if account, ok := claudeAccountNamed(named, accounts); ok && account.Name != claudeDefaultName {
			hire.configDir = account.Dir
		}
	}
	// The API-key account is a Claude Code hire's alone (the Mac's Deck.hire); T3 Code refuses it in its own words.
	if apiKey && !t3 {
		// An ACP role is refused later in its own words, once the caller is known (setupHireRoute).
		if agent := agentOrClaude(role.Agent); agent != Claude && !agent.IsACP() {
			return setupHire{}, http.StatusBadRequest, apiKeyNotClaude
		}
		hire.APIKey = true
	}
	// A conversation to keep (DSGMRESUME §2.1): its id, on a Claude Code hire in a terminal, on a Claude account.
	switch resume := given["resume"].(type) {
	case nil:
	case string:
		if hire.Resume = strings.TrimSpace(resume); hire.Resume == "" {
			break
		}
		if why := resumeHireRefusal(role, t3, hire.APIKey); why != "" {
			return setupHire{}, http.StatusConflict, why
		}
	default:
		return setupHire{}, http.StatusBadRequest, "The conversation to keep is named by its id."
	}
	path, _ := given["folder"].(string)
	if path == "" {
		return setupHire{}, http.StatusBadRequest, "Say which folder to hire into."
	}
	folder, status, why := checkedSetupFolder(path, home)
	if status != 0 {
		return setupHire{}, status, why
	}
	hire.Folder = folder
	// Only the owner's hire of the GM names a scope: the GM's token never hires the gm role.
	if hire.Scope, status, why = checkedGMScope(given["scope"], hire, home); status != 0 {
		return setupHire{}, status, why
	}
	if hire.ScopeRoles, status, why = demoScopeRoles(hire.Scope); status != 0 {
		return setupHire{}, status, why
	}
	switch task := given["task"].(type) {
	case nil:
	case string:
		if utf8.RuneCountInString(task) > briefTaskLimit {
			return setupHire{}, http.StatusBadRequest, "The task is at most 8000 characters."
		}
		hire.Task = briefTask(task)
	default:
		return setupHire{}, http.StatusBadRequest, "The task is text."
	}
	// Answers: none sent is none to give (the Mac sends the brief []); anything but a list of text is refused.
	hire.Answers = []string{}
	switch list := given["answers"].(type) {
	case nil:
	case []any:
		if len(list) > roleQuestionsMost {
			return setupHire{}, http.StatusBadRequest, "Answers are a list of at most 8 texts."
		}
		for _, item := range list {
			text, ok := item.(string)
			if !ok {
				return setupHire{}, http.StatusBadRequest, "Answers are a list of at most 8 texts."
			}
			hire.Answers = append(hire.Answers, text)
		}
	default:
		return setupHire{}, http.StatusBadRequest, "Answers are a list of at most 8 texts."
	}
	if floor, ok := given["floor"].(float64); ok && floor == float64(int(floor)) && int(floor) >= 0 && int(floor) < floorCount {
		hire.Floor = int(floor)
	}
	return hire, 0, ""
}

// resumeHireRefusal is why a hire of role can't keep a conversation, or "": only a Claude Code hire in a terminal, on a
// Claude account, ever does (the engine's own check says the same, startRefusal).
func resumeHireRefusal(role Role, t3, apiKey bool) string {
	switch {
	case t3:
		return "A hire in T3 Code can't keep a conversation yet: start fresh."
	case agentOrClaude(role.Agent) != Claude || Agent(role.Agent).IsACP():
		return "Only a Claude Code hire can keep a conversation."
	case apiKey:
		return "A hire on the API key can't keep a conversation yet: start fresh."
	}
	return ""
}

// resumeOwnersOnly refuses a conversation named by anyone but the owner's own page (DSGMRESUME §1.5 step 1,
// RT126GMRESUMED B1): the copy is a read of the owner's history no desk has, so the GM's token never makes it.
// It answers Start here's /setup/hire/gm?resume= too, so it names Setup, not one sheet of it.
const resumeOwnersOnly = "Only the owner brings a conversation into a desk, by picking it in Setup. Hire without one, or ask them to hire it there."

// namesResume is whether a hire's body, decoded once (setupHireFields), names a conversation to keep in any spelling
// encoding/json takes for "resume" (case, ſ for s), whatever its value, null included: what the owner-only gate asks.
// The hire reads the key "resume" alone, so the gate asks of more than the hire can ever read, never less.
func namesResume(given map[string]any) bool {
	for key := range given {
		if foldedName(key) == foldedName("resume") {
			return true
		}
	}
	return false
}

// resumeSpelledOtherwise refuses the page's conversation to keep sent under another spelling than resume.
const resumeSpelledOtherwise = `Send the conversation to keep as "resume", in lower case.`

// resumeNeedsEngine refuses a conversation to keep on a hire that wouldn't go through the engine: no other way copies
// it, and the hire would start fresh unasked.
const resumeNeedsEngine = "Only a hire Smolcorp starts in its own terminal keeps a conversation, and this one would open the old way " +
	"(at a desk or on a floor with a folder of its own, or outside tmux): start fresh, or hire it elsewhere."

// hireEngineRefusal is the Mac's answer to an engine but a terminal or T3 Code (HireDesk.HireOptions.checked).
const hireEngineRefusal = `Where it works is "t3" (T3 Code), or left out for a terminal.`

// gmT3HireRefusal is the General Manager's hire into T3 Code, refused (hireFromSetupSheetIntoT3).
const gmT3HireRefusal = gm.T3HireRefusal

// checkedHireEngine is where a hire asks to work, read as the Mac's HireOptions.checked reads `engine`: T3 Code
// ("t3"), or a terminal (left out, null, "" or "terminal"). known is false for anything else.
func checkedHireEngine(given any) (t3, known bool) {
	switch engine := given.(type) {
	case nil:
		return false, true
	case string:
		return engine == t3Engine, engine == t3Engine || engine == "" || engine == "terminal"
	}
	return false, false
}

// checkedSetupFolder is where setup may hire into, as the Mac's
// BriefRoutes.checkedFolder: a folder that's there, inside your home folder
// but not your home folder itself, nor ~/Library or a hidden folder at its
// top, such as ~/.ssh. Links are followed first, so none leads out.
func checkedSetupFolder(given, home string) (string, int, string) {
	trimmed := trimSwiftSpace(given)
	expanded := trimmed
	if expanded == "~" || strings.HasPrefix(expanded, "~/") {
		expanded = home + expanded[1:]
	}
	if !filepath.IsAbs(expanded) {
		return "", http.StatusBadRequest, "Give the folder's full path, such as ~/Projects/app."
	}
	folder, err := filepath.EvalSymlinks(filepath.Clean(expanded))
	if err != nil {
		return "", http.StatusBadRequest, "There's no folder at " + trimmed + "."
	}
	info, err := os.Stat(folder)
	if err != nil {
		return "", http.StatusBadRequest, "There's no folder at " + trimmed + "."
	}
	if !info.IsDir() {
		return "", http.StatusBadRequest, trimmed + " is a file, not a folder."
	}
	if resolved, err := filepath.EvalSymlinks(home); err == nil {
		home = resolved
	}
	home = filepath.Clean(home)
	if !strings.HasPrefix(folder, home+string(filepath.Separator)) {
		return "", http.StatusBadRequest, "Hire into a folder inside your home folder."
	}
	top, _, _ := strings.Cut(strings.TrimPrefix(folder, home+string(filepath.Separator)), string(filepath.Separator))
	// ~/Library in any spelling the disk takes for it: a Mac's folds case and Unicode, so ~/library is the same folder
	// (FXSWEEP3P3 F-9). Compared as the sandbox's Policy compares names (sandbox.Inside).
	// A hire's own worktree in the core's folder for them (~/.smolcorp/worktrees, FXCOREWORKTREES126) is a project
	// folder, though hidden: a reviewer is hired into one.
	inTrees := false
	if rel, err := filepath.Rel(coreWorktreesFolder(), folder); coreWorktreesOn() && err == nil && filepath.IsLocal(rel) {
		inTrees = len(strings.Split(rel, string(filepath.Separator))) >= 2 // in a tree, never the folders that hold them
	}
	if sandbox.Inside(runtime.GOOS, folder, filepath.Join(home, "Library")) || strings.HasPrefix(top, ".") && !inTrees {
		machine := "computer's"
		if runtime.GOOS == "darwin" {
			machine = "Mac's"
		}
		return "", http.StatusBadRequest, "That's a folder for your " + machine + " or your apps' own files. Hire into a project folder."
	}
	return folder, 0, ""
}

// gmSetupHireRefusal is the Mac's BriefRoutes.gmHireRefusal: the GM's token
// never hires the gm role, whether or not a GM is in the registry.
func gmSetupHireRefusal(role string, who caller, hires []Hire) string {
	if who != callerGM || role != gmRole {
		return ""
	}
	if slices.ContainsFunc(hires, gmHired) {
		return secondGMRefusal
	}
	return onlyOwnerHiresGMRefusal
}

// setupSheetDesk is where setup's hire h sits, as the Mac's Deck.hire(as:in:answers:…)
// picks it: on the ground floor, the desk pinned to its folder if there's one
// (pinned), else a free one (with a fixed number of desks, one must be free);
// upstairs, none named. A status and why when there's no room.
func (d *Deck) setupSheetDesk(h setupHire) (desk string, expected any, pinned bool, status int, why string) {
	if h.Floor > 0 {
		return "", nil, false, 0, ""
	}
	d.mu.Lock()
	keys, _ := d.layout()
	fixed := d.config.Layout.Keys != Auto
	d.mu.Unlock()
	free, at := -1, -1
	for i, k := range keys {
		if k.pin == nil {
			if k.session == nil && free < 0 {
				free = i
			}
			continue
		}
		if folder, ok := existingFolder(*k.pin); ok && at < 0 && physical(folder) == h.Folder {
			at = i
		}
	}
	switch {
	case at >= 0:
		return strconv.Itoa(at), at, true, 0, ""
	case fixed && free < 0:
		return "", nil, false, http.StatusConflict, "Every desk on the ground floor is taken. Fire someone there, or free a desk, to make room."
	case free >= 0:
		return strconv.Itoa(free), free, false, 0, ""
	case len(keys) < mostKeys:
		return strconv.Itoa(len(keys)), len(keys), false, 0, ""
	}
	return "", nil, false, 0, ""
}

// setupSheetHired is setup's answer to hire h, hired: the desk it's expected
// at, or its floor. The folder it started in was put first among the recent
// ones by the hire itself (hiredInto, or hireWith's plain path).
func (d *Deck) setupSheetHired(h setupHire, expected any) map[string]any {
	if h.Floor > 0 {
		return map[string]any{"ok": true, "desk": nil, "floor": h.Floor, "session": nil}
	}
	return map[string]any{"ok": true, "desk": expected, "session": nil}
}

// hireFromSetupSheet hires h as the Mac's Deck.hire(as:in:answers:…): at the
// desk pinned to its folder if there's one, else at a free one (with a fixed
// number of desks, one must be free). The answer's body, or a status and why.
func (d *Deck) hireFromSetupSheet(h setupHire) (int, any, string) {
	desk, expected, _, status, why := d.setupSheetDesk(h)
	if status != 0 {
		return status, nil, why
	}
	d.mu.Lock()
	d.lastPlace = hiredPlace{}
	d.mu.Unlock()
	status, message := d.hireAsWith(desk, h.Role, h.Floor, true, &h)
	if status != http.StatusNoContent {
		return status, nil, message
	}
	answer := d.setupSheetHired(h, expected)
	// A hire that went the plain way (another agent, a pinned desk): its task and answers weren't passed on.
	if message != "" {
		answer["note"] = message
	}
	// The engine's hire placed in a General Manager's own folder: no git ran there (hiregmfolder.go).
	d.mu.Lock()
	placed := d.lastPlace.Note
	d.mu.Unlock()
	if placed != "" && message == "" {
		answer["note"] = placed
	}
	return http.StatusOK, answer, ""
}

// setupHireRoute answers POST /setup/hire; false for any other request.
func (d *Deck) setupHireRoute(w http.ResponseWriter, method, path string, body io.Reader, who caller) bool {
	if method != http.MethodPost || path != "/setup/hire" {
		return false
	}
	data, _ := io.ReadAll(io.LimitReader(body, 1<<20))
	// Decoded once: the gates below and the hire read the same fields, each by its one spelling (FXSETUPHIRECASE).
	given, status, why := setupHireFields(data)
	if status != 0 {
		writeStatus(w)(status, why)
		return true
	}
	// A conversation is the owner's to bring, by their own click: never the GM's token's (DSGMRESUME §1.5 step 1).
	// Asked of the map the hire reads, before anything is read for it: a body naming the field in any spelling
	// encoding/json would take for it, "Resume" or "reſume" with a long s, is refused too (RT126GMRES-R5 B1).
	if who != callerPage && namesResume(given) {
		writeStatus(w)(http.StatusForbidden, resumeOwnersOnly)
		return true
	}
	// The page's conversation under a spelling the hire doesn't read is refused, never a fresh start unasked
	// (RT126GMRES-INT O3).
	if _, exact := given["resume"]; !exact && namesResume(given) {
		writeStatus(w)(http.StatusBadRequest, resumeSpelledOtherwise)
		return true
	}
	role, _ := given["role"].(string)
	if why := gmSetupHireRefusal(role, who, officeHires()); why != "" {
		writeStatus(w)(http.StatusConflict, why)
		return true
	}
	d.mu.Lock()
	off := !d.config.HiringEnabled
	roles, saved := slices.Clone(d.config.Roles), slices.Clone(d.config.ClaudeProfiles)
	d.mu.Unlock()
	// The account folders are looked in without the lock, as setup's own list is (claudeaccounts.go).
	hire, status, why := setupHireRequestOf(given, roles, claudeAccountList(saved), homeDir)
	if status != 0 {
		writeStatus(w)(status, why)
		return true
	}
	// And of what the hire took from that map: a conversation to keep is still the page's alone (RT126GMRES-R5 B1).
	if hire.Resume != "" && who != callerPage {
		writeStatus(w)(http.StatusForbidden, resumeOwnersOnly)
		return true
	}
	hire.byGM, hire.gmToken = who == callerGM, who == callerGM
	// Hiring off is off for setup's sheet and the GM too: once the request is checked, the
	// Mac's Deck.hire refuses first, for every caller. Start here's own GM hire
	// (hireFromSetup) keeps its rule.
	if off {
		writeStatus(w)(http.StatusForbidden, hiringOff)
		return true
	}
	// An ACP role is never hired yet: refused here for every caller, with the fence's sentence for the GM, before
	// the API-key offer or the lane is looked at.
	if i := slices.IndexFunc(roles, func(r Role) bool { return r.ID == hire.Role }); i >= 0 && Agent(roles[i].Agent).IsACP() {
		writeStatus(w)(http.StatusConflict, acpHireRefusal(roles[i].Agent, hire.byGM))
		return true
	}
	// On the API-key account: only while it's offered, refused in the Mac's words (or this computer's) before anything is made.
	if hire.APIKey && !hire.T3 {
		if offer := d.apiKeyOffer(); !offer.Available {
			writeStatus(w)(http.StatusConflict, offer.Refusal)
			return true
		}
	}
	// The conversation to keep, checked and held open before anything is made (hireresume.go): of the hire's own account,
	// had in the folder asked for, kept out by the core's records (taken under the lock, never held across the read),
	// and since they began (recordsBegan), or older, the owner's own pick from the sheet's Older group (FXGMRES-OLDER).
	if hire.Resume != "" {
		source, err := openResumeSource(resumeAsk{ID: hire.Resume, Account: hire.configDir, Folder: hire.Folder, GM: hire.Role == gmRole,
			Records: func(id string) string {
				d.mu.Lock()
				defer d.mu.Unlock()
				return d.resumeRecordsRefusal(id)
			}, Since: recordsBegan(), Older: who == callerPage, Now: time.Now})
		if err != nil {
			writeStatus(w)(refusalStatus(err), err.Error())
			return true
		}
		defer source.Close() // the engine closes it once copied; this, on every other way out
		hire.resume = source
	}
	hireInto := d.hireFromSetupSheet
	if hire.T3 {
		hireInto = func(h setupHire) (int, any, string) { return d.hireFromSetupSheetIntoT3(h, roles) }
	}
	status, answer, why := hireInto(hire)
	if answer == nil {
		writeStatus(w)(status, why)
		return true
	}
	writeJSON(w, status, answer)
	return true
}

// hireFromSetupSheetIntoT3 hires h into T3 Code, as the Mac's Deck.hire(as:in:answers:…)
// with `engine: "t3"`: through hireIntoT3, which refuses as the Mac does (the role, an
// account, hiring off, the hooks, the cooldown, the lane) before anything is made. The
// answer is the Mac's for any setup hire: the desk it's expected at, though a hire in
// T3 Code isn't seated at one (its agent reports with no tab).
func (d *Deck) hireFromSetupSheetIntoT3(h setupHire, roles []Role) (int, any, string) {
	i := slices.IndexFunc(roles, func(r Role) bool { return r.ID == h.Role })
	if i < 0 {
		return http.StatusNotFound, nil, "That role isn't there any more. Pick another."
	}
	// An ACP role is refused in its own words (the fence's sentence for the GM), not T3 Code's "Claude Code only".
	if Agent(roles[i].Agent).IsACP() {
		return http.StatusConflict, nil, acpHireRefusal(roles[i].Agent, h.byGM)
	}
	// A hire in T3 Code works outside Smolcorp's sandbox, so the General Manager's routes never make one: only you
	// do, from Setup in Smolcorp's window (FXSWEEP3P3 F-1). Refused before anything is looked at or made.
	if h.gmToken {
		return http.StatusForbidden, nil, gmT3HireRefusal
	}
	_, expected, pinned, status, why := d.setupSheetDesk(h)
	if status != 0 {
		return status, nil, why
	}
	var desk *int
	if at, ok := expected.(int); ok {
		desk = &at
	}
	status, why = d.hireIntoT3(t3Ask{Role: roles[i], Folder: h.Folder, Nickname: h.Nickname, Model: h.Model, Task: h.Task,
		Answers: h.Answers, Pinned: pinned, Desk: desk, Floor: max(0, h.Floor), Account: h.Account, APIKey: h.APIKey})
	if status != http.StatusNoContent {
		return status, nil, why
	}
	// Into T3 Code, the folder asked for is put first among the recent ones, as the Mac's hireIntoT3 does.
	d.mu.Lock()
	d.config.noteHireFolder(h.Folder)
	d.config.save()
	d.mu.Unlock()
	return http.StatusOK, d.setupSheetHired(h, expected), ""
}

// noteHireFolder puts folder first among the folders hires last started in, as
// the Mac's Config.noteHire: what GET /setup/hire/folders offers next time.
func (c *Config) noteHireFolder(folder string) {
	c.RecentHireFolders = append([]string{folder}, slices.DeleteFunc(slices.Clone(c.RecentHireFolders), func(f string) bool { return f == folder })...)
	c.RecentHireFolders = c.RecentHireFolders[:min(len(c.RecentHireFolders), recentHireFoldersMost)]
}
