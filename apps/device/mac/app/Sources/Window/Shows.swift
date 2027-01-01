import Foundation

/// Shows is all that is on show, each time whole. The names are those of
/// internal/shell/wire.go, which says what each is.
public struct Shows: Decodable, Equatable, Sendable {
	public var linked: Linked?
	public var browser = false
	public var page = ""
	public var why = ""
	public var voice: Voice?
	public var coming: Coming?
	public var models: Models?
	public var lost = false
	public var allowed = false
	public var may = false
	public var busy = false
	public var talk: [Entry] = []
	public var behind: [Behind] = []
	public var ask: Ask?
	public var kept = ""
	public var right: Right?
	public var apps: [App] = []
	public var homes: [Home] = []
	public var hour: Hour?
	public var alone: Alone?
	public var left: Left?
	public var asks = Asks(way: .ask)
	public var aim: Aim?
	public var waits: Waits?

	public init() {}

	enum CodingKeys: CodingKey { case linked, browser, page, why, voice, coming, models, lost, allowed, may, busy, talk, behind, ask, kept, right, apps, homes, hour, alone, left, asks, aim, waits }

	public init(from decoder: Decoder) throws { // what is not told is nothing
		let c = try decoder.container(keyedBy: CodingKeys.self)
		linked = try c.decodeIfPresent(Linked.self, forKey: .linked)
		browser = try c.decodeIfPresent(Bool.self, forKey: .browser) ?? false
		page = try c.decodeIfPresent(String.self, forKey: .page) ?? ""
		why = try c.decodeIfPresent(String.self, forKey: .why) ?? ""
		voice = try c.decodeIfPresent(Voice.self, forKey: .voice)
		coming = try c.decodeIfPresent(Coming.self, forKey: .coming)
		models = try c.decodeIfPresent(Models.self, forKey: .models)
		lost = try c.decodeIfPresent(Bool.self, forKey: .lost) ?? false
		allowed = try c.decode(Bool.self, forKey: .allowed)
		may = try c.decode(Bool.self, forKey: .may)
		busy = try c.decodeIfPresent(Bool.self, forKey: .busy) ?? false
		talk = try c.decode([Entry].self, forKey: .talk)
		behind = try c.decodeIfPresent([Behind].self, forKey: .behind) ?? []
		ask = try c.decodeIfPresent(Ask.self, forKey: .ask)
		kept = try c.decodeIfPresent(String.self, forKey: .kept) ?? ""
		right = try c.decodeIfPresent(Right.self, forKey: .right)
		apps = try c.decode([App].self, forKey: .apps)
		homes = try c.decodeIfPresent([Home].self, forKey: .homes) ?? []
		hour = try c.decodeIfPresent(Hour.self, forKey: .hour)
		alone = try c.decodeIfPresent(Alone.self, forKey: .alone)
		left = try c.decodeIfPresent(Left.self, forKey: .left)
		asks = try c.decodeIfPresent(Asks.self, forKey: .asks) ?? Asks(way: .ask)
		aim = try c.decodeIfPresent(Aim.self, forKey: .aim)
		waits = try c.decodeIfPresent(Waits.self, forKey: .waits)
	}
}

/// Aim is where something is done with their mouse just now, from the top left of the screen, and
/// where a drag ends.
public struct Aim: Decodable, Equatable, Identifiable, Sendable {
	public var id: Int
	public var x: Double
	public var y: Double
	public var toX: Double?
	public var toY: Double?

	public init(id: Int, x: Double, y: Double, toX: Double? = nil, toY: Double? = nil) {
		self.id = id
		self.x = x
		self.y = y
		self.toX = toX
		self.toY = toY
	}
}

/// Waits is that they have the mouse, and who goes on in which app once they leave it alone.
public struct Waits: Decodable, Equatable, Sendable {
	public var who: String
	public var app: String

	public init(who: String, app: String) {
		self.who = who
		self.app = app
	}
}

/// Voice is whether it hears them, or is muted, and what they say just now.
public struct Voice: Decodable, Equatable, Sendable {
	public var on: Bool
	public var comes: Bool
	public var talks: Bool
	public var words: String

	public init(on: Bool, comes: Bool = false, talks: Bool = false, words: String = "") {
		self.on = on
		self.comes = comes
		self.talks = talks
		self.words = words
	}

	enum CodingKeys: CodingKey { case on, comes, talks, words }

