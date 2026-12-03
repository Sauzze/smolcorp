package desktop

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// libraryRoles12 are the roles 1.26.4 made of the library's other briefs, in the order they ship, after the Writer and by
// kind: those that make, those that check, the one that writes a reply, and those that plan.
var libraryRoles12 = []string{
	"fixer", "test-writer", "dependency-updater", "translator", "pixel-artist", // make
	"security-auditor", "perf-auditor", "api-checker", // check
	"support-writer",                   // write
	"planner", "study", "issue-sorter", // plan
}

// roleIDs are the ids of roles, in their order.
func roleIDs(roles []Role) []string {
	ids := []string{}
	for _, role := range roles {
		ids = append(ids, role.ID)
	}
	return ids
}

// Each of the library's briefs is a shipped role's own since 1.26.4: the twelve that had no role ship last, in their
// kinds' order, each on Claude Code (the agent Smolcorp fences) with a model and an effort, a badge and an outfit the
// office draws, the name and the questions of its brief, and its brief from the library. Every shipped role is
// written in printable ASCII.
func TestTheLibrarysTwelveShipAsRolesByKind(t *testing.T) {
	ids := shippedRoleIDs()
	if len(ids) < len(libraryRoles12) || !slices.Equal(ids[len(ids)-len(libraryRoles12):], libraryRoles12) {
		t.Fatalf("the shipped roles are %v, want them to end on the library's twelve %v", ids, libraryRoles12)
	}
	if ids[len(ids)-len(libraryRoles12)-1] != "writer" {
		t.Errorf("the library's twelve come after %q, want the Writer", ids[len(ids)-len(libraryRoles12)-1])
	}
	for _, id := range briefLibraryIDs {
		if !slices.Contains(ids, id) {
			t.Errorf("the library's brief %s is no shipped role's own", id)
		}
	}
	library := briefLibrary{files: bundledBriefs()}
	for _, id := range libraryRoles12 {
		role := shippedRoles[slices.Index(ids, id)]
		if role.Agent != "claude" || role.Model == "" || !slices.Contains(effortLevels, role.Effort) || len([]rune(role.Name)) > roleNameLimit {
			t.Errorf("%s ships as %+v, want Claude Code with a model and an effort", id, role)
		}
		if !slices.Contains(roleBadges, role.Badge) || role.Outfit == "" || !slices.Contains(teamChoices["outfit"], role.Outfit) {
			t.Errorf("%s wears the badge %q and the outfit %q, want one of each the office draws", id, role.Badge, role.Outfit)
		}
		if brief := role.defaultBrief(); brief.Kind != "library" || brief.ID != id {
			t.Errorf("%s's brief comes as %+v, want the library's %s", id, brief, id)
		}
		text, ok := library.source(id)
		if !ok {
			t.Fatalf("%s's brief isn't in the library", id)
		}
		parsed := parseBriefFrontMatter(text)
		if parsed.values["name"] != role.Name || !slices.Equal(parsed.questions, role.Questions) {
			t.Errorf("%s's brief is %q asking %q, the role %q asking %q", id, parsed.values["name"], parsed.questions, role.Name, role.Questions)
		}
		if !strings.Contains(role.Instructions, " I ") || !strings.HasSuffix(role.Instructions, ".") {
			t.Errorf("%s's instructions aren't in the shipped roles' voice: %q", id, role.Instructions)
		}
	}
	// Every shipped role's words are the public product's, in plain printable ASCII: no accent, curly quote or
	// French quote mark, which a role written in another language, or copied from one, would have.
	for _, role := range shippedRoles {
		for _, text := range append([]string{role.Name, role.Instructions}, role.Questions...) {
			if at := strings.IndexFunc(text, func(c rune) bool { return c < ' ' || c > '~' }); at >= 0 {
				t.Errorf("%s says %q, with %q at %d: shipped roles are written in printable ASCII", role.ID, text, []rune(text[at:])[0], at)
			}
		}
	}
}

