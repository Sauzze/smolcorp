//go:build !windows

package desktop

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// RTGMHAND B1, the command's half, for every desk's kind: with SMOLCORP_PORT naming another port than the office's and
// no test copy's folder named, a hire's `smolcorp gm send`, a desk's `smolcorp hook` and `smolcorp api-key-helper`
// ask the office's core nothing, and nothing reaches that port. The office's port, and a test copy's folder decided
// for that very port, are asked, each told its port.
func TestADesksCLIAsksForItsKeysOnlyWhereThePortIsTheCoresOwn(t *testing.T) {
	saved := supportDir
	t.Cleanup(func() { supportDir = saved })
	short := func() string {
		dir, err := os.MkdirTemp("", "hk")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		return dir
	}
	supportDir = short()
	officeAsked := handoverStandIn(t, filepath.Join(supportDir, "desk-start"))
	var heard []string
	var mu sync.Mutex
	listener := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		heard = append(heard, r.URL.Path+" "+r.Header.Get("x-smolcorp-hire-key")+" "+r.Header.Get(hookKeyHeader))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer listener.Close()
	sent := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(heard)
	}
	other := listener.Listener.Addr().(*net.TCPAddr).Port
	office := portFromEnvironment("")

	// As cmd/smolcorp wires it on a Mac, a desk with its markers and no key, aimed at the other port.
	swap(t, &gm.KeyFromCore, KeyFromCore)
	swap(t, &gm.TokenFromCore, GMTokenFromCore)
	t.Setenv("SMOLCORP_PORT", fmt.Sprint(other))
	for _, name := range []string{testSupportVariable, "SMOLCORP_GM_TOKEN", "SMOLCORP_GM_START", hireKeyEnvironment, hookKeyEnvironment, hookRelayEnvironment} {
		t.Setenv(name, "")
	}
	t.Setenv(hireStartEnvironment, "fake-start-7")
	t.Setenv(hookStartEnvironment, "fake-start-7")

	var out, errs bytes.Buffer
	if code := gm.Run([]string{"send", "gm", "--text", "Review done.", "--id", "h-001"}, &out, &errs); code == 0 || len(officeAsked()) != 0 || len(sent()) != 0 {
		t.Errorf("hire: smolcorp gm send on port %d: exit %d %q; the office's core asked %q; the port sent %q", other, code, errs.String(), officeAsked(), sent())
	}
	errs.Reset()
	aTab := func(Agent, []byte) (string, string, bool) { return "%1", "", true }
	if why := runHook("claude", other, []byte(`{"hook_event_name":"Stop"}`), aTab, &errs); why != dropNoKey || len(officeAsked()) != 0 || len(sent()) != 0 {
		t.Errorf("hook: smolcorp hook on port %d: %q %q; the office's core asked %q; the port sent %q", other, why, errs.String(), officeAsked(), sent())
	}
	out.Reset()
	errs.Reset()
	if code := runAPIKeyHelper(nil, os.Getenv, other, &out, &errs); code == 0 || out.Len() != 0 || len(officeAsked()) != 0 {
		t.Errorf("api: smolcorp api-key-helper for port %d: exit %d, stdout %q; the office's core asked %q", other, code, out.String(), officeAsked())
	}

	// The office's own port: its core is asked for each kind, told that port.
	want := []string{}
	for _, kind := range []string{gm.KindHire, gm.KindHook, gm.KindAPI} {
		if key, err := KeyFromCore(office, kind, "fake-start-7"); err != nil || key == "" {
			t.Errorf("%s, the office's port: %v", kind, err)
		}
		want = append(want, fmt.Sprintf("%s %d fake-start-7\n", kind, office))
	}
	if key, err := hookKeyFor(office, os.Getenv, os.ReadFile); err != nil || key == "" {
		t.Errorf("hook, the office's port: %v", err)
	}
	out.Reset()
	if code := runAPIKeyHelper(nil, os.Getenv, office, &out, &errs); code != 0 || out.Len() == 0 {
		t.Errorf("api, the office's port: exit %d", code)
	}
	want = append(want, fmt.Sprintf("hook %d fake-start-7\n", office), fmt.Sprintf("api %d fake-start-7\n", office))
	if !slices.Equal(officeAsked(), want) {
		t.Errorf("the office's core was asked %q, want %q", officeAsked(), want)
	}
	// A test copy's folder named, for its own port: that copy's core is asked, told its port; never for the office's.
	copyFolder := short()
	copyAsked := handoverStandIn(t, filepath.Join(copyFolder, "desk-start"))
	t.Setenv(testSupportVariable, copyFolder)
	if key, err := hookKeyFor(other, os.Getenv, os.ReadFile); err != nil || key == "" {
		t.Errorf("hook, a test copy's port: %v", err)
	}
	out.Reset()
	if code := runAPIKeyHelper(nil, os.Getenv, other, &out, &errs); code != 0 || out.Len() == 0 {
		t.Errorf("api, a test copy's port: exit %d", code)
	}
	if key, err := KeyFromCore(other, gm.KindHire, "fake-start-7"); err != nil || key == "" {
		t.Errorf("hire, a test copy's port: %v", err)
	}
	if got, want := copyAsked(), []string{fmt.Sprintf("hook %d fake-start-7\n", other), fmt.Sprintf("api %d fake-start-7\n", other), fmt.Sprintf("hire %d fake-start-7\n", other)}; !slices.Equal(got, want) {
		t.Errorf("a test copy's core was asked %q, want %q", got, want)
	}
	if key, err := KeyFromCore(office, gm.KindHook, "fake-start-7"); err == nil || key != "" {
		t.Errorf("a test copy's folder with the office's port: asked, %q", key)
	}
	if len(officeAsked()) != len(want) || len(sent()) != 0 {
		t.Errorf("the office's core was asked %q, the port sent %q", officeAsked(), sent())
	}
}

