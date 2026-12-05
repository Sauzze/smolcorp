package desktop

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

// "Remember this General Manager" on a Mac (gmremembermac.go, RMB-MAC-ASK): every row with a stand-in for macOS, on
// every computer; gmremembermac_darwin_test.go reads this test program's own process through the real calls.

// macTeam and macIdentifier are a made-up team's signature of the smolcorp program.
const (
	macTeam       = "ABCDE12345"
	macIdentifier = "io.example.smolcorp-cli"
	macProgram    = "/Applications/Smolcorp.app/Contents/Resources/bin/smolcorp"
)

// macIdentity is what the reader says of that program.
const macIdentity = macTeam + " " + macIdentifier

// askerMacStandIn is what a stand-in macOS says of the asker and of Smolcorp's own program.
type askerMacStandIn struct {
	pid, holders int   // the holder, and how many processes hold the connection (-1: one couldn't be read)
	versions     []int // the pidversion each read of the run gives, in turn; the last stays (none: unread)
	runPID       int   // the pid the run's token names, when not pid
	reads        int
	words, env   []string
	argsRead     bool
	folder       string
	holdsAfter   int
	in           int
	// guestTeam etc: the signature the asker's run has; ownTeam etc: Smolcorp's own.
	guestTeam, guestIdentifier string
	guestTeamID                string // the team the signature names, when not its certificate's OU (guestTeam)
	guestValid                 bool
	guestStatus                uint32
	ownTeam, ownIdentifier     string
	ownRead                    bool
	requirements               []string
}

// macHardened is a valid run with the hardened runtime, as a release's smolcorp is.
const macHardened = csValid | csRuntime | 0x300 // CS_HARD | CS_KILL too

// newAskerMacStandIn is the owner's own `smolcorp gm login -- claude --resume <id> --model opus`, run from Smolcorp's
// signed program in /work/wonder with CLAUDE_CONFIG_DIR=/work/claude-ada, outside any sandbox: process 100, gmTree's,
// the login macRig's GM is rooted at.
func newAskerMacStandIn() *askerMacStandIn {
	return &askerMacStandIn{pid: 100, holders: 1, versions: []int{77}, argsRead: true,
		words:  []string{macProgram, "gm", "login", "--", "claude", "--resume", rmbID, "--model", "opus"},
		env:    []string{"HOME=/Users/ada", "CLAUDE_CONFIG_DIR=/work/claude-ada", "TERM=xterm-256color"},
		folder: "/work/wonder", holdsAfter: 1, in: 0,
		guestTeam: macTeam, guestIdentifier: macIdentifier, guestValid: true, guestStatus: macHardened,
		ownTeam: macTeam, ownIdentifier: macIdentifier, ownRead: true}
}

// askerMacFacts is what the reader should read of newAskerMacStandIn's asker.
func askerMacFacts() askerFacts {
	f := rmbFacts()
	f.cli = macIdentity
	return f
}

func macRunOf(pid, version int) macRun {
	var run macRun
	run[1], run[3], run[5], run[7] = 501, 501, uint32(pid), uint32(version)
	return run
}

// procArgsBytes is a KERN_PROCARGS2 read as the kernel lays one out: the word count, the path the program was started
// by, NULs to the next word's boundary and more, the words, the environment, then an empty entry and macOS's own
// strings (apple[]).
func procArgsBytes(words, env []string) []byte {
	raw := binary.LittleEndian.AppendUint32(nil, uint32(len(words)))
	raw = append(raw, macProgram...)
	raw = append(raw, make([]byte, 8-len(raw)%8+8)...)
	for _, s := range slices.Concat(words, env) {
		raw = append(append(raw, s...), 0)
	}
	raw = append(raw, 0)
	for _, s := range []string{"executable_path=" + macProgram, "ptr_munge=", "main_stack="} {
		raw = append(append(raw, s...), 0)
	}
	return raw
}

