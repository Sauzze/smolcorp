package desktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// asHome points every support file at folder, as a run of smolcorp whose home gives it that folder, with nothing
// decided yet; all put back after.
func asHome(t *testing.T, folder string) {
	t.Helper()
	saved := []string{supportDir, phonesFile, configFile, hookKeyFile, sessionsFile, setupKeyFile, windowKeyFile, selftestKeyFile}
	decided := supportDecided.Load()
	t.Cleanup(func() {
		supportDir, phonesFile, configFile, hookKeyFile, sessionsFile = saved[0], saved[1], saved[2], saved[3], saved[4]
		setupKeyFile, windowKeyFile, selftestKeyFile = saved[5], saved[6], saved[7]
		supportDecided.Store(decided)
	})
	pointSupportAt(folder)
	supportDecided.Store(nil)
}

// keepOfficeProof puts this process's office secret back after the row, and none during it.
func keepOfficeProof(t *testing.T) {
	t.Helper()
	saved := officeProofSecret.Swap(nil)
	t.Cleanup(func() { officeProofSecret.Store(saved) })
}

// seeKeyReads records every key officeKey reads, for the row.
func seeKeyReads(t *testing.T) *[]string {
	t.Helper()
	var reads []string
	saved := readKeyFile
	t.Cleanup(func() { readKeyFile = saved })
	readKeyFile = func(path string) ([]byte, error) { reads = append(reads, path); return os.ReadFile(path) }
	return &reads
}

// writeRecord writes folder's office record for port with secret, as an office there would.
func writeRecord(t *testing.T, folder string, port int, secret []byte) {
	t.Helper()
	data, _ := json.Marshal(officeProofRecord{Port: port, Secret: hex.EncodeToString(secret)})
	writeFile(t, filepath.Join(folder, officeProofName), string(data)+"\n")
}

func randomSecret(t *testing.T) []byte {
	t.Helper()
	secret := make([]byte, 32)
	if _, err := rand.Read(secret); err != nil {
		t.Fatal(err)
	}
	return secret
}

// officeServer is the office's own router on a port of its own on this computer, as its listener answers the proof
// route: no deck runs (the route reads only this process's secret and port), so the row may point the folders where
// it likes.
func officeServer(t *testing.T) (*httptest.Server, int) {
	t.Helper()
	server := httptest.NewServer(&router{deck: &Deck{}})
	t.Cleanup(server.Close)
	address, _ := url.Parse(server.URL)
	port, _ := strconv.Atoi(address.Port())
	return server, port
}

// answerOver is the answer of the office on port whose secret is secret to challenge, asked over r's connection: its
// two ends as the listener that served r sees them, as the office's route binds them.
func answerOver(secret []byte, port int, r *http.Request, challenge []byte) string {
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	office := ""
	if local != nil {
		office = connectionEnd(local.String())
	}
	return hex.EncodeToString(officeProofAnswer(secret, port, office, connectionEnd(r.RemoteAddr), challenge))
}

// prover is a stand-in on a port of its own that answers the challenge as answer says, and counts what it was asked.
func prover(t *testing.T, answer func(r *http.Request, challenge []byte) string) (port int, asked func() int) {
	t.Helper()
	var mu sync.Mutex
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != officeProofPath {
			http.NotFound(w, r)
			return
		}
		mu.Lock()
		count++
		mu.Unlock()
		challenge, _ := hex.DecodeString(r.URL.Query().Get("challenge"))
		fmt.Fprint(w, answer(r, challenge))
	}))
	t.Cleanup(server.Close)
	address, _ := url.Parse(server.URL)
	port, _ = strconv.Atoi(address.Port())
	return port, func() int { mu.Lock(); defer mu.Unlock(); return count }
}

