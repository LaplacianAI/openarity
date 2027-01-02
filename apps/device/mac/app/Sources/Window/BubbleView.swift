import SwiftUI

/// BubbleView is what is in the bubble: small while nothing goes on, and else what is said,
/// done and asked. The line they type in is below that, wherever it is.
public struct BubbleView: View {
	let model: Model
	@Environment(\.accessibilityReduceMotion) private var still

	public init(model: Model) { self.model = model }

	public var body: some View {
		Group {
			switch model.card {
			case .rest:
				if let voice = model.core.shows.voice {
					Quiet(model: model, voice: voice)
				} else {
					Pill(model: model, says: "Openarity", small: "⌥ space", icon: "keyboard")
				}
			case .unlinked: Pill(model: model, says: "Link this Mac", icon: "link")
			case .down: Told(model: model, icon: "exclamationmark.triangle", title: "Openarity stopped", text: "Something keeps going wrong. What it was is in the log.", button: "Start again") { model.core.start() }
			case let .lost(kept):
				let away = model.core.shows.lost
				Told(model: model, icon: away ? "wifi.slash" : "exclamationmark.bubble", title: away ? "Your team can’t be reached" : "That was not sent yet",
				     text: kept.isEmpty ? "It is tried again by itself." : "“\(kept)” is kept.", button: kept.isEmpty ? nil : "Try again") { model.core.does(Does(.again)) }
			case let .waits(waits): Theirs(model: model, waits: waits)
			case let .talk(talk, busy): Talk(model: model, talk: talk, busy: busy)
			case let .ask(ask):
				if let app = ask.app, !app.isEmpty {
					VStack(alignment: .trailing, spacing: 8) {
						AppQuestion(model: model, ask: ask, app: app)
						if model.typing || model.core.shows.voice?.talks == true { Card(model: model) { EmptyView() } }
					}
				} else {
					Question(model: model, ask: ask)
				}
			}
		}
		.font(.body13)
		.transition(.opacity)
		.animation(still ? nil : Look.quick, value: kind)
	}

	/// What it is, without what it says: a letter more moves nothing.
	private var kind: Int {
		switch model.card {
		case .rest: 0
		case .unlinked: 1
		case .down: 2
		case .lost: 3
		case .talk: 4
		case .ask: 5
		case .waits: 6
		}
	}
}

/// A card of the bubble.
struct Card<Content: View>: View {
	let model: Model
	var alone = false // nothing but the line is in it, and no button to mute it
	@ViewBuilder let content: Content

	var body: some View {
		VStack(alignment: .leading, spacing: 9) {
			content
			if let voice = model.core.shows.voice, voice.talks { Hearing(words: voice.words) }
			if model.typing {
				HStack(alignment: .bottom, spacing: 8) {
					Line(model: model)
					if alone { MicButton(model: model) }
				}
				if model.rights != nil { Remembers(model: model) }
			}
		}
		.padding(EdgeInsets(top: 12, leading: 14, bottom: 12, trailing: 12))
		.frame(width: 322, alignment: .leading)
		.foregroundStyle(Look.bright)
		.environment(\.colorScheme, .dark) // so are its parts that macOS draws
		.background(RoundedRectangle(cornerRadius: 16, style: .continuous).fill(Look.bubble))
		.overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(model.bubbleEdge, lineWidth: model.core.shows.asks.way == .full ? 2 : 1))
	}
}

/// The bubble while nothing goes on. It opens the line they type in.
struct Pill: View {
	let model: Model
	let says: String
	var small = ""
	let icon: String