// An office set up before 1.26.4 is given the twelve once, at the end of its roles, in their order: a role it edited
// stays as it was edited, a role of its own on one of their ids stays its own, one it made from one of their library
// briefs stands for it (that one isn't added, yet counts as offered), and one it then deletes isn't given back.
func TestAnUpgradeAddsTheTwelveAndKeepsEditedRoles(t *testing.T) {
	isolate(t)
	core := shippedRoleIDs()[:len(shippedRoles)-len(libraryRoles12)]
	reviewer := shippedRoles[0]
	reviewer.Instructions = "Review only what I name, and keep it short."
	mine := Role{ID: "translator", Name: "My translator", Agent: "claude", Instructions: "My own instructions.", Badge: "heart",
		Brief: &RoleBrief{Kind: "text", Text: "My own instructions."}}
	// A role of your own made from the library's Pixel artist, as setup makes one (own-N, on a library brief), stands
	// for that shipped role; the Security guard, a shipped role on the security auditor's brief, doesn't.
	pixels := map[string]any{"id": "own-2", "name": "My pixels", "agent": "claude", "instructions": "Draw my pieces.", "badge": "star",
		"brief": map[string]any{"kind": "library", "id": "pixel-artist"}}
	guard := shippedRoles[slices.IndexFunc(shippedRoles, func(r Role) bool { return r.ID == "securityguard" })]
	writeFile(t, configFile, `{"roles": `+mustJSON(t, []any{reviewer, map[string]any{"id": "own-1", "name": "Mine"}, mine, pixels, guard})+
		`, "rolesOffered": `+mustJSON(t, core)+`}`)
	config := loadConfig()
	want := append([]string{"reviewer", "own-1", "translator", "own-2", "securityguard"},
		slices.DeleteFunc(slices.Clone(libraryRoles12), func(id string) bool { return id == "translator" || id == "pixel-artist" })...)
	if got := roleIDs(config.Roles); !slices.Equal(got, want) {
		t.Fatalf("an office from 1.26.2 loads %v, want %v", got, want)
	}
	if config.Roles[0].Instructions != reviewer.Instructions || config.Roles[0].Brief == nil || config.Roles[0].Brief.Kind != "text" {
		t.Errorf("the edited Reviewer loads as %+v", config.Roles[0])
	}
	if got := config.Roles[2]; got.Name != "My translator" || got.Instructions != mine.Instructions || got.Badge != "heart" {
		t.Errorf("the office's own translator loads as %+v", got)
	}
	if got := config.Roles[3]; got.Name != "My pixels" || got.Instructions != "Draw my pieces." || got.Brief == nil ||
		*got.Brief != (RoleBrief{Kind: "library", ID: "pixel-artist"}) {
		t.Errorf("the office's own pixels role loads as %+v", got)
	}
	for _, role := range config.Roles[5:] {
		if shipped := shippedRoles[slices.IndexFunc(shippedRoles, func(r Role) bool { return r.ID == role.ID })]; !role.sameAs(shipped) ||
			role.Brief == nil || *role.Brief != (RoleBrief{Kind: "library", ID: role.ID}) {
			t.Errorf("%s is added as %+v", role.ID, role)
		}
	}
	if !slices.Equal(config.RolesOffered, shippedRoleIDs()) {
		t.Errorf("it's saved as offered %v, want every shipped role", config.RolesOffered)
	}
	// Loaded again, nothing is added twice; the Fixer deleted stays deleted.
	config.Roles = slices.DeleteFunc(config.Roles, func(r Role) bool { return r.ID == "fixer" })
	config.save()
	again := roleIDs(loadConfig().Roles)
	if slices.Contains(again, "fixer") || len(again) != len(want)-1 || !slices.Equal(again, slices.DeleteFunc(slices.Clone(want), func(id string) bool { return id == "fixer" })) {
		t.Errorf("after deleting the Fixer, roles load as %v", again)
	}
}

// The docs name the roles that come with Smolcorp, the twelve among them, and their number, and say what they do.
func TestTheDocsSayTheLibrarysTwelveAreRoles(t *testing.T) {
	office := repoText(t, "docs", "office.md")
	mustSay(t, "docs/office.md", office, "Thirty-five come with Smolcorp", "And twelve from setup's brief library, after the rest and by kind.")
	for _, id := range libraryRoles12 {
		at := slices.IndexFunc(shippedRoles, func(r Role) bool { return r.ID == id })
		if at < 0 {
			t.Errorf("no %s ships for the docs to name", id)
			continue
		}
		mustSay(t, "docs/office.md", office, "**"+shippedRoles[at].Name+"**")
	}
	mustNotSay(t, "docs/office.md", office, "Twenty-three come with", "briefs to start a role of your own from")
	// What every role does and doesn't do, and where it starts from on every system (a hire's brief is written into
	// its folder by hireBrief, which runs everywhere); and the two security roles, each with its own scope.
	mustSay(t, "docs/office.md", office,
		"Thirty-five come with Smolcorp, each reporting what it finds, and none pushing, publishing or sending anything unless you tell it to:",
		"Each role starts from its brief, written into its folder; one you set to its own instructions starts from those.",
		"a **Security guard**, who checks the changes you point it to before they merge,",
		"a **Security auditor**, who audits a whole project, read-only, on a copy,")
	mustNotSay(t, "docs/office.md", office, "asking before it changes anything", "On the Mac, each role starts from its brief", "on Windows and Linux, from its instructions")
	if n := len(shippedRoles); n != 35 {
		t.Errorf("%d roles ship, the docs say thirty-five", n)
	}
	mustSay(t, "docs/team.md", repoText(t, "docs", "team.md"), "twelve from the brief library (a Fixer, a Test writer, a Planner and the rest)")
}

// The office cuts a role's name on a desk's label at 16 characters, the 16th an ellipsis, and only when it's longer:
// "Performance aud…", while "General Manager" (15) and "Security auditor" (16) stay whole. The held desk's role strip
// slides, so it shows names as long as a role's can be. office.js is built from office/main.js (scripts/buildoffice,
// whose -check fails when they differ), and the phone draws with the same office.js.
func TestTheOfficeMarksARoleNameItCuts(t *testing.T) {
	src := string(officeSource(t))
	part := func(from, to string) string {
		at := strings.Index(src, from)
		if at < 0 {
			t.Fatalf("office.js has no %q", from)
		}
		end := strings.Index(src[at:], to)
		if end < 0 {
			t.Fatalf("office.js has no %q after %q", to, from)
		}
		return src[at : at+end]
	}
	label := part("function drawLabel(desk) {", "const name = role ?")
	if !strings.Contains(label, "roleName.length > 16 ? `${roleName.slice(0, 15).join('')}…` : roleName.join('')") {
		t.Errorf("a desk's label doesn't cut a role's name at 16 with an ellipsis:\n%s", label)
	}
	strip := part("function drawRoleRow(row) {", "const textOf")
	if !strings.Contains(strip, fmt.Sprintf("const names = roles.map((role) => Array.from(String(role.name)).slice(0, %d).join(''));", roleNameLimit)) {
		t.Errorf("the role strip doesn't show names as long as a role's can be (%d):\n%s", roleNameLimit, strip)
	}
	mustNotSay(t, "office.js", src, "String(s.session.role.name).slice(0, 16)", "String(role.name).slice(0, 16)")
	for _, role := range shippedRoles {
		if n := len([]rune(role.Name)); n > roleNameLimit {
			t.Errorf("%s's name is %d characters, more than the strip shows", role.ID, n)
		}
	}
}
