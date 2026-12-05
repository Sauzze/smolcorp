package desktop

import (
	"net/http"
	"slices"
	"strings"
)

// routeRow says which callers may use a setup route: one row of the table
// Tests/fixtures/frontdesk/routes.json, which the Mac app writes from its
// SetupRoutes. The table below is a copy of it kept in step by a test
// (TestTheRouteTableIsTheFixture), since the fixture lives under Tests/ and
// cannot be embedded.
type routeRow struct {
	method string
	// A path, or a prefix ending in /*.
	path    string
	callers []string
}

var routeTable = []routeRow{
	{"GET", "/setup/gm/team", []string{"gm", "page", "tool"}},
	{"GET", "/setup/gm/events", []string{"gm", "page", "tool"}},
	{"GET", "/setup/gm/version", []string{"gm", "page", "tool"}},
	{"GET", "/setup/gm/outbox", []string{"gm", "page", "tool"}},
	{"GET", "/setup/gm/watches", []string{"gm", "page", "tool"}},
	{"GET", "/setup/gm/approvals", []string{"gm", "page", "tool"}},
	{"GET", "/setup/gm/screens", []string{"gm", "page", "tool"}},
	{"POST", "/setup/gm/hire", []string{"gm", "page"}},
	{"POST", "/setup/gm/fire", []string{"gm", "page"}},
	{"POST", "/setup/gm/brief", []string{"gm", "page"}},
	{"POST", "/setup/gm/tile", []string{"gm", "page"}},
	{"POST", "/setup/gm/screen", []string{"gm", "page"}},
	{"POST", "/setup/gm/send", []string{"gm", "page", "hire"}},
	{"POST", "/setup/gm/contacts", []string{"gm", "page"}},
	{"POST", "/setup/gm/registry", []string{"gm", "page"}},
	{"POST", "/setup/gm/nickname", []string{"gm", "page"}},
	{"GET", "/setup/gm/registry", []string{"page"}},
	{"POST", "/setup/gm/watch", []string{"gm", "page"}},
	{"POST", "/setup/gm/unwatch", []string{"gm", "page"}},
	{"DELETE", "/setup/gm/unwatch", []string{"gm", "page"}},
	{"POST", "/setup/gm/manager", []string{"gm", "page"}},
	{"POST", "/setup/gm/token/rotate", []string{"page"}},
	{"POST", "/setup/gm/by-hand", []string{"page"}},
	{"GET", "/setup/gm/memory", []string{"gm", "page"}},
	{"POST", "/setup/gm/memory/propose", []string{"gm", "page"}},
	{"POST", "/setup/gm/memory/withdraw", []string{"gm", "page"}},
	{"GET", "/setup/gm/memory/notes", []string{"page"}},
	{"POST", "/setup/gm/memory/keep", []string{"page"}},
	{"POST", "/setup/gm/memory/edit", []string{"page"}},
	{"POST", "/setup/gm/memory/drop", []string{"page"}},
	{"POST", "/setup/gm/memory/forget", []string{"page"}},
	{"*", "/setup/gm/memory/*", []string{"page"}},
	{"*", "/setup/gm/owner/*", []string{"page"}},
	{"*", "/setup/gm/*", []string{"gm", "page"}},
	{"POST", "/setup/hire", []string{"gm", "page"}},
	{"POST", "/setup/hire/gm", []string{"gm", "page"}},
	{"GET", "/setup/hire/gm/preflight", []string{"page"}},
	{"POST", "/setup/hiring", []string{"gm", "page"}},
	{"POST", "/setup/hiring/choose", []string{"page"}},
	{"POST", "/setup/hire-folder", []string{"page"}},
	{"GET", "/setup/hire-account", []string{"page"}},
	{"POST", "/setup/hire-account", []string{"page"}},
	{"POST", "/setup/roles", []string{"gm", "page"}},
	{"POST", "/setup/hooks", []string{"gm", "page"}},
	{"POST", "/setup/unpair", []string{"gm", "page"}},
	{"POST", "/setup/notify", []string{"gm", "page"}},
	{"POST", "/setup/webhook", []string{"gm", "page"}},
	{"POST", "/setup/webhook/test", []string{"gm", "page"}},
	{"POST", "/setup/bots", []string{"gm", "page"}},
	{"POST", "/setup/bots/override", []string{"gm", "page"}},
	{"POST", "/setup/bots/resolve", []string{"gm", "page"}},
	{"POST", "/setup/bots/mailbox", []string{"page"}},
	{"POST", "/setup/maxconfirm", []string{"gm", "page"}},
	{"POST", "/setup/phonemic", []string{"gm", "page"}},
	{"POST", "/setup/dictation", []string{"gm", "page"}},
	{"POST", "/setup/login", []string{"gm", "page"}},
	{"POST", "/setup/layout", []string{"gm", "page"}},
	{"POST", "/setup/profiles", []string{"gm", "page"}},
	{"GET", "/setup/claude-accounts", []string{"gm", "page", "tool"}},
	{"GET", "/setup/guard", []string{"gm", "page", "tool"}},
	{"POST", "/setup/pin", []string{"gm", "page"}},
	{"POST", "/setup/unpin", []string{"gm", "page"}},
	{"POST", "/setup/floors", []string{"gm", "page"}},
	{"POST", "/setup/summaries", []string{"page"}},
	{"POST", "/setup/summary/provider", []string{"page"}},
	{"POST", "/setup/summary/key", []string{"page"}},
	{"POST", "/setup/viewer", []string{"page"}},
	{"POST", "/setup/viewer/switch", []string{"page"}},
	{"POST", "/setup/viewer/wipe", []string{"page"}},
	{"POST", "/setup/briefs/restore", []string{"page"}},
	{"POST", "/setup/claude-accounts", []string{"page"}},
	{"POST", "/setup/terminal-command", []string{"page"}},
	{"POST", "/setup/guard", []string{"page"}},
	{"POST", "/setup/keystrokes", []string{"page"}},
	{"POST", "/setup/keystrokes/apps", []string{"page"}},
	{"POST", "/setup/officekey", []string{"page"}},
	{"POST", "/setup/choices", []string{"page"}},
	{"POST", "/setup/hire/window", []string{"page"}},
	{"GET", "/setup/t3code", []string{"page"}},
	{"POST", "/setup/t3code/open", []string{"page"}},
	{"POST", "/setup/t3code/letgo", []string{"page"}},
	{"POST", "/setup/pair", []string{"page"}},
	{"GET", "/setup/qr.png", []string{"page"}},
	{"GET", "/setup/viewer/qr.png", []string{"page"}},
	{"POST", "/setup/viewer/secret", []string{"page"}},
	{"POST", "/setup/viewer/rotate", []string{"page"}},
	{"*", "/bots/*", []string{"page", "tool"}},
	{"GET", "/setup/sandbox", []string{"page"}},
	{"POST", "/setup/sandbox", []string{"page"}},
	{"POST", "/setup/sandbox/database", []string{"page"}},
	{"POST", "/setup/sandbox/restart", []string{"page"}},
	{"POST", "/setup/sandbox/gitplant", []string{"page"}},
}

