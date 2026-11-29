package desktop

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// asTestCopyFolder takes this test's support folder as the test copy's on port, as useSupportFolderFor decides one
// (clisupport.go), for a row whose stand-in Smolcorp is on a port of its own. Put back after.
func asTestCopyFolder(t *testing.T, port int) {
	t.Helper()
	saved := supportDecided.Load()
	t.Cleanup(func() { supportDecided.Store(saved) })
	supportDecided.Store(&supportDecision{port: port, test: true, found: t.TempDir()})
}

// noSupportDecision puts this process back to no decision, and back again after.
func noSupportDecision(t *testing.T) {
	t.Helper()
	saved := supportDecided.Load()
	t.Cleanup(func() { supportDecided.Store(saved) })
	supportDecided.Store(nil)
}

// envOf is a getenv with only the test copy's folder named (or none, for "").
func envOf(named string) func(string) string {
	return func(name string) string {
		if name == testSupportVariable {
			return named
		}
		return ""
	}
}

// The one rule, for every mix of port and folder (FXCLISUPPORT, FXCLISUPPORTR1): the office's port takes the office's
// folder (named or not); another port with no folder named, or the office's own, is the office on a port of its own
// (its folder, whose keys go there only once it proves it: officeKeyRefusal); another port with a test copy's whole
// path, that copy's; every other mix is refused in words.
func TestTheOneRuleDecidesEveryMixOfPortAndFolder(t *testing.T) {
	isolate(t)
	noSupportDecision(t)
	office, copyFolder, officePort := supportDir, t.TempDir(), portFromEnvironment("")
	link := filepath.Join(t.TempDir(), "office-link")
	if err := os.Symlink(office, link); err != nil {
		t.Fatal(err)
	}
	const (
		toOffice     = "a test copy's key never goes to the office"
		notWhole     = "isn't a whole path"
		nothingTaken = "so nothing was read or sent"
	)
	for _, c := range []struct {
		what   string
		port   int
		named  string
		dir    string
		test   bool
		refuse []string
	}{
		{what: "the office", port: officePort, dir: office},
		{what: "the office, its folder named (the Mac app's engine names it)", port: officePort, named: office, dir: office},
		{what: "the office, its folder named with a slash after", port: officePort, named: office + "/", dir: office},
		{what: "the office, its folder named through a link", port: officePort, named: link, dir: office},
		{what: "a test copy's folder with the office's port", port: officePort, named: copyFolder, refuse: []string{toOffice, nothingTaken}},
		{what: "a relative folder with the office's port", port: officePort, named: "copy", refuse: []string{toOffice}},
		{what: "a test copy", port: 7799, named: copyFolder, dir: copyFolder, test: true},
		{what: "a test copy, its folder spelled long", port: 7799, named: copyFolder + "/./", dir: copyFolder, test: true},
		{what: "another port, no folder named: the office on a port of its own", port: 7799, dir: office},
		{what: "another port, a relative folder", port: 7799, named: "copy", refuse: []string{notWhole, nothingTaken}},
		{what: "another port, the office's folder named, as the office there names it to its windows", port: 7799, named: office, dir: office},
		{what: "another port, the office's folder through a link: the office's, never a copy's", port: 7799, named: link, dir: office},
	} {
		dir, test, err := supportFor(c.port, envOf(c.named))
		if len(c.refuse) > 0 {
			if err == nil || dir != "" {
				t.Errorf("%s: %q %v, want a refusal", c.what, dir, test)
				continue
			}
			for _, words := range c.refuse {
				if !strings.Contains(err.Error(), words) {
					t.Errorf("%s: %q doesn't say %q", c.what, err, words)
				}
			}
			continue
		}
		if err != nil || dir != c.dir || test != c.test {
			t.Errorf("%s: %q %v %v, want %q %v", c.what, dir, test, err, c.dir, c.test)
		}
	}
}

