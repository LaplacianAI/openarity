import AppKit
import SwiftUI

/// Start is what they do once: link this Mac, let it be used, and say the first thing.
public struct Start: View {
	let model: Model
	let done: () -> Void
	@State private var late = false // they were in System Settings, and it is not on here yet
	@State private var address = ""

	public init(model: Model, done: @escaping () -> Void = {}) {
		self.model = model
		self.done = done
	}

	private var now: Shows { model.core.shows }

	public var body: some View {
		VStack(alignment: .leading, spacing: 16) {
			Text("Three things, once. Nothing is read or pressed before you allow it.").foregroundStyle(Look.dim).fixedSize(horizontal: false, vertical: true)
			VStack(spacing: 0) {
				link
				Hair()
				allow
				Hair()
				say
			}
			.background(RoundedRectangle(cornerRadius: 10, style: .continuous).fill(Look.cell))
			.overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(Look.line))
			if let coming = now.coming {
				VStack(alignment: .leading, spacing: 9) {
					Text(coming.says).foregroundStyle(Look.dim).fixedSize(horizontal: false, vertical: true)
					if coming.why == nil { ProgressView(value: Double(coming.got), total: Double(max(coming.of, coming.got, 1))).progressViewStyle(Bar()).accessibilityLabel("The small models") }
				}
			}
		}
		.font(.body13)
		.padding(EdgeInsets(top: 6, leading: 18, bottom: 20, trailing: 18))
		.frame(width: 430)
		.foregroundStyle(Look.ink)
		.background(Look.window)
	}

	private var link: some View {
		Once(number: 1, done: now.linked != nil, title: now.linked == nil ? "Link it with your team" : "It is linked with your team") {
			if let linked = now.linked {
				Small(linked.person.map { "\(linked.team), as \($0). Your chat with the team’s agents is yours alone." } ?? linked.team)
			} else {
				Small("The address of your team’s Openarity, as it is in your browser.")
				HStack(spacing: 8) {
					TextField("", text: $address)
						.textFieldStyle(.plain).hint("openarity.example.com", shows: address.isEmpty, color: Look.dim).padding(.horizontal, 10).frame(height: 32)
						.background(RoundedRectangle(cornerRadius: 8, style: .continuous).fill(Look.window))
						.overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(Look.edge))
						.onSubmit(links)
						.accessibilityLabel("The address of your team’s Openarity")
					Button(now.browser ? "Again" : "Link", action: links).buttonStyle(WindowButton(main: !now.browser)).disabled(address.trimmingCharacters(in: .whitespaces).isEmpty)
				}
				.padding(.top, 4)
				if now.browser { waits }
				if !now.why.isEmpty { Text(now.why).font(.small12).foregroundStyle(Look.wrong).fixedSize(horizontal: false, vertical: true) }
			}
		}
	}

	@ViewBuilder private var waits: some View {
		if now.page.isEmpty {
			HStack(spacing: 7) {
				ProgressView().controlSize(.small)
				Small("Press “Link this Mac” in your browser.")
			}
		} else {
			Small("Your browser did not open. Open this page in it, and press “Link this Mac” there.")
			Button { copy(now.page) } label: { Label("Copy the address", systemImage: "square.on.square") }.buttonStyle(WindowButton())
		}
	}

	private var allow: some View {
		Once(number: 2, done: now.allowed, title: now.allowed ? "It may use your Mac" : "Let it use your Mac") {
			if now.allowed {
				Small("It reads the window in front of you, and presses and types for you, in the apps you let it.")
			} else {
				Small("It reads the window in front of you, presses and types for you. macOS calls this Accessibility, and shows a list: switch Openarity on there.")
				Button {
					model.core.does(Does(.allow))
					Task { try? await Task.sleep(for: .seconds(20)); late = true }
				} label: { Label("Open System Settings", systemImage: "arrow.up.forward.square") }.buttonStyle(WindowButton(main: now.linked != nil)).padding(.top, 4)
				if late { Small("Is it on there already? Then macOS still means an older Openarity: take it out of the list with −, and add it again with +.") }
			}
		}
	}

	@ViewBuilder private var say: some View {
		if let voice = now.voice { hear(voice) } else { write }
	}

	private func hear(_ voice: Voice) -> some View {
		Once(number: 3, done: voice.on, title: voice.on ? "It hears you" : "Let it hear you") {
			if voice.on {
				if let hour = now.hour, hour.minutes > 0 { Small("While it hears you it remembers \(Hour.says(hour.minutes).lowercased()) of your screen, on this Mac alone. You can change that in the settings.") }
				Small("Say what you want, in any app. A \(now.allowed ? "tap on the right ⌥ key" : "click on its microphone") mutes it, and the microphone is off then.")
			} else {
				Small("Only while it is not muted. What you say becomes words \(place)." + (voice.comes ? " It can hear you once its small model is here." : ""))
				HStack(spacing: 8) {
					Button { model.mutes() } label: { Label("Allow the microphone", systemImage: "mic") }
						.buttonStyle(WindowButton(main: now.linked != nil && now.allowed)).disabled(now.linked == nil || voice.comes)
					Button { done(); model.type() } label: { Label("I will type", systemImage: "keyboard") }.buttonStyle(WindowButton()).disabled(now.linked == nil)
				}
				.padding(.top, 4)
			}
		}
	}

	/// Where that is.
	private var place: String {
		guard let who = now.models?.hears?.does, who.here != true else { return "on this Mac" }
		return "at \(who.name)"
	}

	private var write: some View {
		Once(number: 3, done: false, title: "Say what you want") {
			Small("Press ⌥ space in any app, and type.")
			Button { done(); model.type() } label: { Label("Type something", systemImage: "keyboard") }
				.buttonStyle(WindowButton(main: now.linked != nil && now.allowed)).disabled(now.linked == nil).padding(.top, 4)
		}
	}

	private func links() {
		let to = address.trimmingCharacters(in: .whitespaces)
		if !to.isEmpty { model.core.does(Does(.link, text: to)) }
	}

	private func copy(_ text: String) {
		NSPasteboard.general.clearContents()
		NSPasteboard.general.setString(text, forType: .string)
	}
}

