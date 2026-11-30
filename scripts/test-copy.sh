#!/bin/bash
# Builds a test copy of Smolcorp and opens it beside the one in use:
#
#   scripts/test-copy.sh [--show] [port]     7790 if not given
#
# It opens hidden, in the background (open -g -j): it never comes in front of
# what you're doing or takes the keyboard, and puts up no window or alert by
# itself (see TestCopy.mayComeForward); everything goes through its HTTP
# routes. --show opens it as an app normally opens, for trying it by hand. It
# says its pid as it starts; quit it with kill <pid>.
#
# It listens on this Mac only (127.0.0.1 and ::1), so nothing on the network
# reaches it and the Mac's firewall never asks about it, on either engine. For
# the phone matrix only, SMOLCORP_TEST_LISTEN=lan lets it onto the local network:
#
#   SMOLCORP_TEST_LISTEN=lan scripts/test-copy.sh 7791
#
# The copy is "Smolcorp Test" (io.github.sauzze.agentdeck.test), so macOS
# keeps its permissions apart from the real app's. It listens on its own
# port, keeps its settings and keys in build/test-support (with
# SMOLCORP_TEST_SETUP=1, a new folder of its own in build/: see below), and
# changes nothing outside it: no hooks in your agents' settings, no login item
# (see TestCopy in Sources/AgentDeck/Paths.swift).
#
# Every hire in it, the General Manager's too, names a Claude account of its own:
# the copy refuses the default one, whose trust would go in your real ~/.claude.json.
#
# Its secrets are files in that folder (mode 0600, the folder 0700), never
# the login Keychain, which would ask you about every rebuilt copy:
#   test-gm-token   the General Manager's token, made by the copy itself
#   test-api-key    the ✨ Summary API key. Pasting one under Summaries writes
#                   it; to give a fake one by hand (with SMOLCORP_TEST_SETUP=1,
#                   in its own folder, which the script names, not in
#                   build/test-support):
#                     printf '%s\n' "sk-""ant-fake-$(printf 'T3st%.0s' 1 2 3 4 5 6)" > build/test-support/test-api-key
#                     chmod 600 build/test-support/test-api-key
#                   A running copy sees the file at once (no restart), and a
#                   removed file counts as no key. A hire on the API-key
#                   account reads that file too.
#   test-viewer-key-id, -key, -write-secret
#                   the portable office's id, key and write secret
#   test-peer-keys  the Macs this copy joined for floors, keys and all
#   (the push key is never read in a test copy: it has none)
#
# For ✨ Summary without a key or a bill, point it at a stand-in for
# Anthropic's API on this computer, which only a test copy ever uses:
#
#   SMOLCORP_TEST_ANTHROPIC_URL=http://127.0.0.1:7781/v1/messages scripts/test-copy.sh
#
# To run it while Terminal.app is open without asking Terminal anything (no
# Automation prompt, no wait on one), for desks in tmux only:
#
#   SMOLCORP_TEST_NO_TERMINAL_APP=1 scripts/test-copy.sh
#
# To drive it whole over HTTP (confirm a Claude account, turn Hire on, answer
# a `smolcorp gm login` Allow, hire and fire, send a picture from the office),
# which only its Settings window could do, and a test copy shows none:
#
#   SMOLCORP_TEST_SETUP=1 scripts/test-copy.sh
#
# Then the session its own link opens (good once, for 5 minutes) counts as its
# Settings window, and says so at its top. Only that one: another browser, a
# later link or the same link again only looks, as before. From it, Open the
# office (POST /setup/office) answers {"link": …}, the office in a browser (a
# token good once, for 2 minutes), whose sends go the office's own way. The
# office's key that link leads to is good for the whole run of the copy, not
# only for that session: quit the copy when done.
# Every other test-copy refusal stays (no default account, no other app, no
# browser page). The real Smolcorp ignores the flag: only a copy on another
# port reads it, and only the value 1 (anything else is refused here).
#
# Whoever opens that link first holds the copy's Settings window. With the
# flag, the copy's folder is a new one each time (0700), in this checkout's
# build/, build/test-setup-<port>.XXXXXXXX, as the script says. Desks on this
# checkout's worktrees can't write there, nor, in the projects-folder profile,
# any desk elsewhere in the projects folder: its hook and settings, which you
# run outside any sandbox, stay as the script wrote them. A desk outside those
# sandboxes (sandbox off, a desk working in this checkout itself, or another
# project's in the plain profile) could still write there, as before.
# Any program of yours, a desk at work among them, can read it. The copy writes
# the link to setup-link there as it opens, so the script takes it off the disk
# at once: it waits for the link, reads it, removes the file and checks it is
# this copy's link (http://127.0.0.1:<port>/setup#o=<key>, nothing else), then
# looks a second more that no other setup-link comes, and prints the link
# alone on the last line of its output. If none comes within a minute, or it
# isn't this copy's, or another one comes, it says so on stderr, shows none of
# it, quits the copy and stops (exit 1). Ctrl-C while it waits quits the copy
# too and removes any setup-link.
#   - Open the link at once, before anything else can.
#   - If your browser is told the link was used first (409), or Setup doesn't
#     say it acts as the copy's Settings window, take the copy as compromised:
#     quit it by its pid, delete its folder, and look at what it confirmed
#     (Settings › General › Claude accounts) before you use those accounts.
#   - Delete the folder when you're done with the copy: rm -rf <its folder>.
#
# Sessions report to it only when started with its own hook, and without your
# own settings, whose hooks report to the Smolcorp you use (with
# SMOLCORP_TEST_SETUP=1, the claude-settings.json in its own folder: the
# script prints the whole line):
#
#   claude --setting-sources project,local --settings build/test-support/claude-settings.json
#
# Quit it by its pid, or from its menu bar icon. Running this again replaces
# the copy on the same port, and only that one.
#
# It has the hardened runtime, as every build does, and is never signed with
# your own identity: ad hoc, or with the team's test identity named in
# SMOLCORP_TEST_SIGN_IDENTITY ("Smolcorp Test", docs/RELEASING.md). So it can't
# read the Keychain items of the Smolcorp you use, and building one never
# unlocks your signing keychain.

