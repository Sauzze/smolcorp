package desktop

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Design B's docs and release notes (SD1): what the owner reads about the keys, the records and the guard says what
// the code does, names what it can't stop, promises nothing about desks' memory, and never points at a later release.

// repoText is a file of the repository, its whitespace folded to single spaces, as a reader sees the words.
func repoText(t *testing.T, parts ...string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(append([]string{".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(strings.Fields(string(data)), " ")
}

// mustNotSay fails for each of words that text says.
func mustNotSay(t *testing.T, name, text string, words ...string) {
	t.Helper()
	for _, word := range words {
		if strings.Contains(text, word) {
			t.Errorf("%s still says %q", name, word)
		}
	}
}

func mustSay(t *testing.T, name, text string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("%s doesn't say %q", name, want)
		}
	}
}

// this1266Raw is 1.26.6's release text as the publish script reads it, line breaks kept: RELEASE-NOTES.md after its
// title line, up to the next release's "# Smolcorp " heading.
func this1266Raw(t *testing.T) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "RELEASE-NOTES.md"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	if len(lines) == 0 || !strings.HasPrefix(lines[0], "# Smolcorp 1.26.6") {
		t.Fatalf("RELEASE-NOTES.md doesn't start with 1.26.6's title: %q", lines[0])
	}
	for i, line := range lines[1:] {
		if strings.HasPrefix(line, "# Smolcorp ") {
			return strings.Join(lines[1:1+i], "\n")
		}
	}
	return strings.Join(lines[1:], "\n")
}

// windowsLinePassages is every line, and every paragraph or list item with its line breaks and runs of spaces folded,
// that names Windows (any case) with 127.0.0.1, ::1 or "holds its port": the publish script's check of the release
// text before it takes "REMOVED" for the Windows line. A passage ends at a blank line, a heading or a "-", "*" or "+"
// bullet, as there.
func windowsLinePassages(text string) []string {
	hit := func(s string) bool {
		s = strings.ToLower(s)
		return strings.Contains(s, "windows") &&
			(strings.Contains(s, "127.0.0.1") || strings.Contains(s, "::1") || strings.Contains(s, "holds its port"))
	}
	ends := regexp.MustCompile(`^\s*$|^#|^\s*[-*+]\s`)
	var found []string
	passage := ""
	flush := func() {
		if hit(passage) {
			found = append(found, strings.TrimSpace(passage))
		}
		passage = ""
	}
	for _, line := range strings.Split(text, "\n") {
		if hit(line) {
			found = append(found, line)
		}
		if ends.MatchString(line) {
			flush()
		}
		passage = strings.Join(strings.Fields(passage+" "+line), " ")
	}
	flush()
	return found
}

