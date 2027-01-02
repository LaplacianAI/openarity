import AppKit
import SwiftUI
import Window

// Each screen as a picture, in the folder that is given: for a look at it, with no window
// opened. `swift run Drawn pictures`

let acme = Linked(server: "https://openarity.example.com", team: "Acme", person: "Sam", answers: "Just talk, and Max answers. Say “Kim” or “Research” first to turn to them, and “Max” to come back.")

@MainActor func with(_ page: Page = .apps, _ change: (inout Shows) -> Void) -> Model {
	var now = Shows()
	now.linked = acme
	now.allowed = true
	now.may = true
	now.apps = [App(name: "Mail", may: true, since: "2026-12-24"), App(name: "Safari", may: true, since: "2026-12-24"), App(name: "Slack", may: false, since: "2026-12-26")]
	now.hour = Hour(minutes: 60)
	now.homes = [Home(id: "3", is: "Linear, in Chrome", said: ["open my tasks"]), Home(id: "1", is: "Numbers", said: ["show me the budget"])]
	change(&now)
	let model = Model(core: Core(shows: now))
	model.page = page
	return model
}

func models(hears: String = "here", why: String? = nil, says: String = "here", reads: Bool = true, try is: Try? = nil) -> Models {
	Models(
		hears: Work(by: hears, model: hears == "here" ? nil : "whisper-1", ms: 310, why: why, who: [
			Who(id: "here", name: "Whisper small", says: "264 MB", here: true),
			Who(id: "sarvam", name: "Sarvam AI", says: "22 Indian languages, also mixed with English", models: ["saaras:v4"], key: true, last: "3f2a"),
			Who(id: "deepgram", name: "Deepgram", says: "Nova-3, with Tamil, Hindi and English (India)", models: ["nova-3"]),
			Who(id: "elevenlabs", name: "ElevenLabs", says: "Scribe v2", models: ["scribe_v2"]),
			Who(id: "openai", name: "OpenAI", says: "gpt-transcribe", models: ["gpt-transcribe"]),
			Who(id: "groq", name: "Groq", says: "Whisper large v3 turbo", models: ["whisper-large-v3-turbo", "whisper-large-v3", "whisper-large-v4"], others: ["llama-5-instant"], key: true, last: "77ab"),
			Who(id: "together", name: "Together", says: "Whisper large v3", models: ["openai/whisper-large-v3"]),
			Who(id: "gateway", name: "Your gateway", says: "LiteLLM, OmniRoute or another address", key: true, last: "9c1e", wants: "Address", where: "https://gateway.example.com", at: true),
		]),
		decides: Work(by: "here", ms: 210, who: [
			Who(id: "here", name: "qev 0.8B", says: "812 MB", here: true), Who(id: "rules", name: "Rules only", says: "No model. You are asked more often", here: true),
			Who(id: "typesafe", name: "TypeSafe", says: "Jev", models: ["jev-latest"]), Who(id: "ollama", name: "Ollama", says: "Clef", models: ["clef"]),
			Who(id: "cloudflare", name: "Cloudflare", says: "Clef", models: ["clef"], key: true, last: "77ab", wants: "Account ID", where: "0a1b2c3d"),
			Who(id: "gateway", name: "Your gateway", says: "LiteLLM, OmniRoute or another address", models: ["clef-2"], others: ["gpt-6"], wants: "Address", where: "https://gateway.example.com", at: true),
		]),
		says: Work(by: says, ms: 90, who: [
			Who(id: "here", name: "Voices of macOS", says: "Rishi for English, Vani for Tamil", here: true),
			Who(id: "sarvam", name: "Sarvam AI", says: "Bulbul v4: Tamil, Hindi, English (India) and eight more", models: ["bulbul:v4-flash"], key: true, last: "3f2a"),
			Who(id: "deepgram", name: "Deepgram", says: "Aura-2: English and six more", models: ["aura-2"], voiced: true),
			Who(id: "elevenlabs", name: "ElevenLabs", says: "Multilingual v2: Tamil, Hindi, English and more", models: ["eleven_multilingual_v2", "eleven_v4"], voices: [AVoice(id: "x7", name: "Sam’s own")], key: true, last: "77ab"),
			Who(id: "groq", name: "Groq", says: "Orpheus: English", models: ["canopylabs/orpheus-v1-english"]),
			Who(id: "together", name: "Together", says: "Kokoro: English, Hindi and six more", models: ["hexgrad/Kokoro-82M"]),
			Who(id: "gateway", name: "Your gateway", says: "LiteLLM, OmniRoute or another address", wants: "Address", at: true),
		]), reads: reads,
		speaks: ["en-IN", "ta-IN"], languages: [Language(code: "en-IN", name: "English (India)"), Language(code: "ta-IN", name: "Tamil")], try: `is`
	)
}

