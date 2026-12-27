import AppKit
import Carbon.HIToolbox

/// Keys are the two things they can do from any app: ⌥ space opens the line they type in, and
/// esc twice stops everything. macOS tells of the first alone, and never what else is typed.
/// The second is looked for only while an agent is at work.
@MainActor
public final class Keys {
	private let model: Model
	private var hot: EventHotKeyRef?
	private var watching: Any?
	private var last = Date.distantPast

	private static var types: () -> Void = {}

	public init(model: Model) {
		self.model = model
		Self.types = { model.type() }
		var kind = EventTypeSpec(eventClass: OSType(kEventClassKeyboard), eventKind: UInt32(kEventHotKeyPressed))
		InstallEventHandler(GetApplicationEventTarget(), { _, _, _ in
			MainActor.assumeIsolated { Keys.types() }
			return noErr
		}, 1, &kind, nil, nil)
		RegisterEventHotKey(UInt32(kVK_Space), UInt32(optionKey), EventHotKeyID(signature: 0x4F41_5254, id: 1), GetApplicationEventTarget(), 0, &hot)
		follow()
	}

	private func follow() {
		withObservationTracking { watch(model.core.shows.busy) } onChange: { [weak self] in
			Task { @MainActor in self?.follow() }
		}
	}

	private func watch(_ busy: Bool) {
		if busy, watching == nil {
			watching = NSEvent.addGlobalMonitorForEvents(matching: .keyDown) { [weak self] e in
				guard e.keyCode == kVK_Escape, !e.isARepeat else { return }
				MainActor.assumeIsolated { self?.escaped() }
			}
		} else if !busy, let old = watching {
			NSEvent.removeMonitor(old)
			watching = nil
		}
	}

	/// How close two of them have to be.
	static let twice: TimeInterval = 0.5

	private func escaped() {
		let now = Date.now
		if now.timeIntervalSince(last) < Self.twice {
			last = .distantPast
			model.core.does(Does(.stop))
		} else {
			last = now
		}
	}
}
