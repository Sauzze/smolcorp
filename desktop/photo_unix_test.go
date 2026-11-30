//go:build !windows

package desktop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

// The image drop's rows that play a Mac (imagesOn) where its checks are Unix's: a session's own temp folder is
// held only at 0700 and yours (runTempHeld), a desk's files are read only by openHireFile's rules, and paths are
// spelled as a Mac's, whole only off Windows. Windows keeps none of these, and images are a Mac's alone in 1.26
// (imagesHere): off a Mac the drop is refused before any of them is asked (photo_offmac_test.go). FXCIPORT moved
// them here from photo_test.go, photo_orient_test.go, phone_photo_test.go, dormant_test.go and signedbody_test.go;
// Linux still plays them, as it plays photoentry_unix_test.go's.

// A picture whose header says it is too big is refused before it's unpacked; any other format, a type that isn't
// the bytes', and a picture that can't be read are refused too.
func TestABombAndOtherFormatsAreRefused(t *testing.T) {
	turnOn(t, &photoOn)
	jpegData, pngData := testJPEG(t), testPNG(t)
	var gifData bytes.Buffer
	if err := gif.Encode(&gifData, testPicture(), nil); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, kind string
		data       []byte
		status     int
		says       string
	}{
		{"a PNG bomb, 50,000 a side", "image/png", withPNGSize(pngData, 50000, 50000), http.StatusRequestEntityTooLarge, photoTooLarge},
		{"a PNG over the pixels", "image/png", withPNGSize(pngData, 8000, 8000), http.StatusRequestEntityTooLarge, photoTooLarge},
		{"a PNG over a side", "image/png", withPNGSize(pngData, 8193, 10), http.StatusRequestEntityTooLarge, photoTooLarge},
		{"a JPEG bomb", "image/jpeg", withJPEGSize(t, jpegData, 65000, 65000), http.StatusRequestEntityTooLarge, photoTooLarge},
		{"a JPEG over the pixels", "image/jpeg", withJPEGSize(t, jpegData, 6000, 6000), http.StatusRequestEntityTooLarge, photoTooLarge},
		{"a GIF", "image/gif", gifData.Bytes(), http.StatusUnsupportedMediaType, photoNotImage},
		{"a GIF called a PNG", "image/png", gifData.Bytes(), http.StatusUnsupportedMediaType, photoNotImage},
		{"a PNG called a JPEG", "image/jpeg", pngData, http.StatusUnsupportedMediaType, photoNotImage},
		{"no type", "", pngData, http.StatusUnsupportedMediaType, photoNotImage},
		{"a WebP", "image/webp", []byte("RIFF\x10\x00\x00\x00WEBPVP8 "), http.StatusUnsupportedMediaType, photoNotImage},
		{"an SVG", "image/svg+xml", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`), http.StatusUnsupportedMediaType, photoNotImage},
		{"text", "text/plain", []byte("hello"), http.StatusUnsupportedMediaType, photoNotImage},
		{"a PNG cut short", "image/png", pngData[:len(pngData)/2], http.StatusBadRequest, photoUnread},
		{"a JPEG cut short", "image/jpeg", jpegData[:40], http.StatusBadRequest, photoUnread},
		{"a PNG with no pixels", "image/png", withPNGSize(pngData, 0, 0), http.StatusBadRequest, photoUnread},
	} {
		if _, _, status, says := cleanPhoto(c.kind, c.data); status != c.status || says != c.says {
			t.Errorf("%s: %d %q", c.name, status, says)
		}
	}
	// Through the route: nothing is kept and nothing typed.
	d, f := stageDeck(t)
	if status, says := sendTestPhoto(d, textFromWindow, "image/png", bytes.NewReader(withPNGSize(pngData, 50000, 50000))); status != http.StatusRequestEntityTooLarge || says != photoTooLarge {
		t.Errorf("the bomb through the route: %d %q", status, says)
	}
	if got := offBy(f); len(got) != 0 || len(photosOf(t, d, "s1")) != 0 {
		t.Errorf("typed %q, kept %v", got, photosOf(t, d, "s1"))
	}
}

// Both rows are 8 MB and 30 seconds; a body over 8 MB is refused, and one that takes too long to arrive too.
func TestAPhotosSizeAndTimeLimits(t *testing.T) {
	turnOn(t, &photoOn)
	onTheTailnet(t)
	// Each from where its class is met before the body (signedbody_test.go has the others).
	for path, r := range map[string]*request{"/photo": tailnetRequest("/photo", ""), "/talk/photo": windowRequest("/talk/photo")} {
		if most, wait := requestLimits(r); most != 8<<20 || wait != 30*time.Second {
			t.Errorf("%s: %d bytes in %s", path, most, wait)
		}
	}
	d, f := stageDeck(t)
	d.mu.Lock()
	window := d.access.WindowKey
	d.mu.Unlock()
	big := append(testPNG(t), make([]byte, 8<<20)...)
	got := serve(t, d, call{method: "POST", target: "/talk/photo?session=s1", host: "localhost:7710", from: thisComputer,
		body: string(big), headers: map[string]string{hookKeyHeader: window, "Content-Type": "image/png"}})
	if got.Code != http.StatusRequestEntityTooLarge || strings.TrimSpace(got.Body.String()) != photoTooBig {
		t.Errorf("over 8 MB: %d %q", got.Code, got.Body.String())
	}
	// Too slow: the row's time, cut short for the test, on a real server on this computer's loopback.
	row := phoneRouteFor(http.MethodPost, "/talk/photo")
	saved := row.timeout
	row.timeout = 200 * time.Millisecond
	t.Cleanup(func() { row.timeout = saved })
	server := httptest.NewServer(&router{deck: d})
	defer server.Close()
	conn, err := net.Dial("tcp", strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /talk/photo?session=s1 HTTP/1.1\r\nHost: 127.0.0.1\r\n%s: %s\r\nContent-Type: image/png\r\nContent-Length: 1000\r\n\r\n", hookKeyHeader, window)
	conn.Write(testPNG(t)[:20])
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	answer, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(answer.Body)
	if answer.StatusCode != http.StatusRequestTimeout || strings.TrimSpace(string(body)) != photoTooSlow {
		t.Errorf("too slow: %d %q", answer.StatusCode, body)
	}
	if got := offBy(f); len(got) != 0 || len(photosOf(t, d, "s1")) != 0 {
		t.Errorf("typed %q, kept %v", got, photosOf(t, d, "s1"))
	}
}

// POST /photo is a paired phone's over Tailscale only: the Wi-Fi's plain http and the window are refused. POST
// /talk/photo is the window's alone.
func TestAPhotoComesOverTailscaleOrFromTheWindowOnly(t *testing.T) {
	turnOn(t, &photoOn)
	saved := tailscaleAddresses
	tailscaleAddresses = func() []string { return []string{"100.64.1.2"} }
	t.Cleanup(func() { tailscaleAddresses = saved })
	d, f := stageDeck(t)
	d.mu.Lock()
	d.config.PhoneMicEnabled = true
	window := d.access.WindowKey
	d.mu.Unlock()
	phone := pair(t, d)
	send := func(path, key, host, from, local string) (int, string) {
		picture := testPNG(t)
		r := httptest.NewRequest(http.MethodPost, path+"?session=s1", bytes.NewReader(picture))
		if host == deckOnWiFi {
			// A phone on the Wi-Fi signs its requests (signed.go, 1.25), as deck.html does.
			r = httptest.NewRequest(http.MethodPost, signedTarget(http.MethodPost, path+"?session=s1&t="+url.QueryEscape(key), string(picture), time.Now()), bytes.NewReader(picture))
		} else {
			r.Header.Set(hookKeyHeader, key)
		}
		r.Host, r.RemoteAddr = host, from
		r.Header.Set("Content-Type", "image/png")
		if local != "" {
			ip, _, _ := net.SplitHostPort(local)
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP(ip), Port: 7710}))
		}
		w := httptest.NewRecorder()
		(&router{deck: d}).ServeHTTP(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	if status, says := send("/photo", phone, deckOnWiFi, aPhone, ""); status != http.StatusForbidden || says != "Photos are sent only over Tailscale." {
		t.Errorf("a phone on the Wi-Fi: %d %q", status, says)
	}
	// Unsigned, with its key as an old page sent it, it gets no further (1.25).
	unsigned := httptest.NewRequest(http.MethodPost, "/photo?session=s1", bytes.NewReader(testPNG(t)))
	unsigned.Host, unsigned.RemoteAddr = deckOnWiFi, aPhone
	unsigned.Header.Set(hookKeyHeader, phone)
	unsigned.Header.Set("Content-Type", "image/png")
	refused := httptest.NewRecorder()
	(&router{deck: d}).ServeHTTP(refused, unsigned)
	if refused.Code != http.StatusUnauthorized {
		t.Errorf("a phone on the Wi-Fi, unsigned: %d", refused.Code)
	}
	if status, _ := send("/photo", window, "localhost:7710", thisComputer, ""); status != http.StatusForbidden {
		t.Errorf("the window on /photo: %d", status)
	}
	if status, says := send("/talk/photo", phone, "100.64.1.2:7710", "100.101.102.103:50000", "100.64.1.2:7710"); status != http.StatusForbidden || says != d.shownOnlyInTheWindow("Pasting a picture") {
		t.Errorf("a phone on /talk/photo: %d %q", status, says)
	}
	if got := offBy(f); len(got) != 0 || len(photosOf(t, d, "s1")) != 0 {
		t.Fatalf("typed %q, kept %v", got, photosOf(t, d, "s1"))
	}
	// Staged, each with its id and size and nothing else, typing nothing (IMG2a): the phone's and the window's.
	for _, c := range []struct{ path, key, host, from, local string }{
		{"/photo", phone, "100.64.1.2:7710", "100.101.102.103:50000", "100.64.1.2:7710"},
		{"/talk/photo", window, "localhost:7710", thisComputer, ""},
	} {
		status, says := send(c.path, c.key, c.host, c.from, c.local)
		var answer map[string]any
		if status != http.StatusOK || json.Unmarshal([]byte(says), &answer) != nil || len(answer) != 3 ||
			!stagedID.MatchString(fmt.Sprint(answer["photo"])) || answer["width"] != 24.0 || answer["height"] != 16.0 {
			t.Fatalf("%s: %d %q", c.path, status, says)
		}
	}
	if got := offBy(f); len(got) != 0 || len(photosOf(t, d, "s1")) != 2 {
		t.Errorf("typed %q, kept %v", got, photosOf(t, d, "s1"))
	}
}

// The photo is a file of its own, 0600, in a 0700 folder of its own in the support folder, outside the desk's repo
// and told to git to be left out; staging it types nothing.
func TestAPhotoIsAPrivateFileOutsideTheRepo(t *testing.T) {
	d, f := stageDeck(t)
	repo := t.TempDir()
	path := stagedOK(t, d, "image/jpeg", testJPEG(t))
	kept := photosOf(t, d, "s1")
	if got := offBy(f); len(got) != 0 || len(kept) != 1 || kept[0] != path || !photoName.MatchString(filepath.Base(path)) || filepath.Ext(path) != ".jpg" {
		t.Fatalf("typed %q, kept %v", got, kept)
	}
	for _, place := range []string{repo, "/work/api"} {
		if rel, err := filepath.Rel(place, path); err == nil && !strings.HasPrefix(rel, "..") {
			t.Errorf("%s is inside %s", path, place)
		}
	}
	// Its folder is a random name, never its session id.
	if folder := filepath.Base(filepath.Dir(path)); !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(folder) ||
		filepath.Dir(path) != filepath.Join(supportDir, photosFolder, folder) {
		t.Errorf("not in a random folder %q: %s", folder, path)
	}
	if runtime.GOOS != "windows" {
		for file, mode := range map[string]os.FileMode{path: 0o600, filepath.Dir(path): 0o700 | os.ModeDir, filepath.Join(supportDir, photosFolder): 0o300 | os.ModeDir} {
			if info, err := os.Lstat(file); err != nil || info.Mode() != mode {
				t.Errorf("%s: %v %v, want %v", file, info.Mode(), err, mode)
			}
		}
	}
	if ignore, _ := os.ReadFile(filepath.Join(supportDir, photosFolder, ".gitignore")); string(ignore) != "*\n" {
		t.Errorf(".gitignore: %q", ignore)
	}
	// A link where the desk's folder goes is never followed out of the photos folder (no links made without rights on
	// Windows).
	if runtime.GOOS == "windows" {
		return
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(supportDir, photosFolder, "s2")); err != nil {
		t.Fatal(err)
	}
	if _, err := keepPhoto(supportDir, "s2", ".jpg", []byte("x")); err == nil {
		t.Error("kept through a link")
	}
	if names, _ := os.ReadDir(outside); len(names) != 0 {
		t.Errorf("written outside: %v", names)
	}
	// Nor is the photos folder itself, when a link takes its place.
	support := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(support, photosFolder)); err != nil {
		t.Fatal(err)
	}
	if _, err := keepPhoto(support, randomHex(16), ".jpg", []byte("x")); err == nil {
		t.Error("kept through a linked photos folder")
	}
	if names, _ := os.ReadDir(outside); len(names) != 0 {
		t.Errorf("written outside: %v", names)
	}
}

// A staged image goes after ten minutes, when its desk ends, or as the app starts, whichever comes first, but while a
// waiting send holds it; the photos folder is left unlisted, with its .gitignore. (What was sent: photostage_test.go.)
func TestAStagedImageGoesAfterTenMinutesAtItsDesksEndAndAtTheStart(t *testing.T) {
	if photoWait != 30*time.Minute || stagedPhotoWait != 10*time.Minute {
		t.Fatalf("photoWait %v, stagedPhotoWait %v: photoNote and the design say 30 and 10 minutes", photoWait, stagedPhotoWait)
	}
	d, _ := stageDeck(t)
	path := stagedOK(t, d, "image/png", testPNG(t))
	// Kept while the desk is here and the image is young.
	d.sweepPhotosAt(time.Now().Add(stagedPhotoWait - time.Minute))
	if _, err := os.Stat(path); err != nil {
		t.Fatal("deleted before its time")
	}
	// Held by a send that waits: kept past its time, and ✕ can't take it.
	d.mu.Lock()
	var id string
	for key := range d.staged {
		id = key
	}
	d.mu.Unlock()
	d.holdPhotos(photoSending{session: "s1", ids: []string{id}}, true)
	d.sweepPhotosAt(time.Now().Add(stagedPhotoWait + time.Minute))
	if status, _ := d.dropStaged(officeWindowID, "s1", id); status != http.StatusNotFound {
		t.Errorf("a held image was dropped: %d", status)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("a held image was swept")
	}
	// Let go: it goes.
	d.holdPhotos(photoSending{session: "s1", ids: []string{id}}, false)
	if _, err := os.Stat(filepath.Dir(path)); err == nil || len(photosOf(t, d, "s1")) != 0 {
		t.Error("let go, and kept")
	}
	// Past its time, not held: it goes.
	path = stagedOK(t, d, "image/png", testPNG(t))
	d.sweepPhotosAt(time.Now().Add(stagedPhotoWait + time.Minute))
	if _, err := os.Stat(filepath.Dir(path)); err == nil || len(photosOf(t, d, "s1")) != 0 {
		t.Error("kept past ten minutes")
	}
	if _, err := os.ReadDir(filepath.Join(supportDir, photosFolder)); err == nil && listsAsYou() {
		t.Error("the photos folder can be listed after a sweep")
	}
	// The folders of the last run, and anything that isn't a folder, deleted as the app starts again; the photos
	// folder is left unlisted, with its .gitignore.
	gone := filepath.Join(supportDir, photosFolder, "gone")
	os.MkdirAll(gone, 0o700)
	os.WriteFile(filepath.Join(gone, photoPrefix+strings.Repeat("a", 32)+".png"), []byte("x"), 0o600)
	stray := filepath.Join(supportDir, photosFolder, "stray")
	os.WriteFile(stray, []byte("x"), 0o600)
	clearPhotos(supportDir)
	for _, name := range []string{gone, stray} {
		if _, err := os.Lstat(name); err == nil {
			t.Errorf("%s kept", name)
		}
	}
	if _, err := os.ReadDir(filepath.Join(supportDir, photosFolder)); err == nil && listsAsYou() {
		t.Error("the photos folder can be listed after the start's look")
	}
	// A new image, then the desk ends: it goes.
	path = stagedOK(t, d, "image/png", testPNG(t))
	d.Ingest(map[string]any{"hook_event_name": "SessionEnd", "session_id": "s1", "cwd": "/work/api", "reason": "logout"}, "claude", "launcher:L1", "", 60)
	for i := 0; i < 200; i++ {
		if _, err := os.Stat(filepath.Dir(path)); err != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Dir(path)); err == nil {
		t.Error("the desk ended and its image stayed")
	}
	d.mu.Lock()
	left := len(d.staged)
	d.mu.Unlock()
	if left != 0 {
		t.Errorf("%d staged left on record", left)
	}
	if _, err := os.Stat(filepath.Join(supportDir, photosFolder, ".gitignore")); err != nil {
		t.Error("the photos folder's .gitignore went")
	}
}

// §6 and §8.17: only a Claude Code desk is sent images. Codex, Gemini CLI, OpenCode and any other agent are told so,
// on the card and by the route, and the desk gets nothing; the card says its typing's words first.
func TestOnlyAClaudeCodeDeskIsSentImages(t *testing.T) {
	d, f := stageDeck(t)
	if photo := d.photoTaking("s1", deskTyping{OK: true, Lines: true}, Claude); photo != (deskPhoto{OK: true, Note: photoNoteRun}) {
		t.Errorf("Claude Code: %+v", photo)
	}
	if photo := d.photoTaking("s1", deskTyping{Why: windowAnswerFirst}, Claude); photo != (deskPhoto{Why: windowAnswerFirst, Note: photoNoteRun}) {
		t.Errorf("asking: %+v", photo)
	}
	if _, card := d.talk("s1"); !reflect.DeepEqual(card.(talkCard).Photo, deskPhoto{OK: true, Note: photoNoteRun}) {
		t.Errorf("the card: %+v", card.(talkCard).Photo)
	}
	for _, agent := range []Agent{Codex, Gemini, OpenCode, Grok, Agent("acp-something")} {
		if photo := d.photoTaking("s1", deskTyping{OK: true}, agent); photo != (deskPhoto{Why: photoClaudeOnly}) {
			t.Errorf("%s: %+v", agent, photo)
		}
		if photo := d.photoTaking("s1", deskTyping{Why: windowAnswerFirst}, agent); photo != (deskPhoto{Why: windowAnswerFirst}) {
			t.Errorf("%s, asking: %+v", agent, photo)
		}
		d.mu.Lock()
		d.sessions.Get("s1").Agent = agent
		d.mu.Unlock()
		if _, card := d.talk("s1"); card.(talkCard).Photo != (deskPhoto{Why: photoClaudeOnly}) {
			t.Errorf("the card of %s: %+v", agent, card.(talkCard).Photo)
		}
		if status, says := sendTestPhoto(d, textFromWindow, "image/png", bytes.NewReader(testPNG(t))); status != http.StatusConflict || says != photoClaudeOnly {
			t.Errorf("%s: %d %q", agent, status, says)
		}
	}
	if got := offBy(f); len(got) != 0 || len(photosOf(t, d, "s1")) != 0 {
		t.Errorf("typed %q, kept %v", got, photosOf(t, d, "s1"))
	}
}

// The photo's path never goes into the events log, the phone's or the viewer's snapshot, a prompt's label, a desk's
// activity, a summary or the conversation, though the agent reads it, asks to and says it.
func TestAPhotoIsInNoEventsOrSummaries(t *testing.T) {
	d, _ := stageDeck(t)
	path := stagedOK(t, d, "image/png", testPNG(t))
	name := filepath.Base(path)
	const photoLookAt = "Look at this image: "
	// The agent asks to read it, then reads it: hook events with the path in them.
	read := map[string]any{"file_path": path}
	d.Ingest(map[string]any{"hook_event_name": "UserPromptSubmit", "session_id": "s1", "cwd": "/work/api", "prompt": photoLookAt + path}, "claude", "launcher:L1", "", 50)
	d.Ingest(map[string]any{"hook_event_name": "PermissionRequest", "session_id": "s1", "cwd": "/work/api", "tool_name": "Read", "tool_input": read}, "claude", "launcher:L1", "", 60)
	d.mu.Lock()
	label := approvalLabel("Read", `{"file_path":`+string(must(json.Marshal(path)))+`}`)
	d.mu.Unlock()
	d.Ingest(map[string]any{"hook_event_name": "PreToolUse", "session_id": "s1", "cwd": "/work/api", "tool_name": "Read", "tool_input": read, "tool_use_id": "t1"}, "claude", "launcher:L1", "", 70)
	d.mu.Lock()
	activity := d.sessions.Get("s1").ToolActivity
	phone := string(d.snapshot())
	viewer := string(must(json.Marshal(d.viewerSnapshot(false, func(s string) string { return s }))))
	d.mu.Unlock()
	events := string(must(json.Marshal(d.events.snapshot())))
	file, _ := os.ReadFile(filepath.Join(supportDir, "events.jsonl"))
	// The transcript as Claude Code writes it, where it writes it (the account's projects folder, so the deck takes it
	// and reads it by its place): the prompt, the Read and its result, and the agent naming the file.
	transcript := filepath.Join(homeDir, ".claude", "projects", "-work-api", "s1.jsonl")
	lines := []map[string]any{
		{"type": "user", "uuid": "u1", "message": map[string]any{"role": "user", "content": photoLookAt + path}},
		{"type": "assistant", "uuid": "a1", "message": map[string]any{"role": "assistant", "content": []any{
			map[string]any{"type": "text", "text": "Reading " + path + " now; the file is " + name + "."},
			map[string]any{"type": "tool_use", "id": "t1", "name": "Read", "input": read}}}},
		{"type": "user", "uuid": "u2", "message": map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": []any{map[string]any{"type": "text", "text": "Read image " + path}}}}}},
	}
	var jsonl []byte
	var raw [][]byte
	for _, line := range lines {
		data := must(json.Marshal(line))
		raw = append(raw, data)
		jsonl = append(append(jsonl, data...), '\n')
	}
	writeFile(t, transcript, string(jsonl))
	summary := extractTranscript(raw, summaryBudget, nil, nil).Text
	// The conversation as its route serves it: the turn's end names the transcript, and the deck reads it from there.
	d.Ingest(map[string]any{"hook_event_name": "Stop", "session_id": "s1", "cwd": "/work/api", "transcript_path": transcript}, "claude", "launcher:L1", "", 80)
	status, page := d.conversation("s1", nil, nil)
	if status != http.StatusOK {
		t.Fatalf("the conversation wasn't read: %d %v", status, page)
	}
	conversation := string(must(json.Marshal(page)))
	for what, text := range map[string]string{"the events log": events, "the events file": string(file), "the phone's snapshot": phone,
		"the viewer's snapshot": viewer, "the prompt's label": label, "the desk's activity": activity, "the summary": summary,
		"the conversation": conversation} {
		for _, leak := range []string{path, name, filepath.Join(supportDir, photosFolder), photoPrefix} {
			if strings.Contains(text, leak) {
				t.Errorf("%s holds %q:\n%s", what, leak, text)
			}
		}
	}
	if !strings.Contains(events, "Read: "+photoInTheText) || activity != "Reading "+photoInTheText || label != "Read: "+photoInTheText ||
		!strings.Contains(summary, "TOOL Read: "+photoInTheText) || !strings.Contains(conversation, photoLookAt+photoInTheText) {
		t.Errorf("not said as a photo: events %s, activity %q, label %q, summary %q", events, activity, label, summary)
	}
	// What hidePhotos leaves alone: a word, a path elsewhere, and a name that isn't a photo's.
	for _, text := range []string{"my photos", "/work/api/photos/cat.png", photoPrefix + "nothex.png"} {
		if got := hidePhotos(text); got != text {
			t.Errorf("%q became %q", text, got)
		}
	}
}

// RT126PH1 B1: a hire's fence is built as it starts, before another desk's first photo. That photo must still be out
// of its reach: the photos folder can't be listed (Glob, LS, ls), the desk's folder isn't its session id, so a path
// guessed from what a hire can see opens nothing, and only the exact path the desk was given opens the photo. Nothing
// in the photos folder can be changed by a hire.
func TestAHiresFenceKeepsOtherDesksPhotos(t *testing.T) {
	d, _ := stageDeck(t)
	photos := filepath.Join(supportDir, photosFolder)
	root := absoluteRulePath(supportDir) + "/" + photosFolder
	// The hire's fence, built before any photo.
	fence := photoFenceRules(supportDir, nil, nil)
	if want := append([]string{"Edit(" + root + "/**)"}, promptStoreRules(nil)...); !reflect.DeepEqual(fence, want) {
		t.Errorf("%q, want %q", fence, want)
	}
	if got := photoFenceRules(supportDir, nil, fence); len(got) != 0 {
		t.Errorf("twice: %q", got)
	}
	// Then desk s1's first photo.
	path := stagedOK(t, d, "image/png", testPNG(t))
	// Listing the photos folder finds nothing: not by reading it, not by a glob, not by walking it.
	if listsAsYou() {
		if names, err := os.ReadDir(photos); err == nil {
			t.Errorf("the photos folder lists: %v", names)
		}
	}
	for _, pattern := range []string{"*", "*/*", "s1/*"} {
		if found, _ := filepath.Glob(filepath.Join(photos, pattern)); len(found) != 0 && listsAsYou() {
			t.Errorf("%s finds %v", pattern, found)
		}
	}
	_ = filepath.WalkDir(photos, func(name string, entry os.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(entry.Name(), photoPrefix) && listsAsYou() {
			t.Errorf("walking the photos folder finds %s", name)
		}
		return nil
	})
	// A path guessed from the session id, as the folder was named before, opens nothing.
	for _, guess := range []string{filepath.Join(photos, "s1"), filepath.Join(photos, "s1", filepath.Base(path))} {
		if _, err := os.Stat(guess); err == nil {
			t.Errorf("guessed: %s", guess)
		}
	}
	// The exact path opens the photo, to you (the core).
	if data, err := os.ReadFile(path); err != nil || !bytes.HasPrefix(data, []byte("\x89PNG")) {
		t.Errorf("the staged photo: %v", err)
	}
	// Nor is the folder listed again by the deck's sweeps, or a new photo, which has a random folder of its own.
	d.sweepPhotos()
	second := stagedOK(t, d, "image/jpeg", testJPEG(t))
	if kept := photosOf(t, d, "s1"); len(kept) != 2 || filepath.Dir(second) == filepath.Dir(path) {
		t.Errorf("the desk's second photo shares a folder: %v", kept)
	}
	if _, err := os.ReadDir(photos); err == nil && listsAsYou() {
		t.Error("the photos folder lists after a sweep")
	}
}

// A phone's portrait photo, kept landscape by its camera with EXIF Orientation 6, comes out of cleanPhoto portrait and
// upright: the sky on top, the sun at the top left. The staged file is the turned one.
func TestAPortraitExif6PhotoComesOutUpright(t *testing.T) {
	turnOn(t, &photoOn)
	// The scene, upright: 48 wide, 64 tall, blue sky over green ground, a red sun in the top left quarter.
	sky, ground, sun := color.RGBA{30, 60, 220, 255}, color.RGBA{30, 200, 40, 255}, color.RGBA{230, 30, 30, 255}
	// Orientation 6: the stored rows run down the scene's right side, so the stored columns run along its top. The
	// camera kept it 64 wide, 48 tall: the sky on the left, and the sun at the bottom left.
	stored := image.NewRGBA(image.Rect(0, 0, 64, 48))
	for y := range 48 {
		for x := range 64 {
			switch {
			case x < 32 && y >= 32:
				stored.Set(x, y, sun)
			case x < 32:
				stored.Set(x, y, sky)
			default:
				stored.Set(x, y, ground)
			}
		}
	}
	data := orientedJPEG(t, stored, binary.BigEndian, 3, 1, 6)
	picture := cleanJPEG(t, data)
	if size := picture.Bounds().Size(); size != image.Pt(48, 64) {
		t.Fatalf("not portrait: %v", size)
	}
	for _, c := range []struct {
		x, y int
		want color.RGBA
		what string
	}{{8, 8, sun, "the sun, top left"}, {40, 8, sky, "the sky, top right"}, {24, 24, sky, "the sky, middle"},
		{8, 56, ground, "the ground, bottom left"}, {40, 56, ground, "the ground, bottom right"}} {
		if got := picture.At(c.x, c.y); !closeTo(got, c.want) {
			t.Errorf("%s: %v", c.what, got)
		}
	}
	// Through the stage route: the file kept is the upright one.
	d, _ := stageDeck(t)
	kept, err := os.ReadFile(stagedOK(t, d, "image/jpeg", data))
	if err != nil {
		t.Fatal(err)
	}
	if size, _, err := image.DecodeConfig(bytes.NewReader(kept)); err != nil || size.Width != 48 || size.Height != 64 {
		t.Errorf("the staged photo: %v %v", size, err)
	}
}

// A phone's photo, signed by the page itself (deck.html's address, signedFetch and postBytes, with sign.js) over its
// bytes, is taken by the computer as it reads them (readSigned): kept over Tailscale, its id answered. The same
// signature over other bytes, the bytes signed as text (as every body was before), and the Wi-Fi are refused, and
// nothing is typed.
func TestAPhonesPhotoIsSignedOverItsBytesAsTheComputerReadsThem(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed: sign.js can't be run")
	}
	saved := tailscaleAddresses
	tailscaleAddresses = func() []string { return []string{"100.64.1.2"} }
	t.Cleanup(func() { tailscaleAddresses = saved })
	d, f := stageDeck(t)
	d.mu.Lock()
	d.config.PhoneMicEnabled = true
	d.mu.Unlock()
	key := pair(t, d)
	picture := testPNG(t)

	page := readWeb(t, "deck.html")
	signing := cutOf(t, page, "  const phoneKey = new URLSearchParams", "  // On the setup page, the deck is a preview")
	posting := cutOf(t, page, "  async function postBytes(", "\n  /*\n   * The pull request badges")
	script := readWeb(t, "sign.js") + `
const location = { hash: '#k=' + encodeURIComponent(process.argv[2]), search: '' }, window = {}, preview = false, sent = [];
const fetch = async (target, init) => { sent.push([target, init.headers['Content-Type'], init.body instanceof Uint8Array]); return { status: 200 }; };
` + signing + posting + `
(async () => {
  const picture = Buffer.from(process.argv[3], 'base64');
  const blob = { arrayBuffer: async () => picture.buffer.slice(picture.byteOffset, picture.byteOffset + picture.length) };
  for (let i = 0; i < 3; i++) await postBytes('/photo', { session: 's1' }, blob, 'image/png');
  let text = '';
  for (const b of picture) text += String.fromCharCode(b);
  console.log(JSON.stringify({ sent, asText: signed('POST', '/photo', { session: 's1' }, text) }));
})().catch((e) => { console.error(e); process.exit(1); });
`
	file := t.TempDir() + "/phone.js"
	if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, file, key, base64.StdEncoding.EncodeToString(picture)).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	var got struct {
		Sent   [][]any
		AsText string
	}
	if err := json.Unmarshal(out, &got); err != nil || len(got.Sent) != 3 {
		t.Fatalf("the page sent %s", out)
	}
	for _, s := range got.Sent {
		if s[1] != "image/png" || s[2] != true || strings.Contains(s[0].(string), key) {
			t.Fatalf("the page's request: %v", s)
		}
	}
	ask := func(target string, body []byte, host, from string) (int, string) {
		r := httptest.NewRequest(http.MethodPost, target, bytes.NewReader(body))
		r.Host, r.RemoteAddr = host, from
		r.Header.Set("Content-Type", "image/png")
		if host != deckOnWiFi {
			r = r.WithContext(context.WithValue(r.Context(), http.LocalAddrContextKey, &net.TCPAddr{IP: net.ParseIP("100.64.1.2"), Port: 7710}))
		}
		w := httptest.NewRecorder()
		(&router{deck: d}).ServeHTTP(w, r)
		return w.Code, strings.TrimSpace(w.Body.String())
	}
	overTailscale := func(target string, body []byte) (int, string) {
		return ask(target, body, "100.64.1.2:7710", "100.101.102.103:50000")
	}
	status, said := overTailscale(got.Sent[0][0].(string), picture)
	var kept struct{ Photo string }
	if status != http.StatusOK || json.Unmarshal([]byte(said), &kept) != nil || !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(kept.Photo) {
		t.Fatalf("the page's photo over Tailscale: %d %q, want it kept", status, said)
	}
	if strings.Contains(said, "photos") || strings.Contains(said, "smolcorp-photo") {
		t.Errorf("the answer names a path: %s", said)
	}
	other := append([]byte{}, picture...)
	other[len(other)/2] ^= 1
	if status, said := overTailscale(got.Sent[1][0].(string), other); status != http.StatusUnauthorized {
		t.Errorf("its signature over other bytes: %d %q, want 401", status, said)
	}
	if status, said := overTailscale(got.AsText, picture); status != http.StatusUnauthorized {
		t.Errorf("the bytes signed as text: %d %q, want 401", status, said)
	}
	if status, said := ask(got.Sent[2][0].(string), picture, deckOnWiFi, aPhone); status != http.StatusForbidden || said != photoTailnetOnly {
		t.Errorf("over the Wi-Fi: %d %q", status, said)
	}
	if n := d.stagedFor("s1"); n != 1 {
		t.Errorf("%d staged, want the one", n)
	}
	if typed := offBy(f); len(typed) != 0 {
		t.Errorf("typed %q", typed)
	}
}

// TestADormantFeaturesPhoneRoutesAreUnknown's last row (FXCIPORT moved it here): images on, for a desk that takes
// them (a `smolcorp run` session with its own temp folder, phototakers.go), the card says yes.
func TestADormantFeaturesCardSaysYesForADeskThatTakesImages(t *testing.T) {
	d, _ := windowDeck(t)
	d.mu.Lock()
	d.config.PhoneMicEnabled = true
	d.mu.Unlock()
	imagesOn(t)
	runSessionTakes(t, d, "L1")
	if photo, _ := talkCardOf(t, d, "s1")["photo"].(map[string]any); photo["ok"] != true {
		t.Errorf("the card's photo with photos on: %v", photo)
	}
}

// TestASignedRequestToAWindowRouteIsRefusedUnread's last row (FXCIPORT moved it here): unsigned, the window's own POST
// /talk/photo to a desk that takes images is read up to its row's 8 MB, as the desk is asked before the body (stage,
// photo.go). Off a Mac the same photo is refused unread (photo_offmac_test.go).
func TestTheWindowsOwnPhotoToADeskThatTakesImagesIsReadWhole(t *testing.T) {
	turnOff(t, &photoOn) // the shipped value comes back when the row ends
	d, _ := windowDeck(t)
	pair(t, d)
	d.mu.Lock()
	window := d.access.WindowKey
	d.mu.Unlock()
	imagesOn(t)
	runSessionTakes(t, d, "L1")
	big := append(testPNG(t), make([]byte, 2<<20)...)
	r := httptest.NewRequest(http.MethodPost, "/talk/photo?session=s1", nil)
	r.Host, r.RemoteAddr = "localhost:7710", thisComputer
	r.Header.Set(hookKeyHeader, window)
	r.Header.Set("Content-Type", "image/png")
	if _, read := askCounting(d, r, strings.NewReader(string(big)), int64(len(big))); read != int64(len(big)) {
		t.Errorf("the window's own photo: %d of %d bytes read", read, len(big))
	}
}