func (s *askerMacStandIn) look() askerMacLook {
	return askerMacLook{
		holder: func() (int, bool) {
			pids := []int{1, s.pid, 9000}
			return askHolderOf(func() ([]int, error) { return pids, nil }, func(pid int) int {
				switch {
				case pid == s.pid && s.holders != 0:
					return 1
				case pid == 9000 && s.holders == 2:
					return 1
				case pid == 9000 && s.holders == -1:
					return -1
				}
				return 0
			})
		},
		run: func(pid int) (macRun, bool) {
			if len(s.versions) == 0 {
				return macRun{}, false
			}
			version := s.versions[min(s.reads, len(s.versions)-1)]
			s.reads++
			if version < 0 {
				return macRun{}, false
			}
			named := pid
			if s.runPID != 0 {
				named = s.runPID
			}
			return macRunOf(named, version), true
		},
		args: func(int) ([]byte, bool) {
			if !s.argsRead {
				return nil, false
			}
			return procArgsBytes(s.words, s.env), true
		},
		cwd:       func(int) (string, bool) { return s.folder, s.folder != "" },
		holds:     func(int) int { return s.holdsAfter },
		sandboxed: func(macRun) int { return s.in },
		signed: func(_ macRun, requirement, team string) (bool, uint32) {
			s.requirements = append(s.requirements, requirement)
			if !s.guestValid || !strings.Contains(requirement, `identifier "`+s.guestIdentifier+`"`) {
				return false, 0
			}
			// Apple's anchor needs a team's certificate; the OU clause, when there, must be the guest's team.
			if strings.Contains(requirement, "anchor apple generic") && s.guestTeam == "" ||
				strings.Contains(requirement, "leaf[subject.OU]") && !strings.Contains(requirement, `leaf[subject.OU] = "`+s.guestTeam+`"`) {
				return false, 0
			}
			teamID := s.guestTeam
			if s.guestTeamID != "" {
				teamID = s.guestTeamID
			}
			return team == "" || team == teamID, s.guestStatus
		},
		own: func() (string, string, bool) { return s.ownTeam, s.ownIdentifier, s.ownRead },
	}
}

// read is what the reader reads of s, as today's check said sandbox of every holder.
func (s *askerMacStandIn) read(sandbox askSandbox) askerFacts {
	s.reads = 0
	return askerFactsFromMac(s.look(), sandbox)
}

func factsEqual(a, b askerFacts) bool {
	return a.read == b.read && slices.Equal(a.argv, b.argv) && a.folder == b.folder && a.configDir == b.configDir &&
		a.cli == b.cli && a.sandbox == b.sandbox && a.parents == b.parents && len(a.ancestors) == 0 && len(b.ancestors) == 0
}

// The words are the kernel's, as the login's own parse reads them, byte for byte, its environment's
// CLAUDE_CONFIG_DIR too; anything cut short, or not a login, is read false.
func TestOnAMacTheReadIsTheKernelsWordForWord(t *testing.T) {
	s := newAskerMacStandIn()
	if got := s.read(sandboxOutside); !factsEqual(got, askerMacFacts()) {
		t.Fatalf("the owner's login: read %+v, want %+v", got, askerMacFacts())
	}
	words, env, ok := procArgsOf(procArgsBytes(s.words, s.env))
	if !ok || !slices.Equal(words, s.words) || !slices.Equal(env, s.env) {
		t.Errorf("procArgsOf: %q %q %v", words, env, ok)
	}
	// Words as they are: spaces, quotes, an empty word inside, a word that looks like an entry; none split or joined.
	odd := []string{macProgram, "gm", "login", "--", "claude", "--resume", rmbID, "--append-system-prompt", "a \"quoted\" word", "", "X=1"}
	if words, _, ok := procArgsOf(procArgsBytes(odd, nil)); !ok || !slices.Equal(words, odd) {
		t.Errorf("odd words: %q %v", words, ok)
	}
	whole := procArgsBytes(s.words, s.env)
	for name, raw := range map[string][]byte{
		"nothing":          nil,
		"no count":         whole[:3],
		"no word":          append(binary.LittleEndian.AppendUint32(nil, 0), whole[4:]...),
		"too many words":   append(binary.LittleEndian.AppendUint32(nil, procArgsMost+1), whole[4:]...),
		"a negative count": append(binary.LittleEndian.AppendUint32(nil, 0xffffffff), whole[4:]...),
		"no path":          binary.LittleEndian.AppendUint32(nil, 1),
		"a word cut short": whole[:strings.Index(string(whole), rmbID)+4],
		"more words than":  append(binary.LittleEndian.AppendUint32(nil, 40), whole[4:]...),
	} {
		if _, _, ok := procArgsOf(raw); ok {
			t.Errorf("%s: read", name)
		}
	}
	for name, change := range map[string]func(*askerMacStandIn){
		"another subcommand":      func(s *askerMacStandIn) { s.words = []string{macProgram, "status"} },
		"a usage error":           func(s *askerMacStandIn) { s.words = []string{macProgram, "gm", "login", "--resume", rmbID} },
		"the words unread":        func(s *askerMacStandIn) { s.argsRead = false },
		"CLAUDE_CONFIG_DIR twice": func(s *askerMacStandIn) { s.env = append(s.env, "CLAUDE_CONFIG_DIR=/work/claude-other") },
	} {
		s := newAskerMacStandIn()
		change(s)
		if got := s.read(sandboxOutside); got.read {
			t.Errorf("%s: read %+v", name, got)
		}
	}
	// The login's own parse: --tmux and one -- are dropped, a bare login starts claude, and the config folder is the
	// environment's, "" when unset or empty.
	for _, c := range []struct {
		words, env, argv []string
		configDir        string
	}{
		{[]string{macProgram, "gm", "login", "--tmux", "gm", "--", "claude", "--resume", rmbID}, nil, []string{"claude", "--resume", rmbID}, ""},
		{[]string{"smolcorp", "gm", "login"}, []string{"CLAUDE_CONFIG_DIR="}, []string{"claude"}, ""},
		{[]string{"smolcorp", "gm", "login", "claude", "--x", "--", "claude"}, []string{"CLAUDE_CONFIG_DIRX=/no", "CLAUDE_CONFIG_DIR=/yes"}, []string{"claude", "--x", "--", "claude"}, "/yes"},
	} {
		s := newAskerMacStandIn()
		s.words, s.env = c.words, c.env
		if got := s.read(sandboxOutside); !got.read || !slices.Equal(got.argv, c.argv) || got.configDir != c.configDir {
			t.Errorf("%q %q: read %+v", c.words, c.env, got)
		}
	}
}

