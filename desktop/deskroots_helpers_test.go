package desktop

import (
	"slices"
	"testing"
)

// The rows' view of a desk's keys in its start (deskroots.go): off a Mac each key is in the desk's environment; on a
// Mac only its marker is, holding the start's id, and the start keeps the key for the desk's asks.

// testStartID is a start id a row gives a start (hireStart.StartID), so its markers are known.
const testStartID = "0123456789abcdef0123456789abcdef"

// fakeDeskKey is a fake key of kind for desk id.
func fakeDeskKey(kind, id string) string { return "fake-" + kind + "-key-" + id + "-0123456789abcdef" }

// keyMarker is the marker a Mac start sets in place of key variable name.
func keyMarker(name string) string {
	if name == hireKeyEnvironment {
		return hireStartEnvironment
	}
	return hookStartEnvironment
}

// startKeyLine is the line a desk's started environment holds for key variable name, given key: off a Mac the key,
// on a Mac its marker with startID.
func startKeyLine(name, key, startID string) string {
	if !gmHandOverHere {
		return name + "=" + key
	}
	return keyMarker(name) + "=" + startID
}

// handedKey is the key a start's plan gives for variable name: off a Mac its change; on a Mac the key the start keeps
// for the desk's asks, while no change holds the variable and its marker holds the start's id.
func handedKey(t *testing.T, plan deskPlan, name string) string {
	t.Helper()
	at := func(variable string) int {
		return slices.IndexFunc(plan.Changes, func(c envChange) bool { return c.Name == variable && !c.Unset })
	}
	if !gmHandOverHere {
		if i := at(name); i >= 0 {
			return plan.Changes[i].Value
		}
		return ""
	}
	if at(name) >= 0 {
		t.Errorf("on a Mac a start's environment holds %s", name)
	}
	key := plan.HookKey
	if name == hireKeyEnvironment {
		key = plan.SendKey
	}
	if i := at(keyMarker(name)); key != "" && (i < 0 || plan.Changes[i].Value != plan.StartID || !gmStartIDShaped(plan.StartID)) {
		t.Errorf("on a Mac a start with %s has no marker of its start id: %+v", name, plan.Changes)
	}
	return key
}
