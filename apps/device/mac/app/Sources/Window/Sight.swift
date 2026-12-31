import AppKit
import SwiftUI

/// Spot shows where something is done with their mouse, as it is done, and lets every click
/// through.
@MainActor
public final class Spot {
	private let panel = Ring.panel()
	private let model: Model
	private var aim: Aim?

	public init(model: Model) {
		self.model = model
		follow()
	}

	private func follow() {
		withObservationTracking { draw(model.core.shows.aim) } onChange: { [weak self] in
			Task { @MainActor in self?.follow() }
		}
	}

	private func draw(_ now: Aim?) {
		guard now != aim else { return }
		aim = now
		guard let now, let screen = NSScreen.screens.first else { return panel.orderOut(nil) }
		panel.contentView = NSHostingView(rootView: Aimed(aim: now).id(now.id))
		panel.setFrame(Ring.frame(Self.box(now), high: screen.frame.height), display: true)
		panel.orderFrontRegardless()
	}

	static let around: CGFloat = 26

	/// The part of the screen that all of it is in.
	static func box(_ a: Aim) -> Box {
		let x = a.toX ?? a.x, y = a.toY ?? a.y, r = Double(around)
		return Box(x: min(a.x, x) - r, y: min(a.y, y) - r, w: abs(a.x - x) + 2 * r, h: abs(a.y - y) + 2 * r)
	}
}

/// A ring around the place, and the way to where a drag ends.
public struct Aimed: View {
	let aim: Aim
	@State private var there = false
	@Environment(\.accessibilityReduceMotion) private var still

	public init(aim: Aim) { self.aim = aim }

	public var body: some View {
		let box = Spot.box(aim), at = CGPoint(x: aim.x - box.x, y: aim.y - box.y)
		ZStack {
			if let x = aim.toX, let y = aim.toY {
				let to = CGPoint(x: x - box.x, y: y - box.y)
				let way = Path { $0.move(to: at); $0.addLine(to: to) }
				way.stroke(.black.opacity(0.35), style: StrokeStyle(lineWidth: 5, lineCap: .round))
				way.stroke(Look.glow, style: StrokeStyle(lineWidth: 2.5, lineCap: .round))
				Circle().fill(Look.glow).overlay(Circle().stroke(.black.opacity(0.35), lineWidth: 1)).frame(width: 10, height: 10).position(to)
			}
			Circle().strokeBorder(Look.glow, lineWidth: 2.5).background(Circle().inset(by: 2.5).stroke(.black.opacity(0.35), lineWidth: 1))
				.frame(width: 36, height: 36).scaleEffect(there || still ? 1 : 1.3).position(at)
		}
		.frame(width: box.w, height: box.h)
		.padding(6) // as much as Ring.frame leaves around
		.opacity(there ? 1 : 0)
		.onAppear { withAnimation(Look.quick) { there = true } }
		.accessibilityHidden(true)
	}
}

/// They have the mouse, and whoever works goes on once they leave it alone.
struct Theirs: View {
	let model: Model
	let waits: Waits

	var body: some View {
		Card(model: model) {
			HStack(spacing: 9) {
				Text("You have the mouse").font(.name13)
				Spacer(minLength: 0)
				StopButton(model: model)
				EndButton(model: model)
			}
			Text("\(waits.who) goes on once you are in \(waits.app) and leave mouse and keys alone for 2 seconds.").foregroundStyle(Look.soft).fixedSize(horizontal: false, vertical: true)
		}
	}
}

struct StopButton: View {
	let model: Model

	var body: some View {
		Button { model.core.does(Does(.stop)) } label: { Label("Stop", systemImage: "square") }.buttonStyle(BubbleButton()).fixedSize().help("Stop everything (esc esc)")
	}
}

/// What a question is about, where this Mac knows it by a picture alone. It has a ring at each
/// place. One of a whole window is wider, and stands above the question.
struct Pictured: View {
	let image: NSImage
	var whole: Bool { image.size.width > image.size.height && image.size.width > 400 }

	init?(_ data: Data?) {
		guard let data, let image = NSImage(data: data) else { return nil }
		self.image = image
	}

	var body: some View {
		Image(nsImage: image).resizable().aspectRatio(contentMode: .fit).frame(width: whole ? 296 : 128)
			.clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
			.overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(Look.lift))
			.accessibilityLabel("A picture of where it is, with a ring at each place")
	}
}