// The asker is one run of one process: the one holding the connection, whose audit token names the same pid and
// pidversion before and after every read, and which still holds the connection then. Anything else is read false.
func TestOnAMacTheReadIsBoundToOneRunOfOneHolder(t *testing.T) {
	for name, change := range map[string]func(*askerMacStandIn){
		"the pidversion changes mid-read":  func(s *askerMacStandIn) { s.versions = []int{77, 78} },
		"the run is unread":                func(s *askerMacStandIn) { s.versions = nil },
		"the run is unread after":          func(s *askerMacStandIn) { s.versions = []int{77, -1} },
		"the token names another process":  func(s *askerMacStandIn) { s.runPID = 4343 },
		"no process holds the connection":  func(s *askerMacStandIn) { s.holders = 0 },
		"two processes hold it":            func(s *askerMacStandIn) { s.holders = 2 },
		"a process can't be read":          func(s *askerMacStandIn) { s.holders = -1 },
		"the connection let go meanwhile":  func(s *askerMacStandIn) { s.holdsAfter = 0 },
		"the holder unread after":          func(s *askerMacStandIn) { s.holdsAfter = -1 },
		"the folder unread":                func(s *askerMacStandIn) { s.folder = "" },
		"a folder that isn't a whole path": func(s *askerMacStandIn) { s.folder = "work/wonder" },
	} {
		s := newAskerMacStandIn()
		change(s)
		if got := s.read(sandboxOutside); got.read {
			t.Errorf("%s: read %+v", name, got)
		}
	}
	if _, ok := askHolderOf(func() ([]int, error) { return nil, errors.New("unlisted") }, func(int) int { return 1 }); ok {
		t.Error("an unlisted machine has a holder")
	}
	// The same run all along: read, and the pidversion read twice. The read names that holder and run, which a grant
	// is bound to (letInRemembered, RT1266COMB O1).
	s := newAskerMacStandIn()
	if got := s.read(sandboxOutside); !got.read || s.reads != 2 || got.pid != 100 || got.run != 77 {
		t.Errorf("the same run: read %v of %d run %d, the run read %d times", got.read, got.pid, got.run, s.reads)
	}
}

// Only Smolcorp's own program, signed by the team and with the identifier Smolcorp's own running program has, with
// the hardened runtime and nothing debugging it, is named; an ad hoc or locally signed Smolcorp names none.
func TestOnAMacOnlySmolcorpsOwnSignedProgramIsNamed(t *testing.T) {
	s := newAskerMacStandIn()
	s.read(sandboxOutside)
	want := `anchor apple generic and identifier "` + macIdentifier + `" and certificate leaf[subject.OU] = "` + macTeam + `"`
	if len(s.requirements) != 1 || s.requirements[0] != want {
		t.Errorf("the requirement: %q, want %q", s.requirements, want)
	}
	for name, change := range map[string]func(*askerMacStandIn){
		"Smolcorp is ad hoc":              func(s *askerMacStandIn) { s.ownTeam, s.guestTeam = "", "" },
		"Smolcorp's signature unread":     func(s *askerMacStandIn) { s.ownRead = false },
		"another team's":                  func(s *askerMacStandIn) { s.guestTeam = "ZZZZZ99999" },
		"its OU the team's, its team not": func(s *askerMacStandIn) { s.guestTeamID = "ZZZZZ99999" },
		"an ad hoc program":               func(s *askerMacStandIn) { s.guestTeam = "" },
		"another identifier":              func(s *askerMacStandIn) { s.guestIdentifier = "io.example.other" },
		"not valid":                       func(s *askerMacStandIn) { s.guestValid = false },
		"no hardened runtime":             func(s *askerMacStandIn) { s.guestStatus = csValid },
		"debugged":                        func(s *askerMacStandIn) { s.guestStatus = macHardened | csDebugged },
		"a debugger let in":               func(s *askerMacStandIn) { s.guestStatus = macHardened | csGetTaskAllow },
		"the status unread":               func(s *askerMacStandIn) { s.guestStatus = 0 },
		"a team in no shape of Apple's":   func(s *askerMacStandIn) { s.ownTeam, s.guestTeam = `AB" or "1`, `AB" or "1` },
		"an identifier in no shape of Apple": func(s *askerMacStandIn) {
			s.ownIdentifier, s.guestIdentifier = `x" or identifier "y`, `x" or identifier "y`
		},
	} {
		s := newAskerMacStandIn()
		change(s)
		got := s.read(sandboxOutside)
		if !got.read || got.cli != "" {
			t.Errorf("%s: read %v, the program named %q", name, got.read, got.cli)
		}
		if rememberWhyNot(askGM, got, claimsOf(claimsQuery(askerMacFacts()))) != rememberUnread {
			t.Errorf("%s: Remember isn't refused as unread", name)
		}
	}
	for _, c := range []struct{ team, identifier string }{{"", macIdentifier}, {"abcde12345", macIdentifier}, {"ABCDE1234", macIdentifier},
		{macTeam, ""}, {macTeam, "a b"}, {macTeam, `a"b`}, {macTeam, strings.Repeat("a", 256)}} {
		if requirement, ok := macCLIRequirement(c.team, c.identifier); ok {
			t.Errorf("%q %q: requirement %q", c.team, c.identifier, requirement)
		}
	}
}

