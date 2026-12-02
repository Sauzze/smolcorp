import XCTest
@testable import AgentDeck

/// tmux through a stand-in that records what it's asked, as the Go tests do.
final class TmuxTests: XCTestCase {
    private var folder: URL!
    private var saved: String?
    private var log: URL { folder.appendingPathComponent("asked.txt") }
    private var stdin: URL { folder.appendingPathComponent("stdin.bin") }
    /// There, the stand-in's paste took the buffer, as tmux's does when the pane asked for bracketed paste.
    private var pastedFlag: URL { folder.appendingPathComponent("pasted") }
    /// What the stand-in's `if-shell` says, where the test gives it something else to say than "pasted"/"not-taken 0".
    private var ifShellSays: URL { folder.appendingPathComponent("if-shell-says") }

    override func setUpWithError() throws {
        folder = FileManager.default.temporaryDirectory.appendingPathComponent(UUID().uuidString, isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        let tmux = folder.appendingPathComponent("tmux")
        try """
            #!/bin/sh
            echo "$*" >> "\(log.path)"
            case "$*" in *load-buffer*) cat > "\(stdin.path)" ;; esac
            case "$*" in *if-shell*)
              if [ -e "\(ifShellSays.path)" ]; then cat "\(ifShellSays.path)"; exit 0; fi
              if [ -e "\(pastedFlag.path)" ]; then echo pasted; else echo "not-taken 0"; fi
              exit 0 ;;
            esac
            case "$*" in
              *pane_id*) case "$*" in *%9*) exit 1 ;; *) echo %3 ;; esac ;;
              *pane_tty*) echo /dev/ttys042 ;;
              *list-clients*) echo /dev/ttys099 ;;
            esac
            """.write(to: tmux, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: tmux.path)
        saved = Tmux.path
        Tmux.path = tmux.path
    }

    override func tearDownWithError() throws {
        Tmux.path = saved
        try? FileManager.default.removeItem(at: folder)
    }

    private var asked: [String] {
        ((try? String(contentsOf: log, encoding: .utf8)) ?? "").split(separator: "\n").map(String.init)
    }

    private let pane = TabAddress("tmux:%3@/tmp/tmux-501/default")!

    /// The phone mic's peek reads the visible pane only: no `-S`, which
    /// would reach into the history, and no `-e` escapes.
    func testTheScreenIsTheVisiblePaneOnly() {
        XCTAssertNotNil(Tmux().screen(of: pane))
        XCTAssertEqual(asked, ["-S /tmp/tmux-501/default capture-pane -p -t %3"])
    }

    func testEachKeyByTmuxsName() {
        XCTAssertTrue(Tmux().press(.init(key: .returnKey), in: pane))
        XCTAssertTrue(Tmux().press(.init(key: .tab, modifiers: .maskShift), in: pane))
        XCTAssertTrue(Tmux().press(.init(key: .c, modifiers: .maskControl), in: pane))
        XCTAssertTrue(Tmux().press(.init(key: .escape, times: 2), in: pane))
        XCTAssertEqual(asked, [
            "-S /tmp/tmux-501/default send-keys -t %3 Enter",
            "-S /tmp/tmux-501/default send-keys -t %3 BTab",
            "-S /tmp/tmux-501/default send-keys -t %3 C-c",
            "-S /tmp/tmux-501/default send-keys -t %3 Escape",
            "-S /tmp/tmux-501/default send-keys -t %3 Escape",
        ])
    }

    func testTextIsLiteralThenReturn() {
        XCTAssertTrue(Tmux().type("-n run the tests;", in: pane))
        XCTAssertEqual(asked, [
            #"-S /tmp/tmux-501/default send-keys -t %3 -l -- -n run the tests\;"#,
            "-S /tmp/tmux-501/default send-keys -t %3 Enter",
        ])
    }

    /// Dictation's text: a bracketed paste, without Return, the text on tmux's standard input.
    func testDictatedTextIsPastedWithoutReturn() throws {
        XCTAssertTrue(Tmux().insert("ajoute un test; puis lance-le", in: pane))
        XCTAssertEqual(asked.count, 2)
        XCTAssertTrue(asked[0].hasPrefix("-S /tmp/tmux-501/default load-buffer -b smolcorp-") && asked[0].hasSuffix(" -"), asked[0])
        XCTAssertTrue(asked[1].contains("paste-buffer -p -d -b smolcorp-") && asked[1].hasSuffix("-t %3"))
        XCTAssertEqual(asked[0].split(separator: " ")[4], asked[1].split(separator: " ")[6], "the same buffer")
        XCTAssertFalse(asked.contains { $0.hasSuffix(" Enter") })
        XCTAssertEqual(try Data(contentsOf: stdin), Data("ajoute un test; puis lance-le".utf8))
    }

    /// Several lines (I34): on stdin, then pasted only if the pane's flag says it takes bracketed paste,
    /// read and pasted in one tmux command, `-r` keeping each line feed; the same command says which way it
    /// went, "pasted" or "not-taken" and whether the pane is in copy mode (RI34 S1). Anything else is a
    /// failure, the buffer deleted: never read as pasted, so no Return follows.
    func testSeveralLinesArePastedOnlyWhereThePaneAskedForIt() throws {
        let text = "ligne une;\n\tligne deux 👩‍💻"
        try Data().write(to: pastedFlag)
        XCTAssertEqual(Tmux().insertLines(text, in: pane, ready: { nil }), .pasted)
        XCTAssertEqual(asked.count, 2)
        XCTAssertTrue(asked[0].hasPrefix("-S /tmp/tmux-501/default load-buffer -b smolcorp-") && asked[0].hasSuffix(" -"), asked[0])
        let buffer = String(asked[0].split(separator: " ")[4])
        XCTAssertEqual(asked[1], "-S /tmp/tmux-501/default if-shell -F -t %3 #{bracket_paste_flag} "
            + "paste-buffer -p -r -d -b \(buffer) -t %3 ; display-message -p pasted "
            + "delete-buffer -b \(buffer) ; display-message -p -t %3 'not-taken #{pane_in_mode}'")
        XCTAssertEqual(try Data(contentsOf: stdin), Data(text.utf8))
        try FileManager.default.removeItem(at: pastedFlag)
        XCTAssertEqual(Tmux().insertLines(text, in: pane, ready: { nil }), .notTaken, "tmux said so: not pasted")
        XCTAssertEqual(asked.count, 4, "the buffer went in the same command")
        try "not-taken 1".write(to: ifShellSays, atomically: true, encoding: .utf8)
        XCTAssertEqual(Tmux().insertLines(text, in: pane, ready: { nil }), .inMode, "copy mode: nothing pasted")
        XCTAssertFalse(asked.contains { $0.contains("Enter") })
        // Anything else (tmux ended for taking too long, a hiccup, a pane gone) isn't proof of a paste.
        for said in ["", "pasted later", "not-taken"] {
            try said.write(to: ifShellSays, atomically: true, encoding: .utf8)
            XCTAssertEqual(Tmux().insertLines(text, in: pane, ready: { nil }), .failed, said)
            let buffer = String(asked[asked.count - 3].split(separator: " ")[4])
            XCTAssertEqual(asked.last, "-S /tmp/tmux-501/default delete-buffer -b \(buffer)", "the buffer goes")
        }
        let before = asked.count
        XCTAssertEqual(Tmux().insertLines("a\u{1B}[201~\nb", in: pane, ready: { nil }), .failed, "an Escape could end the paste early")
        XCTAssertEqual(Tmux().insertLines(text, in: pane, ready: { Deck.answerFirst }), .refused(Deck.answerFirst), "asking something now: nothing goes")
        XCTAssertEqual(asked.count, before, "tmux not asked")
    }

    /// As an argument, macOS takes accents apart (é as e and a combining accent) and tmux drops a ";"
    /// at the end: the phone's text goes on tmux's standard input, byte for byte, never as an argument.
    func testAccentsAndASemicolonArriveByteForByte() throws {
        let text = "Café à l’été, ça va ? « œ » 👩‍💻 fin;"
        XCTAssertTrue(Tmux().insert(text, in: pane))
        XCTAssertEqual(try Data(contentsOf: stdin), Data(text.utf8))
        XCTAssertFalse(asked.joined().contains("Caf"), "never an argument")
        // Text that could press Enter or end a bracket never reaches tmux.
        let before = asked.count
        XCTAssertFalse(Tmux().insert("a\u{1B}[201~\rb", in: pane))
        XCTAssertEqual(asked.count, before)
    }

    /// tmux reads an argument ending in ";" as the end of its command and
    /// drops that ";" (a lone one leaves nothing): the phone's "echo hi;"
    /// reached the agent as "echo hi". Text given as an argument keeps it.
    func testASemicolonAtTheEndIsKept() {
        XCTAssertEqual(Tmux.literal("fin de phrase;"), #"fin de phrase\;"#)
        XCTAssertEqual(Tmux.literal(";"), #"\;"#)
        XCTAssertEqual(Tmux.literal(#"a\;"#), #"a\\;"#, "tmux takes one backslash away, so the text's own stays")
        XCTAssertEqual(Tmux.literal("a; b && c"), "a; b && c", "only at the end")
        XCTAssertEqual(Tmux.literal(#"end\"#), #"end\"#)
    }

    func testThePaneIsAskedAbout() {
        XCTAssertEqual(Tmux().isOpen(pane), true)
        XCTAssertEqual(Tmux().isOpen(TabAddress("tmux:%9@/tmp/tmux-501/default")!), false)
        XCTAssertEqual(Tmux().tty(of: pane), "/dev/ttys042")
    }

    func testFiringAPaneThatsGoneLeavesIt() {
        XCTAssertEqual(Tmux().fire(TabAddress("tmux:%9@/tmp/tmux-501/default")!, agent: .claude), .gone)
        XCTAssertFalse(asked.contains { $0.contains("kill-pane") })
    }

    func testFiringAPaneThatCantBeLookedAtLeavesIt() {
        // The stand-in tmux can't say what runs in the pane: unknown, so nothing is killed.
        XCTAssertEqual(Tmux().fire(pane, agent: .claude), .notStopped)
        XCTAssertFalse(asked.contains { $0.contains("kill-pane") })
    }

    func testScrollingUsesCopyMode() {
        XCTAssertTrue(Tmux().scroll(lines: -5, in: pane))
        XCTAssertEqual(asked.suffix(2), [
            "-S /tmp/tmux-501/default copy-mode -e -t %3",
            "-S /tmp/tmux-501/default send-keys -t %3 -X -N 5 scroll-up",
        ])
    }

    func testAKeyTmuxHasNoNameForIsntSent() {
        XCTAssertFalse(Tmux().press(.init(key: .pageUp), in: pane))
        XCTAssertTrue(asked.isEmpty)
    }

    func testATmuxThatHangsIsStopped() throws {
        let hung = folder.appendingPathComponent("tmux-hung")
        try "#!/bin/sh\nexec sleep 60\n".write(to: hung, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: hung.path)
        Tmux.path = hung.path
        let started = Date()
        XCTAssertNil(Tmux().isOpen(pane), "unknown, not closed")
        XCTAssertLessThan(Date().timeIntervalSince(started), Tool.timeout + 2)
    }

    func testKeysAsBytesForTerminalsThatTakeThem() {
        XCTAssertEqual(Terminal.Keystroke(key: .up).bytes, "\u{1b}[A")
        XCTAssertEqual(Terminal.Keystroke(key: .tab, modifiers: .maskShift).bytes, "\u{1b}[Z")
        XCTAssertEqual(Terminal.Keystroke(key: .space).bytes, " ")
        XCTAssertNil(Terminal.Keystroke(key: .pageDown).bytes)
    }
}

/// Firing in real tmux panes, on a server of the test's own: only the agent
/// goes, and someone's work in a pane is left alone.
final class TmuxFiringTests: XCTestCase {
    private var folder: URL!
    private var socket: String { folder.appendingPathComponent("s").path }
    private var tmux: String!

    override func setUpWithError() throws {
        let found = Tool.find(["/opt/homebrew/bin/tmux", "/usr/local/bin/tmux"])
        // GitHub's Mac runners have no tmux (CI is "true" there). Anywhere else, a missing tmux is a failure.
        if found == nil, ProcessInfo.processInfo.environment["CI"] == "true" {
            throw XCTSkip("needs real tmux panes, and this CI runner has no tmux")
        }
        tmux = try XCTUnwrap(found, "needs tmux")
        Tmux.path = tmux
        // tmux's sockets live in a short path.
        folder = URL(fileURLWithPath: "/tmp/smolcorp-tmuxtest-\(UUID().uuidString.prefix(8))", isDirectory: true)
        try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
        // An agent as `ps` names it: a program called node that waits. A copy
        // of /bin/sleep won't do: macOS stops copies of its own programs.
        let source = folder.appendingPathComponent("node.c")
        try "#include <unistd.h>\nint main(void) { for (;;) pause(); }\n".write(to: source, atomically: true, encoding: .utf8)
        let built = try XCTUnwrap(Tool.run("/usr/bin/cc", ["-o", folder.appendingPathComponent("node").path, source.path]))
        XCTAssertEqual(built.status, 0)
    }

    override func tearDownWithError() throws {
        // Also run after a setUp that stopped early: without tmux, or before the folder was made.
        guard let tmux, let folder else { return }
        _ = Tool.run(tmux, ["-S", socket, "kill-server"])
        try? FileManager.default.removeItem(at: folder)
    }

    /// A pane started with `command`, and `typed` typed into it once its shell is up.
    /// It's handed back once its program runs: on a busy Mac that can take a while.
    private func pane(_ command: String, typed: String? = nil) throws -> TabAddress {
        let made = try XCTUnwrap(Tool.run(tmux, ["-S", socket, "new-session", "-d", "-P", "-F", "#{pane_id}", "-x", "80", "-y", "24", command]))
        let address = try XCTUnwrap(TabAddress("tmux:\(made.output)@\(socket)"))
        let tty = try XCTUnwrap(Tmux().tty(of: address))
        let shell = command == "/bin/sh"
        if shell {
            // Its prompt is shown: the shell reads what's typed.
            XCTAssertTrue(eventually { !(Tool.run(tmux, ["-S", socket, "capture-pane", "-p", "-t", address.id])?.output ?? "")
                .trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }, "the shell's prompt")
        }
        if let typed {
            _ = Tool.run(tmux, ["-S", socket, "send-keys", "-t", address.id, typed, "Enter"])
        }
        // The program typed, or the pane's own, runs on its tty.
        if let program = (typed ?? (shell ? nil : command))?.split(separator: " ").first.map({ ($0 as NSString).lastPathComponent }) {
            XCTAssertTrue(eventually { Terminal.isRunning(program, on: tty) == true }, "\(program) runs in the pane")
        }
        return address
    }

    private func isThere(_ pane: TabAddress) -> Bool { Tmux().isOpen(pane) == true }

    /// Whether the stand-in runs in the pane: the agent is really there before it's fired.
    private func agentRuns(in pane: TabAddress) -> Bool {
        Tmux().tty(of: pane).flatMap { Terminal.isRunning("node", on: $0) } == true
    }

    /// The stand-in as Claude Code from npm: node running the agent's own package.
    private var claude: String { "\(folder.path)/node /opt/homebrew/lib/node_modules/@anthropic-ai/claude-code/cli.js" }
    /// The stand-in as a dev server: node too, running vite.
    private var devServer: String { "\(folder.path)/node /Users/me/app/node_modules/.bin/vite" }

    func testTheAgentAsThePanesOwnProgramGoesWithThePane() throws {
        let agent = try pane(claude)
        XCTAssertTrue(agentRuns(in: agent))
        XCTAssertEqual(Tmux().fire(agent, agent: .claude), .fired)
        XCTAssertFalse(isThere(agent))
    }

    func testTheAgentAsAJobIsStoppedThenThePaneClosed() throws {
        let agent = try pane("/bin/sh", typed: claude)
        XCTAssertTrue(agentRuns(in: agent))
        XCTAssertEqual(Tmux().fire(agent, agent: .claude), .fired)
        XCTAssertFalse(isThere(agent))
    }

    func testAShellAloneIsClosed() throws {
        let shell = try pane("/bin/sh")
        XCTAssertEqual(Tmux().fire(shell, agent: .claude), .fired)
        XCTAssertFalse(isThere(shell))
    }

    func testSomeonesWorkInThePaneIsLeftAlone() throws {
        // The agent crashed, and a dev server, here sleep, was started in its pane.
        let work = try pane("/bin/sh", typed: "/bin/sleep 300")
        XCTAssertEqual(Tmux().fire(work, agent: .claude), .notStopped)
        XCTAssertTrue(isThere(work))
        let program = try pane("/bin/sleep 300")
        XCTAssertEqual(Tmux().fire(program, agent: .claude), .notStopped, "a pane started with someone else's program")
        XCTAssertTrue(isThere(program))
    }

    /// The agent crashed and `npm run dev` took its place: node, but not the agent.
    func testANodeDevServerInTheAgentsPaneIsLeftAlone() throws {
        let job = try pane("/bin/sh", typed: devServer)
        XCTAssertTrue(agentRuns(in: job))
        XCTAssertEqual(Tmux().fire(job, agent: .claude), .notStopped)
        XCTAssertTrue(isThere(job))
        XCTAssertEqual(Tmux().tty(of: job).flatMap { Terminal.isRunning(.claude, on: $0) }, false, "the desk is free to go")
        let program = try pane(devServer)
        XCTAssertEqual(Tmux().fire(program, agent: .claude), .notStopped, "a pane started with the dev server")
        XCTAssertTrue(isThere(program))
    }

    func testTheAgentIsSeenRunning() throws {
        let agent = try pane(claude)
        XCTAssertEqual(Tmux().tty(of: agent).flatMap { Terminal.isRunning(.claude, on: $0) }, true)
    }

    private func place(in pane: TabAddress) -> Terminal.Place? {
        Tmux().tty(of: pane).flatMap { Terminal.place(of: .claude, on: $0) }
    }

    func testTheAgentStoppedWithCtrlZIsBehindAndKeepsItsPane() throws {
        let agent = try pane(claude)
        XCTAssertEqual(place(in: agent), .front, "the pane's own program")
        let job = try pane("/bin/sh", typed: claude)
        XCTAssertEqual(place(in: job), .front, "a job in front")
        _ = Tool.run(tmux, ["-S", socket, "send-keys", "-t", job.id, "C-z"])
        XCTAssertTrue(eventually { place(in: job) == .behind }, "its text would run in the shell")
        XCTAssertEqual(Tmux().fire(job, agent: .claude), .notStopped, "closing the pane would hang it up")
        XCTAssertTrue(isThere(job))
    }

    func testAShellWithAJobInTheBackgroundIsLeftOpen() throws {
        let shell = try pane("/bin/sh", typed: "/bin/sleep 300 &")
        XCTAssertEqual(Tmux().fire(shell, agent: .claude), .notStopped)
        XCTAssertTrue(isThere(shell))
    }

    /// Several lines into a real pane (I34): a program that asked for bracketed paste gets them as ONE
    /// paste, byte for byte, line feeds and all, and no Return; one that didn't gets nothing at all.
    func testSeveralLinesReachAPaneThatAskedForBracketedPasteByteForByte() throws {
        let text = "Deux lignes :\n    « ça marche » 👩‍💻 $(touch x) `y` fin;\n\tet un tab"
        func reader(_ bracketed: Bool) throws -> (TabAddress, URL) {
            let out = folder.appendingPathComponent(bracketed ? "bracketed.bin" : "plain.bin"), ready = folder.appendingPathComponent(bracketed ? "b-ready" : "p-ready")
            let script = folder.appendingPathComponent(bracketed ? "bracketed.sh" : "plain.sh")
            // Raw, so the pane's line discipline changes nothing; the mode asked for as an agent asks for it.
            try """
                #!/bin/sh
                stty raw -echo
                \(bracketed ? "printf '\\033[?2004h'" : ":")
                touch '\(ready.path)'
                exec cat > '\(out.path)'
                """.write(to: script, atomically: true, encoding: .utf8)
            try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: script.path)
            let made = try XCTUnwrap(Tool.run(tmux, ["-S", socket, "new-session", "-d", "-P", "-F", "#{pane_id}", "-x", "80", "-y", "24", script.path]))
            let pane = try XCTUnwrap(TabAddress("tmux:\(made.output)@\(socket)"))
            XCTAssertTrue(eventually { FileManager.default.fileExists(atPath: ready.path) }, "the reader runs")
            if bracketed {
                XCTAssertTrue(eventually { Tool.run(tmux, ["-S", socket, "display-message", "-p", "-t", pane.id, "#{bracket_paste_flag}"])?.output == "1" })
            }
            return (pane, out)
        }
        let (asked, got) = try reader(true)
        XCTAssertEqual(Tmux().insertLines(text, in: asked, ready: { nil }), .pasted)
        let expected = Data("\u{1B}[200~".utf8) + Data(text.utf8) + Data("\u{1B}[201~".utf8)
        XCTAssertTrue(eventually { (try? Data(contentsOf: got)) == expected }, String(decoding: (try? Data(contentsOf: got)) ?? Data(), as: UTF8.self))
        let (plain, nothing) = try reader(false)
        XCTAssertEqual(Tmux().insertLines(text, in: plain, ready: { nil }), .notTaken)
        Thread.sleep(forTimeInterval: 0.3)
        XCTAssertEqual(try Data(contentsOf: nothing), Data(), "nothing typed, no Return")
        // Scrolled back (copy mode), the pane that asked takes nothing, and says why (RI34 N2).
        XCTAssertEqual(Tool.run(tmux, ["-S", socket, "copy-mode", "-t", asked.id])?.status, 0)
        XCTAssertEqual(Tmux().insertLines(text, in: asked, ready: { nil }), .inMode)
        XCTAssertEqual(Tool.run(tmux, ["-S", socket, "send-keys", "-t", asked.id, "-X", "cancel"])?.status, 0)
        // A pane that's gone: a failure, not "can't take one paste" (RI34 N2).
        let gone = try XCTUnwrap(TabAddress("tmux:%99@\(socket)"))
        XCTAssertEqual(Tmux().insertLines(text, in: gone, ready: { nil }), .failed)
        Thread.sleep(forTimeInterval: 0.3)
        XCTAssertEqual(try Data(contentsOf: got), expected, "only the one paste reached it")
        XCTAssertEqual(Tool.run(tmux, ["-S", socket, "list-buffers", "-F", "#{buffer_name}"])?.output.contains("smolcorp-"), false, "no buffer left")
        XCTAssertFalse(FileManager.default.fileExists(atPath: folder.appendingPathComponent("x").path))
    }

    /// SA-M9: a desk's pane is fired by the process the core recorded in it (its pid and when it started) and that
    /// process's own tty, read from the kernel, never by what its server says of the pane (#{pane_pid}). One whose
    /// recorded process started at another time (its pid used again), or a desk with none recorded, is left.
    func testADesksPaneIsFiredByTheProcessTheCoreRecorded() throws {
        let agent = try pane(claude)
        let pid = try XCTUnwrap(Tool.run(tmux, ["-S", socket, "display-message", "-p", "-t", agent.id, "#{pane_pid}"]).flatMap { pid_t($0.output) })
        let started = try XCTUnwrap(startedAt(pid))
        func desk(_ pane: pid_t, _ at: Int64) -> Tmux { Tmux(desk: TmuxDesk(id: "ab12", server: TmuxClient.unchecked, pane: pane, paneStarted: at)) }
        XCTAssertEqual(desk(pid, started + 1).fire(agent, agent: .claude), .notStopped, "a pid used again")
        XCTAssertEqual(desk(0, 0).fire(agent, agent: .claude), .notStopped, "none recorded")
        XCTAssertEqual(desk(pid, 0).fire(agent, agent: .claude), .notStopped, "no start recorded")
        XCTAssertTrue(isThere(agent))
        XCTAssertEqual(desk(pid, started).fire(agent, agent: .claude), .fired)
        XCTAssertTrue(eventually { !isThere(agent) })
    }

    /// When `pid` started, in µs since 1970, as the kernel says it (the core's processStartedAt).
    private func startedAt(_ pid: pid_t) -> Int64? {
        var info = kinfo_proc()
        var size = MemoryLayout<kinfo_proc>.stride
        var mib: [Int32] = [CTL_KERN, KERN_PROC, KERN_PROC_PID, pid]
        guard sysctl(&mib, 4, &info, &size, nil, 0) == 0, size > 0 else { return nil }
        return Int64(info.kp_proc.p_starttime.tv_sec) * 1_000_000 + Int64(info.kp_proc.p_starttime.tv_usec)
    }
}
