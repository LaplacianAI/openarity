import AppKit
import SwiftUI

/// Look is the colours, the type and the buttons, as they were drawn and agreed on
/// (design, page 39). The mark's green is the only accent.
enum Look {
	static func of(_ light: UInt32, _ dark: UInt32) -> Color {
		func color(_ rgba: UInt32) -> NSColor {
			let part = { (shift: UInt32) in CGFloat(rgba >> shift & 255) / 255 }
			return NSColor(srgbRed: part(24), green: part(16), blue: part(8), alpha: part(0))
		}
		return Color(nsColor: NSColor(name: nil) { $0.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? color(dark) : color(light) })
	}

	// The bubble is dark on every desktop, so that it stands out from what is beneath it.
	static let bubble = of(0x1C2526FF, 0x263032FF)
	static let bubbleEdge = of(0x00000040, 0xFFFFFF1F)
	static let bright = of(0xEEF4F2FF, 0xEEF4F2FF)
	static let soft = of(0xC9D5D2FF, 0xC9D5D2FF)
	static let faint = of(0xA9B8B4FF, 0xA9B8B4FF)
	static let glow = of(0x5FD3BCFF, 0x5FD3BCFF)
	static let onGlow = of(0x06211CFF, 0x06211CFF)
	static let lift = of(0xFFFFFF1C, 0xFFFFFF1C)

	static let window = of(0xF3F3F1FF, 0x1D2324FF)
	static let side = of(0xE9EAE7FF, 0x181E1FFF)
	static let cell = of(0xFFFFFFFF, 0x293133FF)
	static let ink = of(0x152423FF, 0xEAF0EEFF)
	static let dim = of(0x566663FF, 0xA0ADAAFF)
	static let line = of(0x00000014, 0xFFFFFF14)
	static let edge = of(0x00000026, 0xFFFFFF24)
	static let mint = of(0x0B6A5CFF, 0x5FD3BCFF)
	static let onMint = of(0xFFFFFFFF, 0x06211CFF)
	static let wash = of(0x0B6A5C14, 0x5FD3BC1F)
	static let button = of(0xFFFFFFFF, 0x3A4446FF)
	static let wrong = of(0xA83229FF, 0xF0958CFF)
	static let late = of(0x8A5A00FF, 0xE5B567FF)

	/// Starts fast, so that it answers at once.
	static let quick = Animation.timingCurve(0.23, 1, 0.32, 1, duration: 0.18)
}

extension Font {
	static let body13 = Font.system(size: 13)
	static let small12 = Font.system(size: 12)
	static let name13 = Font.system(size: 13, weight: .semibold)
	static let title15 = Font.system(size: 15, weight: .semibold)
}

/// A button in the bubble. The one that says yes is the bright one.
struct BubbleButton: ButtonStyle {
	var yes = false

	func makeBody(configuration: Configuration) -> some View {
		Lit { over in
			configuration.label
				.font(.system(size: 13, weight: .medium))
				.lineLimit(1)
				.padding(.horizontal, 13)
				.frame(minWidth: 40, minHeight: 30)
				.foregroundStyle(yes ? Look.onGlow : Look.bright)
				.background(RoundedRectangle(cornerRadius: 9, style: .continuous).fill(yes ? Look.glow : Look.lift))
				.brightness(over ? (yes ? 0.05 : 0.08) : 0)
				.pressed(configuration.isPressed)
		}
	}
}

/// The round one at the bubble's end.
struct RoundButton: ButtonStyle {
	var on = false

	func makeBody(configuration: Configuration) -> some View {
		Lit { over in
			configuration.label
				.font(.system(size: 13, weight: .medium))
				.frame(width: 30, height: 30)
				.foregroundStyle(on ? Look.onGlow : Look.bright)
				.background(Circle().fill(on ? Look.glow : Look.lift))
				.brightness(over ? 0.08 : 0)
				.contentShape(Circle())
				.pressed(configuration.isPressed)
		}
	}
}

/// A button in a window.
struct WindowButton: ButtonStyle {
	var main = false
	@Environment(\.isEnabled) private var enabled

