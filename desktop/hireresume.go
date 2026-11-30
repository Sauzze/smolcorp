package desktop

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// A hire that carries on a conversation the owner had with Claude Code (DSGMRESUME, piece R1a). A desk runs on its
// own Claude folder (SA-X8), and Claude Code finds a session only under the folder it runs with, then goes on writing
// the very file it found. So the core, outside the sandbox, copies the one transcript, and its tool-results folder,
// into the desk's own folder, where Claude Code's lookup by id finds it, and the desk starts with
// `--resume <id> --fork-session`: its own new session, written beside the copy. The account's file is only read.
//
// The checks and the copy read one open file (openResumeSource, then copyInto): the copy never reads past the size
// the check saw, stops at its last newline, and must hash to what the check read, so a Claude Code still writing that
// conversation, or anything rewriting it in place, can neither tear the copy nor add text that wasn't checked. Nothing of the path comes from a request: the account's folder is the core's
// own, the folder is the hire's as checked, and the id is a UUID.

const (
	// resumeHead is how much of a transcript's start is checked for its folder and its session's id.
	resumeHead = 64 << 10
	// resumeHeldTail is the end of a transcript Claude Code 2.1.332 reads for a call held when its session ended
	// (fml, "hook_deferred_tool"): a tool call with no answer there refuses the copy.
	resumeHeldTail = 1 << 20
	// resumeFutureSkew is how far ahead of now a transcript may be dated, for a clock's skew.
	resumeFutureSkew = time.Minute
	// claudeProjectNameMost is the longest project folder name Claude Code uses as it is; past it, it adds a hash.
	claudeProjectNameMost = 200
	// deferredToolResumeOff stops a resumed Claude Code from running again, with no new turn, a tool call that was
	// held when its session ended (RT126GMRESUMEDR1 N2). Every start with a resume sets it.
	deferredToolResumeOff = "CLAUDE_CODE_DISABLE_DEFERRED_TOOL_RESUME"
	// gmAgentSetting is the agent a hired GM's session runs as (--agent): the one agent its conversation may name.
	gmAgentSetting = gmPluginName + ":" + gmPluginAgent
)

var (
	// What one copy may carry: a transcript past its cap, or tool outputs past theirs, refuse the hire whole.
	resumeTranscriptMost       int64 = 256 << 20
	resumeToolResultsMost            = 2_000
	resumeToolResultsBytesMost int64 = 256 << 20
	// resumeLineMost is the longest line the check reads: a longer one, ended, refuses the conversation (one line
	// is held in memory several times over while it is read).
	resumeLineMost int64 = 32 << 20
	// resumeOnThisSystem: a Mac only, in 1.26.1 (DSGMRESUME §6.2). A variable, for the tests.
	resumeOnThisSystem = runtime.GOOS == "darwin"
	// claudeResumeLeast is the oldest Claude Code a conversation is carried into a desk on: the one whose lookup,
	// fork and rows were read (DSGMRESUME §1.2). Only its own minor line (2.1.x) is taken.
	claudeResumeLeast = [3]int{2, 1, 332}
)

// resumeAsk is one conversation to carry into a hire, as the hire's own checks give it.
type resumeAsk struct {
	ID string
	// Account is the hire's account's config folder, from Smolcorp's own list: "" for ~/.claude.
	Account string
	// Folder is the folder the conversation must have been had in: the hire's, as checked, links resolved.
	Folder string
	// GM: the hire is the General Manager, whose own agent's rows a conversation may carry (RT126GMRESUMEDR1 N1).
	GM bool
	// Records is why the core's records keep id from a desk (resumeRecordsRefusal), "" for none: never the text.
	Records func(id string) string
	// Since is when the records began (recordsBegan): a conversation dated before it is refused (RT126GMRES-INT N2),
	// unless Older.
	Since time.Time
	// Older: the owner's own pick from Setup's Older group, by the page's own key on their hire paths (Start here, the
	// hire sheet): one dated before Since is taken, every other check as for any (FXGMRES-OLDER (b)). Never for a GM's
	// ask, an adopt, or any other caller.
	Older bool
	Now   func() time.Time
	// VersionChecked: the caller asked claudeResumeVersionRefusal already, for a list of many (one `claude --version`).
	VersionChecked bool
	// Own: a desk's own last session in its own Claude folder (Account), which Bring back and Hand back resume
	// (resumeOwnCopy). The desk could write it, so what it would set the desk running as is checked and left out as for
	// any; what only an owner's pick is held to isn't asked: the records (it is the desk's), their date, the system,
	// and a call with no answer at its end (a desk stopped mid-call: Claude Code runs again only a held one). Asked as
	// for any (FXREALROWS): the Claude Code installed, as one older than claudeResumeLeast may not honour
	// deferredToolResumeOff (2.1.326 has no such switch and runs a held call at every resume; the Studio saw 2.1.323
	// run one with the switch set), and a call held when its session ended (resumeOwnHeld), whatever the version. The
	// scan here reads that on the desk's file, as a first filter only: the copy can leave out or empty a line that
	// answers the call there (a stripped row, an emptied note), so the check that holds on its own, without the
	// switch, is the one on the written copy, as Claude Code reads it (copyHoldsHeldCall, FXREALROWSR1). Another
	// agent's rows are left out of its copy, not refused, so the desk comes back as itself.
	Own bool
}

// resumeSource is a conversation checked for a hire, its transcript held open for the copy. The engine closes it.
type resumeSource struct {
	ID, Folder string
	GM         bool
	// adopted: the GM started by hand's own conversation, kept by Make this my hired General Manager (gmadopt.go):
	// its hire's watch says when its start failed.
	adopted bool
	file    *os.File
	// end is where the copy stops: the last newline within the size the check saw; sum is the SHA-256 of what the
	// check read up to there, which the copy must match (and the bytes a grant to keep it is bound to).
	end int64
	sum [sha256.Size]byte
	// projects is the account's projects folder, the place every read goes through; project is the folder there.
	projects, project string
	// tools are the SHA-256 of each of its tool outputs by name, once bound (bindToolResults): the copy then copies
	// those bytes alone. nil until bound: the copy takes what is there.
	tools map[string][sha256.Size]byte
	// as is the id the copy is written under: "" for ID, a fresh one for a desk's own (resumeOwnCopy), beside it.
	as string
	// arming are the ids of the calls the check read that a resume arms again from their results (resumeArming): the
	// copy empties the results that answer them (resumeRowCopied).
	arming map[string]bool
	// own: a desk's own session (resumeAsk.Own), whose copy holding a held call is refused with its own words.
	own bool
}