let turbo = "ggerganov/whisper.cpp/ggml-large-v3-turbo-q8_0.bin"

/// The same with models that they got from Hugging Face, or could.
func theirs(look: Search? = nil, try is: Try? = nil, _ change: (inout Who) -> Void = { $0.gets = true }) -> Models {
	var all = models(try: `is`)
	var own = Who(id: "here", name: "Whisper large v3 turbo", says: "874 MB", here: true, of: turbo, page: "https://huggingface.co/ggerganov/whisper.cpp", licence: "mit")
	change(&own)
	all.hears?.who.insert(own, at: 1)
	(all.shelf, all.look) = (true, look)
	return all
}

@MainActor func typing(_ m: Model, _ text: String = "") -> Model {
	m.type()
	m.draft = text
	return m
}

let said = Entry(id: 1, kind: .said, text: "Reply to Priya that Friday works")
let steps = [
	Entry(id: 2, kind: .step, who: "Max", in: "Mail", text: "Opened “Priya Nair, Friday”", ms: 310),
	Entry(id: 3, kind: .step, who: "Max", in: "Mail", text: "Pressed “Reply”", ms: 84),
	Entry(id: 4, kind: .now, who: "Max", in: "Mail", text: "Writes “Friday works for me.”"),
]
let send = Ask(id: 7, title: "“Friday works for me.” Send it to Priya Nair?", yes: "Send", no: "No")

/// A button as this Mac sees it that knows its picture alone.
@MainActor func publish(_ names: String...) -> Data? {
	let high = 208 * names.count - 8
	let image = NSImage(size: NSSize(width: 320, height: high), flipped: false) { _ in
		for (i, name) in names.enumerated() {
			let y = CGFloat(high - 200 - 208 * i)
			NSColor(white: 0.24, alpha: 1).setFill()
			NSRect(x: 0, y: y, width: 320, height: 200).fill()
			NSColor(srgbRed: 0.3, green: 0.45, blue: 1, alpha: 1).setFill()
			NSBezierPath(roundedRect: NSRect(x: 100, y: y + 74, width: 120, height: 52), xRadius: 8, yRadius: 8).fill()
			(name as NSString).draw(at: NSPoint(x: 121, y: y + 86), withAttributes: [.font: NSFont.systemFont(ofSize: 22, weight: .semibold), .foregroundColor: NSColor.white])
			let ring = NSBezierPath(ovalIn: NSRect(x: 94, y: y + 34, width: 132, height: 132))
			for (colour, wide) in [(NSColor(srgbRed: 0.02, green: 0.13, blue: 0.11, alpha: 1), 8.0), (NSColor(srgbRed: 0.37, green: 0.83, blue: 0.74, alpha: 1), 4.0)] {
				colour.setStroke()
				ring.lineWidth = wide
				ring.stroke()
			}
		}
		return true
	}
	return image.tiffRepresentation
}

let blender = [
	Entry(id: 2, kind: .step, who: "Max", in: "Blender", text: "Looked at the window", ms: 140),
	Entry(id: 3, kind: .step, who: "Max", in: "Blender", text: "Clicked “the red ball”", ms: 120),
	Entry(id: 4, kind: .now, who: "Max", in: "Blender", text: "Drags it onto the cube"),
]

