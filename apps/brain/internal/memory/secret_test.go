package memory

import "testing"

// Each shape of a secret is refused, and a fact that only mentions one is
// not.
func TestASecretsShapeIsFound(t *testing.T) {
	for _, text := range []string{
		"The key is sk-abcdefghijklmnopqrstuvwx.",
		"Billing uses sk_live_abcdefghijklmnop1234.",
		"AWS: AKIAABCDEFGHIJKLMNOP",
		"ghp_abcdefghijklmnopqrstuvwxyz0123456789",
		"xoxb-1234567890-abcdef",
		"AIzaSyA-abcdefghijklmnopqrstuvwxyz01234",
		"-----BEGIN OPENSSH PRIVATE KEY-----",
		"eyJhbGciOiJIUzI1.eyJzdWIiOiIxMjM0.SflKxwRJSMeKKF2QT4",
		"Authorization: Bearer abcdefghijklmnopqrstuvwxyz",
		"The DB is postgres://admin:pw@db.internal/app.",
		"The admin password=hunter2!",
		"password: hunter2!",
		`"pwd": "s3cretly"`,
	} {
		if LooksSecret(text) == "" {
			t.Errorf("%q was not taken for a secret", text)
		}
	}
	for _, text := range []string{
		"The password policy: rotate every 90 days.",
		"The password reset flow is under Settings.",
		"password: rotate it every quarter",
		"Docs live at https://docs.example.com/guide.",
		"Ask for a bearer token from the platform team.",
	} {
		if what := LooksSecret(text); what != "" {
			t.Errorf("%q was taken for %s", text, what)
		}
	}
}
