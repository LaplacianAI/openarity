import SwiftUI

extension Job {
	var title: String {
		switch self {
		case .hears: "Hearing"
		case .says: "Voice"
		case .decides: "Small decisions"
		}
	}

	/// What is told of those that are here, and of those that are not.
	var here: String {
		switch self {
		case .hears: "what you say stays here"
		case .says: "answers stay here"
		case .decides: "what is in front stays here"
		}
	}

	var away: String {
		switch self {
		case .hears: "what you say is sent there"
		case .says: "answers are sent there"
		case .decides: "your words, and names in front, are sent there"
		}
	}
}

extension Who {
	/// Which row it is: several models of this Mac do the same job.
	var row: String { id + (of ?? "") }

	/// Whether it is the one that does a job.
	func does(_ work: Work) -> Bool { id == work.by && (here != true || of == work.model) }

	/// Its name inside a sentence.
	var inside: String { at == true ? name.prefix(1).lowercased() + name.dropFirst() : name }
}

/// Jobs is the smaller jobs, and who does each.
struct Jobs: View {
	let model: Model

	var body: some View {
		if let now = model.core.shows.models {
			Quietly("The thinking stays with your agents and your team’s models. These smaller jobs are yours to give to somebody.")
			Rows {
				let jobs = [Job.hears, .says, .decides].filter { now.of($0) != nil }
				ForEach(jobs, id: \.self) { job in
					if job != jobs.first { Hair().padding(.leading, 13) }
					Button { model.page = .job(job) } label: {
						Row(title: job.title, text: job == .says && now.reads != true ? "Answers are not read out" : Self.says(now.of(job)!)) { Goes() }.contentShape(Rectangle())
					}
					.buttonStyle(.plain)
				}
			}
		} else {
			Quietly("Nothing can be chosen here yet.")
		}
	}

	static func says(_ work: Work) -> String {
		guard let who = work.who.first(where: { $0.does(work) }) ?? work.does else { return "nobody yet" }
		return who.id == "rules" || who.name.hasSuffix("macOS") ? who.name : who.here == true ? "\(who.name), on this Mac" : who.name + (work.model.map { ", \($0)" } ?? "")
	}
}

/// Could is who could do a job: those of this Mac, and those that are somewhere else.
struct Could: View {
	let model: Model
	let job: Job

	var body: some View {
		Back(to: "Models", at: job.title) { model.page = .models }
		if let now = model.core.shows.models, let work = now.of(job) {
			switch job {
			case .hears:
				Rows {
					Row(title: "You speak", text: "") { Speaks(now: now) { model.core.does(Does(.speak, text: $0)) } }
					Hair().padding(.leading, 13)
					Button { model.page = .names } label: { Row(title: "Names it should know", text: Names.says(now.known ?? [])) { Goes() }.contentShape(Rectangle()) }.buttonStyle(.plain)
				}
			case .says:
				Rows { Row(title: "Read answers out", text: "Those to what you say aloud. What you type is answered on the screen.") { Switch(on: now.reads == true, label: "Read answers out") { model.core.does(Does(.read, yes: $0)) } } }
			case .decides:
				Quietly("Does your window go along with what you type? Do you have to be asked about a button that no rule knows? What a rule asks about is always asked.")
			}
			let here = work.who.filter { $0.here == true }, away = work.who.filter { $0.here != true }
			let last = here.last { $0.id != "rules" } // of the models: what else there is stands after it
			Group {
				if !here.isEmpty {
					Rows(title: "On this Mac", small: job.here) {
						ForEach(here, id: \.row) { who in
							if who.row != here.first?.row { Hair().padding(.leading, 41) }
							Button { opens(who) } label: {
								Row1(who: who, work: work) { if who.gets == true { Pill("Get") } else if job == .says || who.of != nil { Goes() } }
							}
							.buttonStyle(.plain).accessibilityAddTraits(who.does(work) ? .isSelected : [])
							if now.shelf == true, job != .says, who.row == last?.row {
								Hair().padding(.leading, 41)
								Button { model.page = .look(job) } label: {
									Row1(who: Who(id: "hugging face", name: "From Hugging Face", says: job == .hears ? "any GGUF speech model, or Whisper file" : "any model that gives chances"), work: work) { Goes() }
								}
								.buttonStyle(.plain)
							}
						}
					}
				}
				Rows(title: "In the cloud", small: job.away) {
					ForEach(away) { who in
						if who.id != away.first?.id { Hair().padding(.leading, 41) }
						Button { model.page = .who(who.id, for: job) } label: {
							Row1(who: who, work: work) {
								if who.key == true || who.at == true { Goes() } else { Pill("Add key") }
							}
						}
						.buttonStyle(.plain).accessibilityAddTraits(who.id == work.by ? .isSelected : [])
					}
				}
			}
			.opacity(job == .says && now.reads != true ? 0.55 : 1)
		}
	}

