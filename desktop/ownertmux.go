//go:build !windows

package desktop

import (
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// `smolcorp tmux <args…>` (FXTMUXHAND): Smolcorp's bundled tmux, for the owner's own sessions, run by hand. The bundled
// tmux is guarded (third_party/tmux/guard.patch): run as it is, with no SMOLCORP_TMUX_SERVER, it stops before it
// connects. This command tells it what the core tells it:
//   - a start (a call that may start a server, when no server is at its socket yet): "off", for that call alone. It
//     reads no start file (-f /dev/null): its first commands take the guard variable out of the new server's
//     environment (tmuxServerStart), and only then source your start files (tmux's own, or the -f ones you gave), so
//     "off" reaches nothing they start, nor any pane (FXTMUXHANDR1 N1). The server and its first pane get your
//     environment, as hireEnvironment leaves it (no TMUX, no Smolcorp session or key);
//   - any other call (an attach, a new session on a running server, a one-shot command): "unchecked:" and the
//     sandboxed desks' servers (clientGuard), through attachClient, so it can never talk to a desk's server, whatever a
//     link leads it to.
// It uses tmux's own folder alone, as the desks' profile keeps them out of it (ownerTmuxFolder), for every call: a
// desk can't make, link or bind anything there, nor hold tmux's start lock (<socket>.lock) past this command's look
// (FXTMUXHANDR1 B1). Its socket is worked out here as tmux would (-S, else -L, else $TMUX's, else "default"), and
// handed to tmux with -S, spelt in that folder, so the place checked is the place used. It refuses:
//   - a socket anywhere else (-S or $TMUX), or a link there, which could lead anywhere;
//   - a socket of Smolcorp's own: a sandboxed desk's (deskSocketParent, and any spelling of one), the support
//     folder's, or one named smolcorp-… (a plain hire's or the team grid's: `smolcorp attach` shows those);
//   - to run inside a desk: a hire's key, a desk's hook key or the GM's token in its environment, or, on a Mac, this
//     process in a sandbox. A desk has no business with tmux of its own, and a server started there would keep the key.

// ownerTmuxUsage is what `smolcorp tmux` says when its words can't be read.
const ownerTmuxUsage = "usage: smolcorp tmux [-L name | -S socket in tmux's own folder] [tmux's own words…]"

// ownerTmuxOnly is what `smolcorp tmux` says of a socket outside tmux's own folder.
const ownerTmuxOnly = "smolcorp tmux only uses tmux's own folder: use -L <name>"

// ownerTmuxFlags are tmux's own options (tmux 3.8's getopt string), each one that takes a value with a colon after it.
const ownerTmuxFlags = "2c:CDdf:hlL:NqS:T:uUvV"

// tmuxCommandTable is tmux 3.8's commands, in its own order (cmd.c's cmd_table), each with its alias if it has one:
// tmux finds a command by them (tmuxCommandNamed).
var tmuxCommandTable = []string{
	"attach-session attach", "bind-key bind", "break-pane breakp", "capture-pane capturep", "choose-buffer", "choose-client",
	"choose-tree", "clear-history clearhist", "clear-prompt-history clearphist", "clock-mode", "command-prompt", "confirm-before confirm",
	"copy-mode", "customize-mode", "delete-buffer deleteb", "detach-client detach", "display-menu menu", "display-message display",
	"display-popup popup", "display-panes displayp", "find-window findw", "has-session has", "if-shell if", "join-pane joinp",
	"kill-pane killp", "kill-server", "kill-session", "kill-window killw", "last-pane lastp", "last-window last",
	"link-window linkw", "list-buffers lsb", "list-clients lsc", "list-commands lscm", "list-keys lsk", "list-panes lsp",
	"list-sessions ls", "list-windows lsw", "load-buffer loadb", "lock-client lockc", "lock-server lock", "lock-session locks",
	"move-pane movep", "move-window movew", "new-pane newp", "new-session new", "new-window neww", "next-layout nextl",
	"next-window next", "paste-buffer pasteb", "pipe-pane pipep", "previous-layout prevl", "previous-window prev", "refresh-client refresh",
	"rename-session rename", "rename-window renamew", "resize-pane resizep", "resize-window resizew", "respawn-pane respawnp", "respawn-window respawnw",
	"rotate-window rotatew", "run-shell run", "save-buffer saveb", "select-layout selectl", "select-pane selectp", "select-window selectw",
	"send-keys send", "send-prefix", "server-access", "set-buffer setb", "set-environment setenv", "set-hook",
	"set-option set", "set-window-option setw", "show-buffer showb", "show-environment showenv", "show-hooks", "show-messages showmsgs",
	"show-options show", "show-prompt-history showphist", "show-window-options showw", "source-file source", "split-window splitw", "start-server start",
	"suspend-client suspendc", "swap-pane swapp", "swap-window swapw", "switch-client switchc", "switch-mode", "unbind-key unbind",
	"unlink-window unlinkw", "wait-for wait",
}

// ownerTmuxStarts are the commands that start a server in tmux 3.8 (CMD_STARTSERVER).
var ownerTmuxStarts = []string{"attach-session", "list-commands", "list-keys", "new-session", "start-server"}

// ownerTmuxConf is where tmux reads its start files from when no -f is given: the bundled tmux's own TMUX_CONF, in its
// order. scripts/build-tmux.sh gives tmux --prefix=/usr/local and no --sysconfdir, and tmux's configure then makes its
// sysconfdir /etc, not /usr/local/etc (FXTMUXHANDR2 B1: that one is a desk's to write, the bundled tmux never reads it,
// and a start would source it outside any sandbox).
var ownerTmuxConf = []string{"/etc/tmux.conf", "~/.tmux.conf", "$XDG_CONFIG_HOME/tmux/tmux.conf", "~/.config/tmux/tmux.conf"}

// desksTmuxBase is the folder tmux's own folder (tmux-<uid>) is in, as the core keeps the desks out of it: tmux's
// default, /tmp. The core works its folder out from its own TMUX_TMPDIR (tmuxSocketFolder), which the Mac app hands it
// from its own environment, and a Mac app opened from the Dock, Finder or at login has none. `smolcorp tmux` can't
// see the core's, so it takes the default, and refuses a TMUX_TMPDIR of yours that names anywhere else
// (ownerTmuxFolder). A variable, for the tests.
var desksTmuxBase = "/tmp"

// ownerTmuxRefusedKeys are the variables only a desk has: a hire's key, a desk's hook key, the GM's token, and on a
// Mac the markers in their place (gmhandover.go, deskroots.go).
var ownerTmuxRefusedKeys = []string{hireKeyEnvironment, hookKeyEnvironment, "SMOLCORP_GM_TOKEN", gmStartEnvironment,
	hireStartEnvironment, hookStartEnvironment}

// inASandbox says whether this process runs in a sandbox (a desk's), and whether that could be told at all. A
// variable, for the tests.
var inASandbox = thisProcessSandboxed

// ownerTmuxCall is what `smolcorp tmux` runs, not started yet, and whether it's a start (guard "off").
type ownerTmuxCall struct {
	run   attaching
	start bool
}

// RunTmux is `smolcorp tmux`, on the terminal it runs in: tmux's exit status, or 1 with why on stderr (2: its words).
func RunTmux(args []string) int { return runOwnerTmux(args, os.Stdin, os.Stdout, os.Stderr) }

func runOwnerTmux(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	status, _ := runOwnerTmuxCall(args, stdin, stdout, stderr)
	return status
}

// runOwnerTmuxCall is runOwnerTmux, and whether the call it ran was a start (guard "off").
func runOwnerTmuxCall(args []string, stdin io.Reader, stdout, stderr io.Writer) (status int, start bool) {
	// Its folder, as every command's (clisupport.go); `smolcorp gm login --tmux` comes this way too.
	call, err := ownerTmuxCall{}, useSupportFolderFor(Port, os.Getenv)
	if err == nil {
		call, err = ownerTmuxCommand(args, os.Getenv)
	}
	if err != nil {
		fmt.Fprintln(stderr, "smolcorp tmux:", err)
		if errors.Is(err, errOwnerTmuxWords) {
			return 2, false
		}
		return 1, false
	}
	defer call.run.done()
	call.run.cmd.Stdin, call.run.cmd.Stdout, call.run.cmd.Stderr = stdin, stdout, stderr
	return runAttached("smolcorp tmux", call.run.cmd, nil), call.start
}

// errOwnerTmuxWords is words `smolcorp tmux` can't read.
var errOwnerTmuxWords = errors.New(ownerTmuxUsage)

// ownerTmuxCommand is the tmux call args ask for, with getenv as this process's environment, or why there is none.
func ownerTmuxCommand(args []string, getenv func(string) string) (ownerTmuxCall, error) {
	if why := insideADesk(getenv); why != "" {
		return ownerTmuxCall{}, errors.New(why)
	}
	flags, label, path, files, commands, err := ownerTmuxWords(args)
	if err != nil {
		return ownerTmuxCall{}, err
	}
	program := bundledTmux()
	if program == "" {
		return ownerTmuxCall{}, errors.New("this Smolcorp has no tmux of its own here: use your own tmux")
	}
	socket, err := ownerTmuxSocket(label, path, getenv)
	if err != nil {
		return ownerTmuxCall{}, err
	}
	words := append([]string{"-S", socket}, flags...)
	if !startsAServer(commands) || serverAt(socket) {
		run, err := attachClient(program, tmuxUnchecked, append(words, commands...)...)
		return ownerTmuxCall{run: run}, err
	}
	if len(commands) == 0 {
		commands = []string{"new-session"} // tmux's own default command
	}
	env := withTmuxGuard(hireEnvironment(), "off")
	startFiles, err := ownerTmuxStartFiles(files, env)
	if err != nil {
		return ownerTmuxCall{}, err
	}
	if len(startFiles) > 0 {
		commands = append(append(append([]string{"source-file", "-q"}, startFiles...), ";"), commands...)
	}
	words = append(append([]string{"-f", os.DevNull}, words...), tmuxServerStart(commands...)...)
	cmd, cancel := tmuxOwnerStart(program, env, words...)
	return ownerTmuxCall{run: attaching{cmd: cmd, done: cancel}, start: true}, nil
}

// ownerTmuxStartFiles are the start files a start of yours sources once "off" is out of the new server's environment,
// as tmux would read them at its start: files (the -f ones you gave, from this folder), else tmux's own (ownerTmuxConf:
// ~ is HOME, $XDG_CONFIG_HOME is read from env, the start's environment, and a path naming one that isn't set is
// left out, as tmux leaves it out), each once. source-file takes each as a pattern, and a word ending in ; ends a
// command, so a path with any of * ? [ \ ; in it is refused rather than read as something else.
func ownerTmuxStartFiles(files, env []string) ([]string, error) {
	lookup := func(name string) (string, bool) {
		for _, kv := range slices.Backward(env) {
			if value, ok := strings.CutPrefix(kv, name+"="); ok {
				return value, true
			}
		}
		return "", false
	}
	if len(files) == 0 {
		home, _ := lookup("HOME")
		if home == "" {
			home = homeDir
		}
		for _, conf := range ownerTmuxConf {
			if rest, ok := strings.CutPrefix(conf, "~/"); ok {
				if home == "" {
					continue
				}
				conf = filepath.Join(home, rest)
			} else if rest, ok := strings.CutPrefix(conf, "$XDG_CONFIG_HOME/"); ok {
				config, set := lookup("XDG_CONFIG_HOME")
				if !set {
					continue
				}
				conf = config + "/" + rest
			}
			files = append(files, conf)
		}
	}
	var paths []string
	for _, file := range files {
		path, err := filepath.Abs(file)
		if err != nil || strings.ContainsAny(file, "*?[\\;\x00\n") {
			return nil, fmt.Errorf("tmux can't be handed the start file %q as it is: rename it, or start with -f and another", file)
		}
		if !slices.Contains(paths, path) {
			paths = append(paths, path)
		}
	}
	return paths, nil
}

// insideADesk is why `smolcorp tmux` doesn't run here, inside a desk, or "": a desk's key in getenv, or this process in
// a sandbox (or that not told).
func insideADesk(getenv func(string) string) string {
	for _, name := range ownerTmuxRefusedKeys {
		if strings.TrimSpace(getenv(name)) != "" {
			return "$" + name + " is set: this is a desk's environment, and a desk doesn't run tmux of its own. Run it in your own terminal."
		}
	}
	if sandboxed, known := inASandbox(); !known {
		return "macOS didn't say whether this runs in a sandbox, so it doesn't run. Run it in your own terminal."
	} else if sandboxed {
		return "this runs in a sandbox, as a desk does, and a desk doesn't run tmux of its own. Run it in your own terminal."
	}
	return ""
}

// ownerTmuxWords splits tmux's words into its options (any -L, -S and -f taken out), the -L name and -S path given, the
// -f start files, and its commands. -c (tmux as a login shell) isn't taken: it runs a shell, not tmux.
func ownerTmuxWords(args []string) (flags []string, label, path string, files, commands []string, err error) {
	i := 0
	for ; i < len(args); i++ {
		word := args[i]
		if word == "--" {
			i++
			break
		}
		if len(word) < 2 || word[0] != '-' {
			break
		}
		for j := 1; j < len(word); j++ {
			at := strings.IndexByte(ownerTmuxFlags, word[j])
			if at < 0 || word[j] == ':' {
				return nil, "", "", nil, nil, fmt.Errorf("%w (tmux has no -%c)", errOwnerTmuxWords, word[j])
			}
			if at+1 == len(ownerTmuxFlags) || ownerTmuxFlags[at+1] != ':' {
				flags = append(flags, "-"+string(word[j]))
				continue
			}
			value := word[j+1:]
			if value == "" {
				if i+1 == len(args) {
					return nil, "", "", nil, nil, fmt.Errorf("%w (-%c needs a value)", errOwnerTmuxWords, word[j])
				}
				i++
				value = args[i]
			}
			switch word[j] {
			case 'L':
				label = value
			case 'S':
				path = value
			case 'f':
				files = append(files, value)
			case 'c':
				return nil, "", "", nil, nil, fmt.Errorf("%w (-c runs a shell, not tmux)", errOwnerTmuxWords)
			default:
				flags = append(flags, "-"+string(word[j]), value)
			}
			break
		}
	}
	if label != "" && path != "" {
		return nil, "", "", nil, nil, fmt.Errorf("%w (-L or -S, not both)", errOwnerTmuxWords)
	}
	return flags, label, path, files, args[i:], nil
}

// ownerTmuxLabel is a socket name -L takes: tmux's own folder's file, no folder in it.
var ownerTmuxLabel = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,63}$`)

// ownerTmuxSocket is the socket tmux would use, in tmux's own folder (ownerTmuxFolder), spelt there: path (-S, from
// this folder), else label (-L), else $TMUX's server, else "default". Refused: a path whose folder isn't that one, as
// the disk finds it, a socket of Smolcorp's own (smolcorpSocketWhy), and a link, which could lead anywhere.
func ownerTmuxSocket(label, path string, getenv func(string) string) (string, error) {
	folder, err := ownerTmuxFolder(getenv)
	if err != nil {
		return "", err
	}
	if path == "" && label == "" {
		if s := getenv("TMUX"); s != "" && s[0] != ',' {
			path, _, _ = strings.Cut(s, ",")
		}
	}
	if path != "" {
		abs, err := filepath.Abs(path)
		if err != nil || strings.ContainsAny(path, "\x00\n") {
			return "", fmt.Errorf("%q isn't a socket's path", path)
		}
		if why := smolcorpSocketWhy(abs); why != "" {
			return "", errors.New(why)
		}
		if !samePlace(physical(filepath.Dir(abs)), folder) {
			return "", fmt.Errorf("%s isn't in tmux's own folder, %s. %s", abs, folder, ownerTmuxOnly)
		}
		label = filepath.Base(abs)
	} else {
		if label == "" {
			label = "default"
		}
		if !ownerTmuxLabel.MatchString(label) {
			return "", fmt.Errorf("%q isn't a socket's name (-L): letters, digits, _ . and -", label)
		}
	}
	socket := filepath.Join(folder, label)
	if why := smolcorpSocketWhy(socket); why != "" {
		return "", errors.New(why)
	}
	if info, err := os.Lstat(socket); err == nil && info.Mode()&os.ModeSymlink != 0 {
		return "", fmt.Errorf("%s is a link, which could lead anywhere. %s", socket, ownerTmuxOnly)
	}
	return socket, nil
}

// ownerTmuxFolder is the one folder `smolcorp tmux` uses: tmux's own folder as the desks' profile keeps them out of it,
// spelt as deskPlacesOf spells its TmuxFolder (tmux-<uid> in desksTmuxBase, that parent resolved as the kernel finds
// it), made 0700 if it isn't there and checked yours alone (ownSocketFolder). Your TMUX_TMPDIR, as tmux reads it (unset or empty: /tmp),
// has to name that same parent folder: else the servers you start there would make their own elsewhere, where a desk
// may write, so it's refused.
func ownerTmuxFolder(getenv func(string) string) (string, error) {
	base := physical(desksTmuxBase)
	folder := filepath.Join(base, "tmux-"+strconv.Itoa(os.Getuid()))
	yours := getenv("TMUX_TMPDIR")
	if yours == "" {
		yours = "/tmp"
	}
	if !filepath.IsAbs(yours) || strings.ContainsAny(yours, ":\x00\n") || !samePlace(physical(yours), base) {
		return "", fmt.Errorf("your TMUX_TMPDIR, %q, puts tmux's own folder somewhere else than %s, the one Smolcorp keeps its desks out of. "+
			"smolcorp tmux only uses tmux's own folder: run it with TMUX_TMPDIR unset, or use your own tmux", yours, folder)
	}
	if !ownSocketFolder(folder) {
		return "", fmt.Errorf("tmux's own folder, %s, isn't yours alone, so nothing runs there", folder)
	}
	return folder, nil
}

// smolcorpSocketWhy is why socket, or what it leads to, is Smolcorp's own and refused, or "".
func smolcorpSocketWhy(socket string) string {
	if deskShapedSocket(socket) {
		return "that's where a desk's tmux server is: its window shows it (smolcorp attach <desk>)"
	}
	for _, at := range []string{socket, filepath.Join(physical(filepath.Dir(socket)), filepath.Base(socket)), physical(socket)} {
		if namedLikeAHiresSocket(filepath.Base(at)) {
			return "that's a hire's or the team grid's tmux server, which are Smolcorp's: smolcorp attach shows them"
		}
		for _, folder := range []string{deskSocketParent(), supportDir} {
			if folder != "" && withinPlace(filepath.Dir(at), folder) {
				return "that's in " + folder + ", Smolcorp's own, where no tmux of yours goes"
			}
		}
	}
	return ""
}

// namedLikeAHiresSocket says whether name starts with hireSocketPrefix, in any case and folded as a Mac's volume folds
// names (simple folding: ſ is s, as deskShapedSocket knows), so no spelling of a hire's socket gets past.
func namedLikeAHiresSocket(name string) bool {
	runes, prefix := []rune(name), []rune(hireSocketPrefix)
	return len(runes) >= len(prefix) && strings.EqualFold(string(runes[:len(prefix)]), hireSocketPrefix)
}

// withinPlace says whether folder is place or inside it, as the disk finds them (samePlace) for each folder on the way up.
func withinPlace(folder, place string) bool {
	place = physical(place)
	for at := physical(folder); ; at = filepath.Dir(at) {
		if samePlace(at, place) {
			return true
		}
		if filepath.Dir(at) == at {
			return false
		}
	}
}

// startsAServer says whether commands (tmux's words after its options, ; between two) may start a server: none (tmux's
// default, new-session), or any one of them a start (ownerTmuxStarts), by its name, its alias or a start of its name, as
// tmux finds it (tmuxCommandNamed).
func startsAServer(commands []string) bool {
	if len(commands) == 0 {
		return true
	}
	first := true
	for _, word := range commands {
		if first && slices.Contains(ownerTmuxStarts, tmuxCommandNamed(strings.TrimSuffix(word, ";"))) {
			return true
		}
		first = word == ";" || strings.HasSuffix(word, ";") && !strings.HasSuffix(word, `\;`)
	}
	return false
}

// tmuxCommandNamed is the command tmux takes name for, as tmux 3.8's cmd_find finds it in tmuxCommandTable: an alias, a
// whole name, or the start of one name only. "" for none, or a start of more than one name (tmux refuses it).
func tmuxCommandNamed(name string) string {
	found, ambiguous := "", false
	for _, entry := range tmuxCommandTable {
		command, alias, _ := strings.Cut(entry, " ")
		if alias != "" && alias == name {
			return command
		}
		if !strings.HasPrefix(command, name) {
			continue
		}
		ambiguous = ambiguous || found != ""
		found = command
		if command == name {
			break
		}
	}
	if ambiguous {
		return ""
	}
	return found
}

// serverAt says whether anything is at socket that isn't a stale socket nobody listens on: a server, or a link, or any
// other file. Only with nothing there (or a dead socket tmux removes) is a call a start, told "off". socket is in tmux's
// own folder (ownerTmuxSocket), where no desk makes, links or binds anything, so what this finds stays so for tmux's
// connect.
func serverAt(socket string) bool {
	info, err := os.Lstat(socket)
	if errors.Is(err, os.ErrNotExist) {
		return false
	}
	if err != nil || info.Mode().Type() != os.ModeSocket {
		return true
	}
	conn, err := net.DialTimeout("unix", socket, time.Second)
	if err == nil {
		conn.Close()
		return true
	}
	return !errors.Is(err, syscall.ECONNREFUSED)
}

// ownerLoginSession is a session name `smolcorp gm login --tmux` takes.
var ownerLoginSession = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_-]{0,63}$`)