extension Coming {
	private static func set(_ n: Int) -> String { n.formatted(.number.locale(Locale(identifier: "en_US"))) } // as all of this is in English

	/// Nobody has to wait for it, and nothing breaks where it does not come.
	var says: String {
		if let why { return "A small model did not come: \(why). It is tried again in an hour." + (without.map { " " + $0 } ?? "") }
		return (many > 1 ? "\(many == 2 ? "Two" : "\(many)") small models are on their way: " : "A small model is on its way: ") + "\(Self.set(got)) of \(Self.set(of)) MB. " + (waits == true ? "It goes on by itself once the network is back." : "You can type meanwhile.")
	}
}

private struct Bar: ProgressViewStyle {
	func makeBody(configuration: Configuration) -> some View {
		GeometryReader { room in
			ZStack(alignment: .leading) {
				Capsule().fill(Look.edge)
				Capsule().fill(Look.mint).frame(width: max(5, room.size.width * (configuration.fractionCompleted ?? 0)))
			}
		}
		.frame(height: 5)
	}
}

/// One of the things they do once.
private struct Once<Content: View>: View {
	let number: Int
	let done: Bool
	let title: String
	@ViewBuilder let content: Content

	var body: some View {
		HStack(alignment: .top, spacing: 12) {
			ZStack {
				Circle().fill(done ? Look.mint : Look.wash)
				if done {
					Image(systemName: "checkmark").font(.system(size: 11, weight: .bold)).foregroundStyle(Look.onMint)
				} else {
					Text("\(number)").font(.system(size: 12, weight: .semibold)).foregroundStyle(Look.mint)
				}
			}
			.frame(width: 24, height: 24)
			.accessibilityLabel(done ? "Done" : "Step \(number)")
			VStack(alignment: .leading, spacing: 5) {
				Text(title).font(.system(size: 13.5, weight: .semibold)).accessibilityAddTraits(.isHeader)
				content
			}
			.frame(maxWidth: .infinity, alignment: .leading)
		}
		.padding(13)
	}
}

private struct Small: View {
	let text: String
	init(_ text: String) { self.text = text }
	var body: some View { Text(text).font(.small12).foregroundStyle(Look.dim).fixedSize(horizontal: false, vertical: true) }
}
