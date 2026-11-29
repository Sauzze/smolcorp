package desktop

import "testing"

// FXSENDLOOK: a desk's start runs the program its link resolves to, so a native install's desk runs
// ~/.local/share/claude/versions/<version>, and ps names it so. Every send looked at the pane first, didn't take that
// name for Claude Code, and dropped the desk at once. Now that layout is Claude Code's, exactly, and a send never drops
// a desk whose start pane's own process still runs (sendlook_unix_test.go).

// Claude Code as Anthropic's installer puts it is Claude Code: a file named for its version in claude/versions, and
// nothing looser. Its name alone, npm's and Bun's packages and other agents are as they were.
func TestClaudeCodesNativeInstallIsItself(t *testing.T) {
	for _, c := range []struct {
		agent Agent
		line  string
		want  bool
	}{
		// The native install, as a desk's start runs it.
		{Claude, "/Users/ada/.local/share/claude/versions/2.1.332 --settings=x", true},
		{Claude, "/Users/ada/.local/share/claude/versions/2.1.332", true},
		{Claude, "/home/ada/.local/share/claude/versions/2.1.4 --settings=/s/x.json -- go", true},
		{Claude, `C:\Users\ada\.local\share\claude\versions\2.1.332 --settings=x`, true},
		// A pre-release name isn't one the installer gives its files (claudeVersionWord, as claudeVersionOfProgram
		// reads them): not taken.
		{Claude, "/Users/ada/.local/share/claude/versions/2.1.332-beta.1", false},
		// Nothing looser.
		{Claude, "/tmp/x/versions/2.1.332", false},
		{Claude, "/opt/2.1.332", false},
		{Claude, "2.1.332 --settings=x", false},
		{Claude, "/Users/ada/.local/share/claude/versions/notaversion", false},
		{Claude, "/Users/ada/.local/share/claude/versions/latest", false},
		{Claude, "/Users/ada/.local/share/notclaude/versions/2.1.332", false},
		{Claude, "/Users/ada/.local/share/Claude/versions/2.1.332", false},
		{Claude, "/Users/ada/.local/share/claude/version/2.1.332", false},
		{Claude, "/Users/ada/.local/share/claude/versions/2.1.332/vim", false},
		// The layout as an argument isn't the program.
		{Claude, "vim /Users/ada/.local/share/claude/versions/2.1.332", false},
		{Claude, "node /Users/ada/.local/share/claude/versions/2.1.332", false},
		// Only for Claude Code.
		{Codex, "/Users/ada/.local/share/claude/versions/2.1.332", false},
		{Gemini, "/Users/ada/.local/share/claude/versions/2.1.332", false},
		{OpenCode, "/Users/ada/.local/share/claude/versions/2.1.332", false},
		// Unchanged.
		{Claude, "claude", true},
		{Claude, "/Users/ada/.local/bin/claude --resume", true},
		{Claude, "-claude", true},
		{Claude, "node /usr/lib/node_modules/@anthropic-ai/claude-code/cli.js", true},
		{Claude, "/usr/local/bin/bun /home/ada/.bun/install/global/node_modules/@anthropic-ai/claude-code/cli.js", true},
		{Claude, "node /work/app/node_modules/claude-code-router/cli.js", false},
		{Claude, "node /work/app/node_modules/vite/bin/vite.js", false},
		{Claude, "bash", false},
		{Claude, "", false},
		{Codex, "codex", true},
		{Gemini, "node /usr/lib/node_modules/@google/gemini-cli/dist/index.js", true},
	} {
		if got := c.agent.isItself(c.line); got != c.want {
			t.Errorf("%s.isItself(%q) = %v, want %v", c.agent, c.line, got, c.want)
		}
	}
}