// The real office on a port of its own (FXCLISUPPORTR1's first row, 7790 standing for any port): started with the
// port alone, it keeps its own folder, writes its record (its port and a fresh secret, only its owner's to read), and
// answers the challenge; a command aimed at that port with the same home passes it and reads that folder's keys, the
// run's, the hook's, setup's and the second start's; at its quit the record goes, and the route answers nothing.
func TestTheOfficeOnAPortOfItsOwnWritesItsRecordAndCommandsPassItsChallenge(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	_, port := officeServer(t)
	onPort(t, port)
	office := t.TempDir()
	asHome(t, office)
	reads := seeKeyReads(t)
	if err := useSupportFolderWith([]string{"serve"}, envOf("")); err != nil || supportDir != office {
		t.Fatalf("serve on its own port: %v, folder %q", err, supportDir)
	}
	recordOfficeProof(true)
	info, err := os.Stat(filepath.Join(office, officeProofName))
	if err != nil {
		t.Fatalf("no record: %v", err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("the record is %v, want 0600", info.Mode().Perm())
	}
	record, err := readOfficeProof(office)
	if err != nil || record.Port != port || officeProofSecret.Load() == nil || record.Secret != hex.EncodeToString(*officeProofSecret.Load()) {
		t.Fatalf("record %+v %v", record, err)
	}
	firstSecret := record.Secret

	writeFile(t, hookKeyFile, "office-key-fake\n")
	writeFile(t, selftestKeyFile, "office-check-fake\n")
	if selftestKeyFile != filepath.Join(office, "selftest-key") {
		t.Fatalf("the check key's file: %q", selftestKeyFile)
	}
	if err := officeKeyRefusal(port); err != nil {
		t.Fatalf("run's own refusal: %v", err)
	}
	if key, err := officeKey(hookKeyFile, port); err != nil || key != "office-key-fake" {
		t.Errorf("run: %q %v", key, err)
	}
	if key, err := hookKeyFor(port, envOf(""), os.ReadFile); err != nil || key != "office-key-fake" {
		t.Errorf("the hook: %q %v", key, err)
	}
	if key, err := readSelftestKey(port); err != nil || key != "office-check-fake" {
		t.Errorf("setup: %q %v", key, err)
	}
	if !slices.Contains(*reads, hookKeyFile) || !slices.Contains(*reads, selftestKeyFile) {
		t.Errorf("read %q", *reads)
	}

	// Its quit leaves the record, its port alone (RT126CLISUPPORTR2 N1′): still an office's folder, proved by nothing.
	forgetOfficeProof()
	if quit, err := readOfficeProof(office); err != nil || quit.Port != port || quit.Secret != "" {
		t.Errorf("the record after the quit: %+v %v, want its port alone", quit, err)
	}
	if err := officeKeyRefusal(port); err == nil || !strings.Contains(err.Error(), "quit") {
		t.Errorf("a command after the quit: %v", err)
	}
	got := serve(t, &Deck{}, call{method: "POST", target: officeProofPath + "?challenge=" + strings.Repeat("ab", 32), host: "127.0.0.1:" + strconv.Itoa(port), from: thisComputer})
	if got.Code != http.StatusNotFound {
		t.Errorf("the route after the quit: %d", got.Code)
	}
	recordOfficeProof(true)
	t.Cleanup(forgetOfficeProof)
	if again, _ := readOfficeProof(office); again.Secret == firstSecret || again.Port != port {
		t.Errorf("the record at the second start: %+v", again)
	}

	// On the office's own port, holding the folder's lock, its own record, its port alone, takes the place of the one a
	// run on another port left.
	onDefaultPort(t)
	supportDecided.Store(&supportDecision{port: Port, found: office})
	recordOfficeProof(true)
	if own, err := readOfficeProof(office); err != nil || own.Port != Port || own.Secret != "" {
		t.Errorf("the record on the office's own port: %+v %v", own, err)
	}
}

// The owner's row: what can't prove it is the office of the folder gets nothing, and nothing of the folder is read for
// it. A record naming the port with a live but unrelated pid recorded beside it, and something else listening there
// that can't answer; no record; a record of another port; a stale secret (the office started again since); a wrong
// answer; a replay of an earlier answer; an answer too slow.
func TestNothingIsReadOrSentForAPortThatDoesntProveItsTheOffice(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	office := t.TempDir()
	asHome(t, office)
	reads := seeKeyReads(t)
	writeFile(t, hookKeyFile, "office-key-fake\n")
	writeFile(t, selftestKeyFile, "office-check-fake\n")
	writeFile(t, filepath.Join(office, "smolcorp.pid"), strconv.Itoa(os.Getpid())+"\n") // live, and no office
	secret := randomSecret(t)
	right := func(port int) func(*http.Request, []byte) string {
		return func(r *http.Request, challenge []byte) string { return answerOver(secret, port, r, challenge) }
	}
	saved := officeProofWait
	t.Cleanup(func() { officeProofWait = saved })
	officeProofWait = 300 * time.Millisecond

	refusedFor := func(what string, port int, words string) {
		t.Helper()
		onPort(t, port)
		supportDecided.Store(&supportDecision{port: port, found: office})
		*reads = nil
		key, err := officeKey(hookKeyFile, port)
		if err == nil || key != "" || len(*reads) != 0 || !strings.Contains(err.Error(), words) || !strings.Contains(err.Error(), "so nothing was read or sent") {
			t.Errorf("%s: %q %v, read %q", what, key, err, *reads)
		}
		if hook, err := hookKeyFor(port, envOf(""), func(p string) ([]byte, error) { t.Errorf("%s: the hook read %s", what, p); return nil, nil }); err == nil || hook != "" {
			t.Errorf("%s: the hook got %q", what, hook)
		}
		if key, err := readSelftestKey(port); err == nil || key != "" || len(*reads) != 0 {
			t.Errorf("%s: setup got %q (%v), read %q", what, key, err, *reads)
		}
	}

	// Something else listens there, and can't answer.
	stranger := newOfficeStandInFor(t, nil)
	writeRecord(t, office, stranger.port, secret)
	refusedFor("a stand-in that can't answer, a live pid recorded", stranger.port, "didn't prove it is that office")
	if sent := stranger.take(); len(sent) > 0 {
		t.Errorf("sent %q", sent)
	}
	// No record.
	if err := os.Remove(filepath.Join(office, officeProofName)); err != nil {
		t.Fatal(err)
	}
	refusedFor("no record", stranger.port, "no record of an office")
	// A record of another port; what listens on the port aimed at would answer for its own record, never this one.
	var there int
	there, thereAsked := prover(t, func(r *http.Request, challenge []byte) string { return right(there)(r, challenge) })
	writeRecord(t, office, 7798, secret)
	refusedFor("a record of another port", there, fmt.Sprintf("record is of the office on port %d", 7798))
	if thereAsked() != 0 {
		t.Error("asked a port no record names")
	}
	// A stale secret: what answers there holds another (the office started again with a new one).
	var stale int
	newer := randomSecret(t)
	stale, asked := prover(t, func(r *http.Request, challenge []byte) string { return answerOver(newer, stale, r, challenge) })
	writeRecord(t, office, stale, secret)
	refusedFor("a stale secret", stale, "didn't prove it is that office")
	if asked() == 0 {
		t.Error("the stale office was never asked")
	}
	// A wrong answer.
	wrong, _ := prover(t, func(*http.Request, []byte) string { return strings.Repeat("0", 64) })
	writeRecord(t, office, wrong, secret)
	refusedFor("a wrong answer", wrong, "didn't prove it is that office")
	// A replay: the first answer was right, every one after is that answer again.
	var replayPort int
	var first string
	var once sync.Once
	replayPort, _ = prover(t, func(r *http.Request, challenge []byte) string {
		once.Do(func() { first = answerOver(secret, replayPort, r, challenge) })
		return first
	})
	writeRecord(t, office, replayPort, secret)
	onPort(t, replayPort)
	supportDecided.Store(&supportDecision{port: replayPort, found: office})
	if err := officeProofRefusal(replayPort, office); err != nil {
		t.Fatalf("the first, right answer: %v", err)
	}
	refusedFor("a replay of an earlier answer", replayPort, "didn't prove it is that office")
	// Too slow: the right answer, after the wait.
	var slowPort int
	slowPort, _ = prover(t, func(r *http.Request, challenge []byte) string {
		time.Sleep(2 * officeProofWait)
		return answerOver(secret, slowPort, r, challenge)
	})
	writeRecord(t, office, slowPort, secret)
	refusedFor("an answer too slow", slowPort, "didn't answer the challenge in time")
	// And the right answer, in time, from the port the record names: the key is read.
	var good int
	good, _ = prover(t, func(r *http.Request, challenge []byte) string { return right(good)(r, challenge) })
	writeRecord(t, office, good, secret)
	onPort(t, good)
	supportDecided.Store(&supportDecision{port: good, found: office})
	if key, err := officeKey(hookKeyFile, good); err != nil || key != "office-key-fake" {
		t.Errorf("the office that proves it: %q %v", key, err)
	}
}

// The route reveals nothing: only on this computer, only by POST, only from an office on a port of its own; any other
// question is answered in fixed words; an answer is an HMAC of the asker's challenge, the port and the connection's
// two ends, never the secret, and a new challenge, or another connection, gets another.
func TestTheChallengeRouteRevealsNothingOfTheSecret(t *testing.T) {
	d := newTestDeck(t)
	keepOfficeProof(t)
	onPort(t, 7799)
	secret := randomSecret(t)
	secretHex := hex.EncodeToString(secret)
	ask := func(method, query, from string) (int, string) {
		got := serve(t, d, call{method: method, target: officeProofPath + query, host: "127.0.0.1:7799", from: from})
		return got.Code, got.Body.String()
	}
	challenge := strings.Repeat("5a", 32)
	if code, body := ask("POST", "?challenge="+challenge, thisComputer); code != http.StatusNotFound || body != "" {
		t.Errorf("with no record (the office on 7710, a test copy, the Mac's core): %d %q", code, body)
	}
	officeProofSecret.Store(&secret)
	for _, bad := range []string{"", "?challenge=", "?challenge=" + strings.Repeat("ab", 31), "?challenge=" + strings.Repeat("AB", 32),
		"?challenge=" + challenge + "&challenge=" + challenge, "?challenge=" + challenge + "&port=7710", "?challenge=" + strings.Repeat("zz", 32),
		"?challenge=" + strings.Repeat("ab", 33)} {
		code, body := ask("POST", bad, thisComputer)
		if code != http.StatusBadRequest || body != "A challenge is 64 lower-case hex digits, alone." {
			t.Errorf("%q: %d %q", bad, code, body)
		}
	}
	for _, c := range []struct{ method, from string }{{"GET", thisComputer}, {"PUT", thisComputer}, {"POST", "192.168.1.20:50000"}, {"POST", "100.101.102.103:50000"}} {
		if code, body := ask(c.method, "?challenge="+challenge, c.from); code != http.StatusNotFound || body != "" {
			t.Errorf("%s from %s: %d %q", c.method, c.from, code, body)
		}
	}
	// A request no listener served has no ends to bind: nothing.
	if code, body := ask("POST", "?challenge="+challenge, thisComputer); code != http.StatusNotFound || body != "" {
		t.Errorf("with no ends: %d %q", code, body)
	}
	// As net/http serves it: the office's own end in the request's context.
	askOver := func(local, from, query string) (int, string) {
		r := httptest.NewRequest("POST", officeProofPath+query, nil)
		r.Host, r.RemoteAddr = "127.0.0.1:7799", from
		r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, addrOf(local)))
		w := httptest.NewRecorder()
		(&router{deck: d}).ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	code, first := askOver("127.0.0.1:7799", thisComputer, "?challenge="+challenge)
	raw, _ := hex.DecodeString(challenge)
	if code != http.StatusOK || first != hex.EncodeToString(officeProofAnswer(secret, 7799, "127.0.0.1:7799", thisComputer, raw)) {
		t.Fatalf("the answer: %d %q", code, first)
	}
	if strings.Contains(first, secretHex) || first == hex.EncodeToString(officeProofAnswer(secret, 7710, "127.0.0.1:7799", thisComputer, raw)) {
		t.Errorf("the answer holds the secret, or doesn't bind the port: %q", first)
	}
	if _, second := askOver("127.0.0.1:7799", thisComputer, "?challenge="+strings.Repeat("a5", 32)); second == first || strings.Contains(second, secretHex) {
		t.Errorf("another challenge's answer: %q", second)
	}
	// The same challenge over another connection, the office's end or the asker's: another answer.
	if _, other := askOver("[::1]:7799", "[::1]:50000", "?challenge="+challenge); other == first || other != hex.EncodeToString(officeProofAnswer(secret, 7799, "[::1]:7799", "[::1]:50000", raw)) {
		t.Errorf("over ::1: %q", other)
	}
	if _, other := askOver("127.0.0.1:7799", "127.0.0.1:50001", "?challenge="+challenge); other == first {
		t.Errorf("from another asker's end: %q", other)
	}
}

// Addendum 2, row 1: an office started by hand with SMOLCORP_PORT=7720 smolcorp serve, no test folder, keeps its own
// folder and writes its record; `smolcorp run` and the hook aimed at 7720, with its home, pass its challenge and read
// its own key; `gm` reads nothing of the folder (its token comes from its environment). No row binds 7720: its listener
// here is an ephemeral one, reached through officeProofAddress, with the route's port 7720 all the same.
func TestAnOfficeStartedByHandOn7720ReachesItsOwnKeyThroughTheChallenge(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	server, _ := officeServer(t)
	onPort(t, 7720)
	saved := officeProofAddress
	t.Cleanup(func() { officeProofAddress = saved })
	officeProofAddress = func(port int) string {
		if port == 7720 {
			return server.URL
		}
		return saved(port)
	}
	office := t.TempDir()
	asHome(t, office)
	reads := seeKeyReads(t)
	if err := useSupportFolderWith([]string{"serve"}, envOf("")); err != nil || supportDir != office {
		t.Fatalf("serve on 7720: %v, folder %q", err, supportDir)
	}
	recordOfficeProof(true)
	t.Cleanup(forgetOfficeProof)
	if record, err := readOfficeProof(office); err != nil || record.Port != 7720 {
		t.Fatalf("its record: %+v %v", record, err)
	}
	writeFile(t, hookKeyFile, "key-7720-fake\n")
	// smolcorp run, as main decides it: its folder, and its key once the office proved it.
	supportDecided.Store(nil)
	if err := useSupportFolderWith([]string{"run", "claude"}, envOf("")); err != nil {
		t.Fatal(err)
	}
	if err := officeKeyRefusal(7720); err != nil {
		t.Fatalf("run: %v", err)
	}
	if key, err := officeKey(hookKeyFile, 7720); err != nil || key != "key-7720-fake" {
		t.Errorf("run: %q %v", key, err)
	}
	// The hook, --port 7720.
	if key, err := hookKeyFor(7720, envOf(""), os.ReadFile); err != nil || key != "key-7720-fake" {
		t.Errorf("the hook: %q %v", key, err)
	}
	// gm decides nothing, and reads nothing there.
	supportDecided.Store(nil)
	*reads = nil
	if err := useSupportFolderWith([]string{"gm", "team"}, envOf("")); err != nil || supportDecided.Load() != nil || len(*reads) != 0 {
		t.Errorf("gm: %v, decided %+v, read %q", err, supportDecided.Load(), *reads)
	}
}

