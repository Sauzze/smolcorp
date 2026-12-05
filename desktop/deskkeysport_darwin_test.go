package desktop

import (
	"bufio"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"
)

// askLine sends line to s as a `smolcorp` would on the desk-start socket, through an in-memory pair (no socket file),
// and says its one line back.
func askLine(t *testing.T, s *deskStarter, line string) string {
	t.Helper()
	mine, its := net.Pipe()
	defer mine.Close()
	go s.answer(its)
	_ = mine.SetDeadline(time.Now().Add(10 * time.Second))
	if _, err := mine.Write([]byte(line + "\n")); err != nil {
		t.Fatalf("%q: %v", line, err)
	}
	answer, err := bufio.NewReader(mine).ReadString('\n')
	if err != nil || strings.Count(answer, "\n") != 1 {
		t.Fatalf("%q: not one line (%v)", line, err)
	}
	return strings.TrimSuffix(answer, "\n")
}

// RTGMHAND B1, for every kind: a desk's `smolcorp` names the port its key will go to, and the core hands a send, hook
// or API key over only for the port it serves itself. Another port, none, the line before ports (`<kind> <start id>`)
// and the bare kind are refused alike, with the same words as the GM's, before the kind's own checks.
func TestOnAMacEveryDesksKeyIsHandedOverOnlyForTheCoresOwnPort(t *testing.T) {
	servingNow(t, true)
	k := deskKeysDeck(t)
	s := &deskStarter{}
	s.handOverTo(k.d.answerGM, nil)
	s.handKeysTo(k.d.answerDeskKey)
	pid := 630
	was := gmLookOf
	gmLookOf = func(net.Conn) gmHandOverLook { return asker(pid, true, keyTree) }
	office := Port
	t.Cleanup(func() { gmLookOf, Port = was, office })
	for _, c := range []struct {
		kind    string
		pid     int
		startID string
		key     string
	}{
		{handKindHire, 630, k.a.startID, k.a.send},
		{handKindHook, 630, k.a.startID, k.a.hook},
		{handKindAPI, 830, k.api.startID, fakeHireKey},
	} {
		pid, Port = c.pid, office
		port, other := strconv.Itoa(office), strconv.Itoa(office+1)
		for _, line := range []struct {
			text   string
			handed bool
		}{
			{c.kind + " " + port + " " + c.startID, true},
			{c.kind + " " + port, true},
			{c.kind + " " + other + " " + c.startID, false},
			{c.kind + " " + other, false},
			{c.kind, false},
			{c.kind + " " + c.startID, false},
			{c.kind + " " + c.startID + " " + port, false},
			{c.kind + " " + port + " " + c.startID + " more", false},
		} {
			got, want := askLine(t, s, line.text), handoverNotThisPort
			if line.handed {
				want = c.key
			}
			if got != want {
				t.Errorf("%q: %q, want %q", line.text, hidden(got, k.keys()), hidden(want, k.keys()))
			}
		}
		// The port is this core's own, not the office's number: a test copy's core on another port takes its own alone.
		Port = office + 81
		if got := askLine(t, s, c.kind+" "+port+" "+c.startID); got != handoverNotThisPort {
			t.Errorf("%s, the office's port to a core on %d: %q", c.kind, Port, hidden(got, k.keys()))
		}
		if got := askLine(t, s, c.kind+" "+strconv.Itoa(Port)+" "+c.startID); got != c.key {
			t.Errorf("%s, its own port to a core on %d: %q", c.kind, Port, hidden(got, k.keys()))
		}
	}
}

// hidden is answer with every key in keys put as <key>, for a row's words.
func hidden(answer string, keys []string) string {
	for _, key := range keys {
		answer = strings.ReplaceAll(answer, key, "<key>")
	}
	return answer
}

// RTDESKKEYS O5: a start id that isn't one's shape is none this core made (a marker someone changed), so every kind
// refuses it, the GM's token as a desk's keys, before any walk; the same asker with its own start id, or none, is
// handed its key.
func TestOnAMacAMalformedStartIDIsRefusedForEveryKind(t *testing.T) {
	servingNow(t, true)
	k := deskKeysDeck(t)
	s := &deskStarter{}
	s.handOverTo(k.d.answerGM, nil)
	s.handKeysTo(k.d.answerDeskKey)
	pid := 0
	was := gmLookOf
	gmLookOf = func(net.Conn) gmHandOverLook { return asker(pid, true, keyTree) }
	t.Cleanup(func() { gmLookOf = was })
	port := strconv.Itoa(Port)
	for _, c := range []struct {
		kind             string
		pid              int
		startID          string
		key, refusedWith string
	}{
		{handKindGM, 300, k.gm.startID, k.token, gmHandOther},
		{handKindHire, 630, k.a.startID, k.a.send, deskHandOther},
		{handKindHook, 630, k.a.startID, k.a.hook, deskHandOther},
		{handKindAPI, 830, k.api.startID, fakeHireKey, deskHandOther},
	} {
		pid = c.pid
		for _, malformed := range []string{"not-a-start-id", c.startID[:31], c.startID + "0", strings.ToUpper(c.startID[:1]) + "X" + c.startID[2:]} {
			if got := askLine(t, s, c.kind+" "+port+" "+malformed); got != c.refusedWith {
				t.Errorf("%s with the start id %q: %q, want %q", c.kind, malformed, strings.ReplaceAll(got, c.key, "<its key>"), c.refusedWith)
			}
		}
		for _, fine := range []string{c.kind + " " + port + " " + c.startID, c.kind + " " + port} {
			if got := askLine(t, s, fine); got != c.key {
				t.Errorf("%q: %q, want its key", fine, got)
			}
		}
	}
}