// Close lets the transcript go; once is enough, twice does nothing.
func (s *resumeSource) Close() {
	if s != nil && s.file != nil {
		s.file.Close()
		s.file = nil
	}
}

// resumeRefused is a refusal of a conversation, as a hire's other refusals are.
func resumeRefused(status int, message string) error {
	return &hireRefusal{Status: status, Message: message}
}

// resumeBeforeRecords is a conversation last written before the core's records of its desks' conversations began.
const resumeBeforeRecords = "That conversation is from before Smolcorp kept track of its desks' conversations, so it can't tell " +
	"it from a desk's: start fresh."

// resumeMidCall is a conversation that stopped in the middle of a tool call.
const resumeMidCall = "This conversation stopped in the middle of a tool call. Finish it in Terminal first."

// resumeOwnHeld is a desk's own session that stopped on a call held for an answer (a hook_deferred_tool row), which
// going on from it could run: Bring back and Hand back say what to do for that desk after it. Smolcorp's own hooks
// never hold a call, but something else's run can leave one (T3 Code's agent, say), and so can the desk itself: it
// can write its own session, which is why it is checked at all (resumeAsk.Own).
const resumeOwnHeld = "Its last session stopped on a tool call that was waiting for an answer, and going on from it could run that call, so Smolcorp doesn't."

// resumeNotText is a conversation with a line that isn't valid UTF-8 (scanResumeTranscript).
const resumeNotText = "That conversation has a line that isn't valid text, so Smolcorp can't check it: start fresh."

// claudeProjectName is the name Claude Code 2.1.332 gives folder's place in its projects folder (eU): every UTF-16
// unit that isn't an ASCII letter or digit becomes "-". "" past 200, where it adds a hash Smolcorp doesn't make.
func claudeProjectName(folder string) string {
	var name []byte
	for _, r := range folder {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
			name = append(name, byte(r))
		case r > 0xFFFF:
			name = append(name, '-', '-') // two units in JavaScript's string
		default:
			name = append(name, '-')
		}
	}
	if len(name) == 0 || len(name) > claudeProjectNameMost {
		return ""
	}
	return string(name)
}

// claudeResumeVersionRefusal is why a conversation isn't carried into a desk on the installed Claude Code, or nil
// (DSGMRESUME §1.5 step 6): older than the one read, or on a minor line nobody has checked yet. Its once says what
// fixes each, for a caller that tells the owner when to ask again (Hand back, RT126REALROWSR1 N1).
func claudeResumeVersionRefusal() *hireRefusal {
	text, ok := claudeVersion()
	found := versionNumbers.FindStringSubmatch(text)
	if !ok || found == nil {
		return &hireRefusal{Status: http.StatusConflict, Message: "Smolcorp couldn't tell which Claude Code is installed, so it can't keep a conversation: start fresh.",
			once: "that's fixed"}
	}
	least := strconv.Itoa(claudeResumeLeast[0]) + "." + strconv.Itoa(claudeResumeLeast[1]) + "." + strconv.Itoa(claudeResumeLeast[2])
	if !claudeVersionAtLeast(text, claudeResumeLeast) {
		return &hireRefusal{Status: http.StatusConflict, Message: "Update Claude Code to " + least + " or later to keep a conversation, or start fresh.",
			once: "Claude Code is updated"}
	}
	if found[1] != strconv.Itoa(claudeResumeLeast[0]) || found[2] != strconv.Itoa(claudeResumeLeast[1]) {
		return &hireRefusal{Status: http.StatusConflict, Message: "Smolcorp hasn't checked keeping a conversation with Claude Code " + found[0] +
			" yet: start fresh, or update Smolcorp.", once: "Smolcorp is updated"}
	}
	return nil
}

// openResumeSource checks conversation a.ID for a hire and opens it, or refuses with nothing open (DSGMRESUME §1.5
// steps 2 to 6, with RT126GMRESUMEDR1 N1 and N2): the whole transcript is read once here, so the copy only copies.
func openResumeSource(a resumeAsk) (*resumeSource, error) {
	if !resumeOnThisSystem && !a.Own {
		return nil, resumeRefused(http.StatusConflict, "Keeping a conversation works only on a Mac for now: start fresh.")
	}
	if !t3SessionShape.MatchString(a.ID) {
		return nil, resumeRefused(http.StatusBadRequest, "That isn't a Claude Code conversation's id.")
	}
	// Claude Code names its conversations in lower case, and the records keep them so: on a Mac's case-blind disk,
	// an id in capitals would open the same file under another spelling.
	a.ID = strings.ToLower(a.ID)
	if !a.Own && (a.Records == nil || a.Since.IsZero()) || a.Now == nil || a.Folder == "" || !filepath.IsAbs(a.Folder) || filepath.Clean(a.Folder) != a.Folder {
		return nil, resumeRefused(http.StatusInternalServerError, "Smolcorp couldn't check that conversation.")
	}
	if !a.Own {
		if why := a.Records(a.ID); why != "" {
			return nil, resumeRefused(http.StatusConflict, why)
		}
	}
	if !a.VersionChecked {
		if refusal := claudeResumeVersionRefusal(); refusal != nil {
			return nil, refusal
		}
	}
	project := claudeProjectName(a.Folder)
	if project == "" {
		return nil, resumeRefused(http.StatusConflict, "This folder's path is too long for Smolcorp to find its conversations.")
	}
	account := a.Account
	if account == "" {
		account = filepath.Join(homeDir, ".claude")
	}
	projects := filepath.Join(account, "projects")
	file, info, err := openHireFile(projects, filepath.Join(projects, project, a.ID+".jsonl"))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, resumeRefused(http.StatusNotFound, "Smolcorp found no conversation with that id in "+shownInWords(a.Folder)+" on that account.")
	case err != nil:
		return nil, resumeRefused(http.StatusConflict, "That conversation isn't a plain file Smolcorp can read, so nothing was copied.")
	}
	source := &resumeSource{ID: a.ID, Folder: a.Folder, GM: a.GM, file: file, projects: projects, project: project, own: a.Own}
	refuse := func(status int, message string) (*resumeSource, error) {
		source.Close()
		return nil, resumeRefused(status, message)
	}
	// Its date first, before anything else is said of it: a GM is told nothing of one from before the records but what
	// it is told of none (gmHireResume).
	if info.ModTime().Before(a.Since) && !a.Older && !a.Own {
		return refuse(http.StatusConflict, resumeBeforeRecords)
	}
	if info.Size() > resumeTranscriptMost {
		return refuse(http.StatusConflict, "That conversation is too big for Smolcorp to copy: start fresh.")
	}
	if info.ModTime().After(a.Now().Add(resumeFutureSkew)) {
		return refuse(http.StatusConflict, "That conversation's file is dated ahead of now, so Smolcorp doesn't trust it: start fresh.")
	}
	end, sum, arming, why, err := scanResumeTranscript(file, info.Size(), a)
	if err != nil {
		return refuse(http.StatusInternalServerError, "Smolcorp couldn't read that conversation.")
	}
	if why != "" {
		return refuse(http.StatusConflict, why)
	}
	source.end, source.sum, source.arming = end, sum, arming
	return source, nil
}

