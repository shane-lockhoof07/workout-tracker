package db

import (
	"testing"

	"workout-tracker/internal"
	"workout-tracker/internal/crypto"
)

func TestATopicIsTheAthletesOwnAndSurvivesANewMasterKey(t *testing.T) {
	_, s := accessFixture(t)
	st := &Notify{DB: s.conn}
	one := "1:" + crypto.NewKey()
	k1, _ := crypto.Parse(one)
	k2, _ := crypto.Parse(one + ",2:" + crypto.NewKey())
	sealed, _ := k1.Seal(internal.NotifyContext(1), "wkt-secret")
	if err := st.SaveNotifyTopic(1, sealed, "https://host/workouts/report", "Asia/Tokyo"); err != nil {
		t.Fatal(err)
	}
	if s.Users()[0].Timezone != "Asia/Tokyo" || s.Users()[1].Timezone == "Asia/Tokyo" {
		t.Error("the wrong time zone changed")
	}
	if got, err := st.NotifyTopic(2); got != nil || err != nil {
		t.Errorf("someone else's topic: %+v %v", got, err)
	}
	if n, err := st.Reencrypt(t.Context(), k2); n != 1 || err != nil {
		t.Fatalf("re-encrypted %d: %v", n, err)
	}
	if n, _ := st.Reencrypt(t.Context(), k2); n != 0 {
		t.Error("re-encrypted twice")
	}
	if st.MarkReported(1, "2026-12-13") != nil {
		t.Error("not marked")
	}
	got, err := st.NotifyTopic(1)
	if err != nil || got == nil || got.ReportedWeek != "2026-12-13" || got.Link != "https://host/workouts/report" || crypto.Version(got.Sealed) != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	if topic, _ := k2.Open(internal.NotifyContext(1), got.Sealed); topic != "wkt-secret" {
		t.Errorf("topic %q", topic)
	}
	if s.Auth().SetActive(t.Context(), 1, false) != nil {
		t.Fatal("not deactivated")
	}
	if got, _ := st.NotifyTopic(1); got != nil {
		t.Error("a deactivated account still gets notifications")
	}
	if st.DeleteNotifyTopic(1) != nil || s.Auth().SetActive(t.Context(), 1, true) != nil {
		t.Fatal("not deleted")
	}
	if got, _ := st.NotifyTopic(1); got != nil {
		t.Error("still there")
	}
}