// Addendum 2, row 2: two offices side by side, 7710 and 7720, each with its own folder and key. A command with
// 7710's folder aimed at 7720 reads nothing (7710's record there); one with 7720's folder aimed at 7710 reads
// nothing (its record says its office is on 7720); each aimed at its own reads its own key. The hook the same.
func TestTwoOfficesSideBySideNeverGetEachOthersKeys(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	server, _ := officeServer(t)
	saved := officeProofAddress
	t.Cleanup(func() { officeProofAddress = saved })
	officeProofAddress = func(port int) string {
		if port == 7720 {
			return server.URL
		}
		return saved(port)
	}
	main, beside := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(main, "hook-key"), "key-7710-fake\n")
	writeFile(t, filepath.Join(beside, "hook-key"), "key-7720-fake\n")
	reads := seeKeyReads(t)
	// 7710 starts, with its home's folder, and leaves its record there, its port alone (RT126CLISUPPORTR2 N1′).
	onDefaultPort(t)
	asHome(t, main)
	if err := useSupportFolderWith([]string{""}, envOf("")); err != nil {
		t.Fatal(err)
	}
	recordOfficeProof(true)
	if record, err := readOfficeProof(main); err != nil || record.Port != 7710 || record.Secret != "" {
		t.Fatalf("7710's record: %+v %v", record, err)
	}
	// 7720 starts, with its own home's folder.
	onPort(t, 7720)
	asHome(t, beside)
	if err := useSupportFolderWith([]string{"serve"}, envOf("")); err != nil {
		t.Fatal(err)
	}
	recordOfficeProof(true)
	t.Cleanup(forgetOfficeProof)

	aim := func(folder string, port int) (string, error) {
		t.Helper()
		onPort(t, port)
		asHome(t, folder)
		if err := useSupportFolderWith([]string{"run", "claude"}, envOf("")); err != nil {
			return "", err
		}
		*reads = nil
		return officeKey(hookKeyFile, port)
	}
	if key, err := aim(main, 7710); err != nil || key != "key-7710-fake" {
		t.Errorf("7710's folder at 7710: %q %v", key, err)
	}
	if key, err := aim(beside, 7720); err != nil || key != "key-7720-fake" {
		t.Errorf("7720's folder at 7720: %q %v", key, err)
	}
	if key, err := aim(main, 7720); err == nil || key != "" || len(*reads) != 0 {
		t.Errorf("7710's folder at 7720: %q %v, read %q", key, err, *reads)
	}
	if key, err := aim(beside, 7710); err == nil || key != "" || len(*reads) != 0 || !strings.Contains(fmt.Sprint(err), "the office's on port 7720") {
		t.Errorf("7720's folder at 7710: %q %v, read %q", key, err, *reads)
	}
	// The hooks: each home's hook, aimed at the other's port, reads nothing.
	hook := func(folder string, port int) (string, error) {
		asHome(t, folder)
		return hookKeyFor(port, envOf(""), func(p string) ([]byte, error) {
			t.Errorf("the hook in %s aimed at %d read %s", folder, port, p)
			return nil, nil
		})
	}
	if key, err := hook(beside, 7710); err == nil || key != "" {
		t.Errorf("7720's hook at 7710: %q %v", key, err)
	}
	if key, err := hook(main, 7720); err == nil || key != "" {
		t.Errorf("7710's hook at 7720: %q %v", key, err)
	}
}

// The second start's hand-over (askRunningToShowOffice, RT126CLISUPPORT O3): to the office on a port of its own it
// sends the office's key only once that office proved it; to something that can't, nothing is read or sent.
func TestASecondStartHandsOverOnlyToTheOfficeThatProvesIt(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	office := t.TempDir()
	asHome(t, office)
	reads := seeKeyReads(t)
	writeFile(t, hookKeyFile, "office-key-fake\n")
	secret := randomSecret(t)
	for _, proves := range []bool{false, true} {
		stand := newOfficeStandInFor(t, nil)
		if proves {
			stand = newOfficeStandInFor(t, secret)
		}
		writeRecord(t, office, stand.port, secret)
		onPort(t, stand.port)
		supportDecided.Store(&supportDecision{port: stand.port, found: office})
		*reads = nil
		askRunningToShowOffice(stand.port)
		sent := stand.take()
		switch {
		case proves && (!slices.Equal(sent, []string{raisePath + " " + hookKeyHeader + "=office-key-fake"}) || len(*reads) != 1):
			t.Errorf("the office that proves it got %q (read %q)", sent, *reads)
		case !proves && (len(sent) > 0 || len(*reads) > 0):
			t.Errorf("what can't prove it got %q (read %q)", sent, *reads)
		}
	}
}

// officeStandIn is a Smolcorp on a port of its own that keeps every key it was sent.
type officeStandIn struct {
	mu   sync.Mutex
	sent []string // "path header=value"
	port int
}

func (o *officeStandIn) take() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	sent := o.sent
	o.sent = nil
	return sent
}

// newOfficeStandInFor is a Smolcorp stand-in on a port of its own that keeps every key it was sent, answers the
// challenge with secret (nil: it can't), and 404 to everything else.
func newOfficeStandInFor(t *testing.T, secret []byte) *officeStandIn {
	t.Helper()
	o := &officeStandIn{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		for _, header := range []string{hookKeyHeader, selftestKeyHeader, "X-Smolcorp-Setup-Key", "X-Smolcorp-Gm-Token", "X-Smolcorp-Hire-Key"} {
			if value := r.Header.Get(header); value != "" {
				o.sent = append(o.sent, r.URL.Path+" "+header+"="+value)
			}
		}
		o.mu.Unlock()
		if challenge, err := hex.DecodeString(r.URL.Query().Get("challenge")); secret != nil && r.URL.Path == officeProofPath && err == nil {
			fmt.Fprint(w, answerOver(secret, o.port, r, challenge))
			return
		}
		http.NotFound(w, r)
	}))
	t.Cleanup(server.Close)
	o.port, _ = strconv.Atoi(server.URL[strings.LastIndex(server.URL, ":")+1:])
	return o
}

