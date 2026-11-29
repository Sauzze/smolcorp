package desktop

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"slices"
	"strings"
	"testing"
)

// IMG1's source row (the image drop's design §3.4, §8.6): a desk's profile says generation 1 only from its own lines,
// which hold its own temp folder; its Claude Code keeps its copies there only if its start sets CLAUDE_CODE_TMPDIR to
// it. So every place in the core that writes a desk's profile is listed here with how its start sets the variable, read
// from the code (go/ast): a new one fails until it's listed, and each listed one fails if its way goes.
//   - sandbox.PrepareProfile is called by deskSandbox.prepareProfile alone.
//   - deskSandbox.prepareProfile is called by a tmux desk's start (deskStartRun.start: the managed hire, the hired GM,
//     Restart in the sandbox and Hand back, whose command is a hireStart's plan), by the Mac plain hire's launcher
//     (newLauncherSandboxPlaced, whose agent's environment is launcherSandbox.environment), and by an ACP desk's
//     (acpSandbox.command), which nothing in the core starts in this version.
//   - Every hireStart the core makes is given its DeskTemp in the function that makes it, and its plan sets the
//     variable from it; the launcher's sandbox makes the folder and its environment sets the variable.
//
// TestEveryEngineStartGivesClaudeCodeItsOwnTempFolder, TestARestartInTheSandboxMakesTheDesksTempFolderNew and the Mac
// plain hire's run in its sandbox (TestOnAMacAPlainHiresAgentRunsInItsSandboxAndReportsThroughItsLauncher) show each
// does so.
func TestEveryStartThatWritesADesksProfileSetsItsOwnTempFolder(t *testing.T) {
	type site struct{ file, fn string }
	calls := map[string][]site{} // by what is called
	bodies := map[site]string{}  // each function's own code, as text
	makers := []site{}           // where a hireStart is made
	givesTemp := map[site]bool{} // where a hireStart is given its DeskTemp: in the literal, or assigned to it
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		file, err := parser.ParseFile(fset, name, data, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			at := site{name, fn.Name.Name}
			if fn.Recv != nil && len(fn.Recv.List) == 1 {
				recv := fn.Recv.List[0].Type
				if star, ok := recv.(*ast.StarExpr); ok {
					recv = star.X
				}
				if id, ok := recv.(*ast.Ident); ok {
					at.fn = id.Name + "." + fn.Name.Name
				}
			}
			bodies[at] = string(data[fset.Position(fn.Body.Pos()).Offset:fset.Position(fn.Body.End()).Offset])
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					if sel, ok := n.Fun.(*ast.SelectorExpr); ok {
						what := sel.Sel.Name
						if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "sandbox" {
							what = "sandbox." + what
						}
						calls[what] = append(calls[what], at)
					} else if id, ok := n.Fun.(*ast.Ident); ok {
						calls[id.Name] = append(calls[id.Name], at)
					}
				case *ast.CompositeLit:
					if id, ok := n.Type.(*ast.Ident); ok && id.Name == "hireStart" {
						makers = append(makers, at)
						for _, elt := range n.Elts {
							if kv, ok := elt.(*ast.KeyValueExpr); ok {
								if key, ok := kv.Key.(*ast.Ident); ok && key.Name == "DeskTemp" {
									givesTemp[at] = true
								}
							}
						}
					}
				case *ast.AssignStmt:
					for _, lhs := range n.Lhs {
						if sel, ok := lhs.(*ast.SelectorExpr); ok && sel.Sel.Name == "DeskTemp" {
							givesTemp[at] = true
						}
					}
				}
				return true
			})
		}
	}
	if got, want := calls["sandbox.PrepareProfile"], []site{{"desksandbox_darwin.go", "deskSandbox.prepareProfile"}}; !slices.Equal(got, want) {
		t.Errorf("sandbox.PrepareProfile is called from %v, want %v", got, want)
	}
	writers := slices.Clone(calls["prepareProfile"])
	slices.SortFunc(writers, func(a, b site) int { return strings.Compare(a.file+a.fn, b.file+b.fn) })
	want := []site{{"acpsandbox_darwin.go", "acpSandbox.command"}, {"desksandbox_darwin.go", "deskStartRun.start"},
		{"launchersandbox_darwin.go", "newLauncherSandboxPlaced"}}
	if !slices.Equal(writers, want) {
		t.Errorf("a desk's profile is written from %v, want %v: list a new start here with how it sets %s", writers, want, deskTempEnvironment)
	}
	// The tmux desk's start: every hireStart is given its own temp folder where it's made, and its plan sets it.
	if len(makers) == 0 {
		t.Error("no hireStart is made: the row reads nothing")
	}
	for _, at := range makers {
		if !givesTemp[at] {
			t.Errorf("%s %s makes a hireStart with no DeskTemp", at.file, at.fn)
		}
	}
	if plan := bodies[site{"hirestart.go", "hireStart.plan"}]; !strings.Contains(plan, "envChange{Name: deskTempEnvironment, Value: h.DeskTemp}") {
		t.Error("hireStart.plan doesn't set CLAUDE_CODE_TMPDIR from its DeskTemp")
	}
	// The Mac plain hire's launcher: its Claude Code's folder made, and its environment sets it.
	if !strings.Contains(bodies[site{"launchersandbox_darwin.go", "newLauncherSandboxPlaced"}], "makeDeskTemp(") ||
		!strings.Contains(bodies[site{"launchersandbox_darwin.go", "launcherSandbox.environment"}], "change.Set[deskTempEnvironment] = s.temp") {
		t.Error("the Mac plain hire's launcher doesn't make its own temp folder, or doesn't set CLAUDE_CODE_TMPDIR to it")
	}
	// An ACP desk's sandbox: nothing in the core starts one in this version. Once something does, its start must set
	// the variable and be listed here.
	for _, at := range calls["newACPSandbox"] {
		t.Errorf("%s %s starts an ACP desk in its sandbox: set %s for it and list it here", at.file, at.fn, deskTempEnvironment)
	}
}
