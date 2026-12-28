import AppKit
import SwiftUI

/// Settings is what they may look up and change: whom this Mac is linked to, and which apps
/// agents may use.
public struct Settings: View {
	let model: Model
	@State private var page: Page

	public enum Page: String, CaseIterable, Identifiable, Sendable {
		case you = "You", apps = "Apps it may use"
		public var id: Self { self }
		var icon: String { self == .you ? "person.crop.circle" : "macwindow" }
	}

	public init(model: Model, page: Page = .apps) {
		self.model = model
		_page = State(initialValue: page)
	}

	public var body: some View {
		HStack(alignment: .top, spacing: 0) {
			VStack(spacing: 2) {
				ForEach(Page.allCases) { p in
					Button { page = p } label: {
						Label(p.rawValue, systemImage: p.icon).frame(maxWidth: .infinity, minHeight: 32, alignment: .leading).padding(.horizontal, 9)
							.foregroundStyle(p == page ? Look.onMint : Look.ink)
							.background(RoundedRectangle(cornerRadius: 7, style: .continuous).fill(p == page ? Look.mint : .clear))
							.contentShape(Rectangle())
					}
					.buttonStyle(.plain)
					.accessibilityAddTraits(p == page ? .isSelected : [])
				}
				Spacer()
			}
			.padding(EdgeInsets(top: 8, leading: 10, bottom: 16, trailing: 10))
			.frame(width: 176)
			.background(Look.side)
			ScrollView {
				VStack(alignment: .leading, spacing: 16) {
					switch page {
					case .you: You(model: model)
					case .apps: Apps(model: model)
					}
				}
				.padding(EdgeInsets(top: 8, leading: 18, bottom: 20, trailing: 18))
				.frame(maxWidth: .infinity, alignment: .leading)
			}
			.background(Look.window)
		}
		.font(.body13)
		.foregroundStyle(Look.ink)
		.frame(minWidth: 690, minHeight: 430)
	}
}

/// Apps is the list of what agents may use. All agents of the team go by it.
struct Apps: View {
	let model: Model
	private var now: Shows { model.core.shows }

	var body: some View {
		Rows {
			Row(title: "Agents may use this Mac", text: now.allowed ? "When this is off, they read, press and type nothing here." : "The system does not let them yet.") {
				if now.allowed { Switch(on: now.may, label: "Agents may use this Mac") { model.core.does(Does(.may, yes: $0)) } } else { Button("Open System Settings") { model.core.does(Does(.allow)) }.buttonStyle(WindowButton()) }
			}
		}
		Group {
			Rows(title: "Allowed", small: "asked once for each app") {
				if now.apps.isEmpty { Text("None yet. You are asked as an agent wants to work in one.").foregroundStyle(Look.dim).padding(13).frame(maxWidth: .infinity, alignment: .leading) }
				ForEach(now.apps) { app in
					if app.id != now.apps.first?.id { Hair().padding(.leading, 54) }
					Row(app: app.name, title: app.name, text: app.may ? "since \(Self.day(app.since))" : "you said not now") {
						Switch(on: app.may, label: app.name) { model.core.does(Does(.app, text: app.name, yes: $0)) }
					}
				}
			}
			Rows(title: "Never", small: "whoever asks") {
				Row(icon: "lock", title: "Passwords, Keychain Access, System Settings", text: "and every password field") { EmptyView() }
			}
			Button { add() } label: { Label("Add an app…", systemImage: "plus") }.buttonStyle(WindowButton())
		}
		.opacity(now.may && now.allowed ? 1 : 0.55)
	}

	/// A day has no hour, so it is the same one in each part of the world.
	static func day(_ since: String) -> String {
		guard let at = try? Date(since, strategy: .iso8601.year().month().day()) else { return since }
		return at.formatted(Date.FormatStyle(timeZone: .gmt).day().month(.wide))
	}

	private func add() {
		let open = NSOpenPanel()
		open.directoryURL = URL(filePath: "/Applications")
		open.allowedContentTypes = [.application]
		open.allowsMultipleSelection = true
		open.prompt = "Allow"
		open.message = "Agents of your team may use:"
		guard open.runModal() == .OK else { return }
		for url in open.urls { model.core.does(Does(.app, text: Self.name(of: url), yes: true)) }
	}

