#!/bin/bash
# Smolcorp's hook, run by every coding agent it follows. Forwards each
# hook event to the app.
#
#   report.sh [--port N] [--support FOLDER] [agent]
#
# agent is claude (the default), codex, gemini or opencode. It runs from the
# app, where it is shipped (Contents/Resources), signed with it and as no desk
# can change it (SA-X11): nothing copies it out. An earlier version copied it
# into the support folder, with its port filled in, and those copies go on
# working as they were.
#
# The port is the one --port names, else the one filled in when it was copied,
# else SMOLCORP_PORT, else 7710: as `smolcorp hook`, but stricter: a --port
# outside 1024-65535 sends nothing, where `smolcorp hook` uses its own port.
#
# The event JSON arrives on stdin and is passed on as it is.
#
# In a desk Smolcorp started (any of SMOLCORP_HOOK_START, SMOLCORP_HIRE_START
# or SMOLCORP_HOOK_KEY set), this script sends nothing itself: it hands the
# event to the app's own smolcorp (bin/smolcorp beside it, signed with the app),
# with exec, so the hook's process stays the same, as `smolcorp hook --port P
# agent`. That asks Smolcorp for the desk's own hook key, which Smolcorp gives
# only to its own program running under that desk. hook-header is then never
# read: the owner's sessions' key reaches no desk. With no smolcorp beside it,
# the event is dropped.
#
# Anywhere else the key is hook-header, which the app keeps in its support
# folder: the one --support names, else a test copy's
# (SMOLCORP_TEST_SUPPORT_DIR), else the one beside a copy of this script, else
# the app's. curl reads it from that file, so it never appears on a command
# line, where any process on the Mac could see it with `ps`. Five more things,
# and two more for a headless run, are added as headers:
#   - the agent, so the app reads the event in that agent's terms.
#   - the time the event was raised. Hooks run in the background, so two events
#     a few milliseconds apart can arrive in either order.
#   - the agent's tty. Hooks have no terminal of their own, so this walks up
#     the process tree to the first ancestor that has one.
#   - the tab, as the app names tabs: tty:/dev/ttys003 for Terminal.app,
#     tmux:%3@<socket>, iterm:<session>, ghostty:<tty>, wezterm:, kitty:, or
#     other:<tty> for a terminal the app can only watch.
#   - the folder the agent was started in, where the agent says. The event's
#     cwd follows the agent into subfolders; the app names the session's
#     project from this instead.
#   - for a headless run (see below), the pid of the agent's process, so the
#     app can tell when it has gone without waiting for an event;
#   - and the folder it was launched from, where the launcher says in
#     SMOLCORP_PARENT_FOLDER: the working folder of the employee who hired it.
# And, for the Info card, how the agent pays, where its environment says:
# api-key with ANTHROPIC_API_KEY or ANTHROPIC_AUTH_TOKEN set, cloud with Bedrock,
# Vertex or Foundry turned on. Only whether they're set: never their values.
#
# It never blocks or fails the session. If the app isn't running, the event
# is simply dropped.
#
# Sessions in every terminal report in. One the app can't drive yet gets a
# desk that shows what it's doing, without the controls. A headless claude
# run, one with no terminal at all, reports in only when whoever started it
# sets SMOLCORP_HEADLESS=1: its tab is then headless:<session id>, which the
# app never matches to a terminal tab, and it gets a desk upstairs.

# Some agents run hooks with a pared-down environment.
PATH=/usr/bin:/bin:/usr/sbin:/sbin

# A coding agent Smolcorp runs for a ✨ summary is no session of a desk's.
if [ "$SMOLCORP_SUMMARY" = "1" ]; then cat >/dev/null; exit 0; fi

# A port to send to, 1024 to 65535.
valid_port() { [[ "$1" =~ ^[1-9][0-9]{3,4}$ ]] && [ "$1" -ge 1024 ] && [ "$1" -le 65535 ]; }

