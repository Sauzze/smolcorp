//go:build smolcorp_testcopy

package desktop

import (
	"errors"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// A test copy built for the Studio (go build -tags smolcorp_testcopy, never an office's build): its desks on the API
// key send their key to the stand-in model its folder names, on this computer alone, in place of Anthropic's, so a
// check of the API-key path never sends even a fake key to a real host (RTDESKKEYSR1 N3). Only a test copy's core
// (testCopyPort, a port of its own) reads it; on the office's port, or another real Smolcorp's, this build pins
// Anthropic's, as every other does.

// testCopyModelStandIn is whether this build can point a test copy's desks at a stand-in model.
const testCopyModelStandIn = true

// testModelURLFile, in a test copy's own folder, is its stand-in model's address: http://127.0.0.1:<port> or
// http://[::1]:<port>, on one line.
const testModelURLFile = "test-model-url"

// testModelURLRefusal is why a test copy built for the stand-in model hires no desk on the API key: its folder names
// no stand-in on this computer, and Anthropic's own API isn't where its fake key goes either.
const testModelURLRefusal = "This test copy was built for a stand-in model (smolcorp_testcopy), and its folder's test-model-url " +
	"doesn't name one on this computer (http://127.0.0.1:<port> or http://[::1]:<port>), so it hires no desk on the API key."

// apiKeyBaseURL is where a desk on the API key sends its key, given the core's support folder: on the office's port, or
// any of the real Smolcorps' (realSmolcorpPorts, which no test copy takes), Anthropic's; in a test copy, the stand-in
// its folder names, or the hire is refused.
func apiKeyBaseURL(support string) (string, error) {
	if testCopyPort() == 0 || slices.Contains(realSmolcorpPorts, Port) {
		return anthropicBaseURL, nil
	}
	data, err := os.ReadFile(filepath.Join(support, testModelURLFile))
	if err != nil {
		return "", &hireRefusal{Status: 409, Message: testModelURLRefusal}
	}
	standIn, err := loopbackModelURL(strings.TrimSpace(string(data)))
	if err != nil {
		return "", &hireRefusal{Status: 409, Message: testModelURLRefusal}
	}
	return standIn, nil
}

// loopbackModelURL is text as a stand-in model's address on this computer: http, a loopback address as numbers (never
// a name, which something could make point elsewhere) and a port from 1 to 65535, and nothing else.
func loopbackModelURL(text string) (string, error) {
	address, err := url.Parse(text)
	if err != nil || address.Scheme != "http" || address.User != nil || address.Opaque != "" || address.RawQuery != "" ||
		address.Fragment != "" || address.ForceQuery || address.Path != "" && address.Path != "/" {
		return "", errors.New("not a stand-in's address")
	}
	host, port, err := net.SplitHostPort(address.Host)
	if ip := net.ParseIP(host); err != nil || ip == nil || !ip.IsLoopback() {
		return "", errors.New("not on this computer")
	}
	if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
		return "", errors.New("no port a stand-in can listen on")
	}
	return "http://" + net.JoinHostPort(host, port), nil
}
