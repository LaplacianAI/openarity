package teams

import (
	"net/http"
	"strings"
	"testing"

	"github.com/LaplacianAI/openarity/apps/cli/internal/clitest"
)

func TestSettingsSetSendsTheRoomImage(t *testing.T) {
	script := settingsRoutes(t, daytonaSaved, http.StatusOK)
	if _, err := clitest.Execute(t, commands, "teams", "settings", "set", teamID, "--room-image", "standard"); err != nil {
		t.Fatal(err)
	}
	s := sandbox(t, put(t, script))
	if s["room_image"] != "standard" || s["provider"] != "daytona" {
		t.Fatalf("sandbox = %v", s)
	}
}

// Left out, the image is not sent, so the brain keeps the stored one.
func TestSettingsSetLeavesTheRoomImageOutUnlessNamed(t *testing.T) {
	script := settingsRoutes(t, daytonaSaved, http.StatusOK)
	if _, err := clitest.Execute(t, commands, "teams", "settings", "set", teamID, "--keep-stopped-hours", "48"); err != nil {
		t.Fatal(err)
	}
	if v, ok := sandbox(t, put(t, script))["room_image"]; ok {
		t.Fatalf("room_image = %v was sent, though no flag named it", v)
	}
}

func TestSettingsSetRefusesAnUnknownRoomImage(t *testing.T) {
	settingsRoutes(t, daytonaSaved, http.StatusOK)
	_, err := clitest.Execute(t, commands, "teams", "settings", "set", teamID, "--room-image", "gpu")
	if err == nil || !strings.Contains(err.Error(), "--room-image is lite or standard") {
		t.Fatalf("err = %v", err)
	}
}
