//go:build !windows

package desktop

import (
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// `smolcorp gm` finds the core's desk-start socket where the core listens (deskStartSocket): in the support folder,
// or, when that path is too long for a socket, the one in tmux's folder; "" when that one isn't the only one.
func TestTheGMsCLIFindsTheCoresHandoverSocket(t *testing.T) {
	saved, savedFolder := supportDir, hireSocketFolder
	t.Cleanup(func() { supportDir, hireSocketFolder = saved, savedFolder })
	office := portFromEnvironment("")
	if got, want := GMHandoverSocket(office), filepath.Join(supportDir, "desk-start"); len(want) <= maxSocketPath && got != want {
		t.Errorf("the support folder's socket: %q, want %q", got, want)
	}
	sockets := t.TempDir()
	hireSocketFolder = func() string { return sockets }
	supportDir = filepath.Join(t.TempDir(), strings.Repeat("deep", 30))
	if got := GMHandoverSocket(office); got != "" {
		t.Errorf("none in tmux's folder: %q", got)
	}
	one := filepath.Join(sockets, "smolcorp.desk-start.4242")
	if err := os.WriteFile(one, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := GMHandoverSocket(office); got != one {
		t.Errorf("the one in tmux's folder: %q, want %q", got, one)
	}
	if err := os.WriteFile(filepath.Join(sockets, "smolcorp.desk-start.4343"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := GMHandoverSocket(office); got != "" {
		t.Errorf("two in tmux's folder: %q, want none", got)
	}
}

// handoverStandIn is a core's desk-start socket at path that hands every line it's sent a fake token, and keeps the
// lines.
func handoverStandIn(t *testing.T, path string) func() []string {
	t.Helper()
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
			buf := make([]byte, 512)
			n, _ := conn.Read(buf)
			mu.Lock()
			lines = append(lines, string(buf[:n]))
			mu.Unlock()
			conn.Write([]byte("fake-handed-token-0123456789-abcdefghijkl\n"))
			conn.Close()
		}
	}()
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(lines)
	}
}

// RTGMHAND B1, the command's half: `smolcorp gm` with SMOLCORP_PORT naming another port than the office's, and no test
// copy's folder named, asks the office's core nothing and sends nothing to that port, where whatever listens would get
// the token. A test copy's folder decided for that very port is asked; the office's port is asked with its number on
// the line.
func TestTheGMsCLIAsksForTheTokenOnlyWhereThePortIsTheCoresOwn(t *testing.T) {
	saved := supportDir
	t.Cleanup(func() { supportDir = saved })
	t.Setenv(testSupportVariable, "")
	short := func() string {
		dir, err := os.MkdirTemp("", "hb")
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
		heard = append(heard, r.URL.Path+" "+r.Header.Get(gmTokenHeader))
		mu.Unlock()
		w.WriteHeader(http.StatusOK)
	}))
	defer listener.Close()
	other := listener.Listener.Addr().(*net.TCPAddr).Port
	office := portFromEnvironment("")
	if got := GMHandoverSocket(office); got != filepath.Join(supportDir, "desk-start") {
		t.Errorf("the office's port: %q, want its core's socket", got)
	}
	if got := GMHandoverSocket(other); got != "" {
		t.Errorf("port %d, no test copy's folder: %q, want none (not the office's socket)", other, got)
	}

	// The whole command, as cmd/smolcorp wires it on a Mac, aimed at the other port.
	swap(t, &gm.TokenFromCore, GMTokenFromCore)
	t.Setenv("SMOLCORP_PORT", fmt.Sprint(other))
	for _, name := range []string{"SMOLCORP_GM_TOKEN", "SMOLCORP_GM_START", "SMOLCORP_HIRE_KEY"} {
		t.Setenv(name, "")
	}
	var out, errs bytes.Buffer
	code := gm.Run([]string{"team"}, &out, &errs)
	mu.Lock()
	sent := slices.Clone(heard)
	mu.Unlock()
	if code == 0 || len(officeAsked()) != 0 || len(sent) != 0 {
		t.Errorf("smolcorp gm team on port %d: exit %d %q; the office's core asked %q; the port sent %q", other, code, errs.String(), officeAsked(), sent)
	}

	// The office's own port: its core is asked, told that port.
	if token, err := GMTokenFromCore(office, ""); err != nil || token == "" || !slices.Equal(officeAsked(), []string{fmt.Sprintf("gm %d \n", office)}) {
		t.Errorf("the office's port: %v, asked %q", err, officeAsked())
	}
	// A test copy's folder named, for its own port: that copy's core is asked, told its port; never for the office's.
	copyFolder := short()
	copyAsked := handoverStandIn(t, filepath.Join(copyFolder, "desk-start"))
	t.Setenv(testSupportVariable, copyFolder)
	if token, err := GMTokenFromCore(other, "fake-start-7"); err != nil || token == "" || !slices.Equal(copyAsked(), []string{fmt.Sprintf("gm %d fake-start-7\n", other)}) {
		t.Errorf("a test copy's port: %v, asked %q", err, copyAsked())
	}
	if got := GMHandoverSocket(office); got != "" {
		t.Errorf("a test copy's folder with the office's port: %q, want none", got)
	}
	if len(officeAsked()) != 1 {
		t.Errorf("the office's core was asked %q", officeAsked())
	}
}

