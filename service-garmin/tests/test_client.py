"""Post-login path tests.

These exist because a real bug shipped here: the code called `api.garth`, an
attribute that does not exist. Login with wrong credentials never reaches that
line, so the failure only appeared once someone tried real ones.

Faking an authenticated client exercises every attribute access that only
happens after a successful login, without needing credentials.
"""

import time
from datetime import date, timedelta
from unittest.mock import MagicMock

import pytest

from app import client as client_module
from app.client import GarminClient


@pytest.fixture
def client() -> GarminClient:
    # Sessions are per user; user 1 is arbitrary here.
    c = GarminClient(user_id=1)
    api = MagicMock()
    api.display_name = "test_user"
    api.full_name = "Test User"
    tok = MagicMock()
    tok.expires_at = 1800000000
    api.client.oauth2_token = tok
    c.api = api
    c.username = "test_user"
    return c


def test_token_status_reads_the_real_attributes(client):
    st = client.token_status()
    assert st["authenticated"] is True
    assert st["username"] == "test_user"
    assert st["expires_at"], "token expiry should resolve"


def test_token_status_survives_a_missing_expiry(client):
    # Expiry is informational; its absence must not fail the whole call.
    client.api.client.oauth2_token = None
    st = client.token_status()
    assert st["authenticated"] is True
    assert st["expires_at"] is None


def test_activities_are_normalised(client):
    client.api.get_activities.return_value = [{
        "activityId": 111, "activityName": "Morning Run",
        "activityType": {"typeKey": "running"},
        "startTimeLocal": "2026-09-01T06:10:00",
        "duration": 3000, "distance": 8000.0, "elevationGain": 60.0,
        "averageHR": 140, "maxHR": 165,
    }]
    a = client.activities(0, 10)[0]
    assert a["sport"] == "run"
    assert a["garmin_activity_id"] == 111
    assert a["duration_s"] == 3000


def test_unknown_sport_becomes_other_rather_than_being_dropped(client):
    client.api.get_activities.return_value = [{
        "activityId": 1, "activityType": {"typeKey": "kitesurfing"},
        "startTimeLocal": "2026-09-01T06:00:00", "duration": 1800,
    }]
    acts = client.activities()
    assert len(acts) == 1, "an unrecognised sport must still count toward fitness"
    assert acts[0]["sport"] == "other"


def test_easy_session_is_not_scored_as_hard(client):
    # The bug this guards: dividing by the session's own max HR made every
    # easy run look hard, because on an easy run the two are nearly equal.
    client.api.get_activities.return_value = [{
        "activityId": 1, "activityType": {"typeKey": "running"},
        "startTimeLocal": "2026-09-01T06:00:00", "duration": 3600,
        "averageHR": 125, "maxHR": 138,
    }]
    assert client.activities()[0]["intensity"] == "easy"


def test_rest_sets_are_excluded(client):
    client.api.get_activity_exercise_sets.return_value = {"exerciseSets": [
        {"setType": "ACTIVE", "repetitionCount": 8, "weight": 61000,
         "exercises": [{"name": "BARBELL_BENCH_PRESS"}]},
        {"setType": "REST", "duration": 90},
    ]}
    sets = client.strength_sets(111)
    assert len(sets) == 1, "rest sets carry no information"
    assert sets[0]["weight_kg"] == 61.0, "grams should convert to kilograms"
    assert sets[0]["exercise"] == "Barbell Bench Press"


def test_an_older_sessions_sets_are_read_once_a_day_and_a_recent_ones_every_time(client, monkeypatch):
    now = [time.time()]
    monkeypatch.setattr(client_module.time, "time", lambda: now[0])
    monkeypatch.setattr(client_module.time, "sleep", lambda s: now.__setitem__(0, now[0] + s))
    reads = []

    def sets_of(aid):
        reads.append(aid)
        return {"exerciseSets": [{"setType": "ACTIVE", "repetitionCount": 5, "weight": 60000}]}

    client.api.get_activity_exercise_sets.side_effect = sets_of
    today = date.today()

    def sync():
        reads.clear()
        acts = [{"sport": "strength", "garmin_activity_id": aid, "start_time": f"{day.isoformat()}T18:00:00"}
                for aid, day in ((1, today), (2, today - timedelta(days=40)))]
        acts.append({"sport": "run", "garmin_activity_id": 3, "start_time": f"{today.isoformat()}T06:00:00"})
        return [client.add_sets(a, days=3).get("strength_sets") for a in acts]

    first = sync()
    assert reads == [1, 2] and first[0] and first[1] and first[2] is None
    now[0] += 3600
    assert sync() == first and reads == [1], "an hour later the old session is not read again"
    now[0] += 23 * 3600
    assert sync() == first and reads == [1, 2], "a correction to an old session arrives within a day"