	public init(from decoder: Decoder) throws {
		let c = try decoder.container(keyedBy: CodingKeys.self)
		on = try c.decode(Bool.self, forKey: .on)
		comes = try c.decodeIfPresent(Bool.self, forKey: .comes) ?? false
		talks = try c.decodeIfPresent(Bool.self, forKey: .talks) ?? false
		words = try c.decodeIfPresent(String.self, forKey: .words) ?? ""
	}
}

/// Coming is how many small models are on their way to this Mac, and how much of them is
/// here, in megabytes. With a why one did not come.
public struct Coming: Decodable, Equatable, Sendable {
	public var many: Int
	public var got: Int
	public var of: Int
	public var waits: Bool?
	public var why: String?
	public var without: String?

	public init(many: Int = 1, got: Int = 0, of: Int = 0, waits: Bool? = nil, why: String? = nil, without: String? = nil) {
		self.many = many
		self.got = got
		self.of = of
		self.waits = waits
		self.why = why
		self.without = without
	}
}

/// Models is who hears them, who makes the small decisions, and who reads answers out, where
/// they want that.
public struct Models: Decodable, Equatable, Sendable {
	public var hears: Work?
	public var decides: Work
	public var says: Work?
	public var reads: Bool?
	public var speaks: [String]
	public var languages: [Language]
	public var names: Bool
	public var known: [Known]?
	public var spells: Bool?
	public var unknown: String?
	public var `try`: Try?
	public var shelf: Bool?
	public var look: Search?

	public init(hears: Work?, decides: Work, says: Work? = nil, reads: Bool? = nil, speaks: [String], languages: [Language], names: Bool = true, known: [Known]? = nil, spells: Bool? = nil, unknown: String? = nil, try is: Try? = nil, shelf: Bool? = nil, look: Search? = nil) {
		self.hears = hears
		self.decides = decides
		self.says = says
		self.reads = reads
		self.speaks = speaks
		self.languages = languages
		self.names = names
		self.known = known
		self.spells = spells
		self.unknown = unknown
		self.try = `is`
		self.shelf = shelf
		self.look = look
	}

	/// Who does a job, and who else could.
	func of(_ job: Job) -> Work? {
		switch job {
		case .hears: hears
		case .decides: decides
		case .says: says
		}
	}
}

/// Known is a name they want to be written right, the day they put it right, if they did, and how
/// often it was written so where something that sounds the same was heard.
public struct Known: Decodable, Equatable, Identifiable, Sendable {
	public var name: String
	public var fixed: String?
	public var times: Int?
	public var id: String { name }

	public init(name: String, fixed: String? = nil, times: Int? = nil) {
		self.name = name
		self.fixed = fixed
		self.times = times
	}
}

/// Mend is a name that is written as they write it, and what was heard instead. It stands so many
/// letters from the start, as Unicode counts them.
public struct Mend: Decodable, Equatable, Sendable {
	public var at: Int
	public var name: String
	public var heard: String

	public init(at: Int, name: String, heard: String) {
		self.at = at
		self.name = name
		self.heard = heard
	}
}

/// Right is that they put right what was heard, an entry, and the names that are new in it so far.
public struct Right: Decodable, Equatable, Sendable {
	public var of: String
	public var names: [String]?

	public init(of entry: String, names: [String]? = nil) {
		self.of = entry
		self.names = names
	}
}

public struct Language: Decodable, Equatable, Identifiable, Sendable {
	public var code: String
	public var name: String
	public var id: String { code }

	public init(code: String, name: String) {
		self.code = code
		self.name = name
	}
}

/// Job is one of the smaller jobs that they may give to somebody.
public enum Job: String, Codable, Sendable { case hears, decides, says }

public struct Work: Decodable, Equatable, Sendable {
	public var by: String
	public var model: String?
	public var ms: Int?
	public var why: String?
	public var who: [Who]

	public init(by: String, model: String? = nil, ms: Int? = nil, why: String? = nil, who: [Who]) {
		self.by = by
		self.model = model
		self.ms = ms
		self.why = why
		self.who = who
	}

	/// The one that does it.
	var does: Who? { who.first { $0.id == by } }
}

/// Who is somebody who can do a job.
public struct Who: Decodable, Equatable, Identifiable, Sendable {
	public var id: String
	public var name: String
	public var says: String
	public var here: Bool?
	/// Which model of this Mac it is, if it is not the one that comes with this app.
	public var of: String?
	public var gets: Bool?
	public var comes: Bool?
	public var failed: Bool?
	public var page: String?
	public var licence: String?
	public var models: [String]?
	public var others: [String]?
	public var voices: [AVoice]?
	public var voiced: Bool?
	public var key: Bool?
	public var last: String?
	public var wants: String?
	public var `where`: String?
	public var at: Bool?

