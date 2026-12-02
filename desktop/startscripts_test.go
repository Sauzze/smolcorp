package desktop

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// FXSANDHARDEN, part 2 (RT126STATUSWRITER1 O1): a desk can list its own folder, <support>/hires/<id>, since
// FXSTATUSWRITER1. A start script written there, its name included, would be in view while it held a key. None is:
// a desk starts from its ticket (deskstart.go, SG2), and nothing of its start is a file; the old start script's writer
// is gone (FXSANDHARDENR1). The only scripts the core still writes are a window's (writeWindowScript), in
// <support>/hires itself, which no desk lists. This row reads the core's own source and holds that:
//   - every writeWindowScript call writes into exactly filepath.Join(supportDir, "hires"), and nothing takes it as a
//     value (an alias would write anywhere unseen);
//   - the old writers, writeHireStartScript and writeStartScriptAs, aren't named anywhere: not called, not aliased,
//     not brought back;
//   - no os.Create, os.CreateTemp, os.WriteFile, os.OpenFile, os.Rename (its new name) or writePrivate writes a .sh
//     (a literal ending so, in the call or in what a name there stands for) anywhere but filepath.Join(supportDir,
//     "hires"), but writeWindowScript's own, into the folder its callers give it (RTSANDHARDEN N1), and the report
//     script's pointer, renamed into <support> itself (pointReportScriptAtTheApp, RTSANDHARDENR1 N1);
//   - no other call is given both a .sh and a desk's own folder, a hireFolder(…) call, in its arguments (the same
//     argument or two), in the call or in what a name there stands for: a writer under any name, whose folder and
//     pattern are its parameters, is seen where it's called (RTSANDHARDENR1 N1). filepath's own functions only build,
//     split or find names (the leftovers' Glob, watchManagedHire), so the call that uses the name is the one looked at.
//
// The leftovers of older versions are still taken away, as the core starts (removeLeftStartScripts,
// TestT3AHandedBackHireWhoseResumeScriptWasTakenAwayFails) and when a hire that never reported is cleaned up
// (TestAHireThatNeverReportsIsCleanedUp).
func TestNoDesksStartWritesAScriptIntoItsOwnFolder(t *testing.T) {
	const hires = `filepath.Join(supportDir, "hires")`
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	values := map[string]ast.Expr{} // a package value's name: what it stands for, across the files
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, file)
		for _, decl := range file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok {
				for _, spec := range gen.Specs {
					if vs, ok := spec.(*ast.ValueSpec); ok {
						for i, n := range vs.Names {
							if i < len(vs.Values) {
								values[n.Name] = vs.Values[i]
							}
						}
					}
				}
			}
		}
	}
	var windows, scripts int
	for _, file := range files {
		// Every declaration: a function's, and a package variable's function (showTeamGrid's).
		for _, decl := range file.Decls {
			in := "a package variable"
			fn, isFunc := decl.(*ast.FuncDecl)
			if isFunc {
				in = fn.Name.Name
				if fn.Recv != nil {
					in = "a method " + in
				}
			}
			called := map[*ast.Ident]bool{}
			if isFunc {
				called[fn.Name] = true // its own name, declared
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				switch n := n.(type) {
				case *ast.CallExpr:
					if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "writeWindowScript" {
						called[id] = true
						windows++
						if len(n.Args) == 0 || startSource(fset, n.Args[0]) != hires {
							t.Errorf("%s: %s writes a window's script elsewhere than <support>/hires", fset.Position(n.Pos()), in)
						}
					}
					if folder, name, ok := startFileWrite(fset, n, values); ok && startNamesAScript(name, values, map[ast.Node]bool{}) {
						scripts++
						if folder != hires && (in != "writeWindowScript" || folder != "folder") &&
							(in != "pointReportScriptAtTheApp" || folder != "supportDir") {
							t.Errorf("%s: %s writes a .sh into %q, not <support>/hires", fset.Position(n.Pos()), in, folder)
						}
					} else if !startNamesOnly(n) && startArgsHold(n, startNamesAScript, values) &&
						startArgsHold(n, startNamesAHireFolder, values) {
						t.Errorf("%s: %s gives %s both a .sh and a desk's own folder (hireFolder)",
							fset.Position(n.Pos()), in, startSource(fset, n.Fun))
					}
				case *ast.Ident:
					switch n.Name {
					case "writeHireStartScript", "writeStartScriptAs":
						t.Errorf("%s: %s names the old start script's writer (%s)", fset.Position(n.Pos()), in, n.Name)
					case "writeWindowScript":
						if !called[n] {
							t.Errorf("%s: %s takes writeWindowScript as a value", fset.Position(n.Pos()), in)
						}
					}
				}
				return true
			})
		}
	}
	// Every file is read, whatever its build tags: the Mac's hire window (hire_darwin.go) and the team grid's
	// (gmtile_unix.go), and writeWindowScript's own write is seen as a .sh's.
	if windows < 2 || scripts < 1 {
		t.Errorf("%d window's scripts and %d .sh writes found, want both callers and the writer: the row reads too little", windows, scripts)
	}
}