// RT126CLISUPPORTR1 N1 (the reviewer's probe, made a row): a folder named in SMOLCORP_TEST_SUPPORT_DIR that holds an
// office's record is that office's folder, whatever this run's home finds, never a test copy's. The home gives folder
// A; the named folder B holds a key and a record naming port P. A stand-in on P that can't answer gets nothing, and
// nothing of B is read: by the launcher's gate, setup's or the hook. A record of another port: the same. The office on
// P that answers gets B's key, never A's; and B's key that is A's by another name (a hard link) is never read, even
// for the office that proved it.
func TestAnOfficesFolderNamedFromAnotherHomeGoesThroughItsProof(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	reads := seeKeyReads(t)
	homeFolder := t.TempDir()
	writeFile(t, filepath.Join(homeFolder, "hook-key"), "home-key-fake\n")
	named := t.TempDir()
	writeFile(t, filepath.Join(named, "hook-key"), "office-key-fake\n")
	writeFile(t, filepath.Join(named, "selftest-key"), "office-check-fake\n")
	env := envOf(named)
	secret := randomSecret(t)
	saved := officeProofWait
	t.Cleanup(func() { officeProofWait = saved })
	officeProofWait = 500 * time.Millisecond

	decide := func(port int) {
		t.Helper()
		asHome(t, homeFolder)
		onPort(t, port)
		dir, test, err := supportForFound(port, env, homeFolder)
		if err != nil || test || dir != named {
			t.Fatalf("decided %q, test copy %v, %v: want the named office's folder", dir, test, err)
		}
		if err := useSupportFolderFor(port, env); err != nil || supportDir != named || hookKeyFile != filepath.Join(named, "hook-key") {
			t.Fatalf("used %q (%v)", supportDir, err)
		}
		*reads = nil
	}
	refused := func(what string, port int, words string) {
		t.Helper()
		decide(port)
		if key, err := officeKey(hookKeyFile, port); err == nil || key != "" || len(*reads) != 0 || !strings.Contains(err.Error(), words) {
			t.Errorf("%s, the launcher's gate: %q %v, read %q", what, key, err, *reads)
		}
		if key, err := readSelftestKey(port); err == nil || key != "" || len(*reads) != 0 {
			t.Errorf("%s, setup: %q %v, read %q", what, key, err, *reads)
		}
		supportDecided.Store(nil)
		asHome(t, homeFolder)
		if key, err := hookKeyFor(port, env, func(p string) ([]byte, error) { t.Errorf("%s, the hook read %s", what, p); return nil, nil }); err == nil || key != "" {
			t.Errorf("%s, the hook: %q %v", what, key, err)
		}
	}

	// A stand-in on P that can't answer.
	stranger := newOfficeStandInFor(t, nil)
	writeRecord(t, named, stranger.port, secret)
	refused("a stand-in that can't answer", stranger.port, "didn't prove it is that office")
	decide(stranger.port)
	askRunningToShowOffice(stranger.port)
	if sent := stranger.take(); len(sent) > 0 || len(*reads) != 0 {
		t.Errorf("sent %q, read %q", sent, *reads)
	}
	// A record of another port.
	writeRecord(t, named, 7798, secret)
	refused("a record of another port", stranger.port, "record is of the office on port 7798")

	// The office on P that answers: its own key, read from its folder, is sent; the home's never.
	office := newOfficeStandInFor(t, secret)
	writeRecord(t, named, office.port, secret)
	decide(office.port)
	if key, err := officeKey(hookKeyFile, office.port); err != nil || key != "office-key-fake" {
		t.Errorf("the office that proves it, the launcher's gate: %q %v", key, err)
	}
	*reads = nil
	askRunningToShowOffice(office.port)
	if sent := office.take(); !slices.Equal(sent, []string{raisePath + " " + hookKeyHeader + "=office-key-fake"}) || !slices.Equal(*reads, []string{filepath.Join(named, "hook-key")}) {
		t.Errorf("the office that proves it got %q (read %q)", sent, *reads)
	}
	supportDecided.Store(nil)
	asHome(t, homeFolder)
	var read []string
	if key, err := hookKeyFor(office.port, env, func(p string) ([]byte, error) { read = append(read, p); return os.ReadFile(p) }); err != nil || key != "office-key-fake" ||
		!slices.Equal(read, []string{filepath.Join(named, "hook-key")}) {
		t.Errorf("the hook, to the office that proves it: %q %v, read %q", key, err, read)
	}

	// B's key that is the home folder's by another name: never read, the office proved or not.
	if err := os.Remove(filepath.Join(named, "hook-key")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(homeFolder, "hook-key"), filepath.Join(named, "hook-key")); err != nil {
		t.Fatal(err)
	}
	decide(office.port)
	if key, err := officeKey(hookKeyFile, office.port); err == nil || key != "" || len(*reads) != 0 || !strings.Contains(err.Error(), "by another name") {
		t.Errorf("the home's key by another name, the launcher's gate: %q %v, read %q", key, err, *reads)
	}
	supportDecided.Store(nil)
	asHome(t, homeFolder)
	if key, err := hookKeyFor(office.port, env, func(p string) ([]byte, error) { t.Errorf("the hook read %s", p); return nil, nil }); err == nil || key != "" {
		t.Errorf("the home's key by another name, the hook: %q %v", key, err)
	}
	// …and one of its own folder's other keys by another name: the same.
	if err := os.Remove(filepath.Join(named, "hook-key")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(named, "selftest-key"), filepath.Join(named, "hook-key")); err != nil {
		t.Fatal(err)
	}
	decide(office.port)
	if key, err := officeKey(hookKeyFile, office.port); err == nil || key != "" || len(*reads) != 0 {
		t.Errorf("its own check key by another name: %q %v, read %q", key, err, *reads)
	}
	if sent := office.take(); len(sent) > 0 {
		t.Errorf("sent %q", sent)
	}
}

// relayTo is a stand-in that takes a challenge on a port of its own and passes it on to the office at target, a
// connection of its own, handing back what the office answered: what a program listening beside the office on
// Windows could do (RT126CLISUPPORTR1 O1). A 307 to target instead, when redirect says so.
func relayTo(t *testing.T, target string, redirect bool) (port int, relayed func() int) {
	t.Helper()
	var mu sync.Mutex
	count := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if redirect {
			http.Redirect(w, r, target+r.URL.RequestURI(), http.StatusTemporaryRedirect)
			return
		}
		response, err := http.Post(target+r.URL.RequestURI(), "", nil)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		defer response.Body.Close()
		body, _ := io.ReadAll(response.Body)
		mu.Lock()
		count++
		mu.Unlock()
		w.WriteHeader(response.StatusCode)
		_, _ = w.Write(body)
	}))
	t.Cleanup(server.Close)
	address, _ := url.Parse(server.URL)
	port, _ = strconv.Atoi(address.Port())
	return port, func() int { mu.Lock(); defer mu.Unlock(); return count }
}

// RT126CLISUPPORTR1 O1: an answer binds the connection it was asked over, both its ends as each side sees them, so an
// answer made for another connection proves nothing. The real office's route, relayed by a stand-in the command
// reached instead: refused (the office answered the relay's connection). Redirected there: refused. Answers with the
// right secret and port made for another office end (the office reached over ::1, as a relay through ::1:N makes it)
// or another asker's end: refused. The office reached itself: its key is read.
func TestAnAnswerMadeForAnotherConnectionIsRefused(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	reads := seeKeyReads(t)
	server, port := officeServer(t)
	onPort(t, port)
	office := t.TempDir()
	asHome(t, office)
	if err := useSupportFolderWith([]string{"serve"}, envOf("")); err != nil {
		t.Fatal(err)
	}
	recordOfficeProof(true)
	t.Cleanup(forgetOfficeProof)
	writeFile(t, hookKeyFile, "office-key-fake\n")
	record, err := readOfficeProof(office)
	if err != nil {
		t.Fatal(err)
	}
	secret, _ := hex.DecodeString(record.Secret)
	saved := officeProofAddress
	t.Cleanup(func() { officeProofAddress = saved })
	through := func(address string) (string, error) {
		t.Helper()
		officeProofAddress = func(int) string { return address }
		*reads = nil
		return officeKey(hookKeyFile, port)
	}
	refused := func(what, address string) {
		t.Helper()
		if key, err := through(address); err == nil || key != "" || len(*reads) != 0 || !strings.Contains(err.Error(), "didn't prove it is that office") {
			t.Errorf("%s: %q %v, read %q", what, key, err, *reads)
		}
	}

	relay, relayed := relayTo(t, server.URL, false)
	refused("the office's answer, relayed", fmt.Sprintf("http://127.0.0.1:%d", relay))
	if relayed() == 0 {
		t.Error("the relay never reached the office")
	}
	redirect, _ := relayTo(t, server.URL, true)
	refused("a redirect to the office", fmt.Sprintf("http://127.0.0.1:%d", redirect))

	var otherOffice, otherAsker int
	otherOffice, _ = prover(t, func(r *http.Request, challenge []byte) string {
		return hex.EncodeToString(officeProofAnswer(secret, port, fmt.Sprintf("[::1]:%d", otherOffice), connectionEnd(r.RemoteAddr), challenge))
	})
	refused("an answer for the office reached over ::1", fmt.Sprintf("http://127.0.0.1:%d", otherOffice))
	otherAsker, _ = prover(t, func(r *http.Request, challenge []byte) string {
		return hex.EncodeToString(officeProofAnswer(secret, port, fmt.Sprintf("127.0.0.1:%d", otherAsker), "127.0.0.1:1", challenge))
	})
	refused("an answer for another asker's connection", fmt.Sprintf("http://127.0.0.1:%d", otherAsker))
	// The same stand-ins, answering for the connection they were asked over: proved (so only the ends refused them).
	var right int
	right, _ = prover(t, func(r *http.Request, challenge []byte) string { return answerOver(secret, port, r, challenge) })
	if key, err := through(fmt.Sprintf("http://127.0.0.1:%d", right)); err != nil || key != "office-key-fake" {
		t.Errorf("an answer for its own connection: %q %v", key, err)
	}
	if key, err := through(server.URL); err != nil || key != "office-key-fake" {
		t.Errorf("the office reached itself: %q %v", key, err)
	}
}

