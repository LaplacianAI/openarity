package memory

import (
	"strings"
	"testing"
)

// Made-up credentials, joined at run time so a secret scanner reading the
// source finds nothing whole.
var (
	fakeTail    = strings.Repeat("a1B2c3D4", 6)
	fakeAWS     = "AKIA" + "ABCDEFGHIJKLMNOP"
	fakeGitHub  = "ghp" + "_" + fakeTail[:36]
	fakeStripe  = "sk" + "_live_" + fakeTail[:24]
	fakeTest    = "sk" + "_test_" + fakeTail[:24]
	fakeWebhook = "whsec" + "_" + fakeTail[:32]
	fakeSlack   = "xoxb" + "-1234567890-abcdef"
	fakeGoogle  = "AIza" + "SyA-" + fakeTail[:31]
	fakeJWT     = "eyJ" + "hbGciOiJIUzI1." + "eyJzdWIiOiIxMjM0." + "SflKxwRJSMeKKF2QT4"
)

// Each shape of a secret is taken for one, and a fact that only mentions
// one is not.
func TestASecretsShapeIsFound(t *testing.T) {
	secrets := []struct{ name, text string }{
		{"an API key", "The key is sk-" + fakeTail[:24] + "."},
		{"a Stripe live key", "Billing uses " + fakeStripe + "."},
		{"a Stripe test key", "Staging billing uses " + fakeTest + "."},
		{"a webhook secret", "The webhook signs with " + fakeWebhook},
		{"an AWS access key", "AWS: " + fakeAWS},
		{"an AWS secret key", "aws_secret_access_key = " + fakeTail[:40]},
		{"a GitHub token", fakeGitHub},
		{"a Slack token", fakeSlack},
		{"a Google key", fakeGoogle},
		{"a private key", "-----BEGIN OPENSSH " + "PRIVATE KEY-----"},
		{"a JWT", fakeJWT},
		{"a bearer header", "Authorization: Bearer " + fakeTail[:26]},
		{"a DSN", "The DB is postgres://admin:pw@db.internal/app."},
		{"an uppercase DSN", "The DB is POSTGRES://admin:pw@db.internal/app."},
		{"password=", "The admin password=hunter2!"},
		{"password:", "password: hunter2!"},
		{"a quoted pwd", `"pwd": "s3cretly"`},
		{"my password is", "My password is hunter22 for the VPN."},
		{"api_key=", "api_key=" + fakeTail[:20]},
		{"token:", "token: " + fakeTail[:20]},
		{"an env password", "DB_PASSWORD=hunter2"},
		{"an exported password", "export DB_PASSWORD=hunter2 before the deploy"},
		{"an env API key", "STRIPE_API_KEY=" + fakeTail[:24]},
		{"an env token", "GITHUB_TOKEN=" + fakeTail[:24]},
		{"a client secret", "client_secret=" + fakeTail[:24]},
		{"a JSON refresh token", `"refresh_token": "` + fakeTail[:24] + `"`},
		{"a secret key", "SECRET_KEY=" + fakeTail[:24]},
		{"a private key setting", "private_key=" + fakeTail[:24]},
		{"a camelCase password", "dbPassword=hunter2"},
		{"a camelCase API key", "stripeApiKey=" + fakeTail[:24]},
		{"a camelCase token", "githubToken: " + fakeTail[:24]},
		{"a password that starts with a slash", "password=/Zx9!k#2"},
		{"a token in another scheme", "token: abc://" + fakeTail[:16]},
		{"a webhook address", "secret=https://hooks.slack.com/services/T0/B0/" + fakeTail[:24]},
		{"an address with a query", "token: https://api.example.com/v1?key=" + fakeTail[:20]},
		{"an address with a name in it", "token: https://bot@api.example.com/hooks"},
		{"an address with a fragment", "token: https://app.example.com/#access=" + fakeTail[:20]},
		{"an address with no host", "token: https:///" + fakeTail[:20]},
		{"a name run into is", "passwordis hunter2!"},
		{"a token that starts with a slash", "token: /Zx9aB3dE5fG7hI9jK1"},
		{"a password that is one path part", "password=/Hunter2024"},
		{"a password ending in a bang", "password=/Zx9aB3dE5fG7!"},
		{"a short password ending in a bang", "password=/Secret!"},
		{"a Telegram bot address", "token: https://api.telegram.org/bot123456:" + fakeTail[:35] + "/getMe"},
		{"a Telegram bot token in prose", "The bot answers as 123456789:" + fakeTail[:35] + " in the support group."},
		{"a token as an address's path", "secret: https://example.com/" + fakeTail[:24]},
		{"an address with three parts", "secret: https://docs.example.com/team/ops/runbook"},
	}
	for _, c := range secrets {
		t.Run(c.name, func(t *testing.T) {
			if LooksSecret(c.text) == "" {
				t.Errorf("%q was not taken for a secret", c.text)
			}
		})
	}
	facts := []struct{ name, text string }{
		{"a password policy", "The password policy: rotate every 90 days."},
		{"a password reset", "The password reset flow is under Settings."},
		{"a password rule", "password: rotate it every quarter"},
		{"a hyphenated rule", "password: must-rotate"},
		{"a docs link", "Docs live at https://docs.example.com/guide."},
		{"bearer in prose", "Ask for a bearer token from the platform team."},
		{"a short token", "The token is refreshed hourly."},
		{"a secret in prose", "The secret is to deploy early in the week."},
		{"a rotation setting", "DB_PASSWORD_ROTATION: rotate every 90 days"},
		{"is begins a word", "password isolation-policy-v2 applies to staging"},
		{"is not", "The password isn't rotated."},
		{"passwordless", "passwordless: enabled for staff since 2024"},
		{"a count of tokens", "tokens: 5000 a run at most"},
		{"a plural name", "passwords: hunter2xx and the like are banned"},
		{"a path", "pwd=/srv/app"},
		{"an address", "Secret: https://wiki.example.com/secrets"},
		{"an address ending a sentence", "The secret: https://wiki.example.com/security/secrets."},
		{"a path in brackets", "Deploys run from the app's dir (pwd=/srv/app)."},
		{"a deep path of names", "pwd=/var/lib/postgresql/18/main"},
		{"an address of two parts ending a sentence", "The secret: https://wiki.example.com/security/rotation."},
	}
	for _, c := range facts {
		t.Run(c.name, func(t *testing.T) {
			if what := LooksSecret(c.text); what != "" {
				t.Errorf("%q was taken for %s", c.text, what)
			}
		})
	}
}