// A test copy's folder holds every file kept in the support folder, keys first, but the Mac app's report.sh header,
// which only the Mac app's engine has; a refusal moves nothing, and decides nothing.
func TestUsingATestCopysFolderMovesEveryFileAndARefusalNothing(t *testing.T) {
	isolate(t)
	noSupportDecision(t)
	saved := []string{supportDir, phonesFile, configFile, hookKeyFile, sessionsFile, setupKeyFile, windowKeyFile, selftestKeyFile, hookHeaderFile}
	t.Cleanup(func() {
		supportDir, phonesFile, configFile, hookKeyFile, sessionsFile = saved[0], saved[1], saved[2], saved[3], saved[4]
		setupKeyFile, windowKeyFile, selftestKeyFile, hookHeaderFile = saved[5], saved[6], saved[7], saved[8]
	})
	office := supportDir
	onPort(t, 7799)
	if err := useSupportFolderFor(Port, envOf("copy")); err == nil || supportDecided.Load() != nil || supportDir != office || hookKeyFile != filepath.Join(office, "hook-key") {
		t.Fatalf("refused (%v), yet decided %+v, folder %q", err, supportDecided.Load(), supportDir)
	}
	copyFolder := t.TempDir()
	if err := useSupportFolderFor(Port, envOf(copyFolder)); err != nil {
		t.Fatal(err)
	}
	for name, file := range map[string]string{"phones.json": phonesFile, "config.json": configFile, "hook-key": hookKeyFile,
		"sessions.json": sessionsFile, "setup-key": setupKeyFile, "window-key": windowKeyFile, "selftest-key": selftestKeyFile} {
		if file != filepath.Join(copyFolder, name) {
			t.Errorf("%s: %q", name, file)
		}
	}
	if supportDir != copyFolder || hookHeaderFile != saved[8] {
		t.Errorf("folder %q, header %q", supportDir, hookHeaderFile)
	}
	if d := supportDecided.Load(); d == nil || d.port != 7799 || !d.test || d.found != office {
		t.Errorf("decided %+v", d)
	}
	// Decided again, as attach's entry does after main: the same folder, and the office's is still the one found.
	if err := useSupportFolderFor(Port, envOf(copyFolder)); err != nil || supportDir != copyFolder || supportDecided.Load().found != office {
		t.Errorf("again: %v, %q, %+v", err, supportDir, supportDecided.Load())
	}
	// The office's folder named on the copy's port is the office on a port of its own, never a copy's: every file goes
	// back to the office's folder as found.
	if err := useSupportFolderFor(Port, envOf(office)); err != nil || supportDir != office || hookKeyFile != filepath.Join(office, "hook-key") {
		t.Errorf("the office's folder once the copy's was in use: %v, %q, %q", err, supportDir, hookKeyFile)
	}
	if d := supportDecided.Load(); d == nil || d.test || d.port != 7799 || d.found != office {
		t.Errorf("decided %+v", d)
	}
}

// The commands main decides first are decided by their words: a command that reads nothing there decides nothing, and
// refuses nothing, whatever the environment says.
func TestUseSupportFolderDecidesByTheCommand(t *testing.T) {
	isolate(t)
	noSupportDecision(t)
	onPort(t, 7799)
	for _, args := range [][]string{{"gm", "status"}, {"status"}, {"guard"}, {"desk-start"}, {"sandbox", "used"}, {"sandbox", "connect"},
		{"core"}, {"version"}, {"help"}, {"hook", "--port", "7799"}, {"no-such-command"}} {
		if err := useSupportFolderWith(args, envOf("")); err != nil || supportDecided.Load() != nil {
			t.Errorf("%q: %v, decided %+v", args, err, supportDecided.Load())
		}
	}
	for _, args := range [][]string{nil, {"serve"}, {"run", "claude"}, {"tmux"}, {"attach", "x"}, {"setup"}, {"demo"}, {"quit"}, {"hold"}} {
		if err := useSupportFolderWith(args, envOf("relative")); err == nil || !strings.Contains(err.Error(), "isn't a whole path") || supportDecided.Load() != nil {
			t.Errorf("%q: %v, want the refusal", args, err)
		}
		// The port alone: the office on a port of its own, decided, with nothing read (what goes there is proved first).
		if err := useSupportFolderWith(args, envOf("")); err != nil {
			t.Errorf("%q, the port alone: %v", args, err)
		} else if d := supportDecided.Load(); d == nil || d.test || d.port != 7799 {
			t.Errorf("%q, the port alone: decided %+v", args, d)
		}
		supportDecided.Store(nil)
	}
}