// rowFields are a transcript line's fields by their exact names, as JavaScript's JSON.parse reads them (the last of a
// name repeated wins): never by encoding/json's case-blind match, which could read another field than Claude Code
// does. nil for a line that isn't an object.
func rowFields(data []byte) map[string]json.RawMessage {
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return nil
	}
	return fields
}

// rowText is field name of fields as text, and whether it is there at all (as text or not).
func rowText(fields map[string]json.RawMessage, name string) (text string, there bool) {
	raw, there := fields[name]
	if there && json.Unmarshal(raw, &text) != nil {
		return "", true // there, and not text: never what a rule asks for
	}
	return text, there
}

// scanResumeTranscript reads file up to size, line by line, and says where the copy stops (the last newline), the
// hash of what it read up to there, and why the conversation isn't carried into a desk, or "":
//   - in its first 64 KiB: the first line with a folder must name a.Folder, and every line with a session's id names
//     a.ID (a file put under another name is another conversation);
//   - anywhere: an agent row (agent-setting, agent-name) refuses it, except the GM's own agent for the GM (N1);
//   - a call held when its session ended (the last hook_deferred_tool row, with no later line naming its call), or a
//     tool call in its last MiB with no answer after it, refuses it (N2); in a desk's own session (a.Own), the held
//     one alone, with its own words (resumeOwnHeld). The held one is read here on the source, as a first filter that
//     refuses before anything is made: what Claude Code reads is the copy, which can lack the line that answers it
//     here, so the copy is read again once written (copyHoldsHeldCall), and that check is the one that holds;
//   - a row of a type this Smolcorp doesn't know (resumeRowKept) refuses it: it might set what the desk runs as;
//   - a line it can't hold (past resumeLineMost), or an object it can't read (nested deeper than Go reads, say,
//     where JavaScript may read it), refuses it: what isn't read isn't checked;
//   - a line that isn't valid UTF-8 refuses it (RT126GMRES-AGENTMODER2 N1): Go's JSON reads one U+FFFD for each byte
//     of a broken sequence, Claude Code (Buffer#toString("utf8")) one for the whole sequence, so a call's id and its
//     result's could be one id there and two here. Claude Code never writes such a line. With every line valid, a
//     text Go reads is the one JSON.parse reads, but for an escaped lone surrogate (\ud800), which Go reads as U+FFFD
//     and JSON.parse keeps: so Go may take two ids for one, never one for two. That only empties more results (the
//     copy), and an id holding U+FFFD never answers a call in the two checks where taking two for one would let a
//     call pass as answered (held, unanswered). Types, tool and agent names, attachment kinds and session ids are
//     compared with plain ASCII, which both read alike. A row's cwd isn't: it is compared with the desk's folder as Go
//     reads it, so a cwd with an escaped lone surrogate may pass for a folder with a literal U+FFFD in its name. That is
//     harmless: it only says where the conversation was had, the desk starts in Smolcorp's own folder, never the row's,
//     and nothing is set or armed from it.
//
// It also says the ids of the calls a resume would arm again from their results (resumeArming), wherever they are:
// the copy empties what answers them, before or after them in the file.
//
// Every line is read, whatever it looks like: a row's type can be spelled with escapes. A last line with no newline
// is neither checked nor copied: it is still being written.
func scanResumeTranscript(file *os.File, size int64, a resumeAsk) (end int64, sum [sha256.Size]byte, arming map[string]bool, why string, err error) {
	reader := bufio.NewReaderSize(io.NewSectionReader(file, 0, size), 64<<10)
	read := sha256.New()
	var offset int64
	folderSeen, held, holding := false, "", false
	unanswered := map[string]int64{}
	arming = map[string]bool{}
	refuse := func(why string) (int64, [sha256.Size]byte, map[string]bool, string, error) {
		return 0, sum, nil, why, nil
	}
	for {
		line, length, ended, err := readResumeLine(reader)
		if err != nil {
			return 0, sum, nil, "", err
		}
		if !ended {
			break // the end, or a line still being written
		}
		if line == nil {
			return refuse("That conversation has a line too long for Smolcorp to check: start fresh.")
		}
		if !utf8.Valid(line) {
			return refuse(resumeNotText)
		}
		read.Write(line)
		start := offset
		offset += length
		end = offset
		row := resumeRowOf(line)
		kind, _ := rowText(row, "type")
		// A held call is answered by any later line naming it, as Claude Code looks: its text, not its fields.
		if holding && !strings.ContainsRune(held, utf8.RuneError) && bytes.Contains(line, []byte(`"tool_use_id":"`+held+`"`)) && kind != "data-flow-records" {
			holding = false
		}
		if row == nil {
			if bytes.HasPrefix(bytes.TrimLeft(line, "\x00 \t\r"), []byte("{")) {
				return refuse("Smolcorp couldn't read a line of that conversation, so it can't check it: start fresh.")
			}
			continue // Claude Code skips a line that isn't a row, NULs before it or not
		}
		if _, known := resumeRowKept(kind); !known {
			return refuse(resumeUnknownRow)
		}
		if kind == "assistant" {
			for _, block := range rowBlocks(row) {
				name, _ := rowText(block, "name")
				var id string
				if what, _ := rowText(block, "type"); what == "tool_use" && resumeArming[name] && json.Unmarshal(block["id"], &id) == nil {
					arming[id] = true
				}
			}
		}
		if start < resumeHead {
			if session, there := rowText(row, "sessionId"); there && session != a.ID {
				return refuse("That conversation's file names another conversation, so Smolcorp doesn't copy it.")
			}
			if cwd, there := rowText(row, "cwd"); there && !folderSeen {
				folderSeen = true
				if !filepath.IsAbs(cwd) || cwd != a.Folder && physical(cwd) != a.Folder {
					return refuse("Pick a conversation you had in " + shownInWords(a.Folder) + " itself.")
				}
			}
		}
		switch kind {
		case "agent-setting", "agent-name":
			if !a.Own && !ownAgentRow(row, kind, a.GM) {
				return refuse("That conversation ran as an agent of its own, so Smolcorp doesn't carry it into this hire: start fresh.")
			}
		case "attachment":
			attachment := rowFields(row["attachment"])
			if what, _ := rowText(attachment, "type"); what == "hook_deferred_tool" {
				// Its call's id as Claude Code takes it (Ece): the script's, else its own.
				held, _ = rowText(rowFields(attachment["script"]), "toolUseID")
				if held == "" {
					held, _ = rowText(attachment, "toolUseID")
				}
				holding = true
			}
		case "assistant", "user":
			// Each block read on its own (rowBlocks): one that isn't an object never hides the others' calls (O4).
			for _, block := range rowBlocks(row) {
				what, _ := rowText(block, "type")
				if id, _ := rowText(block, "id"); kind == "assistant" && what == "tool_use" && id != "" {
					unanswered[id] = start
				} else if answered, _ := rowText(block, "tool_use_id"); kind == "user" && what == "tool_result" && !strings.ContainsRune(answered, utf8.RuneError) {
					delete(unanswered, answered)
				}
			}
		}
	}
	if !folderSeen {
		return refuse("Pick a conversation you had in " + shownInWords(a.Folder) + " itself.")
	}
	// A call held when its session ended, by its marker: refused in a desk's own session too (FXREALROWS), whatever
	// Claude Code it resumes on. A first filter only: the written copy is read again as Claude Code reads it
	// (copyHoldsHeldCall). Only the unanswered calls at its end below are let through for it.
	if holding && a.Own {
		return refuse(resumeOwnHeld)
	}
	for _, at := range unanswered {
		if at >= size-resumeHeldTail {
			holding = true
		}
	}
	if holding && !a.Own {
		return refuse(resumeMidCall)
	}
	read.Sum(sum[:0])
	return end, sum, arming, "", nil
}

