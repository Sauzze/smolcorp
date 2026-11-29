package desktop

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

// FXRAISEPROOF: a second start whose raise isn't sent, because this run may not send to the Smolcorp on its port, says
// why with a non-zero exit, never the plain "already running" line; and whatever it is aimed at, it reaches that port
// alone, never the office's own (7710).

// dialsOnly lets the second start reach 127.0.0.1:port alone, by the raise's transport and the proof's dial, and
// records every address either was asked for. Any other address, 7710 above all, is refused here, before a socket
// is opened: nothing of the row reaches whatever listens there.
func dialsOnly(t *testing.T, port int) func() []string {
	t.Helper()
	if port == portFromEnvironment("") {
		t.Fatalf("a row never lets the second start reach the office's own port %d", port)
	}
	allowed := fmt.Sprintf("127.0.0.1:%d", port)
	var mu sync.Mutex
	var dialed []string
	dial := func(ctx context.Context, network, address string) (net.Conn, error) {
		mu.Lock()
		dialed = append(dialed, address)
		mu.Unlock()
		if network != "tcp" || address != allowed {
			return nil, fmt.Errorf("the row lets nothing reach %s", address)
		}
		return (&net.Dialer{Timeout: officeProofWait}).DialContext(ctx, network, address)
	}
	savedTransport, savedDial := raiseTransport, officeProofDial
	t.Cleanup(func() { raiseTransport, officeProofDial = savedTransport, savedDial })
	raiseTransport = &http.Transport{Proxy: nil, DialContext: dial}
	officeProofDial = func(ctx context.Context, address string) (net.Conn, error) { return dial(ctx, "tcp", address) }
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), dialed...)
	}
}

// handOverSaid runs the second start's hand-over on Port as `smolcorp` run again does: what it printed, and its exit.
func handOverSaid(t *testing.T) (string, int) {
	t.Helper()
	savedStderr := os.Stderr
	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stderr = write
	code := handOverToRunning(true)
	os.Stderr = savedStderr
	write.Close()
	out, _ := io.ReadAll(read)
	return string(out), code
}

