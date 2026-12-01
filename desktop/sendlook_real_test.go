//go:build !windows

package desktop

import (
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/claudeenv"
	"github.com/Sauzze/smolcorp/internal/guard"
)

// FXSENDLOOK's row on Claude Code itself, which can't run on the MacBook (no real Claude Code is started there): for
// the Studio, by hand only, on a Mac whose Claude Code is Anthropic's native install,
//
//	SMOLCORP_REAL_SENDLOOK=1 SMOLCORP_REAL_SENDLOOK_CLAUDE=$HOME/.local/bin/claude \
//	  go test -count=1 -timeout 8m -run '^TestRealClaudeCodeOnItsNativeInstallTakesTheOfficesText$' -v ./desktop
//
// SMOLCORP_REAL_SENDLOOK_CLAUDE names the installer's link, which must resolve into claude/versions/<version>. The
// desk starts as the core starts one: deskProgram finds the program through that link (its signature checked), its
// ticket, then `smolcorp desk-start` (this test program) exec'ing it, in a tmux server of the row's own. Its home and
// Claude folder are the row's (a throwaway home, the desk's own folder as CLAUDE_CONFIG_DIR, seeded as a desk's is),
// with the fake key FAKEKEY-sendlook, --setting-sources=project,local (a test copy's hire, on a port the row holds
// itself: never the owner's settings, nor a port anything else listens on),
// and the stand-in model on 127.0.0.1 (guardreal_test.go): no account, no network.
func TestRealClaudeCodeOnItsNativeInstallTakesTheOfficesText(t *testing.T) {
	if os.Getenv("SMOLCORP_REAL_SENDLOOK") != "1" {
		t.Skip("a real Claude Code (FXSENDLOOK): for the Studio, SMOLCORP_REAL_SENDLOOK=1 runs it; never on the MacBook")
	}
	link := os.Getenv("SMOLCORP_REAL_SENDLOOK_CLAUDE")
	version := claudeVersionOfProgram(link)
	if !filepath.IsAbs(link) || version == "" {
		t.Fatalf("SMOLCORP_REAL_SENDLOOK_CLAUDE must name the native install's link (~/.local/bin/claude), into claude/versions/<version>: %q", link)
	}
	dir, err := os.MkdirTemp("", "slr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	root := physical(dir)
	home, desk, folder := filepath.Join(root, "home"), filepath.Join(root, "desk-claude"), filepath.Join(root, "home", "notes")
	for _, made := range []string{home, desk, folder} {
		if err := os.MkdirAll(made, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// Its first run done, its folder trusted, as a desk's seeded file says, and the fake key approved.
	seeded, _ := json.Marshal(map[string]any{"hasCompletedOnboarding": true, "lastOnboardingVersion": version, "theme": "dark",
		"customApiKeyResponses": map[string]any{"approved": []string{*keyApproval(sendLookKey)}, "rejected": []string{}},
		"projects":              map[string]any{folder: map[string]any{"hasTrustDialogAccepted": true, "hasCompletedProjectOnboarding": true}}})
	writeFile(t, filepath.Join(desk, ".claude.json"), string(seeded))
	model := newStandInModel(t)
	session := model.expect(nil, nil)
	hooksLog := filepath.Join(root, "hooks.jsonl")
	settings := `{"permissions":{"disableBypassPermissionsMode":"disable"},"hooks":{"SessionStart":[{"hooks":[{"type":"command",` +
		`"command":"cat >> '` + hooksLog + `'; echo >> '` + hooksLog + `' # ` + guard.SettingsSumBlank + `"}]}]}}`
	// The desk's own Smolcorp reaches the port its start names (SMOLCORP_PORT): one this row picks and holds itself,
	// taking and closing whatever comes, so nothing else is listening there (RT126SENDLOOK O5).
	hold, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { hold.Close() })
	go func() {
		for {
			conn, err := hold.Accept()
			if err != nil {
				return
			}
			conn.Close()
		}
	}()
	port := hold.Addr().(*net.TCPAddr).Port
	if slices.Contains(realSmolcorpPorts, port) {
		t.Fatalf("the system gave port %d, a real Smolcorp's", port)
	}
	real := deskProgram
	r := startSendLookDesk(t, sendLookDeskOptions{
		home: folder,
		env: func(string) {
			// Nothing of this session's Claude Code, nor of the owner's settings, reaches the desk: only the row's.
			for _, variable := range os.Environ() {
				name, _, _ := strings.Cut(variable, "=")
				if claudeenv.Marker(name) || strings.HasPrefix(name, "CLAUDE_CODE_") || strings.HasPrefix(name, "ANTHROPIC_") {
					t.Setenv(name, "")
					os.Unsetenv(name)
				}
			}
			for name, value := range map[string]string{"HOME": home, "ANTHROPIC_BASE_URL": model.url, "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
				"DISABLE_AUTOUPDATER": "1", "DISABLE_TELEMETRY": "1", "DISABLE_ERROR_REPORTING": "1", "TERM": "xterm-256color",
				"PATH": filepath.Dir(link) + string(os.PathListSeparator) + "/usr/bin:/bin:/usr/sbin:/sbin"} {
				t.Setenv(name, value)
			}
		},
		find: func() (string, error) { return real("claude") },
		start: func(support string) hireStart {
			return hireStart{Role: testHireRole(), Message: "SENDLOOK-START", SendKey: "fake-send-key-sendlook", DefaultAccount: true, DeskClaude: desk,
				APIKey: true, CLIDir: "/opt/smolcorp/bin", TestPort: port, TestSupportDir: support, Settings: writtenTestSettings(t, settings)}
		},
		ready: func(screen string) bool {
			if strings.Contains(strings.ToLower(screen), "trust") {
				t.Fatalf("Claude Code asks about the folder:\n%s", screen)
			}
			return strings.Contains(screen, "❯")
		},
	})
	if want, _ := filepath.EvalSymlinks(link); r.program != want || claudeVersionOfProgram(r.program) != version {
		t.Fatalf("the desk runs %q, not %q its link resolves to", r.program, want)
	}
	// Its first turn over, then the office's words.
	for deadline := time.Now().Add(60 * time.Second); !session.askedWith("SENDLOOK-START"); time.Sleep(500 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the stand-in model never heard the first message; the pane:\n%s", r.screen())
		}
	}
	time.Sleep(2 * time.Second)
	t.Logf("the desk runs %s; the pane before the text:\n%s", r.program, r.screen())
	if status, message := r.d.TypeWindowText("SENDLOOK-REAL-TEXT", "claude-1", nil); status >= 300 {
		t.Fatalf("the office's text: %d %q; the pane:\n%s", status, message, r.screen())
	}
	for deadline := time.Now().Add(90 * time.Second); !session.askedWith("SENDLOOK-REAL-TEXT"); time.Sleep(500 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the text never reached Claude Code; the pane:\n%s", r.screen())
		}
	}
	if !hasSession(r.d, "claude-1") {
		t.Fatal("the text dropped the desk")
	}
	pane, _ := paneOf(r.d.tab(r.tab))
	if err := pane.agentAway(Claude); err != nil {
		t.Errorf("after the text, its Claude Code isn't seen in front: %v; the pane:\n%s", err, r.screen())
	}
	t.Logf("the pane after the text:\n%s", r.screen())
}
