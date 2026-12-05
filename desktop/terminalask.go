package desktop

import (
	"crypto/rand"
	"fmt"
	"math/big"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

// A terminal asks for a key (SANDBOX-PLAN §3.1 and the owner's B3, SK2). No file holds a key that opens anything, so
// a program you start yourself in a terminal gets one only by asking Smolcorp, and only once you say yes in
// Smolcorp's own window:
//   - `smolcorp gm login`, a General Manager you start yourself (under the Mac app, with "Allow a General Manager
//     started by hand" on), is given a new GM token, at each start;
//   - `smolcorp demo`, `smolcorp status` and `smolcorp desks` are given a key that opens what a tool's opens, until
//     Smolcorp stops: the demo's office, and the owner's reads of the team.
//
// The terminal sends POST /terminal/ask and gets a short code to print (4-7-2-9) and a ticket only it holds. Setup
// shows the ask, with the folder the terminal says it runs in and the same code: Allow is offered only once you've
// ticked that the code in the terminal is the same. The terminal waits with GET /terminal/ask?ticket=…, and the key
// comes back on that ticket once, to that process, which keeps it in memory. Any program of yours can ask; none can
// see another ask's code or ticket, or answer one. Only Smolcorp's own Settings window answers, never a browser's
// Setup, whose cookie other programs can read, or whose link they can use first (the owner's B8 STRICT, 13 Nov), and
// never the phone. So under the Mac app its Settings window answers, and on Windows with WebView2 Smolcorp's own
// Settings window there (settingswindow.go, FXWINTOOLASK). Where Smolcorp has no window of its own (Linux, a Windows
// without WebView2, `smolcorp serve`) nothing answers, and a terminal's ask is refused at once, in words that say so,
// as Setup says it too (terminalAskOff).
//
// On Windows there's no sandbox, so a hire can ask as well as you, and print the code in its own window
// (RT126SWEEP2 P4 F4). So there the window also says which program asked, as Windows itself says it: the program
// holding the asking connection, and the programs that started it (askprogram.go). The folder is still the asker's
// own words. On a Mac a hire in its sandbox still reaches Smolcorp's port, so an ask from a program in a sandbox is
// refused, as is one no program holds any more, and one macOS can't tell is shown as one that may be a hire's
// (RT126SWEEP3 P4 F1, askprogram.go).

// terminalAskPath is the terminal's route: POST asks, GET waits for the answer.
const terminalAskPath = "/terminal/ask"

// The kinds of ask, as internal/gm's AskGM and AskTool.
const (
	askGM   = "gm"
	askTool = "tool"
)

// terminalAsk is one ask, in memory only.
type terminalAsk struct {
	id     string // the page names the ask by it
	ticket string // the asking process's alone
	kind   string
	folder string // as the terminal said it: shown, never trusted
	code   string // four digits, unique among the asks waiting
	asked  time.Time
	answer string   // "", askAnswering, "allow", "deny"
	asker  askAsker // which program asked, where the system can say (askprogram.go)
	key    string   // on allow, until the terminal takes it
	// startID is a login's start id on allow, when its process was told: the GM's root's (gmhandover.go); else, on a
	// Mac, noHandover says why its GM gets no token.
	startID    string
	noHandover string
	done       chan struct{}
	// For "Remember this General Manager" (gmremember.go): what the system read of the asker, what the terminal said
	// of itself, why it can't be remembered ("" if it can), whether the two differ, and whether a remembered GM
	// that would have let it in still runs.
	facts           askerFacts
	claims          askClaims
	whyNot          string
	differ, running bool
	// updated: a grant fits it but for the smolcorp program's build, changed since it was remembered (Windows).
	updated bool
}

// terminalAsks are the asks waiting, or answered and not yet taken.
type terminalAsks struct {
	mu  sync.Mutex
	all []*terminalAsk
}

const (
	// askLifetime is how long an ask waits for you, and an answer for its terminal.
	askLifetime = 3 * time.Minute
	// asksMost is how many asks may wait at once: more are refused, so a program can't bury yours in its own.
	asksMost = 3
	// askFolderMost is the most of a folder's path that is kept and shown.
	askFolderMost = 300
)

// askAnswering marks an ask the owner is answering: no second answer finds it (a double click on Allow, or a
// Deny racing it), and its terminal is still told "waiting".
const askAnswering = "answering"

// askWait is how long one GET waits for an answer before saying "waiting": a variable, for the tests.
var askWait = 20 * time.Second

// askCode is four random digits.
func askCode() string {
	n, _ := rand.Int(rand.Reader, big.NewInt(10_000))
	return fmt.Sprintf("%04d", n.Int64())
}

// askCodeShown is a code as the terminal and the window show it: 4-7-2-9.
func askCodeShown(code string) string { return strings.Join(strings.Split(code, ""), "-") }

// askFolder is the folder as it is shown: printable, one line, cut short.
func askFolder(folder string) string {
	folder = strings.Map(func(r rune) rune {
		if unicode.IsPrint(r) {
			return r
		}
		return -1
	}, folder)
	if len([]rune(folder)) > askFolderMost {
		folder = string([]rune(folder)[:askFolderMost]) + "…"
	}
	return folder
}

// prune drops what ran out. The caller holds a.mu.
func (a *terminalAsks) prune(now time.Time) {
	a.all = slices.DeleteFunc(a.all, func(ask *terminalAsk) bool { return now.Sub(ask.asked) > askLifetime })
}

// asksFull is what an ask is told while asksMost are waiting.
const asksFull = "Smolcorp already has asks waiting for you: answer them in Smolcorp's window first."

// full is whether asksMost asks are waiting already. The caller holds a.mu.
func (a *terminalAsks) full(now time.Time) bool {
	a.prune(now)
	waiting := 0
	for _, ask := range a.all {
		if ask.answer == "" {
			waiting++
		}
	}
	return waiting >= asksMost
}

// isFull is full, for a caller that doesn't hold a.mu: checked before the asker is read (askingProgram), so an ask
// that is refused anyway costs no look at Windows' tables (RT126FIXREVIEW-WINTOOLASK O3).
func (a *terminalAsks) isFull() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.full(time.Now())
}