// rowBlocks are the blocks of a row's message content as Claude Code walks them (for…of over the array): each
// element's fields, nil for one that isn't an object, so one odd element never hides the others. None when the
// content isn't an array.
func rowBlocks(row map[string]json.RawMessage) []map[string]json.RawMessage {
	var elements []json.RawMessage
	if json.Unmarshal(rowFields(row["message"])["content"], &elements) != nil {
		return nil
	}
	blocks := make([]map[string]json.RawMessage, len(elements))
	for i, element := range elements {
		blocks[i] = rowFields(element)
	}
	return blocks
}

// resumeRowOf is a transcript line's fields as Claude Code 2.1.332 reads its row (hkr, YV): the NULs it starts with
// left out, then JSON.parse. nil for a line that isn't a row.
func resumeRowOf(line []byte) map[string]json.RawMessage {
	return rowFields(bytes.TrimLeft(line, "\x00"))
}

// ownAgentRow is whether an agent row (agent-setting, agent-name) names the one agent a desk's copy may carry: the GM's
// own, for the GM (RT126GMRESUMEDR1 N1). Any other is refused for an owner's conversation and left out of a desk's own.
func ownAgentRow(row map[string]json.RawMessage, kind string, gm bool) bool {
	agent, _ := rowText(row, map[string]string{"agent-setting": "agentSetting", "agent-name": "agentName"}[kind])
	return gm && agent == gmAgentSetting
}

// resumeUnknownRow is a conversation holding a row of a type this Smolcorp doesn't know.
const resumeUnknownRow = "That conversation holds a kind of line this Smolcorp doesn't know, so it can't tell what it would set " +
	"in the hire: start fresh. If this conversation is new, updating Smolcorp may help."

// What a desk's copy keeps of a conversation (FXGMRES-AGENTMODE). On a resume, Claude Code 2.1.332 sets the session's
// own state from the rows of its transcript (M2: agentSetting, mode, permissionMode, isolationLatch, devModsFolder,
// …), and neither an explicit --agent nor the desk's settings win over them (the Studio, 2026-11-28). So the copy
// carries the conversation alone: the rows in resumeRowsStripped are left out of it, and the desk runs as its own
// start line and settings say, as a fresh hire does. A type in neither list refuses the conversation (scan). Agent
// rows are kept: the check lets only the GM's own through, for the GM, whose start names the same agent, and a desk's
// own copy leaves any other out (resumeRowCopied). What a resume would arm again is emptied (resumeEmptyNote,
// resumeArming).
var (
	resumeRowsKept = map[string]bool{"user": true, "assistant": true, "system": true, "attachment": true, "progress": true,
		"summary": true, "custom-title": true, "ai-title": true, "tag": true, "last-prompt": true, "file-history-snapshot": true,
		"file-history-delta": true, "content-replacement": true, "attribution-snapshot": true, "data-flow-records": true,
		"data-flow-incomplete": true, "derived-from": true, "tools-used": true, "cost-state": true, "ended-by-model": true,
		"pr-link": true, "agent-setting": true, "agent-name": true}
	resumeRowsStripped = map[string]bool{"permission-mode": true, "mode": true, "repl-mode": true, "agent-color": true,
		"session-owner": true, "hybrid-organization": true, "isolation-latch": true, "dev-mods": true, "memory-mode": true,
		"atis-latch": true, "bridge-session": true, "worktree-state": true, "relocated": true, "queue-operation": true,
		"history-suppression": true, "artifact-comment-monitor": true, "artifact-autoreact-ledger": true, "frame-link": true,
		"observer-ref": true, "fork-context-ref": true, "continued-in": true, "resume-head-vouch": true, "host-row": true,
		"api-request-shape": true, "api-request-blob": true, "api-request": true, "api-request-resumed": true}
)

// resumeRowKept says whether the desk's copy keeps a row of type kind, and whether Smolcorp knows that type at all
// ("" for none, or not text: never known).
func resumeRowKept(kind string) (keep, known bool) {
	return resumeRowsKept[kind], resumeRowsKept[kind] || resumeRowsStripped[kind]
}

// What a resume arms again from a conversation, as Claude Code 2.1.332 reads it (FXGMRES-AGENTMODER2). A desk's start
// (`claude --resume <copy> --fork-session`, the interactive lane) restores its rows on mount (restoreOnMount), which
// calls xOn with no fork gate (the in-session /resume's `if(z!=="fork")` isn't on this path, nor the print lane's):
// xOn scans the rows (_be, carriedCrons on), then Bs re-arms session crons (Gs: "resume: resurrected N session cron
// task(s)"), and only a background takeover (CLAUDE_CODE_SESSION_KIND=bg, scrubbed from every desk) re-arms a /loop
// wakeup (js) or resumes orphaned agents; the rest are notices to the model. Before that, the start restores a /goal
// (restoreGoalFromTranscript: a session Stop hook, sessionHooksRegistry.add). So the copy empties, keeping the
// conversation's text and its chain of rows:
//   - the result of each CronCreate and ScheduleWakeup call (resumeArming): Gs re-arms a cron from the result that
//     answers its call (`typeof k.id!=="string"` skips one), js a wakeup (S.scheduledFor);
//   - the attachments that arm something, each as 2.1.332's own empty note for its kind (resumeEmptyNote).

