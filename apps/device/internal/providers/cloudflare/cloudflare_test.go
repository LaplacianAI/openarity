package cloudflare

import (
	"fmt"
	"testing"

	"github.com/LaplacianAI/openarity/apps/device/internal/providers/check"
)

func TestCloudflare(t *testing.T) {
	t.Parallel()
	check.Model(t, check.Server{
		Provider: Provider, Path: "/client/v4/accounts/ab12/ai/run/@cf/cloudflare/a-model", Header: "Authorization: Bearer ", Account: "ab12",
		Decides: func(yes float64) string {
			return fmt.Sprintf(`{"success":true,"result":{"answers":{"q":{"type":"noul","noul":%v}}}}`, yes)
		},
	})
}