// goOnlyRoutes are setup routes only this app serves (INVENTORY.md's "Served by the Go app only"), so they aren't
// in the Mac's fixture: Take over in T3 Code and Hand back (t3takeover.go), the page alone; a hire's git state (gitstate.go), a read;
// Phone over HTTPS (phonehttps.go), all of it the page's alone, the tap that runs `tailscale serve` included; the
// night shift's jobs (nightshift.go): listed by the page, the GM and a tool, proposed by the GM (or the page), made,
// changed, approved, paused and deleted by the page alone. An MCP key and a night job are refused them all (gates.go);
// and a desk's preview address declared (preview.go): the owner from Setup, the GM for a hire, a hire for its own desk.
// Not under /setup/gm/, so the owner's works with the manager off.
// The sign-in status (signinstatus.go) is the page's alone too.
// Signing in to an agent (signinrun.go) is the page's alone too.
// Floors from other Macs (peers_mac_join.go) are the page's alone too.
var goOnlyRoutes = []routeRow{
	{"GET", "/setup/tailnet/status", []string{"page"}},
	{"GET", "/setup/tailnet/serve", []string{"page"}},
	{"POST", "/setup/tailnet/serve", []string{"page"}},
	{"POST", "/setup/t3code/takeover", []string{"page"}},
	{"POST", "/setup/t3code/handback", []string{"page"}},
	{"GET", "/setup/gm/git", []string{"gm", "page", "tool"}},
	// Typing over Wi-Fi (SECWIFI): the owner's page alone, never an agent.
	{"POST", "/setup/wifityping", []string{"page"}},
	// The hire queue and its plan (hirequeue.go, hireplan.go): the GM proposes a plan, and only the page asks for
	// one, approves it, resumes the queue or cancels it. A tool, an MCP key and a hire do none of these.
	{"GET", "/setup/hire/queue", []string{"gm", "page", "tool"}},
	{"POST", "/setup/hire/plan", []string{"page"}},
	{"POST", "/setup/hire/plan/propose", []string{"gm", "page"}},
	{"POST", "/setup/hire/plan/approve", []string{"page"}},
	{"POST", "/setup/hire/plan/cancel", []string{"page"}},
	{"POST", "/setup/hire/queue/resume", []string{"page"}},
	{"POST", "/setup/hire/queue/cancel", []string{"page"}},
	// Whether each coding agent is signed in (signinstatus.go): the page alone, never the GM, a hire, a tool or a phone.
	{"GET", "/setup/accounts/status", []string{"page"}},
	// Signing in to a coding agent (signinrun.go): the page alone, never the GM, a hire, a tool or a phone.
	{"POST", "/setup/accounts/login", []string{"page"}},
	{"GET", "/setup/accounts/login", []string{"page"}},
	{"POST", "/setup/accounts/login/code", []string{"page"}},
	{"POST", "/setup/accounts/login/cancel", []string{"page"}},
	// Floors from other Macs (peers_mac_join.go): the page alone, as pairing a phone is.
	{"GET", "/setup/peers", []string{"page"}},
	{"POST", "/setup/peers", []string{"page"}},
	{"POST", "/setup/peers/code", []string{"page"}},
	{"POST", "/setup/peers/revoke", []string{"page"}},
	{"POST", "/setup/peers/join", []string{"page"}},
	// The owner's yes or no to an ask (grants.go): the page's cookie alone, never a tool's key nor the GM's token.
	{"POST", "/setup/grants/answer", []string{"page"}},
	// Smolcorp's records started over, once their key failed its check (records.go): the page alone.
	{"POST", "/setup/records/reset", []string{"page"}},
	// The owner's answer to a terminal's ask for a key (terminalask.go): the page alone, under the Mac app its own window.
	{"POST", "/setup/terminal/answer", []string{"page"}},
	// Forget the General Manager Smolcorp remembers (gmremember.go): the page alone, and only its own window's, never
	// the GM's token, though /setup/gm/* would let it in.
	{"POST", "/setup/gm/remembered/forget", []string{"page"}},
	// "I've seen it" for a Setup link used first (setuplink.go): the page alone, and only the Mac's own window's.
	{"POST", "/setup/used-first/seen", []string{"page"}},
	// A setup page's ask for the owner's tap on the phone, and its wait (setupask.go, OLD-TAP1): keyless, from this
	// computer, served before any caller is asked for, so no caller's row: a tool, the GM and a hire hold nothing here.
	{"*", "/setup/tap", []string{}},
	{"GET", nightListPath, []string{"gm", "page", "tool"}},
	{"POST", nightProposePath, []string{"gm", "page"}},
	{"POST", nightSavePath, []string{"page"}},
	{"POST", nightApprovePath, []string{"page"}},
	{"POST", nightPausePath, []string{"page"}},
	{"POST", nightDeletePath, []string{"page"}},
	{"POST", "/setup/preview", []string{"gm", "page", "hire"}},
	// A new project folder in the GM's projects folder, made by the core (gmproject.go): the GM and the page, as a
	// hire; an MCP key and a night job are refused at the gate.
	{"POST", "/setup/gm/project", []string{"gm", "page"}},
	// The conversations Start here's General Manager may keep (conversations.go): the owner's own titles and first
	// prompts, the page's alone, never the GM, a hire or a tool (DSGMRESUME §1.4, RT126GMRESUMEDR1 N7).
	{"GET", "/setup/conversations", []string{"page"}},
	// "Bring back my General Manager" (gmbringback.go, DSGMRESUME §3.2): the page alone, never the GM's token, a tool's
	// key or a hire's, though /setup/gm/* would let the GM in (RT126GMRESUMED N7).
	{"GET", "/setup/gm/bring-back", []string{"page"}},
	{"POST", "/setup/gm/bring-back", []string{"page"}},
	// "Make this my hired General Manager, keeping its conversation" (gmadopt.go, DSGMRESUME §4): the page alone, never
	// the GM's token, a tool's key or a hire's, though /setup/gm/* would let the GM in (RT126GMRESUMED N7).
	{"GET", "/setup/gm/adopt", []string{"page"}},
	{"POST", "/setup/gm/adopt", []string{"page"}},
	// The owner's board (ownerboard.go, OB1): the GM and the page read it; the GM alone puts a card up and turns a
	// proposal down, never the page; the GM or the page takes a card down; a hire alone proposes, by its own key; the
	// page alone opens a card's file. Every other path under /setup/gm/owner/ is the page's (the catch-all above).
	{"GET", "/setup/gm/owner", []string{"gm", "page"}},
	{"POST", "/setup/gm/owner/add", []string{"gm"}},
	{"POST", "/setup/gm/owner/done", []string{"gm", "page"}},
	{"POST", "/setup/gm/owner/decline", []string{"gm"}},
	{"POST", "/setup/gm/owner/propose", []string{"hire"}},
	{"POST", "/setup/gm/owner/open", []string{"page"}},
	// The list file the owner's board also shows (ownerfile.go, OB3): the setting is the page's alone, never the GM's,
	// a hire's or a tool's.
	{"GET", "/setup/owner-list", []string{"page"}},
	{"POST", "/setup/owner-list", []string{"page"}},
}

