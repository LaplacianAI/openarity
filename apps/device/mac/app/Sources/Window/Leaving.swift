import AppKit

/// Leaving mutes it as they leave their Mac: it goes to sleep, its screen is locked, or
/// somebody else uses it. Whoever is in the room then is not heard, and hears nothing that was
/// for them. It stays muted until they want it to hear them again.
@MainActor
public final class Leaving: NSObject {
	private let model: Model

	/// macOS tells of the first two within an app, and of the last everywhere.
	public init(model: Model, work: NotificationCenter = NSWorkspace.shared.notificationCenter, all: NotificationCenter = DistributedNotificationCenter.default(), locks: Notification.Name = Notification.Name("com.apple.screenIsLocked")) {
		self.model = model
		super.init()
		work.addObserver(self, selector: #selector(leaves), name: NSWorkspace.willSleepNotification, object: nil)
		work.addObserver(self, selector: #selector(leaves), name: NSWorkspace.sessionDidResignActiveNotification, object: nil)
		if let all = all as? DistributedNotificationCenter { // or an app that is not in front, as this one never is, is told of it later
			all.addObserver(self, selector: #selector(leaves), name: locks, object: nil, suspensionBehavior: .deliverImmediately)
		} else {
			all.addObserver(self, selector: #selector(leaves), name: locks, object: nil)
		}
	}

	/// They leave. It may be on its way to hear them just now, so this is said in any case.
	@objc private func leaves() {
		if model.core.shows.voice != nil { model.core.does(Does(.hear, yes: false)) }
		model.core.does(Does(.hush))
	}
}
