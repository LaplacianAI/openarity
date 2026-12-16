package gateway

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Which providers have no bots is said in Go (HasBots) and in the migrations
// that made and moved bots, as SQL literals: the two lists are one list.
func TestTheProvidersWithoutBotsAreTheMigrations(t *testing.T) {
	t.Parallel()

	for _, p := range []string{"custom", "dashboard"} {
		if HasBots(p) {
			t.Errorf("HasBots(%q) = true; the migrations give it no bot", p)
		}
	}
	for _, p := range []string{"slack", "telegram", "whatsapp"} {
		if !HasBots(p) {
			t.Errorf("HasBots(%q) = false; the migrations give it a bot", p)
		}
	}
	for _, name := range []string{"20261231093000_channel_bots.sql", "20261231093300_bot_settings.sql"} {
		raw, err := os.ReadFile(filepath.Join("..", "store", "migrations", name))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(raw), "provider NOT IN ('custom', 'dashboard')") {
			t.Errorf("%s no longer names custom and dashboard as the providers without bots", name)
		}
	}
}