/// Those of work by a picture, with their mouse.
@MainActor func sights() -> [(String, Model)] { [
	("At work", with { $0.voice = Voice(on: true); $0.busy = true; $0.talk = blender; $0.aim = Aim(id: 9, x: 1, y: 1) }),
	("They touch it", with { $0.voice = Voice(on: true); $0.busy = true; $0.talk = blender; $0.waits = Waits(who: "Max", app: "Blender") }),
	("It asks", with { $0.voice = Voice(on: true); $0.ask = Ask(id: 7, title: "Click “Publish” in Figma?", yes: "Click it", no: "No", spot: publish("Publish")) }),
	("It is time", with { $0.voice = Voice(on: true); $0.ask = Ask(id: 7, title: "Time for “Weekly report”", small: "Max does it on this Mac. It waits as long as you use it.", yes: "Start now", no: "Skip it", later: "When I pause") }),
	("Two places", with { $0.voice = Voice(on: true); $0.ask = Ask(id: 7, title: "Drag it “onto the list” in Figma?", yes: "Drag it", no: "No", spot: publish("Card 4", "Delete")) }),
	("To see an app", with { $0.ask = Ask(id: 8, title: "Let agents see Safari?", body: [.init(text: "Max needs more than the names in its window. A picture of it then goes along with what you say and with each look, and they work with your mouse there.")], small: "The picture shows this window alone, with only password boxes painted over. It goes to your team’s model, and Openarity deletes it some minutes after they are done. Deleting, sending and paying ask you each time.", yes: "Let them see it", no: "Not now", app: "Safari") }),
	("Not sent", with { $0.voice = Voice(on: true); $0.talk = [Entry(id: 5, kind: .note, title: "Not sent", text: "“Yeah. Hi.” did not sound like it was for your agents.", do: "say", of: "Yeah. Hi.")] }),
	("macOS too", with { $0.voice = Voice(on: true); $0.talk = [Entry(id: 5, kind: .note, title: "The system has to allow pictures too", text: "Switch Openarity on in the list that opens. It records no sound.", do: "pictures")] }),
] }

/// They are made anew for each picture: a card goes away by itself after a while.
@MainActor func bubbles() -> [(String, Model)] { [
	("At rest", with { _ in }),
	("Typing", typing(with { _ in }, "Reply to Priya that Friday works")),
	("Said", with { $0.talk = [said]; $0.busy = true }),
	("At work", with { $0.talk = [said] + steps; $0.busy = true }),
	("Said meanwhile", typing(with { $0.talk = [said] + steps; $0.busy = true })),
	("An answer", with { $0.talk = [said, Entry(id: 5, kind: .agent, who: "Max", text: "Priya asks whether **Friday** still works for you. She needs to know by noon.\n\n## What she asked\n- the room is booked\n- `lunch` is at one, see [the plan](https://example.com)")] }),
	("Not here", with { $0.may = false; $0.busy = true; $0.talk = [said, Entry(id: 5, kind: .note, title: "Agents can’t use this Mac", text: "It is switched off. They still answer what they can.", do: "may")] }),
	("No way through", with { $0.lost = true; $0.kept = "Reply to Priya that Friday works" }),
	("Back, and not sent yet", with { $0.kept = "Reply to Priya that Friday works" }),
	("A question", with { $0.ask = send }),
	("It changed", with { $0.ask = Ask(id: 8, title: "“Dear Priya, Friday works for me. I will bring the…” Send it?", body: [.init(what: "to", text: "priya@example.com, kim@example.com"), .init(what: "file", text: "drawings.pdf"), .init(what: "also", text: "Everyone in the company: off"), .init(text: "Dear Priya,\nFriday works for me. I will bring the drawings, and Kim comes along if that is fine with you.\nSam")], yes: "Send", no: "No", again: true) }),
	("A long mail", with { $0.ask = Ask(id: 9, title: "“Dear all, here is what we agreed on…” Send it to 24 people?", body: [.init(what: "to", text: (1 ... 24).map { "person\($0)@example.com" }.joined(separator: ", ")), .init(text: "Dear all,\n" + (1 ... 14).map { "\($0). Something that we agreed on, and who does it by when" }.joined(separator: "\n"))], yes: "Send", no: "No") }),
	("An app", with { $0.ask = Ask(id: 9, title: "Let agents use Mail?", body: [.init(text: "Max wants to work there. The words in its window then go to your team’s agent with every request you speak while it is in front, and with typed ones about it. Agents press and type there for you.")], small: "Sending, deleting and paying ask you each time. Passwords are never read.", yes: "Allow Mail", no: "Not now", app: "Mail") }),
	("An app, typing", typing(with { $0.ask = Ask(id: 9, title: "Let agents use Slack?", body: [.init(text: "Max wants to work there.")], yes: "Allow Slack", no: "Not now", app: "Slack") })),
	("Not linked", with { $0.linked = nil }),
] }

