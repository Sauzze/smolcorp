//go:build !windows

package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// RT126TESTCOPY-SETUPR2 B1: under SMOLCORP_TEST_SETUP=1, scripts/test-copy.sh keeps the copy's folder (its hook and
// settings, which the tester runs outside any sandbox, among it) in the checkout's build/, where desks on the
// checkout's worktrees can't write: a new folder of its own, 0700, made under build/'s real path; a build/ that leads
// out of the checkout, a path that holds a character the hook's command can't carry, or one too deep for the copy's
// sockets, is refused and leaves nothing. RT126TESTCOPY-SETUPR1 N1 and R2 N1: the link is taken off the disk the
// moment the copy writes it, and only the copy's own is ever shown. Only the script's own pieces run, by bash, never
// the script itself (it builds an app).

// socketCheck is test_setup_support's socket-length check, as the script has it: a row gives it another limit, as
// the test's own temp folders are deeper than a tester's checkout.
const socketCheck = "if (( ${#made} + 12 > 103 )); then"

// withSocketLimit is piece with the socket-length check's limit made limit.
func withSocketLimit(t *testing.T, piece string, limit int) string {
	t.Helper()
	if strings.Count(piece, socketCheck) != 1 {
		t.Fatalf("test_setup_support has no %q: update this test", socketCheck)
	}
	return strings.Replace(piece, socketCheck, fmt.Sprintf("if (( ${#made} + 12 > %d )); then", limit), 1)
}

// testCopyScriptPiece is the text of scripts/test-copy.sh from the line starting with from to the first end after it.
func testCopyScriptPiece(t *testing.T, from, end string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "scripts", "test-copy.sh"))
	if err != nil {
		t.Fatal(err)
	}
	script := string(data)
	start := strings.Index(script, from)
	stop := strings.Index(script[max(start, 0):], end)
	if start < 0 || stop < 0 {
		t.Fatalf("test-copy.sh has no %q ending with %q: update this test", from, end)
	}
	return script[start : start+stop+len(end)]
}

// testCopyPieceCommand is bash running piece then then, with temp as TMPDIR.
func testCopyPieceCommand(piece, then, temp string, env ...string) (*exec.Cmd, *strings.Builder, *strings.Builder) {
	cmd := exec.Command("/bin/bash", "-c", "set -euo pipefail\n"+piece+"\n"+then)
	cmd.Env = append([]string{"PATH=/usr/bin:/bin", "TMPDIR=" + temp}, env...)
	var out, errs strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errs
	return cmd, &out, &errs
}

// exitStatus is err's exit status, 0 for none.
func exitStatus(t *testing.T, err error) int {
	t.Helper()
	if exit, ok := err.(*exec.ExitError); ok {
		return exit.ExitCode()
	} else if err != nil {
		t.Fatal(err)
	}
	return 0
}

// runTestCopyPiece runs piece then then, by bash, with temp as TMPDIR: what it printed, its errors, and its status.
func runTestCopyPiece(t *testing.T, piece, then, temp string, env ...string) (string, string, int) {
	t.Helper()
	cmd, out, errs := testCopyPieceCommand(piece, then, temp, env...)
	status := exitStatus(t, cmd.Run())
	return strings.TrimSpace(out.String()), strings.TrimSpace(errs.String()), status
}

// testFolder is a new folder of the test's own, and its real path.
func testFolder(t *testing.T) (string, string) {
	t.Helper()
	made, err := os.MkdirTemp("", "t")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(made) })
	real, err := filepath.EvalSymlinks(made)
	if err != nil {
		t.Fatal(err)
	}
	return made, real
}

