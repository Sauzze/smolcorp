package desktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Sauzze/smolcorp/internal/gm"
)

// The hook is `smolcorp hook [--port N] [agent]`, which every agent runs at each step
// of a session: the counterpart of the Mac app's report.sh, built in because
// Windows has no bash or curl. The event JSON arrives on stdin and is passed
// on as it is, with headers for the agent, the time the event was raised,
// the session's tab (see Tab), and the folder the agent was started in, where
// the agent says: the event's cwd follows the agent into subfolders. The key
// is a desk's own (hookkeys.go): on a Mac asked of the core (deskmarkers.go),
// elsewhere from its start. Else it is the owner's sessions', read from its
// file: never on a command line.
//
// A headless claude run, one with no terminal at all, reports in only when
// whoever started it sets SMOLCORP_HEADLESS=1: its tab is then
// headless:<session id>, which the app never matches to a terminal tab, and
// the pid of the agent's process goes with it, so the app can tell when it
// has gone without waiting for an event, and the folder it was launched
// from, where the launcher says in SMOLCORP_PARENT_FOLDER: the working folder
// of the employee who hired it.
//
// It never blocks or fails the session. If the app isn't running, the event
// is simply dropped. An event it drops before sending it has a reason, which
// it says (hookdrop.go).

const (
	hookKeyHeader = "X-AgentDeck-Token"
	hookTimeout   = 2 * time.Second
	// The wait for the one note a desk's hook posts when its send got no answer: it goes to the app that just didn't
	// answer, so it is kept short. The hook's worst case is then hookTimeout and this (Gemini CLI waits for each of
	// its hooks, 5 s at most, and on Windows the hook starts through PowerShell).
	hookNoAnswerNoteTimeout = time.Second
	// Far more than any event; a runaway stdin is cut off here.
	maxEventSize = 64 << 20
	// Under the deck's limit on a request, 1 MiB. A bigger event, such as a
	// tool's whole output, is trimmed to fit rather than lost: see trimmedEvent.
	mostSent    = 900 << 10
	longestText = 4096
)

// testSupportVariable is a test copy's support folder, which a test copy's
// hire's start script exports (hirestart.go), as the guard and `smolcorp gm`
// read it.
const testSupportVariable = "SMOLCORP_TEST_SUPPORT_DIR"

// hookKeyFor is the key a hook sends to the Smolcorp on port: its desk's own when it runs in a desk (deskHook), and
// then never the file's, which stays the owner's own sessions'. On a Mac a desk's own comes only from the core
// (gm.KeyFromCore's `hook`), never from the environment; elsewhere it is its start's. Else the file's, in the folder
// supportFor decides for that port (clisupport.go): a test copy's own, in the folder SMOLCORP_TEST_SUPPORT_DIR names,
// so a test copy's hire never reads the real app's key, nor reports with it; the office's, for the office's port,
// unless the folder's record says its office is on another; the office's for a port of its own, once the Smolcorp there
// proved it is that office (officeProofRefusal), the folder this home finds or another office's named
// (RT126CLISUPPORTR1 N1). Never through a link, nor as a key of another folder's by another name (keyFileRefusal). Any
// other mix reads nothing.
func hookKeyFor(port int, getenv func(string) string, read func(string) ([]byte, error)) (string, error) {
	if gm.KeyFromCore != nil && deskHook(getenv) {
		return gm.KeyFromCore(port, gm.KindHook, deskStartID(getenv))
	}
	if key := strings.TrimSpace(getenv(hookKeyEnvironment)); key != "" {
		return key, nil
	}
	dir, test, err := supportFor(port, getenv)
	if err != nil {
		return "", err
	}
	file, office := hookKeyFile, officeFolder()
	if test || !isSupportFolder(dir, office) {
		// A test copy's folder, or another office's named from this home (supportFor): its own key, never this home's.
		file = filepath.Join(dir, "hook-key")
	}
	switch {
	case test:
		// A test copy's own key, its folder decided for this very port.
	case port == portFromEnvironment(""):
		if other, ok := officeOnAnotherPort(dir); ok {
			return "", fmt.Errorf("this folder is the office's on port %d, so its key never goes to port %d", other, port)
		}
	default:
		if err := officeProofRefusal(port, dir); err != nil {
			return "", err
		}
	}
	if test || port != portFromEnvironment("") {
		if err := keyFileRefusal(file, keyFoldersBeside(test, dir, office)...); err != nil {
			return "", err
		}
	}
	key, err := read(file)
	return strings.TrimSpace(string(key)), err
}

