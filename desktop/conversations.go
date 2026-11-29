package desktop

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// GET /setup/conversations?account=<name> (DSGMRESUME §1.4, piece R2): the conversations Setup offers to keep when it
// hires your General Manager, in the folder for your hires, on the account it would be hired on. The page's alone
// (goOnlyRoutes), and where Smolcorp has its own Settings window, that window's alone (windowOnlyReads): it shows
// the owner's own titles and first prompts.
//
// Each is shown as Claude Code's own /resume picker shows it: its title, else its first prompt, with its date and
// size. What is left out is left out by the core's records, never by its text (resumeRecordsRefusal: the GM started
// by hand's, any desk's, any still open; and any from before the records began, recordsBegan), and so is a file dated
// ahead of now or one the hire's own check would refuse
// (openResumeSource reads the whole file, so the list offers only what the hire takes). A conversation that opens
// with one of Smolcorp's own start messages is marked, never hidden: an earlier GM's is the one most worth keeping.
// No path comes from the request: the account is the core's own by name, the folder the core's own setting.
//
// Those from before the records (FXGMRES-OLDER): every answer says in two headers how many of the folder's last
// written before the records began are the Older group's or left out of it by its caps or its check
// (conversationsOlderHeader: never one the records name or one a start message opens, RT126GMRES-OLDER O3), and when
// the records began (conversationsSinceHeader, recordsBegan's bound), with, while that is ahead of now, why
// (conversationsAheadHeader), so the list keeps its shape. With older=1, the
// page's own Older group follows the list, each marked older, with its first prompt and folder besides: the owner
// alone may pick one (resumeAsk.Older). One a Smolcorp start message opens is never in it: its text says a desk's,
// and older means only an unknown author.

const (
	// conversationsMost is how many the list offers, newest first; conversationsCheckMost how many it reads whole to
	// find them, so a folder of many refused ones still answers soon.
	conversationsMost      = 10
	conversationsCheckMost = 20
	// conversationsCountMost is how many of those from before the records left out of the Older group are read, past
	// its caps, for a start message that would leave them out of its count too (startMarked).
	conversationsCountMost = 200
	// conversationTitleMost is where a title or first prompt is cut, in characters, as Claude Code cuts a first prompt.
	conversationTitleMost = 200
	// conversationUnshown stands for a title the owner can't be shown as it is (unshowable), or none at all.
	conversationUnshown = "(Smolcorp can't show this one's title)"
	// resumeOnlyAMac is a resume refused off a Mac (DSGMRESUME §6.2), in openResumeSource's words.
	resumeOnlyAMac = "Keeping a conversation works only on a Mac for now: start fresh."
	// resumeNoWorktree answers Start here's GM asked for with both a worktree of its own and a conversation.
	resumeNoWorktree = "Your General Manager keeps a conversation only when it works in the folder for your hires itself: hire it without a worktree of its own."
	// conversationsOlderHeader is the count of the conversations from before the records shown under Older (with
	// older=1) or left out of it by its caps or its check; conversationsSinceHeader is when the records began, in
	// milliseconds (recordsBegan); conversationsAheadHeader, there only while that is ahead of now, why
	// (recordsAheadWhy: "clock" or "unreadable"), so the page never names a moment to come as the records' start.
	conversationsOlderHeader = "Smolcorp-Older"
	conversationsSinceHeader = "Smolcorp-Records-Since"
	conversationsAheadHeader = "Smolcorp-Records-Ahead"
)

// conversationEntry is one conversation the list offers. Modified and Size are the file's as checked.
type conversationEntry struct {
	ID string `json:"id"`
	// Title is its custom title, else its AI title, else its first prompt (TitleIs "title" or "prompt"), on one line;
	// conversationUnshown with TitleIs "none".
	Title    string    `json:"title"`
	TitleIs  string    `json:"titleIs"`
	Modified time.Time `json:"modified"`
	Size     int64     `json:"size"`
	// Mark is "gm" for one that opens with a General Manager's start message, "desk" for another Smolcorp start
	// message, "" for none.
	Mark string `json:"mark"`
	// Older is one from before the records, in the Older group (older=1 alone), with its first prompt (Prompt, when its
	// Title is a title) and the folder it was had in.
	Older  bool   `json:"older,omitempty"`
	Prompt string `json:"prompt,omitempty"`
	Folder string `json:"folder,omitempty"`
}