	var body: some View {
		if model.typing {
			Card(model: model) { EmptyView() }
		} else {
			Button { model.type() } label: {
				HStack(spacing: 10) {
					Image(nsImage: Mark.image(16)).renderingMode(.template).foregroundStyle(Look.glow).accessibilityHidden(true)
					Text(says)
					if !small.isEmpty { Text(small).font(.small12).foregroundStyle(Look.faint) }
					Image(systemName: icon).font(.system(size: 13, weight: .medium)).frame(width: 30, height: 30).background(Circle().fill(Look.lift)).accessibilityHidden(true)
				}
				.padding(EdgeInsets(top: 6, leading: 14, bottom: 6, trailing: 6))
				.foregroundStyle(Look.bright)
				.background(RoundedRectangle(cornerRadius: 21, style: .circular).fill(Look.bubble))
				.overlay(RoundedRectangle(cornerRadius: 21, style: .circular).strokeBorder(model.bubbleEdge, lineWidth: model.core.shows.asks.way == .full ? 2 : 1))
				.contentShape(Capsule())
			}
			.buttonStyle(.plain)
			.accessibilityLabel(small.isEmpty ? says : "Say something to your team's agents")
		}
	}
}

/// The round button that opens the line and closes it.
struct TypeButton: View {
	let model: Model

	var body: some View {
		Button { model.type() } label: { Image(systemName: "keyboard") }
			.buttonStyle(RoundButton(on: model.typing))
			.accessibilityLabel(model.typing ? "Stop typing" : "Type")
			.help("Type (⌥ space)")
	}
}

/// The line they type in. Return says it, and esc closes it.
struct Line: View {
	@Bindable var model: Model
	@FocusState private var focused: Bool

	private var asked: Bool { model.core.shows.ask != nil && model.rights == nil }
	private var says: String { model.rights != nil ? "What you said" : asked ? "Your answer" : "What should they do?" }

	var body: some View {
		TextField("", text: $model.draft, axis: .vertical)
			.textFieldStyle(.plain)
			.lineLimit(1 ... 6)
			.hint(asked ? "yes, no, or what to change" : says, shows: model.draft.isEmpty, color: Look.faint)
			.font(.system(size: 14))
			.tint(Look.glow)
			.focused($focused)
			.padding(.horizontal, 11)
			.padding(.vertical, 8)
			.background(RoundedRectangle(cornerRadius: 9, style: .continuous).fill(Look.lift))
			.overlay(RoundedRectangle(cornerRadius: 9, style: .continuous).strokeBorder(Look.glow.opacity(0.55)))
			.onSubmit { model.says() }
			.onExitCommand { model.stopTyping() }
			.onChange(of: model.draft) { was, now in
				if was.isEmpty, !now.isEmpty { model.began() }
				model.writes()
			}
			.onChange(of: model.hasKeyboard, initial: true) { _, has in
				// A cursor that is put there before the window has the keyboard is not kept.
				if has { Task { focused = true } }
			}
			.accessibilityLabel(says)
	}
}

/// Beneath the line they put right: whether the names that are new in it are to be known, and Send.
struct Remembers: View {
	@Bindable var model: Model

	var body: some View {
		if !model.newNames.isEmpty { // all of them are read: they are told to whoever hears them
			let names = model.newNames.map { "“\($0)”" }.formatted(.list(type: .and).locale(Locale(identifier: "en")))
			HStack(spacing: 9) {
				Toggle("Remember \(names)", isOn: $model.remembers).labelsHidden().toggleStyle(.switch).controlSize(.mini).tint(Look.glow)
				Text("Remember \(names)").foregroundStyle(Look.soft).fixedSize(horizontal: false, vertical: true).accessibilityHidden(true)
			}
		}
		HStack(spacing: 9) {
			Spacer(minLength: 0)
			Button("Cancel") { model.stopTyping() }.buttonStyle(BubbleButton())
			Button("Send") { model.says() }.buttonStyle(BubbleButton(yes: true))
		}
	}
}

/// Something about the app itself, and what they can do about it.
struct Told: View {
	let model: Model
	var icon: String?
	let title: String
	let text: String
	var button: String?
	var does: () -> Void = {}

	var body: some View {
		Card(model: model) {
			HStack(spacing: 9) {
				if let icon { Image(systemName: icon).font(.system(size: 14, weight: .medium)).accessibilityHidden(true) }
				Text(title).font(.name13)
				Spacer(minLength: 0)
				EndButton(model: model)
			}
			Text(text).foregroundStyle(Look.soft).fixedSize(horizontal: false, vertical: true)
			if let button { Button(button, action: does).buttonStyle(BubbleButton(yes: true)) }
		}
	}
}

