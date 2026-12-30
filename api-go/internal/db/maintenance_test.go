package db

import (
	"reflect"
	"testing"
	"time"

	"workout-tracker/internal"
)

func TestMaintenanceIsKeptPerAthlete(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()
	st := &Maintenance{DB: s.conn}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	at := time.Date(2026, 5, 1, 8, 0, 0, 0, time.UTC)
	m := internal.MaintenanceItem{ID: 3, Name: "Chain", Notes: "wax", Measure: "distance", Every: 241401.6, GearID: "b", Indoor: true, Since: at}
	must(st.SaveMaintenanceItem(1, m))
	must(st.SaveMaintenanceItem(2, m))
	m.Name, m.Indoor = "Chain and cassette", false
	must(st.SaveMaintenanceItem(1, m))
	must(st.MarkMaintenanceNotified(1, 3, &at))
	items, err := st.MaintenanceItems(1)
	must(err)
	if len(items) != 1 || items[0].NotifiedAt == nil || !items[0].Since.Equal(at) {
		t.Fatalf("%+v", items)
	}
	got := items[0]
	got.NotifiedAt, got.Since = nil, at
	if got != m {
		t.Errorf("got %+v, want %+v", got, m)
	}
	if theirs, _ := st.MaintenanceItems(2); len(theirs) != 1 || theirs[0].Name != "Chain" || theirs[0].NotifiedAt != nil {
		t.Errorf("the other athlete's changed: %+v", theirs)
	}

	must(st.AddMaintenanceDone(1, internal.MaintenanceDone{ID: 10, ItemID: 3, At: at, Used: 5}))
	must(st.AddMaintenanceDone(1, internal.MaintenanceDone{ID: 11, ItemID: 3, At: at.Add(time.Hour), Used: 6}))
	must(st.AddMaintenanceDone(1, internal.MaintenanceDone{ID: 12, ItemID: 3, At: at.Add(2 * time.Hour), Used: 7}))
	must(st.DeleteMaintenanceDone(1, 12))
	if h, err := st.MaintenanceHistory(1); err != nil || len(h) != 2 || h[0].ID != 11 || h[0].Used != 6 {
		t.Errorf("newest first: %+v, %v", h, err)
	}
	must(st.DeleteMaintenanceItem(1, 3))
	if h, _ := st.MaintenanceHistory(1); len(h) != 0 {
		t.Errorf("history left behind: %+v", h)
	}
}

func TestGearIsReplacedAndRetiredGearKeepsItsRides(t *testing.T) {
	s := testStore(t)
	s.SeedUsers()
	st := &Maintenance{DB: s.conn}
	for _, c := range []struct{ save, want []internal.Gear }{
		{[]internal.Gear{{ID: "a", Name: "Road", Kind: "Bike", Activities: []int64{1, 2}}, {ID: "b", Name: "Shoes", Activities: []int64{3}}},
			[]internal.Gear{{ID: "a", Name: "Road", Kind: "Bike", Activities: []int64{1, 2}}, {ID: "b", Name: "Shoes", Activities: []int64{3}}}},
		// A ride moved off the bike, one added, and the shoes deleted.
		{[]internal.Gear{{ID: "a", Name: "Road", Kind: "Bike", Activities: []int64{2, 4}}},
			[]internal.Gear{{ID: "a", Name: "Road", Kind: "Bike", Activities: []int64{2, 4}}}},
		{[]internal.Gear{{ID: "a", Name: "Old road", Kind: "Bike", Retired: true}},
			[]internal.Gear{{ID: "a", Name: "Old road", Kind: "Bike", Retired: true, Activities: []int64{2, 4}}}},
		{nil, nil},
	} {
		if err := st.SaveGear(1, c.save); err != nil {
			t.Fatal(err)
		}
		if got, err := st.Gear(1); err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("got %+v, want %+v (%v)", got, c.want, err)
		}
	}
}