/// Those with something behind an agent.
@MainActor func lanes() -> [(String, Model)] {
	let mail = { (s: Double) in Behind(id: "r \(s)", who: "Max", text: "Gmail search messages", since: Int64((Date.now.timeIntervalSince1970 - s) * 1000)) }
	let asks = Entry(id: 1, kind: .said, text: "Can you see my screen?")
	let looks = Entry(id: 2, kind: .step, who: "Max", in: "Chrome", text: "Looked at the window", ms: 240)
	let yes = Entry(id: 3, kind: .agent, who: "Max", text: "Yes. You have a flight search open in Chrome, Chennai to Delhi.")
	return [
		("You ask for mail", with { $0.voice = Voice(on: true); $0.busy = true; $0.talk = [Entry(id: 1, kind: .said, text: "What did Priya write last week?"), Entry(id: 2, kind: .agent, who: "Max", text: "I’m searching your mail.")]; $0.behind = [mail(3)] }),
		("Something else", with { $0.voice = Voice(on: true); $0.busy = true; $0.talk = [asks]; $0.behind = [mail(9)] }),
		("It looks", with { $0.voice = Voice(on: true); $0.busy = true; $0.talk = [asks, Entry(id: 2, kind: .now, who: "Max", in: "Chrome", text: "Looks at the window")]; $0.behind = [mail(10)] }),
		("An answer", with { $0.voice = Voice(on: true); $0.busy = true; $0.talk = [asks, looks, yes]; $0.behind = [mail(11)] }),
		("Two, for long", with { $0.voice = Voice(on: true); $0.busy = true; $0.talk = [asks, yes]; $0.behind = [mail(95), Behind(id: "x", text: "Postgres production read only query of all the orders", since: Int64(Date.now.timeIntervalSince1970 * 1000) - 4000)] }),
		("The mail is there", with { $0.voice = Voice(on: true); $0.talk = [asks, yes, Entry(id: 4, kind: .agent, who: "Max", text: "Your mail is through. Priya wrote twice: she moved the review to Friday, and she needs the drawings by noon.")] }),
	]
}

