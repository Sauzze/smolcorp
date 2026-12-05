//go:build !windows

package desktop

import (
	"net/http"
	"strings"
	"testing"
)

// "Remember this General Manager" with the GM's token handed over on a Mac (gmhandover.go): a remembered login is let in
// through the same rooted path as the owner's click (settleAllowed). Its Allow with Remember, and its comings back
// without a click, each make the login's process the GM's root: the login is told its start id, never the token, and
// the core hands the token to that process's descendants alone. A login whose process couldn't be told is never let
// in through the grant, nor remembered, and no token is made for it.

// rootedAnswer is the start id a login was told once allowed, failing the row if the answer holds a key, isn't
// "allowed", or says its GM gets no token.
func rootedAnswer(t *testing.T, got map[string]any, what string) string {
	t.Helper()
	if _, has := got["key"]; has || got["state"] != "allowed" {
		t.Fatalf("%s: the answer is %q, with the token itself: %v", what, got["state"], has)
	}
	id, _ := got["startID"].(string)
	if !gmStartIDShaped(id) || got["handover"] != nil {
		t.Fatalf("%s: told the start id %q, handover %v, why %v", what, id, got["handover"], got["why"])
	}
	return id
}

func TestOnAMacARememberedLoginIsLetInThroughTheGMsRoot(t *testing.T) {
	macHandOverOnly(t)
	r := newRememberRig(t)

	// Allow with Remember: the login (100) is the root, told its start id; its descendant (300) is handed the token,
	// a process beside it (400) isn't.
	_, said := r.ask(nil)
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"remembered":true`) {
		t.Fatalf("Allow with Remember: %d %s", w.Code, w.Body)
	}
	_, got := waitFromTerminal(t, r.d, said["ticket"].(string))
	first := rootedAnswer(t, got, "Allow with Remember")
	token := tokenNow(t, r.d)
	if got := handedOver(t, r.d, asker(300, true, gmTree), first, token); got != "the token" {
		t.Errorf("Allow with Remember: the login's descendant is handed %s", got)
	}
	if got := handedOver(t, r.d, asker(400, true, gmTree), "", token); got != gmHandNotGM {
		t.Errorf("Allow with Remember: a process beside the login is handed %s", got)
	}
	kept := r.store.grant()
	if kept == nil {
		t.Fatal("Allow with Remember kept nothing")
	}

	// The same login started again (150) comes back without a click: through the grant, it's the root now, told its
	// own start id; its descendant (400) is handed the token, and the first login's (300) isn't.
	r.fresh()
	r.login = gmRoot{pid: 150, started: gmTree[150].started}
	code, said := r.ask(nil)
	if code != http.StatusOK || said["remembered"] != true {
		t.Fatalf("the remembered login: %d %v", code, said)
	}
	_, got = waitFromTerminal(t, r.d, said["ticket"].(string))
	second := rootedAnswer(t, got, "the remembered login")
	token = tokenNow(t, r.d)
	if second == first {
		t.Errorf("the remembered login was told the first login's start id")
	}
	if got := handedOver(t, r.d, asker(400, true, gmTree), second, token); got != "the token" {
		t.Errorf("the remembered login's descendant is handed %s", got)
	}
	if got := handedOver(t, r.d, asker(300, true, gmTree), "", token); got != gmHandNotGM {
		t.Errorf("the first login's descendant, once the remembered login came in: %s", got)
	}

	// A remembered login whose process couldn't be told isn't let in through the grant: no new token, and the GM from
	// before keeps its own. It's a click, whose Allow says why and makes no token either.
	r.fresh()
	r.login = gmRoot{}
	before := tokenNow(t, r.d)
	code, said = r.ask(nil)
	if code != http.StatusOK || said["remembered"] != nil || r.shown(said) == nil {
		t.Fatalf("a remembered login that couldn't be told: %d %v, shown %v", code, said, r.shown(said))
	}
	if tokenNow(t, r.d) != before {
		t.Error("a remembered login that couldn't be told: the grant made a new token")
	}
	untold := func(query, what string) {
		t.Helper()
		if w := r.answer(said, query); w.Code != http.StatusOK || strings.Contains(w.Body.String(), "remembered") {
			t.Fatalf("%s: %d %s", what, w.Code, w.Body)
		}
		_, got := waitFromTerminal(t, r.d, said["ticket"].(string))
		if _, has := got["key"]; has || got["startID"] != nil || got["handover"] != "no" || got["why"] != gmLoginUntold {
			t.Errorf("%s: told %v", what, got)
		}
		if tokenNow(t, r.d) != before {
			t.Errorf("%s: a new token was made", what)
		}
	}
	untold("allow", "its click")

	// Allow with Remember on such a login: nothing is remembered, the grant from before stays as it was.
	r.fresh()
	_, said = r.ask(nil)
	untold("allow&remember=7", "its Allow with Remember")
	if g := r.store.grant(); g == nil || g.ID != kept.ID || g.Expires != kept.Expires {
		t.Errorf("its Allow with Remember changed the grant: %+v, was %+v", g, kept)
	}
	if got := handedOver(t, r.d, asker(400, true, gmTree), second, before); got != "the token" {
		t.Errorf("the GM from before, after the logins that couldn't be told: %s", got)
	}
}
