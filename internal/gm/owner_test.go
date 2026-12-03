package gm

import (
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"
)

// `smolcorp gm owner` and its MCP tools (OB1): what each sends the app, and a hire's propose signed with its key alone.

const ownerBoardForTests = `{"cards":[{"id":"ob-3f9a01c2","kind":"decide","project":"Tardi","title":"T relic: keep it?","detail":"Two ways.\nPick one.",` +
	`"page":"https://example.com/t","since":"2026-11-30T15:58:00Z","by":"gm","source":"board"}],"count":1,` +
	`"proposals":[{"id":"op-0a1b2c3d","kind":"look","project":"Docs","title":"New guide","detail":"","page":"","since":"2026-12-01T08:00:00Z",` +
	`"by":"hire:Rev","hire":"a1b2c3"}],"cardsMost":50,"proposalsMost":50}`

func ownerApp(t *testing.T) (*fakeApp, *[]string) {
	t.Helper()
	var mu sync.Mutex
	bodies := &[]string{}
	app := newFakeApp(t, func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		*bodies = append(*bodies, string(data))
		mu.Unlock()
		switch {
		case r.Method == "GET" && r.URL.Path == "/setup/gm/owner":
			serve([]byte(ownerBoardForTests), 200)(w, r)
		case r.Method == "POST" && r.URL.Path == "/setup/gm/owner/add":
			serve([]byte(`{"id":"ob-11112222","kind":"sign","project":"P","title":"T"}`), 200)(w, r)
		case r.Method == "POST" && r.URL.Path == "/setup/gm/owner/done":
			serve([]byte(`{"id":"ob-3f9a01c2"}`), 200)(w, r)
		case r.Method == "POST" && r.URL.Path == "/setup/gm/owner/decline":
			serve([]byte(`{"id":"op-0a1b2c3d","declined":true,"note":"The proposal is turned down, but its hire couldn't be mailed: Rev is already gone."}`), 200)(w, r)
		case r.Method == "POST" && r.URL.Path == "/setup/gm/owner/propose":
			serve([]byte(`{"id":"op-99998888","waiting":true,"said":"It waits for the GM."}`), 200)(w, r)
		default:
			w.WriteHeader(404)
		}
	})
	return app, bodies
}

func TestOwnerCommandsSendWhatTheAppReads(t *testing.T) {
	app, bodies := ownerApp(t)
	env := app.env(t, withToken())
	code, out, errOut := runGM(env, "owner", "list")
	if code != 0 || !strings.HasPrefix(out, "The owner's board: 1 card(s), oldest first.\n- ob-3f9a01c2 [decide] Tardi: T relic: keep it? (since 2026-11-30T15:58:00Z, by gm)\n  Two ways. Pick one.\n  page: https://example.com/t\n") ||
		!strings.Contains(out, "Proposals waiting: 1.\n- op-0a1b2c3d [look] Docs: New guide (from hire:Rev, since 2026-12-01T08:00:00Z)\n") {
		t.Errorf("owner list: %d %q %q", code, out, errOut)
	}
	steps := []struct {
		args       []string
		path, body string
		said       string
	}{
		{[]string{"owner", "add", "--kind", "sign", "--project", "P", "--title", "T", "--detail", "D", "--page", "https://example.com/x"}, "/setup/gm/owner/add",
			`{"kind":"sign","project":"P","title":"T","detail":"D","page":"https://example.com/x"}`, "Card ob-11112222 is up on the owner's board.\n"},
		{[]string{"owner", "add", "--proposal", "op-0a1b2c3d"}, "/setup/gm/owner/add", `{"proposal":"op-0a1b2c3d"}`, "Card ob-11112222 is up on the owner's board.\n"},
		{[]string{"owner", "done", "ob-3f9a01c2"}, "/setup/gm/owner/done", `{"id":"ob-3f9a01c2"}`, "Card ob-3f9a01c2 is down.\n"},
		{[]string{"owner", "decline", "op-0a1b2c3d", "--reason", "Not now."}, "/setup/gm/owner/decline", `{"id":"op-0a1b2c3d","reason":"Not now."}`,
			"Proposal op-0a1b2c3d is turned down. The proposal is turned down, but its hire couldn't be mailed: Rev is already gone.\n"},
	}
	for i, s := range steps {
		code, out, errOut := runGM(env, s.args...)
		app.mu.Lock()
		last := app.reqs[len(app.reqs)-1]
		app.mu.Unlock()
		if code != 0 || out != s.said || last.Method != "POST" || last.Path != s.path || (*bodies)[i+1] != s.body || last.Header.Get(tokenHeader) != fakeToken {
			t.Errorf("%v: %d %q %q, sent %s %s %s", s.args, code, out, errOut, last.Method, last.Path, (*bodies)[i+1])
		}
	}
	// --json gives the app's answer as served, which the MCP tools read.
	if code, out, _ := runGM(env, "owner", "list", "--json"); code != 0 || !strings.Contains(out, `"proposalsMost": 50`) {
		t.Errorf("owner list --json: %d %q", code, out)
	}
}

