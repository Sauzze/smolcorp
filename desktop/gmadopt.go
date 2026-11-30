package desktop

import (
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// "Make this my hired General Manager, keeping its conversation" (DSGMRESUME §4, piece R4): a General Manager started
// by hand, in the owner's own Terminal on the owner's own Claude folder, becomes a hired one, in its sandbox, carrying
// on its conversation, once its Terminal session has ended. GET /setup/gm/adopt says what Setup's manager row offers;
// POST /setup/gm/adopt?resume=<id> does it. Both are the page's alone (goOnlyRoutes), and under the Mac app the POST
// is its window's alone.
//
// The id comes in the request (RT126GMRESUMED N9): the hire makes a new token, and a new token forgets the GM started
// by hand and its remembered session, so after a failed try the core would have nothing left to adopt. It is checked
// again all the same: a conversation's id, the one the core remembers when it still does, and every check a hire
// keeping a conversation makes (openSetupResume), with one refusal left out: that it is the GM started by hand's
// (RT126GMRESUMEDR1 N8). Then the hire, as Start here's own, by the owner; and only once it has started, "Allow a
// General Manager started by hand" is switched off, as the switch itself does it. A refusal changes nothing else.
// The click holds d.gmHiring from before its checks until the switch is off: no GM login is allowed in between, so a
// token given then can't go on working with the setting off (RT126GMRES-R4 N2). And if its start then fails (its
// start check refuses it, or it never says it started), the adopt is undone as far as it can be: adoptedStartEnded
// (RT126GMRES-R4 N1).

const (
	// adoptNoByHand answers when there's no General Manager started by hand to adopt: the setting is off, or this
	// computer has no window of Smolcorp's own to allow one in.
	adoptNoByHand = "There's no General Manager started by hand here to make your hired one."
	// adoptStillRunning answers while its Terminal session is live: the core can't end a process in the owner's own
	// Terminal, and a conversation still being written isn't copied.
	adoptStillRunning = "Quit your General Manager in Terminal (type /exit), then click here."
	// adoptNotItsOwn answers an id that isn't the session the core remembers for the GM started by hand.
	adoptNotItsOwn = "That isn't your General Manager started by hand's conversation. Reload Setup and try again."
	// adoptNoResume answers a request that names no conversation, or names it more than once or in another spelling.
	adoptNoResume = "Say which conversation to keep, once, as resume=<its id>."
	// adoptGMHired answers while a General Manager is hired: its token is the hired one's (RT126GMRES-FINAL O1).
	adoptGMHired = "Your General Manager is hired already: fire it in Setup first to make another one your hired General Manager."
	// adoptBeforeUpdate is what the row offers, and the click answers, for a conversation from before this update
	// (adoptFromBeforeUpdate, RT126GMRES-FINAL N1): the records can't tell it from a plain hire's of then, so it isn't
	// copied, and the GM goes on where it is. The one place these words are kept: what to do with such conversations
	// is the owner's to decide.
	adoptBeforeUpdate = "Your General Manager's conversation is from before this update, so Smolcorp can't make it your hired one: carry on with it in Terminal."
	// adoptClockAhead says it in place of adoptBeforeUpdate while the records' bound is a clamped mark still ahead of now
	// (recordsAheadClock, RT126GMRES-OLDERR1 O1): a conversation written today isn't from before this update. %s is the
	// bound (shownMoment): once the conversation is last written after it, its date tells.
	adoptClockAhead = "Smolcorp can't date your General Manager's conversation yet: your Mac's clock was ahead when Smolcorp first looked. Carry on with it in Terminal, and try again once it's written after %s."
	// adoptUndated says it while the old mark can't be read (recordsAheadUnreadable, RT126GMRES-OLDERR1 O5): no
	// conversation can be dated, and none is copied.
	adoptUndated = "Smolcorp can't date your General Manager's conversation: it can't read when it began keeping track, so it can't make it your hired one. Carry on with it in Terminal."
)

// adoptDatedWords is why adopt refuses a conversation dated before the records' bound since (recordsBegan): from
// before this update, or, while the bound is ahead of now, why it can't be dated (recordsAheadWhy).
func adoptDatedWords(since, now time.Time) string {
	switch recordsAheadWhy(since, now) {
	case recordsAheadUnreadable:
		return adoptUndated
	case recordsAheadClock:
		return fmt.Sprintf(adoptClockAhead, shownMoment(since, now))
	}
	return adoptBeforeUpdate
}

// gmAdoptState is what Make this my hired General Manager's last click left, under d.mu: off, the conversation whose
// adopt switched "by hand" off ("" once the owner's switch has been used since), and said, what Setup's manager row
// says of its start once that failed. Neither outlives the run.
type gmAdoptState struct {
	off, said string
}

// adoptResumeOf is the conversation POST /setup/gm/adopt names: the one value of the query's "resume", and true. A
// key that folds to "resume" in another spelling (case, ſ for s), or a second value, is refused rather than read past:
// what is checked is what the hire reads, never one of two.
func adoptResumeOf(query url.Values) (string, bool) {
	var ids []string
	for key, values := range query {
		if foldedName(key) != foldedName("resume") {
			continue
		}
		if key != "resume" {
			return "", false
		}
		ids = append(ids, values...)
	}
	if len(ids) != 1 || ids[0] == "" {
		return "", false
	}
	return ids[0], true
}

// byHandAdoptable is the conversation of the GM started by hand the core remembers ("" for none), and whether a
// session of it is live now. Nothing while the setting is off or has no window to allow it in. The caller holds d.mu.
func (d *Deck) byHandAdoptable() (remembered string, live bool) {
	if !d.byHandAllowed() {
		return "", false
	}
	d.restoreByHand()
	remembered = d.gmHand.remembered
	if remembered == "" {
		remembered = d.gmHand.session
	}
	return remembered, d.byHandGMSession() != "" || remembered != "" && d.sessions.Get(remembered) != nil
}

// byHandTranscript is what the core still knows of conversation id's last session, from its hooks: the transcript it
// named and the folder it worked in, "" for each when the core has forgotten (after a restart, say). The caller holds
// d.mu.
func (d *Deck) byHandTranscript(id string) (transcript, folder string) {
	s := d.sessions.Get(id)
	if s == nil {
		s = d.sessions.Revivable(id)
	}
	if s == nil {
		return "", ""
	}
	folder = s.Project
	if folder == "" {
		folder = s.Folder
	}
	return s.Transcript, folder
}

// adoptAccount is the Claude account conversation id is on, by its name in Smolcorp's own list (DSGMRESUME §4 step 3):
// from the transcript the core heard it name, while it still knows it. Refused when that is none of the confirmed
// accounts, or another than the one named. Once the core has forgotten (an /exit forgets it), the account named in the
// request, or with none named, the one account whose conversations in the folder for your hires (resolved, "" when
// it can't be) hold id, looked at by name alone; on two, "", and the hire says which to name. Refused in §4 step 4's
// words when none holds it there (the one named, or any): the GM worked in another folder (RT126GMRES-R4 O3). The
// hire checks the account as any. saved is the config's list, copied under d.mu: the accounts' folders are looked in
// without it; hireFolder is the folder for your hires as the owner set it, for the words.
func adoptAccount(id, transcript, asked, hireFolder, resolved string, saved []claudeProfile) (string, int, string) {
	asked = strings.TrimSpace(asked)
	accounts := claudeAccountList(saved)
	if transcript == "" {
		project := claudeProjectName(resolved)
		if resolved == "" || project == "" {
			return asked, 0, ""
		}
		found, looked := "", false
		for _, p := range accounts {
			if asked != "" && p.Name != asked {
				continue
			}
			looked = true
			if info, err := os.Lstat(filepath.Join(p.Dir, "projects", project, id+".jsonl")); err == nil && info.Mode().IsRegular() {
				if found != "" {
					return "", 0, "" // on two accounts: the hire asks which
				}
				found = p.Name
			}
		}
		switch {
		case !looked:
			return asked, 0, "" // a name Smolcorp doesn't know: the hire says so
		case found == "":
			return "", http.StatusConflict, "Your General Manager's conversation isn't in your hires' folder " + shownInWords(hireFolder) +
				": it works in another folder. Set that folder for your hires first, or start fresh."
		}
		return found, 0, ""
	}
	place := transcriptPlace(transcript)
	for _, p := range accounts {
		if place == "" || !oneFolder(place, p.Dir) {
			continue
		}
		if asked != "" && asked != p.Name {
			return "", http.StatusConflict, "Your General Manager started by hand works on your Claude account " + p.Name + ", not " + asked + "."
		}
		return p.Name, 0, ""
	}
	return "", http.StatusConflict, "Your General Manager started by hand works on a Claude folder Smolcorp doesn't know: add it under Claude accounts in Setup first."
}

// adoptedBeforeUpdate is whether registry file keeps conversation id only as one found in the folder for your hires at
// the records' first start (heardBeforeRecords): no row names it a desk's.
func adoptedBeforeUpdate(file registryFile, id string) bool {
	return heardListOf(file).beforeRecords(id) && !slices.ContainsFunc(file.hires, func(h Hire) bool { return hireNamesSession(h, id) })
}

// adoptFromBeforeUpdate is why conversation id is from before this update, so the adopt can't take it
// (RT126GMRES-FINAL N1), "" when it isn't: the records keep it as found in the folder for your hires at their first
// start (adoptedBeforeUpdate, adoptBeforeUpdate), or its file is dated before the records began (recordsBegan,
// adoptDatedWords), the transcript the core heard it name or, with none, its file in the folder for your hires
// (resolved) on any account Smolcorp knows. saved is the config's list, copied under d.mu. Never with the deck's lock
// held.
func adoptFromBeforeUpdate(id, transcript, resolved string, saved []claudeProfile) string {
	if adoptedBeforeUpdate(readRegistry(registryPath(), false), id) {
		return adoptBeforeUpdate
	}
	var files []string
	if transcript != "" {
		files = append(files, transcript)
	} else if project := claudeProjectName(resolved); resolved != "" && project != "" {
		for _, p := range claudeAccountList(saved) {
			files = append(files, filepath.Join(p.Dir, "projects", project, id+".jsonl"))
		}
	}
	since := recordsBegan()
	if slices.ContainsFunc(files, func(file string) bool {
		info, err := os.Lstat(file)
		return err == nil && info.Mode().IsRegular() && info.ModTime().Before(since)
	}) {
		return adoptDatedWords(since, time.Now())
	}
	return ""
}

// oneFolder is whether a and b are one folder, as written or with their links followed.
func oneFolder(a, b string) bool {
	if filepath.Clean(a) == filepath.Clean(b) {
		return true
	}
	ra, errA := filepath.EvalSymlinks(a)
	rb, errB := filepath.EvalSymlinks(b)
	return errA == nil && errB == nil && ra == rb
}

// adoptHireFolder is the folder for your hires with its links resolved, as a kept conversation's place is named
// (setupResumePlace), or "" when it isn't there or can't be resolved: the hire's own check then says why.
func adoptHireFolder(hireFolder string) string {
	given, ok := existingFolder(hireFolder)
	if !ok {
		return ""
	}
	resolved, ok := resolvedFolder(given)
	if !ok || !filepath.IsAbs(resolved) {
		return ""
	}
	return filepath.Clean(resolved)
}

// adoptFolderRefusal is why the conversation can't be kept by a GM working in the folder for your hires (resolved),
// from what the core heard of it (DSGMRESUME §4 step 4), or "": its transcript is in another folder's place. With
// nothing heard, or no folder resolved, the hire's own check says it.
func adoptFolderRefusal(transcript, worked, hireFolder, resolved string) string {
	if transcript == "" || resolved == "" || filepath.Base(filepath.Dir(filepath.Clean(transcript))) == claudeProjectName(resolved) {
		return ""
	}
	if worked == "" {
		worked = "another folder"
	}
	return "Your General Manager works in " + shownInWords(worked) + ", not in your hires' folder " + shownInWords(hireFolder) +
		": set that folder for your hires first, or start fresh."
}

// gmAdoptOffer is GET /setup/gm/adopt, Setup's manager row: the conversation of the GM started by hand it may keep
// (its id, "" for none), the account it is on as far as the core knows ("" when it doesn't), whether it is still
// running in Terminal, what the row says of the last adopted GM's failed start ("" for nothing), and, for a
// conversation from before this update or one that can't be dated yet, why it can't be kept (before:
// adoptFromBeforeUpdate's words, "" otherwise), which the row says in place of its button. Its id opens nothing, and the page is the owner's: under the Mac app, its window's
// alone (windowOnlyReads).
func (d *Deck) gmAdoptOffer() map[string]any {
	d.mu.Lock()
	id, live := d.byHandAdoptable()
	transcript, _ := d.byHandTranscript(id)
	saved, hireFolder, said := slices.Clone(d.config.ClaudeProfiles), d.config.HireFolder, d.gmAdopt.said
	d.mu.Unlock()
	answer := map[string]any{"session": id, "account": "", "live": live, "said": said, "before": ""}
	if id != "" {
		resolved := adoptHireFolder(hireFolder)
		if name, status, _ := adoptAccount(id, transcript, "", hireFolder, resolved, saved); status == 0 {
			answer["account"] = name
		}
		answer["before"] = adoptFromBeforeUpdate(id, transcript, resolved, saved)
	}
	return answer
}

// adoptByHandGM is POST /setup/gm/adopt?resume=<id>[&account=<name>], the page's alone: the GM started by hand whose
// conversation id is, hired in its sandbox keeping that conversation (DSGMRESUME §4), then "Allow a General Manager
// started by hand" switched off. 200 and {hired, byHandOff, said} once the hire has started; a refusal says why and
// changes nothing.
func (d *Deck) adoptByHandGM(query url.Values) (int, any) {
	asked, ok := adoptResumeOf(query)
	if !ok {
		return http.StatusBadRequest, adoptNoResume
	}
	if !t3SessionShape.MatchString(asked) {
		return http.StatusBadRequest, "That isn't a Claude Code conversation's id."
	}
	id := strings.ToLower(asked)
	// One click at a time, as Start here's hire, and held until "by hand" is off: no GM login's Allow in between (N2).
	if !d.gmHiring.TryLock() {
		return http.StatusConflict, gmBeingHired
	}
	defer d.gmHiring.Unlock()
	// A hired GM holds the token: what the core heard with it isn't a GM started by hand's (RT126GMRES-FINAL O1).
	if readRegistry(registryPath(), false).gmIsHired() {
		return http.StatusConflict, adoptGMHired
	}
	d.mu.Lock()
	if !d.byHandAllowed() {
		d.mu.Unlock()
		return http.StatusConflict, adoptNoByHand
	}
	// Switching it off at the end is a revocation, refused while the records' key can't be read: refused first, so
	// the hire never goes ahead without it.
	if refused := d.config.heldRefusal(func(c *Config) { c.GMByHand = false }); refused != "" {
		d.mu.Unlock()
		return http.StatusConflict, refused
	}
	remembered, live := d.byHandAdoptable()
	if live || d.sessions.Get(id) != nil {
		d.mu.Unlock()
		return http.StatusConflict, adoptStillRunning
	}
	if remembered != "" && remembered != id {
		d.mu.Unlock()
		return http.StatusConflict, adoptNotItsOwn
	}
	transcript, worked := d.byHandTranscript(id)
	saved, hireFolder := slices.Clone(d.config.ClaudeProfiles), d.config.HireFolder
	d.mu.Unlock()
	resolved := adoptHireFolder(hireFolder)
	account, status, why := adoptAccount(id, transcript, query.Get("account"), hireFolder, resolved, saved)
	if status != 0 {
		return status, why
	}
	if why := adoptFolderRefusal(transcript, worked, hireFolder, resolved); why != "" {
		return http.StatusConflict, why
	}
	if before := adoptFromBeforeUpdate(id, transcript, resolved, saved); before != "" {
		return http.StatusConflict, before
	}
	// The hire, as Start here's, by the owner, in the folder for your hires itself: every check of a conversation
	// kept, but that it is the GM started by hand's.
	if status, text := d.hireGMFromSetupHeld(account, false, id, id); status >= http.StatusBadRequest {
		return status, text
	}
	// Started: no GM may be started by hand any more, as the switch itself turns it off. Its failed start turns it
	// back on (adoptedStartEnded), while nobody has used the switch since.
	said := "Your General Manager is hired, in its sandbox, going on with its conversation. Allow a General Manager started by hand is off."
	d.mu.Lock()
	refused := d.setGMByHandHeld(false)
	if refused == "" {
		d.gmAdopt.off = id
	}
	d.mu.Unlock()
	if refused != "" {
		return http.StatusOK, map[string]any{"hired": true, "byHandOff": false,
			"said": "Your General Manager is hired, going on with its conversation, but Allow a General Manager started by hand couldn't be switched off: " + refused}
	}
	return http.StatusOK, map[string]any{"hired": true, "byHandOff": true, "said": said}
}

// adoptedStartEnded is the end of the watch of an adopted GM's start (RT126GMRES-R4 N1), hireID its row and from the
// conversation it was to go on with. Once that start has failed, the adopt is undone as far as it can be:
//   - its row no longer names from as a desk's (ResumedFrom), when its desk never named it itself (Session,
//     Sessions): the source was only read, and copied into the desk's own Claude folder. One its desk named stays
//     a desk's, as any;
//   - "by hand" is switched back on, when the adopt switched it off and nobody has used the switch since;
//   - the conversation is the GM started by hand's again, offered on Setup's manager row, when nothing else refuses
//     it (resumeRecordsRefusal): Try again works.
//
// Setup's row says what happened. A start that worked, or a GM fired before it started, changes nothing. It runs once
// the click is over (d.gmHiring).
func (d *Deck) adoptedStartEnded(hireID, from string) {
	d.gmHiring.Lock()
	defer d.gmHiring.Unlock()
	row, ok := hireByID(hireID)
	if !ok || row.State != "failed" {
		return
	}
	named := func(h Hire) bool {
		return sameSession(from)(h.Session) || slices.ContainsFunc(deskSessions(h), sameSession(from))
	}
	_ = updateRegistry(func(f *registryFile) {
		for i := range f.hires {
			if h := &f.hires[i]; h.ID == hireID && h.State == "failed" && sameSession(from)(h.ResumedFrom) && !named(*h) {
				h.ResumedFrom = ""
			}
		}
	})
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.gmAdopt.off != from || d.config.GMByHand {
		return
	}
	failed := "Your hired General Manager didn't start going on with its conversation: " + strings.TrimSuffix(row.Notes, ".") + "."
	if refused := d.setGMByHandHeld(true); refused != "" {
		d.gmAdopt.said = failed + " Allow a General Manager started by hand couldn't be switched back on: " + refused
		d.changed()
		return
	}
	d.gmAdopt.said = failed + " Allow a General Manager started by hand is on again: carry on with it in Terminal."
	if d.byHandAllowed() && d.resumeRecordsRefusal(from) == "" {
		d.gmHand.remembered = from
		d.gmAdopt.said = failed + " Allow a General Manager started by hand is on again: carry on with it in Terminal, or try again here."
	}
	d.changed()
}