// name is how the table spells a caller.
func (c caller) name() string {
	switch c {
	case callerPage:
		return "page"
	case callerTool:
		return "tool"
	case callerGM:
		return "gm"
	case callerHire:
		return "hire"
	}
	return "nobody"
}

// routeFor is the row for a request: an exact path first, then the longest prefix.
func routeFor(method, path string) *routeRow {
	fits := func(row *routeRow) bool { return row.method == "*" || row.method == method }
	var best *routeRow
	for i := range goOnlyRoutes {
		if row := &goOnlyRoutes[i]; fits(row) && row.path == path {
			return row
		}
	}
	for i := range routeTable {
		row := &routeTable[i]
		if !fits(row) {
			continue
		}
		if row.path == path {
			return row
		}
		if prefix, ok := strings.CutSuffix(row.path, "*"); ok && strings.HasSuffix(prefix, "/") && strings.HasPrefix(path, prefix) &&
			(best == nil || len(row.path) > len(best.path)) {
			best = row
		}
	}
	return best
}

// routeAllows is whether a caller may use a route. A route not in the table
// keeps 1.23's rule: the page, or a tool (a tool's key you allowed).
func routeAllows(who caller, method, path string) bool {
	row := routeFor(method, path)
	if row == nil {
		return who == callerPage || who == callerTool
	}
	for _, name := range row.callers {
		if name == who.name() {
			return true
		}
	}
	return false
}

