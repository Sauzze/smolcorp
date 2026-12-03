//go:build unix

package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// checkPublicStandIn is a made-up word's entry in check-public.sh's stand-in list (SMOLCORP_CHECK_PUBLIC_STAND_IN):
// "word:<hash>" for a whole word, "start:<length>:<hash>" for a pack id no word may start with, "inside:<length>:<hash>"
// for a name no word may hold. The rows below test the rules with these, so no file spells a real private word.
func checkPublicStandIn(kind, word string) string {
	sum := sha256.Sum256([]byte("smolcorp-public-check:" + word))
	if kind == "word" {
		return "word:" + hex.EncodeToString(sum[:])
	}
	return kind + ":" + strconv.Itoa(len(word)) + ":" + hex.EncodeToString(sum[:])
}

// checkPublicRunWith runs the script in a stand-in repo made by checkPublicRepo with the given stand-in list and any
// other variables, in a clone without the release base (the rules below read every line either way).
func checkPublicRunWith(t *testing.T, dir, standIn string, vars ...string) (bool, string) {
	t.Helper()
	env := []string{"HOME=" + dir, "GIT_CONFIG_GLOBAL=" + os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"SMOLCORP_RELEASE_BASE=" + strings.Repeat("e", 40), "SMOLCORP_CHECK_PUBLIC_STAND_IN=" + standIn}
	for _, kv := range os.Environ() {
		if name, _, _ := strings.Cut(kv, "="); name != "HOME" && !strings.HasPrefix(name, "GIT_") && !strings.HasPrefix(name, "SMOLCORP_") {
			env = append(env, kv)
		}
	}
	cmd := exec.Command("bash", filepath.Join(dir, "scripts", "check-public.sh"))
	cmd.Dir, cmd.Env = dir, append(env, vars...)
	out, err := cmd.CombinedOutput()
	if _, exited := err.(*exec.ExitError); err != nil && !exited {
		t.Fatal(err)
	}
	return err == nil, string(out)
}

// scripts/check-public.sh refuses a private word wherever it hides: an id that starts with a private pack's id (a
// pack's pieces are named so), a private name anywhere inside a word, in any case and with accents, and either one,
// or a whole private word, in a file's path, a picture's or a sound's too, whose bytes aren't read. A private studio's
// id is refused at a word's start and glued after other words too, as in a camelCase test name. Made-up words
// stand in for the real ones, through the script's stand-in list. That list only adds: with it given, the script's
// own lists still refuse their words (here, a second set of made-up words written into the script's own lists).
func TestCheckPublicRefusesAPrivateWordGluedInsideAWordOrInAPath(t *testing.T) {
	dir, git, write, _ := checkPublicRepo(t)
	pack, name, word, studio := "quorvex", "vexlorq", "tarvusk", "plovrintax"
	// The studio stands in for an id that is both: no word may start with it, nor hold it after other letters.
	standIn := strings.Join([]string{checkPublicStandIn("start", pack), checkPublicStandIn("inside", name), checkPublicStandIn("word", word),
		checkPublicStandIn("start", studio), checkPublicStandIn("inside", studio)}, " ")
	upper := strings.ToUpper(name[:1]) + name[1:]
	accented := name[:4] + "\u00f3" + name[5:]                                // one inner letter accented, as one character
	decomposed := strings.ToUpper(name[:1]) + name[1:5] + "\u0301" + name[5:] // and as a letter and its accent
	png, wav := "\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR", "RIFF\x00\x00\x00\x00WAVEfmt "

	write("public.md", "# Outfits\n\nThe antcolony queen, a lamp"+pack+" and the "+name[:3]+" "+name[3:]+" sign, x"+word+".\n")
	write("art/antcolony/queen.png", png)
	git("add", "-A")
	if ok, out := checkPublicRunWith(t, dir, standIn); !ok || !strings.HasSuffix(out, "Nothing personal in what is committed.\n") {
		t.Fatalf("public-looking files (the pack id not starting a word, the name split, the word inside another): want a pass, got:\n%s", out)
	}

	cases := []struct{ what, file, text, want string }{
		{"a glued id, starting with the pack id", "office/items.js", "export const items = ['" + pack + "lamp', 'desk']\n", "office/items.js: a personal name or path (words 4-4)"},
		{"the pack id in capitals, in a Swift name", "Items.swift", "let id = \"" + strings.ToUpper(pack) + "Sign\"\n", "Items.swift: a personal name or path (words 3-3)"},
		{"the name inside a word, as a studio's outfit id", "Outfits.swift", "let ids = [\"st" + upper + "Dress\"]\n", "Outfits.swift: a personal name or path (words 3-3)"},
		{"the name inside a word, with an inner accent", "notes.md", "a dress for st" + accented + "\n", "notes.md: a personal name or path (words 4-4 of its lines with accents, read without them)"},
		{"the name, its accent written apart", "names.md", "a dress for " + decomposed + "\n", "names.md: a personal name or path (words 4-4 of its lines with accents, read without them)"},
		{"the whole word in a file", "words.md", "a note on " + word + ", kept\n", "words.md: a personal name or path (words 4-4)"},
		{"the whole word as a folder of the path", "art/" + word + "/notes.md", "neutral notes\n", "art/" + word + "/notes.md: a personal name in the path"},
		{"a glued id as a file's name", "office/" + pack + "Desk.js", "export const desk = 1\n", "office/" + pack + "Desk.js: a personal name in the path"},
		{"a picture named with a glued id", "art/" + pack + "sign.png", png, "art/" + pack + "sign.png: a personal name in the path"},
		{"a sound named with the name inside a word", "sounds/st" + upper + "Theme.wav", wav, "sounds/st" + upper + "Theme.wav: a personal name in the path"},
		{"a picture under the whole word", "art/" + word + ".png", png, "art/" + word + ".png: a personal name in the path"},
		{"the studio glued mid-word, in a camelCase Go test name", "room_test.go", "func TestTheRoom" + strings.ToUpper(studio[:1]) + studio[1:] + "Lamp(t *testing.T) {}\n", "room_test.go: a personal name or path (words 2-2)"},
	}
	for _, c := range cases {
		write(c.file, c.text)
		git("add", c.file)
		if ok, out := checkPublicRunWith(t, dir, standIn); ok || !strings.Contains(out, "Not for a public repository:\n  "+c.want+"\n") {
			t.Errorf("%s: want %q, got:\n%s", c.what, c.want, out)
		}
		// The same file without the stand-in list: nothing else refuses it.
		if ok, out := checkPublicRunWith(t, dir, ""); !ok {
			t.Errorf("%s, without the stand-in list: want a pass, got:\n%s", c.what, out)
		}
		git("rm", "-q", "-f", c.file)
	}

	// The stand-in list only adds: three more made-up words, written into the script's own lists, are still refused
	// while the stand-in list is given, and so is a stand-in word.
	script, err := os.ReadFile(filepath.Join(dir, "scripts", "check-public.sh"))
	if err != nil {
		t.Fatal(err)
	}
	ownPack, ownName, ownWord := "glimtor", "snarvek", "brumtoq"
	own := string(script)
	for _, edit := range [][2]string{
		{"FORBIDDEN = set(\"\"\"\n", "FORBIDDEN = set(\"\"\"\n" + strings.TrimPrefix(checkPublicStandIn("word", ownWord), "word:") + "\n"},
		{"PREFIXES = {", "PREFIXES = {(7, \"" + strings.TrimPrefix(checkPublicStandIn("start", ownPack), "start:7:") + "\"), "},
		{"INSIDE = {", "INSIDE = {(7, \"" + strings.TrimPrefix(checkPublicStandIn("inside", ownName), "inside:7:") + "\"), "},
	} {
		if strings.Count(own, edit[0]) != 1 {
			t.Fatalf("check-public.sh has no single %q to add a word to", edit[0])
		}
		own = strings.Replace(own, edit[0], edit[1], 1)
	}
	write("scripts/check-public.sh", own)
	for _, file := range []string{ownPack + "Lamp.js", "st" + ownName + ".md", "notes/" + ownWord + ".txt", pack + "Lamp.js"} {
		write(file, "neutral\n")
		git("add", file)
		if ok, out := checkPublicRunWith(t, dir, standIn); ok || !strings.Contains(out, "  "+file+": a personal name in the path\n") {
			t.Errorf("%s with the stand-in list given: want it refused, got:\n%s", file, out)
		}
		git("rm", "-q", "-f", file)
	}

	// A stand-in entry the script can't read stops it, rather than being skipped.
	if ok, out := checkPublicRunWith(t, dir, "start:"+pack); ok || !strings.Contains(out, "SMOLCORP_CHECK_PUBLIC_STAND_IN: start:"+pack+" is not") {
		t.Errorf("an unreadable stand-in entry: want the script stopped, got:\n%s", out)
	}
}

