import XCTest
@testable import AgentDeck

/// The setup page's Manager panel (T311): each control is there and calls the route it is for.
final class ManagerPanelPageTests: XCTestCase {
    private func page() throws -> String {
        try String(contentsOf: URL(fileURLWithPath: #filePath).deletingLastPathComponent()
            .appendingPathComponent("../../Resources/web/setup.html"), encoding: .utf8)
    }

    /// The locked note: on a Mac it names the menu bar's item as StatusMenu has it and not `setup --open`.
    func testTheLockedNoteNamesTheMacsMenuItem() throws {
        let page = try page()
        let menu = try String(contentsOf: URL(fileURLWithPath: #filePath).deletingLastPathComponent()
            .appendingPathComponent("../../Sources/AgentDeck/GoShell.swift"), encoding: .utf8)
        XCTAssertTrue(menu.contains(#""Open Settings in Browser""#))
        XCTAssertTrue(page.contains("This page opens from Smolcorp's menu bar: choose Open Settings in Browser."))
        // Linux and Windows keep theirs.
        XCTAssertTrue(page.contains("With no tray, use the link Smolcorp prints as it starts; "))
        XCTAssertFalse(page.contains("setup --open"))
        let mac = try XCTUnwrap(page.range(of: "choose Open Settings in Browser"))
        let linux = try XCTUnwrap(page.range(of: "Open Setup… in a browser"))
        XCTAssertLessThan(mac.lowerBound, linux.lowerBound, "the Mac's words come in their own branch")
        // Which words: the app's own header decides, never the browser.
        XCTAssertTrue(page.contains("locked(res.headers.get('X-Smolcorp-App'), res.headers.get('X-Smolcorp-Session-Ended'))"))
        XCTAssertTrue(page.contains("app === 'mac'"))
        XCTAssertFalse(page.contains("navigator.userAgent"))
    }

    /// A guard group that is off shows what hires can now do, without hovering; one that is on shows nothing.
    func testAGuardGroupThatIsOffWarnsWhatHiresCanDo() throws {
        let page = try page()
        let branch = try XCTUnwrap(page.range(of: "if (!g.on) {"), "the warning is built only for a group that is off")
        let text = String(page[branch.lowerBound...].prefix(700))
        XCTAssertTrue(text.contains("guard-warning"))
        XCTAssertTrue(text.contains("Off: hires will be able to ${g.allows"))
        XCTAssertTrue(text.contains("Neither the guard nor Claude's deny rules will stop it."))
        XCTAssertTrue(text.contains("text.append(warning)"))
        XCTAssertFalse(text.contains("title=") || text.contains("setAttribute('title'"), "visible without hovering")
        // The row is rebuilt on every change, so switching back on removes the warning with it.
        XCTAssertTrue(page.contains("$('guard-groups').replaceChildren(...guard.groups.map"))
    }

    func testTheGMCanBeFiredRotatedAndAllowedByHand() throws {
        let page = try page()
        XCTAssertTrue(page.contains(#"id="gm-fire""#))
        XCTAssertTrue(page.contains("Fire the General Manager"))
        XCTAssertTrue(page.contains("fetch('/setup/gm/fire'"))
        XCTAssertTrue(page.contains(#"id="gm-rotate""#))
        XCTAssertTrue(page.contains("New GM token"))
        XCTAssertTrue(page.contains("/setup/gm/token/rotate"))
        XCTAssertTrue(page.contains("Fire the General Manager and hire it again to give it the new one."))
        XCTAssertTrue(page.contains(#"id="gm-byhand""#))
        XCTAssertTrue(page.contains("/setup/gm/by-hand?enabled="))
        XCTAssertTrue(page.contains("The token goes to that General Manager alone, and no file holds it."))
        // Refusals are said in place.
        XCTAssertTrue(page.contains(#"id="gm-problem""#))
    }

    /// FXGMFIRE: the GM's row has a Fire… like a team row's, with force and no worktree box, written once in the page so
    /// the 1.5 s refresh can't close it, untick it or wake a button waiting for its answer; and its answer, a refusal or
    /// what the fire said, is shown under that row, not with the token's.
    func testTheGMFiresWithForceFromItsRowAndItsAnswerIsSaidThere() throws {
        let page = try page()
        let row = try XCTUnwrap(page.range(of: #"<div class="field pad" id="gm-row""#))
        let rowEnd = try XCTUnwrap(page.range(of: #"<h3 class="sub">Team</h3>"#, range: row.upperBound..<page.endIndex))
        let markup = page[row.lowerBound..<rowEnd.lowerBound]
        XCTAssertTrue(markup.contains(#"<details class="menu" id="gm-fire-menu" hidden style="flex:0 1 auto;min-width:0">"#))
        XCTAssertTrue(markup.contains(#"<summary class="btn">Fire…</summary>"#))
        XCTAssertTrue(markup.contains(#"<input type="checkbox" id="gm-fire-force">"#))
        XCTAssertTrue(markup.contains(#"<button class="btn" id="gm-fire">Fire the General Manager</button>"#))
        XCTAssertTrue(markup.contains(#"<p class="note" id="gm-fire-said" hidden style="padding:0 14px 10px;border-top:0"></p>"#))
        XCTAssertEqual(markup.components(separatedBy: #"type="checkbox""#).count - 1, 1, "force only: this fire never removes a worktree")
        // Force's words, as the core does it on the GM's way of running (gmfire.go, FXGMFIRER1/R2). In tmux
        // (fireEngineHireSaid, refusalOfState): nothing is typed unless idle, a worktree's uncommitted changes don't
        // stop it, an idle GM is fired as without force, and a question or a window it can't look at still stops it.
        XCTAssertTrue(markup.contains(#"<span id="gm-force-tmux">Fire even while it's working, has something typed and not sent, or shows a screen Smolcorp doesn't recognise: its session is then ended without typing anything, and that turn and anything typed are lost."#))
        XCTAssertTrue(markup.contains("Force also gets past changes nobody committed in its worktree, or a worktree git can't check, and the worktree is kept."))
        XCTAssertTrue(markup.contains("Otherwise an idle General Manager is fired just as it would be without this."))
        XCTAssertTrue(markup.contains("A question waiting for your answer, or a window that can't be looked at, still stops the fire.</span>"))
        XCTAssertFalse(markup.contains("(/exit)"))
        // Elsewhere, by the computer: a launcher's window on Windows (fireLauncherHire), one of its own elsewhere
        // (fireOwnWindowHire), and both ways named when the page doesn't know the computer. No promise about its
        // conversation on any way.
        XCTAssertTrue(markup.contains(#"<span id="gm-force-launcher" hidden>This General Manager is in a window Smolcorp runs for it, and nothing is ever typed into it. Force gets past a turn under way or something typed and not sent, and both are lost when it's stopped. A question, or a window Smolcorp can't read or doesn't recognise, still stops the fire.</span>"#))
        // On Windows, force marks a GM whose window Smolcorp can't reach fired (fireUnreachedHire): said after a launcher's
        // words, and in words of its own for a GM in a window of its own there.
        XCTAssertTrue(markup.contains(#"<span id="gm-force-launcher-gone" hidden> If Smolcorp can't reach its window (it was closed, or hasn't connected again since Smolcorp restarted), force takes it off the team instead: it's marked fired and nothing is closed, and its token stops working unless another General Manager is still hired.</span>"#))
        XCTAssertTrue(markup.contains(#"<span id="gm-force-own-windows" hidden>This General Manager is in a window of its own, which Smolcorp can't reach on this computer. Force takes it off the team: it's marked fired and its token stops working, unless another General Manager is still hired. Nothing is looked at or closed, so close its window there yourself.</span>"#))
        XCTAssertTrue(markup.contains(#"<span id="gm-force-own" hidden>This General Manager is in a window of its own (one hired by 1.24). Force only marks it fired: nothing is looked at or closed, so close its window there yourself.</span>"#))
        XCTAssertTrue(markup.contains(#"<span id="gm-force-window" hidden>This General Manager doesn't run in tmux, so force does less here, and nothing is ever typed into its window."#))
        XCTAssertTrue(markup.contains("In a window Smolcorp runs for it (Windows), force gets past a turn under way or something typed and not sent, and both are lost when it's stopped; a question, or a window Smolcorp can't read or doesn't recognise, still stops the fire."))
        XCTAssertTrue(markup.contains("In a window of its own (one hired by 1.24), force only marks it fired: nothing is looked at or closed, so close its window there yourself.</span>"))
        // In Fire…'s words alone: the row's box also holds "Make this my hired General Manager, keeping its
        // conversation" for a GM started by hand (gmadopt.go).
        let menuEnd = try XCTUnwrap(markup.range(of: "</details>"))
        XCTAssertFalse(markup[..<menuEnd.lowerBound].contains("conversation"))
        // The refresh only shows or hides the menu and gives its button this GM: it never draws the menu again.
        let start = try XCTUnwrap(page.range(of: "function renderManagerTools"))
        let end = try XCTUnwrap(page.range(of: "const list = $('team-list');", range: start.upperBound..<page.endIndex))
        let render = page[start.lowerBound..<end.lowerBound]
        XCTAssertTrue(render.contains("$('gm-fire-menu').hidden = !gm;"))
        XCTAssertTrue(render.contains("const inTmux = !!(gm && gm.tmuxSocket), platform = state.platform;"))
        XCTAssertTrue(render.contains("$('gm-force-tmux').hidden = !inTmux;"))
        XCTAssertTrue(render.contains("const ownOnWindows = !inTmux && platform === 'windows' && !!gm && !gm.viaLauncher;"))
        XCTAssertTrue(render.contains("$('gm-force-launcher').hidden = inTmux || platform !== 'windows' || ownOnWindows;"))
        XCTAssertTrue(render.contains("$('gm-force-launcher-gone').hidden = inTmux || platform !== 'windows' || ownOnWindows;"))
        XCTAssertTrue(render.contains("$('gm-force-own-windows').hidden = !ownOnWindows;"))
        XCTAssertTrue(render.contains("$('gm-force-own').hidden = inTmux || !platform || platform === 'windows';"))
        XCTAssertTrue(render.contains("$('gm-force-window').hidden = inTmux || !!platform;"))
        // Another GM, or none, closes and unticks a menu left open, and a new GM starts without the last answer; while
        // a fire waits, its answer does it, before the button wakes, and stays to be read.
        XCTAssertTrue(render.contains("const shownFor = gm ? gm.id : '';"))
        XCTAssertTrue(render.contains("if ($('gm-fire-menu').dataset.gm !== shownFor) {"))
        XCTAssertTrue(render.contains("if (!$('gm-fire').disabled) {"))
        XCTAssertTrue(render.contains("if (shownFor) tell('gm-fire-said', '');"))
        XCTAssertTrue(render.contains("if ($('gm-fire-menu').dataset.gm !== gm.id) {"))
        XCTAssertTrue(render.contains("const force = $('gm-fire-force').checked;"))
        XCTAssertTrue(render.contains("body: JSON.stringify({ id: gm.id, ...(force ? { force: true } : {}) }) }).catch(() => null);"))
        XCTAssertFalse(render.contains("removeWorktree"))
        XCTAssertTrue(render.contains("tell('gm-fire-said', '');"), "cleared at the next try")
        XCTAssertTrue(render.contains("const firedWords = await firedSaid(res);"))
        XCTAssertTrue(render.contains("tell('gm-fire-said', firedWords || 'Your General Manager was fired.');"))
        XCTAssertTrue(render.contains("tell('gm-fire-said', await refusal(res, \"The General Manager couldn't be fired.\"));"))
        // A fire that went through with nothing more to say is in the ordinary hint; a 200 whose words ask something
        // of you (close its window there), and a refusal, in the warning note.
        XCTAssertTrue(render.contains("$('gm-fire-said').className = firedWords ? 'note' : 'hint';"))
        XCTAssertTrue(render.contains("$('gm-fire-said').className = 'note';"))
        XCTAssertFalse(render.contains("gm-problem"), "the token box's line keeps the token's and the manager's answers")
        XCTAssertFalse(render.contains("replaceChildren") || render.contains("createElement"), "the menu is never drawn again")
        let unticks = render.components(separatedBy: "$('gm-fire-force').checked = false;").count - 1
        let enables = render.components(separatedBy: "$('gm-fire').disabled = false;").count - 1
        XCTAssertEqual(unticks, 3, "unticked only after a fire that went through, and when its GM goes or another is hired (at a refresh, or at a waiting fire's answer)")
        XCTAssertEqual(enables, 1, "woken only by its own answer")
    }

    func testTheHireSheetOffersWorktreeModelNicknameAndTheKeyOnlyWhenThereIsOne() throws {
        let page = try page()
        for id in ["hs-worktree", "hs-model", "hs-nickname", "hs-apikey-row", "hs-apikey"] {
            XCTAssertTrue(page.contains(#"id="\#(id)""#), id)
        }
        XCTAssertTrue(page.contains("state.hiring && state.hiring.apiKey"))
        XCTAssertTrue(page.contains("key.available"))
        XCTAssertTrue(page.contains("Billed to your API key. The hire can read this key."))
        XCTAssertTrue(page.contains("worktree: $('hs-worktree').checked"))
        XCTAssertTrue(page.contains("{ model: $('hs-model').value.trim() }"))
        XCTAssertTrue(page.contains("{ nickname: $('hs-nickname').value.trim() }"))
        XCTAssertTrue(page.contains("{ apiKey: true }"))
    }

    func testTheTeamListFiresWithForceAndRemovingTheWorktree() throws {
        let page = try page()
        XCTAssertTrue(page.contains(#"id="team-list""#))
        XCTAssertTrue(page.contains("{ force: true }"))
        XCTAssertTrue(page.contains("{ removeWorktree: true }"))
        // Force's words are the way the hire runs (FXGMFIRER3): a question stops a fire even with force wherever a window
        // is looked at, so no row promises force gets past one.
        XCTAssertTrue(page.contains(#"    tmux: "Fire even with unsaved work: changes nobody committed are kept, but a turn under way, or something typed and not sent, is lost. Force also gets past a screen Smolcorp doesn't recognise. A question waiting for your answer, or a window that can't be looked at, still stops the fire.","#))
        XCTAssertTrue(page.contains(#"    launcher: "Fire even with unsaved work: changes nobody committed are kept, but a turn under way, or something typed and not sent, is lost. A question waiting for your answer, or a window Smolcorp can't read or doesn't recognise, still stops the fire.","#))
        XCTAssertTrue(page.contains(#"    own: 'It runs in a window of its own (one hired by 1.24), so force only marks it fired: nothing is looked at, closed or removed. Close its window there yourself.',"#))
        XCTAssertTrue(page.contains(#"    unknown: "It doesn't run in tmux, so force does less. In a window Smolcorp runs for it (Windows), changes nobody committed are kept, but a turn under way, or something typed and not sent, is lost; a question, or a window Smolcorp can't read or doesn't recognise, still stops the fire. In a window of its own (one hired by 1.24), force only marks it fired: nothing is looked at, closed or removed, so close its window there yourself.","#))
        XCTAssertTrue(page.contains("  const teamWay = (r) => r.tmuxSocket ? 'tmux' : state.platform === 'windows' ? 'launcher' : state.platform ? 'own' : 'unknown';"))
        // A second General Manager listed there, on Windows and not in tmux, gets the GM row's words for a window Smolcorp
        // can't reach (FXGMFIREGONER1 N3).
        XCTAssertTrue(page.contains("  const teamForce = (r) => r.role === 'gm' && teamWay(r) === 'launcher'"))
        XCTAssertTrue(page.contains("    ? (r.viaLauncher ? TEAM_FORCE.launcher + $('gm-force-launcher-gone').textContent : $('gm-force-own-windows').textContent)"))
        // A team hire in a launcher's window on Windows gets the same sentence, with no token (FXHIREFIREGONE).
        XCTAssertTrue(page.contains(#"  const TEAM_FORCE_GONE = " If Smolcorp can't reach its window (it was closed, or hasn't connected again since Smolcorp restarted), force takes it off the team instead: it's marked fired, nothing is closed and its worktree stays.";"#))
        XCTAssertTrue(page.contains("    : TEAM_FORCE[teamWay(r)] + (teamWay(r) === 'launcher' && r.viaLauncher ? TEAM_FORCE_GONE : '');"))
        XCTAssertTrue(page.contains("forceLabel.append(force, Object.assign(document.createElement('span'), { textContent: teamForce(r) }));"))
        for gone in ["a question open", "a question nobody answered", "Whatever it has not saved is lost"] {
            XCTAssertFalse(page.contains(gone), gone)
        }
        // Its worktree's line by the same way (FXGMFIRER4): a removal goes by git's status, so what git ignores goes with
        // the tree; a hire in a window of its own always keeps it, so it gets a line and no box.
        XCTAssertTrue(page.contains("  const TREE_GOES = 'Remove its worktree too. It is kept if it holds changes git sees; files git ignores, like a local .env, notes or build output, go with it.';"))
        XCTAssertTrue(page.contains("    tmux: TREE_GOES,\n    launcher: TREE_GOES,\n"))
        XCTAssertTrue(page.contains(#"    own: "Its worktree is kept: its window isn't closed from here, so it may still be at work in it.","#))
        XCTAssertTrue(page.contains("    unknown: 'Remove its worktree too. In a window Smolcorp runs for it (Windows), it is kept if it holds changes git sees; files git ignores, like a local .env, notes or build output, go with it. In a window of its own (one hired by 1.24), it is always kept.',"))
        XCTAssertFalse(page.contains("It is kept if it holds changes."), "only changes git sees keep it")
        // Only a hire with a worktree is offered removing it, and one in a window of its own is told it's kept instead.
        XCTAssertTrue(page.contains("    if (r.worktree && teamWay(r) === 'own') {\n      body.append(Object.assign(document.createElement('p'), { className: 'hint', textContent: TEAM_TREE.own }));\n    } else if (r.worktree) {"))
        XCTAssertTrue(page.contains("removeLabel.append(remove, Object.assign(document.createElement('span'), { textContent: TEAM_TREE[teamWay(r)] }));"))
    }

    func testEachBotHasAMailboxFolderFieldThatCallsItsRoute() throws {
        let page = try page()
        XCTAssertTrue(page.contains("function mailboxRow(bot)"))
        XCTAssertTrue(page.contains("fetch('/setup/bots/mailbox'"))
        XCTAssertTrue(page.contains("JSON.stringify({ id: bot.id, folder: input.value.trim() })"))
        XCTAssertTrue(page.contains("rows.push(mailboxRow(bot));"))
    }

    func testThePageNeverUsesAnAlertForTheseControls() throws {
        let page = try page()
        let start = try XCTUnwrap(page.range(of: "function renderManagerTools"))
        let end = try XCTUnwrap(page.range(of: "/** \"Which screen holds the team?\""))
        XCTAssertFalse(page[start.lowerBound..<end.lowerBound].contains("alert("))
        XCTAssertFalse(page[start.lowerBound..<end.lowerBound].contains("confirm("))
    }

    /// The page refreshes every 1.5 s: it must not put an armed "New GM token" back before the second click.
    func testTheRefreshDoesNotDisarmTheNewTokenButton() throws {
        let page = try page()
        let start = try XCTUnwrap(page.range(of: "function renderGmToken"))
        let end = try XCTUnwrap(page.range(of: "function resetRotate"))
        let render = page[start.lowerBound..<end.lowerBound]
        XCTAssertTrue(render.contains("if (!$('gm-rotate').dataset.sure) resetRotate();"))
        XCTAssertFalse(render.replacingOccurrences(of: "if (!$('gm-rotate').dataset.sure) resetRotate();", with: "").contains("resetRotate();"))
    }

    /// A GM started by hand is named as such, and the hired GM's text and Fire button stay.
    func testSettingsNamesAGMStartedByHand() throws {
        let page = try page()
        let start = try XCTUnwrap(page.range(of: "function renderManagerTools"))
        let end = try XCTUnwrap(page.range(of: "function resetRotate"))
        let render = page[start.lowerBound..<end.lowerBound]
        XCTAssertTrue(render.contains("const byHand = !gm && (state.manager.gmStartedByHand || open.some((r) => r.role === 'gm'));"))
        XCTAssertTrue(render.contains("byHand ? 'Your General Manager was started by hand.'"))
        XCTAssertTrue(render.contains("'Your General Manager is hired.'"))
        // The same words as the Manager card's line above it (fresh eyes, D).
        XCTAssertTrue(render.contains("'No General Manager yet: use Hire your General Manager on Easy setup.'"))
        XCTAssertTrue(render.contains("$('gm-fire-menu').hidden = !gm;"))
    }

    /// A GM started by hand: the Manager card says so and does not count it, and Easy setup's hire button gives way to the same line.
    func testManagerCardAndEasySetupRecogniseAGMStartedByHand() throws {
        let page = try page()
        let start = try XCTUnwrap(page.range(of: "function renderManager()"))
        let end = try XCTUnwrap(page.range(of: "function tell("))
        let card = page[start.lowerBound..<end.lowerBound]
        XCTAssertTrue(card.contains("const hired = rows.some((r) => r.role === 'gm' && r.registered);"))
        XCTAssertTrue(card.contains("const byHand = !hired && (rows.some((r) => r.role === 'gm') || !!state.manager.gmStartedByHand);"))
        XCTAssertTrue(card.contains("const others = rows.filter((r) => r.role !== 'gm').length;"))
        XCTAssertTrue(card.contains("hired ? 'Your General Manager is hired.' : byHand ? 'Your General Manager was started by hand.' : 'No General Manager yet: use Hire your General Manager on Easy setup.'"))
        XCTAssertTrue(card.contains("showStartGM(byHand);"))
        // Bring back my General Manager stands in its place too, while offered or running (gmbringback.go).
        XCTAssertTrue(card.contains("$('start-gm').hidden = byHand || bringBackShown();"))
        XCTAssertTrue(card.contains("$('start-gm-byhand').hidden = !byHand;"))
        XCTAssertTrue(page.contains(#"<span class="text" id="start-gm-byhand" hidden>Your General Manager was started by hand.</span>"#))
        // The account choice goes with the button.
        XCTAssertTrue(page.contains("|| $('start-gm').hidden;"))
        // No Fire button for a GM that was never hired.
        XCTAssertTrue(page.contains("$('gm-fire-menu').hidden = !gm;"))
    }
}