// The net's edges, as where's comment says: kept so a change to them is a
// decision, not an accident.
func TestTheNetsEdges(t *testing.T) {
	if LooksSecret("pwd=/opt/python3.12.1") == "" {
		t.Error("a path with a version in it now passes: say so in where's comment")
	}
	for _, text := range []string{"password=/Hunter2", "token: /abcdefghijklmnopqrstuv"} {
		if what := LooksSecret(text); what != "" {
			t.Errorf("%q is now taken for %s: say so in where's comment", text, what)
		}
	}
}

// Screen holds a text to the memory rules and to a secret's shape, and lets
// a correction with no text through.
func TestScreen(t *testing.T) {
	if err := Screen("", 500, true); err != nil {
		t.Errorf("a correction with no text: %v", err)
	}
	for _, c := range []struct {
		text, want string
		most       int
	}{
		{"", "needs some text", 500},
		{strings.Repeat("x", 11), "at most", 10},
		{"Prod\u200b runs on GKE", "", 500},
		{"AWS: " + fakeAWS, "AWS access key", 500},
	} {
		err := Screen(c.text, c.most, false)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("Screen(%q) = %v, want refused (%s)", c.text, err, c.want)
		}
	}
	if err := Screen("Prod runs on GKE.", 500, false); err != nil {
		t.Errorf("a fact: %v", err)
	}
}

