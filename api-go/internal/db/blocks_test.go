package db

import (
	"slices"
	"testing"

	"workout-tracker/internal"
)

func TestSettingBusyTimesReplacesOnlyThatPersons(t *testing.T) {
	s := testStore(t)
	b := func(uid, id int, date string) internal.CalendarBlock {
		return internal.CalendarBlock{ID: id, UserID: uid, Date: date, StartTime: "08:00", EndTime: "23:59", Busy: true, Label: "Busy"}
	}
	hers := []internal.CalendarBlock{b(2, 1, "2026-12-24")}
	mine := []internal.CalendarBlock{b(1, 1, "2026-12-26"), b(1, 2, "2026-12-27")}
	for uid, list := range map[int][][]internal.CalendarBlock{2: {hers}, 1: {{b(1, 1, "2026-12-25")}, mine}} {
		for _, bs := range list {
			if err := s.SetBlocks(uid, bs); err != nil {
				t.Fatal(err)
			}
		}
	}
	if !slices.Equal(s.Blocks(1), mine) || !slices.Equal(s.Blocks(2), hers) {
		t.Errorf("%+v\n%+v", s.Blocks(1), s.Blocks(2))
	}
	if err := s.SetBlocks(1, []internal.CalendarBlock{b(1, 1, "2026-12-28"), b(1, 1, "2026-12-29")}); err == nil {
		t.Error("a write that failed said it worked")
	}
	if !slices.Equal(s.Blocks(1), mine) {
		t.Error("a write that failed lost what was there")
	}
}