// Today's check of every holder stays: outside only when it and the holder's own token both say so. One in a sandbox,
// or one macOS couldn't say of, is a click, never a let-in.
func TestOnAMacTheSandboxIsTodaysCheckAndTheTokens(t *testing.T) {
	for _, c := range []struct {
		today askSandbox
		in    int
		want  askSandbox
	}{
		{sandboxOutside, 0, sandboxOutside},
		{sandboxOutside, 1, sandboxInside},
		{sandboxOutside, -1, sandboxUnknown},
		{sandboxUnknown, 0, sandboxUnknown},
		{sandboxUnknown, 1, sandboxInside},
		{sandboxNotAsked, 0, sandboxUnknown},
	} {
		s := newAskerMacStandIn()
		s.in = c.in
		got := s.read(c.today)
		if !got.read || got.sandbox != c.want {
			t.Errorf("today %v, the token %d: read %v, sandbox %v, want %v", c.today, c.in, got.read, got.sandbox, c.want)
		}
		if c.want != sandboxOutside && rememberWhyNot(askGM, got, claimsOf(claimsQuery(askerMacFacts()))) == "" {
			t.Errorf("today %v, the token %d: Remember offered", c.today, c.in)
		}
	}
}

// macRig is the remember rig with the Mac's reader over a stand-in macOS, and today's check saying outside: the login
// is the stand-in's holder, the same run.
func macRig(t *testing.T) (*rmbRig, *askerMacStandIn) {
	r := newRememberRig(t)
	s := newAskerMacStandIn()
	// gmTree's 100, as the rig's login, the same run the stand-in macOS reads.
	r.login = gmRoot{pid: s.pid, started: 1_000, run: uint32(s.versions[0])}
	r.facts = askerMacFacts() // what the terminal says of itself: claimsQuery(r.facts)
	askerFactsOf = func(_ *http.Request, asker askAsker) askerFacts { return s.read(asker.sandbox) }
	saved := askingProgram
	askingProgram = func(*http.Request) askAsker { return askAsker{sandbox: sandboxOutside, login: r.login} }
	t.Cleanup(func() { askingProgram = saved })
	return r, s
}