# Filled in only in a copy an earlier version made; as shipped, not a port.
PORT='{{PORT}}'
valid_port "$PORT" || PORT=""
SUPPORT=""
while [ "$1" = "--port" ] || [ "$1" = "--support" ]; do
  [ $# -ge 2 ] || exit 0
  if [ "$1" = "--port" ]; then
    valid_port "$2" || exit 0
    PORT="$2"
  else
    [[ "$2" == /* ]] || exit 0
    SUPPORT="$2"
  fi
  shift 2
done
if [ -z "$PORT" ]; then
  PORT=7710
  valid_port "$SMOLCORP_PORT" && PORT="$SMOLCORP_PORT"
fi

AGENT="${1:-claude}"
DIR="$(cd "$(dirname "$0")" && pwd)"

# A desk Smolcorp started: the app's own smolcorp sends its event (see the top).
if [ -n "$SMOLCORP_HOOK_START$SMOLCORP_HIRE_START$SMOLCORP_HOOK_KEY" ]; then
  [ -x "$DIR/bin/smolcorp" ] || exit 0
  exec "$DIR/bin/smolcorp" hook --port "$PORT" "$AGENT"
fi

AT="$(perl -MTime::HiRes=time -e 'printf "%d", time * 1000')"

# The hook's key, as a header line in a file curl reads (see the top).
if [ -z "$SUPPORT" ]; then
  if [[ "$SMOLCORP_TEST_SUPPORT_DIR" == /* ]]; then
    SUPPORT="$SMOLCORP_TEST_SUPPORT_DIR"
  elif [ -f "$DIR/hook-header" ]; then
    SUPPORT="$DIR"
  else
    SUPPORT="$HOME/Library/Application Support/AgentDeck"
  fi
fi
KEY_FILE="$SUPPORT/hook-header"

tty=""
tab=""
agent_pid=""
parent=""
pid=$PPID
while [ -n "$pid" ] && [ "$pid" -gt 1 ]; do
  t="$(ps -o tty= -p "$pid" 2>/dev/null | tr -d ' ')"
  if [[ "$t" =~ ^tty[A-Za-z0-9]+$ ]]; then
    tty="/dev/$t"
    break
  fi
  pid="$(ps -o ppid= -p "$pid" 2>/dev/null | tr -d ' ')"
done

# Whether $1 is free of control characters, which would end a header line.
clean() { [[ "$1" != *[[:cntrl:]]* ]]; }

# A session in another terminal says so in TERM_PROGRAM. Where an agent has
# dropped that variable, Terminal itself is found further up the tree.
in_terminal_app() {
  [ "$TERM_PROGRAM" = "Apple_Terminal" ] && return 0
  [ -n "$TERM_PROGRAM" ] && return 1
  while [ -n "$pid" ] && [ "$pid" -gt 1 ]; do
    case "$(ps -o comm= -p "$pid" 2>/dev/null)" in
      */Terminal.app/*) return 0 ;;
    esac
    pid="$(ps -o ppid= -p "$pid" 2>/dev/null | tr -d ' ')"
  done
  return 1
}

# No tty at all means the hook runs outside the session's process tree, as
# Codex's do, and OpenCode 2's, in a background service of their own. The app
# finds the tab itself, by the session's folder. Any other agent without a tty
# is running headless, as claude -p does, and is left out: found by its folder,
# it would land on the tab of an interactive session there. Unless it says it
# is headless, with SMOLCORP_HEADLESS=1: then it is named by its session ID,
# which can't be mistaken for any tab. A tty wins over the flag.
if [ -n "$tty" ]; then
  # tmux first: it runs inside any of the others, whose variables it then
  # carries from whichever started it, stale. As the Windows and Linux hook's
  # tabFromEnvironment. Each variable is taken only in its own shape: one
  # carrying anything else, as a line break that would add a header of its
  # own and point the session at another tab, isn't believed.
  if [ -n "$TMUX_PANE" ]; then
    socket="${TMUX%%,*}"
    # Without its socket, a pane number could be another server's pane.
    if [[ "$TMUX_PANE" =~ ^%[0-9]+$ ]] && [ -n "$socket" ] && clean "$socket"; then tab="tmux:$TMUX_PANE@$socket"; else tab="other:$tty"; fi
  elif [ -n "$WEZTERM_PANE" ]; then
    if [[ "$WEZTERM_PANE" =~ ^[0-9]+$ ]] && [ -n "$WEZTERM_UNIX_SOCKET" ] && clean "$WEZTERM_UNIX_SOCKET"; then tab="wezterm:$WEZTERM_PANE@$WEZTERM_UNIX_SOCKET"; else tab="other:$tty"; fi
  elif [ -n "$KITTY_WINDOW_ID" ] && [ -n "$KITTY_LISTEN_ON" ]; then
    if [[ "$KITTY_WINDOW_ID" =~ ^[0-9]+$ ]] && clean "$KITTY_LISTEN_ON"; then tab="kitty:$KITTY_WINDOW_ID@$KITTY_LISTEN_ON"; else tab="other:$tty"; fi
  elif [ -n "$ITERM_SESSION_ID" ]; then
    session="${ITERM_SESSION_ID#*:}" # w0t1p0:<the session's unique ID>
    if [[ "$session" =~ ^[0-9A-Fa-f-]+$ ]]; then tab="iterm:$session"; else tab="other:$tty"; fi
  elif [ "$TERM_PROGRAM" = "ghostty" ]; then
    tab="ghostty:$tty"
  elif in_terminal_app; then
    tab="tty:$tty"
  else
    tab="other:$tty"
  fi
elif [ "$SMOLCORP_HEADLESS" = "1" ] && [ "$AGENT" = "claude" ]; then
  # The session ID is read from the event, which is then handed on as it is.
  # Only its own shape is believed, as with the variables above.
  event="$(cat)"
  id="$(printf '%s' "$event" | perl -0777 -ne 'print $1 if /"session_id"\s*:\s*"([^"\\]*)"/')"
  [[ "$id" =~ ^[A-Za-z0-9-]+$ ]] || exit 0
  tab="headless:$id"
  exec 0< <(printf '%s' "$event")
  # The agent itself is the nearest claude up the tree; with none, the
  # nearest node, running it. A node further up may be whatever started the
  # run, and outlive it. Failing both, the process that ran this hook stands
  # in for it.
  agent_pid=$PPID
  node_pid=""
  p=$PPID
  while [ -n "$p" ] && [ "$p" -gt 1 ]; do
    c="$(ps -o comm= -p "$p" 2>/dev/null)"
    case "${c##*/}" in
      claude) agent_pid=$p; node_pid=""; break ;;
      node) [ -n "$node_pid" ] || node_pid=$p ;;
    esac
    p="$(ps -o ppid= -p "$p" 2>/dev/null | tr -d ' ')"
  done
  [ -z "$node_pid" ] || agent_pid=$node_pid
  parent="$SMOLCORP_PARENT_FOLDER"
  clean "$parent" || parent=""
