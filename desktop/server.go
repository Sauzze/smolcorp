package desktop

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	agentdeck "github.com/Sauzze/smolcorp"
	"rsc.io/qr"
)

// The HTTP side, as the Mac app's HTTPServer.swift and DeckRouter.swift:
//
//   - The phone's pages and API need a paired phone: its requests signed with
//     its key, which the page keeps in its address's fragment, never sent
//     (signed.go); or, over this computer's loopback or Tailscale only, the
//     key itself as ?t= or X-AgentDeck-Token. They must also be addressed to
//     an IP address or a local name, which keeps out web pages using DNS
//     rebinding.
//   - /hook and /launcher need the hook's own key, and answer only to this
//     computer.
//   - Pairing is open, but useless without a code you asked for here. Its QR
//     code hands over a key after #, never sent; a typed code, whose answer
//     is the key, works only on this computer or over Tailscale.
//   - The setup page answers only to this computer. The page itself holds
//     nothing; what it reads and changes needs the cookie the page gets when
//     the tray or Smolcorp's window opens it, or X-Smolcorp-Setup-Key from a
//     tool you allowed in Smolcorp's window (terminalask.go): no file holds a
//     key to it, new at every start, in memory alone. Its actions also need a
//     header that other sites can't send without asking first.

const (
	// Far more than a few phones, launchers and hooks ever open at once.
	// Beyond it, new connections are refused, so a flood can't exhaust the app.
	maxConnections = 64
	// No one other address may hold more than this many, and a few are kept
	// for this computer, so a device on the network can't take them all and
	// lock out the phones, or the hook.
	mostPerAddress      = 16
	keptForThisComputer = 8
	// How long a connection kept open between requests is kept.
	idleTimeout = 30 * time.Second
	// Longer than any real request takes to arrive.
	requestTimeout = 10 * time.Second
	maxRequestSize = 1 << 20
	// Sent by the setup page with every action. A custom header makes the
	// browser ask permission first for any cross-site request, which this
	// server never grants.
	setupHeader = "X-AgentDeck-Setup"
	// Names the app on the 401 of /setup/state, so the locked page tells how to get in.
	appHeader = "X-Smolcorp-App"
	// A tool's key, as a terminal you allowed in Smolcorp's window sends it
	// (terminalask.go): the setup key itself never leaves the core.
	setupKeyHeader = "X-Smolcorp-Setup-Key"
	// The check-only key, as `smolcorp setup` and the Mac's --setup send it (selftestkey.go).
	selftestKeyHeader = "X-Smolcorp-Selftest-Key"
	// sessionEndedHeader says, on a locked page's 401, why its session ended (setuplink.go).
	sessionEndedHeader = "X-Smolcorp-Session-Ended"
	// A tray link's one-time token, which the page swaps for the cookie.
	setupTokenHeader = "X-Smolcorp-Setup-Once"
	// windowSetupHeader carries the token Smolcorp's own Settings window off the Mac was handed (settingswindow.go).
	windowSetupHeader = "X-Smolcorp-Window-Once"
	// The office in a browser on this computer, as the deck sees it: see
	// Access.WindowKey.
	officeWindowID = "office-window"
)

// setupCookie is the setup page's session cookie, named as the Mac names it (DeckRouter.setupCookie): a
// browser sends localhost's cookies to every port, so a copy on a port of its own has a name of its own, or
// each office's setup page would sign the other's out.
func setupCookie() string {
	if testCopyPort() == 0 {
		return "smolcorp-setup"
	}
	return fmt.Sprintf("smolcorp-setup-%d", Port)
}

// Serve listens on the deck's port until it fails: on every interface, or on
// this computer and Tailscale only, or a test copy on this computer only (see listen.go).
func Serve(deck *Deck) error {
	deck.mu.Lock()
	scope := effectiveScope(deck.config)
	deck.mu.Unlock()
	listenScope = scope
	// Where tmux is, now: if only your login shell's PATH can say, the shell is
	// asked in the background from here, so no request waits for it.
	if hasTmuxHires {
		findTmux()
	}
	listener, err := listenServing(scope, Port)
	if err != nil {
		return err
	}
	defer serving.Store(false)
	server := newServer(deck)
	// serve.sock, where `tailscale serve` hands the deck on (SN1, peerowner.go): on a Mac and on Linux, and on Windows the
	// serve port (OLD-SERVE2). Without it the deck still serves; only HTTPS through `tailscale serve` is off.
	if served, err := listenServeSocket(); err != nil {
		fmt.Fprintf(os.Stderr, "smolcorp: HTTPS through tailscale serve is off (%s: %v)\n", serveSocketName, err)
	} else if served != nil {
		defer served.Close()
		go func() {
			_ = server.Serve(&cappedListener{Listener: served, byAddress: map[string]int{}, thisComputer: true})
		}()
	}
	return server.Serve(&cappedListener{Listener: listener, byAddress: map[string]int{}})
}

// serving is whether this core holds its port: set by listenServing once it listens there, never when that failed.
// Until then no key's ask on the desk-start socket is answered, whatever its kind (deskstart.go's handOver): a core
// whose start fails because another program holds the port, which the Mac app starts again every 2 s, would otherwise
// hand the GM a token to send to that program (RTGMHANDR2 B3).
var serving atomic.Bool

// listenServing is Serve's listener: what the scope asks for on port, and, once that holds it, serving set.
func listenServing(scope string, port int) (net.Listener, error) {
	listener, err := listenerFor(scope, port)
	if err != nil {
		return nil, err
	}
	serving.Store(true)
	return listener, nil
}

// newServer is the deck's HTTP server. Each connection is recorded as it's accepted (recordConn), so a request
// knows whether it came through serve.sock from Tailscale's own process (SN1).
func newServer(deck *Deck) *http.Server {
	// No ReadTimeout: it would end the event streams too. Each request's body
	// gets its own deadline instead, in ServeHTTP, which a stream lifts once
	// it's let in.
	return &http.Server{
		Handler:           &router{deck: deck},
		ReadHeaderTimeout: requestTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxRequestSize,
		ConnContext:       recordConn,
	}
}

// cappedListener refuses connections beyond its limits rather than queueing
// them: maxConnections in all, mostPerAddress from any one address but this
// computer's, and keptForThisComputer that only this computer can have.
type cappedListener struct {
	net.Listener
	mu        sync.Mutex
	open      int
	byAddress map[string]int
	// thisComputer: every connection is this computer's (serve.sock's, each one Tailscale's own process).
	thisComputer bool
}

func (l *cappedListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		address, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
		if release, ok := l.take(address); ok {
			return &slotConn{Conn: conn, release: release}, nil
		}
		conn.Close()
	}
}

func (l *cappedListener) take(address string) (release func(), ok bool) {
	ip := net.ParseIP(address)
	local := l.thisComputer || ip != nil && ip.IsLoopback()
	l.mu.Lock()
	defer l.mu.Unlock()
	limit := maxConnections
	if !local {
		limit -= keptForThisComputer
	}
	if l.open >= limit || !local && l.byAddress[address] >= mostPerAddress {
		return nil, false
	}
	l.open++
	l.byAddress[address]++
	return func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.open--
		if l.byAddress[address]--; l.byAddress[address] == 0 {
			delete(l.byAddress, address)
		}
	}, true
}

type slotConn struct {
	net.Conn
	once    sync.Once
	release func()
}

func (c *slotConn) Close() error {
	c.once.Do(c.release)
	return c.Conn.Close()
}

type router struct {
	deck *Deck
}

// request is what the router needs to know about one.
type request struct {
	*http.Request
	isLocal             bool // sent from this computer to a local name, both ends on the loopback, not passed on by a proxy
	isAddressedDirectly bool // to an IP address or a local name, as a phone would
	// Handed on by the real `tailscale serve` on this computer (SN1, peerowner.go): through serve.sock, the other end
	// Tailscale's own process (on Windows the serve port, OLD-SERVE2), with a proxy's headers naming another device of
	// the tailnet. Not where the hand-on is off (serveHandOnHere).
	isTailnet bool
	// tailnetForward is a ts.net Host with no proxy's headers, the other end Tailscale's (a TCP forward): nobody says
	// whom it is for, so it is let in as a phone on the Wi-Fi is, never over Tailscale only, typing or the owner's tap.
	tailnetForward bool
	remoteAddress  string
	caller         caller // who is asking setup: set only for /setup and /bots
	phoneID        string // the paired phone's id, or officeWindowID: set only for a route in the phone table
	peerID         string // the paired Mac's id (peers_mac.go): set only by servePeer, for a row of the peer class
	// windowsServe is whether the request came through `tailscale serve` on Windows (the serve port, its other end
	// the Tailscale service: OLD-SERVE2), whatever it says it is. There the signed-in user, and so a hire, can change
	// serve, so the routes that wake the owner's phone refuse it (pushsubs.go, SIERRA's ruling (b)).
	windowsServe bool
	// windowDevice is whether the key is the paired device the office's window holds on Windows (window.go), whose
	// key this run holds in memory and hands to the window in-process (ensureWindowKey): a phone's for the office,
	// and never the owner's tap, as no window off a Mac is (accessOwnerTap).
	windowDevice bool
	// windowsOwnWindow is whether the key is the very one this run made for Windows' own office window (ensureWindowKey,
	// held in access.windowDeviceKey), sent bare from this computer: that window is the office's own, so the window's
	// routes let it in (accessWindow). Told by the key the core holds, never by a device's name, which any phones.json
	// entry can carry. Still windowDevice, so never the owner's tap.
	windowsOwnWindow bool
	// ownWindow is whether the key is the Mac app's own office window's, under the Mac app: the one office window
	// whose key never passes through a browser's address, and so the only one that is the owner's tap.
	ownWindow bool
	// heldTo is the GM's scope a setup route is held to (gmscope.go), as the gate checked the request: nil for none.
	heldTo *gmScope
	// bodyMost is the most its body may hold (requestLimits): what readSigned counts a big body by (FXSIGNEDBODY).
	bodyMost int64
}

// caller is who is asking for setup: the page, a tool of yours, or no one.
type caller int

const (
	callerNobody caller = iota
	// A tool on this computer sending a tool's key in a header: one you allowed in Smolcorp's window, or the
	// check-only key on GET /setup/selftest alone (selftestkey.go).
	callerTool
	// The setup page, with a session cookie a one-time link gave it.
	callerPage
	// The General Manager, with its token in a header (gmTokenHeader).
	callerGM
	// A hire the app started, with its own send key in a header (hireKeyHeader).
	callerHire
)

var (
	portSuffix  = regexp.MustCompile(`:\d+$`)
	ipv4Address = regexp.MustCompile(`^\d{1,3}(\.\d{1,3}){3}$`)
	// The office's recordings, in Resources/web/sounds, served as office.js is.
	sounds = []string{"/sounds/keys.m4a", "/sounds/keys.webm", "/sounds/talk.m4a", "/sounds/talk.webm"}
)

func (rt *router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	host := portSuffix.ReplaceAllString(r.Host, "")
	remote, _, _ := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(remote)
	fromLoopback, proxied := ip != nil && ip.IsLoopback(), isProxied(r.Header)
	// …and Smolcorp's own end of the connection on the loopback too, for every route (RT126SWEEP4-P2 F1): a program
	// here that binds 127.0.0.1 or ::1 and connects to another of this computer's addresses (its Wi-Fi's, lo0's
	// fe80::1), which the core listens on too, is on the loopback at its own end only. That isn't this computer
	// asking as setup, the hook, the window's key and a key ask mean it, and a Mac couldn't look its holders up
	// (askprogram.go). net/http gives every request it serves its end; a request made in a test may have none.
	toLoopback := true
	if local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		at, _, _ := net.SplitHostPort(local.String())
		to := net.ParseIP(at) // a zone (fe80::1%lo0) doesn't parse: not the loopback
		toLoopback = to != nil && to.IsLoopback()
	}
	// On a Mac, as its app reads a request (HTTPServer.swift's Request.addressed): `tailscale serve` hands a phone's
	// request on with whatever Host the phone sent, so a proxy's hand-on is the tailnet's, never addressed directly;
	// let in only with the phone's text on. Only through serve.sock, the other end Tailscale's own process (SN1,
	// peerowner.go): the same headers or a ts.net Host sent by any other program here, over the loopback, from the
	// Wi-Fi or from the tailnet's own address, are nothing. A proxy's headers on the loopback are still never
	// addressed directly. On Windows too since OLD-SERVE2, through the serve port; where the hand-on is off
	// (serveHandOnHere), it is refused as in 1.25.
	serveHere := serveHandOnHere()
	handedOn := serveHere && (proxied || isTailnetName(host)) && servedByTailscale(r)
	fromProxy := serveHere && (fromLoopback && proxied || handedOn)
	req := &request{
		Request: r,
		// A proxy on this computer passes on someone else's request: never this computer's, for setup, the hook or the window's key.
		isLocal:             fromLoopback && toLoopback && !proxied && (host == "localhost" || host == "127.0.0.1" || host == "[::1]"),
		isAddressedDirectly: !fromProxy && (host == "localhost" || strings.HasSuffix(host, ".local") || strings.HasPrefix(host, "[") || ipv4Address.MatchString(host)),
		isTailnet:           handedOn && proxied && forwardedForTailnet(r.Header),
		tailnetForward:      handedOn && !proxied,
		windowsServe:        windowsTailscale && servedByTailscale(r),
		remoteAddress:       remote,
	}
	// As big and as slow as the route's row in the table says, where the request is in its class before its body
	// is read, else maxRequestSize and requestTimeout (requestLimits). Nothing above reads the body.
	most, wait := requestLimits(req)
	req.bodyMost = most
	r.Body = http.MaxBytesReader(w, r.Body, most)
	// A body sent a byte at a time would hold its connection for as long as
	// it liked, as long as its row says. The event streams and launchers too, until they're let in
	// (keepOpen): then they stay open, and send nothing.
	_ = http.NewResponseController(w).SetReadDeadline(time.Now().Add(wait))
	w.Header().Set("Cache-Control", "no-store")
	rt.handle(w, req)
}

