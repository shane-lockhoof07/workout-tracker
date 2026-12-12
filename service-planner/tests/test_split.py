"""The split planner's replies can only name the week's own dates."""

from app import split


def test_dates_are_limited_to_the_week():
    s = split.adjust_schema({"days": ["2026-12-13 Sunday", "2026-12-14 Monday"]})
    dates = ["2026-12-13", "2026-12-14"]
    assert s["properties"]["free_days"]["items"]["enum"] == dates
    assert s["properties"]["moves"]["items"]["properties"]["to"]["enum"] == dates
    assert s["properties"]["day_limits"]["items"]["properties"]["date"]["enum"] == dates


def test_the_shared_schema_is_not_changed():
    split.adjust_schema({"days": ["2026-12-13 Sunday"]})
    assert "enum" not in split.ADJUST_SCHEMA["properties"]["free_days"]["items"]