// The gate on every key sent: the office's port takes the office's key with no decision (as always), never a test
// copy's; another port takes a key only from the test copy's folder decided for that very port, and otherwise nothing
// is read at all.
func TestAKeyIsReadOnlyForThePortItsFolderWasDecidedFor(t *testing.T) {
	isolate(t)
	noSupportDecision(t)
	writeFile(t, hookKeyFile, "office-key-fake\n")
	var reads []string
	saved := readKeyFile
	t.Cleanup(func() { readKeyFile = saved })
	readKeyFile = func(path string) ([]byte, error) { reads = append(reads, path); return os.ReadFile(path) }
	officePort := portFromEnvironment("")
	if key, err := officeKey(hookKeyFile, officePort); err != nil || key != "office-key-fake" {
		t.Errorf("the office's port: %q %v", key, err)
	}
	reads = nil
	if key, err := officeKey(hookKeyFile, 7799); err == nil || key != "" || len(reads) != 0 {
		t.Errorf("another port, nothing decided: %q %v, read %q", key, err, reads)
	}
	supportDecided.Store(&supportDecision{port: officePort})
	if key, err := officeKey(hookKeyFile, 7799); err == nil || key != "" || len(reads) != 0 {
		t.Errorf("another port, the office's folder decided: %q %v, read %q", key, err, reads)
	}
	// The office on a port of its own, but no office there proved it (no record): nothing read.
	supportDecided.Store(&supportDecision{port: 7799, found: supportDir})
	if key, err := officeKey(hookKeyFile, 7799); err == nil || key != "" || len(reads) != 0 || !strings.Contains(err.Error(), "no record of an office") {
		t.Errorf("the office on its port, unproved: %q %v, read %q", key, err, reads)
	}
	supportDecided.Store(&supportDecision{port: 7798, test: true, found: t.TempDir()})
	if key, err := officeKey(hookKeyFile, 7799); err == nil || key != "" || len(reads) != 0 {
		t.Errorf("another port than the copy's: %q %v, read %q", key, err, reads)
	}
	if key, err := officeKey(hookKeyFile, officePort); err == nil || key != "" || len(reads) != 0 {
		t.Errorf("the office's port, a copy's folder: %q %v, read %q", key, err, reads)
	}
	supportDecided.Store(&supportDecision{port: 7799, test: true, found: t.TempDir()})
	if key, err := officeKey(hookKeyFile, 7799); err != nil || key != "office-key-fake" || !slices.Equal(reads, []string{hookKeyFile}) {
		t.Errorf("the copy's own port: %q %v, read %q", key, err, reads)
	}
}

// The launcher on a port whose folder this run didn't decide starts nothing and reads no key (a call to it that skipped
// the resolver, as `smolcorp run` did in 1.26.1); on the office's port it reads the office's key, as before.
func TestTheLauncherReadsNoKeyForAPortItsFolderIsntFor(t *testing.T) {
	isolate(t)
	noSupportDecision(t)
	writeFile(t, hookKeyFile, "office-key-fake\n")
	var reads []string
	saved := readKeyFile
	t.Cleanup(func() { readKeyFile = saved })
	readKeyFile = func(path string) ([]byte, error) { reads = append(reads, path); return os.ReadFile(path) }
	onPort(t, 7799)
	marker := filepath.Join(t.TempDir(), "started")
	stderr := capturedStderr(t, func() {
		if code := launch(&launcherRun{command: []string{"/bin/sh", "-c", "touch " + marker}}); code != 2 {
			t.Errorf("exit %d", code)
		}
	})
	if len(reads) != 0 || !strings.Contains(stderr, "smolcorp run: port 7799 isn't the office's") {
		t.Errorf("read %q, said %q", reads, stderr)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("the agent started")
	}
	onDefaultPort(t)
	if err := officeKeyRefusal(Port); err != nil {
		t.Fatalf("the office's own port: %v", err)
	}
	if key, err := officeKey(hookKeyFile, Port); err != nil || key != "office-key-fake" {
		t.Errorf("the office's own port: %q %v", key, err)
	}
}