// hookClient is the client a hook sends the key hookKeyFor gave to the Smolcorp on port with: base, unless that key is
// an office's for a port of its own (its folder's, as supportFor decides it), and then one each of whose connections
// proves first, over itself, that the Smolcorp there is that office (provingClient, RT126CLISUPPORTR2 O1′). A desk's
// own key (deskHook), a test copy's and the office's on its own port go as before.
func hookClient(port int, getenv func(string) string, base *http.Client) *http.Client {
	if deskHook(getenv) || port == portFromEnvironment("") {
		return base
	}
	dir, test, err := supportFor(port, getenv)
	if err != nil || test {
		return base
	}
	return provingClient(port, dir, base)
}

// hookToCore is a client that waits timeout, and sends on a connection only once the core holds its other end
// (gm.DialCore). A connection it lets go is said as no answer (dropSendFailed).
func hookToCore(timeout time.Duration) *http.Client {
	return &http.Client{Timeout: timeout, Transport: &http.Transport{Proxy: nil, DialContext: gm.DialCore(gm.KindHook)}}
}

// RunHook always returns 0: a hook that fails would hold up the agent.
func RunHook(args []string) int {
	agent := string(Claude)
	port := Port
	// The port the command names, else SMOLCORP_PORT and the default, as Port
	if len(args) >= 2 && args[0] == "--port" {
		if n, err := strconv.Atoi(args[1]); err == nil && n >= 1024 && n <= 65535 {
			port = n
		}
		args = args[2:]
	}
	if len(args) > 0 {
		agent = args[0]
	}
	event, _ := io.ReadAll(io.LimitReader(os.Stdin, maxEventSize))
	// A coding agent Smolcorp runs for a ✨ summary is no session of a desk's: not sent, by design, and no drop.
	if os.Getenv(summaryRunVariable) == "1" {
		return 0
	}
	runHook(agent, port, trimmedEvent(event), hookTab, os.Stderr)
	return 0
}

