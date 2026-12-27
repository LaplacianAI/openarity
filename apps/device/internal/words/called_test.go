package words

import (
	"slices"
	"testing"
)

// installed is apps by the names that macOS shows for them.
var installed = []string{
	"Blender", "Adobe Photoshop 2025", "Adobe Photoshop 2026", "Adobe Photoshop Elements 2026", "Adobe Premiere Pro 2026", "Adobe After Effects 2026", "Adobe Illustrator 2026", "Adobe Acrobat Reader",
	"Visual Studio Code", "Visual Studio Code - Insiders", "Xcode", "Xcode-beta", "Android Studio", "IntelliJ IDEA CE", "PyCharm Professional Edition", "Sublime Text", "TextEdit", "Script Editor", "Cursor", "Zed",
	"Unity", "Unity Hub", "UnrealEditor", "DaVinci Resolve", "Final Cut Pro", "Logic Pro", "GarageBand", "iMovie", "OBS", "VLC", "HandBrake", "GIMP-2.10", "Inkscape", "Affinity Designer 2", "Figma", "Sketch",
	"Zoom", "zoom.us", "ZoomLauncher", "Microsoft Word", "Microsoft Excel", "Microsoft PowerPoint", "Microsoft Teams", "Microsoft Outlook", "WPS Office", "LibreOffice", "Numbers", "Pages", "Keynote",
	"Google Chrome", "Firefox", "Arc", "Safari", "Opera", "Slack", "Discord", "\u200eWhatsApp", "Telegram", "Signal", "Mail", "Mailspring", "Spotify", "Music", "VoiceMemos", "FindMy", "Notes", "Notion", "Obsidian",
	"Tableau Desktop (Apple silicon) 2026.3", "Docker", "Terminal", "iTerm", "Warp", "QuickTime Player", "Photos", "Photo Booth", "Preview", "Calculator", "Calendar", "App Store", "Steam", "Minecraft", "CopyClip 2", "CopyClip",
}

// People call an app as they please, and mean the one that is there.
func TestWhichAppIsMeant(t *testing.T) {
	t.Parallel()
	for said, want := range map[string]string{
		"blender": "Blender", "Photoshop": "Adobe Photoshop 2026", "adobe photoshop": "Adobe Photoshop 2026", "photoshop 2025": "Adobe Photoshop 2025", "photoshop elements": "Adobe Photoshop Elements 2026",
		"premiere": "Adobe Premiere Pro 2026", "premiere pro": "Adobe Premiere Pro 2026", "after effects": "Adobe After Effects 2026", "illustrator": "Adobe Illustrator 2026", "acrobat": "Adobe Acrobat Reader",
		"vs code": "Visual Studio Code", "VSCode": "Visual Studio Code", "V S Code": "Visual Studio Code", "code": "Visual Studio Code", "visual studio code": "Visual Studio Code", "visual studio": "Visual Studio Code",
		"xcode": "Xcode", "x code": "Xcode", "xcode beta": "Xcode-beta", "android studio": "Android Studio", "intellij": "IntelliJ IDEA CE", "pycharm": "PyCharm Professional Edition", "sublime": "Sublime Text",
		"text edit": "TextEdit", "unity": "Unity", "unity hub": "Unity Hub", "unreal": "UnrealEditor", "unreal editor": "UnrealEditor", "da vinci resolve": "DaVinci Resolve", "resolve": "DaVinci Resolve", "davinci": "DaVinci Resolve",
		"final cut": "Final Cut Pro", "logic": "Logic Pro", "garage band": "GarageBand", "obs": "OBS", "vlc": "VLC", "gimp": "GIMP-2.10", "affinity designer": "Affinity Designer 2", "affinity": "Affinity Designer 2",
		"zoom": "Zoom", "word": "Microsoft Word", "excel": "Microsoft Excel", "power point": "Microsoft PowerPoint", "powerpoint": "Microsoft PowerPoint", "teams": "Microsoft Teams", "wps office": "WPS Office", "libre office": "LibreOffice",
		"chrome": "Google Chrome", "whatsapp": "\u200eWhatsApp", "whats app": "\u200eWhatsApp", "mail": "Mail", "voice memos": "VoiceMemos", "find my": "FindMy", "tableau": "Tableau Desktop (Apple silicon) 2026.3",
		"tableau desktop": "Tableau Desktop (Apple silicon) 2026.3", "i term": "iTerm", "quicktime": "QuickTime Player", "quick time": "QuickTime Player", "photos": "Photos", "copyclip": "CopyClip 2", "app store": "App Store",
		"BLENDER.": "Blender", "Script Editor": "Script Editor",
	} {
		if got, several := Meant(installed, said); got != want {
			t.Errorf("%q is %q %q, want %q", said, got, several, want)
		}
	}
}

