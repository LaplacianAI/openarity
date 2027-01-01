import AppKit
import SwiftUI

/// Question is what they are asked before something is sent, deleted or paid for. Nothing
/// but a click on the button, or a yes that is typed, means yes.
struct Question: View {
	let model: Model
	let ask: Ask

	var body: some View {
		Card(model: model) {
			let picture = Pictured(ask.spot)
			if picture?.whole == true { picture }
			HStack(spacing: 11) {
				if picture?.whole == false { picture }
				VStack(alignment: .leading, spacing: 4) {
					if ask.again == true { Text("It changed while you looked.").font(.small12).foregroundStyle(Look.glow) }
					Text(ask.title).font(.title15).fixedSize(horizontal: false, vertical: true)
				}
				if ask.later != nil { // three buttons take the whole line
					Spacer(minLength: 0)
					EndButton(model: model)
				}
			}
			if let body = ask.body, !body.isEmpty { Along(parts: body).id(ask.id) } // each from its top
			if let small = ask.small { Text(small).font(.small12).foregroundStyle(Look.glow).fixedSize(horizontal: false, vertical: true) }
			HStack(spacing: 9) {
				Button(ask.yes) { model.answers(ask, yes: true) }.buttonStyle(BubbleButton(yes: true))
				if let later = ask.later { Button(later) { model.answers(ask, yes: false, later: true) }.buttonStyle(BubbleButton()) }
				Button(ask.no) { model.answers(ask, yes: false) }.buttonStyle(BubbleButton())
				if ask.later == nil {
					Spacer(minLength: 0)
					EndButton(model: model)
				}
			}
			if !model.typing {
				Text(hint).font(.small12).foregroundStyle(Look.faint)
			}
		}
		.onChange(of: ask.id, initial: true) { asked(model, ask) }
	}

	private var hint: String {
		let aloud = model.core.shows.voice?.on == true
		if ask.later != nil { return aloud ? "Say yes, later or skip." : "Or type yes, later or skip." }
		return aloud ? "Say yes or no, or what to change." : "Or type yes, no, or what to change."
	}
}

/// All that goes along with a yes, where the question has not all of it. What has a name,
/// as who gets it, stands first and apart from the text: so no text pushes it out of sight,
/// or passes for it.
struct Along: View {
	let named, text: [Ask.Part]

	init(parts: [Ask.Part]) {
		named = parts.filter { $0.what != nil }
		text = parts.filter { $0.what == nil }
	}

	var body: some View {
		if !named.isEmpty {
			Bounded(most: 110) {
				ForEach(named.indices, id: \.self) { i in
					HStack(alignment: .firstTextBaseline, spacing: 8) {
						Text(named[i].what!).foregroundStyle(Look.faint).frame(width: 28, alignment: .leading)
						Text(named[i].text).foregroundStyle(Look.bright).fixedSize(horizontal: false, vertical: true)
					}
					.accessibilityElement(children: .combine)
				}
			}
		}
		if !text.isEmpty {
			Bounded(most: 130) {
				ForEach(text.indices, id: \.self) { Text(text[$0].text).foregroundStyle(Look.soft).fixedSize(horizontal: false, vertical: true) }
			}
			.padding(.leading, 10)
			.overlay(alignment: .leading) { Capsule().fill(Look.lift).frame(width: 3) } // as what is quoted
		}
	}
}

/// Bounded is as high as what is in it, and no higher than most: then it scrolls, and says
/// that there is more.
struct Bounded<Content: View>: View {
	let most: CGFloat
	@ViewBuilder let content: Content
	@State private var height: CGFloat = 0
	@State private var more = true

	var body: some View {
		let all = VStack(alignment: .leading, spacing: 4) { content }
			.frame(maxWidth: .infinity, alignment: .leading)
			.onGeometryChange(for: CGFloat.self) { $0.size.height } action: { height = $0 }
		if height > most {
			VStack(alignment: .leading, spacing: 3) {
				ScrollView { all.onGeometryChange(for: Bool.self) { $0.frame(in: .scrollView).maxY > most + 1 } action: { more = $0 } }
					.frame(height: most)
				Label("There is more", systemImage: "arrow.down").font(.small12).foregroundStyle(Look.glow).opacity(more ? 1 : 0)
			}
		} else {
			all
		}
	}
}

/// AppQuestion is whether agents may use an app. It is asked once for each, and looks like
/// the system's own, as it is about their Mac and not about what goes on.
struct AppQuestion: View {
	let model: Model
	let ask: Ask
	let app: String

	var body: some View {
		VStack(alignment: .leading, spacing: 14) {
			HStack(alignment: .top, spacing: 12) {
				AppIcon(name: app, size: 32)
				VStack(alignment: .leading, spacing: 5) {
					Text(ask.title).font(.title15).fixedSize(horizontal: false, vertical: true)
					ForEach((ask.body ?? []).indices, id: \.self) { Text(ask.body![$0].text).fixedSize(horizontal: false, vertical: true) }
					if let small = ask.small { Text(small).font(.small12).foregroundStyle(Look.dim).fixedSize(horizontal: false, vertical: true) }
				}
			}
			HStack(spacing: 8) {
				Spacer()
				Button(ask.no) { model.answers(ask, yes: false) }.buttonStyle(WindowButton())
				Button(ask.yes) { model.answers(ask, yes: true) }.buttonStyle(WindowButton(main: true))
			}
		}
		.padding(18)
		.frame(width: 400, alignment: .leading)
		.foregroundStyle(Look.ink)
		.background(RoundedRectangle(cornerRadius: 14, style: .continuous).fill(Look.window))
		.overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(Look.edge))
		.onChange(of: ask.id, initial: true) { asked(model, ask) }
	}
}

/// A question came up, or changed. It counts from now, and is read out to who hears the
/// screen.
@MainActor private func asked(_ model: Model, _ ask: Ask) {
	model.shows(ask.id)
	tell(ask.title)
}

/// The icon of an app, by its name.
struct AppIcon: View {
	let name: String
	let size: CGFloat

	var body: some View {
		if let icon = Self.find(name) {
			Image(nsImage: icon).resizable().frame(width: size, height: size).accessibilityHidden(true)
		} else {
			Image(systemName: "app.dashed").font(.system(size: size * 0.6)).foregroundStyle(Look.mint).frame(width: size, height: size)
				.background(RoundedRectangle(cornerRadius: size / 4, style: .continuous).fill(Look.wash)).accessibilityHidden(true)
		}
	}

	private static func find(_ name: String) -> NSImage? {
		let home = FileManager.default.homeDirectoryForCurrentUser.path
		let places = ["/Applications", "/System/Applications", "/System/Applications/Utilities", home + "/Applications", "/System/Library/CoreServices"]
		let path = places.map { "\($0)/\(name).app" }.first { FileManager.default.fileExists(atPath: $0) }
			?? NSWorkspace.shared.runningApplications.first { $0.localizedName == name }?.bundleURL?.path
		return path.map { NSWorkspace.shared.icon(forFile: URL(filePath: $0).resolvingSymlinksInPath().path) }
	}
}
