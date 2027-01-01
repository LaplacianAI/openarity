import AppKit
import SwiftUI

/// Menu is what is in the menu bar: how things stand, stop, and the switch that takes the
/// whole Mac back.
@MainActor
public final class Menu: NSObject, NSMenuDelegate {
	private let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.squareLength)
	private let model: Model
	private let quit: () -> Void
	private let ends: () -> Void

	/// ends is to quit, and to have nothing go on either.
	public init(model: Model, ends: @escaping () -> Void, quit: @escaping () -> Void) {
		self.model = model
		self.quit = quit
		self.ends = ends
		super.init()
		show() // macOS keeps whether it was
		item.button?.image = Mark.image(18)
		item.button?.setAccessibilityLabel("Openarity")
		let menu = NSMenu()
		menu.delegate = self
		menu.autoenablesItems = false
		item.menu = menu
	}

	public func show(_ yes: Bool = true) { item.isVisible = yes }

	public func menuNeedsUpdate(_ menu: NSMenu) {
		menu.removeAllItems()
		for item in items() { menu.addItem(item) }
	}

	func items() -> [NSMenuItem] {
		let now = model.core.shows
		let state = view(MenuState(now: now, broken: model.core.broken))
		let may = view(MenuSwitch(on: now.may && now.allowed) { [weak self] in
			self?.model.core.does(now.allowed ? Does(.may, yes: $0) : Does(.allow))
		})
		var out = [state, .separator()]
		if let voice = now.voice {
			let mute = entry(voice.on ? "Mute" : "Unmute", voice.on ? "mic.slash" : "mic", #selector(mutes), enabled: now.linked != nil && !voice.comes)
			if now.allowed { mute.badge = NSMenuItemBadge(string: "right ⌥") }
			out.append(mute)
		}
		out.append(entry("Stop everything", "square", #selector(stops), "\u{1B}", [], enabled: now.busy))
		out.append(may)
		out.append(asks(now.asks))
		out.append(.separator())
		out.append(entry(now.voice == nil ? "Type to them" : "Type instead", "keyboard", #selector(types), " ", .option, enabled: now.linked != nil))
		if now.linked == nil { out.append(entry("Link this Mac…", "link", #selector(starts))) } else { out.append(entry("The chat on the dashboard", "arrow.up.forward.square", #selector(dashboard))) }
		if let hour = now.hour, hour.minutes > 0 { out.append(entry("Forget \(Hour.says(hour.minutes).lowercased()) of my screen", "clock.badge.xmark", #selector(forgets))) }
		out.append(entry("Settings…", "gearshape", #selector(settings), ",", .command))
		let stays = now.alone?.stays == true
		out.append(entry(Self.quits(now), stays ? "eye" : "xmark", #selector(quits), "q", .command))
		if stays { out.append(entry("Quit and stop watching", "xmark", #selector(stopsAll))) }
		return out
	}

	/// What ⌘Q does, in every menu that has it.
	public static func quits(_ now: Shows) -> String { now.alone?.stays == true ? "Quit, keep watching" : "Quit Openarity" }

	private func entry(_ title: String, _ icon: String, _ does: Selector, _ key: String = "", _ held: NSEvent.ModifierFlags = [], enabled: Bool = true) -> NSMenuItem {
		let e = NSMenuItem(title: title, action: does, keyEquivalent: key)
		e.keyEquivalentModifierMask = held
		e.image = NSImage(systemSymbolName: icon, accessibilityDescription: nil)
		e.target = self
		e.isEnabled = enabled
		return e
	}

	/// How much they are asked. Full access is switched on in the settings alone, where it says what
	/// that means, and off here.
	private func asks(_ now: Asks) -> NSMenuItem {
		let all = NSMenuItem(title: now.way == .full ? "Full access" + (now.ends.map { " until \($0)" } ?? "") : now.way == .auto ? "Auto" : "Ask first", action: nil, keyEquivalent: "")
		all.image = NSImage(systemSymbolName: now.way == .full ? "exclamationmark.shield" : "hand.raised", accessibilityDescription: nil)
		let sub = NSMenu()
		sub.autoenablesItems = false
		for (title, does, on) in [("Ask first", #selector(asksFirst), now.way == .ask), ("Auto", #selector(asksAuto), now.way == .auto), ("Full access…", #selector(full), now.way == .full)] {
			let e = NSMenuItem(title: title, action: does, keyEquivalent: "")
			e.target = self
			e.state = on ? .on : .off
			sub.addItem(e)
		}
		all.submenu = sub
		return all
	}

	private func view(_ v: some View) -> NSMenuItem {
		let e = NSMenuItem()
		let host = NSHostingView(rootView: v.frame(width: 290, alignment: .leading))
		host.frame.size = host.fittingSize
		e.view = host
		return e
	}

	@objc private func stops() { model.core.does(Does(.stop)) }
	@objc private func types() { model.type() }
	@objc private func mutes() { model.mutes() }
	@objc private func starts() { model.opensStart() }
	@objc private func settings() { model.opensSettings() }
	@objc private func full() {
		model.page = .apps
		model.opensSettings()
	}
	@objc private func quits() { quit() }
	@objc private func stopsAll() { ends() }
	@objc private func asksFirst() { model.core.does(Does(.asks, text: "ask")) }
	@objc private func asksAuto() { model.core.does(Does(.asks, text: "auto")) }
	@objc private func forgets() { model.core.does(Does(.forgets)) }
	@objc private func dashboard() {
		if let server = model.core.shows.linked?.server, let url = URL(string: server + "/ui") { NSWorkspace.shared.open(url) }
	}
}

/// How things stand, in two lines.
struct MenuState: View {
	let now: Shows
	let broken: Bool

	var body: some View {
		VStack(alignment: .leading, spacing: 1) {
			Text(title).font(.system(size: 13, weight: .semibold))
			if !small.isEmpty { Text(small).font(.small12).foregroundStyle(.secondary).lineLimit(2).fixedSize(horizontal: false, vertical: true) }
			if let coming = now.coming { Text(coming.says).font(.small12).foregroundStyle(.secondary).fixedSize(horizontal: false, vertical: true).padding(.top, 3) }
		}
		.padding(.horizontal, 14)
		.padding(.vertical, 5)
	}

	var title: String {
		if broken { return "Openarity stopped" }
		if now.linked == nil { return "Not linked yet" }
		if now.lost { return "Your team can’t be reached" }
		if now.busy { return "An agent is at work" }
		if now.voice?.on == true { return "It hears you" }
		return now.may && now.allowed ? "Ready" : "Agents can’t use this Mac"
	}

	private var small: String {
		guard let linked = now.linked else { return "" }
		return linked.person.map { "\(linked.team), as \($0)" } ?? linked.team
	}
}

struct MenuSwitch: View {
	let on: Bool
	let wants: (Bool) -> Void

	var body: some View {
		HStack(spacing: 7) {
			Image(systemName: "hand.point.up.left").frame(width: 16).accessibilityHidden(true)
			Text("Agents may use this Mac")
			Spacer()
			Toggle("Agents may use this Mac", isOn: Binding(get: { on }, set: { wants($0) })).labelsHidden().toggleStyle(.switch).controlSize(.mini).tint(Look.mint)
		}
		.font(.body13)
		.padding(.horizontal, 14)
		.frame(height: 24)
	}
}
