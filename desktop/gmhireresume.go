package desktop

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"
)

// The General Manager's hire that carries on one of the owner's conversations (DSGMRESUME §2.3, piece R6a). Only the
// owner's own act moves their conversation into a desk: their click in Setup, or their yes to an ask. So POST
// /setup/gm/hire with "resume" (a conversation's id, or "last") from the GM's token checks the conversation as any
// hire's is (openResumeSource) and then asks the owner, in the grant record (grants.go), with words the core alone
// builds from the conversation and the hire as checked. The GM is told the ask's id and a brief that never carries
// the conversation's title or first prompt. The same request again, once the owner said yes, goes through once; a yes
// is bound to the very bytes checked (the transcript and its tool outputs), so a conversation the owner went on with
// since is a new ask. The ask is made in hireWith, after every refusal that needs no ask and before the cooldown is
// spent or anything is made, so a retry while the owner hasn't answered spends nothing (RT126GMRESUMEDR1 N6).

const (
	// resumeAskTitleMost and resumeAskPromptMost are where the ask cuts a conversation's title and its first prompt,
	// in characters, as Claude Code's picker cuts them.
	resumeAskTitleMost  = 120
	resumeAskPromptMost = 200
	// resumeLast is the GM's word for its owner's newest conversation in the folder (lastConversation).
	resumeLast = "last"
)

// resumeReadSpacing is how often the GM's hire may read one of the owner's conversations to ask about it: each read
// hashes the transcript and its tool outputs, up to 512 MiB, so a GM asking in a loop can't keep the disk busy
// (RT126GMRES-R6A O4). Longer than a hire's cooldown, shorter than `gm hire --wait`'s rhythm (10 s). A var for the tests.
var resumeReadSpacing = 5 * time.Second

// resumeReadTooSoon is what a GM asking again within resumeReadSpacing is told.
const resumeReadTooSoon = "Smolcorp read a conversation for your General Manager a moment ago. Try again in a few seconds."

// resumeOlderOwnersOnly is all a GM (or an MCP key, as the GM) is told when the conversation it named is from before
// the records began, or isn't there, or when "last" finds none (FXGMRES-OLDER, the owner's narrowing): one answer for
// all, so it can't tell an older one's id from none, nor count them. Its ask is never made: nothing of the
// conversation reaches the GM or the grant record.
const resumeOlderOwnersOnly = "There are older conversations in Setup that only your owner can look at and pick."

// gmHireResume checks the conversation a hire through POST /setup/gm/hire would carry on (the body's "resume", given)
// before anything is made: of a role a conversation can be kept on, of the hire's own account, had in the folder the
// hire was asked for (as checked), by the core's records not a desk's. It answers that conversation held open for the
// engine's copy (the caller closes it, nil when none was named) and, for anyone but the owner's page, the ask to put
// to the owner (decideResume, in hireWith). Or a status and why not, with nothing open. by tells this GM from another
// (gmTokenTag, "" for an MCP key or the page): a yes is the asking GM's alone (RT126GMRES-R6A O5).
func (d *Deck) gmHireResume(asker actor, by string, given any, role Role, folder, account, nickname string) (*resumeSource, *resumeGrant, int, string) {
	id, isText := given.(string)
	if given != nil && !isText {
		return nil, nil, http.StatusBadRequest, "The conversation to keep is named by its id, or last."
	}
	if id = strings.TrimSpace(id); id == "" {
		return nil, nil, 0, ""
	}
	// Who asks, first: the owner's page, or the GM (and an MCP key, as the GM) to ask the owner. Nobody else.
	if v := decideResume(asker, resumeGrant{}); v.kind == verdictRefuse {
		return nil, nil, v.status, v.why
	}
	if why := resumeHireRefusal(role, false, false); why != "" {
		return nil, nil, http.StatusConflict, why
	}
	if folder == "" {
		return nil, nil, http.StatusConflict, setupHireNeedsFolder
	}
	d.mu.Lock()
	saved := d.config.ClaudeProfiles
	d.mu.Unlock()
	named, status, why := resumeAccount(account, saved)
	if status != 0 {
		return nil, nil, status, why
	}
	// The GM's reads are spaced, before any is made; the owner's own pick isn't.
	if asker.kind() != "page" {
		d.mu.Lock()
		soon := time.Since(d.gmResumeReadAt) < resumeReadSpacing
		if !soon {
			d.gmResumeReadAt = time.Now()
		}
		d.mu.Unlock()
		if soon {
			return nil, nil, http.StatusTooManyRequests, resumeReadTooSoon
		}
	}
	// An older conversation is never the GM's to name, and its "last" never one (FXGMRES-OLDER): for anyone but the
	// owner's page, one from before the records, none with that id, and no last are one answer, before any ask.
	byGM := asker.kind() != "page"
	var source *resumeSource
	if id == resumeLast {
		if source, status, why = d.lastConversation(named.Dir, folder, role.ID == gmRole); status != 0 {
			if byGM && status == http.StatusNotFound {
				return nil, nil, http.StatusNotFound, resumeOlderOwnersOnly
			}
			return nil, nil, status, why
		}
	} else {
		var err error
		source, err = openResumeSource(resumeAsk{ID: id, Account: named.Dir, Folder: folder, GM: role.ID == gmRole,
			Records: d.resumeRecords, Since: recordsBegan(), Now: time.Now})
		if err != nil {
			if byGM && (refusalStatus(err) == http.StatusNotFound || err.Error() == resumeBeforeRecords) {
				return nil, nil, http.StatusNotFound, resumeOlderOwnersOnly
			}
			return nil, nil, refusalStatus(err), err.Error()
		}
	}
	if asker.kind() == "page" {
		return source, nil, 0, "" // the owner's own pick: nothing to ask
	}
	// A yes covers the bytes checked: the transcript as read, and each tool output as read now (RT126GMRESUMEDR1 N3).
	if err := source.bindToolResults(); err != nil {
		source.Close()
		return nil, nil, refusalStatus(err), err.Error()
	}
	grant := resumeAskOf(source, conversationShown(source), role, folder, named.Name, nickname, by, id == resumeLast)
	return source, &grant, 0, ""
}

