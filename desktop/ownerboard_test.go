package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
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

// The owner's board (OB1): its columns, its checks, its store, its inbox events and the snapshot's field, each as
// OB-CONTRACT §1 to §3 and §6 say.

// ownerDeck is a test deck with the manager on, the GM's token, and the registry's hire Rev (a1b2c3) with its key.
func ownerDeck(t *testing.T) (d *Deck, gm, hire string) {
	t.Helper()
	d = newTestDeck(t)
	managerOn(d)
	gm, hire = withGMAndAHire(t, d)
	return d, gm, hire
}

// askBoard is a request to the board as who, from this computer.
func askBoard(t *testing.T, d *Deck, who caller, gm, hire, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	c := asCaller(who, gm, hire)
	c.method, c.target, c.host, c.from, c.body = method, path, "localhost:7710", thisComputer, body
	if method != http.MethodGet {
		c.headers = mergeHeaders(c.headers, map[string]string{setupHeader: "1"})
	}
	return serve(t, d, c)
}

// boardList is GET /setup/gm/owner as the GM, decoded.
func boardList(t *testing.T, d *Deck, gm string) (cards []ownerCard, proposals []ownerProposal) {
	t.Helper()
	w := askBoard(t, d, callerGM, gm, "", "GET", "/setup/gm/owner", "")
	var got struct {
		Cards     []ownerCard     `json:"cards"`
		Count     int             `json:"count"`
		Proposals []ownerProposal `json:"proposals"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &got) != nil || got.Count != len(got.Cards) {
		t.Fatalf("GET /setup/gm/owner: %d %s", w.Code, w.Body)
	}
	return got.Cards, got.Proposals
}

// ownerPut puts a card up as the GM and answers it.
func ownerPut(t *testing.T, d *Deck, gm, title string) ownerCard {
	t.Helper()
	w := askBoard(t, d, callerGM, gm, "", "POST", "/setup/gm/owner/add", `{"kind":"decide","project":"Tardi","title":"`+title+`"}`)
	var card ownerCard
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &card) != nil || !ownerCardID.MatchString(card.ID) {
		t.Fatalf("add %q: %d %s", title, w.Code, w.Body)
	}
	return card
}

// ownerEvents is the inbox's lines of the board's kinds.
func ownerEvents(d *Deck) []eventEntry {
	return slices.DeleteFunc(d.events.snapshot(), func(e eventEntry) bool {
		return e.Kind != eventKindOwnerProposal && e.Kind != eventKindOwnerDone
	})
}

// §6: a hire can only propose; nothing but the page and the GM takes a card down; nothing but the GM puts one up; the
// rest of /setup/gm/owner/ is the page's; an MCP key and a night job are refused, as memory's are.
func TestTheOwnerBoardsColumnsAreTheContracts(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	columns := map[string][]string{
		"GET /setup/gm/owner":           {"gm", "page"},
		"POST /setup/gm/owner/add":      {"gm"},
		"POST /setup/gm/owner/done":     {"gm", "page"},
		"POST /setup/gm/owner/decline":  {"gm"},
		"POST /setup/gm/owner/propose":  {"hire"},
		"POST /setup/gm/owner/open":     {"page"},
		"POST /setup/gm/owner/keep":     {"page"},
		"GET /setup/gm/owner/cards":     {"page"},
		"DELETE /setup/gm/owner/ob-1a2": {"page"},
	}
	for route, want := range columns {
		method, path, _ := strings.Cut(route, " ")
		for _, who := range allCallers {
			let := slices.Contains(want, who.name())
			if got := routeAllows(who, method, path); got != let {
				t.Errorf("%s: routeAllows(%s) = %v, want %v", route, who.name(), got, let)
			}
			if let {
				continue
			}
			w := askBoard(t, d, who, gm, hire, method, path, `{"kind":"sign","project":"P","title":"T","id":"ob-00000000"}`)
			if want := http.StatusForbidden; who == callerNobody && w.Code != http.StatusUnauthorized || who != callerNobody && (w.Code != want || w.Body.Len() == 0) {
				t.Errorf("%s by %s: %d %q", route, who.name(), w.Code, w.Body)
			}
		}
		for _, a := range []actor{mcpActor("claude-desktop"), nightActor("nightly-tests")} {
			if got := d.decide(a, action{route: &routeAsk{method: method, path: path}}); got.allowed() {
				t.Errorf("%s by %s: let in", route, a)
			}
		}
	}
	// The words a refused caller reads say whose it is.
	if w := askBoard(t, d, callerHire, gm, hire, "POST", "/setup/gm/owner/add", `{}`); !strings.Contains(w.Body.String(), "Only the GM puts a card up") {
		t.Errorf("a hire's add: %d %q", w.Code, w.Body)
	}
	if w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/propose", `{}`); !strings.Contains(w.Body.String(), "Only a hire proposes") {
		t.Errorf("the GM's propose: %d %q", w.Code, w.Body)
	}
	if got := d.decide(mcpActor("claude-desktop"), action{route: &routeAsk{method: "GET", path: "/setup/gm/owner"}}); got.why != ownerBoardRouteRefusal {
		t.Errorf("an MCP key's read: %+v", got)
	}
	// Nothing came of any of it.
	if cards, proposals := boardList(t, d, gm); len(cards)+len(proposals) != 0 {
		t.Errorf("refused callers changed the board: %v %v", cards, proposals)
	}
}

// §1: every kind of bad text, a bad kind and every kind of bad page is refused with a sentence, and nothing is kept;
// what's kept is trimmed, counted in characters.
func TestEveryRefusalOfACardsTextKindAndPage(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	folder := filepath.Join(homeDir, "notes.md")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	card := func(field, value string) string {
		ask := map[string]string{"kind": "decide", "project": "Tardi", "title": "T relic", "detail": "", "page": ""}
		ask[field] = value
		data, _ := json.Marshal(ask)
		return string(data)
	}
	long := func(n int) string { return strings.Repeat("é", n) }
	bad := []struct{ field, value, said string }{
		{"project", "", "A card's project is 1 to 40 characters; this one has 0."},
		{"project", "   ", "A card's project is 1 to 40 characters; this one has 0."},
		{"project", long(41), "A card's project is 1 to 40 characters; this one has 41."},
		{"title", "", "A card's title is 1 to 120 characters; this one has 0."},
		{"title", long(121), "A card's title is 1 to 120 characters; this one has 121."},
		{"detail", long(601), "A card's detail is 600 characters at most; this one has 601."},
		{"title", "a\x01b", "A card's title can't hold a control character"},
		{"title", "a\tb", "A card's title can't hold a control character"},
		{"title", "a\nb", "A card's title can't hold a control character"},
		{"title", "a\rb", "A card's title can't hold a control character"},
		{"title", "a\x7fb", "A card's title can't hold a control character"},
		{"title", "a\u0085b", "A card's title can't hold a control character"},
		{"title", "a‮b", "A card's title can't hold a control character, an invisible mark or a line separator."},
		{"project", "‪P", "A card's project can't hold"},
		{"detail", "x⁦y", "A card's detail can't hold"},
		{"detail", "x⁩y", "A card's detail can't hold"},
		{"detail", "x\x00y", "A card's detail can't hold"},
		{"kind", "", ownerKindWords},
		{"kind", "Sign", ownerKindWords},
		{"kind", "sign ", ownerKindWords},
		{"kind", "urgent", ownerKindWords},
		{"page", "http://example.com/x", ownerPageWords},
		{"page", "HTTPS://example.com/x", ownerPageWords},
		{"page", "file://" + filepath.Join(homeDir, "x.md"), ownerPageWords},
		{"page", "~/x.md", ownerPageWords},
		{"page", "x.md", ownerPageWords},
		{"page", "javascript:alert(1)", ownerPageWords},
		{"page", "https://", ownerPageWords},
		{"page", "https://ada@example.com/x", ownerPageWords},
		{"page", "https://example.com/a b", ownerPageWords},
		{"page", "https://example.com/" + strings.Repeat("a", 481), ownerPageWords},
		{"page", filepath.Join(t.TempDir(), "outside.md"), ownerPageWords},
		{"page", filepath.Join(homeDir, "run.sh"), ownerPageWords},
		{"page", filepath.Join(homeDir, "Tool.app"), ownerPageWords},
		{"page", filepath.Join(homeDir, "noextension"), ownerPageWords},
		{"page", homeDir + "/a/../b.md", ownerPageWords},
		{"page", folder, ownerPageWords},
		{"page", homeDir, ownerPageWords},
		{"page", filepath.Join(homeDir, "x‮.md"), ownerPageWords},
		// Addresses that name this computer or the local network (RTOB1 O12), in every spelling a browser reads so.
		{"page", "https://127.0.0.1:7710/setup", ownerPageWords},
		{"page", "https://127.8.9.10/", ownerPageWords},
		{"page", "https://[::1]/", ownerPageWords},
		{"page", "https://[::ffff:127.0.0.1]/", ownerPageWords},
		{"page", "https://0.0.0.0/", ownerPageWords},
		{"page", "https://[::]/", ownerPageWords},
		{"page", "https://localhost/", ownerPageWords},
		{"page", "https://LocalHost./x", ownerPageWords},
		{"page", "https://app.localhost/", ownerPageWords},
		{"page", "https://printer.local/", ownerPageWords},
		{"page", "https://Mac-mini.LOCAL./x", ownerPageWords},
		{"page", "https://127.1/", ownerPageWords},
		{"page", "https://2130706433/", ownerPageWords},
		{"page", "https://0x7f.1/", ownerPageWords},
		{"page", "https://ｌｏｃａｌｈｏｓｔ/", ownerPageWords},
		{"page", "https://аpple.com/", ownerPageWords},
		// The local network too, and names that aren't the web's (RTOB1R1 O4): private, link-local, shared and ULA
		// addresses, single-label names, and .lan, .home.arpa and .internal.
		{"page", "https://192.168.1.20:7710/setup", ownerPageWords},
		{"page", "https://10.0.0.1/", ownerPageWords},
		{"page", "https://172.16.0.1/", ownerPageWords},
		{"page", "https://169.254.169.254/latest", ownerPageWords},
		{"page", "https://100.101.102.103:7710/", ownerPageWords},
		{"page", "https://100.64.0.1/", ownerPageWords},
		{"page", "https://[fe80::1]/", ownerPageWords},
		{"page", "https://[fd00::1]/", ownerPageWords},
		{"page", "https://[::ffff:10.0.0.1]/", ownerPageWords},
		{"page", "https://router/", ownerPageWords},
		{"page", "https://local/", ownerPageWords},
		{"page", "https://nas.lan/", ownerPageWords},
		{"page", "https://NAS.LAN./x", ownerPageWords},
		{"page", "https://box.home.arpa/", ownerPageWords},
		{"page", "https://home.arpa/", ownerPageWords},
		{"page", "https://db.internal/", ownerPageWords},
	}
	// Every format mark (Cf) and line or paragraph separator (Zl, Zp), in every field (RTOB1 O3).
	for _, mark := range []string{"\u200e", "\u200f", "\u061c", "\u200b", "\u200d", "\ufeff", "\ufff9", "\u00ad", "\u2028", "\u2029"} {
		for _, field := range []string{"project", "title", "detail"} {
			name := map[string]string{"project": "A card's project", "title": "A card's title", "detail": "A card's detail"}[field]
			bad = append(bad, struct{ field, value, said string }{field, "a" + mark + "b", name + " can't hold a control character, an invisible mark or a line separator."})
		}
		bad = append(bad, struct{ field, value, said string }{"page", "https://example.com/" + mark, ownerPageWords})
	}
	for _, b := range bad {
		for _, as := range []struct {
			who  caller
			path string
		}{{callerGM, "/setup/gm/owner/add"}, {callerHire, "/setup/gm/owner/propose"}} {
			w := askBoard(t, d, as.who, gm, hire, "POST", as.path, card(b.field, b.value))
			if w.Code != http.StatusBadRequest || !strings.HasPrefix(w.Body.String(), b.said) {
				t.Errorf("%s %q at %s: %d %q, want 400 %q", b.field, b.value, as.path, w.Code, w.Body, b.said)
			}
		}
	}
	// A body that isn't a card's: a field it doesn't take (a hire naming itself), a proposal beside a card's words, not JSON.
	// Strict JSON (RTOB1 O4): a key in another case, a key twice, anything after the object but spaces.
	for _, body := range []string{`{"kind":"sign","project":"P","title":"T","by":"hire:Bob"}`, `{"kind":"sign","project":"P","title":"T","hire":"d4e5f6"}`,
		`{"proposal":"op-00000000","title":"T"}`, `not json`, `{"kind":"sign","project":"P","title":"T"}{}`,
		`{"KIND":"sign","PROJECT":"P","TITLE":"T"}`, `{"kind":"sign","Project":"P","title":"T"}`, `{"kind":"sign","project":"P","title":"T","title":"U"}`,
		`{"kind":"sign","project":"P","title":"T"}]`, `{"kind":"sign","project":"P","title":"T"}}`, `{"kind":"sign","project":"P","title":"T"} x`,
		`["kind","sign"]`, `{"kind":"sign","project":"P","title":"T",}`, `{"kind":"sign","project":"P","title":7}`, ``} {
		if w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/add", body); w.Code != http.StatusBadRequest || !strings.HasPrefix(w.Body.String(), "Send the card as JSON") {
			t.Errorf("add %s: %d %q", body, w.Code, w.Body)
		}
		if w := askBoard(t, d, callerHire, gm, hire, "POST", "/setup/gm/owner/propose", body); w.Code != http.StatusBadRequest || !strings.HasPrefix(w.Body.String(), "Send the card as JSON") {
			t.Errorf("propose %s: %d %q", body, w.Code, w.Body)
		}
	}
	for _, path := range []string{"/setup/gm/owner/done", "/setup/gm/owner/decline", "/setup/gm/owner/open"} {
		for _, body := range []string{`{"ID":"ob-00000000"}`, `{"id":"ob-00000000","id":"ob-00000001"}`, `{"id":"ob-00000000"}]`} {
			who := callerGM
			if path == "/setup/gm/owner/open" {
				who = callerPage
			}
			if w := askBoard(t, d, who, gm, hire, "POST", path, body); w.Code != http.StatusBadRequest || !strings.HasPrefix(w.Body.String(), "Send the ") {
				t.Errorf("%s %s: %d %q", path, body, w.Code, w.Body)
			}
		}
	}
	// Spaces after the object are fine; a body over 16 KB is refused in its own words, whatever it holds.
	if w := askBoard(t, d, callerHire, gm, hire, "POST", "/setup/gm/owner/propose", "{\"kind\":\"sign\",\"project\":\"P\",\"title\":\"Spaced\"} \n\t "); w.Code != http.StatusOK {
		t.Errorf("spaces after the object: %d %q", w.Code, w.Body)
	}
	big := `{"kind":"sign","project":"P","title":"T","detail":"` + strings.Repeat("a", 17<<10) + `"}`
	for _, path := range []string{"/setup/gm/owner/add", "/setup/gm/owner/propose"} {
		who := map[string]caller{"/setup/gm/owner/add": callerGM, "/setup/gm/owner/propose": callerHire}[path]
		if w := askBoard(t, d, who, gm, hire, "POST", path, big); w.Code != http.StatusBadRequest || w.Body.String() != errOwnerBodyTooBig.Error() {
			t.Errorf("%s, 17 KB: %d %q", path, w.Code, w.Body)
		}
	}
	if _, proposals := boardList(t, d, gm); len(proposals) != 1 || proposals[0].Title != "Spaced" {
		t.Fatalf("proposals: %+v", proposals)
	} else if w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/decline", `{"id":"`+proposals[0].ID+`"}`); w.Code != http.StatusOK {
		t.Fatalf("decline: %d %s", w.Code, w.Body)
	}
	if cards, proposals := boardList(t, d, gm); len(cards)+len(proposals) != 0 {
		t.Fatalf("a refused card was kept: %v %v", cards, proposals)
	}
	// What's let in: trimmed, counted in characters, a line break in the detail alone, each kind, each kind of page.
	good := []struct{ field, value, kept string }{
		{"project", "  " + long(40) + "  ", long(40)},
		{"title", long(120), long(120)},
		{"detail", "Line one\nLine two\n", "Line one\nLine two"},
		{"detail", long(600), long(600)},
		{"page", "https://example.com/pr/12?x=1", "https://example.com/pr/12?x=1"},
		{"page", "https://xn--80ak6aa92e.com/", "https://xn--80ak6aa92e.com/"},
		{"page", "https://[2001:db8::1]:8443/x", "https://[2001:db8::1]:8443/x"},
		{"page", "https://192.0.2.7/x", "https://192.0.2.7/x"},
		{"page", "https://local.example.com/", "https://local.example.com/"},
		{"page", "https://100.128.0.1/", "https://100.128.0.1/"},
		{"page", "https://172.32.0.1/", "https://172.32.0.1/"},
		{"page", "https://lan.internal.example.com/", "https://lan.internal.example.com/"},
		{"page", filepath.Join(homeDir, "Projects", "todo.md"), filepath.Join(homeDir, "Projects", "todo.md")},
		{"page", filepath.Join(homeDir, "Shot.PNG"), filepath.Join(homeDir, "Shot.PNG")},
	}
	for _, kind := range ownerKinds {
		good = append(good, struct{ field, value, kept string }{"kind", kind, kind})
	}
	for _, g := range good {
		w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/add", card(g.field, g.value))
		var kept map[string]any
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &kept) != nil || kept[g.field] != g.kept || kept["source"] != "board" || kept["by"] != "gm" {
			t.Errorf("%s %q: %d %s", g.field, g.value, w.Code, w.Body)
		}
	}
}

// A hire's proposal: its name from its key, never its body; the GM's inbox hears of it whole; the GM puts it up as it
// is, and the proposal goes.
func TestAHiresProposalIsTakenAsItIs(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	w := askBoard(t, d, callerHire, gm, hire, "POST", "/setup/gm/owner/propose",
		`{"kind":"look","project":"Docs","title":"  New guide  ","detail":"Read it\nbefore Friday.","page":"https://example.com/guide"}`)
	var proposed struct {
		ID      string `json:"id"`
		Waiting bool   `json:"waiting"`
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &proposed) != nil || !ownerProposalID.MatchString(proposed.ID) || !proposed.Waiting {
		t.Fatalf("propose: %d %s", w.Code, w.Body)
	}
	_, proposals := boardList(t, d, gm)
	want := ownerProposal{ID: proposed.ID, ownerAsk: ownerAsk{Kind: "look", Project: "Docs", Title: "New guide", Detail: "Read it\nbefore Friday.",
		Page: "https://example.com/guide"}, By: "hire:Rev", Hire: "a1b2c3"}
	if len(proposals) != 1 || proposals[0].Since == "" {
		t.Fatalf("proposals: %+v", proposals)
	}
	want.Since = proposals[0].Since
	if proposals[0] != want {
		t.Errorf("proposal: %+v, want %+v", proposals[0], want)
	}
	events := ownerEvents(d)
	if len(events) != 1 || events[0].Kind != "owner-proposal" || !strings.HasPrefix(events[0].Detail, "Rev (hire a1b2c3) proposes a card for the owner's board ("+proposed.ID+"): New guide") {
		t.Fatalf("the inbox: %+v", events)
	}
	if whole, _ := json.Marshal(events[0].Owner); string(whole) != mustJSON(t, want) {
		t.Errorf("the inbox's proposal: %s, want it whole: %s", whole, mustJSON(t, want))
	}
	answer := askBoard(t, d, callerGM, gm, hire, "GET", "/setup/gm/owner", "")
	t.Logf("GET /setup/gm/owner with a proposal waiting: %s", answer.Body)
	w = askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/add", `{"proposal":"`+proposed.ID+`"}`)
	var card ownerCard
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &card) != nil || card.By != "hire:Rev" || card.ownerAsk != want.ownerAsk ||
		card.ID == proposed.ID || card.Source != "board" {
		t.Fatalf("taken: %d %s", w.Code, w.Body)
	}
	if cards, proposals := boardList(t, d, gm); len(cards) != 1 || cards[0] != card || len(proposals) != 0 {
		t.Errorf("after: %+v %+v", cards, proposals)
	}
	// Once taken it's gone: again is a 404, and so is a proposal nobody made. The GM's own add raises nothing.
	for _, id := range []string{proposed.ID, "op-00000000"} {
		if w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/add", `{"proposal":"`+id+`"}`); w.Code != http.StatusNotFound {
			t.Errorf("take %s: %d %q", id, w.Code, w.Body)
		}
	}
	if len(ownerEvents(d)) != 1 {
		t.Errorf("the GM's add told the GM: %+v", ownerEvents(d))
	}
}

// A proposal turned down: it goes, and its hire is told why by the GM's mail, through the outbox.
func TestADeclinedProposalSendsItsHireTheReason(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	propose := func(title string) string {
		w := askBoard(t, d, callerHire, gm, hire, "POST", "/setup/gm/owner/propose", `{"kind":"run","project":"App","title":"`+title+`"}`)
		var p struct{ ID string }
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &p) != nil {
			t.Fatalf("propose: %d %s", w.Code, w.Body)
		}
		return p.ID
	}
	first, second := propose("Run the migration"), propose("Sign the release")
	for body, want := range map[string]string{
		`{"id":"` + first + `","reason":"` + strings.Repeat("a", 201) + `"}`: "The reason is 200 characters at most; this one has 201.",
		`{"id":"` + first + `","reason":"no\nway"}`:                          "The reason can't hold a control character",
		`{"id":"` + first + `","reason":"no\u2028way"}`:                      "The reason can't hold a control character, an invisible mark",
		`{"id":"` + first + `","reason":"no\u200bway"}`:                      "The reason can't hold a control character, an invisible mark",
		`{"id":"` + first + `","title":"x"}`:                                 "Send the proposal's id as JSON",
	} {
		if w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/decline", body); w.Code != http.StatusBadRequest || !strings.HasPrefix(w.Body.String(), want) {
			t.Errorf("decline %s: %d %q", body, w.Code, w.Body)
		}
	}
	w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/decline", `{"id":"`+first+`","reason":"  The owner ran it this morning.  "}`)
	var declined struct {
		ID       string
		Declined bool
		Mail     struct{ ID string }
		Note     string
	}
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &declined) != nil || declined.ID != first || !declined.Declined || declined.Mail.ID == "" || declined.Note != "" {
		t.Fatalf("decline: %d %s", w.Code, w.Body)
	}
	m, ok := d.mail.get(declined.Mail.ID)
	if wantText := `The GM turned down your proposal for the owner's board, "Run the migration". Why: The owner ran it this morning.`; !ok || m.To != "a1b2c3" || m.From != mailFromGM || m.Text != wantText {
		t.Errorf("the mail: %v %+v, want %q to a1b2c3 from the GM", ok, m, wantText)
	}
	// Without a reason, the hire is still told; a proposal already turned down, or nobody's, is a 404.
	if w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/decline", `{"id":"`+second+`"}`); w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `"mail"`) {
		t.Errorf("decline without a reason: %d %s", w.Code, w.Body)
	}
	for _, id := range []string{first, "op-00000000", ""} {
		if w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/decline", `{"id":"`+id+`"}`); w.Code != http.StatusNotFound {
			t.Errorf("decline %q: %d %q", id, w.Code, w.Body)
		}
	}
	if cards, proposals := boardList(t, d, gm); len(cards)+len(proposals) != 0 {
		t.Errorf("after: %+v %+v", cards, proposals)
	}
}

