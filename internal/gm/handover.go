package gm

import (
	"bufio"
	"errors"
	"net"
	"strconv"
	"strings"
	"time"
)

// The GM's token by handover (DSGMTOKENENV §3.2), on a Mac: no environment holds it, as any program of yours, and a
// hire in its sandbox, can read an environment there. A `smolcorp gm` or `smolcorp mcp` with no $SMOLCORP_GM_TOKEN asks
// the core for it on the core's desk-start socket, and the core answers only Smolcorp's own program running under the
// GM. The token stays in this process's memory, goes in its header as before, and is never printed.
//
// A desk's other keys come the same way (DSGMKEYSENV §3): a hire's send key (`hire`), a desk's hook key (`hook`) and,
// for a desk on the owner's API key, that key (`api`, for `smolcorp api-key-helper` alone). The core answers each only
// to Smolcorp's own program running under that very desk.
//
// The wire: one line `<kind> <port> <startID or empty>`, port being where this process will send the key (the core
// refuses any but its own), and one line back: the key, or why not, in words. An older core takes the line for a
// desk's start ticket and answers it with a JSON object: that is said as "update Smolcorp".

// startEnv is the GM's marker, its start's id (startID): set for the GM in place of the token. It is no key, and the
// core never trusts it: it walks the asker's parents whether or not one is given.
const startEnv = "SMOLCORP_GM_START"

// TokenFromCore asks the core serving port for the GM's token by handover, the GM's startID given (or ""). cmd/smolcorp
// puts it here on a Mac (KeyFromCore's `gm`), as this package can't import desktop. Unset, as on Linux and Windows, the
// token is the environment's alone.
var TokenFromCore func(port int, startID string) (string, error)

// CoreHolds is why conn, a connection made to 127.0.0.1 on Smolcorp's port, may not be the core's own, or nil when the
// core holds its server end: on a Mac a client holding a key the core handed over (the GM's token, a hire's send key,
// a desk's hook key) sends nothing on a connection it isn't sure of. While the core is down another program can listen
// on its port, and `smolcorp mcp` still holds its key (RTGMHANDR2 N2). kind is the key's (KindGM, KindHire or
// KindHook): a refusal ends in that caller's own next step, the GM's login for the GM alone (DeskNextStep). The API key
// goes to Claude Code, on the helper's standard output, not to a port: nothing to check. cmd/smolcorp puts desktop's
// check here on a Mac; unset, as on Linux and Windows, nothing is checked.
var CoreHolds func(conn net.Conn, kind string) error

// KeyFromCore asks the core serving port for a key of kind (KindHire, KindHook, KindAPI or KindGM) by handover, the
// desk's startID given (or ""). cmd/smolcorp puts it here on a Mac (AskCore, at the core's socket); desktop's hook and
// api-key-helper use it too. Unset, as on Linux and Windows, a desk's keys are its environment's alone.
var KeyFromCore func(port int, kind, startID string) (string, error)

// The kinds of key a handover asks for, as the line names them.
const (
	KindGM   = "gm"
	KindHire = "hire"
	KindHook = "hook"
	KindAPI  = "api"
)

// handoverWait is how long the core may take to answer: its checks read a few processes, and nobody is asked.
var handoverWait = 10 * time.Second

// hookHandoverWait is a hook's: a hook must never hold its agent up, and its whole send has hookTimeout (2 s).
var hookHandoverWait = time.Second

// handoverKind is what a kind's ask expects: the key's name in words, its longest length, and its wait.
type handoverKind struct {
	what    string
	longest int
	wait    func() time.Duration
}

// handoverKinds are the kinds this smolcorp asks for. A token, a send key and a hook key are 32 to 128 characters; an
// API key may be up to 512 (desktop's isHireKeyText).
var handoverKinds = map[string]handoverKind{
	KindGM:   {"the General Manager's token", 128, func() time.Duration { return handoverWait }},
	KindHire: {"this hire's send key", 128, func() time.Duration { return handoverWait }},
	KindHook: {"this desk's hook key", 128, func() time.Duration { return hookHandoverWait }},
	KindAPI:  {"this desk's API key", 512, func() time.Duration { return handoverWait }},
}