def test_sets_that_could_not_be_read_do_not_replace_the_ones_that_were(client, monkeypatch):
    monkeypatch.setattr(client_module, "MIN_REQUEST_INTERVAL_S", 0)
    lift = {"sport": "strength", "garmin_activity_id": 1, "start_time": f"{date.today().isoformat()}T18:00:00"}
    client.api.get_activity_exercise_sets.side_effect = RuntimeError("503")
    assert "strength_sets" not in client.add_sets(dict(lift), days=3)
    client.api.get_activity_exercise_sets.side_effect = None
    client.api.get_activity_exercise_sets.return_value = {"exerciseSets": [{"setType": "ACTIVE", "repetitionCount": 5}]}
    sets = client.add_sets(dict(lift), days=3)["strength_sets"]
    client.api.get_activity_exercise_sets.side_effect = RuntimeError("503")
    assert client.add_sets(dict(lift), days=3)["strength_sets"] == sets


def test_laps_keep_what_a_set_is_compared_on(client):
    # Not captured from a live answer, unlike the ones below: the names are
    # those Garmin Connect's own splits page uses.
    client.api.get_activity_splits.return_value = {"activityId": 1, "lapDTOs": [
        {"lapIndex": 1, "duration": 300.04, "distance": 1125.3, "averageHR": 164.0,
         "averagePower": 288.0, "intensityType": "INTERVAL"},
        {"lapIndex": 2, "duration": 20.0, "intensityType": "REST"},
        {"lapIndex": 3, "duration": None},
    ]}
    assert client.laps(1) == [
        {"duration_s": 300.0, "distance_m": 1125.3, "avg_hr": 164, "avg_power": 288, "kind": "interval"},
        {"duration_s": 20.0, "distance_m": 0.0, "avg_hr": 0, "avg_power": 0, "kind": "rest"}]
    client.api.get_activity_splits.return_value = None
    assert client.laps(1) == []


def test_gear_comes_with_the_activities_it_was_used_on(client):
    # Not captured from a live answer: the names are those Garmin Connect's own
    # gear page and the library's demo use.
    client.api.get_device_last_used.return_value = {"userProfileNumber": 77}
    client.api.get_gear.return_value = [
        {"uuid": "b1", "displayName": "Road bike", "gearTypeName": "Bike", "gearStatusName": "active"},
        {"uuid": "s1", "displayName": None, "customMakeModel": "Old shoes", "gearTypeName": "Shoes", "gearStatusName": "retired"},
        {"displayName": "no id"},
    ]
    client.api.get_gear_activities.return_value = [{"activityId": 5}, {"activityId": 6}, {}]
    assert client.gear() == [
        {"id": "b1", "name": "Road bike", "kind": "Bike", "retired": False, "activities": [5, 6]},
        {"id": "s1", "name": "Old shoes", "kind": "Shoes", "retired": True, "activities": None}]
    client.api.get_gear.assert_called_with(77)
    client.api.get_gear_activities.assert_called_once_with("b1")


def test_gear_without_a_device_uses_the_profile(client):
    client.api.get_device_last_used.side_effect = ValueError("none")
    client.api.get_user_profile.return_value = {"id": 88}
    client.api.get_gear.return_value = None
    assert client.gear() == []
    client.api.get_gear.assert_called_with(88)


def test_a_recording_is_read_by_name_and_skips_a_stopped_timer(client):
    # The positions differ between devices. The names are those the library
    # documents, not captured from a live answer.
    keys = ["directHeartRate", "sumDistance", "sumDuration", "directPower"]
    client.api.get_activity_details.return_value = {
        "metricDescriptors": [{"metricsIndex": i, "key": k} for i, k in enumerate(keys)],
        "activityDetailMetrics": [{"metrics": m} for m in (
            [120.0, 0.0, 0.0, None], [None, 7.04, 2.0, 210.0], [130.0, 7.1, 2.0, 0.0],
            [131.0, None, 4.0, 220.0], [131.0, 9.0, None, 0.0])]}
    assert client.recording(1) == {"t": [0.0, 2.0, 4.0], "d": [0.0, 7.0, 7.0], "hr": [120, 0, 131], "w": [0, 210, 220]}
    client.api.get_activity_details.return_value = None
    assert client.recording(1)["t"] == []