// provesOnce is a Smolcorp stand-in on a port of its own that answers the first challenge with secret and no other,
// and counts the keys it was sent and the challenges it was asked.
func provesOnce(t *testing.T, secret []byte) (port int, sent, asked *atomic.Int32) {
	t.Helper()
	sent, asked = &atomic.Int32{}, &atomic.Int32{}
	var own atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(hookKeyHeader) != "" {
			sent.Add(1)
		}
		challenge, err := hex.DecodeString(r.URL.Query().Get("challenge"))
		if r.URL.Path == officeProofPath && err == nil && asked.Add(1) == 1 {
			fmt.Fprint(w, answerOver(secret, int(own.Load()), r, challenge))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	port, _ = strconv.Atoi(server.URL[strings.LastIndex(server.URL, ":")+1:])
	own.Store(int32(port))
	return port, sent, asked
}

// Every way the second start may not send to its port is said, with why and exit 1: the run's folder not decided for
// that port, no record, a record whose office quit, a listener that doesn't prove it, a record or a key that is a
// link, a listener that proved itself once and not over the raise's own connection; on the office's own port, a test
// copy's folder. The stand-in on the port gets no key, and nothing but that port is reached: never 7710. (A record of
// another port names that port instead: TestASecondStartBesideTheOfficeOnAnotherPortNamesThatPort.)
func TestASecondStartThatMaySendNothingSaysWhy(t *testing.T) {
	type setup struct {
		port  int        // where the second start is aimed
		stand func() int // the keys the stand-in got
		why   []string
		dials func([]string) bool // what it may have reached: nil, nothing at all
	}
	onlyThere := func(port int) func([]string) bool {
		return func(dialed []string) bool {
			for _, address := range dialed {
				if address != fmt.Sprintf("127.0.0.1:%d", port) {
					return false
				}
			}
			return true
		}
	}
	nothingSent := func() int { return 0 }
	cases := map[string]func(t *testing.T, office string) setup{
		"the run's folder isn't decided for the port": func(t *testing.T, office string) setup {
			stand := newOfficeStandInFor(t, nil)
			supportDecided.Store(nil)
			return setup{port: stand.port, stand: func() int { return len(stand.take()) },
				why: []string{"this run's folder wasn't decided for it, so no key was read or sent"}}
		},
		"no record": func(t *testing.T, office string) setup {
			stand := newOfficeStandInFor(t, nil)
			supportDecided.Store(&supportDecision{port: stand.port, found: office, dir: office})
			return setup{port: stand.port, stand: func() int { return len(stand.take()) },
				why: []string{"this folder has no record of an office on it"}}
		},
		"a record whose office quit": func(t *testing.T, office string) setup {
			stand := newOfficeStandInFor(t, randomSecret(t))
			data, _ := json.Marshal(officeProofRecord{Port: stand.port})
			writeFile(t, filepath.Join(office, officeProofName), string(data)+"\n")
			supportDecided.Store(&supportDecision{port: stand.port, found: office, dir: office})
			return setup{port: stand.port, stand: func() int { return len(stand.take()) },
				why: []string{fmt.Sprintf("the office on port %d that kept this folder quit", stand.port)}}
		},
		"a listener that doesn't prove it": func(t *testing.T, office string) setup {
			stand := newOfficeStandInFor(t, nil)
			writeRecord(t, office, stand.port, randomSecret(t))
			supportDecided.Store(&supportDecision{port: stand.port, found: office, dir: office})
			return setup{port: stand.port, stand: func() int { return len(stand.take()) }, dials: onlyThere(stand.port),
				why: []string{errProofNoAnswer.Error()}}
		},
		"a listener with another secret": func(t *testing.T, office string) setup {
			stand := newOfficeStandInFor(t, randomSecret(t))
			writeRecord(t, office, stand.port, randomSecret(t))
			supportDecided.Store(&supportDecision{port: stand.port, found: office, dir: office})
			return setup{port: stand.port, stand: func() int { return len(stand.take()) }, dials: onlyThere(stand.port),
				why: []string{errProofNoAnswer.Error()}}
		},
		"a record that is a link": func(t *testing.T, office string) setup {
			stand := newOfficeStandInFor(t, nil)
			elsewhere := t.TempDir()
			writeRecord(t, elsewhere, stand.port, randomSecret(t))
			if err := os.Symlink(filepath.Join(elsewhere, officeProofName), filepath.Join(office, officeProofName)); err != nil {
				t.Skip("no links here:", err)
			}
			supportDecided.Store(&supportDecision{port: stand.port, found: office, dir: office})
			return setup{port: stand.port, stand: func() int { return len(stand.take()) },
				why: []string{"this folder's record can't be read (", "isn't a file of its own"}}
		},
		"a key that is a link": func(t *testing.T, office string) setup {
			secret := randomSecret(t)
			stand := newOfficeStandInFor(t, secret)
			writeRecord(t, office, stand.port, secret)
			elsewhere := filepath.Join(t.TempDir(), "a-key")
			writeFile(t, elsewhere, "linked-key-fake\n")
			if err := os.Remove(hookKeyFile); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(elsewhere, hookKeyFile); err != nil {
				t.Skip("no links here:", err)
			}
			supportDecided.Store(&supportDecision{port: stand.port, found: office, dir: office})
			return setup{port: stand.port, stand: func() int { return len(stand.take()) }, dials: onlyThere(stand.port),
				why: []string{hookKeyFile + " isn't a file of its own"}}
		},
		"proved once, not over the raise's own connection": func(t *testing.T, office string) setup {
			secret := randomSecret(t)
			port, sent, asked := provesOnce(t, secret)
			writeRecord(t, office, port, secret)
			supportDecided.Store(&supportDecision{port: port, found: office, dir: office})
			return setup{port: port, dials: onlyThere(port), why: []string{errProofNoAnswer.Error()},
				stand: func() int {
					if asked.Load() != 2 {
						t.Errorf("the stand-in was asked %d challenges, want 2 (the check's, then the raise's connection's)", asked.Load())
					}
					return int(sent.Load())
				}}
		},
		"on the office's own port, a test copy's folder": func(t *testing.T, office string) setup {
			supportDecided.Store(&supportDecision{port: portFromEnvironment(""), test: true, found: t.TempDir(), dir: office})
			return setup{port: portFromEnvironment(""), stand: nothingSent,
				why: []string{"this run's folder is a test copy's, and its key never goes to the office's port"}}
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			isolate(t)
			office := supportDir
			keepOfficeProof(t)
			writeFile(t, hookKeyFile, "office-key-fake\n")
			guard := newOfficeStandInFor(t, nil) // the dial guard's allowed port, for the cases aimed at 7710
			s := build(t, office)
			allowed := s.port
			if s.port == portFromEnvironment("") {
				allowed = guard.port
			}
			dialed := dialsOnly(t, allowed)
			onPort(t, s.port)
			out, code := handOverSaid(t)
			opening := fmt.Sprintf("Smolcorp is already running, but this copy sent nothing to the Smolcorp on port %d, so it didn't ask it to show the office: ", s.port)
			if code != 1 || !strings.HasPrefix(out, opening) || strings.Contains(out, instanceRunning) || !strings.HasSuffix(out, "."+stopHint+"\n") {
				t.Errorf("printed %q (exit %d), want %q… why… (exit 1)", out, code, opening)
			}
			for _, why := range s.why {
				if !strings.Contains(out, why) {
					t.Errorf("printed %q, which doesn't say %q", out, why)
				}
			}
			if got := s.stand(); got != 0 || len(guard.take()) != 0 {
				t.Errorf("a key went out: %d to the stand-in", got)
			}
			switch reached := dialed(); {
			case s.dials == nil && len(reached) != 0, s.dials != nil && !s.dials(reached):
				t.Errorf("the second start reached %q", reached)
			}
			for _, address := range dialed() {
				if strings.HasSuffix(address, ":"+strconv.Itoa(portFromEnvironment(""))) {
					t.Errorf("the second start reached the office's own port: %q", address)
				}
			}
		})
	}
}

