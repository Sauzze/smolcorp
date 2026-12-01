//go:build !windows

package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

// The office from the copy's own Setup is the office in a browser: its send, /talk/photo included, goes the real
// way, while what only the app's own window does stays refused to it (officeInABrowser).
func TestATestCopysOwnSetupSendsAPictureThroughTheOffice(t *testing.T) {
	onMarkedPort(t, 7799)
	testSetupFlag(t, true)
	turnOn(t, &photoOn)
	d, _ := stageDeck(t)
	hostedByTheMacApp(d)
	own, _ := ownLinkSession(t, d)
	w := withSession(t, d, own, "POST", "/setup/office", "")
	var answer struct{ Link string }
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &answer) != nil {
		t.Fatalf("the office's link: %d %s", w.Code, w.Body)
	}
	link, err := url.Parse(answer.Link)
	if err != nil {
		t.Fatal(err)
	}
	opened := serve(t, d, call{method: "GET", target: link.RequestURI(), host: link.Host, from: thisComputer})
	to, _ := url.Parse(opened.Header().Get("Location"))
	key := to.Query().Get("t")
	d.mu.Lock()
	browserKey := d.access.BrowserKey
	d.mu.Unlock()
	if opened.Code != http.StatusSeeOther || key != browserKey || !to.Query().Has(ownWindowMark) {
		t.Fatalf("opening the link: %d to %q", opened.Code, opened.Header().Get("Location"))
	}
	if again := serve(t, d, call{method: "GET", target: link.RequestURI(), host: link.Host, from: thisComputer}); again.Code == http.StatusSeeOther {
		t.Error("the office's link worked twice")
	}

	send := func(path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(testPNG(t)))
		r.Host, r.RemoteAddr = link.Host, thisComputer
		r.Header.Set(hookKeyHeader, key)
		r.Header.Set("Content-Type", "image/png")
		w := httptest.NewRecorder()
		(&router{deck: d}).ServeHTTP(w, r)
		return w
	}
	// Let in as the office's own send: the picture reaches staging, where the copy's own keep-away answers for a
	// desk that isn't one of its tmux hires (s1 is a launcher's tab), as it does for the window's.
	if w := send("/talk/photo?session=s1"); w.Code != http.StatusConflict || strings.TrimSpace(w.Body.String()) != testCopyKeepsTerminal {
		t.Errorf("the picture to a tab not the copy's own: %d %s", w.Code, w.Body)
	}
	unkeyed := httptest.NewRequest(http.MethodPost, "/talk/photo?session=s1", bytes.NewReader(testPNG(t)))
	unkeyed.Host, unkeyed.RemoteAddr = link.Host, thisComputer
	refused := httptest.NewRecorder()
	(&router{deck: d}).ServeHTTP(refused, unkeyed)
	if refused.Code != http.StatusUnauthorized {
		t.Errorf("the picture without the office's key: %d", refused.Code)
	}
	// With the keep-away out of the way (the office's own port), the same key stages it, the office's whole path.
	onDefaultPort(t)
	staged := send("/talk/photo?session=s1")
	var photo map[string]any
	if staged.Code != http.StatusOK || json.Unmarshal(staged.Body.Bytes(), &photo) != nil || !stagedID.MatchString(fmt.Sprint(photo["photo"])) {
		t.Fatalf("the picture from the office: %d %s", staged.Code, staged.Body)
	}
	if kept := photosOf(t, d, "s1"); len(kept) != 1 {
		t.Errorf("kept %v", kept)
	}
	// What only the app's window does stays its own: a hire's window, from the office in a browser.
	if w := send("/hire/window?session=s1"); w.Code != http.StatusForbidden || strings.TrimSpace(w.Body.String()) != officeWindowOnly {
		t.Errorf("a hire's window from the office in a browser: %d %s", w.Code, w.Body)
	}
}
