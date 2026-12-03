"""Post-login path tests.

These exist because a real bug shipped here: the code called `api.garth`, an
attribute that does not exist. Login with wrong credentials never reaches that
line, so the failure only appeared once someone tried real ones.

Faking an authenticated client exercises every attribute access that only
happens after a successful login, without needing credentials.
"""

from datetime import date
from unittest.mock import MagicMock

import pytest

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
