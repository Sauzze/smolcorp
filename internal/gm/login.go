package gm

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Sauzze/smolcorp/internal/claudeenv"
)

// `smolcorp gm login` (1.26, SK2): a General Manager you start yourself in a terminal gets its token only when you
// click Allow in Smolcorp's own window, after checking that the code printed here is the one the window shows (the
// owner's B3). No file holds the token: the app hands it to this process once, and this process starts the GM with it
// in the GM's environment alone ($SMOLCORP_GM_TOKEN), where every `smolcorp gm` the GM runs finds it. The token is
// never printed. Each login gets a new token, so one an earlier start held stops working. A login the owner had
// Smolcorp remember (1.26.6) is let in without a click, and says so instead of a code.
//
// On a Mac (TokenFromCore set) no environment holds it (DSGMTOKENENV §3.2): the Allow makes this process the GM's root,
// and its answer is the start's id (startID), not the token. The GM gets only that marker ($SMOLCORP_GM_START), and
// each `smolcorp gm` it runs asks the core for the token (handover.go).
//
//	smolcorp gm login                  ask, then start `claude` here as the GM
//	smolcorp gm login -- <command…>    ask, then start that command instead
//	smolcorp gm login --tmux <session> [-- <command…>]
//	                                   the same, in a new detached tmux session of yours (`smolcorp tmux`), whose code
//	                                   you see by attaching to it: nothing is allowed for you
//
// AskForKey is the asking itself, which `smolcorp demo` uses too (desktop/demooffice.go).

// terminalAskPath is the app's route for a terminal's ask (desktop/terminalask.go).
const terminalAskPath = "/terminal/ask"

// The kinds of key a terminal asks for: the GM's token, or a tool's key (smolcorp demo, status and desks).
const (
	AskGM   = "gm"
	AskTool = "tool"
)

// gmLoginCommand is what login starts when it's given no command.
var gmLoginCommand = []string{"claude"}

// askPatience is how long a terminal waits for your answer: a little longer than the app keeps an ask.
var askPatience = 4 * time.Minute

// askPollWait is how long one wait for the answer lasts at most, the app's own wait and some.
var askPollWait = 30 * time.Second

// startGM replaces this process with the GM's command, its environment given: a variable, for the tests.
var startGM = execGM

// CheckProgram is why the program found for a command's first word mustn't start, or nil: the check every agent
// Smolcorp starts goes through (desktop/agentcheck.go, SG2), which cmd/smolcorp puts here, as this package can't
// import desktop. A hire can write the folders PATH looks in, so the claude found there may be whatever it left
// (RMSY126k nit 6). Unset, login starts nothing.
var CheckProgram func(word, program string) error

// checkLoginProgram is why login mustn't start program, found for word, in plain words, or nil.
func checkLoginProgram(word, program string) error {
	if CheckProgram == nil {
		return &Error{Code: exitApp, Msg: "this smolcorp can't check the program it would start, so your General Manager wasn't started."}
	}
	if err := CheckProgram(word, program); err != nil {
		return &Error{Code: exitApp, Msg: err.Error() + " Your General Manager wasn't started."}
	}
	return nil
}

// AskForKey asks the Smolcorp on this computer for a key of kind (AskGM or AskTool), says in out the code to check and
// where, and waits for your answer. The key is returned, never printed.
func AskForKey(env Env, kind, folder string, out io.Writer) (string, error) {
	return askForKey(env, kind, folder, nil, out, false)
}

// AskForGM is `smolcorp gm login`'s ask: a General Manager's, which also says what the login will start (loginClaims),
// so a Smolcorp that remembers this General Manager can let it in without a click (desktop/gmremember.go). Then out
// says so instead of a code, once the answer lets it in. With start (on a Mac, TokenFromCore set), what it returns is the GM's start id, never the
// token, whether a click or the remembered grant let it in: this process is then the GM's root, and the GM it starts
// asks the core for the token (handover.go). Without, the token.
func AskForGM(env Env, folder string, command []string, out io.Writer, start bool) (string, error) {
	return askForKey(env, AskGM, folder, loginClaims(env, command), out, start)
}