// RT126CLISUPPORTR1 O4: the office's quit takes the secret out of the record only while it still holds this office's
// secret; a newer record another office wrote in its place stays, as it was. Its own record stays, its port alone
// (RT126CLISUPPORTR2 N1′).
func TestAQuitRemovesOnlyItsOwnRecord(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	office := t.TempDir()
	asHome(t, office)
	onPort(t, 7797)
	supportDecided.Store(&supportDecision{port: 7797, found: office})
	recordOfficeProof(true)
	if officeProofSecret.Load() == nil {
		t.Fatal("no record written")
	}
	newer := randomSecret(t)
	writeRecord(t, office, 7797, newer)
	forgetOfficeProof()
	if record, err := readOfficeProof(office); err != nil || record.Secret != hex.EncodeToString(newer) {
		t.Errorf("another office's newer record, after this one's quit: %+v %v", record, err)
	}
	if officeProofSecret.Load() != nil {
		t.Error("the secret outlived the quit")
	}
	recordOfficeProof(true)
	forgetOfficeProof()
	if record, err := readOfficeProof(office); err != nil || record.Port != 7797 || record.Secret != "" {
		t.Errorf("its own record, after its quit: %+v %v, want its port alone", record, err)
	}
}

// quitOfficeIn has the office on port start in folder, as its home gives it, and quit cleanly: its record stays, its
// port alone.
func quitOfficeIn(t *testing.T, folder string, port int) {
	t.Helper()
	onPort(t, port)
	asHome(t, folder)
	if err := useSupportFolderWith([]string{"serve"}, envOf("")); err != nil {
		t.Fatal(err)
	}
	recordOfficeProof(true)
	if officeProofSecret.Load() == nil {
		t.Fatal("the office on its own port kept no secret")
	}
	forgetOfficeProof()
	if record, err := readOfficeProof(folder); err != nil || record.Port != port || record.Secret != "" {
		t.Fatalf("the record after the quit: %+v %v", record, err)
	}
}

// RT126CLISUPPORTR2 N1′ (the reviewer's three probes, made assertions): every office leaves a record in its folder, so
// a folder named from another home is an office's, live or not, and nothing of it goes to port P unproved:
//   - the folder of the office on P after it quit cleanly (its record, its port alone);
//   - 7710's folder, named beside P (its record names 7710);
//   - R1's probe: a live record naming P, a stand-in there that can't answer.
//
// The launcher's gate, setup, the hook and the second start's hand-over read and send nothing, and say why. And 7710's
// own commands with its folder still reach 7710.
func TestAnOfficesFolderIsNeverATestCopysWhateverItsRecordSays(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	reads := seeKeyReads(t)
	homeFolder := t.TempDir()
	writeFile(t, filepath.Join(homeFolder, "hook-key"), "home-key-fake\n")
	stranger := newOfficeStandInFor(t, nil)
	p := stranger.port
	saved := officeProofWait
	t.Cleanup(func() { officeProofWait = saved })
	officeProofWait = 500 * time.Millisecond

	refused := func(what, named, words string) {
		t.Helper()
		env := envOf(named)
		asHome(t, homeFolder)
		onPort(t, p)
		if dir, test, err := supportForFound(p, env, homeFolder); err != nil || test || dir != named {
			t.Errorf("%s: decided %q, test copy %v, %v: want the office's folder", what, dir, test, err)
			return
		}
		if err := useSupportFolderFor(p, env); err != nil {
			t.Fatal(err)
		}
		*reads = nil
		if key, err := officeKey(hookKeyFile, p); err == nil || key != "" || !strings.Contains(err.Error(), words) || !strings.Contains(err.Error(), "so nothing was read or sent") {
			t.Errorf("%s, the launcher's gate: %q %v", what, key, err)
		}
		if key, err := readSelftestKey(p); err == nil || key != "" {
			t.Errorf("%s, setup: %q %v", what, key, err)
		}
		if answered, _, _, _ := askRunningToShowOffice(p); answered {
			t.Errorf("%s: the hand-over was answered", what)
		}
		if len(*reads) != 0 {
			t.Errorf("%s: read %q", what, *reads)
		}
		supportDecided.Store(nil)
		asHome(t, homeFolder)
		if key, err := hookKeyFor(p, env, func(path string) ([]byte, error) { t.Errorf("%s, the hook read %s", what, path); return nil, nil }); err == nil || key != "" {
			t.Errorf("%s, the hook: %q %v", what, key, err)
		}
		if sent := stranger.take(); len(sent) > 0 {
			t.Errorf("%s: the stand-in on P was sent %q", what, sent)
		}
	}

	// The office on P quit: its folder, named from another home, with a stand-in on P since.
	quit := t.TempDir()
	quitOfficeIn(t, quit, p)
	writeFile(t, filepath.Join(quit, "hook-key"), "office-key-fake\n")
	writeFile(t, filepath.Join(quit, "selftest-key"), "office-check-fake\n")
	refused("after the office on P quit", quit, fmt.Sprintf("the office on port %d that kept this folder quit", p))

	// 7710's folder, as its office leaves it at its start, named beside P.
	main := t.TempDir()
	onDefaultPort(t)
	asHome(t, main)
	if err := useSupportFolderWith([]string{""}, envOf("")); err != nil {
		t.Fatal(err)
	}
	recordOfficeProof(true)
	if record, err := readOfficeProof(main); err != nil || record.Port != portFromEnvironment("") || record.Secret != "" || officeProofSecret.Load() != nil {
		t.Fatalf("7710's record: %+v %v", record, err)
	}
	writeFile(t, filepath.Join(main, "hook-key"), "key-7710-fake\n")
	refused("7710's folder named beside P", main, "record is of the office on port 7710")
	// …while 7710's own commands with it reach 7710 (no proof there, as ever).
	onDefaultPort(t)
	asHome(t, main)
	if err := useSupportFolderWith([]string{"run", "claude"}, envOf("")); err != nil {
		t.Fatal(err)
	}
	if key, err := officeKey(hookKeyFile, Port); err != nil || key != "key-7710-fake" {
		t.Errorf("7710's own folder at 7710: %q %v", key, err)
	}
	if key, err := hookKeyFor(Port, envOf(main), os.ReadFile); err != nil || key != "key-7710-fake" {
		t.Errorf("7710's own hook: %q %v", key, err)
	}

	// R1's probe: a live record naming P, and what listens on P can't answer.
	live := t.TempDir()
	writeFile(t, filepath.Join(live, "hook-key"), "office-key-fake\n")
	writeRecord(t, live, p, randomSecret(t))
	refused("R1's probe, a live record", live, "didn't prove it is that office")
}

// RT126CLISUPPORTR2 N1′: where each office writes its record, and where none is. The app and the server (RunApp,
// RunServer) on a port of their own: port and secret; on 7710: the port alone; the Mac app's core (RunCore, with no
// decision of its own) on 7710: the port alone, and as a test copy's core (another port): none. A test copy never
// writes one, at its start or its quit, and its commands keep its own keys. Without the folder's instance lock, a start
// leaves another office's record as it is; with it, the start's own takes its place (RT126CLISUPPORTR1 O6).
func TestEveryOfficeLeavesARecordAndATestCopyNone(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	reads := seeKeyReads(t)
	// The Mac app's core on 7710, and a Mac test copy's core: no decision, the folder given.
	core := t.TempDir()
	asHome(t, core)
	onDefaultPort(t)
	recordOfficeProof(true)
	if record, err := readOfficeProof(core); err != nil || record.Port != Port || record.Secret != "" {
		t.Errorf("the Mac core on 7710: %+v %v", record, err)
	}
	copyCore := t.TempDir()
	asHome(t, copyCore)
	onPort(t, 7790)
	recordOfficeProof(true)
	if _, err := os.Lstat(filepath.Join(copyCore, officeProofName)); !os.IsNotExist(err) {
		t.Errorf("a Mac test copy's core wrote a record: %v", err)
	}
	// RunCore writes it, the instance lock held by the app, before it serves.
	file, err := parser.ParseFile(token.NewFileSet(), "core_darwin.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var lock, record token.Pos
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "RunCore" {
			ast.Inspect(fn.Body, func(node ast.Node) bool {
				if call, ok := node.(*ast.CallExpr); ok {
					if name, ok := call.Fun.(*ast.Ident); ok {
						switch {
						case name.Name == "appHoldsInstance" && lock == token.NoPos:
							lock = call.Pos()
						case name.Name == "recordOfficeProof" && len(call.Args) == 1 && fmt.Sprint(call.Args[0]) == "true":
							record = call.Pos()
						}
					}
				}
				return true
			})
		}
	}
	if lock == token.NoPos || record == token.NoPos || record < lock {
		t.Errorf("RunCore: the lock checked at %d, its record written at %d", lock, record)
	}

	// A real test copy: its port and its own folder, never an office's. Its start writes nothing, its commands read
	// its own keys, its quit writes nothing.
	homeFolder, copyFolder := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(homeFolder, "hook-key"), "home-key-fake\n")
	writeFile(t, filepath.Join(copyFolder, "hook-key"), "copy-key-fake\n")
	stand := newOfficeStandInFor(t, nil)
	onPort(t, stand.port)
	asHome(t, homeFolder)
	if err := useSupportFolderWith([]string{"serve"}, envOf(copyFolder)); err != nil || supportDir != copyFolder {
		t.Fatalf("the copy's start: %v, %q", err, supportDir)
	}
	recordOfficeProof(true)
	forgetOfficeProof()
	for _, folder := range []string{homeFolder, copyFolder} {
		if _, err := os.Lstat(filepath.Join(folder, officeProofName)); !os.IsNotExist(err) {
			t.Errorf("a test copy wrote a record in %s: %v", folder, err)
		}
	}
	asHome(t, homeFolder)
	if err := useSupportFolderWith([]string{"run", "claude"}, envOf(copyFolder)); err != nil {
		t.Fatal(err)
	}
	*reads = nil
	if key, err := officeKey(hookKeyFile, stand.port); err != nil || key != "copy-key-fake" || !slices.Equal(*reads, []string{filepath.Join(copyFolder, "hook-key")}) {
		t.Errorf("the copy's launcher: %q %v, read %q", key, err, *reads)
	}
	if client := officeClient(stand.port, http.DefaultClient); client != http.DefaultClient {
		t.Error("a test copy's sends go through the office's proof")
	}
	askRunningToShowOffice(stand.port)
	if sent := stand.take(); !slices.Equal(sent, []string{raisePath + " " + hookKeyHeader + "=copy-key-fake"}) {
		t.Errorf("the copy's hand-over sent %q", sent)
	}
	supportDecided.Store(nil)
	asHome(t, homeFolder)
	if key, err := hookKeyFor(stand.port, envOf(copyFolder), os.ReadFile); err != nil || key != "copy-key-fake" {
		t.Errorf("the copy's hook: %q %v", key, err)
	}

	// Without the instance lock, another office's record stays; with it, the start's own takes its place.
	shared := t.TempDir()
	other := randomSecret(t)
	writeRecord(t, shared, 7797, other)
	asHome(t, shared)
	onDefaultPort(t)
	supportDecided.Store(&supportDecision{port: Port, found: shared})
	recordOfficeProof(false)
	if record, err := readOfficeProof(shared); err != nil || record.Port != 7797 || record.Secret != hex.EncodeToString(other) {
		t.Errorf("a 7710 start without the lock: %+v %v", record, err)
	}
	if err := officeKeyRefusal(Port); err == nil || !strings.Contains(err.Error(), "the office's on port 7797") {
		t.Errorf("7710's command beside another office's record: %v", err)
	}
	onPort(t, 7797)
	supportDecided.Store(&supportDecision{port: Port, found: shared})
	recordOfficeProof(false)
	if record, err := readOfficeProof(shared); err != nil || record.Port != 7797 || record.Secret == hex.EncodeToString(other) || officeProofSecret.Load() == nil {
		t.Errorf("the office on 7797 again, its own record without the lock: %+v %v", record, err)
	}
	forgetOfficeProof()
	onDefaultPort(t)
	supportDecided.Store(&supportDecision{port: Port, found: shared})
	recordOfficeProof(true)
	if record, err := readOfficeProof(shared); err != nil || record.Port != Port || record.Secret != "" {
		t.Errorf("a 7710 start with the lock, after 7797 quit: %+v %v", record, err)
	}
	if err := officeKeyRefusal(Port); err != nil {
		t.Errorf("7710's command once 7710 took its folder back: %v", err)
	}
}