// gmTokenTag tells one GM token from another, for a yes to be the asking GM's alone: a hash of it, never the token.
// Every hire of a GM, bring back, rotate and `gm login` makes a new token, and so a new tag.
func gmTokenTag(token string) string {
	sum := sha256.Sum256([]byte("smolcorp resume ask\x00" + token))
	return hex.EncodeToString(sum[:])
}

// resumeAskOf is the ask a hire carrying on conversation s puts to the owner (DSGMRESUME §2.3, RT126GMRESUMEDR1 N5):
// the core's own sentence first (what goes, from which conversation, to whom), then what the GM chose, the role and
// the nickname, in labelled quotes of their own. The brief, what the GM is told, names the role, the folder and the
// id it asked for, never the conversation's title or first prompt; for "last", no id: the GM doesn't need it (O1).
// The title is the owner's own text, in any script: it is checked by itself, as the ask shows it (quoted and cut), and
// one that can't be shown so makes the ask untitled; the rest is checked without it (checked), so a Russian or Greek
// title is never read against the core's Latin words (RT126GMRES-R6A N1). A yes covers the role by its id, not its
// name, and the GM that asked (by), besides the bytes (O1, O5).
func resumeAskOf(s *resumeSource, shown conversationEntry, role Role, folder, account, nickname, by string, last bool) resumeGrant {
	title, is := shown.Title, "its first prompt"
	if shown.TitleIs == "title" {
		title, is = cutText(title, resumeAskTitleMost), "its title"
	} else {
		title = cutText(title, resumeAskPromptMost)
	}
	quoted := fmt.Sprintf("%q", title)
	sentence := func(quoted string) string {
		what := fmt.Sprintf("Your General Manager asks to carry on your conversation %s (%s; last written %s, %s, id %s) in a new hire in %s, "+
			"on your account %s. Everything in that conversation, including anything you pasted or it read, goes to that hire, "+
			"who reads all of it.", quoted, is, shown.Modified.Local().Format("2 Jan 2006 15:04"), sizeInWords(shown.Size), s.ID,
			shownInWords(folder), shownInWords(account))
		if shown.Mark != "" {
			what += " It was started by a Smolcorp desk: its text may come from that desk's work."
		}
		what += fmt.Sprintf(" Named by your General Manager: the role %q", role.Name)
		if nickname != "" {
			what += fmt.Sprintf(", the nickname %q", nickname)
		}
		return what + "."
	}
	brief := fmt.Sprintf("Hire %s in %s from the owner's conversation %s.", role.Name, shownInWords(folder), s.ID)
	if last {
		brief = fmt.Sprintf("Hire %s in %s from the owner's newest conversation there.", role.Name, shownInWords(folder))
	}
	bound := sha256.Sum256([]byte(strings.Join([]string{s.bound(), "role " + role.ID, "by " + by}, "\x00")))
	return resumeGrant{what: sentence(quoted), checked: sentence(`""`), brief: brief, bound: hex.EncodeToString(bound[:]), about: s.ID,
		place: resumePlaceTag(folder), untitled: shown.TitleIs == "none" || unshowable("title", quoted, grantWhatMost) != ""}
}

// resumePlaceTag is an ask's place (verdict.place) for a conversation had in folder, the hire's folder as checked: a
// hash, so the record holds no path besides the words the owner reads. Asks in one folder share it whatever the
// account: an owner's no to one cools the others (RT126GMRES-R6B N1).
func resumePlaceTag(folder string) string {
	sum := sha256.Sum256([]byte("smolcorp resume place\x00" + folder))
	return hex.EncodeToString(sum[:])
}

// cutText is text cut to most characters, with "…" where it was cut.
func cutText(text string, most int) string {
	if utf8.RuneCountInString(text) <= most {
		return text
	}
	return strings.TrimSpace(string([]rune(text)[:most])) + "…"
}

// sizeInWords is a file's size as the owner reads it: "880 bytes", "12.4 KB", "3.1 MB".
func sizeInWords(size int64) string {
	switch {
	case size < 1000:
		return fmt.Sprintf("%d bytes", size)
	case size < 1000*1000:
		return fmt.Sprintf("%.1f KB", float64(size)/1000)
	}
	return fmt.Sprintf("%.1f MB", float64(size)/1000/1000)
}

// resumeAsksFor is the General Manager's asks to carry one of the owner's conversations into a hire, waiting, the
// oldest first, as Setup's box shows them (GET /setup/state's gmAsks): each one's id, when it was asked and when it runs
// out, and to the owner's own Setup (owner) the core's words, what, shown as text. A browser's Setup beside Smolcorp's
// own Settings window, which can't answer them, learns only that they wait, never the owner's text nor a brief.
func (s *grantStore) resumeAsksFor(owner bool) []map[string]any {
	asks := []map[string]any{}
	for _, r := range s.waiting() {
		if r.Kind != grantKindResume {
			continue
		}
		ask := map[string]any{"id": r.ID, "since": r.At, "expires": r.Expires}
		if owner {
			ask["what"] = r.What
		}
		asks = append(asks, ask)
	}
	return asks
}
