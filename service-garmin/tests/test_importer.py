"""File import tests — the fallback path that needs no authentication."""

import io
import zipfile

from app import importer

CSV = b"""Activity Type,Date,Title,Distance,Calories,Time,Avg HR,Max HR,Total Ascent
Running,2026-08-14 06:12:03,Morning Run,5.42,612,48:31,142,168,210
Cycling,2026-08-15 07:05:00,Canyon Ride,24.10,980,1:22:15,131,159,1840
"""


def test_csv_converts_imperial_display_units_to_metric():
    rows = importer.parse_csv(CSV)
    assert len(rows) == 2
    run = rows[0]
    # 5.42 miles stored as metres, since the app is metric internally.
    assert 8700 < run["distance_m"] < 8730
    assert 60 < run["elevation_gain_m"] < 68  # 210 ft
    assert run["duration_s"] == 48 * 60 + 31
    assert run["sport"] == "run"


def test_csv_parses_both_duration_formats():
    rows = importer.parse_csv(CSV)
    assert rows[0]["duration_s"] == 2911    # mm:ss
    assert rows[1]["duration_s"] == 4935    # h:mm:ss


def test_unparseable_rows_are_skipped_not_guessed():
    bad = b"Activity Type,Date,Time\nRunning,not-a-date,10:00\n"
    assert importer.parse_csv(bad) == []


def test_intensity_uses_assumed_max_not_session_max():
    # 142 avg on an easy run: session max is close to it, so dividing by
    # session max would wrongly score this hard.
    assert importer.infer_intensity({"avg_hr": 142, "max_hr": 150}) == "moderate"
    assert importer.infer_intensity({"avg_hr": 125, "max_hr": 138}) == "easy"
    assert importer.infer_intensity({"avg_hr": 172, "max_hr": 180}) == "max"


def test_intensity_falls_back_to_duration_without_hr():
    assert importer.infer_intensity({"duration_s": 7200}) == "easy"
    assert importer.infer_intensity({"duration_s": 1800}) == "moderate"


def test_zip_archive_is_walked():
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, "w") as z:
        z.writestr("activities.csv", CSV)
        z.writestr("__MACOSX/junk", b"ignore me")
    result = importer.parse_archive(buf.getvalue())
    assert result["csv_rows"] == 2
    assert len(result["activities"]) == 2


def test_a_triathlon_file_gives_each_leg_and_no_transitions(monkeypatch):
    from datetime import datetime, timezone

    class Msg:
        name = "session"

        def __init__(self, sport, hour, secs):
            self.f = {"sport": sport, "start_time": datetime(2026, 10, 4, hour, tzinfo=timezone.utc),
                      "total_timer_time": secs}

        def get_value(self, k):
            return self.f[k]

    frames = [Msg("swimming", 13, 2100), Msg("transition", 14, 240), Msg("cycling", 15, 10200),
              Msg("running", 18, 7200)]

    class Reader:
        def __init__(self, _): pass
        def __enter__(self): return iter(frames)
        def __exit__(self, *_): return False

    monkeypatch.setattr(importer.fitdecode, "FitReader", Reader)
    monkeypatch.setattr(importer.fitdecode, "FitDataMessage", Msg)
    assert [a["sport"] for a in importer.parse_fit(b"x")] == ["swim", "bike", "run"]
