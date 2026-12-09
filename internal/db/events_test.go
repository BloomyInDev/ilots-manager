package db

import (
	"testing"
	"time"

	"github.com/bloomyindev/ilots-manager/internal/models"
)

func TestEventsNewestAfter(t *testing.T) {
	database := openTest(t)
	if err := database.CreateRoom(testRoom("abc"), nil); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, typ := range []string{"Join", "ItemSend", "Chat", "Part"} {
		id, err := database.AddEvent(models.Event{RoomID: "abc", Time: time.UnixMilli(1_700_000_000_123), Type: typ,
			Payload: []byte(`{"cmd":"PrintJSON"}`)})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}

	got, err := database.Events("abc", 0, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Type != "Chat" || got[1].Type != "Part" {
		t.Fatalf("newest two = %+v", got)
	}
	if !got[0].Time.Equal(time.UnixMilli(1_700_000_000_123)) || string(got[0].Payload) != `{"cmd":"PrintJSON"}` {
		t.Errorf("event = %+v", got[0])
	}

	got, err = database.Events("abc", ids[2], 10)
	if err != nil || len(got) != 1 || got[0].Type != "Part" {
		t.Errorf("after %d = %+v, err %v", ids[2], got, err)
	}

	if err := database.DeleteRoom("abc"); err != nil {
		t.Fatal(err)
	}
	if got, _ := database.Events("abc", 0, 10); len(got) != 0 {
		t.Errorf("events outlived their room: %+v", got)
	}
}

func TestEventsAcrossRooms(t *testing.T) {
	database := openTest(t)
	for _, id := range []string{"abc", "def"} {
		if err := database.CreateRoom(testRoom(id), nil); err != nil {
			t.Fatal(err)
		}
	}
	old, recent := time.UnixMilli(1_700_000_000_000), time.UnixMilli(1_700_000_900_000)
	for _, ev := range []models.Event{{RoomID: "abc", Time: old, Type: "ObserverGap"},
		{RoomID: "abc", Time: recent, Type: "ObserverGap"}, {RoomID: "def", Time: recent, Type: "Chat"}} {
		ev.Payload = []byte("{}")
		if _, err := database.AddEvent(ev); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := database.RecentEvents(2); err != nil || len(got) != 2 || got[0].RoomID != "def" ||
		got[1].RoomID != "abc" || got[1].Type != "ObserverGap" {
		t.Errorf("recent = %+v, %v", got, err)
	}
	if last, err := database.LastEvents(); err != nil || len(last) != 2 || !last["abc"].Equal(recent) {
		t.Errorf("last = %v, %v", last, err)
	}
	if n, err := database.CountEvents("ObserverGap", recent); err != nil || len(n) != 1 || n["abc"] != 1 {
		t.Errorf("gaps = %v, %v", n, err)
	}
}
