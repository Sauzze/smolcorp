package guard

import (
	"strings"
	"testing"
)

// FXGUARDTEXT: the text of smolcorp gm send and gm brief is data, as git's -m is (gmText). A desk and the GM write
// their mail in natural French or with curly quotes; before, any of ’ « » — … and the no-break spaces in --text was
// refused as not written plainly, even in quotes, and a text over 4 KiB with a comma as a path in a git folder.

// mailTexts are texts as the desks and the GM write them: French typography, U+00A0 and U+202F, English curly quotes.
var mailTexts = []string{
	"C’est fait : le brouillon est prêt.",
	"« Tu valides ? » — oui, c’est bon…",
	"Réponse : ok !",
	"“Done,” she said — it’s ‘fine’.",
}

// mailGroups are a hire's groups and the GM's, with the gates on (the merge group reads paths in a git folder).
func mailGroups() map[string][]Group {
	return map[string][]Group{"a hire": WithGates(DefaultGroups()), "the GM": WithGates(ForGM(DefaultGroups()))}
}

func TestTheTextOfGMMailTakesTypography(t *testing.T) {
	readings(t, func(t *testing.T) {
		for who, groups := range mailGroups() {
			for _, text := range mailTexts {
				sends := []string{
					`smolcorp gm send gm --text "` + text + `"`,
					`smolcorp gm send --text '` + text + `' gm`,
					`smolcorp gm send ada --id x1 --json --text "` + text + `"`,
					`smolcorp-cli gm send gm -text "` + text + `"`,
				}
				briefs := []string{`smolcorp gm brief ada --text "` + text + `"`, `smolcorp gm brief ada --json --text '` + text + `'`}
				// --text="…" as one word: PowerShell's reading also takes the quoted stretch as a word of its own
				// (psPieces), as it does git's --message="…", so the Windows reading refuses both.
				equals := []string{`smolcorp gm send ada --text="` + text + `" --id x1`, `smolcorp gm brief ada --text='` + text + `'`}
				if onWindows {
					for _, line := range append(equals, `git commit --message="`+text+`"`) {
						// A hire's gm brief may meet its own rule first: refused either way.
						if r := Check(line, groups); r == nil || r.Rule != notPlainRule && !(who == "a hire" && r.Group == "local") {
							t.Errorf("%s: %q: %v", who, line, r)
						}
					}
				} else {
					sends, briefs = append(sends, equals[0]), append(briefs, equals[1])
				}
				for _, line := range sends {
					if r := Check(line, groups); r != nil {
						t.Errorf("%s: refused %q: %v", who, line, r)
					}
				}
				for _, line := range briefs {
					r := Check(line, groups)
					switch {
					case who == "the GM" && r != nil:
						t.Errorf("%s: refused %q: %v", who, line, r)
					case who == "a hire" && (r == nil || r.Rule == notPlainRule || r.Group != "local"):
						// gm brief is the GM's: a hire's is refused by its own rule, never as not written plainly.
						t.Errorf("%s: %q: %v, want the local group's gm brief rule", who, line, r)
					}
				}
			}
		}
	})
}

// A text over 4 KiB with a comma was read as a pattern by its letters alone, which could fill in .git: data is skipped
// by the merge group's git folder rule, as git's -m is. The same words as --file's path still are not.
func TestALongGMMailTextIsNoPathInAGitFolder(t *testing.T) {
	long := strings.Repeat("Oui, la branche git est « prête ». D’accord… ", 100)
	if len(long) <= 4096 {
		t.Fatalf("the text is %d bytes", len(long))
	}
	for who, groups := range mailGroups() {
		for _, line := range []string{`smolcorp gm send gm --text "` + long + `"`, `smolcorp gm send --text="` + long + `" gm`} {
			if r := Check(line, groups); r != nil {
				t.Errorf("%s: refused the long text: %v", who, r.Rule)
			}
		}
		// The same words in ASCII, not as data (a second word for the recipient), meet the git folder rule.
		ascii := strings.Repeat("Oui, la branche git est prete. D'accord. ", 100)
		if r := Check(`smolcorp gm send gm "`+ascii+`" --text ok`, groups); r == nil || r.Group != MergeGroup {
			t.Errorf("%s: the long text not as data: %v", who, r)
		}
		plain := strings.Repeat("Yes, it is ready. ", 300)
		if r := Check(`smolcorp gm send gm --file "`+plain+`"`, groups); r == nil || r.Group != MergeGroup {
			t.Errorf("%s: the long words as --file's path: %v", who, r)
		}
		if r := Check(`git commit -m "`+long+`"`, groups); r != nil {
			t.Errorf("%s: git's -m: %v", who, r.Rule)
		}
	}
}

