import AppKit
import SwiftUI

/// Ring shows which button a question is about, around it and over its app. It lets every
/// click through.
@MainActor
public final class Ring {
	private let panel: NSPanel
	private let model: Model
	private var box: Box?

	public init(model: Model) {
		self.model = model
		panel = NSPanel(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
		panel.level = NSWindow.Level(rawValue: NSWindow.Level.popUpMenu.rawValue - 1) // beneath the bubble
		panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .stationary, .ignoresCycle]
		panel.isOpaque = false
		panel.backgroundColor = .clear
		panel.hasShadow = false
		panel.ignoresMouseEvents = true
		panel.hidesOnDeactivate = false
		panel.isReleasedWhenClosed = false
		panel.animationBehavior = .none
		panel.contentView = NSHostingView(rootView: Round())
		follow()
	}

	private func follow() {
		withObservationTracking { draw(model.core.shows.ask?.ring) } onChange: { [weak self] in
			Task { @MainActor in self?.follow() }
		}
	}

	private func draw(_ now: Box?) {
		guard now != box else { return }
		box = now
		guard let now, let screen = NSScreen.screens.first else { return panel.orderOut(nil) }
		panel.setFrame(Self.frame(now, high: screen.frame.height), display: true)
		panel.orderFrontRegardless()
	}

	/// A place that is told from the top left, as macOS has it: from the bottom left.
	static func frame(_ b: Box, high: CGFloat) -> CGRect {
		CGRect(x: b.x, y: high - b.y - b.h, width: b.w, height: b.h).insetBy(dx: -6, dy: -6)
	}
}

private struct Round: View {
	var body: some View {
		RoundedRectangle(cornerRadius: 10, style: .continuous).strokeBorder(Look.glow, lineWidth: 2.5)
			.background(RoundedRectangle(cornerRadius: 10, style: .continuous).inset(by: 2.5).stroke(.black.opacity(0.35), lineWidth: 1))
			.accessibilityHidden(true)
	}
}