/// What agents say and do, since they were told something.
struct Talk: View {
	let model: Model
	let talk: [Entry]
	let busy: Bool
	@State private var over = false
	@State private var copied = false
	@State private var points = false // with their mouse, since this began
	@State private var wasAnswered = false

	private var steps: [Entry] { talk.filter { $0.kind == .step || $0.kind == .now } }
	private var answer: Entry? { talk.last { $0.kind == .agent } }
	private var said: Entry? { talk.last { $0.kind == .said } }
	private var notes: [Entry] { talk.filter { $0.kind == .note } }
	private var talks: Bool { model.core.shows.voice?.talks == true }
	private var latest: Entry? { talk.last { $0.who?.isEmpty == false } }
	/// The note that is all there is: its title is the card's.
	private var head: Entry? { !busy && latest == nil && said == nil && notes.first?.title?.isEmpty == false ? notes.first : nil }
	private var behind: [Behind] { model.core.shows.behind }
	private var answered: Bool { Self.answered(talk, behind: !behind.isEmpty, was: wasAnswered) }
	/// They have an answer, and what goes on is behind it. It stays one once that is over, until
	/// there is something newer.
	static func answered(_ talk: [Entry], behind: Bool, was: Bool) -> Bool { (behind || was) && talk.last { $0.kind != .note }?.kind == .agent }
	/// While they work it is the steps that count, and once it is done what was said.
	private var showsSteps: Bool { !steps.isEmpty && (busy && !answered || answer == nil) }

	var body: some View {
		Card(model: model) {
			HStack(spacing: 9) {
				if let who = latest?.who {
					Text(who).font(.name13).lineLimit(1)
					if busy, let app = steps.last?.in, !app.isEmpty { Text("in \(app)").font(.small12).foregroundStyle(Look.faint).lineLimit(1) }
				} else if let head {
					Text(head.title!).font(.name13).fixedSize(horizontal: false, vertical: true)
				} else {
					Dots()
				}
				Spacer(minLength: 0)
				if busy {
					StopButton(model: model)
				} else {
					Button { model.enough(of: last) } label: { Image(systemName: "xmark") }.buttonStyle(RoundButton()).opacity(over ? 1 : 0).help("Put away").accessibilityLabel("Put away")
					if let answer { copy(answer.text) }
				}
				EndButton(model: model)
			}
			if let said, model.rights != said.id {
				let alone = answer == nil && steps.isEmpty
				if said.aloud == true { // it may be wrong, so it stays for as long as they may see that
					HStack(alignment: .firstTextBaseline, spacing: 8) {
						VStack(alignment: .leading, spacing: 2) {
							Text("“\(Self.marked(said))”").foregroundStyle(Look.soft).lineLimit(alone ? 3 : 1).truncationMode(.tail).fixedSize(horizontal: false, vertical: true).help(said.text)
							if let heard = Self.heard(said) { Text(heard).font(.small12).foregroundStyle(Look.faint).lineLimit(alone ? 3 : 1).fixedSize(horizontal: false, vertical: true).help(heard) }
						}
						Spacer(minLength: 0)
						if !talks, free { notRight(said) }
					}
				} else if answer == nil, steps.isEmpty {
					Text("“\(said.text)”").foregroundStyle(Look.soft).lineLimit(3).fixedSize(horizontal: false, vertical: true)
				}
			}
			if showsSteps {
				VStack(alignment: .leading, spacing: 5) { ForEach(steps.suffix(4)) { StepRow(step: $0) } }
			}
			if let answer { Answer(text: answer.text, dim: showsSteps) }
			if busy { ForEach(behind) { BehindRow(work: $0, model: model) } }
			if busy, points { Label("Uses your mouse. Move it to take over.", systemImage: "cursorarrow").font(.small12).foregroundStyle(Look.faint) }
			if !notes.isEmpty { Bounded(most: 260) { VStack(alignment: .leading, spacing: 9) { ForEach(notes) { note(told: $0, titled: $0.id != head?.id) } } } }
		}
		.accessibilityAction(named: "Put away") { model.enough(of: last) }
		.onChange(of: busy) { was, now in // whoever cannot see it hears what it says once that is all, unless it is read out to them
			if was, !now, let answer, answer.aloud != true { tell(String(Answer.set(answer.text).characters)) }
		}
		.onChange(of: answered, initial: true) { _, now in wasAnswered = now }
		.onChange(of: model.core.shows.aim, initial: true) { _, aim in if aim != nil { points = true } }
		.onChange(of: busy) { _, now in if !now { points = false } }
		.onHover { over = $0 }
		.task(id: Stay(last: last, length: talk.last?.text.count ?? 0, stays: busy || over || model.typing || talks)) {
			guard !busy, !over, !model.typing, !talks else { return }
			try? await Task.sleep(for: Model.stays(talk))
			if !Task.isCancelled { model.puts(away: last) }
		}
	}

