package desktop

import (
	"bufio"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"sync/atomic"
	"time"
)

// The office on a port of its own (FXCLISUPPORTR1). Smolcorp started with SMOLCORP_PORT=N and no test copy's folder
// (Linux and Windows: `smolcorp serve`, or the app) is the real office on N, with the folder its home gives it, as in
// 1.26.1. At its start it writes office-proof in that folder, only its owner's to read: the port it serves, and a
// secret made fresh at each start, which it keeps in memory. At its quit the secret goes, from memory and from the file,
// and the record stays, its port alone.
//
// Every office leaves a record so in its folder, live or not (RT126CLISUPPORTR2 N1′): the office on 7710 too, the Mac
// app's core included, its port alone, and never a secret, for it proves itself to nothing. A test copy never writes
// one. So a folder that holds a record is an office's, whichever home names it (clisupport.go), and never a test
// copy's: a record with no secret proves nothing, and a command aimed at another port with that folder sends nothing.
//
// A command aimed at N with no test copy's folder named finds that same folder by the same home. Before it reads a key
// there to send to N, or acts on the office there (quit), the office on N must prove it is the one that wrote the
// record: the folder's record names exactly N, and the listener on N answers a fresh challenge, 32 random bytes, with
// HMAC-SHA256 under the record's secret of the challenge, the port and the connection it came over (officeProofAnswer).
// Anything else on N (a program that took the port, an office of another folder, one restarted since with a new
// secret, one that quit) can't answer, so nothing is read or sent and the command says why.
//
// What the binding covers (RT126CLISUPPORTR1 O1, RT126CLISUPPORTR2 O1′). An answer binds the connection it was asked
// over by both its ends, as each side sees them: the office's own (the address the command dialed, 127.0.0.1:N) and
// the command's. On Windows a program of the same user can listen on 127.0.0.1:N beside the office (SO_REUSEADDR), and
// Windows may hand a shared port's connections to either listener. Over ::1:N, the office's end isn't the one the
// command dialed; over 127.0.0.1:N, a relay's own connection to the office has its own asker's end, never the
// command's: one connection's two ends are its alone. So an answer relayed from another connection proves nothing. And
// a key never goes over a connection that didn't answer itself: every connection that carries one of the folder's
// keys to N asks its own challenge first, over itself, and carries the key only once its answer fits (officeClient).
// So the listener beside the office that takes the key's connection, the challenge's having reached the office, gets
// nothing either.
//
// What it doesn't cover: whatever can read the record's secret can answer, so a program of the owner's outside every
// sandbox can pass as the office; it could read the keys themselves anyway. `smolcorp quit` sends no key: it signals
// the pid in the folder's record once the office proved it, over a connection of its own (quit.go). And the office's
// own port, 7710, takes no proof at all, as before. (Holding the office's listeners exclusively on Windows would keep
// the port its alone, but a quit office's connections in TIME_WAIT can then keep the next start from its port.)
//
// What the challenge gives away: the route answers only on the office's own listener, on this computer, and only an
// HMAC of a challenge the asker chose. That reveals nothing of the secret, and an answer is worth nothing later: a
// command never asks the same challenge twice, and an answer binds the port too. An answer heard on the way to the
// office proves nothing to a command but the one that asked. The route costs one HMAC, so it needs no limit of its own
// beyond the listener's (cappedListener).
//
// The office's own port (7710) takes none of this, as before; but a folder whose record names another port is that
// office's, live or quit, so a command with that folder sends nothing to 7710 either: two offices side by side, each
// in its own folder, never get each other's keys.

// officeProofName is the record, at the top of the support folder (internal/sandbox's supportFiles: denied to desks).
const officeProofName = "office-proof"

// officeProofPath is where the office on a port of its own answers a challenge.
const officeProofPath = "/office/proof"

// officeProofRecord is what office-proof holds: the port the office serves, and its secret, 64 hex digits, while it
// serves on a port of its own; no secret on 7710, nor once it quit.
type officeProofRecord struct {
	Port   int    `json:"port"`
	Secret string `json:"secret,omitempty"`
}

// officeProofSecret is this office's secret while it serves on a port of its own (recordOfficeProof), nil otherwise:
// then the route answers nothing.
var officeProofSecret atomic.Pointer[[]byte]

// officeProofFile is the record in the folder this process uses.
func officeProofFile() string { return filepath.Join(supportDir, officeProofName) }

// servesOnItsOwnPort says whether this run is the office on a port of its own: not the office's port, and its folder
// decided as the office's (clisupport.go), not a test copy's.
func servesOnItsOwnPort() bool {
	d := supportDecided.Load()
	return Port != portFromEnvironment("") && d != nil && !d.test && d.port == Port
}