// End to end with a stand-in macOS and a stand-in store: Allow with Remember keeps what macOS read; after a restart
// the same login comes in without a click; another command, folder, Claude folder, program, run or sandbox gets a
// click, each saying of itself what macOS read of it; one in a sandbox is refused, as today.
func TestOnAMacARememberedLoginComesBackAndAnythingElseClicks(t *testing.T) {
	r, s := macRig(t)
	r.remember("30")
	if g := r.store.grant(); g == nil || !slices.Equal(g.Argv, askerMacFacts().argv) || g.Folder != "/work/wonder" ||
		g.ConfigDir != "/work/claude-ada" || g.CLI != macIdentity || g.Resume != rmbID {
		t.Fatalf("the grant kept: %+v", g)
	}
	r.restart()
	if in, _, said := r.letIn(nil); !in {
		t.Fatalf("the same login after a restart: a click %v", said)
	}
	for name, change := range map[string]func(*askerMacStandIn){
		"another command": func(s *askerMacStandIn) { s.words = append(s.words, "--continue") },
		"another folder":  func(s *askerMacStandIn) { s.folder = "/work/other" },
		"another Claude folder": func(s *askerMacStandIn) {
			s.env = []string{"CLAUDE_CONFIG_DIR=/work/claude-other"}
		},
		"no Claude folder":          func(s *askerMacStandIn) { s.env = nil },
		"an ad hoc Smolcorp":        func(s *askerMacStandIn) { s.ownTeam, s.guestTeam = "", "" },
		"another team's program":    func(s *askerMacStandIn) { s.guestTeam = "ZZZZZ99999" },
		"a pidversion that moved":   func(s *askerMacStandIn) { s.versions = []int{77, 78} },
		"a sandbox macOS can't say": func(s *askerMacStandIn) { s.in = -1 },
	} {
		r.fresh()
		*s = *newAskerMacStandIn()
		change(s)
		facts := s.read(sandboxOutside)
		says := facts
		if !facts.read { // the program still says what it is: the owner's login
			says = askerMacFacts()
		}
		in, _, said := r.letIn(claimsQuery(says))
		if in {
			t.Errorf("%s: let in without a click", name)
		}
		if shown := r.shown(said); facts.cli == "" || !facts.read || facts.sandbox != sandboxOutside {
			if shown["rememberable"] != false {
				t.Errorf("%s: Remember offered: %v", name, shown)
			}
		}
	}
	r.fresh()
	*s = *newAskerMacStandIn()
	if in, _, said := r.letIn(nil); !in {
		t.Errorf("the same login again: a click %v", said)
	}
	r.fresh()
	askingProgram = func(*http.Request) askAsker { return askAsker{sandbox: sandboxInside} }
	before := tokenNow(t, r.d)
	if code, said := r.ask(nil); code != http.StatusForbidden || said["remembered"] != nil || tokenNow(t, r.d) != before {
		t.Errorf("an ask from a sandbox: %d %v", code, said)
	}
	askingProgram = func(*http.Request) askAsker { return askAsker{sandbox: sandboxUnknown} }
	if in, _, said := r.letIn(nil); in || r.shown(said)["rememberable"] != false {
		t.Errorf("today's check can't say: let in %v, the window shows %v", in, r.shown(said))
	}
}

// On a Mac, while the local database opt-in is on, nothing is remembered and nothing is let in without a click
// (RTRMBMACASK ruling (a)): a hire in its sandbox could reach a database that starts a program as you, outside every
// sandbox, which could run the remembered login. A grant that matches gets a click, with the core's words; so does
// one whose opt-in was switched on between the ask and the match, and an Allow with Remember made since. With no desk
// counted, the words say what ends it: turning the opt-in off, by the name Setup gives its switch (RTRMBFINALR4 O2).
func TestOnAMacTheDatabaseOptInGivesAClickEvenToARememberedLogin(t *testing.T) {
	turnOn(t, &rememberMindsTheDatabase)
	label := `<div class="title">My local database asks for a password</div>`
	if page := repoText(t, "Resources", "web", "setup.html"); !strings.Contains(page, `<div class="step" id="step-database"`) ||
		!strings.Contains(page[strings.Index(page, `id="step-database"`):], label) {
		t.Errorf("Setup's opt-in isn't labelled %s", label)
	}
	if !strings.HasSuffix(rememberDatabaseOptIn, `still runs: turn off "My local database asks for a password" in Setup.`) {
		t.Errorf("the window's words with the opt-in on: %q", rememberDatabaseOptIn)
	}
	r := newRememberRig(t)
	optIn := func(on bool) {
		r.d.mu.Lock()
		r.d.config.LocalDatabaseAsksPassword = on
		r.d.mu.Unlock()
	}
	r.remember("30")
	r.fresh()
	if in, _, _ := r.letIn(nil); !in {
		t.Fatal("with the opt-in off, the remembered login wasn't let in")
	}

	// The opt-in on: a matching login waits for a click, and the window says why, with nothing to tick.
	optIn(true)
	r.fresh()
	in, _, said := r.letIn(nil)
	if shown := r.shown(said); in || shown == nil || shown["rememberable"] != false || shown["rememberSaid"] != rememberDatabaseOptIn {
		t.Errorf("the opt-in on: let in %v, the window shows %v", in, rememberKeysOf(shown))
	}
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), rememberDatabaseOptIn) {
		t.Errorf("the opt-in on: Remember answered %d %s", w.Code, w.Body)
	}

	// Switched on between the ask and the match: the ask was read with it off, and the match looks again.
	optIn(false)
	r.fresh()
	r.d.mu.Lock()
	r.d.gmHand = gmByHandState{}
	r.d.mu.Unlock()
	ask, why := r.d.asks.addRead(askGM, r.facts.folder, askAsker{tried: true, sandbox: sandboxOutside}, r.facts, claimsOf(claimsQuery(r.facts)))
	if ask == nil || ask.whyNot != "" {
		t.Fatalf("the ask, read with the opt-in off: %v %q", ask, why)
	}
	optIn(true)
	if r.d.letInRemembered(ask) {
		t.Error("the opt-in switched on after the ask: let in without a click")
	}
	if ask.answer != "" {
		t.Errorf("the opt-in switched on after the ask: answered %q, want it waiting for a click", ask.answer)
	}
	// And the window's Allow with Remember, the box offered before it was switched on, makes none.
	writes, _ := r.store.counts()
	if key, status, why := r.d.allowAndRemember(ask, 30); key != "" || status != http.StatusConflict || why != rememberDatabaseOptIn {
		t.Errorf("Allow with Remember after the opt-in went on: %q %d %q", key, status, why)
	}
	if again, _ := r.store.counts(); again != writes {
		t.Errorf("Allow with Remember after the opt-in went on: %d writes", again-writes)
	}
}

