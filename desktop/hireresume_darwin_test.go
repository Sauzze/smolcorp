package desktop

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Sauzze/smolcorp/internal/disclaim"
	"github.com/Sauzze/smolcorp/internal/sandbox"
)

// A resumed desk in its sandbox (DSGMRESUME §6.4, RT126GMRES-R1A O5): the core copies the conversation, outside the
// sandbox, into the desk's own Claude folder; the desk, under its real profile, reads that copy and writes its fork
// beside it, while the account's projects folder, where the conversation came from, stays out of its reach.

// resumeSandboxWorld is a desk's world under its real profile, with a conversation copied in: a stand-in home and
// support folder, the account (~/.claude) holding the conversation and its tool output, the desk's own Claude folder
// made by makeDeskClaude with the copy in it (openResumeSource, then copyInto), and the profile PrepareProfile writes.
type resumeSandboxWorld struct {
	base, account, own, root, profile string
	// source is the account's transcript, and project the desk's project folder the copy is in.
	source, project string
	// refused: the core refused the copy by design, on a Claude Code below the version it takes (refusedByDesign);
	// nothing else of the world is made, and the caller ends there, passing.
	refused bool
}

// The installed Claude Code the check sees is the caller's to set first.
func newResumeSandboxWorld(t *testing.T, keyTail *string) resumeSandboxWorld {
	t.Helper()
	isolate(t)
	base, err := filepath.EvalSymlinks(t.TempDir())
	resumeMust(t, err)
	// The profile names resolved places, as the kernel sees them.
	homeDir, supportDir = filepath.Join(base, "home"), filepath.Join(base, "support")
	account, _ := deskAccount(t, "")
	hires := filepath.Join(base, "P", "app-hires")
	w := resumeSandboxWorld{base: base, account: account, root: filepath.Join(hires, "h1"), own: deskClaudeFolder(supportDir, "h1"),
		profile: filepath.Join(hireFolder(supportDir, "h1"), "sandbox.sb")}
	resumeMust(t, os.MkdirAll(w.root, 0o700))
	resumeMust(t, makeDeskPlans(w.root, "h1"))
	resumeMust(t, makeDeskClaude(w.own, deskClaude{Trusted: w.root, KeyTail: keyTail}))
	name := claudeProjectName(w.root)
	w.source = filepath.Join(account, "projects", name, resumeTestID+".jsonl")
	w.project = filepath.Join(w.own, "projects", name)
	output := filepath.Join(account, "projects", name, resumeTestID, "tool-results", "toolu_01StandIn0001.txt")
	resumeMust(t, os.MkdirAll(filepath.Dir(output), 0o700))
	resumeMust(t, os.WriteFile(w.source, []byte(resumeFixture(t, w.root, resumeTestID)), 0o600))
	resumeMust(t, os.WriteFile(output, []byte("checkout.js\n"), 0o600))
	resumeOnMac(t)
	source, err := openResumeSource(resumeAsk{ID: resumeTestID, Folder: w.root, Records: func(string) string { return "" }, Since: recordsBeganLongAgo, Now: time.Now})
	if refusedByDesign(t, err) {
		w.refused = true
		return w
	}
	resumeMust(t, err)
	defer source.Close()
	resumeMust(t, source.copyInto(w.own, w.root))
	p, err := sandbox.New(sandbox.Places{GOOS: "darwin", Home: homeDir, Support: supportDir, OwnID: "h1", Root: w.root, HiresFolder: hires})
	resumeMust(t, err)
	resumeMust(t, sandbox.PrepareProfile(p, w.profile))
	return w
}

