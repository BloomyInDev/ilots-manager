package apexport

import (
	"context"
	"os"
	"testing"
)

// testExporter runs against the repo's own Archipelago; `make archipelago` sets it up.
func testExporter(t *testing.T) Exporter {
	t.Helper()
	e := Exporter{Python: "../../../third_party/.venv/bin/python", Archipelago: "../../../third_party/archipelago"}
	if _, err := os.Stat(e.Python); err != nil {
		t.Skip("no Archipelago venv; run make archipelago")
	}
	return e
}

func TestMultidata(t *testing.T) {
	md, err := testExporter(t).Multidata(context.Background(), "testdata/checksfinder-2p.zip")
	if err != nil {
		t.Fatal(err)
	}
	if md.VersionString() != "0.6.8" || len(md.Slots) != 2 || md.Slots[0].Name != "Alice" {
		t.Errorf("version %s, slots %+v", md.VersionString(), md.Slots)
	}
	if len(md.Locations["1"]) == 0 || len(md.Games["ChecksFinder"].Locations) == 0 {
		t.Errorf("missing placements or names: %d locations, games %v", len(md.Locations["1"]), md.Games)
	}
}

func TestMultidataRejectsGarbage(t *testing.T) {
	if _, err := testExporter(t).Multidata(context.Background(), "apexport.go"); err == nil {
		t.Fatal("want an error for a file that is not a multiworld")
	}
}