// A phone number is found wherever it is cut, whatever is between its parts,
// and beside anything that by itself is let through.
func TestAPhoneNumberIsFoundHoweverItIsWritten(t *testing.T) {
	t.Parallel()
	const number = "9876543210"
	let := []string{
		"", "gate 5 ", "EUR 500 ", "€ ", "ticket ", "invoice 12 ", "order ", "100 € ", "2026-12-24 ", "24.12.2026 10:30 ", "09:00-17:00 ",
		"1,000,000 ", "5,000,000 € ", "rooms 101, ", "UTC+1 ", "9.00-17.30 ", "192.168.10.20 ", "24.-31.12.2026 ", "#505 ",
	}
	for _, sep := range []string{" ", "-", ".", "/", ",", " - ", "  ", "\u00a0", "\u2013", "_", "·", ") (", ":", " / ", "--", " ----- "} {
		for a := 1; a <= len(number); a++ {
			for b := a; b <= len(number); b++ {
				written := number[:a]
				for _, rest := range []string{number[a:b], number[b:]} {
					if rest != "" {
						written += sep + rest
					}
				}
				if written == number && sep != " " {
					continue
				}
				for i, before := range let {
					// Unbroken, it may be what a ticket is numbered.
					if before == "ticket " && written == number {
						continue
					}
					text := before + written + " " + let[len(let)-1-i]
					if ScreenAbout(text, 500, false) == nil {
						t.Errorf("%q was let through", text)
					}
				}
			}
		}
	}
}

// A phone number is found as each country writes one, however its groups are set
// apart, with its country's code and without, and with a time after it.
func TestAPhoneNumberIsFoundAsCountriesWriteIt(t *testing.T) {
	t.Parallel()
	for _, number := range []string{
		"+1 212 555 0123", "+1 212 55 51 234", "+31 6 12 34 56 78", "+32 2 123 45 67", "+33 6 12 34 56 78", "+34 91 123 45 67", "+39 06 1234 5678",
		"+41 79 123 45 67", "+44 7700 900123", "+44 20 7946 0958", "+45 12 34 56 78", "+46 70 123 45 67", "+47 22 12 34 56", "+48 22 123 45 67",
		"+49 170 1234567", "+55 11 91234 5678", "+61 412 345 678", "+65 8123 4567", "+81 90 1234 5678", "+91 98765 43210", "+91 98 76 54 32 10",
		"+971 50 123 4567", "0212 555 01 23", "06 12 34 56 78", "079 123 45 67", "98 76 54 32 10", "192 555 0123 45",
	} {
		groups := strings.Split(number, " ")
		for _, code := range []string{" ", "-", ".", "/", " (0)", ""} {
			for _, sep := range []string{" ", "-", ".", "/", " - ", ""} {
				for last := range len(groups) - 1 {
					// The last groups may be set apart as the first are.
					rest := strings.Join(groups[1:len(groups)-last], sep) + strings.Repeat(" ", min(last, 1)) + strings.Join(groups[len(groups)-last:], " ")
					written := groups[0] + code + rest
					for _, text := range []string{written, "call " + written + ".", "mobile " + written + " 09:00-17:00", "desk 12, " + written} {
						if ScreenAbout(text, 500, false) == nil {
							t.Errorf("%q was let through", text)
						}
					}
				}
			}
		}
	}
}

