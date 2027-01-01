import SwiftUI

/// The round button that mutes it, and has it hear them. It is bright while it does.
struct MicButton: View {
	let model: Model

	private var on: Bool { model.core.shows.voice?.on == true }

	var body: some View {
		Button { model.mutes() } label: { Image(systemName: on ? "mic" : "mic.slash") }
			.buttonStyle(RoundButton(on: on))
			.accessibilityLabel(on ? "Mute" : "Unmute")
			.help((on ? "Mute" : "Unmute") + (model.core.shows.allowed ? " (tap right ⌥)" : ""))
			.onChange(of: on) { tell(on ? "It hears you" : "Muted") }
	}
}

/// What stands at the end of a card: the microphone, or where nothing hears them the way to
/// type.
struct EndButton: View {
	let model: Model

	var body: some View {
		if model.core.shows.voice == nil { TypeButton(model: model) } else { MicButton(model: model) }
	}
}

/// What they say, as far as it was heard. The newest words stay in sight.
struct Hearing: View {
	let words: String

	var body: some View {
		HStack(spacing: 10) {
			Wave()
			Text(words.isEmpty ? "…" : words).lineLimit(1).truncationMode(.head)
		}
		.accessibilityElement(children: .combine)
	}
}

/// Wave moves for as long as they are heard to talk.
struct Wave: View {
	var color = Look.glow
	@Environment(\.accessibilityReduceMotion) private var still

	private static let high: [CGFloat] = [6, 13, 8, 16, 11, 6]

	var body: some View {
		TimelineView(.animation(minimumInterval: 1 / 30, paused: still)) { now in
			HStack(spacing: 2) {
				ForEach(Self.high.indices, id: \.self) { i in
					let moves = still ? 1 : 0.7 + 0.3 * sin(now.date.timeIntervalSinceReferenceDate * 9 + Double(i) * 1.7)
					Capsule().fill(color).frame(width: 2.5, height: Self.high[i] * moves)
				}
			}
		}
		.frame(width: 25, height: 16)
		.accessibilityHidden(true)
	}
}

/// The bubble while nothing goes on, where something hears them: whether it does, and what
/// they say just now. A click on the words opens the line they type in.
struct Quiet: View {
	let model: Model
	let voice: Voice

	var body: some View {
		if model.typing {
			Card(model: model, alone: true) { EmptyView() }
		} else {
			HStack(spacing: 10) {
				Button { model.type() } label: {
					Group {
						if voice.talks {
							Hearing(words: voice.words).frame(maxWidth: 230, alignment: .leading)
						} else {
							HStack(spacing: 10) {
								Text(voice.on ? "It hears you" : "Muted")
								// macOS tells of that key only once it lets this app use others (Keys).
								if !voice.on, model.core.shows.allowed { Text("tap right ⌥").font(.small12).foregroundStyle(Look.faint) }
							}
						}
					}
					.frame(minHeight: 30)
					.contentShape(Rectangle())
				}
				.buttonStyle(.plain)
				.help("Type (⌥ space)")
				.accessibilityLabel("Type to your team's agents")
				MicButton(model: model)
			}
			.padding(EdgeInsets(top: 6, leading: 14, bottom: 6, trailing: 6))
			.foregroundStyle(Look.bright)
			.background(RoundedRectangle(cornerRadius: 21, style: .circular).fill(Look.bubble))
			.overlay(RoundedRectangle(cornerRadius: 21, style: .circular).strokeBorder(model.bubbleEdge, lineWidth: model.core.shows.asks.way == .full ? 2 : 1))
		}
	}
}