// capturedStderr is what f wrote on os.Stderr.
func capturedStderr(t *testing.T, f func()) string {
	t.Helper()
	file, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	saved := os.Stderr
	os.Stderr = file
	f()
	os.Stderr = saved
	file.Close()
	said, _ := os.ReadFile(file.Name())
	return string(said)
}

// keyFileReaders are where the package may name a key file it reads or keeps, by file and function, and why: every
// other mention of hookKeyFile or selftestKeyFile must be officeKey's first argument, the one way a key is read to be
// sent (FXCLISUPPORT).
var keyFileReaders = map[string]string{
	"paths.go:":                     "where the files are named, and pointed at a folder",
	"access.go:loadHookKey":         "the app's own key, kept by the app itself in its own folder: received, never sent",
	"selftestkey.go:newSelftestKey": "the app writes its own check-only key",
	"hook.go:hookKeyFor":            "the hook: the office's key only for the office's port, after supportFor decided for its port",
}

// Every read of a key a command sends goes through officeKey (or, for the hook, supportFor): walked over the package's
// code, so a new read of hookKeyFile or selftestKeyFile that skips the gate fails here, with where it is.
func TestEveryKeyACommandSendsIsReadThroughTheGate(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var stray []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		gated := map[*ast.Ident]bool{}
		ast.Inspect(file, func(n ast.Node) bool {
			if call, ok := n.(*ast.CallExpr); ok {
				if fn, ok := call.Fun.(*ast.Ident); ok && fn.Name == "officeKey" && len(call.Args) == 2 {
					if arg, ok := call.Args[0].(*ast.Ident); ok {
						gated[arg] = true
					}
				}
			}
			return true
		})
		for _, decl := range file.Decls {
			where := name + ":"
			if fn, ok := decl.(*ast.FuncDecl); ok {
				where += fn.Name.Name
			}
			ast.Inspect(decl, func(n ast.Node) bool {
				id, ok := n.(*ast.Ident)
				if !ok || id.Name != "hookKeyFile" && id.Name != "selftestKeyFile" || gated[id] {
					return true
				}
				if _, allowed := keyFileReaders[where]; allowed {
					return true
				}
				if _, allowed := keyFileReaders[name+":"]; allowed {
					return true
				}
				stray = append(stray, fset.Position(id.Pos()).String()+" ("+where+")")
				return true
			})
		}
	}
	if len(stray) > 0 {
		t.Errorf("a key file named outside officeKey and its listed readers:\n%s", strings.Join(stray, "\n"))
	}
}

// keyFileNamers are the only places, by package folder, file and function, that name a key file kept in a support
// folder (supportKeyNames) with filepath.Join, and why. A new one, in this package or any of internal/, fails
// TestNoKeyFileIsNamedOutsideItsListedPlaces until it's thought about here (RT126CLISUPPORT O3): a key read to be sent
// goes through officeKey (or the hook's hookKeyFor), never a path of its own.
var keyFileNamers = map[string]string{
	"desktop/paths.go:":                       "where the files are named, and pointed at a folder",
	"desktop/paths.go:useSupportDir":          "the Mac app's report.sh header, under the Mac app's engine alone",
	"desktop/paths.go:pointSupportAt":         "where the files are named, and pointed at a folder",
	"desktop/pastehold.go:":                   "the paste hold's key, used on this computer only, never sent",
	"desktop/hook.go:hookKeyFor":              "the hook: a test copy's key, after supportFor decided for its port and keyFileRefusal",
	"desktop/officeproof.go:officeProofFile":  "the office's own record, written by the office as it starts",
	"desktop/officeproof.go:readOfficeProof":  "the record, read to prove the office on a port of its own, never sent",
	"desktop/officeproof.go:holdsOfficeProof": "the record, only stat'd: a folder that holds one is an office's (RT126CLISUPPORTR1 N1)",
	"desktop/gmbyhand.go:gmTokenPath":         "the app's own by-hand GM token, kept by the running app in its own folder: never read by a command",
	"desktop/gmtokenstore.go:keptGMTokenPath": "the app's own kept GM verifier, off a Mac: never read by a command",
	"desktop/pushkey.go:keptPushKeyPath":      "the app's own push key, where no secret store keeps it: never read by a command",
}

