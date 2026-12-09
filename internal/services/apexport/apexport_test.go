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
	if VersionString(md.ServerVersion) != "0.6.8" || len(md.MinimumServer) != 3 || md.TooNew() {
		t.Errorf("server %v, minimum %v", md.ServerVersion, md.MinimumServer)
	}
	if len(md.Locations["1"]) == 0 || len(md.Games["ChecksFinder"].Locations) == 0 {
		t.Errorf("missing placements or names: %d locations, games %v", len(md.Locations["1"]), md.Games)
	}
}

func TestCommands(t *testing.T) {
	cmds, err := testExporter(t).Commands(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	args := map[string]string{}
	for _, c := range cmds {
		args[c.Name] = c.Args
	}
	if len(cmds) < 10 || cmds[0].Name != "help" || args["getitem"] != "<item_name>" || args["hint"] != "[item_name]" ||
		args["players"] != "" {
		t.Errorf("commands %+v", cmds)
	}
}

func TestVersion(t *testing.T) {
	v, err := testExporter(t).Version(context.Background())
	if err != nil || VersionString(v) != "0.6.8" {
		t.Errorf("version %v, err %v", v, err)
	}
}

func TestTooNew(t *testing.T) {
	md := Multidata{MinimumServer: []int{0, 7, 0}, ServerVersion: []int{0, 6, 8}}
	if !md.TooNew() {
		t.Error("a seed needing 0.7.0 fits a 0.6.8 server")
	}
	md.MinimumServer = []int{0, 6, 8}
	if md.TooNew() {
		t.Error("a seed needing 0.6.8 does not fit a 0.6.8 server")
	}
}

func TestMultidataRejectsGarbage(t *testing.T) {
	if _, err := testExporter(t).Multidata(context.Background(), "apexport.go"); err == nil {
		t.Fatal("want an error for a file that is not a multiworld")
	}
}

func TestSave(t *testing.T) {
	// Alice checked two locations and hinted a third; Bob reached his goal, which released the rest.
	sv, err := testExporter(t).Save(context.Background(), "testdata/checksfinder-2p.apsave")
	if err != nil {
		t.Fatal(err)
	}
	if len(sv.LocationChecks["2"]) != 25 || len(sv.LocationChecks["1"]) == 0 {
		t.Errorf("location checks %v", sv.LocationChecks)
	}
	if sv.ClientStatus["2"] != 30 {
		t.Errorf("Bob's status = %d, want goal (30)", sv.ClientStatus["2"])
	}
	if h := sv.Hints["1"]; len(h) != 1 || h[0].Location != 81002 || h[0].Found {
		t.Errorf("Alice's hints %+v", h)
	}
	if len(sv.ReceivedItems["1"]) == 0 || sv.LastActivity["1"] == 0 {
		t.Errorf("received %v, activity %v", sv.ReceivedItems, sv.LastActivity)
	}
}