// Decision (FXGUARDTEXT): a git folder's path in the text is text, as in git's -m: the app never opens it. The files
// the guard keeps whatever reads them (the setup key, the guard file, Claude Code's settings) stay refused there.
func TestAGitFolderInGMMailTextIsTextAsInGitsMessage(t *testing.T) {
	for who, groups := range mailGroups() {
		for _, text := range []string{"Voilà : .git/config est à jour…", ".git/hooks/pre-commit"} {
			mail, commit := Check(`smolcorp gm send gm --text "`+text+`"`, groups), Check(`git commit -m "`+text+`"`, groups)
			if mail != nil || commit != nil {
				t.Errorf("%s: %q: mail %v, git -m %v", who, text, mail, commit)
			}
		}
	}
}

// RTGUARDTEXT N1: an assignment before smolcorp may make the plain name another program (PATH=./bin smolcorp runs
// ./bin/smolcorp, as ./smolcorp is refused), so the text is data after none but Smolcorp's own SMOLCORP_ settings, for
// both rules that read data: the plain check and the merge group's git folder rule.
func TestGMTextAfterAnAssignmentIsDataOnlyAfterSmolcorpsSettings(t *testing.T) {
	readings(t, func(t *testing.T) {
		for who, groups := range mailGroups() {
			for _, line := range []string{
				`SMOLCORP_PORT=7720 smolcorp gm send gm --text "C’est"`,
				`SMOLCORP_PORT=7720 SMOLCORP_TEST_SUPPORT_DIR=support smolcorp gm send --text "C’est" gm`,
				`SMOLCORP_PORT=7720 smolcorp gm send gm --text .git/hooks/pre-commit`,
			} {
				if r := Check(line, groups); r != nil {
					t.Errorf("%s: refused %q: %v", who, line, r)
				}
			}
			for _, line := range []string{
				`PATH=./bin smolcorp gm send gm --text "C’est"`,
				`X=1 smolcorp gm send gm --text "C’est"`,
				`SMOLCORP_PORT=7720 PATH=./bin smolcorp gm send gm --text "C’est"`,
				`PATH=./bin SMOLCORP_PORT=7720 smolcorp gm send gm --text "C’est"`,
				// SMOLCORP_ exactly, case and all (RTGUARDTEXT N5's N1d).
				`smolcorp_port=7720 smolcorp gm send gm --text "C’est"`,
				`./smolcorp gm send gm --text "C’est"`,
			} {
				if r := Check(line, groups); r == nil || r.Rule != notPlainRule {
					t.Errorf("%s: %q: %v, want refused as not written plainly", who, line, r)
				}
			}
			for _, line := range []string{
				`PATH=./bin smolcorp gm send gm --text .git/hooks/pre-commit`,
				`X=1 smolcorp gm send gm --text .git/hooks/pre-commit`,
				// Another assignment before a SMOLCORP_ one still counts: the last doesn't decide alone, in the merge
				// group's rule as in the plain check (RTGUARDTEXT N5's N1f).
				`X=1 SMOLCORP_PORT=7720 smolcorp gm send gm --text .git/hooks/pre-commit`,
				`PATH=./bin SMOLCORP_PORT=7720 smolcorp gm send gm --text .git/hooks/pre-commit`,
				`./smolcorp gm send gm --text .git/hooks/pre-commit`,
			} {
				if r := Check(line, groups); r == nil || r.Group != MergeGroup {
					t.Errorf("%s: %q: %v, want the merge group's git folder rule", who, line, r)
				}
			}
		}
	})
}