// The owner's Strict (SANDBOX-PLAN §9 Q8, B8): "only Smolcorp's window (Mac, Windows) and your phone can". Where
// Smolcorp has its own Settings window (under the Mac app, and on Windows with WebView2: settingswindow.go), Setup in a
// browser (the Mac's Open Settings in Browser, a Windows link) is for looking only, since its cookie is one other
// programs on this computer can read. So the page's routes have one access class more, "the page, and where Smolcorp
// has its own Settings window only that window": every route the page may use that changes something, in the table or not (any method but GET
// and HEAD: /setup/fix, unlisted, is the page's too), and windowOnlyReads, the reads that show a pairing code or hand
// over a key. A browser's session gets windowOnlyRefusal's words there, and everywhere else reads as before; GET
// /setup/state leaves out what it would hand over (forABrowserBesideTheWindow). The phone's tap is its own route
// (/grants/answer), never the page's. With no window of Smolcorp's own (Linux, a Windows without WebView2) nothing
// changes: Setup opens in the browser there, or by the phone's tap once a phone is paired (setupask.go).

// windowOnlyReads are the reads in the class: each shows a code to pair with or a link that holds a key, or the owner's
// own conversations' titles.
var windowOnlyReads = []string{
	"GET /setup/qr.png",         // the phone's pairing code
	"GET /setup/viewer",         // the viewer's link, which holds its key (setupReadsNoted)
	"GET /setup/viewer/qr.png",  // the same link
	"GET /setup/peers",          // the code another Mac pairs with
	"GET /setup/accounts/login", // a sign-in's link and code
	"GET /setup/conversations",  // the owner's conversations' titles and first prompts (RT126GMRESUMEDR1 O3)
	"GET /setup/gm/adopt",       // the GM started by hand's conversation and its account (RT126GMRES-R4 O2)
}

