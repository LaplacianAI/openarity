import AppKit
import SwiftUI
import Window

/// The app: a bubble, a sign in the menu bar, and two windows for what is done now and then.
@MainActor
final class Delegate: NSObject, NSApplicationDelegate, NSWindowDelegate, NSMenuItemValidation {
	private let core = Core(program: Delegate.beneath)
	private lazy var model = Model(core: core)
	private var parts: [Any] = []
	private var windows: [String: NSWindow] = [:]
	private var quitting: Quitting?

	/// The program beneath lies in the app, or beside this one where it was only built.
	private static var beneath: URL {
		let helper = Bundle.main.bundleURL.appending(path: "Contents/Helpers/openarity")
		return FileManager.default.isExecutableFile(atPath: helper.path) ? helper : Bundle.main.executableURL!.deletingLastPathComponent().appending(path: "openarity-core")
	}

	func applicationDidFinishLaunching(_: Notification) {
		NSApp.mainMenu = Self.edit()
		model.opensStart = { [weak self] in self?.start() }
		model.opensSettings = { [weak self] in self?.settings() }
		let bubble = Bubble(model: model)
		let menu = Menu(model: model, ends: { NSApp.terminate(nil) }, quit: { [weak self] in self?.quits() })
		parts = [bubble, Ring(model: model), Spot(model: model), menu, Keys(model: model), Leaving(model: model)]
		core.start()
		bubble.show()
		quitting = Quitting(model: model, shows: { [weak self] yes in
			if !yes { self?.windows.values.forEach { $0.close() } }
			bubble.show(yes)
			menu.show(yes)
		}, ends: { NSApp.terminate(nil) })
		Task { // the first time, what is to be done once is shown
			while !core.begun, !core.broken { try? await Task.sleep(for: .milliseconds(50)) }
			guard core.begun else { return }
			if core.shows.linked == nil { start() }
		}
	}

	/// They quit it. macOS ends it by itself as they log out, which nothing outlasts.
	@objc func quits() { quitting?.quit() }

	func validateMenuItem(_ item: NSMenuItem) -> Bool {
		if item.action == #selector(quits) { item.title = Menu.quits(core.shows) }
		return true
	}

	func applicationShouldHandleReopen(_: NSApplication, hasVisibleWindows _: Bool) -> Bool {
		if quitting?.back() == true { return false }
		core.shows.linked == nil || !core.shows.allowed ? start() : settings()
		return false
	}

	func applicationWillTerminate(_: Notification) { core.stop() }

	private func start() { open("start", "Openarity", Start(model: model) { [weak self] in self?.windows["start"]?.close() }) }
	private func settings() { open("settings", "Settings", Settings(model: model), size: CGSize(width: 690, height: 560)) }

	/// size is that of a window whose content may have any. Another is as large as what is in it.
	private func open(_ name: String, _ title: String, _ view: some View, size: CGSize? = nil) {
		if windows[name] == nil {
			let host = NSHostingController(rootView: view), w = NSWindow(contentViewController: host)
			w.title = title
			w.styleMask = size == nil ? [.titled, .closable, .miniaturizable] : [.titled, .closable, .miniaturizable, .resizable]
			w.titlebarAppearsTransparent = true
			w.backgroundColor = NSColor(name: nil) { $0.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? NSColor(srgbRed: 0.114, green: 0.137, blue: 0.141, alpha: 1) : NSColor(srgbRed: 0.953, green: 0.953, blue: 0.945, alpha: 1) }
			w.isReleasedWhenClosed = false
			w.delegate = self
			if let size {
				host.sizingOptions = .minSize
				w.setContentSize(size)
			} else {
				w.setContentSize(host.sizeThatFits(in: CGSize(width: 1000, height: 1000)))
			}
			w.center()
			windows[name] = w
		}
		NSApp.activate()
		windows[name]?.makeKeyAndOrderFront(nil)
		windows[name]?.orderFrontRegardless() // macOS may say no to the first, and then it would open behind another app
	}

	func windowWillClose(_ note: Notification) {
		if windows["settings"] === note.object as? NSWindow, core.shows.models?.try != nil { core.does(Does(.try)) } // the microphone is off then
		windows = windows.filter { $0.value !== note.object as? NSWindow }
	}

	/// Without a menu, ⌘V does nothing in an app like this one.
	private static func edit() -> NSMenu {
		let bar = NSMenu(), app = NSMenuItem(), edit = NSMenuItem()
		app.submenu = NSMenu()
		app.submenu?.addItem(withTitle: "Quit Openarity", action: #selector(quits), keyEquivalent: "q")
		edit.submenu = NSMenu(title: "Edit")
		for (title, action, key) in [("Undo", "undo:", "z"), ("Cut", "cut:", "x"), ("Copy", "copy:", "c"), ("Paste", "paste:", "v"), ("Select All", "selectAll:", "a")] {
			edit.submenu?.addItem(withTitle: title, action: Selector((action)), keyEquivalent: key)
		}
		edit.submenu?.addItem(withTitle: "Close", action: #selector(NSWindow.performClose(_:)), keyEquivalent: "w")
		bar.items = [app, edit]
		return bar
	}
}

signal(SIGPIPE, SIG_IGN) // the program beneath may end as it is told something
let delegate = Delegate()
NSApplication.shared.delegate = delegate
NSApplication.shared.setActivationPolicy(.accessory)
NSApplication.shared.run()
