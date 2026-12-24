"""The week prompt carries only the rules that apply to the athlete.

Irrelevant rules are the ones a small model misapplies — brick rules for a
lifter, shift rules for a desk worker — so the assembly is tested both ways:
a rule appears when its situation does, and is absent otherwise.
"""

from app import prompts, split


def names(brief):
    return prompts.week_system(brief)[1]


def test_core_and_rules_are_always_sent():
    got = names({})
    assert "core" in got and "rules" in got


def test_brick_only_for_multisport():
    assert "brick" not in names({"upcoming_events": [{"kind": "run"}]})
    assert "brick" in names({"upcoming_events": [{"kind": "triathlon_70.3"}]})
    assert "brick" in names({"event": {"kind": "triathlon_sprint"}})
    # A goal in the athlete's words counts too.
    assert "brick" in names({"goals": [{"name": "First Olympic triathlon"}]})


def test_shift_rules_only_with_shifts():
    assert "shifts" not in names({"days": [{"note": "no training time"}]})
    assert "shifts" in names({"days": [{"note": "NIGHT SHIFT — 12 hours. Easy and short only, or rest."}]})


def test_strength_rules_follow_strength():
    assert "strength" not in names({"recent_training": [{"discipline": "run"}]})
    assert "strength" in names({"recent_training": [{"discipline": "strength"}]})
    assert "strength" in names({"goals": [{"name": "Squat 315", "discipline": "strength"}]})


def test_maintenance_and_block_are_exclusive():
    block = names({"mode": "block"})
    assert "block_week" in block and "maintenance" not in block
    maint = names({"mode": "maintenance"})
    assert "maintenance" in maint and "block_week" not in maint
    with_event = names({"mode": "maintenance", "upcoming_events": [{"kind": "run"}]})
    assert "maintenance_with_event" in with_event and "maintenance" not in with_event


def test_asking_follows_can_ask():
    assert "asking" in names({"can_ask": True})
    assert "no_asking" not in names({"can_ask": True})
    assert "no_asking" in names({})


def test_optional_inputs_bring_their_rules():
    brief = {
        "athlete_request": "keep Saturday free",
        "athlete_preferences": {"notes": "no treadmill"},
        "previous_proposal": [{"sport": "run"}],
        "corrections": ["The week holds 9.0 hours; it should hold about 6.0."],
        "benchmarks": [{"test_kind": "ftp_20", "name": "20-minute FTP test"}],
        "answers_to_your_questions": [{"question": "q", "answer": "a"}],
        "performance": {"custom_tests": [{"name": "hill"}]},
        "plan_from": "2026-12-09",
        "reference_workouts": [{"sport": "run", "title": "x"}],
        "discipline_guidance": {"discouraged": ["ruck"]},
    }
    got = names(brief)
    for n in ("request", "preferences", "previous_proposal", "corrections", "benchmarks", "answers",
              "performance", "custom_tests", "underway", "reference_workouts",
              "discipline_guidance", "no_hike"):
        assert n in got, n
    bare = names({})
    for n in ("request", "preferences", "previous_proposal", "corrections", "benchmarks", "answers",
              "performance", "underway", "reference_workouts", "discipline_guidance"):
        assert n not in bare, n


def test_a_plans_intent_brings_its_rule_and_ranks_below_this_weeks_request():
    assert "block_intent" in names({"block_intent": "much faster on the bike"})
    assert "block_intent" not in names({})
    text, _ = prompts.week_system({"block_intent": "bike", "athlete_request": "keep Saturday free"})
    assert text.index("**`block_intent`**") < text.index("**`athlete_request`**")
    assert "outranks it" in text


def test_past_events_bring_their_rule_and_are_not_trained_for():
    text, got = prompts.week_system({"past_event_reviews": [{"kind": "triathlon_70.3", "review": "legs went"}]})
    assert "past_event_reviews" in got
    assert "do not train for it" in text
    assert "brick" not in got  # the race is over
    assert "past_event_reviews" not in names({})
    for other in (prompts.BLOCK_SYSTEM, prompts.REVISION_SYSTEM, split.CHOOSE_SYSTEM, split.WRITE_SYSTEM):
        assert "`past_event_reviews`" in other


def test_a_simple_athlete_gets_a_much_shorter_prompt():
    simple, _ = prompts.week_system({"mode": "maintenance",
                                     "recent_training": [{"discipline": "run"}]})
    assert len(simple) < len(prompts.WEEK_SYSTEM) * 0.5


def test_malformed_brief_does_not_crash():
    text, got = prompts.week_system({"days": "not a list", "goals": None, "event": 3})
    assert text and "core" in got


def _split(**extra):
    p = {
        "objectives": [{"key": "goal:2", "name": "Deadlift", "role": "primary", "phase": "build", "share": 0.7}],
        "sport_shares": {"strength": 0.73, "bike": 0.18, "swim": 0.05, "run": 0.04},
    }
    p.update(extra)
    return {"priorities": p}


def test_priorities_section_follows_the_timeline():
    assert "priorities" not in names({})
    assert "priorities" not in names({"priorities": {"objectives": []}})
    got = names(_split())
    assert "priorities" in got
    assert "priorities_assumption" not in got
    assert "priorities_assumption" in names(_split(assumption="Meet leads because it is sooner."))


def test_sports_in_the_split_count_as_in_play():
    # Nothing in the history says strength or swimming, but the split does.
    got = names(_split())
    assert "strength" in got
    assert "maintenance_swim" in got
    assert "swim" in prompts.sports_in_play(_split())
    assert "rowing" not in prompts.sports_in_play(_split(sport_shares={"rowing": 0}))


def test_reviews_know_about_the_timeline():
    # A secondary event judged on its own reads as neglected, and the plan
    # gets bent towards it before its turn.
    for text in (prompts.ASSESSMENT_SYSTEM, prompts.REVISION_SYSTEM, prompts.BLOCK_SYSTEM):
        assert "`priorities`" in text and "`season_outline`" in text
    assert "`toward`" in prompts.REVISION_SYSTEM
    assert "`stages`" in prompts.BLOCK_SYSTEM