// pageNeedsTheWindow is whether a route the page may use is in the class: where Smolcorp has its own Settings window,
// that window's alone.
func pageNeedsTheWindow(method, path string) bool {
	if method == http.MethodHead {
		method = http.MethodGet
	}
	return method != http.MethodGet || slices.Contains(windowOnlyReads, method+" "+path)
}

// What a browser's Setup beside Smolcorp's own Settings window is told, in the words of a terminal's ask (terminalask.go).
const (
	windowOnlyChange = "Change this in Smolcorp's own Settings window, not in a browser."
	windowOnlyRead   = "Open this in Smolcorp's own Settings window, not in a browser."
)

// windowOnlyNote is what the page says at its top in a browser beside Smolcorp's own Settings window, and where that
// window is: the Mac's menu bar icon, or Windows' tray.
func windowOnlyNote(mac bool) string {
	return "This is Setup in a browser: you can look, but you change things in Smolcorp's own Settings window (" + ownWindowWhere(mac) + ")."
}

// browserBesideTheWindow is whether a page's request comes from a browser's Setup where Smolcorp has its own Settings
// window (ownSettingsWindow): any session but the one that window opened.
func (d *Deck) browserBesideTheWindow(r *http.Request) bool {
	return d.ownSettingsWindow() && !d.isWindowPage(r)
}

// windowOnlyRefusal is the class's gate, asked by every gate the page's cookie passes (server.go's /setup and /bots/):
// "" lets the request on; otherwise it's what a browser's Setup beside the window is told.
func (d *Deck) windowOnlyRefusal(r *http.Request, who caller) string {
	if who != callerPage || !pageNeedsTheWindow(r.Method, r.URL.Path) || !d.browserBesideTheWindow(r) {
		return ""
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		return windowOnlyRead
	}
	return windowOnlyChange
}