// What fits several apps is none of them, and nobody guesses. What fits none is none.
func TestWhichAppIsMeantIsNotGuessed(t *testing.T) {
	t.Parallel()
	more := append([]string{"Claude Code", "Google Drive", "OneDrive", "Microsoft Remote Desktop", "Chrome Remote Desktop"}, installed...)
	for said, want := range map[string][]string{
		"adobe": {"Adobe Acrobat Reader", "Adobe Illustrator 2026"}, "microsoft": {"Microsoft Word", "Microsoft Teams"}, "code": {"Claude Code", "Visual Studio Code"},
		"office": {"WPS Office", "LibreOffice"}, "drive": {"Google Drive", "OneDrive"}, "remote desktop": {"Microsoft Remote Desktop", "Chrome Remote Desktop"},
	} {
		got, several := Meant(more, said)
		for _, w := range want {
			if got != "" || !slices.Contains(several, w) {
				t.Errorf("%q is %q, and may be %q, want %q among them", said, got, several, w)
			}
		}
	}
	for _, said := range []string{"", "...", "lightroom", "shop", "phot", "mails", "o", "my", "zoo", "editor", "my editor", "the player", "an app", "studio"} {
		if got, several := Meant(installed, said); got != "" || several != nil {
			t.Errorf("%q is %q %q, want none", said, got, several)
		}
	}
	if got, _ := Meant([]string{"Blender 3.6", "Blender 4.10", "Blender 4.9"}, "blender"); got != "Blender 4.10" {
		t.Errorf("the newest is %q", got)
	}
}

func TestAnAppIsCalledInWhatTheySay(t *testing.T) {
	t.Parallel()
	for said, want := range map[string]map[string]bool{
		"Open vs code and find the bug":             {"Visual Studio Code": true, "Slack": false, "Adobe Photoshop 2026": false},
		"put that picture in photoshop, please":     {"Adobe Photoshop 2026": true, "Preview": false},
		"launch photoshop":                          {"Adobe Photoshop 2026": true},
		"open up my photoshop":                      {"Adobe Photoshop 2026": true},
		"put it into word":                          {"Microsoft Word": true},
		"switch to chrome":                          {"Google Chrome": true},
		"paste it to photoshop":                     {"Adobe Photoshop 2026": true},
		"I have to drive home":                      {"Google Drive": false},
		"remember to code the parser":               {"Visual Studio Code": false},
		"Photoshop is slow today":                   {"Adobe Photoshop 2026": false},
		"tell us what is new":                       {"zoom.us": false, "Notes": false},
		"what time is the meeting":                  {"Time Machine": false},
		"send Sam the code":                         {"Visual Studio Code": false},
		"drive to the airport":                      {"Google Drive": false, "AirPort Utility": false},
		"find a store nearby":                       {"App Store": false},
		"open it for me":                            {"Mail": false, "Opera": false, "iTerm": false},
		"render the scene in blender and send that": {"Blender": true, "Mail": false},
	} {
		for app, is := range want {
			if got := CallsAny(app, said); got != is {
				t.Errorf("%q calls %s: %v, want %v", said, app, got, is)
			}
		}
	}
}

func TestTwoVersionsAreOneApp(t *testing.T) {
	t.Parallel()
	for pair, want := range map[[2]string]bool{
		{"Adobe Photoshop 2026", "Adobe Photoshop 2099"}: true,
		{"Blender", "Blender 4.3"}:                       true,
		{"VoiceMemos", "Voice Memos"}:                    true,
		{"Adobe Photoshop 2026", "Photoshop"}:            false,
		{"Claude Code", "Code"}:                          false,
	} {
		if got := SameApp(pair[0], pair[1]); got != want {
			t.Errorf("%q are one app: %v, want %v", pair, got, want)
		}
	}
}
