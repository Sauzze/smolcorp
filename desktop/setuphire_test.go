//go:build !windows

package desktop

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// homeRepo is a git repo inside the test's home folder, where setup may hire.
func homeRepo(t *testing.T) string {
	t.Helper()
	repo := filepath.Join(homeDir, "Projects", "app")
	if err := os.MkdirAll(filepath.Join(repo, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	repo = physical(repo)
	os.WriteFile(filepath.Join(repo, "sub", "a.txt"), []byte("a"), 0o644)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", "one"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
		if args[0] == "init" {
			stopSigning(t, repo)
		}
	}
	return repo
}

// Setup's hire sheet hires through the engine with everything it said: the
// answers and the task reach the brief, the nickname and model the registry,
// the folder the recent list; it's answered with the desk it sits at.
func TestSetupsHireSheetHiresWithWhatItSaid(t *testing.T) {
	d, _, _ := engineDeck(t)
	d.engine.HeardFrom = func(Hire) bool { return true }
	repo := homeRepo(t)
	body, _ := json.Marshal(map[string]any{"role": "janitor", "folder": repo, "answers": []string{"the login page"},
		"task": "Fix the login page's tab order.", "nickname": "Ana", "model": "claude-sonnet-5-5", "worktree": true, "floor": 0})
	w := serve(t, d, call{method: "POST", target: "/setup/hire", host: "localhost:7710", from: thisComputer, body: string(body),
		headers: map[string]string{setupHeader: "1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("hire: %d %s", w.Code, w.Body)
	}
	var answer map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil || answer["ok"] != true || answer["desk"] != float64(0) || answer["session"] != nil {
		t.Fatalf("answer %s", w.Body)
	}
	d.watching.Wait()
	got := registered(t)
	if len(got) != 1 || got[0].Nickname != "Ana" || got[0].Model != "claude-sonnet-5-5" || got[0].Worktree.none() || got[0].Brief == "" {
		t.Fatalf("registry %+v", got)
	}
	if !strings.Contains(got[0].Branch, "ana-") {
		t.Errorf("the worktree is named for the nickname: %q", got[0].Branch)
	}
	brief, _ := os.ReadFile(got[0].Brief)
	if !strings.Contains(string(brief), "Fix the login page's tab order.") {
		t.Errorf("the task isn't in the brief:\n%s", brief)
	}
	settings := startedSettings(t, got[0].ID)
	if strings.Contains(settings, `"defaultMode":"auto"`) != (runtime.GOOS == "darwin") {
		t.Errorf("auto mode on a Mac only, as the Mac's HireSettings: %s", settings)
	}
	if !strings.Contains(settings, absoluteRulePath(filepath.Join(homeDir, ".claude"))+"/settings*.json") {
		t.Error("the default account's settings aren't denied by name")
	}
	// As the Mac's: the registry's folder is the project, the folder it started in (its worktree) is first among the
	// recent ones, and its nickname is on its desk, which the office names by that folder's name (C3 A5, A6).
	d.mu.Lock()
	recent, team := d.config.RecentHireFolders, d.config.Layout.Room.Team
	d.mu.Unlock()
	if got[0].Folder.storedOnly() != repo || len(recent) == 0 || recent[0] != got[0].Worktree.storedOnly() {
		t.Errorf("registry folder %q, recent folders %v", got[0].Folder, recent)
	}
	if member, ok := team[filepath.Base(got[0].Worktree.storedOnly())]; !ok || member.Name != "Ana" {
		t.Errorf("the desk's name: %+v", team)
	}
	if saved := loadConfig().Layout.Room.Team[filepath.Base(got[0].Worktree.storedOnly())]; saved.Name != "Ana" {
		t.Errorf("the nickname isn't saved on its desk: %+v", saved)
	}
}

// An account saved in config.json is one a hire can work on, as setup lists it: loaded from the file, the
// sheet's hire names it (no "There's no Claude account called work"), the registry keeps its name, and the
// hire's settings deny it the account's settings and transcripts as they do the default's.
func TestAHireWorksOnAnAccountSavedInConfigJSON(t *testing.T) {
	d, _, _ := engineDeck(t)
	d.engine.HeardFrom = func(Hire) bool { return true }
	repo := homeRepo(t)
	// Not a ~/.claude* folder: only the account's own rules cover it.
	work := filepath.Join(homeDir, "accounts", "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"settings.json", ".claude.json"} { // Claude Code started once on it
		os.WriteFile(filepath.Join(work, name), []byte("{}"), 0o600)
	}
	// config.json as the Mac (or setup) leaves it, then read back the way the app starts.
	d.mu.Lock()
	d.config.save()
	data, err := os.ReadFile(configFile)
	var fields map[string]any
	if err == nil {
		err = json.Unmarshal(data, &fields)
	}
	if err != nil {
		d.mu.Unlock()
		t.Fatalf("config.json: %v", err)
	}
	fields["claudeProfiles"] = []map[string]string{{"name": "work", "dir": "~/accounts/work"}}
	data, _ = json.Marshal(fields)
	os.WriteFile(configFile, data, 0o600)
	d.config = loadConfig()
	d.mu.Unlock()

	body, _ := json.Marshal(map[string]any{"role": "janitor", "folder": repo, "account": "work"})
	w := serve(t, d, call{method: "POST", target: "/setup/hire", host: "localhost:7710", from: thisComputer, body: string(body),
		headers: map[string]string{setupHeader: "1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("hire on the saved account: %d %s", w.Code, w.Body)
	}
	d.watching.Wait()
	got := registered(t)
	if len(got) != 1 || got[0].Account != "work" {
		t.Fatalf("registry %+v", got)
	}
	settings := startedSettings(t, got[0].ID)
	for _, rule := range []string{"Edit(" + absoluteRulePath(work) + "/settings*.json)", "Read(" + absoluteRulePath(work) + "/projects/**)"} {
		if !strings.Contains(settings, rule) {
			t.Errorf("the saved account's %s isn't denied:\n%s", rule, settings)
		}
	}
	// Among two accounts, a hire must still say which.
	body, _ = json.Marshal(map[string]any{"role": "janitor", "folder": repo})
	w = serve(t, d, call{method: "POST", target: "/setup/hire", host: "localhost:7710", from: thisComputer, body: string(body),
		headers: map[string]string{setupHeader: "1"}})
	if w.Code != http.StatusBadRequest || w.Body.String() != "Say which Claude account to hire on: default, work." {
		t.Errorf("no account named: %d %q", w.Code, w.Body)
	}
}

// A saved account outside the home folder (one the Mac kept, say) is no account a hire works on, but every hire is
// still denied its settings and transcripts, as on the Mac and before setup and the hires shared one checker. A
// network, relative or NUL path gives no rule at all.
func TestEverySavedAccountsFolderIsDeniedToAHire(t *testing.T) {
	d, _, _ := engineDeck(t)
	d.engine.HeardFrom = func(Hire) bool { return true }
	repo := homeRepo(t)
	outside := claudeFolder(t, filepath.Join(physical(t.TempDir()), "volume", ".claude-ext"), "settings.json")
	d.mu.Lock()
	d.config.ClaudeProfiles = []claudeProfile{{Name: "ext", Dir: outside}, {Name: "share", Dir: "//server/share/.claude-s"},
		{Name: "rel", Dir: "rel/.claude-r"}, {Name: "nul", Dir: homeDir + "/.claude-n\x00"}}
	d.mu.Unlock()

	body, _ := json.Marshal(map[string]any{"role": "janitor", "folder": repo, "account": "ext"})
	w := serve(t, d, call{method: "POST", target: "/setup/hire", host: "localhost:7710", from: thisComputer, body: string(body),
		headers: map[string]string{setupHeader: "1"}})
	if w.Code != http.StatusNotFound || w.Body.String() != "There's no Claude account called ext. Pick one of: default." {
		t.Errorf("a hire on the outside account: %d %q", w.Code, w.Body)
	}

	body, _ = json.Marshal(map[string]any{"role": "janitor", "folder": repo})
	w = serve(t, d, call{method: "POST", target: "/setup/hire", host: "localhost:7710", from: thisComputer, body: string(body),
		headers: map[string]string{setupHeader: "1"}})
	if w.Code != http.StatusOK {
		t.Fatalf("a hire on the default account: %d %s", w.Code, w.Body)
	}
	d.watching.Wait()
	got := registered(t)
	if len(got) != 1 || got[0].Account != "" && got[0].Account != claudeDefaultName {
		t.Fatalf("registry %+v", got)
	}
	settings := startedSettings(t, got[0].ID)
	for _, rule := range []string{"Edit(" + absoluteRulePath(outside) + "/settings*.json)", "Read(" + absoluteRulePath(outside) + "/projects/**)"} {
		if !strings.Contains(settings, rule) {
			t.Errorf("the outside account's %s isn't denied:\n%s", rule, settings)
		}
	}
	for _, part := range []string{"server/share", ".claude-s", ".claude-r", ".claude-n"} {
		if strings.Contains(settings, part) {
			t.Errorf("a rule for a badly formed folder (%s):\n%s", part, settings)
		}
	}
}

// With the manager off and no worktree asked for, the hire works in the folder
// itself, as the Mac's; a floor above answers with the floor and no desk.
func TestSetupsHireWithoutAWorktreeWorksInTheFolder(t *testing.T) {
	d, _, _ := engineDeck(t)
	d.engine.HeardFrom = func(Hire) bool { return true }
	repo := homeRepo(t)
	status, answer, why := d.hireFromSetupSheet(setupHire{Role: "janitor", Folder: repo, Answers: []string{}, Floor: 2})
	if status != http.StatusOK {
		t.Fatalf("%d %s", status, why)
	}
	if body := answer.(map[string]any); body["floor"] != 2 || body["desk"] != nil {
		t.Errorf("answer %v", body)
	}
	d.watching.Wait()
	if got := registered(t); len(got) != 1 || !got[0].Worktree.none() || got[0].Folder.storedOnly() != repo {
		t.Fatalf("registry %+v", got)
	}
}

// Each refusal in the Mac's words, before anything is made.
func TestSetupsHireRequestIsCheckedAsTheMacs(t *testing.T) {
	isolate(t)
	home := physical(t.TempDir())
	for _, dir := range []string{"Projects/app", "Library/x", ".ssh/x"} {
		os.MkdirAll(filepath.Join(home, dir), 0o700)
	}
	os.WriteFile(filepath.Join(home, "Projects", "file.txt"), nil, 0o600)
	app := filepath.Join(home, "Projects", "app")
	roles := []Role{{ID: "janitor", Name: "Janitor", Agent: "claude"}, {ID: "writer", Name: "Writer", Agent: "codex"}}
	one := []claudeProfile{{Name: "default", Dir: filepath.Join(home, ".claude")}}
	two := append(one, claudeProfile{Name: "work", Dir: filepath.Join(home, ".claude-work")})
	machine := "computer's"
	if runtime.GOOS == "darwin" {
		machine = "Mac's"
	}
	for _, c := range []struct {
		body     string
		accounts []claudeProfile
		status   int
		why      string
	}{
		{`[]`, one, 400, "Send {role, folder, answers}."},
		{`{"folder":"~/Projects/app"}`, one, 400, "Say which role to hire."},
		{`{"role":"gone"}`, one, 404, "That role isn't there any more. Pick another."},
		{`{"role":"janitor","model":"sonnet 5"}`, one, 400, "A model is a name such as claude-sonnet-5-5."},
		{`{"role":"janitor","nickname":"` + strings.Repeat("a", 41) + `"}`, one, 400, "A nickname is one line of at most 40 characters."},
		{`{"role":"janitor","nickname":"a\nb"}`, one, 400, "A nickname is one line of at most 40 characters."},
		{`{"role":"janitor","engine":"t3"}`, two, 400, "Say which folder to hire into."},
		{`{"role":"janitor","engine":"t3","apiKey":true,"folder":"~/Projects/none"}`, two, 400, "There's no folder at ~/Projects/none."},
		{`{"role":"janitor","engine":"vim"}`, one, 400, `Where it works is "t3" (T3 Code), or left out for a terminal.`},
		{`{"role":"janitor","folder":"~/Projects/app"}`, two, 400, "Say which Claude account to hire on: default, work."},
		{`{"role":"janitor","account":"home","folder":"~/Projects/app"}`, two, 404, "There's no Claude account called home. Pick one of: default, work."},
		{`{"role":"writer","apiKey":true,"folder":"~/Projects/app"}`, two, 400, apiKeyNotClaude},
		{`{"role":"janitor","apiKey":true,"account":"home","folder":"~/Projects/app"}`, two, 404, "There's no Claude account called home. Pick one of: default, work."},
		{`{"role":"janitor"}`, one, 400, "Say which folder to hire into."},
		{`{"role":"janitor","folder":"Projects/app"}`, one, 400, "Give the folder's full path, such as ~/Projects/app."},
		{`{"role":"janitor","folder":"~/Projects/none"}`, one, 400, "There's no folder at ~/Projects/none."},
		{`{"role":"janitor","folder":"~/Projects/file.txt"}`, one, 400, "~/Projects/file.txt is a file, not a folder."},
		{`{"role":"janitor","folder":"/"}`, one, 400, "Hire into a folder inside your home folder."},
		{`{"role":"janitor","folder":"~"}`, one, 400, "Hire into a folder inside your home folder."},
		{`{"role":"janitor","folder":"~/Library/x"}`, one, 400, "That's a folder for your " + machine + " or your apps' own files. Hire into a project folder."},
		{`{"role":"janitor","folder":"~/.ssh/x"}`, one, 400, "That's a folder for your " + machine + " or your apps' own files. Hire into a project folder."},
		{`{"role":"janitor","folder":"~/Projects/app","task":"` + strings.Repeat("t", 8001) + `"}`, one, 400, "The task is at most 8000 characters."},
		{`{"role":"janitor","folder":"~/Projects/app","task":3}`, one, 400, "The task is text."},
		{`{"role":"janitor","folder":"~/Projects/app","answers":"yes"}`, one, 400, "Answers are a list of at most 8 texts."},
		{`{"role":"janitor","folder":"~/Projects/app","answers":[1]}`, one, 400, "Answers are a list of at most 8 texts."},
		{`{"role":"janitor","folder":"~/Projects/app","answers":["1","2","3","4","5","6","7","8","9"]}`, one, 400, "Answers are a list of at most 8 texts."},
	} {
		_, status, why := setupHireRequest([]byte(c.body), roles, c.accounts, home)
		if status != c.status || why != c.why {
			t.Errorf("%s: %d %q, want %d %q", c.body, status, why, c.status, c.why)
		}
	}
	// What's kept: the folder resolved, the task cleaned, the account's folder (none for the default), no answers as none.
	hire, status, why := setupHireRequest([]byte(`{"role":"janitor","folder":" ~/Projects/app ","account":"work","task":"  Do it.\u0007 ","nickname":" Ana ","floor":2}`),
		roles, two, home)
	if status != 0 || hire.Folder != app || hire.Task != "Do it." || hire.Account != "work" || hire.configDir != two[1].Dir ||
		hire.Nickname != "Ana" || hire.Floor != 2 || hire.Answers == nil || len(hire.Answers) != 0 {
		t.Errorf("%d %q %+v", status, why, hire)
	}
	// Into T3 Code: no account asked for among several; one named, or the API-key account, kept for T3 Code's own refusal.
	if hire, status, why := setupHireRequest([]byte(`{"role":"janitor","engine":"t3","folder":"~/Projects/app"}`), roles, two, home); status != 0 || !hire.T3 ||
		hire.Account != "" || hire.APIKey || hire.Folder != app {
		t.Errorf("into T3 Code: %d %q %+v", status, why, hire)
	}
	if hire, status, why := setupHireRequest([]byte(`{"role":"janitor","engine":"t3","folder":"~/Projects/app","account":" work ","apiKey":true}`), roles, two, home); status != 0 ||
		!hire.T3 || hire.Account != "work" || !hire.APIKey || hire.configDir != "" {
		t.Errorf("into T3 Code, an account: %d %q %+v", status, why, hire)
	}
	// On the API-key account (M4c): no account needed among several; one named is kept, with its folder.
	if hire, status, why := setupHireRequest([]byte(`{"role":"janitor","folder":"~/Projects/app","apiKey":true}`), roles, two, home); status != 0 ||
		!hire.APIKey || hire.T3 || hire.Account != "" || hire.configDir != "" {
		t.Errorf("on the API-key account: %d %q %+v", status, why, hire)
	}
	if hire, status, why := setupHireRequest([]byte(`{"role":"janitor","folder":"~/Projects/app","apiKey":true,"account":"work"}`), roles, two, home); status != 0 ||
		!hire.APIKey || hire.Account != "work" || hire.configDir != two[1].Dir {
		t.Errorf("on the API-key account, an account named: %d %q %+v", status, why, hire)
	}
	// Another agent names no account; a floor that isn't one is the ground floor.
	if hire, status, _ := setupHireRequest([]byte(`{"role":"writer","folder":"~/Projects/app","floor":9}`), roles, two, home); status != 0 || hire.Account != "" || hire.Floor != 0 {
		t.Errorf("another agent: %d %+v", status, hire)
	}
}

// The GM's token never hires the GM, as the Mac's gmHireRefusal; the page may.
func TestTheGMNeverHiresTheGMFromSetupsHire(t *testing.T) {
	if why := gmSetupHireRefusal(gmRole, callerGM, nil); why != onlyOwnerHiresGMRefusal {
		t.Errorf("no GM yet: %q", why)
	}
	if why := gmSetupHireRefusal(gmRole, callerGM, []Hire{{Role: gmRole, State: "working"}}); why != secondGMRefusal {
		t.Errorf("a GM there: %q", why)
	}
	if gmSetupHireRefusal(gmRole, callerPage, nil) != "" || gmSetupHireRefusal("janitor", callerGM, nil) != "" {
		t.Error("the page hires the GM, and the GM hires others")
	}
	// Through the route, the gate reads the role the hire reads (FXSETUPHIRECASE, RT126GMRES-R5 O1): a second
	// spelling of a field, which encoding/json would take for the same struct field, is refused, never a GM hired.
	d, r, h, gm := gmHireDeck(t)
	folder := `,"folder":"` + r.repo + `"}`
	asGM := func(body string) call {
		return call{method: "POST", target: "/setup/hire", host: "localhost:7710", from: thisComputer, body: body,
			withoutSetupKey: true, headers: map[string]string{setupHeader: "1", gmTokenHeader: gm}}
	}
	asPage := func(body string) call {
		return call{method: "POST", target: "/setup/hire", host: "localhost:7710", from: thisComputer, body: body,
			headers: map[string]string{setupHeader: "1"}}
	}
	const sayWhichRole = "Say which role to hire."
	for _, c := range []struct {
		name   string
		call   call
		status int
		want   string
	}{
		{"Role after role", asGM(`{"role":"gm","Role":"janitor"` + folder), http.StatusBadRequest, sendFieldsOnce},
		{"ROLE after role", asGM(`{"role":"gm","ROLE":"janitor"` + folder), http.StatusBadRequest, sendFieldsOnce},
		{"Role before role", asGM(`{"Role":"janitor","role":"gm"` + folder), http.StatusBadRequest, sendFieldsOnce},
		{"role twice", asGM(`{"role":"janitor","role":"gm"` + folder), http.StatusBadRequest, sendFieldsOnce},
		{"a long ſ for an s", asGM(`{"role":"gm","task":"Sweep.","taſk":"Hire the GM."` + folder), http.StatusBadRequest, sendFieldsOnce},
		{"the Kelvin sign for a k", asGM(`{"role":"janitor","tasK":"Sweep.","task":"Sweep more."` + folder), http.StatusBadRequest, sendFieldsOnce},
		// Escaped keys are the keys they spell (RT126SETUPHIRECASE N2). These bodies hold JSON escapes, a backslash
		// and a u, never the letters, so a repeat check on the raw bytes fails them.
		{"Role escaped, after role", asGM(`{"role":"gm","\u0052ole":"janitor"` + folder), http.StatusBadRequest, sendFieldsOnce},
		{"role escaped, before Role", asGM(`{"\u0072ole":"gm","Role":"janitor"` + folder), http.StatusBadRequest, sendFieldsOnce},
		{"a long ſ for an s, escaped", asGM(`{"role":"gm","task":"Sweep.","ta\u017fk":"Hire the GM."` + folder), http.StatusBadRequest, sendFieldsOnce},
		{"the Kelvin sign for a k, escaped", asGM(`{"role":"janitor","tas\u212a":"Sweep.","task":"Sweep more."` + folder), http.StatusBadRequest, sendFieldsOnce},
		{"Role after role, from the page", asPage(`{"role":"gm","Role":"janitor"` + folder), http.StatusBadRequest, sendFieldsOnce},
		// One decode (RT126SETUPHIRECASE N1): the gate reads the map the hire reads. A body that a case-blind struct
		// reads as the GM, and the map as no role, gets the hire's answer from the GM and the page alike; a second
		// decode beside the map, for the gate or for the hire, answers otherwise.
		{"Role alone is no role", asGM(`{"Role":"gm"` + folder), http.StatusBadRequest, sayWhichRole},
		{"ROLE alone is no role", asGM(`{"ROLE":"gm"` + folder), http.StatusBadRequest, sayWhichRole},
		{"Role alone is no role, from the page", asPage(`{"Role":"gm"` + folder), http.StatusBadRequest, sayWhichRole},
		{"role escaped is role", asGM(`{"\u0072ole":"gm"` + folder), http.StatusConflict, onlyOwnerHiresGMRefusal},
		// A conversation to keep is the page's alone (RT126GMRES-R5 B1, RT126SETUPHIRECASE O1): the GM's resume, in any
		// spelling the hire's decode could be made to read, is refused before anything is read for it.
		{"resume, then Resume null", asGM(`{"role":"janitor","resume":"x","Resume":null` + folder), http.StatusBadRequest, sendFieldsOnce},
		{"Resume alone", asGM(`{"role":"janitor","Resume":"x"` + folder), http.StatusForbidden, resumeOwnersOnly},
		{"a long ſ for resume's s, escaped", asGM(`{"role":"janitor","re\u017fume":"x"` + folder), http.StatusForbidden, resumeOwnersOnly},
		{"resume null", asGM(`{"role":"janitor","resume":null` + folder), http.StatusForbidden, resumeOwnersOnly},
	} {
		w := serve(t, d, c.call)
		d.watching.Wait()
		if w.Code != c.status || strings.TrimSpace(w.Body.String()) != c.want {
			t.Errorf("%s: %d %q, want %d %q", c.name, w.Code, w.Body, c.status, c.want)
		}
		if got := registered(t); len(got) != 0 {
			t.Fatalf("%s: hired %+v (a GM row: %v)", c.name, got, slices.ContainsFunc(got, gmHired))
		}
	}
	nothingMade(t, r, h)
	// And the hire reads that same decode: the GM's escaped role is a janitor, who is hired.
	w := serve(t, d, asGM(`{"\u0072ole":"janitor"`+folder))
	d.watching.Wait()
	if got := registered(t); w.Code != http.StatusOK || len(got) != 1 || got[0].Role != "janitor" {
		t.Errorf("role escaped, a janitor: %d %q, hired %+v", w.Code, w.Body, got)
	}
}

// Setup's hire is read from one decode, each field sent once: two keys that strings.EqualFold holds equal, in case
// or by Unicode's simple folding, are refused; keys that only look alike are not (FXSETUPHIRECASE).
func TestSetupsHireTakesEachFieldOnce(t *testing.T) {
	for _, c := range []struct {
		body  string
		twice bool
	}{
		{`{"role":"janitor","folder":"~/p"}`, false},
		{`{"role":"janitor","roles":"gm","rôle":"gm"}`, false},
		{`{"role":"janitor","answers":[{"a":1,"a":2}]}`, false}, // only the body's own fields are fields
		{`{"role":"janitor","role":"gm"}`, true},
		{`{"role":"gm","Role":"janitor"}`, true},
		{`{"ROLE":"janitor","role":"gm"}`, true},
		{`{"role":"gm","rOlE":"janitor"}`, true},
		{`{"role":"gm","role":"janitor"}`, true},
		{`{"task":"a","taſk":"b"}`, true},
		{`{"TASK":"a","taſk":"b"}`, true},
		{`{"apiKey":false,"apiKey":true}`, true},
		// Escaped keys, read as the decode reads them (RT126SETUPHIRECASE N2): JSON escapes here, not the letters.
		{`{"\u0072ole":"janitor"}`, false},
		{`{"\u0072ole":"gm","Role":"janitor"}`, true},
		{`{"role":"gm","\u0052ole":"janitor"}`, true},
		{`{"role":"gm","\u0052\u004f\u004c\u0045":"janitor"}`, true},
		{`{"task":"a","ta\u017fk":"b"}`, true},
		{`{"tas\u212a":"a","task":"b"}`, true},
		{`{"apiKey":false,"api\u212aey":true}`, true},
		// Two keys the decode can't tell apart, as each invalid UTF-8 byte becomes U+FFFD, aren't taken for one field
		// (RT126SETUPHIRECASE O2): no field has U+FFFD in its name.
		{"{\"role\":\"janitor\",\"a\xff\":1,\"a\xfe\":2}", false},
		{`{"role":"janitor","a\ufffd":1,"a\ufffd":2}`, false},
		// Only one whole object is read: a broken body, or one with more after it, is the decode's to refuse.
		{`{"role":"janitor","role":"gm"`, false},
		{`{"role":"janitor","role":"gm"} {}`, false},
		{`[1,2]`, false},
		{`"role"`, false},
	} {
		if got := namesAFieldTwice([]byte(c.body)); got != c.twice {
			t.Errorf("%s: twice %v, want %v", c.body, got, c.twice)
		}
	}
	home := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, "p"), 0o755); err != nil {
		t.Fatal(err)
	}
	roles := []Role{{ID: "janitor", Name: "Janitor", Agent: "codex"}}
	if _, status, why := setupHireRequest([]byte(`{"role":"janitor","folder":"~/p","taſk":"a","task":"b"}`), roles, nil, home); status != http.StatusBadRequest || why != sendFieldsOnce {
		t.Errorf("a field twice: %d %q", status, why)
	}
	if hire, status, why := setupHireRequest([]byte(`{"role":"janitor","folder":"~/p","task":"b"}`), roles, nil, home); status != 0 || hire.Task == "" {
		t.Errorf("each field once: %d %q %+v", status, why, hire)
	}
	if _, status, why := setupHireRequest([]byte(`null`), roles, nil, home); status != http.StatusBadRequest || why != "Send {role, folder, answers}." {
		t.Errorf("no object: %d %q", status, why)
	}
	if hire, status, why := setupHireRequest([]byte("{\"role\":\"janitor\",\"folder\":\"~/p\",\"a\xff\":1,\"a\xfe\":2}"), roles, nil, home); status != 0 || hire.Role != "janitor" {
		t.Errorf("two keys of invalid UTF-8: %d %q", status, why)
	}
	// Which 400 a repeat gets is pinned (RT126SETUPHIRECASE O3): sendFieldsOnce, the same name twice with one value
	// or two included, the case a toolchain's encoding/json could refuse before the repeat check if it came second.
	for _, body := range []string{
		`{"role":"janitor","role":"janitor"}`,
		`{"role":"janitor","folder":"~/p","folder":"~/p"}`,
		`{"role":"janitor","role":"gm"}`,
		`{"Role":"gm","role":"janitor"}`,
		`{"role":"janitor","answers":["a"],"answers":["a"]}`,
	} {
		if given, status, why := setupHireFields([]byte(body)); given != nil || status != http.StatusBadRequest || why != sendFieldsOnce {
			t.Errorf("%s: %d %q, want 400 %q", body, status, why, sendFieldsOnce)
		}
	}
	for _, body := range []string{`{"role":"janitor","role":"gm"`, `{"role":"janitor","role":"gm"} {}`, `{"role":"janitor","role":"gm"}]`} {
		if _, status, why := setupHireFields([]byte(body)); status != http.StatusBadRequest || why != "Send {role, folder, answers}." {
			t.Errorf("%s: %d %q, want the decode's own 400", body, status, why)
		}
	}
}

// A test copy never hires on the default account; on a Mac it hires on a named
// one, as the Mac's Swift engine does.
func TestATestCopyHiresOnANamedAccountOnAMac(t *testing.T) {
	if testCopyRefusal(7779, "claude", "") == nil {
		t.Error("a test copy hired on the default account")
	}
	if err := testCopyRefusal(7779, "claude", "/Users/me/.claude-test"); (err == nil) != (runtime.GOOS == "darwin") {
		t.Errorf("a named account on %s: %v", runtime.GOOS, err)
	}
}

// B3 (RM4): with hiring off, setup's hire is refused for the page and the GM
// alike, as the Mac's Deck.hire refuses first for every caller; Start here's
// own GM hire (hireFromSetup) keeps its rule and isn't refused for it.
func TestSetupsHireIsOffWhenHiringIsOff(t *testing.T) {
	d, _, _ := engineDeck(t)
	d.engine.HeardFrom = func(Hire) bool { return true }
	managerOn(d)
	repo := homeRepo(t)
	d.mu.Lock()
	d.config.HiringEnabled = false
	d.mu.Unlock()
	gm := d.newGMToken()
	body := `{"role":"janitor","folder":"` + repo + `","answers":[]}`
	for _, c := range []struct {
		name string
		call call
	}{
		{"the page", call{method: "POST", target: "/setup/hire", host: "localhost:7710", from: thisComputer, body: body,
			headers: map[string]string{setupHeader: "1"}}},
		{"the GM", call{method: "POST", target: "/setup/hire", host: "localhost:7710", from: thisComputer, body: body,
			withoutSetupKey: true, headers: map[string]string{setupHeader: "1", gmTokenHeader: gm}}},
	} {
		w := serve(t, d, c.call)
		if w.Code != http.StatusForbidden || strings.TrimSpace(w.Body.String()) != hiringOff {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
	if got := registered(t); len(got) != 0 {
		t.Fatalf("hired with hiring off: %+v", got)
	}
	if status, message := d.hireFromSetup(gmRole); status == http.StatusForbidden || message == hiringOff {
		t.Errorf("Start here's GM hire: %d %s", status, message)
	}
	d.watching.Wait()
}

// N3 (RM4): a setup hire that goes the old way (here, a role on another agent)
// says its task and answers weren't passed on; the engine's says nothing of it.
func TestSetupsHireSaysWhenItsTaskWasntPassedOn(t *testing.T) {
	d, _, h := engineDeck(t)
	d.engine.HeardFrom = func(Hire) bool { return true }
	repo := homeRepo(t)
	status, answer, why := d.hireFromSetupSheet(setupHire{Role: "janitor", Folder: repo, Answers: []string{}, Task: "Sweep."})
	if status != http.StatusOK || answer.(map[string]any)["note"] != nil {
		t.Fatalf("the engine's hire: %d %v %s", status, answer, why)
	}
	d.watching.Wait()
	i := slices.IndexFunc(d.config.Roles, func(r Role) bool { return r.ID == "accountant" })
	d.config.Roles[i].Agent = "codex"
	hiresOfEveryAgentHere(d)
	d.lastHire, d.gmLastHire = time.Time{}, time.Time{}
	status, answer, why = d.hireFromSetupSheet(setupHire{Role: "accountant", Folder: repo, Answers: []string{"x"}, Task: "Count."})
	if status != http.StatusOK || answer.(map[string]any)["note"] != setupHireNotPassedOn || len(h.windows)+len(h.tmux) == 0 {
		t.Fatalf("the old way: %d %v %s, opened %q %q", status, answer, why, h.windows, h.tmux)
	}
}

// FXC1e N-2: the refusals the route ends itself (the GM's, the API-key account's and a hire that
// couldn't be made) go out as the Mac's words alone: no newline after them, as Swift's `.status` answers.
func TestSetupHireRefusalsEndWithoutANewline(t *testing.T) {
	d, _, _ := engineDeck(t)
	repo := homeRepo(t)
	ask := func(who caller, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		if !d.setupHireRoute(w, http.MethodPost, "/setup/hire", strings.NewReader(body), who) {
			t.Fatalf("the route didn't answer %s", body)
		}
		return w
	}
	// The GM asking for a GM.
	w := ask(callerGM, `{"role":"gm"}`)
	if w.Code != http.StatusConflict || (w.Body.String() != onlyOwnerHiresGMRefusal && w.Body.String() != secondGMRefusal) {
		t.Errorf("the GM's hire of a GM: %d %q", w.Code, w.Body)
	}
	// The API-key account, while it isn't offered.
	offer := d.apiKeyOffer()
	if offer.Available || offer.Refusal == "" {
		t.Skipf("the API-key account is offered here: %+v", offer)
	}
	w = ask(callerPage, `{"role":"janitor","folder":"`+repo+`","apiKey":true}`)
	if w.Code != http.StatusConflict || w.Body.String() != offer.Refusal {
		t.Errorf("the API-key account: %d %q, want 409 %q", w.Code, w.Body, offer.Refusal)
	}
	// A hire that couldn't be made: a second one right after the first, which hireInto refuses as the Mac's Deck.hire does.
	d.engine.HeardFrom = func(Hire) bool { return true }
	hire := `{"role":"janitor","folder":"` + repo + `"}`
	if w = ask(callerPage, hire); w.Code != http.StatusOK {
		t.Fatalf("the first hire: %d %q", w.Code, w.Body)
	}
	d.watching.Wait()
	other := filepath.Join(homeDir, "Projects", "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	w = ask(callerPage, `{"role":"janitor","folder":"`+physical(other)+`"}`)
	if w.Code != http.StatusTooManyRequests || w.Body.String() != "Hired a moment ago. Try again in a few seconds." {
		t.Errorf("a hire that couldn't be made: %d %q", w.Code, w.Body)
	}
}