// add makes an ask, or says why not.
func (a *terminalAsks) add(kind, folder string, asker askAsker) (*terminalAsk, string) {
	return a.addRead(kind, folder, asker, askerFacts{}, askClaims{})
}

// addRead is add, with what the system read of the asker and what it said of itself.
func (a *terminalAsks) addRead(kind, folder string, asker askAsker, facts askerFacts, claims askClaims) (*terminalAsk, string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	now := time.Now()
	if a.full(now) {
		return nil, asksFull
	}
	ask := &terminalAsk{id: newID(), ticket: randomKey(), kind: kind, folder: askFolder(folder), asker: asker, asked: now, done: make(chan struct{}),
		facts: facts, claims: claims, whyNot: rememberWhyNot(kind, facts, claims), differ: claimsDiffer(facts, claims)}
	// A code no other ask has, so a program can't ask until its code is yours.
	for ask.code = askCode(); slices.ContainsFunc(a.all, func(other *terminalAsk) bool { return other.code == ask.code }); {
		ask.code = askCode()
	}
	a.all = append(a.all, ask)
	return ask, ""
}

// waiting is the asks waiting for an answer, as the page shows them: never a ticket or a key.
func (a *terminalAsks) waiting() []map[string]any {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prune(time.Now())
	var shown []map[string]any
	for _, ask := range a.all {
		if ask.answer == "" {
			one := map[string]any{"id": ask.id, "kind": ask.kind, "folder": ask.folder,
				"code": askCodeShown(ask.code), "askedAt": ask.asked.UnixMilli()}
			ask.asker.shown(one)
			if ask.kind == askGM {
				// What Remember needs (gmremember.go): whether it's offered, the command the terminal says it runs, and
				// the window's flags.
				one["rememberable"], one["command"] = ask.whyNot == "", askFolder(strings.Join(ask.claims.argv, " "))
				one["claimsDiffer"], one["rememberedRunning"] = ask.differ, ask.running
				one["rememberedBeforeUpdate"] = ask.updated
				// What Remember keeps, for the window to show before it's ticked (RTRMBCORE O3): the command word by
				// word and its conversation, as the system read them, whole (rememberNotWhole). Where it can't be
				// remembered, the core's words when they say why: claims that differ, a command too long to show, or the
				// database opt-in on a Mac (rememberDatabaseSaid).
				if ask.whyNot == "" {
					id, _ := resumeOf(ask.facts.argv)
					one["argv"], one["conversation"] = slices.Clone(ask.facts.argv), id
					// Each part of the program's path outside ASCII, with its scripts, on a line of its own (RTRMBFINALR3 O1).
					if parts := askPathScripts(ask.facts.argv[0]); len(parts) > 0 {
						one["programScripts"] = parts
					}
				}
				if ask.differ {
					one["rememberSaid"] = rememberClaimsDiffer
				} else if ask.whyNot == rememberNotWhole || rememberDatabaseSaid(ask.whyNot) {
					one["rememberSaid"] = ask.whyNot
				}
				if ask.updated {
					// Never "after an update" as a fact: a program put in its place looks the same (RTRMBWIN O3).
					one["rememberedChangedSaid"] = rememberProgramChanged
				}
			}
			shown = append(shown, one)
		}
	}
	return shown
}

