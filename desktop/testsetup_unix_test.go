//go:build !windows

package desktop

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

// The copy's own Setup hires on the account it confirmed and fires, through the engine (stand-ins): a browser beside
// it can do neither, and the copy still refuses the default account.
func TestATestCopysOwnSetupHiresAndFiresWithAStandInEngine(t *testing.T) {
	onMarkedPort(t, 7799)
	testSetupFlag(t, true)
	d, _, _ := engineDeck(t)
	d.engine.HeardFrom = func(Hire) bool { return true }
	hostedByTheMacApp(d)
	repo := homeRepo(t)
	d.mu.Lock()
	d.config.ManagerEnabled = true
	d.mu.Unlock()
	own, _ := ownLinkSession(t, d)
	other := browserSession(d)
	work := claudeFolder(t, filepath.Join(homeDir, ".claude-ada"), ".claude.json")
	if w := withSession(t, d, own, "POST", "/setup/claude-accounts", `{"profiles":[{"name":"ada","dir":"`+work+`"}]}`); w.Code != http.StatusOK {
		t.Fatalf("confirm the account: %d %s", w.Code, w.Body)
	}
	hire := func(session, account string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{"role": "janitor", "folder": repo, "account": account, "floor": 0})
		return withSession(t, d, session, "POST", "/setup/hire", string(body))
	}
	if w := hire(other, "ada"); w.Code != http.StatusForbidden {
		t.Errorf("another browser hired: %d %s", w.Code, w.Body)
	}
	if w := hire(own, ""); w.Code < 400 {
		t.Errorf("the copy hired on the default account: %d %s", w.Code, w.Body)
	}
	w := hire(own, "ada")
	t.Logf("the own Setup's hire: %d %s", w.Code, strings.TrimSpace(w.Body.String()))
	if w.Code != http.StatusOK {
		t.Fatalf("the own Setup's hire: %d %s", w.Code, w.Body)
	}
	d.watching.Wait()
	got := registered(t)
	if len(got) != 1 || got[0].Account != "ada" {
		t.Fatalf("registry %+v", got)
	}
	fire := func(session string) *httptest.ResponseRecorder {
		return withSession(t, d, session, "POST", "/setup/gm/fire", `{"id":"`+got[0].ID+`","force":true}`)
	}
	if w := fire(other); w.Code != http.StatusForbidden {
		t.Errorf("another browser fired: %d %s", w.Code, w.Body)
	}
	if w := fire(own); w.Code/100 != 2 {
		t.Fatalf("the own Setup's fire: %d %s", w.Code, w.Body)
	}
	d.watching.Wait()
	if left := registered(t); len(left) != 0 && left[0].State != "fired" {
		t.Errorf("after the fire: %+v", left)
	}
}
