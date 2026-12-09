package templates

import (
	"context"
	"strings"
	"testing"

	"github.com/bloomyindev/ilots-manager/internal/services/entrypoints"
)

func renderAddresses(t *testing.T, addrs ...entrypoints.Address) string {
	t.Helper()
	var b strings.Builder
	if err := addressList(addrs).Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestAddressListWarnsAboutPlainOnlyNextToEncrypted(t *testing.T) {
	tls := entrypoints.Address{Label: "Hostname", Value: "wss://abc.ap.test:443", Encrypted: true}
	plain := entrypoints.Address{Label: "Pool", Value: "ap.test:38281"}

	both := renderAddresses(t, tls, plain)
	for _, want := range []string{"Hostname", "Pool", `data-copy="wss://abc.ap.test:443"`, "Unencrypted"} {
		if !strings.Contains(both, want) {
			t.Errorf("missing %q in %s", want, both)
		}
	}
	if alone := renderAddresses(t, plain); strings.Contains(alone, "Unencrypted") {
		t.Errorf("warning with no encrypted choice: %s", alone)
	}
}