	/// The name that macOS shows for an app, by which the hands know it too (mac/hands).
	static func name(of app: URL) -> String {
		let shown = FileManager.default.displayName(atPath: app.path)
		return shown.lowercased().hasSuffix(".app") ? String(shown.dropLast(4)) : shown
	}
}

/// You is whom this Mac is linked to.
struct You: View {
	let model: Model
	@State private var asks = false
	private var now: Shows { model.core.shows }

	var body: some View {
		if let linked = now.linked {
			Rows {
				Row(icon: "person.2", title: linked.team, text: linked.person.map { "as \($0), at \(host(linked.server))" } ?? host(linked.server)) {
					if !asks { Button("Sign out…") { asks = true }.buttonStyle(WindowButton()) }
				}
				if asks { // here, and in no dialog of macOS: that needs its icons, and hangs where they do not come
					Hair()
					Row(title: "Sign this Mac out of \(linked.team)?", text: "Agents can’t use it any more. Your chat stays where it is.") {
						Button("Cancel") { asks = false }.buttonStyle(WindowButton())
						Button("Sign out") {
							asks = false
							model.core.does(Does(.unlink))
						}.buttonStyle(WindowButton(main: true))
					}
				}
			}
			if let answers = linked.answers { Text(answers).foregroundStyle(Look.dim).fixedSize(horizontal: false, vertical: true) }
			ForEach(now.talk.filter { $0.do == "forget" }) { e in
				Text(e.text).foregroundStyle(Look.wrong).fixedSize(horizontal: false, vertical: true)
				Button("Forget it here") { model.core.does(Does(.forget)) }.buttonStyle(WindowButton())
			}
		} else {
			Rows { Row(icon: "person.2", title: "This Mac is linked to nobody", text: now.why.isEmpty ? "Link it with your team to begin." : now.why) { Button("Link it") { model.opensStart() }.buttonStyle(WindowButton(main: true)) } }
		}
	}

	private func host(_ server: String) -> String { URL(string: server)?.host() ?? server }
}

/// Rows are things that belong together.
private struct Rows<Content: View>: View {
	var title = ""
	var small = ""
	@ViewBuilder let content: Content

	var body: some View {
		VStack(alignment: .leading, spacing: 6) {
			if !title.isEmpty {
				HStack { Text(title).font(.system(size: 12, weight: .semibold)).accessibilityAddTraits(.isHeader); Spacer(); Text(small).font(.small12).foregroundStyle(Look.dim) }.padding(.horizontal, 4)
			}
			VStack(spacing: 0) { content }
				.background(RoundedRectangle(cornerRadius: 10, style: .continuous).fill(Look.cell))
				.overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(Look.line))
		}
	}
}

private struct Row<Control: View>: View {
	var icon: String?
	var app: String?
	let title: String
	let text: String
	@ViewBuilder let control: Control

	init(icon: String? = nil, app: String? = nil, title: String, text: String, @ViewBuilder control: () -> Control) {
		self.icon = icon
		self.app = app
		self.title = title
		self.text = text
		self.control = control()
	}

	var body: some View {
		HStack(spacing: 11) {
			if let app { AppIcon(name: app, size: 30) }
			if let icon {
				Image(systemName: icon).foregroundStyle(Look.mint).frame(width: 30, height: 30).background(RoundedRectangle(cornerRadius: 8, style: .continuous).fill(Look.wash)).accessibilityHidden(true)
			}
			VStack(alignment: .leading, spacing: 1) {
				Text(title).fontWeight(.medium)
				Text(text).font(.small12).foregroundStyle(Look.dim).fixedSize(horizontal: false, vertical: true)
			}
			Spacer(minLength: 8)
			control
		}
		.padding(.horizontal, 13)
		.padding(.vertical, 9)
		.frame(minHeight: 48)
	}
}

/// Switch is on or off as the program beneath says, and tells it what they want.
private struct Switch: View {
	let on: Bool
	let label: String
	let wants: (Bool) -> Void

	var body: some View {
		Toggle(label, isOn: Binding(get: { on }, set: { wants($0) })).labelsHidden().toggleStyle(.switch).tint(Look.mint)
	}
}