	public init(id: String, name: String, says: String, here: Bool? = nil, of model: String? = nil, gets: Bool? = nil, comes: Bool? = nil, failed: Bool? = nil, page: String? = nil, licence: String? = nil, models: [String]? = nil, others: [String]? = nil, voices: [AVoice]? = nil, voiced: Bool? = nil, key: Bool? = nil, last: String? = nil, wants: String? = nil, where is: String? = nil, at: Bool? = nil) {
		self.id = id
		self.name = name
		self.says = says
		self.here = here
		self.of = model
		self.gets = gets
		self.comes = comes
		self.failed = failed
		self.page = page
		self.licence = licence
		self.models = models
		self.others = others
		self.voices = voices
		self.voiced = voiced
		self.key = key
		self.last = last
		self.wants = wants
		self.where = `is`
		self.at = at
	}
}

/// AVoice is a voice of somebody, by what people call it.
public struct AVoice: Decodable, Equatable, Identifiable, Sendable {
	public var id: String
	public var name: String
	public var of: String?

	public init(id: String, name: String, of model: String? = nil) {
		self.id = id
		self.name = name
		self.of = model
	}
}

/// Try is somebody who does a job once, before they choose who does it.
/// Search is what they look for on Hugging Face, and what came of it.
public struct Search: Decodable, Equatable, Sendable {
	public struct File: Decodable, Equatable, Identifiable, Sendable {
		public var id: String
		public var name: String
		public var size: String

		public init(id: String, name: String, size: String) {
			self.id = id
			self.name = name
			self.size = size
		}
	}

	public var `for`: Job
	public var text: String
	public var went: Try.Went
	public var why: String?
	public var unknown: Bool?
	public var names: [String]?
	public var with: String?
	public var of: String?
	public var does: String?
	public var size: String?
	public var licence: String?
	public var home: Bool?
	public var page: String?
	public var files: [File]?

	public init(for job: Job, text: String, went: Try.Went, why: String? = nil, unknown: Bool? = nil, names: [String]? = nil, with words: String? = nil, of model: String? = nil, does: String? = nil, size: String? = nil, licence: String? = nil, home: Bool? = nil, page: String? = nil, files: [File]? = nil) {
		self.for = job
		self.text = text
		self.went = went
		self.why = why
		self.unknown = unknown
		self.names = names
		self.with = words
		self.of = model
		self.does = does
		self.size = size
		self.licence = licence
		self.home = home
		self.page = page
		self.files = files
	}
}

public struct Try: Decodable, Equatable, Sendable {
	public enum Went: String, Decodable, Sendable { case on, listens, speaks, well, late, not }

	public var `for`: Job
	public var by: String
	public var model: String?
	public var went: Went
	public var title: String?
	public var text: String?
	public var `do`: String?

	public init(for job: Job, by: String, model: String? = nil, went: Went, title: String? = nil, text: String? = nil, do offers: String? = nil) {
		self.for = job
		self.by = by
		self.model = model
		self.went = went
		self.title = title
		self.text = text
		self.do = offers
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
	public var aloud: Bool?
	public var mends: [Mend]?

	public init(id: Int, kind: Kind, who: String? = nil, in app: String? = nil, title: String? = nil, text: String, ms: Int? = nil, do offers: String? = nil, of: String? = nil, aloud: Bool? = nil, mends: [Mend]? = nil) {
		self.id = id
		self.kind = kind
		self.who = who
		self.in = app
		self.title = title
		self.text = text
		self.ms = ms
		self.do = offers
		self.of = of
		self.aloud = aloud
		self.mends = mends
	}
}

/// Behind is something an agent's tool does while the agent hears them, since a time in
/// milliseconds as computers count them.
public struct Behind: Decodable, Equatable, Identifiable, Sendable {
	public var id: String
	public var who: String?
	public var text: String
	public var since: Int64

