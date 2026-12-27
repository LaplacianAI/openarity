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

// DeviceProvider is the team's app channel: the computers its people linked.
const DeviceProvider = "device"

// ReadLive is whether a chat on provider is read on its stream as it is
// written, so nothing is posted to it: the dashboard's, and the app's. The
// SQL function read_live is the same rule; a test holds them together.
func ReadLive(provider string) bool {
	return provider == "dashboard" || provider == DeviceProvider
}
