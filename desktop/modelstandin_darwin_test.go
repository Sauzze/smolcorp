package desktop

import (
	"strings"
	"testing"
)

// RTDESKKEYSR1 N3, the core's flags: `smolcorp core` takes no flag that asks for a stand-in model. Whatever the app
// (or a program starting the core in its place) passes, such a flag stops the core before it starts.
func TestAnOfficeCoreTakesNoStandInModelFromItsFlags(t *testing.T) {
	for _, flag := range []string{"-test-model-url", "--test-model-url", "--model-url", "--anthropic-base-url", "--anthropic-url"} {
		for _, args := range [][]string{{flag, standInModelURL}, {flag + "=" + standInModelURL}} {
			args = append(args, "--port", "7710", "--support", "/nowhere", "--bridge", "/nowhere/s")
			if _, err := parseCoreOptions(args, strings.Repeat("t", 32)); err == nil || !strings.Contains(err.Error(), "flag provided but not defined") {
				t.Errorf("the core's flags %q: %v", args, err)
			}
		}
	}
}
