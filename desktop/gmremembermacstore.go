package desktop

import (
	"crypto/hmac"
	"encoding/base64"
	"encoding/json"
	"errors"

	"github.com/zalando/go-keyring"
)

// "Remember this General Manager" on a Mac (RMB-MAC-STORE, design DSGMREMEMBER §3.5 and §5): the grant is the Mac
// app's own Keychain item (smolcorp-gm, remembered-gm, RememberedGM in GMIdentity.swift), which the app alone reads and
// writes, for the core over the bridge's remembered-gm: the smolcorp program never asks the Keychain. The app reads it
// only as it added it (its ItemSeal) and never with a prompt. The core seals its value too, under the record key
// (recordMAC), over the grant and the random nonce in it, so a value the app didn't take from this core never counts;
// and a grant counts only at the generation config.json's sealed part holds, which each forget moves on
// (rememberBook.advance), so a forgotten grant put back never counts either. The rules are here, on every computer, so
// the rows run everywhere; gmremembermacstore_darwin.go turns the store on (rememberLive).

// rememberItem is the grant among the Mac app's own items (bridgeSecrets), and rememberSealName its name under the
// record key's seal.
const (
	rememberItem     = "remembered-gm"
	rememberSealName = "gm-remembered"
)

// rememberSealed is the item's value: the grant as JSON, and its seal.
type rememberSealed struct {
	Grant json.RawMessage `json:"grant"`
	MAC   string          `json:"mac"`
}

// errRememberSeal: what the item holds isn't a grant sealed under this run's record key, with its nonce, or there is
// no record key to seal one with. It's unreadable then: it counts for nothing and isn't written over.
var errRememberSeal = errors.New("the remembered General Manager isn't sealed by Smolcorp")

// errRememberLocked: the app has the item, but the Keychain wouldn't read it without asking (locked, say).
var errRememberLocked = errors.New("the Keychain couldn't read the remembered General Manager without asking")

// macRememberStore is the grant in the Mac app's item, through keyringRememberStore: each call bounded (O5), one at a
// time, and none there read as none, removed as done (O7).
type macRememberStore struct{ *keyringRememberStore }

// seals: a grant here carries a seal no other program can make, so config.json's generation counts too.
func (macRememberStore) seals() {}

// sealedRememberStore is a store that seals what it keeps (the Mac's).
type sealedRememberStore interface {
	rememberStore
	seals()
}

func newMacRememberStore(h hostBridge) macRememberStore {
	return macRememberStore{newKeyringRememberStore(
		func() (string, error) {
			answer, err := ask(h, bridgeRequest{Action: "secret-read", Item: rememberItem})
			switch {
			case err != nil:
				return "", err
			case answer.Failed:
				return "", errRememberLocked
			case !answer.Found:
				return "", keyring.ErrNotFound // the store's none
			}
			return openRemembered(answer.Value)
		},
		func(grant string) error {
			value, err := sealRemembered(grant)
			if err != nil {
				return err
			}
			return hostWriteSecret(h, rememberItem, value)
		},
		func() error { return hostWriteSecret(h, rememberItem, "") })}
}

// sealRemembered is the item's value for grant, sealed under the record key: never one without a key or a nonce.
func sealRemembered(grant string) (string, error) {
	key := recordKey()
	if key == nil || !rememberNonced([]byte(grant)) {
		return "", errRememberSeal
	}
	value, err := json.Marshal(rememberSealed{Grant: json.RawMessage(grant), MAC: recordMAC(key, rememberSealName, "", []byte(grant))})
	return string(value), err
}

// openRemembered is the grant value holds, as JSON, only if its seal fits under the record key of the moment and it
// carries its nonce: a value with the grant's shape and anything less is errRememberSeal.
func openRemembered(value string) (string, error) {
	var sealed rememberSealed
	key := recordKey()
	if key == nil || json.Unmarshal([]byte(value), &sealed) != nil || len(sealed.Grant) == 0 ||
		!hmac.Equal([]byte(sealed.MAC), []byte(recordMAC(key, rememberSealName, "", sealed.Grant))) || !rememberNonced(sealed.Grant) {
		return "", errRememberSeal
	}
	return string(sealed.Grant), nil
}

// rememberNonced is whether grant holds its nonce: 32 random bytes (randomKey's form).
func rememberNonced(grant []byte) bool {
	var g rememberGrant
	if json.Unmarshal(grant, &g) != nil {
		return false
	}
	nonce, err := base64.RawURLEncoding.DecodeString(g.Nonce)
	return err == nil && len(nonce) == 32
}