// conversationsAnswer is GET /setup/conversations' answer: the list, how many from before the records are under Older
// or left out of it (conversationsOlderHeader), and when the records began.
type conversationsAnswer struct {
	list  []conversationEntry
	older int
	since time.Time
}

// setupResumePlace is where Setup's General Manager would keep a conversation from: the config folder of the account
// named (Smolcorp's own list, "" for the only one), and the folder for your hires with its links resolved, where it
// starts (hireGMFromSetup, NoWorktree) and as Claude Code names a conversation's place. Or a status and why not.
// With folderAsked, the folder setup's hire sheet picked instead (DSGMRESUME §2.1), checked and resolved as that
// hire's own folder is (checkedSetupFolder), so the list offers what that hire's check would take.
func (d *Deck) setupResumePlace(accountName, folderAsked string) (account, folder string, status int, why string) {
	if !resumeOnThisSystem {
		return "", "", http.StatusConflict, resumeOnlyAMac
	}
	d.mu.Lock()
	hireFolder, saved := d.config.HireFolder, slices.Clone(d.config.ClaudeProfiles)
	d.mu.Unlock()
	given, ok := existingFolder(hireFolder)
	if folderAsked != "" {
		if given, status, why = checkedSetupFolder(folderAsked, homeDir); status != 0 {
			return "", "", status, why
		}
	} else if !ok {
		return "", "", http.StatusConflict, chooseHireFolderFirst
	}
	named, status, why := resumeAccount(accountName, saved)
	if status != 0 {
		return "", "", status, why
	}
	if folderAsked != "" {
		return named.Dir, given, 0, "" // checkedSetupFolder resolved it already, as the hire's own
	}
	if folder, ok = resolvedFolder(given); !ok || !filepath.IsAbs(folder) {
		return "", "", http.StatusConflict, "Smolcorp couldn't resolve the folder for your hires, so it can't find its conversations."
	}
	return named.Dir, filepath.Clean(folder), 0, ""
}

// resumeAccount is the Claude account a conversation is kept from: the one named, from Smolcorp's own list of the
// saved ones ("" for the only one), or a status and why not. Their folders are looked in without the deck's lock, as
// hireWith does. A test copy never hires on the default account, so it keeps none of that account's conversations.
func resumeAccount(accountName string, saved []claudeProfile) (claudeProfile, int, string) {
	accounts := claudeAccountList(saved)
	if status, why := claudeAccountRefusal(accountName, accounts); status != 0 {
		return claudeProfile{}, status, why
	}
	named, ok := claudeAccountNamed(accountName, accounts)
	if !ok {
		return claudeProfile{}, http.StatusBadRequest, "Say which Claude account to hire on."
	}
	configDir := named.Dir
	if named.Name == claudeDefaultName {
		configDir = ""
	}
	if err := testCopyRefusal(testCopyPort(), string(Claude), configDir); err != nil {
		return claudeProfile{}, refusalStatus(err), err.Error()
	}
	return named, 0, ""
}