// startFileWrite says whether call makes or writes a file (os.Create, os.CreateTemp, os.WriteFile, os.OpenFile,
// writePrivate, or os.Rename's new name), the folder it writes into, as written, and what names the file:
// CreateTemp's folder and pattern, or a path's filepath.Join without its last name, and the path ("" for the folder
// when the path isn't a filepath.Join, itself or as a local's value, whose last name is a plain literal one, itself or
// as a value's).
func startFileWrite(fset *token.FileSet, call *ast.CallExpr, values map[string]ast.Expr) (string, ast.Node, bool) {
	var writer string
	switch fun := call.Fun.(type) {
	case *ast.SelectorExpr:
		if pkg, ok := fun.X.(*ast.Ident); ok && pkg.Name == "os" {
			writer = fun.Sel.Name
		}
	case *ast.Ident:
		if fun.Name == "writePrivate" {
			writer = fun.Name
		}
	}
	at := 0
	switch writer {
	case "CreateTemp":
		if len(call.Args) < 2 {
			return "", nil, false
		}
		return startSource(fset, call.Args[0]), call.Args[1], true
	case "Rename":
		at = 1
	case "Create", "WriteFile", "OpenFile", "writePrivate":
	default:
		return "", nil, false
	}
	if len(call.Args) <= at {
		return "", nil, false
	}
	path := call.Args[at]
	{
		join, ok := path.(*ast.CallExpr)
		if id, isName := path.(*ast.Ident); isName && id.Obj != nil {
			join, ok = startValue(id, values).(*ast.CallExpr) // os.Rename(temp, copied), copied := filepath.Join(…)
		}
		if !ok || len(join.Args) < 2 || startSource(fset, join.Fun) != "filepath.Join" {
			return "", path, true
		}
		last := join.Args[len(join.Args)-1]
		if id, ok := last.(*ast.Ident); ok {
			last = startValue(id, values) // filepath.Join(supportDir, reportScriptName)
		}
		if lit, ok := last.(*ast.BasicLit); !ok || strings.ContainsAny(lit.Value, `/\`) || strings.Contains(lit.Value, "..") {
			return "", path, true
		}
		if len(join.Args) == 2 {
			return startSource(fset, join.Args[0]), path, true
		}
		var parts []string
		for _, a := range join.Args[:len(join.Args)-1] {
			parts = append(parts, startSource(fset, a))
		}
		return "filepath.Join(" + strings.Join(parts, ", ") + ")", path, true
	}
}

// startNamesOnly says whether call is one of filepath's, which only build, split or find names and write nothing.
func startNamesOnly(call *ast.CallExpr) bool {
	sel, ok := call.Fun.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := sel.X.(*ast.Ident)
	return ok && pkg.Name == "filepath"
}

// startArgsHold says whether any of call's arguments holds what holds says.
func startArgsHold(call *ast.CallExpr, holds func(ast.Node, map[string]ast.Expr, map[ast.Node]bool) bool,
	values map[string]ast.Expr) bool {
	for _, a := range call.Args {
		if holds(a, values, map[ast.Node]bool{}) {
			return true
		}
	}
	return false
}

// startNamesAScript says whether n holds a string literal ending in .sh, any case, itself or in what a name in it
// stands for: a local's value, as the parser resolved it in its file, or a package value's, from any file.
func startNamesAScript(n ast.Node, values map[string]ast.Expr, seen map[ast.Node]bool) bool {
	return startHolds(n, func(n ast.Node) bool {
		lit, ok := n.(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return false
		}
		s, err := strconv.Unquote(lit.Value)
		return err == nil && strings.HasSuffix(strings.ToLower(s), ".sh")
	}, values, seen)
}

// startNamesAHireFolder says whether n holds a hireFolder(…) call, a desk's own folder, itself or in what a name in it
// stands for, as startNamesAScript reads them.
func startNamesAHireFolder(n ast.Node, values map[string]ast.Expr, seen map[ast.Node]bool) bool {
	return startHolds(n, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return false
		}
		id, ok := call.Fun.(*ast.Ident)
		return ok && id.Name == "hireFolder"
	}, values, seen)
}

// startHolds says whether n holds a node is(node) says yes to, itself or in what a name in it stands for (startValue),
// each value read once.
func startHolds(n ast.Node, is func(ast.Node) bool, values map[string]ast.Expr, seen map[ast.Node]bool) bool {
	found := false
	ast.Inspect(n, func(n ast.Node) bool {
		if found || n == nil {
			return false
		}
		if is(n) {
			found = true
			return false
		}
		if id, ok := n.(*ast.Ident); ok {
			if value := startValue(id, values); value != nil && !seen[value] {
				seen[value] = true
				found = startHolds(value, is, values, seen)
			}
		}
		return !found
	})
	return found
}

// startValue is what a name stands for: a local's value, as the parser resolved it in its file (only where each name
// on the left has its own value on the right), or a package value's, from any file; nil if neither.
func startValue(id *ast.Ident, values map[string]ast.Expr) ast.Expr {
	if id.Obj == nil {
		return values[id.Name]
	}
	switch d := id.Obj.Decl.(type) {
	case *ast.AssignStmt:
		for i, l := range d.Lhs {
			if name, ok := l.(*ast.Ident); ok && name.Name == id.Name && len(d.Rhs) == len(d.Lhs) {
				return d.Rhs[i]
			}
		}
	case *ast.ValueSpec:
		for i, name := range d.Names {
			if name.Name == id.Name && i < len(d.Values) {
				return d.Values[i]
			}
		}
	}
	return nil
}

// startSource is an expression as written, spaces kept as gofmt writes them.
func startSource(fset *token.FileSet, e ast.Expr) string {
	start, end := fset.Position(e.Pos()), fset.Position(e.End())
	data, err := os.ReadFile(start.Filename)
	if err != nil || start.Offset > end.Offset || end.Offset > len(data) {
		return ""
	}
	return string(data[start.Offset:end.Offset])
}