// The keys page says each thing the owner will notice, on each system, and its honest limits.
func TestTheKeysPageSaysWhatChangesAndWhatItCantStop(t *testing.T) {
	page := repoText(t, "docs", "keys-and-guard.md")
	mustSay(t, "docs/keys-and-guard.md", page,
		// What the headline holds off a Mac (RT126SD1 B2).
		"A hire can't loosen the guard while Smolcorp runs, and on a Mac not even while it's stopped",
		// Setup's key in memory, the keys still in files and what each opens (RT126SD1 B1), and the link's lifetime
		// per system (setupLinkLifetime).
		"Setup's key is in memory only", "and on a Mac, of each phone's", "A few keys are still in files",
		"`hook-key` (and on a Mac, `hook-header`)", "`selftest-key`: it reads Start here's checklist and opens nothing else",
		"so it opens what the phone opens", "five minutes from the Mac's menu", "one minute on Windows and Linux",
		setupLinkUsedFirst[:strings.Index(setupLinkUsedFirst, ".")+1],
		"while no General Manager is hired", "run `smolcorp gm login` again",
		"only while it holds the lock on Smolcorp's folder", "such as unpairing a phone",
		// Records: the reset, the locked keychain, a build of your own; off a Mac, nothing sealed.
		"**Reset**", "Unlock the keychain and restart Smolcorp", "ad hoc rebuild", "nothing is sealed",
		"readable by you alone",
		// The update: the General Manager's new token comes with its next hire (RT126SD1 S3).
		"Pair each phone again.**", "and the General Manager when you hire it again",
		// The guard, a broken guard file as a desk meets it (S1), and the messages quoted whole (S6).
		"2.1.314 or later", "can only add rules", "Anthropic's own installer", "a hard link",
		"the guard refuses every command a desk runs", "can't answer. No desk was started.\"",
		"Anthropic's installer, then try again.\"",
		// The start: which desks get the ticket, and what still runs for the others (B4); what can't be checked; the
		// app's own seal, on a Mac and for Claude Code desks (S2).
		"The General Manager and the Claude Code hires it manages, in tmux (Mac and Linux)",
		"starts on a tmux server of its own", "never your default one, and that server reads no start file", "so its start files run first",
		"a desk gets a one-time token from Smolcorp's launcher", "**Use this copy**",
		"Claude Code installed with npm, Codex, Gemini CLI, OpenCode and Grok",
		"(on a Mac), it starts no more Claude Code desks", ownFilesChanged+" No desk was started.\"",
		// The grants, and macOS's prompts.
		"Documents, Desktop, Downloads or iCloud Drive", "find devices on your Wi-Fi",
		// Memory: Smolcorp's alone, never the desks'.
		"The tray app doesn't.", "get no such protection",
		// The signing key: the self-test's line, worded as advice.
		signingKeyCheck().Title, "proves nothing", "`SMOLCORP_SIGN_IDENTITY`",
		"doesn't show for it unless the key it's signed with is on your Mac",
		// What it doesn't stop, the Mac's limits scoped to the Mac and the Windows tray app's open memory
		// (RT126SD1R2 N-B1), and the hook key's launcher on every system (nit).
		"A hire can still act as any desk it can reach",
		"On a Mac, it can't open Setup, read your phones' keys, change your guard, or forge a record.",
		"**On Windows, the tray app's memory.** Any program of yours can read it,",
		"Setup's key and the office window's included, and so open either. `smolcorp serve` refuses that.",
		"and connect as a desk's launcher", "OpenCode and Grok aren't checked at all",
		"while Smolcorp is stopped", "system's secret store",
		// On Windows, the serve port is any account's to take while Smolcorp is stopped (RTSERVE502WIN N2).
		"On Windows, any program on this computer, yours or another account's, can take the port",
		"the port Tailscale hands the deck on to (7711 for 7710) while Smolcorp is stopped, and Smolcorp then can't open it.",
		"from that desk's environment", "runs without the guard",
		// The rest of SANDBOX-PLAN §5: the hook key (5.10), a copy of the app (5.14), the kind of Claude Code (5.12).
		"**The hook key** stays readable in `hook-key`", "a copy of Smolcorp.app started while yours is closed",
		"the first Claude Code Smolcorp sees after the update",
		// On a Mac since 1.26.6, no desk's key is in an environment, what was readable before, and what macOS still
		// shows of other programs (DSGMKEYSENV §7.2).
		"**On a Mac, no desk's key is in any environment**",
		"Before 1.26.6, a hire in its sandbox, or any program of yours, could read every desk's keys",
		"**Other programs' environments, on a Mac.**",
		// Its own port, and who checks who holds it: the General Manager, a hire and a desk's hook (RT1266R2's
		// nit).
		"it listens on 127.0.0.1 and ::1 themselves, so no other program can listen on either beside it",
		"And when your General Manager, a hire or a desk's hook sends Smolcorp its key, it first checks that Smolcorp itself holds the other end")
	mustNotSay(t, "docs/keys-and-guard.md", page, "::1 by name", "And a `smolcorp` command sends a key to Smolcorp")
	// What the code doesn't back stays out (RT126SD1 B1–B3, nits).
	mustNotSay(t, "docs/keys-and-guard.md", page, "No file holds a key", "can't be loosened or switched off by a hire",
		"this line never shows for it", "doesn't yet", "starts no more hires", "or forge a record on a Mac",
		"programs nobody signs", "Windows, a program of yours can take the port",
		// A plain hire's tmux server is its own since SA-M10, and reads no start file (RT126DOCSP3R1 O1).
		"tmux's usual server", "which runs your `~/.tmux.conf`",
		// 1.26.5's line that a hire on your API key holds it in its environment on every system, and a draft's "can
		// read them too" for a Mac's hire in its sandbox: neither holds since 1.26.6.
		"holds that key in its own environment, on every system", "a hire in its sandbox can read them too",
		// Smolcorp holds its port on a Mac only: on Windows, in the scope "all", another program could still listen on
		// every interface at the port beside it (the Windows line came out of 1.26.6's notes).
		"On Windows, Smolcorp now holds its port", "On Windows, Smolcorp holds its port", "holds its port on 127.0.0.1 and ::1")
	if raw, err := os.ReadFile(filepath.Join("..", "docs", "keys-and-guard.md")); err != nil {
		t.Fatal(err)
	} else {
		for _, passage := range windowsLinePassages(string(raw)) {
			t.Errorf("docs/keys-and-guard.md names Windows with Smolcorp's own addresses or its port: %q", passage)
		}
	}
	for _, link := range []string{"README.md", filepath.Join("docs", "setup.md")} {
		if !strings.Contains(repoText(t, strings.Split(link, string(filepath.Separator))...), "keys-and-guard.md") {
			t.Errorf("%s doesn't link the keys page", link)
		}
	}
}

