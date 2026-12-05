//go:build !smolcorp_testcopy

package desktop

// Where a desk on the API key sends its key (hiresettings.go's pin): in this build, Anthropic's own API, always. A
// test copy's stand-in model is in another build alone, one the Studio makes for its test copy with the
// smolcorp_testcopy tag (modelstandin_testcopy.go), which no office is ever built with. So this build reads no
// environment, file, setting or flag for it: nothing a program of the owner's can set points the owner's key at a
// listener of its own (RTDESKKEYSR1 N3).

// testCopyModelStandIn is whether this build can point a test copy's desks at a stand-in model: never here.
const testCopyModelStandIn = false

// apiKeyBaseURL is where a desk on the API key sends its key, given the core's support folder: Anthropic's.
func apiKeyBaseURL(string) (string, error) { return anthropicBaseURL, nil }