	public init(id: String, who: String? = nil, text: String, since: Int64) {
		self.id = id
		self.who = who
		self.text = text
		self.since = since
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
	/// A third button, for what can wait.
	public var later: String?
	public var app: String?
	public var again: Bool?
	public var ring: Box?
	/// A picture of what it is about, where it is known by that alone.
	public var spot: Data?

	public init(id: Int, title: String, body: [Part]? = nil, small: String? = nil, yes: String, no: String, later: String? = nil, app: String? = nil, again: Bool? = nil, ring: Box? = nil, spot: Data? = nil) {
		self.id = id
		self.title = title
		self.body = body
		self.small = small
		self.yes = yes
		self.no = no
		self.later = later
		self.app = app
		self.again = again
		self.ring = ring
		self.spot = spot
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
	/// Agents may see its window, as a picture, and that they needed to.
	public var sees: Bool?
	public var seen: Bool?
	public var id: String { name }

	public init(name: String, may: Bool, since: String, sees: Bool? = nil, seen: Bool? = nil) {
		self.name = name
		self.may = may
		self.since = since
		self.sees = sees
		self.seen = seen
	}
}

/// Home is a place that they were at, in any app, which opens by itself as they ask for the like of
/// what they said then.
public struct Home: Decodable, Equatable, Identifiable, Sendable {
	public var id: String
	public var `is`: String
	public var said: [String]

	public init(id: String, is at: String, said: [String]) {
		self.id = id
		self.is = at
		self.said = said
	}
}

/// Asks is how much they are asked, and until when, if that ends by itself.
public struct Asks: Decodable, Equatable, Sendable {
	public enum Way: String, Decodable, Sendable { case ask, auto, full }

	public var way: Way
	public var until: Int64?

	public init(way: Way, until: Int64? = nil) {
		self.way = way
		self.until = until
	}

	/// When it ends, as a clock has it.
	var ends: String? { until.map { Date(timeIntervalSince1970: Double($0) / 1000).formatted(date: .omitted, time: .shortened) } }
}

/// Hour is how many minutes of what was on the screen are kept, on this Mac alone.
public struct Hour: Decodable, Equatable, Sendable {
	public var minutes: Int
	/// Agents are told what came and went between two looks.
	public var moments: Bool

	public init(minutes: Int, moments: Bool = false) {
		self.minutes = minutes
		self.moments = moments
	}

	/// So much, in words.
	static func says(_ minutes: Int) -> String {
		switch minutes {
		case 0: "Nothing"
		case 60: "The last hour"
		default: "The last \(minutes) minutes"
		}
	}
}

/// Alone is what this Mac does without a word of theirs: what it watches for them, and what begins at a time.
public struct Alone: Decodable, Equatable, Sendable {
	public var watches: [Setting]
	public var times: [Setting]
	/// Whether they want that to go on once they quit, and whether some of it would just now.
	public var after: Bool
	public var stays: Bool

	public init(watches: [Setting], times: [Setting], after: Bool = true, stays: Bool = false) {
		self.watches = watches
		self.times = times
		self.after = after
		self.stays = stays
	}
}

/// Left is that they quit: what they wait for goes on with nothing on show, or there is nothing to go on for.
public enum Left: String, Decodable, Sendable { case quiet, over }

/// Setting is one thing that was set, how it stands, and whether it is on.
public struct Setting: Decodable, Equatable, Identifiable, Sendable {
	public var id: String
	public var name: String
	public var text: String
	public var on: Bool

	public init(id: String, name: String, text: String, on: Bool = true) {
		self.id = id
		self.name = name
		self.text = text
		self.on = on
	}
}

/// Does is something they did.
public struct Does: Encodable, Equatable, Sendable {
	public enum Deed: String, Encodable, Sendable { case say, answer, again, stop, link, unlink, forget, allow, may, app, sees, home, asks, keeps, forgets, moments, watches, begins, after, leave, back, pictures, hear, mic, pick, `try`, has, key, `where`, speak, names, read, hush, look, get, drop, told, know, spell, right }

	public var `do`: Deed
	public var text: String?
	public var yes: Bool?
	public var later: Bool?
	public var ask: Int?
	public var ms: Int?
	public var by: String?
	public var `for`: Job?
	public var key: String?
	public var names: [String]?

	public init(_ deed: Deed, text: String? = nil, yes: Bool? = nil, later: Bool? = nil, ask: Int? = nil, ms: Int? = nil, by: String? = nil, for job: Job? = nil, key: String? = nil, names: [String]? = nil) {
		self.do = deed
		self.text = text
		self.yes = yes
		self.later = later
		self.ask = ask
		self.ms = ms
		self.by = by
		self.for = job
		self.key = key
		self.names = names
	}
}