// lastConversation is the GM's `--resume last` (DSGMRESUME §2.3): the newest conversation in folder on the account
// at account that the hire's own check takes, of those setup's list would read (conversationsCheckMost), and that
// opens with none of Smolcorp's start messages, so the GM's shorthand never lands on a desk's (RT126GMRESUMEDR1 O1).
// One from before the records began is never it, as in setup's list (RT126GMRES-INT N2). Open, for the caller to
// close; or a status and why there is none.
func (d *Deck) lastConversation(account, folder string, gm bool) (*resumeSource, int, string) {
	if refusal := claudeResumeVersionRefusal(); refusal != nil {
		return nil, refusal.Status, refusal.Message
	}
	none := "Smolcorp found no conversation of the owner's in " + shownInWords(folder) + " on that account that a hire could keep."
	project := claudeProjectName(folder)
	if project == "" {
		return nil, http.StatusConflict, "This folder's path is too long for Smolcorp to find its conversations."
	}
	projects := filepath.Join(cmp.Or(account, filepath.Join(homeDir, ".claude")), "projects")
	dir, err := openHireFolder(projects, []string{project})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, http.StatusNotFound, none
	}
	if err != nil {
		return nil, http.StatusConflict, "Smolcorp couldn't read this account's conversations in that folder."
	}
	since := recordsBegan()
	found, _ := newestConversations(dir, since, time.Now()) // never one from before the records (FXGMRES-OLDER)
	dir.Close()
	checked := 0
	for _, id := range found {
		if checked == conversationsCheckMost {
			break
		}
		if d.resumeRecords(id) != "" {
			continue
		}
		checked++
		source, err := openResumeSource(resumeAsk{ID: id, Account: account, Folder: folder, GM: gm, Records: d.resumeRecords,
			Since: since, Now: time.Now, VersionChecked: true})
		if err != nil {
			continue
		}
		if conversationShown(source).Mark == "" {
			return source, 0, ""
		}
		source.Close()
	}
	return nil, http.StatusNotFound, none
}

// resumeRecords is resumeRecordsRefusal with the deck's lock taken around it alone, never across a transcript's read.
func (d *Deck) resumeRecords(id string) string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.resumeRecordsRefusal(id)
}

// openSetupResume checks conversation id for Start here's General Manager on the account named and opens it, held
// for the engine's copy, before anything is made or any switch turned (DSGMRESUME §1.5 steps 2 to 6, with
// RT126GMRESUMEDR1 N6: nothing is made and no cooldown spent for a refusal). The caller closes it. adopted is the
// conversation of the GM started by hand Make this my hired General Manager keeps (gmadopt.go), "" for none: only it
// is spared the refusal of the GM started by hand's own. One from before the records is refused for it too, in the
// adopt's own words (adoptDatedWords, RT126GMRES-FINAL N1). Otherwise it is the owner's pick from Start here's
// Older group (FXGMRES-OLDER): its route takes a conversation from the page's own key alone.
func (d *Deck) openSetupResume(id, accountName, adopted string) (*resumeSource, int, string) {
	account, folder, status, why := d.setupResumePlace(accountName, "")
	if status != 0 {
		return nil, status, why
	}
	records := func(id string) string {
		d.mu.Lock()
		defer d.mu.Unlock()
		return d.resumeRecordsRefusalAdopting(id, adopted)
	}
	since := recordsBegan()
	source, err := openResumeSource(resumeAsk{ID: id, Account: account, Folder: folder, GM: true, Records: records, Since: since,
		Older: adopted == "", Now: time.Now})
	if err != nil {
		var refused *hireRefusal
		if errors.As(err, &refused) {
			if adopted != "" && adopted == id && refused.Message == resumeBeforeRecords {
				return nil, refused.Status, adoptDatedWords(since, time.Now())
			}
			return nil, refused.Status, refused.Message
		}
		return nil, http.StatusInternalServerError, err.Error()
	}
	source.adopted = adopted != "" && adopted == id
	return source, 0, ""
}

