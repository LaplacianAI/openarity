import SwiftUI

/// Finds looks for a model on Hugging Face, and says whether it runs on this Mac before anything
/// of it comes.
struct Finds: View {
	let model: Model
	let job: Job
	@State private var text = ""
	@FocusState private var focused: Bool

	private var now: Search? { model.core.shows.models?.look.flatMap { $0.for == job ? $0 : nil } }

	var body: some View {
		Back(to: job.title, at: "From Hugging Face") { model.page = .job(job) }
			.onAppear { (text, focused) = (now?.text ?? "", true) }
			.onDisappear { if now != nil { model.core.does(Does(.look, for: job)) } }
		HStack(spacing: 9) {
			Image(systemName: "magnifyingglass").foregroundStyle(Look.dim).accessibilityHidden(true)
			TextField("", text: $text)
				.textFieldStyle(.plain)
				.font(.system(size: 13, design: .monospaced))
				.hint("owner/name, its address, or a few words", shows: text.isEmpty, color: Look.dim)
				.focused($focused)
				.onSubmit { looks(for: text) }
				.accessibilityLabel("A model on Hugging Face")
				.accessibilityHint("Its name, its address, or a few words")
			if now?.went == .on { ProgressView().controlSize(.small).accessibilityLabel("Looking") }
		}
		.padding(.horizontal, 12)
		.frame(height: 36)
		.background(RoundedRectangle(cornerRadius: 9, style: .continuous).fill(Look.button))
		.overlay(RoundedRectangle(cornerRadius: 9, style: .continuous).strokeBorder(focused ? Look.mint : Look.edge))
		if let now {
			result(now).onChange(of: now) { tells($1) }
		} else {
			Quietly(job == .hears ? "Hearing runs Whisper files made for whisper.cpp. There are some for many languages: write “whisper tamil”, say." : "Small decisions run GGUF files of models that give chances, such as qev, Kev or Laya.")
		}
	}

	@ViewBuilder private func result(_ now: Search) -> some View {
		if now.went == .well, let of = now.of {
			Rows {
				Head(icon: "checkmark.circle", color: Look.mint, title: "It runs on this Mac", text: "")
				Fact(name: "Does", says: now.does ?? "")
				if let files = now.files, files.count > 1 {
					Fact(name: "File") {
						Picks(says: files.first { $0.id == of }.map(Self.says) ?? "") {
							Picker("File", selection: Binding(get: { of }, set: { looks(for: $0) })) { ForEach(files) { Text(Self.says($0)).tag($0.id) } }.pickerStyle(.inline).labelsHidden()
						}
						.accessibilityLabel("File")
					}
				}
				if now.files?.count ?? 0 < 2 { Fact(name: "Gets", says: now.size ?? "") }
				Fact(name: "Licence") {
					Text(now.licence ?? "it does not say").foregroundStyle(now.home == true ? Look.late : Look.ink)
					if now.home == true { Text("not for use at work").foregroundStyle(Look.late) }
					About(page: now.page)
				}
				HStack {
					Text("Nothing is downloaded yet.").font(.small12).foregroundStyle(Look.dim)
					Spacer(minLength: 8)
					Button {
						model.core.does(Does(.get, text: of, for: job))
						model.page = .mine(of, for: job)
					} label: { Label("Get it", systemImage: "arrow.down.to.line") }.buttonStyle(WindowButton(main: true))
				}
				.padding(13)
			}
		} else if now.went == .well {
			Rows(title: now.with.map { "With “\($0)” in the name" } ?? "On Hugging Face", small: "the most used first") {
				ForEach(now.names ?? [], id: \.self) { name in
					if name != now.names?.first { Hair().padding(.leading, 13) }
					Button { looks(for: name) } label: { Row(title: name, text: "") { Goes() }.contentShape(Rectangle()) }.buttonStyle(.plain)
				}
			}
		} else if now.went == .not {
			Rows {
				Head(icon: "xmark.circle", color: Look.wrong, title: now.unknown == true || Self.name(now.text) == nil ? "Nothing found" : "It does not run here", text: now.why ?? "")
				if let words = Self.name(now.text) {
					HStack { Button { looks(for: words) } label: { Label("Look for one like it that runs", systemImage: "magnifyingglass") }.buttonStyle(WindowButton()); Spacer(minLength: 0) }.padding([.horizontal, .bottom], 13)
				}
			}
		}
	}

	private func looks(for what: String) {
		let what = what.trimmingCharacters(in: .whitespacesAndNewlines)
		guard !what.isEmpty else { return }
		text = what
		model.core.does(Does(.look, text: what, for: job))
	}

	private func tells(_ now: Search) {
		switch now.went {
		case .well: tell(now.of != nil ? "It runs on this Mac" : "\(now.names?.count ?? 0) found")
		case .not: tell(now.why ?? "")
		default: break
		}
	}

	private static func says(_ file: Search.File) -> String { "\(file.name.split(separator: "/").last ?? ""), \(file.size)" }