// find is the ask waiting with id and code, or nil. The caller holds a.mu.
func (a *terminalAsks) find(id, code string) *terminalAsk {
	code = strings.ReplaceAll(code, "-", "")
	for _, ask := range a.all {
		if ask.answer == "" && constantTimeEqual(ask.id, id) && constantTimeEqual(ask.code, code) {
			return ask
		}
	}
	return nil
}

// byTicket is the ask with ticket, or nil. The caller holds a.mu.
func (a *terminalAsks) byTicket(ticket string) *terminalAsk {
	var found *terminalAsk
	for _, ask := range a.all {
		if ticket != "" && constantTimeEqual(ask.ticket, ticket) {
			found = ask
		}
	}
	return found
}

// claim is the ask waiting with id and code, marked as being answered so no other answer finds it; nil if none.
func (a *terminalAsks) claim(id, code string) *terminalAsk {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prune(time.Now())
	ask := a.find(id, code)
	if ask != nil {
		ask.answer = askAnswering
	}
	return ask
}

// markRunning notes that a remembered General Manager would have let ask in, but still runs (gmremember.go).
func (a *terminalAsks) markRunning(ask *terminalAsk) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ask.running = true
}

// markUpdated notes that the remembered General Manager fits ask but for the smolcorp program's build, changed since it
// was remembered (gmremember.go).
func (a *terminalAsks) markUpdated(ask *terminalAsk) {
	a.mu.Lock()
	defer a.mu.Unlock()
	ask.updated = true
}

// release puts back an ask whose answer couldn't be given, to wait as before.
func (a *terminalAsks) release(ask *terminalAsk) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ask.answer == askAnswering {
		ask.answer = ""
	}
}

// settle gives a claimed ask its answer, and the key on allow.
func (a *terminalAsks) settle(ask *terminalAsk, answer, key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ask.answer != askAnswering {
		return
	}
	ask.answer, ask.key = answer, key
	close(ask.done)
}

// take is what the terminal holding ticket is told: "waiting", "allowed" with its key (once: the ask goes), or
// "denied". Not found: it ran out, was taken, or never was.
func (a *terminalAsks) take(ticket string) (state, key string, found bool) {
	state, key, _, _, found = a.takeStarted(ticket)
	return state, key, found
}

// takeStarted is take, with a login's start id on allow, or why it has none (a Mac's GM login).
func (a *terminalAsks) takeStarted(ticket string) (state, key, startID, noHandover string, found bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.prune(time.Now())
	ask := a.byTicket(ticket)
	if ask == nil {
		return "", "", "", "", false
	}
	switch ask.answer {
	case "", askAnswering:
		return "waiting", "", "", "", true
	case "deny":
		a.all = slices.DeleteFunc(a.all, func(other *terminalAsk) bool { return other == ask })
		return "denied", "", "", "", true
	}
	key, ask.key = ask.key, ""
	a.all = slices.DeleteFunc(a.all, func(other *terminalAsk) bool { return other == ask })
	return "allowed", key, ask.startID, ask.noHandover, true
}

