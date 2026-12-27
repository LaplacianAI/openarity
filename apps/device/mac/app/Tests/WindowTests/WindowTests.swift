import AppKit
import Foundation
import Testing
@testable import Window

/// What the program beneath tells, as internal/shell writes it.
@Suite struct WhatIsTold {
	@Test func whatIsNotToldIsNothing() throws {
		let now = try JSONDecoder().decode(Shows.self, from: Data(#"{"allowed":true,"may":true,"talk":[],"apps":[]}"#.utf8))
		#expect(now.linked == nil && now.ask == nil && !now.busy && now.kept.isEmpty && now.allowed && now.may)
	}

	@Test func allOfItIsRead() throws {
		let now = try JSONDecoder().decode(Shows.self, from: Data("""
		{"linked":{"server":"https://o.example.com","team":"Acme","person":"Sam","answers":"Just talk."},"browser":true,"page":"p","why":"w","lost":true,"allowed":false,"may":true,"busy":true,
		"talk":[{"id":3,"kind":"step","who":"Max","in":"Mail","text":"Pressed “Reply”","ms":84},{"id":4,"kind":"note","title":"T","text":"x","do":"app","of":"Slack"}],
		"ask":{"id":7,"title":"Send it?","body":[{"text":"Dear"},{"what":"to","text":"p@x.io"}],"small":"s","yes":"Send","no":"No","app":"Mail","again":true,"ring":{"x":1,"y":2,"w":3,"h":4}},
		"kept":"k","apps":[{"name":"Mail","may":true,"since":"2026-12-24"}],"later":1}
		""".utf8))
		#expect(now.linked == Linked(server: "https://o.example.com", team: "Acme", person: "Sam", answers: "Just talk."))
		#expect(now.talk == [Entry(id: 3, kind: .step, who: "Max", in: "Mail", text: "Pressed “Reply”", ms: 84), Entry(id: 4, kind: .note, title: "T", text: "x", do: "app", of: "Slack")])
		#expect(now.ask == Ask(id: 7, title: "Send it?", body: [.init(text: "Dear"), .init(what: "to", text: "p@x.io")], small: "s", yes: "Send", no: "No", app: "Mail", again: true, ring: Box(x: 1, y: 2, w: 3, h: 4)))
		#expect(now.browser && now.page == "p" && now.why == "w" && now.lost && now.busy && now.kept == "k" && now.apps == [App(name: "Mail", may: true, since: "2026-12-24")])
	}

	@Test func whatTheyDoIsWrittenAsItIsRead() throws {
		let line = try JSONEncoder().encode(Does(.answer, yes: false, ask: 7, ms: 900))
		let read = try #require(JSONSerialization.jsonObject(with: line) as? [String: AnyHashable])
		#expect(read == ["do": "answer", "yes": false, "ask": 7, "ms": 900])
	}
}

/// A program beneath the window: a script in a folder of its own, that notes what it is told.
@MainActor final class Beneath {
	let folder: URL
	let core: Core

	init(_ script: String) throws {
		folder = FileManager.default.temporaryDirectory.appending(path: "beneath-\(UUID().uuidString)")
		try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
		let program = folder.appending(path: "core")
		try "#!/bin/sh\ncd '\(folder.path)'\necho x >> starts\n\(script)\n".write(to: program, atomically: true, encoding: .utf8)
		try FileManager.default.setAttributes([.posixPermissions: 0o700], ofItemAtPath: program.path)
		core = Core(program: program)
	}

	func file(_ name: String) -> String { (try? String(contentsOf: folder.appending(path: name), encoding: .utf8)) ?? "" }

	func until(_ what: Comment, _ is: () -> Bool) async {
		for _ in 0 ..< 1000 {
			if `is`() { return }
			try? await Task.sleep(for: .milliseconds(10))
		}
		Issue.record("it never came: \(what)")
	}
}

@MainActor @Suite struct TheProgramBeneath {
	static let begins = #"echo '{"allowed":true,"may":true,"talk":[],"apps":[]}'"#

	@Test func itIsHeardAndTold() async throws {
		let b = try Beneath(Self.begins + "\ncat > told")
		b.core.start()
		await b.until("it tells how things stand") { b.core.begun && b.core.shows.allowed }
		b.core.does(Does(.say, text: "Reply\nto “Priya”"))
		await b.until("it is told") { b.file("told").contains("say") }
		#expect(b.file("told").split(separator: "\n").count == 1) // one line, whatever is in it
		b.core.stop()
		try await Task.sleep(for: .seconds(2))
		#expect(b.file("starts") == "x\n") // it ended as it was meant to
	}

	/// It dies in the middle of a question. Nobody waits for the answer any more, and a new
	/// one goes on.
	@Test func oneThatDiesIsStartedAgain() async throws {
		let b = try Beneath(#"[ -f was ] && { echo '{"allowed":true,"may":false,"talk":[],"apps":[]}'; cat > told; exit; }"# + "\ntouch was\n" +
			#"echo '{"allowed":true,"may":true,"busy":true,"talk":[],"apps":[],"ask":{"id":1,"title":"Send it?","yes":"Send","no":"No"}}'; read line; exit 1"#)
		b.core.start()
		await b.until("it asks") { b.core.shows.ask != nil }
		b.core.does(Does(.stop)) // at which this one dies
		await b.until("it asks no more") { b.core.shows.ask == nil && !b.core.shows.busy }
		await b.until("another goes on") { b.core.begun && !b.core.shows.may }
		#expect(b.file("starts") == "x\nx\n" && !b.core.broken)
		b.core.stop()
	}

	@Test func oneThatKeepsDyingIsLeftAlone() async throws {
		let b = try Beneath("exit 1")
		for _ in 0 ... Core.startsMost { b.core.start() }
		#expect(b.core.broken)
		b.core.stop()
	}

	@Test func oneThatIsNotThereIsSaidSo() {
		let core = Core(program: URL(filePath: "/nowhere/openarity"))
		core.start()
		#expect(core.broken)
	}
}

@MainActor @Suite struct TheBubble {
	func model(_ change: (inout Shows) -> Void = { _ in }) -> Model {
		var now = Shows()
		now.linked = Linked(server: "https://o.example.com", team: "Acme")
		change(&now)
		return Model(core: Core(shows: now))
	}

	@Test func whatShowsFirst() {
		let said = Entry(id: 1, kind: .said, text: "Hello"), ask = Ask(id: 2, title: "Send it?", yes: "Send", no: "No")
		#expect(model().card == .rest)
		#expect(model { $0.linked = nil }.card == .unlinked)
		#expect(model { $0.talk = [said] }.card == .talk([said], busy: false))
		#expect(model { $0.busy = true }.card == .talk([], busy: true))
		#expect(model { $0.talk = [said]; $0.lost = true }.card == .lost(kept: ""))
		#expect(model { $0.talk = [said]; $0.lost = true; $0.kept = "Hello"; $0.ask = ask }.card == .ask(ask)) // a question before all else
	}

	@Test func whatWasReadIsPutAway() {
		let m = model { $0.talk = [Entry(id: 4, kind: .agent, text: "Done.")] }
		m.puts(away: 4)
		#expect(m.card == .rest)
		m.puts(away: 2) // something older
		#expect(m.card == .rest)
	}

	/// Return says what stands there. With nothing there it says nothing, and least of all yes.
	@Test func returnAloneSaysNothing() async throws {
		let b = try Beneath(#"echo '{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[],"apps":[],"ask":{"id":7,"title":"Send it?","yes":"Send","no":"No"}}'; cat > told"#)
		b.core.start()
		await b.until("it asks") { b.core.shows.ask != nil }
		let m = Model(core: b.core)
		m.type()
		m.says()
		m.draft = "  \n"
		m.says()
		#expect(m.typing)
		m.draft = "make it Saturday"
		m.began()
		m.says()
		#expect(!m.typing && m.draft.isEmpty)
		m.shows(7)
		try await Task.sleep(for: .milliseconds(120))
		m.answers(b.core.shows.ask!, yes: true)
		await b.until("both are told") { b.file("told").split(separator: "\n").count == 2 }
		let told = b.file("told").split(separator: "\n").compactMap { try? JSONSerialization.jsonObject(with: Data($0.utf8)) as? [String: Any] }
		#expect(told[0]["do"] as? String == "say" && told[0]["text"] as? String == "make it Saturday" && told[0]["ask"] as? Int == 7)
		#expect(told[1]["do"] as? String == "answer" && told[1]["yes"] as? Bool == true && (told[1]["ms"] as? Int ?? 0) >= 120)
		b.core.stop()
	}

	/// They began to type before they were asked: that is no answer.
	@Test func aLineFromBeforeIsNoAnswer() {
		let m = model()
		m.type()
		m.began()
		#expect(m.reads == nil)
	}

	@Test func withNoTeamTypingLinksFirst() {
		let m = model { $0.linked = nil }
		var opened = false
		m.opensStart = { opened = true }
		m.type()
		#expect(opened && !m.typing)
	}

	/// They went back to their app with a line half written. ⌥ space brings it back, and
	/// closes it only while they are in it.
	@Test func aLineTheyLeftIsNotClosed() {
		let m = model()
		m.type()
		m.hasKeyboard = true
		m.draft = "Reply to"
		m.hasKeyboard = false
		let before = m.wanted
		m.type()
		#expect(m.typing && m.draft == "Reply to" && m.wanted > before)
		m.hasKeyboard = true
		m.type()
		#expect(!m.typing && m.draft.isEmpty)
	}

	@Test func itStaysLongEnoughToBeRead() {
		#expect(Model.stays([Entry(id: 1, kind: .agent, text: "Done.")]) < .seconds(8))
		#expect(Model.stays([Entry(id: 1, kind: .agent, text: String(repeating: "x", count: 300))]) > .seconds(20))
		#expect(Model.stays([Entry(id: 1, kind: .agent, text: String(repeating: "x", count: 9000))]) == .seconds(60))
	}

	@Test func aRingIsAroundWhatItIsAbout() {
		#expect(Ring.frame(Box(x: 100, y: 50, w: 80, h: 20), high: 900) == CGRect(x: 94, y: 824, width: 92, height: 32))
	}

	@Test func whatAgentsWriteIsSet() {
		let set = Answer.set("## Plan\n- **two** left\n  * see [it](https://example.com)\n1 < 2 _a_b")
		#expect(String(set.characters) == "Plan\n• two left\n  • see it\n1 < 2 _a_b")
		#expect(set.runs.contains { $0.link == URL(string: "https://example.com") })
	}

	/// The bubble grows away from the edge it is near, and never off the screen.
	@Test func itKeepsItsCorner() throws {
		UserDefaults.standard.removeObject(forKey: "BubblePlace")
		let b = Bubble(model: model())
		let room = try #require(NSScreen.main?.visibleFrame)
		b.fit(CGSize(width: 200, height: 40))
		let small = b.panel.frame
		#expect(room.contains(small) && small.maxX > room.midX && small.maxY > room.midY) // at the upper right
		b.fit(CGSize(width: 322, height: 180))
		#expect(b.panel.frame.maxX == small.maxX && b.panel.frame.maxY == small.maxY && b.panel.frame.size == CGSize(width: 322, height: 180))
		b.fit(CGSize(width: 200, height: 40))
		b.panel.setFrameOrigin(CGPoint(x: room.minX + 30, y: room.minY + 30)) // they drag it to the lower left
		let there = b.panel.frame
		b.fit(CGSize(width: 322, height: 180))
		#expect(b.panel.frame.origin == there.origin)
		#expect(!b.panel.canBecomeKey) // it takes no keyboard as long as they do not type
		UserDefaults.standard.removeObject(forKey: "BubblePlace")
	}
}