	/// The words in the name of a model, if one was named: by these another one is found.
	static func name(_ text: String) -> String? {
		let parts = text.replacing(/^(https?:\/\/[^\/]+|(www\.)?(huggingface|hf)\.co)\//, with: "").split(separator: "/")
		guard parts.count > 1 else { return nil }
		return parts[1].split { "-_.".contains($0) }.joined(separator: " ")
	}
}

/// Mine is a model that they got from Hugging Face, or could: how it comes, a try, and that it does
/// the job.
struct Mine: View {
	let model: Model
	let job: Job
	let of: String
	@State private var asks = false

	private var now: Models? { model.core.shows.models }
	private var work: Work? { now?.of(job) }
	private var who: Who? { work?.who.first { $0.of == of } }
	private var ours: Try? { now?.try.flatMap { $0.for == job && $0.by == "here" && $0.model == of ? $0 : nil } }

	var body: some View {
		Back(to: job.title, at: who?.name ?? "") { model.page = .job(job) }.onDisappear(perform: ends)
		if let work, let who {
			Rows {
				Row(title: who.gets == true ? "On Hugging Face" : who.comes != true ? "From Hugging Face" : who.failed == true ? "That did not work" : "On its way", text: who.comes == true ? who.says : of) {
					if who.gets == true {
						Button { model.core.does(Does(.get, text: of, for: job)) } label: { Label("Get it, \(who.says)", systemImage: "arrow.down.to.line") }.buttonStyle(WindowButton(main: true))
					} else if who.failed == true {
						Button("Try again") { model.core.does(Does(.get, text: of, for: job)) }.buttonStyle(WindowButton(main: true))
						Button("Forget it", action: drops).buttonStyle(WindowButton())
					} else if who.comes == true {
						ProgressView().controlSize(.small).accessibilityHidden(true)
						Button("Stop and remove", action: drops).buttonStyle(WindowButton())
					} else {
						About(page: who.page)
					}
				}
				if who.gets == true {
					Hair().padding(.leading, 13)
					Fact(name: "Licence") {
						Text(who.licence ?? "it does not say")
						About(page: who.page)
					}
				}
			}
			if who.gets != true, who.comes != true {
				TryCard(job: job, try: ours, ready: true, uses: who.does(work) ? nil : "it", begins: { model.core.does(Does(.try, text: of, yes: true, by: "here", for: job)) }, ends: ends, allows: { model.core.does(Does(.mic)) }, use: use)
				Rows {
					if asks {
						Row(title: "Remove it?", text: who.does(work) ? (job == .says ? "The voices of macOS read out again." : "The one that comes with Openarity does this again.") : "You can get it again.") {
							Button("Cancel") { asks = false }.buttonStyle(WindowButton())
							Button("Remove it", action: drops).buttonStyle(WindowButton(main: true))
						}
					} else {
						Row(title: "On this Mac", text: "It takes \(who.says).") { Button("Remove it…") { asks = true }.buttonStyle(WindowButton()) }
					}
				}
			} else {
				Quietly("It comes once and goes on where it stopped. Then you try it before you use it.")
			}
		}
	}

	private func use() {
		model.core.does(Does(.pick, text: of, by: "here", for: job))
		model.page = .job(job)
	}

	private func ends() {
		if now?.try != nil { model.core.does(Does(.try)) }
	}

	/// What came of it goes too.
	private func drops() {
		ends()
		model.core.does(Does(.drop, text: of, for: job))
		model.page = .job(job)
	}
}

/// How it turned out, above what there is to say of it.
private struct Head: View {
	let icon: String
	let color: Color
	let title: String
	let text: String

	var body: some View {
		HStack(alignment: .firstTextBaseline, spacing: 9) {
			Image(systemName: icon).foregroundStyle(color).accessibilityHidden(true)
			VStack(alignment: .leading, spacing: 2) {
				Text(title).fontWeight(.medium)
				if !text.isEmpty { Text(text).font(.small12).foregroundStyle(Look.dim) }
			}
			.fixedSize(horizontal: false, vertical: true)
			Spacer(minLength: 0)
		}
		.padding(13)
		.accessibilityElement(children: .combine)
	}
}

/// A name and what it is, one under the other.
private struct Fact<Says: View>: View {
	let name: String
	@ViewBuilder let says: Says

	var body: some View {
		HStack(spacing: 8) {
			Text(name).foregroundStyle(Look.dim).frame(width: 76, alignment: .leading)
			says
			Spacer(minLength: 0)
		}
		.padding(.horizontal, 13)
		.frame(minHeight: 28)
	}
}

extension Fact where Says == Text {
	init(name: String, says: String) { self.init(name: name) { Text(says) } }
}

/// The page there, in their browser.
private struct About: View {
	let page: String?

	var body: some View {
		if let page = page.flatMap(URL.init(string:)), page.scheme == "https" { Link("Read about it", destination: page).foregroundStyle(Look.mint).font(.system(size: 13)) }
	}
}
