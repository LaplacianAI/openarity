import AppKit
import Carbon.HIToolbox

/// Keys are what they can do from any app: ⌥ space opens the line they type in, a tap on the
/// right ⌥ mutes it and has it hear them, and esc twice stops everything. macOS tells of the
/// first alone. Of the second it tells which ⌥ or ⇧ goes down, and never what is typed. For
/// the last the keys are looked at only while an agent is at work.
@MainActor
public final class Keys {
	private let model: Model
	private var hot: EventHotKeyRef?
	private var watching: [Any] = []
	private var held: [Any] = [], between: [Any] = []
	private var tap = Tap()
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
		follow()
	}

	/// ⌥ space is another app's once they quit this one.
	private func opens(_ yes: Bool) {
		if yes, hot == nil { // Another app may have the same. macOS says nothing of that, and tells both.
			RegisterEventHotKey(UInt32(kVK_Space), UInt32(optionKey), EventHotKeyID(signature: 0x4F41_5254, id: 1), GetApplicationEventTarget(), 0, &hot)
		} else if !yes, let key = hot {
			UnregisterEventHotKey(key)
			hot = nil
		}
	}

	private func follow() {
		withObservationTracking {
			watch(model.core.shows.busy)
			let now = model.core.shows // macOS tells of keys in other apps only once it lets this one use them
			listen(now.voice != nil && now.linked != nil && now.allowed && now.left == nil)
			opens(now.left == nil)
		} onChange: { [weak self] in
			Task { @MainActor in self?.follow() }
		}
	}

	private func watch(_ busy: Bool) {
		if busy, watching.isEmpty {
			let hears = { [weak self] (e: NSEvent) in
				guard e.keyCode == kVK_Escape, !e.isARepeat else { return }
				MainActor.assumeIsolated { self?.escaped() }
			}
			// Those in other apps, and those in the line they type in, which the first one closes.
			watching = [
				NSEvent.addGlobalMonitorForEvents(matching: .keyDown, handler: hears),
				NSEvent.addLocalMonitorForEvents(matching: .keyDown) { hears($0); return $0 },
			].compactMap(\.self)
		} else if !busy {
			watching.forEach(NSEvent.removeMonitor)
			watching = []
		}
	}

	/// Both in other apps and in this one.
	private func monitor(_ what: NSEvent.EventTypeMask, _ does: @escaping (NSEvent) -> Void) -> [Any] {
		[NSEvent.addGlobalMonitorForEvents(matching: what, handler: does), NSEvent.addLocalMonitorForEvents(matching: what) { does($0); return $0 }].compactMap(\.self)
	}

	private func listen(_ yes: Bool) {
		if yes, held.isEmpty {
			held = monitor(.flagsChanged) { [weak self] e in MainActor.assumeIsolated { self?.changed(e) } }
		} else if !yes {
			(held + between).forEach(NSEvent.removeMonitor)
			held = []
			between = []
		}
	}

	private func changed(_ e: NSEvent) {
		if tap.changed(key: Int(e.keyCode), held: e.modifierFlags, at: e.timestamp) { model.mutes() }
		if tap.down, between.isEmpty { // for that moment alone: a key that is typed with it makes it no tap
			between = monitor([.keyDown, .leftMouseDown]) { [weak self] _ in MainActor.assumeIsolated { self?.tap.other() } }
		} else if !tap.down {
			between.forEach(NSEvent.removeMonitor)
			between = []
		}
	}

	/// How close two of them have to be.
	static let twice: TimeInterval = 0.5

	/// Tap is the right ⌥ alone, down and up again soon after.
	struct Tap {
		static let within: TimeInterval = 0.4
		private var since: TimeInterval?
		private(set) var down = false

		/// Whether that was one: a key that shifts others went down or up, and these are held now.
		mutating func changed(key: Int, held: NSEvent.ModifierFlags, at: TimeInterval) -> Bool {
			let all = held.intersection([.command, .control, .shift, .option, .function])
			if key == kVK_RightOption, !down, all.contains(.option) {
				down = true
				since = at
				return false
			}
			defer {
				since = nil
				if key == kVK_RightOption { down = false }
			}
			guard key == kVK_RightOption, down, all.isEmpty, let since else { return false }
			return at - since < Self.within
		}

		mutating func other() { since = nil }
	}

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