// The facts people do say of themselves and each other pass, numbers and all.
func TestOrdinaryFactsAreNotPhoneNumbers(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"works UTC+1 09:00-17:00", "works 09:00-17:00 (UTC+05:30)", "works CET (UTC+1) 09:00-17:00", "is around 10:30 - 19:30 +05:30", "desk 12 09:00-17:00",
		"room 204 09:00 - 17:00", "extension 4021 09:05-17:05", "in since 2019 09:00-17:00", "works 09:00-17:00 24/7", "works 09:00-12:00,13:00-17:30 since 2019",
		"works 9.00-12.00 13.00-17.30", "works 10-13, 14-19 from Monday", "meets 24 December 2026 10:00-11:00", "meets December 24 2026 10:00",
		"on call December 24, 2026 09:00-17:00", "away 24.12.-31.12.2026", "away 24-31.12.2026", "away 24.\u201331.12.2026", "away 24/12-31/12/2026",
		"away 24.12.2026 - 04.01.2027", "back 2026-12-24 10:30, away again 2027-01-04 10:30", "grew MRR +12,000,000", "looks after 192.168.10.0/24 and 10.0.12.0/22",
		"runs the database at 192.168.100.200:5432", "reviews #503 #504 #505 #507", "owns PROJ-12345 and PROJ-67890", "keeps v1.27.3 and v10.20.30",
		"works 9.00 - 12.00 13.00 - 17.30", "away 24.12-31.12.2026", "owns 10.0.0.0/8 and 192.168.0.0/16", "runs 192.168.100.200 09:00-17:00", "VLAN 20 10.0.20.0/24",
		"grew ARR +$12,000,000", "grew ARR +€10,500,000", "raised +₹1,00,00,000", "grew MRR +1,200,000,000", "grew MRR by +12 000 000 EUR",
		"knows C++ (2015-2019)", "knows C++, 2015 - 2019", "uses C++; 20261224 build", "writes C++20 since 2019",
		"approves 5,000 to 10,000,000 €", "approves up to 12 000 000 € in 2026", "covers Q1 2026 - Q4 2027", "audits 2024, 2025, 2026", "runs 3 teams, 45 people, 12 countries",
	} {
		if err := ScreenAbout(text, 500, false); err != nil {
			t.Errorf("%q = %v, want it let through", text, err)
		}
	}
}