// The page's done tells the GM's inbox (owner-done, by the owner); the GM's own done tells nothing.
func TestThePagesDoneTellsTheGMAndTheGMsOwnTellsNothing(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	mine, theirs := ownerPut(t, d, gm, "Mine to take down"), ownerPut(t, d, gm, "The owner's to take down")
	if w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/done", `{"id":"`+mine.ID+`"}`); w.Code != http.StatusOK {
		t.Fatalf("the GM's done: %d %s", w.Code, w.Body)
	}
	if events := ownerEvents(d); len(events) != 0 {
		t.Errorf("the GM's own done told the GM: %+v", events)
	}
	if w := askBoard(t, d, callerPage, gm, hire, "POST", "/setup/gm/owner/done", `{"id":"`+theirs.ID+`"}`); w.Code != http.StatusOK {
		t.Fatalf("the page's done: %d %s", w.Code, w.Body)
	}
	events := ownerEvents(d)
	if len(events) != 1 || events[0].Kind != "owner-done" || events[0].Detail != "The owner took a card down ("+theirs.ID+"): The owner's to take down" ||
		mustJSON(t, events[0].Owner) != `{"id":"`+theirs.ID+`","title":"The owner's to take down","by":"owner"}` {
		t.Errorf("the inbox: %+v", events)
	}
	for _, id := range []string{theirs.ID, "ob-00000000"} {
		if w := askBoard(t, d, callerPage, gm, hire, "POST", "/setup/gm/owner/done", `{"id":"`+id+`"}`); w.Code != http.StatusNotFound {
			t.Errorf("done %s again: %d", id, w.Code)
		}
	}
	if len(ownerEvents(d)) != 1 {
		t.Errorf("a done of nothing told the GM: %+v", ownerEvents(d))
	}
}

