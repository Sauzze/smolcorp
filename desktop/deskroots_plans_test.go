package desktop

import (
	"go/ast"
	"go/build"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// K7: on a Mac a desk's start holds its markers, each its start's id, and none of its keys: no send key, no hook key,
// no API key, and on the API key Anthropic's two key variables unset (its Claude Code asks its helper). The start
// keeps the send and hook keys for the desk's asks. Elsewhere the keys are in its environment, as before.
func TestOnAMacADesksStartHoldsMarkersAndNoKey(t *testing.T) {
	isolate(t)
	send, hook := fakeDeskKey("send", "k7"), fakeDeskKey("hook", "k7")
	plan, err := hireStart{Role: testHireRole(), Message: "go", SendKey: send, HookKey: hook, APIKey: true, KeyText: fakeHireKey}.plan()
	if err != nil {
		t.Fatal(err)
	}
	set, unset := map[string]string{}, []string{}
	for _, c := range plan.Changes {
		if c.Unset {
			unset = append(unset, c.Name)
		} else {
			set[c.Name] = c.Value
		}
	}
	held := slices.Clone(plan.Words)
	for _, c := range plan.Changes {
		held = append(held, c.Name+"="+c.Value)
	}
	if !gmHandOverHere {
		if set["SMOLCORP_HIRE_KEY"] != send || set["SMOLCORP_HOOK_KEY"] != hook || set["ANTHROPIC_API_KEY"] != fakeHireKey ||
			set["SMOLCORP_HIRE_START"] != "" || set["SMOLCORP_HOOK_START"] != "" || plan.StartID != "" || plan.SendKey != "" || plan.HookKey != "" || plan.APIKeyHelper {
			t.Errorf("off a Mac a start holds its keys, as before: %+v", plan)
		}
		return
	}
	for _, name := range []string{"SMOLCORP_HIRE_KEY", "SMOLCORP_HOOK_KEY", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN"} {
		if _, has := set[name]; has {
			t.Errorf("on a Mac a start sets %s", name)
		}
	}
	for _, key := range []string{send, hook, fakeHireKey} {
		if strings.Contains(strings.Join(held, "\n"), key) {
			t.Errorf("on a Mac a start's words or environment hold a key: %q", held)
		}
	}
	if !gmStartIDShaped(plan.StartID) || set["SMOLCORP_HIRE_START"] != plan.StartID || set["SMOLCORP_HOOK_START"] != plan.StartID {
		t.Errorf("on a Mac a start's markers aren't its start id: %q %q", plan.StartID, set)
	}
	if !slices.Contains(unset, "ANTHROPIC_API_KEY") || !slices.Contains(unset, "ANTHROPIC_AUTH_TOKEN") || plan.APIKey {
		t.Errorf("on a Mac a start on the API key doesn't unset Anthropic's key variables, or reads the key: %q %v", unset, plan.APIKey)
	}
	if plan.SendKey != send || plan.HookKey != hook {
		t.Error("on a Mac a start doesn't keep its keys for the desk's asks")
	}
	if !plan.APIKeyHelper {
		t.Error("on a Mac a start on the API key doesn't root its desk on it (RTDESKKEYS B1)")
	}
	// On its subscription, nothing of Anthropic's is unset; the GM has its hook marker and no send key's.
	plain, _ := hireStart{Role: testHireRole(), Message: "go", HookKey: hook}.plan()
	gm, _ := hireStart{Role: Role{ID: gmRole, Name: "GM", Agent: "claude"}, Message: "go", HookKey: hook, GMToken: "fake-gm-token-k7"}.plan()
	for _, p := range []deskPlan{plain, gm} {
		names := []string{}
		for _, c := range p.Changes {
			names = append(names, c.Name)
		}
		if slices.Contains(names, "ANTHROPIC_API_KEY") || slices.Contains(names, "SMOLCORP_HIRE_START") || !slices.Contains(names, "SMOLCORP_HOOK_START") || p.APIKeyHelper {
			t.Errorf("a start on a subscription, or the GM's: %q, on the API key %v", names, p.APIKeyHelper)
		}
	}
	if gm.StartID != gm.GMStart {
		t.Errorf("the GM's start has two ids: %q %q", gm.StartID, gm.GMStart)
	}
}

// K10: the Info card of a desk on the API key says so from the desk's sealed settings, whose apiKeyHelper is the
// only sign of it: no event says an API key is in its environment.
func TestTheInfoCardOfADeskOnTheAPIKeySaysSoFromItsSealedSettings(t *testing.T) {
	isolate(t)
	place := deskClaudeFolder(supportDir, "k10api")
	transcript := filepath.Join(place, "projects", "-work-app", "s1.jsonl")
	writeFile(t, transcript, infoReply("m1", "claude-opus-5-5", infoUsage(10, 1_000, 0, 0, 0, false), "high", false)+"\n")
	now := float64(time.Now().UnixMilli())
	desk := infoDesk{id: "s1", agent: Claude, project: "app", projectPath: t.TempDir(), transcript: transcript,
		startedAt: now - 60_000, model: "claude-opus-5-5"}
	card := func() map[string]any {
		s := &sessionInfos{followers: map[string]*transcriptFollower{}, profiles: map[string]keptProfile{}, billing: map[string]string{}}
		return s.report(desk, now, homeDir)
	}
	if account, _ := card()["account"].(map[string]any); account["kind"] == billingAPIKey {
		t.Fatalf("with no helper the card says api-key: %v", account)
	}
	writeFile(t, filepath.Join(hireFolder(supportDir, "k10api"), hireSettingsFile), `{"apiKeyHelper":"'/opt/smolcorp/bin/smolcorp' api-key-helper"}`)
	if got := card(); !reflect.DeepEqual(got["account"], map[string]any{"kind": billingAPIKey}) {
		t.Errorf("a desk whose sealed settings name the helper: %v", got["account"])
	}
}

// K15: no start site built for a Mac puts a desk's keys in its environment but those the rows above check, and the
// launcher engine, which sets them, isn't reached there. A start site is any file that builds a start (a hireStart,
// envChange or hireStartEnv literal), and the ticket's and the engines' files.
func TestNoMacStartSitePutsADesksKeyInItsEnvironment(t *testing.T) {
	context := build.Default
	context.GOOS, context.GOARCH = "darwin", "arm64"
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	files := token.NewFileSet()
	parsed := map[string]*ast.File{}
	starts := map[string]bool{"deskstart.go": true, "deskroots.go": true, "hirestart.go": true, "hireengine.go": true,
		"sandboxrestart.go": true, "gmbringback.go": true, "t3takeover_tmux.go": true, "hirelauncher.go": true}
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		if match, err := context.MatchFile(".", name); err != nil || !match {
			continue
		}
		file, err := parser.ParseFile(files, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		parsed[name] = file
		ast.Inspect(file, func(n ast.Node) bool {
			if literal, ok := n.(*ast.CompositeLit); ok {
				if kind, ok := literal.Type.(*ast.Ident); ok && (kind.Name == "hireStart" || kind.Name == "envChange" || kind.Name == "hireStartEnv") {
					starts[name] = true
				}
			}
			return true
		})
	}
	for _, name := range []string{"deskstart.go", "hirestart.go", "hireengine.go", "hire.go", "hirelauncher.go", "hire_unix.go"} {
		if parsed[name] == nil {
			t.Fatalf("%s isn't read for a Mac", name)
		}
	}
	// Where a key's name may be in a start site, and why.
	allowed := map[string]string{
		"hirestart.go <top>":                    "the names' declarations",
		"hirestart.go environmentChanges":       "the keys off a Mac alone, the markers on one (TestOnAMacADesksStartHoldsMarkersAndNoKey)",
		"deskstart.go deskEnvironment":          "the API key read as the pane asks, for plan.APIKey, never set on a Mac (the same row)",
		"hire.go hireEnvironmentOf":             "the names dropped from what a hire starts",
		"hirelauncher.go runLauncherHire":       "the launcher engine, not reached on a Mac (below)",
		"launchersandbox_darwin.go environment": "the hook key unset for a plain hire's relay",
	}
	keyName := func(n ast.Node) bool {
		switch v := n.(type) {
		case *ast.Ident:
			return v.Name == "hireKeyEnvironment" || v.Name == "hookKeyEnvironment"
		case *ast.BasicLit:
			text, err := strconv.Unquote(v.Value)
			return v.Kind == token.STRING && err == nil && (strings.HasPrefix(text, "SMOLCORP_HIRE_KEY") ||
				strings.HasPrefix(text, "SMOLCORP_HOOK_KEY") || strings.HasPrefix(text, "ANTHROPIC_API_KEY"))
		}
		return false
	}
	var found []string
	for name := range starts {
		file := parsed[name]
		if file == nil {
			continue // not built for a Mac
		}
		for _, decl := range file.Decls {
			where := name + " <top>"
			if fn, ok := decl.(*ast.FuncDecl); ok {
				where = name + " " + fn.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				if keyName(n) {
					if _, ok := allowed[where]; !ok {
						found = append(found, files.Position(n.Pos()).String()+" ("+where+")")
					}
				}
				return true
			})
		}
	}
	sort.Strings(found)
	if len(found) != 0 {
		t.Errorf("a start site for a Mac names a desk's key:\n%s", strings.Join(found, "\n"))
	}

	// The launcher engine: hire_unix.go's launcherHires is false, runLauncherHire is called from
	// managedLauncherHire alone, and that only where launcherHires is read on the way.
	if gmHandOverHere && launcherHires {
		t.Error("a Mac hires through launchers")
	}
	declaredOff := false
	ast.Inspect(parsed["hire_unix.go"], func(n ast.Node) bool {
		if spec, ok := n.(*ast.ValueSpec); ok && len(spec.Names) == 1 && spec.Names[0].Name == "launcherHires" && len(spec.Values) == 1 {
			value, _ := spec.Values[0].(*ast.Ident)
			declaredOff = value != nil && value.Name == "false"
		}
		return true
	})
	if !declaredOff {
		t.Error("hire_unix.go doesn't declare launcherHires false")
	}
	called := func(call *ast.CallExpr, name string) bool {
		switch fun := call.Fun.(type) {
		case *ast.Ident:
			return fun.Name == name
		case *ast.SelectorExpr:
			return fun.Sel.Name == name
		}
		return false
	}
	reads := func(n ast.Node, name string) bool {
		seen := false
		ast.Inspect(n, func(m ast.Node) bool {
			if id, ok := m.(*ast.Ident); ok && id.Name == name {
				seen = true
			}
			return !seen
		})
		return seen
	}
	launcherCalls, managedCalls := 0, 0
	for name, file := range parsed {
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			var stack []ast.Node
			ast.Inspect(fn, func(n ast.Node) bool {
				if n == nil {
					stack = stack[:len(stack)-1]
					return true
				}
				stack = append(stack, n)
				call, ok := n.(*ast.CallExpr)
				switch {
				case !ok:
				case called(call, "runLauncherHire"):
					launcherCalls++
					if fn.Name.Name != "managedLauncherHire" {
						t.Errorf("%s: runLauncherHire is called from %s", files.Position(call.Pos()), fn.Name.Name)
					}
				case called(call, "managedLauncherHire"):
					managedCalls++
					gated := false
					for _, up := range stack {
						if branch, ok := up.(*ast.IfStmt); ok && reads(branch.Cond, "launcherHires") &&
							call.Pos() >= branch.Body.Pos() && call.End() <= branch.Body.End() {
							gated = true
						}
					}
					if !gated {
						t.Errorf("%s (%s): managedLauncherHire is called where launcherHires isn't read", files.Position(call.Pos()), name)
					}
				}
				return true
			})
		}
	}
	if launcherCalls == 0 || managedCalls == 0 {
		t.Errorf("the launcher engine's calls weren't found: %d, %d", launcherCalls, managedCalls)
	}
}