// No key file is named with filepath.Join outside keyFileNamers: in this package and in every package of internal/,
// by the key's name as a literal or as a constant of its package.
func TestNoKeyFileIsNamedOutsideItsListedPlaces(t *testing.T) {
	folders := []string{"."}
	internal, _ := filepath.Glob(filepath.Join("..", "internal", "*"))
	folders = append(folders, internal...)
	keys := map[string]bool{}
	for _, name := range supportKeyNames {
		keys[name] = true
	}
	var stray []string
	seen := map[string]bool{}
	for _, folder := range folders {
		files, _ := filepath.Glob(filepath.Join(folder, "*.go"))
		fset := token.NewFileSet()
		var parsed []*ast.File
		consts := map[string]bool{}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			file, err := parser.ParseFile(fset, name, nil, 0)
			if err != nil {
				t.Fatal(err)
			}
			parsed = append(parsed, file)
			ast.Inspect(file, func(n ast.Node) bool {
				if spec, ok := n.(*ast.ValueSpec); ok {
					for i, value := range spec.Values {
						if lit, ok := value.(*ast.BasicLit); ok && lit.Kind == token.STRING && i < len(spec.Names) {
							if text, _ := strconv.Unquote(lit.Value); keys[text] {
								consts[spec.Names[i].Name] = true
							}
						}
					}
				}
				return true
			})
		}
		pkg := "desktop"
		if folder != "." {
			pkg = "internal/" + filepath.Base(folder)
		}
		for _, file := range parsed {
			base := filepath.Base(fset.Position(file.Pos()).Filename)
			for _, decl := range file.Decls {
				where := pkg + "/" + base + ":"
				if fn, ok := decl.(*ast.FuncDecl); ok {
					where += fn.Name.Name
				}
				ast.Inspect(decl, func(n ast.Node) bool {
					call, ok := n.(*ast.CallExpr)
					if !ok {
						return true
					}
					sel, ok := call.Fun.(*ast.SelectorExpr)
					if !ok || sel.Sel.Name != "Join" || !isIdent(sel.X, "filepath") {
						return true
					}
					for _, arg := range call.Args {
						named := false
						switch a := arg.(type) {
						case *ast.BasicLit:
							text, _ := strconv.Unquote(a.Value)
							named = a.Kind == token.STRING && keys[text]
						case *ast.Ident:
							named = consts[a.Name]
						}
						if !named {
							continue
						}
						seen[where] = true
						_, ok := keyFileNamers[where]
						if !ok {
							_, ok = keyFileNamers[pkg+"/"+base+":"]
						}
						if !ok {
							stray = append(stray, fset.Position(call.Pos()).String()+" ("+where+")")
						}
					}
					return true
				})
			}
		}
	}
	if len(stray) > 0 {
		t.Errorf("a key file named outside keyFileNamers:\n%s", strings.Join(stray, "\n"))
	}
	for where := range keyFileNamers {
		if !seen[where] && !strings.HasSuffix(where, ":") {
			t.Errorf("keyFileNamers lists %s, which names no key file any more: take it out", where)
		}
	}
}