// recordOfficeProof writes the record as an office starts: the app, the server, or the Mac app's core. held says it
// holds the folder's instance lock (the Mac app's core: the app holds it for it), so no other office runs in this
// folder, and the folder is this office's now: a record another left (one killed, RT126CLISUPPORTR1 O6, or one that
// quit) gives way to its own. Without the lock, a record naming another port is left as it is: another office may run
// here, and a command with this folder then sends this one nothing, in words. Every office writes one:
//   - the office on a port of its own: its port and a new secret, which it proves itself with (officeProofRoute);
//   - the office on its own port (7710): its port alone. A command with this folder aims at it again, and one aimed at
//     another port sends nothing;
//   - a test copy: none, ever (a Mac test copy's core, with no decision, is one too: its port isn't 7710).
//
// With no secret to be had, the office on a port of its own writes its port alone, which proves nothing.
//
// A record it can't write (a full disk, a folder it can't write in) stops the start, with the error's words
// (RT126CLISUPPORTR3 O1), when:
//   - it is the office on a port of its own: it proves itself to its commands with that record alone, so it could
//     serve nothing they send;
//   - or the folder holds no record at all, as at its first start of this build: a folder with none, named for another
//     port from another home, is taken as a test copy's, whose keys go there unproved (clisupport.go).
//
// Otherwise (the office on 7710, a record already there, which an atomic write leaves whole) it says so and goes on:
// the folder stays an office's.
func recordOfficeProof(held bool) error {
	d := supportDecided.Load()
	own := servesOnItsOwnPort()
	if d != nil && d.test || !own && Port != portFromEnvironment("") {
		return nil
	}
	if !held {
		if record, err := readOfficeProof(supportDir); !errors.Is(err, os.ErrNotExist) && (err != nil || record.Port != Port) {
			fmt.Fprintf(os.Stderr, "smolcorp: this folder holds another office's record, and this start doesn't hold its instance lock, so it was left "+
				"as it is: commands with this folder aimed at port %d will send nothing. %s\n", Port, takeFolderBackByHand(supportDir))
			return nil
		}
	}
	record := officeProofRecord{Port: Port}
	var secret []byte
	if own {
		secret = make([]byte, 32)
		if _, err := rand.Read(secret); err != nil {
			fmt.Fprintf(os.Stderr, "smolcorp: no secret for its office record (%v): commands aimed at port %d will send nothing\n", err, Port)
			secret = nil
		} else {
			record.Secret = hex.EncodeToString(secret)
		}
	}
	data, _ := json.Marshal(record)
	if err := writePrivate(officeProofFile(), append(data, '\n')); err != nil {
		switch {
		case own:
			return fmt.Errorf("couldn't write its office record in %s (%v), so it didn't start: the office on port %d proves itself to its "+
				"commands with that record alone. Make room in that folder, or let this account write in it, and start it again.", supportDir, err, Port)
		case !holdsOfficeProof(supportDir):
			return fmt.Errorf("couldn't write its office record in %s (%v), so it didn't start: a folder with no record, named for another "+
				"port by a command from another home, is taken as a test copy's, and its keys would go there unproved. Make room in that folder, "+
				"or let this account write in it, and start it again.", supportDir, err)
		}
		fmt.Fprintf(os.Stderr, "smolcorp: couldn't write its office record (%v), so the one already in this folder stays as it was: "+
			"if it names another port, commands with this folder aimed at port %d send nothing until a start writes this office's\n", err, Port)
		return nil
	}
	if secret != nil {
		officeProofSecret.Store(&secret)
	}
	return nil
}

// takeFolderBackByHand is what to do when a folder keeps another office's record because each start here goes on
// without the folder's instance lock (a home whose files can't be locked, RT126CLISUPPORTR3 O3): no start can take
// the folder back then, so the record goes by hand.
func takeFolderBackByHand(folder string) string {
	return fmt.Sprintf("If Smolcorp says it has no instance lock when it starts, remove %s from that folder (%s) by hand, with no Smolcorp running in it.",
		officeProofName, folder)
}

// forgetOfficeProof forgets the secret as the office on a port of its own quits, and, if the record is still this
// office's (another that took its place may have written its own), leaves it with its port alone: the folder stays an
// office's, and nothing can prove it is that office any more. Should that write fail, the record stays as it was, its
// secret forgotten here: still an office's folder.
func forgetOfficeProof() {
	secret := officeProofSecret.Swap(nil)
	if secret == nil {
		return
	}
	if record, err := readOfficeProof(supportDir); err == nil && hmac.Equal([]byte(record.Secret), []byte(hex.EncodeToString(*secret))) {
		data, _ := json.Marshal(officeProofRecord{Port: record.Port})
		_ = writePrivate(officeProofFile(), append(data, '\n'))
	}
}