// claudeConfigDirEnv is the Claude folder a login's GM uses: the login passes its own on to the GM.
const claudeConfigDirEnv = "CLAUDE_CONFIG_DIR"

// The most the core takes of a login's claims (desktop/gmremember.go's claimArgsMost and the rest): past any of
// them it reads none.
const (
	claimArgsMost = 64
	claimArgMost  = 4096
	claimAllMost  = 16 << 10
)

// loginClaims is what a login says of itself on its ask, as the core's claimsOf reads it: the command it starts
// (argv, one value per word, in order, never --tmux and its session), the one conversation that command goes on with
// (resume, as ResumeOf finds it, left out when there's none) and its own CLAUDE_CONFIG_DIR (configDir,
// empty when unset). The folder is the ask's already. Past the core's caps it says nothing of itself, nil: the ask
// is then a plain click. An older core reads only kind and folder, and the rest changes nothing there.
func loginClaims(env Env, command []string) url.Values {
	claims := url.Values{"argv": command, "configDir": {env.Getenv(claudeConfigDirEnv)}}
	if id, ok := ResumeOf(command); ok {
		claims.Set("resume", id)
	}
	all := len(claims.Get("resume")) + len(claims.Get("configDir"))
	for _, word := range command {
		if len(word) > claimArgMost {
			return nil
		}
		all += len(word)
	}
	if len(command) > claimArgsMost || all > claimAllMost || len(claims.Get("configDir")) > claimArgMost {
		return nil
	}
	return claims
}

// conversationShape is a conversation's id, as the core checks one (desktop/t3takeover.go's t3SessionShape).
var conversationShape = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// ResumeOf is the conversation a login's command (argv, its program first) goes on with, when it names exactly one,
// as `--resume <id>` or `-r <id>`, an id in a conversation's shape, and never --continue, -c, --fork-session or
// --session-id, an `=` form of them or of --resume, or a short cluster holding c or r (the owner's ruling 5): another
// program can steer "the latest here", and a fork or a set id is another conversation. Else "", false. It is the one
// rule for both sides: a login claims the conversation with it, and the core decides with it what Smolcorp may
// remember (desktop/gmremember.go), so the two always read the same command alike.
func ResumeOf(argv []string) (string, bool) {
	id, named := "", 0
	for i := 1; i < len(argv); i++ {
		word := argv[i]
		switch {
		case word == "--resume" || word == "-r":
			if i+1 == len(argv) {
				return "", false
			}
			id, named, i = argv[i+1], named+1, i+1
		case word == "--continue" || word == "-c" || word == "--fork-session" || word == "--session-id",
			strings.HasPrefix(word, "--resume=") || strings.HasPrefix(word, "--continue=") ||
				strings.HasPrefix(word, "--fork-session=") || strings.HasPrefix(word, "--session-id="),
			len(word) > 2 && word[0] == '-' && word[1] != '-' && strings.ContainsAny(word[1:], "cr"):
			return "", false
		}
	}
	if named != 1 || !conversationShape.MatchString(id) {
		return "", false
	}
	return id, true
}

// rememberedSaid is what a login the core let in without a click says instead of a code, once its answer brings what
// it was let in with: on a Mac the GM's start id, elsewhere the key. A login whose answer gives neither, as when by hand
// was switched off, or the token changed, before it became the GM's root (handover "no"), says only why: nothing was
// let in, and nothing may be left to forget (RT1266R2 O-A1).
const rememberedSaid = appName + " remembers this General Manager: let in without a click (Forget it in Setup).\n"

