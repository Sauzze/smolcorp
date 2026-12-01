package desktop

import (
	"net/http"
	"strings"
	"testing"
)

// The grant record's resume asks (DSGMRESUME §2.3, piece R6a), on a store of its own: who may ask, what the asker is
// told (its brief, never the owner's text), what a yes is bound to, and an older ask about the same conversation
// closed by a newer one.

func TestOnlyTheGMAndAnMCPKeyAskToCarryAConversationAndThePageNeedsNoAsk(t *testing.T) {
	g := resumeGrant{what: "carry on \"Secret title\"", brief: "Hire Janitor in /x from the owner's conversation c1.", bound: "b1", about: "c1"}
	if v := decideResume(actorPage, g); !v.allowed() {
		t.Errorf("the page: %+v", v)
	}
	for _, a := range []actor{actorGM, mcpActor("k-1")} {
		if v := decideResume(a, g); v.kind != verdictAskOwner || v.why != askOwnerAnswer+g.brief || v.what != g.what || v.askKind != grantKindResume ||
			v.bound != "b1" || v.about != "c1" {
			t.Errorf("%s: %+v", a, v)
		}
	}
	for _, a := range []actor{actorTool, actorHire, hireActor("h1"), nightActor("j"), actorNobody, actorPhone} {
		if v := decideResume(a, g); v.kind != verdictRefuse || v.status != http.StatusForbidden || v.why != resumeOwnersOnly {
			t.Errorf("%s: %+v", a, v)
		}
	}
	resumeAsksOn = false
	t.Cleanup(func() { resumeAsksOn = true })
	if v := decideResume(actorGM, g); v.kind != verdictRefuse || v.why != resumeOwnersOnly {
		t.Errorf("the GM with resume asks off: %+v", v)
	}
	if v := decideResume(actorPage, g); !v.allowed() {
		t.Errorf("the page with resume asks off: %+v", v)
	}
}

func TestAResumeAsksAskerIsToldItsBriefAndAYesIsBoundToItsBytes(t *testing.T) {
	g := newGrantRig(t)
	grant := resumeGrant{what: "carry on \"Secret title\"", brief: "Hire Janitor in /x from the owner's conversation c1.", bound: "b1", about: "c1"}
	v := g.settle(actorGM, decideResume(actorGM, grant))
	if v.kind != verdictAskOwner || !grantIDForm.MatchString(v.ask) || strings.Contains(v.why, "Secret") {
		t.Fatalf("the ask: %+v", v)
	}
	record := g.onlyAsk(t)
	if record.ID != v.ask || record.Kind != grantKindResume || record.Brief != grant.brief || record.Bound != "b1" || record.About != "c1" ||
		record.Key != boundGrantKey("gm", grant.what, "", "b1") || record.Key == grantKey("gm", grant.what, "") {
		t.Errorf("the record %+v", record)
	}
	if rows := g.asksAnswer(float64(g.at.UnixMilli()), false); len(rows) != 1 || rows[0]["what"] != grant.brief || rows[0]["kind"] != grantKindResume {
		t.Errorf("the GM's list: %v", rows)
	}
	if rows := g.asksAnswer(float64(g.at.UnixMilli()), true); len(rows) != 1 || rows[0]["what"] != grant.what {
		t.Errorf("the owner's list: %v", rows)
	}
	// Asked again, the same: the same ask. The same text over other bytes: a new ask, the older one closed.
	if again := g.settle(actorGM, decideResume(actorGM, grant)); again.ask != v.ask {
		t.Errorf("asked again: %+v", again)
	}
	other := grant
	other.bound = "b2"
	newer := g.settle(actorGM, decideResume(actorGM, other))
	if newer.kind != verdictAskOwner || newer.ask == v.ask {
		t.Fatalf("other bytes: %+v", newer)
	}
	if waiting := g.waiting(); len(waiting) != 1 || waiting[0].ID != newer.ask {
		t.Errorf("waiting %+v", waiting)
	}
	// Another conversation's ask leaves this one waiting.
	elsewhere := resumeGrant{what: "carry on \"Another\"", brief: "Hire Janitor in /x from the owner's conversation c2.", bound: "b3", about: "c2"}
	if g.settle(actorGM, decideResume(actorGM, elsewhere)); len(g.waiting()) != 2 {
		t.Errorf("waiting %+v", g.waiting())
	}
	if _, err := g.answer(actorPage, newer.ask, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"The owner said no to this: " + other.brief, "The owner said no to this a moment ago; ask again later: " + other.brief} {
		if no := g.settle(actorGM, decideResume(actorGM, other)); no.kind != verdictRefuse || no.why != want {
			t.Errorf("after the no: %+v, want %q", no, want)
		}
	}
	// A brief the asker can't be shown whole is no ask, told in its brief's words alone (RT126GMRES-R6A N1).
	broken := grant
	broken.brief, broken.bound = "Hire\nJanitor", "b4"
	if no := g.settle(actorGM, decideResume(actorGM, broken)); no.kind != verdictRefuse || no.why != resumeCantBeShown+broken.brief {
		t.Errorf("a brief with a line break: %+v", no)
	}
}

