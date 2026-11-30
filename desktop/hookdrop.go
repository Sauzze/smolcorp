package desktop

import (
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Why a hook dropped an event (FXHOOK1261). The hook never fails its session, so an event it doesn't send used to
// leave no trace: on macOS 27 a sandboxed desk's hook found no tty and dropped every event, and its hire was let go
// with "no word from it in 45 seconds", nobody knowing why. Now each event the hook drops before sending it has a
// reason, from a fixed list. A desk's hook, which has a key of its own, posts a note to the app saying only that: the
// reason, its agent and the kind of its tab, never the event. The core counts the notes per desk and reason, and
// Setup's self-test and the team (`gm team --json`) show them. Any other hook (the owner's own sessions', a sandboxed
// plain hire's through its relay, one with no key) writes one line to its stderr instead.
//
// What a note may do is what the desk's key may: it is taken only with a desk's own key (deskForKey, as /hook), and
// counted for that desk alone, never one it names (it names none). No free text, a fixed list of words in each header,
// and every count capped, so a desk can't grow the core's memory or write anything the owner reads.
//
// The core also counts the events /hook refuses (FXHOOKSENDDROP, 1.26.2), which the hook sends and never hears about:
// one with a desk's key on another desk's tab (403), counted for the key's desk; and one whose key no desk has (401),
// counted as a claim against the open desk whose recorded tmux socket its tab names (keyRefusedClaim). Anything on the
// computer can post that one, so both counts are only shown, and nothing ever decides anything by them: no prune,
// fire, restart, Bring back, start watch or desk state reads them (TestHookRefusalCountsAreOnlyShown).

// hookDroppedPath is where a desk's hook posts its note.
const hookDroppedPath = "/hook/dropped"

// The reasons, and the note's headers.
const (
	dropNoKey      = "no-key"      // no key to send with: none from its start, and its file couldn't be read
	dropNoTab      = "no-tab"      // no tab to name, so sending it would land on another session's (macHookTab)
	dropHeadlessID = "headless-id" // asked to report as headless, with a session id that can't be believed
	dropBadHeader  = "bad-header"  // a header the hook would send holds a control character
	dropBadRequest = "bad-request" // the request couldn't be made
	dropSendFailed = "send-failed" // sent, but no answer came: the app didn't answer in time, or couldn't be reached

	// Counted by the core, never by a note (hookDropRoute takes hookDropReasons alone).
	dropRefused    = "refused"     // /hook refused it as another desk's: 403, the key proved the desk
	dropKeyRefused = "key-refused" // /hook refused its key, its tab naming this desk's socket: 401, a claim only

	hookDropReasonHeader = "X-AgentDeck-Drop"
	hookDropTabHeader    = "X-AgentDeck-Tab-Kind"
)

// hookDropReasons is every reason, in the order they're shown.
var hookDropReasons = []string{dropNoKey, dropNoTab, dropHeadlessID, dropBadHeader, dropBadRequest, dropSendFailed}

// hookDropAgents and hookDropTabKinds are the only words a note's agent and tab kind may be.
var (
	hookDropAgents   = []string{string(Claude), string(Codex), string(Gemini), string(OpenCode), string(Grok), "other"}
	hookDropTabKinds = []string{"none", "launcher", "tmux", "wezterm", "kitty", "iterm", "ghostty", "tty", "headless", "other"}
)

// The caps: a count stops at hookDropMost, and at most hookDropDesks desks are counted. A desk new past that makes
// room first (noteHookDrop).
const (
	hookDropMost  = 9999
	hookDropDesks = 64
)

// hookDropCount is one desk's drops for one reason: how many, the agent and tab kind of the last, and when it came
// (the Deck's hookDropSeq then, and the clock's).
type hookDropCount struct {
	count          int
	agent, tabKind string
	last           uint64
	at             time.Time
}

// hookDropAgent is agent as a note says it: one of hookDropAgents.
func hookDropAgent(agent string) string {
	if slices.Contains(hookDropAgents, agent) {
		return agent
	}
	return "other"
}

// hookDropTabKind is the kind of tab, as a note says it: "none" for no tab, else its kind if known, else "other".
func hookDropTabKind(tab string) string {
	if tab == "" {
		return "none"
	}
	kind, _, _ := strings.Cut(tab, ":")
	if slices.Contains(hookDropTabKinds, kind) {
		return kind
	}
	return "other"
}

// hookDropLine is the one line a hook that can't post a note writes to its stderr.
func hookDropLine(reason string) string {
	return "smolcorp hook: event dropped (" + reason + ")"
}

// hookDropNote is a desk's note about a dropped event, to the app on port, with the desk's own key.
func hookDropNote(port int, key, reason, agent, tab string) (*http.Request, error) {
	note, err := http.NewRequest(http.MethodPost, fmt.Sprintf("http://127.0.0.1:%d%s", port, hookDroppedPath), nil)
	if err != nil {
		return nil, err
	}
	note.Header.Set(hookKeyHeader, key)
	note.Header.Set(hookDropReasonHeader, reason)
	note.Header.Set("X-AgentDeck-Agent", hookDropAgent(agent))
	note.Header.Set(hookDropTabHeader, hookDropTabKind(tab))
	return note, nil
}

// hookDropRoute answers a note: 204 once counted; 401 for no desk's key, 403 for the owner's sessions' key, which
// isn't a desk's; 400 for anything but a reason, an agent and a tab kind from their lists and an empty body.
func (d *Deck) hookDropRoute(w http.ResponseWriter, r *request) {
	desks := currentHookDesks()
	d.mu.Lock()
	desks.ownLaunchers = d.launcherHookHashes()
	d.mu.Unlock()
	key := r.Header.Get(hookKeyHeader)
	desk := desks.deskForKey(key)
	if desk == "" {
		if d.isHookKey(key) {
			writeStatus(w)(http.StatusForbidden, "Only a desk's own hook key sends this.")
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	// Each of its headers once (all are X-AgentDeck-), as /hook's.
	if hasSmuggledHookHeader(r.Header) {
		writeStatus(w)(http.StatusBadRequest, "A hook header came twice")
		return
	}
	reason, agent, kind := r.Header.Get(hookDropReasonHeader), r.Header.Get("X-AgentDeck-Agent"), r.Header.Get(hookDropTabHeader)
	if body, _ := io.ReadAll(io.LimitReader(r.Body, 1)); len(body) > 0 ||
		!slices.Contains(hookDropReasons, reason) || !slices.Contains(hookDropAgents, agent) || !slices.Contains(hookDropTabKinds, kind) {
		writeStatus(w)(http.StatusBadRequest, "Not a note this app takes.")
		return
	}
	d.noteHookDrop(desk, reason, agent, kind, desks.holds)
	w.WriteHeader(http.StatusNoContent)
}

// holds is whether desk is one of k's, open now: a hire's id with a key, or a launcher's desk with a key of its own.
func (k hookDesks) holds(desk string) bool {
	if _, ok := k.hashes[desk]; ok {
		return true
	}
	id, ok := strings.CutPrefix(desk, launcherDesk(""))
	return ok && k.ownLaunchers[id] != ""
}

// noteHookDrop counts one of desk's dropped events, within the caps. A desk new when hookDropDesks are counted makes
// room first: the counts of desks no longer open (open says which are) go, else those of the desk heard from
// longest ago. Desks let go would otherwise hold their slots until the app restarts, and once 64 had sent a note,
// every new desk's drops would go uncounted (RT126HOOK1261 O1).
func (d *Deck) noteHookDrop(desk, reason, agent, kind string, open func(desk string) bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.hookDrops == nil {
		d.hookDrops = map[string]map[string]*hookDropCount{}
	}
	byReason := d.hookDrops[desk]
	if byReason == nil {
		if len(d.hookDrops) >= hookDropDesks {
			d.makeHookDropRoom(open)
		}
		byReason = map[string]*hookDropCount{}
		d.hookDrops[desk] = byReason
	}
	c := byReason[reason]
	if c == nil {
		c = &hookDropCount{}
		byReason[reason] = c
	}
	d.hookDropSeq++
	c.count = min(c.count+1, hookDropMost)
	c.agent, c.tabKind, c.last, c.at = agent, kind, d.hookDropSeq, time.Now()
}

// keyRefusedClaim counts an event /hook refused for its key as a claim against the open desk whose recorded tmux
// socket its tab names, spelt and resolved as for a desk's own event (deskOfTab), never through a link (tabThroughLink).
// A tab naming no desk's socket counts for no desk. Display only: the request proved nothing.
func (d *Deck) keyRefusedClaim(desks hookDesks, agent, tab string) {
	kind, _, _ := splitTab(tab)
	if desk := desks.deskOfTab(tab); kind == "tmux" && desk != "" && !tabThroughLink(desk, tab) {
		d.noteHookDrop(desk, dropKeyRefused, hookDropAgent(agent), kind, desks.holds)
	}
}

// makeHookDropRoom drops the counts of every desk not open, and if that frees no slot, those of the desk whose last
// note is the oldest. d.mu is held.
func (d *Deck) makeHookDropRoom(open func(desk string) bool) {
	for desk := range d.hookDrops {
		if !open(desk) {
			delete(d.hookDrops, desk)
		}
	}
	if len(d.hookDrops) < hookDropDesks {
		return
	}
	oldest, oldestLast := "", uint64(0)
	for desk, byReason := range d.hookDrops {
		last := uint64(0)
		for _, c := range byReason {
			last = max(last, c.last)
		}
		if oldest == "" || last < oldestLast {
			oldest, oldestLast = desk, last
		}
	}
	delete(d.hookDrops, oldest)
}

// hookDropText is what is shown of desk's drops: "hook events dropped: N (reason)", each reason in turn with the
// agent and tab kind of its last (a send that failed in words, with how long ago its last was); then, apart, the
// events /hook refused as another desk's, and the claim for those refused for their key; or "" for none. Fixed
// words and counts only: never a key, a tab, a session or a path.
func (d *Deck) hookDropText(desk string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return hookDropTextOf(d.hookDrops[desk])
}

func hookDropTextOf(byReason map[string]*hookDropCount) string {
	total, parts, lines := 0, []string{}, []string{}
	for _, reason := range hookDropReasons {
		if c := byReason[reason]; c != nil {
			total += c.count
			if reason == dropSendFailed {
				parts = append(parts, strconv.Itoa(c.count)+" (send failed: timeout or office unreachable, "+c.agent+" in "+c.tabKind+", last "+viewerAgo(c.at)+")")
			} else {
				parts = append(parts, strconv.Itoa(c.count)+" ("+reason+", "+c.agent+" in "+c.tabKind+")")
			}
		}
	}
	switch len(parts) {
	case 0:
	case 1:
		lines = append(lines, "hook events dropped: "+parts[0])
	default:
		lines = append(lines, "hook events dropped: "+strconv.Itoa(total)+": "+strings.Join(parts, ", "))
	}
	if c := byReason[dropRefused]; c != nil {
		lines = append(lines, "hook events refused as not its desk: "+strconv.Itoa(c.count)+" ("+c.agent+" in "+c.tabKind+", last "+viewerAgo(c.at)+")")
	}
	if c := byReason[dropKeyRefused]; c != nil {
		lines = append(lines, "a hook naming this desk's window was refused: its key wasn't accepted ("+strconv.Itoa(c.count)+", last "+viewerAgo(c.at)+")")
	}
	return strings.Join(lines, "; ")
}

// hookDropCheck is the self-test's line for the desks whose hooks dropped events, or nil for none. It is only worth
// knowing, never in the way: a desk's own note mustn't make the checklist not ready.
func (d *Deck) hookDropCheck() *check {
	d.mu.Lock()
	drops := maps.Clone(d.hookDrops)
	lines := map[string]string{}
	for desk, byReason := range drops {
		if text := hookDropTextOf(byReason); text != "" {
			lines[desk] = text
		}
	}
	d.mu.Unlock()
	if len(lines) == 0 {
		return nil
	}
	names := map[string]string{}
	for _, h := range readRegistry(registryPath(), false).hires {
		names[h.ID] = h.Name
	}
	detail := []string{}
	for _, desk := range slices.Sorted(maps.Keys(lines)) {
		name := names[desk]
		if name == "" {
			name = desk
		}
		detail = append(detail, name+": "+lines[desk]+".")
	}
	return &check{ID: "hookdrops", Status: checkInfo, Title: "Some desks' hook events were dropped or refused", Detail: strings.Join(detail, " ")}
}