// deskOpenedTheDatabases is a desk this core started whose start opened the local databases (checked.desks, as
// deskStartChecks keeps it with the opt-in on), until its stop forgets it (deskChecksForgotten).
func deskOpenedTheDatabases(t *testing.T, id string) {
	t.Helper()
	checked.Lock()
	checked.desks[id] = sandboxChecked{Database: true}
	checked.Unlock()
	t.Cleanup(func() { deskChecksForgotten(id) })
}

// A desk that started while the opt-in was on still reaches the databases once it's switched off, until it starts again
// (Setup tags it "Restart to apply"): while it runs, a remembered login gets a click and the core's words, and an Allow
// with Remember is a 409; once it stops, the login is let in again (RTRMBFINAL B1).
func TestOnAMacADeskStartedWithTheDatabaseOpenGivesAClick(t *testing.T) {
	turnOn(t, &rememberMindsTheDatabase)
	// A desk only this core's checks know, with no row yet: the window can't tell what Setup offers it, so it says
	// both (FXRMBFINALR4).
	if !strings.HasSuffix(rememberDatabaseOpen, "while that's on, or while a desk that started with it on still runs. "+
		"Restart it in Setup, or fire it and hire it again if Setup has no Restart for it.") {
		t.Errorf("the window's words don't say what to do with the desk: %q", rememberDatabaseOpen)
	}
	r := newRememberRig(t)
	r.remember("30")
	r.fresh()
	if in, _, _ := r.letIn(nil); !in {
		t.Fatal("with no desk that can reach the databases, the remembered login wasn't let in")
	}
	deskOpenedTheDatabases(t, "db0000000001")
	r.d.mu.Lock()
	optIn := r.d.config.LocalDatabaseAsksPassword
	r.d.mu.Unlock()
	if optIn || restartToApplyKnown(optIn, nil, 0)["db0000000001"] == "" {
		t.Fatalf("the rig: the opt-in on %v, Setup's tag %q", optIn, restartToApplyKnown(optIn, nil, 0)["db0000000001"])
	}
	r.fresh()
	in, _, said := r.letIn(nil)
	if shown := r.shown(said); in || shown["rememberable"] != false || shown["rememberSaid"] != rememberDatabaseOpen {
		t.Errorf("a desk started with the databases open runs: let in %v, the window shows %v", in, rememberKeysOf(shown))
	}
	writes, _ := r.store.counts()
	if w := r.answer(said, "allow&remember=30"); w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), rememberDatabaseOpen) {
		t.Errorf("a desk started with the databases open runs: Remember answered %d %s", w.Code, w.Body)
	}
	if again, _ := r.store.counts(); again != writes {
		t.Errorf("a desk started with the databases open runs: %d writes", again-writes)
	}
	deskChecksForgotten("db0000000001") // its stop
	r.fresh()
	if in, _, said := r.letIn(nil); !in {
		t.Errorf("the desk stopped: still a click %v", rememberKeysOf(r.shown(said)))
	}
}

// The same desk's start opening the databases after the ask was read with none: the match looks again under d.mu,
// and so does the Allow with Remember the window offered before (RTRMBFINAL B1).
func TestOnAMacADeskThatOpensTheDatabaseAfterTheAskGivesAClick(t *testing.T) {
	turnOn(t, &rememberMindsTheDatabase)
	r := newRememberRig(t)
	r.remember("30")
	r.fresh()
	ask, why := r.d.asks.addRead(askGM, r.facts.folder, askAsker{tried: true, sandbox: sandboxOutside}, r.d.withDatabaseOpen(r.facts),
		claimsOf(claimsQuery(r.facts)))
	if ask == nil || ask.whyNot != "" {
		t.Fatalf("the ask, read with no desk that can reach the databases: %v %q", ask, why)
	}
	deskOpenedTheDatabases(t, "db0000000002")
	if r.d.letInRemembered(ask) || ask.answer != "" {
		t.Errorf("a desk's start opened the databases after the ask: let in, answered %q", ask.answer)
	}
	writes, _ := r.store.counts()
	if key, status, why := r.d.allowAndRemember(ask, 30); key != "" || status != http.StatusConflict || why != rememberDatabaseOpen {
		t.Errorf("Allow with Remember after a desk's start opened the databases: %q %d %q", key, status, why)
	}
	if again, _ := r.store.counts(); again != writes {
		t.Errorf("Allow with Remember after a desk's start opened the databases: %d writes", again-writes)
	}
}