// RTGUARDTEXT N4, a known limit: the guard judges smolcorp by its name as written (gmText). A PATH set earlier on the
// line or in an earlier call, a folder on PATH the desk can write, and cmd's lookup in the current folder before PATH
// can each make it another program, and the text stays data. That program is the desk's own, written beforehand, and
// runs out of the guard's sight anyway: it could reach any path itself. git's -m is the same. These rows pin the
// lines as passing, so a change is seen: if the guard comes to refuse them, update gmText's comment and this row.
func TestGMTextAfterAnEarlierPATHIsAKnownLimit(t *testing.T) {
	readings(t, func(t *testing.T) {
		for who, groups := range mailGroups() {
			for _, line := range []string{
				`PATH=./bin; smolcorp gm send gm --text .git/hooks/pre-commit`,
				`$env:PATH='./bin'; smolcorp gm send gm --text .git/hooks/pre-commit`,
			} {
				if r := Check(line, groups); r != nil {
					t.Errorf("%s: refused %q: %v (a known limit pinned as passing; see gmText's comment)", who, line, r)
				}
			}
		}
	})
}

// RTGUARDTEXT B1: PowerShell passes an unquoted comma list to a program as words of their own, so
//
//	--text '','--file','P'
//
// runs as --text "" --file P. (A block, as gofmt turns two straight quotes into a curly one in a doc comment's text.)
// The guard reads each item alone as the text (psPieces) and lets the line through; gm brief and gm send refuse --text
// with --file whatever their values (internal/gm's TestDeskUsageErrors and TestMailUsageErrors), so P is never read. A
// hire's gm brief meets its own rule first. These rows pin what the guard does, so a change to it is seen.
func TestAPowerShellArrayInGMTextIsLeftToGM(t *testing.T) {
	readings(t, func(t *testing.T) {
		for who, groups := range mailGroups() {
			for _, line := range []string{
				`smolcorp gm brief ada --text '','--file','réponse’gm.md'`,
				`smolcorp gm brief ada --text '','--file','.git/hooks/pre-commit'`,
				`smolcorp gm send gm --text '','--file','réponse’gm.md'`,
			} {
				r := Check(line, groups)
				switch {
				case who == "a hire" && strings.Contains(line, " brief ") && (r == nil || r.Group != "local"):
					t.Errorf("%s: %q: %v, want the local group's gm brief rule", who, line, r)
				case (who == "the GM" || !strings.Contains(line, " brief ")) && r != nil:
					t.Errorf("%s: refused %q: %v", who, line, r)
				}
			}
		}
	})
}