	func makeBody(configuration: Configuration) -> some View {
		Lit { over in
			configuration.label
				.font(.system(size: 13.5, weight: .medium))
				.lineLimit(1)
				.padding(.horizontal, 15)
				.frame(minHeight: 32)
				.foregroundStyle(main ? Look.onMint : Look.ink)
				.background(RoundedRectangle(cornerRadius: 8, style: .continuous).fill(main ? Look.mint : Look.button))
				.overlay(RoundedRectangle(cornerRadius: 8, style: .continuous).strokeBorder(main ? .clear : Look.edge))
				.brightness(over && enabled ? (main ? 0.04 : -0.02) : 0)
				.opacity(enabled ? 1 : 0.45)
				.pressed(configuration.isPressed)
		}
	}
}

/// A thin line between things that belong together.
struct Hair: View {
	var body: some View { Rectangle().fill(Look.line).frame(height: 1).accessibilityHidden(true) }
}

/// What knows that the pointer is over it.
private struct Lit<Label: View>: View {
	@ViewBuilder let label: (Bool) -> Label
	@State private var over = false

	var body: some View { label(over).onHover { over = $0 } }
}

extension View {
	/// What an empty field is for. macOS draws its own too faint to be read easily.
	func hint(_ text: String, shows: Bool, color: Color) -> some View {
		overlay(alignment: .leading) {
			if shows { Text(text).foregroundStyle(color).lineLimit(1).allowsHitTesting(false).accessibilityHidden(true) }
		}
	}
}

private extension View {
	func pressed(_ is: Bool) -> some View {
		scaleEffect(`is` ? 0.97 : 1).animation(.easeOut(duration: 0.12), value: `is`)
	}
}

/// Mark is the sign of Openarity (assets/logo.svg): an O cut once into two, with a visor
/// and two nodes on the cut.
public enum Mark {
	/// The app's own icon: the mark on the bubble's dark.
	public static func icon(_ size: CGFloat) -> CGImage? {
		let c = CGContext(data: nil, width: Int(size), height: Int(size), bitsPerComponent: 8, bytesPerRow: 0, space: CGColorSpace(name: CGColorSpace.sRGB)!, bitmapInfo: CGImageAlphaInfo.premultipliedLast.rawValue)
		guard let c else { return nil }
		// macOS leaves a tenth free around an icon, for its shadow.
		let tile = CGRect(x: 0, y: 0, width: size, height: size).insetBy(dx: size * 0.098, dy: size * 0.098)
		c.addPath(CGPath(roundedRect: tile, cornerWidth: tile.width * 0.2237, cornerHeight: tile.width * 0.2237, transform: nil))
		c.setFillColor(CGColor(srgbRed: 0.11, green: 0.145, blue: 0.149, alpha: 1))
		c.fillPath()
		let mark = tile.width * 0.62
		c.translateBy(x: (size - mark) / 2, y: (size + mark) / 2)
		c.scaleBy(x: 1, y: -1) // it is told from the top left
		draw(in: c, size: mark, color: CGColor(srgbRed: 0.373, green: 0.827, blue: 0.737, alpha: 1))
		return c.makeImage()
	}

	static func image(_ size: CGFloat) -> NSImage {
		let image = NSImage(size: NSSize(width: size, height: size), flipped: true) { _ in
			guard let c = NSGraphicsContext.current?.cgContext else { return false }
			draw(in: c, size: size, color: .black)
			return true
		}
		image.isTemplate = true
		return image
	}

	static func draw(in c: CGContext, size: CGFloat, color: CGColor) {
		c.saveGState()
		c.scaleBy(x: size / 64, y: size / 64)
		c.beginTransparencyLayer(auxiliaryInfo: nil)
		c.setFillColor(color)
		c.addPath(CGPath(roundedRect: CGRect(x: 4, y: 4, width: 56, height: 56), cornerWidth: 17.4, cornerHeight: 17.4, transform: nil))
		c.fillPath()
		c.setBlendMode(.destinationOut)
		c.addPath(CGPath(roundedRect: CGRect(x: 16.85, y: 22.1, width: 30.3, height: 19.8), cornerWidth: 3.5, cornerHeight: 3.5, transform: nil))
		c.addEllipse(in: CGRect(x: 10.6, y: 10.6, width: 9.6, height: 9.6))
		c.addEllipse(in: CGRect(x: 43.8, y: 43.8, width: 9.6, height: 9.6))
		c.fillPath()
		c.setLineWidth(5)
		c.move(to: .zero)
		c.addLine(to: CGPoint(x: 64, y: 64))
		c.strokePath()
		c.endTransparencyLayer()
		c.restoreGState()
	}
}