// carriedDesk is a desk in its sandbox left running from before the core's start, its process started at paneStarted
// (microseconds since 1970, 0 for a row that doesn't say), its row from before 1.26.6 (no StartDatabase): the
// registry's row alone, which checked.desks never holds.
func carriedDesk(t *testing.T, paneStarted int64) {
	t.Helper()
	carriedDeskSaying(t, "db0000000003", paneStarted, "", "", "")
}

// carriedDeskSaying is carriedDesk for desk id, named name ("" for Ada), whose row says database of its last start
// (Hire.StartDatabase), on socket (a tmux of Smolcorp's own lets Setup restart it).
func carriedDeskSaying(t *testing.T, id string, paneStarted int64, database, name, socket string) {
	t.Helper()
	file := readRegistry(registryPath(), true)
	file.hires = slices.DeleteFunc(file.hires, func(h Hire) bool { return h.ID == id })
	row := Hire{ID: id, Name: cmp.Or(name, "Ada"), Role: "builder", Folder: keptPath(homeDir), State: "working",
		Sandboxed: true, TmuxPaneStarted: paneStarted, StartDatabase: database, TmuxSocket: socket}
	file.hires = append(file.hires, row)
	if err := file.save(registryPath()); err != nil {
		t.Fatal(err)
	}
}

// A desk that started while the opt-in was on, left running across a restart: the restart's core never checked its
// start, so when the opt-in went off is kept in config.json's sealed part, and a desk whose process started before
// it (or that doesn't say when) counts as one that can reach the databases until the reaper's look finds it stopped or
// it starts again (RTRMBFINAL B1).
func TestOnAMacADeskCarriedAcrossARestartWithTheDatabaseOpenGivesAClick(t *testing.T) {
	turnOn(t, &rememberMindsTheDatabase)
	stopped := false
	saved := rememberDeskStopped
	rememberDeskStopped = func(Hire) bool { return stopped }
	t.Cleanup(func() { rememberDeskStopped = saved })
	r := newRememberRig(t)
	r.remember("30")
	r.d.mu.Lock()
	r.d.config.LocalDatabaseAsksPassword = true
	r.d.config.save()
	r.d.mu.Unlock()
	carriedDesk(t, time.Now().UnixMicro()) // started with the opt-in on
	before := time.Now().UnixMicro()
	if status, why := r.d.setDatabaseOptIn("0"); status != http.StatusNoContent {
		t.Fatalf("the opt-in off: %d %s", status, why)
	}
	r.d.mu.Lock()
	offAt, part := r.d.config.DatabaseOptInOffAt, configSecurityPart(r.d.config)
	r.d.mu.Unlock()
	if offAt < before || !bytes.Contains(part, []byte(`"databaseOptInOffAt":`)) {
		t.Fatalf("when the opt-in went off isn't kept, sealed: %d (asked at %d), %s", offAt, before, part)
	}

	r.restart()
	r.d.mu.Lock()
	kept := r.d.config.DatabaseOptInOffAt
	r.d.mu.Unlock()
	if kept != offAt {
		t.Errorf("after a restart the opt-in went off at %d, want %d", kept, offAt)
	}
	login := func() (bool, any) {
		r.fresh()
		in, _, said := r.letIn(nil)
		return in, r.shown(said)["rememberSaid"]
	}
	// The carried desk isn't on a tmux of Smolcorp's own, so Setup can't restart it: the window says to fire it and hire
	// it again, as Setup does (FXRMBFINALR4).
	if in, words := login(); in || words != rememberDatabaseFire {
		t.Errorf("a desk carried across the restart runs: let in %v, the window says %v", in, words)
	}
	carriedDesk(t, 0)
	if in, words := login(); in || words != rememberDatabaseFire {
		t.Errorf("a carried desk whose row doesn't say when it started: let in %v, the window says %v", in, words)
	}
	stopped = true
	if in, _ := login(); !in {
		t.Error("the carried desk known stopped by the reaper's look: still a click")
	}
	stopped = false
	carriedDesk(t, offAt+databaseOffSlack.Microseconds()+1)
	if in, _ := login(); !in {
		t.Error("the carried desk started again since the opt-in went off: still a click")
	}
	// Its process started 5 minutes after the off, within databaseOffSlack: its start may have read the opt-in on
	// (RTRMBFINALR1 O6, MB1g).
	carriedDesk(t, offAt+(5*time.Minute).Microseconds())
	if in, words := login(); in || words != rememberDatabaseFire {
		t.Errorf("a carried desk started within the slack after the off: let in %v, the window says %v", in, words)
	}
	// A registry that couldn't be read: its desks can't be told, so they count (MB1j).
	carriedDesk(t, offAt+databaseOffSlack.Microseconds()+1)
	heldRegistries.Lock()
	heldRegistries.broken[registryPath()] = true
	heldRegistries.Unlock()
	in, words := login()
	heldRegistries.Lock()
	delete(heldRegistries.broken, registryPath())
	heldRegistries.Unlock()
	if in || words != rememberDatabaseOpen { // its desks can't be told, so the window says both
		t.Errorf("a broken registry: let in %v, the window says %v", in, words)
	}
	// The opt-in going off between the look at the rows and d.mu: the look went by the earlier off, so the rule
	// counts it as open (MB1c), as a look now would count the desk.
	r.d.mu.Lock()
	r.d.config.LocalDatabaseAsksPassword = true
	r.d.mu.Unlock()
	look := r.d.databaseLookNow()
	if status, why := r.d.setDatabaseOptIn("0"); status != http.StatusNoContent {
		t.Fatalf("the opt-in off again: %d %s", status, why)
	}
	r.d.mu.Lock()
	open := r.d.databaseOpenHeld(look)
	r.d.mu.Unlock()
	if look.rows || !open || !r.d.databaseLookNow().rows {
		t.Errorf("the opt-in went off after the look: counted at the look %v, open under d.mu %v", look.rows, open)
	}

	// A config.json that doesn't say when the opt-in went off (one from before it was kept): the core's start stands for
	// it, so a desk from before that start counts as one that may reach the databases.
	r.d.mu.Lock()
	r.d.config.DatabaseOptInOffAt = 0
	r.d.config.save()
	r.d.mu.Unlock()
	carriedDesk(t, time.Now().UnixMicro())
	r.restart()
	if in, words := login(); in || words != rememberDatabaseFire {
		t.Errorf("a carried desk, config.json not saying when the opt-in went off: let in %v, the window says %v", in, words)
	}
}