	/// One of this Mac is chosen at once where it comes with this app, and is tried first where
	/// they got it, or could.
	private func opens(_ who: Who) {
		if let of = who.of {
			model.page = .mine(of, for: job)
		} else if job == .says {
			model.page = .who(who.id, for: job)
		} else {
			model.core.does(Does(.pick, by: who.id, for: job))
		}
	}

	/// What a row offers, which is pressed with the row.
	private struct Pill: View {
		let text: String
		init(_ text: String) { self.text = text }
		var body: some View {
			Text(text).font(.system(size: 13, weight: .medium)).padding(.horizontal, 12).frame(minHeight: 28)
				.background(RoundedRectangle(cornerRadius: 8, style: .continuous).fill(Look.button)).overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(Look.edge))
		}
	}

	/// One of them. The one that does it has its dot filled, and how long it took the last time.
	private struct Row1<Control: View>: View {
		let who: Who
		let work: Work
		@ViewBuilder let control: Control

		private var on: Bool { who.does(work) }

		var body: some View {
			HStack(spacing: 12) {
				Circle().strokeBorder(on ? Look.mint : Look.edge, lineWidth: on ? 5 : 1.5).frame(width: 16, height: 16).accessibilityHidden(true)
				VStack(alignment: .leading, spacing: 1) {
					Text(who.name).fontWeight(.medium)
					Text(who.says).font(.small12).foregroundStyle(who.failed == true ? Look.wrong : Look.dim)
					if on, let why = work.why { Text(why).font(.small12).foregroundStyle(Look.wrong) }
				}
				.fixedSize(horizontal: false, vertical: true)
				Spacer(minLength: 8)
				if on, let ms = work.ms { Text(StepRow.took(ms)).font(.small12).monospacedDigit().foregroundStyle(Look.dim) }
				control
			}
			.padding(.horizontal, 13)
			.padding(.vertical, 9)
			.frame(minHeight: 48)
			.background(on ? Look.wash : .clear)
			.contentShape(Rectangle())
		}
	}
}

/// Draft is what they wrote on the page of somebody. The program beneath keeps it, and
/// nothing here does.
struct Draft: Equatable {
	var key = ""
	var place = ""
	var model = ""
	var voice = ""
	/// They write the model's name, or the voice's, themselves, and do not choose it from a list.
	var names = false
	var namesVoice = false

	/// The model as the program beneath is told it, with its voice after it.
	func which(_ who: Who) -> String { voice.isEmpty ? model : "\(model.isEmpty ? who.models?.first ?? "" : model) \(voice)" }

	/// Whether that one can be tried with it.
	func opens(_ who: Who) -> Bool {
		let named = !model.trimmingCharacters(in: .whitespaces).isEmpty
		return (who.wants == nil || !place.isEmpty) && (names || who.at == true ? named : true) && (who.at == true || who.key == true || !key.isEmpty)
	}

	/// Whether the program beneath knows all of it.
	func told(_ who: Who) -> Bool { key.isEmpty && place == who.where ?? "" }

	/// What of it the program beneath does not know yet. The key is gone from here with that,
	/// and comes after the place: it is for the one that is there.
	mutating func gives(to who: Who) -> [Does] {
		var out: [Does] = []
		if place != who.where ?? "" { out.append(Does(.where, text: place, by: who.id)) }
		if !key.isEmpty { out.append(Does(.key, by: who.id, key: key)) }
		key = ""
		if !out.isEmpty { out.append(Does(.has, by: who.id)) } // which may be other models now
		return out
	}
}