# These fixtures are the SHAPE GARMIN ACTUALLY RETURNS, captured from live
# responses. The previous version of these tests used invented field names and
# passed happily while the real sync returned zeros for everything — which is
# the failure mode a test with made-up fixtures is guaranteed to miss.
REAL_SLEEP_ROW = {
    "calendarDate": "2026-09-01",
    "values": {
        "totalSleepTimeInSeconds": 27060,   # not "sleepTimeSeconds"
        "sleepScore": 87,                   # numeric, inside "values"
        "sleepScoreQuality": "GOOD",
        "restingHeartRate": 53,
        "avgOvernightHrv": 78.0,
        "respiration": 13.74,
    },
}
REAL_RHR_ROW = {"calendarDate": "2026-09-01", "value": 66.0}  # not "restingHeartRate"


def test_daily_metrics_read_the_real_sleep_fields(client):
    client.api.get_sleep_daily.return_value = [REAL_SLEEP_ROW]
    client.api.get_rhr_daily.return_value = []
    client.api.get_hrv_data_range.return_value = None
    client.api.get_body_battery.return_value = []
    client.api.get_stats.return_value = {}

    row = next(r for r in client.daily_metrics(3) if r["date"] == "2026-09-01")
    assert row["sleep_h"] == 7.5, "totalSleepTimeInSeconds should convert to hours"
    assert row["sleep_score"] == 87
    # Sleep carries resting HR and overnight HRV too; use them.
    assert row["resting_hr"] == 53
    assert row["hrv_ms"] == 78


def test_resting_hr_endpoint_uses_value_key(client):
    client.api.get_sleep_daily.return_value = []
    client.api.get_rhr_daily.return_value = [REAL_RHR_ROW]
    client.api.get_hrv_data_range.return_value = None
    client.api.get_body_battery.return_value = []
    client.api.get_stats.return_value = {}

    row = next(r for r in client.daily_metrics(3) if r["date"] == "2026-09-01")
    assert row["resting_hr"] == 66


def test_body_battery_is_chunked_under_the_range_limit(client):
    # Garmin rejects ranges over 30 days with a 400.
    client.api.get_sleep_daily.return_value = []
    client.api.get_rhr_daily.return_value = []
    client.api.get_hrv_data_range.return_value = None
    client.api.get_body_battery.return_value = []
    client.api.get_stats.return_value = {}

    client.daily_metrics(90)
    for call in client.api.get_body_battery.call_args_list:
        start, end = call.args
        span = (date.fromisoformat(end) - date.fromisoformat(start)).days
        assert span <= 30, f"requested a {span}-day range; Garmin caps this at 30"


def test_stress_comes_from_the_daily_summary(client):
    client.api.get_sleep_daily.return_value = []
    client.api.get_rhr_daily.return_value = []
    client.api.get_hrv_data_range.return_value = None
    client.api.get_body_battery.return_value = []
    client.api.get_stats.return_value = {
        "averageStressLevel": 28, "bodyBatteryHighestValue": 82,
        "restingHeartRate": 53,
    }
    rows = client.daily_metrics(3)
    assert rows, "no rows returned"
    assert any(r.get("stress_avg") == 28 for r in rows)
    assert any(r.get("body_battery_high") == 82 for r in rows)


def test_calories_burned_come_from_the_daily_summary(client):
    client.api.get_sleep_daily.return_value = []
    client.api.get_rhr_daily.return_value = []
    client.api.get_hrv_data_range.return_value = None
    client.api.get_body_battery.return_value = []
    client.api.get_stats.return_value = {
        "totalKilocalories": 2744.6, "activeKilocalories": 912.0, "bmrKilocalories": 1832.0}
    rows = client.daily_metrics(3)
    assert {(r["total_kcal"], r["active_kcal"]) for r in rows} == {(2745, 912)}
    # A day without the watch has no figure, which is not the same as 0.
    client.api.get_stats.return_value = {"totalKilocalories": None, "averageStressLevel": 20}
    assert all("total_kcal" not in r for r in client.daily_metrics(3))