// resumeArming are the tools whose calls a resume arms again from their results: CronCreate (a session cron, recurring
// or one-shot) and ScheduleWakeup (a /loop wakeup), as _be collects them by name (Vf, il).
var resumeArming = map[string]bool{"CronCreate": true, "ScheduleWakeup": true}

// resumeEmptyResult is what the copy puts as the toolUseResult of a row answering one of those calls: an object with
// nothing in it, which no re-arm takes (no id, no scheduledFor) and every reader of the field still reads as an object.
const resumeEmptyResult = `{}`

// resumeEmptyNote is the note the copy puts in place of attachment, one that arms something in a resumed session, or
// "" to keep it as it is. Each is 2.1.332's own empty note for its kind:
//   - session_cron_carry (its crons' and /loop's prompts, re-armed by Bs): `{type:"session_cron_carry",tasks:[]}`, and
//   - projects_thread_ask (a tool call carried to the session): `{type:"projects_thread_ask",call:null}`, as it
//     empties a carried note ("[persist-remote] Emptying a carried note…");
//   - goal_status neither met nor failed (_0o: the last one sets a session Stop hook on its condition):
//     `{type:"goal_status",met:true,sentinel:true,condition}`, as /goal clear writes one (PFs(!0,…)).
//
// queued_command is kept: a prompt queued in the session is a turn of the conversation, which _be reads only to tell
// which tasks were already told (a task-notification emptied would leave its agent "orphaned"), and nothing queues
// it again (queue-operation rows are left out, and 2.1.332 ignores them on load). task_status is kept: Fo only tells
// the model a task didn't finish.
func resumeEmptyNote(attachment map[string]json.RawMessage) string {
	switch what, _ := rowText(attachment, "type"); what {
	case "session_cron_carry":
		return `{"type":"session_cron_carry","tasks":[]}`
	case "projects_thread_ask":
		return `{"type":"projects_thread_ask","call":null}`
	case "goal_status":
		// Kept only when met or failed as JSON's true: then it sets nothing. Any other value is emptied, which only
		// ever ends a goal.
		if jsonTrue(attachment["met"]) || jsonTrue(attachment["failed"]) {
			return ""
		}
		condition, _ := rowText(attachment, "condition")
		quoted, _ := json.Marshal(condition)
		return `{"type":"goal_status","met":true,"sentinel":true,"condition":` + string(quoted) + `}`
	}
	return ""
}

// jsonTrue is whether value is JSON's true.
func jsonTrue(value json.RawMessage) bool {
	return string(bytes.TrimSpace(value)) == "true"
}

// answersArming is whether row, a user row, answers a call a resume arms again (s.arming), as _be reads its results:
// one of its tool_result blocks names such a call, or names none as text (an id the check couldn't have listed).
func (s *resumeSource) answersArming(row map[string]json.RawMessage) bool {
	for _, block := range rowBlocks(row) {
		var id string
		if what, _ := rowText(block, "type"); what == "tool_result" && (json.Unmarshal(block["tool_use_id"], &id) != nil || s.arming[id]) {
			return true
		}
	}
	return false
}

// resumeRowCopied is what a desk's copy holds of line, a row of type kind: line as it is, nil to leave it out (a type
// resumeRowKept doesn't keep, another agent's row), or line with what a resume would arm again emptied, every other
// byte as it was: an attachment that arms something put as its empty note (resumeEmptyNote), the result that answers
// a CronCreate or ScheduleWakeup call put as resumeEmptyResult.
func (s *resumeSource) resumeRowCopied(line []byte, row map[string]json.RawMessage, kind string) []byte {
	keep, _ := resumeRowKept(kind)
	switch {
	case !keep, (kind == "agent-setting" || kind == "agent-name") && !ownAgentRow(row, kind, s.GM):
		return nil
	case kind == "attachment":
		if note := resumeEmptyNote(rowFields(row["attachment"])); note != "" {
			return spliceField(line, "attachment", note)
		}
	case kind == "user":
		if _, there := row["toolUseResult"]; there && s.answersArming(row) {
			return spliceField(line, "toolUseResult", resumeEmptyResult)
		}
	}
	return line
}

// spliceField is line with the value of each of its top-level fields called name, as JSON.parse spells the name (the
// last one wins: each is put), set to value. The bytes of the line are walked once, so its other fields, their order
// and the NULs it starts with stay as they were. nil when it can't be walked so: read whole by the check, never here,
// but never copied half-read.
func spliceField(line []byte, name, value string) []byte {
	nuls := len(line) - len(bytes.TrimLeft(line, "\x00"))
	decoder := json.NewDecoder(bytes.NewReader(line[nuls:]))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil
	}
	var copied []byte
	at := 0 // the NULs too, as they were
	for decoder.More() {
		token, err := decoder.Token()
		after := nuls + int(decoder.InputOffset()) // just past the field's name
		var was json.RawMessage
		if err != nil || decoder.Decode(&was) != nil {
			return nil
		}
		if field, _ := token.(string); field == name {
			// Its value starts at the first byte past the name's colon and the space around it.
			start := after + len(line[after:]) - len(bytes.TrimLeft(line[after:], " \t\r\n:"))
			if start < at || start+len(was) > len(line) || !bytes.Equal(line[start:start+len(was)], was) {
				return nil
			}
			copied = append(append(copied, line[at:start]...), value...)
			at = start + len(was)
		}
	}
	return append(copied, line[at:]...)
}

// readResumeLine reads one line of reader: the line, its length, and whether a newline ended it. A line longer than
// resumeLineMost is read through, never held: its line is nil.
func readResumeLine(reader *bufio.Reader) (line []byte, length int64, ended bool, err error) {
	for {
		chunk, err := reader.ReadSlice('\n')
		length += int64(len(chunk))
		if length <= resumeLineMost {
			line = append(line, chunk...)
		} else {
			line = nil
		}
		switch {
		case err == bufio.ErrBufferFull:
			continue
		case err == nil:
			return line, length, true, nil
		case err == io.EOF:
			return nil, length, false, nil
		default:
			return nil, length, false, err
		}
	}
}