// What isn't a refusal keeps its words: with no key on disk the second start has nothing to ask with, as before,
// on a test copy's port and on the office's own, and says the plain line with exit 0, having reached nothing.
func TestASecondStartWithNoKeyStillSaysThePlainLine(t *testing.T) {
	for _, own := range []bool{false, true} {
		t.Run(map[bool]string{false: "a test copy's port", true: "the office's own port"}[own], func(t *testing.T) {
			isolate(t)
			office := supportDir
			keepOfficeProof(t)
			stand := newOfficeStandInFor(t, nil)
			dialed := dialsOnly(t, stand.port)
			port := stand.port
			if own {
				port = portFromEnvironment("")
				supportDecided.Store(&supportDecision{port: port, found: office, dir: office})
			} else {
				asTestCopyFolder(t, port)
			}
			onPort(t, port)
			out, code := handOverSaid(t)
			if want := instanceRunning + stopHint + "\n"; out != want || code != 0 {
				t.Errorf("printed %q (exit %d), want %q (exit 0)", out, code, want)
			}
			if reached := dialed(); len(reached) != 0 || len(stand.take()) != 0 {
				t.Errorf("the second start reached %q", reached)
			}
		})
	}
}

// The office on a port of its own that proves itself gets the raise, over that port alone: the deck under test,
// started as `smolcorp serve` with SMOLCORP_PORT is (secondCopy), shows its office, and the second start reached only
// 127.0.0.1 on that port, never 7710.
func TestASecondStartReachesOnlyTheOfficeItIsAimedAt(t *testing.T) {
	d := newTestDeck(t)
	shown := 0
	saved := showOffice
	showOffice = func(*Deck) error { shown++; return nil }
	t.Cleanup(func() { showOffice = saved })
	server := httptest.NewServer(&router{deck: d})
	t.Cleanup(server.Close)
	port, _ := strconv.Atoi(server.URL[strings.LastIndex(server.URL, ":")+1:])
	dialed := dialsOnly(t, port)
	onPort(t, port)
	asOfficeOnItsOwnPort(t)
	writeFile(t, hookKeyFile, d.access.HookKey+"\n")
	out, code := handOverSaid(t)
	if want := instanceRaised + stopHint + "\n"; out != want || code != 0 || shown != 1 {
		t.Errorf("printed %q (exit %d, shown %d), want %q (exit 0, shown once)", out, code, shown, want)
	}
	reached := dialed()
	if len(reached) == 0 {
		t.Error("the second start reached nothing")
	}
	for _, address := range reached {
		if address != fmt.Sprintf("127.0.0.1:%d", port) {
			t.Errorf("the second start reached %q, not only the office on %d", address, port)
		}
	}
}

