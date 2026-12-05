import Foundation
import Security

/// What reading the kept token found: the text kept (checked later), no item at all,
/// or an item that couldn't be read (a locked Keychain, an app signed another way).
/// Only `none` means there is no GM yet: a read that failed never makes a new token.
enum GMTokenRead: Equatable {
    case token(String)
    case none
    case failed
}

/// Where the GM's token is kept between runs of the app.
protocol GMTokenStore {
    func read() -> GMTokenRead
    func write(_ token: String) -> Bool
    func remove()
}

/// What the core keeps of the GM's token in the Mac's Keychain, under the app's own item: since 1.26 only its
/// verifier ("v1:" and its SHA-256, then the core's seal of it under the record key), never the token (SANDBOX-PLAN
/// §3.1, desktop/gmtokenstore.go). The item is sealed by this app too (`ItemSeal`): one another program added is
/// never read. A test copy has an item of its own, never the real one's.
struct GMKeychain: GMTokenStore {
    static let service = SummaryKey.testMode ? "smolcorp-gm-test" : "smolcorp-gm"
    static let account = "gm-token"

    private var match: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: GMKeychain.service, kSecAttrAccount as String: GMKeychain.account]
    }

    func read() -> GMTokenRead {
        var query = match
        query[kSecReturnData as String] = true
        query[kSecMatchLimit as String] = kSecMatchLimitOne
        var found: CFTypeRef?
        let status = Keychain.copyMatching(query, &found)
        return GMKeychain.result(status: status, data: found as? Data)
    }

    /// Only "not found" is no item. Any other failure is an item there that this run can't read;
    /// an item that reads but isn't text is no token, and is replaced like one.
    static func result(status: OSStatus, data: Data?) -> GMTokenRead {
        switch status {
        case errSecSuccess: return .token(data.flatMap { String(data: $0, encoding: .utf8) } ?? "")
        case errSecItemNotFound: return .none
        default: return .failed
        }
    }

    func write(_ token: String) -> Bool {
        Keychain.delete(match)
        var item = match
        item[kSecAttrLabel as String] = "Smolcorp General Manager token"
        item[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
        item[kSecValueData as String] = Data(token.utf8)
        return Keychain.add(item) == errSecSuccess
    }

    func remove() { Keychain.delete(match) }
}

/// The General Manager the core remembers (desktop/gmremember.go, DSGMREMEMBER §5): a grant, never a token, sealed by
/// the core under the record key, in this app's own Keychain item (smolcorp-gm, remembered-gm), in the login keychain
/// opened by its path, added sealed and read back, and read only while its dates and its seal show this app added it
/// as it is (`Keychain`, `ItemSeal`); after the first unlock, on this Mac alone. Only this app reads or writes it, for
/// the core over the bridge's `remembered-gm`: the `smolcorp` program never asks the Keychain. Nothing here ever
/// prompts (`kSecUseAuthenticationUIFail`): a locked keychain is a failed read, and the core then lets no login in
/// without a click. A test copy and the test suite keep it in a file of their own (`TestCopySecrets`).
struct RememberedGM {
    static let service = GMKeychain.service
    static let account = "remembered-gm"

    var look: () -> GMTokenRead
    var write: (String) -> Bool
    /// Whether none is left: one that wasn't there is removed already (RTRMBCORER1 O7).
    var remove: () -> Bool

    /// The bridge's `remembered-gm`: a failed read is said as failed, never none, and a remove that failed as a no.
    var secret: HostBridge.Secret {
        HostBridge.Secret(read: {
            if case .token(let value) = look(), !value.isEmpty { return value }
            return nil
        }, write: write, delete: { _ = remove() }, look: look, removed: remove)
    }

    /// The login keychain's item, or the item in `keychain`, a test's own throwaway file (`open` then stands for the gate).
    static func keychain(_ keychain: SecKeychain? = nil, open: Bool? = nil) -> RememberedGM {
        let match: [String: Any] = [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: service,
                                    kSecAttrAccount as String: account]
        // Asked of the Keychain with no prompt, ever: what it can't answer without one is a no.
        var asked = match
        asked[kSecUseAuthenticationUI as String] = kSecUseAuthenticationUIFail
        return RememberedGM(
            look: {
                var query = asked
                query[kSecReturnData as String] = true
                query[kSecMatchLimit as String] = kSecMatchLimitOne
                var found: CFTypeRef?
                let status = Keychain.copyMatching(query, &found, in: keychain, open: open)
                return GMKeychain.result(status: status, data: found as? Data)
            },
            write: { value in
                // The app only ever adds its items, never changes one: an item changed since has dates that differ.
                Keychain.delete(asked, in: keychain, open: open)
                var item = match
                item[kSecAttrLabel as String] = "Smolcorp remembered General Manager"
                item[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
                item[kSecValueData as String] = Data(value.utf8)
                return Keychain.add(item, in: keychain, open: open) == errSecSuccess
            },
            remove: { [errSecSuccess, errSecItemNotFound].contains(Keychain.delete(asked, in: keychain, open: open)) })
    }

    /// In a file of a test copy's own: see `TestCopySecrets`. No file is none; one there that can't be read isn't.
    static func file(_ file: URL) -> RememberedGM {
        let store = GMTokenFile(file: file)
        return RememberedGM(look: { store.read() }, write: { store.write($0) }, remove: {
            store.remove()
            return !FileManager.default.fileExists(atPath: file.path)
        })
    }

    /// The Keychain, or in a test copy a file in its own support folder (the Keychain is never asked there).
    static func defaultStore(testCopy: Bool = TestCopy.isOn, support: URL? = TestCopy.support, underTest: Bool = Paths.underTest,
                             keychain: () -> RememberedGM = { RememberedGM.keychain() }) -> RememberedGM {
        if testCopy, let support { return .file(support.appendingPathComponent(TestCopySecrets.rememberedGMName)) }
        // The test suite never reads or replaces the owner's own item.
        if underTest { return .file(Paths.testSupport.appendingPathComponent(TestCopySecrets.rememberedGMName)) }
        return keychain()
    }
}

/// Where the General Manager's token's verifier is kept on this Mac. The Go core makes the
/// token, gives it to the GM alone, and checks who sends it against the verifier; this app only holds the
/// Keychain item for that verifier (the bridge's "gm-token" secret), and reads it only if no other program
/// overwrote it (`Keychain`).
enum GMIdentity {
    /// Where the token is kept: the Keychain, or in a test copy a file in its own support
    /// folder (the Keychain is never asked there: see `TestCopySecrets`).
    static func defaultStore(testCopy: Bool = TestCopy.isOn, support: URL? = TestCopy.support, underTest: Bool = Paths.underTest,
                             keychain: () -> GMTokenStore = { GMKeychain() }) -> GMTokenStore {
        if testCopy, let support { return GMTokenFile(file: support.appendingPathComponent(TestCopySecrets.gmTokenName)) }
        // The test suite never reads or replaces the owner's own item.
        if underTest { return GMTokenFile(file: Paths.testSupport.appendingPathComponent(TestCopySecrets.gmTokenName)) }
        return keychain()
    }
}
