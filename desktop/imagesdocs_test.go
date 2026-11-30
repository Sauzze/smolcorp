package desktop

import (
	"strings"
	"testing"
)

// IMG6: with images on (1.26.2), what the owner reads of them says what the core does: the release notes, the office's
// and the phone's docs, the manager's start line, Setup's sandbox-off line and the phone's own note. Each class the
// core refuses (phototakers.go) is in the notes' « Not yet », the floor is imageFloor's own, and no line promises when
// a desk lets go of an image it keeps.
func TestTheDocsSayWhereImagesGo(t *testing.T) {
	notes := repoText(t, "RELEASE-NOTES.md")
	this := notes[:strings.Index(notes, "# Smolcorp 1.26.1")]
	mustSay(t, "1.26.2's release notes", this,
		"## Images in the office (Mac)", "up to 4 at once", "Smolcorp deletes its own copy once the desk has the image",
		"Claude Code desks Smolcorp starts in their sandbox", "`smolcorp run claude`", "`smolcorp gm login -- smolcorp run claude`",
		"from a paired phone over Tailscale", "never over the Wi-Fi", "for a hire: **Restart in the sandbox** in Setup, which ends its conversation",
		"for a hired General Manager: fire it, and hire it again", "for a plain hire: close its window, and hire it again", "until you fire or restart it",
		"**Not yet:** Codex, Gemini CLI and OpenCode", "desks with the sandbox off", "sessions you start without `smolcorp run`",
		"on a Claude account other than your main one", "older than "+imageFloor, "`--settings`", "`CLAUDE_CODE_TMPDIR`",
		"the office in a browser", "Smolcorp on Linux and Windows")
	office := repoText(t, "docs", "office.md")
	mustSay(t, "docs/office.md", office,
		"## Images (Mac)", "up to 4 for one message", "at most 2,000 pixels a side and 8 MB", "Not yet:",
		"older than "+imageFloor, "a restart ends its conversation", "take their chips out and drop the images in again",
		"Smolcorp deletes its own copy once the desk has the image", "until you fire or restart it",
		"[Photos from the phone](phone.md#photos-from-the-phone-mac-over-tailscale)")
	mustSay(t, "docs/phone.md", repoText(t, "docs", "phone.md"),
		"## Photos from the phone (Mac, over Tailscale)", "**Type only** is greyed while there are any",
		"[Images](office.md#images-mac)")
	mustSay(t, "docs/manager/README.md", repoText(t, "docs", "manager", "README.md"),
		"it also takes images from the office and your phone; started with plain `smolcorp gm login`, it takes words only")
	mustSay(t, "Setup's sandbox-off line", readWeb(t, "setup.html"),
		"can read Smolcorp's keys. They take no images from the office or your phone.",
		"with a new Claude folder of its own")
	mustSay(t, "the phone's note", readWeb(t, "deck.html"),
		"id: 'photo-note'", "sessions.some((x) => x.photo && x.photo.ok)", "over Tailscale only, to a Claude Code desk that takes them")
	// Nothing promises when a desk lets go of what it keeps: only Smolcorp's own copy has a time.
	for name, text := range map[string]string{"1.26.2's release notes": this, "docs/office.md": office} {
		mustNotSay(t, name, text, "the desk deletes", "deleted after", "for 30 days", "kept for")
	}
	// The card's words where it sends a desk to Setup's Restart say what a restart ends (RT126IMG2C O5).
	if !strings.HasSuffix(photoRestartInSetup, " A restart ends its conversation.") {
		t.Errorf("the restart words: %q", photoRestartInSetup)
	}
}

// RT126IMGPOLISH O2: a /dictate refusal whose text can't be read still answers the photos' send, so its chips and
// Send aren't held: the read is caught.
func TestTheDictateRefusalsTextIsCaught(t *testing.T) {
	mustSay(t, "deck.html's dictate", phoneBoxOf(t), "const said = (await res.text().catch(() => '')) || `failed (${res.status})`;")
}
