package desktop

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// The owner's board (1.26.4, track OB, piece OB1; OB-CONTRACT §1 to §3): the cards of what waits on the owner, which
// the GM keeps and the office hangs on the ground floor's wall (OB2).
//
// What holds here:
//   - the GM puts a card up and takes it down. The owner's page takes one down too, and the GM then hears of it in its
//     inbox (owner-done); it never hears of its own;
//   - a hire never writes on the board: it proposes a card, which the GM's inbox hears of whole (owner-proposal), and
//     the GM puts it up as it is or turns it down, the hire told why by mail. A hire is who its key was made for, never
//     what it sends;
//   - every text is checked as §1 says (ownerAsk.checked) and kept as text, never HTML or markdown;
//   - the store is <support>/owner-board.json, written whole (a temp file renamed, 0600): at most 50 cards and 50
//     proposals, under one lock. A file that can't be read is kept aside as owner-board.json.bad-<unix>, never
//     written over, and the board starts empty;
//   - the cards reach the office only in the snapshot of the page's column, the office's own window and the paired
//     phones (readsOwnerBoard): never a GM's, a hire's, a tool's, the demo's or the screen saver's;
//   - the route table's columns (routes.go): the GM and the page read, the GM alone puts up and turns down, the GM and
//     the page take down, a hire alone proposes, the page alone opens a card's file, and the catch-all keeps every
//     other path under /setup/gm/owner/ the page's. An MCP key and a night job are refused at the gate (gates.go).

const (
	ownerBoardFile = "owner-board.json"
	ownerBoardPath = "/setup/gm/owner"

	ownerBoardMost     = 50
	ownerProposalsMost = 50
	// ownerHireProposalsMost is the most one hire may have waiting, so one can't fill the others' places (RTOB1 O9).
	ownerHireProposalsMost = 10
	ownerReasonMost        = 200
	ownerPageMost          = 500
	// ownerBodyMost is the most of a request's body read: a card's fields at their caps, each letter escaped.
	ownerBodyMost = 16 << 10
	// ownerFileMost is the most of the store read: 100 items at their caps.
	ownerFileMost = 2 << 20
	// ownerOpenMost is the most of a card's file copied to be opened (openOwnerFile): a long PDF or a big picture fits.
	ownerOpenMost = 64 << 20
	// ownerOpenFolder is where those copies are made, in the support folder, and ownerOpenKept how long one is kept
	// before an open after it takes it away: time enough for its viewer to read it.
	ownerOpenFolder = "owner-board-open"
	ownerOpenKept   = time.Hour

	// The inbox's kinds (events.go): a hire's proposal, and the owner's done.
	eventKindOwnerProposal = "owner-proposal"
	eventKindOwnerDone     = "owner-done"

	// ownerBoardRouteRefusal is what an MCP key or a night job is told at these routes.
	ownerBoardRouteRefusal = "Only the setup page or the GM itself can read or keep the owner's board."
	ownerKindWords         = "A card's kind is one of sign, look, decide, install, run, write, sign-in, tidy or other."
	ownerPageWords         = "A card's page is an https:// address (500 characters at most), or a file in the owner's home folder " +
		"ending in .md, .txt, .pdf, .png, .jpg, .jpeg, .gif or .webp: nothing else."
	ownerNoCard       = "There's no such card on the owner's board: `smolcorp gm owner list` shows them."
	ownerNoProposal   = "There's no such proposal waiting: `smolcorp gm owner list` shows them."
	ownerAddressWords = "This card's page isn't one Smolcorp opens now: only an https:// address (500 characters at most), " +
		"or a file in your home folder."
	ownerFileWords = "This card's file isn't one Smolcorp opens now: it must still be there, a plain file in your home folder " +
		"ending in .md, .txt, .pdf, .png, .jpg, .jpeg, .gif or .webp."
	// ownerChangedWords is the answer when a card's file passed its checks but changed before its open: gone, another
	// file put in its place, or the same one written meanwhile. A second tap checks it again.
	ownerChangedWords = "This card's file changed as Smolcorp opened it: tap Open again."
)

var (
	ownerKinds          = []string{"sign", "look", "decide", "install", "run", "write", "sign-in", "tidy", "other"}
	ownerPageExtensions = []string{".md", ".txt", ".pdf", ".png", ".jpg", ".jpeg", ".gif", ".webp"}
	ownerCardID         = regexp.MustCompile(`^ob-[0-9a-f]{8}$`)
	ownerProposalID     = regexp.MustCompile(`^op-[0-9a-f]{8}$`)
	// ownerSharedRange is 100.64.0.0/10, the shared address space Tailscale gives this computer an address in.
	ownerSharedRange = &net.IPNet{IP: net.IPv4(100, 64, 0, 0), Mask: net.CIDRMask(10, 32)}

	errOwnerBoardFull         = errors.New("The owner's board holds 50 cards, its most: take one down before putting another up.")
	errOwnerProposalsFull     = errors.New("50 proposals already wait for the GM, the most: ask the GM to go through them first.")
	errOwnerHireProposalsFull = errors.New("10 of your proposals already wait for the GM, the most one hire may have: " +
		"ask the GM to go through them first.")
	errOwnerNotFound = errors.New("not on the board")
	// errOwnerBodyTooBig is a request's body over ownerBodyMost, said in its own words; errOwnerBodyShape is any other
	// body that isn't the route's JSON, which the route says in its own.
	errOwnerBodyTooBig = errors.New("A request to the owner's board is 16 KB at most: a card's words fit in far less.")
	errOwnerBodyShape  = errors.New("not the route's JSON")
)