// FXRAISEPROOFR1 N1 (the reviewer's probe, made a row): the office on a port of its own that holds its lock and wrote
// its record ({N, secret}), but doesn't listen yet, is no answer, as on the office's own port: the plain line, exit 0,
// never "didn't answer the challenge in time" with exit 1. Only 127.0.0.1:N was reached, and no key was read. To every
// other caller it is still a refusal: nothing of the folder goes there.
func TestASecondStartToAnOfficeNotListeningYetSaysThePlainLine(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	reads := seeKeyReads(t)
	writeFile(t, hookKeyFile, "office-key-fake\n")
	port := freePort(t) // the first start's port: nothing listens there yet
	dialed := dialsOnly(t, port)
	onPort(t, port)
	writeRecord(t, supportDir, port, randomSecret(t))
	supportDecided.Store(&supportDecision{port: port, found: supportDir, dir: supportDir})
	out, code := handOverSaid(t)
	if want := instanceRunning + stopHint + "\n"; out != want || code != 0 {
		t.Errorf("printed %q (exit %d), want %q (exit 0)", out, code, want)
	}
	if strings.Contains(out, "challenge") || strings.Contains(out, "sent nothing") {
		t.Errorf("printed %q: nothing failed a proof, nothing listens yet", out)
	}
	if reached := dialed(); len(reached) == 0 || len(*reads) != 0 {
		t.Errorf("reached %q and read %q: want the office's port tried, and no key read", reached, *reads)
	}
	for _, address := range dialed() {
		if address != fmt.Sprintf("127.0.0.1:%d", port) {
			t.Errorf("the second start reached %q, not only port %d", address, port)
		}
	}
	if err := officeKeyRefusal(port); err == nil {
		t.Error("nothing listening was taken for a proof: the folder's keys may go there")
	}
}

// FXRAISEPROOFR1 N2 (the reviewer's probe, made a row): beside the office that keeps this folder on another port Q
// (its record says Q), a second start aimed at port N says where that office is: "the Smolcorp that keeps this folder
// is the one on port Q", how to reach it (its icon, SMOLCORP_PORT=Q), exit 1. Never "sent nothing to the Smolcorp on
// port N" (none is there) nor "Start Smolcorp on port N with this home" (that start would say this again). Nothing is
// dialed, no key is read, the stand-ins get nothing: never 7710.
func TestASecondStartBesideTheOfficeOnAnotherPortNamesThatPort(t *testing.T) {
	officePort := portFromEnvironment("")
	cases := map[string]func(t *testing.T, office string) (port, other int, sent func() int){
		"the office on its own port keeps this folder, the second start aimed at another": func(t *testing.T, office string) (int, int, func() int) {
			stand := newOfficeStandInFor(t, nil)
			data, _ := json.Marshal(officeProofRecord{Port: officePort}) // as the office on 7710 writes it: no secret
			writeFile(t, filepath.Join(office, officeProofName), string(data)+"\n")
			supportDecided.Store(&supportDecision{port: stand.port, found: office, dir: office})
			return stand.port, officePort, func() int { return len(stand.take()) }
		},
		"the office on a port of its own keeps this folder, the second start aimed at another": func(t *testing.T, office string) (int, int, func() int) {
			stand, other := newOfficeStandInFor(t, nil), newOfficeStandInFor(t, nil)
			writeRecord(t, office, other.port, randomSecret(t))
			supportDecided.Store(&supportDecision{port: stand.port, found: office, dir: office})
			return stand.port, other.port, func() int { return len(stand.take()) + len(other.take()) }
		},
		"the office on a port of its own keeps this folder, the second start aimed at the office's own": func(t *testing.T, office string) (int, int, func() int) {
			other := newOfficeStandInFor(t, randomSecret(t))
			writeRecord(t, office, other.port, randomSecret(t))
			supportDecided.Store(&supportDecision{port: officePort, found: office, dir: office})
			return officePort, other.port, func() int { return len(other.take()) }
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			isolate(t)
			office := supportDir
			keepOfficeProof(t)
			reads := seeKeyReads(t)
			writeFile(t, hookKeyFile, "office-key-fake\n")
			guard := newOfficeStandInFor(t, nil) // the dial guard's allowed port: nothing may be dialed at all
			dialed := dialsOnly(t, guard.port)
			port, other, sent := build(t, office)
			onPort(t, port)
			out, code := handOverSaid(t)
			want := fmt.Sprintf("Smolcorp is already running, but not on port %d: the Smolcorp that keeps this folder is the one on port %d, "+
				"so this copy sent nothing and is closing. Look for its icon by the clock, or among the hidden icons, or set SMOLCORP_PORT=%d to reach it.",
				port, other, other) + stopHint + "\n"
			if out != want || code != 1 {
				t.Errorf("printed %q (exit %d), want %q (exit 1)", out, code, want)
			}
			for _, wrong := range []string{fmt.Sprintf("the Smolcorp on port %d", port), fmt.Sprintf("Start Smolcorp on port %d", port),
				fmt.Sprintf("start Smolcorp on port %d", port)} {
				if strings.Contains(out, wrong) {
					t.Errorf("printed %q, which says %q", out, wrong)
				}
			}
			if got := sent(); got != 0 || len(guard.take()) != 0 || len(*reads) != 0 {
				t.Errorf("a key went out (%d) or was read (%q)", got, *reads)
			}
			if reached := dialed(); len(reached) != 0 {
				t.Errorf("the second start reached %q", reached)
			}
		})
	}
}