// latestSnapshot is the last snapshot a stream was sent since it was last read, waiting for one if none came yet.
func latestSnapshot(t *testing.T, s *eventStream) string {
	t.Helper()
	var last []byte
	for wait := time.After(5 * time.Second); ; {
		select {
		case m := <-s.messages:
			if m != nil {
				last = m
			}
			continue
		default:
		}
		if last != nil {
			return string(last)
		}
		select {
		case m := <-s.messages:
			last = m
		case <-wait:
			t.Fatal("no snapshot came")
		}
	}
}

// §3: the snapshot's ownerBoard reaches the page's column alone: the office's own window and the paired phones, never
// the screen saver, a GM's token, a hire's key, a tool's (the demo's), another Mac or the viewer; and it's sent again
// after an add, a done and a decline.
func TestTheSnapshotCarriesTheBoardForThePageColumnAlone(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	d.mu.Lock()
	phoneKey, saverKey := d.access.Phones.Pair("iPhone", true), d.access.Phones.Pair(phoneName("Mozilla/5.0 SauzzeDeckScreenSaver/1.0"), true)
	phone, saver := d.access.Phones.WithKey(phoneKey).ID, d.access.Phones.WithKey(saverKey).ID
	d.mu.Unlock()
	streams := map[string]*eventStream{
		"the office's window":         d.attachAs(officeWindowID, "Mozilla/5.0"),
		"a paired phone":              d.attachAs(phone, "Mozilla/5.0 (iPhone)"),
		"the screen saver, by name":   d.attachAs(saver, "Mozilla/5.0"),
		"the screen saver, by agent":  d.attachAs(phone, "Mozilla/5.0 SauzzeDeckScreenSaver/1.0"),
		"a phone that isn't paired":   d.attachAs("not-a-phone", "Mozilla/5.0"),
		"the screen saver's own page": d.attachAs(officeWindowID, "SauzzeDeckScreenSaver"),
	}
	t.Cleanup(func() {
		for _, s := range streams {
			d.detach(s)
		}
	})
	page := func(name string) bool { return name == "the office's window" || name == "a paired phone" }
	check := func(when, title string, count int) {
		t.Helper()
		for name, s := range streams {
			got := latestSnapshot(t, s)
			var state struct {
				Board *ownerBoardView `json:"ownerBoard"`
			}
			if err := json.Unmarshal([]byte(got), &state); err != nil {
				t.Fatalf("%s, %s: %v", when, name, err)
			}
			switch {
			case page(name) && (state.Board == nil || state.Board.Count != count || len(state.Board.Cards) != count):
				t.Errorf("%s, %s: %+v, want %d card(s)", when, name, state.Board, count)
			case page(name) && count > 0 && state.Board.Cards[count-1].Title != title:
				t.Errorf("%s, %s: %+v", when, name, state.Board.Cards)
			case !page(name) && (strings.Contains(got, "ownerBoard") || title != "" && strings.Contains(got, title)):
				t.Errorf("%s, %s has the board", when, name)
			}
			if name == "the office's window" && count == 1 {
				board, _ := json.Marshal(state.Board)
				t.Logf("the snapshot's ownerBoard with one card: %s", board)
			}
		}
	}
	check("at the start", "", 0)
	card := ownerPut(t, d, gm, "Sign the 1.26.4 notes")
	check("after an add", "Sign the 1.26.4 notes", 1)
	if w := askBoard(t, d, callerPage, gm, hire, "POST", "/setup/gm/owner/done", `{"id":"`+card.ID+`"}`); w.Code != http.StatusOK {
		t.Fatalf("done: %d %s", w.Code, w.Body)
	}
	check("after a done", "", 0)
	askBoard(t, d, callerHire, gm, hire, "POST", "/setup/gm/owner/propose", `{"kind":"tidy","project":"App","title":"Old branches"}`)
	_, proposals := boardList(t, d, gm)
	if w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/decline", `{"id":"`+proposals[0].ID+`"}`); w.Code != http.StatusOK {
		t.Fatalf("decline: %d %s", w.Code, w.Body)
	}
	check("after a decline", "", 0)
	ownerPut(t, d, gm, "Look at the board")
	check("after a second add", "Look at the board", 1)
	// No stream for the GM's token, a hire's key or a tool's key (the demo holds a tool's): asked with a request already
	// hung up, so a stream let in by mistake ends at once.
	for name, headers := range map[string]map[string]string{"the GM's token": {gmTokenHeader: gm}, "a hire's key": {hireKeyHeader: hire},
		"a tool's key": {setupKeyHeader: d.access.SetupKey}} {
		ctx, hangUp := context.WithCancel(context.Background())
		hangUp()
		r := httptest.NewRequest("GET", "/events", nil).WithContext(ctx)
		r.Host, r.RemoteAddr = "localhost:7710", thisComputer
		for k, v := range headers {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		(&router{deck: d}).ServeHTTP(w, r)
		if w.Code != http.StatusUnauthorized || strings.Contains(w.Body.String(), "ownerBoard") {
			t.Errorf("/events with %s: %d %q", name, w.Code, w.Body)
		}
	}
	// The demo's reads: a tool's key is refused the board, and the demo's own answer has none of it.
	if w := askBoard(t, d, callerTool, gm, hire, "GET", "/setup/gm/owner", ""); w.Code != http.StatusForbidden {
		t.Errorf("a tool's read: %d", w.Code)
	}
	if w := askBoard(t, d, callerTool, gm, hire, "GET", "/setup/demo", ""); strings.Contains(w.Body.String(), "ownerBoard") || strings.Contains(w.Body.String(), "Look at the board") {
		t.Errorf("the demo's answer: %d %s", w.Code, w.Body)
	}
	// Another Mac's feed and the viewer's are made without it.
	d.mu.Lock()
	feed, viewer := peerFeedOf(d.withOwnerBoard(d.snapshot())), mustJSON(t, d.viewerSnapshot(false, func(s string) string { return s }))
	d.mu.Unlock()
	if strings.Contains(string(feed), "ownerBoard") || strings.Contains(viewer, "ownerBoard") || strings.Contains(viewer, "Look at the board") {
		t.Errorf("another Mac's feed or the viewer has the board: %s %s", feed, viewer)
	}
}