// A 502 from `tailscale serve` is explained where the owner looks: Setup and the docs each name its three causes and
// their fixes, on the Mac and on Linux (RT126SN1U N1, RT126OLDSERVE1 nit 9), and its two on Windows: the serve port
// not opened, and a peer that isn't the Tailscale service (RTDOCSWINSERVE N2). Setup's socket lines are the Mac's and
// Linux's alone.
func TestA502IsExplainedInSetupAndTheDocs(t *testing.T) {
	setup := repoText(t, "Resources", "web", "setup.html")
	start := strings.Index(setup, `id="serve-502"`)
	if start < 0 {
		t.Fatal("setup has no 502 line")
	}
	block := setup[start : start+strings.Index(setup[start:], "</div>")]
	mustSay(t, "setup's 502 line", block, "502 Bad Gateway",
		`one of <span class="serve-here serve-socket">three</span><span class="serve-here serve-windows" hidden>two</span> things`,
		`class="serve-here serve-socket">Smolcorp couldn't open its private socket`, "Quit Smolcorp and open it again",
		`class="serve-here serve-mac" hidden>Tailscale is the Mac App Store version`, "Install it from tailscale.com",
		`class="serve-here serve-linux" hidden>Smolcorp refused who connected`, "<code>hidepid</code>", "as root",
		`class="serve-here serve-socket">Tailscale can't reach the socket`, "<code>ProtectHome=</code>",
		"this computer's Tailscale address",
		`class="serve-here serve-windows" hidden>Smolcorp couldn't open the port after its own (7711 for 7710)`,
		"another program may hold it. Quit that program, then quit Smolcorp",
		`class="serve-here serve-windows" hidden>Smolcorp refused who connected: not the Tailscale service`,
		"a tailscaled you started yourself, or a service that restarted just as it connected")
	// Every cause is one system's or another's: none is left to show on all three.
	if strings.Count(block, "<li>") != 0 {
		t.Error("a 502 cause shows on every system")
	}
	// The line never says "one of  things": as served, before Setup's first status answer (or if it fails), the
	// socket's count and causes show, as before Windows had its own; once drawn, each system shows one count, the
	// number of its own causes (RTSERVE502WIN N3). shows is drawHttps' rule (TestTheServeLinesAreEachSystemsOwn).
	shows := func(class, hidden, system string) bool {
		has := func(name string) bool { return strings.Contains(" "+class+" ", " "+name+" ") }
		if system == "" || !has("serve-here") {
			return hidden == ""
		}
		return !(has("serve-mac") && system != "mac" || has("serve-linux") && system != "linux" ||
			has("serve-windows") && system != "windows" || has("serve-socket") && system == "windows")
	}
	counts := regexp.MustCompile(`<span class="([^"]*)"( hidden)?>([a-z]*)</span>`).FindAllStringSubmatch(
		between(t, block, "It's one of ", " things:"), -1)
	causes := regexp.MustCompile(`<li(?: class="([^"]*)")?( hidden)?>`).FindAllStringSubmatch(block, -1)
	for _, system := range []string{"", "mac", "linux", "windows"} {
		var said []string
		for _, count := range counts {
			if shows(count[1], count[2], system) {
				said = append(said, count[3])
			}
		}
		listed := 0
		for _, cause := range causes {
			if shows(cause[1], cause[2], system) {
				listed++
			}
		}
		if len(said) != 1 || said[0] == "" || listed == 0 ||
			system != "" && said[0] != map[int]string{2: "two", 3: "three"}[listed] {
			t.Errorf("setup's 502 line on %q (empty: as served) says one of %q things over %d causes", system, said, listed)
		}
	}
	// Hidden off Mac and Linux with the rest of the section, and each system's line on its own system only.
	if !strings.HasPrefix(setup[strings.LastIndex(setup[:start], "<"):], `<div class="hint serve-here" id="serve-502">`) {
		t.Error("the 502 line isn't one of the section's serve-here lines")
	}
	if strings.Count(setup, "--operator") != 1 {
		t.Error("the operator setting is said more than once")
	}

	phone := repoText(t, "docs", "phone.md")
	mustSay(t, "docs/phone.md", phone, "## HTTPS through tailscale serve Over HTTPS,",
		"### If the phone shows 502 Bad Gateway", "Quit Smolcorp and open it again", "Mac App Store",
		"doesn't run as root", "`hidepid`", "`ProtectHome=`", "Each of these fails closed",
		"`sudo tailscale serve --bg --https=443 unix:<Smolcorp's folder>/serve.sock`", "but only as an option",
		"turn it on again, once",
		"On Windows, it's the port after Smolcorp's (7711 for 7710) that it couldn't open",
		"because another program holds it. That program gets what the phone sends meanwhile.",
		"Each of these fails closed: the phone gets nothing, and nothing gets in to Smolcorp.",
		"wasn't the Tailscale service, as Windows names it",
		"a tailscaled you started yourself", "Windows has no socket, so on Windows it's one of the first two",
		"Notifications can't be turned on through it yet")
	mustNotSay(t, "docs/phone.md", phone, "nothing else gets in")
	// On Linux, the sudo line comes first and the operator setting only after it, as Setup says them (OLD-SERVE1F).
	if strings.Index(phone, "--operator") < strings.Index(phone, "sudo tailscale serve --bg") {
		t.Error("docs/phone.md says the operator setting before the sudo line")
	}
	mustSay(t, "docs/troubleshooting.md", repoText(t, "docs", "troubleshooting.md"),
		"502 Bad Gateway", "(phone.md#if-the-phone-shows-502-bad-gateway)")
	mustSay(t, "RELEASE-NOTES.md", repoText(t, "RELEASE-NOTES.md"), "If your phone shows 502 Bad Gateway")
}