// conversationsFor is GET /setup/conversations' answer for the account named: 200 and the list, newest first (none
// when the folder has no conversations there), or a status and the words that say why none can be kept. Start here's
// General Manager's list is the folder for your hires'; with folderAsked, setup's hire sheet's list is that folder's,
// checked as a hire of a role other than the GM (an agent of its own refused), so it offers none the sheet's hire
// would refuse. With older, the Older group follows it (FXGMRES-OLDER).
func (d *Deck) conversationsFor(accountName, folderAsked string, older bool) (int, any) {
	account, folder, status, why := d.setupResumePlace(accountName, folderAsked)
	if status != 0 {
		return status, why
	}
	if refusal := claudeResumeVersionRefusal(); refusal != nil {
		return refusal.Status, refusal.Message
	}
	project := claudeProjectName(folder)
	if project == "" {
		return http.StatusConflict, "This folder's path is too long for Smolcorp to find its conversations."
	}
	projects := filepath.Join(account, "projects")
	since := recordsBegan()
	answer := conversationsAnswer{list: []conversationEntry{}, since: since}
	dir, err := openHireFolder(projects, []string{project})
	if errors.Is(err, fs.ErrNotExist) {
		return http.StatusOK, answer
	}
	if err != nil {
		if folderAsked != "" {
			return http.StatusConflict, "Smolcorp couldn't read this account's conversations in that folder."
		}
		return http.StatusConflict, "Smolcorp couldn't read this account's conversations in the folder for your hires."
	}
	found, before := newestConversations(dir, since, time.Now())
	dir.Close()
	checked, kept := 0, 0
	for _, id := range found {
		if kept == conversationsMost || checked == conversationsCheckMost {
			break
		}
		if d.resumeRecords(id) != "" {
			continue // a desk's, the GM started by hand's, or still open: by the records, nothing opened
		}
		checked++
		source, err := openResumeSource(resumeAsk{ID: id, Account: account, Folder: folder, GM: folderAsked == "", Records: d.resumeRecords,
			Since: since, Now: time.Now, VersionChecked: true})
		if err != nil {
			continue // the hire would refuse it: not offered
		}
		answer.list = append(answer.list, conversationShown(source))
		source.Close()
		kept++
	}
	// The Older group, and its count (RT126GMRES-OLDER O3): those shown in it, and those left out by its caps or its
	// check, never one the records name or one a Smolcorp start message opens (a desk's, by its text). Its own caps,
	// as the list's; past them, each is read for its start message alone (startMarked), up to conversationsCountMost.
	checked, kept = 0, 0
	read := 0
	for _, id := range before {
		if d.resumeRecords(id) != "" {
			continue
		}
		if kept < conversationsMost && checked < conversationsCheckMost {
			checked++
			source, err := openResumeSource(resumeAsk{ID: id, Account: account, Folder: folder, GM: folderAsked == "", Records: d.resumeRecords,
				Since: since, Older: true, Now: time.Now, VersionChecked: true})
			if err == nil {
				entry := conversationShown(source)
				prompt, _ := firstPrompt(spanRows(source.file, 0, min(resumeHead, source.end), source.end))
				source.Close()
				if entry.Mark != "" {
					continue // a Smolcorp start message opens it: a desk's by its text, never an unknown author's
				}
				entry.Older, entry.Folder = true, folder
				if entry.TitleIs == "title" {
					entry.Prompt = showableTitle(prompt)
				}
				if older {
					answer.list = append(answer.list, entry)
				}
				answer.older++
				kept++
				continue
			}
		}
		// Left out: past the caps, or the hire's check refuses it. Past conversationsCountMost such reads, one is
		// counted unread: Smolcorp can't tell it from a desk's.
		if read < conversationsCountMost {
			read++
			if startMarked(projects, project, id) {
				continue
			}
		}
		answer.older++
	}
	return http.StatusOK, answer
}

// startMarked is whether conversation id in project opens with one of Smolcorp's start messages, from the first
// 64 KiB of its transcript alone, as the list marks one (conversationShown); false for one that isn't a plain file
// Smolcorp can read.
func startMarked(projects, project, id string) bool {
	file, info, err := openHireFile(projects, filepath.Join(projects, project, id+".jsonl"))
	if err != nil {
		return false
	}
	defer file.Close()
	_, first := firstPrompt(spanRows(file, 0, min(resumeHead, info.Size()), info.Size()))
	return conversationMark(first) != ""
}