// 50 cards, then the 51st refused with a sentence, the file still holding 50; the same for 50 proposals.
func TestTheBoardHoldsFiftyCardsAndFiftyProposals(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	for i := range ownerBoardMost {
		ownerPut(t, d, gm, "Card "+string(rune('A'+i%26))+string(rune('a'+i/26)))
	}
	w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/add", `{"kind":"other","project":"P","title":"The 51st"}`)
	if w.Code != http.StatusConflict || w.Body.String() != errOwnerBoardFull.Error() {
		t.Errorf("the 51st: %d %q", w.Code, w.Body)
	}
	// 40 proposals from four other hires, 10 each (their most), then Rev's 10, then Rev's 51st over the board's most.
	for i := range ownerProposalsMost - ownerHireProposalsMost {
		if _, err := d.ownerBoard.propose(ownerAsk{Kind: "other", Project: "P", Title: "Proposal"}, "other"+strconv.Itoa(i/ownerHireProposalsMost), "Other", time.Now()); err != nil {
			t.Fatal(i, err)
		}
	}
	for i := range ownerHireProposalsMost + 1 {
		w := askBoard(t, d, callerHire, gm, hire, "POST", "/setup/gm/owner/propose", `{"kind":"other","project":"P","title":"Proposal"}`)
		if i < ownerHireProposalsMost && w.Code != http.StatusOK || i == ownerHireProposalsMost && (w.Code != http.StatusConflict || w.Body.String() != errOwnerProposalsFull.Error()) {
			t.Errorf("Rev's proposal %d: %d %q", i+1, w.Code, w.Body)
		}
	}
	// A proposal taken onto a full board is refused, and still waits.
	_, proposals := boardList(t, d, gm)
	if w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/add", `{"proposal":"`+proposals[0].ID+`"}`); w.Code != http.StatusConflict {
		t.Errorf("a proposal onto a full board: %d", w.Code)
	}
	var kept ownerBoardKept
	data, err := os.ReadFile(filepath.Join(supportDir, ownerBoardFile))
	if err != nil || json.Unmarshal(data, &kept) != nil || len(kept.Cards) != ownerBoardMost || len(kept.Proposals) != ownerProposalsMost || kept.Version != 1 {
		t.Errorf("the file: %v, %d cards, %d proposals", err, len(kept.Cards), len(kept.Proposals))
	}
	if info, err := os.Stat(filepath.Join(supportDir, ownerBoardFile)); err != nil || info.Mode().Perm() != 0o600 && os.PathSeparator == '/' {
		t.Errorf("the file's mode: %v %v", info, err)
	}
}