// Why a handover gave nothing, in this CLI's words: the GM's, and a desk's other keys' (handoverWords).
const (
	handoverNotRunning = "can't reach " + appName + " to get the General Manager's token: is it running?"
	handoverOldCore    = "this " + appName + " is older than this smolcorp and doesn't hand the General Manager its token the new way: update " + appName + ", then start your General Manager again."
	handoverNoAnswer   = appName + " didn't answer the ask for the General Manager's token. If this goes on, update " + appName + "."
	// Something answers on the port but nothing on the socket: a General Manager started by hand, after Smolcorp started
	// again, has no socket opened for it until it logs in again (RTGMHANDR3 O-I).
	handoverLogInAgain = appName + " answers on its port but not on its own socket, so it can't hand the General Manager its token. If " + appName + " started again since this General Manager logged in, log in again with smolcorp gm login."
)

// deskNextSteps are a desk's own next step when Smolcorp answers on its port but not on its desk-start socket, or the
// core ended while its connection was looked for: a desk's rules name the socket of the core it started under (in
// tmux's folder, under that core's pid, when the support folder's is too long), so a desk started before Smolcorp
// started again may reach the new core only from its next start, which also gets it new keys. But a core started
// again where its socket's path is short keeps the desks' roots and listens at once, so the desk's next try may just
// work: a hire and a hook are told to try again first (RTDESKKEYSR3 O3), and so is a desk on the API key, whose Claude
// Code runs its helper again at its next ask: a run that failed gave it no key to keep (RT1266R1 O-C). If that fails
// too, its hire is fired and hired again: nothing starts a desk on the API key again, as Setup offers it no Restart
// (RT1266R3 O2). Never the General Manager's "log in again" (handoverLogInAgain): a hire, a hook or the API key's
// helper can't log in as the General Manager.
var deskNextSteps = map[string]string{
	KindHire: "If " + appName + " started again since this hire started, try again; if it still can't reach " + appName + ", the hire's next start gets a new key.",
	KindHook: "If " + appName + " started again since this desk started, try again; if its hook still can't reach " + appName + ", its events are dropped until the desk's next start, which gets a new key.",
	KindAPI:  "If " + appName + " started again since this desk started, try again; if it still can't reach " + appName + ", fire this hire and hire it again.",
}

// DeskNextStep is a desk's own next step for kind (deskNextSteps), and any other desk's, in the same shape, try again
// first (RT1266R1 O-C): what desktop's check of the core's connection (CoreHolds) says to a hire and a hook.
func DeskNextStep(kind string) string {
	if step, ok := deskNextSteps[kind]; ok {
		return step
	}
	return "If " + appName + " started again since this desk started, try again; if it still can't reach " + appName + ", the desk's next start gets new keys."
}

// handoverSilent is why a handover gave nothing when Smolcorp answers on its port but not on its own socket: the GM
// logs in again (handoverLogInAgain, RTGMHANDR3 O-I), a desk's kind takes its own next step (DeskNextStep).
func handoverSilent(kind string) string {
	if kind == KindGM {
		return handoverLogInAgain
	}
	return appName + " answers on its port but not on its own socket, so it can't hand over " + handoverKinds[kind].what + ". " + DeskNextStep(kind)
}

// handoverWords are the three reasons above for kind.
func handoverWords(kind string) (notRunning, oldCore, noAnswer string) {
	if kind == KindGM {
		return handoverNotRunning, handoverOldCore, handoverNoAnswer
	}
	what := handoverKinds[kind].what
	return "can't reach " + appName + " to get " + what + ": is it running?",
		"this " + appName + " is older than this smolcorp and doesn't hand a desk its keys the new way: update " + appName + ".",
		appName + " didn't answer the ask for " + what + ". If this goes on, update " + appName + "."
}

// heldToken is what the core handed over, kept for this process's next clients: the GM's token (`smolcorp mcp` asks
// once at its start and again only on "not the token"), and a hire's send key (asked for at its first send).
type heldToken struct{ token, hire string }

// handOver asks the core for the token, keeps it in e.held when there is one, and returns it.
func (e Env) handOver() (string, error) {
	port, err := e.port()
	if err != nil {
		return "", &Error{Code: exitUsage, Msg: err.Error()}
	}
	token, err := TokenFromCore(port, validMarker(e.Getenv(startEnv)))
	if err != nil {
		return "", &Error{Code: exitApp, Msg: err.Error()}
	}
	if token, err = validToken(token); err != nil {
		return "", err
	}
	if e.held != nil {
		e.held.token = token
	}
	return token, nil
}