// farEndAs is a connection whose far end reads as far: what both listeners on a shared port have (Windows), or, for a
// row, a connection that ends where it wasn't dialed.
type farEndAs struct {
	net.Conn
	far net.Addr
}

func (c *farEndAs) RemoteAddr() net.Addr { return c.far }

// sharedPortDial stands in for officeProofDial on a port two listeners share (Windows, SO_REUSEADDR), where either may
// take a connection: each dial reaches the next of targets in turn, its far end read as the address dialed.
func sharedPortDial(t *testing.T, targets ...string) {
	t.Helper()
	saved := officeProofDial
	t.Cleanup(func() { officeProofDial = saved })
	var mu sync.Mutex
	next := 0
	officeProofDial = func(ctx context.Context, address string) (net.Conn, error) {
		mu.Lock()
		target := targets[next%len(targets)]
		next++
		mu.Unlock()
		conn, err := (&net.Dialer{Timeout: officeProofWait}).DialContext(ctx, "tcp", target)
		if err != nil {
			return nil, err
		}
		far, err := net.ResolveTCPAddr("tcp", address)
		if err != nil {
			conn.Close()
			return nil, err
		}
		return &farEndAs{Conn: conn, far: far}, nil
	}
}

// sharedOffice is the office on port as a shared port's other listener sees it: it answers the challenge for
// 127.0.0.1:port (where the command dialed it) under secret, and keeps every key it was sent with whether the connection
// it came over had answered a challenge first. With redirect, a key's request is answered 307 elsewhere; with closing,
// each answer to a key's request ends its connection, as a stream that ends does.
type sharedOffice struct {
	mu       sync.Mutex
	proved   map[string]bool
	sent     []string
	address  string
	redirect bool
	closing  bool
}

func (o *sharedOffice) take() []string {
	o.mu.Lock()
	defer o.mu.Unlock()
	sent := o.sent
	o.sent = nil
	return sent
}