extension Who {
	/// Whether it can be asked for something: it is known where it is, and what opens it.
	var open: Bool { at == true ? !(self.where ?? "").isEmpty : key == true }
	/// Whether there is a list to choose a model from.
	var lists: Bool { !(models ?? []).isEmpty || !(others ?? []).isEmpty }
}

/// One is somebody that is somewhere else: what opens it, a try, and that it does the job.
struct One: View {
	let model: Model
	let job: Job
	let id: String
	@State private var draft = Draft()
	@State private var asks = false

	private var now: Models? { model.core.shows.models }
	private var work: Work? { now?.of(job) }
	private var who: Who? { Self.of(work?.who ?? [], id) }

	/// Whoever has a file (Who.of) is a model of this Mac, and has no page.
	static func of(_ all: [Who], _ id: String) -> Who? { all.first { $0.id == id && $0.of == nil } }

	var body: some View {
		Back(to: job.title, at: who?.name ?? "") { model.page = .job(job) }
			.onAppear {
				draft.place = who?.where ?? ""
				if who?.here != true, work?.by == id, let model = work?.model {
					let parts = model.split(separator: " ", maxSplits: job == .says ? 1 : 0).map(String.init)
					(draft.model, draft.voice) = (parts.first ?? "", parts.dropFirst().first ?? "")
				}
				if who?.open == true { model.core.does(Does(.has, by: id)) }
			}
			.onDisappear { ends() }
		if let work, let who, who.here == true {
			Rows { Row(title: who.name, text: who.says) { EmptyView() } }
			Quietly("macOS has more voices, and better ones, in System Settings under Accessibility. The one you choose there for a language speaks here.")
			TryCard(job: job, try: ours, ready: true, uses: work.by == id && (work.model ?? "").isEmpty ? nil : "these", begins: tries, ends: ends, allows: {}, use: use)
		} else if let now, let work, let who {
			Rows {
				if let wants = who.wants {
					Field(name: wants, hint: who.at == true ? "gateway.example.com" : "", text: $draft.place, does: gives)
					Hair().padding(.leading, 13)
				}
				Field(name: "Key", hint: who.key == true ? "••••••••••••\(who.last ?? "")" : who.at == true ? "if it wants one" : "paste it here", text: $draft.key, secret: true, does: gives) {
					if who.key == true, draft.key.isEmpty {
						Button { asks = true } label: { Image(systemName: "xmark").font(.system(size: 11, weight: .semibold)).frame(width: 24, height: 24).contentShape(Rectangle()) }
							.buttonStyle(.plain).foregroundStyle(Look.dim).help("Take the key away").accessibilityLabel("Take the key away")
					}
				}
				if asks, who.key == true { // nobody has it but whoever gave it
					Hair().padding(.leading, 13)
					Row(title: "Take the key away?", text: "You have to paste it again to use \(who.inside).") {
						Button("Cancel") { asks = false }.buttonStyle(WindowButton())
						Button("Take it away") {
							asks = false
							model.core.does(Does(.key, by: id))
						}.buttonStyle(WindowButton(main: true))
					}
				}
				Hair().padding(.leading, 13)
				Which(title: "Model", hint: "its name there", usual: who.at == true ? "" : who.models?.first ?? "", all: (who.models ?? []).map { AVoice(id: $0, name: $0) }, others: (who.others ?? []).map { AVoice(id: $0, name: $0) }, at: who.inside, chosen: $draft.model, names: $draft.names)
				if job == .says, who.voiced != true {
					Hair().padding(.leading, 13)
					Which(title: "Voice", hint: "its name there", usual: "", all: [AVoice(id: "", name: "The usual one")] + voices(who), others: [], at: who.inside, chosen: $draft.voice, names: $draft.namesVoice)
				}
				if job == .hears {
					Hair().padding(.leading, 13)
					Row(title: "Send names", text: "Your own, as this Mac has it, your agents’, and those in your window. They help it spell. Of a window only where your agents may use the app.") {
						Switch(on: now.names, label: "Send names") { model.core.does(Does(.names, yes: $0)) }
					}
				}
			}
			Quietly(says(who, work))
			TryCard(job: job, try: ours, ready: draft.opens(who), uses: uses ? nil : who.inside, begins: tries, ends: ends, allows: { model.core.does(Does(.mic)) }, use: use)
		}
	}