/// Those that it looks otherwise in where something hears them.
@MainActor func heard() -> [(String, Model)] { [
	("Muted", with { $0.voice = Voice(on: false) }),
	("It hears you", with { $0.voice = Voice(on: true) }),
	("You talk", with { $0.voice = Voice(on: true, talks: true, words: "Reply to Priya that Friday") }),
	("For longer", with { $0.voice = Voice(on: true, talks: true, words: "Reply to Priya that Friday works for me and that I will bring the drawings along") }),
	("Typing", typing(with { $0.voice = Voice(on: true) }, "Reply to Priya that Friday works")),
	("At work", with { $0.voice = Voice(on: true); $0.talk = [said] + steps; $0.busy = true }),
	("You go on", with { $0.voice = Voice(on: true, talks: true, words: "and copy Kim"); $0.talk = [said] + steps; $0.busy = true }),
	("An answer, muted", with { $0.voice = Voice(on: false); $0.talk = [said, Entry(id: 5, kind: .agent, who: "Max", text: "Priya asks whether Friday still works for you. She needs to know by noon.")] }),
	("A question", with { $0.voice = Voice(on: true); $0.ask = send }),
	("You answer", with { $0.voice = Voice(on: true, talks: true, words: "make it Saturday"); $0.ask = send }),
	("It cannot", with { $0.voice = Voice(on: false); $0.talk = [Entry(id: 5, kind: .note, title: "It can’t hear you", text: "The system does not let it use the microphone.", do: "mic")] }),
	("Another steps in", with { $0.voice = Voice(on: true); $0.busy = true; $0.talk = [Entry(id: 5, kind: .note, title: "Sarvam AI does not answer", text: "This Mac hears you meanwhile.", do: "pick", of: "hears"), said] + steps }),
] }

/// What was heard wrong, and is put right.
@MainActor func putRight() -> [(String, Model)] {
	let heard = Entry(id: 1, kind: .said, text: "Ask me, Naxi, whether the build is green", aloud: true)
	let mended = Entry(id: 1, kind: .said, text: "Ask Meenakshi and Prabhakaran whether the build is green", aloud: true, mends: [Mend(at: 4, name: "Meenakshi", heard: "Minakshi"), Mend(at: 18, name: "Prabhakaran", heard: "Prabakaran")])
	func at(_ line: String, _ names: [String], _ talk: [Entry] = [], busy: Bool = true) -> Model {
		let m = with { $0.voice = Voice(on: true); $0.talk = [heard] + talk; $0.busy = busy; $0.right = Right(of: "1", names: names) }
		m.puts(right: heard)
		m.draft = line
		return m
	}
	return [
		("Heard wrong", with { $0.voice = Voice(on: true); $0.talk = [heard]; $0.busy = true }),
		("At work on it", with { $0.voice = Voice(on: true); $0.talk = [heard] + steps; $0.busy = true }),
		("Answered", with { $0.voice = Voice(on: true); $0.talk = [heard, Entry(id: 5, kind: .agent, who: "Max", text: "Who is Naxi?")] }),
		("Written right", with { $0.voice = Voice(on: true); $0.talk = [mended]; $0.busy = true }),
		("At work on it", with { $0.voice = Voice(on: true); $0.talk = [mended] + steps; $0.busy = true }),
		("Put right", at("Ask Meenakshi whether the build is green", ["Meenakshi"])),
		("Two names", at("Ask Meenakshi and Aruvi Lanigiro whether the build is green", ["Meenakshi", "Aruvi Lanigiro"], steps)),
		("No name", at("Ask me now whether the build is green", [])),
		("Not sent", with { $0.voice = Voice(on: true); $0.talk = [Entry(id: 6, kind: .note, title: "Not sent", text: "“Swedish.” did not sound like it was for your agents.", do: "say", of: "Swedish.")] }),
	]
}

struct Sheet: View {
	let dark: Bool
	let all: [(String, Model)]

	var body: some View {
		VStack(alignment: .leading, spacing: 18) {
			ForEach(all.indices, id: \.self) { i in
				HStack(alignment: .top, spacing: 16) {
					Text(all[i].0).font(.system(size: 12)).foregroundStyle(.secondary).frame(width: 110, alignment: .leading).padding(.top, 12)
					BubbleView(model: all[i].1).fixedSize().shadow(color: .black.opacity(0.25), radius: 14, y: 8)
				}
			}
		}
		.padding(28)
		.frame(width: 600, alignment: .leading)
		.background(dark ? Color(white: 0.1) : Color(white: 0.93))
	}
}