// copyInto copies the conversation into a desk's own Claude folder, deskClaude, just made for its start, where Claude
// Code looks for it from start, the desk's start folder with its links resolved: projects/<its name>/<id>.jsonl, and
// the source's tool-results beside it. Written through an os.Root of the desk's folder, each file new (never over one
// there), 0600; the transcript from the one file the check read, up to where the check said, and only if it hashes
// to what the check read (a rewrite in place since is refused, its copy removed). Any failure refuses the start
// whole: the hire's undo takes the desk's folder away. The copy leaves out the rows a resume would set the desk's own
// agent, modes or other state from (resumeRowsStripped): the account's file is only read.
func (s *resumeSource) copyInto(deskClaude, start string) error {
	name := claudeProjectName(start)
	if s.file == nil || name == "" {
		return resumeRefused(http.StatusInternalServerError, "Smolcorp couldn't copy that conversation into the hire's own Claude folder.")
	}
	root, err := os.OpenRoot(deskClaude)
	if err != nil {
		return errResumeCopy
	}
	defer root.Close()
	folder := filepath.Join("projects", name)
	if root.MkdirAll(folder, 0o700) != nil {
		return errResumeCopy
	}
	transcript := filepath.Join(folder, s.copyID()+".jsonl")
	out, err := root.OpenFile(transcript, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return errResumeCopy
	}
	copied, copiedSum, err := s.copyRows(out)
	changed := err == nil && (copied != s.end || !bytes.Equal(copiedSum, s.sum[:]))
	// The copy as written, read back through the same file as Claude Code will read it at the resume: a call held
	// there is refused on every path, whatever the switch (FXREALROWSR1).
	held := false
	if err == nil && !changed {
		held, err = copyHoldsHeldCall(out)
	}
	if closed := out.Close(); err == nil {
		err = closed
	}
	if err != nil || changed || held {
		_ = root.Remove(transcript) // never left torn, nor holding what wasn't checked, nor a held call
		switch {
		case err != nil:
			return errResumeCopy
		case changed:
			return errResumeChanged
		case s.own:
			return resumeRefused(http.StatusConflict, resumeOwnHeld)
		}
		return resumeRefused(http.StatusConflict, resumeMidCall)
	}
	return s.copyToolResults(root, filepath.Join(folder, s.copyID(), "tool-results"))
}

// heldMarker is how Claude Code 2.1.332 finds a held call's line in a transcript: by its text, before reading it.
var heldMarker = []byte(`"hook_deferred_tool"`)

// copyHoldsHeldCall is whether file, a desk's copy as written, holds a call held when its session ended, as Claude
// Code 2.1.332 reads one at a resume (fml @316966021), which it then runs unless CLAUDE_CODE_DISABLE_DEFERRED_TOOL_RESUME
// is set: the last 1 MiB (the first line dropped when cut), the last line there whose text holds "hook_deferred_tool"
// and that reads as a hook_deferred_tool attachment, its call's id as Ece takes it (@316545994), then a later line
// whose text holds "tool_use_id":"<id>" and that isn't a data-flow-records row, which answers it. So this check holds
// whatever the source's lines were, and whatever the switch.
//
// Wherever Claude Code would not read a line as this does, it is taken the safe way: a marker line that isn't JSON
// (where JSON.parse throws and Claude Code holds nothing) is held; a line naming the call that isn't JSON answers
// nothing; an id that isn't text, or that holds U+FFFD (an escaped lone surrogate, which JSON.parse keeps and Go
// reads as U+FFFD), is held. Each only refuses more.
func copyHoldsHeldCall(file *os.File) (bool, error) {
	info, err := file.Stat()
	if err != nil {
		return false, err
	}
	from := max(0, info.Size()-resumeHeldTail)
	tail := make([]byte, info.Size()-from)
	if n, err := file.ReadAt(tail, from); n != len(tail) {
		if err == nil {
			err = io.ErrUnexpectedEOF
		}
		return false, err
	}
	if !bytes.Contains(tail, heldMarker) {
		return false, nil
	}
	lines := bytes.Split(tail, []byte("\n"))
	if from > 0 {
		lines = lines[1:]
	}
	at, attachment := -1, map[string]json.RawMessage(nil)
	for i := len(lines) - 1; i >= 0 && at < 0; i-- {
		line := jsTrim(lines[i])
		if !bytes.Contains(line, heldMarker) {
			continue
		}
		if !json.Valid(line) {
			return true, nil
		}
		row := rowFields(line)
		if kind, _ := rowText(row, "type"); kind != "attachment" {
			continue
		}
		if fields := rowFields(row["attachment"]); fields != nil {
			if what, _ := rowText(fields, "type"); what == "hook_deferred_tool" {
				at, attachment = i, fields
			}
		}
	}
	if at < 0 {
		return false, nil
	}
	id, text := heldCallID(attachment)
	if !text || strings.ContainsRune(id, utf8.RuneError) {
		return true, nil
	}
	answer := []byte(`"tool_use_id":"` + id + `"`)
	for _, line := range lines[at+1:] {
		if !bytes.Contains(line, answer) {
			continue
		}
		if trimmed := jsTrim(line); json.Valid(trimmed) {
			if kind, _ := rowText(rowFields(trimmed), "type"); kind != "data-flow-records" {
				return false, nil
			}
		}
	}
	return true, nil
}

// heldCallID is a held call's id as Claude Code 2.1.332 takes it from its attachment (Ece: script?.toolUseID ??
// toolUseID), and whether it is text: the script's, when the script is an object holding one that isn't null (an
// empty one included), else the attachment's own.
func heldCallID(attachment map[string]json.RawMessage) (string, bool) {
	raw, there := rowFields(attachment["script"])["toolUseID"]
	if !there || jsonNull(raw) {
		raw, there = attachment["toolUseID"]
	}
	var id string
	if !there || jsonNull(raw) || json.Unmarshal(raw, &id) != nil {
		return "", false
	}
	return id, true
}

// jsonNull is whether value is JSON's null.
func jsonNull(value json.RawMessage) bool {
	return string(bytes.TrimSpace(value)) == "null"
}

// jsTrim is line without the white space JavaScript's String#trim takes off both ends (its WhiteSpace and
// LineTerminator: tab, VT, FF, space, U+00A0, U+FEFF, every other space separator, LF, CR, U+2028, U+2029).
func jsTrim(line []byte) []byte {
	return bytes.TrimFunc(line, func(r rune) bool {
		switch r {
		case '\t', '\v', '\f', ' ', '\u00a0', '\ufeff', '\n', '\r', '\u2028', '\u2029':
			return true
		}
		return unicode.Is(unicode.Zs, r)
	})
}