else
  case "$AGENT" in
    codex|opencode) ;;
    *) exit 0 ;;
  esac
fi

# The app takes up to 1 MiB. A bigger event, such as a tool's whole output,
# loses that output, which the app never shows, and has each text longer than
# 4096 characters shortened, rather than being lost: what the office shows,
# as the file a tool reads or the command it runs, is in the first of it.
# Smaller events pass as they are. As the Windows and Linux hook's trimmedEvent.
TRIM='
  local $/; my $event = <STDIN>;
  if (length $event > 900 * 1024) {
    require JSON::PP;
    my $json = JSON::PP->new->utf8;
    my $fields = eval { $json->decode($event) };
    if (ref $fields eq "HASH") {
      delete $fields->{tool_response};
      my $shorten; $shorten = sub {
        my $v = shift;
        if (ref $v eq "HASH") { $v->{$_} = $shorten->($v->{$_}) for keys %$v; return $v }
        if (ref $v eq "ARRAY") { return [map { $shorten->($_) } @$v] }
        return (defined $v && !ref $v && length $v > 4096 && !JSON::PP::is_bool($v)) ? substr($v, 0, 4096) . "..." : $v;
      };
      $event = $json->encode($shorten->($fields));
    }
  }
  print $event;
'

billing=""
if [ -n "$CLAUDE_CODE_USE_BEDROCK$CLAUDE_CODE_USE_VERTEX$CLAUDE_CODE_USE_FOUNDRY" ]; then
  billing="cloud"
elif [ -n "$ANTHROPIC_API_KEY$ANTHROPIC_AUTH_TOKEN" ]; then
  billing="api-key"
fi

# The folder the agent was started in, under the same rule as the tab.
project="${CLAUDE_PROJECT_DIR:-$GEMINI_PROJECT_DIR}"
clean "$project" || project=""

perl -e "$TRIM" | curl -s -m 2 -o /dev/null \
  -H 'Content-Type: application/json' \
  -H @"$KEY_FILE" \
  -H "X-AgentDeck-Agent: $AGENT" \
  -H "X-AgentDeck-TTY: $tty" \
  -H "X-AgentDeck-Tab: $tab" \
  -H "X-AgentDeck-Project: $project" \
  -H "X-AgentDeck-At: $AT" \
  ${agent_pid:+-H "X-AgentDeck-PID: $agent_pid"} \
  ${parent:+-H "X-AgentDeck-Parent: $parent"} \
  ${billing:+-H "X-AgentDeck-Billing: $billing"} \
  --data-binary @- \
  "http://127.0.0.1:$PORT/hook"

exit 0