@MainActor func draw(_ view: some View, _ name: String, dark: Bool, to folder: URL) throws {
	let host = NSHostingView(rootView: view)
	let w = NSWindow(contentRect: .zero, styleMask: .borderless, backing: .buffered, defer: false)
	w.isReleasedWhenClosed = false
	w.appearance = NSAppearance(named: dark ? .darkAqua : .aqua)
	w.contentView = host
	w.setContentSize(host.fittingSize)
	for _ in 0 ..< 4 { // sizes that depend on what was drawn settle
		host.layoutSubtreeIfNeeded()
		RunLoop.main.run(until: .now + 0.05)
		w.setContentSize(host.fittingSize)
	}
	guard let rep = host.bitmapImageRepForCachingDisplay(in: host.bounds) else { return }
	host.cacheDisplay(in: host.bounds, to: rep)
	try rep.representation(using: .png, properties: [:])?.write(to: folder.appending(path: name + (dark ? "-dark" : "") + ".png"))
}

/// The app's icon, in the sizes that iconutil asks for.
@MainActor func icons(to folder: URL) throws {
	for size in [16, 32, 128, 256, 512] {
		for scale in [1, 2] {
			guard let image = Mark.icon(CGFloat(size * scale)) else { continue }
			let name = "icon_\(size)x\(size)" + (scale == 2 ? "@2x" : "") + ".png"
			try NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:])?.write(to: folder.appending(path: name))
		}
	}
}

