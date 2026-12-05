import XCTest
import Security
@testable import AgentDeck

/// RMB-MAC-STORE: the General Manager the core remembers (`RememberedGM`, desktop/gmremembermacstore.go), one item of the
/// app's in the login keychain opened by its path, through SK1's `Keychain`. Every Keychain row runs on throwaway
/// keychain files of this test's own, made with a password it knows and never put in the search list or made the
/// default, as PeerKeysTests' are. Nothing here asks the owner's login keychain or opens the gate. "Another program"
/// is this test, with SecItem's own calls on the same file.
final class RememberedGMTests: XCTestCase {
    private var folder: URL!
    private var made: [SecKeychain] = []
    private let grant = #"{"grant":{"v":1,"id":"FAKE-GRANT","nonce":"FAKE-nonce"},"mac":"00"}"#
    private let other = #"{"grant":{"v":1,"id":"FAKE-OTHER","nonce":"FAKE-nonce"},"mac":"11"}"#

    override func setUpWithError() throws {
        folder = FileManager.default.temporaryDirectory.appendingPathComponent("rmb-\(UUID().uuidString.prefix(8))", isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true, attributes: [.posixPermissions: 0o700])
    }

    override func tearDownWithError() throws {
        for keychain in made { SecKeychainDelete(keychain) }
        made = []
        try? FileManager.default.removeItem(at: folder)
    }

    /// A throwaway keychain file, unlocked with a password this test knows, never in the search list.
    private func throwaway(_ name: String) throws -> SecKeychain {
        let password = "FAKE-throwaway-keychain"
        var keychain: SecKeychain?
        let status = SecKeychainCreate(folder.appendingPathComponent("\(name).keychain-db").path, UInt32(password.utf8.count), password, false, nil, &keychain)
        let made = try XCTUnwrap(keychain, "SecKeychainCreate: \(status)")
        self.made.append(made)
        return made
    }

    private var item: [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: RememberedGM.service,
         kSecAttrAccount as String: RememberedGM.account]
    }

    /// None is none, and removing none is done (RTRMBCORER1 O7); the grant kept reads back as written; removed, it's
    /// none again, and removed again, still done.
    func testTheRememberedGMIsOneItemReadBackAndRemovedEvenWhenNone() throws {
        let store = RememberedGM.keychain(try throwaway("one"), open: true)
        XCTAssertEqual(store.look(), .none)
        XCTAssertTrue(store.remove(), "none removed is done")
        XCTAssertTrue(store.write(grant))
        XCTAssertEqual(store.look(), .token(grant))
        XCTAssertTrue(store.write(other), "a grant written over the app's own")
        XCTAssertEqual(store.look(), .token(other))
        XCTAssertTrue(store.remove())
        XCTAssertEqual(store.look(), .none)
        XCTAssertTrue(store.remove())
    }

    /// K11: an item another program adds under the app's free name carries no ItemSeal of the app's: never read, never
    /// none, so the core counts nothing and writes nothing over it until a Forget. The app's own write replaces it.
    func testAGrantAnotherProgramAddedIsNeverReadNorNone() throws {
        let keychain = try throwaway("planted")
        let store = RememberedGM.keychain(keychain, open: true)
        XCTAssertTrue(store.write(other), "the items' key made, as at a first sealed add")
        XCTAssertTrue(store.remove())
        var planted = item
        planted[kSecValueData as String] = Data(grant.utf8)
        planted[kSecUseKeychain as String] = keychain
        XCTAssertEqual(SecItemAdd(planted as CFDictionary, nil), errSecSuccess)
        XCTAssertEqual(store.look(), .failed, "the planted grant was read, or taken for none")
        XCTAssertTrue(store.remove(), "a Forget takes it out")
        XCTAssertEqual(store.look(), .none)
    }

    /// K7, K10: a value another program puts in the app's item moves its modification date: never read, never none.
    func testAGrantAnotherProgramChangedIsNeverRead() throws {
        let keychain = try throwaway("moved")
        let store = RememberedGM.keychain(keychain, open: true)
        XCTAssertTrue(store.write(grant))
        Thread.sleep(forTimeInterval: 1.2) // the dates are kept to the second
        var match = item
        match[kSecMatchSearchList as String] = [keychain]
        XCTAssertEqual(SecItemUpdate(match as CFDictionary, [kSecValueData as String: Data(other.utf8)] as CFDictionary), errSecSuccess)
        XCTAssertEqual(store.look(), .failed)
        XCTAssertTrue(store.write(grant))
        XCTAssertEqual(store.look(), .token(grant))
    }

    /// With the gate shut nothing is asked: the read is a failure (never none), the write isn't kept, and the remove
    /// says no, so the core keeps its forget pending.
    func testAShutGateIsAFailedReadAndNoRemove() throws {
        let store = RememberedGM.keychain(try throwaway("shut"), open: false)
        XCTAssertEqual(store.look(), .failed)
        XCTAssertFalse(store.write(grant))
        XCTAssertFalse(store.remove())
    }

    /// Nothing prompts: the item is read and removed with kSecUseAuthenticationUIFail, added after the first unlock on
    /// this Mac alone, and asked through `Keychain`'s sealed calls only (never a root item's).
    func testNothingPromptsAndTheItemIsThisMacsAlone() throws {
        let sources = URL(fileURLWithPath: #filePath).deletingLastPathComponent().deletingLastPathComponent()
            .deletingLastPathComponent().appendingPathComponent("Sources/AgentDeck/GMIdentity.swift")
        let text = try String(contentsOf: sources, encoding: .utf8)
        let start = try XCTUnwrap(text.range(of: "struct RememberedGM {"))
        let end = try XCTUnwrap(text.range(of: "\n}\n", range: start.upperBound..<text.endIndex))
        let body = String(text[start.lowerBound..<end.lowerBound])
        for want in ["asked[kSecUseAuthenticationUI as String] = kSecUseAuthenticationUIFail", "var query = asked", "Keychain.delete(asked,",
                     "kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly", "Keychain.add(item,"] {
            XCTAssertTrue(body.contains(want), want)
        }
        XCTAssertFalse(body.contains("root: true"))
        XCTAssertEqual(RememberedGM.service, GMKeychain.service)
        XCTAssertEqual(RememberedGM.account, "remembered-gm")
    }

    /// The suite and a test copy keep it in a file of their own: the Keychain is never asked.
    func testTheSuiteNeverAsksTheKeychainForIt() {
        let store = RememberedGM.defaultStore(testCopy: false, support: nil, underTest: true, keychain: {
            XCTFail("the Keychain was asked")
            return RememberedGM(look: { .failed }, write: { _ in false }, remove: { false })
        })
        let file = Paths.testSupport.appendingPathComponent(TestCopySecrets.rememberedGMName)
        XCTAssertEqual(store.look() == .none, !FileManager.default.fileExists(atPath: file.path))
        let copy = RememberedGM.defaultStore(testCopy: true, support: folder, underTest: false, keychain: {
            XCTFail("the Keychain was asked")
            return RememberedGM(look: { .failed }, write: { _ in false }, remove: { false })
        })
        XCTAssertEqual(copy.look(), .none)
        XCTAssertTrue(copy.write(grant))
        XCTAssertEqual(copy.look(), .token(grant))
        XCTAssertTrue(copy.remove())
        XCTAssertTrue(copy.remove(), "none removed is done")
        XCTAssertEqual(copy.look(), .none)
    }
}
