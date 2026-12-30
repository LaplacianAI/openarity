import SwiftUI

/// Names are those they want to be written right: whoever hears them is told these, and what sounds
/// like one of them is written so.
struct Names: View {
	let model: Model
	@State private var text = ""
	@State private var added: String? // which is on its way to the list
	@FocusState private var focused: Bool

	private var known: [Known] { model.core.shows.models?.known ?? [] }
	private var adds: String { text.trimmingCharacters(in: .whitespacesAndNewlines) }

	var body: some View {
		Back(to: Job.hears.title, at: "Names it should know") { model.page = .job(.hears) }
		VStack(alignment: .leading, spacing: 6) {
			HStack(spacing: 8) {
				TextField("", text: $text)
					.textFieldStyle(.plain)
					.hint("a person, a place, a product", shows: text.isEmpty, color: Look.dim)
					.focused($focused)
					.onSubmit(add)
					.accessibilityLabel("A name to add")
					.accessibilityHint("A person, a place, a product")
					.padding(.horizontal, 12)
					.frame(height: 32)
					.background(RoundedRectangle(cornerRadius: 8, style: .continuous).fill(Look.button))
					.overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(focused ? Look.mint : Look.edge))
				Button("Add", action: add).buttonStyle(WindowButton(main: true)).disabled(adds.isEmpty)
			}
			if !text.isEmpty, let why = model.core.shows.models?.unknown { Text(why).font(.small12).foregroundStyle(Look.late).fixedSize(horizontal: false, vertical: true).padding(.horizontal, 4) }
		}
		.onChange(of: known) { _, now in
			if Self.has(now, added) { (text, added) = ("", nil) } // so the line is for the next one
		}
		Rows {
			Row(title: "Write them as they stand here", text: "Also where it heard something that sounds the same") {
				Switch(on: model.core.shows.models?.spells == true, label: "Write them as they stand here") { model.core.does(Does(.spell, yes: $0)) }
			}
		}
		if !known.isEmpty {
			Rows {
				ForEach(known) { name in
					if name != known.first { Hair().padding(.leading, 13) }
					Row(title: name.name, text: Self.says(name)) {
						Button { model.core.does(Does(.know, text: name.name, yes: false)) } label: {
							Image(systemName: "xmark").font(.system(size: 10, weight: .bold)).foregroundStyle(Look.dim).frame(width: 28, height: 28).contentShape(.rect)
						}
						.buttonStyle(.plain).help("Take it off the list").accessibilityLabel("Take \(name.name) off the list")
					}
				}
			}
		}
		Quietly("Your own name, your agents and what is on your screen are known already. The list stays on this Mac. If somebody else hears you, it goes there only where you let names go.")
	}

	private func add() {
		guard !adds.isEmpty else { return }
		model.core.does(Does(.know, text: adds, yes: true))
		(text, added) = Self.has(known, adds) ? ("", nil) : (text, adds) // it stands first already, so nothing changes
	}

	/// Whether the one that was added is on the list: it is the first then, without the signs that end
	/// one. A name that they said moves up as well, and they may be writing another.
	static func has(_ known: [Known], _ added: String?) -> Bool {
		func letters(_ s: String) -> String { s.lowercased().filter { $0.isLetter || $0.isNumber } }
		guard let added, let first = known.first else { return false }
		return letters(first.name) == letters(added)
	}

	/// What there is to say of one.
	static func says(_ name: Known) -> String {
		let times = name.times ?? 0
		let put = times == 0 ? nil : times == 1 ? "put right once" : "put right \(times) times"
		return [name.fixed.map { "you corrected this on \(Apps.day($0))" }, put].compactMap(\.self).joined(separator: ", ")
	}

	/// The list in one line: the first two, and how many more.
	static func says(_ known: [Known]) -> String {
		let first = known.prefix(2).map(\.name).joined(separator: ", ")
		return known.isEmpty ? "None yet" : known.count > 2 ? "\(first) and \(known.count - 2) more" : first
	}
}