	private var which: String { who.map(draft.which) ?? "" }
	/// The voices that speak by the model that stands here.
	private func voices(_ who: Who) -> [AVoice] {
		let model = draft.model.isEmpty ? who.models?.first : draft.model
		return (who.voices ?? []).filter { $0.of == nil || $0.of == model }
	}

	/// The try, if it is of what stands here.
	private var ours: Try? { now?.try.flatMap { $0.for == job && $0.by == id && ($0.model ?? "") == which && who.map(draft.told) == true ? $0 : nil } }
	private var uses: Bool { work?.by == id && (work?.model ?? "") == which }

	private func gives() {
		guard let who else { return }
		for d in draft.gives(to: who) { model.core.does(d) }
	}

	private func tries() {
		gives()
		model.core.does(Does(.try, text: which, yes: true, by: id, for: job))
	}

	private func use() {
		model.core.does(Does(.pick, text: which, by: id, for: job))
		model.page = .job(job)
	}

	private func ends() {
		if now?.try != nil { model.core.does(Does(.try)) }
	}

	private func says(_ who: Who, _ work: Work) -> String {
		let kept = who.key == true ? "Your key is in your Keychain. " : "Your key goes into your Keychain. "
		let here = work.who.first { $0.here == true && $0.id != "rules" }
		let then = switch job {
		case .hears: here.map { "If \(who.inside) does not answer in 2 s, \($0.name) on this Mac steps in, and the bubble says so." } ?? "Where \(who.inside) does not answer in 2 s, the bubble says so."
		case .says: here == nil ? "Where \(who.inside) does not answer in 2 s, the answer is on the screen." : "If \(who.inside) does not answer in 2 s, or has no voice for a language, a voice of macOS speaks."
		case .decides: here.map { "If \(who.inside) takes long, \($0.name) on this Mac is asked too, and the first answer counts." } ?? "Where \(who.inside) does not answer, you are asked a little more often."
		}
		return kept + then
	}
}

/// Which is a model or a voice of somebody: one from a list of what there is at the moment, or
/// any by its name.
private struct Which: View {
	let title: String
	let hint: String
	/// The one that is taken where they choose none, or nothing.
	let usual: String
	let all: [AVoice]
	/// What else there is, which may not do the job.
	let others: [AVoice]
	let at: String
	@Binding var chosen: String
	@Binding var names: Bool

	private var now: String { chosen.isEmpty ? usual : chosen }
	private var lists: Bool { !all.isEmpty || !others.isEmpty }
	private var says: String { (all + others).first { $0.id == now }?.name ?? (now.isEmpty ? "Choose one" : now) }

	var body: some View {
		if lists, !names {
			Row(title: title, text: "") {
				Picks(says: says) {
					if !all.isEmpty { list(all) }
					if !others.isEmpty { SwiftUI.Menu("Others at \(at)") { list(others) } }
					Divider()
					Button("Another name…") { (chosen, names) = ("", true) }
				}
				.accessibilityLabel("\(title) \(says)")
			}
		} else {
			Field(name: title, hint: hint, text: Binding(get: { chosen }, set: { (chosen, names) = ($0, true) }), does: {}) {
				if lists {
					Button { (chosen, names) = ("", false) } label: { Image(systemName: "list.bullet").font(.system(size: 11, weight: .semibold)).frame(width: 24, height: 24).contentShape(Rectangle()) }
						.buttonStyle(.plain).foregroundStyle(Look.dim).help("Choose from a list").accessibilityLabel("Choose from a list")
				}
			}
		}
	}

	private func list(_ all: [AVoice]) -> some View {
		Picker(title, selection: Binding(get: { now }, set: { chosen = $0 })) { ForEach(all) { Text($0.name).tag($0.id) } }.pickerStyle(.inline).labelsHidden()
	}
}