	private struct Stay: Equatable { let last, length: Int, stays: Bool }

	private var last: Int { talk.last?.id ?? 0 }

	private func copy(_ text: String) -> some View {
		Button {
			NSPasteboard.general.clearContents()
			NSPasteboard.general.setString(text, forType: .string)
			copied = true
			Task { try? await Task.sleep(for: .seconds(1.5)); copied = false }
		} label: { Image(systemName: copied ? "checkmark" : "square.on.square") }
			.buttonStyle(BubbleButton())
			.accessibilityLabel(copied ? "Copied" : "Copy")
			.help("Copy")
	}

	/// What they said, with dots under each name that was heard otherwise.
	static func marked(_ said: Entry) -> AttributedString {
		var text = AttributedString(said.text)
		for mend in said.mends ?? [] {
			let letters = text.unicodeScalars
			guard mend.at >= 0, let from = letters.index(letters.startIndex, offsetBy: mend.at, limitedBy: letters.endIndex),
			      let to = letters.index(from, offsetBy: mend.name.unicodeScalars.count, limitedBy: letters.endIndex), String(text[from..<to].characters) == mend.name else { continue }
			text[from..<to].underlineStyle = Text.LineStyle(pattern: .dot, color: Look.glow)
		}
		return text
	}

	/// What was heard instead, in one line.
	static func heard(_ said: Entry) -> String? {
		let heard = (said.mends ?? []).map { "“\($0.heard)”" }
		return heard.isEmpty ? nil : "It heard \(heard.formatted(.list(type: .and).locale(Locale(identifier: "en_GB"))))"
	}

	/// Whether there is no line that they began to write, which would be lost.
	private var free: Bool { !model.typing || model.draft.isEmpty }

	/// What was heard is wrong, and they write what they said.
	private func notRight(_ e: Entry) -> some View {
		Button { model.puts(right: e) } label: { Text("Not right?").font(.small12).underline().foregroundStyle(Look.soft).frame(minHeight: 24).contentShape(.rect) }
			.buttonStyle(.plain).fixedSize()
			.help("Write what you said")
	}

	private func note(told e: Entry, titled: Bool) -> some View {
		VStack(alignment: .leading, spacing: 7) {
			if titled, let title = e.title, !title.isEmpty { Text(title).font(.name13).fixedSize(horizontal: false, vertical: true) }
			if !e.text.isEmpty { Text(e.text).foregroundStyle(Look.soft).fixedSize(horizontal: false, vertical: true) }
			if let heard = Self.heard(e) { Text(heard).font(.small12).foregroundStyle(Look.faint).fixedSize(horizontal: false, vertical: true) }
			if e.do == Does.Deed.pick.rawValue {
				Button("Choose who does") { model.chooses(e.of.flatMap(Job.init)) }.buttonStyle(BubbleButton(yes: true))
			} else if let offers = Self.offers(e) {
				HStack(spacing: 11) {
					Button(offers.says) { model.core.does(offers.does) }.buttonStyle(BubbleButton(yes: true))
					if e.do == Does.Deed.say.rawValue, model.rights != e.id, free { notRight(e) }
				}
			}
		}
		.accessibilityElement(children: .contain)
	}