set -euo pipefail

cd "$(dirname "$0")/.."
# Hidden and in the background unless --show asks for it as an app opens.
HIDDEN=(-g -j)
if [[ "${1:-}" == "--show" ]]; then
  HIDDEN=()
  shift
fi
PORT="${1:-7790}"
# A number only, read as decimal: 07710 or +7710 would otherwise slip past the check below.
[[ "$PORT" =~ ^[0-9]+$ ]] || { echo "The port must be a number."; exit 1; }
PORT=$((10#$PORT))
# 7710 is the real Smolcorp, 7720 and 7730 are other copies in use.
case "$PORT" in
  7710|7720|7730)
    echo "$PORT is a port Smolcorp uses (7710, 7720, 7730). Give the test copy another."
    exit 1 ;;
esac
APP="build/Smolcorp Test.app"
SUPPORT="$PWD/build/test-support"
# SMOLCORP_TEST_SETUP takes 1 alone, as the app reads it (TestCopy.isOn and exactly 1, GoCore.environment).
if [[ -n "${SMOLCORP_TEST_SETUP:-}" && "$SMOLCORP_TEST_SETUP" != "1" ]]; then
  echo "SMOLCORP_TEST_SETUP takes 1 alone."
  exit 1
fi

# test_setup_support makes the folder a copy under SMOLCORP_TEST_SETUP=1 keeps its settings in: a new one of its own
# (0700) each run, build/test-setup-<port $2>.XXXXXXXX in the checkout $1, under the real path of its build/. Desks on
# this checkout's worktrees can't write there, nor, in the projects-folder profile, any desk elsewhere in the projects
# folder, so its hook and settings (report.sh, claude-settings.json), which the tester runs outside any sandbox, stay
# as written (RT126TESTCOPY-SETUPR2 B1); a build/ that leads out of the checkout is refused. Any program of yours can
# read it: take_setup_link keeps the link on disk for a moment only. Its path stays short, as the copy's sockets
# (bridge.sock) go in it (RT126TESTCOPY-SETUPR1 O4), and the hook's command and the lines below are built from it, so
# a ", $, ` or \ in it is refused (O3). It says why and fails when there's none to make.
test_setup_support() {
  local repo build made
  if ! repo="$(cd "$1" && pwd -P)" || ! mkdir -p "$1/build" || ! build="$(cd "$1/build" && pwd -P)"; then
    echo "There's no build folder in $1 to keep the test copy's settings in." >&2
    return 1
  fi
  case "$build" in
    "$repo"/*) ;;
    *)
      echo "This checkout's build folder leads out of it, to $build: make build/ a folder of this checkout's for SMOLCORP_TEST_SETUP=1." >&2
      return 1 ;;
  esac
  case "$build" in
    *[\"\$\`\\]*)
      echo "This checkout's path ($build) holds a \", \$, \` or \\: use a checkout without them for SMOLCORP_TEST_SETUP=1." >&2
      return 1 ;;
  esac
  made="$(mktemp -d "$build/test-setup-$2.XXXXXXXX")" || return 1
  chmod 700 "$made" || return 1
  # sun_path holds 103 bytes and a NUL on a Mac: the folder, then /bridge.sock.
  if (( ${#made} + 12 > 103 )); then
    rmdir "$made"
    echo "The test copy's folder in this checkout's build/ would have too long a path for its sockets: use a checkout with a shorter path." >&2
    return 1
  fi
  printf '%s\n' "$made"
}

# take_setup_link waits for the setup link the copy on port $3 writes to setup-link in its folder $1 as it opens
# (TestCopy.leaveSetupLink, the whole line at once), up to $2 tries 0.2 s apart. It reads it, removes the file at once
# (on disk, any program of yours could read it: RT126TESTCOPY-SETUPR1 N1), and takes it only if it is exactly this
# copy's link, setupAddress's with no page asked (network.go, window.go's setupBase) and its line break, nothing more:
# anything else was put there by someone else, and none of it is shown (RT126TESTCOPY-SETUPR2 N1). Then it looks a
# second more: the copy writes one link a run, so another setup-link is someone else's too, and the link may not be
# the copy's. It prints the link alone on its line; otherwise it says why on stderr, prints nothing and fails.
take_setup_link() {
  local LC_ALL=C file="$1/setup-link" taken="" link="" size=""
  local shape="^http://127\.0\.0\.1:$3/setup#o=[A-Za-z0-9_-]+"$'\n''$'
  for _ in $(seq "$2"); do
    # Whole once it ends with its line break: the link alone has none.
    if [[ -f "$file" && -s "$file" && -z "$(tail -c 1 "$file" 2>/dev/null || echo x)" ]]; then
      IFS= read -r -d '' link < <(head -c 4096 "$file" 2>/dev/null) || true
      size="$(wc -c < "$file" 2>/dev/null | tr -d ' ' || true)"
      rm -f "$file"
      taken=1
      break
    fi
    sleep 0.2
  done
  if [[ -z "$taken" ]]; then
    echo "The copy left no setup link in $1 within $(( $2 / 5 )) s." >&2
    return 1
  fi
  # Its bytes, all of them (a NUL ends the read early, and wc counts past it), of the copy's shape.
  if ! [[ "$link" =~ $shape && "$size" == "${#link}" ]]; then
    echo "The copy's setup-link isn't a link of this copy's: it doesn't hold http://127.0.0.1:$3/setup#o=<its key> alone. None of it is shown. Take the copy as compromised." >&2
    return 1
  fi
  for _ in $(seq 5); do
    sleep 0.2
    if [[ -e "$file" || -L "$file" ]]; then
      rm -f "$file"
      echo "Another setup-link came into $1 after the script took the first: someone else wrote one of the two. None is shown. Take the copy as compromised." >&2
      return 1
    fi
  done
  printf '%s\n' "${link%$'\n'}"
}

# quit_test_copy, when the setup link can't be used: it removes any setup-link in the copy's folder $SUPPORT, quits
# the copy $COPY by its pid (or says how to, unknown), and says $1 and how to delete the folder, all on stderr, so the
# last line of the script's output is never taken for a link (RT126TESTCOPY-SETUPR2 O2).
quit_test_copy() {
  rm -f "$SUPPORT/setup-link"
  if [[ -n "$COPY" ]]; then
    kill "$COPY" 2>/dev/null || true
    echo "$1 The copy (pid $COPY) is quit and its setup-link removed. Delete its folder (rm -rf $(printf '%q' "$SUPPORT")) and start it again." >&2
  else
    echo "$1 Its setup-link is removed. Quit the copy once it listens (lsof -t -nP -iTCP:$PORT -sTCP:LISTEN, then kill), and delete its folder: rm -rf $(printf '%q' "$SUPPORT")" >&2
  fi
}

TEST_IDENTITY="${SMOLCORP_TEST_SIGN_IDENTITY:--}"
SMOLCORP_SIGN_IDENTITY="$TEST_IDENTITY" scripts/build-app.sh
rm -rf "$APP"
cp -R build/Smolcorp.app "$APP"
/usr/libexec/PlistBuddy -c "Set :CFBundleIdentifier io.github.sauzze.agentdeck.test" \
  -c "Set :CFBundleName Smolcorp Test" "$APP/Contents/Info.plist"
codesign --force --options runtime --sign "$TEST_IDENTITY" --entitlements packaging/macos/Smolcorp.entitlements "$APP"
scripts/check-runtime.sh "$APP"

# With SMOLCORP_TEST_SETUP=1, its folder is made now, once the build is done: see test_setup_support.
if [[ "${SMOLCORP_TEST_SETUP:-}" == "1" ]]; then
  SUPPORT="$(test_setup_support "$PWD" "$PORT")" || exit 1
fi

# Its hook: the real one, sending to this copy's port.
mkdir -p "$SUPPORT"
chmod 700 "$SUPPORT"
sed "s/{{PORT}}/$PORT/" Resources/report.sh > "$SUPPORT/report.sh"
chmod 755 "$SUPPORT/report.sh"
# Claude Code's hooks for a session that reports here, given with --settings.
python3 - "$SUPPORT" <<'PY'
import json, sys
support = sys.argv[1]
events = ["SessionStart", "UserPromptSubmit", "PreToolUse", "PermissionRequest", "PostToolUse", "PostToolUseFailure",
          "Notification", "Stop", "StopFailure", "SessionEnd", "SubagentStart", "SubagentStop", "PreCompact", "PostCompact", "PermissionDenied"]
handler = {"type": "command", "command": f'"{support}/report.sh"', "async": True}
settings = {"hooks": {event: [{"hooks": [handler]}] for event in events}}
json.dump(settings, open(f"{support}/claude-settings.json", "w"), indent=2)
PY

# Only the test copy on this port: another session's copy, on its own port,
# is left alone. A copy on the Go engine ("engine": "go") listens through its
# core, bin/smolcorp core; the copy is the core's parent, and its core ends
# with it.
for pid in $(lsof -t -nP -iTCP:"$PORT" -sTCP:LISTEN 2>/dev/null); do
  case "$(ps -o command= -p "$pid")" in
    *"Smolcorp Test.app/Contents/MacOS/"*) kill "$pid" ;;
    *"Smolcorp Test.app/Contents/Resources/bin/smolcorp core "*)
      parent="$(ps -o ppid= -p "$pid" | tr -d ' ')"
      case "$(ps -o command= -p "$parent")" in
        *"Smolcorp Test.app/Contents/MacOS/"*) kill "$parent" ;;
      esac ;;
  esac
done
# The port free before the new copy takes it: a core takes a moment to end.
for _ in $(seq 50); do
  lsof -t -nP -iTCP:"$PORT" -sTCP:LISTEN >/dev/null 2>&1 || break
  sleep 0.1
done
open -n ${HIDDEN[@]+"${HIDDEN[@]}"} --env "SMOLCORP_TEST_PORT=$PORT" --env "SMOLCORP_TEST_SUPPORT_DIR=$SUPPORT" \
  ${SMOLCORP_TEST_ANTHROPIC_URL:+--env "SMOLCORP_TEST_ANTHROPIC_URL=$SMOLCORP_TEST_ANTHROPIC_URL"} \
  ${SMOLCORP_TEST_NO_TERMINAL_APP:+--env "SMOLCORP_TEST_NO_TERMINAL_APP=$SMOLCORP_TEST_NO_TERMINAL_APP"} \
  ${SMOLCORP_TEST_LISTEN:+--env "SMOLCORP_TEST_LISTEN=$SMOLCORP_TEST_LISTEN"} \
  ${SMOLCORP_TEST_SETUP:+--env "SMOLCORP_TEST_SETUP=$SMOLCORP_TEST_SETUP"} "$APP"

# Its pid, once it listens: the app's own, or on the Go engine its core's parent, the app.
COPY=""
for _ in $(seq 200); do
  for pid in $(lsof -t -nP -iTCP:"$PORT" -sTCP:LISTEN 2>/dev/null); do
    case "$(ps -o command= -p "$pid")" in
      *"Smolcorp Test.app/Contents/MacOS/"*) COPY="$pid" ;;
      *"Smolcorp Test.app/Contents/Resources/bin/smolcorp core "*) COPY="$(ps -o ppid= -p "$pid" | tr -d ' ')" ;;
    esac
  done
  [[ -n "$COPY" ]] && break
  sleep 0.1
done
WHERE="this Mac only"
# Read as both engines read it (TestCopy.wantsLAN): spaces and line breaks around it, and the letter case, don't
# matter; one inside it does.
[[ "$(printf %s "${SMOLCORP_TEST_LISTEN:-}" | tr "[:upper:]" "[:lower:]" | tr '[:space:]' ' ' | sed -e 's/^ *//' -e 's/ *$//')" == "lan" ]] && WHERE="the local network too"
if [[ -n "$COPY" ]]; then
  echo "Smolcorp Test is running on port $PORT ($WHERE), pid $COPY, with its settings in $SUPPORT."
  echo "Quit it with: kill $COPY"
else
  echo "Smolcorp Test is opening on port $PORT, with its settings in $SUPPORT, but isn't listening yet."
  echo "Its pid, once it is: lsof -t -nP -iTCP:$PORT -sTCP:LISTEN"
fi
echo "A Claude session that reports to it: claude --setting-sources project,local --settings $(printf '%q' "$SUPPORT/claude-settings.json")"
if [[ "${SMOLCORP_TEST_SETUP:-}" == "1" ]]; then
  # The link, taken off the disk at once, checked, and printed last, alone on its line (take_setup_link). Ctrl-C
  # while it waits quits the copy too (RT126TESTCOPY-SETUPR2 O3).
  trap 'quit_test_copy "Stopped while waiting for its setup link."; exit 130' INT TERM
  if ! LINK="$(take_setup_link "$SUPPORT" 300 "$PORT")"; then
    trap - INT TERM
    quit_test_copy "No setup link to open."
    exit 1
  fi
  trap - INT TERM
  echo "Its own Setup, its Settings window under SMOLCORP_TEST_SETUP=1, is the link below: open it at once (good once, for 5 minutes)."
  echo "Its file is already removed. Any program of yours, a desk at work among them, could have read it while it was on disk."
  echo "If your browser is told it was used first (409), or Setup doesn't say it acts as the copy's Settings window, quit the copy,"
  echo "delete its folder (rm -rf $(printf '%q' "$SUPPORT")) and check the accounts it confirmed."
  printf '%s\n' "$LINK"
fi