// FXRAISEPROOFR1 O2: `smolcorp setup --open` on Windows, whose ask to open Setup isn't sent because this run may not
// send to the port (here a test copy's hook key that is a link), says why, never the tray's words, and ends with 1,
// though the checklist is ready; the Smolcorp there gets no /raise. With the key a file of its own, it is asked, and
// says so, exit 0.
func TestSetupOpenThatMaySendNothingSaysWhy(t *testing.T) {
	for _, linked := range []bool{true, false} {
		t.Run(map[bool]string{true: "the hook key is a link", false: "the hook key is a file of its own"}[linked], func(t *testing.T) {
			isolate(t)
			asHome(t, t.TempDir())
			savedSystem := setupSystem
			t.Cleanup(func() { setupSystem = savedSystem })
			setupSystem = "windows"
			writeFile(t, selftestKeyFile, "check-key-fake\n")
			if linked {
				elsewhere := filepath.Join(t.TempDir(), "a-key")
				writeFile(t, elsewhere, "linked-key-fake\n")
				if err := os.Symlink(elsewhere, hookKeyFile); err != nil {
					t.Skip("no links here:", err)
				}
			} else {
				writeFile(t, hookKeyFile, "copy-key-fake\n")
			}
			var raised atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/pair":
				case "/setup/selftest":
					if r.Header.Get(selftestKeyHeader) != "check-key-fake" {
						http.Error(w, "no", http.StatusForbidden)
						return
					}
					fmt.Fprint(w, `{"checks":[{"title":"Everything","status":"ok","detail":"fine"}],"ready":true}`)
				case raisePath:
					raised.Add(1)
					w.WriteHeader(http.StatusNoContent)
				default:
					http.NotFound(w, r)
				}
			}))
			t.Cleanup(server.Close)
			port, _ := strconv.Atoi(server.URL[strings.LastIndex(server.URL, ":")+1:])
			onPort(t, port)
			asTestCopyFolder(t, port)
			var code int
			said := printedBy(t, func() { code = RunSetup([]string{"--open"}) })
			tray := "choose Open Setup… from the Smolcorp icon in the tray"
			if !linked {
				if code != 0 || raised.Load() != 1 || !strings.Contains(said, "Setup is open in Smolcorp's own Settings window.") {
					t.Errorf("printed %q (exit %d, asked %d times), want Setup open (exit 0, asked once)", said, code, raised.Load())
				}
				return
			}
			want := fmt.Sprintf("Smolcorp is running, but this command sent nothing to the Smolcorp on port %d, so it didn't ask it to open Setup: %s isn't a file of its own", port, hookKeyFile)
			if code != 1 || !strings.Contains(said, want) || strings.Contains(said, tray) || !strings.Contains(said, "Everything") {
				t.Errorf("printed %q (exit %d), want the checklist, then %q… (exit 1), never the tray's words", said, code, want)
			}
			if raised.Load() != 0 {
				t.Errorf("the Smolcorp there was asked %d times", raised.Load())
			}
		})
	}
}