// main decides the folder before anything else (after its args), and every command its switch knows is in supportWays,
// as supportWays names nothing main doesn't know: walked over cmd/smolcorp/main.go.
func TestMainDecidesTheFolderFirstForEveryCommandItKnows(t *testing.T) {
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, filepath.Join("..", "cmd", "smolcorp", "main.go"), nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var mainFunc *ast.FuncDecl
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Name.Name == "main" {
			mainFunc = fn
		}
	}
	if mainFunc == nil {
		t.Fatal("no func main")
	}
	// The first statement that reads args is the decision.
	decidedAt, firstUse := token.NoPos, token.NoPos
	for _, stmt := range mainFunc.Body.List {
		uses := false
		ast.Inspect(stmt, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == "args" {
				uses = true
			}
			return true
		})
		if !uses {
			continue
		}
		if assign, ok := stmt.(*ast.AssignStmt); ok && len(assign.Lhs) == 1 && assign.Tok == token.DEFINE {
			if id, ok := assign.Lhs[0].(*ast.Ident); ok && id.Name == "args" {
				continue // args := os.Args[1:]
			}
		}
		if firstUse == token.NoPos {
			firstUse = stmt.Pos()
		}
		if is, ok := stmt.(*ast.IfStmt); ok && is.Init != nil {
			if assign, ok := is.Init.(*ast.AssignStmt); ok && len(assign.Rhs) == 1 {
				if call, ok := assign.Rhs[0].(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "UseSupportFolder" && isIdent(sel.X, "desktop") {
						decidedAt = stmt.Pos()
						if !returnsOrExits(is.Body) {
							t.Error("main goes on after the folder was refused")
						}
					}
				}
			}
		}
	}
	if decidedAt == token.NoPos || decidedAt != firstUse {
		t.Errorf("main's first use of its args isn't desktop.UseSupportFolder(args): first use at %s, decision at %s",
			fset.Position(firstUse), fset.Position(decidedAt))
	}
	known := map[string]bool{"": true} // no args: the app
	ast.Inspect(mainFunc, func(n ast.Node) bool {
		if clause, ok := n.(*ast.CaseClause); ok {
			for _, expr := range clause.List {
				if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
					word, _ := strconv.Unquote(lit.Value)
					known[word] = true
				}
			}
		}
		return true
	})
	var missing, extra []string
	for word := range known {
		if _, ok := supportWays[word]; !ok {
			missing = append(missing, strconv.Quote(word))
		}
	}
	for word := range supportWays {
		if !known[word] {
			extra = append(extra, strconv.Quote(word))
		}
	}
	sort.Strings(missing)
	sort.Strings(extra)
	if len(missing)+len(extra) > 0 {
		t.Errorf("main's commands and supportWays differ: not in supportWays %v, not in main %v", missing, extra)
	}
}

// returnsOrExits says whether a block ends the command: a return, or os.Exit.
func returnsOrExits(block *ast.BlockStmt) bool {
	for _, stmt := range block.List {
		if _, ok := stmt.(*ast.ReturnStmt); ok {
			return true
		}
		if expr, ok := stmt.(*ast.ExprStmt); ok {
			if call, ok := expr.X.(*ast.CallExpr); ok {
				if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Exit" {
					return true
				}
			}
		}
	}
	return false
}

// clientGiven is the way of a function that sends a key on the client its caller gives: each call in the package
// passes officeClient's (or hookClient's) client, made there or handed on by a caller that made it.
const clientGiven = "on its caller's client"

// keySendWays is every function of the package that reads a key of the support folder's to send (it calls officeKey,
// readSelftestKey or hookKeyFor), sets a key's header on a request, or calls a function that sends on its caller's
// client, and how its key goes (RT126CLISUPPORTR3 N1). The list is checked against a walk of the package, not written
// from memory: a new sender fails TestEveryKeySendGoesOverAProvedConnection until it is looked at and listed here.
//   - "officeClient" (the hook's own, "hookClient"): it makes its client so, so every connection that carries the key
//     to an office on a port of its own proved itself first (RT126CLISUPPORTR2 O1′);
//   - clientGiven: as above, on its caller's client;
//   - anything else: why none of the support folder's keys goes to a port over it.
var keySendWays = map[string]string{
	"instance.go:askRunningToShowOffice":   "officeClient",
	"setupcli.go:askRunningToShowSettings": "officeClient",
	"setupcli.go:send":                     "officeClient",
	"launcher.go:launch":                   "officeClient",
	"launcher.go:serveDeck":                "officeClient",
	"runtemp.go:runSession":                "officeClient",
	"hook.go:runHook":                      "hookClient",
	"hirestartenv.go:fetchHireStartEnv":    clientGiven,
	"runtemp.go:askRunTemp":                clientGiven,
	"launcherlook.go:postScreenAnswer":     clientGiven,
	"launcherlook.go:postPasteAnswer":      clientGiven,
	"selftestkey.go:readSelftestKey":       "reads the check-only key for setupcli.go:send, which sends it; sends nothing itself",
	"hookdrop.go:hookDropNote":             "a desk's own key, from its environment: runHook sends the note only with one",
	"hookrelay.go:relayHandler":            "the launcher's own random key (launchersandbox_darwin.go's relayKey), never a file's",
	"demooffice.go:call":                   "the demo's key, asked of the running app in its window and kept in memory (askDemoKey)",
	"t3internal.go:t3CallWith":             "T3 Code's own token, to T3 Code",
	"viewer.go:send":                       "the viewer's own secret for the viewer it was made with, to that viewer",
	"webhook.go:send":                      "a webhook's own secret, to the address it was set up with",
	"push.go:send":                         "a push service's authorization, made for that service",
}

