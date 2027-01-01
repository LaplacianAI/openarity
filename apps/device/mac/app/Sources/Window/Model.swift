import Foundation
import Observation
import SwiftUI

/// Model is what the bubble keeps of its own: whether they type to it, what they had time
/// to read, and how long each question has been on show.
@MainActor @Observable
public final class Model {
	public let core: Core
	public private(set) var typing = false
	public var draft = ""
	/// The entry they put right, of which something else was heard, and whether the names that are
	/// new in it are to be known from then on.
	private(set) var rights: Int?
	public var remembers = true
	/// Whether what they type goes to the bubble. They may have gone back to their app with a
	/// line half written: then it is wanted once more, and not closed.
	var hasKeyboard = false
	private(set) var wanted = 0
	/// The last entry of the talk they had time to read.
	public private(set) var seen = 0
	/// Opens the window that links this Mac, and the one with the settings, which is at a page.
	@ObservationIgnored public var opensStart: () -> Void = {}
	@ObservationIgnored public var opensSettings: () -> Void = {}
	public var page = Page.apps

	@ObservationIgnored private var shown: (ask: Int, since: ContinuousClock.Instant)?
	/// The question that was on show as they began to type, and for how long by then.
	@ObservationIgnored private(set) var reads: (ask: Int, ms: Int)?

	public init(core: Core) { self.core = core }

	/// What the bubble is.
	public enum Card: Equatable {
		case rest
		case unlinked
		case down
		case ask(Ask)
		case waits(Waits)
		case lost(kept: String)
		case talk([Entry], busy: Bool)
	}

	public var card: Card {
		let now = core.shows
		if core.broken { return .down }
		if let ask = now.ask { return .ask(ask) }
		if now.busy, let waits = now.waits { return .waits(waits) }
		if !now.kept.isEmpty || now.lost { return .lost(kept: now.kept) }
		if now.linked == nil { return core.begun ? .unlinked : .rest } // it is not known before
		let new = now.talk.filter { $0.id > seen || $0.do == Does.Deed.told.rawValue } // that one stays until they put it away
		return new.isEmpty && !now.busy ? .rest : .talk(new, busy: now.busy)
	}

	public func type() {
		if typing, hasKeyboard { return stopTyping() }
		guard core.shows.linked != nil else { return core.begun ? opensStart() : () }
		typing = true
		wanted += 1
	}

	/// They put right what was heard: it stands in the line, to be changed there.
	public func puts(right e: Entry) {
		(rights, remembers, draft, typing) = (e.id, true, (e.of ?? "").isEmpty ? e.text : e.of!, true)
		wanted += 1
		writes()
	}

	/// They changed the line they put right: which names are new in it?
	func writes() {
		if let rights { core.does(Does(.right, text: draft, yes: false, by: String(rights))) }
	}

	/// The names that are new in the line they put right.
	var newNames: [String] { rights.flatMap { core.shows.right?.of == String($0) ? core.shows.right?.names : nil } ?? [] }

	/// Shows who does the smaller jobs, or who could do one of them.
	func chooses(_ job: Job?) {
		page = job.map { .job($0) } ?? .models
		opensSettings()
	}

	/// Mutes it, or has it hear them.
	public func mutes() {
		guard let voice = core.shows.voice else { return }
		guard core.shows.linked != nil else { return core.begun ? opensStart() : () }
		core.does(Does(.hear, yes: !voice.on))
	}

	public func stopTyping() {
		typing = false
		draft = ""
		reads = nil
		rights = nil
	}

	/// The first letter of a line: what they read until then is what it may answer.
	public func began() { reads = core.shows.ask.map { ($0.id, stood($0.id)) } }

	public func says() {
		let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
		guard !text.isEmpty else { return } // Return alone says nothing, and least of all yes
		if let rights {
			if core.begun, core.does(Does(.right, text: text, yes: true, by: String(rights), names: remembers && !newNames.isEmpty ? newNames : nil)) { stopTyping() }
			return
		}
		// With nobody there to hear it, as while the program beneath starts again, it stays.
		if core.begun, core.does(Does(.say, text: text, ask: reads?.ask, ms: reads?.ms)) { stopTyping() }
	}

	/// A question is on show from now on.
	func shows(_ ask: Int) {
		if shown?.ask != ask { shown = (ask, .now) }
	}

	/// How long a question has been on show, in milliseconds.
	private func stood(_ ask: Int) -> Int {
		guard let shown, shown.ask == ask else { return 0 }
		return Int((ContinuousClock.now - shown.since) / .milliseconds(1))
	}

	public func answers(_ ask: Ask, yes: Bool, later: Bool = false) { core.does(Does(.answer, yes: yes, later: later ? true : nil, ask: ask.id, ms: stood(ask.id))) }

	/// They had time to read all of it.
	public func puts(away last: Int) { seen = max(seen, last) }

	/// They put it away themselves: they have read enough of it, and heard enough.
	func enough(of last: Int) {
		puts(away: last)
		if core.shows.talk.contains(where: { $0.do == Does.Deed.told.rawValue && $0.id <= last }) { core.does(Does(.told)) }
		if core.shows.models?.reads == true { core.does(Does(.hush)) }
	}

	/// The edge of the bubble: it tells all the time that agents may do anything without a question.
	var bubbleEdge: Color { core.shows.asks.way == .full ? Color(red: 0.93, green: 0.42, blue: 0.3) : Look.bubbleEdge }

	/// How long an answer stays: long enough to be read twice, and no longer than a minute.
	static func stays(_ entries: [Entry]) -> Duration {
		let letters = entries.reduce(0) { $0 + $1.text.count + ($1.title?.count ?? 0) }
		return .milliseconds(min(60000, 6000 + 60 * letters))
	}
}
