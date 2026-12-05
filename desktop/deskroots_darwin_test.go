//go:build darwin

package desktop

import (
	"os"
	"testing"
)

// K1: a desk's ticket, taken over the real socket by the process tmux started for it, records that process as the
// desk's root (its pid, its start time as the kernel says it, the start's id) with the start's keys: for a hire, the
// hired GM and a desk on the API key alike. A start refused, at the pin's check or after it, records nothing.
func TestOnAMacATakenTicketRecordsTheDesksRootAndARefusedOneNone(t *testing.T) {
	shortSupport(t)
	noLoginShell(t)
	standInDeskProgram(t, "/opt/stand-in/claude")
	standInPeer(t)
	folder := keptPath(homeDir)
	writeRegistryHires(t,
		Hire{ID: "k1hire", Name: "Ann", Role: "janitor", Folder: folder, State: "working"},
		Hire{ID: "gm0001", Name: "GM", Role: gmRole, Folder: folder, State: "working"},
		Hire{ID: "k1api", Name: "Ada", Role: "janitor", Folder: folder, State: "working", Account: apiKeyAccountName},
		Hire{ID: "k1pin", Name: "Pip", Role: "janitor", Folder: folder, State: "working"},
		Hire{ID: "k1ours", Name: "Oz", Role: "janitor", Folder: folder, State: "working"})
	t.Cleanup(func() { forgetDeskKeys("k1hire", "gm0001", "k1api", "k1pin", "k1ours") })
	me := os.Getpid()
	since, read := deskProcStarted(me)
	if !read || since <= 0 {
		t.Fatalf("this process's start time: %d %v", since, read)
	}
	planFor := func(id string, send bool) deskPlan {
		plan := deskPlan{Agent: "claude", Words: []string{"--", "go"}, StartID: newGMStartID(), HookKey: fakeDeskKey("hook", id)}
		if send {
			plan.SendKey = fakeDeskKey("send", id)
		}
		plan.Changes = []envChange{{Name: hookStartEnvironment, Value: plan.StartID}}
		return plan
	}
	take := func(id string, plan deskPlan, pane int) deskLaunch {
		t.Helper()
		command, err := deskStarts.issue(standInHelper, id, paneTmux(&pane), plan, nil)
		if err != nil || len(command) != 5 {
			t.Fatalf("issue %s: %q %v", id, command, err)
		}
		deskStarts.pin(id, pane)
		launch, err := takeDeskStart(command[2:])
		if err != nil {
			t.Fatalf("take %s: %v", id, err)
		}
		return launch
	}
	kept := func(id string) (deskRoot, deskKeySet, bool) {
		root, rooted := readRegistry(registryPath(), false).roots[id]
		deskKeys.Lock()
		set, has := deskKeys.of[id]
		deskKeys.Unlock()
		return root, set, rooted || has
	}

	for _, c := range []struct {
		id   string
		send bool
	}{{"k1hire", true}, {"gm0001", false}, {"k1api", true}} {
		plan := planFor(c.id, c.send)
		if c.id == "gm0001" {
			plan.GMStart = plan.StartID // the hired GM's start: its GM root is the GM's rows' (gmhandover_test.go)
		}
		plan.APIKeyHelper = c.id == "k1api" // its sealed settings name its apiKeyHelper
		if launch := take(c.id, plan, me); launch.Error != "" {
			t.Fatalf("%s's start: %s", c.id, launch.Error)
		}
		root, set, _ := kept(c.id)
		if want := (deskRoot{PID: me, Started: since, StartID: plan.StartID, APIKey: plan.APIKeyHelper}); root != want {
			t.Errorf("%s's root is %+v, want %+v", c.id, root, want)
		}
		if set != (deskKeySet{startID: plan.StartID, send: plan.SendKey, hook: plan.HookKey}) {
			t.Errorf("%s's start's keys aren't kept for its asks", c.id)
		}
	}

	// Taken by another process than the pane's (the pin's check): refused, nothing recorded.
	if launch := take("k1pin", planFor("k1pin", true), me+1); launch.Error != deskTicketNotTheWindow {
		t.Errorf("another pid's try: %+v", launch)
	}
	if root, _, any := kept("k1pin"); any {
		t.Errorf("a try by another pid recorded %+v", root)
	}
	deskStarts.forget("k1pin")
	// The pane's own process, but not running Smolcorp's own program: refused after the pin's check, nothing recorded.
	deskPeerRuns = func(int, string) bool { return false }
	if launch := take("k1ours", planFor("k1ours", true), me); launch.Error != deskTicketNotOurs {
		t.Errorf("not Smolcorp's program: %+v", launch)
	}
	if root, _, any := kept("k1ours"); any {
		t.Errorf("a start refused after the pin's check recorded %+v", root)
	}
	// A desk the registry doesn't list starts, with no root (nothing it asks is answered).
	standInPeer(t)
	if launch := take("k1none", planFor("k1none", true), me); launch.Error != "" {
		t.Errorf("an unlisted desk's start: %s", launch.Error)
	}
	if root, _, any := kept("k1none"); any {
		t.Errorf("an unlisted desk recorded %+v", root)
	}
}