// keyHeaderKinds is every header the package names by a constant, and whether it carries a key (or a secret, or a
// token): a new constant fails the row until it is said here. A header named by its text is a key's when its name
// says so (keyHeaderText).
var keyHeaderKinds = map[string]bool{
	"hookKeyHeader": true, "selftestKeyHeader": true, "setupKeyHeader": true, "launcherRelayKeyHeader": true,
	"gmTokenHeader": true, "hireKeyHeader": true, "peerKeyHeader": true, "lookSecretHeader": true,
	"setupTokenHeader": true, "windowSetupHeader": true, "gmSessionHeader": true,
	"setupHeader": false, "appHeader": false, "sessionEndedHeader": false, "hookDropReasonHeader": false, "hookDropTabHeader": false,
}

// keyHeaderText says whether a header named by its text carries a key.
func keyHeaderText(name string) bool {
	name = strings.ToLower(name)
	for _, word := range []string{"key", "token", "secret", "auth", "cookie", "session", "once"} {
		if strings.Contains(name, word) {
			return true
		}
	}
	return false
}

// keySendsOfThePackage walks every file of the package (every platform's, tests aside) and gives each function that
// reads a key to send, sets a key's header on a request, or calls one of given (clientGiven's), with where; and the
// calls of given's, by the function they're in.
func keySendsOfThePackage(t *testing.T, given map[string]bool) (found map[string]token.Position, givenCalls map[string][]*ast.CallExpr, fset *token.FileSet, bodies map[string]*ast.FuncDecl) {
	t.Helper()
	fset = token.NewFileSet()
	found, givenCalls, bodies = map[string]token.Position{}, map[string][]*ast.CallExpr{}, map[string]*ast.FuncDecl{}
	names, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	headerConstants := map[string]bool{}
	readers := map[string]bool{"officeKey": true, "readSelftestKey": true, "hookKeyFor": true}
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range file.Decls {
			if gen, ok := decl.(*ast.GenDecl); ok && gen.Tok == token.CONST {
				for _, spec := range gen.Specs {
					value := spec.(*ast.ValueSpec)
					for i, id := range value.Names {
						if i < len(value.Values) {
							if lit, ok := value.Values[i].(*ast.BasicLit); ok && lit.Kind == token.STRING && strings.HasPrefix(lit.Value, `"X-`) {
								headerConstants[id.Name] = true
							}
						}
					}
				}
			}
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			where := name + ":" + fn.Name.Name
			bodies[where] = fn
			isKeyHeader := func(arg ast.Expr) bool {
				switch header := arg.(type) {
				case *ast.Ident:
					kind, known := keyHeaderKinds[header.Name]
					if !known && headerConstants[header.Name] {
						t.Errorf("%s: header %s isn't in keyHeaderKinds", fset.Position(header.Pos()), header.Name)
					}
					return kind || !known
				case *ast.BasicLit:
					text, _ := strconv.Unquote(header.Value)
					return keyHeaderText(text)
				}
				return true // a header named any other way: looked at as a key's
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				switch node := n.(type) {
				case *ast.CallExpr:
					switch fun := node.Fun.(type) {
					case *ast.Ident:
						if readers[fun.Name] {
							found[where] = fset.Position(node.Pos())
						}
						if given[fun.Name] {
							found[where] = fset.Position(node.Pos())
							givenCalls[where] = append(givenCalls[where], node)
						}
					case *ast.SelectorExpr:
						// x.Header.Set(name, …) or .Add: a request's header (a response's is w.Header().Set).
						if inner, ok := fun.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "Header" && (fun.Sel.Name == "Set" || fun.Sel.Name == "Add") &&
							len(node.Args) == 2 && isKeyHeader(node.Args[0]) {
							found[where] = fset.Position(node.Pos())
						}
					}
				case *ast.AssignStmt:
					// x.Header[name] = …
					for _, left := range node.Lhs {
						if index, ok := left.(*ast.IndexExpr); ok {
							if inner, ok := index.X.(*ast.SelectorExpr); ok && inner.Sel.Name == "Header" && isKeyHeader(index.Index) {
								found[where] = fset.Position(node.Pos())
							}
						}
					}
				}
				return true
			})
		}
	}
	for name := range headerConstants {
		if _, ok := keyHeaderKinds[name]; !ok {
			t.Errorf("the header constant %s isn't in keyHeaderKinds: say whether it carries a key", name)
		}
	}
	for name := range keyHeaderKinds {
		if !headerConstants[name] {
			t.Errorf("keyHeaderKinds: no header constant %s", name)
		}
	}
	return found, givenCalls, fset, bodies
}