// newestConversations are the ids of the plain <UUID>.jsonl files in dir, newest first by their dates, those dated
// ahead of now (more than a clock's skew) left out: a file can't top the list by its date. Those dated before since,
// when the records began (recordsBegan), are apart (before), newest first, none of them read whole.
func newestConversations(dir *os.Root, since, now time.Time) (found, before []string) {
	listing, err := dir.Open(".")
	if err != nil {
		return nil, nil
	}
	entries, _ := listing.ReadDir(-1)
	listing.Close()
	type dated struct {
		id string
		at time.Time
	}
	var all []dated
	for _, entry := range entries {
		id, ok := strings.CutSuffix(entry.Name(), ".jsonl")
		if !ok || !t3SessionShape.MatchString(id) || id != strings.ToLower(id) || !entry.Type().IsRegular() {
			continue
		}
		info, err := dir.Lstat(entry.Name())
		if err != nil || !info.Mode().IsRegular() || info.ModTime().After(now.Add(resumeFutureSkew)) {
			continue
		}
		all = append(all, dated{id, info.ModTime()})
	}
	slices.SortStableFunc(all, func(a, b dated) int { return b.at.Compare(a.at) })
	for _, f := range all {
		if f.at.Before(since) {
			before = append(before, f.id)
		} else {
			found = append(found, f.id)
		}
	}
	return found, before
}

// conversationShown is how the list shows a conversation checked: from the head and the tail of what its check read
// (64 KiB each), as Claude Code's /resume picker reads them (DSGMRESUME §1.2).
func conversationShown(s *resumeSource) conversationEntry {
	entry := conversationEntry{ID: s.ID, Size: s.end, TitleIs: "none", Title: conversationUnshown}
	if info, err := s.file.Stat(); err == nil {
		entry.Modified = info.ModTime().UTC()
	}
	head := spanRows(s.file, 0, min(resumeHead, s.end), s.end)
	tail := spanRows(s.file, max(0, s.end-resumeHead), s.end, s.end)
	prompt, first := firstPrompt(head)
	entry.Mark = conversationMark(first)
	title, is := "", ""
	for _, kind := range [][2]string{{"custom-title", "customTitle"}, {"ai-title", "aiTitle"}} {
		if title = lastRowText(tail, kind[0], kind[1]); title == "" {
			title = lastRowText(head, kind[0], kind[1])
		}
		if title != "" {
			is = "title"
			break
		}
	}
	if title == "" && prompt != "" {
		title, is = prompt, "prompt"
	}
	if shown := showableTitle(title); shown != "" {
		entry.Title, entry.TitleIs = shown, is
	}
	return entry
}

// spanRows are the whole lines of file between from and to, as rows (a line that isn't an object left out): a line
// cut at either end of the span is left out, the end of what was checked (end) being a line's end.
func spanRows(file io.ReaderAt, from, to, end int64) []map[string]json.RawMessage {
	if to <= from {
		return nil
	}
	data := make([]byte, to-from)
	n, _ := file.ReadAt(data, from)
	data = data[:n]
	if from > 0 {
		var one [1]byte
		if _, err := file.ReadAt(one[:], from-1); err != nil || one[0] != '\n' {
			_, data, _ = bytes.Cut(data, []byte("\n"))
		}
	}
	if from+int64(len(data)) < end || to < end {
		if last := bytes.LastIndexByte(data, '\n'); last >= 0 {
			data = data[:last+1]
		} else {
			data = nil
		}
	}
	var rows []map[string]json.RawMessage
	for _, line := range bytes.Split(data, []byte("\n")) {
		if row := rowFields(line); row != nil {
			rows = append(rows, row)
		}
	}
	return rows
}