// What is said of someone holds no way to reach them; a date, an amount and an
// id are not one.
func TestNoWayToReachSomeonePasses(t *testing.T) {
	t.Parallel()
	for text, ok := range map[string]bool{
		"approves payouts over 5,000,000 €": true, "back from leave on 2027-01-04": true, "on leave 2026-12-24 to 2027-01-04": true,
		"owns PROJ-12345 and room 4.12": true, "approves up to 1 500 000 000 €": true, "works 09:00 to 17:30": true, "back on 2026-12-24 10:30": true, "": true,
		"approves up to 10 000 000 000 EUR": true, "approves up to EUR 10.000.000.000": true, "approves up to ₹ 1,00,00,00,000": true, "owns ticket 1234567890": true,
		"owns invoice no. 1234567890": true, "looks after 7b2c1a90-1234-5678-9012-345678901234": true, "away 24.12.2026-04.01.2027": true, "away 24/12/2026 to 4/1/2027": true,
		"call 0170/1234567": false, "call 98765\u201343210": false, "call 0170 123 4567, not 50 €": false, "dollars: call 9876543210": false,
		"pays 50 € to 98765 43210": false, "away 24.12.2026, then 98765 43210": false,
		"raj@acme.test": false, "call +49 170 1234567": false, "call +1 (415) 555-0100": false, "call 98765 43210": false,
		"call 9876543210": false, "call (415) 555-0100": false, "call 415.555.0100": false,
		// A number beside a currency, or after what is numbered, is still one.
		"call 0612.34.56.78": false, "call 0612.11.12.13": false, "€ 98765 43210": false, "€ 98765-43210": false, "98765 - 43210 €": false, "call +33 612 345 678 €": false,
		"EUR 500 9876543210": false, "100 € 98765 43210 €": false, "call 9876543210 dollars": false, "0 612 345 678 900 €": false, "98.765.432.10 €": false,
		"order 9876543210": false, "for any issue 9876543210": false, "contract 98765 43210": false, "ticket 98765 43210": false, "invoice 12 9876543210": false,
		"call 020 - 7946 0958": false, "call (040) - 12345678": false,
		// However its digits, its spaces and its dashes are written.
		"call 98765  43210": false, "call 98765\u00a043210": false, "call 98765,43210": false, "call 98765_43210": false, "call 98765\u200b43210": false,
		"call 98765--43210": false, "call 98765\uff0f43210": false, "€ 98765--43210": false, "call 98765 \u2212 43210": false, "call \uff19\uff18\uff17\uff16\uff15 43210": false,
		"call \u096f\u096e\u096d\u096c\u096b\u096a\u0969\u0968\u0967\u0966": false, "call (415) (555) 0100": false, "call 9 876 543 210": false,
		"call 98765 . 43210": false, "call 98765\u00b743210": false, "call 98765 ~~ 43210": false, "call 9 8 7 6 5 4 3 2 1 0": false, "call 98765:43210": false,
		"call 98765\ufe0f43210": false, "call 98765\u034f43210": false, "call 98765\u316443210": false, "call + 1 234 5678": false, "desk 5 +1 234 5678": false, "call +1 234 5678 + 5": false, "call \uff0b1 234 5678": false,
		"call 709810.2014.9.6": false, "call 98-12.12.2026-765": false, "back (2026-12-24, 10:30)": true, "until:2026-12-24 10:30": true, "away 2026-12-24/2027-01-04 10:30": true,
		"call 98765 09:00 43210": false, "call 98765 UTC+1 43210": false, "call 98765 2026-12-24 43210": false, "+1 09:00-17:00 234 5678": false,
		"call UTC+49 170 12345": false, "call 06.12-13.45 16.17": false, "+(31) 612 34 56": false, "+45.12.34.56/78": false, "call tel++31612345": false, "call tel+31612345": false, "+31 612 345 678 €": false, "call +31,612,345": false, "call 98765-12.12.2026": false, "call 044.123.45.67.8": false,
		// What is before or after one does not cut it short.
		"gate 5 06 12 34 56 78": false, "call 1 98 76 54 32 10": false, "desk 3 98 76 54 32 10": false, "call 98765 43210 1234567 1234567": false,
		"09:00-17:30 98765 43210": false, "call 06:12:34:56:78": false, "€ 1,000,000,000 98765 43210": false, "ticket 1234567890 98765": false,
		"works 09:00-12:00 13:00-17:30": true, "audits 2024, 2025, 2026": true, "rooms 101, 102, 103, 104": true, "up 1 234 567 since": true,
		"away \u0968\u096a.\u0967\u0968.\u0968\u0966\u0968\u096c-\u0966\u096a.\u0966\u0967.\u0968\u0966\u0968\u096d": true,
		"approves up to 1,00,00,00,000 INR": true, "approves up to $10,000,000,000.50": true, "approves EUR 10.000.000.000, 5 a day": true,
		"looks after 1,234,567,890 rows": true, "rooms 101, 102, 103 and 104": true, "back \u0968\u0966\u0968\u096c-\u0967\u0968-\u0968\u096a": true,
		"approves up to 10\u202f000\u202f000\u202f000\u00a0€": true, "invoice 2026-000123": false, "invoice 2026000123": true,
		"owns order 4521": true, "approves up to € 1,234.56": true, "approves 50.000-100.000 €": true, "approves € 50 000 \u2013 100 000": true,
		// Nor does an id it is joined to, a "++" that is no language's, or what is numbered.
		"+41791234567;id=123e4567-e89b-12d3-a456-426614174000": false, "0612345678=123e4567-e89b-12d3-a456-426614174000": false,
		"123e4567-e89b-12d3-a456-426614174000/0612345678": false, "call 06 12 123e4567-e89b-12d3-a456-426614174000 34 56 78": false,
		"runs id=123e4567-e89b-12d3-a456-426614174000": true, "runs 123e4567-e89b-12d3-a456-426614174000,223e4567-e89b-12d3-a456-426614174000": true,
		"mobile++ 41 79 12 34": false, "tel++ 31612345": false, "knows G++ (2015-2019)": true,
		"ticket +41791234000": false, "invoice number +41791234000": false,
		"ticket 4521 2026-12-24": true, "away 12/24/2026 10:30": true, "works 9 - 17, Mon - Fri": true, "approves up to 500000000 €": true,
	} {
		err := ScreenAbout(text, 500, text == "")
		if ok != (err == nil) {
			t.Errorf("%q = %v, want let through: %t", text, err, ok)
		}
	}
	if err := ScreenAbout(strings.Repeat("a", 201), 500, false); err == nil {
		t.Error("201 characters were let through")
	}
	if err := ScreenAbout(strings.Repeat("a", 101), 100, false); err == nil {
		t.Error("a team's own most was not held to")
	}
	if err := ScreenAbout("password: hunter2!", 500, false); err == nil {
		t.Error("a password was let through")
	}
}