try MainActor.assumeIsolated {
	NSApplication.shared.setActivationPolicy(.prohibited)
	let folder = URL(filePath: CommandLine.arguments.dropFirst().first ?? "pictures")
	try FileManager.default.createDirectory(at: folder, withIntermediateDirectories: true)
	if folder.pathExtension == "iconset" { return try icons(to: folder) }
	for dark in [false, true] {
		try draw(Sheet(dark: dark, all: bubbles()), "bubble", dark: dark, to: folder)
		try draw(Sheet(dark: dark, all: heard()), "bubble-heard", dark: dark, to: folder)
		try draw(Sheet(dark: dark, all: putRight()), "bubble-right", dark: dark, to: folder)
		let names = [Known(name: "Aruvi Lanigiro"), Known(name: "Meenakshi", fixed: "2026-12-30", times: 12), Known(name: "Coimbatore", times: 1), Known(name: "Tailscale")]
		try draw(VStack(spacing: 20) {
			Settings(model: with(.job(.hears)) { $0.models = models(); $0.models?.known = names; $0.models?.spells = true }).frame(width: 690, height: 260)
			Settings(model: with(.names) { $0.models = models(); $0.models?.known = names; $0.models?.spells = true }).frame(width: 690, height: 400)
			Settings(model: with(.names) { $0.models = models(); $0.models?.known = names; $0.models?.spells = true }).frame(width: 690, height: 260)
		}.padding(20), "names", dark: dark, to: folder)
		try draw(Sheet(dark: dark, all: sights()), "sight", dark: dark, to: folder)
		try draw(Sheet(dark: dark, all: lanes()), "behind", dark: dark, to: folder)
		try draw(HStack(alignment: .bottom, spacing: 40) {
			Aimed(aim: Aim(id: 1, x: 100, y: 100))
			Aimed(aim: Aim(id: 2, x: 100, y: 100, toX: 260, toY: 40))
		}.padding(30).background(Color(white: dark ? 0.2 : 0.8)), "aimed", dark: dark, to: folder)
		try draw(Settings(model: with { $0.apps = [App(name: "Mail", may: true, since: "2026-12-24"), App(name: "Safari", may: true, since: "2026-12-24", sees: true, seen: true), App(name: "Slack", may: false, since: "2026-12-26")] }).frame(width: 690, height: 720), "settings-sight", dark: dark, to: folder)
		try draw(VStack(spacing: 20) {
			Settings(model: with { $0.asks = Asks(way: .auto); $0.apps = [] }).frame(width: 690, height: 560)
			Settings(model: with { $0.asks = Asks(way: .full, until: 1_798_536_000_000); $0.apps = [] }).frame(width: 690, height: 300)
			BubbleView(model: with { $0.voice = Voice(on: true); $0.asks = Asks(way: .full); $0.talk = [said] + steps; $0.busy = true }).fixedSize()
			BubbleView(model: with { $0.voice = Voice(on: true); $0.asks = Asks(way: .full) }).fixedSize()
		}.padding(20), "ways", dark: dark, to: folder)
		try draw(HStack(alignment: .top, spacing: 20) {
			Start(model: with { $0.linked = nil; $0.allowed = false; $0.browser = true })
			Start(model: with { $0.allowed = false; $0.coming = Coming(got: 412, of: 812) })
			Start(model: with { $0.linked = nil; $0.allowed = false; $0.why = "openarity.example.com has to be https: this computer's key goes to it" })
		}.padding(20), "start", dark: dark, to: folder)
		try draw(HStack(alignment: .top, spacing: 20) {
			Start(model: with { $0.voice = Voice(on: false, comes: true); $0.allowed = false; $0.coming = Coming(many: 2, got: 412, of: 1076) })
			Start(model: with { $0.voice = Voice(on: false) })
			Start(model: with { $0.voice = Voice(on: true) })
		}.padding(20), "start-heard", dark: dark, to: folder)
		try draw(Settings(model: with { _ in }).frame(width: 690, height: 640), "settings", dark: dark, to: folder)
		try draw(Settings(model: with(.you) { _ in }).frame(width: 690, height: 300), "settings-you", dark: dark, to: folder)
		try draw(HStack(spacing: 20) {
			Settings(model: with(.alone) { $0.alone = Alone(watches: [
				Setting(id: "1", name: "Export is done", text: "Video Editor, every 30 seconds, last look 10:41"),
				Setting(id: "2", name: "New invoices", text: "~/Downloads, every 10 minutes, last look 10:35"),
				Setting(id: "3", name: "Kim answers", text: "Messages, every minute, not open now"),
				Setting(id: "4", name: "Build is green", text: "Safari, found it. Switch it on to look again", on: false),
			], times: [Setting(id: "5", name: "Morning summary", text: "next tomorrow at 09:00, with Max"), Setting(id: "6", name: "Weekly report", text: "off", on: false)]) }).frame(width: 690, height: 520)
			Settings(model: with(.alone) { $0.alone = Alone(watches: [], times: []) }).frame(width: 690, height: 520)
		}, "settings-alone", dark: dark, to: folder)
		try draw(VStack(spacing: 24) {
			Settings(model: with(.models) { $0.models = models() }).frame(width: 690, height: 430)
			Settings(model: with(.job(.hears)) { $0.models = models() }).frame(width: 690, height: 720)
		}, "models", dark: dark, to: folder)
		try draw(VStack(spacing: 24) {
			Settings(model: with(.job(.decides)) { $0.models = models(hears: "gateway") }).frame(width: 690, height: 560)
			Settings(model: with(.job(.hears)) { $0.models = models(hears: "gateway", why: "Your gateway does not answer") }).frame(width: 690, height: 720)
		}, "models-more", dark: dark, to: folder)
		let one = { (id: String, job: Job, t: Try?) in Settings(model: with(.who(id, for: job)) { $0.models = models(try: t) }).frame(width: 690, height: 440) }
		try draw(HStack(alignment: .top, spacing: 24) {
			VStack(spacing: 24) {
				one("deepgram", .hears, nil)
				one("sarvam", .hears, Try(for: .hears, by: "sarvam", went: .listens))
				one("sarvam", .hears, Try(for: .hears, by: "sarvam", went: .well, title: "Slack open pannu, reply to Priya", text: "Heard in 0.6 s."))
			}
			VStack(spacing: 24) {
				one("sarvam", .hears, Try(for: .hears, by: "sarvam", went: .late, title: "Reply to Priya that Friday works", text: "Heard in 1.9 s. Your agents start that much later."))
				one("gateway", .hears, Try(for: .hears, by: "gateway", model: "", went: .not, text: "Your gateway does not take this key."))
				one("cloudflare", .decides, Try(for: .decides, by: "cloudflare", went: .well, title: "It answers", text: "In 0.3 s."))
			}
			VStack(spacing: 24) {
				one("groq", .hears, nil)
				one("gateway", .decides, nil)
			}
		}, "models-one", dark: dark, to: folder)
		let voice = { (id: String, t: Try?) in Settings(model: with(.who(id, for: .says)) { $0.models = models(try: t) }).frame(width: 690, height: 430) }
		try draw(HStack(alignment: .top, spacing: 24) {
			VStack(spacing: 24) {
				Settings(model: with(.models) { $0.models = models(reads: false) }).frame(width: 690, height: 430)
				Settings(model: with(.job(.says)) { $0.models = models() }).frame(width: 690, height: 660)
			}
			VStack(spacing: 24) {
				voice("here", nil)
				voice("elevenlabs", Try(for: .says, by: "elevenlabs", went: .speaks, title: "This is how your agents sound."))
				voice("sarvam", Try(for: .says, by: "sarvam", went: .well, title: "உங்கள் முகவர்கள் இப்படித்தான் பேசுவார்கள்.", text: "It began after 0.6 s."))
			}
		}, "models-voice", dark: dark, to: folder)
		let found = { (l: Search?) in Settings(model: with(.look(.hears)) { $0.models = theirs(look: l) }).frame(width: 690, height: 430) }
		let mine = { (of: String, change: (inout Who) -> Void, t: Try?) in Settings(model: with(.mine(of, for: .hears)) { $0.models = theirs(try: t, change) }).frame(width: 690, height: 430) }
		try draw(HStack(alignment: .top, spacing: 24) {
			VStack(spacing: 24) {
				Settings(model: with(.job(.hears)) { $0.models = theirs { $0.comes = true; $0.says = "437 of 874 MB" } }).frame(width: 690, height: 560)
				found(nil)
				found(Search(for: .hears, text: "whisper tamil fast", went: .well, names: ["shiyammm/whisper-tamil-medium-ggml", "Pomni/whisper-tamil-small-ggml-allquants", "ceylonailabs/whisper-small-tamil-ggml"], with: "whisper tamil"))
			}
			VStack(spacing: 24) {
				found(Search(for: .hears, text: "somebody/whisper-tamil-ggml", went: .well, of: "somebody/whisper-tamil-ggml/ggml-model.bin", does: "hearing, in Tamil", size: "1.5 GB", licence: "cc-by-nc-4.0", home: true, page: "https://huggingface.co/somebody/whisper-tamil-ggml", files: [.init(id: "somebody/whisper-tamil-ggml/ggml-model.bin", name: "ggml-model.bin", size: "1.5 GB"), .init(id: "b", name: "ggml-model-q5_0.bin", size: "539 MB")]))
				found(Search(for: .hears, text: "vasista22/whisper-tamil-medium", went: .not, why: "It has PyTorch files. Hearing runs Whisper files made for whisper.cpp, which are called ggml-….bin."))
				found(Search(for: .hears, text: "ggerganov/whisper.cpp", went: .on))
			}
			VStack(spacing: 24) {
				mine(turbo, { $0.gets = true }, nil)
				mine(turbo, { $0.comes = true; $0.says = "437 of 874 MB. It goes on once there is internet" }, nil)
				mine(turbo, { $0.comes = true; $0.failed = true; $0.says = "There is not enough room on the disk: it takes 874 MB, and 2 GB have to stay free." }, nil)
				mine(turbo, { _ in }, Try(for: .hears, by: "here", model: turbo, went: .late, title: "Reply to Priya that Friday works for me", text: "Heard in 1.9 s. Your agents start that much later."))
			}
		}, "models-own", dark: dark, to: folder)
	}
	print("drawn to \(folder.path)")
}
