package desktop

import "testing"

// Off a Mac a login's Allow answers its key, and no process stands in for the login (gmhandover_test.go's helpers are
// for a Mac, and Linux's rows run them as no-ops too).

func loginOnAMac(*testing.T, *gmRoot) {}

func loginsToken(_ *testing.T, _ *Deck, said map[string]any) string {
	key, _ := said["key"].(string)
	return key
}