	/// What a note offers to do, as a button says it.
	static func offers(_ e: Entry) -> (says: String, does: Does)? {
		switch e.do.flatMap(Does.Deed.init) {
		case .may: ("Switch it on", Does(.may, yes: true))
		case .allow: ("Open System Settings", Does(.allow))
		case .app: ("Allow \(e.of ?? "it")", Does(.app, text: e.of, yes: true))
		case .forget: ("Forget it here", Does(.forget))
		case .told: ("OK", Does(.told))
		case .mic: ("Open System Settings", Does(.mic))
		case .pictures: ("Open System Settings", Does(.pictures))
		case .say: e.of.map { ("Send it", Does(.say, text: $0)) }
		case .answer, .again, .stop, .link, .unlink, .hear, .pick, .try, .key, .where, .has, .speak, .names, .read, .hush, .look, .get, .drop, .sees, .home, .asks, .keeps, .forgets, .moments, .watches, .begins, .after, .leave, .back, .know, .spell, .right, nil: nil
		}
	}
}

/// What goes on behind, for how long, and a cross that ends it alone.
struct BehindRow: View {
	let work: Behind
	let model: Model

	var body: some View {
		let since = Date(timeIntervalSince1970: Double(work.since) / 1000)
		HStack(spacing: 8) {
			Image(systemName: "clock").font(.system(size: 11, weight: .medium)).foregroundStyle(Look.faint).frame(width: 14).accessibilityHidden(true)
			Text(work.text).foregroundStyle(Look.soft).lineLimit(1).truncationMode(.tail).help(work.text)
			Spacer(minLength: 0)
			TimelineView(.periodic(from: since, by: 1)) { now in
				Text(Self.took(now.date.timeIntervalSince(since))).font(.small12).monospacedDigit().foregroundStyle(Look.faint)
			}
			Button { model.core.does(Does(.stop, text: work.id)) } label: {
				Image(systemName: "xmark").font(.system(size: 9, weight: .bold)).foregroundStyle(Look.soft).frame(width: 24, height: 24).contentShape(.rect)
			}
			.buttonStyle(.plain)
			.help("Stop this alone")
			.accessibilityLabel("Stop: \(work.text)")
		}
		.font(.system(size: 12.5))
		.padding(EdgeInsets(top: 3, leading: 10, bottom: 3, trailing: 4))
		.background(.white.opacity(0.06), in: .rect(cornerRadius: 8))
	}

	static func took(_ seconds: Double) -> String {
		let s = max(0, Int(seconds))
		return s < 60 ? "\(s) s" : String(format: "%d:%02d", s / 60, s % 60)
	}
}

/// A step that is done, with how long it took, or that goes on.
struct StepRow: View {
	let step: Entry

	var body: some View {
		HStack(alignment: .firstTextBaseline, spacing: 8) {
			Image(systemName: step.kind == .now ? "circle" : "checkmark").font(.system(size: 11, weight: .semibold)).foregroundStyle(Look.glow).frame(width: 14)
				.accessibilityLabel(step.kind == .now ? "Now" : "Done")
			Text(step.text).foregroundStyle(step.kind == .now ? Look.bright : Look.soft).lineLimit(2).frame(maxWidth: .infinity, alignment: .leading)
			if let ms = step.ms, step.kind == .step {
				Text(Self.took(ms)).font(.small12).monospacedDigit().foregroundStyle(Look.faint)
			}
		}
		.accessibilityElement(children: .combine)
	}

	static func took(_ ms: Int) -> String { ms < 100 ? "< 0.1 s" : (Double(ms) / 1000).formatted(.number.precision(.fractionLength(1))) + " s" }
}

/// What an agent wrote. It scrolls where there is more than a bubble should hold.
struct Answer: View {
	let text: String
	var dim = false

