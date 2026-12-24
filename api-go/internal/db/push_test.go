package db

import "testing"

func TestAPhoneBelongsToWhoeverTurnedItOnLast(t *testing.T) {
	_, s := accessFixture(t)
	st, phone := &Push{DB: s.conn}, "https://web.push.apple.com/a"
	has := func(uid int, week string) bool {
		subs, err := st.PushSubscriptions(uid)
		return err == nil && len(subs) == 1 && subs[0].Endpoint == phone && subs[0].ReportedWeek == week
	}
	if st.SavePushSubscription(1, phone, "Asia/Tokyo") != nil || st.MarkReported(1, phone, "2026-12-13") != nil || !has(1, "2026-12-13") {
		t.Error("not kept")
	}
	if s.Users()[0].Timezone != "Asia/Tokyo" || s.Users()[1].Timezone == "Asia/Tokyo" {
		t.Error("the wrong time zone changed")
	}
	if st.SavePushSubscription(2, phone, "UTC") != nil || has(1, "2026-12-13") || !has(2, "") {
		t.Error("not handed over")
	}
	if st.DeletePushSubscription(1, phone) != nil || !has(2, "") {
		t.Error("deleted by someone else")
	}
	if s.Auth().SetActive(t.Context(), 2, false) != nil || has(2, "") {
		t.Error("a deactivated account still gets notifications")
	}
	first, _ := st.PushKey("one")
	if again, err := st.PushKey("two"); first != "one" || again != "one" || err != nil {
		t.Errorf("the signing key changed: %q, %q, %v", first, again, err)
	}
}