// askForKey is AskForKey with claims added to the ask's query (none for nil); with start, the answer to an Allow is
// the GM's startID (on a Mac), and a key in its place is an older app's.
func askForKey(env Env, kind, folder string, claims url.Values, out io.Writer, start bool) (string, error) {
	if env.isHire() {
		return "", &Error{Code: exitApp, Msg: "a hire can't ask for a key: only you can, in your own terminal."}
	}
	port, err := env.port()
	if err != nil {
		return "", &Error{Code: exitUsage, Msg: err.Error()}
	}
	c := newClient(fmt.Sprintf("http://127.0.0.1:%d", port), "")
	query := url.Values{"kind": {kind}, "folder": {folder}}
	for name, values := range claims {
		query[name] = values
	}
	data, err := c.Post(terminalAskPath, query, nil)
	if err != nil {
		var e *Error
		if errors.As(err, &e) && e.Status == 404 {
			return "", &Error{Code: exitApp, Msg: appName + " here doesn't take a terminal's ask yet: update it."}
		}
		if errors.As(err, &e) && e.Reason != "" {
			return "", &Error{Code: exitApp, Status: e.Status, Msg: e.Reason}
		}
		return "", err
	}
	var asked struct {
		Ticket     string `json:"ticket"`
		Code       string `json:"code"`
		Where      string `json:"where"`
		Remembered bool   `json:"remembered"`
	}
	if json.Unmarshal(data, &asked) != nil || asked.Ticket == "" || asked.Code == "" {
		return "", &Error{Code: exitApp, Msg: appName + "'s answer to the ask can't be read."}
	}
	// Let in by the General Manager the owner had Smolcorp remember: its ticket holds the answer already (the key, or
	// on a Mac the GM's start id, or why its GM gets no token), and there is no code to check. It says so only once
	// that answer lets it in (rememberedSaid).
	if !asked.Remembered {
		fmt.Fprintf(out, "%s asks you in %s.\nCheck that it shows this code: %s\nThen click Allow there. Waiting…\n", appName, asked.Where, asked.Code)
	}
	deadline := time.Now().Add(askPatience)
	for time.Now().Before(deadline) {
		data, err := c.Get(terminalAskPath, url.Values{"ticket": {asked.Ticket}}, askPollWait)
		if err != nil {
			var e *Error
			if errors.As(err, &e) && e.Status == 404 {
				return "", &Error{Code: exitApp, Msg: "the ask ran out before an answer. Run this again when you're at Smolcorp's window."}
			}
			return "", err
		}
		var answer struct {
			State   string `json:"state"`
			Key     string `json:"key"`
			StartID string `json:"startID"`
			// A Mac's core that couldn't make the login's process the GM's root says so: "no", and why.
			Handover string `json:"handover"`
			Why      string `json:"why"`
		}
		if json.Unmarshal(data, &answer) != nil {
			return "", &Error{Code: exitApp, Msg: appName + "'s answer can't be read."}
		}
		switch answer.State {
		case "allowed":
			if start {
				if id := validMarker(answer.StartID); id != "" {
					if asked.Remembered {
						fmt.Fprint(out, rememberedSaid)
					}
					return id, nil
				}
				if why := strings.TrimSpace(answer.Why); answer.Handover == "no" && why != "" {
					return "", &Error{Code: exitApp, Msg: truncate(oneLine(why), 300)}
				}
				return "", &Error{Code: exitApp, Msg: handoverOldCore}
			}
			if answer.Key == "" {
				return "", &Error{Code: exitApp, Msg: appName + " allowed it, but sent no key."}
			}
			if asked.Remembered {
				fmt.Fprint(out, rememberedSaid)
			}
			return answer.Key, nil
		case "denied":
			return "", &Error{Code: exitApp, Msg: "you said no in " + appName + "'s window: nothing was given."}
		}
	}
	return "", &Error{Code: exitApp, Msg: "no answer in time. Run this again when you're at Smolcorp's window."}
}

// LoginInTmux starts `smolcorp gm login -- command…` in a new detached tmux session of the owner's called session,
// through `smolcorp tmux` (desktop/ownertmux.go), and says where to see its code: its exit status. cmd/smolcorp puts it
// here, as this package can't import desktop. Unset, --tmux starts nothing.
var LoginInTmux func(session string, command []string, stdout, stderr io.Writer) int

// LoginCommand is the command `smolcorp gm login <words…>` starts, from the words after `gm login`, or false when
// they're a usage error and the login never asks: a leading `--tmux <session>` is dropped, then one leading `--`, and
// the rest is the command, or `claude` when nothing is left. A first word starting with "-" is a usage error. So
// `gm login claude --x -- claude --resume <id>` starts all of `claude --x -- claude --resume <id>`, not what follows
// its second `--`. Whoever reads a login's words from the system parses them with this, and so reads the command
// the login itself starts and says it starts.
func LoginCommand(words []string) ([]string, bool) {
	_, command, wrong := splitLogin(words)
	return command, wrong == ""
}