// ownerAsk is a card's words, as the GM or a hire sends them.
type ownerAsk struct {
	Kind    string `json:"kind"`
	Project string `json:"project"`
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Page    string `json:"page"`
}

// ownerCard is a card as every reader sees it (§1). Source is "board", the store's, or "file", OB3's.
type ownerCard struct {
	ID string `json:"id"`
	ownerAsk
	Since  string `json:"since"`
	By     string `json:"by"`
	Source string `json:"source"`
}

// ownerProposal is a hire's proposal waiting for the GM: its words, and its hire by id (Hire) and by the name its key
// was made for (By, "hire:<name>").
type ownerProposal struct {
	ID string `json:"id"`
	ownerAsk
	Since string `json:"since"`
	By    string `json:"by"`
	Hire  string `json:"hire"`
}

// ownerDone is what the GM's inbox is told of a card the owner took down.
type ownerDone struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	By    string `json:"by"`
}

// ownerBoardView is the board as the snapshot gives it: every card, oldest first, and how many.
type ownerBoardView struct {
	Cards []ownerCard `json:"cards"`
	Count int         `json:"count"`
}

// ownerText is s checked as a card's text: no control character (C0, DEL, C1; a line break only where lines), no
// format mark (Unicode's Cf: the direction marks and overrides, zero-width spaces and joiners, U+FEFF, U+FFF9 and
// the like) and no line or paragraph separator (Zl, Zp), then trimmed, least to most characters (OB-CONTRACT §1,
// widened after RTOB1 O3). It answers the text, or why it's refused.
func ownerText(name, s string, least, most int, lines bool) (string, string) {
	for _, r := range s {
		if unicode.IsControl(r) && !(lines && r == '\n') || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
			return s, name + " can't hold a control character, an invisible mark or a line separator."
		}
	}
	s = strings.TrimSpace(s)
	switch n := utf8.RuneCountInString(s); {
	case n >= least && n <= most:
		return s, ""
	case least == 0:
		return s, fmt.Sprintf("%s is %d characters at most; this one has %d.", name, most, n)
	default:
		return s, fmt.Sprintf("%s is %d to %d characters; this one has %d.", name, least, most, n)
	}
}

// checked is a card's words as they're kept, or why they're refused (§1).
func (a ownerAsk) checked() (ownerAsk, string) { return a.checkedWith(ownerPageShape) }

// checkedWith is checked with page as the page's test: ownerPageShape for a card put up or proposed, ownerPageText
// for one read from the store, whose file may have moved or whose home may be spelled another way since (RTOB1 O5).
func (a ownerAsk) checkedWith(page func(string) bool) (ownerAsk, string) {
	var why string
	for _, field := range []struct {
		value       *string
		name        string
		least, most int
		lines       bool
	}{{&a.Project, "A card's project", 1, 40, false}, {&a.Title, "A card's title", 1, 120, false}, {&a.Detail, "A card's detail", 0, 600, true}} {
		if *field.value, why = ownerText(field.name, *field.value, field.least, field.most, field.lines); why != "" {
			return a, why
		}
	}
	if !slices.Contains(ownerKinds, a.Kind) {
		return a, ownerKindWords
	}
	if a.Page, why = ownerText("A card's page", a.Page, 0, ownerPageMost, false); why != "" || !page(a.Page) {
		return a, ownerPageWords
	}
	return a, ""
}

// ownerPageText is whether page, as text alone, is none, an https:// address, or an absolute, clean path with an
// extension that opens. An address has a host and no user in it, no space or backslash, and never names this
// computer or the local network (RTOB1 O12, RTOB1R1 O4): its host is plain ASCII (an international name goes in its
// xn-- form, so no look-alike letters read as "localhost"), has a dot (no single-label "router" or "nas"), isn't
// localhost or under it, nor under .local, .lan, .home.arpa or .internal, isn't a number a browser reads as an IPv4
// address (127.1, 2130706433, 0x7f.1), and isn't a loopback, unspecified, private (10/8, 172.16/12, 192.168/16, the
// fc00::/7 ULAs), link-local (169.254/16, fe80::/10) or shared (100.64.0.0/10, Tailscale's) address. Names are
// looked at as text: DNS is never asked, so a name that resolves to this computer (localtest.me) isn't seen.
func ownerPageText(page string) bool {
	if page == "" {
		return true
	}
	if strings.HasPrefix(page, "https://") {
		u, err := url.Parse(page)
		if err != nil || u.Host == "" || u.User != nil || strings.ContainsAny(page, " \\") {
			return false
		}
		host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
		last := host[strings.LastIndex(host, ".")+1:]
		if ip := net.ParseIP(host); ip != nil {
			return !ip.IsLoopback() && !ip.IsUnspecified() && !ip.IsPrivate() && !ip.IsLinkLocalUnicast() && !ownerSharedRange.Contains(ip)
		}
		numeric := last != "" && strings.Trim(last, "0123456789") == "" || strings.HasPrefix(last, "0x")
		local := !strings.Contains(host, ".") || host == "home.arpa" || slices.ContainsFunc([]string{".localhost", ".local", ".lan", ".home.arpa", ".internal"},
			func(suffix string) bool { return strings.HasSuffix(host, suffix) })
		return host != "" && !numeric && !local && strings.Trim(host, "abcdefghijklmnopqrstuvwxyz0123456789.-") == ""
	}
	return filepath.IsAbs(page) && filepath.Clean(page) == page &&
		slices.Contains(ownerPageExtensions, strings.ToLower(filepath.Ext(page)))
}

