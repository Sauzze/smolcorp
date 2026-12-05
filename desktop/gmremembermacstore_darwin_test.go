//go:build darwin

package desktop

import "testing"

// On a Mac the store is the app's item only while rememberLive is on, and only under the app: on as it ships; off,
// and without the app, there is none, so nothing is kept or read and Remember is refused as on a computer with no
// store.
func TestOnAMacTheRememberStoreIsTheAppsItemOnlyOnceOn(t *testing.T) {
	if !rememberLive {
		t.Fatal("rememberLive is off as this version ships")
	}
	mac := &macStandIn{}
	rememberLive = false
	_, none := rememberStoreOf(mac).(noRememberStore)
	rememberLive = true
	if !none {
		t.Error("off: a store all the same")
	}
	if _, none := rememberStoreOf(nil).(noRememberStore); !none {
		t.Error("on, without the app: a store all the same")
	}
	if _, sealed := rememberStoreOf(mac).(sealedRememberStore); !sealed {
		t.Error("on, under the app: not the app's sealed item")
	}
}