func TestOwnerProposeIsAHiresAloneSignedWithItsKey(t *testing.T) {
	app, bodies := ownerApp(t)
	code, _, errOut := runGM(app.env(t, withToken()), "owner", "propose", "--kind", "look", "--project", "Docs", "--title", "New guide")
	if code != exitApp || !strings.Contains(errOut, "owner propose is a hire's") || len(app.reqs) != 0 {
		t.Errorf("the GM's propose: %d %q, %d requests", code, errOut, len(app.reqs))
	}
	hire := app.env(t, map[string]string{hireKeyEnv: fakeHireKey, tokenEnv: fakeToken})
	code, out, errOut := runGM(hire, "owner", "propose", "--kind", "look", "--project", "Docs", "--title", "New guide", "--detail", "Line one")
	if code != 0 || out != "Proposed (id op-99998888). It waits for the GM.\n" || len(app.reqs) != 1 {
		t.Fatalf("a hire's propose: %d %q %q", code, out, errOut)
	}
	sent := app.reqs[0]
	if sent.Path != "/setup/gm/owner/propose" || sent.Header.Get(hireHeader) != fakeHireKey || sent.Header.Get(tokenHeader) != "" ||
		(*bodies)[0] != `{"kind":"look","project":"Docs","title":"New guide","detail":"Line one"}` {
		t.Errorf("sent %s %q, hire key %q, token %q", sent.Path, (*bodies)[0], sent.Header.Get(hireHeader), sent.Header.Get(tokenHeader))
	}
	// Everything else is the GM's: a hire is refused before anything is sent.
	for _, args := range [][]string{{"owner", "list"}, {"owner", "add", "--proposal", "op-0a1b2c3d"}, {"owner", "done", "ob-3f9a01c2"}} {
		if code, _, errOut := runGM(hire, args...); code != exitApp || !strings.Contains(errOut, "`smolcorp gm owner propose`") {
			t.Errorf("a hire's %v: %d %q", args, code, errOut)
		}
	}
	if len(app.reqs) != 1 {
		t.Errorf("%d requests, want the propose alone", len(app.reqs))
	}
}

func TestOwnerUsageIsRefusedBeforeAnythingIsSent(t *testing.T) {
	app, _ := ownerApp(t)
	env := app.env(t, withToken())
	for _, args := range [][]string{
		{"owner"}, {"owner", "show"}, {"owner", "list", "extra"}, {"owner", "list", "--kind", "sign"},
		{"owner", "add"}, {"owner", "add", "--kind", "sign", "--project", "P"},
		{"owner", "add", "--proposal", "op-0a1b2c3d", "--title", "T"}, {"owner", "add", "--kind", "sign", "--project", "P", "--title", "T", "--reason", "R"},
		{"owner", "done"}, {"owner", "done", "a", "b"}, {"owner", "done", "ob-3f9a01c2", "--reason", "R"}, {"owner", "decline"},
		{"owner", "decline", "op-0a1b2c3d", "--title", "T"}, {"owner", "propose", "--kind", "look"},
		{"owner", "propose", "--proposal", "op-0a1b2c3d", "--kind", "look", "--project", "P", "--title", "T"},
	} {
		if code, _, errOut := runGM(env, args...); code != exitUsage || !strings.Contains(errOut, "owner") {
			t.Errorf("%v: %d %q", args, code, errOut)
		}
	}
	if len(app.reqs) != 0 {
		t.Errorf("%d requests sent for usage errors", len(app.reqs))
	}
}

func TestOwnerMCPToolsAreTheCommands(t *testing.T) {
	tools := map[string]mcpTool{}
	for _, tool := range mcpTools() {
		tools[tool.Name] = tool
	}
	for name, c := range map[string]struct {
		args map[string]any
		want []string
	}{
		"owner_list":    {map[string]any{}, []string{"owner", "list"}},
		"owner_add":     {map[string]any{"kind": "run", "project": "P", "title": "T", "page": "https://example.com"}, []string{"owner", "add", "--kind", "run", "--project", "P", "--title", "T", "--page", "https://example.com"}},
		"owner_done":    {map[string]any{"id": "ob-3f9a01c2"}, []string{"owner", "done", "ob-3f9a01c2"}},
		"owner_decline": {map[string]any{"id": "op-0a1b2c3d", "reason": "Not now."}, []string{"owner", "decline", "op-0a1b2c3d", "--reason", "Not now."}},
	} {
		got, err := tools[name].Args(c.args)
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%s: %v %v, want %v", name, got, err, c.want)
		}
	}
	if _, err := tools["owner_done"].Args(map[string]any{}); err == nil {
		t.Error("owner_done without an id")
	}
	// No propose tool: hires have no MCP tools, only the GM's plugin does.
	if _, has := tools["owner_propose"]; has {
		t.Error("an owner_propose tool")
	}
	schema, _ := json.Marshal(tools["owner_add"].Props["kind"])
	if !strings.Contains(string(schema), `"sign-in"`) || !strings.Contains(string(schema), `"other"`) {
		t.Errorf("owner_add's kinds: %s", schema)
	}
}

// The catch-all keeps every other path under /setup/gm/owner/ the page's (the exact rows are the Go app's alone).
func TestRoutesFixtureKeepsTheRestOfTheOwnersBoardForThePage(t *testing.T) {
	var table struct {
		Routes []struct {
			Method, Path string
			Callers      []string
		} `json:"routes"`
	}
	if err := json.Unmarshal(fixture(t, "routes.json"), &table); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(table.Routes, func(r struct {
		Method, Path string
		Callers      []string
	}) bool {
		return r.Method == "*" && r.Path == "/setup/gm/owner/*"
	})
	if i < 0 || !slices.Equal(table.Routes[i].Callers, []string{"page"}) {
		t.Errorf("* /setup/gm/owner/*: %d", i)
	}
}