// ownerPageShape is ownerPageText, and a file in today's home folder that isn't a folder there now: a card put up or
// proposed. The file is looked at again when it's opened (openOwnerPage).
func ownerPageShape(page string) bool {
	if !ownerPageText(page) {
		return false
	}
	if page == "" || strings.HasPrefix(page, "https://") {
		return true
	}
	if !within(homeDir, page) || page == homeDir {
		return false
	}
	info, err := os.Stat(page)
	return err != nil || !info.IsDir()
}

// ownerBoard is the store: one per office, its own lock, never the deck's.
type ownerBoard struct {
	mu        sync.Mutex
	file      string
	cards     []ownerCard
	proposals []ownerProposal
}

// ownerBoardKept is the file's shape.
type ownerBoardKept struct {
	Version   int             `json:"version"`
	Cards     []ownerCard     `json:"cards"`
	Proposals []ownerProposal `json:"proposals"`
}

// problem is why a file read isn't a board this version keeps, or nil.
func (k ownerBoardKept) problem() error {
	if k.Version != 1 || len(k.Cards) > ownerBoardMost || len(k.Proposals) > ownerProposalsMost {
		return errors.New("not a board of version 1 within its caps")
	}
	ids := map[string]bool{}
	fits := func(id string, shape *regexp.Regexp, ask ownerAsk, since string) bool {
		kept, why := ask.checkedWith(ownerPageText)
		_, err := time.Parse(time.RFC3339, since)
		fit := shape.MatchString(id) && !ids[id] && why == "" && kept == ask && err == nil
		ids[id] = true
		return fit
	}
	for _, c := range k.Cards {
		if !fits(c.ID, ownerCardID, c.ownerAsk, c.Since) || c.Source != "board" || c.By != "gm" && !strings.HasPrefix(c.By, "hire:") {
			return errors.New("a card that doesn't pass today's checks")
		}
	}
	for _, p := range k.Proposals {
		if !fits(p.ID, ownerProposalID, p.ownerAsk, p.Since) || p.Hire == "" || !strings.HasPrefix(p.By, "hire:") {
			return errors.New("a proposal that doesn't pass today's checks")
		}
	}
	return nil
}

// loadOwnerBoard reads the store: a missing file is an empty board; one that can't be read is kept aside, said in
// one line, and the board starts empty.
func loadOwnerBoard(file string) *ownerBoard {
	b := &ownerBoard{file: file, cards: []ownerCard{}, proposals: []ownerProposal{}}
	data, err := readMost(file, ownerFileMost)
	if errors.Is(err, os.ErrNotExist) {
		return b
	}
	var kept ownerBoardKept
	if err == nil {
		err = json.Unmarshal(data, &kept)
	}
	if err == nil {
		err = kept.problem()
	}
	if err != nil {
		aside := ownerAsideName(file, time.Now())
		if moved := os.Rename(file, aside); moved != nil {
			aside = "where it is (" + moved.Error() + ")"
		}
		log.Printf("owner board: %s couldn't be read (%v): it's kept aside as %s, and the board starts empty.", file, err, aside)
		return b
	}
	b.cards, b.proposals = append(b.cards, kept.Cards...), append(b.proposals, kept.Proposals...)
	return b
}

// ownerAsideName is the name a bad file is kept aside under: owner-board.json.bad-<unix>, or with -2, -3 and on
// after it when that's taken, so an earlier one is never replaced (RTOB1 O6). Only the deck's start reads the store,
// so nothing takes the name between the look and the rename.
func ownerAsideName(file string, now time.Time) string {
	base := file + ".bad-" + strconv.FormatInt(now.Unix(), 10)
	aside := base
	for n := 2; ; n++ {
		if _, err := os.Lstat(aside); errors.Is(err, os.ErrNotExist) {
			return aside
		}
		aside = base + "-" + strconv.Itoa(n)
	}
}

// save writes the board whole and keeps it, with b.mu held; on an error nothing changes.
func (b *ownerBoard) save(cards []ownerCard, proposals []ownerProposal) error {
	data, err := json.MarshalIndent(ownerBoardKept{Version: 1, Cards: cards, Proposals: proposals}, "", "  ")
	if err == nil {
		err = writePrivate(b.file, append(data, '\n'))
	}
	if err == nil {
		b.cards, b.proposals = cards, proposals
	}
	return err
}

// newOwnerID is prefix and 8 random hex digits that taken doesn't hold.
func newOwnerID(prefix string, taken func(string) bool) string {
	for {
		raw := make([]byte, 4)
		_, _ = rand.Read(raw)
		if id := prefix + hex.EncodeToString(raw); !taken(id) {
			return id
		}
	}
}