// runHook sends event to the app on port for agent, its tab named by tabOf, and returns "" once sent; else the
// reason it was dropped (hookdrop.go), which a desk's hook posts to the app with its own key, and any other writes
// to stderr, one line. It waits at most twice: for the send (hookTimeout), then for one note (hookTimeout for a drop
// before the send, which then isn't made; hookNoAnswerNoteTimeout after a send that got no answer).
func runHook(agent string, port int, event []byte, tabOf func(Agent, []byte) (string, string, bool), stderr io.Writer) string {
	// A sandboxed plain hire's hook has no key: its launcher's relay sends the event on (hookrelay.go).
	client, address := &http.Client{Timeout: hookTimeout}, fmt.Sprintf("http://127.0.0.1:%d/hook", port)
	notes, relay := &http.Client{Timeout: hookTimeout}, hookRelayFor(os.Getenv)
	key, deskKey := "", deskHook(os.Getenv)
	drop := func(reason, tab string) string {
		note, err := hookDropNote(port, key, reason, agent, tab)
		// A desk with no key (its core refused, or didn't answer) has none to sign a note with: said here alone.
		if !deskKey || key == "" || err != nil || !sendableHeader(key) {
			fmt.Fprintln(stderr, hookDropLine(reason))
			return reason
		}
		if response, err := notes.Do(note); err == nil {
			response.Body.Close()
		}
		return reason
	}
	if relay != "" {
		client, address = hookRelayClient(relay), "http://relay"+hookRelayPath
	} else {
		var err error
		if key, err = hookKeyFor(port, os.Getenv, os.ReadFile); err != nil || key == "" {
			return drop(dropNoKey, "")
		}
		client = hookClient(port, os.Getenv, client)
		if deskKey && gm.CoreHolds != nil {
			// A desk's key the core handed over goes on a connection the core holds, and nowhere else: the event's
			// and its note's. While the core is down another program can listen on its port (RTGMHANDR2 N2).
			client, notes = hookToCore(hookTimeout), hookToCore(hookTimeout)
		}
	}
	request, err := http.NewRequest(http.MethodPost, address, bytes.NewReader(event))
	if err != nil {
		return drop(dropBadRequest, "")
	}
	request.Header.Set("Content-Type", "application/json")
	if key != "" {
		request.Header.Set(hookKeyHeader, key)
	}
	request.Header.Set("X-AgentDeck-Agent", agent)
	request.Header.Set("X-AgentDeck-At", strconv.FormatInt(time.Now().UnixMilli(), 10))
	tab, tty, send := tabOf(Agent(agent), event)
	if !send {
		if headlessRequested(Agent(agent)) {
			return drop(dropHeadlessID, tab)
		}
		return drop(dropNoTab, tab)
	}
	if strings.HasPrefix(tab, "headless:") {
		request.Header.Set("X-AgentDeck-PID", strconv.Itoa(headlessAgentPID()))
		if parent := os.Getenv("SMOLCORP_PARENT_FOLDER"); parent != "" && strings.IndexFunc(parent, unicode.IsControl) < 0 {
			request.Header.Set("X-AgentDeck-Parent", parent)
		}
	} else if tab == "" && headlessRequested(Agent(agent)) {
		// Asked to report as headless with an ID that can't be believed: as
		// report.sh, nothing is sent rather than a session the app would place
		// by its folder.
		return drop(dropHeadlessID, tab)
	}
	request.Header.Set("X-AgentDeck-Tab", tab)
	if tty != "" {
		request.Header.Set("X-AgentDeck-TTY", tty)
	}
	request.Header.Set("X-AgentDeck-Project", startFolderFromEnvironment())
	if billing := hookBilling(os.Getenv); billing != "" {
		request.Header.Set("X-AgentDeck-Billing", billing)
	}
	// A header Go's client would refuse to send, from a variable or the command line (a line break in it, say):
	// said, rather than lost as the send fails.
	for _, values := range request.Header {
		if slices.ContainsFunc(values, func(v string) bool { return !sendableHeader(v) }) {
			return drop(dropBadHeader, tab)
		}
	}
	// No answer (the app didn't answer in time, or couldn't be reached): said, as a drop is, with one short note. An
	// answer, whatever it is, the app has counted itself (hookdrop.go). The owner's own sessions' hook (no desk key, no
	// relay) says nothing: the app being quit is their usual state, and nothing would count the line.
	response, err := client.Do(request)
	if err != nil {
		if !deskKey && relay == "" {
			return dropSendFailed
		}
		notes.Timeout = hookNoAnswerNoteTimeout
		return drop(dropSendFailed, tab)
	}
	response.Body.Close()
	return ""
}

// sendableHeader is whether Go's client sends value as a header's: no control character but a tab (as
// httpguts.ValidHeaderFieldValue).
func sendableHeader(value string) bool {
	return strings.IndexFunc(value, func(r rune) bool { return r < ' ' && r != '\t' || r == 0x7f }) < 0
}

// startFolderFromEnvironment is the folder the agent was started in, from the
// variable the agent sets for its hooks, or "".
func startFolderFromEnvironment() string {
	if folder := os.Getenv("CLAUDE_PROJECT_DIR"); folder != "" {
		return folder
	}
	return os.Getenv("GEMINI_PROJECT_DIR")
}

// hookTab is the session's tab, and whether to send the event at all: on a Mac
// by the Mac app's rules (macHookTab), with the tty they find, sent as
// report.sh sends it; elsewhere from the environment alone.
func hookTab(agent Agent, event []byte) (tab, tty string, send bool) {
	if runtime.GOOS == "darwin" {
		return macHookTab(agent, event, os.Getenv, psProcess, os.Getppid())
	}
	return tabFromEnvironment(agent, event), "", true
}

// tabFromEnvironment names the session's tab from the variables the launcher
// and the terminals set, or "" when there is none to drive. With none, a
// claude run that says it is headless is named by the event's session ID.
func tabFromEnvironment(agent Agent, event []byte) string {
	tab := terminalTabFromEnvironment(agent)
	if tab == "" && headlessRequested(agent) {
		if id := sessionIDOf(event); headlessID.MatchString(id) {
			return "headless:" + id
		}
	}
	return tab
}

// headlessID is the only shape of session ID believed in a headless tab, so
// that one can never carry anything else into a header.
var headlessID = regexp.MustCompile(`^[A-Za-z0-9-]+$`)