// officeProofAnswer is the answer to challenge from the office on port whose secret is secret, asked over the
// connection whose ends are office (the office's own) and asker (connectionEnd's texts).
func officeProofAnswer(secret []byte, port int, office, asker string, challenge []byte) []byte {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte("smolcorp office proof\x00" + strconv.Itoa(port) + "\x00" + office + "\x00" + asker + "\x00"))
	mac.Write(challenge)
	return mac.Sum(nil)
}

// connectionEnd is a connection's end, an IP address and a port, as one text whoever reads it (an IPv4 address mapped
// into IPv6, as a listener on both gives it, as IPv4); "" for anything else.
func connectionEnd(address string) string {
	end, err := netip.ParseAddrPort(address)
	if err != nil {
		return ""
	}
	return netip.AddrPortFrom(end.Addr().Unmap(), end.Port()).String()
}

// officeProofRoute is POST /office/proof?challenge=<64 hex>: the answer, as 64 hex digits, from the office on a port of
// its own, on this computer only, for the connection it came over. 404 anywhere else, with no record, or with no ends
// to bind (a request no listener served); 400 for any other question, in words that say nothing of the secret.
func officeProofRoute(w http.ResponseWriter, r *request) {
	secret := officeProofSecret.Load()
	if !r.isLocal || r.Method != http.MethodPost || secret == nil {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	query := r.URL.Query()
	text := query.Get("challenge")
	challenge, err := hex.DecodeString(text)
	if len(query) != 1 || len(query["challenge"]) != 1 || err != nil || len(challenge) != 32 || hex.EncodeToString(challenge) != text {
		writeStatus(w)(http.StatusBadRequest, "A challenge is 64 lower-case hex digits, alone.")
		return
	}
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	office, asker := "", connectionEnd(r.RemoteAddr)
	if local != nil {
		office = connectionEnd(local.String())
	}
	if office == "" || asker == "" {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = io.WriteString(w, hex.EncodeToString(officeProofAnswer(*secret, Port, office, asker, challenge)))
}

// officeProofWait is how long a command waits for the office's answer: a variable, for the tests.
var officeProofWait = 2 * time.Second

// officeProofAddress is where a command asks the office on port: a variable, so a row can stand in for a port it
// mustn't bind (7720).
var officeProofAddress = func(port int) string { return fmt.Sprintf("http://127.0.0.1:%d", port) }

// readOfficeProof is folder's record: never through a link, and only a whole one, with a secret or none.
func readOfficeProof(folder string) (officeProofRecord, error) {
	var record officeProofRecord
	file := filepath.Join(folder, officeProofName)
	if err := keyFileRefusal(file); err != nil {
		return record, err
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return record, err
	}
	if json.Unmarshal(data, &record) != nil || record.Port < 1024 || record.Port > 65535 || len(record.Secret) != 64 && record.Secret != "" {
		return officeProofRecord{}, errors.New("the record is damaged")
	}
	if _, err := hex.DecodeString(record.Secret); err != nil {
		return officeProofRecord{}, errors.New("the record is damaged")
	}
	return record, nil
}

// officeProofRefusal is why nothing of the office's folder may be read for, sent to or done to the Smolcorp on port
// (not the office's own port), or nil once it proved it is the office that wrote folder's record: the record names
// port and holds a secret, and the listener there answered a fresh challenge with it, in time, over a connection of
// this check's own. What is then sent goes over connections that each prove it again (officeClient).
func officeProofRefusal(port int, folder string) error {
	refused := func(why string) error {
		words := fmt.Sprintf("port %d isn't the office's (%d), and %s, so nothing was read or sent: the office's keys go to another port only "+
			"once the Smolcorp there proves it is the office of this folder (%s). Start Smolcorp on port %d with this home, or set %s to a test copy's folder.",
			port, portFromEnvironment(""), why, folder, port, testSupportVariable)
		if !isSupportFolder(folder, foundFolder()) {
			// Named from another home (RT126CLISUPPORTR2 O3′): a folder that holds a record is an office's, a test copy's never.
			words += " This folder holds an office's record (" + officeProofName + "), so it is taken as that office's, never as a test copy's: " +
				"a test copy's folder is one no office ever ran in."
		}
		return errors.New(words)
	}
	record, err := readOfficeProof(folder)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return refused("this folder has no record of an office on it")
	case err != nil:
		return refused("this folder's record can't be read (" + err.Error() + ")")
	case record.Port != port:
		return keptOnAnotherPort{refused(fmt.Sprintf("this folder's record is of the office on port %d", record.Port)), record.Port}
	case record.Secret == "":
		return refused(fmt.Sprintf("the office on port %d that kept this folder quit (its record holds no secret, so nothing can prove it is that office)", port))
	}
	secret, _ := hex.DecodeString(record.Secret)
	target := officeProofTarget(port)
	conn, err := officeProofDial(context.Background(), target)
	if err != nil {
		// Nothing took the connection: no proof failed, nothing answers there (yet: an office that holds its lock and
		// wrote its record but isn't serving). Still a refusal to every caller, but one a second start says as no
		// answer, as on the office's own port (nothingListens, FXRAISEPROOFR1 N1).
		return nothingListens{refused("the Smolcorp there didn't answer the challenge in time")}
	}
	defer conn.Close()
	if _, err := proveConnection(conn, target, port, secret, false); err != nil {
		return refused(err.Error())
	}
	return nil
}

// nothingListens is officeProofRefusal's when nothing took its connection: not a proof that failed (it connected, and
// the answer was wrong or late), only no answer. officeKey gives it back as it is, never as a sendRefusal, so a second
// start says its plain line, as provingClient's own dial failure does (FXRAISEPROOFR1 N1).
type nothingListens struct{ error }

func (n nothingListens) Unwrap() error { return n.error }

// keptOnAnotherPort is a refusal because this folder's record names the office on another port (port): the Smolcorp
// that keeps this folder is that one. Its words are the refusal's; port is for a second start to name, in its own
// sentence, the office it may reach instead (FXRAISEPROOFR1 N2).
type keptOnAnotherPort struct {
	error
	port int
}

func (k keptOnAnotherPort) Unwrap() error { return k.error }

// officeProofDial reaches address (officeProofTarget's) for a command's proof: a variable, so a row can hand it a
// connection whose far end isn't the one dialed.
var officeProofDial = func(ctx context.Context, address string) (net.Conn, error) {
	return (&net.Dialer{Timeout: officeProofWait}).DialContext(ctx, "tcp", address)
}

// officeProofTarget is the address officeProofAddress gives for port, as a dialer takes it: 127.0.0.1:port outside the
// rows.
func officeProofTarget(port int) string {
	address, err := url.Parse(officeProofAddress(port))
	if err != nil {
		return ""
	}
	return address.Host
}

// The ways a proof fails, in a refusal's words.
var (
	errProofTooSlow   = errors.New("the Smolcorp there didn't answer the challenge in time")
	errProofNoAnswer  = errors.New("what listens there didn't prove it is that office")
	errProofChallenge = errors.New("no challenge could be made")
)

// proveConnection asks a fresh challenge over conn itself, dialed at address for the office on port, and gives conn
// back, to carry what follows, once the answer fits secret: an HMAC of the port, conn's two ends as this side sees
// them and the challenge (officeProofAnswer), within officeProofWait, the far end exactly the address dialed. A raw
// request on conn: no proxy, no redirect followed, nothing but a 200 with the answer alone. With keep, the office must
// also keep the connection open for what follows.
func proveConnection(conn net.Conn, address string, port int, secret []byte, keep bool) (net.Conn, error) {
	challenge := make([]byte, 32)
	if _, err := rand.Read(challenge); err != nil {
		return nil, errProofChallenge
	}
	office, asker := connectionEnd(conn.RemoteAddr().String()), connectionEnd(conn.LocalAddr().String())
	if office == "" || asker == "" || office != connectionEnd(address) {
		return nil, errProofNoAnswer
	}
	request, err := http.NewRequest(http.MethodPost, "http://"+address+officeProofPath+"?"+url.Values{"challenge": {hex.EncodeToString(challenge)}}.Encode(), nil)
	if err != nil {
		return nil, errProofNoAnswer
	}
	tooSlow := func(err error) error {
		if errors.Is(err, os.ErrDeadlineExceeded) {
			return errProofTooSlow
		}
		return errProofNoAnswer
	}
	_ = conn.SetDeadline(time.Now().Add(officeProofWait))
	if err := request.Write(conn); err != nil {
		return nil, tooSlow(err)
	}
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, request)
	if err != nil {
		return nil, tooSlow(err)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 129))
	response.Body.Close()
	if err != nil {
		return nil, tooSlow(err)
	}
	answer, bad := hex.DecodeString(string(body))
	if response.StatusCode != http.StatusOK || bad != nil || !hmac.Equal(answer, officeProofAnswer(secret, port, office, asker, challenge)) ||
		keep && response.Close {
		return nil, errProofNoAnswer
	}
	_ = conn.SetDeadline(time.Time{})
	return &provedConn{Conn: conn, reader: reader}, nil
}