	private static let most: CGFloat = 260
	@State private var height: CGFloat = 0

	var body: some View {
		let words = Text(Self.set(text)).foregroundStyle(dim ? Look.soft : Look.bright).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading).fixedSize(horizontal: false, vertical: true)
			.onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
		if height > Self.most {
			ScrollView { words }.frame(height: Self.most).scrollIndicators(.automatic)
		} else {
			words
		}
	}

	/// Agents write Markdown. Of that a bubble shows what is bold, italic, code or a link,
	/// headings as bold lines, and lists with a dot. Between fences it stands as it is.
	static func set(_ text: String) -> AttributedString {
		var out = AttributedString(), begun = false, fenced = false
		for line in text.split(separator: "\n", omittingEmptySubsequences: false) {
			if line.contains(#/^ *```[^`]*$/#) { // what ends on the same line is no fence
				fenced.toggle()
				continue
			}
			if begun { out += AttributedString("\n") }
			begun = true
			if fenced {
				out += AttributedString(line, attributes: AttributeContainer().inlinePresentationIntent(.code))
				continue
			}
			var says = String(line), bold = false
			if let head = says.prefixMatch(of: #/#{1,6} +/#) {
				says.removeSubrange(head.range)
				bold = true
			} else if let dot = says.prefixMatch(of: #/( *)[-*] +/#) {
				says.replaceSubrange(dot.range, with: dot.1 + "• ")
			}
			var set = (try? AttributedString(markdown: says, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace))) ?? AttributedString(says)
			if bold { set.inlinePresentationIntent = .stronglyEmphasized }
			out += set
		}
		for (link, range) in out.runs[\.link].reversed() { // all of a link's words, however they are set
			guard let to = link else { continue }
			// Any other address may start something on this Mac.
			guard ["https", "http", "mailto"].contains(to.scheme?.lowercased()) else {
				out[range].link = nil
				continue
			}
			out[range].underlineStyle = .single
			out[range].foregroundColor = Look.glow
			if Self.claims(String(out[range].characters), other: to) {
				out.replaceSubrange(range, with: AttributedString(to.absoluteString, attributes: out[range].runs.first!.attributes))
			}
		}
		return out
	}

	/// Whether a link is written as an address, and leads to another site than that. The
	/// name of a file looks like one too.
	private static func claims(_ says: String, other to: URL) -> Bool {
		guard let host = says.lowercased().firstMatch(of: #/^\s*(?:\w+://)?((?:[\w-]+\.)+([a-z]{2,}))(?:[:/?#]\S*)?\s*$/#), says.contains("://") || !files.contains(String(host.2)) else { return false }
		let leads = to.host()?.lowercased() ?? ""
		return host.1 != leads && "www." + host.1 != leads
	}

	private static let files: Set = ["pdf", "doc", "docx", "xls", "xlsx", "ppt", "pptx", "csv", "txt", "md", "json", "html", "png", "jpg", "jpeg", "gif", "svg", "mp3", "mp4", "mov", "zip", "log", "go", "py", "js", "ts", "swift", "yaml", "yml"]
}

/// What is read out to who hears the screen, and does not see what came up.
@MainActor func tell(_ text: String) {
	NSAccessibility.post(element: NSApp as Any, notification: .announcementRequested, userInfo: [.announcement: text, .priority: NSAccessibilityPriorityLevel.high.rawValue])
}

/// Somebody is at it, and has said nothing yet.
struct Dots: View {
	@Environment(\.accessibilityReduceMotion) private var still

	var body: some View {
		TimelineView(.animation(minimumInterval: 1 / 20, paused: still)) { at in
			HStack(spacing: 4) {
				ForEach(0 ..< 3) { i in
					let t = at.date.timeIntervalSinceReferenceDate * 1.6 - Double(i) * 0.22
					Circle().fill(Look.glow).frame(width: 5, height: 5).opacity(still ? 0.8 : 0.35 + 0.65 * max(0, sin(t * .pi)))
				}
			}
		}
		.accessibilityLabel("Your team's agents have it")
	}
}