// On Windows, docs/phone.md says the line setup shows, made here from the code rather than written out, so it can't
// drift from serveTarget or servePort again; and it says the honest limit peerowner.go asks for wherever the hand-on
// is explained (RTDOCSWINSERVE N3).
func TestThePhoneDocsSayWindowsServeLineAsSetupShowsIt(t *testing.T) {
	savedMac, savedLinux, savedWindows, savedPort := macTailscale, linuxTailscale, windowsTailscale, Port
	t.Cleanup(func() {
		macTailscale, linuxTailscale, windowsTailscale, Port = savedMac, savedLinux, savedWindows, savedPort
	})
	macTailscale, linuxTailscale, windowsTailscale, Port = false, false, true, 7710
	mustSay(t, "docs/phone.md", repoText(t, "docs", "phone.md"),
		"`"+terminalLine(serveOnArgs())+"` for Smolcorp on 7710", "but one running as administrator could")
}

// The release notes cover design B on every system, say Smolcorp's memory is covered and the desks' isn't, and the
// owner's one release leaves no "1.27" anywhere the owner reads.
func TestTheReleaseNotesCoverTheKeysOnEverySystem(t *testing.T) {
	notes := repoText(t, "RELEASE-NOTES.md")
	this := notes[:strings.Index(notes, "# Smolcorp 1.25.0")]
	mustSay(t, "1.26's release notes", this,
		"## Smolcorp's keys stay out of your agents' reach", "Pair your phones again, once",
		"one minute on Windows and Linux", "**Records nobody else can write (Mac).**", "2.1.314 or later",
		"**Use this copy**", "iCloud Drive", "`smolcorp gm login`", "but the tray app doesn't.",
		// The headline's "can't read" holds on a Mac, on Linux, and on Windows under `smolcorp serve` only
		// (RT126SD1R2 N-B1).
		"they can't loosen Smolcorp's guard while it runs, and on a Mac or Linux they can't read Setup's key",
		"On Windows, only `smolcorp serve` keeps them out of that memory",
		"the tray app leaves its own readable by every program of yours, Setup's key included",
		"Windows and Linux can seal less",
		"**Setup's key stays in memory.**", "the check-only `selftest-key`", "in tmux on a Mac or Linux",
		"Other hires in tmux start on a tmux server of their own, which reads no `~/.tmux.conf` either", "OpenCode and Grok", "with no General Manager hired",
		"get no such protection", "**On Windows and Linux, less can be sealed.**", "Start here says so",
		"Claude Code installed with npm", "(docs/keys-and-guard.md)", "(docs/RELEASING.md)")
	mustNotSay(t, "1.26's release notes", this, "No key in a file", "can't read Smolcorp's keys", "doesn't yet",
		"hires and the General Manager get new keys", "From 1.26 they can't read Setup's key",
		"can't read Setup's key or loosen", "aren't signed, so they can't be checked",
		// As on the keys page (RT126DOCSP3R1 O1).
		"still run your `~/.tmux.conf`")
	// 1.26.6's own section: what was readable before it on a Mac, and the one thing the owner must do. A
	// repository's own proxy isn't in it: that line comes with its fix.
	from, to := strings.Index(notes, "# Smolcorp 1.26.6"), strings.Index(notes, "# Smolcorp 1.26.5")
	if from < 0 || to < from {
		t.Fatalf("RELEASE-NOTES.md has no 1.26.6 section above 1.26.5's (at %d and %d)", from, to)
	}
	this1266 := notes[from:to]
	mustSay(t, "1.26.6's release notes", this1266,
		"**If you ever hired on your API key on a Mac, replace that key.**",
		"Fixed in 1.26.6: before this, on a Mac, a hire in its sandbox, or any program of yours, could read the keys",
		// Setup's mark, as Setup shows it: fire and hire again, as Setup has no Restart for a desk on the API key
		// (RT1266R2 O-C1).
		`with "`+cutOverKeyWords+`"`,
		// The port: the Mac's exact addresses, said for a Mac, and who checks who holds it: the General Manager, a hire
		// and a desk's hook (RT1266R2 N1 and its nit).
		"**On Windows and Linux, a desk's keys stay where they were.**",
		"Smolcorp now holds its own port on a Mac: it also listens on 127.0.0.1 and ::1 themselves, so no other program can listen on either beside it",
		"And when your General Manager, a hire or a desk's hook sends Smolcorp its key, it first checks that Smolcorp itself holds the other end")
	mustNotSay(t, "1.26.6's release notes", this1266, "A repository's own proxy", "then restart this hire",
		"so that no other program can listen there beside it", "**On Windows and Linux, nothing changes.**", "::1 by name",
		"And a `smolcorp` command sends a key to Smolcorp",
		// The Windows line came out: on Windows, in the scope "all", another program could still listen on every
		// interface at Smolcorp's port beside it (TestOnWindowsScopeAllShutsOutAProgramThatReusesTheAddress failed on
		// the Windows CI), so nothing here says Smolcorp holds its port there.
		"On Windows, Smolcorp now holds its port", "holds its port on 127.0.0.1 and ::1")
	// Nor in other words: as the publish script's check reads the release text, no line, and no paragraph or list item
	// with its line breaks folded, names Windows with 127.0.0.1, ::1 or "holds its port".
	for _, passage := range windowsLinePassages(this1266Raw(t)) {
		t.Errorf("1.26.6's release notes name Windows with Smolcorp's own addresses or its port: %q", passage)
	}
	// Nothing promises the desks' memory: each line that says memory is protected names Smolcorp, never a desk.
	for _, sentence := range regexp.MustCompile(`[^.]*memory[^.]*\.`).FindAllString(this, -1) {
		if regexp.MustCompile(`(?i)(desk|agent|hire)s?'? (own )?memory (is|are) (protected|safe|covered)`).MatchString(sentence) {
			t.Errorf("the release notes promise a desk's memory: %q", sentence)
		}
	}
	for _, name := range []string{"RELEASE-NOTES.md", "README.md", filepath.Join("Resources", "web", "setup.html")} {
		if strings.Contains(repoText(t, strings.Split(name, string(filepath.Separator))...), "1.27") {
			t.Errorf("%s names a release after 1.26", name)
		}
	}
	docs, _ := filepath.Glob(filepath.Join("..", "docs", "*.md"))
	for _, doc := range docs {
		if data, _ := os.ReadFile(doc); strings.Contains(string(data), "1.27") {
			t.Errorf("%s names a release after 1.26", doc)
		}
	}
}

