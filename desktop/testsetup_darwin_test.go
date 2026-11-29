package desktop

import "testing"

// The app's setup-link op, as a test copy asks it once it is ready (GoShell's ready, TestCopy.leaveSetupLink): under
// SMOLCORP_TEST_SETUP the first link is the copy's own, and its session stands for the window; a later one, or one
// on a page (pair, viewer…), is a browser's.
func TestTheAppsFirstSetupLinkIsTheTestCopysOwn(t *testing.T) {
	onMarkedPort(t, 7799)
	testSetupFlag(t, true)
	d := newTestDeck(t)
	hostedByTheMacApp(d)
	session := func(line string) string {
		t.Helper()
		answer := answerShell(d, []byte(line))
		opened, w := handOverToken(t, d, linkToken(t, answer.Link))
		if opened == "" {
			t.Fatalf("%s: %d %s", line, w.Code, w.Body)
		}
		return opened
	}
	paired := session(`{"id":1,"op":"setup-link","then":"pair"}`)
	first := session(`{"id":2,"op":"setup-link"}`)
	later := session(`{"id":3,"op":"setup-link"}`)
	for _, c := range []struct {
		name, session string
		want          bool
	}{{"the pair link", paired, false}, {"the first link", first, true}, {"a later link", later, false}} {
		if got := d.isWindowPage(sessionRequest("POST", "/setup/office", c.session)); got != c.want {
			t.Errorf("%s's session is the window: %v, want %v", c.name, got, c.want)
		}
	}
}