// A save that fails (a full disk, here a stand-in whose error names the store's path, as a real one does) answers 500
// with a sentence naming no part of the support folder, for every change; the log alone has the path (RTOB1 O7,
// RTOB1R1 O2). Nothing changes.
func TestAFailedSaveNamesNoPartOfTheSupportFolder(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	card := ownerPut(t, d, gm, "Before the disk filled")
	proposal, err := d.ownerBoard.propose(ownerAsk{Kind: "run", Project: "P", Title: "Waiting"}, "a1b2c3", "Rev", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	refuse := func(path string) error {
		if filepath.Base(path) == ownerBoardFile {
			return &os.PathError{Op: "open", Path: path, Err: errors.New("no space left on device")}
		}
		return nil
	}
	privateWriteRefused.Store(&refuse)
	t.Cleanup(func() { privateWriteRefused.Store(nil) })
	said := "The owner's board couldn't be written, so nothing changed. Smolcorp's log says why."
	for _, ask := range []struct {
		who        caller
		path, body string
	}{
		{callerGM, "/setup/gm/owner/add", `{"kind":"sign","project":"P","title":"T"}`},
		{callerGM, "/setup/gm/owner/add", `{"proposal":"` + proposal.ID + `"}`},
		{callerPage, "/setup/gm/owner/done", `{"id":"` + card.ID + `"}`},
		{callerGM, "/setup/gm/owner/decline", `{"id":"` + proposal.ID + `"}`},
		{callerHire, "/setup/gm/owner/propose", `{"kind":"look","project":"P","title":"T"}`},
	} {
		w := askBoard(t, d, ask.who, gm, hire, "POST", ask.path, ask.body)
		if w.Code != http.StatusInternalServerError || w.Body.String() != said || strings.Contains(w.Body.String(), supportDir) ||
			strings.Contains(w.Body.String(), ownerBoardFile) {
			t.Errorf("%s %s: %d %q", ask.path, ask.body, w.Code, w.Body)
		}
	}
	privateWriteRefused.Store(nil)
	if cards, proposals := boardList(t, d, gm); len(cards) != 1 || cards[0].ID != card.ID || len(proposals) != 1 || proposals[0].ID != proposal.ID {
		t.Errorf("after the failed saves: %+v %+v", cards, proposals)
	}
}

// Two adds at once, by counting (no -race): both kept, in memory and in the file, every id its own.
func TestTwoAddsAtOnceAreBothKept(t *testing.T) {
	file := filepath.Join(t.TempDir(), ownerBoardFile)
	b := loadOwnerBoard(file)
	const each = 20
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range each {
				if _, err := b.put(ownerAsk{Kind: "run", Project: "P", Title: "T"}, "gm", "", time.Now()); err != nil {
					t.Error(err)
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	cards, _ := b.view()
	again, _ := loadOwnerBoard(file).view()
	ids := map[string]bool{}
	for _, c := range cards {
		ids[c.ID] = true
	}
	if len(cards) != 2*each || len(ids) != 2*each || len(again) != 2*each {
		t.Errorf("%d cards, %d ids, %d in the file; want %d each", len(cards), len(ids), len(again), 2*each)
	}
}

// A file that can't be read: kept aside as it was, the board empty, and the next add writes a good file beside it.
func TestABadBoardFileIsKeptAsideAndNeverWrittenOver(t *testing.T) {
	for name, text := range map[string]string{
		"not JSON":        `{"version":1,"cards":[`,
		"another version": `{"version":2,"cards":[],"proposals":[]}`,
		"a card that doesn't check": `{"version":1,"cards":[{"id":"ob-0a0b0c0d","kind":"sign","project":"P","title":"<b>‮T</b>","detail":"","page":"",` +
			`"since":"2026-12-01T08:00:00Z","by":"gm","source":"board"}],"proposals":[]}`,
		"a card's id given by someone": `{"version":1,"cards":[{"id":"mine","kind":"sign","project":"P","title":"T","detail":"","page":"",` +
			`"since":"2026-12-01T08:00:00Z","by":"gm","source":"board"}],"proposals":[]}`,
		// RTOB1 O2: kept as it would be put up, trimmed; spaces kept around it were never a card's.
		"a title that isn't trimmed": `{"version":1,"cards":[{"id":"ob-0a0b0c0d","kind":"sign","project":"P","title":" T ","detail":"","page":"",` +
			`"since":"2026-12-01T08:00:00Z","by":"gm","source":"board"}],"proposals":[]}`,
		"a page that's a relative path": `{"version":1,"cards":[{"id":"ob-0a0b0c0d","kind":"sign","project":"P","title":"T","detail":"","page":"notes.md",` +
			`"since":"2026-12-01T08:00:00Z","by":"gm","source":"board"}],"proposals":[]}`,
	} {
		t.Run(name, func(t *testing.T) {
			folder := t.TempDir()
			file := filepath.Join(folder, ownerBoardFile)
			if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			b := loadOwnerBoard(file)
			if cards, proposals := b.view(); len(cards)+len(proposals) != 0 {
				t.Errorf("the board: %v %v", cards, proposals)
			}
			aside, _ := filepath.Glob(file + ".bad-*")
			if _, err := os.Stat(file); len(aside) != 1 || !os.IsNotExist(err) {
				t.Fatalf("kept aside: %v, the file: %v", aside, err)
			}
			if _, err := b.put(ownerAsk{Kind: "sign", Project: "P", Title: "After"}, "gm", "", time.Now()); err != nil {
				t.Fatal(err)
			}
			if kept, _ := os.ReadFile(aside[0]); string(kept) != text {
				t.Errorf("the bad file changed: %q", kept)
			}
			again, _ := loadOwnerBoard(file).view()
			if len(again) != 1 || again[0].Title != "After" {
				t.Errorf("the next file: %+v", again)
			}
		})
	}
	// A card's file that has since become a folder, or lies outside today's home (a home spelled another way), is a
	// good file: the load checks the text's shape alone, and the open looks at the disk (RTOB1 O5). The other disk's
	// path is absolute on each system: on Windows, a drive letter other than the home's (a path from / names no drive
	// there, so it isn't absolute and would set the whole file aside).
	t.Run("the disk and today's home aren't the file's", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), ownerBoardFile)
		folder := filepath.Join(homeDir, "now-a-folder.md")
		if err := os.Mkdir(folder, 0o700); err != nil {
			t.Fatal(err)
		}
		other := "/Volumes/Old/Users/ada/todo.md"
		if runtime.GOOS == "windows" {
			other = `D:\Old\Users\ada\todo.md`
			if strings.EqualFold(filepath.VolumeName(homeDir), "D:") {
				other = `E:\Old\Users\ada\todo.md`
			}
		}
		if !filepath.IsAbs(other) || filepath.Clean(other) != other || within(homeDir, other) {
			t.Fatalf("%s isn't an absolute, clean path outside the home folder %s", other, homeDir)
		}
		text := `{"version":1,"cards":[{"id":"ob-0a0b0c0d","kind":"look","project":"P","title":"T","detail":"","page":` + mustJSON(t, folder) +
			`,"since":"2026-12-01T08:00:00Z","by":"gm","source":"board"},{"id":"ob-0a0b0c0e","kind":"look","project":"P","title":"U","detail":"",` +
			`"page":` + mustJSON(t, other) + `,"since":"2026-12-01T08:00:00Z","by":"gm","source":"board"}],"proposals":[]}`
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		cards, _ := loadOwnerBoard(file).view()
		aside, _ := filepath.Glob(file + ".bad-*")
		if len(cards) != 2 || len(aside) != 0 || !slices.ContainsFunc(cards, func(c ownerCard) bool { return c.Page == other }) {
			t.Errorf("cards %+v, kept aside %v", cards, aside)
		}
	})
	// A second bad file in the same second never replaces the first one kept aside (RTOB1 O6).
	t.Run("an earlier aside stays", func(t *testing.T) {
		file := filepath.Join(t.TempDir(), ownerBoardFile)
		now := time.Now().Unix()
		for _, at := range []int64{now, now + 1} {
			for _, suffix := range []string{"", "-2"} {
				if err := os.WriteFile(file+".bad-"+strconv.FormatInt(at, 10)+suffix, []byte("earlier"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := os.WriteFile(file, []byte("later"), 0o600); err != nil {
			t.Fatal(err)
		}
		loadOwnerBoard(file)
		aside, _ := filepath.Glob(file + ".bad-*")
		var later, earlier int
		for _, name := range aside {
			switch data, _ := os.ReadFile(name); string(data) {
			case "later":
				later++
			case "earlier":
				earlier++
			}
		}
		if len(aside) != 5 || later != 1 || earlier != 4 {
			t.Errorf("kept aside: %v (%d later, %d earlier)", aside, later, earlier)
		}
	})
	// The deck reads its own: a bad file in the support folder at its start is kept aside, and its board is empty.
	d := newTestDeckAfter(t, func() {
		if err := os.WriteFile(filepath.Join(supportDir, ownerBoardFile), []byte("nonsense"), 0o600); err != nil {
			t.Fatal(err)
		}
	})
	managerOn(d)
	gm, _ := withGMAndAHire(t, d)
	if cards, _ := boardList(t, d, gm); len(cards) != 0 {
		t.Errorf("the deck's board: %v", cards)
	}
	if aside, _ := filepath.Glob(filepath.Join(supportDir, ownerBoardFile+".bad-*")); len(aside) != 1 {
		t.Errorf("kept aside: %v", aside)
	}
}

// §4's "Open the page": under the Mac app alone, and only a file that still checks: there now, a plain file once its
// links are resolved, in the home folder, an allowed extension. It opens through the core's opener, never really here.
func TestACardsFileOpensOnlyOnTheMacAndOnlyWhileItChecks(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	var opened []string
	saved := openURL
	t.Cleanup(func() { openURL = saved })
	openURL = func(target string) error { opened = append(opened, target); return nil }
	write := func(path string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	link := func(target, path string) string {
		t.Helper()
		if err := os.Symlink(target, path); err != nil {
			t.Skip("no symbolic links here:", err)
		}
		return path
	}
	notes := write(filepath.Join(homeDir, "Notes", "todo.md"))
	add := func(page string) string {
		t.Helper()
		w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/add", mustJSON(t, map[string]string{"kind": "look", "project": "P", "title": "T", "page": page}))
		var c ownerCard
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &c) != nil {
			t.Fatalf("add %s: %d %s", page, w.Code, w.Body)
		}
		return c.ID
	}
	// Off the Mac app (Linux, Windows, or a Mac core with no app): a sentence, nothing opened.
	card := add(notes)
	if w := askBoard(t, d, callerPage, gm, hire, "POST", "/setup/gm/owner/open", `{"id":"`+card+`"}`); w.Code != http.StatusConflict ||
		w.Body.String() != "A card's file opens only on the Mac, in Smolcorp's own window." || len(opened) != 0 {
		t.Errorf("off the Mac app: %d %q, opened %v", w.Code, w.Body, opened)
	}
	if w := askBoard(t, d, callerPage, gm, hire, "POST", "/setup/gm/owner/open", `{"id":"ob-00000000"}`); w.Code != http.StatusNotFound {
		t.Errorf("no such card: %d", w.Code)
	}
	hostedByTheMacApp(d)
	if status, _ := d.openOwnerPage(fileCard(notes), true); status != http.StatusOK || !slices.Equal(opened, []string{ownerCopyOf(fileCard(notes))}) {
		t.Fatalf("a file that checks: %d, opened %v", status, opened)
	}
	outside := write(filepath.Join(t.TempDir(), "outside.md"))
	script := write(filepath.Join(homeDir, "run.sh"))
	gone := write(filepath.Join(homeDir, "gone.md"))
	folder := filepath.Join(homeDir, "later.md")
	for name, page := range map[string]string{
		"no page":                             "",
		"a file gone since":                   gone,
		"a folder there now":                  folder,
		"a link out of the home folder":       link(outside, filepath.Join(homeDir, "out.md")),
		"a link to a script":                  link(script, filepath.Join(homeDir, "script.md")),
		"a link to a folder":                  link(filepath.Join(homeDir, "Notes"), filepath.Join(homeDir, "folder.md")),
		"a path outside the home folder":      outside,
		"a path that isn't clean":             homeDir + "/Notes/../Notes/todo.md",
		"a path with an extension that isn't": script,
	} {
		if name == "a file gone since" {
			if err := os.Remove(gone); err != nil {
				t.Fatal(err)
			}
		}
		if name == "a folder there now" {
			if err := os.Mkdir(folder, 0o700); err != nil {
				t.Fatal(err)
			}
		}
		if status, said := d.openOwnerPage(fileCard(page), true); status != http.StatusConflict || said == "" {
			t.Errorf("%s: %d %v", name, status, said)
		}
	}
	if len(opened) != 1 {
		t.Errorf("opened %v, want the one file that checks", opened)
	}
}

// fileCard is a card with page as its page, for openOwnerPage.
func fileCard(page string) ownerCard {
	return ownerCard{ID: "ob-0000f11e", ownerAsk: ownerAsk{Kind: "look", Project: "P", Title: "T", Page: page}, Source: "board", By: "gm"}
}

// ownerCopyOf is where a card's file is copied to be opened (openOwnerFile).
func ownerCopyOf(card ownerCard) string {
	return filepath.Join(supportDir, ownerOpenFolder, card.ID+strings.ToLower(filepath.Ext(card.Page)))
}

func mustResolve(t *testing.T, path string) string {
	t.Helper()
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return real
}

// askOffice is a request to the office's routes from this computer: with the key named (the window's or a paired
// device's, in the hook key's header, as the office in a window sends it), or with setup's headers alone.
func askOffice(t *testing.T, d *Deck, target, key, userAgent string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest("POST", target, nil)
	r.Host, r.RemoteAddr = "localhost:7710", thisComputer
	if key != "" {
		r.Header.Set(hookKeyHeader, key)
	}
	if userAgent != "" {
		r.Header.Set("User-Agent", userAgent)
	}
	for k, v := range headers {
		r.Header.Set(k, v)
	}
	w := httptest.NewRecorder()
	(&router{deck: d}).ServeHTTP(w, r)
	return w
}

// officeCallers are the board's office routes' callers: the window, a phone, the screen saver (by the name it paired
// under, and by its program with a phone's key), and the GM's token, a hire's key, a tool's key and nothing, none of
// which is the office's.
type officeCaller struct {
	name, key, userAgent string
	headers              map[string]string
}

func officeCallers(t *testing.T, d *Deck, gm, hire string) []officeCaller {
	t.Helper()
	d.mu.Lock()
	phone, saver := d.access.Phones.Pair("iPhone", true), d.access.Phones.Pair(phoneName("Mozilla/5.0 SauzzeDeckScreenSaver/1.0"), true)
	window, tool := d.access.WindowKey, d.access.SetupKey
	d.mu.Unlock()
	return []officeCaller{
		{name: "window", key: window},
		{name: "phone", key: phone},
		{name: "screen saver", key: saver},
		{name: "screen saver's program", key: phone, userAgent: "Mozilla/5.0 SauzzeDeckScreenSaver/1.0"},
		{name: "GM", headers: map[string]string{gmTokenHeader: gm, setupHeader: "1"}},
		{name: "hire", headers: map[string]string{hireKeyHeader: hire, setupHeader: "1"}},
		{name: "tool", headers: map[string]string{setupKeyHeader: tool, setupHeader: "1"}},
		{name: "nobody"},
	}
}

// R1: the office's Done, POST /owner/done, against every caller: the window and a phone take the card down, and the
// GM's inbox hears owner-done each time; the screen saver is refused as the snapshot leaves it out; the GM, a hire, a
// tool and nobody aren't the office (401). Nothing but a let-in caller changes the board.
func TestTheOfficesDoneAgainstEveryCaller(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	want := map[string]int{"window": http.StatusOK, "phone": http.StatusOK, "screen saver": http.StatusForbidden,
		"screen saver's program": http.StatusForbidden}
	for _, c := range officeCallers(t, d, gm, hire) {
		card := ownerPut(t, d, gm, "For the "+c.name)
		before := len(ownerEvents(d))
		w := askOffice(t, d, "/owner/done?id="+card.ID, c.key, c.userAgent, c.headers)
		status, ok := want[c.name]
		if !ok {
			status = http.StatusUnauthorized
		}
		cards, _ := boardList(t, d, gm)
		up := slices.ContainsFunc(cards, func(kept ownerCard) bool { return kept.ID == card.ID })
		events := ownerEvents(d)[before:]
		switch {
		case w.Code != status:
			t.Errorf("%s: %d %q, want %d", c.name, w.Code, w.Body, status)
		case status == http.StatusOK && (up || len(events) != 1 || events[0].Kind != eventKindOwnerDone ||
			mustJSON(t, events[0].Owner) != `{"id":"`+card.ID+`","title":"For the `+c.name+`","by":"owner"}`):
			t.Errorf("%s: still up %v, the inbox %+v", c.name, up, events)
		case status != http.StatusOK && (!up || len(events) != 0):
			t.Errorf("%s: refused, yet the card went (%v) or the GM heard (%+v)", c.name, !up, events)
		case status == http.StatusForbidden && w.Body.String() != ownerDoneRefusal:
			t.Errorf("%s: %q", c.name, w.Body)
		}
	}
	// A card that isn't there, from the window: 404, and the GM hears nothing.
	before := len(ownerEvents(d))
	if w := askOffice(t, d, "/owner/done?id=ob-00000000", d.access.WindowKey, "", nil); w.Code != http.StatusNotFound || len(ownerEvents(d)) != before {
		t.Errorf("no such card: %d", w.Code)
	}
}

// R1: the office's Open, POST /owner/open, against every caller: the window alone, under the Mac app alone, and with
// every check again; a phone and the screen saver get a sentence and nothing is opened; the GM, a hire, a tool and
// nobody aren't the office (401).
func TestTheOfficesOpenAgainstEveryCaller(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	var opened []string
	saved := openURL
	t.Cleanup(func() { openURL = saved })
	openURL = func(target string) error { opened = append(opened, target); return nil }
	notes := filepath.Join(homeDir, "notes.md")
	if err := os.WriteFile(notes, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/add", mustJSON(t, map[string]string{"kind": "look", "project": "P", "title": "T", "page": notes}))
	var card ownerCard
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &card) != nil {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	callers := officeCallers(t, d, gm, hire)
	// Off the Mac app, the window is told so, and nothing opens.
	if w := askOffice(t, d, "/owner/open?id="+card.ID, d.access.WindowKey, "", nil); w.Code != http.StatusConflict ||
		w.Body.String() != "A card's file opens only on the Mac, in Smolcorp's own window." || len(opened) != 0 {
		t.Errorf("off the Mac app: %d %q, opened %v", w.Code, w.Body, opened)
	}
	hostedByTheMacApp(d)
	for _, c := range callers {
		w := askOffice(t, d, "/owner/open?id="+card.ID, c.key, c.userAgent, c.headers)
		switch c.name {
		case "window":
			if w.Code != http.StatusOK || !slices.Equal(opened, []string{ownerCopyOf(card)}) {
				t.Errorf("the window: %d %q, opened %v", w.Code, w.Body, opened)
			}
		case "phone", "screen saver", "screen saver's program":
			if w.Code != http.StatusForbidden || w.Body.String() != ownerOpenRefusal {
				t.Errorf("%s: %d %q", c.name, w.Code, w.Body)
			}
		default:
			if w.Code != http.StatusUnauthorized {
				t.Errorf("%s: %d %q", c.name, w.Code, w.Body)
			}
		}
	}
	// The office in a browser on this computer, whose key the browser's history keeps, opens no file (RTOB1 O11).
	d.mu.Lock()
	browser := d.access.BrowserKey
	d.mu.Unlock()
	if w := askOffice(t, d, "/owner/open?id="+card.ID, browser, "", nil); w.Code != http.StatusForbidden || w.Body.String() != ownerOpenRefusal {
		t.Errorf("the office in a browser: %d %q", w.Code, w.Body)
	}
	if len(opened) != 1 {
		t.Errorf("opened %v, want the window's one", opened)
	}
	// Every check again: the file gone since, then a card nobody has.
	if err := os.Remove(notes); err != nil {
		t.Fatal(err)
	}
	if w := askOffice(t, d, "/owner/open?id="+card.ID, d.access.WindowKey, "", nil); w.Code != http.StatusConflict || w.Body.String() != ownerFileWords {
		t.Errorf("a file gone since: %d %q", w.Code, w.Body)
	}
	if w := askOffice(t, d, "/owner/open?id=ob-00000000", d.access.WindowKey, "", nil); w.Code != http.StatusNotFound {
		t.Errorf("no such card: %d", w.Code)
	}
	if len(opened) != 1 {
		t.Errorf("opened %v after the refusals", opened)
	}
}

// R1, its addition: the Mac's window has no link opener, so the office sends every Open to /owner/open, web
// pages too. A card's https:// page opens through the core's browser opener (a stand-in here), from the office's
// window and from Setup's /setup/gm/owner/open, its address checked again as it was at add; a card changed since to
// http:, javascript: or an address a card can't hold opens nothing. A phone still gets a sentence.
func TestACardsWebPageOpensThroughTheBrowserOpener(t *testing.T) {
	d, gm, hire := ownerDeck(t)
	var opened []string
	saved := openURL
	t.Cleanup(func() { openURL = saved })
	openURL = func(target string) error { opened = append(opened, target); return nil }
	const address = "https://example.com/pr/12?tab=files"
	w := askBoard(t, d, callerGM, gm, hire, "POST", "/setup/gm/owner/add", mustJSON(t, map[string]string{"kind": "look", "project": "P", "title": "T", "page": address}))
	var card ownerCard
	if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &card) != nil {
		t.Fatalf("add: %d %s", w.Code, w.Body)
	}
	callers := officeCallers(t, d, gm, hire)
	window, phone := callers[0], callers[1]
	if w := askOffice(t, d, "/owner/open?id="+card.ID, window.key, "", nil); w.Code != http.StatusOK || !slices.Equal(opened, []string{address}) {
		t.Errorf("the window: %d %q, opened %v", w.Code, w.Body, opened)
	}
	if w := askBoard(t, d, callerPage, gm, hire, "POST", "/setup/gm/owner/open", `{"id":"`+card.ID+`"}`); w.Code != http.StatusOK || len(opened) != 2 || opened[1] != address {
		t.Errorf("Setup: %d %q, opened %v", w.Code, w.Body, opened)
	}
	if w := askOffice(t, d, "/owner/open?id="+card.ID, phone.key, "", nil); w.Code != http.StatusForbidden || w.Body.String() != ownerOpenRefusal || len(opened) != 2 {
		t.Errorf("a phone: %d %q, opened %v", w.Code, w.Body, opened)
	}

	// A card changed since it was put up (by hand in its file, or a file source's): checked again, nothing opens.
	for _, changed := range []string{"http://example.com/pr/12", "javascript:alert(1)", "HTTPS://example.com/x", "https://ada@example.com/x",
		"https://example.com/a b", "https://", "https://example.com/" + strings.Repeat("a", 481), "https://example.com/x‮",
		"https://127.0.0.1:7710/setup", "https://localhost/", "https://printer.local/", "https://[::1]/"} {
		d.ownerBoard.mu.Lock()
		for i := range d.ownerBoard.cards {
			if d.ownerBoard.cards[i].ID == card.ID {
				d.ownerBoard.cards[i].Page = changed
			}
		}
		d.ownerBoard.mu.Unlock()
		if w := askOffice(t, d, "/owner/open?id="+card.ID, window.key, "", nil); w.Code != http.StatusConflict || w.Body.String() != ownerAddressWords {
			t.Errorf("%q from the window: %d %q", changed, w.Code, w.Body)
		}
		if w := askBoard(t, d, callerPage, gm, hire, "POST", "/setup/gm/owner/open", `{"id":"`+card.ID+`"}`); w.Code != http.StatusConflict {
			t.Errorf("%q from Setup: %d %q", changed, w.Code, w.Body)
		}
	}
	if len(opened) != 2 {
		t.Errorf("opened %v, want the two asks of the address as it was put up", opened)
	}
	// The office in a browser opens a web page, under the Mac app too (RTOB1 O11: only a file is the Mac window's).
	d.ownerBoard.mu.Lock()
	for i := range d.ownerBoard.cards {
		if d.ownerBoard.cards[i].ID == card.ID {
			d.ownerBoard.cards[i].Page = address
		}
	}
	d.ownerBoard.mu.Unlock()
	hostedByTheMacApp(d)
	d.mu.Lock()
	browser := d.access.BrowserKey
	d.mu.Unlock()
	if w := askOffice(t, d, "/owner/open?id="+card.ID, browser, "", nil); w.Code != http.StatusOK || len(opened) != 3 || opened[2] != address {
		t.Errorf("the office in a browser: %d %q, opened %v", w.Code, w.Body, opened)
	}
}

// One hire has at most 10 proposals waiting, so it can't take the others' places (RTOB1 O9): its 11th is refused with
// a sentence, nothing kept and nothing told, while another hire still proposes; once the GM goes through one, it
// proposes again.
func TestOneHireHasAtMostTenProposalsWaiting(t *testing.T) {
	m := newMailDeck(t)
	propose := func(as who, title string) *httptest.ResponseRecorder {
		return m.call(t, as, "POST", "/setup/gm/owner/propose", `{"kind":"look","project":"P","title":"`+title+`"}`)
	}
	for i := range ownerHireProposalsMost {
		if w := propose(asRev, "Rev "+strconv.Itoa(i)); w.Code != http.StatusOK {
			t.Fatalf("Rev's proposal %d: %d %s", i+1, w.Code, w.Body)
		}
	}
	told := len(ownerEvents(m.d))
	if w := propose(asRev, "Rev's 11th"); w.Code != http.StatusConflict || w.Body.String() != errOwnerHireProposalsFull.Error() {
		t.Errorf("Rev's 11th: %d %q", w.Code, w.Body)
	}
	if _, proposals := boardList(t, m.d, m.gm); len(proposals) != ownerHireProposalsMost || len(ownerEvents(m.d)) != told {
		t.Errorf("after Rev's 11th: %d waiting, %d told (want %d, %d)", len(proposals), len(ownerEvents(m.d)), ownerHireProposalsMost, told)
	}
	if w := propose(asJanitor, "Janitor's"); w.Code != http.StatusOK {
		t.Errorf("Janitor's: %d %q", w.Code, w.Body)
	}
	_, proposals := boardList(t, m.d, m.gm)
	if w := m.call(t, asGM, "POST", "/setup/gm/owner/decline", `{"id":"`+proposals[0].ID+`"}`); w.Code != http.StatusOK {
		t.Fatalf("decline: %d %s", w.Code, w.Body)
	}
	if w := propose(asRev, "Rev's again"); w.Code != http.StatusOK {
		t.Errorf("Rev's after a decline: %d %q", w.Code, w.Body)
	}
}

// A proposal is a desk's words for the GM's inbox, as its mail to the GM is, so it obeys AQ10 (RTOB1 B1): on the
// sandboxMail rig, a desk outside a sandbox can't propose to the GM in its own, nor a desk in its sandbox to a GM
// without one, nor any desk to a GM started by hand on either side; each is refused with AQ10's own words, mail's
// refusal word for word, with nothing kept and nothing told. A desk on the GM's side proposes.
func TestAProposalCrossesTheSandboxOnlyAsMailDoes(t *testing.T) {
	m := sandboxMail(t)
	propose := func(as who) *httptest.ResponseRecorder {
		return m.call(t, as, "POST", "/setup/gm/owner/propose", `{"kind":"look","project":"P","title":"Across","detail":"A desk's own words."}`)
	}
	mail := func(as who) *httptest.ResponseRecorder {
		return m.send(t, as, `{"to":"gm","text":"A desk's own words."}`)
	}
	refused := func(when string, as who, want string) {
		t.Helper()
		_, before := boardList(t, m.d, m.gm)
		told := len(ownerEvents(m.d))
		w, sent := propose(as), mail(as)
		_, after := boardList(t, m.d, m.gm)
		if w.Code != http.StatusForbidden || w.Body.String() != want || sent.Code != http.StatusForbidden || sent.Body.String() != want {
			t.Errorf("%s: propose %d %q, mail %d %q, want 403 %q for both", when, w.Code, w.Body, sent.Code, sent.Body, want)
		}
		if len(after) != len(before) || len(ownerEvents(m.d)) != told {
			t.Errorf("%s: %d proposals waiting (were %d), %d told (were %d)", when, len(after), len(before), len(ownerEvents(m.d)), told)
		}
	}
	let := func(when string, as who) {
		t.Helper()
		if w := propose(as); w.Code != http.StatusOK {
			t.Errorf("%s: %d %q", when, w.Code, w.Body)
		}
	}
	// The GM in its sandbox: Janitor, outside one, is refused; Rev, in its own, proposes.
	refused("Janitor to the GM in its sandbox", asJanitor, "The GM"+intoSandboxed)
	let("Rev to the GM in its sandbox", asRev)
	// The GM outside one: Rev, in its sandbox, is refused; Janitor proposes.
	setSandboxed(t, "g1", false)
	refused("Rev to the GM without one", asRev, "The GM"+outOfSandbox)
	let("Janitor to the GM without one", asJanitor)
	// A GM started by hand allowed, with the hired GM in its sandbox: on either side, so no desk proposes.
	setSandboxed(t, "g1", true)
	hostedByTheMacApp(m.d)
	m.d.mu.Lock()
	m.d.config.GMByHand = true
	m.d.mu.Unlock()
	refused("Rev to a GM started by hand", asRev, "A desk can't type or send mail into the GM"+gmOnEitherSide)
	refused("Janitor to a GM started by hand", asJanitor, "A desk can't type or send mail into the GM"+gmOnEitherSide)
}

// setSandboxed sets whether the registry's hire id is in its sandbox.
func setSandboxed(t *testing.T, id string, in bool) {
	t.Helper()
	if err := updateRegistry(func(f *registryFile) {
		for i := range f.hires {
			if f.hires[i].ID == id {
				f.hires[i].Sandboxed = in
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
}

// The decline's mail obeys AQ10 too (RTOB1 N2): the GM in its sandbox turns down a proposal Janitor, outside one, made
// before the sides changed. The proposal is turned down; the answer's note has AQ10's own sentence, and the outbox
// holds nothing new. A proposal of a desk on the GM's side is mailed, as before.
func TestADeclineIsMailedOnlyOnTheGMsSideOfTheSandbox(t *testing.T) {
	m := sandboxMail(t)
	across, err := m.d.ownerBoard.propose(ownerAsk{Kind: "run", Project: "P", Title: "From before"}, "d4e5f6", "Janitor", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	before := len(m.outbox(t, asPage, ""))
	w := m.call(t, asGM, "POST", "/setup/gm/owner/decline", `{"id":"`+across.ID+`","reason":"Not now."}`)
	answer := decoded(t, w)
	if want := "The proposal is turned down, but its hire couldn't be mailed: Janitor" + outOfSandbox; w.Code != http.StatusOK ||
		answer["declined"] != true || answer["note"] != want || answer["mail"] != nil {
		t.Errorf("across: %d %v, want the note %q", w.Code, answer, want)
	}
	if got := len(m.outbox(t, asPage, "")) - before; got != 0 {
		t.Errorf("the outbox holds %d new messages", got)
	}
	if _, waiting := boardList(t, m.d, m.gm); len(waiting) != 0 {
		t.Errorf("still waiting: %+v", waiting)
	}
	same, err := m.d.ownerBoard.propose(ownerAsk{Kind: "run", Project: "P", Title: "Same side"}, "a1b2c3", "Rev", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if w := m.call(t, asGM, "POST", "/setup/gm/owner/decline", `{"id":"`+same.ID+`"}`); w.Code != http.StatusOK || decoded(t, w)["mail"] == nil {
		t.Errorf("the same side: %d %s", w.Code, w.Body)
	}
	if got := len(m.outbox(t, asPage, "")) - before; got != 1 {
		t.Errorf("the outbox holds %d new messages, want Rev's 1", got)
	}
	// A GM started by hand allowed, the hired GM in its sandbox (RTOB1R1 O6): its token may be held on either side, so
	// neither Rev nor Janitor is mailed. Both proposals are turned down, each with gmOnEitherSide's note.
	hostedByTheMacApp(m.d)
	m.d.mu.Lock()
	m.d.config.GMByHand = true
	m.d.mu.Unlock()
	for _, from := range []struct{ id, name string }{{"a1b2c3", "Rev"}, {"d4e5f6", "Janitor"}} {
		p, err := m.d.ownerBoard.propose(ownerAsk{Kind: "run", Project: "P", Title: "By hand"}, from.id, from.name, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		w := m.call(t, asGM, "POST", "/setup/gm/owner/decline", `{"id":"`+p.ID+`","reason":"Not now."}`)
		want := "The proposal is turned down, but its hire couldn't be mailed: The GM can't type or send mail into " + from.name + gmOnEitherSide
		if answer := decoded(t, w); w.Code != http.StatusOK || answer["declined"] != true || answer["note"] != want || answer["mail"] != nil {
			t.Errorf("by hand, %s: %d %v, want the note %q", from.name, w.Code, answer, want)
		}
	}
	if got := len(m.outbox(t, asPage, "")) - before; got != 1 {
		t.Errorf("by hand: the outbox holds %d new messages, want Rev's 1 from before", got)
	}
	if _, waiting := boardList(t, m.d, m.gm); len(waiting) != 0 {
		t.Errorf("by hand: still waiting: %+v", waiting)
	}
}

// The decline's mail finds its hire by id alone (RTOB1 O8), never by a name, a nickname or a bot's: a proposal whose
// hire has failed since isn't mailed, nor one whose "id" is a hire's name (Rev), which mail's own lookup would find.
func TestADeclinesHireIsFoundByIDAlone(t *testing.T) {
	m := newMailDeck(t)
	before := len(m.outbox(t, asPage, ""))
	for _, hireID := range []string{"f1", "Rev"} {
		p, err := m.d.ownerBoard.propose(ownerAsk{Kind: "run", Project: "P", Title: "Gone"}, hireID, "Gone", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		w := m.call(t, asGM, "POST", "/setup/gm/owner/decline", `{"id":"`+p.ID+`"}`)
		if answer := decoded(t, w); w.Code != http.StatusOK || answer["note"] != "The proposal is turned down, but its hire couldn't be mailed: The hire who proposed it is gone." {
			t.Errorf("%s: %d %v", hireID, w.Code, answer)
		}
	}
	if got := len(m.outbox(t, asPage, "")) - before; got != 0 {
		t.Errorf("the outbox holds %d new messages", got)
	}
}