func newSharedOffice(t *testing.T, secret []byte, port int) *sharedOffice {
	t.Helper()
	o := &sharedOffice{proved: map[string]bool{}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		o.mu.Lock()
		defer o.mu.Unlock()
		if challenge, err := hex.DecodeString(r.URL.Query().Get("challenge")); r.URL.Path == officeProofPath && err == nil {
			o.proved[r.RemoteAddr] = true
			fmt.Fprint(w, hex.EncodeToString(officeProofAnswer(secret, port, fmt.Sprintf("127.0.0.1:%d", port), connectionEnd(r.RemoteAddr), challenge)))
			return
		}
		for _, header := range []string{hookKeyHeader, selftestKeyHeader} {
			if value := r.Header.Get(header); value != "" {
				over := "unproved"
				if o.proved[r.RemoteAddr] {
					over = "proved"
				}
				o.sent = append(o.sent, r.URL.Path+" "+header+"="+value+" "+over)
			}
		}
		if o.redirect {
			http.Redirect(w, r, raisePath+"?again=1", http.StatusTemporaryRedirect)
			return
		}
		if o.closing {
			w.Header().Set("Connection", "close")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	t.Cleanup(server.Close)
	o.address = strings.TrimPrefix(server.URL, "http://")
	return o
}

// RT126CLISUPPORTR2 O1′: a key goes to an office on a port of its own only over a connection that answered a challenge
// itself. On a shared port (Windows), the challenge's connection reaching the office and the key's the other
// listener: the other listener gets nothing, whichever command sends (the hand-over, setup's two, the launcher's
// client, the hook's). Both reaching the office: the key arrives over the connection that proved itself, and a second
// request on that client too. A key's request answered with a redirect is never followed.
func TestAKeyGoesOnlyOverAConnectionThatProvedItself(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	folder := t.TempDir()
	asHome(t, folder)
	writeFile(t, hookKeyFile, "office-key-fake\n")
	writeFile(t, selftestKeyFile, "office-check-fake\n")
	secret := randomSecret(t)
	other := newOfficeStandInFor(t, nil) // the other listener, at 127.0.0.1:P itself
	p := other.port
	office := newSharedOffice(t, secret, p)
	writeRecord(t, folder, p, secret)
	onPort(t, p)
	supportDecided.Store(&supportDecision{port: p, found: folder})
	otherAddress := fmt.Sprintf("127.0.0.1:%d", p)
	saved := officeProofWait
	t.Cleanup(func() { officeProofWait = saved })
	officeProofWait = 500 * time.Millisecond

	sends := map[string]func(){
		"the hand-over": func() { askRunningToShowOffice(p) },
		"setup's check": func() {
			_, _ = setupClient{base: setupBase(), http: &http.Client{Timeout: 2 * time.Second}}.send(http.MethodGet, "/setup/selftest")
		},
		"setup's open": func() { _, _, _ = askRunningToShowSettings(setupBase()) },
		"the launcher's client": func() {
			key, err := officeKey(hookKeyFile, p)
			if err != nil {
				t.Errorf("the launcher's gate: %v", err)
				return
			}
			request, _ := http.NewRequest(http.MethodPost, setupBase()+raisePath, nil)
			request.Header.Set(hookKeyHeader, key)
			if response, err := officeClient(p, http.DefaultClient).Do(request); err == nil {
				response.Body.Close()
			}
		},
		"the hook's client": func() {
			if _, err := hookKeyFor(p, envOf(""), os.ReadFile); err != nil {
				t.Errorf("the hook's gate: %v", err)
				return
			}
			request, _ := http.NewRequest(http.MethodPost, setupBase()+"/hook", nil)
			request.Header.Set(hookKeyHeader, "office-key-fake")
			if response, err := hookClient(p, envOf(""), &http.Client{Timeout: time.Second}).Do(request); err == nil {
				response.Body.Close()
			}
		},
	}
	for what, send := range sends {
		// The challenge's connection (each command's gate, before it reads a key) to the office, the key's to the
		// other listener.
		sharedPortDial(t, office.address, otherAddress)
		send()
		if sent := other.take(); len(sent) > 0 {
			t.Errorf("%s: the other listener on the shared port got %q", what, sent)
		}
		if sent := office.take(); len(sent) > 0 {
			t.Errorf("%s: the office got %q over the other listener's turn", what, sent)
		}
		// Every connection reaching the office: the key arrives, over a proved one.
		sharedPortDial(t, office.address)
		send()
		sent := office.take()
		if len(sent) != 1 || !strings.HasSuffix(sent[0], "-fake proved") {
			t.Errorf("%s: the office got %q, want the key once over a proved connection", what, sent)
		}
		if sent := other.take(); len(sent) > 0 {
			t.Errorf("%s: the other listener got %q", what, sent)
		}
	}

	// One client, two requests: each over a connection that proved itself.
	sharedPortDial(t, office.address)
	client := officeClient(p, http.DefaultClient)
	for range 2 {
		request, _ := http.NewRequest(http.MethodPost, setupBase()+raisePath, nil)
		request.Header.Set(hookKeyHeader, "office-key-fake")
		if response, err := client.Do(request); err != nil {
			t.Fatal(err)
		} else {
			response.Body.Close()
		}
	}
	if sent := office.take(); !slices.Equal(sent, []string{raisePath + " " + hookKeyHeader + "=office-key-fake proved", raisePath + " " + hookKeyHeader + "=office-key-fake proved"}) {
		t.Errorf("two requests: %q", sent)
	}
	// Anything but 127.0.0.1:P is never dialed for the key.
	if response, err := client.Get("http://localhost:" + strconv.Itoa(p) + raisePath); err == nil {
		response.Body.Close()
		t.Error("the client reached localhost")
	}
	// A redirect is never followed.
	office.redirect = true
	askRunningToShowOffice(p)
	if sent := office.take(); len(sent) != 1 {
		t.Errorf("a redirected hand-over: %q, want one request", sent)
	}
}

// RT126CLISUPPORTR2 O2′: a second decision in one process (attach and tmux decide again after main) keeps the folder
// this home finds, so a named office's key that is the home's by another name stays unread.
func TestASecondDecisionKeepsTheFolderThisHomeFinds(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	reads := seeKeyReads(t)
	homeFolder, named := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(homeFolder, "hook-key"), "home-key-fake\n")
	if err := os.Link(filepath.Join(homeFolder, "hook-key"), filepath.Join(named, "hook-key")); err != nil {
		t.Fatal(err)
	}
	secret := randomSecret(t)
	office := newOfficeStandInFor(t, secret)
	writeRecord(t, named, office.port, secret)
	asHome(t, homeFolder)
	onPort(t, office.port)
	env := envOf(named)
	for _, decision := range []string{"main's", "attach's, after main's"} {
		if err := useSupportFolderFor(office.port, env); err != nil || supportDir != named {
			t.Fatalf("%s decision: %v, %q", decision, err, supportDir)
		}
		if found := foundFolder(); found != homeFolder {
			t.Errorf("%s decision: found %q, want the home's", decision, found)
		}
		*reads = nil
		if key, err := officeKey(hookKeyFile, office.port); err == nil || key != "" || len(*reads) != 0 || !strings.Contains(err.Error(), "by another name") {
			t.Errorf("%s decision: the home's key by another name: %q %v, read %q", decision, key, err, *reads)
		}
	}
	if sent := office.take(); len(sent) > 0 {
		t.Errorf("sent %q", sent)
	}
}

// RT126CLISUPPORTR2 O3′: a test copy's folder with anything named office-proof in it is an office's (a real test copy
// never writes one): its commands read and send nothing, and say that a folder holding an office's record is never
// taken as a test copy's.
func TestATestCopysFolderWithARecordInItIsLockedOutInWords(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	reads := seeKeyReads(t)
	homeFolder, copyFolder := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(copyFolder, "hook-key"), "copy-key-fake\n")
	if err := os.Mkdir(filepath.Join(copyFolder, officeProofName), 0o700); err != nil {
		t.Fatal(err)
	}
	stand := newOfficeStandInFor(t, nil)
	asHome(t, homeFolder)
	onPort(t, stand.port)
	if err := useSupportFolderWith([]string{"run", "claude"}, envOf(copyFolder)); err != nil {
		t.Fatal(err)
	}
	if d := supportDecided.Load(); d == nil || d.test {
		t.Fatalf("decided %+v, want an office's folder", d)
	}
	key, err := officeKey(hookKeyFile, stand.port)
	if err == nil || key != "" || len(*reads) != 0 || !strings.Contains(err.Error(), "never as a test copy's") || !strings.Contains(err.Error(), "can't be read") {
		t.Errorf("the copy's launcher: %q %v, read %q", key, err, *reads)
	}
	// Its start can't write its own record over it either: its commands stay refused.
	recordOfficeProof(true)
	if info, err := os.Lstat(filepath.Join(copyFolder, officeProofName)); err != nil || !info.IsDir() {
		t.Errorf("the planted name: %v", err)
	}
	if _, err := officeKey(hookKeyFile, stand.port); err == nil {
		t.Error("the copy's launcher, after its start")
	}
	if sent := stand.take(); len(sent) > 0 {
		t.Errorf("sent %q", sent)
	}
}

// RT126CLISUPPORTR2 O4′ (M7): a connection whose far end isn't the address dialed proves nothing, even with an answer
// that fits the ends it reports.
func TestAConnectionThatEndsElsewhereProvesNothing(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	folder := t.TempDir()
	asHome(t, folder)
	writeFile(t, hookKeyFile, "office-key-fake\n")
	secret := randomSecret(t)
	const elsewhere = "127.0.0.1:1"
	var p int
	p, asked := prover(t, func(r *http.Request, challenge []byte) string {
		return hex.EncodeToString(officeProofAnswer(secret, p, elsewhere, connectionEnd(r.RemoteAddr), challenge))
	})
	writeRecord(t, folder, p, secret)
	onPort(t, p)
	supportDecided.Store(&supportDecision{port: p, found: folder})
	saved := officeProofDial
	t.Cleanup(func() { officeProofDial = saved })
	officeProofDial = func(ctx context.Context, address string) (net.Conn, error) {
		conn, err := saved(ctx, address)
		if err != nil {
			return nil, err
		}
		far, _ := net.ResolveTCPAddr("tcp", elsewhere)
		return &farEndAs{Conn: conn, far: far}, nil
	}
	if key, err := officeKey(hookKeyFile, p); err == nil || key != "" {
		t.Errorf("a connection that ends elsewhere: %q %v", key, err)
	}
	if asked() != 0 {
		t.Error("the challenge went over a connection that ends elsewhere")
	}
}

// shortProof makes a command wait half a second for a proof's answer, for the row; put back after.
func shortProof(t *testing.T) {
	t.Helper()
	saved := officeProofWait
	t.Cleanup(func() { officeProofWait = saved })
	officeProofWait = 500 * time.Millisecond
}

// officeOnASharedPort is the office on a port of its own, P, in folder, as a shared port shows it (Windows): the office
// itself, reached only through officeProofDial (sharedPortDial), and the other listener, at 127.0.0.1:P itself, which
// can't answer a challenge. This run's folder is decided as that office's, for P.
func officeOnASharedPort(t *testing.T, folder string) (office *sharedOffice, other *officeStandIn, otherAddress string) {
	t.Helper()
	secret := randomSecret(t)
	other = newOfficeStandInFor(t, nil)
	office = newSharedOffice(t, secret, other.port)
	writeRecord(t, folder, other.port, secret)
	onPort(t, other.port)
	supportDecided.Store(&supportDecision{port: other.port, found: folder, dir: folder})
	return office, other, fmt.Sprintf("127.0.0.1:%d", other.port)
}

// RT126CLISUPPORTR3 N1 (the reviewer's probe, made a row): one client, its kept connection gone between two requests
// (as when the office's stream ends): the second request's connection proves itself anew, not only the first. On a
// shared port, the first dial reaching the office and the second the other listener, the second request fails and
// the other listener gets nothing; every dial reaching the office, both requests arrive, each over a connection that
// proved itself.
func TestAClientProvesEveryConnectionItOpensNotOnlyItsFirst(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	shortProof(t)
	folder := t.TempDir()
	asHome(t, folder)
	office, other, otherAddress := officeOnASharedPort(t, folder)
	send := func(client *http.Client) error {
		request, _ := http.NewRequest(http.MethodPost, setupBase()+raisePath, nil)
		request.Header.Set(hookKeyHeader, "office-key-fake")
		response, err := client.Do(request)
		if err == nil {
			response.Body.Close()
		}
		return err
	}
	want := raisePath + " " + hookKeyHeader + "=office-key-fake proved"

	sharedPortDial(t, office.address, otherAddress)
	client := officeClient(other.port, http.DefaultClient)
	if err := send(client); err != nil {
		t.Fatalf("the first request, its connection the office's: %v", err)
	}
	client.CloseIdleConnections()
	if err := send(client); err == nil || !strings.Contains(err.Error(), errProofNoAnswer.Error()) {
		t.Errorf("the second request, its connection the other listener's: %v, want %q", err, errProofNoAnswer)
	}
	if sent := other.take(); len(sent) > 0 {
		t.Errorf("the other listener got %q across the reconnect", sent)
	}
	if sent := office.take(); !slices.Equal(sent, []string{want}) {
		t.Errorf("the office got %q, want the first request's key alone, over a proved connection", sent)
	}

	sharedPortDial(t, office.address)
	client = officeClient(other.port, http.DefaultClient)
	for i := range 2 {
		if err := send(client); err != nil {
			t.Fatalf("request %d, every connection the office's: %v", i+1, err)
		}
		client.CloseIdleConnections()
	}
	if sent := office.take(); !slices.Equal(sent, []string{want, want}) {
		t.Errorf("two requests on two connections: %q, want each over a connection that proved itself", sent)
	}
	if sent := other.take(); len(sent) > 0 {
		t.Errorf("the other listener got %q", sent)
	}
}

