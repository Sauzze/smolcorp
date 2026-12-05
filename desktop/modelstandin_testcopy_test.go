//go:build smolcorp_testcopy && !windows

package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// RTDESKKEYSR1 N3, in a test copy built for the Studio (go test -tags smolcorp_testcopy): its desks on the API key
// send their key to the stand-in model its folder's test-model-url names, on this computer alone; any other address,
// or none, refuses the hire in words. The office's port still pins Anthropic's (modelstandin_test.go's rows run here
// too).

// onATestCopysPort has the core serve a test copy's port for the test.
func onATestCopysPort(t *testing.T) {
	t.Helper()
	saved := Port
	t.Cleanup(func() { Port = saved })
	Port = 7790
	if testCopyPort() == 0 {
		t.Fatal("7790 isn't a test copy's port")
	}
}

func TestATestCopyBuiltForTheStudioPinsTheStandInItsFolderNames(t *testing.T) {
	r := newEngineRig(t)
	onATestCopysPort(t)
	for _, c := range []struct{ text, want string }{
		{"http://127.0.0.1:7781\n", "http://127.0.0.1:7781"},
		{"  http://127.0.0.1:7781/  ", "http://127.0.0.1:7781"},
		{"http://[::1]:7781", "http://[::1]:7781"},
		{"http://127.0.0.2:7781", "http://127.0.0.2:7781"},
	} {
		writeFile(t, filepath.Join(supportDir, testModelURLFile), c.text)
		if got := pinnedModelURL(t, r); got != c.want {
			t.Errorf("the folder names %q: the key goes to %v, want %s", c.text, got, c.want)
		}
	}
}

func TestATestCopyBuiltForTheStudioTakesOnlyAStandInOnThisComputer(t *testing.T) {
	r := newEngineRig(t)
	onATestCopysPort(t)
	refused := func(what string) {
		t.Helper()
		settings, err := hireSettingsObject(hireSettingsOptions{HireID: "n3api", CLI: r.o.CLI, Support: supportDir, Run: r.o.Guard,
			IsExec: r.o.IsExec, APIKeyHelper: true})
		var refusal *hireRefusal
		if settings != nil || !errors.As(err, &refusal) || refusal.Message != testModelURLRefusal {
			t.Errorf("%s: settings %v, %v", what, settings != nil, err)
		}
	}
	refused("no test-model-url")
	for _, text := range []string{"", "https://api.anthropic.com", "http://api.anthropic.com:80", "http://localhost:7781",
		"http://10.0.0.1:7781", "http://192.168.1.2:7781", "http://[fe80::1%25lo0]:7781", "http://127.0.0.1", "https://127.0.0.1:7781",
		"http://ada@127.0.0.1:7781", "http://127.0.0.1:7781/v1", "http://127.0.0.1:7781?to=x", "http://127.0.0.1:7781#x",
		"ftp://127.0.0.1:7781", "127.0.0.1:7781", "http://127.1:7781", "http://127.0.0.1:7781 http://10.0.0.1:7781",
		// RTDESKKEYSR2 O1: a port from 1 to 65535, or none a stand-in could listen on.
		"http://127.0.0.1:", "http://127.0.0.1:0", "http://127.0.0.1:65536", "http://[::1]:0", "http://[::1]:"} {
		writeFile(t, filepath.Join(supportDir, testModelURLFile), text)
		refused("the folder names " + text)
	}
	// A subscription desk names no stand-in and needs none: its settings are made as ever.
	if err := os.Remove(filepath.Join(supportDir, testModelURLFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := hireSettingsObject(hireSettingsOptions{HireID: "n3sub", CLI: r.o.CLI, Support: supportDir, Run: r.o.Guard,
		IsExec: r.o.IsExec}); err != nil {
		t.Errorf("a desk on its subscription, no test-model-url: %v", err)
	}
}

// RTDESKKEYSR2 O2: every real Smolcorp's port is an office's, whatever the core's office port: none of them takes the
// switch, though its folder names a stand-in. The ports are named here, not read from the list the switch reads, so a
// shorter list fails (RTDESKKEYSR3 O4).
func TestATestCopyBuiltForTheStudioPinsAnthropicsOnEveryRealSmolcorpsPort(t *testing.T) {
	r := newEngineRig(t)
	writeFile(t, filepath.Join(supportDir, testModelURLFile), standInModelURL)
	saved := Port
	t.Cleanup(func() { Port = saved })
	for _, port := range []int{7710, 7720, 7730} {
		Port = port
		if got := pinnedModelURL(t, r); got != "https://api.anthropic.com" {
			t.Errorf("on a real Smolcorp's port %d (a test copy's: %v): %v", port, testCopyPort() != 0, got)
		}
	}
}

func TestATestCopyBuiltForTheStudioPinsAnthropicsOnTheOfficesPort(t *testing.T) {
	r := newEngineRig(t)
	writeFile(t, filepath.Join(supportDir, testModelURLFile), standInModelURL)
	saved := Port
	t.Cleanup(func() { Port = saved })
	Port = 7710
	if got := pinnedModelURL(t, r); got != "https://api.anthropic.com" {
		t.Errorf("on the office's port: %v", got)
	}
}