// The public check lets no private id through, under any setting: a private build's own check-public.sh has a switch
// that lets that build's ids pass, and this one must never get one. Its program reads only two variables (the release
// base, and the stand-in list that only adds words) and no argument, its shell part expands nothing but its own path,
// and a run with a private build's switches set still refuses a glued id.
func TestCheckPublicLetsNoPrivateIdThrough(t *testing.T) {
	script, err := os.ReadFile(filepath.Join("..", "scripts", "check-public.sh"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(script)
	open := strings.Index(text, "python3 -I -c '\n")
	end := strings.LastIndex(text, "\n'\n")
	if open < 0 || end < open || strings.TrimRightFunc(text[end:], unicode.IsSpace) != "\n'" {
		t.Fatal("check-public.sh is not a shell part running one Python program, quoted, with no arguments after it")
	}
	shell, program := text[:open], text[open:end]
	for _, line := range strings.Split(shell, "\n") {
		if code, _, _ := strings.Cut(line, "#"); strings.Contains(strings.ReplaceAll(code, `"$(dirname "$0")/.."`, ""), "$") {
			t.Errorf("the shell part reads a variable or an argument: %s", line)
		}
	}
	rest := program
	for _, read := range []string{`os.environ.get("SMOLCORP_RELEASE_BASE")`, `os.environ.get("SMOLCORP_CHECK_PUBLIC_STAND_IN", "")`} {
		if strings.Count(rest, read) != 1 {
			t.Errorf("the program has no single %s", read)
		}
		rest = strings.Replace(rest, read, "", 1)
	}
	for _, line := range strings.Split(rest, "\n") {
		if regexp.MustCompile(`environ|getenv|argv`).MatchString(line) {
			t.Errorf("the program reads more than the release base and the stand-in list: %s", strings.TrimSpace(line))
		}
	}

	dir, git, write, _ := checkPublicRepo(t)
	pack := "quorvex"
	write("office/items.js", "export const items = ['"+pack+"lamp']\n")
	git("add", "-A")
	ok, out := checkPublicRunWith(t, dir, checkPublicStandIn("start", pack),
		"SMOLCORP_PRIVATE_BUILD=1", "BUILD_PACKS="+pack, "SMOLCORP_PRIVATE=1", "SMOLCORP_BUILD_PACKS="+pack)
	if ok || !strings.Contains(out, "  office/items.js: a personal name or path (words 4-4)\n") {
		t.Errorf("a glued id with a private build's switches set: want it refused, got:\n%s", out)
	}
}