// RT126CLISUPPORTR3 N1: the launcher's /launcher stream, run for real (serveDeck), ends once, and its reconnect's
// connection lands on the other listener of a shared port: that listener gets nothing, and the stream comes back over
// a connection that proved itself. The dials in turn: the gate's and the stream's to the office; the gate's to the
// office and the reconnect's to the other listener (refused); the gate's and the stream's to the office again.
func TestTheLaunchersStreamProvesItselfAgainAtEachReconnect(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	shortProof(t)
	folder := t.TempDir()
	asHome(t, folder)
	writeFile(t, hookKeyFile, "office-key-fake\n")
	office, other, otherAddress := officeOnASharedPort(t, folder)
	office.closing = true
	sharedPortDial(t, office.address, office.address, office.address, otherAddress)
	var mu sync.Mutex
	waits := 0
	stopped := make(chan struct{})
	savedReconnects := launcherReconnects
	t.Cleanup(func() { launcherReconnects = savedReconnects })
	launcherReconnects = func() bool {
		mu.Lock()
		defer mu.Unlock()
		waits++
		select {
		case <-stopped:
			return false
		default:
		}
		return waits < 3
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		serveDeck("desk-fake", Claude, folder, "", "", false, nil, "", func() {}, io.Discard, nil, nil, func() {})
	}()
	// Before anything above is put back, the stream has ended for good.
	t.Cleanup(func() {
		close(stopped)
		select {
		case <-done:
		case <-time.After(30 * time.Second):
			panic("serveDeck didn't end")
		}
	})
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("the stream didn't end after three connections")
	}
	if sent := other.take(); len(sent) > 0 {
		t.Errorf("the other listener got %q across the stream's reconnect", sent)
	}
	want := "/launcher " + hookKeyHeader + "=office-key-fake proved"
	if sent := office.take(); !slices.Equal(sent, []string{want, want}) {
		t.Errorf("the office got %q, want the stream twice, each over a connection that proved itself", sent)
	}
}

// RT126CLISUPPORTR3 O1 (the reviewer's TestProbeRT3RecordWriteFails, made a row): a record a start can't write (a full
// disk) stops it, in words, when it's the office on a port of its own (it couldn't prove itself), or when the folder
// holds no record at all, as at 7710's first start of this build (a folder with none, named for another port from
// another home, would be a test copy's, its key sent there unproved). With a record there already, which the failed
// write leaves whole, 7710's start says so and goes on, and that folder named for P sends nothing. RunApp, RunServer
// and RunCore stop on the refusal.
func TestARecordThatCantBeWrittenStopsTheStartOrKeepsTheOneThere(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	shortProof(t)
	reads := seeKeyReads(t)
	refuse := func(path string) error {
		if filepath.Base(path) == officeProofName {
			return errors.New("no space left on device")
		}
		return nil
	}
	refusing := func(f func()) {
		privateWriteRefused.Store(&refuse)
		defer privateWriteRefused.Store(nil)
		f()
	}

	// 7710's first start of this build: no record, and none written: it stops.
	mainFolder := t.TempDir()
	writeFile(t, filepath.Join(mainFolder, "hook-key"), "main-key-fake\n")
	asHome(t, mainFolder)
	onDefaultPort(t)
	supportDecided.Store(&supportDecision{port: Port, found: mainFolder, dir: mainFolder})
	var err error
	refusing(func() { err = recordOfficeProof(true) })
	if err == nil || !strings.Contains(err.Error(), "so it didn't start") || !strings.Contains(err.Error(), "no space left on device") {
		t.Errorf("7710's first start, its record unwritten: %v, want it stopped in words", err)
	}
	if _, statErr := os.Lstat(filepath.Join(mainFolder, officeProofName)); !os.IsNotExist(statErr) {
		t.Errorf("a record after the failed write: %v", statErr)
	}

	// 7710's later start: its record from before stays whole, and the start goes on, saying so.
	recordOfficeProof(true)
	said := capturedStderr(t, func() { refusing(func() { err = recordOfficeProof(true) }) })
	if record, readErr := readOfficeProof(mainFolder); err != nil || readErr != nil || record.Port != Port || !strings.Contains(said, "stays as it was") {
		t.Errorf("7710's later start, its record unwritten: %v; record %+v %v; said %q", err, record, readErr, said)
	}
	// That folder, named for P from another home, is an office's: nothing read, nothing sent.
	stranger := newOfficeStandInFor(t, nil)
	asHome(t, t.TempDir())
	onPort(t, stranger.port)
	if err := useSupportFolderFor(stranger.port, envOf(mainFolder)); err != nil {
		t.Fatal(err)
	}
	*reads = nil
	if key, err := officeKey(hookKeyFile, stranger.port); supportDecided.Load().test || key != "" || err == nil || len(*reads) > 0 {
		t.Errorf("7710's folder named for P: test copy %v, key %q, read %q, %v", supportDecided.Load().test, key, *reads, err)
	}
	askRunningToShowOffice(stranger.port)
	if sent := stranger.take(); len(sent) > 0 {
		t.Errorf("the stand-in on P was sent %q", sent)
	}

	// The office on a port of its own: it stops, with no secret kept, whether a record was there or not.
	own := t.TempDir()
	asHome(t, own)
	onPort(t, 7791)
	for _, before := range []bool{false, true} {
		if before {
			writeRecord(t, own, 7791, randomSecret(t))
		}
		if err := useSupportFolderFor(7791, envOf("")); err != nil {
			t.Fatal(err)
		}
		refusing(func() { err = recordOfficeProof(true) })
		if err == nil || !strings.Contains(err.Error(), "so it didn't start") || officeProofSecret.Load() != nil {
			t.Errorf("the office on 7791 (a record before: %v), its record unwritten: %v, secret kept %v", before, err, officeProofSecret.Load() != nil)
		}
	}

	// Each start stops on it: `if err := recordOfficeProof(…); err != nil { …; return … }`.
	stops := map[string]int{}
	for _, name := range []string{"app.go", "core_darwin.go"} {
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				// Every function that writes a record is named, stopping on it or not.
				if call, ok := n.(*ast.CallExpr); ok {
					if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "recordOfficeProof" {
						stops[fn.Name.Name] += 0
					}
				}
				stmt, ok := n.(*ast.IfStmt)
				if !ok || stmt.Init == nil {
					return true
				}
				assign, ok := stmt.Init.(*ast.AssignStmt)
				if !ok || len(assign.Rhs) != 1 {
					return true
				}
				if call, ok := assign.Rhs[0].(*ast.CallExpr); ok {
					if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "recordOfficeProof" && returnsOrExits(stmt.Body) {
						stops[fn.Name.Name]++
					}
				}
				return true
			})
		}
	}
	if !maps.Equal(stops, map[string]int{"RunApp": 1, "RunServer": 1, "RunCore": 1}) {
		t.Errorf("the starts that stop on a record they can't write: %v, want RunApp, RunServer and RunCore, once each", stops)
	}
}

// RT126CLISUPPORTR3 O3: a start without the folder's instance lock (a home whose files can't be locked) leaves another
// office's record as it is, and no start can take the folder back then: its words, and those of 7710's commands that
// refuse beside it, say to remove the record by hand.
func TestAStartWithoutTheLockSaysHowToTakeTheFolderBackByHand(t *testing.T) {
	isolate(t)
	keepOfficeProof(t)
	shared := t.TempDir()
	writeRecord(t, shared, 7797, randomSecret(t))
	asHome(t, shared)
	onDefaultPort(t)
	supportDecided.Store(&supportDecision{port: Port, found: shared, dir: shared})
	byHand := "If Smolcorp says it has no instance lock when it starts, remove " + officeProofName + " from that folder (" + shared + ") by hand"
	said := capturedStderr(t, func() {
		if err := recordOfficeProof(false); err != nil {
			t.Errorf("a start without the lock: %v", err)
		}
	})
	if !strings.Contains(said, "commands with this folder aimed at port") || !strings.Contains(said, byHand) {
		t.Errorf("a start without the lock said %q, want %q", said, byHand)
	}
	err := officeKeyRefusal(Port)
	if err == nil || !strings.Contains(err.Error(), "start Smolcorp on port") || !strings.Contains(err.Error(), byHand) {
		t.Errorf("7710's command beside another office's record: %v, want %q", err, byHand)
	}
}