// Every function that reads a key to send, or sets a key's header, is listed in keySendWays, found by a walk of the
// package (RT126CLISUPPORTR3 N1): each "officeClient" one makes its client through officeClient (the hook through
// hookClient) and, outside the hook, names no client of its own but as officeClient's base (no http.DefaultClient,
// hireStartClient() or http.Client{} that would send on a connection of its own); each clientGiven one names no client
// of its own, and every call of it passes officeClient's client, made at the call or by the function that calls it.
// What this walk can't see (a client copied, then changed) the rows that follow a stream across its reconnects do
// (TestTheLaunchersStreamProvesItselfAgainAtEachReconnect).
func TestEveryKeySendGoesOverAProvedConnection(t *testing.T) {
	given := map[string]bool{}
	for where, way := range keySendWays {
		if way == clientGiven {
			given[where[strings.Index(where, ":")+1:]] = true
		}
	}
	found, givenCalls, fset, bodies := keySendsOfThePackage(t, given)
	for where, at := range found {
		if _, ok := keySendWays[where]; !ok {
			t.Errorf("%s (%s) reads a key to send or sets a key's header, and isn't in keySendWays: look at how its key goes, and list it", where, at)
		}
	}
	for where := range keySendWays {
		if _, ok := found[where]; !ok {
			t.Errorf("keySendWays: %s reads no key to send and sets no key's header (or is gone)", where)
		}
	}
	ownClient := func(where string, fn *ast.FuncDecl, based map[ast.Node]bool) {
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			if based[n] {
				return false
			}
			own := ""
			switch node := n.(type) {
			case *ast.SelectorExpr:
				if x, ok := node.X.(*ast.Ident); ok && x.Name == "http" && (node.Sel.Name == "DefaultClient" || node.Sel.Name == "Client") {
					own = "http." + node.Sel.Name
				}
			case *ast.CallExpr:
				if id, ok := node.Fun.(*ast.Ident); ok && id.Name == "hireStartClient" {
					own = "hireStartClient()"
				}
			}
			if own != "" {
				t.Errorf("%s: %s at %s isn't officeClient's base", where, own, fset.Position(n.Pos()))
			}
			return true
		})
	}
	for where, way := range keySendWays {
		fn := bodies[where]
		if fn == nil {
			continue
		}
		switch way {
		case "officeClient", "hookClient":
			made := false
			based := map[ast.Node]bool{}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if id, ok := call.Fun.(*ast.Ident); ok && id.Name == way {
						made = true
						for _, arg := range call.Args {
							based[arg] = true
						}
					}
				}
				return true
			})
			if !made {
				t.Errorf("%s sends a key with no client from %s", where, way)
			}
			if way == "officeClient" {
				ownClient(where, fn, based)
			}
		case clientGiven:
			ownClient(where, fn, nil)
		}
	}
	// Every call of a clientGiven function passes officeClient's client: made at the call, or handed on by a function
	// that made its own so (or was given it so).
	for where, calls := range givenCalls {
		way := keySendWays[where]
		for _, call := range calls {
			client := call.Args[0]
			if made, ok := client.(*ast.CallExpr); ok {
				if id, ok := made.Fun.(*ast.Ident); ok && id.Name == "officeClient" {
					continue
				}
			}
			if _, ok := client.(*ast.Ident); ok && (way == "officeClient" || way == clientGiven) {
				continue
			}
			t.Errorf("%s: %s gets a client that isn't officeClient's", fset.Position(call.Pos()), call.Fun)
		}
	}
}