// handOverHire asks the core for this hire's send key (KindHire), keeps it in e.held when there is one, and returns
// it.
func (e Env) handOverHire() (string, error) {
	port, err := e.port()
	if err != nil {
		return "", &Error{Code: exitUsage, Msg: err.Error()}
	}
	key, err := KeyFromCore(port, KindHire, validMarker(e.Getenv(hireStartEnv)))
	if err != nil {
		return "", &Error{Code: exitApp, Msg: err.Error()}
	}
	if key, err = validKey(key); err != nil {
		return "", err
	}
	if e.held != nil {
		e.held.hire = key
	}
	return key, nil
}

// validMarker is a startID as it may go on the wire and in an environment: 1 to 128 characters a header could carry.
// Anything else is "", and the core walks the asker's parents without it.
func validMarker(s string) string {
	s = strings.TrimSpace(s)
	if len(s) > 128 {
		return ""
	}
	for _, r := range s {
		if r < 0x21 || r > 0x7e {
			return ""
		}
	}
	return s
}

// AskCoreAt asks the core listening at socket for the GM's token, to be sent to port, startID given (or ""): the token,
// or why not. It never waits longer than handoverWait.
func AskCoreAt(socket string, port int, startID string) (string, error) {
	return AskCore(socket, KindGM, port, startID)
}

// AskCore asks the core listening at socket for a key of kind, to be sent to port, startID given (or ""): the key, or
// why not. It never waits longer than the kind's wait.
func AskCore(socket, kind string, port int, startID string) (string, error) {
	k, ok := handoverKinds[kind]
	if !ok {
		return "", errors.New("this kind of key isn't handed out: " + truncate(oneLine(kind), 40))
	}
	return askCoreFor(socket, kind, port, startID, k.longest, k.wait())
}

// askCoreFor is AskCore with the kind's longest key and its wait.
func askCoreFor(socket, kind string, port int, startID string, longest int, wait time.Duration) (string, error) {
	notRunning, oldCore, noAnswer := handoverWords(kind)
	if socket == "" {
		return "", errors.New(notRunning)
	}
	conn, err := net.DialTimeout("unix", socket, min(5*time.Second, wait))
	if err != nil {
		if portAnswers(port) {
			return "", errors.New(handoverSilent(kind))
		}
		return "", errors.New(notRunning)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(wait))
	if _, err := conn.Write([]byte(kind + " " + strconv.Itoa(port) + " " + validMarker(startID) + "\n")); err != nil {
		return "", errors.New(noAnswer)
	}
	line, err := bufio.NewReaderSize(conn, 4096).ReadSlice('\n')
	answer := strings.TrimRight(string(line), "\r\n")
	switch {
	case strings.HasPrefix(answer, "{"):
		// An older core's answer to a start ticket it doesn't know, whole or cut off.
		return "", errors.New(oldCore)
	case err != nil || strings.TrimSpace(answer) == "":
		return "", errors.New(noAnswer)
	case looksLikeKey(answer, longest):
		return answer, nil
	case !strings.ContainsAny(answer, " \t"):
		// No space, so no reason (every refusal has one): a key's shape of the wrong length, perhaps a short key, and
		// never said, whatever its length (RTDESKKEYS O1).
		return "", errors.New(appName + " didn't give this smolcorp " + handoverKinds[kind].what + ": its answer isn't one.")
	}
	// Its words without the core's own "no: ", which says only that this is a refusal.
	return "", errors.New(appName + " didn't give this smolcorp " + handoverKinds[kind].what + ": " + truncate(oneLine(strings.TrimPrefix(answer, "no: ")), 300))
}

// portAnswers is whether something takes a connection on 127.0.0.1 at port. Nothing is sent on it.
func portAnswers(port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), time.Second)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

// KeyShortest is the fewest characters a handed key may have: a token is 43, a desk's keys and an API key longer.
// desktop's core hands no API key shorter (deskAPIKey).
const KeyShortest = 32

// looksLikeKey is whether an answer is a key, not a reason: KeyShortest to longest characters a header could carry,
// so no space. (A token is 43; an API key, up to 512.)
func looksLikeKey(s string, longest int) bool {
	if len(s) < KeyShortest || len(s) > longest {
		return false
	}
	for _, r := range s {
		if r < 0x21 || r > 0x7e {
			return false
		}
	}
	return true
}