func (b *ownerBoard) taken(id string) bool {
	return slices.ContainsFunc(b.cards, func(c ownerCard) bool { return c.ID == id }) ||
		slices.ContainsFunc(b.proposals, func(p ownerProposal) bool { return p.ID == id })
}

// view is the cards and the proposals, oldest first.
func (b *ownerBoard) view() ([]ownerCard, []ownerProposal) {
	if b == nil {
		return []ownerCard{}, []ownerProposal{}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.cards), slices.Clone(b.proposals)
}

// put puts a card up, checked already, by "gm" or "hire:<name>". With proposal, it's that proposal's, which goes.
func (b *ownerBoard) put(ask ownerAsk, by, proposal string, now time.Time) (ownerCard, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	proposals := b.proposals
	if proposal != "" {
		i := slices.IndexFunc(proposals, func(p ownerProposal) bool { return p.ID == proposal })
		if i < 0 {
			return ownerCard{}, errOwnerNotFound
		}
		ask, by, proposals = proposals[i].ownerAsk, proposals[i].By, slices.Delete(slices.Clone(proposals), i, i+1)
	}
	if len(b.cards) >= ownerBoardMost {
		return ownerCard{}, errOwnerBoardFull
	}
	card := ownerCard{ID: newOwnerID("ob-", b.taken), ownerAsk: ask, Since: now.UTC().Format(time.RFC3339), By: by, Source: "board"}
	return card, b.save(append(slices.Clone(b.cards), card), proposals)
}

// done takes card id down.
func (b *ownerBoard) done(id string) (ownerCard, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := slices.IndexFunc(b.cards, func(c ownerCard) bool { return c.ID == id })
	if i < 0 {
		return ownerCard{}, errOwnerNotFound
	}
	card := b.cards[i] // read before save, which changes b.cards
	return card, b.save(slices.Delete(slices.Clone(b.cards), i, i+1), b.proposals)
}

// propose keeps a hire's proposal, checked already, for the GM.
func (b *ownerBoard) propose(ask ownerAsk, hireID, name string, now time.Time) (ownerProposal, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.proposals) >= ownerProposalsMost {
		return ownerProposal{}, errOwnerProposalsFull
	}
	if mine := slices.DeleteFunc(slices.Clone(b.proposals), func(p ownerProposal) bool { return p.Hire != hireID }); len(mine) >= ownerHireProposalsMost {
		return ownerProposal{}, errOwnerHireProposalsFull
	}
	p := ownerProposal{ID: newOwnerID("op-", b.taken), ownerAsk: ask, Since: now.UTC().Format(time.RFC3339), By: "hire:" + name, Hire: hireID}
	return p, b.save(b.cards, append(slices.Clone(b.proposals), p))
}

// decline turns proposal id down.
func (b *ownerBoard) decline(id string) (ownerProposal, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i := slices.IndexFunc(b.proposals, func(p ownerProposal) bool { return p.ID == id })
	if i < 0 {
		return ownerProposal{}, errOwnerNotFound
	}
	p := b.proposals[i] // read before save, which changes b.proposals
	return p, b.save(b.cards, slices.Delete(slices.Clone(b.proposals), i, i+1))
}

// ownerBoardAll is every card the board shows: the store's, and the list file's that the owner hasn't marked done
// (ownerfile.go), joined here and nowhere else. Oldest first, by since.
func (d *Deck) ownerBoardAll() []ownerCard {
	cards, _ := d.ownerBoard.view()
	cards = append(cards, d.ownerList.shown()...)
	slices.SortStableFunc(cards, func(a, b ownerCard) int {
		at, _ := time.Parse(time.RFC3339, a.Since)
		bt, _ := time.Parse(time.RFC3339, b.Since)
		return at.Compare(bt)
	})
	return cards
}

// ownerBoardShown is the board as the snapshot gives it and the page's GET /setup/gm/owner lists it: its 50 oldest
// cards, the store's and the file's together, and count the true total, uncapped (OB-CONTRACT §3, RTOB3 N2).
func (d *Deck) ownerBoardShown() ownerBoardView {
	cards := d.ownerBoardAll()
	return ownerBoardView{Cards: cards[:min(len(cards), ownerBoardMost)], Count: len(cards)}
}

// withOwnerBoard is a snapshot with the board added, for a stream of the page's column.
func (d *Deck) withOwnerBoard(state []byte) []byte {
	board, err := json.Marshal(d.ownerBoardShown())
	if err != nil || len(state) < 2 || state[len(state)-1] != '}' {
		return state
	}
	out := append(append([]byte{}, state[:len(state)-1]...), `,"ownerBoard":`...)
	return append(append(out, board...), '}')
}

// readsOwnerBoard is whether a stream of /events is the page's column: the office's own window, or a paired phone that
// isn't the screen saver, by the name it was paired under or the program it asks with. With the lock held.
func (d *Deck) readsOwnerBoard(phone, userAgent string) bool {
	if strings.Contains(userAgent, screenSaverAgent) {
		return false
	}
	if phone == officeWindowID {
		return true
	}
	i := slices.IndexFunc(d.access.Phones.All, func(p PairedPhone) bool { return p.ID == phone })
	return i >= 0 && d.access.Phones.All[i].Name != screenSaverName
}

