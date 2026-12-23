"""The split planner's replies can only name the week's own dates."""

from app import main, split


def test_dates_are_limited_to_the_week():
    s = split.adjust_schema({"days": ["2026-12-13 Sunday", "2026-12-14 Monday"]})
    dates = ["2026-12-13", "2026-12-14"]
    assert s["properties"]["free_days"]["items"]["enum"] == dates
    assert s["properties"]["moves"]["items"]["properties"]["to"]["enum"] == dates
    assert s["properties"]["add"]["items"]["properties"]["date"]["enum"] == dates
    assert s["properties"]["day_limits"]["items"]["properties"]["date"]["enum"] == dates


def test_the_shared_schema_is_not_changed():
    split.adjust_schema({"days": ["2026-12-13 Sunday"]})
    assert "enum" not in split.ADJUST_SCHEMA["properties"]["free_days"]["items"]


def test_picks_are_limited_to_the_menu():
    s = split.choose_schema({"sessions": [
        {"n": 1, "choices": [{"slot": "lower", "options": [{"id": "lower=goblet-squat"}, {"id": "lower=leg-press"}]}]},
        {"n": 2, "choices": [{"slot": "lower", "options": [{"id": "lower=leg-press"}]}]},
    ]})
    picks = s["properties"]["sessions"]["items"]["properties"]["picks"]
    assert picks["items"]["enum"] == ["lower=goblet-squat", "lower=leg-press"]
    assert "enum" not in split.CHOOSE_SCHEMA["properties"]["sessions"]["items"]["properties"]["picks"]["items"]


def test_a_change_inside_a_workout_is_read_then_picked():
    assert "change_workouts" in split.ADJUST_SCHEMA["required"]
    assert set(split.ADJUST_SCHEMA["required"]) == set(split.ADJUST_SCHEMA["properties"])
    assert any(getattr(r, "path", "") == "/repick" for r in main.app.routes)


def test_every_test_that_can_be_added_is_explained():
    tests = split.ADJUST_SCHEMA["properties"]["add"]["items"]["properties"]["test"]["enum"]
    assert tests == ["none", *split.TESTS]
    for t in tests:
        assert f"`{t}`" in split.ADJUST_SYSTEM


def test_the_reader_is_told_a_session_can_always_be_made_again():
    # On 2026-12-22 the model said it could not recreate a swim.
    assert "recreate" in split.ADJUST_SYSTEM
    assert "Never say you cannot create" in split.ADJUST_SYSTEM
