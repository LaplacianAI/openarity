import AppKit
import SwiftUI

/// Page is where they are in the settings.
public enum Page: Hashable, Sendable {
	case you, apps, alone, models
	/// Who could do one of the smaller jobs, and one of them.
	case job(Job)
	case who(String, for: Job)
	/// What there is on Hugging Face to do a job, and one of the models that they got there.
	case look(Job)
	case mine(String, for: Job)
	/// The names that whoever hears them is told.
	case names

	static let all: [(page: Self, name: String, icon: String)] = [
		(.you, "You", "person.crop.circle"), (.apps, "Apps it may use", "macwindow"), (.alone, "Watching", "eye"), (.models, "Models", "square.stack.3d.up"),
	]

	/// The one of them that it belongs to.
	var under: Self {
		switch self {
		case .you, .apps, .alone, .models: self
		case .job, .who, .look, .mine, .names: .models
		}
	}
}

/// Settings is what they may look up and change: whom this Mac is linked to, which apps
/// agents may use, and who does the smaller jobs.
public struct Settings: View {
	let model: Model

	public init(model: Model) { self.model = model }

	public var body: some View {
		HStack(alignment: .top, spacing: 0) {
			VStack(spacing: 2) {
				ForEach(Page.all, id: \.page) { p in
					let on = p.page == model.page.under
					Button { model.page = p.page } label: {
						Label(p.name, systemImage: p.icon).frame(maxWidth: .infinity, minHeight: 32, alignment: .leading).padding(.horizontal, 9)
							.foregroundStyle(on ? Look.onMint : Look.ink)
							.background(RoundedRectangle(cornerRadius: 7, style: .continuous).fill(on ? Look.mint : .clear))
							.contentShape(Rectangle())
					}
					.buttonStyle(.plain)
					.accessibilityAddTraits(on ? .isSelected : [])
				}
				Spacer()
			}
			.padding(EdgeInsets(top: 8, leading: 10, bottom: 16, trailing: 10))
			.frame(width: 176)
			.background(Look.side)
			ScrollView {
				VStack(alignment: .leading, spacing: 16) {
					switch model.page {
					case .you: You(model: model)
					case .apps: Apps(model: model)
					case .alone: ByItself(model: model)
					case .models: Jobs(model: model)
					case let .job(job): Could(model: model, job: job)
					case let .who(id, job): One(model: model, job: job, id: id).id(model.page)
					case .names: Names(model: model)
					case let .look(job): Finds(model: model, job: job).id(model.page)
					case let .mine(of, job): Mine(model: model, job: job, of: of).id(model.page)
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
		Ways(model: model)
		Group {
			if let hour = now.hour { Kept(model: model, hour: hour) }
			if !now.homes.isEmpty { Homes(model: model) }
			Rows(title: "Allowed", small: "asked once for each app") {
				if now.apps.isEmpty { Text("None yet. You are asked as an agent wants to work in one.").foregroundStyle(Look.dim).padding(13).frame(maxWidth: .infinity, alignment: .leading) }
				ForEach(now.apps) { app in
					if app.id != now.apps.first?.id { Hair().padding(.leading, 54) }
					Row(app: app.name, title: app.name, text: app.may ? "since \(Self.day(app.since))" : "you said not now") {
						Switch(on: app.may, label: app.name) { model.core.does(Does(.app, text: app.name, yes: $0)) }
					}
					if app.may {
						HStack {
							Text(Self.sees(app, now.asks.way)).font(.small12).foregroundStyle(Look.dim)
							Spacer(minLength: 8)
							Switch(on: Self.seen(app, now.asks.way), label: "Agents may see the window of \(app.name)") { model.core.does(Does(.sees, text: app.name, yes: $0)) }.controlSize(.mini)
						}
						.padding(EdgeInsets(top: 0, leading: 54, bottom: 10, trailing: 13))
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

	/// What the second switch is for: a picture of the window goes along.
	static func sees(_ app: App, _ way: Asks.Way) -> String { "They may see its window" + (app.seen == true || app.sees == true ? "" : way == .ask ? ". Not needed so far" : ", without a question") }

	/// Whether they do see it. Where nothing is asked, that is every app but those with a no.
	static func seen(_ app: App, _ way: Asks.Way) -> Bool { app.sees == true || app.seen != true && way != .ask }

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

/// Ways is how much they are asked. The last way is confirmed here, and ends after an hour if they
/// do not say otherwise.
struct Ways: View {
	let model: Model
	@State private var sure = false
	private var now: Asks { model.core.shows.asks }

	var body: some View {
		Rows(title: "How much it asks you", small: "also in the menu bar") {
			way(.ask, "Ask first", "Once for each app, and each time before something is sent, deleted or paid.")
			Hair().padding(.leading, 44)
			way(.auto, "Auto", "No question for an app, or to see one: pictures of its window go along. It does what you told it to, sending too. It asks where you did not say so yourself, with the full name of who gets it, and where it sees that something pays or deletes for good. What was on your screen is then kept of every app but those you said no to.")
			Hair().padding(.leading, 44)
			way(.full, "Full access" + (now.way == .full ? now.ends.map { ", until \($0)" } ?? ", until you switch it off" : "…"), "It never asks, not even before it pays. Pictures of windows go along. A page or a mail can trick an agent, and nothing stops that then.")
			if sure {
				Hair()
				Row(title: "Let agents do anything here, without a question?", text: "Sending, deleting and paying too, and what they type in a terminal. Password managers, Keychain, System Settings, private windows and the apps you said no to stay out of it. What was on your screen is kept of every other app. “Stop” ends what goes on at any time.") {
					Button("Cancel") { sure = false }.buttonStyle(WindowButton())
					Button("Until I end it") { full(true) }.buttonStyle(WindowButton())
					Button("For an hour") { full(false) }.buttonStyle(WindowButton(main: true))
				}
			} else if now.way == .full {
				Hair()
				Row(title: now.ends.map { "Agents do anything here until \($0)" } ?? "Agents do anything here until you end it", text: "They ask you nothing.") {
					if now.until != nil { Button("Until I end it") { full(true) }.buttonStyle(WindowButton()) }
					Button("End it now") { model.core.does(Does(.asks, text: "ask")) }.buttonStyle(WindowButton(main: true))
				}
			}
		}
	}

	private func full(_ forGood: Bool) {
		sure = false
		model.core.does(Does(.asks, text: "full", yes: forGood))
	}

	private func way(_ w: Asks.Way, _ title: String, _ text: String) -> some View {
		Button {
			sure = w == .full && now.way != .full
			if w != .full { model.core.does(Does(.asks, text: w.rawValue)) }
		} label: {
			HStack(alignment: .top, spacing: 11) {
				Circle().strokeBorder(now.way == w ? (w == .full ? Look.wrong : Look.mint) : Look.edge, lineWidth: now.way == w ? 5.5 : 1.5).frame(width: 18, height: 18).padding(.top, 1)
				VStack(alignment: .leading, spacing: 2) {
					Text(title).fontWeight(.medium)
					Text(text).font(.small12).foregroundStyle(Look.dim).multilineTextAlignment(.leading).fixedSize(horizontal: false, vertical: true)
				}
				Spacer(minLength: 0)
			}
			.padding(.horizontal, 13).padding(.vertical, 10)
			.contentShape(Rectangle())
		}
		.buttonStyle(.plain)
		.accessibilityAddTraits(now.way == w ? .isSelected : [])
	}
}

/// Kept is how much of the screen is kept, so that they can speak of what they saw before.
struct Kept: View {
	let model: Model
	let hour: Hour

	var body: some View {
		Rows(title: "What was on your screen", small: "kept on this Mac, and locked") {
			Row(icon: "clock.arrow.circlepath", title: hour.minutes == 0 ? "Nothing is kept" : "It remembers \(Hour.says(hour.minutes).lowercased())", text: "So you can ask “what was that error a minute ago?” Only while it is not muted, of apps that agents may see, and never of a private window. It is locked, and gone once Openarity ends.") {
				Picks(says: "Change") {
					ForEach([60, 10, 0], id: \.self) { m in
						Toggle(Hour.says(m), isOn: Binding(get: { hour.minutes == m }, set: { _ in model.core.does(Does(.keeps, text: "\(m)")) }))
					}
					Divider()
					Button("Forget it now") { model.core.does(Does(.forgets)) }
				}
				.accessibilityLabel("Change how much of your screen it remembers")
			}
			if hour.minutes > 0 {
				Hair().padding(.leading, 54)
				Row(icon: "film.stack", title: "Recent moments", text: "Your agent is also told what came and went in the app it works in, such as an error that was there for two seconds, and can see pictures of that app from while it works for you. These words and pictures leave this Mac. It looks up to 5 times a second for that, so it may cost some battery.") {
					Switch(on: hour.moments, label: "Recent moments") { model.core.does(Does(.moments, yes: $0)) }
				}
			}
		}
	}
}

/// ByItself is what this Mac watches for them, and what begins on it at a time. An agent sets it as they ask it to.
struct ByItself: View {
	let model: Model
	private var now: Shows { model.core.shows }

	var body: some View {
		if let alone = now.alone {
			Group {
				list("Watching on this Mac", alone.watches, .watches, icon: "eye", none: "Nothing yet. Say “tell me when the export is done”, or “each time an invoice lands in Downloads”.")
				list("At a time", alone.times, .begins, icon: "clock", none: "Nothing yet. Say “each Friday at five, send me the week’s numbers”.")
			}
			.opacity(now.may && now.allowed ? 1 : 0.55)
			Rows(title: "After you quit") {
				Row(icon: "moon", title: "Keep watching after I quit", text: "The window and the microphone go. Openarity opens again, muted, when something happens. It doesn’t start by itself after you restart your Mac.") {
					Switch(on: alone.after, label: "Keep watching after I quit") { model.core.does(Does(.after, yes: $0)) }
				}
			}
			Text(now.may && now.allowed ? "Looking changes nothing on your Mac. Passwords, private windows and apps you refused are never looked at. Ask your agent to change or delete one." : "Agents may not use this Mac, so nothing is looked at and nothing begins.")
				.font(.small12).foregroundStyle(Look.dim).fixedSize(horizontal: false, vertical: true).padding(.horizontal, 4)
		} else {
			Text(now.linked == nil ? "Link this Mac with your team first." : "Your team’s server has not told yet.").foregroundStyle(Look.dim)
		}
	}

	private func list(_ title: String, _ all: [Setting], _ deed: Does.Deed, icon: String, none: String) -> some View {
		Rows(title: title) {
			if all.isEmpty { Text(none).foregroundStyle(Look.dim).fixedSize(horizontal: false, vertical: true).padding(13).frame(maxWidth: .infinity, alignment: .leading) }
			ForEach(all) { one in
				if one.id != all.first?.id { Hair().padding(.leading, 54) }
				Row(icon: icon, title: one.name, text: one.text) {
					Switch(on: one.on, label: one.name) { model.core.does(Does(deed, yes: $0, by: one.id)) }
				}
			}
		}
	}
}

/// Homes are the places that open by themselves, by what they said as each was opened.
struct Homes: View {
	let model: Model

	var body: some View {
		Rows(title: "Where your things are", small: "as you called them. It fills by itself") {
			ForEach(model.core.shows.homes) { home in
				if home.id != model.core.shows.homes.first?.id { Hair().padding(.leading, 54) }
				let said = home.said.last ?? home.is
				Row(icon: "bookmark", title: "“\(said)”", text: home.is) {
					Picks(says: "Change") {
						Button("Choose an app…") { chooses(home) }
						Button("Forget it") { model.core.does(Does(.home, by: home.id)) }
					}
					.accessibilityLabel("Change what opens for “\(said)”")
				}
			}
		}
	}

	private func chooses(_ home: Home) {
		let open = NSOpenPanel()
		open.directoryURL = URL(filePath: "/Applications")
		open.allowedContentTypes = [.application]
		open.prompt = "Choose"
		open.message = "What opens as you say “\(home.said.last ?? home.is)”?"
		guard open.runModal() == .OK, let url = open.url else { return }
		model.core.does(Does(.home, text: Apps.name(of: url), by: home.id))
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
struct Rows<Content: View>: View {
	var title = ""
	var small = ""
	@ViewBuilder let content: Content

	var body: some View {
		VStack(alignment: .leading, spacing: 6) {
			if !title.isEmpty {
				HStack { Text(title).font(.system(size: 12, weight: .semibold)).accessibilityAddTraits(.isHeader); Spacer(); Text(small).font(.small12).foregroundStyle(Look.dim) }.padding(.horizontal, 4)
			}
			VStack(spacing: 0) { content }
				.background(Look.cell)
				.clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
				.overlay(RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(Look.line))
		}
	}
}

struct Row<Control: View>: View {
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
				if !text.isEmpty { Text(text).font(.small12).foregroundStyle(Look.dim).fixedSize(horizontal: false, vertical: true) }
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
struct Switch: View {
	let on: Bool
	let label: String
	let wants: (Bool) -> Void

	var body: some View {
		Toggle(label, isOn: Binding(get: { on }, set: { wants($0) })).labelsHidden().toggleStyle(.switch).tint(Look.mint)
	}
}