// doneOf is the channel closed once the ask with ticket is answered, or nil.
func (a *terminalAsks) doneOf(ticket string) <-chan struct{} {
	a.mu.Lock()
	defer a.mu.Unlock()
	if ask := a.byTicket(ticket); ask != nil {
		return ask.done
	}
	return nil
}

// terminalAskRoute is POST and GET /terminal/ask, from this computer only.
func (d *Deck) terminalAskRoute(w http.ResponseWriter, r *request) {
	switch r.Method {
	case http.MethodPost:
		// A web page can't send this header to another site, so no page you visit can ask.
		if r.Header.Get(setupHeader) != "1" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		kind := r.URL.Query().Get("kind")
		if kind != askGM && kind != askTool {
			writeStatus(w)(http.StatusBadRequest, "Say kind=gm or kind=tool.")
			return
		}
		// Where Smolcorp has no window of its own nothing may answer it (the owner's B8 STRICT): said now, not after
		// three minutes of waiting.
		if kind == askTool && !d.ownSettingsWindow() {
			writeStatus(w)(http.StatusForbidden, terminalAskOffHere())
			return
		}
		if kind == askGM {
			d.mu.Lock()
			allowed := d.byHandAllowed()
			d.mu.Unlock()
			if !allowed {
				writeStatus(w)(http.StatusForbidden, gmLoginOff(d.macHost() != nil, d.ownSettingsWindow()))
				return
			}
		}
		// Refused while full before the asker is read: asked again by add, as one may have come meanwhile.
		if d.asks.isFull() {
			writeStatus(w)(http.StatusTooManyRequests, asksFull)
			return
		}
		// On a Mac, a program in a sandbox, as a hire is, is refused: only one in none, as your terminal is, may ask
		// (askprogram.go, RT126SWEEP3 P4 F1). So is an ask no program holds any more, which couldn't read its ticket
		// (RT126SWEEP3FIXP4 N2): neither is listed, so neither takes a place in the queue.
		asker := askingProgram(r.Request)
		switch asker.sandbox {
		case sandboxInside:
			writeStatus(w)(http.StatusForbidden, askFromASandbox)
			return
		case sandboxNoAsker:
			writeStatus(w)(http.StatusForbidden, askNoAsker)
			return
		}
		// What the system read of the asker, and what it says of itself, for Remember (gmremember.go).
		facts, claims := askerFacts{}, askClaims{}
		if kind == askGM {
			facts, claims = d.withDatabaseOpen(d.withDeskParents(askerFactsOf(r.Request, asker))), claimsOf(r.URL.Query())
		}
		ask, why := d.asks.addRead(kind, r.URL.Query().Get("folder"), asker, facts, claims)
		if ask == nil {
			writeStatus(w)(http.StatusTooManyRequests, why)
			return
		}
		answer := map[string]any{"ticket": ask.ticket, "code": askCodeShown(ask.code),
			"expiresIn": int(askLifetime.Seconds()), "where": askWhere(d.macHost() != nil, d.ownSettingsWindow())}
		// The General Manager Smolcorp remembers is let in at once: its ticket takes the new token, as after a click.
		if d.letInRemembered(ask) {
			answer["remembered"] = true
		}
		writeJSON(w, http.StatusOK, answer)
	case http.MethodGet:
		ticket := r.URL.Query().Get("ticket")
		if done := d.asks.doneOf(ticket); done != nil {
			select {
			case <-done:
			case <-time.After(askWait):
			case <-r.Context().Done():
			}
		}
		state, key, startID, noHandover, found := d.asks.takeStarted(ticket)
		if !found {
			writeStatus(w)(http.StatusNotFound, "This ask ran out or was already answered. Ask again.")
			return
		}
		answer := map[string]any{"state": state}
		if key != "" {
			answer["key"] = key
		}
		if startID != "" {
			answer["startID"] = startID
		}
		if noHandover != "" {
			answer["handover"], answer["why"] = "no", noHandover
		}
		writeJSON(w, http.StatusOK, answer)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// gmLoginOff is why `smolcorp gm login` isn't taken: the setting is off, or Smolcorp has no window of its own here
// to say yes in (window).
func gmLoginOff(mac, window bool) string {
	switch {
	case mac:
		return "Turn on Allow a General Manager started by hand in Smolcorp's Settings, Hires and roles, then run smolcorp gm login again."
	case window:
		return "Turn on Allow a General Manager started by hand in Smolcorp's Settings window (the tray icon, then Open Setup…), " +
			"Hires and roles, then run smolcorp gm login again."
	}
	return "A General Manager you start yourself needs Smolcorp's own Settings window to say yes in, and this computer has none: " +
		"here, hire your General Manager from Setup."
}

// terminalAskOff is why, where Smolcorp has no window of its own, no terminal is given a key, as the terminal and
// Setup say it: only that window may say yes to it (the owner's B8 STRICT). On Windows, why the window isn't there:
// Smolcorp runs as `smolcorp serve` (app false), WebView2 was found but made no window (broken), or WebView2 isn't
// installed; the tray is named only where there is one (RT126FIXREVIEW-WINTOOLASK O6). Elsewhere (Linux) the words
// say what RELEASE-NOTES.md says: no window of Smolcorp's own to say yes in yet, and never the phone, which doesn't
// answer a terminal's ask (the owner's Q8; RT126FIXREVIEW-WINTOOLASKR1 O2).
func terminalAskOff(goos string, app, broken bool) string {
	if goos != "windows" {
		return "On this computer, only a window of Smolcorp's own may let a command in a terminal into Smolcorp, and there's " +
			"none here yet. A setup page in a browser can't, as another program could be using it. So smolcorp demo, status " +
			"and desks don't run here: see your team and set things up in Setup (the tray icon, then Open Setup…)."
	}
	why, setup := "", "Setup (the tray icon, then Open Setup…)"
	switch {
	case !app:
		why, setup = "That window comes with Smolcorp's app, and Smolcorp is running here as smolcorp serve, which has no windows.",
			"Setup, at the address smolcorp serve printed"
	case broken:
		why = "That window didn't open this time: quit Smolcorp and open it again to try once more."
	default:
		why = "That window needs the Microsoft Edge WebView2 Runtime, free from Microsoft, and this computer doesn't have it."
	}
	return "On this computer, only Smolcorp's own Settings window may let a command in a terminal into Smolcorp: a setup page " +
		"in a browser can't, as another program could be using it. " + why + " Until the window can open, smolcorp demo, status " +
		"and desks don't run here: see your team and set things up in " + setup + "."
}

// terminalAskOffHere is terminalAskOff for this computer and this run of Smolcorp.
func terminalAskOffHere() string {
	return terminalAskOff(runtime.GOOS, settingsWindowApp.Load(), settingsWindowBroken.Load())
}

// askWhere is where the terminal tells you to look: the Mac's Settings, or Windows' own Settings window. (Where
// Smolcorp has neither, the ask is refused before this is said.)
func askWhere(mac, window bool) string {
	switch {
	case mac:
		return "Smolcorp's Settings (menu bar icon, then Settings…)"
	case window:
		return "Smolcorp's Settings window (the tray icon, then Open Setup…)"
	}
	return "Smolcorp's setup page (the tray icon, then Open Setup…)"
}

// answerTerminalAsk is POST /setup/terminal/answer?id=…&code=…&answer=allow|deny, the page's alone, and only Smolcorp's
// own Settings window's, under the Mac app and on Windows with WebView2: never a browser's Setup, nor the phone, and
// where Smolcorp has no window of its own nobody's (terminalAskOff). The code is the one the page showed, which you
// ticked as the terminal's.
func (rt *router) answerTerminalAsk(w http.ResponseWriter, r *request) {
	d := rt.deck
	if !d.ownSettingsWindow() {
		writeStatus(w)(http.StatusForbidden, terminalAskOffHere())
		return
	}
	if !d.isWindowPage(r.Request) {
		writeStatus(w)(http.StatusForbidden, "Answer this in Smolcorp's own Settings window, not in a browser.")
		return
	}
	query := r.URL.Query()
	answer := query.Get("answer")
	if answer != "allow" && answer != "deny" {
		writeStatus(w)(http.StatusBadRequest, "Say answer=allow or answer=deny.")
		return
	}
	// Remember this General Manager (gmremember.go), with the Allow alone: for 7, 30 or 90 days, 30 with no value.
	days, remember := 0, query.Has("remember")
	if remember {
		var ok bool
		if days, ok = rememberDays(query.Get("remember")); !ok || answer != "allow" || len(query["remember"]) > 1 {
			writeStatus(w)(http.StatusBadRequest, "Say remember=7, 30 or 90 (days), with answer=allow.")
			return
		}
	}
	// Claimed under the asks' lock: a second Allow, or a Deny racing this one, finds nothing (404), so the GM's token
	// is rotated once, and only for the answer that hands it out.
	ask := d.asks.claim(query.Get("id"), query.Get("code"))
	if ask == nil {
		writeStatus(w)(http.StatusNotFound, "This ask ran out, or was answered already.")
		return
	}
	if answer == "deny" {
		d.asks.settle(ask, "deny", "")
		writeJSON(w, http.StatusOK, map[string]any{"answered": "deny"})
		return
	}
	// On a Mac, a login whose process couldn't be told gets nothing (gmhandover.go), so its Allow makes no new token:
	// the GM working now keeps its own (RTGMHANDR1 O-A). The answer says why. With Remember ticked too: nothing is
	// remembered for it either, as the GM it would let in again could never be handed its token.
	if d.loginUntold(ask) {
		key, why := d.keyForLogin(ask.kind, false)
		if key == "" && why == gmLoginUntold {
			d.asks.mu.Lock()
			ask.noHandover = gmLoginUntold
			d.asks.mu.Unlock()
			d.asks.settle(ask, "allow", "")
			writeJSON(w, http.StatusOK, map[string]any{"answered": "allow"})
			return
		}
		d.asks.release(ask)
		writeStatus(w)(http.StatusConflict, why)
		return
	}
	if remember {
		key, status, why := d.allowAndRemember(ask, days)
		if key == "" {
			d.asks.release(ask)
			writeStatus(w)(status, why)
			return
		}
		d.settleAllowed(ask, key)
		writeJSON(w, http.StatusOK, map[string]any{"answered": "allow", "remembered": true})
		return
	}
	key, why := d.keyForAsk(ask.kind)
	if key == "" {
		d.asks.release(ask)
		writeStatus(w)(http.StatusConflict, why)
		return
	}
	d.settleAllowed(ask, key)
	writeJSON(w, http.StatusOK, map[string]any{"answered": "allow"})
}

// loginUntold is whether ask is a GM login on a Mac whose process couldn't be told (gmhandover.go): its GM could never
// be handed the token, so no Allow, by a click or through a remembered grant, makes one for it.
func (d *Deck) loginUntold(ask *terminalAsk) bool {
	return ask.kind == askGM && gmHandOverHere && ask.asker.login.pid <= 1
}

// settleAllowed settles ask as allowed with key, the one way every Allow of it goes: the owner's click, Allow with
// Remember, and a remembered GM let in without a click (gmremember.go). On a Mac a GM login's process becomes the GM's
// root (gmhandover.go), and its answer is its start id, never the token: the GM it starts asks the core for that.
// Where its process couldn't be told, the token changed meanwhile or "by hand" went off, the answer says why, and that
// is returned ("" once rooted, and always off a Mac). Never with d.mu held.
func (d *Deck) settleAllowed(ask *terminalAsk, key string) string {
	why := ""
	if ask.kind == askGM && gmHandOverHere {
		var id string
		id, why = d.rootByHand(ask.asker.login, key)
		d.asks.mu.Lock()
		ask.startID, ask.noHandover = id, why
		d.asks.mu.Unlock()
		key = ""
	}
	d.asks.settle(ask, "allow", key)
	return why
}

// toolKeysMost is how many terminals may hold a tool's key at once: an older one stops working.
const toolKeysMost = 4

// keyForAsk is the key an allowed ask is given, or "" and why not.
func (d *Deck) keyForAsk(kind string) (string, string) { return d.keyForLogin(kind, true) }

// keyForLogin is keyForAsk, told whether the GM login's process could be told: when it couldn't, "" and gmLoginUntold,
// after the refusals that change nothing and before any new token is made (RTGMHANDR1 O-A).
func (d *Deck) keyForLogin(kind string, told bool) (string, string) {
	if kind == askTool {
		key := randomKey()
		d.mu.Lock()
		d.access.toolKeys = append(d.access.toolKeys, key)
		if len(d.access.toolKeys) > toolKeysMost {
			d.access.toolKeys = d.access.toolKeys[len(d.access.toolKeys)-toolKeysMost:]
		}
		d.mu.Unlock()
		return key, ""
	}
	// A General Manager you start yourself gets a new token at each start: one an earlier start held stops working.
	// Never while a GM is being hired: Make this my hired General Manager switches "by hand" off once its hire has
	// started, and a token given in between would go on working with the setting off (RT126GMRES-R4 N2). Held until
	// the token is given, so neither goes ahead in the middle of the other.
	if !d.gmHiring.TryLock() {
		return "", gmBeingHired
	}
	defer d.gmHiring.Unlock()
	return d.gmKeyHeld(nil, told)
}

// gmKeyHeld is keyForAsk's General Manager's token, for a caller that holds d.gmHiring. letIn is a remembered GM's
// (gmremember.go): asked under d.mu once the token is made, it says whether the grant still lets it in (none forgot it
// meanwhile, the cap not reached); if not, the new token goes to nobody. nil for the owner's click. told is false for
// a Mac login whose process couldn't be told (keyForLogin): "" and gmLoginUntold then, after the refusals that change
// nothing and before any new token is made.
func (d *Deck) gmKeyHeld(letIn func() bool, told bool) (string, string) {
	d.mu.Lock()
	allowed := d.byHandAllowed()
	d.mu.Unlock()
	if !allowed {
		return "", gmLoginOff(d.macHost() != nil, d.ownSettingsWindow())
	}
	// While the records' key can't be read no new token is kept (gmTokenKeeper.writeNow), so none is given: refused
	// with Setup's reason, as a rotation in Setup is (RT126SK1R4 follow-up 3), and the token from before goes on
	// working, now and after the restart. Nor is the manager turned on then: refused before anything changes.
	if recordsHeldOnly() {
		return "", recordsHeldAnswer
	}
	if !told {
		return "", gmLoginUntold
	}
	// The owner's Allow, in Smolcorp's own window, is their yes to a General Manager running the team, as Hire your
	// General Manager is (hireGMFromSetup): a GM given its token with the manager off would be told 409 at its first
	// call. So once its token is made, the manager goes on in the same step, saved and sealed as POST /setup/gm/manager
	// does it; with no token made, nothing changes. Hire and fire from the office is left as it is.
	if !d.rotateGMToken() {
		return "", "The General Manager's new token couldn't be saved. Try again."
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if letIn != nil && !letIn() {
		return "", rememberForgottenNow
	}
	// The token made for this login, as d.mu is held: the rows' clock (rememberClock) switches "by hand" off here, in
	// place of a switch made before the login becomes the root (rootByHand), which then reads it.
	token := d.gmToken
	// "By hand" switched off between the rotate and here ended the token just made: the login is told so, as at the
	// top, and the manager isn't turned on for a GM that has no token. (d.mu is held: the held forms, not macHost.)
	if token == "" || !d.byHandAllowed() {
		return "", gmLoginOff(d.mac.host != nil, d.ownSettingsWindowHeld())
	}
	// Whether the GM came in through the grant (a Forget then signs it out), and when it was given its token: a
	// remembered GM isn't let in over it (byHandLive).
	d.gmHand.viaGrant, d.gmHand.given = letIn != nil, rememberClock()
	if !d.config.ManagerEnabled {
		d.config.ManagerEnabled = true
		d.config.save()
		d.changed()
	}
	return token, ""
}