// portBoundCore is a stand-in core's desk-start socket that acts as the real one for kind: it hands key over for its
// own port alone, and refuses any other with the real words. It keeps the lines it was sent.
func portBoundCore(t *testing.T, kind, own, key string) (string, func() []string) {
	t.Helper()
	dir, err := os.MkdirTemp("", "hp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	listener, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	var mu sync.Mutex
	var lines []string
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			line, _ := bufio.NewReader(conn).ReadString('\n')
			mu.Lock()
			lines = append(lines, line)
			mu.Unlock()
			answer := handoverNotThisPort
			if words := strings.Fields(line); len(words) >= 2 && words[0] == kind && words[1] == own {
				answer = key
			}
			conn.Write([]byte(answer + "\n"))
			conn.Close()
		}
	}()
	return path, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(lines)
	}
}

// RTGMHAND B1's stand-in, for the API key: `smolcorp api-key-helper` names the port it asks for, and a core that acts
// as the real one (it serves the office's port and refuses any other) gives it nothing for another: nothing on its
// standard output, the core's words without their "no: " on stderr. A core serving that port itself hands it over.
func TestOnAMacTheAPIKeyHelpersLineNamesItsPort(t *testing.T) {
	const fakeAPIKey = "fake-api-key-for-the-port-row-0123456789"
	office, other := portFromEnvironment(""), portFromEnvironment("")+1
	path, asked := portBoundCore(t, gm.KindAPI, strconv.Itoa(office), fakeAPIKey)
	swap(t, &gm.KeyFromCore, func(port int, kind, startID string) (string, error) {
		return gm.AskCore(path, kind, port, startID)
	})
	marker := func(string) string { return "fake-start-7" }
	var out, errs bytes.Buffer
	code := runAPIKeyHelper(nil, marker, other, &out, &errs)
	if code != 1 || out.Len() != 0 || !strings.Contains(errs.String(), ": the ask doesn't name the port") || strings.Contains(errs.String(), "no: ") {
		t.Errorf("for port %d: exit %d, stdout %q, stderr %q", other, code, out.String(), errs.String())
	}
	if got := asked(); !slices.Equal(got, []string{fmt.Sprintf("api %d fake-start-7\n", other)}) {
		t.Errorf("the core was sent %q", got)
	}
	path, _ = portBoundCore(t, gm.KindAPI, strconv.Itoa(other), fakeAPIKey)
	out.Reset()
	if code := runAPIKeyHelper(nil, marker, other, &out, &errs); code != 0 || out.String() != fakeAPIKey+"\n" {
		t.Errorf("the core serving port %d: exit %d", other, code)
	}
}

// RTDESKKEYS O1, the CLI's side: a key shorter than any `smolcorp` takes (gm.KeyShortest), from a core that handed it
// anyway, is neither printed nor said on `smolcorp api-key-helper`'s stderr, which Claude Code may show or log.
func TestTheAPIKeyHelperNeverSaysAShortKey(t *testing.T) {
	office := portFromEnvironment("")
	marker := func(string) string { return "fake-start-7" }
	for _, n := range []int{1, 20, gm.KeyShortest - 1, gm.KeyShortest} {
		key := "fake-api-" + strings.Repeat("Q", max(0, n-9))
		key = key[len(key)-n:]
		path, _ := portBoundCore(t, gm.KindAPI, strconv.Itoa(office), key)
		swap(t, &gm.KeyFromCore, func(port int, kind, startID string) (string, error) {
			return gm.AskCore(path, kind, port, startID)
		})
		var out, errs bytes.Buffer
		code := runAPIKeyHelper(nil, marker, office, &out, &errs)
		if n == gm.KeyShortest {
			if code != 0 || out.String() != key+"\n" || errs.Len() != 0 {
				t.Errorf("a %d-character key: exit %d, stdout has it %v, stderr %q", n, code, out.String() == key+"\n", errs.String())
			}
			continue
		}
		said := strings.TrimSuffix(strings.TrimPrefix(errs.String(), "smolcorp api-key-helper: "), "\n")
		if code != 1 || out.Len() != 0 || !strings.HasSuffix(said, ": its answer isn't one.") || strings.Contains(said, ": "+key) {
			t.Errorf("a %d-character key: exit %d, stdout has it %v, stderr %q", n, code, strings.Contains(out.String(), key), errs.String())
		}
	}
}