// StartLoginInTmux is `smolcorp gm login --tmux <session>`: `smolcorp gm login -- command…` in a new detached session of
// that name, on your default tmux server, through `smolcorp tmux` (the same guard, the same refusals), in this folder.
// Its code is shown there: where to look is said on out. Nothing is allowed for you.
func StartLoginInTmux(session string, command []string, out, errOut io.Writer) int {
	if !ownerLoginSession.MatchString(session) {
		fmt.Fprintf(errOut, "smolcorp gm: %q isn't a tmux session name: letters, digits, _ and -\n", session)
		return 2
	}
	self, err := executable()
	if err != nil {
		fmt.Fprintln(errOut, "smolcorp gm: can't tell where this smolcorp is:", err)
		return 1
	}
	folder, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(errOut, "smolcorp gm: can't tell this folder:", err)
		return 1
	}
	// A start sources your start files from its own call (ownerTmuxCommand), and a line tmux can't read in one makes that
	// call end with 1, though the commands after it, the login's session among them, still run (tmux 3.8's
	// cmd-source-file.c). So a start that ends with 1 and left the session there has started the login: tmux has said
	// what it couldn't read, and where to look is said all the same. On a server already running, 1 is tmux's own
	// refusal (a session of that name there already, say), and the login isn't started.
	status, start := runOwnerTmuxCall(loginInTmuxWords(session, folder, self, command), nil, out, errOut)
	if status == 1 && start && runOwnerTmux([]string{"has-session", "-t", "=" + session}, nil, io.Discard, io.Discard) == 0 {
		fmt.Fprintf(errOut, "smolcorp gm: tmux found a line it can't read in a start file of yours (said above), and started session %s all the same.\n", session)
	} else if status != 0 {
		return status
	}
	fmt.Fprintf(out, "Your General Manager's login waits in tmux session %s. Its code is there:\n  smolcorp tmux attach -t %s\n"+
		"Check it against Smolcorp's window, then click Allow there.\n", session, session)
	return 0
}

// loginInTmuxWords are `smolcorp tmux`'s words for a login in session, in folder, self being this smolcorp.
func loginInTmuxWords(session, folder, self string, command []string) []string {
	return append([]string{"new-session", "-d", "-s", session, "-c", folder, "--", self, "gm", "login", "--"}, command...)
}