def test_one_failing_metric_does_not_lose_the_others(client):
    client.api.get_sleep_daily.return_value = [REAL_SLEEP_ROW]
    client.api.get_rhr_daily.side_effect = RuntimeError("endpoint changed")
    client.api.get_hrv_data_range.return_value = None
    client.api.get_body_battery.side_effect = RuntimeError("400 range too big")
    client.api.get_stats.return_value = {}

    row = next(r for r in client.daily_metrics(3) if r["date"] == "2026-09-01")
    assert row["sleep_h"] == 7.5, "a broken endpoint must not discard working ones"


def test_backfill_records_progress(client):
    client.api.get_activities_by_date.return_value = [{
        "activityId": 1, "activityType": {"typeKey": "running"},
        "startTimeLocal": "2026-08-01T06:00:00", "duration": 1800,
    }]
    got = list(client.backfill(years=1))
    assert got
    assert client.state.fetched == len(got)
    assert client.state.error is None
    assert client.state.running is False, "state must be cleared when finished"


# A race as Garmin gives it: one line in the list, and the legs only by id.
# Written from the documented shape, not captured from an account.
def _race(client, legs=None):
    def leg(i, kind, start, secs, metres, **more):
        return {"activityId": i, "activityName": f"Leg {i}", "activityTypeDTO": {"typeKey": kind},
                "summaryDTO": {"startTimeLocal": start, "duration": secs, "distance": metres, **more}}
    records = {
        900: {"activityId": 900, "metadataDTO": {"childIds": [901, 902, 903, 904, 905] if legs is None else legs}},
        901: leg(901, "open_water_swimming", "2026-10-04T07:00:00.0", 2100.5, 1900, averageHR=150),
        902: leg(902, "transition_v2", "2026-10-04T07:35:00.0", 240, 300),
        903: leg(903, "road_biking", "2026-10-04T07:39:00.0", 10200, 90000, averagePower=185.0),
        904: leg(904, "transition_v2", "2026-10-04T10:29:00.0", 180, 100),
        905: leg(905, "running", "2026-10-04T10:32:00.0", 7200, 21100),
    }
    client.api.get_activity.side_effect = lambda i: records[i]
    client.api.get_activities.return_value = [{
        "activityId": 900, "activityType": {"typeKey": "multi_sport"},
        "startTimeLocal": "2026-10-04 07:00:00", "duration": 19920}]
    return client.activities()[0]


def test_a_race_comes_with_its_legs_and_without_its_transitions(client):
    race = client.add_legs(_race(client))
    assert [(x["sport"], x["garmin_activity_id"]) for x in race["legs"]] == [
        ("swim", 901), ("bike", 903), ("run", 905)]
    swim, bike, _ = race["legs"]
    assert swim["start_time"] == "2026-10-04T07:00:00" and swim["duration_s"] == 2100
    assert swim["avg_hr"] == 150 and bike["avg_power"] == 185


def test_a_race_is_only_looked_up_once(client):
    race = _race(client)
    client.add_legs(race)
    calls = client.api.get_activity.call_count
    again = client.add_legs(client.activities()[0])
    assert client.api.get_activity.call_count == calls
    assert len(again["legs"]) == 3


def test_a_race_whose_legs_cannot_be_read_stays_whole_and_is_tried_again(client):
    race = _race(client)
    works = client.api.get_activity.side_effect
    client.api.get_activity.side_effect = RuntimeError("Garmin is down")
    assert "legs" not in client.add_legs(race)
    client.api.get_activity.side_effect = works
    assert len(client.add_legs(race)["legs"]) == 3


def test_a_race_that_names_no_legs_stays_whole(client):
    assert "legs" not in client.add_legs(_race(client, legs=[]))


def test_only_races_are_looked_up(client):
    run = {"garmin_activity_id": 5, "sub_sport": "running"}
    assert client.add_legs(run) == run
    client.api.get_activity.assert_not_called()


@pytest.mark.parametrize("kind,sport", [
    ("walking", "walk"), ("indoor_walking", "walk"), ("hiking", "hike"), ("rucking", "ruck")])
def test_a_walk_a_hike_and_a_ruck_are_told_apart(client, kind, sport):
    client.api.get_activities.return_value = [{
        "activityId": 1, "activityType": {"typeKey": kind},
        "startTimeLocal": "2026-09-01T06:00:00", "duration": 1800}]
    assert client.activities()[0]["sport"] == sport