// RTDESKKEYS N1 (M11): a start whose root can't be kept (its process's start time unread, or the root not recorded)
// doesn't go ahead: nothing it asked for would be answered, so its ticket is refused in words, and nothing is kept.
func TestOnAMacAStartWhoseRootCantBeKeptIsRefused(t *testing.T) {
	shortSupport(t)
	noLoginShell(t)
	standInDeskProgram(t, "/opt/stand-in/claude")
	standInPeer(t)
	folder := keptPath(homeDir)
	writeRegistryHires(t,
		Hire{ID: "m11time", Name: "Ann", Role: "janitor", Folder: folder, State: "working"},
		Hire{ID: "m11root", Name: "Bea", Role: "janitor", Folder: folder, State: "working"})
	t.Cleanup(func() { forgetDeskKeys("m11time", "m11root") })
	me := os.Getpid()
	take := func(id string, plan deskPlan) deskLaunch {
		t.Helper()
		pane := me
		command, err := deskStarts.issue(standInHelper, id, paneTmux(&pane), plan, nil)
		if err != nil || len(command) != 5 {
			t.Fatalf("issue %s: %q %v", id, command, err)
		}
		deskStarts.pin(id, pane)
		launch, err := takeDeskStart(command[2:])
		if err != nil {
			t.Fatalf("take %s: %v", id, err)
		}
		return launch
	}
	plan := func(startID string) deskPlan {
		return deskPlan{Agent: "claude", Words: []string{"--", "go"}, StartID: startID, HookKey: fakeDeskKey("hook", "m11"),
			Changes: []envChange{{Name: hookStartEnvironment, Value: startID}}}
	}
	nothingKept := func(id string) bool {
		_, rooted := readRegistry(registryPath(), false).roots[id]
		deskKeys.Lock()
		_, has := deskKeys.of[id]
		deskKeys.Unlock()
		return !rooted && !has
	}
	// Its process's start time can't be read.
	read := deskProcStarted
	swap(t, &deskProcStarted, func(int) (int64, bool) { return 0, false })
	launch := take("m11time", plan(newGMStartID()))
	deskProcStarted = read
	if launch.Error != deskNotRooted || !nothingKept("m11time") {
		t.Errorf("a start whose process's start time wasn't read: %q, nothing kept %v", launch.Error, nothingKept("m11time"))
	}
	deskStarts.forget("m11time")
	// The root isn't recorded (rootDesk refuses a start id that isn't one).
	if launch := take("m11root", plan("not-a-start-id")); launch.Error != deskNotRooted || !nothingKept("m11root") {
		t.Errorf("a start whose root wasn't recorded: %q, nothing kept %v", launch.Error, nothingKept("m11root"))
	}
	deskStarts.forget("m11root")
}