// isOwnerBoardRoute is whether path is one of the board's routes, or under them.
func isOwnerBoardRoute(path string) bool {
	return path == ownerBoardPath || strings.HasPrefix(path, ownerBoardPath+"/")
}

// ownerBody reads a request's JSON into v, strictly (RTOB1 O4): one object, its keys among keys spelled exactly and
// each once, nothing after it but spaces, and 16 KB at most (errOwnerBodyTooBig); anything else is errOwnerBodyShape.
func ownerBody(r *request, v any, keys ...string) error {
	data, err := io.ReadAll(io.LimitReader(r.Body, ownerBodyMost+1))
	if len(data) > ownerBodyMost {
		return errOwnerBodyTooBig
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	if open, _ := decoder.Token(); err != nil || open != json.Delim('{') {
		return errOwnerBodyShape
	}
	seen := map[string]bool{}
	for decoder.More() {
		key, _ := decoder.Token()
		name, isKey := key.(string)
		var value json.RawMessage
		if !isKey || !slices.Contains(keys, name) || seen[name] || decoder.Decode(&value) != nil {
			return errOwnerBodyShape
		}
		seen[name] = true
	}
	if end, err := decoder.Token(); err != nil || end != json.Delim('}') ||
		len(bytes.TrimLeft(data[decoder.InputOffset():], " \t\r\n")) != 0 || json.Unmarshal(data, v) != nil {
		return errOwnerBodyShape
	}
	return nil
}

// ownerBodyWords is what a route says of a body ownerBody refused: its size in its own words, else shape.
func ownerBodyWords(err error, shape string) string {
	if errors.Is(err, errOwnerBodyTooBig) {
		return err.Error()
	}
	return shape
}

// The keys each route's body may hold.
var (
	ownerAskKeys     = []string{"kind", "project", "title", "detail", "page"}
	ownerAddKeys     = append(slices.Clone(ownerAskKeys), "proposal")
	ownerIDKeys      = []string{"id"}
	ownerDeclineKeys = []string{"id", "reason"}
)

// ownerRoute serves the board's routes, and whether path was one. The gate service has let in only the table's
// columns (routes.go), and refused an MCP key and a night job (gates.go); no tool reaches the board, whatever a row says.
func (d *Deck) ownerRoute(w http.ResponseWriter, r *request) bool {
	path := r.URL.Path
	if !isOwnerBoardRoute(path) {
		return false
	}
	answer, post := writeAnswer(w), r.Method == http.MethodPost
	var asked struct {
		ID     string `json:"id"`
		Reason string `json:"reason"`
	}
	switch {
	case r.caller == callerTool || r.caller == callerNobody:
		answer(http.StatusForbidden, ownerBoardRouteRefusal)
	case d.ownerBoard == nil:
		answer(http.StatusConflict, "Smolcorp has no owner's board here.")
	case r.Method == http.MethodGet && path == "/setup/gm/owner":
		// The GM's own read holds the store's cards alone, never the list file's (RTOB3 O1); the page's, the board shown.
		cards, proposals := d.ownerBoard.view()
		shown := ownerBoardView{Cards: cards, Count: len(cards)}
		if r.caller == callerPage {
			shown = d.ownerBoardShown()
		}
		answer(http.StatusOK, map[string]any{"cards": shown.Cards, "count": shown.Count, "proposals": proposals,
			"cardsMost": ownerBoardMost, "proposalsMost": ownerProposalsMost})
	case post && path == "/setup/gm/owner/add":
		var body struct {
			ownerAsk
			Proposal string `json:"proposal"`
		}
		if err := ownerBody(r, &body, ownerAddKeys...); err != nil || body.Proposal != "" && body.ownerAsk != (ownerAsk{}) {
			answer(http.StatusBadRequest, ownerBodyWords(err, "Send the card as JSON: kind, project, title, and detail and page if you like; "+
				"or proposal, a proposal's id alone, to put it up as it is."))
			return true
		}
		ask, why := body.ownerAsk, ""
		if body.Proposal == "" {
			ask, why = body.checked()
		}
		if why != "" {
			answer(http.StatusBadRequest, why)
			return true
		}
		answer(d.ownerChanged(d.ownerBoard.put(ask, "gm", body.Proposal, time.Now())))
	case post && path == "/setup/gm/owner/done":
		if err := ownerBody(r, &asked, ownerIDKeys...); err != nil {
			answer(http.StatusBadRequest, ownerBodyWords(err, `Send the card's id as JSON, {"id": "ob-…"}, nothing else.`))
			return true
		}
		answer(d.ownerTakeDown(asked.ID, r.caller == callerPage))
	case post && path == "/setup/gm/owner/decline":
		if err := ownerBody(r, &asked, ownerDeclineKeys...); err != nil {
			answer(http.StatusBadRequest, ownerBodyWords(err, `Send the proposal's id as JSON, {"id": "op-…"}, with a reason if you like, nothing else.`))
			return true
		}
		reason, why := ownerText("The reason", asked.Reason, 0, ownerReasonMost, false)
		if why != "" {
			answer(http.StatusBadRequest, why)
			return true
		}
		p, err := d.ownerBoard.decline(asked.ID)
		status, said := d.ownerChanged(p, err)
		if err == nil {
			said = d.ownerDeclineMail(p, reason)
		}
		answer(status, said)
	case post && path == "/setup/gm/owner/propose":
		answer(d.ownerPropose(r))
	case post && path == "/setup/gm/owner/open":
		if err := ownerBody(r, &asked, ownerIDKeys...); err != nil {
			answer(http.StatusBadRequest, ownerBodyWords(err, `Send the card's id as JSON, {"id": "ob-…"}, nothing else.`))
			return true
		}
		answer(d.openOwnerCard(asked.ID, true))
	default:
		w.WriteHeader(http.StatusNotFound)
	}
	return true
}

// ownerTakeDown takes card id down; byOwner (the page, the office's window, a phone) tells the GM's inbox, the GM's
// own done never does.
func (d *Deck) ownerTakeDown(id string, byOwner bool) (int, any) {
	if strings.HasPrefix(id, ownerListPrefix) {
		return d.ownerListDone(id, byOwner) // a file card's Done goes to its keeper (ownerfile.go)
	}
	card, err := d.ownerBoard.done(id)
	if err == nil && byOwner {
		d.events.append(eventEntry{At: time.Now().UnixMilli(), Kind: eventKindOwnerDone, Detail: "The owner took a card down (" + card.ID + "): " + card.Title,
			Owner: ownerDone{ID: card.ID, Title: card.Title, By: "owner"}})
	}
	return d.ownerChanged(card, err)
}

// openOwnerCard opens card id's page (openOwnerPage), a card the board shows (ownerBoardAll). files is whether the
// caller may open a file: Setup's page, and the office in the Mac app's own window, never the office in a browser,
// whose key the browser's history keeps (RTOB1 O11). An https:// page opens for either.
func (d *Deck) openOwnerCard(id string, files bool) (int, any) {
	shown := d.ownerBoardAll()
	i := slices.IndexFunc(shown, func(c ownerCard) bool { return c.ID == id })
	if i < 0 {
		return http.StatusNotFound, ownerNoCard
	}
	return d.openOwnerPage(shown[i], files)
}

// The office's Done and Open (OB1 R1): deck.html's own requests reach the phone table, never Setup's routes. The id
// is in the query, as /grants/answer's is: no body is read from a phone, and an id is no phone's text. Done is the
// office's window's and every paired device's, never the screen saver's, the snapshot's own rule, which its class
// keeps (accessOffice, servePhoneRoute); Open is the window's alone, a file under the Mac app alone and from its own
// window alone (openOwnerPage).
const (
	ownerDoneRefusal = "The screen saver only shows the office: it doesn't take a card down from the owner's board."
	ownerOpenRefusal = "A card's file opens only from the office's window on the Mac."
)

func init() {
	registerPhoneRoute(phoneRoute{method: http.MethodPost, path: "/owner/done", access: accessOffice, refusal: says(ownerDoneRefusal),
		serve: func(d *Deck, w http.ResponseWriter, r *request, _ string) {
			if d.ownerBoard == nil {
				writeStatus(w)(http.StatusConflict, "Smolcorp has no owner's board here.")
				return
			}
			writeAnswer(w)(d.ownerTakeDown(r.URL.Query().Get("id"), true))
		}})
	registerPhoneRoute(phoneRoute{method: http.MethodPost, path: "/owner/open", access: accessWindow, refusal: says(ownerOpenRefusal),
		serve: func(d *Deck, w http.ResponseWriter, r *request, _ string) {
			writeAnswer(w)(d.openOwnerCard(r.URL.Query().Get("id"), r.ownWindow))
		}})
}

// ownerChanged answers a change to the store, and sends the snapshot again once there was one.
func (d *Deck) ownerChanged(changed any, err error) (int, any) {
	switch {
	case errors.Is(err, errOwnerNotFound):
		if _, isProposal := changed.(ownerProposal); isProposal {
			return http.StatusNotFound, ownerNoProposal
		}
		return http.StatusNotFound, ownerNoCard
	case errors.Is(err, errOwnerBoardFull), errors.Is(err, errOwnerProposalsFull), errors.Is(err, errOwnerHireProposalsFull):
		return http.StatusConflict, err.Error()
	case err != nil:
		// The error names the support folder, which no hire or GM is told (RTOB1 O7): the log has it.
		log.Printf("owner board: couldn't be written: %v", err)
		return http.StatusInternalServerError, "The owner's board couldn't be written, so nothing changed. Smolcorp's log says why."
	}
	d.Refresh()
	return http.StatusOK, changed
}

// ownerPropose is a hire's proposal: its name and id from its key alone, its words checked, then the GM's inbox told.
// A proposal is a desk's words for the GM's inbox, as its mail to the GM is, so it obeys AQ10 as that mail does
// (mailSandboxRefusal): between a desk in its sandbox and a GM without one, or the other way round, or a GM started
// by hand on either side, it's refused with AQ10's own words, before anything is read, kept or told (RTOB1 B1).
func (d *Deck) ownerPropose(r *request) (int, any) {
	registry := readRegistry(registryPath(), false)
	h := registry.hireForSendKey(r.Header.Get(hireKeyHeader))
	if r.caller != callerHire || h == nil {
		return http.StatusForbidden, "Only a hire proposes a card, with its own key: the GM puts one up with `smolcorp gm owner add`."
	}
	if why := acrossSandbox(hireEnd(*h), d.gmEnd(registry.hires)); why != "" {
		return http.StatusForbidden, why
	}
	var ask ownerAsk
	if err := ownerBody(r, &ask, ownerAskKeys...); err != nil {
		return http.StatusBadRequest, ownerBodyWords(err, "Send the card as JSON: kind, project, title, and detail and page if you like, nothing else.")
	}
	ask, why := ask.checked()
	if why != "" {
		return http.StatusBadRequest, why
	}
	name := mailHireName(*h)
	p, err := d.ownerBoard.propose(ask, h.ID, name, time.Now())
	if err != nil {
		return d.ownerChanged(p, err)
	}
	d.events.append(eventEntry{At: time.Now().UnixMilli(), Kind: eventKindOwnerProposal, Folder: h.Folder.storedOnly(),
		Detail: name + " (hire " + h.ID + ") proposes a card for the owner's board (" + p.ID + "): " + p.Title, Owner: p})
	return http.StatusOK, map[string]any{"id": p.ID, "waiting": true,
		"said": "It waits for the GM, who puts it on the owner's board as it is or turns it down."}
}

// ownerDeclineMail tells a proposal's hire it was turned down, and why if the GM said, through the outbox as the GM's
// mail. The hire is found by its id alone, never a name, a nickname or a bot's (RTOB1 O8), still open, and on the GM's
// side of the sandbox (AQ10). A hire that can't be mailed is said, and the proposal stays turned down.
func (d *Deck) ownerDeclineMail(p ownerProposal, reason string) map[string]any {
	text := `The GM turned down your proposal for the owner's board, "` + p.Title + `".`
	if reason != "" {
		text += " Why: " + reason
	}
	d.owner.notOwners(text) // mail is never the owner's words (ownerwords.go)
	answer := map[string]any{"id": p.ID, "declined": true}
	added, refusal := d.mail.add(mailRequest{From: mailFromGM, To: p.Hire, Text: text, ID: "owner-" + strings.TrimPrefix(newMailID(), "m-"),
		IDGiven: true, Resolve: func() (mailDest, *mailError) {
			h, ok := hireIn(readRegistry(registryPath(), false).hires, p.Hire)
			if !ok || !isOpen(h) || h.Role == gmRole {
				return mailDest{}, &mailError{http.StatusConflict, "The hire who proposed it is gone."}
			}
			found := mailDest{ID: h.ID, Name: mailHireName(h)}
			return found, d.mailSandboxRefusal(callerGM, nil, found)
		}})
	if refusal != nil {
		answer["note"] = "The proposal is turned down, but its hire couldn't be mailed: " + refusal.Message
	} else {
		answer["mail"] = added.Answer
	}
	return answer
}

// openOwnerPage opens a card's page through the opener the core opens pages with (openURL), once it's looked at
// again. An https:// address passes a card's rules again (as it was put up: ownerText and ownerPageShape) and opens in
// the browser, on any system: the Mac's window has no link opener of its own (OB1 R1). A file opens with the Mac's
// default viewer, under the Mac app alone and for a caller that may open files (openOwnerCard): there now, a plain file
// once its links are resolved, still in the home folder, with an extension that opens; then a private copy of it is
// what opens (openOwnerFile). Anything else (http:, javascript:, a card changed since) opens nothing.
func (d *Deck) openOwnerPage(card ownerCard, files bool) (int, any) {
	page := card.Page
	switch {
	case page == "":
		return http.StatusConflict, "This card has no page to open."
	case strings.HasPrefix(page, "https://"):
		if why := testCopyKeepsAway(testCopyKeepsBrowser); why != "" {
			return http.StatusConflict, why
		}
		if _, why := ownerText("A card's page", page, 0, ownerPageMost, false); why != "" || !ownerPageShape(page) {
			return http.StatusConflict, ownerAddressWords
		}
		if err := openURL(page); err != nil {
			return http.StatusBadGateway, "Could not open your browser."
		}
		return http.StatusOK, map[string]any{"opened": true}
	case !filepath.IsAbs(page):
		return http.StatusConflict, ownerAddressWords
	case d.macHost() == nil:
		return http.StatusConflict, "A card's file opens only on the Mac, in Smolcorp's own window."
	case !files:
		return http.StatusForbidden, ownerOpenRefusal
	}
	if why := testCopyKeepsAway(testCopyKeepsBrowser); why != "" {
		return http.StatusConflict, why
	}
	real, err := filepath.EvalSymlinks(page)
	home, homeErr := filepath.EvalSymlinks(homeDir)
	var info os.FileInfo
	if err == nil {
		info, err = os.Stat(real)
	}
	name, named := ownerCopyName(card.ID)
	if err != nil || homeErr != nil || !info.Mode().IsRegular() || !ownerPageShape(page) || !within(home, real) ||
		!slices.Contains(ownerPageExtensions, strings.ToLower(filepath.Ext(real))) || !named {
		return http.StatusConflict, ownerFileWords
	}
	copied, status, said := openOwnerFile(real, info, name+strings.ToLower(filepath.Ext(real)))
	if status != http.StatusOK {
		return status, said
	}
	if err := openURL(copied); err != nil {
		return http.StatusBadGateway, "Smolcorp couldn't open the file."
	}
	return http.StatusOK, map[string]any{"opened": true}
}

// openOwnerChecked opens the file real, as checked, for a read: under an os.Root at its folder, without waiting on a
// pipe (openWatched), and only if what's held is the very file checked (os.SameFile) and a plain one. It answers the
// open file and what it is now. A card's file to open (openOwnerFile) and the list file (ownerfile.go) are read so.
func openOwnerChecked(real string, checked os.FileInfo) (*os.File, os.FileInfo, error) {
	root, err := os.OpenRoot(filepath.Dir(real))
	if err != nil {
		return nil, nil, err
	}
	defer root.Close()
	file, err := openWatched(root, filepath.Base(real))
	if err != nil {
		return nil, nil, err
	}
	held, err := file.Stat()
	if err == nil && (!held.Mode().IsRegular() || !os.SameFile(held, checked)) {
		err = errors.New(real + " isn't the plain file checked")
	}
	if err != nil {
		file.Close()
		return nil, nil, err
	}
	return file, held, nil
}

// ownerBeforeOpen runs between a file's checks and its open: a seam for the rows, which swap the file there.
var ownerBeforeOpen = func(string) {}

// ownerAsChecked is whether info is still the file checked, as it was: a plain file, the same one (os.SameFile), of
// the size and time checked.
func ownerAsChecked(info, checked os.FileInfo) bool {
	return info.Mode().IsRegular() && os.SameFile(info, checked) && info.Size() == checked.Size() &&
		info.ModTime().Equal(checked.ModTime())
}

// openOwnerFile copies the file real, as checked (checked), to <support>/owner-board-open/<name> and answers the
// copy's path, so nothing a desk swaps into the card's folder after the checks reaches the opener (RTOB1 N1). What's
// held is the very file checked, never a pipe waited on: it's opened under an os.Root at its folder without waiting
// (openWatched's O_NONBLOCK; the root may still follow a link that stays in that folder), then it must be the same
// file as the one checked (os.SameFile on what the open holds) and a plain one (RTOB1R1 O1), still of the size and
// time checked. This open runs only under the Mac app (openOwnerPage refuses a card's file without it), and the size
// and time still count there: a file put in its place can get the inode just freed (as on Linux, or a Mac disk that
// makes up its inode numbers), which SameFile alone doesn't tell apart, and a file written meanwhile is refused too
// (the list's reads, which Smolcorp's own Done appends to, keep openOwnerChecked's SameFile alone). When the open
// fails, the name is looked at again: if it no longer holds the file checked as it was (gone, a link, another file,
// another size or time), the answer says it changed (ownerChangedWords). It's copied whole, 64 MB at most,
// read-only (0400, so a viewer shows it locked: an edit there would never reach the owner's file, RTOB1R1 O3) in a
// 0700 folder, under the core's own name and extension. Copies older than an hour are taken away first, at each open
// (ownerOpenKept). The answers never name the support folder (RTOB1 O7).
func openOwnerFile(real string, checked os.FileInfo, name string) (string, int, string) {
	ownerBeforeOpen(real)
	file, held, err := openOwnerChecked(real, checked)
	if err == nil && !ownerAsChecked(held, checked) {
		file.Close()
		return "", http.StatusConflict, ownerChangedWords
	}
	if err != nil {
		if now, nowErr := os.Lstat(real); nowErr != nil || !ownerAsChecked(now, checked) {
			return "", http.StatusConflict, ownerChangedWords
		}
		return "", http.StatusConflict, ownerFileWords
	}
	defer file.Close()
	if held.Size() > ownerOpenMost {
		return "", http.StatusConflict, "This card's file is over 64 MB, more than Smolcorp copies to open it."
	}
	folder := filepath.Join(supportDir, ownerOpenFolder)
	failed := func(err error) (string, int, string) {
		log.Printf("owner board: couldn't copy a card's file to open it: %v", err)
		return "", http.StatusInternalServerError, "Smolcorp couldn't copy the file to open it. Its log says why."
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return failed(err)
	}
	if err := os.Chmod(folder, 0o700); err != nil {
		return failed(err)
	}
	if old, err := os.ReadDir(folder); err == nil {
		for _, entry := range old {
			if info, err := entry.Info(); err == nil && time.Since(info.ModTime()) > ownerOpenKept {
				_ = os.Remove(filepath.Join(folder, entry.Name()))
			}
		}
	}
	temp, err := os.CreateTemp(folder, ".copy-*")
	if err != nil {
		return failed(err)
	}
	n, err := io.Copy(temp, io.LimitReader(file, ownerOpenMost+1))
	if closed := temp.Close(); err == nil {
		err = closed
	}
	if err == nil && n > ownerOpenMost {
		err = errors.New("the file grew past 64 MB while it was copied")
	}
	copied := filepath.Join(folder, name)
	if err == nil {
		err = os.Chmod(temp.Name(), 0o400)
	}
	if err == nil {
		err = os.Rename(temp.Name(), copied)
	}
	if err != nil {
		_ = os.Remove(temp.Name())
		return failed(err)
	}
	return copied, http.StatusOK, ""
}
