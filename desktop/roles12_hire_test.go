//go:build !windows

package desktop

import (
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

// The General Manager hires each of the library's twelve by its id, as `smolcorp gm hire --role <id>` asks, on its
// brief from the library, started behind the guard every role's hire has.
func TestTheGMHiresEachOfTheLibrarysTwelve(t *testing.T) {
	library := briefLibrary{files: bundledBriefs()}
	for _, id := range libraryRoles12 {
		t.Run(id, func(t *testing.T) {
			at := slices.IndexFunc(shippedRoles, func(r Role) bool { return r.ID == id })
			if at < 0 {
				t.Fatalf("no %s ships", id)
			}
			role := shippedRoles[at]
			text, _ := library.source(id)
			done := parseBriefFrontMatter(text).values["done_signal"]
			d, r, _, token := gmHireDeck(t)
			code, answer := postGMHire(t, d, asGMCaller, token, `{"role":`+mustJSON(t, id)+`}`)
			var said map[string]any
			if json.Unmarshal([]byte(answer), &said) != nil || code != http.StatusOK || said["ok"] != true || !r.tmux.ran("new-session") {
				t.Fatalf("the GM's hire of %s: %d %q", id, code, answer)
			}
			got := registered(t)
			if len(got) != 1 || got[0].Role != id || got[0].Brief == "" {
				t.Fatalf("registry %+v, want one %s with its brief", got, role.Name)
			}
			brief, err := os.ReadFile(got[0].Brief)
			if err != nil || !strings.Contains(string(brief), "# Brief: "+role.Name) || done == "" || !strings.Contains(string(brief), "`"+done+":") ||
				!strings.Contains(string(brief), role.Questions[0]) {
				t.Errorf("%s's brief (%v), want the library's, ending on %q:\n%s", id, err, done, brief)
			}
			if settings := startedSettings(t, got[0].ID); !strings.Contains(settings, `"args":["guard","--groups",`) {
				t.Errorf("%s starts without the guard: %s", id, settings)
			}
		})
	}
}

// Setup's roles and the office's held desks list the twelve as they ship, after the rest, in a new office and in one
// set up before them (whose roles get them at the end, in the same order). Easy setup shows the first few roles and
// finds the rest by name, as it did; the office's strip slides along them, as it did.
func TestThePickerAndTheRosterListTheTwelveByKind(t *testing.T) {
	core := len(shippedRoles) - len(libraryRoles12)
	for _, office := range []struct{ name, config string }{
		{"a new office", ""},
		{"an office from 1.26.2", `{"roles": ` + mustJSON(t, shippedRoles[:core]) + `, "rolesOffered": ` + mustJSON(t, shippedRoleIDs()[:core]) + `}`},
	} {
		t.Run(office.name, func(t *testing.T) {
			d, _, _ := engineDeck(t)
			if office.config != "" {
				writeFile(t, configFile, office.config)
				loaded := loadConfig()
				d.mu.Lock()
				d.config.Roles, d.config.RolesOffered = loaded.Roles, loaded.RolesOffered
				d.mu.Unlock()
			}
			w := serve(t, d, call{method: "GET", target: "/setup/state", host: "localhost:7710", from: thisComputer})
			var state struct {
				Roles struct{ Roles, Shipped []Role } `json:"roles"`
			}
			if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &state) != nil {
				t.Fatalf("setup state: %d", w.Code)
			}
			for name, roles := range map[string][]Role{"roles": state.Roles.Roles, "shipped": state.Roles.Shipped} {
				if !slices.Equal(roleIDs(roles), shippedRoleIDs()) {
					t.Errorf("setup's %s are %v, want %v", name, roleIDs(roles), shippedRoleIDs())
				}
			}
			d.mu.Lock()
			hiring := d.hiringState()
			d.mu.Unlock()
			offered, _ := hiring["roles"].([]map[string]any)
			var shown []string
			for _, role := range offered {
				shown = append(shown, role["id"].(string))
			}
			if hiring["hire"] != true || !slices.Equal(shown, shippedRoleIDs()) {
				t.Errorf("a held desk offers %v (hire %v), want %v", shown, hiring["hire"], shippedRoleIDs())
			}
		})
	}
}