// copyID is the id the copy is written under (as), the conversation's own by default.
func (s *resumeSource) copyID() string { return cmpOr(s.as, s.ID) }

// resumeOwnCopy checks desk's own last session id, in its own Claude folder own, had in folder (its start folder, links
// resolved), and copies it there under a fresh id, through the one copy a hire's conversation goes through
// (FXGMRES-AGENTMODER1 N1, N2): what Bring back and Hand back resume, forked, so the desk runs as its start line and
// settings say, whatever its session came to hold (a desk past its guard, or T3 Code's run, can write it). The desk's
// file and its tool outputs are only read; the copy stays beside them, as a fork does. The fresh id, or the refusal.
func resumeOwnCopy(own, folder, id string, gm bool) (string, error) {
	source, err := openResumeSource(resumeAsk{ID: id, Account: own, Folder: folder, GM: gm, Own: true, Now: time.Now})
	if err != nil {
		return "", err
	}
	defer source.Close()
	if source.as, err = freshSessionID(); err != nil {
		return "", errResumeCopy
	}
	if err := source.copyInto(own, folder); err != nil {
		return "", err
	}
	return source.as, nil
}

// freshSessionID is a new conversation id as Claude Code makes one: a random UUID, version 4, in lower case.
func freshSessionID() (string, error) {
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "", err
	}
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	text := hex.EncodeToString(id[:])
	return text[:8] + "-" + text[8:12] + "-" + text[12:16] + "-" + text[16:20] + "-" + text[20:], nil
}

// copyRows writes to out what a desk's copy holds of each row of the transcript, up to where the check stopped
// (resumeRowCopied: a line that isn't a row is left out too), and says how much it read and the SHA-256 of all it read.
// The owner's yes, and the check, are bound to those bytes as read: the copy is kept only if they hash to what was
// checked, so what it holds is what the check let through, less the rows left out and the carried prompts emptied.
func (s *resumeSource) copyRows(out io.Writer) (read int64, sum []byte, err error) {
	hash := sha256.New()
	reader := bufio.NewReaderSize(io.NewSectionReader(s.file, 0, s.end), 64<<10)
	written := bufio.NewWriterSize(out, 64<<10)
	for {
		line, length, ended, err := readResumeLine(reader)
		if err != nil {
			return read, nil, err
		}
		if !ended || line == nil {
			// The end, or a line too long to have passed the check: either way, what is read is compared.
			return read + length, hash.Sum(nil), written.Flush()
		}
		hash.Write(line)
		read += length
		row := resumeRowOf(line)
		kind, _ := rowText(row, "type")
		if copied := s.resumeRowCopied(line, row, kind); copied != nil {
			if _, err := written.Write(copied); err != nil {
				return read, nil, err
			}
		}
	}
}

var (
	// errResumeCopy is a copy that couldn't be made: the hire is refused.
	errResumeCopy = resumeRefused(http.StatusInternalServerError, "Smolcorp couldn't copy that conversation into the hire's own Claude folder.")
	// errResumeChanged is a transcript that isn't what was checked any more (shorter, or rewritten in place).
	errResumeChanged = resumeRefused(http.StatusConflict, "That conversation changed while Smolcorp copied it, so nothing was copied: try again.")
)

// copyToolResults copies the source's <id>/tool-results/, where Claude Code keeps a conversation's large tool outputs,
// to to in root, when there is one. Its subagents' transcripts aren't copied: a resumed main thread doesn't read them.
// Once bound (bindToolResults), each must hash to what was bound, and none may come or go: a yes covers those bytes.
func (s *resumeSource) copyToolResults(root *os.Root, to string) error {
	made, copied := false, 0
	err := s.eachToolResult(func(name string, file *os.File, left int64) (int64, error) {
		if !made {
			if root.MkdirAll(to, 0o700) != nil {
				return 0, errResumeCopy
			}
			made = true
		}
		out, err := root.OpenFile(filepath.Join(to, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return 0, errResumeCopy
		}
		sum := sha256.New()
		n, err := io.Copy(io.MultiWriter(out, sum), io.LimitReader(file, left+1))
		if closed := out.Close(); err == nil {
			err = closed
		}
		copied++
		if want, bound := s.tools[name]; err == nil && s.tools != nil && (!bound || !bytes.Equal(sum.Sum(nil), want[:])) {
			return n, errResumeChanged
		}
		return n, err
	})
	if err == nil && s.tools != nil && copied != len(s.tools) {
		return errResumeChanged
	}
	return err
}

// bindToolResults reads each of the source's tool outputs through the same reader the copy uses, and keeps its hash:
// what an owner's yes to carry this conversation covers, with the transcript as checked (RT126GMRESUMEDR1 N3).
func (s *resumeSource) bindToolResults() error {
	tools := map[string][sha256.Size]byte{}
	err := s.eachToolResult(func(name string, file *os.File, left int64) (int64, error) {
		sum := sha256.New()
		n, err := io.Copy(sum, io.LimitReader(file, left+1))
		tools[name] = [sha256.Size]byte(sum.Sum(nil))
		return n, err
	})
	if err == nil {
		s.tools = tools
	}
	return err
}

// bound is what an owner's yes to carry this conversation is bound to, never shown: its id, the bytes its check read
// (to where the copy stops, and their hash) and, once bound, each tool output's name and hash. The same conversation
// with one byte more, or one tool output changed, is bound to another.
func (s *resumeSource) bound() string {
	bound := sha256.New()
	fmt.Fprintf(bound, "%s\x00%d\x00%x", s.ID, s.end, s.sum)
	for _, name := range slices.Sorted(maps.Keys(s.tools)) {
		fmt.Fprintf(bound, "\x00%s\x00%x", name, s.tools[name])
	}
	return hex.EncodeToString(bound.Sum(nil))
}

// eachToolResult hands each of the source's <id>/tool-results/ entries to visit, opened through the core's reader
// (openHireFile), from the account's projects folder down, no link followed, with the bytes the caps leave; visit says
// how many it read. A folder, a link, a fifo or a device there refuses the hire, without waiting on it, and so do more
// entries or bytes than the caps. None there is none to visit. A refusal visit returns is passed on as it is.
func (s *resumeSource) eachToolResult(visit func(name string, file *os.File, left int64) (int64, error)) error {
	refused := resumeRefused(http.StatusConflict, "That conversation's tool outputs aren't plain files Smolcorp can copy, or there are too many: start fresh.")
	dir, err := openHireFolder(s.projects, []string{s.project, s.ID})
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return refused
	}
	defer dir.Close()
	results, err := hireFolderStep(dir, "tool-results")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return refused
	}
	defer results.Close()
	listing, err := results.Open(".")
	if err != nil {
		return refused
	}
	entries, err := listing.ReadDir(resumeToolResultsMost + 1)
	listing.Close()
	if err != nil && err != io.EOF || len(entries) > resumeToolResultsMost {
		return refused
	}
	left := resumeToolResultsBytesMost
	for _, entry := range entries {
		if !entry.Type().IsRegular() {
			return refused
		}
		file, info, err := openHireFile(s.projects, filepath.Join(s.projects, s.project, s.ID, "tool-results", entry.Name()))
		if err != nil {
			return refused
		}
		if info.Size() > left {
			file.Close()
			return refused
		}
		read, err := visit(entry.Name(), file, left)
		file.Close()
		var refusal *hireRefusal
		if errors.As(err, &refusal) {
			return err
		}
		if left -= read; err != nil || left < 0 {
			return refused
		}
	}
	return nil
}

