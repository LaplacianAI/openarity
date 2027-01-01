import AppKit
import SwiftUI

/// Bubble is the window that the bubble is in. It stays on top of every app and on every
/// desktop, goes where they drag it, and grows away from the edges of the screen. It takes
/// the keyboard only while they type to it, and never makes this the app in front.
@MainActor
public final class Bubble {
	let panel = Panel()
	private let model: Model
	/// The corner that stays where it is as the bubble grows, and which one that is.
	private var home = CGPoint.zero
	private var right = true, upper = true
	private var fits = false
	private var hidden = false
	private var watching: [NSObjectProtocol] = []

	private static let place = "BubblePlace"

	public init(model: Model) {
		self.model = model
		let view = Hosted(rootView: Placed(model: model) { [weak self] in self?.fit($0) })
		view.sizingOptions = []
		panel.contentView = view
		restore()
		let center = NotificationCenter.default
		watching = [
			center.addObserver(forName: NSWindow.didMoveNotification, object: panel, queue: .main) { [weak self] _ in MainActor.assumeIsolated { self?.moved() } },
			// A screen that is gone takes the bubble with it, so it goes to one that is left.
			center.addObserver(forName: NSApplication.didChangeScreenParametersNotification, object: nil, queue: .main) { [weak self] _ in MainActor.assumeIsolated { self?.back() } },
			center.addObserver(forName: NSWindow.didBecomeKeyNotification, object: panel, queue: .main) { [weak self] _ in MainActor.assumeIsolated { self?.model.hasKeyboard = true } },
			center.addObserver(forName: NSWindow.didResignKeyNotification, object: panel, queue: .main) { [weak self] _ in MainActor.assumeIsolated { self?.model.hasKeyboard = false } },
		]
		follow()
	}

	public func show(_ yes: Bool = true) {
		hidden = !yes
		if yes { panel.orderFrontRegardless() } else { panel.orderOut(nil) }
	}

	/// Whether they type decides who has the keyboard.
	private func follow() {
		withObservationTracking { _ = (model.typing, model.wanted) } onChange: { [weak self] in
			Task { @MainActor in
				self?.keyboard()
				self?.follow()
			}
		}
	}

	private func keyboard() {
		panel.types = model.typing && !hidden
		if hidden { return }
		if model.typing {
			panel.makeKeyAndOrderFront(nil)
		} else if panel.isKeyWindow {
			panel.orderOut(nil) // which gives the keyboard back to the app they are in
			panel.orderFrontRegardless()
		}
	}

	private var area: CGRect {
		let screen = NSScreen.screens.first { $0.frame.insetBy(dx: -1, dy: -1).contains(home) } ?? NSScreen.main ?? NSScreen.screens.first
		return screen?.visibleFrame ?? .zero
	}

	/// The size of what is in it. A bubble that grows keeps its corner.
	func fit(_ size: CGSize) {
		guard size.width > 0, size.height > 0 else { return }
		var frame = CGRect(x: right ? home.x - size.width : home.x, y: upper ? home.y - size.height : home.y, width: size.width, height: size.height)
		let room = area
		frame.origin.x = min(max(frame.minX, room.minX), max(room.minX, room.maxX - frame.width))
		frame.origin.y = min(max(frame.minY, room.minY), max(room.minY, room.maxY - frame.height))
		fits = true
		panel.setFrame(frame, display: true)
		fits = false
		panel.invalidateShadow()
	}

	/// They dragged it. The corner nearest to one of the screen stays from here on.
	private func moved() {
		guard !fits else { return }
		let f = panel.frame
		let on = NSScreen.screens.first { $0.frame.contains(CGPoint(x: f.midX, y: f.midY)) }?.visibleFrame ?? area
		right = f.midX > on.midX
		upper = f.midY > on.midY
		home = CGPoint(x: right ? f.maxX : f.minX, y: upper ? f.maxY : f.minY)
		UserDefaults.standard.set([home.x, home.y, right ? 1 : 0, upper ? 1 : 0], forKey: Self.place)
	}

	private func restore() {
		if let at = UserDefaults.standard.array(forKey: Self.place) as? [Double], at.count == 4 {
			home = CGPoint(x: at[0], y: at[1])
			right = at[2] == 1
			upper = at[3] == 1
		}
		back()
	}

	/// Back on a screen, at its upper right, where it is on none.
	private func back() {
		let inside = home.applying(.init(translationX: right ? -20 : 20, y: upper ? -20 : 20))
		if !NSScreen.screens.contains(where: { $0.frame.contains(inside) }), let v = NSScreen.main?.visibleFrame ?? NSScreen.screens.first?.visibleFrame {
			home = CGPoint(x: v.maxX - 20, y: v.maxY - 8)
			right = true
			upper = true
		}
		fit(panel.frame.size)
	}
}

/// Panel is a window that floats, and is no app's front window. They drag it by whatever is
/// in it: a button is pressed only where the pointer stayed.
final class Panel: NSPanel {
	var types = false
	private var held: CGPoint? // where in it the button of the mouse went down
	private var drags = false

	init() {
		super.init(contentRect: NSRect(x: 0, y: 0, width: 10, height: 10), styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
		level = .popUpMenu // above every app, and what is over a full screen one
		collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
		isOpaque = false
		backgroundColor = .clear
		hasShadow = true
		hidesOnDeactivate = false
		isReleasedWhenClosed = false
		animationBehavior = .none
		title = "Openarity"
	}

	override var canBecomeKey: Bool { types }
	override var canBecomeMain: Bool { false }

	/// How far the pointer may go in a click.
	static let leeway: CGFloat = 4

	override func sendEvent(_ e: NSEvent) {
		let at = e.locationInWindow
		switch e.type {
		case .leftMouseDown:
			drags = false
			held = holds(at) ? at : nil
		case .leftMouseDragged:
			guard let held else { break }
			if !drags {
				guard hypot(at.x - held.x, at.y - held.y) > Self.leeway else { break }
				drags = true
				letsGo(e)
			}
			let to = convertPoint(toScreen: at)
			return setFrameOrigin(CGPoint(x: to.x - held.x, y: to.y - held.y))
		case .leftMouseUp: held = nil
		default: break
		}
		super.sendEvent(e)
	}

	/// Whether it can be dragged by what is at a place. A text they write or may select from
	/// has a view of its own, and a drag there is for that.
	func holds(_ at: CGPoint) -> Bool { contentView?.hitTest(at) === contentView }

	/// What is beneath the pointer is told that it went away, and so is not pressed.
	private func letsGo(_ e: NSEvent) {
		let away = CGPoint(x: -10000, y: -10000)
		if let up = NSEvent.mouseEvent(with: .leftMouseUp, location: away, modifierFlags: [], timestamp: e.timestamp, windowNumber: e.windowNumber, context: nil, eventNumber: e.eventNumber, clickCount: 0, pressure: 0) { super.sendEvent(up) }
	}
}

/// Hosted takes the first click as well: nobody brings a bubble to the front first.
final class Hosted<Content: View>: NSHostingView<Content> {
	override func acceptsFirstMouse(for _: NSEvent?) -> Bool { true }
}

/// Placed tells how large the bubble is.
private struct Placed: View {
	let model: Model
	let size: (CGSize) -> Void

	var body: some View {
		BubbleView(model: model)
			.fixedSize()
			.onGeometryChange(for: CGSize.self) { $0.size } action: { size($0) }
			.frame(maxWidth: .infinity, maxHeight: .infinity)
	}
}
