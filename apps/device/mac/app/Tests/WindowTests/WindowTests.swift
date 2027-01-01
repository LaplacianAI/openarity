import AppKit
import Foundation
import SwiftUI
import Testing
@testable import Window

/// What the program beneath tells, as internal/shell writes it.
@Suite struct WhatIsTold {
	@Test func whatIsNotToldIsNothing() throws {
		let now = try JSONDecoder().decode(Shows.self, from: Data(#"{"allowed":true,"may":true,"talk":[],"apps":[]}"#.utf8))
		#expect(now.linked == nil && now.ask == nil && !now.busy && now.kept.isEmpty && now.allowed && now.may)
	}

	/// What goes between the two programs is in files that the tests of both read.
	static let shared = URL(filePath: #filePath).deletingLastPathComponent().appending(path: "../../../../internal/shell/testdata")

	@Test func allOfItIsRead() throws {
		let now = try JSONDecoder().decode(Shows.self, from: Data(contentsOf: Self.shared.appending(path: "shows.json")))
		#expect(now.linked == Linked(server: "https://openarity.example.com", team: "Acme", person: "Sam", answers: "Just talk, and Max answers."))
		#expect(now.browser && now.page == "https://openarity.example.com/ui/link" && now.why == "it said no" && now.voice == Voice(on: true, comes: true, talks: true, words: "Reply to") && now.coming == Coming(many: 2, got: 412, of: 1076, waits: true, why: "no room", without: "You can type.") && now.lost && now.allowed && now.may && now.busy && now.kept == "Hello")
		#expect(now.talk == [
			Entry(id: 3, kind: .said, text: "Reply to Priya", aloud: true, mends: [Mend(at: 9, name: "Priya", heard: "Prea")]), Entry(id: 4, kind: .agent, who: "Max", text: "On it.", aloud: true),
			Entry(id: 5, kind: .step, who: "Max", in: "Mail", text: "Pressed “Reply”", ms: 84), Entry(id: 6, kind: .now, who: "Max", in: "Mail", text: "Presses “Send”"),
			Entry(id: 7, kind: .note, title: "Slack is off", text: "Agents may not use it.", do: "app", of: "Slack"),
		])
		#expect(now.behind == [Behind(id: "r8 1", who: "Max", text: "Gmail search messages", since: 1_798_532_400_000)])
		#expect(now.ask == Ask(
			id: 8, title: "“Friday works.” Send it to Priya?", body: [.init(text: "Friday works."), .init(what: "to", text: "priya@example.com")], small: "Asked each time.",
			yes: "Send", no: "No", later: "When I pause", app: "Mail", again: true, ring: Box(x: 1.5, y: 2, w: 90, h: 28), spot: Data("a picture".utf8)
		))
		#expect(now.right == Right(of: "3", names: ["Priya Nair"]))
		#expect(now.aim == Aim(id: 9, x: 412, y: 300, toX: 690, toY: 360) && now.waits == Waits(who: "Max", app: "Blender"))
		#expect(now.apps == [App(name: "Mail", may: true, since: "2026-12-24", sees: true, seen: true)])
		#expect(now.alone == Alone(watches: [Setting(id: "w1", name: "Export", text: "Mail, every minute, last look 10:41")], times: [Setting(id: "s1", name: "Report", text: "next today at 17:00, with Max")], after: true, stays: true) && now.left == .quiet)
		#expect(now.hour == Hour(minutes: 60, moments: true) && now.asks == Asks(way: .full, until: 1_798_536_000_000))
		#expect(now.homes == [Home(id: "2", is: "Acme, in Chrome", said: ["open my tasks", "what is due today"])])
		#expect(now.models == Models(
			hears: Work(by: "gateway", model: "whisper-1", ms: 640, why: "Your gateway does not answer", who: [
				Who(id: "here", name: "Whisper small", says: "264 MB", here: true),
				Who(id: "here", name: "Whisper large v3 turbo", says: "437 of 874 MB", here: true, of: "ggerganov/whisper.cpp/ggml-large-v3-turbo-q8_0.bin", gets: true, comes: true, failed: true, page: "https://huggingface.co/ggerganov/whisper.cpp", licence: "mit"),
				Who(id: "sarvam", name: "Sarvam AI", says: "22 Indian languages", models: ["saaras:v4"], others: ["bulbul:v4"], voices: [AVoice(id: "a", name: "b", of: "c")], voiced: true, key: true, last: "3f2a"),
				Who(id: "gateway", name: "Your gateway", says: "LiteLLM", wants: "Address", where: "https://gateway.example.com", at: true),
			]),
			decides: Work(by: "rules", model: "small", ms: 210, why: "it is locked", who: [Who(id: "rules", name: "Rules only", says: "No model", here: true, of: "a/b.bin", gets: true, comes: true, failed: true, page: "https://huggingface.co/a", licence: "mit", models: ["small"], others: ["large"], voices: [AVoice(id: "a", name: "b", of: "c")], voiced: true, key: true, last: "9c1e", wants: "Account ID", where: "a1", at: true)]),
			says: Work(by: "elevenlabs", model: "eleven_v4 x7", ms: 420, why: "there is no credit left", who: [
				Who(id: "here", name: "Voices of macOS", says: "Rishi for English", here: true),
				Who(id: "elevenlabs", name: "ElevenLabs", says: "Multilingual v2", of: "a/b.bin", gets: true, comes: true, failed: true, page: "https://huggingface.co/a", licence: "mit", models: ["eleven_v4"], others: ["scribe_v2"], voices: [AVoice(id: "x7", name: "Sam’s own", of: "eleven_v4")], voiced: true, key: true, last: "77ab", wants: "Account", where: "a1", at: true),
			]), reads: true,
			speaks: ["en-IN", "ta-IN"], languages: [Language(code: "en-IN", name: "English (India)"), Language(code: "ta-IN", name: "Tamil")], names: true, known: [Known(name: "Meenakshi", fixed: "2026-12-30", times: 12), Known(name: "Aruvi")], spells: true, unknown: "“Yes” is an answer or a number.",
			try: Try(for: .hears, by: "sarvam", model: "saaras:v4", went: .late, title: "Open Slack", text: "Heard in 1.4 s.", do: "mic"), shelf: true,
			look: Search(for: .hears, text: "a/b", went: .well, why: "It has PyTorch files.", unknown: true, names: ["a/b"], with: "whisper", of: "a/b/ggml-model.bin", does: "hearing, in Tamil", size: "1.5 GB", licence: "cc-by-nc-4.0", home: true, page: "https://huggingface.co/a/b", files: [.init(id: "a/b/ggml-model.bin", name: "ggml-model.bin", size: "1.5 GB")])
		))
	}

	@Test func howTheSmallModelComes() {
		#expect(Coming(got: 412, of: 812).says == "A small model is on its way: 412 of 812 MB. You can type meanwhile.")
		#expect(Coming(got: 412, of: 812, waits: true).says == "A small model is on its way: 412 of 812 MB. It goes on by itself once the network is back.")
		#expect(Coming(many: 2, got: 412, of: 1076).says == "Two small models are on their way: 412 of 1,076 MB. You can type meanwhile.")
		#expect(Coming(why: "there is not enough room on the disk", without: "You can type.").says == "A small model did not come: there is not enough room on the disk. It is tried again in an hour. You can type.")
		#expect(Coming(why: "it is broken").says == "A small model did not come: it is broken. It is tried again in an hour.")
	}

	@Test func whatTheyDoIsWrittenAsItIsHeard() throws {
		let does = [
			Does(.say, text: "make it Saturday", ask: 8, ms: 900), Does(.answer, yes: true, ask: 8, ms: 900), Does(.answer, yes: false, ask: 8, ms: 900), Does(.answer, yes: false, later: true, ask: 8, ms: 900),
			Does(.again), Does(.stop), Does(.stop, text: "r8 1"), Does(.link, text: "openarity.example.com"), Does(.unlink), Does(.forget), Does(.allow), Does(.may, yes: true), Does(.app, text: "Slack", yes: true), Does(.sees, text: "Blender", yes: true), Does(.home, text: "Notes", by: "2"), Does(.home, by: "2"), Does(.asks, text: "auto"), Does(.asks, text: "full", yes: true), Does(.keeps, text: "60"), Does(.forgets), Does(.moments, yes: true), Does(.watches, yes: true, by: "w1"), Does(.begins, yes: true, by: "s1"), Does(.after, yes: true), Does(.leave), Does(.back), Does(.pictures),
			Does(.hear, yes: true), Does(.hear), Does(.mic),
			Does(.pick, text: "saaras:v4", by: "sarvam", for: .hears), Does(.try, text: "saaras:v4", yes: true, by: "sarvam", for: .hears), Does(.try),
			Does(.has, by: "sarvam"), Does(.key, by: "sarvam", key: "3f2a"), Does(.where, text: "https://gateway.example.com", by: "gateway"), Does(.speak, text: "en-IN ta-IN"), Does(.names, yes: true),
			Does(.read, yes: true), Does(.read, yes: false), Does(.hush),
			Does(.know, text: "Meenakshi", yes: true), Does(.know, text: "Meenakshi", yes: false), Does(.spell, yes: true), Does(.spell, yes: false), Does(.right, text: "Ask Meenakshi", yes: false, by: "3"), Does(.right, text: "Ask Meenakshi", yes: true, by: "3", names: ["Meenakshi"]),
			Does(.look, text: "whisper tamil", for: .hears), Does(.get, text: "a/b/ggml-model.bin", for: .hears), Does(.drop, text: "a/b/ggml-model.bin", for: .hears),
		]
		let read = { (line: Data) in try JSONSerialization.jsonObject(with: line) as? [String: AnyHashable] }
		let want = try String(contentsOf: Self.shared.appending(path: "does.jsonl"), encoding: .utf8).split(separator: "\n").map { try read(Data($0.utf8)) }
		#expect(try does.map { try read(JSONEncoder().encode($0)) } == want)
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
		let b = try Beneath(#"[ -f was ] && { while [ ! -f go ]; do sleep 0.02; done; echo '{"allowed":true,"may":false,"talk":[],"apps":[]}'; cat > told; exit; }"# + "\ntouch was\n" +
			#"echo '{"allowed":true,"may":true,"busy":true,"talk":[],"apps":[],"ask":{"id":1,"title":"Send it?","yes":"Send","no":"No"}}'; read line; exit 1"#)
		b.core.start()
		await b.until("it asks") { b.core.shows.ask != nil }
		b.core.does(Does(.stop)) // at which this one dies
		await b.until("it asks no more, with nobody there to say so") { b.core.shows.ask == nil && !b.core.shows.busy }
		#expect(b.core.shows.may) // the new one has told nothing yet
		try "".write(to: b.folder.appending(path: "go"), atomically: true, encoding: .utf8)
		await b.until("another goes on") { b.core.begun && !b.core.shows.may }
		#expect(b.file("starts") == "x\nx\n" && !b.core.broken)
		b.core.stop()
	}

	/// macOS lets a program take pictures from its next start on. So it is started again once it
	/// may, and not while somebody is at work.
	@Test func itStartsAgainOnceItMayTakePictures() async throws {
		Core.asksEach = .milliseconds(20)
		let b = try Beneath(#"[ "$1" = sees ] && { echo x >> asked; [ -f may ]; exit; }"# + "\necho x >> runs\n" +
			#"[ -f done ] || echo '{"allowed":true,"may":true,"busy":true,"talk":[],"apps":[]}'; while read line; do [ -f done ] && echo '{"allowed":true,"may":true,"talk":[],"apps":[]}'; done"#)
		b.core.start()
		await b.until("it runs") { b.core.shows.busy }
		b.core.does(Does(.pictures))
		await b.until("it is asked again and again") { b.file("asked").count > 4 }
		#expect(b.file("runs") == "x\n")
		try "".write(to: b.folder.appending(path: "may"), atomically: true, encoding: .utf8)
		try await Task.sleep(for: .milliseconds(300))
		#expect(b.file("runs") == "x\n") // they are at work
		try "".write(to: b.folder.appending(path: "done"), atomically: true, encoding: .utf8)
		b.core.does(Does(.may, yes: true)) // at which it says that nobody is
		await b.until("it runs anew") { b.file("runs") == "x\nx\n" }
		b.core.stop()
	}

	/// They quit. Nothing is on show while it goes on, also where the program beneath died meanwhile, until
	/// something is to be seen, or there is nothing to go on for.
	@Test func itGoesOnWithNothingOnShow() async throws {
		let b = try Beneath(#"says() { echo '{"allowed":true,"may":true,"talk":[],"apps":[],"alone":{"watches":[],"times":[],"after":true,"stays":true}'"$1"'}'; }; echo "$*" >> runs; "# +
			#"[ "$2" = quiet ] && says ',"left":"quiet"' || says; while read line; do case $line in *leave*) says ',"left":"quiet"';; *back*) says;; *stop*) exit 1;; *may*) says ',"left":"over"';; esac; done"#)
		var shown: [Bool] = [], ended = 0
		let q = Quitting(model: Model(core: b.core), shows: { shown.append($0) }, ends: { ended += 1 })
		b.core.start()
		await b.until("it stands") { b.core.shows.alone?.stays == true }
		#expect(!q.back()) // it is open
		q.quit()
		await b.until("nothing is on show") { shown == [false] }
		b.core.does(Does(.stop)) // at which the program beneath dies
		await b.until("another goes on as that did") { b.file("runs") == "run\nrun quiet\n" && b.core.begun }
		#expect(shown == [false] && ended == 0)
		#expect(q.back())
		await b.until("they opened it") { shown == [false, true] }
		q.quit()
		await b.until("they quit it again") { shown == [false, true, false] }
		b.core.does(Does(.may))
		await b.until("there is nothing to go on for") { ended == 1 }
		b.core.stop()
	}

	/// With nothing to go on for, or nobody beneath who answers, it ends.
	@Test func quittingEndsIt() async throws {
		Quitting.patience = .milliseconds(200)
		defer { Quitting.patience = .seconds(5) }
		for stays in [false, true] {
			let b = try Beneath(#"echo '{"allowed":true,"may":true,"talk":[],"apps":[],"alone":{"watches":[],"times":[],"after":true,"stays":\#(stays)}}'; cat > told"#)
			var ended = 0
			let q = Quitting(model: Model(core: b.core), shows: { _ in }, ends: { ended += 1 })
			b.core.start()
			await b.until("it stands") { b.core.shows.alone != nil }
			q.quit()
			#expect(ended == (stays ? 0 : 1))
			await b.until("it ends") { ended == 1 }
			#expect(b.file("told").contains("leave") == stays)
			b.core.stop()
		}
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
		#expect(Model(core: Core(program: URL(filePath: "/nowhere"))).card == .rest) // nobody has told anything yet
		#expect(model { $0.talk = [said] }.card == .talk([said], busy: false))
		#expect(model { $0.busy = true }.card == .talk([], busy: true))
		let waits = Waits(who: "Max", app: "Blender")
		#expect(model { $0.talk = [said]; $0.busy = true; $0.waits = waits }.card == .waits(waits))
		#expect(model { $0.busy = true; $0.waits = waits; $0.ask = ask }.card == .ask(ask))
		#expect(model { $0.talk = [said]; $0.waits = waits }.card == .talk([said], busy: false)) // nobody goes on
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

	@Test func whatIsToldOnceStaysUntilPutAway() {
		let m = model { $0.talk = [Entry(id: 4, kind: .note, text: "Kept.", do: "told")] }
		m.puts(away: 4) // its time is up
		#expect(m.card != .rest)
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
		#expect(told[0]["do"] as? String == "say" && told[0]["text"] as? String == "make it Saturday" && told[0]["ask"] as? Int == 7 && told[0]["ms"] as? Int == 0) // it was on show nowhere yet
		#expect(told[1]["do"] as? String == "answer" && told[1]["yes"] as? Bool == true && (told[1]["ms"] as? Int ?? 0) >= 120)
		b.core.stop()
	}

	/// They began to type before they were asked: that is no answer.
	@Test func aLineFromBeforeIsNoAnswer() async throws {
		let b = try Beneath(#"echo '{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[],"apps":[]}'; while [ ! -f ask ]; do sleep 0.02; done; echo '{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[],"apps":[],"ask":{"id":7,"title":"Send it?","yes":"Send","no":"No"}}'; cat > told"#)
		b.core.start()
		await b.until("it begins") { b.core.begun }
		let m = Model(core: b.core)
		m.type()
		m.draft = "yes, and call Dana"
		m.began()
		try "".write(to: b.folder.appending(path: "ask"), atomically: true, encoding: .utf8)
		await b.until("it asks") { b.core.shows.ask != nil }
		m.says()
		await b.until("it is told") { !b.file("told").isEmpty }
		#expect(b.file("told").contains("call Dana") && !b.file("told").contains("ask"))
		b.core.stop()
	}

	/// What was heard stands in the line, and what they make of it goes out in its place, with the
	/// names that they saw and want to be known.
	@Test(arguments: [true, false]) func whatWasHeardWrongIsPutRight(remembers: Bool) async throws {
		let now = #""linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[{"id":3,"kind":"said","text":"Ask me, Naxi","aloud":true}],"apps":[]"#
		let b = try Beneath("echo '{\(now)}'; read line; echo \"$line\" > told; echo '{\(now),\"right\":{\"of\":\"3\",\"names\":[\"Meenakshi\"]}}'; cat >> told")
		b.core.start()
		await b.until("it is on show") { !b.core.shows.talk.isEmpty }
		let m = Model(core: b.core)
		m.puts(right: b.core.shows.talk[0])
		#expect(m.typing && m.draft == "Ask me, Naxi" && m.newNames.isEmpty)
		await b.until("a name is new") { m.newNames == ["Meenakshi"] }
		m.draft = "Ask Meenakshi"
		m.writes()
		m.remembers = remembers
		m.says()
		#expect(!m.typing && m.rights == nil && m.newNames.isEmpty)
		m.type()
		m.draft = "hello" // is no correction any more
		m.writes()
		m.says()
		await b.until("all is told") { b.file("told").split(separator: "\n").count == 4 }
		let told = b.file("told").split(separator: "\n").compactMap { try? JSONSerialization.jsonObject(with: Data($0.utf8)) as? [String: AnyHashable] }
		var sent: [String: AnyHashable] = ["do": "right", "text": "Ask Meenakshi", "yes": true, "by": "3"]
		if remembers { sent["names"] = ["Meenakshi"] }
		#expect(told == [
			["do": "right", "text": "Ask me, Naxi", "yes": false, "by": "3"], ["do": "right", "text": "Ask Meenakshi", "yes": false, "by": "3"], sent,
			["do": "say", "text": "hello"],
		])
		b.core.stop()
	}

	/// What did not go out has more around it on show than what was heard.
	@Test func onlyWhatWasHeardStandsInTheLine() {
		let m = model()
		m.puts(right: Entry(id: 6, kind: .note, text: "“Swedish.” did not sound like it was for your agents.", do: "say", of: "Swedish."))
		#expect(m.draft == "Swedish.")
	}

	/// How long they had read a question as they began to type is told with what they type.
	@Test func aLineTellsWhatTheyHadRead() async throws {
		let b = try Beneath(#"echo '{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[],"apps":[],"ask":{"id":7,"title":"Send it?","yes":"Send","no":"No"}}'; cat > told"#)
		b.core.start()
		await b.until("it asks") { b.core.shows.ask != nil }
		let m = Model(core: b.core), since = ContinuousClock.now
		m.shows(7)
		try await Task.sleep(for: .milliseconds(120))
		m.type()
		m.draft = "yes"
		m.began()
		let read = Int((ContinuousClock.now - since) / .milliseconds(1))
		try await Task.sleep(for: .milliseconds(100)) // which they take to type it
		m.says()
		await b.until("it is told") { !b.file("told").isEmpty }
		let told = try JSONSerialization.jsonObject(with: Data(b.file("told").utf8)) as? [String: Any]
		#expect(told?["ask"] as? Int == 7 && (120 ... read).contains(told?["ms"] as? Int ?? 0))
		b.core.stop()
	}

	/// The program beneath is down for a moment. What they type then is not gone.
	@Test func aLineWaitsForSomebodyToHearIt() async throws {
		let b = try Beneath(#"[ -f was ] && { echo '{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[],"apps":[]}'; cat > told; exit; }; touch was; exit 1"#)
		let m = Model(core: b.core)
		m.draft = "Reply to Priya"
		m.says() // before it runs at all
		b.core.start()
		m.says() // and before it told how things stand
		#expect(m.draft == "Reply to Priya")
		await b.until("it is down") { b.file("starts") == "x\n" && !b.core.begun }
		try await Task.sleep(for: .milliseconds(200))
		m.says()
		#expect(m.draft == "Reply to Priya")
		await b.until("another goes on") { b.core.begun }
		m.says()
		#expect(m.draft.isEmpty)
		await b.until("it is told") { b.file("told").contains("Reply to Priya") }
		b.core.stop()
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

	/// All of a drag is in it, whichever way it goes.
	@Test func whereItClicksIsInTheRing() {
		#expect(Spot.box(Aim(id: 1, x: 100, y: 50)) == Box(x: 74, y: 24, w: 52, h: 52))
		#expect(Spot.box(Aim(id: 1, x: 300, y: 50, toX: 100, toY: 90)) == Box(x: 74, y: 24, w: 252, h: 92))
	}

	@Test func whatAgentsWriteIsSet() {
		let set = Answer.set("## Plan\n- **two** left\n  * see [it](https://example.com)\n1 < 2 _a_b")
		#expect(String(set.characters) == "Plan\n• two left\n  • see it\n1 < 2 _a_b")
		#expect(set.runs.first?.inlinePresentationIntent == .stronglyEmphasized) // a heading
		#expect(set.runs.contains { $0.link == URL(string: "https://example.com") })
		let runs = Answer.set("[tidy](shortcuts://run-shortcut?name=x) [it](file:///Applications/Mail.app) [up](up) [to Sam](mailto:sam@example.com)")
		#expect(String(runs.characters) == "tidy it up to Sam")
		#expect(runs.runs.compactMap(\.link) == [URL(string: "mailto:sam@example.com")])
	}

	/// What is between fences is a program or the like, and no mark in it is one.
	@Test func whatIsFencedStandsAsItIs() {
		let set = Answer.set("Run:\n\n```sh\n# all\n- *x* [a](https://example.com)\n\n```\nThen *wait*.")
		#expect(String(set.characters) == "Run:\n\n# all\n- *x* [a](https://example.com)\n\nThen wait.")
		#expect(set.runs.compactMap(\.link).isEmpty)
		#expect(String(Answer.set("```npm i``` installs *it*").characters) == "npm i installs it")
	}

	/// A link that is written as one address and leads to another shows where it leads.
	@Test func aLinkSaysWhereItLeads() {
		let set = { String(Answer.set($0).characters) }
		#expect(set("see [https://bank.example.com](https://evil.example/x), ok") == "see https://evil.example/x, ok")
		#expect(set("[www.bank.example](https://evil.example)") == "https://evil.example")
		#expect(set("[https://example.com/long](https://example.com/a?b=c) and [the plan](https://evil.example)") == "https://example.com/long and the plan")
		#expect(set("[https://**bank**.example](https://evil.example)") == "https://evil.example")
		#expect(set("[Bank.example.com/login](https://evil.example)") == "https://evil.example")
		#expect(set("[example.com](https://www.example.com/a) [report.pdf](https://files.example.com/7) [v1.2](https://example.com)") == "example.com report.pdf v1.2")
	}

	/// Who gets it, and what goes along, stands apart from a text that may say anything.
	@Test func whoGetsItStandsApart() {
		let text = Ask.Part(text: "Hi,\nto boss@example.com"), to = Ask.Part(what: "to", text: "eve@example.com"), also = Ask.Part(what: "also", text: "Everyone: on")
		let all = Along(parts: [text, to, also])
		#expect(all.named == [to, also] && all.text == [text])
	}

	/// What is left out of a text is said beneath it, where no long one pushes it out of sight.
	@Test func whatIsLeftOutIsSaid() async throws {
		let high = { (small: String?) in
			let ask = Ask(id: 2, title: "May I?", body: [.init(text: String(repeating: "A line of it.\n", count: 40))], small: small, yes: "Yes", no: "No")
			let u = Unseen(Question(model: self.model(), ask: ask).fixedSize(), in: NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false))
			defer { u.panel.orderOut(nil) }
			try await Task.sleep(for: .milliseconds(200))
			return u.view.fittingSize.height
		}
		let without = try await high(nil), with = try await high("Some of it is shortened. All of it is on the dashboard.")
		#expect(with > without + 20)
	}

	/// An answer is one while its agent's tools go on behind it, and stays one after that, until
	/// the agent does or is told something new.
	@Test func whatIsAnAnswer() {
		let said = Entry(id: 1, kind: .said, text: "What did she write?"), step = Entry(id: 2, kind: .step, text: "Pressed “Reply”"), answer = Entry(id: 3, kind: .agent, text: "Yes."), note = Entry(id: 4, kind: .note, text: "It is off.")
		#expect(Talk.answered([said, step, answer], behind: true, was: false))
		#expect(Talk.answered([said, step, answer, note], behind: false, was: true))
		#expect(!Talk.answered([said, step, answer], behind: false, was: false)) // it may only have said what it does next
		#expect(!Talk.answered([said, answer, step], behind: false, was: true))
		#expect(!Talk.answered([said], behind: true, was: true))
	}

	/// All that the core may offer in a note has a button.
	@Test func eachOfferHasItsButton() {
		for (does, says) in ["may": "Switch it on", "allow": "Open System Settings", "app": "Allow Slack", "forget": "Forget it here", "mic": "Open System Settings", "pictures": "Open System Settings", "say": "Send it"] {
			let offers = Talk.offers(Entry(id: 1, kind: .note, text: "", do: does, of: "Slack"))
			#expect(offers?.says == says && offers?.does.do.rawValue == does)
		}
		#expect(Talk.offers(Entry(id: 1, kind: .note, text: "")) == nil)
	}

	/// They drag it by whatever is in it, and press what they do not drag.
	@Test func itIsDraggedByWhatIsInIt() async throws {
		let m = model(), panel = Panel(), u = Unseen(BubbleView(model: m).fixedSize(), in: panel)
		defer { panel.orderOut(nil) }
		try await Task.sleep(for: .milliseconds(200))
		await u.send(.leftMouseDown, 60, 20)
		await u.send(.leftMouseDragged, 62, 21) // a hand is never still
		#expect(panel.frame.origin == CGPoint(x: -20000, y: -20000))
		await u.send(.leftMouseUp, 62, 21)
		#expect(m.typing)
		m.stopTyping()
		try await Task.sleep(for: .milliseconds(100))
		await u.send(.leftMouseDown, 60, 20)
		await u.send(.leftMouseDragged, 90, 50)
		#expect(panel.frame.origin == CGPoint(x: -19970, y: -19970))
		await u.send(.leftMouseDragged, 70, 30) // seen from where it is now
		#expect(panel.frame.origin == CGPoint(x: -19960, y: -19960))
		await u.send(.leftMouseUp, 60, 20)
		#expect(!m.typing)
		await u.click(60, 20)
		#expect(m.typing)
		// In the line they type in, a drag is for its text.
		u.fits()
		let held = stride(from: CGFloat(2), to: u.view.bounds.height, by: 2).map { panel.holds(CGPoint(x: 60, y: $0)) }
		#expect(held.contains(false) && held.first == true && held.last == true)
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
		let grows = { (at: CGPoint) in // from where they drag it to
			b.fit(CGSize(width: 200, height: 40))
			b.panel.setFrameOrigin(at)
			let there = b.panel.frame
			b.fit(CGSize(width: 322, height: 180))
			return (there, b.panel.frame)
		}
		var (there, now) = grows(CGPoint(x: room.midX + 10, y: room.midY + 10)) // upper right, away from the edges
		#expect(now.maxX == there.maxX && now.maxY == there.maxY)
		(there, now) = grows(CGPoint(x: room.minX + 30, y: room.minY + 30)) // lower left
		#expect(now.origin == there.origin)
		(there, now) = grows(CGPoint(x: room.maxX - 50, y: room.minY - 20)) // half out of it
		#expect(!room.contains(there) && room.contains(now))
		#expect(!b.panel.canBecomeKey) // it takes no keyboard as long as they do not type
		UserDefaults.standard.removeObject(forKey: "BubblePlace")
	}

	@Test func theMenuSaysHowThingsStand() {
		let title = { (broken: Bool, change: (inout Shows) -> Void) in
			var now = Shows()
			(now.linked, now.allowed, now.may) = (Linked(server: "s", team: "Acme"), true, true)
			change(&now)
			return MenuState(now: now, broken: broken).title
		}
		#expect(title(false) { _ in } == "Ready")
		#expect(title(true) { _ in } == "Openarity stopped")
		#expect(title(false) { $0.busy = true } == "An agent is at work")
		#expect(title(false) { $0.may = false } == "Agents can’t use this Mac")
		#expect(title(false) { $0.linked = nil } == "Not linked yet")
		#expect(title(false) { $0.voice = Voice(on: true) } == "It hears you")
		#expect(title(false) { $0.voice = Voice(on: true); $0.busy = true } == "An agent is at work")
		#expect(title(false) { $0.voice = Voice(on: false) } == "Ready")
	}

	/// The menu mutes it, and only where something hears them.
	@Test func theMenuMutesIt() {
		let items = { (change: (inout Shows) -> Void) in Menu(model: self.model(change), ends: {}) {}.items().map(\.title) }
		#expect(!items { _ in }.contains { $0 == "Mute" || $0 == "Unmute" })
		#expect(items { $0.voice = Voice(on: true) }.contains("Mute"))
		#expect(items { $0.voice = Voice(on: false) }.contains("Unmute"))
		let unmute = { (comes: Bool) in Menu(model: self.model { $0.voice = Voice(on: false, comes: comes) }, ends: {}) {}.items().first { $0.title == "Unmute" } }
		#expect(unmute(false)?.isEnabled == true && unmute(true)?.isEnabled == false) // nothing hears them before it is there
	}

	/// Where something goes on after they quit, the menu says so, and has a way to end all of it.
	@Test func theMenuSaysWhatQuittingLeaves() {
		let items = { (stays: Bool) in
			Menu(model: self.model { $0.alone = Alone(watches: [], times: [], stays: stays) }, ends: {}) {}.items().map(\.title).filter { $0.hasPrefix("Quit") }
		}
		#expect(items(false) == ["Quit Openarity"])
		#expect(items(true) == ["Quit, keep watching", "Quit and stop watching"])
	}

	/// How wide the bubble is once it is drawn as it should be, which takes a while on a busy Mac.
	private func drawn(_ b: Beneath, _ u: Unseen<some View>, _ is: (CGFloat) -> Bool) async throws -> CGFloat {
		await b.until("it is drawn so") {
			u.fits()
			return `is`(u.view.fittingSize.width)
		}
		try await Task.sleep(for: .milliseconds(100))
		return u.view.fittingSize.width
	}

	/// A click on the microphone has it hear them, and the next one mutes it. A click on the
	/// words beside it opens the line.
	@Test func theMicrophoneIsAButton() async throws {
		let b = try Beneath(#"say() { echo '{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[],"apps":[],"voice":{"on":'$1'}}'; }; say false; while read line; do echo "$line" >> told; case $line in *true*) say true;; *hear*) say false;; esac; done"#)
		b.core.start()
		await b.until("it begins") { b.core.begun }
		let m = Model(core: b.core), panel = Panel(), u = Unseen(BubbleView(model: m).fixedSize(), in: panel)
		defer { panel.orderOut(nil) }
		let muted = try await drawn(b, u) { $0 > 100 }
		await u.click(muted - 21, 21)
		await b.until("it hears them") { b.core.shows.voice?.on == true }
		let hears = try await drawn(b, u) { $0 < muted - 10 }
		await u.click(hears - 21, 21)
		await b.until("it is muted") { b.core.shows.voice?.on == false }
		let told = b.file("told").split(separator: "\n").compactMap { try? JSONSerialization.jsonObject(with: Data($0.utf8)) as? [String: Any] }
		#expect(told.map { $0["do"] as? String } == ["hear", "hear"] && told.map { $0["yes"] as? Bool } == [true, false] && !m.typing)
		_ = try await drawn(b, u) { $0 == muted }
		await u.click(40, 21)
		#expect(m.typing)
		b.core.stop()
	}

	/// Nobody is heard any more once they lock their screen, let their Mac sleep, or somebody
	/// else uses it. The centers are our own: other apps go by those of macOS too.
	@Test func whoeverLeavesIsNotHeard() async throws {
		for (name, everywhere) in [(NSWorkspace.willSleepNotification, false), (NSWorkspace.sessionDidResignActiveNotification, false), (Notification.Name("com.apple.screenIsLocked"), true)] {
			let b = try Beneath(#"say() { echo '{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[],"apps":[],"voice":{"on":'$1'}}'; }; say true; while read line; do echo "$line" >> told; say false; done"#)
			b.core.start()
			await b.until("it hears them") { b.core.shows.voice?.on == true }
			let work = NotificationCenter(), all = NotificationCenter()
			let leaving = Leaving(model: Model(core: b.core), work: work, all: all)
			(everywhere ? work : all).post(name: name, object: nil) // where nobody says it
			(everywhere ? all : work).post(name: name, object: nil)
			await b.until("it is muted") { b.core.shows.voice?.on == false }
			(everywhere ? all : work).post(name: name, object: nil) // it may be about to hear them
			await b.until("it is told again") { b.file("told").split(separator: "\n").count == 4 }
			#expect(b.file("told").split(separator: "\n").allSatisfy { $0.contains("hear") && $0.contains("false") || $0.contains("hush") }) // nor do they hear what is read out
			withExtendedLifetime(leaving) { b.core.stop() }
		}
	}

	/// macOS tells an app that is not in front of a locked screen only later, unless that says
	/// otherwise. This one is never in front. The name is one that nobody else goes by.
	@Test func itHearsOfALockedScreenAtOnce() async throws {
		let b = try Beneath(#"echo '{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[],"apps":[],"voice":{"on":true}}'; cat > told"#)
		b.core.start()
		await b.until("it hears them") { b.core.shows.voice?.on == true }
		let all = DistributedNotificationCenter.default(), was = all.suspended, locks = Notification.Name("io.github.laplacianai.openarity.test-\(UUID().uuidString)")
		let leaving = Leaving(model: Model(core: b.core), work: NotificationCenter(), all: all, locks: locks)
		all.suspended = true // as AppKit has it for an app that is not in front
		defer { all.suspended = was }
		all.postNotificationName(locks, object: nil)
		await b.until("it is muted") { b.file("told").contains("hear") }
		withExtendedLifetime(leaving) { b.core.stop() }
	}

	@Test func withNoTeamTheMicrophoneLinksFirst() {
		var opened = 0
		let m = model { $0.linked = nil; $0.voice = Voice(on: false) }
		m.opensStart = { opened += 1 }
		m.mutes()
		#expect(opened == 1)
		let none = model { $0.linked = nil }
		none.opensStart = { opened += 1 }
		none.mutes() // nothing hears them, so there is nothing to mute
		#expect(opened == 1)
	}

	/// How large the bubble is, while they talk or not.
	private func size(talks: Bool, _ change: (inout Shows) -> Void) async throws -> CGSize {
		let m = model { change(&$0); $0.voice = Voice(on: true, talks: talks, words: talks ? "make it Saturday" : "") }
		let u = Unseen(BubbleView(model: m).fixedSize(), in: NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false))
		defer { u.panel.orderOut(nil) }
		try await Task.sleep(for: .milliseconds(200))
		return u.view.fittingSize
	}

	/// What they say is in sight in each of the bubble's states.
	@Test func whatTheySayIsInSight() async throws {
		for change: (inout Shows) -> Void in [
			{ $0.busy = true }, { $0.ask = Ask(id: 2, title: "Send it?", yes: "Send", no: "No") }, { $0.lost = true },
			{ $0.ask = Ask(id: 2, title: "Let agents use Mail?", yes: "Allow Mail", no: "Not now", app: "Mail") }, { $0.talk = [Entry(id: 1, kind: .agent, text: "Done.")] },
		] {
			let without = try await size(talks: false, change), with = try await size(talks: true, change)
			#expect(with.height > without.height + 15)
		}
		let quiet = try await size(talks: false) { _ in }, talks = try await size(talks: true) { _ in }
		#expect(talks.width > quiet.width + 20 && talks.height == quiet.height) // while nothing goes on it stays as high
	}
}

/// A tap on the right ⌥ mutes it. Whoever types with that key does something else.
@Suite struct ATapOnTheKey {
	private func tap(_ moves: [(key: Int, held: NSEvent.ModifierFlags, at: TimeInterval)], types: Bool = false) -> Bool {
		var tap = Keys.Tap(), was = false
		for m in moves {
			was = tap.changed(key: m.key, held: m.held, at: m.at) || was
			if types { tap.other() }
		}
		return was
	}

	@Test func whatIsOne() {
		let right = 61, left = 58, shift = 56
		#expect(tap([(right, .option, 0), (right, [], 0.2)]))
		#expect(tap([(right, [.option, .capsLock], 0), (right, .capsLock, 0.2)]))
		#expect(tap([(right, .option, 0), (right, [], 2), (right, .option, 3), (right, [], 3.1)])) // the second time
		#expect(!tap([(right, .option, 0), (right, [], 0.5)])) // held
		#expect(!tap([(left, .option, 0), (left, [], 0.2)]))
		#expect(tap([(left, .option, 0), (left, [], 0.2), (right, .option, 1), (right, [], 1.1)])) // after which the right one counts
		#expect(!tap([(right, .option, 0), (right, [], 0.2)], types: true)) // ⌥ e, for an accent
		#expect(!tap([(shift, .shift, 0), (right, [.shift, .option], 0.1), (right, .shift, 0.2)]))
		#expect(!tap([(right, .option, 0), (shift, [.shift, .option], 0.1), (shift, .option, 0.15), (right, [], 0.2)]))
		#expect(!tap([(left, .option, 0), (right, .option, 0.1), (right, .option, 0.2)])) // the other one is down still
	}

	/// After ⌥ and a letter the key goes up, and the next tap counts again.
	@Test func itBeginsAnew() {
		var tap = Keys.Tap()
		_ = tap.changed(key: 61, held: .option, at: 0)
		tap.other()
		let typed = tap.changed(key: 61, held: [], at: 0.1), up = tap.down
		_ = tap.changed(key: 61, held: .option, at: 1)
		let tapped = tap.changed(key: 61, held: [], at: 1.1)
		#expect(!typed && !up && tapped && !tap.down)
	}
}

@MainActor @Suite struct TheSettings {
	/// The hands know an app by the name macOS shows, which is not always that of its file.
	@Test func anAppHasTheNameThatIsShown() throws {
		#expect(Apps.name(of: URL(filePath: "/System/Applications/Mail.app")) == FileManager.default.displayName(atPath: "/System/Applications/Mail.app"))
		let folder = FileManager.default.temporaryDirectory.appending(path: "Two.words-\(UUID().uuidString.prefix(4)).app")
		try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
		defer { try? FileManager.default.removeItem(at: folder) }
		#expect(Apps.name(of: folder) == String(folder.lastPathComponent.dropLast(4)))
	}

	@Test func aDayIsTheSameEverywhere() {
		defer {
			unsetenv("TZ")
			NSTimeZone.resetSystemTimeZone()
		}
		for zone in ["Pacific/Honolulu", "Asia/Kolkata", "Pacific/Kiritimati"] {
			setenv("TZ", zone, 1)
			NSTimeZone.resetSystemTimeZone()
			#expect(TimeZone.current.identifier == zone)
			#expect(Apps.day("2026-12-24").contains("24"), "in \(zone)")
		}
		#expect(Apps.day("long ago") == "long ago")
	}

	/// The second switch, for the window's picture, is there once they may use the app.
	@Test func whoseWindowIsSeenIsSaid() async throws {
		var high: [CGFloat] = []
		for may in [false, true] {
			var now = Shows()
			(now.allowed, now.may, now.apps) = (true, true, [App(name: "Mail", may: may, since: "2026-12-24")])
			let u = Unseen(Apps(model: Model(core: Core(shows: now))).frame(width: 480), in: NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false))
			defer { u.panel.orderOut(nil) }
			try await Task.sleep(for: .milliseconds(200))
			high.append(u.view.fittingSize.height)
		}
		#expect(high[1] > high[0] + 15)
		let new = App(name: "Mail", may: true, since: ""), no = App(name: "Mail", may: true, since: "", sees: false, seen: true)
		#expect(Apps.sees(new, .ask) == "They may see its window. Not needed so far")
		#expect(Apps.sees(new, .auto) == "They may see its window, without a question")
		#expect(Apps.sees(no, .full) == "They may see its window")
		#expect(!Apps.seen(new, .ask) && Apps.seen(new, .auto) && Apps.seen(new, .full))
		#expect(!Apps.seen(no, .ask) && !Apps.seen(no, .auto) && !Apps.seen(no, .full))
	}

	/// One click asks, and another does it.
	@Test func signingOutIsAskedFirst() async throws {
		let b = try Beneath(#"echo '{"linked":{"server":"https://o.example.com","team":"Acme"},"allowed":true,"may":true,"talk":[],"apps":[]}'; cat > told"#)
		b.core.start()
		await b.until("it is linked") { b.core.shows.linked != nil }
		let u = Unseen(You(model: Model(core: b.core)).frame(width: 480), in: NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false))
		defer { u.panel.orderOut(nil) }
		try await Task.sleep(for: .milliseconds(200))
		let high = u.view.fittingSize.height
		await u.click(430, high - 24) // “Sign out…”, at the right of the first row
		#expect(b.file("told").isEmpty)
		u.fits()
		#expect(u.view.fittingSize.height > high + 40)
		await u.click(430, 24) // “Sign out”, at the right of the row that came
		await b.until("it is told") { b.file("told").contains("unlink") }
		b.core.stop()
	}
}

/// Who does the smaller jobs, as they choose it.
@MainActor @Suite struct WhoDoesTheSmallerJobs {
	static let gateway = Who(id: "gateway", name: "Your gateway", says: "LiteLLM", wants: "Address", at: true)
	static let sarvam = Who(id: "sarvam", name: "Sarvam AI", says: "22 Indian languages", models: ["saaras:v4"])
	static let cloudflare = Who(id: "cloudflare", name: "Cloudflare", says: "Clef", models: ["clef"], key: true, wants: "Account ID")

	@Test func theListInOneLine() {
		let all = ["Aruvi", "Meenakshi", "Tailscale", "Acme"].map { Known(name: $0) }
		#expect([0, 1, 2, 4].map { Names.says(Array(all.prefix($0))) } == ["None yet", "Aruvi", "Aruvi, Meenakshi", "Aruvi, Meenakshi and 2 more"])
	}

	@Test func howOftenANameWasWrittenRight() {
		#expect(Names.says(Known(name: "Aruvi")).isEmpty && Names.says(Known(name: "Aruvi", times: 0)).isEmpty)
		#expect(Names.says(Known(name: "Aruvi", times: 1)) == "put right once" && Names.says(Known(name: "Aruvi", times: 12)) == "put right 12 times")
		#expect(Names.says(Known(name: "Aruvi", fixed: "2026-12-30", times: 2)).hasSuffix(", put right 2 times") && Names.says(Known(name: "Aruvi", fixed: "2026-12-30")).hasPrefix("you corrected this on"))
	}

	@Test func whenANameWasAdded() {
		let all = ["Dr Aruvi", "Meenakshi"].map { Known(name: $0) }
		#expect(Names.has(all, "Dr. aruvi") && !Names.has(all, "Meena") && !Names.has(all, "Meenakshi") && !Names.has(all, nil) && !Names.has([], "Aruvi"))
	}

	@Test func whosePageItIs() {
		let all = [Who(id: "here", name: "Pocket TTS", says: "129 MB", here: true, of: "a/b.gguf"), Who(id: "here", name: "Voices of macOS", says: "Rishi", here: true), Self.sarvam]
		#expect(One.of(all, "here")?.name == "Voices of macOS" && One.of(all, "sarvam") == Self.sarvam && One.of(all, "none") == nil)
	}

	@Test func whatOpensOne() {
		#expect(!Draft().opens(Self.sarvam) && Draft(key: "k").opens(Self.sarvam))
		#expect(!Draft().opens(Self.cloudflare) && Draft(place: "a1").opens(Self.cloudflare)) // its key is kept
		#expect(!Draft(place: "a").opens(Self.gateway) && !Draft(model: "m").opens(Self.gateway) && Draft(place: "a", model: "m").opens(Self.gateway)) // which may want no key
	}

	/// It is asked which models it has as soon as that can be. A new one is there to choose
	/// then, and one that is in no list is there by its name.
	@Test func whichModelsOneHas() async throws {
		var there = Self.gateway
		#expect(!there.open && !Self.sarvam.open && Self.cloudflare.open)
		there.where = "https://gateway.example.com"
		#expect(there.open && !there.lists && Self.sarvam.lists)
		there.others = ["brand-new"]
		#expect(there.lists)
		for (id, asked) in [("typesafe", true), ("gateway", false)] {
			let b = try beneath()
			b.core.start()
			await b.until("it is there") { b.core.shows.models != nil }
			let m = Model(core: b.core)
			let u = page(m, One(model: m, job: .decides, id: id))
			defer { u.panel.orderOut(nil) }
			if asked { await b.until("it is asked") { b.file("told").contains("has") } }
			try await Task.sleep(for: .milliseconds(100))
			#expect(b.file("told").contains(id) == asked)
			b.core.stop()
		}
	}

	/// A voice stands after the model, which it is told with its usual name then.
	@Test func aVoiceStandsAfterItsModel() {
		let who = Who(id: "elevenlabs", name: "ElevenLabs", says: "", models: ["eleven_v2", "eleven_v4"])
		#expect(Draft().which(who) == "" && Draft(model: "eleven_v4").which(who) == "eleven_v4")
		#expect(Draft(voice: "x7").which(who) == "eleven_v2 x7" && Draft(model: "eleven_v4", voice: "x7").which(who) == "eleven_v4 x7")
	}

	/// Who reads answers out is listened to on a page of its own, also the one of macOS. The
	/// voice they chose last stands there, and a try is of that.
	@Test func whoReadsAnswersOut() async throws {
		let who = #"{"id":"here","name":"Voices of macOS","says":"Rishi for English","here":true},{"id":"elevenlabs","name":"ElevenLabs","says":"v2","models":["eleven_v2"],"voices":[{"id":"x7","name":"Sam’s own"}],"key":true}"#
		let b = try Beneath(#"echo '{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[{"id":3,"kind":"agent","text":"Priya waits."}],"apps":[],"voice":{"on":true},"models":{"decides":{"by":"","who":[]},"says":{"by":"elevenlabs","model":"eleven_v2 x7","who":[\#(who)]},"reads":true,"speaks":["en-IN"],"languages":[],"names":true}}'; cat > told"#)
		b.core.start()
		await b.until("it is there") { b.core.shows.models != nil }
		let m = Model(core: b.core)
		#expect(Jobs.says(b.core.shows.models!.says!) == "ElevenLabs, eleven_v2 x7")
		m.page = .job(.says)
		let list = page(m, Could(model: m, job: .says))
		try await Task.sleep(for: .milliseconds(200))
		await list.click(200, 25 + 48 + 16 + 24) // the one of macOS, above the list of the others
		#expect(m.page == .who("here", for: .says) && b.file("told").isEmpty)
		list.panel.orderOut(nil)
		let one = page(m, One(model: m, job: .says, id: "elevenlabs"))
		try await Task.sleep(for: .milliseconds(200))
		await one.click(50, 13 + 16) // “Listen”
		await b.until("it is told") { b.file("told").contains("try") }
		#expect(b.file("told").contains("eleven_v2 x7") && b.file("told").contains("says"))
		one.panel.orderOut(nil)

		#expect(m.card != .rest && !b.file("told").contains("hush"))
		m.enough(of: 3)
		await b.until("nobody hears more of it") { b.file("told").contains("hush") }
		#expect(m.card == .rest)
		b.core.stop()
	}

	/// Each is told once, and the key is nowhere here after that.
	@Test func whatTheyWroteIsTold() {
		var draft = Draft(key: "a key", place: "a1", model: "m")
		let first = draft.gives(to: Self.cloudflare)
		#expect(first == [Does(.where, text: "a1", by: "cloudflare"), Does(.key, by: "cloudflare", key: "a key"), Does(.has, by: "cloudflare")] && draft == Draft(place: "a1", model: "m"))
		#expect(!draft.told(Self.cloudflare)) // before it says so itself
		var known = Self.cloudflare
		known.where = "a1"
		#expect(draft.gives(to: known).isEmpty && draft.told(known))
		var other = Draft(key: "k", place: "a1")
		#expect(!other.told(known) && other.gives(to: known).count == 2 && other.told(known))
		draft.place = ""
		#expect(draft.gives(to: known) == [Does(.where, text: "", by: "cloudflare"), Does(.has, by: "cloudflare")])
	}

	@Test func whatIsSaidOfThem() {
		let here = Who(id: "here", name: "Whisper small", says: "264 MB", here: true), rules = Who(id: "rules", name: "Rules only", says: "No model", here: true)
		#expect(Jobs.says(Work(by: "here", who: [here])) == "Whisper small, on this Mac")
		#expect(Jobs.says(Work(by: "rules", who: [rules])) == "Rules only")
		#expect(Jobs.says(Work(by: "sarvam", who: [here, Self.sarvam])) == "Sarvam AI")
		#expect(Jobs.says(Work(by: "gateway", model: "whisper-1", who: [Self.gateway])) == "Your gateway, whisper-1")
		#expect(Jobs.says(Work(by: "", who: [])) == "nobody yet")
		#expect(Self.gateway.inside == "your gateway" && Self.sarvam.inside == "Sarvam AI")
		let all = [Language(code: "en-IN", name: "English (India)"), Language(code: "ta-IN", name: "Tamil")]
		let speaks = { Speaks.says(Models(hears: nil, decides: Work(by: "", who: []), speaks: $0, languages: all)) }
		#expect(speaks(["ta-IN"]) == "Tamil" && speaks(["en-IN", "ta-IN"]) == "English (India), with Tamil" && speaks(["xx"]) == "Choose one")
	}

	/// A program beneath that has the smaller jobs, and notes what it is told.
	private func beneath(by: String = "here", try is: String = "") throws -> Beneath {
		let who = #"{"id":"here","name":"qev 0.8B","says":"812 MB","here":true},{"id":"rules","name":"Rules only","says":"No model","here":true},{"id":"typesafe","name":"TypeSafe","says":"Jev","models":["jev-latest"],"key":true},{"id":"gateway","name":"Your gateway","says":"LiteLLM","wants":"Address","at":true}"#
		return try Beneath(#"echo '{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[],"apps":[],"models":{"decides":{"by":"\#(by)","who":[\#(who)]},"speaks":["en-IN"],"languages":[],"names":true\#(`is`)}}'; cat > told"#)
	}

	private func page(_ m: Model, _ view: some View) -> Unseen<some View> {
		Unseen(VStack(alignment: .leading, spacing: 16) { view }.frame(width: 478), in: NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false))
	}

	/// One that is here is chosen by a click. One that is not opens its page: it has to be
	/// tried first.
	@Test func aClickChoosesOne() async throws {
		let b = try beneath()
		b.core.start()
		await b.until("it is there") { b.core.shows.models != nil }
		let m = Model(core: b.core)
		m.page = .job(.decides)
		let u = page(m, Could(model: m, job: .decides))
		defer { u.panel.orderOut(nil) }
		try await Task.sleep(for: .milliseconds(200))
		await u.click(200, 25) // the last one
		#expect(m.page == .who("gateway", for: .decides) && b.file("told").isEmpty)
		await u.click(200, 163) // the last of those that are here: two rows, a title and a gap above it
		await b.until("it is told") { b.file("told").contains("pick") }
		#expect(b.file("told").contains("rules") && b.file("told").contains("decides"))
		b.core.stop()
	}

	/// Whom they tried and want to use does the job.
	@Test func whomTheyTriedIsUsed() async throws {
		let b = try beneath(try: #","try":{"for":"decides","by":"typesafe","went":"well","title":"It answers","text":"In 0.3 s."}"#)
		b.core.start()
		await b.until("it is there") { b.core.shows.models?.try != nil }
		let m = Model(core: b.core)
		m.page = .who("typesafe", for: .decides)
		let u = page(m, One(model: m, job: .decides, id: "typesafe"))
		defer { u.panel.orderOut(nil) }
		try await Task.sleep(for: .milliseconds(200))
		await u.click(410, 13 + 16) // “Use TypeSafe”, at the right of the last row
		await b.until("it is told") { b.file("told").contains("pick") }
		#expect(m.page == .job(.decides) && b.file("told").contains("typesafe"))
		b.core.stop()
	}

	/// One of several models of this Mac does a job, and the list shows which.
	@Test func whichOfThisMacDoesIt() {
		let own = Who(id: "here", name: "qev 0.8B", says: "812 MB", here: true), kev = Who(id: "here", name: "Kev 4B", says: "3.0 GB", here: true, of: "a/kev.gguf"), cloud = Who(id: "typesafe", name: "TypeSafe", says: "Jev")
		for (work, does) in [(Work(by: "here", who: []), "qev 0.8B"), (Work(by: "here", model: "a/kev.gguf", who: []), "Kev 4B"), (Work(by: "typesafe", model: "jev-2", who: []), "TypeSafe")] {
			#expect([own, kev, cloud].filter { $0.does(work) }.map(\.name) == [does])
		}
		#expect(Set([own, kev, cloud].map(\.row)).count == 3)
		#expect(Jobs.says(Work(by: "here", model: "a/kev.gguf", who: [own, kev, cloud])) == "Kev 4B, on this Mac")
	}

	/// By the words of its name another one is found.
	@Test func theWordsOfAName() {
		#expect(Finds.name("vasista22/whisper-tamil-medium") == "whisper tamil medium")
		#expect(Finds.name("https://huggingface.co/openai/whisper-large-v3/tree/main") == "whisper large v3")
		#expect(Finds.name("hf.co/openai/whisper-large-v3") == "whisper large v3")
		#expect(Finds.name("www.huggingface.co/openai/whisper-large-v3") == "whisper large v3")
		#expect(Finds.name("whisper tamil") == nil)
	}

	/// What runs here is got from its page, and its own page shows how it comes. Whoever leaves
	/// looks for nothing any more.
	@Test func whatWasFoundIsGot() async throws {
		let b = try beneath(try: #","shelf":true,"look":{"for":"decides","text":"a/kev","went":"well","of":"a/kev/kev.gguf","does":"small decisions","size":"3.0 GB"}"#)
		b.core.start()
		await b.until("it is there") { b.core.shows.models?.look != nil }
		let m = Model(core: b.core)
		m.page = .look(.decides)
		let u = Unseen(Settings(model: m).frame(width: 690, height: 430), in: NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false))
		defer { u.panel.orderOut(nil) }
		try await Task.sleep(for: .milliseconds(200))
		#expect(!b.file("told").contains("look"))
		let below = 8 + 22 + 16 + 36 + 16 + 42 + 28 + 28 + 28 // the way back, the field, and what is said of it
		await u.click(690 - 18 - 13 - 40, CGFloat(430 - below - 13 - 16)) // “Get it”
		await b.until("it is told") { b.file("told").contains("get") && b.file("told").contains("look") }
		#expect(m.page == .mine("a/kev/kev.gguf", for: .decides) && b.file("told").contains("kev.gguf"))
		b.core.stop()
	}

	/// One that they got does the job once they tried it, and goes only once they said so twice.
	@Test func oneOfTheirsIsTriedAndRemoved() async throws {
		let kev = #"{"id":"here","name":"Kev 4B","says":"3.0 GB","here":true,"of":"a/kev.gguf"}"#
		let b = try Beneath(#"echo '{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"talk":[],"apps":[],"models":{"decides":{"by":"here","who":[\#(kev)]},"speaks":["en-IN"],"languages":[],"names":true,"shelf":true,"try":{"for":"decides","by":"here","model":"a/kev.gguf","went":"well","title":"It answers","text":"In 0.3 s."}}}'; cat > told"#)
		b.core.start()
		await b.until("it is there") { b.core.shows.models?.try != nil }
		let m = Model(core: b.core)
		m.page = .mine("a/kev.gguf", for: .decides)
		let u = page(m, Mine(model: m, job: .decides, of: "a/kev.gguf"))
		defer { u.panel.orderOut(nil) }
		try await Task.sleep(for: .milliseconds(200))
		await u.click(478 - 13 - 40, 24) // “Remove it…”
		try await Task.sleep(for: .milliseconds(100))
		#expect(!b.file("told").contains("drop"))
		let last = u.view.fittingSize.height > 260 ? CGFloat(64) : 48
		await u.click(478 - 13 - 28, last + 16 + 13 + 16) // “Use it”, above that
		await b.until("it is told") { b.file("told").contains("pick") }
		#expect(m.page == .job(.decides) && b.file("told").contains("kev.gguf"))
		m.page = .mine("a/kev.gguf", for: .decides)
		await u.click(478 - 13 - 40, last / 2) // “Remove it”
		await b.until("it is told") { b.file("told").contains("drop") }
		#expect(m.page == .job(.decides))
		b.core.stop()
	}

	/// A key is gone for good once it is taken away, so they are asked first.
	@Test func takingAKeyAwayIsAskedFirst() async throws {
		let b = try beneath()
		b.core.start()
		await b.until("it is there") { b.core.shows.models != nil }
		let m = Model(core: b.core)
		let u = page(m, One(model: m, job: .decides, id: "typesafe"))
		defer { u.panel.orderOut(nil) }
		try await Task.sleep(for: .milliseconds(200))
		let high = u.view.fittingSize.height, key = high - 22 - 16 - 24 // the first row, below the way back
		await u.click(478 - 13 - 4 - 12, key) // the cross at its end
		u.fits()
		#expect(u.view.fittingSize.height > high + 40 && !b.file("told").contains("key"))
		await u.click(478 - 60, u.view.fittingSize.height - 22 - 16 - 48 - 24) // “Take it away”, in the row that came below it
		await b.until("it is told") { b.file("told").contains("key") }
		#expect(b.file("told").contains("typesafe"))
		b.core.stop()
	}

	/// Whoever leaves the page wants no try any more: the microphone is off then.
	@Test func leavingEndsATry() async throws {
		let b = try beneath(try: #","try":{"for":"decides","by":"typesafe","went":"listens"}"#)
		b.core.start()
		await b.until("it is there") { b.core.shows.models?.try != nil }
		let m = Model(core: b.core)
		m.page = .who("typesafe", for: .decides)
		let u = Unseen(Settings(model: m), in: NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false))
		defer { u.panel.orderOut(nil) }
		try await Task.sleep(for: .milliseconds(200))
		#expect(!b.file("told").contains("try"))
		m.page = .apps
		await b.until("it is told") { b.file("told").contains("try") }
		#expect(!b.file("told").contains("yes"))
		b.core.stop()
	}

	/// What goes on behind an agent is on show with its time while one works, also under an answer.
	/// The cross ends it alone.
	@Test func whatGoesOnBehindIsEndedAlone() async throws {
		let now = #"{"linked":{"server":"s","team":"t"},"allowed":true,"may":true,"apps":[],"busy":true,"talk":[{"id":1,"kind":"step","who":"Max","text":"Looked"},{"id":2,"kind":"agent","who":"Max","text":"Yes."}],"behind":[{"id":"r8 1","who":"Max","text":"Gmail search messages","since":1798532400000}]}"#
		let b = try Beneath("echo '\(now)'; cat > told")
		b.core.start()
		await b.until("it goes on") { !b.core.shows.behind.isEmpty }
		let u = Unseen(BubbleView(model: Model(core: b.core)).fixedSize(), in: NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false))
		defer { u.panel.orderOut(nil) }
		try await Task.sleep(for: .milliseconds(200))
		u.fits()
		await u.click(322 - 12 - 4 - 12, 12 + 15)
		await b.until("it is told") { b.file("told").contains("r8 1") }
		#expect(b.file("told").trimmingCharacters(in: .newlines) == #"{"do":"stop","text":"r8 1"}"# || b.file("told").trimmingCharacters(in: .newlines) == #"{"text":"r8 1","do":"stop"}"#)
		b.core.stop()
		#expect([-3, 0, 9.9, 59.9, 60, 125].map(BehindRow.took) == ["0 s", "0 s", "9 s", "59 s", "1:00", "2:05"])
	}

	/// What is wrong with one that does a job leads to where they may choose another.
	@Test func aNoteLeadsThere() async throws {
		var opened = 0
		var now = Shows()
		(now.linked, now.allowed, now.may) = (Linked(server: "s", team: "Acme"), true, true)
		now.talk = [Entry(id: 1, kind: .note, title: "Sarvam AI does not answer", text: "This Mac hears you meanwhile.", do: "pick", of: "hears")]
		let m = Model(core: Core(shows: now))
		m.opensSettings = { opened += 1 }
		let u = Unseen(BubbleView(model: m).fixedSize(), in: NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false))
		defer { u.panel.orderOut(nil) }
		try await Task.sleep(for: .milliseconds(200))
		await u.click(80, 12 + 15)
		#expect(opened == 1 && m.page == .job(.hears))
		m.chooses(nil)
		#expect(opened == 2 && m.page == .models)
	}
}

/// A view in a window that nobody sees: far off every screen, and clear.
@MainActor final class Unseen<Content: View> {
	let panel: NSPanel
	let view: Hosted<Content>

	init(_ content: Content, in panel: NSPanel) {
		self.panel = panel
		view = Hosted(rootView: content)
		panel.isReleasedWhenClosed = false
		panel.alphaValue = 0
		panel.contentView = view
		fits()
		panel.setFrameOrigin(CGPoint(x: -20000, y: -20000))
		panel.orderFrontRegardless()
	}

	func fits() {
		panel.setContentSize(view.fittingSize)
		view.layoutSubtreeIfNeeded()
	}

	func send(_ kind: NSEvent.EventType, _ x: CGFloat, _ y: CGFloat) async {
		panel.sendEvent(NSEvent.mouseEvent(with: kind, location: CGPoint(x: x, y: y), modifierFlags: [], timestamp: ProcessInfo.processInfo.systemUptime, windowNumber: panel.windowNumber, context: nil, eventNumber: 1, clickCount: 1, pressure: 1)!)
		try? await Task.sleep(for: .milliseconds(40))
	}

	func click(_ x: CGFloat, _ y: CGFloat) async {
		await send(.leftMouseDown, x, y)
		await send(.leftMouseUp, x, y)
	}
}