// Every other word of the line stays checked as before, and the text alone is data only when the line is exactly
// one gm send or gm brief reads as written. Stand-ins only: nothing here runs.
func TestGMMailTextLetsNothingElseThrough(t *testing.T) {
	notPlain := []string{
		// The same characters outside the --text value.
		`smolcorp gm send "C’est" --text ok`,
		`smolcorp gm send « gm » --text ok`,
		`smolcorp gm send gm --id "x’1" --text ok`,
		`smolcorp gm send gm --file "réponse’gm.md"`,
		`smolcorp gm send gm --file "~/Notes/réponse — gm.md"`,
		`smolcorp gm brief "ada’" --text ok`,
		`smolcorp gm brief ada --file "brief…md"`,
		`smolcorp gm send gm --text ok "C’est"`,
		`smolcorp gm send gm --text C’est`,
		// The text before the recipient: the word after --text is its value, as Go's flag reads it.
		`smolcorp gm send --text gm "C’est"`,
		`smolcorp gm send --file --text "C’est"`,
		`smolcorp gm send gm --id --text "C’est"`,
		`smolcorp gm brief --text "C’est" ada`,
		`smolcorp gm brief --json --text "C’est"`,
		// --text given twice, or with --file, or a flag gm doesn't take.
		`smolcorp gm send gm --text "C’est" --text ok`,
		`smolcorp gm send gm --text ok --text "C’est"`,
		`smolcorp gm send gm --text="C’est" --text=ok`,
		`smolcorp gm send gm --text "C’est" --file reponse.md`,
		`smolcorp gm send gm --to ada --text "C’est"`,
		`smolcorp gm send gm --Text "C’est"`,
		`smolcorp gm send gm ---text "C’est"`,
		`smolcorp gm send gm --json=1 --text "C’est"`,
		`smolcorp gm send gm --text "C’est" --`,
		`smolcorp gm send -- gm --text "C’est"`,
		`smolcorp gm brief ada --id x1 --text "C’est"`,
		`smolcorp gm send gm "C’est" --text`,
		// Quoting tricks: one word that holds a flag and the text, or two of gm's words.
		`smolcorp gm send gm '--text C’est'`,
		`smolcorp gm send 'gm --text' "C’est"`,
		`smolcorp gm 'send gm' --text "C’est"`,
		`smolcorp 'gm send' gm --text "C’est"`,
		`smolcorp gm Send gm --text "C’est"`,
		`smolcorp GM send gm --text "C’est"`,
		`smolcorp gm hire --role dev --task "C’est"`,
		`smolcorp gm send gm $'--text' "C’est"`,
		// An expansion anywhere in it: split or filled in when it runs, it could move the text elsewhere.
		`smolcorp gm send gm --text "C’est $(printf ok)"`,
		"smolcorp gm send gm --text \"C’est `printf ok`\"",
		`smolcorp gm send gm --text "C’est $USER"`,
		`smolcorp gm send gm --text$(printf =ok) "C’est"`,
		`smolcorp gm send gm --text$x "C’est"`,
		`smolcorp gm send $who --text "C’est"`,
		`smolcorp gm send gm --text "C’est" $more`,
		`smolcorp gm send gm --text "C’est" *.md`,
		// smolcorp by a path, by another name, or after a wrapper.
		`/usr/local/bin/smolcorp gm send gm --text "C’est"`,
		`./smolcorp gm send gm --text "C’est"`,
		`SMOLCORP gm send gm --text "C’est"`,
		`smolcorp.exe gm send gm --text "C’est"`,
		`sc gm send gm --text "C’est"`,
		`s=smolcorp; $s gm send gm --text "C’est"`,
		`env smolcorp gm send gm --text "C’est"`,
		`env -i smolcorp gm send gm --text "C’est"`,
		`command smolcorp gm send gm --text "C’est"`,
		`sh -c 'smolcorp gm send gm --text "C’est"'`,
		`xargs smolcorp gm send gm --text "C’est"`,
		// A second command after the text: it is a command of its own.
		`smolcorp gm send gm --text "ok"; cat "C’est.txt"`,
		`smolcorp gm send gm --text "C’est" && printf %s > "réponse’.md"`,
	}
	refused := []string{
		// A second command, a $( ) or a backtick that runs what the guard refuses.
		`smolcorp gm send gm --text "C’est"; git push --force origin main`,
		"smolcorp gm send gm --text \"C’est\"\ngit push --force origin main",
		`smolcorp gm send gm --text "C’est" | sh`,
		`smolcorp gm send gm --text "C’est $(git push --force origin main)"`,
		"smolcorp gm send gm --text \"C’est `git push --force origin main`\"",
		// A path the guard keeps, in the text: those rules read every word, data or not.
		`smolcorp gm send gm --text "~/.claude/settings.json"`,
		`smolcorp gm send gm --text ".claude/settings.local.json"`,
		`smolcorp gm send gm --text "/Users/ada/Library/Application Support/AgentDeck/setup-key"`,
		`smolcorp gm send gm --text "~/.smolcorp/hire-guard"`,
		`smolcorp gm brief ada --text "~/.claude/settings.json"`,
	}
	readings(t, func(t *testing.T) {
		for who, groups := range mailGroups() {
			for _, line := range notPlain {
				if r := Check(line, groups); r == nil || r.Rule != notPlainRule {
					t.Errorf("%s: %q: %v, want refused as not written plainly", who, line, r)
				}
			}
			for _, line := range refused {
				if r := Check(line, groups); r == nil {
					t.Errorf("%s: let through %q", who, line)
				}
			}
		}
	})
}