// An ask with a brief whose text can't be shown to the owner tells its asker its brief alone, never why: the reason
// would name a letter of the owner's text, or its script (RT126GMRES-R6A N1). The text is checked as checked says, with
// the part checked by itself left out, and whole for its length. An ask with no brief is told why, as before.
func TestAnAskWhoseTextCantBeShownTellsItsAskerItsBriefAlone(t *testing.T) {
	g := newGrantRig(t)
	brief := "Hire Janitor in /x from the owner's conversation c1."
	for _, c := range []struct {
		name  string
		grant resumeGrant
		asks  bool
	}{
		{"a look-alike word beside Latin text", resumeGrant{what: `carry on "Исправить с" in a new hire`, brief: brief, bound: "b1", about: "c1"}, false},
		{"the same, the title checked apart", resumeGrant{what: `carry on "Исправить с" in a new hire`, checked: `carry on "" in a new hire`, brief: brief, bound: "b2", about: "c2"}, true},
		{"too long, whatever is checked", resumeGrant{what: strings.Repeat("a", grantWhatMost+1), checked: "short", brief: brief, bound: "b3", about: "c3"}, false},
	} {
		v := g.settle(actorGM, decideResume(actorGM, c.grant))
		if c.asks {
			if v.kind != verdictAskOwner {
				t.Errorf("%s: %+v", c.name, v)
			}
			continue
		}
		if v.kind != verdictRefuse || v.why != resumeCantBeShown+brief {
			t.Errorf("%s: the asker is told %q, want its brief alone", c.name, v.why)
		}
	}
	spend := verdict{kind: verdictAskOwner, status: http.StatusForbidden, what: "run «ⅽurl»\nnow"}
	if v := g.settle(actorGM, spend); v.kind != verdictRefuse || !strings.Contains(v.why, "its text has a character") {
		t.Errorf("an ask with no brief: %+v", v)
	}
}

// An ask closed because a newer one about the same conversation replaced it was never the owner's no: asked again as
// it was, it is a new ask, not "said no a moment ago", in this run and from the file (RT126GMRES-R6A O2). A no told
// still cools.
func TestAnAskReplacedByANewerOneIsNoNoAndDoesntCool(t *testing.T) {
	g := newGrantRig(t)
	asA := resumeGrant{what: `carry on "T" as Janitor`, brief: "Hire Janitor in /x from the owner's conversation c1.", bound: "role-a", about: "c1"}
	asB := resumeGrant{what: `carry on "T" as Tester`, brief: "Hire Tester in /x from the owner's conversation c1.", bound: "role-b", about: "c1"}
	first := g.settle(actorGM, decideResume(actorGM, asA))
	second := g.settle(actorGM, decideResume(actorGM, asB))
	if first.kind != verdictAskOwner || second.kind != verdictAskOwner || first.ask == second.ask {
		t.Fatalf("the asks: %+v %+v", first, second)
	}
	again := g.settle(actorGM, decideResume(actorGM, asA))
	if again.kind != verdictAskOwner || again.ask == first.ask {
		t.Errorf("asked again as it was: %+v", again)
	}
	if _, err := g.answer(actorPage, again.ask, false); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"The owner said no to this: " + asA.brief, "The owner said no to this a moment ago; ask again later: " + asA.brief} {
		if no := g.settle(actorGM, decideResume(actorGM, asA)); no.kind != verdictRefuse || no.why != want {
			t.Errorf("after the owner's no: %+v, want %q", no, want)
		}
	}
}
