package desktop

import (
	"bufio"
	"cmp"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Claude Code 2.1.330 pops the kitty keyboard's modes (CSI <u) each time it sets the keyboard up or gives it back,
// once a terminal has answered its flags question (CSI ?u), and after each reply sets it up again with
// ESC ( B SI, CSI >5u and CSI >4;2m (CSI >4m as it gives it back). None draws anything on xterm or conhost. Before
// FXSCREEN330 the pop left a hire's screen unknown until a full reset, and before FXSCREEN330R1 the rest until the
// next full redraw, so mail to it stayed queued and fire refused, even after its /clear.

// claudeStretchStep is one step of testdata/claude-2.1.330-stretch.jsonl: what Claude Code 2.1.330 wrote since
// the step before.
type claudeStretchStep struct {
	Step string `json:"step"`
	Out  string `json:"out"`
}

// claude2130Stretch is Claude Code 2.1.330 recorded once in a pty (60x200, TERM=xterm-256color, the terminal
// answering DA1, the kitty keyboard's flags as CSI ?0u and nothing else), from its start in a folder not yet
// trusted to its /exit: the trust menu, its second choice picked, the box idle, a word typed, the reply under way
// and done, a permission question for a shell command, declined with Esc, its /clear, its /exit. No grey
// suggestion showed. The fixture keeps every escape sequence as recorded; the text between them is placeholders
// of the same width (x for each letter, 0 for each digit), but for the footer words the pane reader reads, and so
// are titles' and links' bodies. One JSON object per line.
func claude2130Stretch(t *testing.T) []claudeStretchStep {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "claude-2.1.330-stretch.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var steps []claudeStretchStep
	lines := bufio.NewScanner(f)
	lines.Buffer(nil, 1<<20)
	for lines.Scan() {
		var step claudeStretchStep
		if err := json.Unmarshal(lines.Bytes(), &step); err != nil {
			t.Fatal(err)
		}
		steps = append(steps, step)
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	return steps
}

// The recorded stretch, as recorded, reads as it should at each step (the trust menu a menu, the box idle, a word
// typed a draft, the reply busy, the question a menu, the box idle after Esc and after /clear, the page known with
// no box after /exit), and the screen is known after every single write, in chunks of 1, 7 and 4096 and whole.
// Before FXSCREEN330 the pops broke it for good; before FXSCREEN330R1 the keyboard set up again after every reply
// (ESC ( B SI, CSI >5u, CSI >4;2m) broke it until the next full redraw, which that block comes after.
func TestScreenReadsClaudeCode2130sRecordedStretch(t *testing.T) {
	steps := claude2130Stretch(t)
	want := []struct {
		step  string
		state PaneState
	}{
		{"the trust menu", PaneMenu},
		{"its second choice picked", PaneMenu},
		{"the box, idle", PaneIdle},
		{"a word typed", PaneDraft},
		{"the reply under way", PaneBusy},
		{"the reply done, the box idle", PaneIdle},
		{"a permission question", PaneMenu},
		{"the question declined with Esc", PaneIdle},
		{"its /clear", PaneIdle},
		{"its /exit", PaneUnknown}, // the main page again: known, with no box
	}
	if len(steps) != len(want) {
		t.Fatalf("the fixture has %d steps, want %d", len(steps), len(want))
	}
	var all string
	for i, step := range steps {
		if step.Step != want[i].step {
			t.Fatalf("step %d is %q, want %q", i, step.Step, want[i].step)
		}
		all += step.Out
	}
	// So the row reads what it says: Claude Code's questions, its fullscreen page, its /clear's full redraw, the
	// trust menu's and the question's footers and the reply's spinner line (their words apart, as cursor moves
	// split them), and the keyboard set up and given back as recorded, every SI right after ESC ( B.
	for _, seq := range []string{"\x1b[?u", "\x1b[?1049h", "\x1b[2J", "Enter", "confirm", "Esc", "cancel", "esc", "interrupt"} {
		if !strings.Contains(all, seq) {
			t.Fatalf("the fixture no longer holds %q", seq)
		}
	}
	for _, c := range []struct {
		seq string
		n   int
	}{{"\x1b[<u", 12}, {"\x1b[>5u", 8}, {"\x1b[>4;2m", 8}, {"\x1b[>4m", 4}, {"\x1b(B\x0f", 7}, {"\x0f", 7}} {
		if n := strings.Count(all, c.seq); n != c.n {
			t.Fatalf("the fixture holds %q %d times, want the %d recorded", c.seq, n, c.n)
		}
	}
	for _, chunk := range []int{1, 7, 4096, len(all)} {
		s := newTextScreen(60, 200, westernCP)
		for i, step := range steps {
			for out := []byte(step.Out); len(out) > 0; out = out[min(chunk, len(out)):] {
				if s.Write(out[:min(chunk, len(out))]); s.Unknown() {
					t.Fatalf("chunks of %d, %s: unknown after a write, why %q (until a full reset %q)", chunk, step.Step, s.Why(), s.needsReset)
				}
			}
			if s.Unknown() || s.PaneState() != want[i].state {
				t.Errorf("chunks of %d, %s: %v, unknown %v (why %q), want %v", chunk, step.Step, s.PaneState(), s.Unknown(), s.Why(), want[i].state)
			}
		}
	}
}

// CSI <u and CSI <1u, at the start of every step of a hire's session and again inside its draft, keep the page:
// each step reads as it should, with the same text, in chunks of 1, 7 and 4096.
func TestScreenKeepsThePageThroughTheKittyKeyboardsPop(t *testing.T) {
	for _, pop := range []string{"\x1b[<u", "\x1b[<1u"} {
		for _, chunk := range []int{1, 7, 4096} {
			s := newTextScreen(60, 200, westernCP)
			for i, step := range claudeSteps(t) {
				out := pop + step.out
				if i == 2 { // the draft: a pop between its repaint and the slip mended
					out = strings.Replace(out, "\x1b[2P", pop+"\x1b[2P", 1)
				}
				for b := []byte(out); len(b) > 0; b = b[min(chunk, len(b)):] {
					s.Write(b[:min(chunk, len(b))])
				}
				if s.Unknown() || s.PaneState() != step.want {
					t.Errorf("%q, chunks of %d, %s: %v, unknown %v (why %q), want %v", pop, chunk, step.name, s.PaneState(), s.Unknown(), s.Why(), step.want)
				}
				if got := paneLinesTrimmed(s.Text()); got != paneLinesTrimmed(step.text) {
					t.Errorf("%q, chunks of %d, %s: the screen is\n%s", pop, chunk, step.name, got)
				}
			}
		}
	}
	// After the page is drawn, a pop moves nothing and draws nothing.
	idle := ptyOutput(pane(t, "idle-empty"))
	before := drawn(t, 60, 200, "\x1b[2J\x1b[H"+idle).Text()
	for _, pop := range []string{"\x1b[<u", "\x1b[<1u"} {
		if s := drawn(t, 60, 200, "\x1b[2J\x1b[H"+idle+pop); s.Unknown() || s.Text() != before || s.PaneState() != PaneIdle {
			t.Errorf("%q after the page: %v, unknown %v (why %q)", pop, s.PaneState(), s.Unknown(), s.Why())
		}
		// The cursor stays where it was: what comes next lands where it would have without the pop.
		if s := drawn(t, 60, 200, "\x1b[2J\x1b[H"+idle+pop+"x"); s.Unknown() || s.Text() != drawn(t, 60, 200, "\x1b[2J\x1b[H"+idle+"x").Text() {
			t.Errorf("%q moved the cursor: unknown %v (why %q)", pop, s.Unknown(), s.Why())
		}
	}
}

// The controls: the pop with two numbers or anything but digits, a < marker with another final, and the kitty
// keyboard's flags set (CSI =…u) stay off the list. Each, at a hire's start, breaks the screen for good, through
// every step and Claude Code's /clear, until a full reset.
func TestScreenStillBreaksOnTheKittyKeyboardsSpellingsOffTheList(t *testing.T) {
	idle := pane(t, "idle-empty")
	for _, seq := range []string{
		"\x1b[<1;1u", "\x1b[<;u", "\x1b[<1:2u", "\x1b[<1$u", "\x1b[<<u", // the pop spelled otherwise
		"\x1b[<1q", "\x1b[<h", "\x1b[<1M", "\x1b[<1m", "\x1b[<c", // a < marker with another final
		"\x1b[=u", "\x1b[=1u", "\x1b[=1;1u", // the flags set
	} {
		why := "CSI " + seq[2:]
		s := newTextScreen(60, 200, westernCP)
		steps := claudeSteps(t)
		steps[0].out = seq + steps[0].out
		steps = append(steps, claudeStep{"its /clear", "\x1b[2J\x1b[3J\x1b[H" + inkFrame("", idle), PaneIdle, idle})
		for _, step := range steps {
			s.Write([]byte(step.out))
			if !s.Unknown() || s.PaneState() != PaneUnknown || s.Why() != why || s.needsReset != why {
				t.Errorf("%q, %s: %v, unknown %v, why %q, until a full reset %q", seq, step.name, s.PaneState(), s.Unknown(), s.Why(), s.needsReset)
			}
		}
		if s.Write([]byte("\x1bc" + ptyOutput(idle))); s.Unknown() || s.PaneState() != PaneIdle {
			t.Errorf("%q, after a full reset: %v, unknown %v (why %q)", seq, s.PaneState(), s.Unknown(), s.Why())
		}
	}
}

// 2.1.330's keyboard set up, exactly as it sends it (FXSCREEN330R1): CSI >5u, CSI >4m, CSI >4;2m, and SI as the
// very next byte after ESC ( B, alone, twice in a row, and with ESC ( B and SI split across writes of 1, 2 and 3
// bytes. Each keeps the page, before it is drawn or after, with no cell and no cursor moved.
func TestScreenTakesClaudeCode2130sKeyboardSetUpInItsOwnSpelling(t *testing.T) {
	idle := ptyOutput(pane(t, "idle-empty"))
	page := "\x1b[2J\x1b[H" + idle
	for _, seq := range []string{"\x1b[>5u", "\x1b[>4m", "\x1b[>4;2m", "\x1b(B\x0f", "\x1b(B\x0f\x1b(B\x0f", "\x1b(B\x0f\x1b[>5u\x1b[>4;2m"} {
		if s := drawn(t, 60, 200, seq+idle); s.Unknown() || s.PaneState() != PaneIdle {
			t.Errorf("%q before the page: %v, unknown %v (why %q)", seq, s.PaneState(), s.Unknown(), s.Why())
		}
		if s := drawn(t, 60, 200, page+seq+"x"); s.Unknown() || s.Text() != drawn(t, 60, 200, page+"x").Text() {
			t.Errorf("%q after the page: unknown %v (why %q), or a cell or the cursor moved", seq, s.Unknown(), s.Why())
		}
	}
	for _, chunk := range []int{1, 2, 3} {
		s := drawn(t, 60, 200, page)
		for out := []byte("\x1b(B\x0fx"); len(out) > 0; out = out[min(chunk, len(out)):] {
			s.Write(out[:min(chunk, len(out))])
		}
		if s.Unknown() || s.Text() != drawn(t, 60, 200, page+"x").Text() {
			t.Errorf("ESC ( B, SI in writes of %d: unknown %v (why %q)", chunk, s.Unknown(), s.Why())
		}
	}
}

// The controls (FXSCREEN330R1): the kitty keyboard pushed and the modifier keys spelled otherwise, and SI or SO
// anywhere but as the very byte after ESC ( B (with a character, even of several bytes, a CR or a second SI
// between, after ESC ) B), each break the page until a full redraw, with its own why; with a subparameter, an
// intermediate or another marker, until a full reset. U+263C, the glyph Windows 10's ConPTY paints for an SI, is a
// character of unsure width.
func TestScreenStillBreaksOnTheKeyboardSetUpSpelledOtherwise(t *testing.T) {
	idle := ptyOutput(pane(t, "idle-empty"))
	page := "\x1b[2J\x1b[H" + idle
	for _, c := range []struct{ seq, why string }{
		{"\x1b[>u", ""}, {"\x1b[>1u", ""}, {"\x1b[>05u", ""}, {"\x1b[>7u", ""}, {"\x1b[>5;1u", ""}, {"\x1b[>1;1u", ""},
		{"\x1b[>4;1m", ""}, {"\x1b[>4;0m", ""}, {"\x1b[>4;02m", ""}, {"\x1b[>04;2m", ""}, {"\x1b[>1;2m", ""},
		{"\x1b[>4;2;1m", ""}, {"\x1b[>m", ""}, {"\x1b[>4;m", ""}, {"\x1b[>5m", ""}, {"\x1b[>0m", ""},
		{"\x0f", "control byte 0x0f"}, {"\x0e", "control byte 0x0e"}, {"\x1b(Bx\x0f", "control byte 0x0f"},
		{"\x1b(Bé\x0f", "control byte 0x0f"}, {"\x1b)B\x0f", "control byte 0x0f"}, {"\x1b(B\x0f\x0f", "control byte 0x0f"},
		{"\x1b(B\x0e", "control byte 0x0e"}, {"\x1b(B\r\x0f", "control byte 0x0f"},
		{"☼", "a character of unsure width"},
	} {
		why := cmp.Or(c.why, "CSI "+strings.TrimPrefix(c.seq, "\x1b["))
		s := drawn(t, 60, 200, page+c.seq)
		if !s.Unknown() || s.Why() != why || s.needsReset != "" {
			t.Errorf("%q: unknown %v, why %q, until a full reset %q; want until a redraw, why %q", c.seq, s.Unknown(), s.Why(), s.needsReset, why)
		}
		if s.Write([]byte(page)); s.Unknown() || s.PaneState() != PaneIdle {
			t.Errorf("%q, then a full redraw: %v, unknown %v (why %q)", c.seq, s.PaneState(), s.Unknown(), s.Why())
		}
	}
	for _, seq := range []string{"\x1b[>5$u", "\x1b[>1:1u", "\x1b[>4:2m", "\x1b[>5:1u", "\x1b[>4;2$m", "\x1b[<1;1u", "\x1b[=5u", "\x1b[?5u"} {
		why := "CSI " + seq[2:]
		if s := drawn(t, 60, 200, page+seq); s.Why() != why || s.needsReset != why {
			t.Errorf("%q: why %q, until a full reset %q; want %q until a full reset", seq, s.Why(), s.needsReset, why)
		}
	}
}