// headlessRequested is whether the run was started with SMOLCORP_HEADLESS=1.
// Only claude's runs are taken as headless: the others find their tabs
// their own way.
func headlessRequested(agent Agent) bool {
	return agent == Claude && os.Getenv("SMOLCORP_HEADLESS") == "1"
}

// sessionIDOf reads the event's session_id, or "".
func sessionIDOf(event []byte) string {
	var fields struct {
		SessionID string `json:"session_id"`
	}
	json.Unmarshal(event, &fields)
	return fields.SessionID
}

// headlessAgentPID is the pid of the agent the hook reports for: the nearest
// claude up the process tree, where that can be read cheaply; with none, the
// nearest node, running it, as a node further up may be whatever started the
// run, and outlive it; else the process that ran the hook. The tree is read in
// the hook's own process, with no ps on a Mac either (agentParent).
func headlessAgentPID() int {
	return nearestAgent(os.Getppid(), agentParent)
}

// nearestAgent walks up from pid by parent, as headlessAgentPID says.
func nearestAgent(pid int, parentOf func(int) (int, string, bool)) int {
	start, node := pid, 0
	for steps := 0; pid > 1 && steps < 32; steps++ {
		next, name, ok := parentOf(pid)
		if !ok {
			break
		}
		switch strings.ToLower(name) {
		case "claude":
			return pid
		case "node":
			if node == 0 {
				node = pid
			}
		}
		pid = next
	}
	if node != 0 {
		return node
	}
	return start
}

// terminalTabFromEnvironment is the tab named by the launcher's or a
// terminal's variables, or "".
func terminalTabFromEnvironment(agent Agent) string {
	// Codex runs its hooks in a shared background service, which keeps the
	// variables of whichever terminal started it: they name the wrong tab.
	// The app finds Codex's launcher by folder instead.
	if agent == Codex {
		return ""
	}
	// Agents started before the app was Smolcorp carry the old name
	for _, name := range []string{"SMOLCORP_SESSION", "SAUZZEDECK_SESSION"} {
		if id := os.Getenv(name); id != "" {
			return "launcher:" + id
		}
	}
	if pane := os.Getenv("TMUX_PANE"); pane != "" {
		socket, _, _ := strings.Cut(os.Getenv("TMUX"), ",")
		return "tmux:" + pane + "@" + socket
	}
	if pane := os.Getenv("WEZTERM_PANE"); pane != "" {
		return "wezterm:" + pane + "@" + os.Getenv("WEZTERM_UNIX_SOCKET")
	}
	if window := os.Getenv("KITTY_WINDOW_ID"); window != "" {
		if socket := os.Getenv("KITTY_LISTEN_ON"); socket != "" {
			return "kitty:" + window + "@" + socket
		}
	}
	return ""
}

// trimmedEvent is an event small enough for the deck to take. One over mostSent
// loses the tool's output, which the deck never shows, and has each text
// longer than longestText shortened: what the office shows, as the file a
// tool reads or the command it runs, is in the first of it.
func trimmedEvent(event []byte) []byte {
	if len(event) <= mostSent {
		return event
	}
	decoder := json.NewDecoder(bytes.NewReader(event))
	decoder.UseNumber()
	var fields map[string]any
	if decoder.Decode(&fields) != nil {
		return event
	}
	delete(fields, "tool_response")
	out, err := json.Marshal(shortened(fields))
	if err != nil {
		return event
	}
	return out
}

func shortened(value any) any {
	switch v := value.(type) {
	case map[string]any:
		for key, inner := range v {
			v[key] = shortened(inner)
		}
	case []any:
		for i, inner := range v {
			v[i] = shortened(inner)
		}
	case string:
		if runes := []rune(v); len(runes) > longestText {
			return string(runes[:longestText]) + "..."
		}
	}
	return value
}

// hookBilling is how the agent pays, from its environment, for ⓘ Info's card, as report.sh says it: "cloud" with
// Bedrock, Vertex or Foundry, "api-key" with a key or token, else "". Only whether one is set, never what it is.
func hookBilling(getenv func(string) string) string {
	switch {
	case getenv("CLAUDE_CODE_USE_BEDROCK")+getenv("CLAUDE_CODE_USE_VERTEX")+getenv("CLAUDE_CODE_USE_FOUNDRY") != "":
		return billingCloud
	case getenv("ANTHROPIC_API_KEY")+getenv("ANTHROPIC_AUTH_TOKEN") != "":
		return billingAPIKey
	}
	return ""
}
