//go:build !windows

package desktop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// RTDESKKEYSR1 N3: an office's core pins a desk on the API key to Anthropic's own API, whatever a program of the
// owner's asks: nothing in the environment, config.json, the registry, Claude Code's settings, the core's flags or
// the support folder points the owner's key at a stand-in model. Only a test copy built for the Studio, with the
// smolcorp_testcopy tag, can (modelstandin_testcopy_test.go); in a build without it, a test copy's port can't either.

// standInModelURL is a stand-in model on this computer, as a program of the owner's would ask for one.
const standInModelURL = "http://127.0.0.1:7781"

// pinnedModelURL is where a desk on the API key's sealed settings send its key, as this core writes them now.
func pinnedModelURL(t *testing.T, r *engineRig) any {
	t.Helper()
	settings, err := hireSettingsObject(hireSettingsOptions{HireID: "n3api", CLI: r.o.CLI, Support: supportDir, Run: r.o.Guard,
		IsExec: r.o.IsExec, APIKeyHelper: true})
	if err != nil {
		t.Fatalf("a desk on the API key's settings: %v", err)
	}
	env, _ := settings["env"].(map[string]any)
	return env["ANTHROPIC_BASE_URL"]
}

// pinsAnthropicWhatever fails unless a desk on the API key is pinned to Anthropic's own API, on the office's port and,
// in a build without the stand-in, on a test copy's too, with what asks for a stand-in.
func pinsAnthropicWhatever(t *testing.T, r *engineRig, what string) {
	t.Helper()
	ports := []int{7710}
	if !testCopyModelStandIn {
		ports = append(ports, 7790)
	}
	saved := Port
	t.Cleanup(func() { Port = saved })
	for _, port := range ports {
		Port = port
		if got := pinnedModelURL(t, r); got != "https://api.anthropic.com" {
			t.Errorf("with %s, on port %d (a test copy's: %v): the key goes to %v", what, port, testCopyPort() != 0, got)
		}
	}
}

// standInFields are the names a file of the core's could ask for a stand-in by.
var standInFields = []string{"testModelURL", "modelURL", "anthropicBaseURL", "ANTHROPIC_BASE_URL", "test-model-url"}

// withStandInFields adds every one of standInFields, asking for the stand-in, to the JSON object at path (made if
// there is none).
func withStandInFields(t *testing.T, path string) {
	t.Helper()
	object := map[string]any{}
	if data, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(data, &object); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
	}
	for _, name := range standInFields {
		object[name] = standInModelURL
	}
	object["env"] = map[string]any{"ANTHROPIC_BASE_URL": standInModelURL}
	writeFile(t, path, string(must(json.Marshal(object))))
}

func TestAnOfficeCoreTakesNoStandInModelFromTheEnvironment(t *testing.T) {
	r := newEngineRig(t)
	for _, name := range []string{"SMOLCORP_TEST_MODEL_URL", "SMOLCORP_TEST_ANTHROPIC_URL", "ANTHROPIC_BASE_URL", "ANTHROPIC_API_URL",
		"SMOLCORP_ANTHROPIC_BASE_URL"} {
		t.Setenv(name, standInModelURL)
	}
	pinsAnthropicWhatever(t, r, "the environment asking")
}

func TestAnOfficeCoreTakesNoStandInModelFromConfigJSON(t *testing.T) {
	r := newEngineRig(t)
	withStandInFields(t, filepath.Join(supportDir, "config.json"))
	pinsAnthropicWhatever(t, r, "config.json asking")
}

func TestAnOfficeCoreTakesNoStandInModelFromTheRegistry(t *testing.T) {
	r := newEngineRig(t)
	if err := updateRegistry(func(f *registryFile) {
		if f.rest == nil {
			f.rest = map[string]json.RawMessage{}
		}
		for _, name := range standInFields {
			f.rest[name] = must(json.Marshal(standInModelURL))
		}
	}); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(registryPath()); err != nil || !strings.Contains(string(data), standInModelURL) {
		t.Fatalf("the registry doesn't ask: %v", err)
	}
	pinsAnthropicWhatever(t, r, "the registry asking")
}

func TestAnOfficeCoreTakesNoStandInModelFromClaudeCodesSettings(t *testing.T) {
	r := newEngineRig(t)
	if !strings.HasPrefix(homeDir, os.TempDir()) {
		t.Fatalf("the rows' home isn't a temp folder: %s", homeDir)
	}
	for _, path := range []string{filepath.Join(homeDir, ".claude", "settings.json"), filepath.Join(homeDir, ".claude", "settings.local.json"),
		filepath.Join(r.repo, ".claude", "settings.json"), filepath.Join(r.repo, ".claude", "settings.local.json")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		withStandInFields(t, path)
	}
	pinsAnthropicWhatever(t, r, "Claude Code's settings asking")
}

func TestAnOfficeCoreTakesNoStandInModelFromTheSupportFolder(t *testing.T) {
	r := newEngineRig(t)
	for _, name := range []string{"test-model-url", "model-url", "anthropic-base-url", "ANTHROPIC_BASE_URL"} {
		writeFile(t, filepath.Join(supportDir, name), standInModelURL+"\n")
	}
	pinsAnthropicWhatever(t, r, "the support folder asking")
}