// RTGMHANDR1 O-C: a desk-start that is a link is never asked, whichever folder holds it: a test copy's folder whose
// desk-start leads to the office's socket, the office's own, and the one in tmux's folder. The office's core would
// refuse the copy's port anyway (deskstart.go's handOver); the command doesn't even ask.
func TestTheGMsCLINeverAsksThroughALinkedDeskStart(t *testing.T) {
	saved, savedFolder := supportDir, hireSocketFolder
	t.Cleanup(func() { supportDir, hireSocketFolder = saved, savedFolder })
	t.Setenv(testSupportVariable, "")
	short := func() string {
		dir, err := os.MkdirTemp("", "hl")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(dir) })
		return dir
	}
	elsewhere := short()
	officeAsked := handoverStandIn(t, filepath.Join(elsewhere, "office-desk-start"))
	link := func(dir, name string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := os.Symlink(filepath.Join(elsewhere, "office-desk-start"), path); err != nil {
			t.Fatal(err)
		}
		return path
	}

	// A test copy's folder for its own port, its desk-start a link to the office's socket.
	copyFolder := short()
	link(copyFolder, "desk-start")
	t.Setenv(testSupportVariable, copyFolder)
	const copyPort = 47123
	if got := GMHandoverSocket(copyPort); got != "" {
		t.Errorf("a test copy's desk-start that is a link: %q, want none", got)
	}
	if token, err := GMTokenFromCore(copyPort, "fake-start-7"); err == nil || token != "" {
		t.Errorf("a test copy's desk-start that is a link: handed %v (%v)", token != "", err)
	}

	// The office's own folder, its desk-start a link.
	t.Setenv(testSupportVariable, "")
	supportDir = short()
	link(supportDir, "desk-start")
	office := portFromEnvironment("")
	if got := GMHandoverSocket(office); got != "" {
		t.Errorf("the office's desk-start that is a link: %q, want none", got)
	}

	// Too long a path for a socket: the one in tmux's folder, a link.
	sockets := short()
	hireSocketFolder = func() string { return sockets }
	supportDir = filepath.Join(t.TempDir(), strings.Repeat("deep", 30))
	link(sockets, "smolcorp.desk-start.4242")
	if got := GMHandoverSocket(office); got != "" {
		t.Errorf("the one in tmux's folder, a link: %q, want none", got)
	}
	if len(officeAsked()) != 0 {
		t.Errorf("the office's socket was asked through a link: %q", officeAsked())
	}

	// The same folders with the core's own socket in place of the link are asked.
	own := short()
	handoverStandIn(t, filepath.Join(own, "desk-start"))
	supportDir = own
	if got := GMHandoverSocket(office); got != filepath.Join(own, "desk-start") {
		t.Errorf("the office's own socket: %q", got)
	}
}