// provedConn is a connection that proved its far end is the office, read through what read its answer.
type provedConn struct {
	net.Conn
	reader *bufio.Reader
}

func (c *provedConn) Read(b []byte) (int, error) { return c.reader.Read(b) }

// officeClient is the client a command sends this run's keys to port with (RT126CLISUPPORTR2 O1′): base itself, unless
// this run's folder is an office's decided for that port (not the office's own port, nor a test copy's: the folders
// officeKeyRefusal proves), and then provingClient's.
func officeClient(port int, base *http.Client) *http.Client {
	d := supportDecided.Load()
	if port == portFromEnvironment("") || d == nil || d.port != port || d.test {
		return base
	}
	return provingClient(port, officeFolder(), base)
}

// provingClient is base's timeout with a transport of its own, which reaches 127.0.0.1:port alone, never through a
// proxy, and gives a connection to carry a request only once that very connection proved that the Smolcorp at its far
// end is the office that wrote folder's record, as it is now (proveConnection): a co-listener that takes a connection
// gets nothing over it. A connection kept open between requests proved itself as it opened. Never redirected.
func provingClient(port int, folder string, base *http.Client) *http.Client {
	asked := fmt.Sprintf("127.0.0.1:%d", port)
	transport := &http.Transport{Proxy: nil, DialContext: func(ctx context.Context, network, address string) (net.Conn, error) {
		if network != "tcp" || address != asked {
			return nil, sendRefusal{fmt.Errorf("only %s is the office's, never %s", asked, address)}
		}
		record, err := readOfficeProof(folder)
		if err != nil || record.Port != port || record.Secret == "" {
			return nil, sendRefusal{fmt.Errorf("this folder's record names no office on port %d now", port)}
		}
		secret, _ := hex.DecodeString(record.Secret)
		target := officeProofTarget(port)
		conn, err := officeProofDial(ctx, target)
		if err != nil {
			return nil, err
		}
		proved, err := proveConnection(conn, target, port, secret, true)
		if err != nil {
			conn.Close()
			// What listens there didn't prove itself over this connection: a refusal, said as one (FXRAISEPROOF).
			return nil, sendRefusal{err}
		}
		return proved, nil
	}}
	return &http.Client{Timeout: base.Timeout, Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// officeOnAnotherPort is the port folder's record names, when it names one: then folder is that office's, live or quit
// (a record with no secret), whose keys never go to the office's own port. Only an office on 7710 that starts in it, its
// instance lock held, makes it 7710's again (recordOfficeProof).
func officeOnAnotherPort(folder string) (int, bool) {
	record, err := readOfficeProof(folder)
	return record.Port, err == nil && record.Port != portFromEnvironment("")
}

// supportKeyNames are the keys and secrets Smolcorp keeps at the top of its support folder (internal/sandbox's key
// rows, and the record's): a key read from a test copy's folder must be none of the office's.
var supportKeyNames = []string{"hook-key", "selftest-key", "setup-key", "hold-key", "window-key", "hook-header", "token", "gm-token",
	"gm-token-kept", "push-key-kept", "grants-key", "phones-seal", officeProofName}

// keyFileRefusal is why file can't be read as a key to send, or nil (RT126CLISUPPORT N1): never through a link, never
// anything but a file, and never one of the keys of the folders beside (keyFoldersBeside) by another name (a hard
// link), file itself aside. Only stats: no file is opened here, the office's above all.
func keyFileRefusal(file string, beside ...string) error {
	info, err := os.Lstat(file)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s isn't a file of its own (a link or something else), so it wasn't read", file)
	}
	for _, folder := range beside {
		for _, name := range supportKeyNames {
			other := filepath.Join(folder, name)
			if filepath.Clean(other) == filepath.Clean(file) {
				continue
			}
			if theirs, err := os.Stat(other); err == nil && os.SameFile(info, theirs) {
				return fmt.Errorf("%s is %s by another name, so it wasn't read: a key sent is a file of its own folder's", file, other)
			}
		}
	}
	return nil
}

// holdsOfficeProof says whether folder holds an office's record, or anything by its name: then it is an office's
// folder (supportFor), proved before any key of it is sent, and never a test copy's. Only a stat.
func holdsOfficeProof(folder string) bool {
	_, err := os.Lstat(filepath.Join(folder, officeProofName))
	return !errors.Is(err, os.ErrNotExist)
}