/// TryCard is one try, before they choose somebody: what it heard, and in which time.
struct TryCard: View {
	let job: Job
	let `try`: Try?
	let ready: Bool
	/// Whom they would use then, unless they do already.
	let uses: String?
	let begins: () -> Void
	let ends: () -> Void
	let allows: () -> Void
	let use: () -> Void

	private var went: Try.Went? { `try`?.went }

	var body: some View {
		Rows {
			VStack(alignment: .leading, spacing: 11) {
				HStack(alignment: .firstTextBaseline, spacing: 9) {
					switch went {
					case .well: Image(systemName: "checkmark.circle").foregroundStyle(Look.mint)
					case .late: Image(systemName: "exclamationmark.triangle").foregroundStyle(Look.late)
					case .not: Image(systemName: "xmark.circle").foregroundStyle(Look.wrong)
					case .on, .listens, .speaks, nil: EmptyView()
					}
					VStack(alignment: .leading, spacing: 2) {
						Text(title).fontWeight(.medium)
						if !text.isEmpty { Text(text).font(.small12).foregroundStyle(Look.dim) }
					}
					.fixedSize(horizontal: false, vertical: true)
					Spacer(minLength: 0)
					if went == .listens || went == .speaks { Wave(color: Look.mint).alignmentGuide(.firstTextBaseline) { $0[.bottom] - 3 } }
				}
				.accessibilityElement(children: .combine)
				HStack(spacing: 8) {
					switch went {
					case .on, .listens, .speaks: Button("Stop", action: ends).buttonStyle(WindowButton())
					case .well, .late, .not, nil:
						Button(action: begins) { Label(went == nil ? (job == .says ? "Listen" : "Try it") : (job == .says ? "Listen again" : "Try again"), systemImage: job == .hears ? "mic" : job == .says ? "speaker.wave.2" : "play") }.buttonStyle(WindowButton(main: went == nil)).disabled(!ready)
					}
					if `try`?.do == Does.Deed.mic.rawValue { Button("Open System Settings", action: allows).buttonStyle(WindowButton()) }
					Spacer(minLength: 0)
					if went == .well || went == .late {
						if let uses { Button("Use \(uses)", action: use).buttonStyle(WindowButton(main: went == .well)) } else { Text("In use").foregroundStyle(Look.dim) }
					}
				}
			}
			.padding(13)
			.frame(maxWidth: .infinity, alignment: .leading)
		}
		.onChange(of: went) { // whoever cannot see it hears how it went
			if went == .well || went == .late || went == .not { tell("\(title) \(text)") }
		}
	}

	private var quoted: String { `try`?.title.map { "“\($0)”" } ?? "" }

	private var title: String {
		switch (went, job) {
		case (nil, .hears): "Try it with your own voice first"
		case (nil, .says): "Listen to it first"
		case (nil, .decides): "Try it first"
		case (.on, _): "One moment…"
		case (.listens, _): quoted.isEmpty ? "Say something" : quoted
		case (.speaks, _): quoted
		case (.well, .decides), (.late, .decides): `try`?.title ?? ""
		case (.well, _), (.late, _): quoted
		case (.not, _): "It did not work"
		}
	}

	private var text: String {
		switch (went, job) {
		case (nil, .hears): "You see what it hears, and how long it takes. Your agents are told none of it."
		case (nil, .says): "It says a sentence, and you see how soon it begins."
		case (nil, .decides): "It is asked about a window that is made up, and you see how long it takes."
		case (.on, _): `try`?.text ?? ""
		case (.speaks, _): ""
		case (.listens, _): quoted.isEmpty ? "Such as: reply to Priya that Friday works." : ""
		case (.well, _), (.late, _), (.not, _): `try`?.text ?? ""
		}
	}
}

/// What they speak: one language most, and perhaps another one that they mix it with.
struct Speaks: View {
	let now: Models
	let does: (String) -> Void

	private var first: String { now.speaks.first ?? "" }
	private var other: String { now.speaks.dropFirst().first ?? "" }