func (rt *router) handle(w http.ResponseWriter, r *request) {
	d := rt.deck
	// Another Mac's, first: /peer/ and a peer's key are answered there alone, never as a phone's, the window's,
	// setup's or the hook's (peers_mac.go).
	if d.servePeer(w, r) {
		return
	}
	switch {
	// Fetched by the phone itself for the home-screen icon, with no key to send.
	case r.URL.Path == "/icon.png":
		d.mu.Lock()
		logo := d.config.Logo
		d.mu.Unlock()
		serveFile(w, "Resources/web/icon-"+logo+".png")
		return
	// A browser tab's icon, drawn for its size: the hire's head and shoulders, or the six keys
	case r.URL.Path == "/favicon-16.png" || r.URL.Path == "/favicon-32.png":
		d.mu.Lock()
		logo := d.config.Logo
		d.mu.Unlock()
		if logo == "smolcorp" {
			serveFile(w, "Resources/web"+r.URL.Path)
		} else {
			serveFile(w, "Resources/web/icon-"+logo+".png")
		}
		return
	case r.URL.Path == "/setup" || strings.HasPrefix(r.URL.Path, "/setup/"):
		if !r.isLocal {
			w.WriteHeader(http.StatusNotFound) // empty, as the Mac's 404s
			return
		}
		// What another page asks of Setup, a frame of it included (the TV's big preview frames a desk's own page, TV3),
		// is refused here, before any of Setup's handlers: by the path, for everything under it, so a new route can't
		// slip past (a list of routes once let /setup/tap's own handler answer a framed page first, STUDIO37).
		if setupAskedByAnotherPage(r) {
			writeStatus(w)(http.StatusForbidden, setupFromAnotherPage)
			return
		}
		// Setup and its cookie live on 127.0.0.1 alone: a browser sends a host's cookies to every port of it, and a
		// desk's own server, whose preview is on localhost (preview.go), must never be sent Setup's. So localhost
		// (and [::1]) is sent on to 127.0.0.1 before any cookie is set or read; there, a session is never opened, and
		// anything that carries Setup's cookie is refused. A tool, the GM and a hire carry no cookie, and go on as before.
		if portSuffix.ReplaceAllString(r.Host, "") != "127.0.0.1" {
			if r.Method == http.MethodGet || r.Method == http.MethodHead {
				http.Redirect(w, r.Request, setupBase()+r.URL.RequestURI(), http.StatusFound)
				return
			}
			if _, err := r.Cookie(setupCookie()); err == nil || r.URL.Path == "/setup/session" || r.URL.Path == "/setup/tap" {
				writeStatus(w)(http.StatusForbidden, setupOnLoopbackIP())
				return
			}
		}
		if r.Method != http.MethodGet && r.Header.Get(setupHeader) != "1" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		// The page's ask for the owner's tap on the phone, keyless, and its wait (setupask.go).
		if r.URL.Path == "/setup/tap" {
			d.setupTapRoute(w, r)
			return
		}
		// A link carries a token that works once, after #o=. The page hands it
		// over once for a session cookie only this page's requests carry. The
		// setup key never opens a session, and the cookie is never the key.
		session := r.Method == http.MethodPost && r.URL.Path == "/setup/session"
		// Smolcorp's own Settings window off the Mac brings the token it was handed in this process, never a link's
		// (settingswindow.go): it opens a window session, as the Mac's window's setup-session does.
		windowed := session && d.redeemWindowSetupToken(r.Header.Get(windowSetupHeader))
		// Off a Mac, once a phone is paired, no link opens Setup: a tap on the phone does (setupask.go). A link used
		// before is still reported as used first, below.
		linkGone := session && !windowed && r.Header.Get(setupTokenHeader) != "" && d.setupLinkGone()
		redeemed := windowed || session && !linkGone && d.redeemSetupToken(r.Header.Get(setupTokenHeader))
		// A link's token already used: another program used it first, and the session it opened ends (setuplink.go).
		if session && !redeemed {
			if changes, used := d.usedFirst(r.Header.Get(setupTokenHeader)); used {
				d.Refresh() // the menu shows the warning at once, whoever brought the token
				writeJSON(w, http.StatusConflict, usedFirstAnswer(changes))
				return
			}
		}
		if linkGone {
			writeStatus(w)(http.StatusForbidden, setupLinkGoneWords)
			return
		}
		r.caller = d.routeCallerOf(r.Request, r.Method, r.URL.Path)
		// The check-only key (selftestkey.go) opens this one route, and nothing else.
		if r.caller == callerNobody && d.isSelftestOnly(r.Request) {
			r.caller = callerTool
		}
		if r.URL.Path != "/setup" && !redeemed && r.caller == callerNobody {
			// The locked page says which app it came from, so its note names this app's own way in.
			if r.URL.Path == "/setup/state" {
				w.Header().Set(appHeader, d.appNamed())
				if d.sessionEndedForUsedFirst(r.Request) {
					w.Header().Set(sessionEndedHeader, setupSessionEnded)
				}
			}
			if session {
				writeStatus(w)(http.StatusUnauthorized, setupSessionRefusal)
				return
			}
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if session {
			if !redeemed {
				writeStatus(w)(http.StatusUnauthorized, setupSessionRefusal)
				return
			}
			d.completeSetup()
			token := r.Header.Get(setupTokenHeader)
			if windowed {
				token = "" // the window's session
			}
			http.SetCookie(w, &http.Cookie{Name: setupCookie(), Value: d.newSetupSession(token), Path: "/setup", HttpOnly: true,
				SameSite: http.SameSiteStrictMode})
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Under the Mac app, Setup in a browser only looks: a change, and a read that shows a code or a key, are
		// Smolcorp's own Settings window's (routes.go's windowOnlyRefusal, the owner's Strict).
		if why := d.windowOnlyRefusal(r.Request, r.caller); why != "" {
			writeStatus(w)(http.StatusForbidden, why)
			return
		}
		// The gate service (gates.go) decides: what each caller may use is the route table's (routes.go):
		// pairing a phone, and what a hire holding a tool's key could misuse, are the page's. A tool
		// with the key can see whether pairing is open, never the code. /setup itself is the page. Then the
		// manager's switch, and a General Manager the owner held to one project goes no further than it
		// (gmscope.go), its route given the request as checked.
		v := d.decide(actorOf(r.caller), action{route: &routeAsk{method: r.Method, path: r.URL.Path, query: r.URL.Query(), body: r.Body}})
		if !v.allowed() {
			writeStatus(w)(v.status, v.why)
			return
		}
		if v.body != nil {
			data, _ := json.Marshal(v.body)
			r.Body = io.NopCloser(bytes.NewReader(data))
		}
		if v.heldScope != "" {
			if v.query != r.URL.Query().Encode() {
				r.URL.RawQuery = v.query
			}
			held := gmScopeOf(Hire{Scope: v.heldScope, ScopeRoles: v.heldRoles})
			r.heldTo = &held
		}
		// What a page's session changes, and a read that hands it a key, is kept with it, for the "used first"
		// report (setuplink.go).
		if r.caller == callerPage && (r.Method != http.MethodGet && r.Method != http.MethodHead || slices.Contains(setupReadsNoted, r.Method+" "+r.URL.Path)) {
			d.noteSetupChange(r.Request)
		}
		rt.setup(w, r)
		return
	// A cloud bot's news, from a tool of yours: guarded as setup's actions are.
	case strings.HasPrefix(r.URL.Path, "/bots/"):
		if !r.isLocal {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method != http.MethodGet && r.Header.Get(setupHeader) != "1" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		who := d.routeCallerOf(r.Request, r.Method, r.URL.Path)
		// Nobody known is 401. Anyone known but the table's callers (the page and a tool) is 403, as the Mac's
		// gate says it: the page's cookie may post a bot's news, as a tool's key does.
		if who == callerNobody {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// A browser's Setup cookie, under the Mac app, posts no bot's news (routes.go's windowOnlyRefusal).
		if why := d.windowOnlyRefusal(r.Request, who); why != "" {
			writeStatus(w)(http.StatusForbidden, why)
			return
		}
		if v := d.decide(actorOf(who), action{route: &routeAsk{method: r.Method, path: r.URL.Path}}); !v.allowed() {
			writeStatus(w)(v.status, v.why)
			return
		}
		writeStatus(w)(d.cloudBotEvent(r.Method, r.URL.Path, r.URL.Query(), decodeJSON(r.Body)))
		return
	case r.URL.Path == "/hook":
		if !r.isLocal || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		// The owner's sessions' key, or a desk's own (hookkeys.go): then the event must be that desk's.
		desks, desk := currentHookDesks(), ""
		d.mu.Lock()
		desks.ownLaunchers = d.launcherHookHashes()
		d.mu.Unlock()
		if key := r.Header.Get(hookKeyHeader); !d.isHookKey(key) {
			if desk = desks.deskForKey(key); desk == "" {
				// Shown on the desk whose socket its tab names, as a claim only (hookdrop.go).
				d.keyRefusedClaim(desks, r.Header.Get("X-AgentDeck-Agent"), r.Header.Get("X-AgentDeck-Tab"))
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
		}
		// A hook header twice is one smuggled in after another, as a line break in a variable the hook was
		// given would make it: not believed, as the Mac's (DeckRouter.hasSmuggledHookHeader).
		if hasSmuggledHookHeader(r.Header) {
			writeStatus(w)(http.StatusBadRequest, "A hook header came twice")
			return
		}
		at, err := strconv.ParseFloat(r.Header.Get("X-AgentDeck-At"), 64)
		if err != nil {
			at = nowMillis()
		}
		// The agent's pid, sent for a headless run: digits only, else ignored. Taken for a headless run alone, which
		// has no tab to tell its going by; it says only when the run has ended, and never where a desk's processes
		// are (preview.go finds those from the tab).
		pid := 0
		if text := r.Header.Get("X-AgentDeck-PID"); isHeadless(r.Header.Get("X-AgentDeck-Tab")) && text != "" && strings.Trim(text, "0123456789") == "" && len(text) < 10 {
			pid, _ = strconv.Atoi(text)
		}
		event := decodeJSON(r.Body)
		// Each hook event looks at Smolcorp's own programs: a change is caught by the next start (ownseal.go).
		ownFiles.noteEvent()
		if !d.ingestAs(desks, desk, event, r.Header.Get("X-AgentDeck-Agent"), r.Header.Get("X-AgentDeck-Tab"),
			r.Header.Get("X-AgentDeck-Project"), pid, r.Header.Get("X-AgentDeck-Parent"), at) {
			// Counted for the key's desk, never the one its event names (hookdrop.go). ingestAs has let go of d.mu.
			if desk != "" {
				d.noteHookDrop(desk, dropRefused, hookDropAgent(r.Header.Get("X-AgentDeck-Agent")),
					hookDropTabKind(r.Header.Get("X-AgentDeck-Tab")), desks.holds)
			}
			writeStatus(w)(http.StatusForbidden, hookNotYourDesk)
			return
		}
		// ⓘ Info: whether the agent's environment has an API key or a cloud provider, never the key.
		infos.noteBilling(r.Header.Get("X-AgentDeck-Billing"), stringValue(event["session_id"]))
		w.WriteHeader(http.StatusNoContent)
		return
	// A desk's hook says it dropped an event, and why (hookdrop.go): with the desk's own key alone.
	case r.URL.Path == hookDroppedPath:
		if !r.isLocal || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		d.hookDropRoute(w, r)
		return
	// A terminal asks for a key, and waits for the owner's answer in Smolcorp's window (terminalask.go).
	case r.URL.Path == terminalAskPath:
		if !r.isLocal {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		d.terminalAskRoute(w, r)
		return
	// A command aimed at the office on a port of its own asks it to prove it is the office of its folder (officeproof.go):
	// this computer only, no key, an HMAC of the command's challenge and nothing else.
	case r.URL.Path == officeProofPath:
		officeProofRoute(w, r)
		return
	// A second Smolcorp asking this one to show the office instead of staying.
	case r.URL.Path == raisePath:
		if !r.isLocal || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !d.isHookKey(r.Header.Get(hookKeyHeader)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// `smolcorp setup --open` on Windows: Setup in Smolcorp's own Settings window, or where it opens instead.
		if r.URL.Query().Get("show") == "settings" {
			instead, err := showSettings(d)
			switch {
			case err != nil:
				writeStatus(w)(http.StatusBadGateway, "Setup could not be opened: "+err.Error())
			case instead != "":
				writeStatus(w)(http.StatusOK, instead)
			default:
				w.WriteHeader(http.StatusNoContent)
			}
			return
		}
		if err := showOffice(d); err != nil {
			http.Error(w, raiseFailedWords(d.macHost() != nil)+err.Error(), http.StatusBadGateway)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	case r.URL.Path == "/launcher":
		if !r.isLocal || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !d.isHookKey(r.Header.Get(hookKeyHeader)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		rt.launcher(w, r)
		return
	// A session's launcher asks for its own temp folder, before its Claude Code starts (runtemp.go).
	case r.URL.Path == runTempPath:
		if !r.isLocal || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !d.isHookKey(r.Header.Get(hookKeyHeader)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		d.runTempRoute(w, r.URL.Query())
		return
	// An engine hire's launcher asks for its start environment, once (hirestartenv.go).
	case r.URL.Path == hireStartPath:
		if !r.isLocal || r.Method != http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !d.isHookKey(r.Header.Get(hookKeyHeader)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		d.startEnvRoute(w, r.URL.Query())
		return
	// A launcher's answer to a look at its window: the state only.
	case r.URL.Path == screenAnswerPath:
		if !r.isLocal || r.Method != http.MethodPost {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if !d.isHookKey(r.Header.Get(hookKeyHeader)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		// The hook key is every agent's; the answer must also carry the
		// secret only that id's launcher was sent.
		if !d.isLauncherSecret(r.URL.Query().Get("id"), r.Header.Get(lookSecretHeader)) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var answer screenAnswer
		if json.NewDecoder(r.Body).Decode(&answer) != nil || answer.Look == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if !d.launcherScreenAnswered(r.URL.Query().Get("id"), r.Header.Get(lookSecretHeader), answer) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}

	// Past setup and the hook: to an IP address or a local name, as a phone asks; or on a Mac, with the phone's
	// text on, handed on by `tailscale serve`, as the Mac app lets it in (DeckRouter.admits).
	d.mu.Lock()
	phoneText := d.config.PhoneMicEnabled
	d.mu.Unlock()
	if !r.isAddressedDirectly && !((r.isTailnet || r.tailnetForward) && phoneText) {
		w.WriteHeader(http.StatusForbidden)
		return
	}

	// Over plain http on the Wi-Fi, anyone there can read a request: a phone's key is taken only over this
	// computer's loopback and Tailscale. On the Wi-Fi a phone signs its requests instead (signed.go).
	private := r.isLocal || r.isTailnet || fromTailnet(r.Request)

	if r.Method == http.MethodPost && r.URL.Path == "/pair" {
		// Scanned: the QR code's key, never sent, signs the request. Its body is read before the deck is held.
		if isSigned(r.Request) {
			d.mu.Lock()
			started := d.access.started
			d.mu.Unlock()
			parts, ok := readSigned(r, time.Now(), started)
			d.mu.Lock()
			// Its time checked again as its nonce is looked up, after its body: never only as it arrived (as below).
			why := d.access.Claim(parts, ok, r.URL.Query().Get("p"), r.remoteAddress, r.UserAgent(), time.Now())
			d.mu.Unlock()
			if why != "" {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "That QR code isn't valid any more. Get a new one on your " + d.machine() + ".",
					"why": why, "now": time.Now().UnixMilli()})
				return
			}
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Typed: the answer holds the key, which no one on the Wi-Fi may read.
		if !private {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": pairOverWiFi})
			return
		}
		code := strings.Map(func(c rune) rune {
			if c >= '0' && c <= '9' {
				return c
			}
			return -1
		}, stringValue(decodeJSON(r.Body)["code"]))
		d.mu.Lock()
		key, ok := d.access.Redeem(code, r.remoteAddress, r.UserAgent(), private)
		d.mu.Unlock()
		if !ok {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "That code isn't valid. Get a new one on your " + d.machine() + "."})
			return
		}
		if key == "" {
			// The code was right, but the phone couldn't be kept: a key handed out now would never work. While the
			// records can't take it (records.go), the reason is theirs, in Setup's words (RT126SK1R4 §4).
			if refused := recordsRefusal(); refused != "" {
				writeJSON(w, http.StatusConflict, map[string]any{"error": refused})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "Your " + d.machine() +
				" couldn't keep this phone: Smolcorp can't write its support folder. Fix that, then get a new code."})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"key": key})
		return
	}

	// The office's drawing, shared by the deck and the pages that show it. It
	// holds nothing of yours, so it needs no key.
	if r.Method == http.MethodGet && r.URL.Path == "/office.js" {
		serveFile(w, "Resources/web/office.js")
		return
	}
	// What signs a paired phone's requests (signed.go): nothing of yours either.
	if r.Method == http.MethodGet && r.URL.Path == "/sign.js" {
		serveFile(w, "Resources/web/sign.js")
		return
	}
	// The phone page's notifications worker and its manifest (1.26 PUSH2), fetched by the browser itself, which sends
	// no key for them: here, before any key is looked at, so neither reads a key, marks a phone seen or answers one
	// phone otherwise than another. The same files for everyone, with nothing of yours in them: the worker never holds
	// a phone's key (it stays in the page's address, after #), and the manifest names no start address, so a Home
	// Screen app opens where it was added, its #k= with it (Q-F5 (a)).
	if r.Method == http.MethodGet && (r.URL.Path == "/sw.js" || r.URL.Path == "/manifest.webmanifest") {
		serveFile(w, "Resources/web"+r.URL.Path)
		return
	}
	// The first-run guide's arrows, for the setup page: nothing of yours either.
	if r.Method == http.MethodGet && r.URL.Path == "/guide.js" {
		serveFile(w, "Resources/web/guide.js")
		return
	}
	// The open-source notices of what's built into this copy (tmux and its libraries), a file as it is: setup links to it.
	if r.Method == http.MethodGet && r.URL.Path == "/licenses" {
		serveLicenses(w)
		return
	}
	// Its recordings, the keyboards and the talk, in either kind a browser plays.
	if r.Method == http.MethodGet && slices.Contains(sounds, r.URL.Path) {
		serveFile(w, "Resources/web"+r.URL.Path)
		return
	}

	// The tray's Show Office: its token, good once, swapped for the key of the
	// office in a browser on this computer, which the page then reads the
	// office with. Never the Mac app's window's key: this one ends up in the
	// browser's history.
	if r.Method == http.MethodGet && r.URL.Path == "/office" && r.isLocal && r.URL.Query().Has("o") {
		d.mu.Lock()
		redeemed, browserKey := d.access.RedeemOfficeToken(r.URL.Query().Get("o")), d.access.BrowserKey
		d.mu.Unlock()
		if redeemed {
			http.Redirect(w, r.Request, "/office?t="+url.QueryEscape(browserKey)+"&"+ownWindowMark, http.StatusSeeOther)
			return
		}
	}

	key := r.URL.Query().Get("t")
	if key == "" {
		key = r.Header.Get(hookKeyHeader)
	}
	// A signed request's body is read and hashed before the deck is held: anyone on the Wi-Fi can send one
	// whose body never comes, and the lock is every phone's, the office's, the hooks' and setup's.
	signed := isSigned(r.Request)
	var parts signedParts
	var wellFormed bool
	if signed {
		// The office's window never signs (below): a signed request to a route only it may use is refused before
		// its body is read, as its row refuses a phone (FXSIGNEDBODY).
		if row := phoneRouteFor(r.Method, r.URL.Path); row != nil && row.access == accessWindow {
			d.refuseByRow(w, row)
			return
		}
		d.mu.Lock()
		started := d.access.started
		d.mu.Unlock()
		parts, wellFormed = readSigned(r, time.Now(), started)
	}
	d.mu.Lock()
	phoneID, refused := "", ""
	// The office in the Mac app's window, or in a browser on this computer,
	// reads it as a phone does, from this computer only: a phone that isn't
	// paired, saved or listed. Only the Mac app's own window, under the Mac
	// app, is the owner's tap (accessOwnerTap): off a Mac, no window is.
	if r.isLocal && d.access.IsWindowKey(key) {
		phoneID, r.ownWindow = officeWindowID, d.mac.host != nil
	} else if r.isLocal && d.access.IsBrowserKey(key) {
		phoneID = officeWindowID
	} else if signed {
		// The time its nonce is looked up, under the lock, after its body has come (RT126SIGNEDBODY B1): with the time
		// it arrived, a body sent slowly would be checked as fresh after the nonce memory had let its first send go.
		if phone, why := d.access.SignedPhone(parts, wellFormed, time.Now()); phone != nil {
			d.access.Phones.MarkSeen(phone)
			phoneID, r.windowDevice = phone.ID, phone.isWindowDevice()
		} else {
			refused = why
		}
	} else if phone := d.access.Phones.WithKey(key); phone != nil && private {
		d.access.Phones.MarkSeen(phone)
		phoneID, r.windowDevice = phone.ID, phone.isWindowDevice()
		// Windows' own office window: the key this run handed it in-process, bare, on this computer's loopback. It
		// never signs (ensureWindowKey pairs it unsigned), so a signature made with the hash phones.json keeps never
		// gets here.
		held := d.access.windowDeviceKey
		r.windowsOwnWindow = r.windowDevice && r.isLocal && held != "" && constantTimeEqual(key, held)
	}
	d.mu.Unlock()

	// The deck, or the office on a screen of its own: the same page, and the
	// same pairing first. With ?deck, the page alone, which holds nothing of
	// yours: a paired phone's key is in its fragment, and it signs what it asks.
	if r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "/office") {
		page := "deck.html"
		if phoneID == "" && !(r.URL.Query().Has("deck") && key == "") {
			page = "pair.html"
		}
		d.mu.Lock()
		logo := d.config.Logo
		d.mu.Unlock()
		// The pairing page in the Mac's words under the Mac app, as the Swift engine serves it.
		var worded func([]byte) []byte
		if page == "pair.html" && d.macHost() != nil {
			worded = macPairing
		}
		servePageWithIcon(w, "Resources/web/"+page, "Resources/web/icon-"+logo+".png", worded, pageFrames(r, phoneID))
		return
	}
	if refused != "" {
		writeSignedRefusal(w, refused)
		return
	}
	if phoneID == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	// A route in the table (phoneroutes.go): its class says who may use it, then its feature's handler answers.
	if d.servePhoneRoute(w, r, phoneID) {
		return
	}

	session := r.URL.Query().Get("session")
	switch {
	// Whether this phone is still paired, and its clock right: the deck asks when its stream fails.
	case r.Method == http.MethodGet && r.URL.Path == "/paired":
		w.WriteHeader(http.StatusNoContent)
	case r.Method == http.MethodGet && r.URL.Path == "/events":
		rt.events(w, r, phoneID)
	case r.Method == http.MethodPost && r.URL.Path == "/focus":
		writeStatus(w)(d.Focus(session))
	// A desk's keys, floors and styles, and the office's own window's actions, each checked there (act.go).
	case r.Method == http.MethodPost && r.URL.Path == "/act":
		d.act(w, r, phoneID, session)
	// ⧉ window (T796), from the office's own window on this computer, never a phone: whether hires run in
	// the background, so the key shows; then a window attached to the picked hire's own tmux session, as
	// Setup's Open a window (openHireWindow).
	case r.URL.Path == "/hire/window" && (r.Method == http.MethodGet || r.Method == http.MethodPost):
		if phoneID != officeWindowID {
			writeStatus(w)(http.StatusForbidden, hireWindowElsewhere)
			return
		}
		if r.Method == http.MethodPost && d.officeInABrowser(r, phoneID) {
			writeStatus(w)(http.StatusForbidden, officeWindowOnly)
			return
		}
		if r.Method == http.MethodGet {
			_, tmux := hireWays()
			d.mu.Lock()
			background := backgroundHires(d.config, tmux)
			d.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"background": background})
			return
		}
		hire, found := d.hireInSession(session)
		if !found {
			writeStatus(w)(http.StatusNotFound, "This agent wasn't hired by Smolcorp, so it has no window to open.")
			return
		}
		status, problem := d.openHireWindow(hire)
		writeStatus(w)(status, problem)
	// Open in T3 Code, from the office's own window on this computer, never a phone: what's installed, and
	// whether the picked agent is a hire; then its folder opened, found by its session, never a path that's sent.
	case r.URL.Path == "/t3code" || r.URL.Path == "/t3code/open":
		if phoneID != officeWindowID {
			writeStatus(w)(http.StatusForbidden, "T3 Code opens on your "+d.machine()+".")
			return
		}
		if !d.t3On() {
			writeStatus(w)(http.StatusNotFound, t3Off)
			return
		}
		hire, found := d.hireInSession(session)
		switch r.Method {
		case http.MethodGet:
			answer := t3JSON(t3StatusNow(r.URL.Query().Get("fresh") == "1", newT3Machine()))
			answer["hire"] = nil
			if found {
				answer["hire"] = t3Title(hire)
			}
			// A hire in T3 Code: its desk (the tag, its status) and branch, for the card.
			if found && hire.Engine == t3Engine {
				lane := t3DeskJSON(hire, d.t3)
				lane["branch"] = hire.Branch
				answer["lane"] = lane
			}
			// Take over in T3 Code, or Hand back, where it's offered (the Go core's only, t3takeover.go).
			if found {
				if offered := t3TakeOverJSON(hire, true); offered != nil {
					answer["takeOver"] = offered
				}
			}
			writeJSON(w, http.StatusOK, answer)
		case http.MethodPost:
			if d.officeInABrowser(r, phoneID) {
				writeStatus(w)(http.StatusForbidden, officeWindowOnly)
				return
			}
			openHireInT3(w, d.t3Latest(hire), found)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	// ✨ Summary: a few lines on what the session has been doing, or why there are none.
	case r.Method == http.MethodPost && r.URL.Path == "/summary":
		text, err := d.Summarize(session)
		if err != nil {
			writeJSON(w, err.Status, map[string]any{"error": err.Message})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"summary": text})
	// The Mac answers an unknown route with an empty 404.
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// setupSessionRefusal is the Mac's text (DeckRouter.swift) in the 401 of POST /setup/session without a menu link's key.
const setupSessionRefusal = "Only the menu's link opens a setup page."

// setupFromAnotherPage is the 403 of what another page asks of Setup (setupAskedByAnotherPage).
const setupFromAnotherPage = "Setup answers its own page alone, never another page nor a frame in one."

// setupAskedByAnotherPage is whether a browser says this request to Setup comes from a page other than Setup's own: a
// Sec-Fetch-Site other than same-origin (or none, an address typed in), or an Origin or a Referer of another origin
// than the one asked. A page can set none of these itself, and a tool, the GM and a hire send none. Two asks are left
// to the gates after this one: Setup's page, GET /setup, which any page may open and none can read (it can't be
// framed, and nothing of it is kept for another page), and any GET at localhost, which is only sent on to 127.0.0.1,
// where it's asked again.
func setupAskedByAnotherPage(r *request) bool {
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if r.URL.Path == "/setup" || portSuffix.ReplaceAllString(r.Host, "") != "127.0.0.1" {
			return false
		}
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		return true
	}
	own := "http://" + r.Host
	if origin := r.Header.Get("Origin"); origin != "" && origin != own {
		return true
	}
	if referer := r.Header.Get("Referer"); referer != "" {
		page, err := url.Parse(referer)
		return err != nil || page.Scheme+"://"+page.Host != own
	}
	return false
}

// callerOf says who is asking, one caller per request, in this order (the same
// as SetupSessions.caller): the page by its session cookie, a hire by its send
// key, a tool by the setup key in its header, the GM by its token. A valid setup
// key wins over the GM's token, so a GM that also holds the owner's key is
// acting as the owner; a wrong key or token never changes what the other one
// gets alone. The cookie is only ever a session id, never the key. A request
// with a valid hire key is never taken as the GM (a wrong one carries no weight,
// as on the Mac), and the setup key never passes for the GM's token, nor for a
// hire's key.
func (d *Deck) callerOf(r *http.Request) caller {
	who, _ := d.callerAndGM(r)
	return who
}

// callerAndGM is callerOf, and whether the request also carries the GM's valid
// token, read under the deck's lock with the rest (the token changes under it).
func (d *Deck) callerAndGM(r *http.Request) (caller, bool) {
	hireKey := r.Header.Get(hireKeyHeader)
	// What a GM's session header is weighed against (noteGM), read with the deck's lock let go, only for a request
	// that names a session beside a token.
	named, gmUp, desks := r.Header.Get(gmSessionHeader), false, hookDesks{}
	if named != "" && r.Header.Get(gmTokenHeader) != "" {
		file := readRegistry(registryPath(), false)
		gmUp, desks = file.gmIsHired(), hookDesksOf(file)
	}
	d.mu.Lock()
	page := func() bool { c, err := r.Cookie(setupCookie()); return err == nil && d.access.IsSetupSession(c.Value) }()
	isTool := d.access.IsSetupKey(r.Header.Get(setupKeyHeader))
	isGM := d.isGMToken(r.Header.Get(gmTokenHeader))
	if isGM {
		d.noteGM(named, gmUp, desks) // a GM started by hand, and its session (gmbyhand.go)
	}
	d.mu.Unlock()
	if page {
		return callerPage, isGM
	}
	// The registry is read with the deck's lock let go.
	switch {
	case isHireKey(registryPath(), hireKey):
		return callerHire, isGM
	case isTool:
		return callerTool, isGM
	case isGM:
		return callerGM, true
	}
	return callerNobody, false
}

// routeCallerOf is callerOf, with one step more for a route a tool may not use:
// a request with the setup key and the GM's token is the owner's tool for what a
// tool may do (a read-only request with both acts as the owner), but for a route
// the table keeps from a tool, the token makes it the GM, as on the Mac.
func (d *Deck) routeCallerOf(r *http.Request, method, path string) caller {
	who, isGM := d.callerAndGM(r)
	if who == callerTool && isGM && !routeAllows(callerTool, method, path) {
		return callerGM
	}
	return who
}

// hasSmuggledHookHeader is whether any X-AgentDeck-* header came more than once.
func hasSmuggledHookHeader(header http.Header) bool {
	for name, values := range header {
		if len(values) > 1 && strings.HasPrefix(strings.ToLower(name), "x-agentdeck-") {
			return true
		}
	}
	return false
}

// newSetupSession opens a page session: by a link's token, or by Smolcorp's own window when token is "".
func (d *Deck) newSetupSession(token string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.access.NewSetupSessionFrom(token)
}

// usedFirst is Access.UsedFirst under the deck's lock.
func (d *Deck) usedFirst(token string) ([]string, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.access.UsedFirst(token)
}

// noteSetupChange records a change made with the page's session cookie, for the "used first" report.
func (d *Deck) noteSetupChange(r *http.Request) {
	cookie, err := r.Cookie(setupCookie())
	if err != nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.access.NoteSetupChange(cookie.Value, r.Method, r.URL.Path)
}

// clearUsedFirst takes the "used first" warning away, from the owner's own channel, and the menu follows.
func (d *Deck) clearUsedFirst() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.access.ClearUsedFirst()
	d.changed()
}

// sessionEndedForUsedFirst is whether the request's cookie names a session ended because its link was used again.
func (d *Deck) sessionEndedForUsedFirst(r *http.Request) bool {
	cookie, err := r.Cookie(setupCookie())
	if err != nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.access.EndedForUsedFirst(cookie.Value)
}

// isWindowPage is whether the request carries a session Smolcorp's own window opened, never a browser's.
func (d *Deck) isWindowPage(r *http.Request) bool {
	cookie, err := r.Cookie(setupCookie())
	if err != nil {
		return false
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.access.IsWindowSession(cookie.Value)
}

// completeSetup marks setup complete: what a setup page that got in with a
// token or the key does, as the tray's link never reloads /setup with a key.
func (d *Deck) completeSetup() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if !d.config.HasCompletedSetup {
		d.config.HasCompletedSetup = true
		d.config.save()
	}
}

func (d *Deck) redeemSetupToken(candidate string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.access.RedeemSetupToken(candidate)
}

func (d *Deck) isHookKey(candidate string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.access.IsHookKey(candidate)
}

// MARK: Server-Sent Events

// eventStream pushes the deck's state to one phone as it changes.
type eventStream struct {
	messages chan []byte // nil is a ping
	// notes are what only the office's own window is told as it happens, apart from the state: the words a
	// dictation hears (dictation.go). Never part of the state, so a phone's stream never has one.
	notes  chan []byte
	closed chan struct{}
	once   sync.Once
	// ownerBoard: a stream of the page's column, whose snapshot has the owner's board (ownerboard.go).
	ownerBoard bool
}

func newEventStream() *eventStream {
	return &eventStream{messages: make(chan []byte, 8), notes: make(chan []byte, 8), closed: make(chan struct{})}
}

// note never waits either: with no room, the oldest note makes way for the newest, as each says where the words are.
func (s *eventStream) note(text []byte) {
	for {
		select {
		case s.notes <- text:
			return
		default:
		}
		select {
		case <-s.notes:
		default:
		}
	}
}

// send never waits. For a phone that isn't keeping up, the oldest message
// waiting makes way for the newest: each carries the whole state, so the
// newest is the one that matters. A ping (nil) with no room is just dropped.
func (s *eventStream) send(state []byte) {
	for {
		select {
		case s.messages <- state:
			return
		default:
		}
		if state == nil {
			return
		}
		select {
		case <-s.messages:
		default:
		}
	}
}

// close hangs up. The phone's next attempt to reconnect is answered afresh.
func (s *eventStream) close() { s.once.Do(func() { close(s.closed) }) }

// keepOpen lifts the deadline ServeHTTP gave a request's body, for a stream let in: it sends no body, and
// the deadline, still on once its body was read, would end it.
func keepOpen(w http.ResponseWriter) {
	_ = http.NewResponseController(w).SetReadDeadline(time.Time{})
}

func (rt *router) events(w http.ResponseWriter, r *request, phone string) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	keepOpen(w)
	stream := rt.deck.attachAs(phone, r.UserAgent())
	defer rt.deck.detach(stream)
	writeEvents(w, r, flusher, stream, nil)
}

// writeEvents sends a stream's messages as server-sent events until it's closed or the other end hangs up. With
// stillLetIn (another Mac's feed, peers_mac_events.go), it also asks every peerStreamCheck whether the caller may
// still listen: it hangs up the first time it may not, and pings it when it may.
func writeEvents(w http.ResponseWriter, r *request, flusher http.Flusher, stream *eventStream, stillLetIn func() bool) {
	var check <-chan time.Time
	if stillLetIn != nil {
		ticker := time.NewTicker(peerStreamCheck)
		defer ticker.Stop()
		check = ticker.C
	}
	w.Header().Set("Content-Type", "text/event-stream")
	// Hanging up ends the connection, not just this response, as on the Mac.
	w.Header().Set("Connection", "close")
	w.WriteHeader(http.StatusOK)
	for {
		select {
		case state := <-stream.messages:
			if state == nil {
				// A ping, so Safari and anything in between keep an idle
				// stream open, and the page, hearing it, knows the stream is
				// still alive. Without data, the browser wouldn't pass it on.
				_, _ = io.WriteString(w, "event: ping\ndata: 1\n\n")
			} else {
				_, _ = fmt.Fprintf(w, "data: %s\n\n", state)
			}
			flusher.Flush()
		case note := <-stream.notes:
			_, _ = fmt.Fprintf(w, "event: dictation\ndata: %s\n\n", note)
			flusher.Flush()
		case <-check:
			if !stillLetIn() {
				return
			}
			stream.send(nil)
		case <-stream.closed:
			return
		case <-r.Context().Done():
			return
		}
	}
}

// launcher keeps a launcher's connection open and sends it the deck's keys.
func (rt *router) launcher(w http.ResponseWriter, r *request) {
	flusher, ok := w.(http.Flusher)
	query := r.URL.Query()
	id := query.Get("id")
	if !ok || id == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	tab := rt.deck.launcherConnected(id, Agent(query.Get("agent")), query.Get("folder"), query.Get("role"), query.Get("hire"))
	if tab == nil {
		w.WriteHeader(http.StatusConflict) // that id's launcher is still connected
		return
	}
	if query.Get("sandbox") == "off" {
		rt.deck.noteNoSandbox(tab)
	}
	rt.deck.noteLauncherWords(id, tab, query)
	// Its relay's own key, for its sandboxed agent's events (hookrelay.go): kept before the launcher hears it was.
	if key := r.Header.Get(launcherRelayKeyHeader); key != "" {
		rt.deck.keepLauncherHookKey(tab, key)
	}
	defer rt.deck.launcherGone(id, tab)
	keepOpen(w)
	// Its connection's ends, by which its own process is found for its desk's preview (launcherTab.process).
	if local, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr); ok {
		tab.connected(r.RemoteAddr, local.String())
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	w.WriteHeader(http.StatusOK)
	encoder := json.NewEncoder(w)
	if encoder.Encode(launcherCommand{Secret: tab.screenSecret}) != nil {
		return
	}
	flusher.Flush()
	for {
		select {
		case command := <-tab.commands:
			if encoder.Encode(command) != nil {
				return
			}
			flusher.Flush()
		case <-r.Context().Done():
			return
		}
	}
}

// MARK: Setup page

func (rt *router) setup(w http.ResponseWriter, r *request) {
	d := rt.deck
	query := r.URL.Query()
	path := r.URL.Path
	d.mu.Lock()
	config := d.config
	d.mu.Unlock()

	// The briefs, and the folders a hire from setup can start in (briefroutes.go).
	if d.briefRoute(w, r.Method, path, r.Body) {
		return
	}
	// Setup's own hire sheet (setuphire.go).
	if d.setupHireRoute(w, r.Method, path, r.Body, r.caller) {
		return
	}
	// The hire queue and its plan (hirequeue.go, hireplan.go).
	if d.hireQueueRoute(w, r) {
		return
	}
	// The demo's page: Setup opened at `smolcorp demo`'s hire (demopage.go).
	if d.demoRoute(w, r) {
		return
	}
	// The night shift's jobs (nightshift.go; goOnlyRoutes lists who may use each).
	if d.nightRoute(w, r) {
		return
	}
	// The GM's memory: its read, a proposal and a withdrawal (memoryroutes.go; routes.go lists who may use each).
	if d.memoryRoute(w, r) {
		return
	}
	// The owner's board: its cards, the GM's and the page's, and a hire's proposal (ownerboard.go; routes.go lists who may use each).
	if d.ownerRoute(w, r) {
		return
	}
	// The list file the board also shows: the page's setting alone (ownerfile.go).
	if d.ownerListRoute(w, r) {
		return
	}

	// Phone over HTTPS on every system, and its tap (phonehttps.go): the page alone.
	if d.tailnetRoute(w, r) {
		return
	}
	// Floors from other Macs: the setting, a code, the Macs paired and joined (peers_mac_join.go).
	if rt.peerSetupRoutes(w, r) {
		return
	}
	// What only macOS does, under the Mac app (hostsetup.go): not served elsewhere.
	if rt.macSetup(w, r) {
		return
	}
	// What the Mac app does with its own windows, panel and login item, under it (hostshell.go).
	if rt.macShell(w, r) {
		return
	}
	// A GM started by hand and a new GM token, under the Mac app (gmbyhand.go).
	if rt.byHandRoutes(w, r) {
		return
	}
	// The GM's screens and tiling, under the Mac app (gmscreens.go). Elsewhere they're 404, and `smolcorp gm`
	// words it itself.
	if rt.gmScreenRoutes(w, r) {
		return
	}

	switch {
	case r.Method == http.MethodGet && path == "/setup":
		// Only the page or the setup key counts as setup; a GM token or a hire's key
		// doesn't (DeckRouter.swift: completeSetup for .page and .tool).
		keyed := r.caller == callerPage || r.caller == callerTool
		d.mu.Lock()
		if keyed && !config.HasCompletedSetup {
			config.HasCompletedSetup = true
			config.save()
		}
		d.mu.Unlock()
		serveFile(w, "Resources/web/setup.html")

	// The GM's feed: the events after since, at once if there are any, or as soon
	// as one comes, or none after wait seconds (30 at most). Its row in the route
	// table is GET /setup/gm/events (read: gm, page, tool).
	case r.Method == http.MethodGet && path == "/setup/gm/events":
		since, wait, limit := eventQuestion(query)
		found := d.events.wait(r.Context(), since, limit, wait)
		writeJSON(w, http.StatusOK, d.events.answer(found, since))

	case r.Method == http.MethodGet && path == "/setup/state":
		// The Grok Bot app's bots looked for again as setup opens, so a bot made there a moment ago is there.
		d.rounds.run(func() { d.discoverBots(true) })
		state := rt.setupStateFor(r.caller)
		// Setup in a browser on a Mac: no code to pair with, no secret, and the note that says where things change.
		if r.caller == callerPage && d.browserBesideTheWindow(r.Request) {
			state = forABrowserBesideTheWindow(state, d.macHost() != nil)
		} else if r.caller == callerPage && d.testWindowPage(r.Request) {
			state["testSetup"] = testSetupLine
		}
		// The General Manager's asks to carry a conversation into a hire, for Setup's box (gmhireresume.go): the page's
		// alone, and the owner's words only to the owner's own Setup (ownersPage).
		if r.caller == callerPage && resumeAsksOn {
			state["gmAsks"] = d.grants.resumeAsksFor(d.ownersPage(r))
		}
		writeJSON(w, http.StatusOK, state)

	// The deck, for the preview beside the layout editor: the one page a
	// frame may show, and only one of this deck's own.
	case r.Method == http.MethodGet && path == "/setup/preview":
		serveFramedBy(w, "Resources/web/deck.html", "SAMEORIGIN", "'self'")

	case r.Method == http.MethodPost && path == "/setup/layout":
		data, _ := io.ReadAll(r.Body)
		layout, err := parseLayout(data)
		if err != nil {
			writeStatus(w)(http.StatusBadRequest, err.Error())
			return
		}
		d.mu.Lock()
		config.Layout = layout
		config.save()
		d.changed()
		d.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)

	// The Claude accounts Smolcorp follows: a tool may read them, only the page changes them (claudeaccounts.go).
	case (r.Method == http.MethodGet || r.Method == http.MethodPost) && path == "/setup/claude-accounts":
		rt.claudeAccounts(w, r)

	// Hire on, the account the office's hires go on with more than one: only the page changes it (claudeaccounts.go).
	case (r.Method == http.MethodGet || r.Method == http.MethodPost) && path == "/setup/hire-account":
		rt.hireAccount(w, r)

	case r.Method == http.MethodPost && path == "/setup/profiles":
		rt.profiles(w, r)

	case r.Method == http.MethodGet && path == "/setup/qr.png":
		d.mu.Lock()
		key := d.access.PairingKey()
		d.mu.Unlock()
		// Under the Mac app, ?via=tailnet: the same pairing at this Mac's tailnet address, for the phone mic over
		// HTTPS, with the phone mic on and an address (hostphonemic.go).
		if r.URL.Query().Get("via") == "tailnet" {
			link := ""
			if key != "" && d.macHost() != nil {
				link = d.tailnetPairingLink(key)
			}
			if link == "" {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			writeQR(w, link)
			return
		}
		// No code, or no address a phone could open: no QR code to scan.
		if key == "" || phoneAddress() == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeQR(w, pairingLink(key))

	// The portable office's viewer (beta). Only this reply carries the link,
	// which holds the key; the write secret is in a reply only once, as it's made.
	case r.Method == http.MethodGet && path == "/setup/viewer":
		// The link holds the key: the page gets it, a tool doesn't.
		writeJSON(w, http.StatusOK, d.portable.SetupState(r.caller == callerPage))

	case r.Method == http.MethodPost && path == "/setup/viewer":
		var given struct {
			BaseURL        *string `json:"baseURL"`
			HideNames      *bool   `json:"hideNames"`
			StopOnReturn   *bool   `json:"stopOnReturn"`
			StopAfterHours *int    `json:"stopAfterHours"`
		}
		if data, _ := io.ReadAll(r.Body); json.Unmarshal(data, &given) != nil {
			writeStatus(w)(http.StatusBadRequest, "That isn't a viewer setting.")
			return
		}
		d.mu.Lock()
		viewer := config.Viewer
		if given.BaseURL != nil {
			if strings.TrimSpace(*given.BaseURL) == "" {
				viewer.BaseURL = ""
			} else if origin, ok := viewerOrigin(*given.BaseURL); ok {
				viewer.BaseURL = origin
			} else {
				d.mu.Unlock()
				writeStatus(w)(http.StatusBadRequest, viewerAddressProblem)
				return
			}
		}
		if given.HideNames != nil {
			viewer.HideNames = *given.HideNames
		}
		if given.StopOnReturn != nil {
			viewer.StopOnReturn = *given.StopOnReturn
		}
		if given.StopAfterHours != nil && slices.Contains(viewerHourChoices, *given.StopAfterHours) {
			viewer.StopAfterHours = *given.StopAfterHours
		}
		// While the records' key can't be read, a change would come back at the restart: names shown again, the
		// viewer stopping later, or the old address back (records_heldconfig.go, RT126SK1F B1).
		if refused := config.heldRefusal(func(c *Config) { c.Viewer = viewer }); refused != "" {
			d.mu.Unlock()
			writeStatus(w)(http.StatusConflict, refused)
			return
		}
		moved := viewer.BaseURL != config.Viewer.BaseURL
		config.Viewer = viewer
		config.save()
		d.mu.Unlock()
		// A new address while it's on: the old viewer is told to forget it, and nothing more goes there.
		if moved {
			d.portable.Stop(0)
		}
		d.portable.setSettings(viewer)
		d.portable.Changed()
		writeJSON(w, http.StatusOK, d.portable.SetupState(false))

	case r.Method == http.MethodPost && path == "/setup/viewer/secret":
		secret, err := d.portable.MakeWriteSecret()
		if err != nil {
			writeStatus(w)(http.StatusInternalServerError, d.portable.secrets.notKept())
			return
		}
		state := d.portable.SetupState(false)
		state["secret"] = secret
		writeJSON(w, http.StatusOK, state)

	case r.Method == http.MethodPost && path == "/setup/viewer/check":
		d.portable.Check()
		writeJSON(w, http.StatusOK, d.portable.SetupState(false))

	case r.Method == http.MethodPost && path == "/setup/viewer/switch":
		if query.Get("on") == "1" {
			d.portable.Start()
		} else {
			d.portable.Stop(0)
		}
		writeJSON(w, http.StatusOK, d.portable.SetupState(false))

	case r.Method == http.MethodPost && path == "/setup/viewer/rotate":
		d.portable.RotateKey()
		writeJSON(w, http.StatusOK, d.portable.SetupState(false))

	case r.Method == http.MethodPost && path == "/setup/viewer/wipe":
		d.portable.Wipe()
		writeJSON(w, http.StatusOK, d.portable.SetupState(false))

	case r.Method == http.MethodGet && path == "/setup/viewer/qr.png":
		link := ""
		if d.portable.IsSetUp() {
			link = d.portable.Link()
		}
		if link == "" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		writeQR(w, link)

	case r.Method == http.MethodGet && strings.HasPrefix(path, "/setup/logo/"):
		logo := strings.TrimPrefix(path, "/setup/logo/")
		if !contains(logos, logo) {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		serveFile(w, "Resources/web/icon-"+logo+".png")

	case r.Method == http.MethodPost && path == "/setup/pair":
		d.mu.Lock()
		d.access.NewCode()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// Typing over Wi-Fi (SECWIFI): on or off, the page's switch.
	case r.Method == http.MethodPost && path == "/setup/wifityping":
		if d.refusedConfigWhileHeld(w, func(c *Config) { c.PhoneTextWiFi = query.Get("on") == "1" }) {
			return
		}
		d.mu.Lock()
		d.config.PhoneTextWiFi = query.Get("on") == "1"
		d.config.save()
		d.changed()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	case r.Method == http.MethodPost && path == "/setup/unpair":
		id := query.Get("phone")
		if query.Get("all") != "1" && id == "" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if refusedWhileHeld(w) {
			return
		}
		d.mu.Lock()
		d.unpair(id)
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The records' reset, once their key failed its check (records.go): the page's cookie alone, never a tool's
	// key nor the GM's token (goOnlyRoutes). Every phone, paired Mac and hire's key starts over.
	case r.Method == http.MethodPost && path == "/setup/records/reset":
		if r.caller != callerPage {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		d.mu.Lock()
		err := d.resetRecords()
		d.mu.Unlock()
		if err != nil {
			writeStatus(w)(http.StatusConflict, "Smolcorp's records couldn't be reset: "+err.Error()+".")
			return
		}
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	case r.Method == http.MethodPost && (path == "/setup/pin" || path == "/setup/unpin"):
		// A desk on a floor: the ground floor's keys with no floor given, as before floors had pins.
		floor, index, ok := pinDesk(query)
		if !ok {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		if path == "/setup/unpin" {
			config.UnpinOn(floor, index)
		} else if folder := query.Get("folder"); folder != "" {
			config.PinOn(folder, floor, index)
		} else {
			d.mu.Unlock()
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		d.changed()
		d.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)

	case r.Method == http.MethodPost && path == "/setup/theme":
		d.mu.Lock()
		config.Colours = customisations(decodeJSON(r.Body))
		config.save()
		d.changed()
		d.mu.Unlock()
		w.WriteHeader(http.StatusNoContent)

	case r.Method == http.MethodPost && path == "/setup/logo":
		logo := query.Get("logo")
		if !contains(logos, logo) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		config.Logo = logo
		config.save()
		d.changed()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// Every part is checked before any is kept, so a wrong one changes
	// nothing. In the body, not the address, as it carries the secret.
	case r.Method == http.MethodPost && path == "/setup/webhook":
		var given struct {
			Enabled *bool     `json:"enabled"`
			URL     *string   `json:"url"`
			Secret  *string   `json:"secret"`
			Outside *bool     `json:"outside"`
			Events  *[]string `json:"events"`
		}
		if data, _ := io.ReadAll(r.Body); json.Unmarshal(data, &given) != nil {
			writeStatus(w)(http.StatusBadRequest, "That isn't a webhook this deck can use.")
			return
		}
		// The GM may only turn the webhook off (RT126SWEEP2 P4 F3): where it sends, and what, are the owner's, set in
		// Setup, so a GM can't send the office's news to an address it picked, to outlast it.
		if r.caller != callerPage && (given.Enabled == nil || *given.Enabled || given.URL != nil || given.Secret != nil ||
			given.Outside != nil || given.Events != nil) {
			writeStatus(w)(http.StatusForbidden, webhookOffOnly)
			return
		}
		d.mu.Lock()
		webhook := config.Webhook
		if given.Enabled != nil {
			webhook.Enabled = *given.Enabled
		}
		if given.URL != nil {
			webhook.URL = strings.TrimSpace(*given.URL)
		}
		if given.Secret != nil {
			webhook.Secret = *given.Secret
		}
		if given.Outside != nil {
			webhook.Outside = *given.Outside
		}
		if given.Events != nil {
			webhook.Events = knownEvents(*given.Events)
		}
		if webhook.Enabled && webhook.URL != "" {
			if problem := webhookProblem(webhook.URL, webhook.Outside); problem != "" {
				d.mu.Unlock()
				writeStatus(w)(http.StatusBadRequest, problem)
				return
			}
		}
		// While the records' key can't be read the core holds the safe default, not the webhook you saved: unless it
		// ends as saved, a change would come back at the restart (records_heldconfig.go).
		if refused := config.heldRefusal(func(c *Config) { c.Webhook = webhook }); refused != "" {
			d.mu.Unlock()
			writeStatus(w)(http.StatusConflict, refused)
			return
		}
		config.Webhook = webhook
		config.save()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	case r.Method == http.MethodPost && path == "/setup/webhook/test":
		d.mu.Lock()
		webhook := config.Webhook
		d.mu.Unlock()
		d.testWebhook(webhook)
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// ✨ Summary on only once the page's dialog has said what it sends where,
	// and only with what it names working; off at any time.
	case r.Method == http.MethodPost && path == "/setup/summaries":
		provider, _ := validSummaryProvider(query.Get("provider"))
		if query.Get("enabled") == "1" {
			if query.Get("confirmed") != "1" {
				http.Error(w, "Turn Summary on from its dialog, which says what it sends where.", http.StatusBadRequest)
				return
			}
			if _, ok := validSummaryProvider(query.Get("provider")); !ok {
				http.Error(w, "Pick what makes summaries first.", http.StatusBadRequest)
				return
			}
			if refusal := d.summaryRefusal(provider); refusal != "" {
				http.Error(w, refusal, http.StatusBadRequest)
				return
			}
		}
		// Off, or sent elsewhere, while the records' key can't be read, it would be as saved again at the restart,
		// sending what it sent (records_heldconfig.go).
		if d.refusedConfigWhileHeld(w, func(c *Config) {
			if query.Get("enabled") == "1" {
				c.SummaryProvider = string(provider)
			}
			c.SummaryOptIn = query.Get("enabled") == "1"
		}) {
			return
		}
		d.mu.Lock()
		if query.Get("enabled") == "1" {
			config.SummaryProvider = string(provider)
		}
		config.SummaryOptIn = query.Get("enabled") == "1"
		config.save()
		d.changed()
		d.mu.Unlock()
		d.summaries.Forget()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// What makes summaries: picked while they're on, only from the dialog,
	// as it changes where they're sent; and only one that works.
	case r.Method == http.MethodPost && path == "/setup/summary/provider":
		provider, ok := validSummaryProvider(query.Get("id"))
		if !ok {
			http.Error(w, "No such way to make summaries.", http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		on := config.SummaryOptIn
		d.mu.Unlock()
		if on && query.Get("confirmed") != "1" {
			http.Error(w, "Change it from its dialog, which says where summaries are sent.", http.StatusBadRequest)
			return
		}
		if refusal := d.summaryRefusal(provider); refusal != "" {
			http.Error(w, refusal, http.StatusBadRequest)
			return
		}
		if d.refusedConfigWhileHeld(w, func(c *Config) { c.SummaryProvider = string(provider) }) {
			return
		}
		d.mu.Lock()
		config.SummaryProvider = string(provider)
		config.save()
		d.changed()
		d.mu.Unlock()
		d.summaries.Forget()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The coding agents looked for again, as setup's Check again asks.
	case r.Method == http.MethodPost && path == "/setup/summary/check":
		d.summaryProviders.Refresh(true)
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The key Summary uses: kept in the system's secret store, and answered only as its hint.
	case r.Method == http.MethodPost && path == "/setup/summary/key":
		if query.Get("remove") == "1" {
			d.summaryKeys.Remove()
		} else {
			var given struct {
				Key string `json:"key"`
			}
			_ = json.NewDecoder(r.Body).Decode(&given)
			if err := d.summaryKeys.Save(given.Key); err != nil {
				http.Error(w, err.Message, err.Status)
				return
			}
		}
		d.summaries.Forget()
		d.mu.Lock()
		// With no key left, summaries made with it are off: nothing to send with, and never sent elsewhere instead.
		if !d.summaryKeys.Present() && config.SummaryOptIn && (config.SummaryProvider == "" || config.SummaryProvider == string(providerAPIKey)) {
			config.SummaryOptIn = false
			config.save()
		}
		d.changed()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The first-run guide, finished or skipped (done=1), or to be shown again (done=0).
	case r.Method == http.MethodPost && path == "/setup/guide":
		d.mu.Lock()
		config.GuideDone = query.Get("done") == "1"
		config.save()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	case r.Method == http.MethodPost && path == "/setup/music":
		// A test copy leaves the owner's music and volume alone (RWTC N2): the jukebox is never turned on there.
		if query.Get("enabled") == "1" && refusedInTestCopy(w, testCopyKeepsMusic) {
			return
		}
		d.mu.Lock()
		config.MusicEnabled = query.Get("enabled") == "1"
		if !config.MusicEnabled {
			d.playing = nil
		}
		config.save()
		d.changed()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The two plain choices (T796), from first setup or Settings: T3 Code on or
	// off, agent windows, and asked=1 once first setup has asked them. Switching
	// to the background detaches each hire's windows on its own tmux server.
	case r.Method == http.MethodPost && path == "/setup/choices":
		_, tmux := hireWays()
		d.mu.Lock()
		// T3 Code switched off while the records' key can't be read would be on again at the restart.
		if refused := config.heldRefusal(func(c *Config) { setChoices(c, query, tmux) }); refused != "" {
			d.mu.Unlock()
			writeStatus(w)(http.StatusConflict, refused)
			return
		}
		switched, status, refusal := setChoices(config, query, tmux)
		if refusal != "" {
			d.mu.Unlock()
			http.Error(w, inMacWords(refusal), status)
			return
		}
		config.save()
		d.changed()
		d.mu.Unlock()
		answer := rt.setupStateFor(r.caller)
		if switched {
			// Under the Mac app, the windows it opened for hires close too, as its Swift engine closes them
			// (hirewindows_close.go); elsewhere a terminal running tmux attach ends as its viewer is detached.
			if host != nil {
				answer["windowsSaid"] = hiresToBackgroundClosing(officeHires(), bridgeCloser{host}, nil)
			} else {
				answer["windowsSaid"] = hiresToBackground(officeHires(), func(h Hire) detached { return detachHireViewers(h, nil) })
			}
		}
		writeJSON(w, http.StatusOK, answer)

	// "Open a window" on a hire's desk in Setup's team list (T796): by the hire's
	// id, from the registry; a window attached to its own tmux server.
	case r.Method == http.MethodPost && path == "/setup/hire/window":
		var given struct {
			ID string `json:"id"`
		}
		_ = json.NewDecoder(r.Body).Decode(&given)
		// Read once: the list may change meanwhile, and i must point into this one.
		hires := officeHires()
		i := slices.IndexFunc(hires, func(h Hire) bool { return h.ID == given.ID })
		if i < 0 {
			http.Error(w, "That hire isn't on the team.", http.StatusConflict)
			return
		}
		if status, problem := d.openHireWindow(hires[i]); problem != "" {
			http.Error(w, problem, status)
			return
		}
		w.WriteHeader(http.StatusNoContent)

	// Every part is checked before any is kept, so a wrong one changes
	// nothing. An empty folder clears it.
	case r.Method == http.MethodPost && path == "/setup/hiring":
		// An unsigned Claude Code, after a signed one, is confirmed on the page alone: never by the GM or a tool,
		// which a hire could be (agentcheck.go, RT126SG2 B2).
		if query.Has("claudeUnsigned") {
			if r.caller != callerPage {
				writeStatus(w)(http.StatusForbidden, "Only the setup page can confirm an unsigned Claude Code.")
				return
			}
			claudeInstalls.confirm()
			writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))
			return
		}
		// The folder for hires is the projects folder every hire's sandbox holds (desksandbox.go's hireProjectsFolder),
		// so the page alone moves it, never the GM, itself a desk (RT126SWEEP3 P4 B1). And the GM turns hiring off,
		// never on again once the owner turned it off (F2), as for the webhook.
		if r.caller != callerPage && query.Has("folder") {
			d.mu.Lock()
			sandboxed := deskSandboxed && !config.SandboxOff
			d.mu.Unlock()
			writeStatus(w)(http.StatusForbidden, gmHireFolderWords(sandboxed))
			return
		}
		if r.caller != callerPage && query.Get("enabled") == "1" {
			writeStatus(w)(http.StatusForbidden, hiringOffOnly)
			return
		}
		folder := strings.TrimSpace(query.Get("folder"))
		if folder != "" {
			checked, ok := existingFolder(folder)
			if !ok {
				http.Error(w, "There's no folder at "+query.Get("folder")+".", http.StatusBadRequest)
				return
			}
			folder = checked
		}
		if query.Has("agent") && !slices.Contains(agents, Agent(query.Get("agent"))) {
			http.Error(w, "Unknown agent", http.StatusBadRequest)
			return
		}
		terminals, tmux := hireWays()
		if query.Has("terminal") && !slices.ContainsFunc(terminals, func(o hireOpener) bool { return o.id == query.Get("terminal") }) {
			http.Error(w, "That terminal isn't on this "+d.machine(), http.StatusBadRequest)
			return
		}
		if query.Get("tmux") == "1" && !tmux {
			http.Error(w, "tmux isn't on this "+d.machine(), http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		enabled, hireFolder := config.HiringEnabled, config.HireFolder
		if query.Has("enabled") {
			enabled = query.Get("enabled") == "1"
		}
		// Off while the records' key can't be read, it would be on again at the restart, unless it's off as saved.
		if refused := config.heldRefusal(func(c *Config) {
			if query.Has("enabled") {
				c.HiringEnabled = enabled
			}
		}); refused != "" {
			d.mu.Unlock()
			writeStatus(w)(http.StatusConflict, refused)
			return
		}
		if query.Has("folder") {
			hireFolder = folder
		}
		if enabled && (query.Has("enabled") || query.Has("folder")) && canHireHere() &&
			!hasHireFolder(&Config{HireFolder: hireFolder, FloorRules: config.FloorRules}) {
			d.mu.Unlock()
			http.Error(w, hiringNeedsFolder, http.StatusBadRequest)
			return
		}
		if query.Has("enabled") {
			config.HiringEnabled = query.Get("enabled") == "1"
		}
		if query.Has("folder") {
			config.HireFolder = folder
		}
		if query.Has("agent") {
			config.HireAgent = query.Get("agent")
		}
		if query.Has("terminal") {
			config.HireTerminal = query.Get("terminal")
		}
		if query.Has("tmux") {
			config.HireInTmux = query.Get("tmux") == "1"
		}
		if query.Has("managedWindows") {
			config.HireManagedWindows = query.Get("managedWindows") == "1"
		}
		config.save()
		d.changed()
		d.mu.Unlock()
		// A folder typed while the Mac's folder panel is open closes that panel, as on Start here.
		if folder != "" {
			d.closeMacFolderPanel()
		}
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The system's own folder picker, which a web page can't open.
	case r.Method == http.MethodPost && path == "/setup/hiring/choose":
		if !hasFolderPicker() {
			http.Error(w, "There's no folder picker here: type the folder's path.", http.StatusNotFound)
			return
		}
		if err := d.chooseHireFolder(); err != nil {
			http.Error(w, "The folder picker didn't open.", http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// Start here's hires folder: the one set, or with none, one suggested; check= checks one as it's typed.
	case r.Method == http.MethodGet && path == "/setup/hire-folder":
		var asked *string
		if query.Has("check") {
			given := query.Get("check")
			asked = &given
		}
		d.mu.Lock()
		saved := config.HireFolder
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, hireFolderState(saved, asked, homeDir))

	// Keeps it, once checked; create=1 makes it first if it isn't there yet. A problem answers 400 with the same JSON, to show with its fix.
	case r.Method == http.MethodPost && path == "/setup/hire-folder":
		folder, refused := keepHireFolder(query.Get("folder"), query.Get("create") == "1", homeDir)
		if refused != nil {
			writeJSON(w, http.StatusBadRequest, hireFolderJSON(*refused, "", homeDir))
			return
		}
		d.mu.Lock()
		config.HireFolder = folder
		config.save()
		d.changed()
		d.mu.Unlock()
		// A folder typed on the page while the Mac's folder panel is open closes that panel: it's chosen now.
		d.closeMacFolderPanel()
		writeJSON(w, http.StatusOK, hireFolderState(folder, nil, homeDir))

	// The hire guard's groups and your own patterns: a tool may read them, only the page changes them (routes.go, guardstate.go).
	case r.Method == http.MethodGet && path == "/setup/guard":
		writeJSON(w, http.StatusOK, guardState(filepath.Join(supportDir, hireGuardFile), runtime.GOOS))

	case r.Method == http.MethodPost && path == "/setup/guard":
		body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		saveGuard(body, filepath.Join(supportDir, hireGuardFile), runtime.GOOS).write(w)

	// The roles as the page has them, all of them: checked as they're kept,
	// since their instructions go to agents.
	case r.Method == http.MethodPost && path == "/setup/roles":
		var roles []Role
		if json.NewDecoder(r.Body).Decode(&roles) != nil {
			http.Error(w, "Those aren't roles this app can use.", http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		// A role from before taken off or changed while the records' key can't be read would come back at the restart.
		if refused := config.heldRefusal(func(c *Config) { c.Roles = checkedRoles(syncedRoles(roles, c.Roles)) }); refused != "" {
			d.mu.Unlock()
			writeStatus(w)(http.StatusConflict, refused)
			return
		}
		config.Roles = checkedRoles(syncedRoles(roles, config.Roles))
		config.save()
		d.changed()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The cloud bots, each at a desk of its own: all of them, as a list, replaced at once.
	case r.Method == http.MethodGet && path == "/setup/bots":
		d.mu.Lock()
		bots := config.CloudBots
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"bots": botsResolved(d.macHost(), bots)})

	case r.Method == http.MethodPost && path == "/setup/bots":
		given, ok := cloudBotsSent(r.Body)
		if !ok {
			writeStatus(w)(http.StatusBadRequest, `Send the bots as a list: {"bots": [{"id": …, "name": …}]}.`)
			return
		}
		d.mu.Lock()
		// The mailbox is the page's to choose (POST /setup/bots/mailbox): what is sent here never sets or changes it.
		bots := keepMailboxes(checkedCloudBots(given), config.CloudBots)
		if d.mac.host != nil {
			// A bot set or changed here is yours: kept whatever the Grok Bot app says.
			bots = pinnedIfChanged(bots, config.CloudBots)
		}
		// A bot removed while the records' key can't be read would be back at the restart, its mailbox with it.
		if refused := config.heldRefusal(func(c *Config) { c.CloudBots = bots }); refused != "" {
			d.mu.Unlock()
			writeStatus(w)(http.StatusConflict, refused)
			return
		}
		config.CloudBots = bots
		config.save()
		d.cloud.configure(config.CloudBots)
		d.changed()
		bots = config.CloudBots
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"bots": botsResolved(d.macHost(), bots)})

	// A bot's mailbox folder, page only (routes.json).
	case r.Method == http.MethodPost && path == "/setup/bots/mailbox":
		rt.botMailboxChoose(w, r)

	// One bot pinned or not, or put on a floor, from setup's list; or the floor new bots go to.
	case r.Method == http.MethodPost && path == "/setup/bots/override":
		var given struct {
			ID     string `json:"id"`
			Pinned *bool  `json:"pinned"`
			// A floor that isn't a string changes nothing and isn't refused, as the Mac's does (the page sends a string).
			Floor    any  `json:"floor"`
			Hidden   bool `json:"hidden"`
			BotFloor *int `json:"botFloor"`
			// Under the Mac app: finding the Grok Bot app's bots on or off, and a bot hidden from there shown again.
			AutoDetect *bool  `json:"autoDetect"`
			Show       string `json:"show"`
		}
		h := d.macHost()
		mac := h != nil
		if json.NewDecoder(r.Body).Decode(&given) != nil || given.ID == "" && given.BotFloor == nil && !(mac && (given.AutoDetect != nil || given.Show != "")) {
			writeStatus(w)(http.StatusBadRequest, `Send {"id": …} with "pinned" or "floor", or {"botFloor": …}.`)
			return
		}
		// A bot hidden is kept out by its id in the Grok Bot app, or the app would give it back at the next look.
		var roster []grokRow
		read := false
		if mac && given.Hidden {
			roster, read, _ = hostBotsRoster(h)
		}
		d.mu.Lock()
		// Each change is made to a copy, then checked as a whole, so one refused keeps none (records_heldconfig.go).
		botFloor, autoDetect, hidden := config.BotFloor, config.BotsAutoDetect, slices.Clone(config.HiddenBots)
		if given.BotFloor != nil && *given.BotFloor >= 0 && *given.BotFloor < floorCount {
			botFloor = *given.BotFloor
		}
		if mac && given.AutoDetect != nil {
			autoDetect = given.AutoDetect
		}
		if mac && safeGrokBotID(given.Show) {
			hidden = slices.DeleteFunc(hidden, func(id string) bool { return strings.EqualFold(id, given.Show) })
		}
		bots := slices.Clone(config.CloudBots)
		found := given.ID == ""
		for i := range bots {
			if bots[i].ID != given.ID {
				continue
			}
			found = true
			if given.Pinned != nil {
				bots[i].Pinned = *given.Pinned
			}
			if floor, isText := given.Floor.(string); isText && slices.Contains(cloudFloors, floor) {
				bots[i].Floor = floor
			}
		}
		if given.Hidden {
			// Taken off; under the Mac app also kept out of the Grok Bot app's bots found. Elsewhere there's no app
			// to find it again in.
			if at := slices.IndexFunc(bots, func(b CloudBot) bool { return b.ID == given.ID }); mac && at >= 0 {
				if !read {
					roster = d.mac.roster
				}
				if app := bots[at].appID(roster); app != "" && !slices.ContainsFunc(hidden, func(id string) bool { return strings.EqualFold(id, app) }) {
					hidden = append(hidden, app)
				}
			}
			bots = slices.DeleteFunc(bots, func(b CloudBot) bool { return b.ID == given.ID })
		}
		if !found {
			d.mu.Unlock()
			writeStatus(w)(http.StatusNotFound, "That bot isn't there any more.")
			return
		}
		// A bot hidden, or finding them switched off, while the records' key can't be read would be back at the restart.
		if refused := config.heldRefusal(func(c *Config) {
			c.BotFloor, c.BotsAutoDetect, c.HiddenBots, c.CloudBots = botFloor, autoDetect, hidden, bots
		}); refused != "" {
			d.mu.Unlock()
			writeStatus(w)(http.StatusConflict, refused)
			return
		}
		config.BotFloor, config.BotsAutoDetect, config.HiddenBots, config.CloudBots = botFloor, autoDetect, hidden, bots
		config.save()
		d.cloud.configure(config.CloudBots)
		d.changed()
		d.mu.Unlock()
		// Under the Mac app, the Grok Bot app looked in again, as the switches may have changed what's found.
		d.rounds.run(func() { d.discoverBots(false) })
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The six floors' names and styles, all of them, replaced at once and checked as they're kept;
	// and the folders whose sessions sit on each, with "rules", which a setup page from before them leaves out.
	case r.Method == http.MethodPost && path == "/setup/floors":
		body := floorRulesBody(r.Body)
		floors, ok := floorsSent(bytes.NewReader(body))
		rules, haveRules := floorRulesSent(body)
		if !ok && !haveRules {
			writeStatus(w)(http.StatusBadRequest, `Send the floors as a list: {"floors": [{"name": …, "preset": …}]}.`)
			return
		}
		d.mu.Lock()
		if ok {
			config.Floors = floors
		}
		if haveRules {
			config.FloorRules = rules
		}
		config.save()
		d.changed()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// Whether the office asks before max effort: the phones are told, as it's theirs to ask.
	case r.Method == http.MethodPost && path == "/setup/maxconfirm":
		d.mu.Lock()
		config.MaxConfirm = query.Get("enabled") == "1"
		config.save()
		d.changed()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The office's window kept on top of other windows, where it has one:
	// the tray's Always on Top, and applied at once.
	case r.Method == http.MethodPost && path == "/setup/ontop":
		if !hasNativeWindow {
			http.Error(w, "The office opens in the browser here: there's no window to keep on top.", http.StatusNotFound)
			return
		}
		d.setAlwaysOnTop(query.Get("enabled") == "1")
		d.mu.Lock()
		d.changed()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The keys that show and hide the office from anywhere: the Mac app's (hostshell.go under it). Here there's
	// no such key, so they're checked and kept, for the page to show.
	case r.Method == http.MethodPost && path == "/setup/officekey":
		keys, refusal := officeKeyChoice(query.Get("keys"), nil)
		if refusal != "" {
			http.Error(w, refusal, http.StatusBadRequest)
			return
		}
		d.mu.Lock()
		config.OfficeKey = officeKeySaved(keys)
		config.save()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	case r.Method == http.MethodPost && path == "/setup/scroll":
		if d.refusedConfigWhileHeld(w, func(c *Config) { c.ScrollEnabled = query.Get("enabled") == "1" }) {
			return
		}
		d.mu.Lock()
		config.ScrollEnabled = query.Get("enabled") == "1"
		config.save()
		d.changed()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	case r.Method == http.MethodPost && path == "/setup/hooks":
		// Disconnected while the records' key can't be read, setup's repair would connect them again after the restart.
		if d.refusedConfigWhileHeld(w, func(c *Config) { c.HooksDisconnected = query.Get("remove") != "" }) {
			return
		}
		var err error
		notice := ""
		if query.Get("remove") == "" {
			notice, err = connectAgents(true)
		} else {
			err = disconnectAgents()
		}
		// A test copy refuses, as the Mac's does (409): the page shows it inline
		if errors.Is(err, errTestCopyAgents) {
			writeStatus(w)(http.StatusConflict, err.Error())
			return
		}
		if err != nil {
			said := err.Error()
			if notice != "" {
				// Connecting partly failed after turning voice on: the notice still reaches the page
				said += "\n\n" + notice
			}
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, said)
			return
		}
		d.setHooksDisconnected(query.Get("remove") != "")
		state := rt.setupStateFor(r.caller)
		if notice != "" {
			state["notice"] = notice
		}
		writeJSON(w, http.StatusOK, state)

	case r.Method == http.MethodPost && path == "/setup/login":
		setOpenAtLogin(query.Get("enabled") == "1")
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The owner's answer to a terminal's ask for a key (terminalask.go).
	case r.Method == http.MethodPost && path == "/setup/terminal/answer":
		rt.answerTerminalAsk(w, r)
	// Forget the General Manager Smolcorp remembers (gmremember.go; goOnlyRoutes: the page alone, its own window's).
	case r.Method == http.MethodPost && path == "/setup/gm/remembered/forget":
		rt.forgetRoute(w, r)

	// "I've seen it" for the warning that a link was used first (setuplink.go): Smolcorp's own Settings window alone,
	// never a page a link opened, which may be the very program that used it. Off a Mac the tray clears it.
	case r.Method == http.MethodPost && path == "/setup/used-first/seen":
		if d.macHost() == nil || !d.isWindowPage(r.Request) {
			writeStatus(w)(http.StatusForbidden, usedFirstClearElsewhere(d.macHost() != nil))
			return
		}
		d.clearUsedFirst()
		writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))

	// The self-test: Start here's checklist, and `smolcorp setup`'s.
	case r.Method == http.MethodGet && path == "/setup/selftest":
		writeJSON(w, http.StatusOK, selfTestReport(d.selfTest()))

	// One of its fixes, by name, and the checklist after it.
	case r.Method == http.MethodPost && path == "/setup/fix":
		// A tool (smolcorp setup) only repairs, and with auto=1: its repair leaves agents you disconnected.
		if !fixAllowed(r.caller, query.Get("fix"), query.Get("auto"), d.macHost() != nil) {
			writeStatus(w)(http.StatusForbidden, routeRefusal(r.Method, r.URL.Path))
			return
		}
		if query.Get("fix") == fixRepair && query.Get("auto") == "1" && d.hooksDisconnected() {
			writeStatus(w)(http.StatusConflict, errHooksDisconnected.Error())
			return
		}
		if status, message := d.fix(query.Get("fix")); status >= 400 {
			writeStatus(w)(status, message)
			return
		}
		writeJSON(w, http.StatusOK, selfTestReport(d.selfTest()))

	// The office, from the page: the tray's Show Office.
	case r.Method == http.MethodPost && path == "/setup/office":
		if err := d.openOffice(); err != nil {
			writeStatus(w)(http.StatusBadGateway, "The browser could not be started: "+err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)

	// The front desk: the app's version and features, and the manager switch (see manager.go).
	case r.Method == http.MethodGet && path == "/setup/gm/version":
		d.mu.Lock()
		enabled, underMac := config.ManagerEnabled, d.mac.host != nil
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, versionAnswer(Version, enabled, underMac))

	case r.Method == http.MethodPost && path == "/setup/gm/manager":
		// Routes table: the page only (routes.json lists the GM too, but no GM caller exists here yet).
		if r.caller != callerPage {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		enabled := query.Get("enabled")
		if enabled != "1" && enabled != "0" {
			writeStatus(w)(http.StatusBadRequest, "Say enabled=1 or enabled=0.")
			return
		}
		if d.refusedConfigWhileHeld(w, func(c *Config) { c.ManagerEnabled = enabled == "1" }) {
			return
		}
		d.mu.Lock()
		config.ManagerEnabled = enabled == "1"
		config.save()
		d.changed()
		d.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"managerEnabled": enabled == "1"})

	// Open in T3 Code (t3code.go): what's installed (again now, as its menu opens: fresh=1), and a hire's
	// folder opened there, by the hire's id: the folder comes from the registry, never from the request.
	// The page alone (routes.go).
	case r.Method == http.MethodGet && path == "/setup/t3code":
		if !d.t3On() {
			http.Error(w, t3Off, http.StatusNotFound)
			return
		}
		d.mu.Lock()
		on := t3CodeAllowed(d.config)
		d.mu.Unlock()
		status := t3StatusNow(query.Get("fresh") == "1", newT3Machine())
		answer := t3JSON(status)
		// Whether a hire may go into T3 Code (t3desk.go), or the one sentence saying why not.
		why := t3LaneRefusal(on, status)
		answer["lane"] = map[string]any{"ok": why == "", "why": why}
		// Whether Take over and Hand back may be used (the Go core's only, t3takeover.go), or why not.
		gate := t3TakeOverGate(on, status)
		answer["takeOver"] = map[string]any{"ok": gate == "", "why": gate, "tag": t3TakeOverTag}
		writeJSON(w, http.StatusOK, answer)
	case r.Method == http.MethodPost && path == "/setup/t3code/open":
		if !d.t3On() {
			http.Error(w, t3Off, http.StatusNotFound)
			return
		}
		id, _ := decodeJSON(r.Body)["id"].(string)
		var hire Hire
		found := false
		for _, h := range readRegistry(registryPath(), false).hires {
			if h.ID == id {
				hire, found = h, true
			}
		}
		openHireInT3(w, d.t3Latest(hire), found)
	// Take over in T3 Code and Hand back (EXPERIMENTAL, t3takeover.go), by the hire's id after the page's confirm:
	// everything else comes from the registry and the hire's own session, never from the request. The page alone.
	case r.Method == http.MethodPost && (path == "/setup/t3code/takeover" || path == "/setup/t3code/handback"):
		id, _ := decodeJSON(r.Body)["id"].(string)
		var status int
		var answer any
		if path == "/setup/t3code/takeover" {
			status, answer = d.takeOverIntoT3(id)
		} else {
			status, answer = d.handBackFromT3(id)
		}
		if text, ok := answer.(string); ok {
			writeStatus(w)(status, text)
			return
		}
		writeJSON(w, status, answer)
	// Let go of a hire in T3 Code (t3deskdeck.go), by its id after the page's confirm: its T3 project removed, its
	// worktree kept. The worktree comes from the registry, never from the request.
	case r.Method == http.MethodPost && path == "/setup/t3code/letgo":
		id, _ := decodeJSON(r.Body)["id"].(string)
		status, answer := d.letGoOfT3(id)
		if text, ok := answer.(string); ok {
			writeStatus(w)(status, text)
			return
		}
		writeJSON(w, status, answer)

	// What a first General Manager hire needs (gmpreflight.go), Start here's lines above its
	// Hire button. Outside /setup/gm/, which is closed while the manager is off, as on a first run.
	// An account that isn't there is said, as the hire would say it, rather than checked as the
	// default (DeckRouter.swift): 400, whatever the hire's own status for it.
	case r.Method == http.MethodGet && path == "/setup/hire/gm/preflight":
		account := query.Get("account")
		if strings.TrimSpace(account) != "" {
			d.mu.Lock()
			accounts := claudeAccountList(d.config.ClaudeProfiles)
			d.mu.Unlock()
			if status, why := claudeAccountRefusal(account, accounts); status != 0 {
				writeStatus(w)(http.StatusBadRequest, why)
				return
			}
		}
		writeJSON(w, http.StatusOK, d.gmPreflightOn(account))

	// Start here's Hire your General Manager: the GM role, in the folder for
	// your hires, its questions asked in its terminal. `account=` names the
	// Claude account and `worktree=1` gives it a worktree, as on the Mac.
	case r.Method == http.MethodPost && path == "/setup/hire/gm":
		// A conversation to keep (resume=<id>, DSGMRESUME §1.5 step 1): the owner's own page alone, whoever else the
		// route lets in, before anything else is asked. Named in any spelling the core would fold to resume ("Resume",
		// "reſume"), it is refused too, and the page's own is told to spell it so, never started fresh unasked
		// (RT126GMRES-INTR1 O4, as the sheet's body).
		resume := query.Get("resume")
		otherwise := slices.ContainsFunc(slices.Collect(maps.Keys(query)), func(key string) bool {
			return key != "resume" && foldedName(key) == foldedName("resume")
		})
		if (resume != "" || otherwise) && r.caller != callerPage {
			writeStatus(w)(http.StatusForbidden, resumeOwnersOnly)
			return
		}
		if otherwise {
			writeStatus(w)(http.StatusBadRequest, resumeSpelledOtherwise)
			return
		}
		// One GM per office: the GM's token never hires the gm role. Checked before anything is saved
		// (DeckRouter.swift: the same refusal before the hire).
		if status, text, refused := gmHireRefusal(gmRole, r.caller, readRegistry(registryPath(), false).gmIsHired()); refused {
			writeStatus(w)(status, text)
			return
		}
		// The rest is hireGMFromSetup's (the hire queue makes the same hire).
		writeStatus(w)(d.hireGMFromSetup(query.Get("account"), query.Get("worktree") == "1", resume, ""))

	// The conversations Start here's General Manager may keep, or with folder= those a hire from setup's sheet may keep
	// in that folder (conversations.go; goOnlyRoutes: the page alone, and where Smolcorp has its own Settings window,
	// that window alone): 200 and the list, or the words why none can be.
	// The count of those left out for their date, since when, and while that is ahead of now why, go in headers, so the
	// list keeps its shape; older=1 adds the Older group after it (FXGMRES-OLDER).
	case r.Method == http.MethodGet && path == "/setup/conversations":
		if status, answer := d.conversationsFor(query.Get("account"), query.Get("folder"), query.Get("older") == "1"); status == http.StatusOK {
			a := answer.(conversationsAnswer)
			w.Header().Set(conversationsOlderHeader, strconv.Itoa(a.older))
			w.Header().Set(conversationsSinceHeader, strconv.FormatInt(a.since.UnixMilli(), 10))
			if why := recordsAheadWhy(a.since, time.Now()); why != "" {
				w.Header().Set(conversationsAheadHeader, why)
			}
			writeJSON(w, status, a.list)
		} else {
			writeStatus(w)(status, answer.(string))
		}

	// routes.json: POST /setup/gm/hire is an action for gm and page (see gmhire.go).
	case r.Method == http.MethodPost && path == "/setup/gm/hire":
		d.gmHire(w, r)

	// "Bring back my General Manager" (gmbringback.go; goOnlyRoutes: the page alone): what Setup's row offers, and its
	// button.
	case r.Method == http.MethodGet && path == "/setup/gm/bring-back":
		writeJSON(w, http.StatusOK, d.gmBringBackOffer())
	case r.Method == http.MethodPost && path == "/setup/gm/bring-back":
		status, answer := 0, any(nil)
		if query.Get("stop") != "" {
			status, answer = d.stopBringBackNow() // its "Stop it now" (FXBRINGBACKWAIT R1 N3)
		} else {
			status, answer = d.bringBackGM(query.Get("id"))
		}
		if words, ok := answer.(string); ok {
			writeStatus(w)(status, words)
			return
		}
		writeJSON(w, status, answer)

	// "Make this my hired General Manager, keeping its conversation" (gmadopt.go; goOnlyRoutes: the page alone): what
	// Setup's manager row offers, and its button.
	case r.Method == http.MethodGet && path == "/setup/gm/adopt":
		writeJSON(w, http.StatusOK, d.gmAdoptOffer())
	case r.Method == http.MethodPost && path == "/setup/gm/adopt":
		status, answer := d.adoptByHandGM(query)
		if words, ok := answer.(string); ok {
			writeStatus(w)(status, words)
			return
		}
		writeJSON(w, status, answer)

	// A new project folder, made by the core in the GM's projects folder (gmproject.go; goOnlyRoutes: gm and page).
	case r.Method == http.MethodPost && path == "/setup/gm/project":
		d.gmProject(w, r)

	// Whether Claude, Codex and Gemini are signed in (signinstatus.go; goOnlyRoutes lists it: the page alone).
	case r.Method == http.MethodGet && path == "/setup/accounts/status":
		rt.accountsStatus(w, r)
	// Signing in to Claude, Codex or Gemini (signinrun.go; goOnlyRoutes lists them: the page alone).
	case path == "/setup/accounts/login" || strings.HasPrefix(path, "/setup/accounts/login/"):
		rt.accountsLogin(w, r)

	// A hire's git state, read only (gitstate.go; goOnlyRoutes lists it: gm, page and tool). A GET, so a GM's scope passes it.
	case r.Method == http.MethodGet && path == "/setup/gm/git":
		rt.gmGit(w, r)

	// A desk's preview address declared (preview.go; goOnlyRoutes lets in page, gm and hire).
	case r.Method == http.MethodPost && path == "/setup/preview":
		rt.setupPreview(w, r)

	// The front desk. routes.json: GET /setup/gm/team is read for gm, page and tool.
	case r.Method == http.MethodGet && path == "/setup/gm/team":
		rt.team(w)

	// Who waits for you, read only (routes.json: read for gm, page and tool). A prompt
	// is answered by the owner's tap alone: no method but GET is served here.
	case path == "/setup/gm/approvals":
		rt.approvals(w, r)

	// The owner's yes or no to an ask (grants.go): the page's cookie alone; the route table keeps every other caller
	// out and answer refuses them again.
	case r.Method == http.MethodPost && path == "/setup/grants/answer":
		d.answerGrant(w, actorOf(r.caller), query)

	// routes.json: POST /setup/gm/registry is an action for gm and page, never a
	// tool. The table has let in only those two by here; this keeps it so.
	case r.Method == http.MethodPost && path == "/setup/gm/registry":
		if r.caller != callerPage && r.caller != callerGM {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		hire, refused := editHire(registryPath(), body, d.deskSession)
		if refused != nil {
			writeStatus(w)(refused.status, refused.message)
			return
		}
		// A GM whose row the owner set to failed or fired loses its token, as a fired one does: its scope
		// follows the row (gmscope.go), so a working token with no open row would be unscoped (RX1d N1).
		if hire.Role == gmRole && !isOpen(hire) {
			d.clearFiredGMToken()
		}
		writeJSON(w, http.StatusOK, hire)

	// routes.json: POST /setup/gm/nickname is an action for gm and page, never a tool or a hire.
	case r.Method == http.MethodPost && path == "/setup/gm/nickname":
		if r.caller != callerPage && r.caller != callerGM {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		// The team as `gm team` reads it, for the hires there that keep their own nickname (keepTheirNicknames).
		live, hires := d.frontDeskLive(), readRegistry(registryPath(), false).hires
		rows := buildTeam(hires, live, 0, func(string) string { return "" })
		d.mu.Lock()
		var places []namePlace
		for _, s := range d.sessions.All() {
			places = append(places, namePlace{project: s.Project, folder: s.Folder})
		}
		layout := config.Layout
		layout.Room.Team = maps.Clone(layout.Room.Team)
		project, name, refused := setNickname(&layout, body, places, config.everyPin(), r.heldTo)
		if refused == nil {
			config.Layout = layout
			config.save()
			d.changed()
		}
		d.mu.Unlock()
		if refused != nil {
			writeStatus(w)(refused.status, refused.message)
			return
		}
		answer := map[string]string{"project": project, "nickname": name}
		if note := nicknameKeptNote(keepTheirNicknames(project, rows, hires, live), r.heldTo != nil); note != "" {
			answer["note"] = note
		}
		writeJSON(w, http.StatusOK, answer)

	// The sandbox's switch and each desk's tag (sandboxswitch.go): the page's alone (routes.json, AQ1).
	case (r.Method == http.MethodGet || r.Method == http.MethodPost) && path == "/setup/sandbox":
		rt.sandboxRoute(w, r)
	// Setup's Sandbox row (sandboxrow.go): AQ21's opt-in, "Restart in the sandbox" and an old git plant's "Remove",
	// the page's alone too.
	case r.Method == http.MethodPost && path == "/setup/sandbox/database":
		rt.sandboxDatabaseRoute(w, r)
	case r.Method == http.MethodPost && path == "/setup/sandbox/restart":
		rt.sandboxRestartRoute(w, r)
	case r.Method == http.MethodPost && path == "/setup/sandbox/gitplant":
		rt.sandboxGitPlantRoute(w, r)

	// Mail (routes.json): send is for gm, page and hire; the outbox is read by gm, page and tool, and a tool is not given the texts.
	case r.Method == http.MethodPost && path == "/setup/gm/send":
		rt.mailSend(w, r)

	// Fire and brief a hire found by its registry id (gmfire.go, gmbrief.go).
	case r.Method == http.MethodPost && path == "/setup/gm/fire":
		rt.gmFire(w, r)

	case r.Method == http.MethodPost && path == "/setup/gm/brief":
		rt.gmBrief(w, r)

	case r.Method == http.MethodGet && path == "/setup/gm/outbox":
		rt.mailOutboxList(w, r)

	// Who may write to whom (routes.json: gm and page).
	case r.Method == http.MethodPost && path == "/setup/gm/contacts":
		body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		pairs, refused := setContacts(registryPath(), body, rt.deck.shownNames(readRegistry(registryPath(), false).hires))
		if refused != nil {
			writeStatus(w)(refused.status, refused.message)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"contacts": pairs})

	// What the GM asks the app to watch: firings come to its inbox, the event log (watchers.go).
	// The table has let in only gm and page for the POSTs; the list is read for tool too.
	case r.Method == http.MethodGet && path == "/setup/gm/watches",
		r.Method == http.MethodPost && path == "/setup/gm/watch",
		(r.Method == http.MethodPost || r.Method == http.MethodDelete) && path == "/setup/gm/unwatch":
		rt.watchRoutes(w, r, path)

	// The Mac answers an unknown route under /setup with an empty 404.
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// profiles switches to, saves, renames, deletes or imports a profile, and
// answers with the setup state.
func (rt *router) profiles(w http.ResponseWriter, r *request) {
	d := rt.deck
	query := r.URL.Query()
	name := query.Get("name")
	// What a file's profile would be, without adding it.
	if query.Get("action") == "check" {
		data, _ := io.ReadAll(r.Body)
		profile, err := checkedProfile(data)
		// No room is said up front, not after the warning.
		d.mu.Lock()
		if len(d.config.Profiles) >= mostProfiles {
			err = errTooMany
		}
		d.mu.Unlock()
		if err != nil {
			writeStatus(w)(http.StatusBadRequest, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, profile)
		return
	}
	d.mu.Lock()
	var err error
	switch query.Get("action") {
	case "switch":
		err = d.config.SwitchProfile(name)
	case "save":
		err = d.config.SaveProfile(name)
	case "rename":
		err = d.config.RenameProfile(name, query.Get("to"))
	case "delete":
		d.config.DeleteProfile(name)
	case "import":
		data, _ := io.ReadAll(r.Body)
		err = d.config.ImportProfile(data)
	default:
		err = errors.New("Unknown action.")
	}
	if err == nil {
		d.changed()
	}
	d.mu.Unlock()
	if err != nil {
		writeStatus(w)(http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, rt.setupStateFor(r.caller))
}

// Version is the build's version, set by the command before it starts
// anything, and shown on the setup page.
var Version = "dev"

// setupState is the page's view, with the pairing code. It defaults to the page
// on purpose, for the app's own code and the tests: a request handler must pass
// its caller to setupStateFor, or a tool would be handed the code.
func (rt *router) setupState() map[string]any { return rt.setupStateFor(callerPage) }

// setupStateFor is the state a caller may see: a tool sees the pairing
// address and whether pairing is open, never the code.
func (rt *router) setupStateFor(who caller) map[string]any {
	d := rt.deck
	found := foundAgents()
	agentList := make([]map[string]any, len(found))
	for i, agent := range found {
		agentList[i] = map[string]any{"id": agent, "name": agent.Name(), "connected": isConnected(agent)}
	}
	connected := allConnected()
	openAtLogin := d.openAtLogin()
	registry := readRegistry(registryPath(), false)
	gmHired := registry.gmIsHired()
	// Under the Mac app, what only it can say of this Mac (hostsetup.go), and what Tailscale last said of it,
	// for the phone mic (hostphonemic.go).
	facts := d.macFactsNow()
	var tailnetFound tailnetAnswer
	if d.macHost() != nil {
		tailnetFound = d.tailnetNow()
	}
	// The API-key account for a hire: the Mac app's Keychain, or this computer's secret store (hireapikey.go).
	apiKey := d.apiKeyOffer()
	// The account folders are looked in without the lock: one that doesn't answer must not stop the deck.
	d.mu.Lock()
	savedAccounts := slices.Clone(d.config.ClaudeProfiles)
	d.mu.Unlock()
	claudeAccounts := claudeAccountsState(savedAccounts)

	d.mu.Lock()
	defer d.mu.Unlock()
	keys, _ := d.layout()
	keyOf := map[string]int{}
	for i, key := range keys {
		if key.session != nil {
			keyOf[key.session.ID] = i
		}
	}
	pairing := map[string]any{"address": phoneAddress(), "tailnet": phoneTailnet(), "open": false, "codeExpiresIn": 0}
	if code := d.access.ActiveCode(); code != "" {
		pairing["open"] = true
		pairing["codeExpiresIn"] = int(d.access.CodeExpiresIn().Seconds())
		if who == callerPage {
			pairing["code"] = code
		}
	}
	phones := make([]map[string]any, len(d.access.Phones.All))
	for i, phone := range d.access.Phones.All {
		before := !phone.Signs && phone.Name != windowDeviceName && phone.Name != windowDeviceNameBefore
		phones[i] = map[string]any{
			"id": phone.ID, "name": phone.Name,
			"pairedAt": phone.PairedAt.UnixMilli(), "lastSeen": phone.LastSeen.UnixMilli(),
			"connected": d.isConnected(phone.ID),
			// Paired before 1.25: its key crossed the Wi-Fi in clear, so it doesn't sign there (B1).
			// This app's own window on Windows never signs, and isn't a phone.
			"beforeSigning": before, "pairedAgain": before && d.access.Phones.PairedAgain(phone),
		}
	}
	// What Setup says of Smolcorp's records when their key failed its check (records.go), for the page alone, with
	// what its Reset's confirm asks, and a line for any record dropped at this start (RT126SK1R2 N1): "" otherwise.
	recordsSaid, recordsReset, recordsDropped := "", "", ""
	if who == callerPage {
		recordsSaid = recordsText(recordsState(), recordsStale())
		recordsReset = recordsResetConfirm(recordsState(), recordsStale())
		recordsDropped = strings.TrimSpace(recordsDroppedText() + " " + d.memory.asideText())
	}
	// Every key a project can be pinned to, even those the phone doesn't
	// show: with Auto, a pin there adds keys up to it; with a fixed number,
	// a pin left beyond them can still be undone.
	pins := make([]any, mostKeys)
	for i, pin := range d.config.Pins[:mostKeys] {
		if pin != nil {
			pins[i] = map[string]any{"folder": *pin, "name": lastPathComponent(*pin)}
		}
	}
	// The desks pinned above the ground floor, on 2F to 6F, as `pins` has the ground floor's: floor from 0, desk from 0.
	floorPins := []any{}
	for _, pin := range d.config.FloorPins {
		floorPins = append(floorPins, map[string]any{"floor": pin.Floor, "desk": pin.Desk, "folder": pin.Folder, "name": lastPathComponent(pin.Folder)})
	}
	sessions := []map[string]any{}
	// Setup's account list says when one of your sessions is on a Claude folder it hasn't confirmed (PLAINENV1).
	claudeAccounts["unconfirmedInUse"] = false
	for _, s := range d.sessions.All() {
		if s.unconfirmedFolder {
			claudeAccounts["unconfirmedInUse"] = true
		}
		var key any
		if index, ok := keyOf[s.ID]; ok {
			key = index
		}
		sessions = append(sessions, map[string]any{
			"id": s.ID, "folder": s.Project, "name": s.ProjectName(), "agentName": s.Agent.Name(),
			"state": s.State, "key": key,
			// What the setup page's outfit maker dresses them by: their agent, model and role
			"agent": s.Agent, "model": nilIfEmpty(s.Model), "role": roleID(d.roleOf(s)),
		})
	}
	_, tmuxHere := hireWays()
	state := map[string]any{
		"version": Version,
		// Which computer this is, so the page shows its own kind of folder path.
		"platform": runtime.GOOS,
		// Mail to a hire is beta on Windows, where it is typed through the launcher.
		"mailBeta": runtime.GOOS == "windows",
		// No accessibility step: nothing here needs that permission.
		"checklist": map[string]any{"hooks": connected, "scroll": d.config.ScrollEnabled, "openAtLogin": openAtLogin},
		"agents":    agentList,
		// Whether a General Manager is hired, whatever the manager switch says: Start here looks no further then.
		"gmHired": gmHired,
		// The Claude accounts besides ~/.claude, for the account pickers and the accounts step.
		"claudeAccounts": claudeAccounts,
		// The manager, as the Mac's setup state has it: under the Mac app with a GM started by hand and its
		// token file's path (gmbyhand.go), elsewhere with neither. Never the token.
		"manager": d.managerState(),
		// Where hires open: the terminals here that can open them, and tmux if it's there.
		"hiring": d.hireState(apiKey),
		// Whether a role hired now starts in its sandbox (on a Mac, with the switch on): the office then asks which
		// project first and tells the hire, so Setup's roles hints say its first reply asks only its own questions
		// (FXPICKEDPROJECT).
		"hiresSandboxed": d.hiresSandboxed(),
		// The roles, those that come with the app to go back to, and what a
		// role can be: its agent, whether that agent has an effort and takes a
		// first message, its badge, and how long each part can be.
		"roles": map[string]any{
			"roles": d.config.Roles, "shipped": shippedWithBriefs(), "agents": roleAgents(d.deskSandboxInForce()), "efforts": effortLevels, "badges": roleBadges,
			"limits": map[string]int{"name": roleNameLimit, "model": roleModelLimit, "instructions": roleInstructionsLimit,
				"questions": roleQuestionsMost, "question": roleQuestionLimit, "briefFile": roleBriefFileLimit,
				"briefFileName": roleBriefFileNameLimit, "answer": briefAnswerLimit},
		},
		"music":      map[string]any{"enabled": d.config.MusicEnabled},
		"maxConfirm": map[string]any{"enabled": d.config.MaxConfirm},
		// The first-run guide's arrows: shown until it's finished or skipped (see guide.js).
		"guide": map[string]any{"done": d.config.GuideDone},
		// The two plain choices (T796), and the T3 Code gate as T3 Code's own code reads it.
		"choices":       choicesState(d.config, tmuxHere, t3InstalledRecently),
		"t3CodeEnabled": t3CodeAllowed(d.config),
		// Without a window of its own, setup says why there's no switch; under the Mac app, its own window.
		"officeWindow": d.officeWindowState(),
		// The keys that show and hide it from anywhere: the Mac app's, kept here as set.
		"officeKey": officeKeyState(d.config.OfficeKey, nil, false),
		"summary":   d.summaryState(),
		"webhook": map[string]any{
			"enabled": d.config.Webhook.Enabled, "url": d.config.Webhook.URL, "secret": webhookSecretFor(who, d.config.Webhook.Secret),
			"outside": d.config.Webhook.Outside, "events": d.config.Webhook.Events, "last": d.lastDelivery(),
		},
		"pairing": pairing,
		// Typing over Wi-Fi: off for a new setup (SECWIFI).
		"wifiTyping": d.config.PhoneTextWiFi,
		"phones":     phones,
		"logo":       d.config.Logo,
		"pins":       pins,
		// Every floor above's pins, for the page to list and undo.
		"floorPins": floorPins,
		// How many keys the phone shows now.
		"phoneKeys": len(keys),
		"sessions":  sessions,
		"theme":     themeEditor(d.config),
		"layout":    d.config.Layout,
		// The building's floors, the ground floor first, and the styles a floor above it can have.
		"floors": checkedFloors(d.config.Floors),
		// The folders whose sessions sit on a floor of their own.
		"floorRules": checkedFloorRules(d.config.FloorRules),
		// The cloud bots, for setup's list, each pinned or not and on its floor; those at work with no room for
		// them; and the floor new bots go to. Nothing here looks in the Grok Bot app, the Mac's alone, so none are
		// found and none can be hidden from there.
		"cloudBots": map[string]any{"detects": false, "bots": cloudBotsForSetup(d.config.CloudBots), "hidden": []any{},
			"noRoom": d.botsWithNoDesk(), "botFloor": d.config.BotFloor},
		"presets": floorStyles(),
		// Saved looks, besides Default, the one the deck was last switched
		// to, and whether it has changed since.
		// A copy: the reply is written after the lock is let go.
		"profiles":      slices.Clone(d.config.Profiles),
		"activeProfile": d.config.ActiveProfile,
		"profileEdited": d.config.profileEdited(),
	}
	if recordsSaid != "" {
		state["records"], state["recordsReset"] = recordsSaid, recordsReset
	}
	if recordsDropped != "" {
		state["recordsDropped"] = recordsDropped
	}
	// A terminal's ask for a key, for the page alone: its folder and code, never its ticket (terminalask.go).
	if asks := d.asks.waiting(); asks != nil && who == callerPage {
		// A General Manager's login, while a hired one's row is open: its Allow stops that one (a new token), named on
		// the ask (DSGMRESUME §4, RT126GMRESUMED N9). Remember isn't offered where nothing can keep it, nor while a GM
		// is hired, as Allow would refuse it then (gmremember.go, RTRMBCORER1 O8).
		hired, cantKeep := gmOf(registry.hires), d.remember.cantKeep() != ""
		for _, ask := range asks {
			if ask["kind"] == askGM && hired.ID != "" {
				ask["stops"] = calledHire(hired)
			}
			if ask["kind"] == askGM && (cantKeep || hired.ID != "") {
				ask["rememberable"] = false
			}
		}
		state["terminalAsks"] = asks
	}
	// The General Manager Smolcorp remembers (gmremember.go): the page's alone, where Smolcorp has its own window.
	if remembered := d.remember.shown(); remembered != nil && who == callerPage && d.ownSettingsWindowHeld() {
		state["manager"].(map[string]any)["remembered"] = remembered
	}
	// Where Smolcorp has no Settings window of its own (Linux, a Windows without WebView2), no terminal is given a
	// key: Setup says why, in the owner's words (terminalask.go).
	if !d.ownSettingsWindowHeld() && who == callerPage {
		state["terminalAsksOff"] = terminalAskOffHere()
	}
	// A link used first (setuplink.go): on every page until the owner clears it in their own channel.
	if report := d.access.UsedFirstReport(); report != nil && who == callerPage {
		report["clearIn"] = map[bool]string{true: "window", false: "tray"}[d.mac.host != nil]
		state["usedFirst"] = report
	}
	// What to type to start an agent through the launcher. Not under the Mac app, even while it doesn't answer:
	// the page takes "launcher" for a Linux or Windows computer and words everything for one (its Keychain
	// becomes a secret store, a terminal hire a launcher one), and the Swift engine never sent it.
	if d.mac.host == nil {
		state["launcher"] = launchCommand()
	}
	d.addMacSetup(state, facts)
	// Phone microphone, and this Mac's tailnet address if Tailscale says it: the Mac's alone, as its setup has it.
	if d.mac.host != nil {
		state["phoneMic"] = d.phoneMicState(tailnetFound)
	}
	return state
}

// MARK: Helpers

// writeQR answers with a QR code of text.
func writeQR(w http.ResponseWriter, text string) {
	image, err := qr.Encode(text, qr.M)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	image.Scale = 8
	w.Header().Set("Content-Type", "image/png")
	_, _ = w.Write(image.PNG())
}

// serveFile serves a page no other page may show in a frame, where it could
// lay something over it and trick you into pressing a button.
func serveFile(w http.ResponseWriter, name string) {
	serveFramedBy(w, name, "DENY", "'none'")
}

// servePageWithIcon serves a page as serveFile does, with its Home Screen
// icon in it (see withIcon), and in other words with worded, if any. What it
// may show in a frame is frames, a CSP source list (pageFrames).
func servePageWithIcon(w http.ResponseWriter, name, icon string, worded func([]byte) []byte, frames string) {
	data, err := fs.ReadFile(agentdeck.Files, name)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if worded != nil {
		data = worded(data)
	}
	png, _ := fs.ReadFile(agentdeck.Files, icon)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'; frame-src "+frames)
	_, _ = w.Write(withIcon(data, png))
}

// previewFrames is where the office's own window may show a desk's app in a frame, for the TV: a preview is always
// http://localhost:<its port> (preview.go keeps a declared 127.0.0.1 as localhost). Never 127.0.0.1, where Setup
// and its cookie live alone (FXV1R1): a frame there would be Setup's own site.
const previewFrames = "http://localhost:*"

// pageFrames is what the office's page may show in a frame, decided as it's served, by who asked for it: the class
// that lets in the window's routes (accessWindow, as GET /desk/preview's) gets a desk's preview; a paired phone, the
// page alone (?deck, as Windows' window loads it) and the pairing page get no frame at all. The portable
// office's viewer isn't served here: its own CSP (viewer/vercel.json) has default-src 'none' and no frame-src.
func pageFrames(r *request, phoneID string) string {
	if accessWindow.lets(r, phoneID) {
		return previewFrames
	}
	return "'none'"
}

// withIcon puts the page's Home Screen icon in it, as a data: URL of the
// logo's 180 px PNG. iOS fetches a linked touch icon itself, outside the page
// and without its browser, and where that fetch fails the Home Screen shows a
// letter instead of the logo.
func withIcon(page, png []byte) []byte {
	if len(png) == 0 {
		return page
	}
	return bytes.Replace(page, []byte(`<link rel="apple-touch-icon" href="/icon.png">`),
		[]byte(`<link rel="apple-touch-icon" sizes="180x180" href="data:image/png;base64,`+base64.StdEncoding.EncodeToString(png)+`">`), 1)
}

// serveFramedBy serves a page with who may frame it, as X-Frame-Options and
// as the Content-Security-Policy's frame-ancestors. Such a page shows no frame
// itself: only the office window's page does (pageFrames).
func serveFramedBy(w http.ResponseWriter, name, frameOptions, frameAncestors string) {
	data, err := fs.ReadFile(agentdeck.Files, name)
	if err != nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	switch {
	case strings.HasSuffix(name, ".png"):
		w.Header().Set("Content-Type", "image/png")
	case strings.HasSuffix(name, ".js"):
		w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	// The phone page's manifest (PUSH2): a browser reads it only as this type.
	case strings.HasSuffix(name, ".webmanifest"):
		w.Header().Set("Content-Type", "application/manifest+json")
	case strings.HasSuffix(name, ".m4a"):
		w.Header().Set("Content-Type", "audio/mp4")
	case strings.HasSuffix(name, ".webm"):
		w.Header().Set("Content-Type", "audio/webm")
	default:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("X-Frame-Options", frameOptions)
		w.Header().Set("Content-Security-Policy", "frame-ancestors "+frameAncestors+"; frame-src 'none'")
	}
	_, _ = w.Write(data)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

// openHireWindow is "Open a window" on hire, from Setup's team list or the
// office's ⧉ window, as the Mac's Deck.openHireWindow: one window of the hires'
// terminal attached to the hire's own tmux session, recorded as this app's (on a
// Mac, through the app). 204, or 409 and why not.
func (d *Deck) openHireWindow(hire Hire) (int, string) {
	// A test copy opens no window of the owner's terminal app (RTCH N1).
	if why := testCopyKeepsAway(testCopyKeepsTerminal); why != "" {
		return http.StatusConflict, why
	}
	if hire.State == "fired" || hire.State == "failed" {
		return http.StatusConflict, "That hire isn't on the team."
	}
	if hire.TmuxSocket == "" {
		return http.StatusConflict, "This hire runs in a window of its own, not in tmux."
	}
	terminals, _ := hireWays()
	d.mu.Lock()
	terminal, hasTerminal := hireTerminal(d.config.HireTerminal, terminals)
	d.mu.Unlock()
	if !hasTerminal {
		return http.StatusConflict, "There's no terminal here to open a window in: tmux attach shows it."
	}
	if err := openHireViewer(hire, terminal); err != nil {
		return http.StatusConflict, "Its window didn't open: the hire may have ended."
	}
	return http.StatusNoContent, ""
}

// writeAnswer answers with a status and JSON, or, for text, as writeStatus.
func writeAnswer(w http.ResponseWriter) func(int, any) {
	return func(status int, answer any) {
		if text, isText := answer.(string); isText {
			writeStatus(w)(status, text)
			return
		}
		writeJSON(w, status, answer)
	}
}

// writeStatus answers with a status and, unless it's empty, a message the
// phone shows.
func writeStatus(w http.ResponseWriter) func(int, string) {
	return func(status int, message string) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(status)
		_, _ = io.WriteString(w, inMacWords(message))
	}
}

// macWords are the phone's sentences that name this computer, or say how the phone reaches it, as the Mac
// app's Swift engine says them (Deck.swift, DeckRouter.swift).
var macWords = map[string]string{
	pairCodeRefusal:     "That code isn't valid. Get a new one on your Mac.",
	heldWords:           "On hold while tests run on this Mac: typed, in order, when they end (in 15 minutes at most).",
	settingsElsewhere:   "Settings open on your Mac.",
	hireWindowElsewhere: "Hires' windows open on your Mac.",
	backgroundNeedsTmux: "Running hires in the background needs tmux, which isn't on this Mac.",
	t3Elsewhere:         "T3 Code opens on your Mac.",
	hiringOff:           "Hiring and firing are off. Turn them on in setup, on your Mac.",
	scrollingOff:        "Scrolling is off. Turn it on in setup, on your Mac.",
	buttonTypesNothing:  "This button types nothing yet. Set it up in setup, on your Mac.",
	hireFolderFirst:     "Choose a folder for new hires in setup, on your Mac.",
	musicOff:            "The jukebox can't play your music: turn it on in setup, on your Mac.",
	phoneTextOff:        "The phone mic is off. Turn it on in setup, on your Mac.",
	typingOverWiFiOff:   "Typing over Wi-Fi is off on this Mac: open the deck with its Tailscale link, or turn on Typing over Wi-Fi in Settings, under Paired phones.",
	peekTailnet:         "The input line shows only over Tailscale's HTTPS address.",
	choiceTailnet:       "The details show only over Tailscale's HTTPS address.",
}

// inMacWords is message as the Mac app says it, under the Mac app; elsewhere as it is.
func inMacWords(message string) string {
	if mac, ok := macWords[message]; ok && host != nil {
		return mac
	}
	return message
}

func decodeJSON(body io.Reader) map[string]any {
	value := map[string]any{}
	_ = json.NewDecoder(body).Decode(&value)
	return value
}

func stringValue(value any) string {
	text, _ := value.(string)
	return text
}

// nilIfEmpty is text, or nil for none, as JSON's null.
func nilIfEmpty(text string) any {
	if text == "" {
		return nil
	}
	return text
}

// roleID is the id of a role as the phone is told of it, or nil.
func roleID(role map[string]any) any {
	if role == nil {
		return nil
	}
	return role["id"]
}