// splitLogin is LoginCommand with the tmux session too ("" without --tmux), and why the words are a usage error, in
// plain words ("" when they aren't).
func splitLogin(words []string) (session string, command []string, wrong string) {
	if len(words) > 0 && words[0] == "--tmux" {
		if len(words) < 2 || words[1] == "" || strings.HasPrefix(words[1], "-") {
			return "", nil, "--tmux takes the name of the tmux session to start the login in"
		}
		session, words = words[1], words[2:]
	}
	if len(words) > 0 && words[0] == "--" {
		words = words[1:]
	}
	if len(words) == 0 {
		return session, slices.Clone(gmLoginCommand), ""
	}
	if strings.HasPrefix(words[0], "-") {
		return "", nil, fmt.Sprintf("login takes no option %q: put the command to start after --", words[0])
	}
	return session, words, ""
}

// runLogin is `smolcorp gm login [--tmux <session>] [-- command…]`.
func runLogin(args []string, env Env, stdout, stderr io.Writer) int {
	session, command, wrong := splitLogin(args)
	if wrong != "" {
		return usageError(stderr, wrong)
	}
	for _, name := range []string{tokenEnv, startEnv} {
		if strings.TrimSpace(env.Getenv(name)) != "" {
			return finish(&Error{Code: exitUsage, Msg: "$" + name + " is set already: this is a GM's environment. Start a new terminal for login."}, stderr)
		}
	}
	if session != "" {
		if env.isHire() {
			return finish(&Error{Code: exitApp, Msg: "a hire can't ask for a key: only you can, in your own terminal."}, stderr)
		}
		if LoginInTmux == nil {
			return finish(&Error{Code: exitApp, Msg: "this smolcorp has no tmux of its own to start the login in."}, stderr)
		}
		// The login itself, in the session, finds and checks the program, asks, and waits for your Allow. It runs
		// `gm login -- command…`, the same words, so what it says of itself on its ask is this command, never --tmux.
		return LoginInTmux(session, command, stdout, stderr)
	}
	program, err := exec.LookPath(command[0])
	if err != nil {
		return finish(&Error{Code: exitUsage, Msg: fmt.Sprintf("can't find %s to start as the GM.", command[0])}, stderr)
	}
	// Checked before the ask, so you aren't asked for a token nothing will use, and again just before the start: the
	// program may have changed while you answered.
	if err := checkLoginProgram(command[0], program); err != nil {
		return finish(err, stderr)
	}
	folder, _ := os.Getwd()
	// On a Mac the answer is the GM's startID, its marker; elsewhere the token, for the GM's environment.
	handover := TokenFromCore != nil
	given, err := AskForGM(env, folder, command, stdout, handover)
	if err != nil {
		return finish(err, stderr)
	}
	name := startEnv
	if !handover {
		if given, err = validToken(given); err != nil {
			return finish(err, stderr)
		}
		name = tokenEnv
	}
	if err := checkLoginProgram(command[0], program); err != nil {
		return finish(err, stderr)
	}
	fmt.Fprintf(stdout, "Allowed. Starting %s as your General Manager.\n", strings.Join(command, " "))
	// Never the markers of a Claude Code session this terminal is in (claudeenv, ENVSCRUB1): the GM is a session of its own.
	environment := append(withoutVar(withoutVar(claudeenv.Scrub(os.Environ()), tokenEnv), startEnv), name+"="+given)
	if err := startGM(program, command, environment); err != nil {
		return finish(&Error{Code: exitApp, Msg: fmt.Sprintf("couldn't start %s: %v", command[0], err)}, stderr)
	}
	return exitOK
}

// withoutVar is the environment without name.
func withoutVar(environment []string, name string) []string {
	kept := make([]string, 0, len(environment))
	for _, entry := range environment {
		if !strings.HasPrefix(entry, name+"=") {
			kept = append(kept, entry)
		}
	}
	return kept
}