// Every link into a page's heading that SD1 added lands on a heading that's there, as GitHub makes its anchors.
func TestTheKeysDocsLinksLand(t *testing.T) {
	anchors := func(doc string) map[string]bool {
		data, err := os.ReadFile(filepath.Join("..", "docs", doc))
		if err != nil {
			t.Fatal(err)
		}
		found := map[string]bool{}
		for _, line := range strings.Split(string(data), "\n") {
			if heading, ok := strings.CutPrefix(strings.TrimLeft(line, "#"), " "); ok && strings.HasPrefix(line, "#") {
				slug := strings.ToLower(heading)
				slug = regexp.MustCompile(`[^a-z0-9 _-]`).ReplaceAllString(slug, "")
				found[strings.ReplaceAll(slug, " ", "-")] = true
			}
		}
		return found
	}
	for _, link := range []struct{ doc, anchor string }{
		{"phone.md", "https-through-tailscale-serve"},
		{"phone.md", "if-the-phone-shows-502-bad-gateway"},
		{"keys-and-guard.md", "what-this-doesnt-stop"},
		{"keys-and-guard.md", "if-you-build-smolcorp-yourself-your-signing-key"},
		{"team.md", "the-fence-and-who-gets-it"},
		// IMG6's links between the office's and the phone's images.
		{"office.md", "images-mac"},
		{"phone.md", "photos-from-the-phone-mac-over-tailscale"},
	} {
		if !anchors(link.doc)[link.anchor] {
			t.Errorf("docs/%s has no heading for #%s", link.doc, link.anchor)
		}
	}
}

