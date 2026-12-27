import Foundation

/// Shows is all that is on show, each time whole. The names are those of
/// internal/shell/wire.go, which says what each is.
public struct Shows: Decodable, Equatable, Sendable {
	public var linked: Linked?
	public var browser = false
	public var page = ""
	public var why = ""
	public var coming: Coming?
	public var lost = false
	public var allowed = false
	public var may = false
	public var busy = false
	public var talk: [Entry] = []
	public var ask: Ask?
	public var kept = ""
	public var apps: [App] = []

	public init() {}

	enum CodingKeys: CodingKey { case linked, browser, page, why, coming, lost, allowed, may, busy, talk, ask, kept, apps }

	public init(from decoder: Decoder) throws { // what is not told is nothing
		let c = try decoder.container(keyedBy: CodingKeys.self)
		linked = try c.decodeIfPresent(Linked.self, forKey: .linked)
		browser = try c.decodeIfPresent(Bool.self, forKey: .browser) ?? false
		page = try c.decodeIfPresent(String.self, forKey: .page) ?? ""
		why = try c.decodeIfPresent(String.self, forKey: .why) ?? ""
		coming = try c.decodeIfPresent(Coming.self, forKey: .coming)
		lost = try c.decodeIfPresent(Bool.self, forKey: .lost) ?? false
		allowed = try c.decode(Bool.self, forKey: .allowed)
		may = try c.decode(Bool.self, forKey: .may)
		busy = try c.decodeIfPresent(Bool.self, forKey: .busy) ?? false
		talk = try c.decode([Entry].self, forKey: .talk)
		ask = try c.decodeIfPresent(Ask.self, forKey: .ask)
		kept = try c.decodeIfPresent(String.self, forKey: .kept) ?? ""
		apps = try c.decode([App].self, forKey: .apps)
	}
}

/// Coming is the small model on its way to this Mac, in megabytes.
public struct Coming: Decodable, Equatable, Sendable {
	public var got: Int
	public var of: Int
	public var waits: Bool?
	public var why: String?

	public init(got: Int, of: Int, waits: Bool? = nil, why: String? = nil) {
		self.got = got
		self.of = of
		self.waits = waits
		self.why = why
	}
}

public struct Linked: Decodable, Equatable, Sendable {
	public var server: String
	public var team: String
	public var person: String?
	public var answers: String?

	public init(server: String, team: String, person: String? = nil, answers: String? = nil) {
		self.server = server
		self.team = team
		self.person = person
		self.answers = answers
	}
}

/// Entry is one thing that was said or done.
public struct Entry: Decodable, Equatable, Identifiable, Sendable {
	public enum Kind: String, Decodable, Sendable { case said, agent, now, step, note }

	public var id: Int
	public var kind: Kind
	public var who: String?
	public var `in`: String?
	public var title: String?
	public var text: String
	public var ms: Int?
	public var `do`: String?
	public var of: String?

	public init(id: Int, kind: Kind, who: String? = nil, in app: String? = nil, title: String? = nil, text: String, ms: Int? = nil, do offers: String? = nil, of: String? = nil) {
		self.id = id
		self.kind = kind
		self.who = who
		self.in = app
		self.title = title
		self.text = text
		self.ms = ms
		self.do = offers
		self.of = of
	}
}

public struct Ask: Decodable, Equatable, Identifiable, Sendable {
	public struct Part: Decodable, Equatable, Sendable {
		public var what: String?
		public var text: String

		public init(what: String? = nil, text: String) {
			self.what = what
			self.text = text
		}
	}

	public var id: Int
	public var title: String
	public var body: [Part]?
	public var small: String?
	public var yes: String
	public var no: String
	public var app: String?
	public var again: Bool?
	public var ring: Box?

	public init(id: Int, title: String, body: [Part]? = nil, small: String? = nil, yes: String, no: String, app: String? = nil, again: Bool? = nil, ring: Box? = nil) {
		self.id = id
		self.title = title
		self.body = body
		self.small = small
		self.yes = yes
		self.no = no
		self.app = app
		self.again = again
		self.ring = ring
	}
}

/// Box is a place on the screen, in points from the top left of the first one.
public struct Box: Decodable, Equatable, Sendable {
	public var x, y, w, h: Double

	public init(x: Double, y: Double, w: Double, h: Double) {
		self.x = x
		self.y = y
		self.w = w
		self.h = h
	}
}

public struct App: Decodable, Equatable, Identifiable, Sendable {
	public var name: String
	public var may: Bool
	public var since: String
	public var id: String { name }

	public init(name: String, may: Bool, since: String) {
		self.name = name
		self.may = may
		self.since = since
	}
}

/// Does is something they did.
public struct Does: Encodable, Equatable, Sendable {
	public enum Deed: String, Encodable, Sendable { case say, answer, again, stop, link, unlink, forget, allow, may, app }

	public var `do`: Deed
	public var text: String?
	public var yes: Bool?
	public var ask: Int?
	public var ms: Int?

	public init(_ deed: Deed, text: String? = nil, yes: Bool? = nil, ask: Int? = nil, ms: Int? = nil) {
		self.do = deed
		self.text = text
		self.yes = yes
		self.ask = ask
		self.ms = ms
	}
}
