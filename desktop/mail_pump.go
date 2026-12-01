package desktop

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
)

// The mail pump: every few seconds it tries the queued messages that are due, one after another on one
// goroutine (MailRouter.pump ~402-468; the timer is MailDelivery.startMail, MailDelivery.swift ~193).
// Like the Mac's, it is not tied to the manager switch: mail already queued is still delivered.
// A message for a bot becomes a file in its mailbox (mailDeliverBot); one for a hire is typed into
// that hire's own tmux window, never the GM's; one for a hire that is gone fails. Each round also
// looks in the bots' mailboxes for replies. Nothing here answers a question: see mailType.

// mailPumpEvery is how often the pump runs (MailDelivery.pumpEvery).
const mailPumpEvery = 5 * time.Second

// mailPump is the pump with what it needs given, so tests give stand-ins.
type mailPump struct {
	outbox *mailOutbox
	// hires is who is in the registry now.
	hires func() []Hire
	// bot delivers a message for a bot (Deck.mailDeliverBot).
	bot func(mailMessage)
	// typeIn types a hire's message into its window: commit is called just before the first thing that types.
	typeIn func(h Hire, text string, commit func() bool) mailResult
	// t3 sends a hire in T3 Code its message, on t3's standard input (t3desk.go); nil is t3Mail on this computer.
	t3 func(h Hire, text string, commit func() bool) mailResult
	// across is why a message isn't typed into a desk on the other side of the sandbox from its sender, looked at
	// again at each try (Deck.mailDeliveryRefusal, AQ10), or ""; nil looks at nothing.
	across func(m mailMessage, h Hire, hires []Hire) string
	// look looks in the bots' mailboxes for replies, at the given time.
	look func(time.Time)
	now  func() time.Time
	// enter is false while tests on this computer hold what's typed into desks (pastehold.go): a hire's message then
	// stays in the outbox, due, for the first round after the hold. Else its typing is under way until leave. nil: never held.
	enter func() bool
	leave func()
}

// round is one pass of the pump (MailRouter.pump): each due queued message in outbox order, once.
func (p *mailPump) round() {
	open := p.hires()
	for _, m := range p.outbox.due() {
		switch {
		case strings.HasPrefix(m.To, mailBotPrefix):
			p.bot(m)
		default:
			var found *Hire
			for i := range open {
				if open[i].ID == m.To && isOpen(open[i]) {
					found = &open[i]
					break
				}
			}
			if found == nil {
				// A try still out is left to finish (due leaves such a message out already).
				p.outbox.fail(m.ID, m.ToName+" is gone.")
				continue
			}
			if p.across != nil {
				if why := p.across(m, *found, open); why != "" {
					p.outbox.fail(m.ID, why)
					continue
				}
			}
			if p.enter != nil {
				if !p.enter() {
					continue
				}
				p.deliverToHire(m, *found)
				p.leave()
				continue
			}
			p.deliverToHire(m, *found)
		}
	}
	p.look(p.now())
}

// deliverToHire is one try at one message to a hire; the try is counted by commit, just before typing.
func (p *mailPump) deliverToHire(m mailMessage, h Hire) {
	attempt := p.outbox.start(m.ID)
	if attempt == nil {
		return
	}
	var result mailResult
	defer func() {
		// A panic in a stand-in or tmux's output must not leave the message in flight for ever.
		if r := recover(); r != nil {
			result = mailResult{Outcome: mailTrouble, Note: fmt.Sprint("Delivery stopped: ", r)}
		}
		attempt.Finish(result)
	}()
	if h.Role == gmRole {
		// Never typed into; mailType says so too, this keeps the window out of reach altogether.
		_, why := mailGate(mailTarget{GM: true}, "", false)
		result = mailResult{Outcome: mailCannot, Note: why}
		return
	}
	// A hire in T3 Code has no window: its thread takes the text on t3's standard input, and queues it while busy.
	if h.Engine == t3Engine {
		send := p.t3
		if send == nil {
			send = func(h Hire, text string, commit func() bool) mailResult {
				return t3Mail(h, text, commit, newT3Machine())
			}
		}
		result = send(h, attempt.Text, attempt.Commit)
		return
	}
	result = p.typeIn(h, attempt.Text, attempt.Commit)
}

// startMailPump runs the pump every mailPumpEvery until stop is called. stop waits for a round that is
// under way, and may be called more than once. ended is closed once the pump's goroutine has returned: a test's
// deck is checked by it, so no pump of a deck goes on reading the folders the next test puts in (FXCONTRACTRACE).
func (d *Deck) startMailPump() (stop func(), ended <-chan struct{}) {
	p := d.mailPumpOf()
	ctx, cancel := context.WithCancel(context.Background())
	var once sync.Once
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(mailPumpEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			p.round()
		}
	}()
	return func() {
		once.Do(cancel)
		<-done
	}, done
}

// mailPumpOf is the deck's own pump. A hire's message waits while a message with images is being sent to its desk,
// and claims that desk while it is typed (mailTypeIn).
func (d *Deck) mailPumpOf() *mailPump {
	return &mailPump{
		outbox: d.mail,
		hires:  func() []Hire { return readRegistry(registryPath(), false).hires },
		bot:    d.mailDeliverBot,
		typeIn: d.mailTypeIn(d.mailTypeIntoHire),
		across: d.mailDeliveryRefusal,
		look:   d.botMailboxLook,
		now:    time.Now,
		enter:  d.hold.enter,
		leave:  d.hold.end,
	}
}

// mailDeckAsking says whether the app knows, from its hooks, that a session working where h does is at a
// question, read just then (MailDelivery.hireIsAsking). It is also how T730's built-in watches see a question.
func (d *Deck) mailDeckAsking(h Hire) bool {
	type place struct{ folder, project string }
	var asking []place
	d.mu.Lock()
	for _, s := range d.sessions.All() {
		if s.State == Asking {
			asking = append(asking, place{s.Folder, s.Project})
		}
	}
	d.mu.Unlock()
	// Compared outside the lock: it resolves links on disk.
	for _, a := range asking {
		if works(liveSession{Folder: a.folder, Project: a.project}, h) {
			return true
		}
	}
	return false
}