// A desk's row says whether its last start opened the databases (Hire.StartDatabase, written at each start), so a
// core started since knows it whenever that desk's process started: a row that says it did gets a click, both across a
// restart; a row from before 1.26.6 goes by its time (RTRMBFINALR1 N1). One that says it didn't is let in only while
// its start's process runs (TestOnAMacAStaleShutRowGivesAClickAndATag): with none recorded, it gets a click
// (RTRMBFINALR2 O2).
func TestOnAMacADesksRowSaysWhetherItsStartOpenedTheDatabase(t *testing.T) {
	turnOn(t, &rememberMindsTheDatabase)
	saved := rememberDeskStopped
	rememberDeskStopped = func(Hire) bool { return false }
	t.Cleanup(func() { rememberDeskStopped = saved })
	r := newRememberRig(t)
	r.remember("30")
	r.d.mu.Lock()
	r.d.config.LocalDatabaseAsksPassword = true
	r.d.config.save()
	r.d.mu.Unlock()
	if status, why := r.d.setDatabaseOptIn("0"); status != http.StatusNoContent {
		t.Fatalf("the opt-in off: %d %s", status, why)
	}
	r.d.mu.Lock()
	offAt := r.d.config.DatabaseOptInOffAt
	r.d.mu.Unlock()
	later := offAt + databaseOffSlack.Microseconds() + time.Minute.Microseconds() // past the slack: the time alone counts none
	for _, c := range []struct {
		name     string
		started  int64
		database string
		click    bool
	}{
		{"a row saying its start opened them, started after the off", later, startDatabaseOpen, true},
		{"a row saying its start didn't, with no process of its start recorded", offAt - 1, startDatabaseShut, true},
		{"a row with a word this version doesn't know", later, "later", true},
		{"a row from before 1.26.6, started before the off", offAt - 1, "", true},
		{"a row from before 1.26.6, started after the slack", later, "", false},
	} {
		carriedDesk(t, 0)
		carriedDeskSaying(t, "db0000000003", c.started, c.database, "", "")
		r.restart()
		r.fresh()
		in, _, said := r.letIn(nil)
		if in == c.click || c.click && r.shown(said)["rememberSaid"] != rememberDatabaseFire { // no tmux of Smolcorp's own
			t.Errorf("%s, across a restart: let in %v, the window shows %v", c.name, in, rememberKeysOf(r.shown(said)))
		}
	}
}