func TestTheTestCopyScriptKeepsTheSetupFolderInTheCheckoutsBuild(t *testing.T) {
	original := testCopyScriptPiece(t, "test_setup_support() {", "\n}\n")
	// The test's own checkout: its real path is deeper than a tester's, so the socket check's limit is raised where a
	// row isn't about it (and pinned below). TMPDIR is a folder of its own, which must stay empty.
	choose := withSocketLimit(t, original, 1000)
	repo, real := testFolder(t)
	temp, _ := testFolder(t)

	// In the checkout's build/: a new folder each time, under its real path (/var/folders is /private/var/folders on a
	// Mac, RT126TESTCOPY-SETUPR1 O4), 0700, with the port and a name not guessed.
	var made []string
	for range 2 {
		out, errs, status := runTestCopyPiece(t, choose, `test_setup_support "`+repo+`" 7790`, temp)
		if status != 0 || errs != "" {
			t.Fatalf("in the checkout: %d %q %q", status, out, errs)
		}
		info, err := os.Stat(out)
		if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 || filepath.Dir(out) != filepath.Join(real, "build") ||
			!strings.HasPrefix(filepath.Base(out), "test-setup-7790.") || len(filepath.Base(out)) != len("test-setup-7790.")+8 {
			t.Fatalf("the folder %q: %v %v", out, info, err)
		}
		made = append(made, out)
	}
	if made[0] == made[1] {
		t.Errorf("the same folder twice: %q", made[0])
	}
	// Never in the temp folder any more (RT126TESTCOPY-SETUPR2 B1: desks write there).
	if left, _ := os.ReadDir(temp); len(left) != 0 {
		t.Errorf("made in the temp folder: %v", left)
	}

	// The checkout reached through a link: the folder lands where the link leads, which is what the checks read.
	if err := os.Symlink(repo, filepath.Join(temp, "L")); err != nil {
		t.Fatal(err)
	}
	if out, errs, status := runTestCopyPiece(t, choose, `test_setup_support "`+filepath.Join(temp, "L")+`" 7790`, temp); status != 0 || filepath.Dir(out) != filepath.Join(real, "build") {
		t.Errorf("a checkout through a link: %d %q %q", status, out, errs)
	}

	// A build/ that is a link: inside the checkout, the folder lands where it leads; out of it (where a desk could
	// write), refused, and nothing is made there.
	inner, innerReal := testFolder(t)
	if err := os.Mkdir(filepath.Join(inner, "out"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("out", filepath.Join(inner, "build")); err != nil {
		t.Fatal(err)
	}
	if out, errs, status := runTestCopyPiece(t, choose, `test_setup_support "`+inner+`" 7790`, temp); status != 0 || filepath.Dir(out) != filepath.Join(innerReal, "out") {
		t.Errorf("a build/ linked inside the checkout: %d %q %q", status, out, errs)
	}
	outer, _ := testFolder(t)
	away, _ := testFolder(t)
	if err := os.Symlink(away, filepath.Join(outer, "build")); err != nil {
		t.Fatal(err)
	}
	if out, errs, status := runTestCopyPiece(t, choose, `test_setup_support "`+outer+`" 7790`, temp); status == 0 || out != "" || !strings.Contains(errs, "leads out of it") {
		t.Errorf("a build/ linked out of the checkout: %d %q %q", status, out, errs)
	}
	if left, _ := os.ReadDir(away); len(left) != 0 {
		t.Errorf("made out of the checkout: %v", left)
	}

	// A checkout too deep for the copy's sockets, at the script's own limit: refused, and the folder it tried is gone.
	deep := filepath.Join(repo, strings.Repeat("d", 60))
	if err := os.Mkdir(deep, 0o700); err != nil {
		t.Fatal(err)
	}
	if out, errs, status := runTestCopyPiece(t, original, `test_setup_support "`+deep+`" 7790`, temp); status == 0 || out != "" || !strings.Contains(errs, "too long") {
		t.Errorf("a deep checkout: %d %q %q", status, out, errs)
	}
	if left, _ := os.ReadDir(filepath.Join(deep, "build")); len(left) != 0 {
		t.Errorf("left in a deep checkout's build/: %v", left)
	}

	// O4: the socket check counts the real path, /private included, not the checkout's spelling: at a limit the real
	// path just fits, the folder is made; one byte less, it is refused, though the spelling would still fit.
	fits := len(real) + len("/build/test-setup-7790.XXXXXXXX") + len("/bridge.sock")
	for limit, ok := range map[int]bool{fits: true, fits - 1: false} {
		out, errs, status := runTestCopyPiece(t, withSocketLimit(t, original, limit), `test_setup_support "`+repo+`" 7790`, temp)
		if ok && (status != 0 || filepath.Dir(out) != filepath.Join(real, "build")) || !ok && (status == 0 || !strings.Contains(errs, "too long")) {
			t.Errorf("the socket limit %d for %s (real %s): %d %q %q", limit, repo, real, status, out, errs)
		}
	}
	if real == repo {
		t.Logf("the checkout %s is its own real path here: the spelling case above proves nothing more", repo)
	}

	// O3: a checkout whose path holds ", $, ` or \ is refused before anything is made: the hook's command and the
	// script's lines are built from it. A space is fine.
	for _, name := range []string{`q"q`, `d$d`, "b`b", `s\s`, "sp ace"} {
		odd := filepath.Join(repo, "odd", name)
		if err := os.MkdirAll(filepath.Join(odd, "build"), 0o700); err != nil {
			t.Fatal(err)
		}
		out, errs, status := runTestCopyPiece(t, choose, `test_setup_support "$CHECKOUT" 7790`, temp, "CHECKOUT="+odd)
		left, _ := os.ReadDir(filepath.Join(odd, "build"))
		if name == "sp ace" {
			if status != 0 || filepath.Dir(out) != filepath.Join(real, "odd", name, "build") {
				t.Errorf("a checkout with a space: %d %q %q", status, out, errs)
			}
			continue
		}
		if status == 0 || out != "" || len(left) != 0 || !strings.Contains(errs, "use a checkout without them") {
			t.Errorf("a checkout named %q: %d %q %q, left %v", name, status, out, errs, left)
		}
	}

	// The flag is 1 or nothing, as the app reads it: any other value stops the script before it builds.
	check := testCopyScriptPiece(t, "if [[ -n \"${SMOLCORP_TEST_SETUP:-}\" && \"$SMOLCORP_TEST_SETUP\" != \"1\" ]]; then", "\nfi\n")
	for value, stops := range map[string]bool{"1": false, "": false, "yes": true, "0": true, " 1": true} {
		out, _, status := runTestCopyPiece(t, check, "echo builds", temp, "SMOLCORP_TEST_SETUP="+value)
		if (status != 0) != stops || (stops && out != "SMOLCORP_TEST_SETUP takes 1 alone.") || (!stops && out != "builds") {
			t.Errorf("SMOLCORP_TEST_SETUP=%q: %d %q", value, status, out)
		}
	}
	// And the folder is chosen only under the flag, after the build, in this checkout, with the script stopping if it
	// can't be.
	use := testCopyScriptPiece(t, "if [[ \"${SMOLCORP_TEST_SETUP:-}\" == \"1\" ]]; then\n  SUPPORT=", "\nfi\n")
	whole, _ := os.ReadFile(filepath.Join("..", "scripts", "test-copy.sh"))
	if !strings.Contains(use, `SUPPORT="$(test_setup_support "$PWD" "$PORT")" || exit 1`) ||
		strings.Index(string(whole), use) < strings.Index(string(whole), "scripts/build-app.sh\n") ||
		strings.Index(string(whole), use) > strings.Index(string(whole), "mkdir -p \"$SUPPORT\"") {
		t.Errorf("the script doesn't use the folder after the build and before it writes there: %s", use)
	}

	// The words: in build/, writable still by a desk outside those sandboxes; no temp folder.
	for _, words := range [][]byte{whole, mustRead(t, filepath.Join("..", "docs", "GO-PARITY.md"))} {
		for _, gone := range []string{"TMPDIR", "out of this checkout", "outside this checkout"} {
			if strings.Contains(string(words), gone) {
				t.Errorf("the words still say %q", gone)
			}
		}
		for _, want := range []string{"build/test-setup-<port>.XXXXXXXX", "could still write there, as before",
			"any desk elsewhere in the projects folder"} {
			if !strings.Contains(strings.Join(strings.Fields(string(words)), " "), want) {
				t.Errorf("the words don't say %q", want)
			}
		}
	}
}

// RT126TESTCOPY-SETUPR1 N1: any program of the owner's, a desk at work among them, can read the setup link while it's
// on disk. Under the flag the script waits for the copy to write it, reads it once it's whole, removes the file at
// once, takes it only if it is exactly the copy's link (RT126TESTCOPY-SETUPR2 N1), looks a second more that no other
// comes, and prints it alone on the last line; anything else it says on stderr, shows none of, quits the copy by its
// pid and stops, Ctrl-C while it waits included (O2, O3). A stand-in plays the app writing the file (in two goes, as
// a write may land), and a sleep of the test's own plays the copy's pid.
func TestTheTestCopyScriptTakesTheSetupLinkOffTheDisk(t *testing.T) {
	take := testCopyScriptPiece(t, "take_setup_link() {", "\n}\n")
	quit := testCopyScriptPiece(t, "quit_test_copy() {", "\n}\n")
	// The copy's own link, as the core makes it (setupAddress with no page asked, a real setup token) and the app
	// writes it (Paths.swift's leaveSetupLink: the link, then a line break).
	var access Access
	link := setupAddress("o="+access.NewSetupToken(), "")
	port := strconv.Itoa(Port)
	if link != "http://127.0.0.1:"+port+"/setup#o="+strings.TrimPrefix(link, setupBase()+"/setup#o=") {
		t.Fatalf("the copy's link %q isn't of the shape the script takes: update the script", link)
	}
	folder := t.TempDir()
	file := filepath.Join(folder, "setup-link")
	takeCall := `take_setup_link "` + folder + `" %d ` + port
	gone := func(what string) {
		t.Helper()
		if _, err := os.Lstat(file); !os.IsNotExist(err) {
			t.Errorf("%s: the setup-link file is still there: %v", what, err)
		}
	}
	// The stand-in app: the link first, its line break a moment later, as a write that isn't whole yet.
	writer := `( sleep 0.3; printf '%s' "` + link + `" > "` + file + `"; sleep 0.7; printf '\n' >> "` + file + `" ) &` + "\n"
	out, errs, status := runTestCopyPiece(t, take, writer+fmt.Sprintf(takeCall, 25), t.TempDir())
	if status != 0 || out != link || errs != "" {
		t.Errorf("the link: %d %q %q, want %q", status, out, errs, link)
	}
	gone("the link")

	// None in time: it says so, prints nothing, and fails.
	out, errs, status = runTestCopyPiece(t, take, fmt.Sprintf(takeCall, 5), t.TempDir())
	if status == 0 || out != "" || errs != "The copy left no setup link in "+folder+" within 1 s." {
		t.Errorf("no link: %d %q %q", status, out, errs)
	}

	// Not the copy's link: refused, and none of it shown, neither on stdout nor on stderr.
	const planted = "PLANTED"
	good := strings.TrimSuffix(link, strings.TrimPrefix(link, setupBase()+"/setup#o="))
	for name, content := range map[string]string{
		"another port":         "http://127.0.0.1:9" + port + "/setup#o=" + planted + "\n",
		"localhost":            "http://localhost:" + port + "/setup#o=" + planted + "\n",
		"https":                "https://127.0.0.1:" + port + "/setup#o=" + planted + "\n",
		"a page asked":         good + planted + "&page=x\n",
		"no key":               good + "\n" + planted + "\n",
		"a key not the core's": good + planted + "é\n",
		"an escape":            good + planted + "\x1b]8;;x\x07\n",
		"a carriage return":    good + planted + "\r\n",
		"a second line":        good + planted + "\n" + planted + "\n",
		"bytes past a NUL":     good + planted + "\n\x00" + planted + "\n",
		"two line breaks":      good + planted + "\n\n",
	} {
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		out, errs, status := runTestCopyPiece(t, take, fmt.Sprintf(takeCall, 5), t.TempDir())
		if status == 0 || out != "" || strings.Contains(errs, planted) || strings.Contains(errs, "\x1b") ||
			!strings.Contains(errs, "The copy's setup-link isn't a link of this copy's: ") {
			t.Errorf("%s: %d %q %q", name, status, out, errs)
		}
		gone(name)
	}

	// A planted link before the copy's own: refused at once, though the copy's own comes a moment later (the app
	// removes any old file, then writes).
	if err := os.WriteFile(file, []byte("http://localhost:9999/setup#o="+planted+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	later := `( sleep 0.5; rm -f "` + file + `"; printf '%s\n' "` + link + `" > "` + file + `" ) &` + "\n"
	out, errs, status = runTestCopyPiece(t, take, later+"s=0; "+fmt.Sprintf(takeCall, 25)+" || s=$?; wait; exit $s", t.TempDir())
	if status == 0 || out != "" || strings.Contains(errs, planted) || !strings.Contains(errs, "isn't a link of this copy's") {
		t.Errorf("a planted link first: %d %q %q", status, out, errs)
	}
	os.Remove(file)

	// Another setup-link after the take, even of the copy's shape: one of the two is someone else's. Refused, neither
	// shown, the new file removed.
	if err := os.WriteFile(file, []byte(link+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	second := `( sleep 0.5; printf '%s\n' "` + good + planted + `" > "` + file + `" ) &` + "\n"
	out, errs, status = runTestCopyPiece(t, take, second+"s=0; "+fmt.Sprintf(takeCall, 25)+" || s=$?; wait; exit $s", t.TempDir())
	if status == 0 || out != "" || strings.Contains(errs, planted) || strings.Contains(errs, link) ||
		!strings.Contains(errs, "Another setup-link came into "+folder+" after the script took the first") {
		t.Errorf("a second link: %d %q %q", status, out, errs)
	}
	gone("a second link")

	// The script's last block under the flag, with a stand-in copy: the link is the last line, alone, the file gone
	// and the copy left running; otherwise the copy is quit by its pid, nothing goes to stdout, so the script's last
	// line stays the one before, which is no link (O2), and the script stops.
	block := testCopyScriptPiece(t, "if [[ \"${SMOLCORP_TEST_SETUP:-}\" == \"1\" ]]; then\n  # The link, taken", "\nfi\n")
	if strings.Count(block, `take_setup_link "$SUPPORT" 300 "$PORT"`) != 1 {
		t.Fatalf("the script's last block doesn't take the link for a minute: %s", block)
	}
	whole, _ := os.ReadFile(filepath.Join("..", "scripts", "test-copy.sh"))
	if !strings.HasSuffix(string(whole), "\necho \"A Claude session that reports to it: claude --setting-sources project,local --settings $(printf '%q' \"$SUPPORT/claude-settings.json\")\"\n"+block) {
		t.Errorf("the link isn't the last thing the script prints, after the Claude session's line: its last block isn't at its end")
	}
	block = strings.Replace(block, `take_setup_link "$SUPPORT" 300 "$PORT"`, `take_setup_link "$SUPPORT" 10 "$PORT"`, 1)
	standIn := func() (*exec.Cmd, chan struct{}) {
		copy := exec.Command("/bin/sleep", "30")
		if err := copy.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { copy.Process.Kill() })
		ended := make(chan struct{})
		go func() { copy.Wait(); close(ended) }()
		return copy, ended
	}
	quitIn := func(ended chan struct{}) bool {
		select {
		case <-ended:
			return true
		case <-time.After(2 * time.Second):
			return false
		}
	}
	setup := func(copy *exec.Cmd) string {
		return fmt.Sprintf("SUPPORT=%q; COPY=%d; PORT=%s\n", folder, copy.Process.Pid, port)
	}
	run := func(content string) (string, string, int, bool) {
		copy, ended := standIn()
		if content != "" {
			if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		out, errs, status := runTestCopyPiece(t, take+"\n"+quit+"\n"+setup(copy), block, t.TempDir(), "SMOLCORP_TEST_SETUP=1")
		return out, errs, status, quitIn(ended)
	}
	out, errs, status, quit2 := run(link + "\n")
	lines := strings.Split(out, "\n")
	if status != 0 || lines[len(lines)-1] != link || strings.Count(out, link) != 1 || quit2 {
		t.Errorf("the block with a link: %d, quit %v, %q %q", status, quit2, out, errs)
	}
	gone("the block with a link")
	for _, want := range []string{"open it at once", "Its file is already removed.", "a desk at work among them", "used first (409)"} {
		if !strings.Contains(out, want) {
			t.Errorf("the block's words don't say %q: %s", want, out)
		}
	}
	for name, content := range map[string]string{"no link": "", "a planted link": "http://localhost:9999/setup#o=" + planted + "\n"} {
		out, errs, status, quit2 := run(content)
		if status != 1 || !quit2 || out != "" || strings.Contains(errs, planted) || !strings.Contains(errs, "is quit and its setup-link removed") {
			t.Errorf("the block with %s: %d, quit %v, %q %q", name, status, quit2, out, errs)
		}
		gone("the block with " + name)
	}

	// O3: Ctrl-C while it waits (SIGINT to the script's whole process group, as a terminal sends it): the copy is quit
	// by its pid, a setup-link not yet whole is removed, and it says so.
	copy, ended := standIn()
	if err := os.WriteFile(file, []byte(good), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd, stdout, stderr := testCopyPieceCommand(take+"\n"+quit+"\n"+setup(copy), strings.Replace(block, `" 10 "$PORT"`, `" 100 "$PORT"`, 1),
		t.TempDir(), "SMOLCORP_TEST_SETUP=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	if err := syscall.Kill(-cmd.Process.Pid, syscall.SIGINT); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		status := exitStatus(t, err)
		if status != 130 || !quitIn(ended) || stdout.String() != "" ||
			!strings.Contains(stderr.String(), "Stopped while waiting for its setup link. The copy (pid "+strconv.Itoa(copy.Process.Pid)+") is quit and its setup-link removed.") {
			t.Errorf("Ctrl-C while it waits: %d %q %q", status, stdout.String(), stderr.String())
		}
	case <-time.After(10 * time.Second):
		syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		t.Errorf("Ctrl-C while it waits: the script went on waiting")
	}
	gone("Ctrl-C while it waits")

	// The words: the folder doesn't keep a desk from reading, and say so.
	for _, words := range [][]byte{whole, mustRead(t, filepath.Join("..", "docs", "GO-PARITY.md"))} {
		for _, gone := range []string{"nobody can guess", "where a hire at work could read the link"} {
			if strings.Contains(string(words), gone) {
				t.Errorf("the words still say %q", gone)
			}
		}
		if !strings.Contains(string(words), "a desk at work among them") {
			t.Errorf("the words don't say a desk at work could read the link while it's on disk")
		}
	}
}
