package templates

import (
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/config"
)

func TestSettingsSectionsMergeLateKeys(t *testing.T) {
	got := SettingsSections([]config.Setting{{Key: "server.addr"}, {Key: "auth.type"}, {Key: "server.trusted_proxies"},
		{Key: "entrypoints[0]"}})
	if len(got) != 3 || got[0].Name != "server" || len(got[0].Settings) != 2 || got[2].Name != "entrypoints" {
		t.Errorf("sections = %+v", got)
	}
}