// lastRowText is the last non-empty text field of the rows of kind: the last wins, as Claude Code reads a title.
func lastRowText(rows []map[string]json.RawMessage, kind, field string) string {
	for i := len(rows) - 1; i >= 0; i-- {
		if got, _ := rowText(rows[i], "type"); got == kind {
			if text, _ := rowText(rows[i], field); strings.TrimSpace(text) != "" {
				return text
			}
		}
	}
	return ""
}

// onlyATag is a prompt line that is a tag of Claude Code's own (a command's output, a reminder) or an interruption:
// never a conversation's first prompt.
var onlyATag = regexp.MustCompile(`^(<[A-Za-z][A-Za-z0-9_-]*[ >]|\[Request interrupted)`)

// firstPrompt is a conversation's first prompt as Claude Code's picker shows it (DMe, 2.1.332), from rows: the first
// user row that isn't meta, a compact summary or a tool's result; its text on one line; a slash command as itself, a
// shell line as "! <it>", a line that is only a tag skipped; a command with no words kept only if nothing follows.
// first is that row's text as written, for its mark ("" when the prompt is a command's).
func firstPrompt(rows []map[string]json.RawMessage) (prompt, first string) {
	command := ""
	for _, row := range rows {
		if kind, _ := rowText(row, "type"); kind != "user" || string(row["isMeta"]) == "true" || string(row["isCompactSummary"]) == "true" {
			continue
		}
		content := rowFields(row["message"])["content"]
		var texts []string
		var text string
		var blocks []map[string]json.RawMessage
		switch {
		case json.Unmarshal(content, &text) == nil:
			texts = []string{text}
		case json.Unmarshal(content, &blocks) == nil:
			if slices.ContainsFunc(blocks, func(b map[string]json.RawMessage) bool { kind, _ := rowText(b, "type"); return kind == "tool_result" }) {
				continue
			}
			for _, block := range blocks {
				if kind, _ := rowText(block, "type"); kind == "text" {
					text, _ := rowText(block, "text")
					texts = append(texts, text)
				}
			}
		}
		for _, text := range texts {
			line := strings.TrimSpace(strings.ReplaceAll(text, "\n", " "))
			if name := taggedText(line, "command-name"); name != "" {
				if args := strings.TrimSpace(taggedText(line, "command-args")); args != "" {
					return name + " " + args, ""
				}
				if command == "" {
					command = name
				}
				continue
			}
			if shell := taggedText(line, "bash-input"); shell != "" {
				return "! " + shell, ""
			}
			if line == "" || onlyATag.MatchString(line) {
				continue
			}
			return line, text
		}
	}
	return command, ""
}

// taggedText is what <tag>…</tag> holds in text, "" for none.
func taggedText(text, tag string) string {
	_, after, ok := strings.Cut(text, "<"+tag+">")
	if !ok {
		return ""
	}
	inside, _, _ := strings.Cut(after, "</"+tag+">")
	return strings.TrimSpace(inside)
}

// conversationMark marks a conversation by its first user message, first (DSGMRESUME §1.4): "gm" for a General
// Manager's start (its introduction, today's words), "desk" for another start message of Smolcorp's (a brief line, a
// first message with or without answers, a resumed desk's), "" for anything else. A mark, never a filter.
func conversationMark(first string) string {
	switch {
	case strings.Contains(first, "You are the General Manager of this team."):
		return "gm"
	case strings.HasPrefix(first, "Read `") && strings.Contains(first, "it's your brief, as my "),
		strings.HasPrefix(first, "You've started in "),
		strings.HasPrefix(first, "Smolcorp started you again as "):
		return "desk"
	}
	return ""
}

// showableTitle is text on one line (every run of blanks one space), cut to conversationTitleMost characters with
// "…", or "" when it is empty or unshowable refuses it (a character the owner can't see as it is, a look-alike).
func showableTitle(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	if utf8.RuneCountInString(text) > conversationTitleMost {
		text = strings.TrimSpace(string([]rune(text)[:conversationTitleMost])) + "…"
	}
	if text == "" || unshowable("title", text, 4*conversationTitleMost+8) != "" {
		return ""
	}
	return text
}