// --file with an ordinary path goes through as before, for a hire's send and the GM's send and brief.
func TestGMMailFromAFileIsUnchanged(t *testing.T) {
	readings(t, func(t *testing.T) {
		for who, groups := range mailGroups() {
			lines := []string{
				`smolcorp gm send gm --file reponse-gm.md`,
				`smolcorp gm send gm --file ~/Designer/reponse-gm.md`,
				`smolcorp gm send ada --file "notes/réponse.md" --id x1`,
				`smolcorp gm send gm --text "C'est fait. Tu valides ?"`,
			}
			if who == "the GM" {
				lines = append(lines, `smolcorp gm brief ada --file brief.md`, `smolcorp gm brief ada --file=~/briefs/suite.md`)
			}
			for _, line := range lines {
				if r := Check(line, groups); r != nil {
					t.Errorf("%s: refused %q: %v", who, line, r)
				}
			}
		}
	})
}

// gmText reads the words as gm send and gm brief do: the text's own place in args, or -1.
func TestGMTextIsTheOneValueGMReads(t *testing.T) {
	for line, want := range map[string]int{
		"smolcorp gm send gm --text t":              4,
		"smolcorp gm send --text t gm":              3,
		"smolcorp gm send gm --text=t":              3,
		"smolcorp gm send gm -text t":               4,
		"smolcorp gm send gm --id x --json -text=t": 6,
		"smolcorp-cli gm brief ada --text t":        4,
		"smolcorp gm brief ada --text t --json":     4,
		"smolcorp gm send gm --text --file":         4, // Go\'s flag: a valued flag takes the next word, whatever it is
		"smolcorp gm send gm --file --text":         -1,
		"smolcorp gm send gm":                       -1,
		"smolcorp gm send --text t":                 -1,
		"smolcorp gm send a b --text t":             -1,
		"smolcorp gm brief ada b --text t":          -1,
		"smolcorp gm brief --text t":                -1,
		"smolcorp gm brief --json --text t":         -1, // brief's hire comes first: no word starting with -
		// PowerShell's array --text '','--file','P' (RTGUARDTEXT B1): the guard reads each item alone in the text's
		// place (psPieces), so each is data, though PowerShell passes them as words of their own. That is harmless
		// only because gm refuses --text with --file whatever their values (internal/gm's TestDeskUsageErrors and
		// TestMailUsageErrors): P is never read as a file.
		"smolcorp gm brief ada --text --file":   4,
		"smolcorp gm brief ada --text P":        4,
		"smolcorp gm brief ada --id x --text t": -1,
		"smolcorp gm outbox --text t":           -1,
		"smolcorp send gm --text t":             -1,
		"git gm send gm --text t":               -1,
	} {
		raw := strings.Fields(line)
		args := raw[1:]
		if got := gmText(args, raw); got != want {
			t.Errorf("%q: %d, want %d", line, got, want)
		}
	}
	// A mark of the lexer's anywhere: an expansion, a $( )'s place, a pattern it can't list.
	for _, raw := range [][]string{
		{"smolcorp", "gm", "send", "gm", "--text", "t" + string(subMark)},
		{"smolcorp", "gm", "send", unreadable + "gm*", "--text", "t"},
		{"smolcorp", "gm", "send", "gm", "--text", "$t"},
		{"smolcorp", "gm", "send", "gm", "--text", "`t`"},
	} {
		if got := gmText(unmark(raw[1:]), raw); got != -1 {
			t.Errorf("%q: %d", raw, got)
		}
	}
	if got := gmText([]string{"gm", "send", "gm", "--text", "t"}, nil); got != -1 {
		t.Errorf("without the raw words: %d", got)
	}
}