// Off a Mac, Start here ends with what another program of yours can still do (the owner's Q7: "with Setup saying
// so"): worth knowing, nothing to press, and never in the way of being ready.
func TestStartHereSaysWhatAnotherProgramCanStillDo(t *testing.T) {
	c := limitsCheck()
	if c.ID != "limits" || c.Status != checkInfo || c.Fix != "" || c.Label != "" {
		t.Errorf("the limits line: %+v", c)
	}
	mustSay(t, "the limits line", c.Detail, "While Smolcorp is stopped", "add a phone", "loosen the guard",
		"at its next start", "secret store", "environment", "Keys, records and the guard")
	if !ready([]check{c}) {
		t.Error("the limits line stands in the way of being ready")
	}
}

// At a hire's worktree or folder that was moved or replaced since its hire (by a General Manager or anyone), Smolcorp
// runs no git and opens no window or T3 Code, and the plant listing holds the whole place for you rather than list
// what's there through it, and Remove never acts through it (claudePlaceLook, removeHeldClaudePlant; RT126SWEEP4 part
// 3's B2: FXCOREWORKTREES126's listing decision reversed for a moved place): the release notes and the team's guide
// say both, and no longer that what the hire left there is listed.
func TestTheDocsSayAMovedPlaceIsHeldWhole(t *testing.T) {
	for _, doc := range [][]string{{"RELEASE-NOTES.md"}, {"docs", "team.md"}} {
		text := repoText(t, doc...)
		mustSay(t, doc[len(doc)-1], text,
			"Wherever a hire's worktree or folder no longer leads where it did at its hire, Smolcorp doesn't run git there, or open a window or T3 Code there",
			"Nothing there is listed through it or removed: Smolcorp holds the whole place for you instead, and your own Claude Code doesn't start in or around it until you've checked it yourself.")
		mustNotSay(t, doc[len(doc)-1], text, "or read its files", "no reading there", "It still lists what the hire left there")
	}
}