// startRefusal is why the engine won't start r with this conversation, before anything is made, or nil: a Claude
// Code role on a subscription account only (an API-key hire's and an ACP agent's start aren't checked for it), and
// the very role the conversation was checked for (the GM's agent rows are let through for the GM alone).
func (s *resumeSource) startRefusal(r engineRequest) error {
	switch {
	case agentOrClaude(r.Role.Agent) != Claude || Agent(r.Role.Agent).IsACP():
		return resumeRefused(http.StatusConflict, "Only a Claude Code hire can keep a conversation.")
	case r.APIKey:
		return resumeRefused(http.StatusConflict, "A hire on the API key can't keep a conversation yet: start fresh.")
	case s.GM != (r.Role.ID == gmRole):
		return resumeRefused(http.StatusInternalServerError, "Smolcorp checked that conversation for another role.")
	}
	return nil
}

// placeRefusal is why a hire made at place can't carry this conversation, or "": the conversation was had in the
// folder the hire was asked for, as checked (DSGMRESUME §2.2). In that folder itself, or, with a worktree of its own,
// in the checkout that worktree was made from, at the same place in it. Never a General Manager's own folder.
func (s *resumeSource) placeRefusal(place hirePlace) string {
	if placedInGMFolder(place.Note) {
		return "That folder is a General Manager's own, so a hire there can't keep a conversation: start fresh."
	}
	asked := trustedSpelling(place)
	if place.Worktree != "" {
		rest, err := filepath.Rel(place.Worktree, place.Folder)
		if err != nil || rest != "." && !filepath.IsLocal(rest) {
			return "Smolcorp couldn't tell where in its worktree the hire starts, so it keeps no conversation: start fresh."
		}
		asked = filepath.Join(place.Repo, rest)
	}
	if asked != s.Folder {
		return "Pick a conversation you had in " + shownInWords(asked) + " itself."
	}
	return ""
}

// resumeStartFolder is where a hire made at place starts, as Claude Code knows it (links resolved): where the copy
// goes, under its project name there, and the folder its first SessionStart must name. With a worktree of its own,
// the worktree, at the same place in it as the folder asked for (DSGMRESUME §2.2).
func resumeStartFolder(place hirePlace) string {
	if place.Worktree != "" {
		return place.Folder
	}
	return trustedSpelling(place)
}

// resumedWords open a resumed desk's first message (DSGMRESUME §1.3): its brief or introduction follows, as at a
// fresh start.
func resumedWords(role Role, folder string) string {
	return "Smolcorp started you again as " + shownInWords(role.Name) + ", in " + shownInWords(folder) + "; your earlier conversation is above."
}

// resumedWorktreeWords tell a desk carrying on a conversation in a worktree of its own where it works now, and that
// the paths and the backups of the conversation above are the checkout's (DSGMRESUME §2.2, RT126GMRESUMED O5); "" for
// a desk in the folder itself.
func resumedWorktreeWords(place hirePlace) string {
	if place.Worktree == "" {
		return ""
	}
	checkout := shownInWords(place.Repo)
	return " You now work in " + shownInWords(place.Folder) + ", on branch " + shownInWords(place.Branch) + ", a worktree of " + checkout +
		". Paths under " + checkout + " in your conversation above are the main checkout: make your changes here instead." +
		" /rewind can't restore files of the conversation above."
}

// resumeRecordsRefusal is why the core's records keep conversation id from being carried into a desk, or "" (DSGMRESUME
// §1.5 step 5, by records, never by the text): the GM started by hand's, one a desk reported, one a hire's row names
// (hireNamesSession), or one still open. The caller holds d.mu.
func (d *Deck) resumeRecordsRefusal(id string) string { return d.resumeRecordsRefusalAdopting(id, "") }

// resumeRecordsRefusalAdopting is resumeRecordsRefusal for Make this my hired General Manager (gmadopt.go), which keeps
// the GM started by hand's own conversation adopted: that one refusal is left out for it, and nothing else
// (RT126GMRESUMEDR1 N8). Still open, or a desk's, it is refused all the same; one the records keep only as found in the
// folder for your hires at their first start is from before this update, and said so (adoptBeforeUpdate), never "a
// desk's" (RT126GMRES-FINAL N1). The caller holds d.mu.
func (d *Deck) resumeRecordsRefusalAdopting(id, adopted string) string {
	const desks = "That conversation is a Smolcorp desk's, not yours."
	if (adopted == "" || id != adopted) && (id == d.gmHand.session || id == d.gmHand.remembered) {
		return "That conversation is your General Manager started by hand's, so Smolcorp doesn't copy it into a desk."
	}
	live, gone := d.sessions.Get(id), d.sessions.Revivable(id)
	if live != nil && live.reportedBy != "" || gone != nil && gone.reportedBy != "" {
		return desks
	}
	if file := readRegistry(registryPath(), false); recordsNameSession(file, id) {
		if adopted != "" && id == adopted && adoptedBeforeUpdate(file, id) {
			return adoptBeforeUpdate
		}
		return desks
	}
	if live != nil {
		return "That conversation is still open (in " + shownInWords(live.Folder) + "): end it there with /exit, then try again."
	}
	return ""
}

// hireNamesSession is whether hire h's row names conversation id as one of its desk's: Take over's session and the
// copy of its transcript it made, and the core's records of its desk's sessions (hireRecordsSession). Records kept
// after a fire count too.
func hireNamesSession(h Hire, id string) bool {
	return h.T3Session == id || h.T3Transcript != "" && filepath.Base(filepath.Clean(h.T3Transcript)) == id+".jsonl" ||
		hireRecordsSession(h, id)
}
