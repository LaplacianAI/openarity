package db

// HasBots is whether a channel of provider holds bots: every provider but
// custom, whose caller names the agent, and the dashboard, where a person
// picks it. A provider added later has bots unless it is added here. The
// one rule in Go, which the gateway, the API and the store read;
// TestTheMigrationsGiveBotsWhereTheGatewayLooksForThem holds the
// migrations' copy to it.
func HasBots(provider string) bool {
	return provider != "custom" && provider != "dashboard"
}