// forABrowserBesideTheWindow is GET /setup/state for a browser's Setup beside Smolcorp's own Settings window: the
// phone's pairing code and the webhook's secret left out, as they are for a tool, the General Manager Smolcorp
// remembers and what a GM's login says it runs too (gmremember.go: the window's alone), and the note that says where
// things change.
func forABrowserBesideTheWindow(state map[string]any, mac bool) map[string]any {
	if pairing, ok := state["pairing"].(map[string]any); ok {
		delete(pairing, "code")
	}
	if webhook, ok := state["webhook"].(map[string]any); ok {
		webhook["secret"] = ""
	}
	if manager, ok := state["manager"].(map[string]any); ok {
		delete(manager, "remembered")
	}
	if asks, ok := state["terminalAsks"].([]map[string]any); ok {
		for _, ask := range asks {
			delete(ask, "command")
			delete(ask, "rememberable")
			delete(ask, "argv")
			delete(ask, "programScripts")
			delete(ask, "conversation")
			delete(ask, "rememberSaid")
			delete(ask, "claimsDiffer")
			delete(ask, "rememberedRunning")
			delete(ask, "rememberedBeforeUpdate")
			delete(ask, "rememberedChangedSaid")
		}
	}
	state["windowOnly"] = windowOnlyNote(mac)
	return state
}

// routeRefusal is what a refused caller is told.
func routeRefusal(method, path string) string {
	if row := routeFor(method, path); row != nil {
		// The owner's board (ownerboard.go): the GM alone puts a card up or turns a proposal down, a hire alone proposes.
		if isOwnerBoardRoute(path) && !slices.Contains(row.callers, "page") {
			if slices.Contains(row.callers, "hire") {
				return "Only a hire proposes a card for the owner's board: the GM puts one up with `smolcorp gm owner add`."
			}
			return "Only the GM puts a card up on the owner's board, or turns a hire's proposal down."
		}
		for _, name := range row.callers {
			if name == "gm" {
				return "Only the setup page or the GM can do this."
			}
		}
	}
	return "This is for the setup page the menu opens."
}

// fixAllowed is whether a caller may run a fix. A tool (smolcorp setup) may
// repair, with auto=1, which leaves agents you disconnected alone; install this
// copy (it copies the program that is running, nothing it's handed); and open
// the firewall for how Smolcorp already listens, which the system asks you to
// OK. Listening on the Wi-Fi, opening at login and Tailscale are the page's.
// Under the Mac app (mac), as the Mac's own (DeckRouter.fixRefusal): a tool
// only repairs, with auto=1, as the Mac app installs and opens itself.
func fixAllowed(who caller, fix, auto string, mac bool) bool {
	if who != callerTool || fix == fixRepair && auto == "1" {
		return true
	}
	return !mac && (fix == fixInstall || fix == fixFirewall)
}

// webhookSecretFor is the webhook's secret for a caller: the setup page's alone,
// since with it anyone could sign as the owner.
func webhookSecretFor(who caller, secret string) string {
	if who == callerPage {
		return secret
	}
	return ""
}

// webhookOffOnly is what the GM is told when it asks POST /setup/webhook for more than {"enabled": false}.
const webhookOffOnly = "The GM can only turn the webhook off. Where it sends is the owner's to set, in Setup."

// What the GM is told by POST /setup/hiring (RT126SWEEP3 P4 B1, F2): the folder for hires is the owner's alone, as
// POST /setup/hire-folder is the page's alone in the table, and the GM turns hiring off, never on. Why, only where
// hires have a sandbox that holds it (RT126SWEEP4-P4 F1): a Mac with the sandbox on; elsewhere the plain words.
const (
	hireFolderPageOnly   = "Only the owner chooses the folder for hires, in Setup: every hire's sandbox holds it."
	hireFolderOwnersOnly = "Only the owner chooses the folder for hires, in Setup."
	hiringOffOnly        = "The GM can only turn hiring off. Turning it back on is the owner's, in Setup."
)

// gmHireFolderWords is what the GM is told when it asks to move the folder for hires: the sandbox named only when
// hires start in one.
func gmHireFolderWords(sandboxed bool) string {
	if sandboxed {
		return hireFolderPageOnly
	}
	return hireFolderOwnersOnly
}
