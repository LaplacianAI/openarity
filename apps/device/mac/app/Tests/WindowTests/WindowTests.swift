import Foundation
import Testing
@testable import Window

@Test func whatIsNotToldIsNothing() throws {
	let now = try JSONDecoder().decode(Shows.self, from: Data(#"{"allowed":true,"may":true,"talk":[],"apps":[]}"#.utf8))
	#expect(now.linked == nil && now.ask == nil && !now.busy && now.kept.isEmpty)
}
