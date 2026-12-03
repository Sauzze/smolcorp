package gm

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
)

// `smolcorp gm owner` (1.26.4, OB1): the owner's board, the cards of what waits on the owner, which the GM keeps and
// the office hangs on the ground floor's wall. The GM lists it, puts a card up (in its own words, or a hire's proposal
// as it is), takes one down and turns a proposal down. A hire only proposes, signed with its own key.

// OwnerCard is a card on the board, as every reader sees it.
type OwnerCard struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Project string `json:"project"`
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Page    string `json:"page"`
	Since   string `json:"since"`
	By      string `json:"by"`
	Source  string `json:"source"`
}

// OwnerProposal is a hire's proposal waiting for the GM: Hire is the hire's id, By "hire:<name>".
type OwnerProposal struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"`
	Project string `json:"project"`
	Title   string `json:"title"`
	Detail  string `json:"detail"`
	Page    string `json:"page"`
	Since   string `json:"since"`
	By      string `json:"by"`
	Hire    string `json:"hire"`
}

// OwnerReply is the answer of GET /setup/gm/owner.
type OwnerReply struct {
	Cards     []OwnerCard     `json:"cards"`
	Count     int             `json:"count"`
	Proposals []OwnerProposal `json:"proposals"`
}

// OwnerAsk is a card as sent: its words, or Proposal alone, a proposal's id to put up as it is.
type OwnerAsk struct {
	Kind     string `json:"kind,omitempty"`
	Project  string `json:"project,omitempty"`
	Title    string `json:"title,omitempty"`
	Detail   string `json:"detail,omitempty"`
	Page     string `json:"page,omitempty"`
	Proposal string `json:"proposal,omitempty"`
}

// Owner asks for the board.
func Owner(c *Client) (OwnerReply, []byte, error) {
	raw, err := c.Get("/setup/gm/owner", nil, requestTimeout)
	if err != nil {
		return OwnerReply{}, nil, err
	}
	var r OwnerReply
	if json.Unmarshal(raw, &r) != nil {
		return OwnerReply{}, raw, &Error{Code: exitApp, Msg: "the app's answer isn't one this tool reads."}
	}
	return r, raw, nil
}

// RenderOwner prints the cards, oldest first, then the proposals waiting.
func RenderOwner(w io.Writer, r OwnerReply) error {
	var b strings.Builder
	fmt.Fprintf(&b, "The owner's board: %d card(s), oldest first.\n", r.Count)
	for _, c := range r.Cards {
		fmt.Fprintf(&b, "- %s [%s] %s: %s (since %s, by %s)\n", oneLine(c.ID), oneLine(c.Kind), oneLine(c.Project), oneLine(c.Title), oneLine(c.Since), oneLine(c.By))
		if c.Detail != "" {
			fmt.Fprintf(&b, "  %s\n", oneLine(c.Detail))
		}
		if c.Page != "" {
			fmt.Fprintf(&b, "  page: %s\n", oneLine(c.Page))
		}
	}
	fmt.Fprintf(&b, "Proposals waiting: %d.\n", len(r.Proposals))
	for _, p := range r.Proposals {
		fmt.Fprintf(&b, "- %s [%s] %s: %s (from %s, since %s)\n", oneLine(p.ID), oneLine(p.Kind), oneLine(p.Project), oneLine(p.Title), oneLine(p.By), oneLine(p.Since))
		if p.Detail != "" {
			fmt.Fprintf(&b, "  %s\n", oneLine(p.Detail))
		}
		if p.Page != "" {
			fmt.Fprintf(&b, "  page: %s\n", oneLine(p.Page))
		}
	}
	_, err := io.WriteString(w, b.String())
	return err
}

// runOwner is `owner list`, `owner add …`, `owner done <id>`, `owner decline <id> [--reason R]` and, for a hire,
// `owner propose …`.
func runOwner(args []string, env Env, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("owner", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.Usage = func() {}
	asJSON := fs.Bool("json", false, "the JSON as served")
	var ask OwnerAsk
	var reason string
	for name, field := range map[string]*string{"kind": &ask.Kind, "project": &ask.Project, "title": &ask.Title, "detail": &ask.Detail,
		"page": &ask.Page, "proposal": &ask.Proposal, "reason": &reason} {
		fs.StringVar(field, name, "", name)
	}
	plain, err := parseMixed(fs, args)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprint(stdout, usageText)
			return exitOK
		}
		return usageError(stderr, err.Error())
	}
	sub := ""
	if len(plain) > 0 {
		sub = plain[0]
	}
	words := ask
	words.Proposal = ""
	card := words != OwnerAsk{}
	whole := ask.Kind != "" && ask.Project != "" && ask.Title != ""
	switch {
	case sub == "list" && len(plain) == 1 && !card && ask.Proposal == "" && reason == "":
	case sub == "add" && len(plain) == 1 && reason == "" && (ask.Proposal != "") != card && (ask.Proposal != "" || whole):
	case (sub == "done" || sub == "decline") && len(plain) == 2 && plain[1] != "" && !card && ask.Proposal == "" && (sub == "decline" || reason == ""):
	case sub == "propose" && len(plain) == 1 && whole && ask.Proposal == "" && reason == "":
	case sub == "add":
		return usageError(stderr, "owner add takes --kind, --project and --title (and --detail, --page), or --proposal alone")
	case sub == "propose":
		return usageError(stderr, "owner propose takes --kind, --project and --title (and --detail, --page)")
	default:
		return usageError(stderr, "owner takes list, add …, done <id>, decline <id> [--reason R], or propose …")
	}
	var c *Client
	if sub == "propose" {
		if strings.TrimSpace(env.Getenv(hireKeyEnv)) == "" {
			return finish(&Error{Code: exitApp, Msg: "owner propose is a hire's, with its $" + hireKeyEnv + ": the GM puts a card up with `smolcorp gm owner add`."}, stderr)
		}
		c, err = NewSendClient(env)
	} else {
		c, err = NewClient(env)
	}
	if err != nil {
		return finish(err, stderr)
	}
	said := func(raw []byte, err error, text func(map[string]any) string) int {
		return finish(show(err, *asJSON, stdout, raw, func() error {
			var a map[string]any
			_ = json.Unmarshal(raw, &a)
			_, err := io.WriteString(stdout, text(a)+"\n")
			return err
		}), stderr)
	}
	field := func(a map[string]any, key string) string { s, _ := a[key].(string); return oneLine(s) }
	switch sub {
	case "add":
		raw, err := c.Post("/setup/gm/owner/add", nil, ask)
		return said(raw, err, func(a map[string]any) string { return "Card " + field(a, "id") + " is up on the owner's board." })
	case "done":
		raw, err := c.Post("/setup/gm/owner/done", nil, map[string]string{"id": plain[1]})
		return said(raw, err, func(a map[string]any) string { return "Card " + field(a, "id") + " is down." })
	case "decline":
		raw, err := c.Post("/setup/gm/owner/decline", nil, map[string]string{"id": plain[1], "reason": reason})
		return said(raw, err, func(a map[string]any) string {
			if note := field(a, "note"); note != "" {
				return "Proposal " + field(a, "id") + " is turned down. " + note
			}
			return "Proposal " + field(a, "id") + " is turned down, and its hire is told by mail."
		})
	case "propose":
		raw, err := c.Post("/setup/gm/owner/propose", nil, ask)
		return said(raw, err, func(a map[string]any) string { return "Proposed (id " + field(a, "id") + "). " + field(a, "said") })
	}
	r, raw, err := Owner(c)
	return finish(show(err, *asJSON, stdout, raw, func() error { return RenderOwner(stdout, r) }), stderr)
}