	var body: some View {
		Picks(says: Self.says(now)) {
			Picker("Mixed with", selection: Binding(get: { other }, set: { does($0.isEmpty ? first : "\(first) \($0)") })) {
				Text("Nothing else").tag("")
				ForEach(now.languages.filter { $0.code != first }) { Text($0.name).tag($0.code) }
			}
			.pickerStyle(.menu)
			Divider()
			Picker("You speak", selection: Binding(get: { first }, set: { does(other.isEmpty || other == $0 ? $0 : "\($0) \(other)") })) {
				ForEach(now.languages) { Text($0.name).tag($0.code) }
			}
			.pickerStyle(.inline).labelsHidden()
		}
		.accessibilityLabel("You speak \(Self.says(now))")
	}

	static func says(_ now: Models) -> String {
		let names = now.speaks.compactMap { code in now.languages.first { $0.code == code }?.name }
		return names.count > 1 ? "\(names[0]), with \(names[1])" : names.first ?? "Choose one"
	}
}

/// A menu, as a button of this window.
struct Picks<Content: View>: View {
	let says: String
	@ViewBuilder let content: Content

	var body: some View {
		SwiftUI.Menu { content } label: {
			HStack(spacing: 6) {
				Text(says)
				Image(systemName: "chevron.down").font(.system(size: 9, weight: .semibold)).foregroundStyle(Look.dim)
			}
		}
		.menuStyle(.button).menuIndicator(.hidden).buttonStyle(WindowButton()).fixedSize()
	}
}

/// A name, and what they write beside it.
struct Field<Control: View>: View {
	let name: String
	let hint: String
	@Binding var text: String
	var secret = false
	let does: () -> Void
	@ViewBuilder var control: Control
	@FocusState private var focused: Bool

	var body: some View {
		HStack(spacing: 8) {
			Text(name).fontWeight(.medium)
			Spacer(minLength: 8)
			Group { if secret { SecureField("", text: $text) } else { TextField("", text: $text) } }
				.textFieldStyle(.plain)
				.font(.system(size: 13, design: .monospaced))
				.hint(hint, shows: text.isEmpty, color: Look.dim)
				.focused($focused)
				.onSubmit(does)
				.onChange(of: focused) { if !focused { does() } }
				.padding(.horizontal, 10)
				.frame(width: 250, height: 32)
				.background(RoundedRectangle(cornerRadius: 8, style: .continuous).fill(Look.button))
				.overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(focused ? Look.mint : Look.edge))
				.overlay(alignment: .trailing) { control.padding(.trailing, 4) }
				.accessibilityLabel(name)
				.accessibilityHint(hint)
		}
		.padding(.horizontal, 13)
		.frame(minHeight: 48)
	}
}

extension Field where Control == EmptyView {
	init(name: String, hint: String, text: Binding<String>, does: @escaping () -> Void) {
		self.init(name: name, hint: hint, text: text, does: does) { EmptyView() }
	}
}

/// The way back, and where they are.
struct Back: View {
	let to: String
	let at: String
	let goes: () -> Void

	var body: some View {
		HStack(spacing: 14) {
			Button(action: goes) { Label(to, systemImage: "chevron.left").labelStyle(Near()).foregroundStyle(Look.mint).fixedSize().contentShape(Rectangle()) }.buttonStyle(.plain).accessibilityLabel("Back to \(to)")
			Text(at).font(.system(size: 14, weight: .semibold)).accessibilityAddTraits(.isHeader)
		}
		.frame(minHeight: 22)
	}

	private struct Near: LabelStyle {
		func makeBody(configuration: Configuration) -> some View {
			HStack(spacing: 5) {
				configuration.icon.font(.system(size: 11, weight: .semibold))
				configuration.title
			}
		}
	}
}

/// That a row leads somewhere.
struct Goes: View {
	var body: some View { Image(systemName: "chevron.right").font(.system(size: 11, weight: .semibold)).foregroundStyle(Look.dim).accessibilityHidden(true) }
}

/// Something that is said in a page beside its rows.
struct Quietly: View {
	let text: String
	init(_ text: String) { self.text = text }
	var body: some View { Text(text).font(.small12).foregroundStyle(Look.dim).fixedSize(horizontal: false, vertical: true).padding(.horizontal, 4) }
}
