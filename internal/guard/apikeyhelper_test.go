package guard

import "testing"

// L9 (DSGMKEYSENV Q3): `smolcorp api-key-helper` prints a desk's API key, for Claude Code: run from a command, by a hire
// or the GM, however it is spelled or wrapped, it is refused, so the key never lands in a transcript by accident.
func TestTheAPIKeyHelperIsNeverRunFromACommand(t *testing.T) {
	for _, line := range []string{
		"smolcorp api-key-helper",
		"/Applications/Smolcorp.app/Contents/Resources/bin/smolcorp api-key-helper",
		`"$SMOLCORP_CLI" api-key-helper`,
		"sh -c 'smolcorp api-key-helper'",
		"smolcorp api-key-helper | pbcopy",
		"smolcorp API-Key-Helper",
		"smolcorp api-key-h''elper",
	} {
		for name, groups := range map[string][]Group{"a hire": DefaultGroups(), "the GM": ForGM(DefaultGroups()), "no groups": nil} {
			if Check(line, groups) == nil {
				t.Errorf("%s: let through: %s", name, line)
			}
		}
	}
}