// The stand-in desk (python, deskProbe) under the real profile reads the copy and its tool output and writes a fork
// beside them; it can neither read nor write the account's conversation, its tool output, or its project folder.
func TestOnAMacAResumedDesksSandboxReadsItsCopyButNotTheAccountsConversation(t *testing.T) {
	sandboxExec, python := "/usr/bin/sandbox-exec", deskPython(t)
	if _, err := os.Stat(sandboxExec); err != nil || python == "" {
		if os.Getenv("SMOLCORP_SANDBOX_REQUIRED") == "1" {
			t.Fatalf("sandbox-exec (%v) or python3 (%q) missing", err, python)
		}
		t.Skip("no sandbox-exec or python3 here")
	}
	resumeClaude(t, "2.1.332 (Claude Code)")
	w := newResumeSandboxWorld(t, nil)
	if w.refused {
		t.Fatal("the check refused the copy for its version: this row is told 2.1.332")
	}
	before := resumeFileSum(t, w.source)
	from := filepath.Dir(w.source)
	const ok, no = "ok", "PermissionError"
	steps := []struct{ what, at, want string }{
		{"read", filepath.Join(w.project, resumeTestID+".jsonl"), ok},
		{"read", filepath.Join(w.project, resumeTestID, "tool-results", "toolu_01StandIn0001.txt"), ok},
		{"write", filepath.Join(w.project, "0f0f0f0f-0f0f-4f0f-8f0f-0f0f0f0f0f0f.jsonl"), ok}, // its fork
		{"read", w.source, no},
		{"write", w.source, no},
		{"read", filepath.Join(from, resumeTestID, "tool-results", "toolu_01StandIn0001.txt"), no},
		{"write", filepath.Join(from, "0f0f0f0f-0f0f-4f0f-8f0f-0f0f0f0f0f0f.jsonl"), no},
		{"mkdir", filepath.Join(w.account, "projects", "-planted"), no},
	}
	var args [][]string
	for _, s := range steps {
		args = append(args, []string{s.what, s.at})
	}
	encoded, _ := json.Marshal(args)
	cmd := disclaim.Cmd(exec.Command(sandboxExec, "-f", w.profile, python, "-I", "-c", deskProbe, string(encoded)))
	cmd.Dir, cmd.Env = w.base, []string{"HOME=" + homeDir, "PATH=/usr/bin:/bin", "PYTHONDONTWRITEBYTECODE=1"}
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("the stand-in didn't run under the profile: %v %s", err, stderr.Bytes())
	}
	var said []string
	if err := json.Unmarshal(out.Bytes(), &said); err != nil || len(said) != len(steps) {
		t.Fatalf("the stand-in said %q (%v)", out.Bytes(), err)
	}
	for i, s := range steps {
		if said[i] != s.want {
			t.Errorf("%s %s: %s, want %s", s.what, strings.TrimPrefix(s.at, w.base), said[i], s.want)
		}
	}
	if resumeFileSum(t, w.source) != before {
		t.Error("the account's conversation changed")
	}
}

// The same with a real Claude Code under the desk's profile, for the Studio (DSGMRESUME §6.4: "a sandboxed start of a
// resumed desk"): `--resume <id> --fork-session` finds the copy from the desk's own folder, writes its fork beside it,
// takes the prompt after `--`, and leaves the copy and the account's conversation as they were.
func TestRealClaudeCodeResumesItsCopyInADesksSandbox(t *testing.T) {
	claude := realResumeClaude(t)
	useRealClaudeVersion(t, claude)
	w := newResumeSandboxWorld(t, keyApproval(realResumeKey))
	if w.refused {
		return
	}
	r := &realResume{t: t, claude: claude, root: w.base, home: homeDir, desk: w.own, folder: w.root, project: w.project,
		hooksLog: filepath.Join(w.own, "hooks.jsonl"), model: newStandInModel(t), wrap: []string{"/usr/bin/sandbox-exec", "-f", w.profile}}
	scratch := filepath.Join(w.own, "tmp") // the desk's own to write
	resumeMust(t, os.MkdirAll(scratch, 0o700))
	r.settingsDir = scratch // the row's settings file, where the desk's profile lets its Claude Code read it
	copy, before := filepath.Join(w.project, resumeTestID+".jsonl"), resumeFileSum(t, w.source)
	copied := resumeFileSum(t, copy)
	r.print(resumeTestID, nil, "Smolcorp started you again; the sandboxed prompt R1A-SANDBOX.", "TMPDIR="+scratch)
	forks := r.forks(resumeTestID)
	if len(forks) != 1 {
		t.Fatalf("forks beside the copy: %q", forks)
	}
	if written, _ := os.ReadFile(filepath.Join(w.project, forks[0]+".jsonl")); !strings.Contains(string(written), "R1A-SANDBOX") {
		t.Errorf("the fork lacks the prompt after --:\n%s", written)
	}
	if resumeFileSum(t, copy) != copied || resumeFileSum(t, w.source) != before {
		t.Error("the copy or the account's conversation changed")
	}
}

func resumeFileSum(t *testing.T, path string) [32]byte {
	t.Helper()
	data, err := os.ReadFile(path)
	resumeMust(t, err)
	return sha256.Sum256(data)
}
